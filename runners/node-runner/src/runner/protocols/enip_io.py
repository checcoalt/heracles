"""EtherNet/IP implicit (class 1) I/O: assemblies exchanged cyclically over UDP.

A scanner opens a class 1 connection with a Forward Open naming an adapter's
assembly objects (class 0x04): a configuration instance, the output assembly
it produces (O->T) and the input assembly it consumes (T->O). Both ends then
send one UDP datagram per requested packet interval (RPI) to the other's I/O
port (2222): a common packet format with a sequenced address item (0x8002:
connection id and sequence) and a connected data item (0x00B1: a 16-bit
sequence count, for O->T a 32-bit run/idle header, then the assembly). A
connection that receives nothing for RPI x its timeout multiplier times out.

An assembly lays its tags out in tag-name order, each little-endian in its
CIP size (BOOL one byte, SINT 1, INT 2, DINT 4, REAL 4), so two nodes mapping
the same tags agree on it.
"""

from __future__ import annotations

import logging
import socket
import struct
import threading
import time
from collections.abc import Callable, Iterable, Mapping
from dataclasses import dataclass, field
from typing import Any, ClassVar, NamedTuple

from runner.process_memory import SignalValue
from runner.protocols.backend import SignalDType
from runner.protocols.base import saturate, to_float32

_logger = logging.getLogger(__name__)

#: The UDP port class 0/1 I/O travels on.
IO_PORT = 2222
#: The assembly object's class.
ASSEMBLY_CLASS = 0x04
#: The assembly instances an adapter serves unless configured otherwise.
DEFAULT_INPUT_ASSEMBLY = 100
DEFAULT_OUTPUT_ASSEMBLY = 150
DEFAULT_CONFIG_ASSEMBLY = 151
#: The fastest RPI the Python stack honours, in microseconds; a faster
#: request is refused rather than served late.
MIN_RPI_US = 10_000
#: The run bit of an O->T run/idle header: the scanner's outputs are live.
_RUN = 0x00000001
#: Common packet format item types.
_SEQUENCED_ADDRESS = 0x8002
_CONNECTED_DATA = 0x00B1


class CipType(NamedTuple):
    """A CIP atomic type: its code (Vol 1, Appendix C), struct format and backend type."""

    code: int
    fmt: str
    dtype: SignalDType


#: The atomic types this stack serves, little-endian as CIP is. The names are
#: also the type suffixes a scenario's tag map may use.
CIP_TYPES = {
    "BOOL": CipType(0xC1, "<B", "bool"),
    "SINT": CipType(0xC2, "<b", "int"),
    "INT": CipType(0xC3, "<h", "int"),
    "DINT": CipType(0xC4, "<i", "int"),
    "REAL": CipType(0xCA, "<f", "real"),
}

#: Connection Manager extended statuses of a refused Forward Open (CIP Vol 1, Table 3-5.29).
EXT_INVALID_CONNECTION_SIZE = 0x0109
EXT_RPI_NOT_SUPPORTED = 0x0111
EXT_INVALID_APPLICATION_PATH = 0x0117
EXT_OUT_OF_CONNECTIONS = 0x0113
#: The class 1 connections an adapter holds at once, as a real adapter's table is bounded.
MAX_CONNECTIONS = 32


def fit_value(value: SignalValue, cip_type: str) -> tuple[SignalValue, bool]:
    """Fit a backend value to its CIP type; return it and whether it did not fit."""
    if cip_type == "BOOL":
        return bool(value), False
    if cip_type == "REAL":
        return to_float32(value)
    bits = struct.calcsize(CIP_TYPES[cip_type].fmt) * 8
    return saturate(value, -(2 ** (bits - 1)), 2 ** (bits - 1) - 1)


