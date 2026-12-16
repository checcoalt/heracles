"""T4 on-the-wire checks: Wireshark dissects every stack's traffic as the real protocol.

Each test runs a stack pair (or a stack and an independent client) on its
protocol's standard port, captures the frames with a raw AF_PACKET socket,
and has ``tshark`` -- an implementation independent of every library the
stacks use -- dissect the capture: no frame may be malformed or carry an
expert error, and the identity and function fields an IDS or a scanner reads
must show the expected values.

The capture needs root (CAP_NET_RAW, CAP_NET_ADMIN for the GOOSE veth pair)
and ``tshark``, so the module skips elsewhere: it runs in a throwaway
container of the node-runner image (see docs/quality.md, "Verifiche
on-the-wire dei protocolli").
"""

from __future__ import annotations

import os
import shutil
import socket
import struct
import subprocess
import threading
import time
import uuid
from collections.abc import Callable, Iterator
from pathlib import Path

import pytest

from runner.process_memory import ProcessMemory
from runner.protocols.backend import ProcessMemoryBackend
from runner.protocols.base import IpMedium

if os.geteuid() != 0 or shutil.which("tshark") is None:
    pytest.skip("wire checks need root and tshark", allow_module_level=True)

_ETH_P_ALL = 0x0003
_PACKET_OUTGOING = 4
_FIXTURES = Path(__file__).parent / "fixtures"


class _Capture:
    """Record every frame of one interface into a pcap file, until closed."""

    def __init__(self, iface: str, path: Path) -> None:
        """Bind a raw socket to iface; frames are written to path on close."""
        self._sock = socket.socket(socket.AF_PACKET, socket.SOCK_RAW, socket.htons(_ETH_P_ALL))
        self._sock.bind((iface, 0))
        self._sock.settimeout(0.1)
        self._path = path
        # On loopback each frame is seen leaving and arriving: keep one copy
        self._skip_outgoing = iface == "lo"
        self._frames: list[tuple[float, bytes]] = []
        self._stop = threading.Event()
        self._thread = threading.Thread(target=self._run, daemon=True)
        self._thread.start()

    def _run(self) -> None:
        while not self._stop.is_set():
            try:
                frame, address = self._sock.recvfrom(65535)
            except TimeoutError:
                continue
            if self._skip_outgoing and address[2] == _PACKET_OUTGOING:
                continue
            self._frames.append((time.time(), frame))

    def close(self) -> Path:
        """Stop capturing and write the pcap; return its path."""
        time.sleep(0.3)  # let the last frames in
        self._stop.set()
        self._thread.join()
        self._sock.close()
        with self._path.open("wb") as out:
            out.write(struct.pack("<IHHiIII", 0xA1B2C3D4, 2, 4, 0, 0, 65535, 1))
            for stamp, frame in self._frames:
                seconds = int(stamp)
                micros = int((stamp - seconds) * 1_000_000)
                out.write(struct.pack("<IIII", seconds, micros, len(frame), len(frame)))
                out.write(frame)
        return self._path


def _tshark(pcap: Path, *args: str) -> str:
    """Run tshark on a capture and return its output."""
    result = subprocess.run(
        ["tshark", "-n", "-r", str(pcap), *args], capture_output=True, text=True, check=True
    )
    return result.stdout


def _fields(pcap: Path, display_filter: str, field: str) -> list[str]:
    """Return a field's values over the frames matching a display filter."""
    out = _tshark(pcap, "-Y", display_filter, "-T", "fields", "-e", field)
    return [value for line in out.splitlines() for value in line.split(",") if value]


def _assert_clean(pcap: Path, protocol: str) -> None:
    """The capture carries the protocol, with no malformed frame and no expert error."""
    assert _tshark(pcap, "-Y", protocol).strip(), f"no {protocol} frame captured"
    bad = _tshark(pcap, "-Y", '_ws.malformed || _ws.expert.severity == "Error"')
    assert not bad.strip(), f"tshark flags frames:\n{bad}"


def _wait_until(predicate: Callable[[], bool], timeout: float = 10.0) -> bool:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return True
        time.sleep(0.05)
    return False


@pytest.fixture
def lo_capture(tmp_path: Path) -> Iterator[Callable[[], Path]]:
    """Capture the loopback interface; the test calls the result to stop and get the pcap."""
    capture = _Capture("lo", tmp_path / "lo.pcap")
    done: list[Path] = []

    def finish() -> Path:
        if not done:
            done.append(capture.close())
        return done[0]

    try:
        yield finish
    finally:
        finish()


