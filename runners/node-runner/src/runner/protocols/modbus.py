"""Modbus TCP stack: a pymodbus server or client on the IoBackend seam.

A server publishes its ``input`` points and takes clients' writes to its
``output`` points; a client polls a remote's ``input`` points in contiguous
blocks and writes an ``output`` point when its value changes. An address is
``<space>:<offset>`` followed, in any order, by a direction (``input``, the
default, or ``output``), a register type and a scale factor. ``hr``/``ir``
points are ``int16`` (the default), ``uint16``, ``int32``, ``uint32`` or
``float32``, in the stack's ``byte_order``, and carry ``raw * scale``;
``coil``/``di`` points are bits (``bool``); ``auto`` names the space's
default. ``ir`` and ``di`` have no write function code in real Modbus, so
``output`` on them is rejected. pymodbus is
pinned to the 3.16 line; the server serves `_Datastore`, not a pymodbus
datastore, so a request outside the mapped extents gets exception 02.
"""

from __future__ import annotations

import asyncio
import logging
import struct
import threading
from collections.abc import Callable, Mapping
from dataclasses import dataclass, field
from functools import partial
from itertools import pairwise
from typing import Literal, TypeAlias

from pymodbus import ModbusDeviceIdentification
from pymodbus.client import ModbusTcpClient
from pymodbus.constants import ExcCodes
from pymodbus.exceptions import ConnectionException, ModbusException, ModbusIOException
from pymodbus.server import ModbusTcpServer
from pymodbus.server.base import ModbusBaseServer
from pymodbus.simulator import DataType, SimData, SimDevice

from runner.process_memory import SignalValue
from runner.protocols.backend import IoBackend, PointRef, SignalDType
from runner.protocols.base import (
    DEFAULT_DIRECTION,
    DEFAULT_INTERVAL,
    DIRECTIONS,
    IpMedium,
    PeriodicThread,
    ProtocolStack,
)

_logger = logging.getLogger(__name__)


#: Word/byte order of a multi-byte register value. ``ABCD`` is the Modbus
#: convention (high word first, each word big-endian); the other three exist
#: because real PLC vendors disagree -- e.g. some Schneider/Modicon-derived
#: stacks swap the word order (``CDAB``). A 16-bit value only sees the byte
#: swap within its word (``BADC``/``DCBA``).
ByteOrder = Literal["ABCD", "CDAB", "BADC", "DCBA"]
BYTE_ORDERS: tuple[ByteOrder, ...] = ("ABCD", "CDAB", "BADC", "DCBA")

#: For each byte order, the big-endian byte each wire byte takes, per value width.
_BYTE_PERMUTATIONS: dict[ByteOrder, dict[int, tuple[int, ...]]] = {
    "ABCD": {2: (0, 1), 4: (0, 1, 2, 3)},
    "CDAB": {2: (0, 1), 4: (2, 3, 0, 1)},
    "BADC": {2: (1, 0), 4: (1, 0, 3, 2)},
    "DCBA": {2: (1, 0), 4: (3, 2, 1, 0)},
}

#: Each register type's ``struct`` format (big-endian); its size sets the width.
_REGISTER_FORMATS = {"int16": "h", "uint16": "H", "int32": "i", "uint32": "I", "float32": "f"}
#: The type of a register point whose address names none: one 16-bit register,
#: as the Modbus data model defines it.
_DEFAULT_REGISTER_TYPE = "int16"
#: The only type of a coil or discrete input.
_BIT_TYPE = "bool"
#: A type qualifier meaning "the space's own default": int16 or a bit.
_AUTO_TYPE = "auto"

_SPACES = ("hr", "ir", "coil", "di")
_REGISTER_SPACES = ("hr", "ir")
#: Spaces with no write function code on the wire in real Modbus, so an
#: address naming one may not also claim the ``output`` direction.
_READ_ONLY_SPACES = ("ir", "di")
#: The size of each Modbus address space: a 16-bit wire address.
_ADDRESS_SPACE = 65536
#: The most cells one read request may carry, per the Modbus spec (FC3/FC4,
#: FC1/FC2).
_MAX_READ = {"hr": 125, "ir": 125, "coil": 2000, "di": 2000}

#: The space each data-access function code reads or writes.
_FC_SPACES = {
    1: "coil",
    5: "coil",
    15: "coil",
    2: "di",
    3: "hr",
    6: "hr",
    16: "hr",
    22: "hr",
    23: "hr",
    4: "ir",
}

