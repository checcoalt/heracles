"""The OpenPLC bridge: the node's stacks and field bus over a PLC's image table.

An openplc node runs the upstream OpenPLC Runtime v4; the bridge is a runtime
plugin that reads the node's spec, maps each signal to an IEC 61131-3 located
variable (``OpenPLC.io``) and runs the same `NodeRuntime` a controller runs
over an `OpenPLCBackend`. The PLC scans by itself; the node's step only syncs
the field bus. `Bridge.start` returns at the node's first step, so the PLC's
first scan follows the scenario's start instant.

An address is ``%<area><size><index>[.bit][:TYPE]``: area ``I``, ``Q`` or
``M``; size ``X`` (bit), ``B``, ``W``, ``D``, ``L``; the optional IEC type
overrides the size's default (``BOOL``, ``BYTE``, ``INT``, ``REAL``,
``LREAL``). The runtime's buffer accessor reaches this module through the
plugin file the openplc-runner image carries.
"""

from __future__ import annotations

import ctypes
import json
import logging
import math
import os
import re
import struct
import threading
import time
from collections.abc import Mapping
from dataclasses import dataclass, replace
from pathlib import Path
from typing import Any, Literal, Protocol, cast

from runner import logging_setup
from runner.node import MODBUS_REGISTER_MAP, OPENPLC_REGISTER_MAP, NodeRuntime
from runner.process_memory import SignalValue
from runner.protocols.backend import IoBackend, PointRef, SignalDType, coerce_read, zero
from runner.protocols.base import Faults, saturate, to_float32
from runner.spec import NodeSpec, OpenPLC, ProtocolBinding, SpecError, load_file

#: Where the backend mounts a node's compiled spec, in every container that reads
#: one (mirrors the backend's specMount).
SPEC_PATH = "/heracles/spec.json"

#: A located variable's area: input, output or memory.
Area = Literal["I", "Q", "M"]
#: A located variable's size: a bit, a byte, a word, a double word or a long word.
Size = Literal["X", "B", "W", "D", "L"]

_ADDRESS = re.compile(r"%([IQM])([XBWDL])(\d+)(?:\.(\d+))?(?::([A-Z]+))?")

#: Bits per byte of the image table's bit area: ``%IX3.7`` is bit 7 of byte 3.
_BITS_PER_BYTE = 8

#: The IEC types each size's slot holds, its default first (mirrors the
#: backend's domain/openplc/address.go).
_TYPES: dict[Size, tuple[str, ...]] = {
    "X": ("BOOL",),
    "B": ("BYTE", "SINT", "USINT"),
    "W": ("INT", "UINT", "WORD"),
    "D": ("REAL", "DINT", "UDINT", "DWORD"),
    "L": ("LREAL", "LINT", "ULINT", "LWORD"),
}
#: Each size's width in bits.
_WIDTH: dict[Size, int] = {"X": 1, "B": 8, "W": 16, "D": 32, "L": 64}
#: The two's-complement integer types; every other integer type is unsigned.
_SIGNED = frozenset({"SINT", "INT", "DINT", "LINT"})
#: The floating-point types, by their struct format and its same-width unsigned one.
_FLOATS: dict[str, tuple[str, str]] = {"REAL": ("<f", "<I"), "LREAL": ("<d", "<Q")}

_logger = logging.getLogger("runner.openplc")


class OpenPLCError(Exception):
    """A located variable the bridge cannot address, read or write."""


@dataclass(frozen=True)
class IecAddress:
    """A parsed IEC 61131-3 located variable: area, size, index, bit and IEC type.

    ``bit`` is a bit address's bit within its byte, 0 otherwise; ``iec_type`` is
    the suffix, or the size's default.
    """

    area: Area
    size: Size
    index: int
    bit: int = 0
    iec_type: str = ""

    @property
    def dtype(self) -> SignalDType:
        """The signal type the variable holds."""
        if self.size == "X":
            return "bool"
        return "real" if self.iec_type in _FLOATS else "int"