def test_modbus_tcp_is_dissected_with_its_identity(lo_capture: Callable[[], Path]) -> None:
    """Block reads, a write and Read Device Identification are valid Modbus/TCP."""
    from pymodbus.client import ModbusTcpClient

    from runner.protocols.modbus import DeviceIdentity, ModbusStack

    plant = ProcessMemory()
    plant.write("level", 1.5)
    plant.write("pump", True)
    signals = {"level": "hr:0:float32", "count": "hr:2", "pump": "coil:0", "sp": "hr:10:output"}
    server = ModbusStack(
        IpMedium("server", "127.0.0.1", 502),
        ProcessMemoryBackend(plant),
        signals,
        interval=0.05,
        identity=DeviceIdentity("Acme Controls", "AC-500", "2.3"),
    )
    scada = ProcessMemory()
    scada.write("sp", 7)
    client = ModbusStack(
        IpMedium("client", "127.0.0.1", 502), ProcessMemoryBackend(scada), signals, interval=0.1
    )
    server.start()
    client.start()
    try:
        assert _wait_until(lambda: scada.get("level") == 1.5 and plant.get("sp") == 7)
        probe = ModbusTcpClient("127.0.0.1", port=502)
        assert probe.connect()
        try:
            probe.read_device_information(read_code=1, object_id=0)
        finally:
            probe.close()
    finally:
        client.stop()
        server.stop()
    pcap = lo_capture()
    _assert_clean(pcap, "mbtcp")
    assert {"1", "3", "6", "43"} <= set(_fields(pcap, "modbus", "modbus.func_code"))
    assert "Acme Controls" in _fields(pcap, "modbus.mei", "modbus.object_str_value")


def test_ethernet_ip_is_dissected_with_its_identity(lo_capture: Callable[[], Path]) -> None:
    """A Logix client session, a UDP ListIdentity and our client are valid EtherNet/IP and CIP."""
    from pycomm3 import LogixDriver

    from runner.protocols.ethernet_ip import EnipIdentity, EthernetIpStack

    plant = ProcessMemory()
    plant.write("level", 2.5)
    signals = {"level": "Level:REAL", "speed": "Speed:DINT:output"}
    server = EthernetIpStack(
        IpMedium("server", "0.0.0.0", 44818),
        ProcessMemoryBackend(plant),
        signals,
        interval=0.05,
        identity=EnipIdentity(serial_number=0x00C0FFEE),
    )
    scada = ProcessMemory()
    scada.write("speed", 900)
    client = EthernetIpStack(
        IpMedium("client", "127.0.0.1", 44818), ProcessMemoryBackend(scada), signals, interval=0.1
    )
    server.start()
    try:
        with LogixDriver("127.0.0.1") as plc:
            assert plc.read("Level").value == pytest.approx(2.5)
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as udp:
            udp.settimeout(2.0)
            udp.sendto(struct.pack("<HHII8sI", 0x63, 0, 0, 0, b"discover", 0), ("127.0.0.1", 44818))
            udp.recv(1024)
        client.start()
        assert _wait_until(lambda: plant.get("speed") == 900)
    finally:
        client.stop()
        server.stop()
    pcap = lo_capture()
    _assert_clean(pcap, "enip")
    assert "1756-L61/B LOGIX5561" in _fields(pcap, "enip.lir.name", "enip.lir.name")
    assert "0x00c0ffee" in _fields(pcap, "enip.lir.serial", "enip.lir.serial")
    assert _tshark(pcap, "-Y", "cip.service").strip()


def test_ethernet_ip_class_1_io_is_dissected(lo_capture: Callable[[], Path]) -> None:
    """A class 1 Forward Open and the cyclic UDP 2222 datagrams are valid CIP I/O."""
    from runner.protocols.ethernet_ip import EthernetIpStack, ImplicitIo

    signals = {"level": "Level:REAL", "speed": "Speed:INT:output"}
    plant = ProcessMemory()
    plant.write("level", 2.5)
    adapter = EthernetIpStack(
        IpMedium("server", "127.0.0.2", 44818),
        ProcessMemoryBackend(plant),
        signals,
        interval=0.05,
        implicit=ImplicitIo(),
    )
    scada = ProcessMemory()
    scada.write("speed", 1200)
    scanner = EthernetIpStack(
        IpMedium("client", "127.0.0.2", 44818),
        ProcessMemoryBackend(scada),
        signals,
        interval=0.2,
        route_path="",
        implicit=ImplicitIo(rpi_ms=20, io_host="127.0.0.1"),
    )
    adapter.start()
    scanner.start()
    try:
        assert _wait_until(lambda: scada.get("level") == 2.5 and plant.get("speed") == 1200)
    finally:
        scanner.stop()
        adapter.stop()
    pcap = lo_capture()
    _assert_clean(pcap, "enip")
    # Forward Open (0x54) answered, then connected I/O items on UDP 2222
    assert "0x54" in _fields(pcap, "cip.service", "cip.service")
    assert _tshark(pcap, "-Y", "udp.port == 2222 && enip.cpf.typeid == 0x00b1").strip()


