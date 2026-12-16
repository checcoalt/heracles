"""The field-bus client: the node's side of the host's signal-loop front.

The front is a Unix socket mounted under ``/bus``. The protocol is one ASCII
request line and one reply line:

* ``GET_ALL`` -> ``VALS id=v ...``: every declared signal's latest value (zero
  before its first publication);
* ``SET_ALL id=v ...`` -> ``OK``: publish the node's outputs (an unknown id
  rejects the whole set);
* ``WAIT_START <node>`` -> ``START <ns>``: register as ready and receive the
  scenario's start instant on CLOCK_MONOTONIC, once the backend sets it;
* any error -> ``ERR <reason>``.

Values are analog: every point crosses as a ``real`` and the node's data table
(`IoBackend`) coerces it. The client owns no thread; the node loop drives it.
"""

from __future__ import annotations

import contextlib
import socket
import time
from collections.abc import Iterable, Mapping
from typing import TextIO

from runner.protocols.backend import IoBackend, PointRef

_GET_ALL = "GET_ALL"
_SET_ALL = "SET_ALL"
_WAIT_START = "WAIT_START"
_START = "START"
_VALS = "VALS"
_OK = "OK"
_ERR = "ERR"

#: How long, and how often, a dial to a peer that starts with the node is retried.
CONNECT_DEADLINE_S = 10.0
CONNECT_INTERVAL_S = 0.1


class BusError(Exception):
    """A field-bus exchange that failed: not connected, closed, or an ``ERR``."""


def dial_retry(
    path: str,
    *,
    deadline_s: float = CONNECT_DEADLINE_S,
    interval_s: float = CONNECT_INTERVAL_S,
) -> socket.socket:
    """Connect to the Unix socket at path, retrying while it is missing, refused or closed to us.

    Raises:
        OSError: if the front is still unreachable once deadline_s has
            elapsed since this call began.
    """
    deadline = time.monotonic() + deadline_s
    while True:
        conn = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        try:
            conn.connect(path)
        except (FileNotFoundError, ConnectionRefusedError, PermissionError):
            conn.close()
            if time.monotonic() >= deadline:
                raise
            time.sleep(interval_s)
            continue
        except OSError:
            conn.close()
            raise
        return conn


def _parse_vals(line: str) -> dict[str, float]:
    """Parse a ``VALS id=v ...`` reply into a name-to-value mapping.

    Raises:
        BusError: if the line is not a well-formed ``VALS`` reply.
    """
    tokens = line.split()
    if not tokens or tokens[0] != _VALS:
        raise BusError(f"expected a {_VALS} reply, got {line!r}")
    values: dict[str, float] = {}
    for token in tokens[1:]:
        name, sep, raw = token.partition("=")
        if not sep:
            raise BusError(f"malformed value token {token!r}")
        try:
            values[name] = float(raw)
        except ValueError as error:
            raise BusError(f"bad value in {token!r}") from error
    return values


def _parse_start(line: str) -> int:
    """Parse a ``START <ns>`` reply into the start instant in nanoseconds.

    Raises:
        BusError: if the line is not a well-formed ``START`` reply.
    """
    kind, _, raw = line.partition(" ")
    if kind != _START or not (raw.isascii() and raw.isdigit()):
        raise BusError(f"expected a {_START} reply, got {line!r}")
    return int(raw)


def _build_set_all(values: Mapping[str, float]) -> str:
    """Build a ``SET_ALL id=v ...`` request line (no signals is an empty image)."""
    tokens = " ".join(f"{name}={value}" for name, value in values.items())
    return f"{_SET_ALL} {tokens}".rstrip()


