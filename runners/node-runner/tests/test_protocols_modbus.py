"""Tests for the Modbus stack: parsing, the validating datastore, raw-socket and loopback wire."""

import asyncio
import logging
import socket
import struct
import time
from collections.abc import Callable, Iterator
from typing import ClassVar, Literal

import pytest
from pymodbus.constants import ExcCodes
from pymodbus.exceptions import ModbusException, ModbusIOException

from runner.process_memory import ProcessMemory
from runner.protocols.backend import PointRef, ProcessMemoryBackend
from runner.protocols.base import IpMedium
from runner.protocols.modbus import (
    DeviceIdentity,
    ModbusStack,
    _Datastore,
    _decode,
    _encode,
    _parse_address,
    _Point,
    _read_spans,
)

ByteOrderName = Literal["ABCD", "CDAB", "BADC", "DCBA"]


def _point(address: str) -> _Point:
    """Parse an address into its point, for encoding tests."""
    return _parse_address(address)


def _f32(value: float, byte_order: ByteOrderName = "ABCD") -> list[int]:
    """The two registers of a float32 point holding value."""
    cells, _ = _encode(_point("hr:0:float32"), value, byte_order)
    return [int(c) for c in cells]


@pytest.mark.parametrize("byte_order", ["ABCD", "CDAB", "BADC", "DCBA"])
@pytest.mark.parametrize(
    ("dtype", "values"),
    [
        ("int16", (0, 1, -1, -32768, 32767)),
        ("uint16", (0, 1, 65535)),
        ("int32", (0, -1, -(2**31), 2**31 - 1, 70000)),
        ("uint32", (0, 2**32 - 1, 70000)),
        ("float32", (0.0, 1.0, -3.5, 1234.5)),
    ],
)
def test_register_types_round_trip(
    byte_order: ByteOrderName, dtype: str, values: tuple[float, ...]
) -> None:
    """Every register type survives its encoding, for every byte order, in its own width."""
    point = _point(f"hr:0:{dtype}")
    for value in values:
        cells, saturated = _encode(point, value, byte_order)
        assert not saturated
        assert len(cells) == point.width
        assert _decode(point, cells, byte_order) == pytest.approx(value)


def test_byte_orders_disagree_on_the_wire() -> None:
    """Word order swaps registers; byte order swaps bytes, a 16-bit value only seeing the latter."""
    abcd = _f32(1234.5, "ABCD")
    assert abcd == list(reversed(_f32(1234.5, "CDAB")))
    assert _f32(1234.5, "BADC") == [((c & 0xFF) << 8) | (c >> 8) for c in abcd]
    int16 = _point("hr:0:int16")
    assert _encode(int16, 0x1234, "ABCD")[0] == [0x1234]
    assert _encode(int16, 0x1234, "CDAB")[0] == [0x1234]
    assert _encode(int16, 0x1234, "DCBA")[0] == [0x3412]


def test_scale_maps_raw_registers_to_engineering_values() -> None:
    """A scaled register carries round(value / scale) and reads back raw * scale, a real."""
    point = _point("hr:0:int16:0.1")
    assert point.ref_dtype == "real"
    cells, _ = _encode(point, 23.46, "ABCD")
    assert cells == [235]
    assert _decode(point, cells, "ABCD") == pytest.approx(23.5)
    assert _point("hr:0").ref_dtype == "int"
    assert _point("hr:0:float32").ref_dtype == "real"
    assert _point("coil:0").ref_dtype == "bool"


def test_integer_registers_saturate_out_of_range_values() -> None:
    """A value outside an integer type's range saturates, as a PLC scaling block does."""
    point = _point("hr:0:int16")
    assert _encode(point, 40000, "ABCD") == ([32767], True)
    assert _encode(point, -40000, "ABCD") == ([0x8000], True)
    assert _encode(_point("hr:0:uint16"), -5, "ABCD") == ([0], True)
    assert _encode(point, float("nan"), "ABCD") == ([0], True)
    assert _encode(point, float("inf"), "ABCD") == ([32767], True)
    assert _encode(_point("hr:0:float32"), 1e39, "ABCD") == ([0x7F80, 0], True)
    assert _encode(point, 12, "ABCD") == ([12], False)