@dataclass(frozen=True)
class AssemblyLayout:
    """An assembly's tags, in tag-name order, with their CIP types."""

    members: tuple[tuple[str, str], ...]

    @classmethod
    def of(cls, tags: Iterable[tuple[str, str]]) -> AssemblyLayout:
        """Lay tags (tag name, CIP type) out in tag-name order."""
        return cls(tuple(sorted(tags)))

    @property
    def size(self) -> int:
        """The assembly's data size in bytes."""
        return sum(struct.calcsize(CIP_TYPES[t].fmt) for _, t in self.members)

    def encode(self, values: Mapping[str, SignalValue]) -> bytes:
        """Encode each member's value (a missing one as zero), already fitted by `fit_value`."""
        return b"".join(
            struct.pack(CIP_TYPES[t].fmt, values.get(tag, 0)) for tag, t in self.members
        )

    def decode(self, data: bytes) -> dict[str, SignalValue]:
        """Decode an assembly's bytes into each member's value.

        Raises:
            ValueError: if data is not exactly the assembly's size.
        """
        if len(data) != self.size:
            raise ValueError(f"assembly data is {len(data)} bytes, want {self.size}")
        values: dict[str, SignalValue] = {}
        offset = 0
        for tag, cip_type in self.members:
            fmt = CIP_TYPES[cip_type].fmt
            (raw,) = struct.unpack_from(fmt, data, offset)
            offset += struct.calcsize(fmt)
            values[tag] = bool(raw) if cip_type == "BOOL" else raw
        return values


def encode_packet(
    connection_id: int, sequence: int, count: int, data: bytes, *, run_idle: bool | None
) -> bytes:
    """Encode one class 1 datagram; run_idle None sends no run/idle header (T->O)."""
    payload = struct.pack("<H", count & 0xFFFF)
    if run_idle is not None:
        payload += struct.pack("<I", _RUN if run_idle else 0)
    payload += data
    return (
        struct.pack("<H", 2)
        + struct.pack("<HHII", _SEQUENCED_ADDRESS, 8, connection_id, sequence & 0xFFFFFFFF)
        + struct.pack("<HH", _CONNECTED_DATA, len(payload))
        + payload
    )


@dataclass(frozen=True)
class Packet:
    """A decoded class 1 datagram."""

    connection_id: int
    sequence: int
    count: int
    run: bool | None
    data: bytes


def decode_packet(datagram: bytes, *, run_idle: bool) -> Packet:
    """Decode one class 1 datagram, expecting a run/idle header when run_idle.

    Raises:
        ValueError: if the datagram is not a sequenced class 1 packet.
    """
    try:
        (items,) = struct.unpack_from("<H", datagram, 0)
        kind, length, connection_id, sequence = struct.unpack_from("<HHII", datagram, 2)
        data_kind, data_length = struct.unpack_from("<HH", datagram, 14)
    except struct.error as error:
        raise ValueError("datagram too short for a class 1 packet") from error
    if items != 2 or kind != _SEQUENCED_ADDRESS or length != 8 or data_kind != _CONNECTED_DATA:
        raise ValueError("not a sequenced class 1 packet")
    payload = datagram[18 : 18 + data_length]
    header = 6 if run_idle else 2
    if len(payload) != data_length or data_length < header:
        raise ValueError("class 1 packet truncated")
    (count,) = struct.unpack_from("<H", payload, 0)
    run = bool(struct.unpack_from("<I", payload, 2)[0] & _RUN) if run_idle else None
    return Packet(connection_id, sequence, count, run, bytes(payload[header:]))


def timeout_multiplier(code: int) -> int:
    """Return the factor a Forward Open's timeout multiplier code (0-7) names: 4 << code."""
    return 4 << min(max(code, 0), 7)


