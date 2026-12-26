"""Assemble a node spec into running parts and drive its loop on the scenario's step grid.

`NodeRuntime` builds the node's process memory, stepper (a PLC scan, a plant
integrator or an idle step), field-bus client and protocol stacks. `run`
publishes a simulated plant's initial sensors, waits for the scenario's start
instant, then pulls, steps and pushes on the grid ``start + k * dt`` until
stopped; the stacks start right after the first step. Each protocol's module, and the FMU and serial
ones, are imported by the function that builds that part, so a node loads only
the libraries it uses. An openplc node runs the same parts inside the
OpenPLC runtime (`runner.openplc`) over the PLC's image table.
"""

from __future__ import annotations

import contextlib
import logging
import math
import queue
import time
from collections.abc import Callable
from dataclasses import fields, replace
from datetime import UTC, datetime
from threading import Thread
from typing import TYPE_CHECKING, TypeVar, cast

from runner.logging_setup import ATTRS, TRACE
from runner.medium import BusClient, BusError
from runner.process_memory import ProcessMemory
from runner.protocols.backend import IoBackend, ProcessMemoryBackend
from runner.protocols.base import DEFAULT_INTERVAL, IpMedium, ProtocolStack
from runner.runtimes.plant import PlantModel, PlantSim
from runner.runtimes.plc import PlcProgram, PlcScan
from runner.runtimes.stepper import MS_PER_SECOND, IdleStepper, Stepper, StepperError
from runner.spec import Controller, NodeSpec, OpenPLC, Plant, ProtocolBinding
from runner.step_timing import StepTiming

if TYPE_CHECKING:
    from _typeshed import DataclassInstance

    from runner.protocols.ethernet_ip import ImplicitIo
    from runner.protocols.opcua import OpcuaSecurity
    from runner.runtimes.hil import LineChannel

_MODBUS_TCP = "modbus_tcp"
_ETHERNET_IP = "ethernet_ip"
_OPCUA = "opcua"
_CANOPEN = "canopen"
_GOOSE = "goose"
_GOOSE_ICD = "goose_icd"
_MQTT = "mqtt"
_DNP3 = "dnp3"
_MMS = "mms"

#: The field-bus socket inside every node (the backend's ``busMount`` plus the socket name).
_BUS_SOCKET = "/bus/signalloop.sock"

#: The serial line of a hardware-in-the-loop plant inside its node (the backend's hilDeviceMount).
_HIL_DEVICE = "/dev/heracles-hil"

#: The Modbus config key asking for a device's own register map, and its one
#: value, OpenPLC's map, which only the OpenPLC bridge resolves (`runner.openplc`).
MODBUS_REGISTER_MAP = "register_map"
OPENPLC_REGISTER_MAP = "openplc"


#: How long, in seconds, a node that is its own process waits for all its stacks
#: to stop: less than the backend's default ``deployment.stop_timeout``, 5 s,
#: after which it is killed.
_STOP_LIMIT_S = 3.0

#: Nanoseconds in a second and in a millisecond: the grid is in CLOCK_MONOTONIC ns.
_NS_PER_SECOND = 1_000_000_000
_NS_PER_MS = 1_000_000


_T = TypeVar("_T")
_D = TypeVar("_D")
_I = TypeVar("_I", bound="DataclassInstance")


class NodeError(Exception):
    """A node that cannot start or go on, for a cause its author or host can act on."""


def _build_stepper(spec: NodeSpec, memory: ProcessMemory) -> Stepper:
    """Build the node's stepper: a PLC scan, a plant integrator, a board link or an idle step.

    Raises:
        NodeError: if the script, the FMU or the board cannot be used.
    """
    block = spec.block
    if isinstance(block, OpenPLC):
        return IdleStepper(block.step_ms)
    try:
        if isinstance(block, Controller):
            return PlcScan(
                PlcProgram(block.script),
                memory,
                inputs=block.inputs,
                outputs=block.outputs,
                step_ms=block.step_ms,
            )
        if block.device:
            from runner.runtimes.hil import SerialChannel

            return _build_hil_plant(block, memory, SerialChannel(_HIL_DEVICE))
        if block.fmu:
            from runner.runtimes.fmu import FmuPlant

            return FmuPlant(
                block.fmu,
                memory,
                sensors=block.sensors,
                actuators=block.actuators,
                step_ms=block.step_ms,
            )
        return PlantSim(
            PlantModel(block.script),
            memory,
            sensors=block.sensors,
            actuators=block.actuators,
            step_ms=block.step_ms,
        )
    except (StepperError, OSError) as error:
        raise NodeError(str(error)) from error