def test_opcua_is_dissected(lo_capture: Callable[[], Path]) -> None:
    """Hello, secure channel, session and subscription traffic are valid OPC UA Binary."""
    from runner.protocols.opcua import OpcuaSecurity, OpcuaStack

    signals = {"level": "ns=2;s=Level:double", "sp": "ns=2;s=Setpoint:int32:output"}
    plant = ProcessMemory()
    plant.write("level", 3.25)
    none = OpcuaSecurity(policy="None")
    server = OpcuaStack(
        IpMedium("server", "127.0.0.1", 4840),
        ProcessMemoryBackend(plant),
        signals,
        interval=0.05,
        security=none,
    )
    scada = ProcessMemory()
    scada.write("sp", 5)
    client = OpcuaStack(
        IpMedium("client", "127.0.0.1", 4840),
        ProcessMemoryBackend(scada),
        signals,
        interval=0.1,
        security=none,
    )
    server.start()
    client.start()
    try:
        assert _wait_until(lambda: scada.get("level") == 3.25 and plant.get("sp") == 5)
    finally:
        client.stop()
        server.stop()
    pcap = lo_capture()
    _assert_clean(pcap, "opcua")
    assert {"HEL", "ACK", "OPN", "MSG"} <= set(_fields(pcap, "opcua", "opcua.transport.type"))


def test_dnp3_is_dissected(lo_capture: Callable[[], Path]) -> None:
    """Integrity and event polls, responses and a direct operate are valid DNP3 (CRCs included)."""
    from runner.protocols.dnp3_stack import Dnp3Link, Dnp3Stack

    plant = ProcessMemory()
    plant.write("breaker", True)
    plant.write("level", 12.5)
    outstation = Dnp3Stack(
        Dnp3Link("outstation", "127.0.0.1", 20000),
        ProcessMemoryBackend(plant),
        {"breaker": "bi:0", "level": "ai:0:0.01", "valve": "bo:0:output"},
        interval=0.1,
    )
    scada = ProcessMemory()
    scada.write("valve", True)
    master = Dnp3Stack(
        Dnp3Link("master", "127.0.0.1", 20000),
        ProcessMemoryBackend(scada),
        {"breaker": "bi:0", "level": "ai:0:0.01", "valve": "bo:0:output"},
        interval=0.1,
        integrity_interval=1.0,
    )
    outstation.start()
    master.start()
    try:
        assert _wait_until(lambda: scada.get("level") == 12.5 and plant.get("valve") is True)
    finally:
        master.stop()
        outstation.stop()
    pcap = lo_capture()
    _assert_clean(pcap, "dnp3")
    functions = set(_fields(pcap, "dnp3.al.func", "dnp3.al.func"))
    # READ, DIRECT_OPERATE, RESPONSE
    assert {"1", "5", "129"} <= functions


def test_mqtt_and_sparkplug_are_dissected(lo_capture: Callable[[], Path]) -> None:
    """Plain publishes through the broker and Sparkplug B births are valid MQTT and Sparkplug."""
    from runner.protocols.mqtt import (
        MqttBrokerStack,
        MqttClientStack,
        MqttEndpoint,
        MqttSession,
        SparkplugIdentity,
        SparkplugStack,
    )

    broker = MqttBrokerStack(MqttEndpoint("broker", "127.0.0.1", 1883))
    plant = ProcessMemory()
    plant.write("level", 4.0)
    publisher = MqttClientStack(
        MqttEndpoint("client", "127.0.0.1", 1883),
        ProcessMemoryBackend(plant),
        {"level": "plant/tank/level"},
        session=MqttSession("plc1"),
        interval=0.05,
    )
    scada = ProcessMemory()
    subscriber = MqttClientStack(
        MqttEndpoint("client", "127.0.0.1", 1883),
        ProcessMemoryBackend(scada),
        {"level": "plant/tank/level:output"},
        session=MqttSession("scada"),
        interval=0.05,
    )
    edge = SparkplugStack(
        MqttEndpoint("client", "127.0.0.1", 1883),
        ProcessMemoryBackend(plant),
        {"level": "Tank/Level:float"},
        identity=SparkplugIdentity("edge", "plant", "edge1", host_id="scada"),
        session=MqttSession("edge1"),
        interval=0.05,
    )
    broker.start()
    try:
        for stack in (publisher, subscriber, edge):
            stack.start()
        assert _wait_until(lambda: scada.get("level") == 4.0)
        time.sleep(0.5)
    finally:
        for stack in (edge, subscriber, publisher):
            stack.stop()
        broker.stop()
    pcap = lo_capture()
    _assert_clean(pcap, "mqtt")
    assert "plant/tank/level" in _fields(pcap, "mqtt.topic", "mqtt.topic")
    assert "NBIRTH" in _fields(pcap, "sparkplugb", "sparkplugb.messagetype")


