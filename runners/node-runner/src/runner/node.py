"""Assemble a node spec into running parts and drive its loop on the scenario's step grid.

`NodeRuntime` builds the node's process memory, stepper (a PLC scan, a plant
integrator or an idle step), field-bus client and protocol stacks. `run`
registers with the bus, waits for the scenario's start instant, then pulls,
steps and pushes on the grid ``start + k * dt`` until stopped; the stacks start
right after the first step. An openplc node runs the same parts inside the
OpenPLC runtime (`runner.openplc`) over the PLC's image table.
"""

from __future__ import annotations

import contextlib
import logging
import math
import queue
import time
from collections.abc import Callable
from datetime import UTC, datetime
from typing import TypeVar, cast

from runner.logging_setup import ATTRS, TRACE
from runner.medium import BusClient, BusError
from runner.process_memory import ProcessMemory
from runner.protocols.backend import IoBackend, ProcessMemoryBackend
from runner.protocols.base import DEFAULT_INTERVAL, IpMedium, MediumRole, ProtocolStack
from runner.protocols.canopen_stack import CanMedium, CanopenRole, CanopenStack
from runner.protocols.dnp3_stack import COMMAND_MODES, Dnp3Link, Dnp3Stack
from runner.protocols.enip_io import MIN_RPI_US
from runner.protocols.ethernet_ip import EnipIdentity, EthernetIpStack, ImplicitIo
from runner.protocols.goose import (
    EthernetMedium,
    GooseIcdStack,
    GooseRole,
    GooseStack,
    IcdMedium,
    MmsIdentity,
)
from runner.protocols.mms import MmsClientStack, MmsEndpoint
from runner.protocols.modbus import DeviceIdentity, ModbusStack
from runner.protocols.mqtt import (
    FORMATS,
    PROTOCOL_VERSIONS,
    SPARKPLUG_ROLES,
    MqttBrokerStack,
    MqttClientStack,
    MqttEndpoint,
    MqttSession,
    SparkplugIdentity,
    SparkplugStack,
)
from runner.protocols.opcua import MODES, OpcuaIdentity, OpcuaSecurity, OpcuaStack
from runner.runtimes.fmu import FmuError, FmuPlant
from runner.runtimes.hil import HilError, HilLink, HilPlant, LineChannel, SerialChannel
from runner.runtimes.plant import ModelError, PlantModel, PlantSim
from runner.runtimes.plc import PlcProgram, PlcScan, ProgramError
from runner.runtimes.stepper import MS_PER_SECOND, IdleStepper, Stepper
from runner.spec import NodeSpec, Plant, ProtocolBinding
from runner.step_timing import StepTiming

_MODBUS_TCP = "modbus_tcp"
_ETHERNET_IP = "ethernet_ip"
_OPCUA = "opcua"
_CANOPEN = "canopen"
_GOOSE = "goose"
_GOOSE_ICD = "goose_icd"
_ROLES = ("server", "client")
_CANOPEN_ROLES = ("slave", "master")
_GOOSE_ROLES = ("publisher", "subscriber")
_MQTT = "mqtt"
_MQTT_ROLES = ("broker", "client")
_DNP3 = "dnp3"
_DNP3_ROLES = ("outstation", "master")
_MMS = "mms"
_MMS_ROLES = ("client",)

#: The field-bus socket inside every node (the backend's ``busMount`` plus the socket name).
_BUS_SOCKET = "/bus/signalloop.sock"

#: The serial line of a hardware-in-the-loop plant inside its node (the backend's hilDeviceMount).
_HIL_DEVICE = "/dev/heracles-hil"

#: The Modbus config key asking for a device's own register map, and its one
#: value, OpenPLC's map, which only the OpenPLC bridge resolves (`runner.openplc`).
MODBUS_REGISTER_MAP = "register_map"
OPENPLC_REGISTER_MAP = "openplc"


#: Nanoseconds in a second and in a millisecond: the grid is in CLOCK_MONOTONIC ns.
_NS_PER_SECOND = 1_000_000_000
_NS_PER_MS = 1_000_000