def test_parse_address() -> None:
    """All four spaces parse with their defaults: int16 registers, bits, input, scale 1."""
    assert _parse_address("hr:0") == _Point("hr", 0, "input", "int16", 1.0)
    assert _parse_address("ir:2") == _Point("ir", 2, "input", "int16", 1.0)
    assert _parse_address("coil:5") == _Point("coil", 5, "input", "bool", 1.0)
    assert _parse_address("di:7") == _Point("di", 7, "input", "bool", 1.0)
    for bad in ("hr:", "hrx", "hr:x", "holding:0"):
        with pytest.raises(ValueError, match="unsupported modbus address"):
            _parse_address(bad)


def test_parse_address_reads_qualifiers_in_any_order() -> None:
    """Direction, type and scale may come in any order and case; empty segments are omitted."""
    expected = _Point("hr", 3, "output", "float32", 0.5)
    assert _parse_address("hr:3:output:float32:0.5") == expected
    assert _parse_address("hr:3:0.5:FLOAT32:OUTPUT") == expected
    assert _parse_address("coil:1:OUTPUT") == _Point("coil", 1, "output", "bool", 1.0)
    assert _parse_address("hr:3:input::") == _Point("hr", 3, "input", "int16", 1.0)
    assert _parse_address("coil:3:input:bool") == _Point("coil", 3, "input", "bool", 1.0)
    assert _parse_address("coil:3:output:auto") == _Point("coil", 3, "output", "bool", 1.0)
    assert _parse_address("coil:3:output:auto:1") == _Point("coil", 3, "output", "bool", 1.0)
    assert _parse_address("hr:3:input:AUTO:1") == _Point("hr", 3, "input", "int16", 1.0)


@pytest.mark.parametrize(
    ("address", "match"),
    [
        ("hr:3:sideways", "unrecognized qualifier"),
        ("hr:3:int16:uint16", "sets the type more than once"),
        ("hr:3:2:3", "sets the scale more than once"),
        ("hr:3:0", "non-zero"),
        ("hr:3:inf", "non-zero"),
        ("coil:3:int16", "a bit"),
        ("coil:3:0.1", "a bit"),
        ("hr:3:bool", "a register"),
    ],
)
def test_parse_address_rejects_bad_qualifiers(address: str, match: str) -> None:
    """An unknown, repeated or mismatched qualifier is rejected with its reason."""
    with pytest.raises(ValueError, match=match):
        _parse_address(address)


@pytest.mark.parametrize("space", ["ir", "di"])
def test_parse_address_rejects_output_on_read_only_spaces(space: str) -> None:
    """`ir`/`di` have no write function code on the wire, so `:output` is rejected."""
    with pytest.raises(ValueError, match="no write function code"):
        _parse_address(f"{space}:0:output")


def test_start_is_idempotent_and_stop_safe() -> None:
    """A client stack starts once and stops cleanly, even called twice."""
    stack = ModbusStack(
        IpMedium("client", "127.0.0.1", 1), ProcessMemoryBackend(ProcessMemory()), {}
    )
    stack.start()
    assert stack.is_running
    stack.start()  # idempotent
    stack.stop()
    assert not stack.is_running
    stack.stop()  # safe when stopped


def _free_port() -> int:
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 0))
        return int(probe.getsockname()[1])


def _wait_until(predicate: Callable[[], bool], timeout: float = 5.0) -> bool:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return True
        time.sleep(0.02)
    return False


class _FailingServer:
    """A `_BackgroundServer` double whose `start()` always raises."""

    instances: ClassVar[list["_FailingServer"]] = []

    def __init__(self, context: object, medium: object, identity: object) -> None:
        self.stopped = False
        _FailingServer.instances.append(self)

    def start(self) -> None:
        raise RuntimeError("boom")

    def stop(self) -> None:
        self.stopped = True


