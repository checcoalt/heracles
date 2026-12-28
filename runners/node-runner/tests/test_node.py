"""Tests for the node assembly: builders, and a controller served over Modbus."""

import json
import signal
import socket
import subprocess
import sys
import threading
import time
from collections.abc import Callable
from dataclasses import replace
from pathlib import Path

import pytest
from pymodbus.client import ModbusTcpClient

from conftest import FakeFront
from descriptors import bind, with_defaults
from runner.medium import BusError
from runner.node import (
    _HIL_DEVICE,
    NodeError,
    NodeRuntime,
    _build_bus,
    _build_hil_plant,
    _build_stack,
    _build_stepper,
    _bus_io,
    _ip_medium,
    _next_step,
)
from runner.process_memory import ProcessMemory
from runner.protocols.backend import PointRef, ProcessMemoryBackend
from runner.protocols.base import IpMedium, ProtocolStack
from runner.protocols.canopen_stack import CanopenStack
from runner.protocols.dnp3_stack import Dnp3Stack
from runner.protocols.ethernet_ip import EnipIdentity, EthernetIpStack
from runner.protocols.goose import GooseIcdStack, GooseStack, MmsIdentity
from runner.protocols.mms import MmsClientStack
from runner.protocols.modbus import DeviceIdentity, ModbusStack
from runner.protocols.opcua import OpcuaIdentity, OpcuaStack
from runner.runtimes.fmu import FmuPlant
from runner.runtimes.hil import HilPlant
from runner.runtimes.plant import PlantSim
from runner.runtimes.plc import PlcScan
from runner.runtimes.stepper import Stepper, StepperError
from runner.spec import Plant, ProtocolBinding, load

#: A valid logging block, required by every well-shaped spec fixture below.
_LOGGING_JSON = {"level": "info", "format": "text", "io_snapshot_interval_ms": 1000}
#: A valid field-bus block, required by every well-shaped spec fixture below.
_BUS_JSON = {"exchange_timeout_ms": 5000}

#: A controller spec with an empty scan, no bus signals and no protocols, used
#: by tests that only need a minimal but valid node.
_IDLE_JSON = {
    "name": "plc",
    "controller": {"script": "def scan(io, dt):\n    pass\n", "step_ms": 10},
    "logging": _LOGGING_JSON,
    "bus": _BUS_JSON,
}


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


def _controller_spec(port: int, *, value: float = 42.0) -> str:
    script = f"def scan(io, dt):\n    io.data.write('out', {value})\n"
    return json.dumps(
        {
            "name": "plc",
            "controller": {"script": script, "step_ms": 50},
            "protocols": [
                {
                    "protocol": "modbus_tcp",
                    "role": "server",
                    "config": with_defaults(
                        "modbus_tcp", "server", {"host": "127.0.0.1", "port": str(port)}
                    ),
                    "signals": {"out": "hr:0"},
                }
            ],
            "logging": _LOGGING_JSON,
            "bus": _BUS_JSON,
        }
    )


#: The constants of a plant script wired as `_plant_spec` wires it.
_WIRED = "SENSORS = ('level',)\nACTUATORS = ('inflow',)\n"


def _plant_spec(*, script: str = "", fmu: str = "", device: str = "") -> str:
    plant: dict[str, object] = {"sensors": ["level"], "actuators": ["inflow"], "step_ms": 100}
    if script:
        plant["script"] = script
    if fmu:
        plant["fmu"] = fmu
    if device:
        plant["device"] = device
        plant["handshake_timeout_ms"] = 5000
    spec = {
        "name": "tank",
        "plant": plant,
        "logging": _LOGGING_JSON,
        "bus": _BUS_JSON,
    }
    return json.dumps(spec)


_PLANT_SCRIPT = _WIRED + (
    "def initial():\n    return {'level': 0.0}\n\n"
    "def derivatives(state, inputs):\n    return {'level': inputs['inflow']}\n\n"
    "def outputs(state, inputs):\n    return {'level': state['level']}\n"
)


def test_build_stepper_for_controller_and_none_otherwise() -> None:
    """A controller builds a scan."""
    controller = load(_controller_spec(502))
    assert isinstance(_build_stepper(controller, ProcessMemory()), PlcScan)


def test_build_stepper_for_plant() -> None:
    """A plant with a physics script builds an integrator."""
    plant = load(_plant_spec(script=_PLANT_SCRIPT))
    assert isinstance(_build_stepper(plant, ProcessMemory()), PlantSim)


def test_build_stepper_for_fmu_plant(tank_fmu: Path) -> None:
    """A plant with an FMU source builds an FMU-backed integrator."""
    plant = load(_plant_spec(fmu=str(tank_fmu)))
    stepper = _build_stepper(plant, ProcessMemory())
    assert isinstance(stepper, FmuPlant)
    stepper.close()


def test_build_stepper_reports_a_bad_fmu_as_a_node_error() -> None:
    """An FMU that fails to load fails assembly as a NodeError, like a device."""
    plant = load(_plant_spec(fmu="/nonexistent/tank.fmu"))
    with pytest.raises(NodeError, match="failed to load FMU"):
        _build_stepper(plant, ProcessMemory())


class _ScriptedChannel:
    """A line channel answering from a scripted list, standing in for a board."""

    def __init__(self, replies: list[str]) -> None:
        self.replies = replies
        self.sent: list[str] = []
        self.closed = False

    def send(self, line: str) -> None:
        self.sent.append(line)

    def receive(self, timeout: float) -> str:
        del timeout
        return self.replies.pop(0) if self.replies else ""

    def close(self) -> None:
        self.closed = True


def test_build_hil_plant_composes_over_a_channel() -> None:
    """A device plant assembles into a HilPlant driving the given channel.

    This is the composition `_build_stepper` performs for a real board; only
    the serial port itself is substituted, so the wiring between the spec, the
    protocol, and the stepper is covered without hardware.
    """
    spec = load(_plant_spec(device="mcu-a"))
    channel = _ScriptedChannel(["I fw 1 sensors=level actuators=inflow"])
    assert isinstance(spec.block, Plant)
    stepper = _build_hil_plant(spec.block, ProcessMemory(), channel)
    assert isinstance(stepper, HilPlant)
    assert channel.sent == ["I\n"]


class _UnpluggedChannel(_ScriptedChannel):
    """A board whose serial line fails at the first write."""

    def __init__(self, _path: str = "") -> None:
        """Script no reply."""
        super().__init__([])

    def send(self, line: str) -> None:
        """Fail as pyserial does on a device that is gone."""
        raise OSError("write failed: device unplugged")


@pytest.mark.parametrize(
    ("channel", "error", "message"),
    [
        (_ScriptedChannel(["I fw 1 sensors=pressure actuators=inflow"]), StepperError, "pressure"),
        (_UnpluggedChannel(), OSError, "unplugged"),
    ],
    ids=["mismatched", "unplugged"],
)
def test_build_hil_plant_closes_the_channel_of_a_bad_board(
    channel: _ScriptedChannel, error: type[Exception], message: str
) -> None:
    """A board that is mismatched or fails in the handshake leaves no open channel."""
    spec = load(_plant_spec(device="mcu-a"))
    assert isinstance(spec.block, Plant)
    with pytest.raises(error, match=message):
        _build_hil_plant(spec.block, ProcessMemory(), channel)
    assert channel.closed