_T = TypeVar("_T")
_D = TypeVar("_D")


class NodeError(Exception):
    """A node spec the runner cannot assemble into running parts."""


#: spec.load refuses a spec without one of these blocks; a hand-built one gets this.
_NO_RUNTIME_BLOCK = "the spec has no openplc, controller or plant block"


def _build_stepper(spec: NodeSpec, memory: ProcessMemory) -> Stepper:
    """Build the node's stepper: a PLC scan, a plant integrator, a board link or an idle step.

    Raises:
        NodeError: if the script, the FMU or the board cannot be used.
    """
    if spec.openplc is not None:
        return IdleStepper(spec.openplc.step_ms)
    try:
        if spec.controller is not None:
            program = PlcProgram(spec.controller.script)
            return PlcScan(
                program,
                memory,
                inputs=spec.controller.inputs,
                outputs=spec.controller.outputs,
                step_ms=spec.controller.step_ms,
            )
        plant = spec.plant
        if plant is None:
            raise NodeError(_NO_RUNTIME_BLOCK)
        if plant.device:
            return _build_hil_plant(plant, memory, SerialChannel(_HIL_DEVICE))
        if plant.fmu:
            return FmuPlant(
                plant.fmu,
                memory,
                sensors=plant.sensors,
                actuators=plant.actuators,
                step_ms=plant.step_ms,
            )
        return PlantSim(
            PlantModel(plant.script),
            memory,
            sensors=plant.sensors,
            actuators=plant.actuators,
            step_ms=plant.step_ms,
        )
    except (ProgramError, ModelError, FmuError, HilError) as error:
        raise NodeError(str(error)) from error


def _build_hil_plant(plant: Plant, memory: ProcessMemory, channel: LineChannel) -> Stepper:
    """Compose a hardware-in-the-loop plant over an already-open channel.

    Raises:
        NodeError: if the board is silent, off-protocol or declares other
            signals; the channel is closed first.
    """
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
    except HilError as error:
        channel.close()
        raise NodeError(str(error)) from error


def _bus_io(spec: NodeSpec) -> tuple[tuple[str, ...], tuple[str, ...]]:
    """Return the node's field-bus ``(inputs, outputs)`` signal names.

    A controller or an openplc node pulls its ``inputs`` and pushes its
    ``outputs``; a plant pulls its ``actuators`` and pushes its ``sensors`` (the
    same direction model, named for each node kind).
    """
    if spec.openplc is not None:
        return spec.openplc.inputs, spec.openplc.outputs
    if spec.controller is not None:
        return spec.controller.inputs, spec.controller.outputs
    plant = spec.plant
    if plant is None:
        raise NodeError(_NO_RUNTIME_BLOCK)
    return plant.actuators, plant.sensors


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


def _endpoint(binding: ProtocolBinding) -> tuple[str, int]:
    """Read the ``host`` and ``port`` an IP protocol binds or connects to.

    A client must name the remote host it connects to; a server binds
    ``_DEFAULT_BIND_HOST`` unless the config overrides it.

    Raises:
        NodeError: if a client binding lacks a host, or the config has no
            valid port.
    """
    host = binding.config.get("host") or _DEFAULT_BIND_HOST
    if binding.role != "server":
        host = _required(binding, "host")
    return host, _number(binding, "port", int)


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


def _positive(raw: str) -> float:
    """Parse a strictly positive, finite number of seconds.

    Raises:
        ValueError: if raw is not one.
    """
    value = float(raw)
    if not 0 < value < math.inf:
        raise ValueError(f"{raw!r} is not a positive number")
    return value


def _hex_or_decimal(raw: str) -> int:
    """Parse an integer written in decimal or with a 0x prefix."""
    return int(raw, 0)


def _byte_order(binding: ProtocolBinding) -> str:
    """Read a modbus binding's float32 word order, or the stack's default ``ABCD``.

    The stack itself rejects an unknown order.
    """
    return binding.config.get("byte_order", ModbusStack.DEFAULT_BYTE_ORDER).upper()