def parse_address(text: str) -> IecAddress:
    """Parse a located variable such as ``%IX0.1``, ``%QW3``, ``%MD0`` or ``%MD1:DINT``.

    A bit (``X``) needs its bit within the byte, 0 to 7, and nothing else takes
    one; the type must be one the size holds, and the memory area has no bytes.

    Raises:
        OpenPLCError: if text is not a supported located variable.
    """
    match = _ADDRESS.fullmatch(text)
    if match is None:
        raise OpenPLCError(
            f"{text!r} is not a located variable (%<I|Q|M><X|B|W|D|L><n>[.<bit>][:<type>])"
        )
    area, size_text, index, bit, iec_type = match.groups()
    size = cast("Size", size_text)
    types = _TYPES[size]
    if iec_type is None:
        iec_type = types[0]
    elif iec_type not in types:
        raise OpenPLCError(f"{text!r}: a {size} variable holds {', '.join(types)}, not {iec_type}")
    if size == "B" and area == "M":
        raise OpenPLCError(f"{text!r}: the runtime has no memory bytes; use %MW, %MD or %ML")
    if size == "X":
        if bit is None or int(bit) >= _BITS_PER_BYTE:
            raise OpenPLCError(f"{text!r} needs a bit from 0 to 7 (%{area}X<byte>.<bit>)")
        return IecAddress(cast("Area", area), "X", int(index), int(bit), iec_type)
    if bit is not None:
        raise OpenPLCError(f"{text!r}: only a bit address (X) takes a bit")
    return IecAddress(cast("Area", area), size, int(index), 0, iec_type)


class ImageTable(Protocol):
    """The PLC image table, read and written as raw unsigned values.

    A slot reads as an unsigned value of its width -- a bit as 0 or 1, a word as
    0 to 65535 -- and `OpenPLCBackend` turns it into the variable's typed value.
    """

    def read(self, address: IecAddress) -> int:
        """Return the raw value at address.

        Raises:
            OpenPLCError: if the runtime refuses the read.
        """
        ...

    def write(self, address: IecAddress, raw: int) -> None:
        """Write the raw value to address.

        Raises:
            OpenPLCError: if the runtime refuses the write.
        """
        ...


def _from_raw(address: IecAddress, raw: int) -> SignalValue:
    """Turn a raw image-table value into the variable's typed value."""
    if address.size == "X":
        return bool(raw)
    width = _WIDTH[address.size]
    raw &= (1 << width) - 1
    if address.iec_type in _FLOATS:
        real, unsigned = _FLOATS[address.iec_type]
        return float(struct.unpack(real, struct.pack(unsigned, raw))[0])
    if address.iec_type in _SIGNED and raw >= 1 << (width - 1):
        return raw - (1 << width)
    return raw


def _to_raw(address: IecAddress, value: SignalValue) -> tuple[int, bool]:
    """Turn a value into the variable's raw image-table form; return it and whether it did not fit.

    A number stops at the limits of the variable's type, or overflows to infinity
    in a REAL; an integer variable holds its whole part, and 0 for NaN.
    """
    if address.size == "X":
        return int(bool(value)), False
    if address.iec_type in _FLOATS:
        held, overflowed = to_float32(value) if address.size == "D" else (float(value), False)
        real, unsigned = _FLOATS[address.iec_type]
        return int(struct.unpack(unsigned, struct.pack(real, held))[0]), overflowed
    width = _WIDTH[address.size]
    signed = address.iec_type in _SIGNED
    low, high = (-(1 << (width - 1)), (1 << (width - 1)) - 1) if signed else (0, (1 << width) - 1)
    held, saturated = saturate(int(value) if math.isfinite(value) else value, low, high)
    return held & ((1 << width) - 1), saturated