def test_build_stepper_reports_an_unplugged_board_as_a_node_error(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """A serial line that fails in the handshake fails assembly as a NodeError."""
    monkeypatch.setattr("runner.runtimes.hil.SerialChannel", _UnpluggedChannel)
    with pytest.raises(NodeError, match="unplugged"):
        _build_stepper(load(_plant_spec(device="mcu-a")), ProcessMemory())


@pytest.mark.parametrize(
    "spec_json",
    [
        _plant_spec(script="raise RuntimeError('boom')"),
        _plant_spec(
            script=_WIRED + "def initial():\n    return {'level': 'x'}\n"
            "def derivatives(state, inputs):\n    return {}\n"
            "def outputs(state, inputs):\n    return {}\n"
        ),
        json.dumps({**_IDLE_JSON, "controller": {"script": "1 / 0", "step_ms": 10}}),
    ],
)
def test_build_stepper_reports_a_failing_script_as_a_node_error(spec_json: str) -> None:
    """A script whose top-level code or initial() raises fails assembly as a NodeError."""
    with pytest.raises(NodeError, match="failed"):
        _build_stepper(load(spec_json), ProcessMemory())


def test_hil_device_mount_is_the_path_the_backend_maps() -> None:
    """The guest path is fixed and must equal the backend's hilDeviceMount.

    Written as a literal on purpose: the two constants live in different
    languages and no build can compare them, so each side pins the string it
    agreed to (backend/domain/deployment/deployment.go's hilDeviceMount).
    """
    assert _HIL_DEVICE == "/dev/heracles-hil"


def test_bus_io_direction_per_node_kind() -> None:
    """Controller pulls inputs/pushes outputs; plant pulls actuators/pushes sensors."""
    controller = load(_controller_spec(502))
    assert _bus_io(controller) == ((), ())  # this spec declares no bus signals

    plant = load(_plant_spec(script=_PLANT_SCRIPT))
    assert _bus_io(plant) == (("inflow",), ("level",))


def test_build_bus_for_every_node() -> None:
    """Every node gets a client, for its start instant; it carries the node's own signals."""
    plant = load(_plant_spec(script=_PLANT_SCRIPT))
    bus = _build_bus(plant, ProcessMemoryBackend(ProcessMemory()))
    assert bus._inputs == ("inflow",) and bus._outputs == ("level",)

    controller = load(_controller_spec(502))  # no inputs/outputs declared
    bus = _build_bus(controller, ProcessMemoryBackend(ProcessMemory()))
    assert bus._inputs == () and bus._outputs == ()


@pytest.mark.parametrize(
    ("now", "want"),
    [
        (50, 100),  # before the start: the start itself
        (100, 100),  # at the start
        (101, 130),  # just after: the next grid instant
        (160, 160),  # on a grid instant
        (161, 190),
    ],
)
def test_next_step_lands_on_the_grid(now: int, want: int) -> None:
    """The next step is the first instant start + k * period not before now."""
    assert _next_step(100, 30, now) == want


def test_build_stack_for_modbus_binding() -> None:
    """A modbus_tcp binding assembles into a ModbusStack."""
    binding = bind("modbus_tcp", "server", {"port": "502"}, {"out": "hr:0"})
    backend = ProcessMemoryBackend(ProcessMemory())
    assert isinstance(_build_stack(binding, backend), ModbusStack)


def test_build_stack_for_ethernet_ip_binding() -> None:
    """An ethernet_ip binding assembles into an EthernetIpStack."""
    binding = bind(
        "ethernet_ip", "server", {"host": "0.0.0.0", "port": "44818"}, {"level": "Level"}
    )
    backend = ProcessMemoryBackend(ProcessMemory())
    assert isinstance(_build_stack(binding, backend), EthernetIpStack)


def test_build_stack_for_opcua_binding() -> None:
    """An opcua binding assembles into an OpcuaStack."""
    binding = bind(
        "opcua",
        "server",
        {"host": "0.0.0.0", "port": "4840", "security_policy": "None"},
        {"level": "ns=2;s=Level"},
    )
    backend = ProcessMemoryBackend(ProcessMemory())
    assert isinstance(_build_stack(binding, backend), OpcuaStack)


def test_build_stack_for_opcua_binding_reads_path_and_namespace_uri() -> None:
    """An opcua binding's path, namespace_uri and mode reach the stack."""
    backend = ProcessMemoryBackend(ProcessMemory())
    configured = _build_stack(
        bind(
            "opcua",
            "server",
            {
                "port": "4840",
                "path": "/plc",
                "namespace_uri": "urn:plant:line1",
                "security_policy": "None",
            },
            {"level": "ns=2;s=Level"},
        ),
        backend,
    )
    assert isinstance(configured, OpcuaStack)
    assert configured._endpoint_url() == "opc.tcp://0.0.0.0:4840/plc"
    assert configured._namespace_uri == "urn:plant:line1"
    default = _build_stack(
        bind(
            "opcua",
            "server",
            {"port": "4840", "security_policy": "None"},
            {"level": "ns=2;s=Level"},
        ),
        backend,
    )
    assert isinstance(default, OpcuaStack)
    assert default._endpoint_url() == "opc.tcp://0.0.0.0:4840"
    assert default._namespace_uri == "urn:opcua:objects"
    polling = _build_stack(
        bind(
            "opcua",
            "client",
            {"host": "plc", "port": "4840", "mode": "poll", "security_policy": "None"},
            {},
        ),
        backend,
    )
    assert isinstance(polling, OpcuaStack)
    assert polling._mode == "poll"


def test_build_stack_for_goose_binding() -> None:
    """A goose binding assembles into a GooseStack with the config's EthernetMedium."""
    binding = bind(
        "goose",
        "publisher",
        {
            "iface": "eth0",
            "dst_mac": "01:0c:cd:01:00:01",
            "appid": "1000",
            "gocbref": "IED1LD0/LLN0$GO$gcb01",
            "dataset_ref": "IED1LD0/LLN0$goose1",
        },
        {"trip": "goose:0:bool"},
    )
    backend = ProcessMemoryBackend(ProcessMemory())
    assert isinstance(_build_stack(binding, backend), GooseStack)


#: What each protocol's bindings must set, in either role.
_REQUIRED = {
    "canopen": {"iface": "vcan0", "node_id": "2"},
    "dnp3": {"host": "h"},
    "ethernet_ip": {"host": "h", "implicit_io": "true"},
    "goose": {"iface": "eth1", "gocbref": "IED/LLN0$GO$gcb", "dataset_ref": "IED/LLN0$ds"},
    "goose_icd": {"iface": "eth1", "model_config": "/m.cfg", "gocb": "gcbEvents"},
    "mms": {"host": "h"},
    "modbus_tcp": {"host": "h"},
    "mqtt": {
        "host": "h",
        "client_id": "c",
        "format": "sparkplug",
        "group_id": "g",
        "edge_node_id": "e",
    },
    "opcua": {"host": "h", "certificate": "c", "private_key": "k", "trust_dir": "t"},
}


@pytest.mark.parametrize(
    ("protocol", "role"),
    [
        ("canopen", "slave"),
        ("canopen", "master"),
        ("dnp3", "outstation"),
        ("dnp3", "master"),
        ("ethernet_ip", "server"),
        ("ethernet_ip", "client"),
        ("goose", "publisher"),
        ("goose", "subscriber"),
        ("goose_icd", "publisher"),
        ("goose_icd", "subscriber"),
        ("mms", "client"),
        ("modbus_tcp", "server"),
        ("modbus_tcp", "client"),
        ("mqtt", "broker"),
        ("mqtt", "client"),
        ("opcua", "server"),
        ("opcua", "client"),
    ],
)
def test_the_runner_has_no_default_of_its_own(protocol: str, role: str) -> None:
    """A binding with its descriptor's defaults assembles; without one of them it is refused."""
    backend = ProcessMemoryBackend(ProcessMemory())
    _build_stack(bind(protocol, role, _REQUIRED[protocol], {}), backend)
    for missing in with_defaults(protocol, role, {}):
        full = bind(protocol, role, _REQUIRED[protocol], {})
        config = {k: v for k, v in full.config.items() if k != missing}
        with pytest.raises(NodeError, match=f"needs '{missing}'"):
            _build_stack(replace(full, config=config), backend)


def test_build_stack_rejects_goose_missing_config() -> None:
    """A goose binding missing any config key it must set fails loudly, not silently."""
    backend = ProcessMemoryBackend(ProcessMemory())
    for missing in _REQUIRED["goose"]:
        config = {k: v for k, v in _REQUIRED["goose"].items() if k != missing}
        with pytest.raises(NodeError, match=missing):
            _build_stack(bind("goose", "publisher", config, {}), backend)


def test_build_stack_for_goose_icd_publisher_binding() -> None:
    """A goose_icd publisher binding assembles into a GooseIcdStack."""
    binding = bind(
        "goose_icd",
        "publisher",
        {"iface": "eth0", "model_config": "/heracles/model.cfg"},
        {"trip": "goose_icd:IED1LD0/XCBR1.Pos.stVal"},
    )
    backend = ProcessMemoryBackend(ProcessMemory())
    assert isinstance(_build_stack(binding, backend), GooseIcdStack)


def test_build_stack_for_goose_icd_subscriber_binding() -> None:
    """A goose_icd subscriber binding assembles from its iface, the peer's model and gocb."""
    binding = bind(
        "goose_icd",
        "subscriber",
        {"iface": "eth1", "model_config": "/heracles/goose_icd-0.cfg", "gocb": "gcbEvents"},
        {"trip": "goose_icd:IED1LD0/XCBR1.Pos.stVal"},
    )
    backend = ProcessMemoryBackend(ProcessMemory())
    assert isinstance(_build_stack(binding, backend), GooseIcdStack)


def test_build_stack_rejects_goose_icd_publisher_missing_config() -> None:
    """A goose_icd publisher binding missing iface or model_config fails loudly."""
    backend = ProcessMemoryBackend(ProcessMemory())
    base = {"iface": "eth0", "model_config": "/heracles/model.cfg"}
    for missing in base:
        config = {k: v for k, v in base.items() if k != missing}
        with pytest.raises(NodeError, match=missing):
            _build_stack(bind("goose_icd", "publisher", config, {}), backend)


def test_build_stack_rejects_goose_icd_subscriber_missing_gocb() -> None:
    """A goose_icd subscriber binding with no control block fails loudly, not silently."""
    backend = ProcessMemoryBackend(ProcessMemory())
    binding = bind("goose_icd", "subscriber", {"iface": "eth1", "model_config": "/m.cfg"}, {})
    with pytest.raises(NodeError, match="gocb"):
        _build_stack(binding, backend)


def test_build_stack_for_mms_client_binding() -> None:
    """An mms client binding assembles from host, the default port 102 and its interval."""
    binding = bind("mms", "client", {"host": "10.0.5.30", "interval": "0.5"}, {"trip": "mms:a/b.c"})
    stack = _build_stack(binding, ProcessMemoryBackend(ProcessMemory()))
    assert isinstance(stack, MmsClientStack)
    assert stack._endpoint == IpMedium("client", "10.0.5.30", 102)


def test_build_stack_rejects_mms_invalid_port() -> None:
    """An mms binding with a non-numeric port fails loudly, not silently."""
    backend = ProcessMemoryBackend(ProcessMemory())
    binding = bind("mms", "client", {"host": "10.0.0.1", "port": "x"}, {})
    with pytest.raises(NodeError, match="invalid port"):
        _build_stack(binding, backend)


def test_build_stack_forwards_device_id_and_interval() -> None:
    """A modbus_tcp binding's device_id/interval config reach the stack."""
    binding = bind(
        "modbus_tcp",
        "client",
        {"host": "127.0.0.1", "port": "502", "device_id": "9", "interval": "0.25"},
        {},
    )
    backend = ProcessMemoryBackend(ProcessMemory())
    stack = _build_stack(binding, backend)
    assert isinstance(stack, ModbusStack)
    assert stack._device_id == 9
    assert stack._interval == pytest.approx(0.25)


def test_build_stack_defaults_device_id_and_interval_when_absent() -> None:
    """Without device_id/interval in config, the stack keeps its own defaults."""
    binding = bind("modbus_tcp", "client", {"host": "127.0.0.1", "port": "502"}, {})
    backend = ProcessMemoryBackend(ProcessMemory())
    stack = _build_stack(binding, backend)
    assert isinstance(stack, ModbusStack)
    assert stack._device_id == 1
    assert stack._interval == pytest.approx(1.0)


def test_build_stack_rejects_invalid_device_id_and_interval() -> None:
    """A non-numeric device_id or interval is a NodeError."""
    backend = ProcessMemoryBackend(ProcessMemory())
    with pytest.raises(NodeError, match="invalid device_id"):
        _build_stack(
            bind("modbus_tcp", "client", {"host": "h", "port": "1", "device_id": "x"}, {}),
            backend,
        )
    with pytest.raises(NodeError, match="invalid interval"):
        _build_stack(
            bind("modbus_tcp", "client", {"host": "h", "port": "1", "interval": "x"}, {}),
            backend,
        )


def test_build_stack_forwards_timeout_when_set() -> None:
    """A modbus binding's timeout config reaches the stack."""
    backend = ProcessMemoryBackend(ProcessMemory())
    tcp = _build_stack(
        bind("modbus_tcp", "client", {"host": "h", "port": "1", "timeout": "0.2"}, {}),
        backend,
    )
    assert isinstance(tcp, ModbusStack)
    assert tcp._timeout == pytest.approx(0.2)


def test_build_stack_defaults_timeout_to_none_when_absent() -> None:
    """Without a timeout in config, the stack leaves pymodbus's own default in place."""
    backend = ProcessMemoryBackend(ProcessMemory())
    stack = _build_stack(bind("modbus_tcp", "client", {"host": "h", "port": "1"}, {}), backend)
    assert isinstance(stack, ModbusStack)
    assert stack._timeout is None


def test_build_stack_rejects_invalid_timeout() -> None:
    """A non-numeric timeout is a NodeError."""
    backend = ProcessMemoryBackend(ProcessMemory())
    with pytest.raises(NodeError, match="invalid timeout"):
        _build_stack(
            bind("modbus_tcp", "client", {"host": "h", "port": "1", "timeout": "x"}, {}),
            backend,
        )


def test_build_stack_for_canopen_binding() -> None:
    """A canopen binding assembles into a CanopenStack."""
    binding = bind("canopen", "slave", {"iface": "vcan0", "node_id": "2"}, {"level": "sdo:0x2000"})
    backend = ProcessMemoryBackend(ProcessMemory())
    stack = _build_stack(binding, backend)
    assert isinstance(stack, CanopenStack)
    assert stack._medium.iface == "vcan0"
    assert stack._medium.node_id == 2
    assert stack._medium.role == "slave"


def test_build_stack_rejects_canopen_binding_without_iface_or_node_id() -> None:
    """A canopen binding missing 'iface' or 'node_id' is a NodeError."""
    backend = ProcessMemoryBackend(ProcessMemory())
    with pytest.raises(NodeError, match="needs 'iface'"):
        _build_stack(bind("canopen", "slave", {"node_id": "2"}, {}), backend)
    with pytest.raises(NodeError, match="needs 'node_id'"):
        _build_stack(bind("canopen", "slave", {"iface": "vcan0"}, {}), backend)


def test_build_stack_rejects_canopen_binding_with_invalid_node_id() -> None:
    """A canopen binding with a non-numeric node_id is a NodeError."""
    backend = ProcessMemoryBackend(ProcessMemory())
    with pytest.raises(NodeError, match="invalid node_id"):
        _build_stack(bind("canopen", "slave", {"iface": "vcan0", "node_id": "x"}, {}), backend)


def test_build_stack_rejects_unknown_protocol() -> None:
    """A protocol the runner has no stack for is a NodeError."""
    binding = ProtocolBinding("profinet", "server", {"host": "h", "port": "1"}, {})
    backend = ProcessMemoryBackend(ProcessMemory())
    with pytest.raises(NodeError, match="unsupported protocol"):
        _build_stack(binding, backend)


def test_endpoint_requires_host_for_client_only() -> None:
    """A client binding without a host is a NodeError.

    A server defaults to binding every interface instead, since its own
    address already comes from its network interfaces, not from the
    protocol binding.
    """
    backend = ProcessMemoryBackend(ProcessMemory())
    with pytest.raises(NodeError, match="needs 'host'"):
        _build_stack(bind("modbus_tcp", "client", {"port": "1"}, {}), backend)
    assert _ip_medium(ProtocolBinding("modbus_tcp", "server", {"port": "502"}, {})) == IpMedium(
        "server", "0.0.0.0", 502
    )


def test_endpoint_requires_valid_port() -> None:
    """A binding without a numeric port is a NodeError, for either role."""
    with pytest.raises(NodeError, match="needs 'port'"):
        _ip_medium(ProtocolBinding("modbus_tcp", "server", {"host": "h"}, {}))
    with pytest.raises(NodeError, match="invalid port"):
        _ip_medium(ProtocolBinding("modbus_tcp", "server", {"host": "h", "port": "x"}, {}))


@pytest.mark.usefixtures("bus_front")
def test_runtime_serves_scan_output_over_modbus() -> None:
    """A controller node runs its scan and serves the result over Modbus.

    The whole assembly is exercised: the scan writes a value into process memory,
    the Modbus server publishes it, and an external client reads it back.
    """
    port = _free_port()
    runtime = NodeRuntime(load(_controller_spec(port, value=42.0)))
    thread = threading.Thread(target=runtime.run, daemon=True)
    thread.start()

    client = ModbusTcpClient("127.0.0.1", port=port)
    try:

        def served() -> bool:
            if not client.connect():
                return False
            # `hr:0` is one int16 register, the Modbus default.
            reply = client.read_holding_registers(0, count=1, device_id=1)
            return not reply.isError() and list(reply.registers) == [42]

        assert _wait_until(served)
    finally:
        client.close()
        runtime.stop()
        thread.join(timeout=5)
    assert not thread.is_alive()


@pytest.mark.parametrize("signal", ["inflow", "name", "message", "msg", "args", "levelname"])
def test_log_signals_logs_every_signal(
    signal: str, runner_log: Callable[[str, str], None], capsys: pytest.CaptureFixture[str]
) -> None:
    """The io line carries every signal, even one named like a log record attribute."""
    runner_log("info", "text")
    runtime = NodeRuntime(load(_controller_spec(502)))
    runtime._backend.write_point(PointRef(signal), 0.5)
    runtime._backend.write_point(PointRef("level"), 1.25)
    runtime._log_signals()
    line = capsys.readouterr().out
    assert line.count("\n") == 1
    assert "level=INFO msg=io node=plc " in line
    assert f" {signal}=0.5" in line
    assert " level=1.25" in line


def test_log_signals_skips_empty_memory(caplog: pytest.LogCaptureFixture) -> None:
    """A node with no signals yet logs nothing, to avoid noise before first sync."""
    runtime = NodeRuntime(load(json.dumps(_IDLE_JSON)))
    with caplog.at_level("INFO", logger="runner.controller"):
        runtime._log_signals()
    assert caplog.records == []


def test_idle_runtime_runs_and_stops(bus_front: FakeFront) -> None:
    """A node with an empty scan and no bus signals or stacks runs and stops cleanly."""
    runtime = NodeRuntime(load(json.dumps(_IDLE_JSON)))
    thread = threading.Thread(target=runtime.run, daemon=True)
    thread.start()
    assert _wait_until(lambda: bus_front.waiting == ["plc"])
    runtime.stop()
    thread.join(timeout=5)
    assert not thread.is_alive()


def test_stop_ends_a_node_waiting_for_its_start(
    fake_front: Callable[..., FakeFront], tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    """A node whose start the backend has not set yet stops at once, without an error.

    Its stacks were prepared but never started, and are released all the same.
    """
    monkeypatch.setattr("runner.node._BUS_SOCKET", str(tmp_path / "bus.sock"))
    front = fake_front(hold=True)
    runtime = NodeRuntime(load(json.dumps(_IDLE_JSON)))
    stepper = _RecordingStepper(0.01)
    stack = _FakeStack("a")
    runtime._stepper = stepper
    runtime._stacks = [stack]
    failures: list[BaseException] = []

    def run() -> None:
        try:
            runtime.run()
        except BaseException as error:
            failures.append(error)

    thread = threading.Thread(target=run, daemon=True)
    thread.start()
    assert _wait_until(lambda: front.waiting == ["plc"])
    runtime.stop()
    thread.join(timeout=5)
    assert not thread.is_alive()
    assert failures == []
    assert stepper.steps == []
    assert stepper.closed
    assert stack.prepared
    assert not stack.started
    assert stack.stopped


def test_stop_before_the_bus_connects_skips_the_wait(bus_front: FakeFront) -> None:
    """A stop that lands before the connection exists still ends the run without waiting."""
    runtime = NodeRuntime(load(json.dumps(_IDLE_JSON)))
    runtime.stop()
    runtime.run()
    assert bus_front.waiting == []


def test_nodes_with_different_steps_tick_together_from_the_start(
    fake_front: Callable[..., FakeFront], tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    """Nodes of different steps take their first step at the start instant, then stay on its grid.

    As an offline simulation of a 100 ms and a 300 ms node started at t=0 would.
    """
    monkeypatch.setattr("runner.node._BUS_SOCKET", str(tmp_path / "bus.sock"))
    front = fake_front(hold=True)
    tolerance_ns = 30_000_000
    nodes = []
    for period in (0.1, 0.3):
        runtime = NodeRuntime(load(json.dumps(_IDLE_JSON)))
        stepper = _RecordingStepper(period)
        runtime._stepper = stepper
        thread = threading.Thread(target=runtime.run, daemon=True)
        thread.start()
        nodes.append((runtime, stepper, thread))
    try:
        assert _wait_until(lambda: len(front.waiting) == len(nodes))
        start_ns = time.monotonic_ns() + 200_000_000
        front.set_start(start_ns)
        assert _wait_until(lambda: all(len(s.steps) >= 3 for _, s, _ in nodes))
    finally:
        for runtime, _, thread in nodes:
            runtime.stop()
            thread.join(timeout=5)
    for _, stepper, _ in nodes:
        period_ns = round(stepper.dt * 1e9)
        assert start_ns <= stepper.steps[0] < start_ns + tolerance_ns
        for at in stepper.steps:
            assert (at - start_ns) % period_ns < tolerance_ns


@pytest.mark.parametrize("source", ["script", "fmu"])
def test_a_plants_initial_sensors_reach_the_bus_before_the_start(
    fake_front: Callable[..., FakeFront],
    tmp_path: Path,
    tank_fmu: Path,
    monkeypatch: pytest.MonkeyPatch,
    source: str,
) -> None:
    """A plant publishes its initial sensors, then waits, so every first step reads them."""
    monkeypatch.setattr("runner.node._BUS_SOCKET", str(tmp_path / "bus.sock"))
    front = fake_front(hold=True)
    script = _PLANT_SCRIPT.replace("'level': 0.0", "'level': 50.0")
    plant = _plant_spec(script=script) if source == "script" else _plant_spec(fmu=str(tank_fmu))
    runtime = NodeRuntime(load(plant))
    initial = runtime._backend.read_point(PointRef("level"))
    thread = threading.Thread(target=runtime.run, daemon=True)
    thread.start()
    try:
        assert _wait_until(lambda: bool(front.waiting))
        assert front.requests == [f"SET_ALL level={initial}", "WAIT_START tank"]
    finally:
        runtime.stop()
        thread.join(timeout=5)


def test_a_controller_publishes_nothing_before_its_first_scan(
    fake_front: Callable[..., FakeFront], tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    """A controller, which may restart mid-run, does not zero its outputs while it waits."""
    monkeypatch.setattr("runner.node._BUS_SOCKET", str(tmp_path / "bus.sock"))
    front = fake_front(hold=True)
    script = "OUTPUTS = ('pump',)\ndef scan(io, dt):\n    io.bus.write('pump', 1.0)\n"
    controller = {"script": script, "outputs": ["pump"], "step_ms": 10}
    runtime = NodeRuntime(load(json.dumps({**_IDLE_JSON, "controller": controller})))
    thread = threading.Thread(target=runtime.run, daemon=True)
    thread.start()
    try:
        assert _wait_until(lambda: bool(front.waiting))
        assert front.requests == ["WAIT_START plc"]
    finally:
        runtime.stop()
        thread.join(timeout=5)


def test_a_server_shows_and_takes_values_at_its_nodes_step(bus_front: FakeFront) -> None:
    """A client reads what the last step left, and what it writes reaches the next steps."""
    port = _free_port()
    script = (
        "n = [0]\n"
        "def scan(io, dt):\n"
        "    n[0] += 1\n"
        "    io.data.write('count', n[0])\n"
        "    io.data.write('echo', io.data.read('command'))\n"
    )
    points = {"count": "hr:0:uint16", "echo": "hr:1:uint16", "command": "hr:2:uint16:output"}
    server = {
        "protocol": "modbus_tcp",
        "role": "server",
        "config": with_defaults("modbus_tcp", "server", {"host": "127.0.0.1", "port": str(port)}),
        "signals": points,
    }
    controller = {"script": script, "step_ms": 20}
    spec = {**_IDLE_JSON, "controller": controller, "protocols": [server]}
    runtime = NodeRuntime(load(json.dumps(spec)))
    thread = threading.Thread(target=runtime.run, daemon=True)
    thread.start()
    try:
        assert _wait_until(lambda: runtime._stacks[0].is_running)
        with ModbusTcpClient("127.0.0.1", port=port) as client:
            first = client.read_holding_registers(0, count=1).registers[0]
            client.write_register(2, 7)
            # Sooner than the 1 s a client waits between two polls
            assert _wait_until(
                lambda: client.read_holding_registers(0, count=2).registers >= [first + 10, 7], 0.8
            )
            assert client.read_holding_registers(1, count=1).registers == [7]
    finally:
        runtime.stop()
        thread.join(timeout=5)


def test_a_goose_icd_publisher_publishes_at_its_nodes_step() -> None:
    """A model-backed publisher looks at the node's values at every step, 100 ms here."""
    publisher = {
        "protocol": "goose_icd",
        "role": "publisher",
        "config": with_defaults(
            "goose_icd", "publisher", {"iface": "eth0", "model_config": "/heracles/model.cfg"}
        ),
    }
    runtime = NodeRuntime(load(json.dumps({**_IDLE_JSON, "protocols": [publisher]})))
    stack = runtime._stacks[0]
    assert isinstance(stack, GooseIcdStack)
    assert stack._interval == runtime._stepper.dt


def test_a_client_keeps_its_own_interval() -> None:
    """A client polls at the interval its binding sets, whatever its node's step."""
    client = {
        "protocol": "modbus_tcp",
        "role": "client",
        "config": with_defaults(
            "modbus_tcp", "client", {"host": "127.0.0.1", "port": "502", "interval": "0.5"}
        ),
    }
    runtime = NodeRuntime(load(json.dumps({**_IDLE_JSON, "protocols": [client]})))
    stack = runtime._stacks[0]
    assert isinstance(stack, ModbusStack)
    assert stack._interval == 0.5


def test_a_late_node_joins_on_the_grid(bus_front: FakeFront) -> None:
    """A node asking for its start after it passed steps at the next grid instant."""
    bus_front.start_ns = time.monotonic_ns() - 1_050_000_000
    runtime = NodeRuntime(load(json.dumps(_IDLE_JSON)))
    stepper = _RecordingStepper(0.1)
    runtime._stepper = stepper
    thread = threading.Thread(target=runtime.run, daemon=True)
    thread.start()
    try:
        assert _wait_until(lambda: len(stepper.steps) >= 2)
    finally:
        runtime.stop()
        thread.join(timeout=5)
    first = stepper.steps[0]
    assert first > bus_front.start_ns + 1_000_000_000
    assert (first - bus_front.start_ns) % 100_000_000 < 30_000_000


def test_first_step_is_logged_once(bus_front: FakeFront, caplog: pytest.LogCaptureFixture) -> None:
    """The first step is logged with the start instant, the grid instant and when it ran."""
    runtime = NodeRuntime(load(json.dumps(_IDLE_JSON)))
    stepper = _RecordingStepper(0.01)
    runtime._stepper = stepper
    thread = threading.Thread(target=runtime.run, daemon=True)
    with caplog.at_level("INFO", logger="runner.controller"):
        thread.start()
        try:
            assert _wait_until(lambda: len(stepper.steps) >= 3)
        finally:
            runtime.stop()
            thread.join(timeout=5)
    firsts = [r for r in caplog.records if r.getMessage() == "first step"]
    assert len(firsts) == 1
    assert firsts[0].__dict__["start_ns"] == bus_front.start_ns
    assert firsts[0].__dict__["grid_ns"] >= bus_front.start_ns
    assert firsts[0].__dict__["at_ns"] <= stepper.steps[0]


class _FakeStack(ProtocolStack):
    """A protocol stack double whose prepare/start/stop can be made to fail on cue.

    It records the CLOCK_MONOTONIC instant it was started at.
    """

    def __init__(
        self,
        name: str,
        *,
        fail_prepare: bool = False,
        fail_start: bool = False,
        fail_stop: bool = False,
    ) -> None:
        self.name = name
        self._fail_prepare = fail_prepare
        self._fail_start = fail_start
        self._fail_stop = fail_stop
        self.prepared = False
        self.started = False
        self.started_at: int | None = None
        self.stopped = False

    def prepare(self) -> None:
        if self._fail_prepare:
            raise OSError(f"{self.name} failed to prepare")
        self.prepared = True

    def start(self) -> None:
        if self._fail_start:
            raise OSError(f"{self.name} failed to start")
        self.started = True
        self.started_at = time.monotonic_ns()

    def stop(self) -> None:
        self.stopped = True
        if self._fail_stop:
            raise RuntimeError(f"{self.name} failed to stop")

    @property
    def is_running(self) -> bool:
        return self.started and not self.stopped


class _FakeBus:
    """A `BusClient` double tracking connect/close, optionally failing to connect.

    Its start instant is when it was asked for it.
    """

    def __init__(self, *, fail_connect: bool = False) -> None:
        self._fail_connect = fail_connect
        self.connected = False
        self.closed = False

    def connect(self) -> None:
        if self._fail_connect:
            raise OSError("bus failed to connect")
        self.connected = True

    def close(self) -> None:
        self.closed = True

    def interrupt(self) -> None:
        return None

    def wait_start(self, node: str) -> int:
        return time.monotonic_ns()

    def pull(self) -> None:
        return None

    def push(self) -> None:
        return None


def test_run_tears_down_everything_when_a_later_stack_fails_to_start() -> None:
    """A `start` failure partway through a multi-stack node is a NodeError and tears down.

    One stack's `stop` raising must not stop the others from being torn down.
    """
    runtime = NodeRuntime(load(json.dumps(_IDLE_JSON)))
    runtime._bus = _FakeBus()  # type: ignore[assignment]
    good_a = _FakeStack("a")
    good_b = _FakeStack("b", fail_stop=True)
    bad = _FakeStack("c", fail_start=True)
    trailing = _FakeStack("d")
    runtime._stacks = [good_a, good_b, bad, trailing]

    with pytest.raises(NodeError, match="c failed to start"):
        runtime.run()

    assert good_a.started
    assert good_a.stopped
    assert good_b.started
    assert good_b.stopped  # its own stop() raised, but still ran
    assert not bad.started
    assert not trailing.started
    assert trailing.stopped  # stop is safe on a stack that never started


def test_run_tears_down_stacks_when_bus_connect_fails() -> None:
    """A `bus.connect()` failure (the last startup step) is a NodeError and tears down."""
    runtime = NodeRuntime(load(json.dumps(_IDLE_JSON)))
    bus = _FakeBus(fail_connect=True)
    runtime._bus = bus  # type: ignore[assignment]
    stack = _FakeStack("a")
    runtime._stacks = [stack]

    with pytest.raises(NodeError, match="bus failed to connect"):
        runtime.run()

    assert stack.prepared
    assert not stack.started
    assert stack.stopped
    assert not bus.connected
    assert bus.closed


class _FakeStepper(Stepper):
    """A stepper double recording `close`, optionally failing its `step`."""

    def __init__(self, *, fail_step: Exception | None = None) -> None:
        super().__init__(1)
        self._fail_step = fail_step
        self.closed = False

    def step(self) -> None:
        if self._fail_step is not None:
            raise self._fail_step

    def close(self) -> None:
        self.closed = True


def test_assembly_failure_closes_the_stepper(monkeypatch: pytest.MonkeyPatch) -> None:
    """A binding that fails after the stepper is built releases the stepper."""
    stepper = _FakeStepper()
    monkeypatch.setattr("runner.node._build_stepper", lambda spec, memory: stepper)
    spec = json.dumps(
        {
            **_IDLE_JSON,
            "protocols": [
                {
                    "protocol": "modbus_tcp",
                    "role": "server",
                    "config": with_defaults(
                        "modbus_tcp", "server", {"host": "127.0.0.1", "port": "502"}
                    ),
                    "signals": {"out": "zz:0"},
                }
            ],
        }
    )
    with pytest.raises(NodeError, match="modbus_tcp"):
        NodeRuntime(load(spec))
    assert stepper.closed


@pytest.mark.parametrize(
    ("stack", "error"),
    [
        (_FakeStack("a", fail_prepare=True), "a failed to prepare"),
        (_FakeStack("a", fail_start=True), "a failed to start"),
    ],
)
def test_run_closes_the_stepper_when_a_stack_fails(stack: _FakeStack, error: str) -> None:
    """A stack failing to prepare or to start releases the stepper and bus, not only the stacks."""
    runtime = NodeRuntime(load(json.dumps(_IDLE_JSON)))
    stepper = _FakeStepper()
    bus = _FakeBus()
    runtime._stepper = stepper
    runtime._bus = bus  # type: ignore[assignment]
    runtime._stacks = [stack]
    with pytest.raises(NodeError, match=error):
        runtime.run()
    assert stepper.closed
    assert bus.closed
    assert stack.stopped


def test_stacks_start_at_the_first_step_not_before(
    fake_front: Callable[..., FakeFront], tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    """A node waiting for its start has its stacks prepared; it starts them after its first step."""
    monkeypatch.setattr("runner.node._BUS_SOCKET", str(tmp_path / "bus.sock"))
    front = fake_front(hold=True)
    runtime = NodeRuntime(load(json.dumps(_IDLE_JSON)))
    stepper = _RecordingStepper(0.1)
    stack = _FakeStack("a")
    runtime._stepper = stepper
    runtime._stacks = [stack]
    thread = threading.Thread(target=runtime.run, daemon=True)
    thread.start()
    try:
        assert _wait_until(lambda: front.waiting == ["plc"])
        assert stack.prepared
        assert not stack.started
        start_ns = time.monotonic_ns() + 200_000_000
        front.set_start(start_ns)
        assert _wait_until(lambda: stack.started)
    finally:
        runtime.stop()
        thread.join(timeout=5)
    assert stack.started_at is not None
    assert start_ns <= stepper.steps[0] <= stack.started_at < start_ns + 30_000_000
    assert stack.stopped


def test_a_late_node_starts_its_stacks_at_its_rejoin_instant(bus_front: FakeFront) -> None:
    """A node joining after the start starts its stacks at its own first grid instant."""
    bus_front.start_ns = time.monotonic_ns() - 1_050_000_000
    runtime = NodeRuntime(load(json.dumps(_IDLE_JSON)))
    stepper = _RecordingStepper(0.1)
    stack = _FakeStack("a")
    runtime._stepper = stepper
    runtime._stacks = [stack]
    thread = threading.Thread(target=runtime.run, daemon=True)
    thread.start()
    try:
        assert _wait_until(lambda: stack.started)
    finally:
        runtime.stop()
        thread.join(timeout=5)
    assert stack.started_at is not None
    first = stepper.steps[0]
    assert (first - bus_front.start_ns) % 100_000_000 < 30_000_000
    assert first <= stack.started_at < first + 30_000_000


@pytest.mark.parametrize("error", [BusError("front closed"), BrokenPipeError("gone")])
def test_run_reports_a_mid_run_failure_as_a_node_error(error: Exception) -> None:
    """A field-bus or I/O failure mid-run is a NodeError, and everything is torn down."""
    runtime = NodeRuntime(load(json.dumps(_IDLE_JSON)))
    stepper = _FakeStepper(fail_step=error)
    bus = _FakeBus()
    runtime._stepper = stepper
    runtime._bus = bus  # type: ignore[assignment]
    with pytest.raises(NodeError):
        runtime.run()
    assert stepper.closed
    assert bus.closed


_FAILING_PLANT = _WIRED + (
    "calls = [0]\n"
    "def initial():\n    return {'level': 0.0}\n\n"
    "def derivatives(state, inputs):\n    return {'level': 1.0}\n\n"
    "def outputs(state, inputs):\n"
    "    calls[0] += 1\n"
    "    if calls[0] > 1:\n        raise RuntimeError('sensor broke')\n"
    "    return {'level': state['level']}\n"
)


@pytest.mark.parametrize(
    ("spec", "message"),
    [
        (
            {
                **_IDLE_JSON,
                "controller": {"script": "def scan(io, dt):\n    1 / 0\n", "step_ms": 10},
            },
            r"scan\(\) failed at line 2: ZeroDivisionError",
        ),
        (
            json.loads(_plant_spec(script=_FAILING_PLANT)),
            r"outputs\(\) failed at line 13: RuntimeError\('sensor broke'\)",
        ),
        (
            json.loads(
                _plant_spec(script=_PLANT_SCRIPT.replace("inputs['inflow']", "inputs['missing']"))
            ),
            r"derivatives\(\) failed at line 7: KeyError\('missing'\)",
        ),
    ],
    ids=["scan", "outputs", "derivatives"],
)
def test_run_reports_a_script_failing_mid_run_as_a_node_error(
    spec: dict[str, object], message: str
) -> None:
    """An authored script raising during a step fails the node, naming the script line."""
    runtime = NodeRuntime(load(json.dumps(spec)))
    bus = _FakeBus()
    runtime._bus = bus  # type: ignore[assignment]
    with pytest.raises(NodeError, match=message):
        runtime.run()
    assert bus.closed


@pytest.mark.parametrize("users", [":hunter2", "alice:", "hunter2"])
def test_build_stack_never_quotes_a_password_in_a_bad_user(users: str) -> None:
    """A malformed users entry is refused without its password in the message."""
    config = {"port": "1883", "users": f"bob:s3cret,{users}"}
    binding = bind("mqtt", "broker", config, {})
    with pytest.raises(NodeError) as raised:
        _build_stack(binding, ProcessMemoryBackend(ProcessMemory()))
    assert "user 2 of the users list must be name:password" in str(raised.value)
    assert "hunter2" not in str(raised.value)
    assert "s3cret" not in str(raised.value)


def test_run_fails_a_controller_reaching_an_undeclared_pin() -> None:
    """A scan writing a field-bus output the spec does not declare fails the node by name."""
    spec = {
        **_IDLE_JSON,
        "controller": {
            "script": "OUTPUTS = ('declared',)\n"
            "def scan(io, dt):\n    io.bus.write('stray', 1.0)\n",
            "step_ms": 10,
            "outputs": ["declared"],
        },
    }
    runtime = NodeRuntime(load(json.dumps(spec)))
    bus = _FakeBus()
    runtime._bus = bus  # type: ignore[assignment]
    stray = r"io\.bus\.write\('stray'\): not a declared field-bus output"
    with pytest.raises(NodeError, match=stray):
        runtime.run()
    assert bus.closed


class _RecordingStepper(_FakeStepper):
    """A stepper double of a given ``dt`` recording the CLOCK_MONOTONIC instant of each step."""

    def __init__(self, dt: float) -> None:
        super().__init__()
        self.dt = dt
        self.steps: list[int] = []

    def step(self) -> None:
        self.steps.append(time.monotonic_ns())


class _SteppedClock:
    """A monotonic clock a test advances, with a stop event that records its waits.

    The wait after the given number of waits reports a stop.
    """

    def __init__(self, now_ns: int, waits: int) -> None:
        self.now_ns = now_ns
        self.waits: list[int] = []
        self._limit = waits
        self.stop: Callable[[], None] = lambda: None

    def monotonic_ns(self) -> int:
        return self.now_ns

    def get(self, timeout: float) -> None:
        self.waits.append(round(timeout * 1e9))
        self.now_ns += round(timeout * 1e9)
        if len(self.waits) > self._limit:
            self.stop()


_MS = 1_000_000


def _timed_runtime(clock: _SteppedClock, work_ms: list[int]) -> NodeRuntime:
    """A node of 100 ms step whose steps each take the next of work_ms on clock."""
    work = iter(work_ms)

    class _TimedStepper(_FakeStepper):
        def step(self) -> None:
            clock.now_ns += next(work) * _MS

    runtime = NodeRuntime(load(json.dumps(_IDLE_JSON)))
    runtime._stepper = _TimedStepper()
    runtime._stepper.dt = 0.1
    runtime._bus = _FakeBus()  # type: ignore[assignment]
    runtime._wake = clock  # type: ignore[assignment]
    clock.stop = lambda: setattr(runtime, "_stopped", True)
    return runtime


def test_loop_keeps_the_grid(monkeypatch: pytest.MonkeyPatch) -> None:
    """The first step waits for the start, and every later one keeps to the grid.

    Work shortens a cycle's wait; an overrun skips the grid instants it
    missed instead of bursting to catch up.
    """
    clock = _SteppedClock(now_ns=1000 * _MS, waits=3)
    monkeypatch.setattr("runner.node.time.monotonic_ns", clock.monotonic_ns)
    firsts: list[int] = []
    runtime = _timed_runtime(clock, [30, 150, 10])
    runtime._loop(1050 * _MS, lambda: firsts.append(clock.now_ns))
    # start 1050: steps at 1050, 1150, then 1350 (1250 missed), each wait to the grid
    assert clock.waits == [50 * _MS, 70 * _MS, 50 * _MS, 90 * _MS]
    assert firsts == [1050 * _MS]


def test_loop_logs_each_step_timing_against_the_grid(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """Every step's offsets from its grid instant are logged, and an overrun's gap is a miss."""
    clock = _SteppedClock(now_ns=1000 * _MS, waits=3)
    monkeypatch.setattr("runner.node.time.monotonic_ns", clock.monotonic_ns)
    runtime = _timed_runtime(clock, [30, 150, 10])
    runtime._io_interval_ns = 0
    with caplog.at_level("INFO", logger="runner.controller"):
        runtime._loop(1050 * _MS, None)
    lines = [r.__dict__ for r in caplog.records if r.getMessage() == "step timing"]
    # steps at grid indexes 0, 1, 3 (1250 missed); the fake bus and wake take no time
    assert [line["k0"] for line in lines] == [0, 1, 3]
    assert [line["done_us"] for line in lines] == [[30_000], [150_000], [10_000]]
    assert [line["late_us"] for line in lines] == [[0], [0], [0]]
    assert [line["missed"] for line in lines] == [0, 0, 1]
    assert lines[2]["skips"] == [[0, 1]]
    assert all(line["period_us"] == 100_000 for line in lines)


def test_a_step_frozen_past_its_instant_belongs_to_the_last_one_passed(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """A wait a pause makes long ends in a step of the last instant passed; the rest are missed."""

    class _FrozenClock(_SteppedClock):
        def get(self, timeout: float) -> None:
            super().get(timeout)
            if len(self.waits) == 2:
                self.now_ns += 930 * _MS

    clock = _FrozenClock(now_ns=1000 * _MS, waits=3)
    monkeypatch.setattr("runner.node.time.monotonic_ns", clock.monotonic_ns)
    runtime = _timed_runtime(clock, [10, 10, 10])
    runtime._io_interval_ns = 0
    with caplog.at_level("INFO", logger="runner.controller"):
        runtime._loop(1050 * _MS, None)
    lines = [r.__dict__ for r in caplog.records if r.getMessage() == "step timing"]
    # due at 1150 (k 1), it wakes at 2080: a step of 2050 (k 10), then 2150 (k 11)
    assert [line["k0"] for line in lines] == [0, 10, 11]
    assert [line["late_us"] for line in lines] == [[0], [30_000], [0]]
    assert [line["missed"] for line in lines] == [0, 9, 0]


def test_loop_stopped_before_the_start_never_steps(monkeypatch: pytest.MonkeyPatch) -> None:
    """A stop during the wait for the first step ends the loop with no step taken."""
    clock = _SteppedClock(now_ns=1000 * _MS, waits=0)
    monkeypatch.setattr("runner.node.time.monotonic_ns", clock.monotonic_ns)
    firsts: list[int] = []
    runtime = _timed_runtime(clock, [])
    runtime._loop(1050 * _MS, lambda: firsts.append(clock.now_ns))
    assert firsts == []


def test_build_stack_reads_a_modbus_byte_order() -> None:
    """A modbus binding's byte_order reaches the stack."""
    backend = ProcessMemoryBackend(ProcessMemory())
    config = {"host": "127.0.0.1", "port": "502", "byte_order": "CDAB"}
    stack = _build_stack(bind("modbus_tcp", "server", config, {}), backend)
    assert isinstance(stack, ModbusStack)
    assert stack._byte_order == "CDAB"


@pytest.mark.parametrize(("raw", "error"), [("0.5", None), ("x", "invalid")])
def test_build_stack_reads_a_goose_analog_deadband(raw: str, error: str | None) -> None:
    """A goose binding's analog_deadband reaches the stack; a bad one is a NodeError."""
    config = {
        "iface": "eth0",
        "dst_mac": "01:0c:cd:01:00:01",
        "appid": "1000",
        "gocbref": "IED1LD0/LLN0$GO$gcb01",
        "dataset_ref": "IED1LD0/LLN0$goose1",
        "analog_deadband": raw,
    }
    binding = bind("goose", "publisher", config, {"level": "goose:0:real"})
    backend = ProcessMemoryBackend(ProcessMemory())
    if error is None:
        stack = _build_stack(binding, backend)
        assert isinstance(stack, GooseStack)
        assert stack._analog_deadband == 0.5
    else:
        with pytest.raises(NodeError, match=error):
            _build_stack(binding, backend)


class _EarlyClock(_SteppedClock):
    """A clock whose first wait ends halfway through, as a wall-clock adjustment can cut it."""

    def get(self, timeout: float) -> None:
        waited = round(timeout * 1e9)
        self.now_ns += waited // 2 if not self.waits else waited
        self.waits.append(waited)


def test_sleep_until_resumes_a_wait_that_ended_early(monkeypatch: pytest.MonkeyPatch) -> None:
    """A wait cut short is resumed until the deadline, so no step falls before its grid instant."""
    clock = _EarlyClock(now_ns=1000 * _MS, waits=10)
    monkeypatch.setattr("runner.node.time.monotonic_ns", clock.monotonic_ns)
    runtime = _timed_runtime(clock, [])
    assert runtime._sleep_until(1100 * _MS) is False
    assert clock.now_ns == 1100 * _MS
    assert clock.waits == [100 * _MS, 50 * _MS]


def test_build_stack_reads_the_opcua_security() -> None:
    """A secured opcua binding carries its policy, PKI paths, switches and users to the stack."""
    binding = bind(
        "opcua",
        "server",
        {
            "port": "4840",
            "security_mode": "Sign",
            "application_uri": "urn:plc:opcua",
            "certificate": "/heracles/pki/node.der",
            "private_key": "/heracles/pki/node.key.pem",
            "trust_dir": "/heracles/pki/trust",
            "allow_none": "true",
            "users": "op:secret, eng:pw",
        },
        {"level": "ns=2;s=Level"},
    )
    stack = _build_stack(binding, ProcessMemoryBackend(ProcessMemory()))
    assert isinstance(stack, OpcuaStack)
    security = stack._security
    assert security.policy == "Basic256Sha256"
    assert security.mode == "Sign"
    assert security.allow_none and not security.auto_accept
    assert dict(security.users) == {"op": "secret", "eng": "pw"}
    assert security.application_uri == "urn:plc:opcua"


@pytest.mark.parametrize(
    ("config", "match"),
    [
        ({"port": "4840"}, "needs a certificate"),
        ({"port": "4840", "security_policy": "None", "users": "op"}, "name:password"),
    ],
)
def test_build_stack_rejects_bad_opcua_security(config: dict[str, str], match: str) -> None:
    """A secured binding without its PKI, or a bad user, is refused."""
    binding = bind("opcua", "server", config, {})
    with pytest.raises(NodeError, match=match):
        _build_stack(binding, ProcessMemoryBackend(ProcessMemory()))


def test_build_stack_for_dnp3_bindings() -> None:
    """A dnp3 outstation binds the node; a master dials its host with the configured link."""
    backend = ProcessMemoryBackend(ProcessMemory())
    outstation = _build_stack(
        bind("dnp3", "outstation", {"port": "20000"}, {"breaker": "bi:0"}), backend
    )
    assert isinstance(outstation, Dnp3Stack)
    assert outstation._link.host == "0.0.0.0"
    master = _build_stack(
        bind(
            "dnp3",
            "master",
            {
                "host": "rtu",
                "port": "20000",
                "outstation_address": "1024",
                "master_address": "3",
                "command_mode": "sbo",
                "integrity_interval": "30",
            },
            {"valve": "bo:0:output"},
        ),
        backend,
    )
    assert isinstance(master, Dnp3Stack)
    assert (master._link.outstation_address, master._link.master_address) == (1024, 3)
    assert master._command_mode == "sbo" and master._integrity_interval == 30.0


def test_build_stack_reads_ethernet_ip_implicit_io() -> None:
    """implicit_io turns class 1 on with its assemblies, RPI and multiplier."""
    backend = ProcessMemoryBackend(ProcessMemory())
    stack = _build_stack(
        bind(
            "ethernet_ip",
            "client",
            {
                "host": "plc",
                "port": "44818",
                "implicit_io": "true",
                "input_assembly": "101",
                "output_assembly": "151",
                "config_assembly": "1",
                "rpi": "20",
                "timeout_multiplier": "2",
            },
            {"level": "Level:REAL"},
        ),
        backend,
    )
    assert isinstance(stack, EthernetIpStack) and stack._implicit is not None
    assert (
        stack._implicit.input_assembly,
        stack._implicit.rpi_ms,
        stack._implicit.timeout_multiplier,
    ) == (101, 20.0, 2)
    plain = _build_stack(
        bind("ethernet_ip", "client", {"host": "plc", "port": "44818"}, {}), backend
    )
    assert isinstance(plain, EthernetIpStack) and plain._implicit is None


def test_build_stack_reads_modbus_identity() -> None:
    """A modbus server's identity keys reach the stack; unset ones keep the generic default."""
    backend = ProcessMemoryBackend(ProcessMemory())
    configured = _build_stack(
        bind(
            "modbus_tcp",
            "server",
            {"port": "502", "vendor_name": "Acme", "revision": "2.1", "model_name": "M1"},
            {"level": "hr:0"},
        ),
        backend,
    )
    assert isinstance(configured, ModbusStack)
    assert configured._identity == DeviceIdentity(
        vendor_name="Acme", revision="2.1", model_name="M1"
    )
    default = _build_stack(
        bind("modbus_tcp", "server", {"port": "502"}, {"level": "hr:0"}), backend
    )
    assert isinstance(default, ModbusStack) and default._identity == DeviceIdentity()


def test_build_stack_reads_ethernet_ip_identity() -> None:
    """Identity keys take hex numbers and a major.minor revision; malformed ones fail."""
    backend = ProcessMemoryBackend(ProcessMemory())

    def build(extra: dict[str, str]) -> ProtocolStack:
        return _build_stack(
            bind("ethernet_ip", "server", {"port": "44818", **extra}, {"l": "L"}),
            backend,
        )

    stack = build(
        {
            "vendor_id": "1",
            "product_code": "0x00a6",
            "revision": "20.13",
            "serial_number": "0x00c0ffee",
            "product_name": "1769-L33ER/A LOGIX5333ER",
        }
    )
    assert isinstance(stack, EthernetIpStack)
    assert stack._identity == EnipIdentity(
        product_code=166,
        revision=(20, 13),
        serial_number=0xC0FFEE,
        product_name="1769-L33ER/A LOGIX5333ER",
    )
    default = build({})
    assert isinstance(default, EthernetIpStack) and default._identity == EnipIdentity()
    for bad, message in (
        ({"vendor_id": "acme"}, "vendor_id"),
        ({"revision": "20"}, "revision"),
    ):
        with pytest.raises(NodeError, match=message):
            build(bad)


def test_build_stack_reads_opcua_identity() -> None:
    """Identity keys reach the stack; a naive build_date is UTC; a malformed one fails."""
    import datetime

    backend = ProcessMemoryBackend(ProcessMemory())

    def build(extra: dict[str, str]) -> ProtocolStack:
        return _build_stack(
            bind(
                "opcua",
                "server",
                {"port": "4840", "security_policy": "None", **extra},
                {"l": "ns=2;s=L"},
            ),
            backend,
        )

    stack = build(
        {"manufacturer_name": "Acme", "product_uri": "urn:acme:rtu", "build_date": "2023-06-01"}
    )
    assert isinstance(stack, OpcuaStack)
    assert stack._identity == OpcuaIdentity(
        manufacturer_name="Acme",
        product_uri="urn:acme:rtu",
        build_date=datetime.datetime(2023, 6, 1, tzinfo=datetime.UTC),
    )
    default = build({})
    assert isinstance(default, OpcuaStack) and default._identity == OpcuaIdentity()
    with pytest.raises(NodeError, match="build_date"):
        build({"build_date": "June"})


def test_build_stack_reads_goose_and_mms_identity() -> None:
    """Goose takes go_id and conf_rev; a goose_icd publisher takes its MMS identity."""
    backend = ProcessMemoryBackend(ProcessMemory())
    goose = _build_stack(
        bind(
            "goose",
            "publisher",
            {
                "iface": "eth0",
                "dst_mac": "01:0c:cd:01:00:01",
                "appid": "1000",
                "gocbref": "IED1LD0/LLN0$GO$gcb01",
                "dataset_ref": "IED1LD0/LLN0$goose1",
                "go_id": "BAY1_TRIP",
                "conf_rev": "3",
            },
            {"trip": "goose:0:bool"},
        ),
        backend,
    )
    assert isinstance(goose, GooseStack)
    assert (goose._medium.go_id, goose._medium.conf_rev) == ("BAY1_TRIP", 3)
    icd = _build_stack(
        bind(
            "goose_icd",
            "publisher",
            {"iface": "eth0", "model_config": "/m.cfg", "vendor_name": "Acme", "revision": "3.2"},
            {},
        ),
        backend,
    )
    assert isinstance(icd, GooseIcdStack)
    assert icd._identity == MmsIdentity(vendor_name="Acme", revision="3.2")


def test_a_stop_signal_never_hangs_the_waiting_thread() -> None:
    """A stop from a signal handler ends the wait it interrupts, whatever instant it lands on."""
    previous = signal.getsignal(signal.SIGALRM)
    try:
        for i in range(2000):
            runtime = NodeRuntime(load(json.dumps(_IDLE_JSON)))
            signal.signal(signal.SIGALRM, lambda *_, r=runtime: r.stop())
            signal.setitimer(signal.ITIMER_REAL, 1e-4 + i * 5e-8)
            while not runtime._sleep_until(time.monotonic_ns() + 20_000):
                pass
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
        signal.signal(signal.SIGALRM, previous)


@pytest.mark.parametrize(
    ("protocol", "loaded"),
    [(None, set()), ("modbus_tcp", {"pymodbus", "serial"}), ("mqtt", {"paho"})],
)
def test_a_node_loads_only_the_libraries_it_uses(protocol: str | None, loaded: set[str]) -> None:
    """Assembling a node imports its own protocol's library and no other's."""
    config = {"host": "127.0.0.1", "client_id": "c"}
    binding = bind(protocol, "client", config, {}) if protocol else None
    program = f"""
import sys
from runner.node import _build_stack
from runner.process_memory import ProcessMemory
from runner.protocols.backend import ProcessMemoryBackend
from runner.spec import ProtocolBinding
if {protocol!r}:
    _build_stack({binding}, ProcessMemoryBackend(ProcessMemory()))
heavy = ("pymodbus", "cpppo", "canopen", "asyncua", "paho", "dnp3", "fmpy", "serial", "pyiec61850")
print(*(name for name in heavy if name in sys.modules))
"""
    result = subprocess.run([sys.executable, "-c", program], capture_output=True, text=True)
    assert result.returncode == 0, result.stderr
    assert set(result.stdout.split()) == loaded


class _SlowStack(_FakeStack):
    """A stack double whose stop waits, as a client does for a peer that never answers."""

    def __init__(self, name: str, wait_s: float) -> None:
        super().__init__(name)
        self._wait_s = wait_s

    def stop(self) -> None:
        time.sleep(self._wait_s)
        super().stop()


def test_a_node_stops_its_stacks_together_and_leaves_the_stuck_ones(
    bus_front: FakeFront, caplog: pytest.LogCaptureFixture, monkeypatch: pytest.MonkeyPatch
) -> None:
    """Slow stops overlap, and one past the limit is named instead of holding the node."""
    monkeypatch.setattr("runner.node._STOP_LIMIT_S", 0.5)
    runtime = NodeRuntime(load(json.dumps(_IDLE_JSON)))
    slow = [_SlowStack(name, 0.3) for name in ("a", "b", "c")]
    stuck = _SlowStack("d", 2.0)
    runtime._stacks = [*slow, stuck]
    began = time.monotonic()
    with caplog.at_level("INFO", logger="runner"):
        runtime._teardown()
    assert 0.5 <= time.monotonic() - began < 0.9
    assert all(stack.stopped for stack in slow)
    assert [(r.getMessage(), r.__dict__["part"]) for r in caplog.records] == [
        ("teardown abandoned", "_SlowStack stack")
    ]


def test_an_openplc_node_waits_for_every_stack_to_stop(monkeypatch: pytest.MonkeyPatch) -> None:
    """Its process goes on, so no stack may touch the image table once the bridge has stopped."""
    monkeypatch.setattr("runner.node._STOP_LIMIT_S", 0.1)
    openplc = {k: v for k, v in _IDLE_JSON.items() if k != "controller"}
    openplc["openplc"] = {"io": {}, "step_ms": 10}
    runtime = NodeRuntime(load(json.dumps(openplc)), ProcessMemoryBackend(ProcessMemory()))
    slow = _SlowStack("a", 0.5)
    runtime._stacks = [slow]
    runtime._teardown()
    assert slow.stopped