#: The pymodbus client method reading each space.
_READERS = {
    "hr": "read_holding_registers",
    "ir": "read_input_registers",
    "coil": "read_coils",
    "di": "read_discrete_inputs",
}

#: Diagnostic function codes the Modbus spec defines for the serial line only
#: (Read Exception Status, Diagnostics, Get Comm Event Counter/Log, Report
#: Server ID); a TCP server answers them with exception 01, like a real one.
_SERIAL_LINE_FUNCTION_CODES = frozenset({7, 8, 11, 12, 17})


@dataclass(frozen=True)
class _Point:
    """One mapped Modbus point: where it lives, its flow, and how it is encoded."""

    space: str
    offset: int
    direction: str
    dtype: str
    scale: float

    @property
    def width(self) -> int:
        """The registers or bits the point occupies."""
        if self.dtype == _BIT_TYPE:
            return 1
        return struct.calcsize(_REGISTER_FORMATS[self.dtype]) // 2

    @property
    def ref_dtype(self) -> SignalDType:
        """The backend type: ``bool`` for a bit, ``int`` for an unscaled integer, else ``real``."""
        if self.dtype == _BIT_TYPE:
            return "bool"
        if self.dtype != "float32" and self.scale == 1:
            return "int"
        return "real"

    def label(self) -> str:
        """The point's address as ``space:offset``, for log lines."""
        return f"{self.space}:{self.offset}"


def _parse_address(address: str) -> _Point:
    """Parse ``space:<n>`` and its qualifiers (direction, type, scale, in any order).

    ``space`` is ``hr``/``ir``/``coil``/``di``; ``direction`` is ``input``
    (the default) or ``output``; a register type is one of
    `_REGISTER_FORMATS` (default ``int16``) and a bit's is ``bool``, ``auto``
    naming that default explicitly; the scale is a non-zero number (default
    1). An empty qualifier is omitted.

    Raises:
        ValueError: if the address is not a supported Modbus address, sets a
            qualifier twice, gives a bit a register type (or the reverse),
            does not fit the 16-bit address space with its width, or claims
            ``output`` on a space with no write function code (``ir``/``di``).
    """
    space, _, rest = address.partition(":")
    offset_str, _, qualifiers = rest.partition(":")
    if space not in _SPACES or not offset_str.isdigit():
        raise ValueError(
            f"unsupported modbus address {address!r} (want hr:<n>, ir:<n>, coil:<n>, or "
            "di:<n>, then optionally a direction, a type and a scale)"
        )
    found: dict[str, str] = {}
    for qualifier in filter(None, qualifiers.split(":") if qualifiers else []):
        kind = _qualifier_kind(qualifier.lower())
        if kind is None:
            raise ValueError(
                f"unrecognized qualifier {qualifier!r} in modbus address {address!r}; want a "
                f"direction {DIRECTIONS}, a type ({sorted(_REGISTER_FORMATS)} or "
                f"{_BIT_TYPE!r}) or a scale factor"
            )
        if kind in found:
            raise ValueError(f"modbus address {address!r} sets the {kind} more than once")
        found[kind] = qualifier.lower()
    is_bit = space not in _REGISTER_SPACES
    dtype = found.get("type", _AUTO_TYPE)
    if dtype == _AUTO_TYPE:
        dtype = _BIT_TYPE if is_bit else _DEFAULT_REGISTER_TYPE
    scale = float(found.get("scale", "1"))
    if scale == 0 or scale != scale or abs(scale) == float("inf"):
        raise ValueError(f"modbus address {address!r}: the scale must be a non-zero number")
    # A bit takes no register type and no scale but the neutral 1.
    if is_bit != (dtype == _BIT_TYPE) or (is_bit and scale != 1):
        raise ValueError(
            f"modbus address {address!r}: a {space} point is "
            + ("a bit, with no register type or scale" if is_bit else "a register, not a bit")
        )
    point = _Point(space, int(offset_str), found.get("direction", DEFAULT_DIRECTION), dtype, scale)
    if point.offset + point.width > _ADDRESS_SPACE:
        raise ValueError(
            f"modbus address {address!r} spans {point.width} from offset {point.offset}, "
            f"past the last address {_ADDRESS_SPACE - 1}"
        )
    if point.direction == "output" and space in _READ_ONLY_SPACES:
        raise ValueError(
            f"unsupported modbus address {address!r}: {space!r} has no write "
            "function code on the wire, so it cannot be `output`"
        )
    return point


