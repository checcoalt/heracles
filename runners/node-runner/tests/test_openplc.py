"""Tests for the OpenPLC bridge: located variables, the image-table backend, the plugin."""

from __future__ import annotations

import json
import math
import socket
import struct
import threading
import time
from collections.abc import Callable
from pathlib import Path

import pytest
from pymodbus.client import ModbusTcpClient

from conftest import FakeFront
from runner.node import NodeError, NodeRuntime, _bus_io
from runner.openplc import (
    Bridge,
    BufferAccessTable,
    IecAddress,
    NativeImageReader,
    OpenPLCBackend,
    OpenPLCError,
    native_modbus_signals,
    parse_address,
)
from runner.protocols.backend import PointRef
from runner.protocols.goose import GooseIcdStack, GooseStack
from runner.runtimes.stepper import IdleStepper
from runner.spec import SpecError, load

_LOGGING_JSON = {"level": "info", "format": "text", "io_snapshot_interval_ms": 1000}
#: A valid field-bus block, required by every well-shaped spec fixture below.
_BUS_JSON = {"exchange_timeout_ms": 5000}


class FakeTable:
    """An image table holding raw values by address, failing on a chosen one."""

    def __init__(self) -> None:
        """Start with every variable at zero."""
        self.raw: dict[IecAddress, int] = {}
        self.refuse: IecAddress | None = None

    def read(self, address: IecAddress) -> int:
        """Return the raw value, or refuse the chosen address."""
        if address == self.refuse:
            raise OpenPLCError("refused")
        return self.raw.get(address, 0)

    def write(self, address: IecAddress, raw: int) -> None:
        """Store the raw value, or refuse the chosen address."""
        if address == self.refuse:
            raise OpenPLCError("refused")
        self.raw[address] = raw


@pytest.mark.parametrize(
    ("text", "want"),
    [
        ("%IX0.0", IecAddress("I", "X", 0, 0, "BOOL")),
        ("%QX3.7:BOOL", IecAddress("Q", "X", 3, 7, "BOOL")),
        ("%MX1.2", IecAddress("M", "X", 1, 2, "BOOL")),
        ("%IB2", IecAddress("I", "B", 2, 0, "BYTE")),
        ("%QB0:SINT", IecAddress("Q", "B", 0, 0, "SINT")),
        ("%IW12", IecAddress("I", "W", 12, 0, "INT")),
        ("%MW1:UINT", IecAddress("M", "W", 1, 0, "UINT")),
        ("%QD0", IecAddress("Q", "D", 0, 0, "REAL")),
        ("%MD4:DINT", IecAddress("M", "D", 4, 0, "DINT")),
        ("%ML0", IecAddress("M", "L", 0, 0, "LREAL")),
        ("%IL3:ULINT", IecAddress("I", "L", 3, 0, "ULINT")),
    ],
)
def test_parse_address(text: str, want: IecAddress) -> None:
    """Every area and size parses, a bit with its bit, typed by its suffix or its default."""
    assert parse_address(text) == want


@pytest.mark.parametrize(
    "text",
    [
        "",
        "IW0",
        "%IX0",
        "%IX0.8",
        "%IW0.1",
        "%ZW0",
        "%IW-1",
        "%IW0 ",
        "%iw0",
        "%MB0",
        "%MD0:BOOL",
        "%IX0.0:INT",
        "%ID0:dint",
        "%ID0:TIME",
    ],
)
def test_parse_address_rejects(text: str) -> None:
    """Anything but a supported located variable, typed as its size holds, is refused."""
    with pytest.raises(OpenPLCError):
        parse_address(text)


def test_address_dtype_follows_its_type() -> None:
    """A bit is a bool, REAL and LREAL are reals, every other type an int."""
    assert parse_address("%IX0.0").dtype == "bool"
    assert parse_address("%IB0").dtype == "int"
    assert parse_address("%IW0").dtype == "int"
    assert parse_address("%ID0").dtype == "real"
    assert parse_address("%ID0:DINT").dtype == "int"
    assert parse_address("%IL0").dtype == "real"
    assert parse_address("%IL0:LWORD").dtype == "int"