@pytest.fixture
def veth_pair() -> Iterator[tuple[str, str]]:
    """A veth pair, deleted even if the test fails."""
    suffix = uuid.uuid4().hex[:8]
    iface_a, iface_b = f"wire{suffix}a", f"wire{suffix}b"
    subprocess.run(
        ["ip", "link", "add", iface_a, "type", "veth", "peer", "name", iface_b], check=True
    )
    try:
        for iface in (iface_a, iface_b):
            subprocess.run(["ip", "link", "set", iface, "up"], check=True)
        yield iface_a, iface_b
    finally:
        subprocess.run(["ip", "link", "delete", iface_a], check=False)


def test_goose_is_dissected_with_its_goid(tmp_path: Path, veth_pair: tuple[str, str]) -> None:
    """A publisher's frames are valid GOOSE carrying the configured GoID and confRev."""
    from runner.protocols.goose import EthernetMedium, GooseStack

    iface_pub, iface_cap = veth_pair
    capture = _Capture(iface_cap, tmp_path / "goose.pcap")
    memory = ProcessMemory()
    memory.write("trip", False)
    memory.write("level", 1.25)
    publisher = GooseStack(
        EthernetMedium(
            "publisher",
            iface_pub,
            "01:0c:cd:01:00:01",
            0x1000,
            "IED1LD0/LLN0$GO$gcb01",
            "IED1LD0/LLN0$goose1",
            go_id="BAY1_TRIP",
            conf_rev=3,
        ),
        ProcessMemoryBackend(memory),
        {"trip": "goose:0:bool", "level": "goose:1:real"},
    )
    publisher.start()
    try:
        time.sleep(0.5)
        memory.write("trip", True)
        time.sleep(0.5)
    finally:
        publisher.stop()
        pcap = capture.close()
    _assert_clean(pcap, "goose")
    assert set(_fields(pcap, "goose", "goose.goID")) == {"BAY1_TRIP"}
    assert set(_fields(pcap, "goose", "goose.confRev")) == {"3"}
    assert "IED1LD0/LLN0$GO$gcb01" in _fields(pcap, "goose", "goose.gocbRef")


def test_mms_is_dissected(lo_capture: Callable[[], Path], veth_pair: tuple[str, str]) -> None:
    """An MMS client's association, reads and the IED's answers are valid MMS over TPKT/COTP."""
    from runner.protocols.goose import GooseIcdStack, IcdMedium
    from runner.protocols.mms import MmsClientStack, MmsEndpoint

    iface_pub, _ = veth_pair
    reference = "simpleIOGenericIO/GGIO1.SPCSO1.stVal"
    memory = ProcessMemory()
    memory.write("trip", True)
    publisher = GooseIcdStack(
        IcdMedium(
            "publisher",
            iface=iface_pub,
            model_config=str(_FIXTURES / "simpleIO_direct_control_goose.cfg"),
        ),
        ProcessMemoryBackend(memory),
        {"trip": f"goose_icd:{reference}"},
    )
    scada = ProcessMemory()
    client = MmsClientStack(
        MmsEndpoint("127.0.0.1"), ProcessMemoryBackend(scada), {"trip": f"mms:{reference}"}
    )
    publisher.start()
    try:
        client.start()
        try:
            assert _wait_until(lambda: scada.get("trip") is True)
        finally:
            client.stop()
    finally:
        publisher.stop()
    pcap = lo_capture()
    _assert_clean(pcap, "mms")
    assert _tshark(pcap, "-Y", "mms.confirmedServiceRequest").strip()