def _build_stack(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build the protocol stack a binding describes.

    Raises:
        NodeError: if the protocol or role is unsupported, or the endpoint,
            config or a signal address is malformed.
    """
    entry = _STACK_BUILDERS.get(binding.protocol)
    if entry is None:
        raise NodeError(f"unsupported protocol {binding.protocol!r}")
    roles, build = entry
    if binding.role not in roles:
        raise NodeError(f"unsupported role {binding.role!r} for {binding.protocol!r}")
    try:
        return build(binding, backend)
    except ValueError as error:
        raise NodeError(f"protocol {binding.protocol!r}: {error}") from error


def _interval(binding: ProtocolBinding) -> float:
    """Read the binding's poll or sync period in seconds."""
    return _optional(binding, "interval", _positive, DEFAULT_INTERVAL)


def _modbus_tcp(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build a Modbus TCP stack.

    Raises:
        ValueError: if the binding still asks for a register map, which only
            the OpenPLC bridge resolves into signals.
    """
    if MODBUS_REGISTER_MAP in binding.config:
        raise ValueError(f"{MODBUS_REGISTER_MAP!r} is only served by an openplc node")
    return ModbusStack(
        IpMedium(cast("MediumRole", binding.role), *_endpoint(binding)),
        backend,
        binding.signals,
        device_id=_optional(binding, "device_id", int, ModbusStack.DEFAULT_DEVICE_ID),
        interval=_interval(binding),
        timeout=_optional(binding, "timeout", _positive, None),
        byte_order=_byte_order(binding),
        identity=_modbus_identity(binding),
    )


def _modbus_identity(binding: ProtocolBinding) -> DeviceIdentity:
    """Read a Modbus server's Read Device Identification objects; unset ones keep the defaults."""
    defaults = DeviceIdentity()
    config = binding.config
    return DeviceIdentity(
        vendor_name=config.get("vendor_name") or defaults.vendor_name,
        product_code=config.get("product_code") or defaults.product_code,
        revision=config.get("revision") or defaults.revision,
        vendor_url=config.get("vendor_url", ""),
        product_name=config.get("product_name", ""),
        model_name=config.get("model_name", ""),
    )


def _ethernet_ip(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build an EtherNet/IP stack.

    ``route_path`` is read raw: absent keeps cpppo's default, empty means unrouted.
    """
    medium = IpMedium(cast("MediumRole", binding.role), *_endpoint(binding))
    return EthernetIpStack(
        medium,
        backend,
        binding.signals,
        interval=_interval(binding),
        timeout=_optional(binding, "timeout", _positive, EthernetIpStack.DEFAULT_TIMEOUT),
        route_path=binding.config.get("route_path"),
        implicit=_implicit_io(binding),
        identity=_enip_identity(binding),
    )


def _enip_identity(binding: ProtocolBinding) -> EnipIdentity:
    """Read an EtherNet/IP server's Identity object; unset attributes keep the defaults.

    Numbers take a ``0x`` prefix (a serial is usually written in hex), the
    revision is ``major.minor``.

    Raises:
        ValueError: if a value is not a number, or out of its CIP range.
    """
    defaults = EnipIdentity()
    config = binding.config

    def number(key: str, default: int) -> int:
        raw = config.get(key)
        try:
            return int(raw, 0) if raw else default
        except ValueError:
            raise ValueError(f"ethernet_ip {key} {raw!r} is not a number") from None

    revision = defaults.revision
    if raw := config.get("revision"):
        major, dot, minor = raw.partition(".")
        if not (dot and major.isdigit() and minor.isdigit()):
            raise ValueError(f"ethernet_ip revision {raw!r} must be major.minor")
        revision = (int(major), int(minor))
    return EnipIdentity(
        vendor_id=number("vendor_id", defaults.vendor_id),
        device_type=number("device_type", defaults.device_type),
        product_code=number("product_code", defaults.product_code),
        revision=revision,
        serial_number=number("serial_number", defaults.serial_number),
        product_name=config.get("product_name") or defaults.product_name,
    )


def _implicit_io(binding: ProtocolBinding) -> ImplicitIo | None:
    """Read an EtherNet/IP binding's class 1 I/O settings; None while implicit_io is off.

    Raises:
        ValueError: if a switch, an assembly instance, the RPI or the timeout
            multiplier is invalid.
    """
    if not _switch(binding, "implicit_io"):
        return None
    defaults = ImplicitIo()
    io = ImplicitIo(
        input_assembly=_optional(binding, "input_assembly", int, defaults.input_assembly),
        output_assembly=_optional(binding, "output_assembly", int, defaults.output_assembly),
        config_assembly=_optional(binding, "config_assembly", int, defaults.config_assembly),
        rpi_ms=_optional(binding, "rpi", _positive, defaults.rpi_ms),
        timeout_multiplier=_optional(
            binding, "timeout_multiplier", int, defaults.timeout_multiplier
        ),
    )
    instances = (io.input_assembly, io.output_assembly, io.config_assembly)
    if len(set(instances)) != len(instances) or not all(1 <= i <= _MAX_ASSEMBLY for i in instances):
        raise ValueError(f"assembly instances {instances} must be distinct, 1 to {_MAX_ASSEMBLY}")
    if io.rpi_ms * 1000 < MIN_RPI_US:
        raise ValueError(
            f"rpi {io.rpi_ms} ms is below the {MIN_RPI_US // 1000} ms this stack honours"
        )
    if not 0 <= io.timeout_multiplier <= _MAX_TIMEOUT_MULTIPLIER:
        raise ValueError(
            f"timeout_multiplier {io.timeout_multiplier} is not 0 to {_MAX_TIMEOUT_MULTIPLIER}"
        )
    return io


#: An assembly instance is 16 bits; the timeout multiplier code is 0 (x4) to 7 (x512).
_MAX_ASSEMBLY = 0xFFFF
_MAX_TIMEOUT_MULTIPLIER = 7


def _opcua(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build an OPC UA stack, with its endpoint path, server namespace URI and client mode."""
    medium = IpMedium(cast("MediumRole", binding.role), *_endpoint(binding))
    return OpcuaStack(
        medium,
        backend,
        binding.signals,
        interval=_interval(binding),
        path=binding.config.get("path", ""),
        namespace_uri=binding.config.get("namespace_uri") or OpcuaStack.DEFAULT_NAMESPACE_URI,
        mode=binding.config.get("mode") or MODES[0],
        security=_opcua_security(binding),
        identity=_opcua_identity(binding),
    )


def _opcua_identity(binding: ProtocolBinding) -> OpcuaIdentity:
    """Read an OPC UA application's identity; unset fields keep the generic default.

    Raises:
        ValueError: if ``build_date`` is not an ISO 8601 date.
    """
    defaults = OpcuaIdentity()
    config = binding.config
    build_date = defaults.build_date
    if raw := config.get("build_date"):
        try:
            build_date = datetime.fromisoformat(raw)
        except ValueError:
            raise ValueError(f"build_date {raw!r} is not an ISO 8601 date") from None
        if build_date.tzinfo is None:
            build_date = build_date.replace(tzinfo=UTC)
    return OpcuaIdentity(
        application_name=config.get("application_name", ""),
        manufacturer_name=config.get("manufacturer_name") or defaults.manufacturer_name,
        product_name=config.get("product_name") or defaults.product_name,
        product_uri=config.get("product_uri") or defaults.product_uri,
        software_version=config.get("software_version") or defaults.software_version,
        build_number=config.get("build_number") or defaults.build_number,
        build_date=build_date,
    )


#: The OPC UA security policy of a binding that names none: secure, as the
#: backend's scenario.OpcuaDefaultPolicy, which issues its PKI.
_OPCUA_DEFAULT_POLICY = "Basic256Sha256"


def _opcua_security(binding: ProtocolBinding) -> OpcuaSecurity:
    """Read an OPC UA binding's security: policy, mode, PKI paths, switches and users.

    Raises:
        ValueError: if a switch is not true/false, a user is not name:password,
            or the policy, mode or PKI is invalid.
    """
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
    """Read a true/false config switch the binding may leave unset (``default``).

    Raises:
        ValueError: if a set value is neither true nor false.
    """
    raw = binding.config.get(key, "")
    if raw not in ("", "true", "false"):
        raise ValueError(f"{key} {raw!r} must be true or false")
    return default if raw == "" else raw == "true"


def _canopen(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build a CANopen SDO stack on the binding's CAN interface."""
    medium = CanMedium(
        cast("CanopenRole", binding.role),
        _required(binding, "iface"),
        _number(binding, "node_id", int),
    )
    return CanopenStack(medium, backend, binding.signals, interval=_interval(binding))


def _goose(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build a positional GOOSE stack."""
    medium = EthernetMedium(
        role=cast("GooseRole", binding.role),
        iface=_required(binding, "iface"),
        dst_mac=_required(binding, "dst_mac"),
        appid=_number(binding, "appid", _hex_or_decimal),
        gocbref=_required(binding, "gocbref"),
        dataset_ref=_required(binding, "dataset_ref"),
        vlan_id=_optional(binding, "vlan_id", int, EthernetMedium.vlan_id),
        vlan_priority=_optional(binding, "vlan_priority", int, EthernetMedium.vlan_priority),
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
    role = cast("GooseRole", binding.role)
    medium = IcdMedium(
        role=role,
        iface=_required(binding, "iface"),
        model_config=_required(binding, "model_config"),
        port=_optional(binding, "port", int, IcdMedium.port),
        gocb=_required(binding, "gocb") if role == "subscriber" else "",
    )
    defaults = MmsIdentity()
    config = binding.config
    identity = MmsIdentity(
        vendor=config.get("vendor_name") or defaults.vendor,
        model=config.get("model_name") or defaults.model,
        revision=config.get("revision") or defaults.revision,
    )
    return GooseIcdStack(medium, backend, binding.signals, identity=identity)


def _mms(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build an MMS client polling an IED's data attributes."""
    endpoint = MmsEndpoint(
        host=_required(binding, "host"), port=_optional(binding, "port", int, MmsEndpoint.port)
    )
    return MmsClientStack(endpoint, backend, binding.signals, interval=_interval(binding))


def _mqtt(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build an MQTT broker, or a client in the binding's payload format.

    Raises:
        ValueError: if a broker maps points, a user is not name:password, a
            switch or number is malformed, or the client's MQTT version, format,
            Sparkplug identity or an address is invalid (Sparkplug over MQTT 5
            included).
    """
    if binding.role == "broker":
        if binding.signals:
            raise ValueError("a broker maps no points; its clients do")
        host = binding.config.get("host") or _DEFAULT_BIND_HOST
        endpoint = MqttEndpoint("broker", host, _number(binding, "port", int))
        return MqttBrokerStack(endpoint, users=_users(binding))
    endpoint = MqttEndpoint("client", _required(binding, "host"), _number(binding, "port", int))
    qos = _optional(binding, "qos", int, 0)
    if qos not in (0, 1, 2):
        raise ValueError(f"qos {qos} is not 0, 1 or 2")
    session = MqttSession(
        client_id=_required(binding, "client_id"),
        username=binding.config.get("username", ""),
        password=binding.config.get("password", ""),
        qos=qos,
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
        refresh_interval=_optional(binding, "refresh_interval", _positive, 0.0),
    )


def _dnp3(binding: ProtocolBinding, backend: IoBackend) -> ProtocolStack:
    """Build a DNP3 outstation, listening on the node, or a master dialing one.

    Raises:
        ValueError: if an address, a link address, a number or the command
            mode is invalid.
    """
    role = binding.role
    host = (
        binding.config.get("host") or _DEFAULT_BIND_HOST
        if role == "outstation"
        else _required(binding, "host")
    )
    link = Dnp3Link(
        role=role,
        host=host,
        port=_number(binding, "port", int),
        outstation_address=_optional(binding, "outstation_address", _link_address, 10),
        master_address=_optional(binding, "master_address", _link_address, 1),
    )
    return Dnp3Stack(
        link,
        backend,
        binding.signals,
        interval=_interval(binding),
        integrity_interval=_optional(
            binding, "integrity_interval", _positive, Dnp3Stack.DEFAULT_INTEGRITY_INTERVAL
        ),
        command_mode=binding.config.get("command_mode") or COMMAND_MODES[0],
        timeout=_optional(binding, "timeout", _positive, 5.0),
    )


#: The highest DNP3 link address a device may take; 0xFFF0 and above are reserved.
_MAX_LINK_ADDRESS = 0xFFEF


def _link_address(raw: str) -> int:
    """Parse a DNP3 link address, 0 to 65519.

    Raises:
        ValueError: if raw is not an integer in that range.
    """
    value = int(raw)
    if not 0 <= value <= _MAX_LINK_ADDRESS:
        raise ValueError(f"{value} is not a DNP3 link address (0-{_MAX_LINK_ADDRESS})")
    return value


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


#: Each protocol's roles and stack builder; a builder's ValueError is a bad address.
_STACK_BUILDERS: dict[
    str, tuple[tuple[str, ...], Callable[[ProtocolBinding, IoBackend], ProtocolStack]]
] = {
    _MODBUS_TCP: (_ROLES, _modbus_tcp),
    _ETHERNET_IP: (_ROLES, _ethernet_ip),
    _OPCUA: (_ROLES, _opcua),
    _CANOPEN: (_CANOPEN_ROLES, _canopen),
    _GOOSE: (_GOOSE_ROLES, _goose),
    _GOOSE_ICD: (_GOOSE_ROLES, _goose_icd),
    _MQTT: (_MQTT_ROLES, _mqtt),
    _DNP3: (_DNP3_ROLES, _dnp3),
    _MMS: (_MMS_ROLES, _mms),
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
        if (backend is not None) != (spec.openplc is not None):
            raise NodeError(
                "an openplc node runs inside the OpenPLC runtime over its image table; "
                "every other node runs over its own process memory"
            )
        memory = ProcessMemory()
        self._backend = backend if backend is not None else ProcessMemoryBackend(memory)
        self._name = spec.name
        self._stepper = _build_stepper(spec, memory)
        try:
            self._bus = _build_bus(spec, self._backend)
            self._stacks: list[ProtocolStack] = [
                _build_stack(b, self._backend) for b in spec.protocols
            ]
        except BaseException:
            # The stepper may hold a serial port or an FMU instance.
            self._stepper.close()
            raise
        # A queue, not an Event: a signal handler that sets the Event its own
        # thread is waiting on can deadlock, while SimpleQueue.put is reentrant
        self._stopped = False
        self._wake: queue.SimpleQueue[None] = queue.SimpleQueue()
        self._logger = logging.getLogger(f"runner.{spec.runtime}")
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
        except (HilError, ProgramError, ModelError, FmuError, OSError, RuntimeError) as error:
            raise NodeError(str(error)) from error
        finally:
            self._teardown()

    def _prepare(self) -> None:
        """Prepare every stack, then connect the bus."""
        for stack in self._stacks:
            stack.prepare()
            self._logger.log(TRACE, "stack prepared", extra={"stack": type(stack).__name__})
        self._bus.connect()
        self._logger.log(TRACE, "field bus connected", extra={"node": self._name})

    def _start_stacks(self) -> None:
        """Start every stack: open its transport and begin serving or polling."""
        for stack in self._stacks:
            stack.start()
            self._logger.log(TRACE, "stack started", extra={"stack": type(stack).__name__})

    def _teardown(self) -> None:
        """Release every part, best-effort; each part is safe to release unstarted."""
        self._safe(self._bus.close, "field bus")
        self._safe(self._stepper.close, "stepper")
        for stack in reversed(self._stacks):
            self._safe(stack.stop, f"{type(stack).__name__} stack")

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
        restarted node keeps the scenario's phase. An overrun skips the grid
        instants it missed instead of bursting to catch up.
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
