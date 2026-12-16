"""Run the launcher's dnsmasq on a bridge and probe it with raw DHCP clients; print the replies.

Run inside a fresh network namespace where the caller is root, for example under
``unshare -rn``; ``test_dhcp_integration.py`` does that. It reads one JSON object
from argv[1]: ``dnsmasq`` (the argv), ``host_address``, ``guest_mac``,
``peer_ip``. It builds the topology of one vm interface:

    p0 (peer) --veth-- eth1 --+
                              +-- vmbr0 (host_address, dnsmasq)
    gnic (guest MAC) --veth-- gtap --+

then prints a JSON object with the DHCP replies each probe received.
"""

from __future__ import annotations

import json
import os
import secrets
import socket
import struct
import subprocess
import sys
import time

#: DHCP message types by option 53 value.
DISCOVER, OFFER, REQUEST, ACK, NAK = 1, 2, 3, 5, 6
#: Seconds a probe waits for replies.
_LISTEN_S = 2.0
_ETH_P_IP = 0x0800
_PACKET_OUTGOING = 4


def _ip(*args: str) -> None:
    """Run one ip command, raising if it fails."""
    subprocess.run(["ip", *args], check=True)


def build_topology(host_address: str, guest_mac: str) -> None:
    """Create vmbr0 holding the peer's veth end and the guest's, as the launcher's bridge does."""
    _ip("link", "set", "lo", "up")
    _ip("link", "add", "name", "vmbr0", "type", "bridge")
    _ip("link", "add", "name", "eth1", "type", "veth", "peer", "name", "p0")
    _ip("link", "add", "name", "gtap", "type", "veth", "peer", "name", "gnic")
    _ip("link", "set", "gnic", "address", guest_mac)
    for port in ("eth1", "gtap"):
        _ip("link", "set", port, "master", "vmbr0")
    _ip("addr", "add", host_address, "dev", "vmbr0")
    for link in ("vmbr0", "eth1", "p0", "gtap", "gnic"):
        _ip("link", "set", link, "up")


def start_dnsmasq(argv: list[str]) -> subprocess.Popen[bytes]:
    """Start dnsmasq in the foreground, without the host's config or an id change; wait for it."""
    extra = ["--keep-in-foreground", "--conf-file=/dev/null", "--pid-file=", "--user=", "--group="]
    process = subprocess.Popen([*argv, *extra], stderr=subprocess.PIPE)
    deadline = time.monotonic() + 5.0
    while time.monotonic() < deadline:
        with open("/proc/net/udp", encoding="ascii") as handle:
            if any(":0043 " in line for line in handle):  # port 67 is bound
                return process
        if process.poll() is not None:
            break
        time.sleep(0.05)
    process.kill()
    _, err = process.communicate()
    raise RuntimeError(f"dnsmasq did not start: {err.decode(errors='replace')}")


def _checksum(data: bytes) -> int:
    """Return the Internet checksum of data."""
    if len(data) % 2:
        data += b"\0"
    words: tuple[int, ...] = struct.unpack(f"!{len(data) // 2}H", data)
    total = sum(words)
    total = (total >> 16) + (total & 0xFFFF)
    total += total >> 16
    return ~total & 0xFFFF


def dhcp_frame(mac: bytes, xid: int, msg_type: int, requested_ip: str | None) -> bytes:
    """Return a broadcast Ethernet frame carrying a DHCP client message from 0.0.0.0."""
    options = bytes([53, 1, msg_type])
    if requested_ip is not None:
        options += bytes([50, 4]) + socket.inet_aton(requested_ip)
    options += b"\xff"
    bootp = struct.pack(
        "!BBBBIHH4s4s4s4s16s64s128s",
        1,
        1,
        6,
        0,
        xid,
        0,
        0x8000,
        b"\0" * 4,
        b"\0" * 4,
        b"\0" * 4,
        b"\0" * 4,
        mac.ljust(16, b"\0"),
        b"",
        b"",
    )
    payload = (bootp + b"\x63\x82\x53\x63" + options).ljust(300, b"\0")
    udp = struct.pack("!HHHH", 68, 67, 8 + len(payload), 0) + payload
    header = struct.pack(
        "!BBHHHBBH4s4s", 0x45, 0, 20 + len(udp), 0, 0, 64, 17, 0, b"\0" * 4, b"\xff" * 4
    )
    header = header[:10] + struct.pack("!H", _checksum(header)) + header[12:]
    return b"\xff" * 6 + mac + struct.pack("!H", _ETH_P_IP) + header + udp


def parse_reply(frame: bytes, xid: int) -> tuple[int, str] | None:
    """Return (message type, yiaddr) of a DHCP server reply with xid, or None."""
    if len(frame) < 14 + 20 + 8 + 240 or struct.unpack("!H", frame[12:14])[0] != _ETH_P_IP:
        return None
    ihl = (frame[14] & 0x0F) * 4
    if frame[23] != 17:
        return None
    udp = 14 + ihl
    if struct.unpack("!H", frame[udp + 2 : udp + 4])[0] != 68:
        return None
    bootp = frame[udp + 8 :]
    if bootp[0] != 2 or struct.unpack("!I", bootp[4:8])[0] != xid:
        return None
    yiaddr = socket.inet_ntoa(bootp[16:20])
    options = bootp[240:]
    i = 0
    while i < len(options) and options[i] != 255:
        if options[i] == 0:
            i += 1
            continue
        code, size = options[i], options[i + 1]
        if code == 53:
            return options[i + 2], yiaddr
        i += 2 + size
    return None


def probe(iface: str, msg_type: int, requested_ip: str | None) -> list[list[object]]:
    """Send one DHCP message out of iface and return every reply as [type, yiaddr]."""
    sock = socket.socket(socket.AF_PACKET, socket.SOCK_RAW, socket.htons(_ETH_P_IP))
    sock.bind((iface, 0))
    mac = sock.getsockname()[4]
    xid = secrets.randbits(32)
    sock.send(dhcp_frame(mac, xid, msg_type, requested_ip))
    replies: list[list[object]] = []
    deadline = time.monotonic() + _LISTEN_S
    while (remaining := deadline - time.monotonic()) > 0:
        sock.settimeout(remaining)
        try:
            frame, address = sock.recvfrom(65535)
        except TimeoutError:
            break
        if address[2] == _PACKET_OUTGOING:
            continue
        reply = parse_reply(frame, xid)
        if reply is not None:
            replies.append(list(reply))
    sock.close()
    return replies


def main() -> int:
    """Build the topology, run dnsmasq, probe it from the peer and the guest, print the replies."""
    config = json.loads(sys.argv[1])
    build_topology(config["host_address"], config["guest_mac"])
    time.sleep(0.2)  # let the veths get carrier
    dnsmasq = start_dnsmasq(config["dnsmasq"])
    try:
        result: dict[str, object] = {
            "peer_init_reboot": probe("p0", REQUEST, config["peer_ip"]),
            "peer_discover": probe("p0", DISCOVER, None),
            "guest_discover": probe("gnic", DISCOVER, None),
        }
    finally:
        dnsmasq.terminate()
        _, err = dnsmasq.communicate()
    result["dnsmasq_log"] = err.decode(errors="replace")
    print(json.dumps(result))
    return 0


if __name__ == "__main__":
    os.environ.setdefault("LC_ALL", "C")
    sys.exit(main())