def test_start_server_stops_partial_server_when_start_fails(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """A `_BackgroundServer.start()` failure releases the partially-started server.

    Regression test: `self._server` used to be assigned before `start()` was
    called, so a failure left a dangling reference to a server whose thread
    could still be alive; a retry then built a second `_BackgroundServer`
    without ever stopping the first, leaking its thread/socket. Now the
    partial server's own `stop()` is called before the exception propagates.
    """
    _FailingServer.instances = []
    monkeypatch.setattr("runner.protocols.modbus._BackgroundServer", _FailingServer)
    stack = ModbusStack(
        IpMedium("server", "127.0.0.1", 1), ProcessMemoryBackend(ProcessMemory()), {}
    )

    with pytest.raises(RuntimeError, match="boom"):
        stack.start()

    assert not stack.is_running
    assert len(_FailingServer.instances) == 1
    assert _FailingServer.instances[0].stopped


def test_server_publishes_to_client() -> None:
    """A server publishes the node's signals; a client reads them into its table.

    Exercises the real pymodbus wire over a loopback port: all four address
    spaces (holding/input register, coil, discrete input) flow from the
    server's backend to the client's backend.
    """
    port = _free_port()
    signals = {
        "level": "hr:0:float32",
        "count": "hr:2",
        "run": "coil:0",
        "setpoint": "ir:0:int32:0.01",
        "alarm": "di:0",
    }

    server_memory = ProcessMemory()
    server_memory.write("level", 4.2)
    server_memory.write("count", -7)
    server_memory.write("run", True)
    server_memory.write("setpoint", 7.5)
    server_memory.write("alarm", True)
    server = ModbusStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(server_memory),
        signals,
        interval=0.05,
    )

    client_memory = ProcessMemory()
    client = ModbusStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(client_memory),
        signals,
        interval=0.05,
    )

    server.start()
    client.start()
    try:
        backend = ProcessMemoryBackend(client_memory)
        assert _wait_until(
            lambda: (
                {"level", "count", "run", "setpoint", "alarm"} <= client_memory.snapshot().keys()
            )
        )
        assert backend.read_point(PointRef("level", "real")) == pytest.approx(4.2, abs=1e-3)
        assert backend.read_point(PointRef("count", "int")) == -7
        assert backend.read_point(PointRef("run", "bool")) is True
        assert backend.read_point(PointRef("setpoint", "real")) == pytest.approx(7.5, abs=1e-3)
        assert backend.read_point(PointRef("alarm", "bool")) is True
    finally:
        client.stop()
        server.stop()
    assert not client.is_running
    assert not server.is_running


def test_client_retries_soon_after_a_refused_connection() -> None:
    """A client refused by its server reads it as soon as it listens, not an interval later.

    Nodes start their stacks together at the scenario's start instant, so a
    client may dial a server a moment before it listens.
    """
    port = _free_port()
    server_memory = ProcessMemory()
    server_memory.write("level", 4.2)
    server = ModbusStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(server_memory),
        {"level": "hr:0"},
        interval=0.05,
    )
    client_memory = ProcessMemory()
    client = ModbusStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(client_memory),
        {"level": "hr:0"},
        interval=30.0,
    )
    client.start()
    try:
        time.sleep(0.2)  # its first connects are refused
        assert "level" not in client_memory.snapshot()
        server.start()
        assert _wait_until(lambda: "level" in client_memory.snapshot(), timeout=1.0)
    finally:
        client.stop()
        server.stop()


