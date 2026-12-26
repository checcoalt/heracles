"""The node spec: the JSON the backend compiles a node into, read by the runner.

The backend writes it from ``backend/domain/deployment/runnerspec.go``. The
dataclasses here are its shape, and `load` reads any of them from their
annotations: every key known, every value of its type, a field without a
default present. What the values may be is checked by the backend before it
writes them. Durations travel as integer milliseconds.
"""

from __future__ import annotations

import json
from dataclasses import MISSING, dataclass, field, fields
from typing import TYPE_CHECKING, Any, ClassVar, TypeVar, get_args, get_origin, get_type_hints

if TYPE_CHECKING:
    from _typeshed import DataclassInstance

    _S = TypeVar("_S", bound=DataclassInstance)


class SpecError(ValueError):
    """The node spec is not JSON, or not of the shape the dataclasses give it."""


@dataclass(frozen=True)
class Plant:
    """A plant runtime spec: exactly one source (script, fmu or device) plus I/O.

    ``device`` is the logical name of a host board, used in errors; the board
    itself is always at the fixed guest path ``node._HIL_DEVICE``.
    ``handshake_timeout_ms`` is set only with a device.
    """

    runtime: ClassVar[str] = "plant"

    step_ms: int
    script: str = ""
    fmu: str = ""
    device: str = ""
    handshake_timeout_ms: int = 0
    sensors: tuple[str, ...] = ()
    actuators: tuple[str, ...] = ()


@dataclass(frozen=True)
class Controller:
    """A controller runtime spec: the PLC script, its field-bus I/O, and scan interval."""

    runtime: ClassVar[str] = "controller"

    script: str
    step_ms: int
    inputs: tuple[str, ...] = ()
    outputs: tuple[str, ...] = ()


@dataclass(frozen=True)
class OpenPLC:
    """An openplc runtime spec: the signal-to-variable map and field-bus I/O.

    ``io`` maps each signal name the node's protocols and field bus use to the
    IEC 61131-3 located variable it lives at in the PLC program (``%ID0``,
    ``%QX0.1``, ...). ``inputs`` are pulled from the field bus into the PLC and
    ``outputs`` pushed from it, every ``step_ms``; both name entries of ``io``.
    """

    runtime: ClassVar[str] = "openplc"

    io: dict[str, str]
    step_ms: int
    inputs: tuple[str, ...] = ()
    outputs: tuple[str, ...] = ()


@dataclass(frozen=True)
class ProtocolBinding:
    """A protocol the node exposes or consumes, with its signal-to-address map."""

    protocol: str
    role: str
    config: dict[str, str] = field(default_factory=dict)
    signals: dict[str, str] = field(default_factory=dict)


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
    """A node's spec: what the runner runs and what it speaks.

    ``block`` is the node's one runtime block. Its class is the node's kind, and
    the class's ``runtime`` both its key in the JSON and its name in the logs.
    """

    name: str
    block: Plant | Controller | OpenPLC
    logging: Logging
    bus: Bus
    protocols: tuple[ProtocolBinding, ...] = ()


def load(data: str | bytes) -> NodeSpec:
    """Read a node spec from JSON text.

    Raises:
        SpecError: if the text is not JSON or not of the spec's shape.
    """
    try:
        raw = json.loads(data)
    except ValueError as error:
        raise SpecError(f"spec is not valid JSON: {error}") from error
    if not isinstance(raw, dict):
        raise SpecError("spec must be an object")
    # The key the runtime block sits under says which of the three it is
    present = [block for block in (Plant, Controller, OpenPLC) if block.runtime in raw]
    if len(present) != 1:
        raise SpecError("a spec carries exactly one block: plant, controller or openplc")
    kind = present[0]
    block = _read(kind, raw.pop(kind.runtime), kind.runtime)
    return _read(NodeSpec, raw, "", block=block)


def load_file(path: str) -> NodeSpec:
    """Read a node spec from a file.

    Raises:
        OSError: if the file cannot be read.
        SpecError: if the file is not JSON or not of the spec's shape.
    """
    with open(path, "rb") as handle:
        return load(handle.read())


def _read(shape: type[_S], value: object, path: str, **given: object) -> _S:
    """Build a dataclass from the JSON object at path, bar the fields already given.

    Raises:
        SpecError: if value is not an object, holds a key shape has no field
            for, lacks one without a default, or holds a value of another type.
    """
    if not isinstance(value, dict):
        raise SpecError(f"{path} must be an object")
    prefix = f"{path}." if path else ""
    known = {f.name: f for f in fields(shape) if f.name not in given}
    for key in value:
        if key not in known:
            raise SpecError(f"unknown key {prefix}{key}")
    kinds = get_type_hints(shape)
    for name, f in known.items():
        if name in value:
            given[name] = _convert(kinds[name], value[name], prefix + name)
        elif f.default is MISSING and f.default_factory is MISSING:
            raise SpecError(f"{prefix}{name} is required")
    return shape(**given)


#: How an error names the JSON value a field of each type is read from.
_JSON_NAMES = {str: "a string", int: "an integer", tuple: "a list", dict: "an object"}


def _convert(kind: Any, value: object, path: str) -> object:  # noqa: ANN401 -- a type annotation
    """Return the JSON value at path as kind.

    A kind is a string, an integer, a dataclass, or a tuple or a string-keyed
    dict of one of these.

    Raises:
        SpecError: if value is of another type.
    """
    origin, args = get_origin(kind), get_args(kind)
    if origin is tuple and isinstance(value, list):
        return tuple(_convert(args[0], item, f"{path}[{i}]") for i, item in enumerate(value))
    if origin is dict and isinstance(value, dict):
        return {key: _convert(args[1], item, f"{path}.{key}") for key, item in value.items()}
    if kind not in _JSON_NAMES and origin is None:
        return _read(kind, value, path)
    # Not isinstance: a JSON true is no integer
    if type(value) is not kind:
        raise SpecError(f"{path} must be {_JSON_NAMES[origin or kind]}")
    return value
