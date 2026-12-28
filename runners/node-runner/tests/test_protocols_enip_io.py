"""Tests for EtherNet/IP class 1 I/O: assemblies, datagrams, Forward Open checks, exchanges."""

import socket
import struct
import subprocess
import sys
import time
from collections.abc import Callable, Iterator
from pathlib import Path

import pytest
from cpppo.dotdict import dotdict

import stacks
from runner.process_memory import ProcessMemory
from runner.protocols.backend import ProcessMemoryBackend
from runner.protocols.base import IpMedium
from runner.protocols.enip_io import (
    EXT_INVALID_APPLICATION_PATH,
    EXT_INVALID_CONNECTION_SIZE,
    EXT_OUT_OF_CONNECTIONS,
    EXT_RPI_NOT_SUPPORTED,
    MAX_CONNECTIONS,
    AdapterAssemblies,
    AssemblyLayout,
    IoExchange,
    IoLink,
    check_forward_open,
    decode_packet,
    encode_packet,
    fit_value,
    timeout_multiplier,
)


def _free_port(host: str = "127.0.0.1", kind: int = socket.SOCK_STREAM) -> int:
    """Return a port nothing uses on host."""
    with socket.socket(socket.AF_INET, kind) as probe:
        probe.bind((host, 0))
        return int(probe.getsockname()[1])


def _wait_until(predicate: Callable[[], bool], timeout: float = 10.0) -> bool:
    """Poll predicate until it holds or timeout seconds pass."""
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return True
        time.sleep(0.05)
    return False


def test_assembly_lays_tags_out_by_name_little_endian() -> None:
    """Tags sit in tag-name order, each in its CIP size, little-endian."""
    layout = AssemblyLayout.of(
        [("Speed", "INT"), ("Level", "REAL"), ("Run", "BOOL"), ("Count", "DINT")]
    )
    assert [t for t, _ in layout.members] == ["Count", "Level", "Run", "Speed"]
    assert layout.size == 4 + 4 + 1 + 2
    data = layout.encode({"Count": 70000, "Level": 1.5, "Run": True, "Speed": 32767})
    assert data == struct.pack("<ifBh", 70000, 1.5, 1, 32767)
    assert layout.decode(data) == {"Count": 70000, "Level": 1.5, "Run": True, "Speed": 32767}
    with pytest.raises(ValueError, match="bytes"):
        layout.decode(data[:-1])


def test_values_fit_their_cip_type() -> None:
    """Integers saturate and a REAL overflows to infinity, so every value packs."""
    inf = float("inf")
    assert fit_value(40000, "INT") == (32767, True)
    assert fit_value(-inf, "DINT") == (-(2**31), True)
    assert fit_value(float("nan"), "SINT") == (0, True)
    assert fit_value(1e39, "REAL") == (inf, True)
    assert fit_value(2, "BOOL") == (True, False)
    layout = AssemblyLayout.of([("Level", "REAL")])
    assert layout.encode({"Level": inf}) == struct.pack("<f", inf)


def test_packets_round_trip_with_and_without_run_idle() -> None:
    """A datagram carries the connection id, sequence, count, optional run/idle header and data."""
    o_t = encode_packet(0x11223344, 7, 3, b"\x01\x02", run_idle=True)
    packet = decode_packet(o_t, run_idle=True)
    assert (packet.connection_id, packet.sequence, packet.count, packet.run, packet.data) == (
        0x11223344,
        7,
        3,
        True,
        b"\x01\x02",
    )
    t_o = decode_packet(encode_packet(5, 1, 1, b"\xaa", run_idle=None), run_idle=False)
    assert t_o.run is None and t_o.data == b"\xaa"
    assert decode_packet(encode_packet(5, 1, 1, b"", run_idle=False), run_idle=True).run is False
    with pytest.raises(ValueError):
        decode_packet(b"\x02\x00", run_idle=False)


def test_timeout_multiplier_codes() -> None:
    """Code n multiplies the RPI by 4 << n."""
    assert [timeout_multiplier(c) for c in (0, 1, 7)] == [4, 8, 512]