class BusClient:
    """A client of the host's field-bus front, bound to a node's data table.

    ``inputs`` are the signal names the node consumes (pulled from the bus into
    the table); ``outputs`` are the names it produces (pushed from the table to
    the bus). The connection is opened by ``connect`` and released by ``close``.
    """

    def __init__(
        self,
        socket_path: str,
        backend: IoBackend,
        *,
        exchange_timeout_s: float,
        inputs: Iterable[str] = (),
        outputs: Iterable[str] = (),
    ) -> None:
        """Bind to the socket path and the node's data table, with its I/O signals.

        ``exchange_timeout_s`` bounds each request/reply, so a stalled front
        fails the exchange instead of blocking the node forever.
        """
        self._path = socket_path
        self._backend = backend
        self._exchange_timeout_s = exchange_timeout_s
        self._inputs = tuple(inputs)
        self._outputs = tuple(outputs)
        self._conn: socket.socket | None = None
        self._reader: TextIO | None = None

    def connect(self) -> None:
        """Open the connection to the front, retrying until `CONNECT_DEADLINE_S`; idempotent.

        Raises:
            OSError: if the front is still unreachable at the deadline.
        """
        if self._conn is not None:
            return
        self._conn = dial_retry(
            self._path, deadline_s=CONNECT_DEADLINE_S, interval_s=CONNECT_INTERVAL_S
        )
        self._conn.settimeout(self._exchange_timeout_s)
        self._reader = self._conn.makefile("r", encoding="ascii", newline="\n")

    def interrupt(self) -> None:
        """Cut the connection short, ending the exchange in progress with a `BusError`.

        Safe from a signal handler or another thread, and when not connected:
        it is how a stop reaches a node still waiting for its start instant.
        """
        conn = self._conn
        if conn is None:
            return
        # Already closed or never connected: nothing left to cut
        with contextlib.suppress(OSError):
            conn.shutdown(socket.SHUT_RDWR)

    def close(self) -> None:
        """Release the connection; safe to call when not connected."""
        if self._reader is not None:
            self._reader.close()
            self._reader = None
        if self._conn is not None:
            self._conn.close()
            self._conn = None

    def wait_start(self, node: str) -> int:
        """Register node as ready and return the scenario's start instant, in CLOCK_MONOTONIC ns.

        It waits without the exchange timeout, until the backend sets the
        instant or `interrupt`; a late or restarted node gets the same instant.

        Raises:
            BusError: if the client is not connected, the connection was cut,
                or the front replied ``ERR`` or off-protocol.
        """
        if self._conn is None:
            raise BusError("bus client is not connected")
        self._conn.settimeout(None)
        try:
            reply = self._exchange(f"{_WAIT_START} {node}")
        finally:
            self._conn.settimeout(self._exchange_timeout_s)
        return _parse_start(reply)

    def pull(self) -> None:
        """Read the node's input signals from the bus into the node's data table.

        Raises:
            BusError: if the client is not connected, the peer closed, the
                front replied ``ERR``, or the reply omits a declared input.
        """
        if not self._inputs:
            return
        values = _parse_vals(self._exchange(_GET_ALL))
        missing = [name for name in self._inputs if name not in values]
        if missing:
            raise BusError(f"bus did not report input(s) {missing}")
        for name in self._inputs:
            self._backend.write_point(PointRef(name, "real"), values[name])

    def push(self) -> None:
        """Publish the node's output signals from the node's data table to the bus."""
        if not self._outputs:
            return
        outputs = {
            name: float(self._backend.read_point(PointRef(name, "real"))) for name in self._outputs
        }
        reply = self._exchange(_build_set_all(outputs))
        if reply != _OK:
            raise BusError(f"{_SET_ALL} rejected: {reply!r}")

    def _exchange(self, request: str) -> str:
        """Send one request line and return the stripped response line.

        Raises:
            BusError: if the client is not connected, the exchange failed or
                timed out, the peer closed, or the front replied ``ERR``.
        """
        if self._conn is None or self._reader is None:
            raise BusError("bus client is not connected")
        try:
            self._conn.sendall((request + "\n").encode("ascii"))
            line = self._reader.readline()
        except OSError as error:
            raise BusError(f"bus exchange failed: {error!r}") from error
        if not line:
            raise BusError("bus connection closed")
        line = line.strip()
        if line.startswith(_ERR):
            raise BusError(line[len(_ERR) :].strip() or "unknown error")
        return line