class OpenPLCBackend(IoBackend):
    """An `IoBackend` over a PLC's image table, through the node's signal map.

    A name with no entry in the map reads as its type's zero and a write to it
    is dropped, as an absent point is in process memory.
    """

    def __init__(self, table: ImageTable, io: Mapping[str, str]) -> None:
        """Bind to the image table, parsing every address of the signal map.

        Raises:
            OpenPLCError: if an address in io is not a supported located variable.
        """
        self._table = table
        self._points = {name: parse_address(address) for name, address in io.items()}
        self._faults = Faults("openplc")

    def read_point(self, ref: PointRef) -> SignalValue:
        """Read ref's variable, typed to ref's dtype."""
        address = self._points.get(ref.name)
        if address is None:
            return zero(ref.dtype)
        return coerce_read(_from_raw(address, self._table.read(address)), ref.dtype)

    def write_point(self, ref: PointRef, value: SignalValue) -> None:
        """Write value to ref's variable, fitted to the variable's own type."""
        address = self._points.get(ref.name)
        if address is None:
            return
        raw, past = _to_raw(address, value)
        self._table.write(address, raw)
        fault = f"value past the limits of {address.iec_type}" if past else None
        self._faults.report(ref.name, fault)

    def snapshot(self) -> dict[str, SignalValue]:
        """Return every mapped variable, by signal name, in its own type."""
        return {
            name: _from_raw(address, self._table.read(address))
            for name, address in self._points.items()
        }


#: The accessor method family for each size, in SafeBufferAccess's naming.
_KINDS: dict[Size, str] = {"X": "bool", "B": "byte", "W": "int", "D": "dint", "L": "lint"}
#: The accessor area word for each area.
_AREAS: dict[Area, str] = {"I": "input", "Q": "output", "M": "memory"}