def _forward_open(points: list[int], o_t_size: int, t_o_size: int, rpi: int = 50_000) -> dotdict:
    """Build the parsed Forward Open fields check_forward_open reads."""
    fo = dotdict()
    fo.connection_path = {
        "segment": [{"class": 4}, {"instance": points[0]}] + [{"connection": p} for p in points[1:]]
    }
    fo.O_T = {"NCP": 0x4000 | o_t_size, "RPI": rpi}
    fo.T_O = {"NCP": 0x4000 | t_o_size, "RPI": rpi}
    return fo


@pytest.mark.parametrize(
    ("points", "o_t_size", "rpi", "connections", "want"),
    [
        ([151, 150, 100], 6 + 2, 50_000, 0, None),
        ([151, 150, 100], 6 + 2, 50_000, MAX_CONNECTIONS - 1, None),
        ([151, 101, 100], 8, 50_000, 0, EXT_INVALID_APPLICATION_PATH),
        ([151, 150, 100], 9, 50_000, 0, EXT_INVALID_CONNECTION_SIZE),
        ([151, 150, 100], 8, 1000, 0, EXT_RPI_NOT_SUPPORTED),
        ([151, 150, 100], 8, 50_000, MAX_CONNECTIONS, EXT_OUT_OF_CONNECTIONS),
    ],
    ids=["accepted", "last-free-slot", "path", "size", "rpi", "table-full"],
)
def test_check_forward_open(
    points: list[int], o_t_size: int, rpi: int, connections: int, want: int | None
) -> None:
    """A Forward Open must name the assemblies, size them, ask no RPI below 10 ms, find room."""
    assemblies = AdapterAssemblies(
        100, 150, AssemblyLayout.of([("Level", "REAL")]), AssemblyLayout.of([("Speed", "INT")])
    )
    fo = _forward_open(points, o_t_size, 2 + 4, rpi=rpi)
    assert check_forward_open(fo, assemblies, connections) == want


def test_scanner_and_adapter_exchange_assemblies() -> None:
    """A scanner's class 1 connection carries the adapter's inputs to it and its outputs back."""
    tcp_port = _free_port("127.0.0.2")
    io_port = _free_port("127.0.0.2", socket.SOCK_DGRAM)
    plant = ProcessMemory()
    plant.write("level", 2.5)
    plant.write("running", True)
    adapter = stacks.ethernet_ip(
        IpMedium("server", "127.0.0.2", tcp_port),
        ProcessMemoryBackend(plant),
        {"level": "Level:REAL", "running": "Running:BOOL", "speed": "Speed:INT:output"},
        interval=0.05,
        implicit=stacks.implicit_io(io_port=io_port, io_host="127.0.0.2"),
    )
    scada = ProcessMemory()
    scada.write("speed", 1200)
    scanner = stacks.ethernet_ip(
        IpMedium("client", "127.0.0.2", tcp_port),
        ProcessMemoryBackend(scada),
        {"level": "Level:REAL", "running": "Running:BOOL", "speed": "Speed:INT:output"},
        interval=0.2,
        route_path="",
        implicit=stacks.implicit_io(rpi_ms=20, io_port=io_port, io_host="127.0.0.1"),
    )
    adapter.start()
    scanner.start()
    try:
        assert _wait_until(
            lambda: scada.get("level") == pytest.approx(2.5) and scada.get("running") is True
        )
        assert _wait_until(lambda: plant.get("speed") == 1200)
        plant.write("level", 3.25)
        scada.write("speed", 900)
        assert _wait_until(lambda: scada.get("level") == pytest.approx(3.25))
        assert _wait_until(lambda: plant.get("speed") == 900)
        assert adapter._adapter is not None and adapter._adapter.connections == 1
    finally:
        scanner.stop()
        adapter.stop()


def test_adapter_refuses_a_scanner_whose_assemblies_do_not_match() -> None:
    """A scanner mapping other tags asks for other sizes: refused, no connection opens."""
    tcp_port = _free_port("127.0.0.2")
    io_port = _free_port("127.0.0.2", socket.SOCK_DGRAM)
    adapter = stacks.ethernet_ip(
        IpMedium("server", "127.0.0.2", tcp_port),
        ProcessMemoryBackend(ProcessMemory()),
        {"level": "Level:REAL"},
        interval=0.05,
        implicit=stacks.implicit_io(io_port=io_port, io_host="127.0.0.2"),
    )
    scanner = stacks.ethernet_ip(
        IpMedium("client", "127.0.0.2", tcp_port),
        ProcessMemoryBackend(ProcessMemory()),
        {"level": "Level:DINT", "extra": "Extra:INT"},
        interval=0.2,
        route_path="",
        implicit=stacks.implicit_io(rpi_ms=20, io_port=io_port, io_host="127.0.0.1"),
    )
    adapter.start()
    scanner.start()
    try:
        time.sleep(1.0)
        assert adapter._adapter is not None and adapter._adapter.connections == 0
        assert scanner._exchange is None
    finally:
        scanner.stop()
        adapter.stop()


