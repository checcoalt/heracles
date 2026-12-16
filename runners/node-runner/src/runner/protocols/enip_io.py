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
from typing import Any

from runner.process_memory import SignalValue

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
#: Each CIP atomic type's struct format, little-endian as CIP is.
_FORMATS = {"BOOL": "<B", "SINT": "<b", "INT": "<h", "DINT": "<i", "REAL": "<f"}

#: Connection Manager extended statuses of a refused Forward Open (CIP Vol 1, Table 3-5.29).
EXT_INVALID_CONNECTION_SIZE = 0x0109
EXT_RPI_NOT_SUPPORTED = 0x0111
EXT_INVALID_APPLICATION_PATH = 0x0117
EXT_OUT_OF_CONNECTIONS = 0x0113
#: The class 1 connections an adapter holds at once, as a real adapter's table is bounded.
MAX_CONNECTIONS = 32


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
        return sum(struct.calcsize(_FORMATS[t]) for _, t in self.members)

    def encode(self, values: Mapping[str, SignalValue]) -> bytes:
        """Encode each member's value (a missing one as zero), saturating integers to their type."""
        out = bytearray()
        for tag, cip_type in self.members:
            value = values.get(tag, 0)
            fmt = _FORMATS[cip_type]
            if cip_type == "REAL":
                out += struct.pack(fmt, float(value))
                continue
            if cip_type == "BOOL":
                out += struct.pack(fmt, 1 if value else 0)
                continue
            bits = struct.calcsize(fmt) * 8
            low, high = -(2 ** (bits - 1)), 2 ** (bits - 1) - 1
            number = float(value)
            out += struct.pack(fmt, 0 if number != number else min(max(round(number), low), high))
        return bytes(out)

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
            fmt = _FORMATS[cip_type]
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
class _Link:
    """One live class 1 connection: who it talks to, its ids, period and liveness."""

    key: tuple[int, int, int]
    peer: tuple[str, int]
    rx_id: int
    tx_id: int
    rpi: float
    timeout: float
    last_rx: float = field(default_factory=time.monotonic)
    next_tx: float = field(default_factory=time.monotonic)
    sequence: int = 0
    count: int = 0
    last_count: int | None = None