@dataclass
class IoLink:
    """One class 1 connection: who it talks to, its ids, timing and data.

    ``produce`` returns the assembly to send; ``consume`` takes each fresh one
    received and its run bit. An ``originator`` (scanner) sends a run/idle
    header and receives none; a target (adapter) is the opposite.
    """

    key: tuple[object, ...]
    peer: tuple[str, int]
    rx_id: int
    tx_id: int
    rpi: float
    timeout: float
    originator: bool
    produce: Callable[[], bytes]
    consume: Callable[[bytes, bool | None], None]
    last_rx: float = field(default_factory=time.monotonic)
    next_tx: float = field(default_factory=time.monotonic)
    sequence: int = 0
    count: int = 0
    last_count: int | None = None
    failing: bool = False

    def datagram(self) -> bytes | None:
        """Return the next datagram to send, or None when produce raises.

        A failed cycle sends nothing, so a peer whose data stops longer than
        its timeout drops the connection, as with a stalled device. Only the
        first failure of a run of them is a WARN line.
        """
        self.sequence += 1
        self.count = (self.count + 1) & 0xFFFF
        try:
            data = self.produce()
        except Exception as error:
            level = logging.DEBUG if self.failing else logging.WARNING
            _logger.log(level, "enip io produce failed", extra={"error": repr(error)})
            self.failing = True
            return None
        self.failing = False
        run_idle = True if self.originator else None
        return encode_packet(self.tx_id, self.sequence, self.count, data, run_idle=run_idle)


class IoExchange:
    """One class 1 UDP port and every connection the node's stacks exchange on it.

    Every class 1 datagram goes to one well-known port, so a node's stacks
    share one socket: with a socket each, the kernel would hand all of them to
    the last one bound. A stack takes the exchange with `acquire` and gives it
    back with `release`; a link's key starts with the stack that owns it. A
    link silent past its timeout is dropped.
    """

    _shared: ClassVar[dict[tuple[str, int], IoExchange]] = {}
    _shared_lock = threading.Lock()

    def __init__(self, address: tuple[str, int]) -> None:
        """Bind the I/O port and start the receive and produce threads.

        Raises:
            OSError: if the port cannot be bound.
        """
        self._address = address
        self._owners: set[object] = set()
        self._links: dict[tuple[object, ...], IoLink] = {}
        self._lock = threading.Lock()
        self._stop = threading.Event()
        self._sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        try:
            self._sock.bind(address)
        except OSError:
            self._sock.close()
            raise
        self._sock.settimeout(0.05)
        self._threads = [
            threading.Thread(target=self._receive, daemon=True),
            threading.Thread(target=self._transmit, daemon=True),
        ]
        for thread in self._threads:
            thread.start()

    @classmethod
    def acquire(cls, host: str, port: int, owner: object) -> IoExchange:
        """Return the exchange on host:port for owner, opening it for the first one.

        Raises:
            OSError: if the port cannot be bound.
        """
        with cls._shared_lock:
            exchange = cls._shared.get((host, port))
            if exchange is None:
                exchange = cls._shared[(host, port)] = cls((host, port))
            exchange._owners.add(owner)
            return exchange

    def release(self, owner: object) -> None:
        """Drop owner's links, and close the port once no owner is left."""
        with self._shared_lock:
            self._owners.discard(owner)
            with self._lock:
                self._links = {k: link for k, link in self._links.items() if k[0] is not owner}
            if self._owners or self._stop.is_set():
                return
            del self._shared[self._address]
            self._stop.set()
            for thread in self._threads:
                thread.join(timeout=2)
            self._sock.close()

    def add(self, link: IoLink) -> None:
        """Start exchanging on a link."""
        with self._lock:
            self._links[link.key] = link

    def remove(self, key: tuple[object, ...]) -> bool:
        """Drop a link; return whether it existed."""
        with self._lock:
            return self._links.pop(key, None) is not None

    def links(self, owner: object) -> int:
        """The number of owner's live links."""
        with self._lock:
            return sum(key[0] is owner for key in self._links)

    def _receive(self) -> None:
        """Hand each datagram received for a live link to its consume; drop others."""
        while not self._stop.is_set():
            try:
                datagram, peer = self._sock.recvfrom(1500)
            except TimeoutError:
                continue
            except OSError:
                return
            try:
                self._take(datagram, peer[0])
            except ValueError as error:
                _logger.debug("enip io datagram dropped", extra={"error": str(error)})

    def _take(self, datagram: bytes, host: str) -> None:
        """Give a datagram from host to the link it belongs to, by its sender and connection id.

        Raises:
            ValueError: if it is no class 1 packet, or not its link's size.
        """
        connection_id = int.from_bytes(datagram[6:10], "little")
        with self._lock:
            link = next(
                (k for k in self._links.values() if k.rx_id == connection_id and k.peer[0] == host),
                None,
            )
        if link is None:
            return
        packet = decode_packet(datagram, run_idle=not link.originator)
        link.last_rx = time.monotonic()
        # A repeated sequence count carries no new data
        if packet.count != link.last_count:
            link.last_count = packet.count
            link.consume(packet.data, packet.run)

    def _transmit(self) -> None:
        """Send each link's data when due, and drop links silent past their timeout."""
        while not self._stop.wait(0.002):
            now = time.monotonic()
            with self._lock:
                expired = [k for k in self._links.values() if now - k.last_rx > k.timeout]
                for link in expired:
                    del self._links[link.key]
                due = [k for k in self._links.values() if now >= k.next_tx]
            for link in expired:
                _logger.warning("enip io connection timed out", extra={"peer": link.peer[0]})
            for link in due:
                # Keep the RPI's grid; after a stall restart it from now, with no burst
                link.next_tx += link.rpi
                if link.next_tx <= now:
                    link.next_tx = now + link.rpi
                datagram = link.datagram()
                if datagram is None:
                    continue
                try:
                    self._sock.sendto(datagram, link.peer)
                except OSError as error:
                    _logger.debug("enip io send failed", extra={"error": str(error)})