def test_adapter_advertises_class1_udp_while_it_runs() -> None:
    """ListServices carries the class 0/1 UDP capability only while an adapter serves."""
    from cpppo.server.enip import ucmm

    plain = ucmm.UCMM.LISTSVCS_CIP_ENCAP
    adapter = stacks.ethernet_ip(
        IpMedium("server", "127.0.0.2", _free_port("127.0.0.2")),
        ProcessMemoryBackend(ProcessMemory()),
        {"level": "Level:REAL"},
        implicit=stacks.implicit_io(io_port=_free_port("127.0.0.2", socket.SOCK_DGRAM)),
    )
    adapter.start()
    try:
        assert plain | ucmm.UCMM.LISTSVCS_CIP_UDP == ucmm.UCMM.LISTSVCS_CIP_ENCAP
    finally:
        adapter.stop()
    assert plain == ucmm.UCMM.LISTSVCS_CIP_ENCAP


def test_two_scanners_of_a_node_keep_their_adapters_apart() -> None:
    """Two connections on one I/O port each carry their own adapter's data, with no timeout."""
    io_port = _free_port(kind=socket.SOCK_DGRAM)
    peers = [socket.socket(socket.AF_INET, socket.SOCK_DGRAM) for _ in range(2)]
    owners = [object(), object()]
    received: list[list[bytes]] = [[], []]

    def keep(i: int) -> Callable[[bytes, bool | None], None]:
        return lambda data, _run: received[i].append(data)

    exchanges = [IoExchange.acquire("0.0.0.0", io_port, owner) for owner in owners]
    assert exchanges[0] is exchanges[1]
    try:
        for i, peer in enumerate(peers):
            peer.bind((f"127.0.0.{i + 2}", 0))
            # The same connection id: only the sender tells the two apart
            exchanges[i].add(_link(owners[i], peer, consume=keep(i)))
        for count in range(5):
            for i, peer in enumerate(peers):
                packet = encode_packet(10, count, count, bytes([i]), run_idle=None)
                peer.sendto(packet, ("127.0.0.1", io_port))
        assert _wait_until(lambda: [len(r) for r in received] == [5, 5])
        assert set(received[0]) == {b"\x00"} and set(received[1]) == {b"\x01"}
        exchanges[0].release(owners[0])
        assert exchanges[1].links(owners[0]) == 0 and exchanges[1].links(owners[1]) == 1
    finally:
        for exchange, owner in zip(exchanges, owners, strict=True):
            exchange.release(owner)
        for peer in peers:
            peer.close()
    # The last owner closed the port
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as probe:
        probe.bind(("0.0.0.0", io_port))


def test_a_node_scans_two_adapters() -> None:
    """Two implicit clients in one process read each their own adapter, steadily."""
    io_port = _free_port(kind=socket.SOCK_DGRAM)
    servers = [_AdapterProcess(f"127.0.0.{i + 2}", io_port, float(i + 2)) for i in range(2)]
    memory = ProcessMemory()
    scanners = [
        stacks.ethernet_ip(
            IpMedium("client", server.host, server.port),
            ProcessMemoryBackend(memory),
            {f"level{i}": "Level:REAL"},
            interval=0.1,
            route_path="",
            implicit=stacks.implicit_io(rpi_ms=20, io_port=io_port, io_host="127.0.0.1"),
        )
        for i, server in enumerate(servers)
    ]
    for scanner in scanners:
        scanner.start()
    try:
        assert _wait_until(lambda: memory.get("level0") == 2.0 and memory.get("level1") == 3.0)
        links = [scanner._exchange for scanner in scanners]
        for _ in range(50):
            assert (memory.get("level0"), memory.get("level1")) == (2.0, 3.0)
            time.sleep(0.02)
        assert [scanner._exchange for scanner in scanners] == links
    finally:
        for scanner in scanners:
            scanner.stop()
        for server in servers:
            server.stop()