def test_client_writes_output_points_to_server() -> None:
    """A client's `output` points are written to the server; both spaces round-trip.

    Exercises the real pymodbus wire in the write direction: an `output`
    holding register and an `output` coil flow from the client's backend to
    the server's, the opposite of an `input` point.
    """
    port = _free_port()
    signals = {"setpoint": "hr:0:output:float32", "run_cmd": "coil:0:output"}

    server_memory = ProcessMemory()
    server = ModbusStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(server_memory),
        signals,
        interval=0.05,
    )

    client_memory = ProcessMemory()
    client_memory.write("setpoint", 12.5)
    client_memory.write("run_cmd", True)
    client = ModbusStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(client_memory),
        signals,
        interval=0.05,
    )

    server.start()
    client.start()
    try:
        assert _wait_until(
            lambda: (
                server_memory.get("setpoint") == pytest.approx(12.5, abs=1e-3)
                and server_memory.get("run_cmd") is True
            )
        )
    finally:
        client.stop()
        server.stop()


def test_server_syncs_a_float_at_the_top_of_each_register_space() -> None:
    """A float at the highest hr and ir offset syncs whole from the very first cycle."""
    memory = ProcessMemory()
    memory.write("level", 4.5)
    stack = ModbusStack(
        IpMedium("server", "127.0.0.1", _free_port()),
        ProcessMemoryBackend(memory),
        {"level": "ir:0:float32", "setpoint": "hr:0:output:float32"},
        interval=3600.0,
    )
    stack.start()
    try:
        stack._sync()
        datastore = stack._datastore
        assert datastore is not None
        assert datastore.read("ir", 0, 2) == _f32(4.5)
        assert len(datastore.read("hr", 0, 2)) == 2
    finally:
        stack.stop()


def test_start_raises_when_the_server_cannot_listen() -> None:
    """A port already taken fails `start` instead of leaving a stack that serves nothing."""
    with socket.socket() as taken:
        taken.bind(("127.0.0.1", 0))
        taken.listen()
        port = int(taken.getsockname()[1])
        stack = ModbusStack(
            IpMedium("server", "127.0.0.1", port),
            ProcessMemoryBackend(ProcessMemory()),
            {"level": "hr:0"},
        )
        with pytest.raises(RuntimeError, match="failed to listen"):
            stack.start()
        assert not stack.is_running


class _Reply:
    """A successful pymodbus read reply carrying registers."""

    def __init__(self, registers: list[int]) -> None:
        self.registers = registers

    def isError(self) -> bool:  # noqa: N802 -- pymodbus's name
        return False


class _HalfDeadClient:
    """A Modbus client double: register 0 times out, register 4 is rejected, the rest answer."""

    def __init__(self) -> None:
        self.reads: list[int] = []

    def connect(self) -> bool:
        return True

    def read_holding_registers(self, offset: int, *, count: int, device_id: int) -> _Reply:
        del device_id
        self.reads.append(offset)
        if count != 2:
            raise AssertionError(f"one float per request expected, got count {count}")
        if offset == 0:
            raise ModbusIOException("No response received")
        if offset == 4:
            raise ModbusException("rejected")
        return _Reply(_f32(3.5))


def test_poll_abandons_the_cycle_when_the_remote_stops_answering() -> None:
    """A timed-out point ends the cycle and reports False, so the worker retries soon."""
    memory = ProcessMemory()
    stack = ModbusStack(
        IpMedium("client", "127.0.0.1", 502),
        ProcessMemoryBackend(memory),
        {"dead": "hr:0:float32", "alive": "hr:3:float32"},
    )
    client = _HalfDeadClient()
    stack._client = client
    assert stack._poll() is False
    assert client.reads == [0]
    assert "alive" not in memory.snapshot()


def test_poll_skips_a_rejected_point_and_reads_the_rest() -> None:
    """A point failing with a non-I/O error is skipped; the points after it are still read."""
    memory = ProcessMemory()
    stack = ModbusStack(
        IpMedium("client", "127.0.0.1", 502),
        ProcessMemoryBackend(memory),
        {"bad": "hr:4:float32", "alive": "hr:7:float32"},
    )
    stack._client = _HalfDeadClient()
    assert stack._poll() is True
    assert "bad" not in memory.snapshot()
    assert memory.get("alive") == pytest.approx(3.5)