@pytest.mark.parametrize(
    ("address", "value", "raw"),
    [
        ("%IB0", 200, 200),
        ("%IB0:SINT", -56, 200),
        ("%IB0:USINT", 255, 255),
        ("%IW0:UINT", 65535, 0xFFFF),
        ("%IW0:WORD", 4660, 0x1234),
        ("%ID0:DINT", -2, 0xFFFFFFFE),
        ("%ID0:UDINT", 4000000000, 4000000000),
        ("%ID0:DWORD", 7, 7),
        ("%IL0", 1.5, struct.unpack("<Q", struct.pack("<d", 1.5))[0]),
        ("%IL0:LINT", -1, 0xFFFFFFFFFFFFFFFF),
        ("%IL0:ULINT", 2**63, 2**63),
    ],
)
def test_backend_reads_each_type_from_its_raw_slot(
    address: str, value: float | int, raw: int
) -> None:
    """Each type lands in its slot as the runtime stores it and reads back as itself."""
    table = FakeTable()
    backend = OpenPLCBackend(table, {"x": address})
    backend.write_point(PointRef("x", "real" if isinstance(value, float) else "int"), value)
    assert table.raw[parse_address(address)] == raw
    assert backend.snapshot() == {"x": value}


@pytest.mark.parametrize(
    ("address", "value", "held"),
    [
        ("%IW0", 32768.0, 32767),
        ("%IW0", -40000.0, -32768),
        ("%IW0:UINT", -1.0, 0),
        ("%IB0:SINT", 300, 127),
        ("%IL0:LINT", 2**70, 2**63 - 1),
        ("%IL0:LINT", 2**63 - 1, 2**63 - 1),
        ("%IW0", math.inf, 32767),
        ("%IW0", math.nan, 0),
        ("%ID0", 1e39, math.inf),
        ("%ID0", -1e39, -math.inf),
    ],
)
def test_backend_stops_a_value_at_its_types_limit(address: str, value: float, held: float) -> None:
    """A value past the variable's type stops at its limit, as an analog module does."""
    backend = OpenPLCBackend(FakeTable(), {"x": address})
    backend.write_point(PointRef("x", "real" if isinstance(value, float) else "int"), value)
    assert backend.snapshot() == {"x": held}


@pytest.mark.parametrize("held", [math.inf, math.nan])
def test_backend_reads_a_real_no_integer_holds_as_it_is(held: float) -> None:
    """An integer point over a REAL holding infinity or NaN leaves the fitting to its stack."""
    backend = OpenPLCBackend(FakeTable(), {"level": "%MD0"})
    backend.write_point(PointRef("level"), held)
    assert backend.read_point(PointRef("level", "int")) == pytest.approx(held, nan_ok=True)


def test_backend_logs_a_value_past_its_type_once(caplog: pytest.LogCaptureFixture) -> None:
    """The warning comes when the value leaves the range, and one line when it is back."""
    backend = OpenPLCBackend(FakeTable(), {"level": "%IW0"})
    with caplog.at_level("INFO", logger="runner"):
        for value in (1.0, 40000.0, 50000.0, 2.0):
            backend.write_point(PointRef("level"), value)
    assert [r.getMessage() for r in caplog.records] == [
        "openplc point failed",
        "openplc point recovered",
    ]
    assert caplog.records[0].__dict__["point"] == "level"
    assert caplog.records[0].__dict__["error"] == "value past the limits of INT"


def test_backend_round_trips_every_type() -> None:
    """A write lands in the image table raw and reads back typed."""
    table = FakeTable()
    backend = OpenPLCBackend(table, {"level": "%ID0", "count": "%IW1", "pump": "%QX0.1"})
    backend.write_point(PointRef("level", "real"), 7.5)
    backend.write_point(PointRef("count", "int"), -3)
    backend.write_point(PointRef("pump", "bool"), True)
    assert table.raw[parse_address("%ID0")] == struct.unpack("<I", struct.pack("<f", 7.5))[0]
    assert table.raw[parse_address("%IW1")] == 0xFFFD
    assert table.raw[parse_address("%QX0.1")] == 1
    assert backend.read_point(PointRef("level", "real")) == 7.5
    assert backend.read_point(PointRef("count", "int")) == -3
    assert backend.read_point(PointRef("pump", "bool")) is True


