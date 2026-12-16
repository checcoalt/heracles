"""The node spec: the JSON the backend compiles a node into, read by the runner.

The backend writes it from ``backend/domain/deployment/runnerspec.go``. This
module checks its shape strictly (every key known, every value of its type,
exactly the runtime block the runtime names) and leaves the scenario's semantic
rules to the backend. Durations travel as integer milliseconds.
"""

from __future__ import annotations

import json
from dataclasses import dataclass
from typing import Any, cast

#: Runtimes the node-runner executes (every other runtime is deployed directly).
_RUNTIMES = frozenset({"plant", "controller", "openplc"})


class SpecError(ValueError):
    """The node spec is missing a field, has a wrong type, or is inconsistent."""


@dataclass(frozen=True)
class Plant:
    """A plant runtime spec: exactly one source (script, fmu or device) plus I/O.

    ``device`` is the logical name of a host board, used in errors; the board
    itself is always at the fixed guest path ``node._HIL_DEVICE``.
    ``handshake_timeout_ms`` is set only with a device.
    """

    script: str
    fmu: str
    device: str
    handshake_timeout_ms: int
    sensors: tuple[str, ...]
    actuators: tuple[str, ...]
    step_ms: int


@dataclass(frozen=True)
class Controller:
    """A controller runtime spec: the PLC script, its field-bus I/O, and scan interval."""

    script: str
    inputs: tuple[str, ...]
    outputs: tuple[str, ...]
    step_ms: int


@dataclass(frozen=True)
class OpenPLC:
    """An openplc runtime spec: the signal-to-variable map and field-bus I/O.

    ``io`` maps each signal name the node's protocols and field bus use to the
    IEC 61131-3 located variable it lives at in the PLC program (``%ID0``,
    ``%QX0.1``, ...). ``inputs`` are pulled from the field bus into the PLC and
    ``outputs`` pushed from it, every ``step_ms``; both name entries of ``io``.
    """

    io: dict[str, str]
    inputs: tuple[str, ...]
    outputs: tuple[str, ...]
    step_ms: int


@dataclass(frozen=True)
class ProtocolBinding:
    """A protocol the node exposes or consumes, with its signal-to-address map."""

    protocol: str
    role: str
    config: dict[str, str]
    signals: dict[str, str]


#: Levels the backend's config.toml [logging] section accepts.
_LOG_LEVELS = frozenset({"trace", "debug", "info", "warn", "error"})

#: Encodings the backend's config.toml [logging] section accepts.
_LOG_FORMATS = frozenset({"text", "json"})


@dataclass(frozen=True)
class Logging:
    """The logging block, from config.toml's ``[logging]``: level, encoding, io line cadence."""

    level: str
    format: str
    io_snapshot_interval_ms: int


@dataclass(frozen=True)
class Bus:
    """The field-bus block: ``exchange_timeout_ms`` bounds one request and its reply."""

    exchange_timeout_ms: int


@dataclass(frozen=True)
class NodeSpec:
    """A validated node spec: what the runner runs and what it speaks."""

    name: str
    runtime: str
    plant: Plant | None
    controller: Controller | None
    openplc: OpenPLC | None
    protocols: tuple[ProtocolBinding, ...]
    logging: Logging
    bus: Bus


#: The keys each object of the spec may carry.
_NODE_KEYS = frozenset(
    {"name", "runtime", "plant", "controller", "openplc", "protocols", "logging", "bus"}
)
_PLANT_KEYS = frozenset(
    {"script", "fmu", "device", "handshake_timeout_ms", "sensors", "actuators", "step_ms"}
)
_CONTROLLER_KEYS = frozenset({"script", "inputs", "outputs", "step_ms"})
_OPENPLC_KEYS = frozenset({"io", "inputs", "outputs", "step_ms"})
_BINDING_KEYS = frozenset({"protocol", "role", "config", "signals"})
_LOGGING_KEYS = frozenset({"level", "format", "io_snapshot_interval_ms"})
_BUS_KEYS = frozenset({"exchange_timeout_ms"})