def _build_hil_plant(plant: Plant, memory: ProcessMemory, channel: LineChannel) -> Stepper:
    """Compose a hardware-in-the-loop plant over an open channel, closed if that fails.

    Raises:
        HilError: if the board is silent, off-protocol or declares other signals.
        OSError: if the serial line fails.
    """
    from runner.runtimes.hil import HilLink, HilPlant

    try:
        return HilPlant(
            HilLink(channel, plant.device),
            memory,
            device=plant.device,
            sensors=plant.sensors,
            actuators=plant.actuators,
            step_ms=plant.step_ms,
            handshake_timeout_ms=plant.handshake_timeout_ms,
        )
    except BaseException:
        channel.close()
        raise


def _bus_io(spec: NodeSpec) -> tuple[tuple[str, ...], tuple[str, ...]]:
    """Return the node's field-bus ``(inputs, outputs)`` signal names.

    A controller or an openplc node pulls its ``inputs`` and pushes its
    ``outputs``; a plant pulls its ``actuators`` and pushes its ``sensors`` (the
    same direction model, named for each node kind).
    """
    block = spec.block
    if isinstance(block, Plant):
        return block.actuators, block.sensors
    return block.inputs, block.outputs


def _build_bus(spec: NodeSpec, backend: IoBackend) -> BusClient:
    """Build the field-bus client, which also hands the node its start instant."""
    inputs, outputs = _bus_io(spec)
    return BusClient(
        _BUS_SOCKET,
        backend,
        exchange_timeout_s=spec.bus.exchange_timeout_ms / MS_PER_SECOND,
        inputs=inputs,
        outputs=outputs,
    )


#: The address a server binds when its binding names no ``host``: every interface.
_DEFAULT_BIND_HOST = "0.0.0.0"  # noqa: S104 -- a node serves on all its interfaces by design


def _ip_medium(binding: ProtocolBinding, serving: str = "server") -> IpMedium:
    """Read the ``host`` and ``port`` an IP protocol binds or connects to.

    The ``serving`` role binds ``_DEFAULT_BIND_HOST`` unless the config
    overrides it; any other must name the remote host it connects to.

    Raises:
        NodeError: if a client binding lacks a host, or the config has no
            valid port.
    """
    port = _number(binding, "port", int)
    if binding.role == serving:
        return IpMedium("server", binding.config.get("host") or _DEFAULT_BIND_HOST, port)
    return IpMedium("client", _required(binding, "host"), port)


def _identity(binding: ProtocolBinding, defaults: _I, **parsers: Callable[[str], object]) -> _I:
    """Return defaults with every field the config sets under its own name.

    A field without a parser is text.

    Raises:
        NodeError: if a set value does not parse.
    """
    config = binding.config
    values = {
        f.name: _parse(binding, f.name, config[f.name], parsers.get(f.name, str))
        for f in fields(defaults)
        if config.get(f.name)
    }
    return replace(defaults, **values)


def _required(binding: ProtocolBinding, key: str) -> str:
    """Read a config value the binding must set.

    Raises:
        NodeError: if the value is missing or empty.
    """
    value = binding.config.get(key)
    if not value:
        raise NodeError(f"protocol {binding.protocol!r} needs {key!r} in its config")
    return value


def _number(binding: ProtocolBinding, key: str, parse: Callable[[str], _T]) -> _T:
    """Parse a config value the binding must set.

    Raises:
        NodeError: if the value is missing, empty, or does not parse.
    """
    return _parse(binding, key, _required(binding, key), parse)


def _optional(
    binding: ProtocolBinding, key: str, parse: Callable[[str], _T], default: _D
) -> _T | _D:
    """Parse a config value the binding may leave unset, or return default.

    Raises:
        NodeError: if a set value does not parse.
    """
    raw = binding.config.get(key)
    if not raw:
        return default
    return _parse(binding, key, raw, parse)


def _parse(binding: ProtocolBinding, key: str, raw: str, parse: Callable[[str], _T]) -> _T:
    """Parse raw with parse, naming the key and protocol on failure.

    Raises:
        NodeError: if parse raises ValueError.
    """
    try:
        return parse(raw)
    except ValueError as error:
        raise NodeError(f"protocol {binding.protocol!r} has an invalid {key} {raw!r}") from error