class _IdleWorker:
    """A `PeriodicThread` double that never runs its callback."""

    def __init__(self, interval: float, callback: Callable[[], bool | None]) -> None:
        del interval, callback

    def start(self) -> None:
        """Do nothing."""

    def stop(self) -> None:
        """Do nothing."""


def test_poll_against_a_silent_peer_costs_one_timeout(monkeypatch: pytest.MonkeyPatch) -> None:
    """A peer that accepts but never answers bounds the cycle to one request timeout.

    Without retries=0 and the early abandon, two points cost 2 x 4 timeouts.
    """
    monkeypatch.setattr("runner.protocols.modbus.PeriodicThread", _IdleWorker)
    with socket.socket() as silent:
        silent.bind(("127.0.0.1", 0))
        silent.listen()
        port = int(silent.getsockname()[1])
        stack = ModbusStack(
            IpMedium("client", "127.0.0.1", port),
            ProcessMemoryBackend(ProcessMemory()),
            {"a": "hr:0", "b": "hr:5"},
            timeout=0.3,
        )
        stack.start()
        try:
            began = time.monotonic()
            assert stack._poll() is False
            assert time.monotonic() - began < 0.9
        finally:
            stack.stop()


def test_parse_address_rejects_a_point_past_the_address_space() -> None:
    """A point must end within the 16-bit space: a 32-bit value needs two registers, a bit one."""
    assert _parse_address("hr:65535").offset == 65535
    assert _parse_address("hr:65534:float32").offset == 65534
    assert _parse_address("coil:65535").offset == 65535
    for bad in ("hr:65535:float32", "ir:65535:int32", "hr:65536", "coil:65536", "di:70000"):
        with pytest.raises(ValueError, match="past the last address"):
            _parse_address(bad)


def test_stack_rejects_overlapping_points() -> None:
    """Two points of one binding may not share a register or bit of the same space."""
    backend = ProcessMemoryBackend(ProcessMemory())
    medium = IpMedium("server", "127.0.0.1", 1)
    with pytest.raises(ValueError, match="'a' \\(hr:0\\) and 'b' \\(hr:1\\) overlap"):
        ModbusStack(medium, backend, {"a": "hr:0:float32", "b": "hr:1:output"})
    with pytest.raises(ValueError, match="overlap"):
        ModbusStack(medium, backend, {"a": "coil:3", "b": "coil:3:output"})
    # Distinct spaces and adjacent ranges do not overlap.
    ModbusStack(
        medium,
        backend,
        {"a": "hr:0:int32", "b": "hr:2", "f": "hr:3", "c": "ir:1", "d": "coil:0", "e": "di:0"},
    )


def test_datastore_serves_exactly_the_mapped_extents() -> None:
    """Reads and writes inside a space's extent succeed; past it, or in an unmapped space, 02."""
    store = _Datastore({"hr": 6, "ir": 0, "coil": 3, "di": 0})

    async def exercise() -> None:
        assert await store.async_getValues(0, 3, 0, 6) == [0] * 6
        assert await store.async_getValues(9, 3, 5, 2) == ExcCodes.ILLEGAL_ADDRESS
        assert await store.async_getValues(0, 4, 0, 1) == ExcCodes.ILLEGAL_ADDRESS
        assert await store.async_getValues(0, 1, 2, 1) == [False]
        assert await store.async_getValues(0, 1, 3, 1) == ExcCodes.ILLEGAL_ADDRESS
        assert await store.async_getValues(0, 24, 0, 1) == ExcCodes.ILLEGAL_FUNCTION
        assert await store.async_setValues(0, 16, 4, [1, 2]) is None
        assert await store.async_setValues(0, 16, 5, [1, 2]) == ExcCodes.ILLEGAL_ADDRESS
        assert await store.async_setValues(0, 24, 0, [1]) == ExcCodes.ILLEGAL_FUNCTION

    asyncio.run(exercise())
    assert store.read("hr", 4, 2) == [1, 2]
    assert store.device_ids() == [0]