def load(data: str | bytes) -> NodeSpec:
    """Parse and validate a node spec from JSON text.

    Raises:
        SpecError: if the text is not UTF-8 JSON or not a well-shaped node spec.
    """
    if isinstance(data, bytes):
        try:
            data = data.decode("utf-8")
        except UnicodeDecodeError as exc:
            raise SpecError(f"spec is not UTF-8: {exc}") from exc
    try:
        raw = json.loads(data)
    except json.JSONDecodeError as exc:
        raise SpecError(f"spec is not valid JSON: {exc}") from exc
    return _node(_Object.of(raw, "spec", _NODE_KEYS))


def load_file(path: str) -> NodeSpec:
    """Read and validate a node spec from a file.

    Raises:
        OSError: if the file cannot be read.
        SpecError: if the file is not UTF-8 JSON or not a well-shaped node spec.
    """
    with open(path, "rb") as handle:
        return load(handle.read())


def _node(spec: _Object) -> NodeSpec:
    """Build the node spec from the top-level object."""
    runtime = spec.text("runtime")
    if runtime not in _RUNTIMES:
        raise SpecError(
            f"runtime {runtime!r} is not run by the node-runner (want one of {sorted(_RUNTIMES)})"
        )
    plant = spec.optional("plant", _PLANT_KEYS)
    controller = spec.optional("controller", _CONTROLLER_KEYS)
    openplc = spec.optional("openplc", _OPENPLC_KEYS)
    # Exactly the block the runtime names
    for kind, block in (("plant", plant), ("controller", controller), ("openplc", openplc)):
        if (block is not None) != (runtime == kind):
            raise SpecError(
                f"a {kind} block is required for runtime {kind!r} and forbidden otherwise"
            )
    bus = spec.required("bus", _BUS_KEYS)
    return NodeSpec(
        name=spec.text("name"),
        runtime=runtime,
        plant=_plant(plant) if plant is not None else None,
        controller=_controller(controller) if controller is not None else None,
        openplc=_openplc(openplc) if openplc is not None else None,
        protocols=tuple(_binding(b) for b in spec.objects("protocols", _BINDING_KEYS)),
        logging=_logging(spec.required("logging", _LOGGING_KEYS)),
        bus=Bus(exchange_timeout_ms=bus.positive_int("exchange_timeout_ms")),
    )


def _plant(plant: _Object) -> Plant:
    """Build the plant block: one source, its I/O and its step."""
    script = plant.optional_text("script")
    fmu = plant.optional_text("fmu")
    device = plant.optional_text("device")
    if sum(bool(source) for source in (script, fmu, device)) != 1:
        raise SpecError("plant must set exactly one source: script, fmu or device")
    sensors = plant.texts("sensors")
    actuators = plant.texts("actuators")
    if not sensors and not actuators:
        raise SpecError("plant needs at least one sensor or actuator")
    return Plant(
        script=script,
        fmu=fmu,
        device=device,
        handshake_timeout_ms=plant.positive_int("handshake_timeout_ms") if device else 0,
        sensors=sensors,
        actuators=actuators,
        step_ms=plant.positive_int("step_ms"),
    )


def _controller(controller: _Object) -> Controller:
    """Build the controller block."""
    return Controller(
        script=controller.text("script"),
        inputs=controller.texts("inputs"),
        outputs=controller.texts("outputs"),
        step_ms=controller.positive_int("step_ms"),
    )


def _openplc(openplc: _Object) -> OpenPLC:
    """Build the openplc block, whose field-bus signals must all be mapped in io."""
    io = openplc.text_map("io")
    inputs = openplc.texts("inputs")
    outputs = openplc.texts("outputs")
    unmapped = [name for name in (*inputs, *outputs) if name not in io]
    if unmapped:
        raise SpecError(f"openplc field-bus signal(s) {unmapped} have no io entry")
    return OpenPLC(io=io, inputs=inputs, outputs=outputs, step_ms=openplc.positive_int("step_ms"))