def _qualifier_kind(qualifier: str) -> str | None:
    """Classify a lowercase qualifier as a direction, a type or a scale; None if neither."""
    if qualifier in DIRECTIONS:
        return "direction"
    if qualifier in _REGISTER_FORMATS or qualifier in (_BIT_TYPE, _AUTO_TYPE):
        return "type"
    try:
        float(qualifier)
    except ValueError:
        return None
    return "scale"


def _check_overlaps(points: Mapping[str, _Point]) -> None:
    """Reject two points whose register or bit ranges overlap in one space.

    Raises:
        ValueError: naming the first overlapping pair, in address order.
    """
    # Sorting by (space, offset) leaves any overlap between neighbours.
    ordered = sorted(points.items(), key=lambda item: (item[1].space, item[1].offset))
    for (name_a, a), (name_b, b) in pairwise(ordered):
        if a.space == b.space and b.offset < a.offset + a.width:
            raise ValueError(
                f"signals {name_a!r} ({a.label()}) and {name_b!r} ({b.label()}) "
                f"overlap: the {a.dtype} point at {a.label()} spans {a.width}"
            )


#: A raw run of one space's cells: registers (int) or bits (bool).
_Cells: TypeAlias = list[int] | list[bool]


def _extents(points: Mapping[str, _Point]) -> dict[str, int]:
    """Return each space's served length: up to the highest point's end, 0 if unmapped."""
    extents = dict.fromkeys(_SPACES, 0)
    for point in points.values():
        extents[point.space] = max(extents[point.space], point.offset + point.width)
    return extents


class _Datastore:
    """The four tables a server serves, each exactly as long as its mapped extent.

    A request reaching past a table's end, or a space with no point at all,
    gets exception 02; unmapped addresses inside the extent read as zero,
    like a PLC's contiguous register map. It stands in for pymodbus's server
    context (``async_getValues``/``async_setValues``/``device_ids``), answering
    every unit id, and is shared with the stack's sync thread under a lock.
    """

    def __init__(self, extents: Mapping[str, int]) -> None:
        """Allocate each space's zeroed table of ``extents[space]`` cells."""
        self._tables: dict[str, _Cells] = {
            space: ([False] * extents[space] if space in ("coil", "di") else [0] * extents[space])
            for space in _SPACES
        }
        self._lock = threading.Lock()

    def _range_ok(self, space: str, address: int, count: int) -> bool:
        """Whether ``count`` cells from ``address`` lie inside ``space``'s table."""
        return address >= 0 and address + count <= len(self._tables[space])

    def read(self, space: str, offset: int, count: int) -> _Cells:
        """Return a copy of ``count`` cells of ``space`` from ``offset``."""
        with self._lock:
            return list(self._tables[space][offset : offset + count])

    def write(self, space: str, offset: int, cells: _Cells) -> None:
        """Overwrite ``space``'s cells from ``offset`` with ``cells``."""
        with self._lock:
            self._tables[space][offset : offset + len(cells)] = cells  # type: ignore[assignment]

    def replace(self, space: str, offset: int, expected: _Cells, cells: _Cells) -> bool:
        """Write ``cells`` only if the table still holds ``expected`` there; return whether it did.

        Lets the sync thread publish a backend value without overwriting a
        client write that landed after it last read the wire.
        """
        with self._lock:
            table = self._tables[space]
            if table[offset : offset + len(cells)] != expected:
                return False
            table[offset : offset + len(cells)] = cells  # type: ignore[assignment]
            return True

    async def async_getValues(  # noqa: N802 -- pymodbus's context interface
        self, device_id: int, func_code: int, address: int, count: int = 1
    ) -> _Cells | ExcCodes:
        """Serve a read: the cells, or exception 01 (no space) / 02 (out of range)."""
        del device_id  # every unit id reaches the same tables
        space = _FC_SPACES.get(func_code)
        if space is None:
            return ExcCodes.ILLEGAL_FUNCTION
        if not self._range_ok(space, address, count):
            return ExcCodes.ILLEGAL_ADDRESS
        return self.read(space, address, count)

    async def async_setValues(  # noqa: N802 -- pymodbus's context interface
        self, device_id: int, func_code: int, address: int, values: _Cells
    ) -> ExcCodes | None:
        """Serve a write: store the cells, or return exception 01 / 02 as for a read."""
        del device_id  # every unit id reaches the same tables
        space = _FC_SPACES.get(func_code)
        if space is None:
            return ExcCodes.ILLEGAL_FUNCTION
        if not self._range_ok(space, address, len(values)):
            return ExcCodes.ILLEGAL_ADDRESS
        self.write(space, address, list(values))
        return None

    def device_ids(self) -> list[int]:
        """Return the unit ids served: 0, pymodbus's wildcard for any id."""
        return [0]