def test_backend_coerces_across_types() -> None:
    """A value is coerced to the variable's type in and to the reader's type out.

    The field bus moves every point as a real: a bool variable fed 1.0 holds
    TRUE and publishes 1.0; a word fed 2.9 holds 2.
    """
    table = FakeTable()
    backend = OpenPLCBackend(table, {"pump": "%QX0.0", "count": "%IW0"})
    backend.write_point(PointRef("pump", "real"), 1.0)
    backend.write_point(PointRef("count", "real"), 2.9)
    assert backend.read_point(PointRef("pump", "real")) == 1.0
    assert backend.read_point(PointRef("count", "real")) == 2.0


def test_backend_absent_point_reads_zero_and_drops_writes() -> None:
    """A name outside the map behaves as an absent point of process memory."""
    table = FakeTable()
    backend = OpenPLCBackend(table, {})
    backend.write_point(PointRef("ghost", "real"), 9.0)
    assert table.raw == {}
    assert backend.read_point(PointRef("ghost", "real")) == 0.0
    assert backend.read_point(PointRef("ghost", "bool")) is False


def test_backend_snapshot_reads_every_mapped_variable() -> None:
    """The snapshot carries every mapped variable in its own type."""
    table = FakeTable()
    backend = OpenPLCBackend(table, {"level": "%ID0", "pump": "%QX0.0"})
    backend.write_point(PointRef("level"), 3.25)
    assert backend.snapshot() == {"level": 3.25, "pump": False}


def test_backend_rejects_a_bad_address_up_front() -> None:
    """A malformed map fails when the backend is built, not at the first read."""
    with pytest.raises(OpenPLCError, match="%IX0"):
        OpenPLCBackend(FakeTable(), {"pump": "%IX0"})


def test_backend_propagates_a_refused_access() -> None:
    """A read or write the runtime refuses is an error, not a silent zero."""
    table = FakeTable()
    table.refuse = parse_address("%IW0")
    backend = OpenPLCBackend(table, {"count": "%IW0"})
    with pytest.raises(OpenPLCError, match="refused"):
        backend.read_point(PointRef("count", "int"))
    with pytest.raises(OpenPLCError, match="refused"):
        backend.write_point(PointRef("count", "int"), 1)


class FakeAccess:
    """A stand-in for the runtime's SafeBufferAccess: one method per kind and area."""

    def __init__(self) -> None:
        """Record every call."""
        self.calls: list[tuple[str, tuple[object, ...]]] = []
        self.fail = False
        self.runtime_args = "runtime args"

    def __getattr__(self, name: str) -> Callable[..., tuple[object, str]]:
        """Return a recording accessor method named like SafeBufferAccess's."""

        def method(*args: object) -> tuple[object, str]:
            self.calls.append((name, args))
            if self.fail:
                return (False, "Buffer pointer is NULL")
            return (True, "Success")

        return method


class FakeReader(NativeImageReader):
    """A reader that needs no compiled library: it answers with the address it was asked for."""

    def __init__(self) -> None:
        """Load nothing."""

    def read(self, args: object, address: IecAddress) -> int:
        """Return the address's index, once handed the runtime's own arguments."""
        assert args == "runtime args"
        return address.index


def test_buffer_access_table_reads_natively_and_writes_through_the_accessor() -> None:
    """A read goes to the native reader; a write reaches write_<kind>_<area>."""
    access = FakeAccess()
    table = BufferAccessTable(access, FakeReader())
    assert table.read(parse_address("%QW3")) == 3
    table.write(parse_address("%MD4"), 77)
    table.write(parse_address("%IX0.5"), 1)
    table.write(parse_address("%ML1:LINT"), 9)
    assert access.calls == [
        ("write_dint_memory", (4, 77)),
        ("write_bool_input", (0, 5, True)),
        ("write_lint_memory", (1, 9)),
    ]


def test_buffer_access_table_raises_on_a_refused_write() -> None:
    """A refused write names the address and the runtime's own message."""
    access = FakeAccess()
    access.fail = True
    with pytest.raises(OpenPLCError, match=r"write %QX1.2: Buffer pointer is NULL"):
        BufferAccessTable(access, FakeReader()).write(parse_address("%QX1.2"), 1)