def _logging(block: _Object) -> Logging:
    """Build the logging block from a known level and format."""
    level = block.text("level")
    if level not in _LOG_LEVELS:
        raise SpecError(f"{block.where}.level must be one of {sorted(_LOG_LEVELS)}")
    fmt = block.text("format")
    if fmt not in _LOG_FORMATS:
        raise SpecError(f"{block.where}.format must be one of {sorted(_LOG_FORMATS)}")
    return Logging(
        level=level,
        format=fmt,
        io_snapshot_interval_ms=block.positive_int("io_snapshot_interval_ms"),
    )


def _binding(binding: _Object) -> ProtocolBinding:
    """Build one protocol binding."""
    return ProtocolBinding(
        protocol=binding.text("protocol"),
        role=binding.text("role"),
        config=binding.text_map("config"),
        signals=binding.text_map("signals"),
    )


class _Object:
    """A JSON object of the spec with its path, read one typed key at a time.

    Every read raises `SpecError` naming the key by its full path.
    """

    def __init__(self, values: dict[str, Any], where: str) -> None:
        """Wrap values, found at where (``plant``, ``protocols[0]``)."""
        self._values = values
        self.where = where

    @classmethod
    def of(cls, value: object, where: str, keys: frozenset[str]) -> _Object:
        """Wrap value, which must be an object holding only keys.

        Raises:
            SpecError: if value is not an object, or holds another key.
        """
        if not isinstance(value, dict):
            raise SpecError(f"{where} must be a JSON object")
        unknown = sorted(set(value) - keys)
        if unknown:
            raise SpecError(f"{where}: unknown key {unknown[0]!r}")
        return cls(cast("dict[str, Any]", value), where)

    def _path(self, key: str) -> str:
        """Return key's full path."""
        return key if self.where == "spec" else f"{self.where}.{key}"

    def optional(self, key: str, keys: frozenset[str]) -> _Object | None:
        """Return the object at key, or None when it is absent or null."""
        value = self._values.get(key)
        return None if value is None else _Object.of(value, self._path(key), keys)

    def required(self, key: str, keys: frozenset[str]) -> _Object:
        """Return the object at key, which must be present."""
        block = self.optional(key, keys)
        if block is None:
            raise SpecError(f"a {self._path(key)} block is required")
        return block

    def objects(self, key: str, keys: frozenset[str]) -> list[_Object]:
        """Return the list of objects at key; absent is empty."""
        value = self._values.get(key, [])
        if not isinstance(value, list):
            raise SpecError(f"{self._path(key)} must be a list")
        return [_Object.of(item, f"{self._path(key)}[{i}]", keys) for i, item in enumerate(value)]

    def text(self, key: str) -> str:
        """Return the non-empty string at key."""
        value = self._values.get(key)
        if not isinstance(value, str) or not value:
            raise SpecError(f"{self._path(key)} must be a non-empty string")
        return value

    def optional_text(self, key: str) -> str:
        """Return the string at key; absent is empty."""
        value = self._values.get(key, "")
        if not isinstance(value, str):
            raise SpecError(f"{self._path(key)} must be a string")
        return value

    def positive_int(self, key: str) -> int:
        """Return the positive integer at key."""
        value = self._values.get(key)
        if not isinstance(value, int) or isinstance(value, bool) or value <= 0:
            raise SpecError(f"{self._path(key)} must be a positive integer")
        return value

    def texts(self, key: str) -> tuple[str, ...]:
        """Return the list of non-empty strings at key; absent is empty."""
        value = self._values.get(key, [])
        if not isinstance(value, list) or not all(isinstance(x, str) and x for x in value):
            raise SpecError(f"{self._path(key)} must be a list of non-empty strings")
        return tuple(value)

    def text_map(self, key: str) -> dict[str, str]:
        """Return the string-to-string object at key; absent is empty."""
        value = self._values.get(key, {})
        if not isinstance(value, dict) or not all(
            isinstance(k, str) and isinstance(v, str) for k, v in value.items()
        ):
            raise SpecError(f"{self._path(key)} must be an object mapping strings to strings")
        return cast("dict[str, str]", value)