class NativeImageReader:
    """Read a located cell with the native image lock released before GIL reacquisition.

    Calling image_lock from Python and unlocking in a later call leaves the
    native mutex held while CPython may wait for the GIL. A single CDLL call
    acquires, copies and unlocks entirely in C instead.
    """

    def __init__(self, path: str = "/usr/local/lib/libheracles_image_read.so") -> None:
        """Load the small helper compiled by the OpenPLC image build."""
        self._lib = ctypes.CDLL(path)
        self._read = self._lib.heracles_image_read
        self._read.argtypes = [
            ctypes.c_void_p,
            ctypes.c_void_p,
            ctypes.c_void_p,
            ctypes.c_size_t,
            ctypes.c_size_t,
            ctypes.c_uint,
            ctypes.POINTER(ctypes.c_uint64),
        ]
        self._read.restype = ctypes.c_int

    def read(self, args: Any, address: IecAddress) -> int:  # noqa: ANN401 -- pinned runtime ABI
        """Copy one raw value, checking the runtime's table and index bounds."""
        count = args.buffer_size
        if not 0 <= address.index < count:
            raise OpenPLCError(f"read {_format(address)}: index outside image table")
        table = getattr(args, f"{_KINDS[address.size]}_{_AREAS[address.area]}")
        index = address.index
        width = max(1, _WIDTH[address.size] // 8)
        if address.size == "X":
            if not 0 <= address.bit < _BITS_PER_BYTE:
                raise OpenPLCError(f"read {_format(address)}: bit outside image table")
            count *= _BITS_PER_BYTE
            index = index * _BITS_PER_BYTE + address.bit
        result = ctypes.c_uint64()
        rc = self._read(
            ctypes.cast(args.image_lock, ctypes.c_void_p),
            ctypes.cast(args.image_unlock, ctypes.c_void_p),
            ctypes.cast(table, ctypes.c_void_p),
            count,
            index,
            width,
            ctypes.byref(result),
        )
        if rc != 0:
            raise OpenPLCError(f"read {_format(address)}: image cell unavailable")
        return int(result.value)


class BufferAccessTable:
    """An `ImageTable` over the OpenPLC runtime's own buffer accessor.

    Reads go through reader, which never holds the image lock while waiting for
    the GIL. Writes go through the accessor (the runtime's ``SafeBufferAccess``),
    which has one method per kind and area -- ``write_bool_output(byte, bit,
    value)`` -- each answering ``(ok, message)``; a refusal is an `OpenPLCError`.
    """

    def __init__(self, access: Any, reader: NativeImageReader) -> None:  # noqa: ANN401 -- runtime accessor
        """Wrap the runtime's buffer accessor and its native reader."""
        self._access = access
        self._reader = reader

    def read(self, address: IecAddress) -> int:
        """Read through the native reader."""
        return self._reader.read(self._access.runtime_args, address)

    def write(self, address: IecAddress, raw: int) -> None:
        """Write through ``write_<kind>_<area>``."""
        method = getattr(self._access, f"write_{_KINDS[address.size]}_{_AREAS[address.area]}")
        args = (
            (address.index, address.bit, bool(raw)) if address.size == "X" else (address.index, raw)
        )
        ok, message = method(*args)
        if not ok:
            raise OpenPLCError(f"write {_format(address)}: {message}")


def _format(address: IecAddress) -> str:
    """Render an address back as a located variable, without its type."""
    suffix = f".{address.bit}" if address.size == "X" else ""
    return f"%{address.area}{address.size}{address.index}{suffix}"


#: OpenPLC Runtime v4's own Modbus server map (its modbus_slave plugin,
#: simple_modbus.py): each served area's Modbus space and first address.
_NATIVE_SPACES: dict[tuple[Area, Size], tuple[str, int]] = {
    ("I", "X"): ("di", 0),
    ("Q", "X"): ("coil", 0),
    ("I", "W"): ("ir", 0),
    ("Q", "W"): ("hr", 0),
    ("M", "W"): ("hr", 1024),
    ("M", "D"): ("hr", 2048),
}
#: How many variables of each served size the native map holds: 8192 bits
#: (1024 bytes), 1024 words, 1024 double words.
_NATIVE_COUNT = 1024
#: The Modbus register type of each IEC type the native map serves as words.
_NATIVE_TYPES = {
    "INT": "int16",
    "UINT": "uint16",
    "WORD": "uint16",
    "DINT": "int32",
    "UDINT": "uint32",
    "DWORD": "uint32",
    "REAL": "float32",
}
#: The spaces a client may write, served as `output` points: a write reaches
#: the image table and the PLC's own changes reach the wire, as in OpenPLC.
_NATIVE_WRITABLE = frozenset({"coil", "hr"})


def native_modbus_signals(io: Mapping[str, str]) -> tuple[dict[str, str], list[str]]:
    """Map an io map onto OpenPLC's native Modbus addresses.

    Returns the Modbus address of every variable the native map serves, and
    the names it does not serve (64-bit and byte variables, %QD/%ID, and
    indexes past the map's 1024 slots), which a real OpenPLC leaves off the wire.

    Raises:
        OpenPLCError: if an io address is not a supported located variable.
    """
    signals: dict[str, str] = {}
    unserved: list[str] = []
    for name, text in io.items():
        address = parse_address(text)
        native = _NATIVE_SPACES.get((address.area, address.size))
        if native is None or address.index >= _NATIVE_COUNT:
            unserved.append(name)
            continue
        space, base = native
        direction = "output" if space in _NATIVE_WRITABLE else "input"
        if address.size == "X":
            offset = base + address.index * _BITS_PER_BYTE + address.bit
            signals[name] = f"{space}:{offset}:{direction}"
            continue
        # A double word spans two registers, high word first by default.
        offset = base + address.index * (2 if address.size == "D" else 1)
        signals[name] = f"{space}:{offset}:{direction}:{_NATIVE_TYPES[address.iec_type]}"
    return signals, unserved


def _with_native_maps(spec: NodeSpec, io: Mapping[str, str]) -> NodeSpec:
    """Replace every Modbus binding asking for OpenPLC's register map with its derived signals.

    Raises:
        OpenPLCError: if an io address is not a supported located variable.
    """
    bindings: list[ProtocolBinding] = []
    for binding in spec.protocols:
        if binding.config.get(MODBUS_REGISTER_MAP) != OPENPLC_REGISTER_MAP:
            bindings.append(binding)
            continue
        signals, unserved = native_modbus_signals(io)
        if unserved:
            _logger.info(
                "variables outside the native modbus map are not served",
                extra={"node": spec.name, "signals": ", ".join(sorted(unserved))},
            )
        config = {k: v for k, v in binding.config.items() if k != MODBUS_REGISTER_MAP}
        bindings.append(replace(binding, config=config, signals=signals))
    return replace(spec, protocols=tuple(bindings))


class Bridge:
    """The plugin's lifecycle: a fresh `NodeRuntime` between each start and stop.

    The runtime starts the plugin's loop when the PLC starts and stops it when
    the PLC stops (a program upload included), so every start builds a new
    runtime from the spec over the same image table, and runs it on its own
    thread until the matching stop. A start returns at the runtime's first
    step, holding the PLC's own scan until the node's start instant.
    """

    def __init__(
        self, table: ImageTable, spec_path: str = SPEC_PATH, *, health_path: str | None = None
    ) -> None:
        """Bind to the image table and the spec the backend mounted.

        Raises:
            SpecError: if the spec cannot be read or is not an openplc node's.
            OSError: if the spec file cannot be opened.
        """
        self._spec = load_file(spec_path)
        block = self._spec.block
        if not isinstance(block, OpenPLC):
            raise SpecError(f"a {block.runtime} block is not an openplc node's spec")
        self._io = block.io
        self._step_s = block.step_ms / 1000
        logging_setup.configure(self._spec.logging.level, self._spec.logging.format)
        self._table = table
        self._health_path = Path(health_path) if health_path else None
        self._health_at = 0.0
        self._failure: Exception | None = None
        self._runtime: NodeRuntime | None = None
        self._thread: threading.Thread | None = None

    def start(self) -> None:
        """Run a fresh runtime on a background thread, returning at its first step.

        A runtime that ends before its first step (it cannot reach the field
        bus) releases the start too, so the PLC is never held forever. A
        no-op while running.

        Raises:
            NodeError: if the spec cannot be assembled into running parts.
            OpenPLCError: if the spec's io map names an unsupported address.
        """
        if self._thread is not None:
            if self._failure is not None:
                raise OpenPLCError(str(self._failure)) from self._failure
            return
        backend = OpenPLCBackend(self._table, self._io)
        runtime = NodeRuntime(_with_native_maps(self._spec, self._io), backend)
        runtime.on_step = self._record_step
        self._failure = None
        self._runtime = runtime
        first_step = threading.Event()
        self._thread = threading.Thread(target=self._run, args=(runtime, first_step), daemon=True)
        self._thread.start()
        first_step.wait()
        if self._failure is not None:
            raise OpenPLCError(str(self._failure)) from self._failure
        _logger.info("bridge running", extra={"node": self._spec.name})

    def stop(self) -> None:
        """Stop the running runtime and wait for its thread; safe when stopped."""
        if self._runtime is not None:
            self._runtime.stop()
        if self._thread is not None:
            self._thread.join()
        self._runtime = None
        self._thread = None

    def _run(self, runtime: NodeRuntime, first_step: threading.Event) -> None:
        """Run the runtime, logging any failure instead of raising out of the thread.

        first_step is set at the runtime's first step, or when it ends
        without one.
        """
        try:
            runtime.run(first_step.set)
        except Exception as error:
            self._failure = error
            _logger.error("bridge failed", extra={"node": self._spec.name, "error": str(error)})
        finally:
            try:
                self._write_health(False)
            finally:
                first_step.set()

    def _record_step(self) -> None:
        """Refresh health only after a successful field-bus exchange and step."""
        now = time.monotonic()
        if now - self._health_at >= 1.0:
            self._health_at = now
            self._write_health(True)

    def _write_health(self, running: bool) -> None:
        """Atomically expose actual bridge execution, including asynchronous faults."""
        if self._health_path is None:
            return
        data = {
            "running": running,
            "at": time.monotonic(),
            "max_age": max(2.0, 5 * self._step_s),
            "error": str(self._failure) if self._failure else "",
        }
        path = self._health_path
        path.parent.mkdir(parents=True, exist_ok=True)
        temp = path.with_suffix(".tmp")
        temp.write_text(json.dumps(data))
        os.replace(temp, path)