class _AdapterProcess:
    """An adapter serving one fixed Level in its own process: cpppo's server is process-wide."""

    def __init__(self, host: str, io_port: int, level: float) -> None:
        """Start the adapter on host."""
        self.host = host
        self.port = _free_port(host)
        script = (
            "import sys, time\n"
            "from runner.process_memory import ProcessMemory\n"
            "from runner.protocols.backend import ProcessMemoryBackend\n"
            "from runner.protocols.base import IpMedium\n"
            f"sys.path.insert(0, {str(Path(__file__).parent)!r})\n"
            "import stacks\n"
            "memory = ProcessMemory()\n"
            f"memory.write('level', {level})\n"
            f"stack = stacks.ethernet_ip(IpMedium('server', '{host}', {self.port}),\n"
            "    ProcessMemoryBackend(memory), {'level': 'Level:REAL'}, interval=0.05,\n"
            f"    implicit=stacks.implicit_io(io_port={io_port}, io_host='{host}'))\n"
            "stack.start()\n"
            "time.sleep(60)\n"
        )
        self._process = subprocess.Popen([sys.executable, "-c", script])

    def stop(self) -> None:
        """End the process."""
        self._process.kill()
        self._process.wait(timeout=5)


def _link(
    owner: object,
    peer: socket.socket,
    *,
    produce: Callable[[], bytes] = lambda: b"\x07",
    consume: Callable[[bytes, bool | None], None] = lambda _data, _run: None,
    rpi: float = 0.005,
    timeout: float = 60,
) -> IoLink:
    """Return a scanner's link to peer, receiving on id 10 and sending on 20."""
    return IoLink(
        (owner,),
        peer.getsockname(),
        rx_id=10,
        tx_id=20,
        rpi=rpi,
        timeout=timeout,
        originator=True,
        produce=produce,
        consume=consume,
    )


@pytest.fixture
def exchange() -> Iterator[IoExchange]:
    """An exchange on a free loopback port, owned by the test."""
    owner = object()
    opened = IoExchange.acquire("127.0.0.1", _free_port(kind=socket.SOCK_DGRAM), owner)
    yield opened
    opened.release(owner)


@pytest.fixture
def peer() -> Iterator[socket.socket]:
    """A UDP peer socket on loopback."""
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
        sock.bind(("127.0.0.1", 0))
        sock.settimeout(2)
        yield sock


def test_transmit_survives_a_failing_produce(
    exchange: IoExchange, peer: socket.socket, caplog: pytest.LogCaptureFixture
) -> None:
    """A produce that raises skips that send with one WARN; later sends still go out."""
    calls = {"n": 0}

    def produce() -> bytes:
        calls["n"] += 1
        if calls["n"] <= 3:
            raise RuntimeError("image table unreadable")
        return b"\x01\x02"

    exchange.add(_link("a", peer, produce=produce))
    datagram, _ = peer.recvfrom(1500)
    assert decode_packet(datagram, run_idle=True).data == b"\x01\x02"
    warnings = [r for r in caplog.records if r.getMessage() == "enip io produce failed"]
    assert len(warnings) == 1
    assert warnings[0].levelname == "WARNING"


def test_a_silent_link_is_dropped_and_the_others_go_on(
    exchange: IoExchange, peer: socket.socket
) -> None:
    """A link whose peer sends nothing ends at its timeout; another keeps its data."""
    exchange.add(_link("silent", peer, timeout=0.02))
    exchange.add(_link("live", peer))
    assert _wait_until(lambda: exchange.links("silent") == 0)
    assert exchange.links("live") == 1
    assert decode_packet(peer.recvfrom(1500)[0], run_idle=True).data == b"\x07"


def test_transmit_keeps_the_rpi(exchange: IoExchange, peer: socket.socket) -> None:
    """The mean period is the RPI: the wait between two polls does not add up."""
    exchange.add(_link("a", peer, rpi=0.005))
    peer.recvfrom(1500)
    begun = time.monotonic()
    for _ in range(100):
        peer.recvfrom(1500)
    assert time.monotonic() - begun == pytest.approx(0.5, abs=0.05)