@dataclass(frozen=True)
class DeviceIdentity:
    """What a server answers to Read Device Identification (FC43/14).

    The Basic objects (vendor, product code, revision) are mandatory in the
    Modbus spec; the Regular ones are sent when set. The defaults name a
    generic device, not the library serving it.
    """

    vendor_name: str = "Generic Automation"
    product_code: str = "IO-100"
    revision: str = "1.0"
    vendor_url: str = ""
    product_name: str = ""
    model_name: str = ""

    def pymodbus(self) -> ModbusDeviceIdentification:
        """Return the identity as pymodbus serves it."""
        info = {
            "VendorName": self.vendor_name,
            "ProductCode": self.product_code,
            "MajorMinorRevision": self.revision,
            "VendorUrl": self.vendor_url,
            "ProductName": self.product_name,
            "ModelName": self.model_name,
        }
        return ModbusDeviceIdentification(info_name={k: v for k, v in info.items() if v})


def _build_server(
    datastore: _Datastore, medium: IpMedium, identity: DeviceIdentity
) -> ModbusBaseServer:
    """Construct the pymodbus server for medium's transport, serving ``datastore``.

    Must run inside the server's event loop, which pymodbus captures.
    """
    # pymodbus requires a SimDevice to construct a server; it is replaced by
    # the validating datastore before the server listens.
    placeholder = SimDevice(0, simdata=[SimData(0, datatype=DataType.REGISTERS)])
    server = ModbusTcpServer(
        placeholder, address=(medium.host, medium.port), identity=identity.pymodbus()
    )
    # An instance table shadows pymodbus's class-wide one, so the serial-line
    # function codes decode as unknown (exception 01) on this server only.
    server.decoder.pdu_table = {
        fc: pair
        for fc, pair in server.decoder.pdu_table.items()
        if fc not in _SERIAL_LINE_FUNCTION_CODES
    }
    server.context = datastore
    return server


class _BackgroundServer:
    """A pymodbus server run on its own asyncio loop in a daemon thread.

    pymodbus builds the server inside a running loop and serves with an async
    ``serve_forever``, so the lifecycle is owned here: the thread runs a private
    loop, and ``stop`` schedules the async ``shutdown`` onto it and joins.
    """

    def __init__(self, datastore: _Datastore, medium: IpMedium, identity: DeviceIdentity) -> None:
        """Describe the server's datastore, transport endpoint and identity."""
        self._datastore = datastore
        self._medium = medium
        self._identity = identity
        self._loop: asyncio.AbstractEventLoop | None = None
        self._server: ModbusBaseServer | None = None
        self._ready = threading.Event()
        self._error: Exception | None = None
        self._thread: threading.Thread | None = None

    def start(self) -> None:
        """Start the server thread and wait until it listens.

        Raises:
            RuntimeError: if the server cannot be built or cannot listen, or
                does not listen within 5s.
        """
        self._thread = threading.Thread(target=self._run, daemon=True)
        self._thread.start()
        if not self._ready.wait(timeout=5):
            raise RuntimeError("modbus server did not start within 5s")
        if self._error is not None:
            raise RuntimeError(f"modbus server failed to listen: {self._error}") from self._error

    def _run(self) -> None:
        """Run the server's private loop until the server shuts down."""
        self._loop = asyncio.new_event_loop()
        asyncio.set_event_loop(self._loop)
        self._loop.run_until_complete(self._serve())

    async def _serve(self) -> None:
        """Listen, signal readiness or the failure, then serve until shutdown."""
        try:
            server = _build_server(self._datastore, self._medium, self._identity)
            await server.serve_forever(background=True)
        except Exception as error:
            self._error = error
            self._ready.set()
            return
        self._server = server
        self._ready.set()
        await server.serving

    def stop(self) -> None:
        """Shut the server down and join its thread."""
        if self._loop is not None and self._server is not None:
            future = asyncio.run_coroutine_threadsafe(self._server.shutdown(), self._loop)
            future.result(timeout=5)
        if self._thread is not None:
            self._thread.join(timeout=5)
            self._thread = None