def test_datastore_replace_keeps_a_concurrent_write() -> None:
    """`replace` writes only over the expected cells, so a client write in between survives."""
    store = _Datastore({"hr": 2, "ir": 0, "coil": 0, "di": 0})
    assert store.replace("hr", 0, [0, 0], [1, 1])
    store.write("hr", 0, [7, 7])
    assert not store.replace("hr", 0, [1, 1], [2, 2])
    assert store.read("hr", 0, 2) == [7, 7]


def test_server_output_point_is_shadowed_both_ways() -> None:
    """An output point shows the backend's value on the wire until a client writes it.

    The backend value is published at start and on each backend change; a
    client write wins and reaches the backend; an unchanged pair is left alone.
    """
    memory = ProcessMemory()
    memory.write("setpoint", 3.5)
    memory.write("run", True)
    stack = ModbusStack(
        IpMedium("server", "127.0.0.1", _free_port()),
        ProcessMemoryBackend(memory),
        {"setpoint": "hr:4:output:float32", "run": "coil:2:output"},
        interval=3600.0,
    )
    stack.start()
    try:
        store = stack._datastore
        assert store is not None
        assert store.read("hr", 4, 2) == _f32(3.5)
        assert store.read("coil", 2, 1) == [True]

        memory.write("setpoint", 7.0)
        stack._sync()
        assert store.read("hr", 4, 2) == _f32(7.0)

        store.write("hr", 4, _f32(9.0))  # a client's write
        store.write("coil", 2, [False])
        stack._sync()
        assert memory.get("setpoint") == pytest.approx(9.0)
        assert memory.get("run") is False

        stack._sync()  # nothing changed on either side
        assert store.read("hr", 4, 2) == _f32(9.0)
        assert memory.get("setpoint") == pytest.approx(9.0)
    finally:
        stack.stop()


def _mbap(pdu: bytes, *, tid: int = 0x1234, pid: int = 0, unit: int = 1) -> bytes:
    """Frame a PDU in a Modbus TCP MBAP header."""
    return struct.pack(">HHHB", tid, pid, len(pdu) + 1, unit) + pdu


def _exchange(port: int, frame: bytes) -> bytes | None:
    """Send one raw frame and return the reply, or None if the server stays silent."""
    with socket.create_connection(("127.0.0.1", port), timeout=2) as sock:
        sock.sendall(frame)
        sock.settimeout(0.5)
        try:
            return sock.recv(260)
        except TimeoutError:
            return None


@pytest.fixture
def raw_server() -> Iterator[int]:
    """Serve hr 0..5 (two floats with a gap), coils 0..2, nothing else; yield the port."""
    port = _free_port()
    stack = ModbusStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(ProcessMemory()),
        {"level": "hr:0:float32", "setpoint": "hr:4:output:float32", "run": "coil:2:output"},
        interval=3600.0,
    )
    stack.start()
    try:
        yield port
    finally:
        stack.stop()