def _hex_or_decimal(raw: str) -> int:
    """Parse an integer written in decimal or with a 0x prefix."""
    return int(raw, 0)


#: The roles that hold the node's values for others to read and write. Not a DNP3
#: outstation: its interval is how often it looks for events, which its buffer bounds.
_SERVING_ROLES = frozenset({"server", "slave"})


def _at_node_step(binding: ProtocolBinding, step_s: float) -> ProtocolBinding:
    """Return a serving binding with the node's step as its interval, any other as it is.

    A device answers with the values of its last scan, so how often a server
    exchanges them with the node is not a setting; how often a client polls is.
    """
    if binding.role not in _SERVING_ROLES:
        return binding
    return replace(binding, config={**binding.config, "interval": str(step_s)})


def _build_stack(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build the protocol stack a binding describes.

    Raises:
        NodeError: if the protocol is unsupported, or the endpoint, config or
            a signal address is malformed.
    """
    build = _STACK_BUILDERS.get(binding.protocol)
    if build is None:
        raise NodeError(f"unsupported protocol {binding.protocol!r}")
    try:
        return build(binding, backend)
    except ValueError as error:
        raise NodeError(f"protocol {binding.protocol!r}: {error}") from error


def _interval(binding: ProtocolBinding) -> float:
    """Read the binding's poll or sync period in seconds."""
    return _optional(binding, "interval", float, DEFAULT_INTERVAL)


def _modbus_tcp(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build a Modbus TCP stack.

    Raises:
        ValueError: if the binding still asks for a register map, which only
            the OpenPLC bridge resolves into signals.
    """
    from runner.protocols.modbus import DeviceIdentity, ModbusStack

    if MODBUS_REGISTER_MAP in binding.config:
        raise ValueError(f"{MODBUS_REGISTER_MAP!r} is only served by an openplc node")
    return ModbusStack(
        _ip_medium(binding),
        backend,
        binding.signals,
        device_id=_optional(binding, "device_id", int, ModbusStack.DEFAULT_DEVICE_ID),
        interval=_interval(binding),
        timeout=_optional(binding, "timeout", float, None),
        byte_order=binding.config.get("byte_order", ModbusStack.DEFAULT_BYTE_ORDER).upper(),
        identity=_identity(binding, DeviceIdentity()),
    )


def _ethernet_ip(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build an EtherNet/IP stack.

    ``route_path`` is read raw: absent keeps cpppo's default, empty means unrouted.
    """
    from runner.protocols.ethernet_ip import EnipIdentity, EthernetIpStack

    return EthernetIpStack(
        _ip_medium(binding),
        backend,
        binding.signals,
        interval=_interval(binding),
        timeout=_optional(binding, "timeout", float, EthernetIpStack.DEFAULT_TIMEOUT),
        route_path=binding.config.get("route_path"),
        implicit=_implicit_io(binding),
        identity=_identity(
            binding,
            EnipIdentity(),
            vendor_id=_hex_or_decimal,
            device_type=_hex_or_decimal,
            product_code=_hex_or_decimal,
            serial_number=_hex_or_decimal,
            revision=_revision,
        ),
    )


def _revision(raw: str) -> tuple[int, int]:
    """Parse a ``major.minor`` revision."""
    major, minor = raw.split(".")
    return int(major), int(minor)


def _implicit_io(binding: ProtocolBinding) -> ImplicitIo | None:
    """Read an EtherNet/IP binding's class 1 I/O settings; None while implicit_io is off.

    Raises:
        ValueError: if a switch, an assembly instance, the RPI or the timeout
            multiplier is invalid.
    """
    from runner.protocols.ethernet_ip import ImplicitIo

    if not _switch(binding, "implicit_io"):
        return None
    defaults = ImplicitIo()
    return ImplicitIo(
        input_assembly=_optional(binding, "input_assembly", int, defaults.input_assembly),
        output_assembly=_optional(binding, "output_assembly", int, defaults.output_assembly),
        config_assembly=_optional(binding, "config_assembly", int, defaults.config_assembly),
        rpi_ms=_optional(binding, "rpi", float, defaults.rpi_ms),
        timeout_multiplier=_optional(
            binding, "timeout_multiplier", int, defaults.timeout_multiplier
        ),
    )


def _opcua(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build an OPC UA stack, with its endpoint path, server namespace URI and client mode."""
    from runner.protocols.opcua import MODES, OpcuaIdentity, OpcuaStack

    return OpcuaStack(
        _ip_medium(binding),
        backend,
        binding.signals,
        interval=_interval(binding),
        path=binding.config.get("path", ""),
        namespace_uri=binding.config.get("namespace_uri") or OpcuaStack.DEFAULT_NAMESPACE_URI,
        mode=binding.config.get("mode") or MODES[0],
        security=_opcua_security(binding),
        identity=_identity(binding, OpcuaIdentity(), build_date=_build_date),
    )


def _build_date(raw: str) -> datetime:
    """Parse an ISO 8601 date, in UTC when it names no zone."""
    date = datetime.fromisoformat(raw)
    return date if date.tzinfo else date.replace(tzinfo=UTC)


#: The OPC UA security policy of a binding that names none: secure, as the
#: backend's scenario.OpcuaDefaultPolicy, which issues its PKI.
_OPCUA_DEFAULT_POLICY = "Basic256Sha256"


def _opcua_security(binding: ProtocolBinding) -> OpcuaSecurity:
    """Read an OPC UA binding's security: policy, mode, PKI paths, switches and users.

    Raises:
        ValueError: if a switch is not true/false, a user is not name:password,
            or the policy, mode or PKI is invalid.
    """
    from runner.protocols.opcua import OpcuaSecurity

    config = binding.config
    users = _users(binding)
    return OpcuaSecurity(
        policy=config.get("security_policy") or _OPCUA_DEFAULT_POLICY,
        mode=config.get("security_mode") or "SignAndEncrypt",
        application_uri=config.get("application_uri", ""),
        certificate=config.get("certificate", ""),
        private_key=config.get("private_key", ""),
        trust_dir=config.get("trust_dir", ""),
        auto_accept=_switch(binding, "auto_accept"),
        allow_none=_switch(binding, "allow_none"),
        users=users,
        username=config.get("username", ""),
        password=config.get("password", ""),
    )


def _switch(binding: ProtocolBinding, key: str, *, default: bool = False) -> bool:
    """Read a true/false config switch the binding may leave unset (``default``)."""
    raw = binding.config.get(key)
    return raw == "true" if raw else default


def _canopen(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build a CANopen SDO stack on the binding's CAN interface."""
    from runner.protocols.canopen_stack import CanMedium, CanopenRole, CanopenStack

    medium = CanMedium(
        cast("CanopenRole", binding.role),
        _required(binding, "iface"),
        _number(binding, "node_id", int),
    )
    return CanopenStack(medium, backend, binding.signals, interval=_interval(binding))


def _goose(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build a positional GOOSE stack."""
    from runner.protocols.goose import EthernetMedium, GooseRole, GooseStack

    medium = EthernetMedium(
        role=cast("GooseRole", binding.role),
        iface=_required(binding, "iface"),
        dst_mac=_required(binding, "dst_mac"),
        appid=_number(binding, "appid", _hex_or_decimal),
        gocbref=_required(binding, "gocbref"),
        dataset_ref=_required(binding, "dataset_ref"),
        vlan_id=_optional(binding, "vlan_id", _hex_or_decimal, EthernetMedium.vlan_id),
        vlan_priority=_optional(
            binding, "vlan_priority", _hex_or_decimal, EthernetMedium.vlan_priority
        ),
        go_id=binding.config.get("go_id", ""),
        conf_rev=_optional(binding, "conf_rev", int, EthernetMedium.conf_rev),
    )
    deadband = _optional(binding, "analog_deadband", float, GooseStack.DEFAULT_ANALOG_DEADBAND)
    return GooseStack(medium, backend, binding.signals, analog_deadband=deadband)


def _goose_icd(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build a GOOSE stack over a real model: a publisher serving it, or a subscriber to it.

    Both read a model: a publisher its own, a subscriber the publisher's,
    whose control block ``gocb`` it receives.
    """
    from runner.protocols.goose import GooseIcdStack, GooseRole, IcdMedium, MmsIdentity

    role = cast("GooseRole", binding.role)
    medium = IcdMedium(
        role=role,
        iface=_required(binding, "iface"),
        model_config=_required(binding, "model_config"),
        port=_optional(binding, "port", int, IcdMedium.port),
        gocb=_required(binding, "gocb") if role == "subscriber" else "",
    )
    return GooseIcdStack(
        medium, backend, binding.signals, identity=_identity(binding, MmsIdentity())
    )


def _mms(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build an MMS client polling an IED's data attributes."""
    from runner.protocols.mms import MmsClientStack

    port = _optional(binding, "port", int, MmsClientStack.DEFAULT_PORT)
    endpoint = IpMedium("client", _required(binding, "host"), port)
    return MmsClientStack(endpoint, backend, binding.signals, interval=_interval(binding))


def _mqtt(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build an MQTT broker, or a client in the binding's payload format.

    Raises:
        ValueError: if a broker maps points, a user is not name:password, a
            switch or number is malformed, or the client's MQTT version, format,
            Sparkplug identity or an address is invalid (Sparkplug over MQTT 5
            included).
    """
    from runner.protocols.mqtt import (
        FORMATS,
        PROTOCOL_VERSIONS,
        SPARKPLUG_ROLES,
        MqttBrokerStack,
        MqttClientStack,
        MqttSession,
        SparkplugIdentity,
        SparkplugStack,
    )

    if binding.role == "broker":
        return MqttBrokerStack(_ip_medium(binding, "broker"), users=_users(binding))
    endpoint = _ip_medium(binding)
    session = MqttSession(
        client_id=_required(binding, "client_id"),
        username=binding.config.get("username", ""),
        password=binding.config.get("password", ""),
        qos=_optional(binding, "qos", int, 0),
        retain=_switch(binding, "retain", default=True),
        keepalive=_optional(binding, "keepalive", int, MqttSession.keepalive),
        version=binding.config.get("version") or PROTOCOL_VERSIONS[0],
    )
    fmt = binding.config.get("format") or FORMATS[0]
    if fmt == "sparkplug":
        identity = SparkplugIdentity(
            role=binding.config.get("sparkplug_role") or SPARKPLUG_ROLES[0],
            group_id=_required(binding, "group_id"),
            edge_node_id=_required(binding, "edge_node_id"),
            device_id=binding.config.get("device_id", ""),
            host_id=binding.config.get("host_id", ""),
        )
        return SparkplugStack(
            endpoint,
            backend,
            binding.signals,
            identity=identity,
            session=session,
            interval=_interval(binding),
        )
    return MqttClientStack(
        endpoint,
        backend,
        binding.signals,
        session=session,
        fmt=fmt,
        interval=_interval(binding),
        refresh_interval=_optional(binding, "refresh_interval", float, 0.0),
    )


def _dnp3(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build a DNP3 outstation, listening on the node, or a master dialing one.

    Raises:
        ValueError: if an address, a link address, a number or the command
            mode is invalid.
    """
    from runner.protocols.dnp3_stack import COMMAND_MODES, Dnp3Link, Dnp3Stack

    medium = _ip_medium(binding, "outstation")
    link = Dnp3Link(
        role=binding.role,
        host=medium.host,
        port=medium.port,
        outstation_address=_optional(binding, "outstation_address", int, 10),
        master_address=_optional(binding, "master_address", int, 1),
    )
    return Dnp3Stack(
        link,
        backend,
        binding.signals,
        interval=_interval(binding),
        integrity_interval=_optional(
            binding, "integrity_interval", float, Dnp3Stack.DEFAULT_INTEGRITY_INTERVAL
        ),
        command_mode=binding.config.get("command_mode") or COMMAND_MODES[0],
        timeout=_optional(binding, "timeout", float, 5.0),
    )


def _users(binding: ProtocolBinding) -> dict[str, str]:
    """Read a server's ``users`` list, comma-separated ``name:password`` pairs.

    Raises:
        ValueError: if an entry is not name:password; the message names the
            entry by position only, since a malformed one may be a password.
    """
    users: dict[str, str] = {}
    entries = filter(None, (e.strip() for e in binding.config.get("users", "").split(",")))
    for position, entry in enumerate(entries, start=1):
        name, sep, password = entry.partition(":")
        if not (sep and name and password):
            raise ValueError(f"user {position} of the users list must be name:password")
        users[name] = password
    return users


#: Each protocol's stack builder; a builder's ValueError is a bad address.
_STACK_BUILDERS: dict[str, Callable[[ProtocolBinding, IoBackend], ProtocolStack]] = {
    _MODBUS_TCP: _modbus_tcp,
    _ETHERNET_IP: _ethernet_ip,
    _OPCUA: _opcua,
    _CANOPEN: _canopen,
    _GOOSE: _goose,
    _GOOSE_ICD: _goose_icd,
    _MQTT: _mqtt,
    _DNP3: _dnp3,
    _MMS: _mms,
}


def _next_step(start_ns: int, period_ns: int, now_ns: int) -> int:
    """Return the first grid instant ``start_ns + k * period_ns`` (k >= 0) not before now_ns."""
    if now_ns <= start_ns:
        return start_ns
    return start_ns + -(-(now_ns - start_ns) // period_ns) * period_ns


class NodeRuntime:
    """A node's running parts: its data table, stepper, field-bus client and stacks.

    ``run`` blocks the main thread until ``stop``, which a signal handler calls.
    ``on_step``, when set, is called after every step.
    """

    def __init__(self, spec: NodeSpec, backend: IoBackend | None = None) -> None:
        """Assemble the node's data table, stepper, bus client and protocol stacks.

        ``backend`` is the PLC image table an openplc node runs over; any other
        node passes none and runs over its own process memory.

        Raises:
            NodeError: if the spec cannot be assembled, or backend is given
                for a node other than an openplc one, or missing for one.
        """
        if (backend is not None) != isinstance(spec.block, OpenPLC):
            raise NodeError(
                "an openplc node runs inside the OpenPLC runtime over its image table; "
                "every other node runs over its own process memory"
            )
        memory = ProcessMemory()
        self._backend = backend if backend is not None else ProcessMemoryBackend(memory)
        self._name = spec.name
        # The OpenPLC runtime outlives its bridge: no stack may still run there after a stop
        self._stop_limit_s = _STOP_LIMIT_S if backend is None else math.inf
        self._stepper = _build_stepper(spec, memory)
        try:
            self._bus = _build_bus(spec, self._backend)
            self._stacks: list[ProtocolStack] = [
                _build_stack(_at_node_step(b, self._stepper.dt), self._backend)
                for b in spec.protocols
            ]
        except BaseException:
            # The stepper may hold a serial port or an FMU instance.
            self._stepper.close()
            raise
        # A queue, not an Event: a signal handler that sets the Event its own
        # thread is waiting on can deadlock, while SimpleQueue.put is reentrant
        self._stopped = False
        self._wake: queue.SimpleQueue[None] = queue.SimpleQueue()
        self._logger = logging.getLogger(f"runner.{spec.block.runtime}")
        self._io_interval_ns = spec.logging.io_snapshot_interval_ms * _NS_PER_MS
        self.on_step: Callable[[], None] | None = None

    def run(self, on_first_step: Callable[[], None] | None = None) -> None:
        """Prepare the stacks and bus, wait for the start instant, drive the loop until stopped.

        ``on_first_step`` is called once, right before the first step. A stop
        while waiting ends ``run`` at once. Everything is torn down however
        ``run`` ends.

        Raises:
            NodeError: if a stack or the bus fails, no start instant comes,
                or the stepper fails mid-run (a script raising, a board going
                silent).
        """
        try:
            self._prepare()
            # A stop that landed before the connection existed had nothing to cut
            if self._stopped:
                return
            self._loop(self._bus.wait_start(self._name), on_first_step)
        except BusError as error:
            # stop() cuts the connection, ending the exchange it interrupted
            if not self._stopped:
                raise NodeError(str(error)) from error
        except (StepperError, OSError) as error:
            raise NodeError(str(error)) from error
        finally:
            self._teardown()

    def _prepare(self) -> None:
        """Prepare every stack, connect the bus and publish the outputs that have initial values."""
        for stack in self._stacks:
            stack.prepare()
            self._logger.log(TRACE, "stack prepared", extra={"stack": type(stack).__name__})
        self._bus.connect()
        self._logger.log(TRACE, "field bus connected", extra={"node": self._name})
        # Before it asks for the start, so a controller's first step finds no sensor still at zero
        if self._stepper.has_initial_outputs:
            self._bus.push()

    def _start_stacks(self) -> None:
        """Start every stack: open its transport and begin serving or polling."""
        for stack in self._stacks:
            stack.start()
            self._logger.log(TRACE, "stack started", extra={"stack": type(stack).__name__})

    def _teardown(self) -> None:
        """Release every part, best-effort; each part is safe to release unstarted.

        A stack still stopping after `_STOP_LIMIT_S`, its peer not answering,
        is left to end with the process; an openplc node waits for all.
        """
        self._safe(self._bus.close, "field bus")
        self._safe(self._stepper.close, "stepper")
        # A client waits for its request in progress, so together, not one after the other
        stops = []
        for stack in self._stacks:
            what = f"{type(stack).__name__} stack"
            stops.append(Thread(target=self._safe, args=(stack.stop, what), name=what, daemon=True))
            stops[-1].start()
        deadline = time.monotonic() + self._stop_limit_s
        for stop in stops:
            left = max(deadline - time.monotonic(), 0)
            stop.join(None if left == math.inf else left)
            if stop.is_alive():
                self._logger.warning(
                    "teardown abandoned", extra={"node": self._name, "part": stop.name}
                )

    def _safe(self, action: Callable[[], None], what: str) -> None:
        """Run a teardown action, logging (not raising) on failure."""
        try:
            action()
        except Exception as error:
            self._logger.warning(
                "teardown failed", extra={"node": self._name, "part": what, "error": repr(error)}
            )

    def stop(self) -> None:
        """End the loop and cut the field-bus connection; safe from a signal handler."""
        self._stopped = True
        self._wake.put(None)
        self._bus.interrupt()

    def _loop(self, start_ns: int, on_first_step: Callable[[], None] | None) -> None:
        """Pull, step and push on the grid ``start_ns + k * dt`` until stopped.

        The first step is the first grid instant not yet passed, so a late or
        restarted node keeps the scenario's phase. An overrun, or a wait a pause
        makes too long, skips the grid instants it missed instead of bursting to
        catch up.
        """
        period_ns = round(self._stepper.dt * _NS_PER_SECOND)
        timing = StepTiming(start_ns, period_ns)
        deadline = _next_step(start_ns, period_ns, time.monotonic_ns())
        if self._sleep_until(deadline):
            return
        first_ns: int | None = time.monotonic_ns()
        if on_first_step is not None:
            on_first_step()
        next_log = 0
        while True:
            woke = time.monotonic_ns()
            # Woken more than a period late, by a pause say, it takes the step of the last instant
            deadline += (woke - deadline) // period_ns * period_ns
            self._bus.pull()
            read = time.monotonic_ns()
            self._stepper.step()
            self._bus.push()
            timing.record(deadline, woke, read, time.monotonic_ns())
            if self.on_step is not None:
                self.on_step()
            if first_ns is not None:
                self._start_stacks()
                # Logged after the step, so the line does not delay it
                self._log_first_step(start_ns, deadline, first_ns)
                first_ns = None
            now = time.monotonic_ns()
            if now >= next_log:
                self._log_signals()
                self._log_timing(timing)
                next_log = now + self._io_interval_ns
            deadline = _next_step(start_ns, period_ns, max(now, deadline + period_ns))
            if self._sleep_until(deadline):
                return

    def _log_first_step(self, start_ns: int, grid_ns: int, at_ns: int) -> None:
        """Log the first step: the start instant, the grid instant it was due at, when it woke."""
        self._logger.info(
            "first step",
            extra={"node": self._name, "start_ns": start_ns, "grid_ns": grid_ns, "at_ns": at_ns},
        )

    def _log_timing(self, timing: StepTiming) -> None:
        """Log one ``step timing`` line of `StepTiming.flush`'s fields since the last one."""
        record = timing.flush()
        if record is not None:
            self._logger.info("step timing", extra={"node": self._name, **record})

    def _sleep_until(self, deadline_ns: int) -> bool:
        """Wait until the CLOCK_MONOTONIC instant deadline_ns; True when stopped instead.

        A wait that ends early, as a wall-clock step can make it, is resumed.
        """
        while not self._stopped:
            with contextlib.suppress(queue.Empty):
                self._wake.get(timeout=max(deadline_ns - time.monotonic_ns(), 0) / _NS_PER_SECOND)
            if time.monotonic_ns() >= deadline_ns:
                break
        return self._stopped

    def _log_signals(self) -> None:
        """Log the ``io`` line: every value in the node's data table, one attribute each."""
        values = self._backend.snapshot()
        if not values:
            return
        self._logger.info("io", extra={"node": self._name, ATTRS: values})