def _encode(point: _Point, value: SignalValue, byte_order: ByteOrder) -> tuple[_Cells, bool]:
    """Encode a backend value as the point's cells, in ``byte_order``.

    A register value is ``value / scale``, rounded for an integer type and
    saturated to its range, as a PLC's scaling block does. Returns the cells
    and whether the value had to be saturated.
    """
    if point.dtype == _BIT_TYPE:
        return [bool(value)], False
    fmt = _REGISTER_FORMATS[point.dtype]
    raw = float(value) / point.scale
    saturated = False
    if point.dtype != "float32":
        bits = struct.calcsize(fmt) * 8
        low, high = (0, 2**bits - 1) if fmt.isupper() else (-(2 ** (bits - 1)), 2 ** (bits - 1) - 1)
        # NaN and infinities saturate too: an integer register cannot hold them.
        rounded = (
            round(raw) if raw == raw and abs(raw) != float("inf") else (high if raw > 0 else low)
        )
        clamped = min(max(rounded, low), high)
        saturated = clamped != rounded or raw != raw
        packed = struct.pack(">" + fmt, clamped)
    else:
        packed = struct.pack(">f", raw)
    ordered = bytes(packed[i] for i in _BYTE_PERMUTATIONS[byte_order][len(packed)])
    return [int.from_bytes(ordered[i : i + 2], "big") for i in range(0, len(ordered), 2)], saturated


def _decode(point: _Point, cells: _Cells, byte_order: ByteOrder) -> SignalValue:
    """Decode a point's cells back into its backend value (see `_Point.ref_dtype`)."""
    if point.dtype == _BIT_TYPE:
        return bool(cells[0])
    ordered = b"".join(int(cell).to_bytes(2, "big") for cell in cells)
    permutation = _BYTE_PERMUTATIONS[byte_order][len(ordered)]
    # Undo the permutation: wire byte i came from big-endian byte permutation[i].
    packed = bytearray(len(ordered))
    for wire_index, source in enumerate(permutation):
        packed[source] = ordered[wire_index]
    (raw,) = struct.unpack(">" + _REGISTER_FORMATS[point.dtype], bytes(packed))
    if point.ref_dtype == "int":
        return int(raw)
    return float(raw) * point.scale


def _ref(name: str, point: _Point) -> PointRef:
    """Return the backend reference of a point, typed per `_Point.ref_dtype`."""
    return PointRef(name, point.ref_dtype)


@dataclass
class _Span:
    """One contiguous read request: a space, its first address, and the points it covers."""

    space: str
    offset: int
    count: int
    members: list[tuple[str, _Point]] = field(default_factory=list)


def _read_spans(points: Mapping[str, _Point]) -> list[_Span]:
    """Group the ``input`` points into contiguous read requests, as a SCADA master does.

    Points of one space that touch end to end share a request while it stays
    within the spec's per-request limit; a gap starts a new request, since a
    real device may answer an unmapped address with exception 02.
    """
    spans: list[_Span] = []
    inputs = sorted(
        ((name, p) for name, p in points.items() if p.direction == "input"),
        key=lambda item: (item[1].space, item[1].offset),
    )
    for name, point in inputs:
        last = spans[-1] if spans else None
        if (
            last is not None
            and last.space == point.space
            and last.offset + last.count == point.offset
            and last.count + point.width <= _MAX_READ[point.space]
        ):
            last.count += point.width
            last.members.append((name, point))
        else:
            spans.append(_Span(point.space, point.offset, point.width, [(name, point)]))
    return spans