@pytest.mark.parametrize(
    ("pdu", "reply_pdu"),
    [
        # FC3 over the whole map, the unmapped gap reading as zero.
        (bytes.fromhex("03 0000 0006"), bytes.fromhex("03 0c") + bytes(12)),
        # Past the holding-register extent, and into an unmapped space: 02.
        (bytes.fromhex("03 0005 0002"), bytes.fromhex("83 02")),
        (bytes.fromhex("04 0000 0001"), bytes.fromhex("84 02")),
        (bytes.fromhex("01 0003 0001"), bytes.fromhex("81 02")),
        (bytes.fromhex("10 0005 0002 04 0000 0000"), bytes.fromhex("90 02")),
        # A zero count and an FC5 value other than 0x0000/0xFF00: 03.
        (bytes.fromhex("03 0000 0000"), bytes.fromhex("83 03")),
        (bytes.fromhex("05 0002 1234"), bytes.fromhex("85 03")),
        # An unknown function code and the serial-line-only ones: 01.
        (bytes.fromhex("41 0000"), bytes.fromhex("c1 01")),
        (bytes.fromhex("07"), bytes.fromhex("87 01")),
        (bytes.fromhex("08 0000 abcd"), bytes.fromhex("88 01")),
        (bytes.fromhex("0b"), bytes.fromhex("8b 01")),
        (bytes.fromhex("0c"), bytes.fromhex("8c 01")),
        (bytes.fromhex("11"), bytes.fromhex("91 01")),
    ],
)
def test_server_answers_raw_requests_like_a_device(
    raw_server: int, pdu: bytes, reply_pdu: bytes
) -> None:
    """Each raw request gets the reply or exception a real device sends, with its transaction id."""
    assert _exchange(raw_server, _mbap(pdu)) == _mbap(reply_pdu)


def test_server_answers_any_unit_id(raw_server: int) -> None:
    """The server answers whatever unit id a request carries, as most TCP devices do."""
    reply = _exchange(raw_server, _mbap(bytes.fromhex("01 0002 0001"), unit=0x55))
    assert reply == _mbap(bytes.fromhex("01 01 00"), unit=0x55)


def test_server_drops_a_frame_with_a_nonzero_protocol_id(raw_server: int) -> None:
    """An MBAP protocol identifier other than 0 is not Modbus: no reply at all."""
    assert _exchange(raw_server, _mbap(bytes.fromhex("03 0000 0002"), pid=1)) is None


def test_read_spans_group_contiguous_inputs_per_space() -> None:
    """Touching input points of one space share a request; a gap, a space or the limit splits."""
    points = {
        "a": _point("hr:0"),
        "b": _point("hr:1:float32"),
        "c": _point("hr:3"),
        "gap": _point("hr:10"),
        "out": _point("hr:4:output"),
        "bit": _point("coil:0"),
        "bit2": _point("coil:1"),
    }
    spans = [(s.space, s.offset, s.count, [n for n, _ in s.members]) for s in _read_spans(points)]
    assert spans == [
        ("coil", 0, 2, ["bit", "bit2"]),
        ("hr", 0, 4, ["a", "b", "c"]),
        ("hr", 10, 1, ["gap"]),
    ]
    many = {f"r{i}": _point(f"hr:{i}") for i in range(130)}
    assert [(s.offset, s.count) for s in _read_spans(many)] == [(0, 125), (125, 5)]


class _RecordingClient:
    """A Modbus client double recording every request; reads answer zeros, writes succeed."""

    def __init__(self) -> None:
        self.requests: list[tuple[str, int, object]] = []

    def connect(self) -> bool:
        return True

    def read_holding_registers(self, offset: int, *, count: int, device_id: int) -> _Reply:
        del device_id
        self.requests.append(("read_hr", offset, count))
        return _Reply([0] * count)

    def write_register(self, offset: int, value: int, *, device_id: int) -> _Reply:
        del device_id
        self.requests.append(("fc6", offset, value))
        return _Reply([])

    def write_registers(self, offset: int, values: list[int], *, device_id: int) -> _Reply:
        del device_id
        self.requests.append(("fc16", offset, list(values)))
        return _Reply([])

    def write_coil(self, offset: int, value: bool, *, device_id: int) -> _Reply:
        del device_id
        self.requests.append(("fc5", offset, value))
        return _Reply([])