class IoExchange:
    """The UDP side of class 1 I/O, shared by adapter and scanner.

    Each link sends ``produce()`` every RPI and hands each fresh datagram it
    receives to ``consume``; a link silent past its timeout is dropped and
    reported to ``on_timeout``. ``rx_run_idle`` says whether received
    datagrams carry a run/idle header (an adapter's O->T), ``tx_run_idle``
    whether sent ones do (a scanner's O->T).
    """

    def __init__(
        self,
        host: str,
        port: int,
        *,
        produce: Callable[[], bytes],
        consume: Callable[[bytes, bool | None], None],
        rx_run_idle: bool,
        tx_run_idle: bool,
        on_timeout: Callable[[tuple[int, int, int]], None] | None = None,
    ) -> None:
        """Bind the exchange's callbacks; nothing is opened until `start`."""
        self._address = (host, port)
        self._produce = produce
        self._consume = consume
        self._rx_run_idle = rx_run_idle
        self._tx_run_idle = tx_run_idle
        self._on_timeout = on_timeout
        self._links: dict[tuple[int, int, int], _Link] = {}
        self._lock = threading.Lock()
        self._sock: socket.socket | None = None
        self._stop = threading.Event()
        self._threads: list[threading.Thread] = []

    def start(self) -> None:
        """Bind the I/O port and start the receive and produce threads.

        Raises:
            OSError: if the port cannot be bound.
        """
        sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        sock.bind(self._address)
        sock.settimeout(0.05)
        self._sock = sock
        self._stop.clear()
        self._threads = [
            threading.Thread(target=self._receive, args=(sock,), daemon=True),
            threading.Thread(target=self._transmit, args=(sock,), daemon=True),
        ]
        for thread in self._threads:
            thread.start()

    def add(
        self,
        key: tuple[int, int, int],
        peer: tuple[str, int],
        rx_id: int,
        tx_id: int,
        rpi: float,
        timeout: float,
    ) -> None:
        """Start a link to peer, receiving on rx_id and sending on tx_id every rpi seconds."""
        with self._lock:
            self._links[key] = _Link(key, peer, rx_id, tx_id, rpi, timeout)

    def remove(self, key: tuple[int, int, int]) -> bool:
        """Drop a link; return whether it existed."""
        with self._lock:
            return self._links.pop(key, None) is not None

    @property
    def links(self) -> int:
        """The number of live links."""
        with self._lock:
            return len(self._links)

    def _receive(self, sock: socket.socket) -> None:
        """Hand each datagram received on sock for a live link to consume; drop others."""
        while not self._stop.is_set():
            try:
                datagram, _peer = sock.recvfrom(1500)
            except TimeoutError:
                continue
            except OSError:
                return
            try:
                packet = decode_packet(datagram, run_idle=self._rx_run_idle)
            except ValueError as error:
                _logger.debug("enip io datagram dropped", extra={"error": str(error)})
                continue
            with self._lock:
                link = next(
                    (k for k in self._links.values() if k.rx_id == packet.connection_id), None
                )
                if link is None:
                    continue
                link.last_rx = time.monotonic()
                # A repeated sequence count carries no new data
                fresh = packet.count != link.last_count
                link.last_count = packet.count
            if fresh:
                try:
                    self._consume(packet.data, packet.run)
                except ValueError as error:
                    _logger.warning("enip io data refused", extra={"error": str(error)})

    def _transmit(self, sock: socket.socket) -> None:
        """Send each link's data on sock when due, and drop links silent past their timeout."""
        failing = False
        while not self._stop.is_set():
            now = time.monotonic()
            expired: list[tuple[int, int, int]] = []
            due: list[_Link] = []
            with self._lock:
                for link in self._links.values():
                    if now - link.last_rx > link.timeout:
                        expired.append(link.key)
                    elif now >= link.next_tx:
                        link.next_tx = now + link.rpi
                        link.sequence += 1
                        link.count = (link.count + 1) & 0xFFFF
                        due.append(link)
                for key in expired:
                    del self._links[key]
            for key in expired:
                _logger.warning("enip io connection timed out", extra={"connection": key})
                self._report_timeout(key)
            data = self._produce_once(failing) if due else None
            if due:
                failing = data is None
            if data is not None:
                for link in due:
                    datagram = encode_packet(
                        link.tx_id,
                        link.sequence,
                        link.count,
                        data,
                        run_idle=True if self._tx_run_idle else None,
                    )
                    try:
                        sock.sendto(datagram, link.peer)
                    except OSError as error:
                        _logger.debug("enip io send failed", extra={"error": str(error)})
            self._stop.wait(0.002)

    def _produce_once(self, failing: bool) -> bytes | None:
        """Return produce's data, or None when it raises.

        A failed cycle sends nothing, so a scanner whose data stops longer than
        its timeout drops the connection, as with a stalled device. Only the
        first failure of a run of them is a WARN line.
        """
        try:
            return self._produce()
        except Exception as error:
            level = logging.DEBUG if failing else logging.WARNING
            _logger.log(level, "enip io produce failed", extra={"error": repr(error)})
            return None

    def _report_timeout(self, key: tuple[int, int, int]) -> None:
        """Hand an expired link to on_timeout, logging instead of raising when it fails."""
        if self._on_timeout is None:
            return
        try:
            self._on_timeout(key)
        except Exception as error:
            _logger.warning(
                "enip io timeout callback failed", extra={"connection": key, "error": repr(error)}
            )

    def stop(self) -> None:
        """Stop the threads and close the port; safe when not started."""
        self._stop.set()
        for thread in self._threads:
            thread.join(timeout=2)
        self._threads = []
        if self._sock is not None:
            self._sock.close()
            self._sock = None
        with self._lock:
            self._links.clear()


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