class ModbusStack(ProtocolStack):
    """A Modbus TCP stack: serve the node's data, or poll a remote's, by role."""

    #: Default for the ``device_id`` constructor kwarg, exposed so a caller
    #: building one from an external config (e.g. `runner.node`) can fall back
    #: to the same value without duplicating the literal.
    DEFAULT_DEVICE_ID = 1
    DEFAULT_BYTE_ORDER: ByteOrder = "ABCD"

    def __init__(
        self,
        medium: IpMedium,
        backend: IoBackend,
        signals: Mapping[str, str],
        *,
        device_id: int = DEFAULT_DEVICE_ID,
        interval: float = DEFAULT_INTERVAL,
        timeout: float | None = None,
        byte_order: str = DEFAULT_BYTE_ORDER,
        identity: DeviceIdentity | None = None,
    ) -> None:
        """Wire the stack to its endpoint, backend, and signal-to-address map.

        ``device_id`` is the unit id a client addresses; a server answers
        every unit id, as most Modbus TCP devices do. ``timeout`` overrides
        pymodbus's own per-request timeout for a client role (``None`` keeps
        pymodbus's default).
        ``byte_order`` is the word and byte order the emulated device, or the
        real one a client polls, uses for its register values. ``identity``
        is what a server answers to Read Device Identification.

        Raises:
            ValueError: if an address is invalid, two points overlap, or
                ``byte_order`` is not one of `BYTE_ORDERS`.
        """
        if byte_order not in BYTE_ORDERS:
            raise ValueError(f"byte_order {byte_order!r} is not one of {BYTE_ORDERS}")
        self._medium = medium
        self._backend = backend
        self._points = {name: _parse_address(addr) for name, addr in signals.items()}
        _check_overlaps(self._points)
        self._spans = _read_spans(self._points)
        self._device_id = device_id
        self._interval = interval
        self._timeout = timeout
        self._byte_order: ByteOrder = byte_order
        self._identity = identity or DeviceIdentity()
        # Server: per output point, the (wire cells, backend value) last agreed on.
        self._output_shadow: dict[str, tuple[_Cells, SignalValue]] = {}
        # Client: per output point, the cells last written to the remote.
        self._written: dict[str, _Cells] = {}
        # Points whose backend value is currently saturated on the wire.
        self._saturated: set[str] = set()
        self._datastore: _Datastore | None = None
        self._server: _BackgroundServer | None = None
        self._client: ModbusTcpClient | None = None
        self._worker: PeriodicThread | None = None

    def start(self) -> None:
        """Begin serving (server role) or polling (client role); idempotent."""
        if self.is_running:
            return
        if self._medium.role == "server":
            self._start_server()
        else:
            self._start_client()

    def _encode_point(self, name: str, point: _Point, value: SignalValue) -> _Cells:
        """Encode a backend value for the wire, logging once when it starts or stops saturating."""
        cells, saturated = _encode(point, value, self._byte_order)
        if saturated and name not in self._saturated:
            self._saturated.add(name)
            _logger.warning(
                "modbus value saturated to its register type",
                extra={"point": name, "address": point.label(), "dtype": point.dtype},
            )
        elif not saturated and name in self._saturated:
            self._saturated.discard(name)
            _logger.info("modbus value back in range", extra={"point": name})
        return cells

    def _start_server(self) -> None:
        """Seed the datastore from the backend, start serving it, and start the sync worker."""
        datastore = _Datastore(_extents(self._points))
        # Every point starts on the wire at its backend value, so an output
        # point reads as the backend holds it before any client writes it.
        for name, point in self._points.items():
            value = self._backend.read_point(_ref(name, point))
            cells = self._encode_point(name, point, value)
            datastore.write(point.space, point.offset, cells)
            if point.direction == "output":
                self._output_shadow[name] = (cells, value)
        self._datastore = datastore
        server = _BackgroundServer(datastore, self._medium, self._identity)
        try:
            server.start()
        except Exception:
            # server.start() can raise after already spawning its background
            # thread (e.g. it never reaches "listening" within its own
            # timeout); stop it here so a caller that retries start() does
            # not leak that thread/socket behind a fresh _BackgroundServer.
            server.stop()
            raise
        self._server = server
        self._worker = PeriodicThread(self._interval, self._sync)
        self._worker.start()

    def _sync(self) -> None:
        """Publish ``input`` points backend->wire and reconcile ``output`` points both ways."""
        datastore = self._datastore
        if datastore is None:
            return
        for name, point in self._points.items():
            if point.direction == "input":
                value = self._backend.read_point(_ref(name, point))
                datastore.write(point.space, point.offset, self._encode_point(name, point, value))
            else:
                self._sync_output(datastore, name, point)

    def _sync_output(self, datastore: _Datastore, name: str, point: _Point) -> None:
        """Reconcile one ``output`` point: a client write wins, else a backend change is published.

        The wire and the backend are each compared against the pair last
        agreed on, so a client's read-modify-write starts from the backend's
        value and a client write still reaches the backend.
        """
        ref = _ref(name, point)
        last_cells, last_value = self._output_shadow[name]
        cells = datastore.read(point.space, point.offset, point.width)
        if cells != last_cells:
            # A client wrote the point since the last sync.
            self._backend.write_point(ref, _decode(point, cells, self._byte_order))
            self._output_shadow[name] = (cells, self._backend.read_point(ref))
            return
        value = self._backend.read_point(ref)
        if value == last_value:
            return
        new_cells = self._encode_point(name, point, value)
        # A client write landing between the read above and this publish is
        # kept; the next sync propagates it.
        if datastore.replace(point.space, point.offset, cells, new_cells):
            self._output_shadow[name] = (new_cells, value)

    def _start_client(self) -> None:
        """Build the pymodbus client for the medium and start the poll worker."""
        # retries=0: one unanswered request is reported at once, so a silent
        # peer costs at most one timeout per cycle (see _poll).
        kwargs: dict[str, float | int] = {"retries": 0}
        if self._timeout is not None:
            kwargs["timeout"] = self._timeout
        self._client = ModbusTcpClient(self._medium.host, port=self._medium.port, **kwargs)
        self._worker = PeriodicThread(self._interval, self._poll)
        self._worker.start()

    def _poll(self) -> bool:
        """Read the ``input`` points in contiguous blocks and write the changed ``output`` ones.

        A request the remote rejects is skipped, so it cannot starve the ones
        after it; a remote that does not answer at all abandons the cycle and
        forgets what was written, so the next connection writes every output
        again. Returns False when the remote could not be connected or stopped
        answering, so the worker retries soon.
        """
        client = self._client
        if client is None:
            return True
        if not client.connect():
            _logger.debug("modbus poll skipped: not connected", extra={"medium": str(self._medium)})
            self._written.clear()
            return False
        # Reads first, block by block, then the outputs whose value changed.
        requests: list[tuple[str, Callable[[], None]]] = [
            (f"{span.space}:{span.offset}", partial(self._poll_read, client, span))
            for span in self._spans
        ]
        requests += [
            (point.label(), partial(self._poll_write, client, name, point))
            for name, point in self._points.items()
            if point.direction == "output"
        ]
        for label, request in requests:
            try:
                request()
            except (ModbusIOException, ConnectionException) as error:
                # A timeout or lost link: the remaining requests would each
                # wait out the same timeout.
                _logger.debug(
                    "modbus poll abandoned: remote not answering",
                    extra={"address": label, "error": str(error)},
                )
                self._written.clear()
                return False
            except ModbusException as error:
                _logger.debug(
                    "modbus request skipped", extra={"address": label, "error": str(error)}
                )
        return True

    def _poll_read(self, client: ModbusTcpClient, span: _Span) -> None:
        """Read one contiguous block and write each point in it to the backend; skip an error."""
        reader = getattr(client, _READERS[span.space])
        reply = reader(span.offset, count=span.count, device_id=self._device_id)
        if reply.isError():
            return
        cells: _Cells = (
            list(reply.registers) if span.space in _REGISTER_SPACES else list(reply.bits)
        )
        for name, point in span.members:
            start = point.offset - span.offset
            value = _decode(point, cells[start : start + point.width], self._byte_order)
            self._backend.write_point(_ref(name, point), value)

    def _poll_write(self, client: ModbusTcpClient, name: str, point: _Point) -> None:
        """Write one ``output`` point to the remote when its value changed since the last write."""
        # `output` is only ever `hr` or `coil` (see _parse_address); `ir`/`di`
        # have no write function code on the wire and are rejected earlier.
        cells = self._encode_point(name, point, self._backend.read_point(_ref(name, point)))
        if self._written.get(name) == cells:
            return
        if point.space == "coil":
            reply = client.write_coil(point.offset, bool(cells[0]), device_id=self._device_id)
        elif point.width == 1:
            reply = client.write_register(point.offset, int(cells[0]), device_id=self._device_id)
        else:
            reply = client.write_registers(point.offset, cells, device_id=self._device_id)
        # A rejected write is retried next cycle; an accepted one is not repeated.
        if not reply.isError():
            self._written[name] = cells

    def stop(self) -> None:
        """Stop the worker and release the server or client; safe when stopped."""
        if self._worker is not None:
            self._worker.stop()
            self._worker = None
        if self._server is not None:
            self._server.stop()
            self._server = None
        if self._client is not None:
            self._client.close()
            self._client = None
        self._written.clear()

    @property
    def is_running(self) -> bool:
        """Whether the stack is currently serving or polling."""
        return self._worker is not None