def _openplc_spec(**overrides: object) -> dict[str, object]:
    block: dict[str, object] = {
        "io": {"level": "%ID0", "pump": "%QX0.0"},
        "inputs": [],
        "outputs": [],
        "step_ms": 10,
    }
    block.update(overrides)
    return {
        "name": "plc",
        "openplc": block,
        "logging": _LOGGING_JSON,
        "bus": _BUS_JSON,
    }


def test_openplc_node_steps_idle_and_syncs_its_declared_signals() -> None:
    """An openplc node's step only sets the cycle; its bus I/O is its own block's."""
    spec = load(json.dumps(_openplc_spec(inputs=["level"], outputs=["pump"], step_ms=50)))
    stepper = IdleStepper(50)
    stepper.step()
    stepper.close()
    assert stepper.dt == 0.05
    assert _bus_io(spec) == (("level",), ("pump",))


def test_runtime_backend_goes_with_openplc_only() -> None:
    """An openplc node needs the PLC's table; any other node runs over its own memory."""
    with pytest.raises(NodeError, match="inside the OpenPLC runtime"):
        NodeRuntime(load(json.dumps(_openplc_spec())))
    controller = {
        "name": "plc",
        "controller": {"script": "def scan(io, dt):\n    pass\n", "step_ms": 10},
        "logging": _LOGGING_JSON,
        "bus": _BUS_JSON,
    }
    with pytest.raises(NodeError, match="inside the OpenPLC runtime"):
        NodeRuntime(load(json.dumps(controller)), OpenPLCBackend(FakeTable(), {}))


def test_openplc_node_assembles_goose_stacks_over_the_image_table() -> None:
    """A compiled openplc spec with GOOSE bindings runs the very stacks a controller runs."""
    data = _openplc_spec()
    gocb = {"iface": "eth1", "dst_mac": "01:0c:cd:01:00:01", "appid": "0x1000"}
    data["protocols"] = [
        {
            "protocol": "goose",
            "role": "subscriber",
            "config": {**gocb, "gocbref": "P/LLN0$GO$g", "dataset_ref": "P/LLN0$ds"},
            "signals": {"level": "goose:0:real"},
        },
        {
            "protocol": "goose_icd",
            "role": "publisher",
            "config": {"iface": "eth1", "model_config": "/heracles/goose_icd-1.cfg"},
            "signals": {"pump": "goose_icd:simpleIOGenericIO/GGIO1.SPCSO1.stVal"},
        },
    ]
    runtime = NodeRuntime(load(json.dumps(data)), OpenPLCBackend(FakeTable(), {"level": "%ID0"}))
    assert [type(stack) for stack in runtime._stacks] == [GooseStack, GooseIcdStack]


def _write_spec(tmp_path: Path, data: dict[str, object]) -> str:
    path = tmp_path / "spec.json"
    path.write_text(json.dumps(data))
    return str(path)


@pytest.mark.usefixtures("bus_front")
def test_bridge_starts_and_stops_a_fresh_runtime_each_time(tmp_path: Path) -> None:
    """Each start runs a new runtime on its own thread; stop ends it; both are idempotent."""
    bridge = Bridge(FakeTable(), _write_spec(tmp_path, _openplc_spec()))
    bridge.stop()  # safe before any start
    bridge.start()
    first = bridge._thread
    bridge.start()  # a no-op while running
    assert bridge._thread is first
    assert first is not None and first.is_alive()
    bridge.stop()
    assert not first.is_alive()
    bridge.start()
    assert bridge._thread is not first
    bridge.stop()


def test_bridge_refuses_a_spec_that_is_not_an_openplc_nodes(tmp_path: Path) -> None:
    """The plugin only runs an openplc node's spec."""
    controller: dict[str, object] = {
        "name": "plc",
        "controller": {"script": "def scan(io, dt):\n    pass\n", "step_ms": 10},
        "logging": _LOGGING_JSON,
        "bus": _BUS_JSON,
    }
    with pytest.raises(SpecError, match="not an openplc node's spec"):
        Bridge(FakeTable(), _write_spec(tmp_path, controller))


