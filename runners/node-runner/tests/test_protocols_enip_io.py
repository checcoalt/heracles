"""Tests for EtherNet/IP class 1 I/O: assemblies, datagrams, Forward Open checks, exchanges."""

import socket
import struct
import time
from collections.abc import Callable

import pytest
from cpppo.dotdict import dotdict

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
    check_forward_open,
    decode_packet,
    encode_packet,
    fit_value,
    timeout_multiplier,
)
from runner.protocols.ethernet_ip import EthernetIpStack, ImplicitIo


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
        100, 150, 151, AssemblyLayout.of([("Level", "REAL")]), AssemblyLayout.of([("Speed", "INT")])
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
    adapter = EthernetIpStack(
        IpMedium("server", "127.0.0.2", tcp_port),
        ProcessMemoryBackend(plant),
        {"level": "Level:REAL", "running": "Running:BOOL", "speed": "Speed:INT:output"},
        interval=0.05,
        implicit=ImplicitIo(io_port=io_port),
    )
    scada = ProcessMemory()
    scada.write("speed", 1200)
    scanner = EthernetIpStack(
        IpMedium("client", "127.0.0.2", tcp_port),
        ProcessMemoryBackend(scada),
        {"level": "Level:REAL", "running": "Running:BOOL", "speed": "Speed:INT:output"},
        interval=0.2,
        route_path="",
        implicit=ImplicitIo(rpi_ms=20, io_port=io_port, io_host="127.0.0.1"),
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
    adapter = EthernetIpStack(
        IpMedium("server", "127.0.0.2", tcp_port),
        ProcessMemoryBackend(ProcessMemory()),
        {"level": "Level:REAL"},
        interval=0.05,
        implicit=ImplicitIo(io_port=io_port),
    )
    scanner = EthernetIpStack(
        IpMedium("client", "127.0.0.2", tcp_port),
        ProcessMemoryBackend(ProcessMemory()),
        {"level": "Level:DINT", "extra": "Extra:INT"},
        interval=0.2,
        route_path="",
        implicit=ImplicitIo(rpi_ms=20, io_port=io_port, io_host="127.0.0.1"),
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
    adapter = EthernetIpStack(
        IpMedium("server", "127.0.0.2", _free_port("127.0.0.2")),
        ProcessMemoryBackend(ProcessMemory()),
        {"level": "Level:REAL"},
        implicit=ImplicitIo(io_port=_free_port("127.0.0.2", socket.SOCK_DGRAM)),
    )
    adapter.start()
    try:
        assert plain | ucmm.UCMM.LISTSVCS_CIP_UDP == ucmm.UCMM.LISTSVCS_CIP_ENCAP
    finally:
        adapter.stop()
    assert plain == ucmm.UCMM.LISTSVCS_CIP_ENCAP


def _exchange_pair(
    produce: Callable[[], bytes],
    on_timeout: Callable[[tuple[int, int, int]], None] | None = None,
) -> tuple[IoExchange, socket.socket]:
    """Start an exchange with produce and on_timeout, and a UDP peer socket it sends to."""
    peer = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    peer.bind(("127.0.0.1", 0))
    peer.settimeout(2)
    exchange = IoExchange(
        "127.0.0.1",
        _free_port(kind=socket.SOCK_DGRAM),
        produce=produce,
        consume=lambda _data, _run: None,
        rx_run_idle=False,
        tx_run_idle=False,
        on_timeout=on_timeout,
    )
    exchange.start()
    return exchange, peer


def test_transmit_survives_a_failing_produce(caplog: pytest.LogCaptureFixture) -> None:
    """A produce that raises skips that send with one WARN; later sends still go out."""
    calls = {"n": 0}

    def produce() -> bytes:
        calls["n"] += 1
        if calls["n"] <= 3:
            raise RuntimeError("image table unreadable")
        return b"\x01\x02"

    exchange, peer = _exchange_pair(produce)
    try:
        exchange.add((1, 2, 3), peer.getsockname(), rx_id=10, tx_id=20, rpi=0.005, timeout=60)
        datagram, _ = peer.recvfrom(1500)
        assert decode_packet(datagram, run_idle=False).data == b"\x01\x02"
    finally:
        exchange.stop()
        peer.close()
    warnings = [r for r in caplog.records if r.getMessage() == "enip io produce failed"]
    assert len(warnings) == 1
    assert warnings[0].levelname == "WARNING"


def test_transmit_survives_a_failing_timeout_callback(caplog: pytest.LogCaptureFixture) -> None:
    """An on_timeout that raises is logged; the thread goes on serving the other links."""

    def on_timeout(_key: tuple[int, int, int]) -> None:
        raise RuntimeError("callback broke")

    exchange, peer = _exchange_pair(lambda: b"\x07", on_timeout)
    try:
        exchange.add((9, 9, 9), ("127.0.0.1", 9), rx_id=1, tx_id=2, rpi=0.005, timeout=0.01)
        assert _wait_until(lambda: exchange.links == 0)
        exchange.add((1, 2, 3), peer.getsockname(), rx_id=10, tx_id=20, rpi=0.005, timeout=60)
        datagram, _ = peer.recvfrom(1500)
        assert decode_packet(datagram, run_idle=False).data == b"\x07"
    finally:
        exchange.stop()
        peer.close()
    assert any(r.getMessage() == "enip io timeout callback failed" for r in caplog.records)