def test_client_reads_in_blocks_and_writes_only_changes() -> None:
    """One read per block; FC6 for a register, FC16 for two, FC5 for a coil, each only on change."""
    memory = ProcessMemory()
    memory.write("speed", 1200)
    memory.write("limit", 2.5)
    memory.write("run", True)
    stack = ModbusStack(
        IpMedium("client", "127.0.0.1", 502),
        ProcessMemoryBackend(memory),
        {
            "level": "hr:0",
            "flow": "hr:1:float32",
            "speed": "hr:10:output",
            "limit": "hr:12:output:float32",
            "run": "coil:0:output",
        },
    )
    client = _RecordingClient()
    stack._client = client
    assert stack._poll() is True
    assert client.requests == [
        ("read_hr", 0, 3),
        ("fc6", 10, 1200),
        ("fc16", 12, _f32(2.5)),
        ("fc5", 0, True),
    ]
    client.requests.clear()
    assert stack._poll() is True
    assert client.requests == [("read_hr", 0, 3)]
    memory.write("speed", 1300)
    stack._poll()
    assert client.requests[-1] == ("fc6", 10, 1300)


def test_client_writes_every_output_again_after_losing_the_remote() -> None:
    """A cycle the remote does not answer forgets what was written, so the next one rewrites all."""
    memory = ProcessMemory()
    memory.write("speed", 5)
    stack = ModbusStack(
        IpMedium("client", "127.0.0.1", 502),
        ProcessMemoryBackend(memory),
        {"level": "hr:0", "speed": "hr:10:output"},
    )
    client = _RecordingClient()
    stack._client = client
    stack._poll()
    assert ("fc6", 10, 5) in client.requests

    def silent(offset: int, *, count: int, device_id: int) -> _Reply:
        raise ModbusIOException("No response received")

    client.read_holding_registers = silent  # type: ignore[method-assign]
    assert stack._poll() is False
    client.read_holding_registers = _RecordingClient.read_holding_registers.__get__(client)  # type: ignore[method-assign]
    client.requests.clear()
    stack._poll()
    assert client.requests == [("read_hr", 0, 1), ("fc6", 10, 5)]


def test_server_saturates_an_out_of_range_value_and_logs_once(
    caplog: pytest.LogCaptureFixture,
) -> None:
    """A backend value past an int16 register saturates on the wire, with one warning per streak."""
    caplog.set_level(logging.INFO, logger="runner.protocols.modbus")
    memory = ProcessMemory()
    memory.write("level", 50000)
    stack = ModbusStack(
        IpMedium("server", "127.0.0.1", _free_port()),
        ProcessMemoryBackend(memory),
        {"level": "hr:0"},
        interval=3600.0,
    )
    stack.start()
    try:
        stack._sync()
        stack._sync()
        store = stack._datastore
        assert store is not None
        assert store.read("hr", 0, 1) == [32767]
        assert [r.message for r in caplog.records].count(
            "modbus value saturated to its register type"
        ) == 1
        memory.write("level", 12)
        stack._sync()
        assert store.read("hr", 0, 1) == [12]
        assert "modbus value back in range" in [r.message for r in caplog.records]
    finally:
        stack.stop()


def test_server_answers_read_device_identification_with_its_identity() -> None:
    """FC43/14 returns the configured Basic and Regular objects, never the library's name."""
    port = _free_port()
    stack = ModbusStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(ProcessMemory()),
        {"level": "hr:0"},
        interval=3600.0,
        identity=DeviceIdentity("Acme Controls", "AC-500", "2.3", product_name="Pump Skid RTU"),
    )
    stack.start()
    try:
        from pymodbus.client import ModbusTcpClient

        client = ModbusTcpClient("127.0.0.1", port=port)
        assert client.connect()
        try:
            basic = client.read_device_information(read_code=1, object_id=0)
            regular = client.read_device_information(read_code=2, object_id=0)
            server_id = client.report_device_id()
        finally:
            client.close()
        assert basic.information == {0: b"Acme Controls", 1: b"AC-500", 2: b"2.3"}
        assert regular.information[4] == b"Pump Skid RTU"
        # FC17 Report Server ID is serial-line only: a TCP server refuses it
        assert server_id.isError() and server_id.exception_code == 1
    finally:
        stack.stop()