def test_bridge_logs_a_failed_runtime_instead_of_raising(
    tmp_path: Path, capsys: pytest.CaptureFixture[str], monkeypatch: pytest.MonkeyPatch
) -> None:
    """A runtime that cannot reach the field bus ends its thread with a log line.

    The bridge configures logging from the spec, as the runner does, so the
    line goes to stdout in the spec's format.
    """

    def unreachable(*_args: object, **_kwargs: object) -> socket.socket:
        raise OSError("no bus here")

    monkeypatch.setattr("runner.medium.dial_retry", unreachable)
    bridge = Bridge(FakeTable(), _write_spec(tmp_path, _openplc_spec(inputs=["level"])))
    with pytest.raises(OpenPLCError, match="no bus here"):
        bridge.start()
    assert bridge._thread is not None
    bridge._thread.join(timeout=5)
    assert 'msg="bridge failed" node=plc error="no bus here"' in capsys.readouterr().out
    bridge.stop()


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


@pytest.mark.usefixtures("bus_front")
def test_modbus_server_serves_the_plc_image_table(tmp_path: Path) -> None:
    """The runner's own Modbus server, run by the bridge, exposes the PLC's variables.

    A real Modbus client reads a REAL output and a BOOL output of the PLC and
    writes a REAL setpoint into its memory area, through the same stack a
    Python controller serves.
    """
    port = _free_port()
    table = FakeTable()
    data = _openplc_spec(io={"level": "%QD0", "pump": "%QX0.0", "setpoint": "%MD0"})
    data["protocols"] = [
        {
            "protocol": "modbus_tcp",
            "role": "server",
            "config": {"host": "127.0.0.1", "port": str(port)},
            "signals": {
                "level": "ir:0:float32",
                "pump": "di:0",
                "setpoint": "hr:0:output:float32",
            },
        }
    ]
    level = parse_address("%QD0")
    table.raw[level] = struct.unpack("<I", struct.pack("<f", 4.5))[0]
    table.raw[parse_address("%QX0.0")] = 1
    bridge = Bridge(table, _write_spec(tmp_path, data))
    bridge.start()
    client = ModbusTcpClient("127.0.0.1", port=port)
    try:

        def level_served() -> bool:
            if not client.connected and not client.connect():
                return False
            regs = client.read_input_registers(0, count=2)
            return not regs.isError() and regs.registers != [0, 0]

        assert _wait_until(level_served)
        regs = client.read_input_registers(0, count=2).registers
        assert struct.unpack(">f", struct.pack(">HH", *regs))[0] == 4.5
        assert client.read_discrete_inputs(0, count=1).bits[0] is True
        high, low = struct.unpack(">HH", struct.pack(">f", 6.25))
        client.write_registers(0, [high, low])
        setpoint = parse_address("%MD0")
        assert _wait_until(
            lambda: table.raw.get(setpoint) == struct.unpack("<I", struct.pack("<f", 6.25))[0]
        )
    finally:
        client.close()
        bridge.stop()


def test_bridge_syncs_the_field_bus_with_the_plc(tmp_path: Path, bus_front: FakeFront) -> None:
    """The plant's sensor reaches the PLC's input; the PLC's output reaches the bus.

    The same pull/step/push loop a Python controller runs, over the image
    table: ``level`` lands in %ID0 as a REAL, %QD0 is published as ``inflow``.
    """
    bus_front.values = {"level": 6.5, "inflow": 0.0}
    table = FakeTable()
    table.raw[parse_address("%QD0")] = struct.unpack("<I", struct.pack("<f", 2.0))[0]
    data = _openplc_spec(
        io={"level": "%ID0", "inflow": "%QD0"}, inputs=["level"], outputs=["inflow"]
    )
    bridge = Bridge(table, _write_spec(tmp_path, data))
    bridge.start()
    try:
        level = parse_address("%ID0")
        assert _wait_until(
            lambda: table.raw.get(level) == struct.unpack("<I", struct.pack("<f", 6.5))[0]
        )
        assert _wait_until(lambda: bus_front.received.get("inflow") == 2.0)
    finally:
        bridge.stop()