@dataclass(frozen=True)
class AdapterAssemblies:
    """The assembly instances an adapter serves and their layouts."""

    input_instance: int
    output_instance: int
    config_instance: int
    inputs: AssemblyLayout
    outputs: AssemblyLayout


def connection_points(path: Any) -> list[int]:  # noqa: ANN401 -- cpppo's parsed EPATH is an untyped dotdict
    """Return a Forward Open connection path's assembly instances, in order.

    The order is the configuration instance, then the consumed (O->T) and
    produced (T->O) connection points. Returns an empty list when the path
    does not address the assembly class.
    """
    segments = list(getattr(path, "segment", None) or path.get("segment", []))
    if not segments or segments[0].get("class") != ASSEMBLY_CLASS:
        return []
    out: list[int] = []
    for segment in segments[1:]:
        for key in ("instance", "connection"):
            if key in segment:
                out.append(int(segment[key]))
    return out


def check_forward_open(
    fo: Any,  # noqa: ANN401 -- cpppo's parsed Forward Open is an untyped dotdict
    assemblies: AdapterAssemblies,
    connections: int,
) -> int | None:
    """Validate a class 1 Forward Open against the adapter's assemblies and open connections.

    Returns None when acceptable, else the Connection Manager extended status
    to refuse it with: the path's assembly instances, the two connection
    sizes (O->T: run/idle header + sequence count + outputs; T->O: sequence
    count + inputs), RPIs no faster than `MIN_RPI_US`, and room for one more
    connection than ``connections`` within `MAX_CONNECTIONS`.
    """
    points = connection_points(fo.connection_path)
    if len(points) != 3 or points[1:] != [assemblies.output_instance, assemblies.input_instance]:
        return EXT_INVALID_APPLICATION_PATH
    o_t_size = int(fo.O_T.NCP) & 0x1FF if not fo.O_T.get("large") else int(fo.O_T.NCP) & 0xFFFF
    t_o_size = int(fo.T_O.NCP) & 0x1FF if not fo.T_O.get("large") else int(fo.T_O.NCP) & 0xFFFF
    if o_t_size != 6 + assemblies.outputs.size or t_o_size != 2 + assemblies.inputs.size:
        return EXT_INVALID_CONNECTION_SIZE
    if int(fo.O_T.RPI) < MIN_RPI_US or int(fo.T_O.RPI) < MIN_RPI_US:
        return EXT_RPI_NOT_SUPPORTED
    if connections >= MAX_CONNECTIONS:
        return EXT_OUT_OF_CONNECTIONS
    return None