def test_bridge_holds_the_plc_until_the_start_instant(
    tmp_path: Path, fake_front: Callable[..., FakeFront], monkeypatch: pytest.MonkeyPatch
) -> None:
    """The runtime's start_loop returns only at the node's first step on the start grid.

    The PLC's scan starts right after it returns, so this is what puts the
    PLC on the scenario's timeline.
    """
    monkeypatch.setattr("runner.node._BUS_SOCKET", str(tmp_path / "bus.sock"))
    front = fake_front(hold=True)
    bridge = Bridge(FakeTable(), _write_spec(tmp_path, _openplc_spec()))
    returned: list[int] = []

    def start() -> None:
        bridge.start()
        returned.append(time.monotonic_ns())

    starter = threading.Thread(target=start, daemon=True)
    starter.start()
    try:
        assert _wait_until(lambda: front.waiting == ["plc"])
        time.sleep(0.1)
        assert returned == []  # still held: the backend has not set the start
        start_ns = time.monotonic_ns() + 200_000_000
        front.set_start(start_ns)
        starter.join(timeout=5)
        assert returned and start_ns <= returned[0] < start_ns + 50_000_000
    finally:
        bridge.stop()


def test_bridge_logs_an_unexpected_runtime_failure(
    tmp_path: Path, capsys: pytest.CaptureFixture[str], monkeypatch: pytest.MonkeyPatch
) -> None:
    """Any exception out of the runtime ends its thread with the structured line."""

    def broken(self: object, on_first_step: object = None) -> None:
        raise ZeroDivisionError("scan divided by zero")

    monkeypatch.setattr("runner.node.NodeRuntime.run", broken)
    bridge = Bridge(FakeTable(), _write_spec(tmp_path, _openplc_spec()))
    with pytest.raises(OpenPLCError, match="scan divided by zero"):
        bridge.start()
    assert bridge._thread is not None
    bridge._thread.join(timeout=5)
    assert 'msg="bridge failed" node=plc error="scan divided by zero"' in capsys.readouterr().out
    bridge.stop()


def test_native_modbus_signals_follow_openplc_v4_map() -> None:
    """Each served area lands where OpenPLC v4's modbus_slave plugin puts it, typed by IEC type.

    Bits pack 8 per byte; %QW, %MW and %MD share the holding registers at 0,
    1024 and 2048 (two registers per double word); writable spaces are outputs.
    """
    signals, unserved = native_modbus_signals(
        {
            "start": "%IX1.2",
            "pump": "%QX0.3",
            "level_raw": "%IW5",
            "flow": "%IW6:UINT",
            "speed": "%QW2",
            "setpoint": "%MW10",
            "total": "%MD3:DINT",
            "ratio": "%MD4",
            "counter": "%ML0",
            "level": "%ID0",
            "big": "%MW1024",
        }
    )
    assert signals == {
        "start": "di:10:input",
        "pump": "coil:3:output",
        "level_raw": "ir:5:input:int16",
        "flow": "ir:6:input:uint16",
        "speed": "hr:2:output:int16",
        "setpoint": "hr:1034:output:int16",
        "total": "hr:2054:output:int32",
        "ratio": "hr:2056:output:float32",
    }
    assert sorted(unserved) == ["big", "counter", "level"]


@pytest.mark.usefixtures("bus_front")
def test_bridge_serves_the_native_register_map(tmp_path: Path) -> None:
    """A Modbus server asking for OpenPLC's register map serves the PLC at its native addresses."""
    port = _free_port()
    table = FakeTable()
    data = _openplc_spec(io={"pump": "%QX0.1", "speed": "%QW3", "setpoint": "%MD0"})
    data["protocols"] = [
        {
            "protocol": "modbus_tcp",
            "role": "server",
            "config": {"host": "127.0.0.1", "port": str(port), "register_map": "openplc"},
            "signals": {},
        }
    ]
    table.raw[parse_address("%QX0.1")] = 1
    table.raw[parse_address("%QW3")] = 1500
    bridge = Bridge(table, _write_spec(tmp_path, data))
    bridge.start()
    client = ModbusTcpClient("127.0.0.1", port=port)
    try:

        def speed_served() -> bool:
            if not client.connected and not client.connect():
                return False
            regs = client.read_holding_registers(3, count=1)
            return not regs.isError() and regs.registers == [1500]

        assert _wait_until(speed_served)
        assert client.read_coils(0, count=2).bits[:2] == [False, True]
        high, low = struct.unpack(">HH", struct.pack(">f", 6.25))
        client.write_registers(2048, [high, low])
        setpoint = parse_address("%MD0")
        assert _wait_until(
            lambda: table.raw.get(setpoint) == struct.unpack("<I", struct.pack("<f", 6.25))[0]
        )
    finally:
        client.close()
        bridge.stop()
