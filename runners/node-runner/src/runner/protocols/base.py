"""The protocol-stack seam: what every stack implements and the helpers they share.

A `ProtocolStack` runs one role of one protocol over a library, syncing an
`IoBackend` with the wire: `prepare` does the set-up that needs no network,
`start` opens the transport, `stop` releases it. `PeriodicThread` and
`EventLoopThread` are the two drivers the stacks run their cycles on.
"""

from __future__ import annotations

import abc
import asyncio
import contextlib
import ctypes
import errno
import logging
import math
import os
import threading
import time
from collections.abc import Callable, Collection, Coroutine
from dataclasses import dataclass
from typing import Any, Literal, TypeVar

from runner import medium
from runner.process_memory import SignalValue

_logger = logging.getLogger(__name__)

#: The directions a point may flow; an address that names none is an input.
DIRECTIONS = ("input", "output")
DEFAULT_DIRECTION = "input"

#: The poll or sync period, in seconds, of a stack whose binding sets none.
DEFAULT_INTERVAL = 1.0

#: How soon, in seconds, a client that could not reach its peer polls again,
#: when sooner than its interval: the peer may start a moment after it.
RETRY_INTERVAL = medium.CONNECT_INTERVAL_S

#: The least pause, in seconds, between two cycles longer than their interval.
_MIN_PAUSE = 0.01


def parse_qualifiers(
    address: str, types: Collection[str], default_type: str
) -> tuple[str, str, str]:
    """Parse ``"head[:type][:direction]"``, qualifiers in either order, into its three parts.

    Qualifiers are peeled from the right: only trailing ``:``-separated
    segments naming a type or a direction are qualifiers, and the rest, colons
    included, is the head (a B&R ``ns=6;s=::Program:var`` NodeId or a Rockwell
    ``Program:MainProgram.X`` tag). A type matches one of ``types`` ignoring
    case and comes back as listed there; a direction comes back lowercase. An
    omitted qualifier takes ``default_type`` or `DEFAULT_DIRECTION`.

    Raises:
        ValueError: if the head is empty, or the same kind of qualifier is
            given twice.
    """
    segments = address.split(":")
    by_key = {t.lower(): t for t in types}
    found: dict[str, str] = {}
    # Stop at the first segment from the right that is no qualifier: it belongs to the head
    while len(segments) > 1:
        lowered = segments[-1].lower()
        if lowered in by_key:
            kind, value = "type", by_key[lowered]
        elif lowered in DIRECTIONS:
            kind, value = "direction", lowered
        else:
            break
        if kind in found:
            raise ValueError(f"address {address!r} sets the {kind} more than once")
        found[kind] = value
        segments.pop()
    head = ":".join(segments)
    if not head:
        raise ValueError(f"address {address!r} has an empty name before its qualifiers")
    return head, found.get("type", default_type), found.get("direction", DEFAULT_DIRECTION)


def saturate(value: float, low: int, high: int) -> tuple[int, bool]:
    """Round value into the integer range low..high; return it and whether it did not fit.

    NaN has no nearest integer: it becomes 0 and does not fit.
    """
    if math.isnan(value):
        return 0, True
    rounded = value if math.isinf(value) else round(value)
    clamped = int(min(max(rounded, low), high))
    return clamped, clamped != rounded


def wait_for_iface(iface: str) -> None:
    """Block until iface exists in the node's network namespace.

    The backend wires a node after its container starts, so an interface can
    appear a moment after the stack that uses it.

    Raises:
        OSError: ENODEV if iface is still missing at the retry deadline.
    """
    deadline = time.monotonic() + medium.CONNECT_DEADLINE_S
    while not os.path.exists(f"/sys/class/net/{iface}"):
        if time.monotonic() >= deadline:
            raise OSError(errno.ENODEV, f"no such network interface: {iface!r}")
        time.sleep(medium.CONNECT_INTERVAL_S)


def to_float32(value: float) -> tuple[float, bool]:
    """Round value to single precision; return it and whether it overflowed to infinity."""
    single = ctypes.c_float(value).value
    return single, math.isinf(single) and not math.isinf(value)


MediumRole = Literal["server", "client"]


@dataclass(frozen=True)
class IpMedium:
    """A TCP transport endpoint: bind it as a server, or connect as a client."""

    role: MediumRole
    host: str
    port: int

    def __str__(self) -> str:
        """Return ``host:port``, as a log line names the endpoint."""
        return f"{self.host}:{self.port}"


class ProtocolStack(abc.ABC):
    """A protocol role run over a library, syncing an `IoBackend` to a transport.

    Construction wires the stack to its medium, backend, and signal map and
    touches no network; `prepare` does the rest of the set-up that needs none;
    `start` opens the transport and begins serving or polling on a background
    thread, and `stop` ends it. `prepare` and `start` are idempotent, and
    `start` prepares a stack not prepared yet. A stack is running while the
    worker of its cycle is, unless it says otherwise.
    """

    #: The thread running the stack's cycle, from `_start_worker` to `_stop_worker`.
    _worker: PeriodicThread | None = None

    def prepare(self) -> None:  # noqa: B027 -- a hook only a slow-to-build stack fills in
        """Do the set-up that needs no network ahead of `start`; nothing by default."""

    @abc.abstractmethod
    def start(self) -> None:
        """Begin serving or polling. A second call while running is a no-op."""

    @abc.abstractmethod
    def stop(self) -> None:
        """Stop and release the transport. Safe to call when not running."""

    @property
    def is_running(self) -> bool:
        """Whether the stack is currently serving or polling."""
        return self._worker is not None

    def _start_worker(self, interval: float, cycle: Callable[[], bool | None]) -> None:
        """Run cycle every interval seconds until `_stop_worker` (see `PeriodicThread`)."""
        self._worker = PeriodicThread(interval, cycle)
        self._worker.start()

    def _stop_worker(self) -> None:
        """Stop the cycle and wait for it to end; safe when not running."""
        if self._worker is not None:
            self._worker.stop()
            self._worker = None


class Faults:
    """Logs what fails in a stack when it starts to, and its recovery, not every cycle.

    A fault that goes on is not logged again when its cause changes, as an
    error's text can at every attempt. It belongs to a ``point``, to the
    ``peer`` a client talks to, or to another ``kind`` of subject the stack
    names.
    """

    def __init__(self, protocol: str) -> None:
        """Start with nothing of ``protocol`` faulty."""
        self._protocol = protocol
        self._faulty: set[tuple[str, str]] = set()
        self._lock = threading.Lock()

    def report(self, subject: str, fault: str | None, *, kind: str = "point") -> None:
        """Record subject's current fault, or None when it is healthy."""
        key = (kind, subject)
        with self._lock:
            if (key in self._faulty) == (fault is not None):
                return
            if fault is None:
                self._faulty.remove(key)
            else:
                self._faulty.add(key)
        if fault is None:
            _logger.info("%s %s recovered", self._protocol, kind, extra={kind: subject})
        else:
            _logger.warning(
                "%s %s failed", self._protocol, kind, extra={kind: subject, "error": fault}
            )


def _same(a: object, b: object) -> bool:
    """Report whether a and b are equal, two NaNs included."""
    return a == b or (a != a and b != b)


class SharedPoints:
    """Tells which side changed a point both the node and its peers write.

    A served ``output`` point is one variable, as in a device: a peer's write
    goes to the node, otherwise a value the node changed goes to the wire. Each
    side is compared with what it held when the two last agreed, so a value
    the wire rounds or encodes is no change. A server that starts begins with a
    new one: its wire is empty.
    """

    def __init__(self) -> None:
        """Start with no point agreed on: the node's value goes out first."""
        self._agreed: dict[str, tuple[object, SignalValue]] = {}

    def changed_by(
        self, name: str, wire: object, value: SignalValue
    ) -> Literal["peer", "node"] | None:
        """Return who changed name since the last `agree`, the peer when both did."""
        if name not in self._agreed:
            return "node"
        agreed_wire, agreed_value = self._agreed[name]
        if not _same(wire, agreed_wire):
            return "peer"
        return None if _same(value, agreed_value) else "node"

    def agree(self, name: str, wire: object, value: SignalValue) -> None:
        """Record what the wire and the node hold for name, now that they agree."""
        self._agreed[name] = (wire, value)


class PeriodicThread:
    """Runs a callback at once and then every interval seconds on a daemon thread.

    The interval runs from cycle start to cycle start. A cycle that overruns
    it is followed by the next one after a short pause, with no burst to catch
    up. A callback returning False (its peer unreachable) runs again after
    `RETRY_INTERVAL` when that is sooner. A callback that raises has its cycle
    skipped, and `Faults` logs it. No callback runs after `stop` returns.
    """

    def __init__(self, interval: float, callback: Callable[[], bool | None]) -> None:
        """Drive callback every interval seconds (interval must be positive)."""
        if interval <= 0:
            raise ValueError(f"interval must be positive, got {interval}")
        self._interval = interval
        self._retry = min(interval, RETRY_INTERVAL)
        self._callback = callback
        self._faults = Faults("periodic")
        self._stop = threading.Event()
        self._thread: threading.Thread | None = None

    def start(self) -> None:
        """Start the worker. A second call while running is a no-op."""
        if self._thread is not None:
            return
        self._stop.clear()
        self._thread = threading.Thread(target=self._run, daemon=True)
        self._thread.start()

    def _run(self) -> None:
        """Run the callback every interval until stopped, logging a failed cycle."""
        due = time.monotonic()
        while not self._stop.is_set():
            reached: bool | None = None
            fault: str | None = None
            try:
                reached = self._callback()
            except Exception as error:
                fault = repr(error)
            self._faults.report(self._callback.__qualname__, fault, kind="callback")
            now = time.monotonic()
            due += self._interval
            if reached is False:
                due = now + self._retry
            elif due < now:
                due = now + min(self._interval, _MIN_PAUSE)
            self._stop.wait(due - now)

    def stop(self) -> None:
        """Signal the worker and join it; safe to call when not running."""
        self._stop.set()
        if self._thread is not None:
            self._thread.join()
            self._thread = None

    @property
    def is_running(self) -> bool:
        """Whether the worker thread is currently running."""
        return self._thread is not None


_T = TypeVar("_T")

#: How long the loop thread may take to come up, and one cycle on it to finish, in seconds.
LOOP_TIMEOUT = 5.0


async def _cancel_pending() -> None:
    """Cancel every task on the running loop but the caller's and wait for them to end."""
    current = asyncio.current_task()
    pending = [task for task in asyncio.all_tasks() if task is not current]
    for task in pending:
        task.cancel()
    await asyncio.gather(*pending, return_exceptions=True)


class EventLoopThread:
    """A private asyncio loop on a daemon thread, for the async libraries (asyncua, dnp3py)."""

    def __init__(self) -> None:
        """Construct with no loop or thread running yet; call `start` first."""
        self._loop: asyncio.AbstractEventLoop | None = None
        self._thread: threading.Thread | None = None
        self._ready = threading.Event()

    def start(self) -> None:
        """Start the loop thread and wait until it is ready to accept work.

        Raises:
            RuntimeError: if the loop does not come up within `LOOP_TIMEOUT`.
        """
        self._ready.clear()
        self._thread = threading.Thread(target=self._run, daemon=True)
        self._thread.start()
        if not self._ready.wait(timeout=LOOP_TIMEOUT):
            raise RuntimeError("protocol event loop did not start within 5s")

    def _run(self) -> None:
        """Create the loop on this thread and run it until stopped."""
        self._loop = asyncio.new_event_loop()
        asyncio.set_event_loop(self._loop)
        self._ready.set()
        self._loop.run_forever()

    def run(self, coro: Coroutine[Any, Any, _T], *, timeout: float = LOOP_TIMEOUT) -> _T:
        """Run coro on the loop thread and block for its result.

        Raises:
            TimeoutError: if coro does not finish within timeout; it is then
                cancelled, so it cannot overlap the next cycle.
            RuntimeError: if the loop is not running; coro is closed unrun.
        """
        loop = self._loop
        if loop is None:
            coro.close()
            raise RuntimeError("the protocol event loop is not running")
        future = asyncio.run_coroutine_threadsafe(coro, loop)
        try:
            return future.result(timeout=timeout)
        except TimeoutError as error:
            if future.done():
                # Raised by coro itself, a library's request limit, often with no text
                raise TimeoutError(
                    str(error) or f"{coro.__qualname__} got no answer in time"
                ) from None
            future.cancel()
            raise TimeoutError(f"{coro.__qualname__} did not finish within {timeout:g}s") from None

    @property
    def running(self) -> bool:
        """Whether the loop thread is up and accepting work."""
        return self._loop is not None

    def stop(self) -> None:
        """Cancel the pending tasks, stop and close the loop, join its thread; safe unstarted."""
        loop = self._loop
        if loop is not None:
            # Libraries leave watchdog and keepalive tasks behind; end them before the loop
            with contextlib.suppress(TimeoutError):
                self.run(_cancel_pending())
            loop.call_soon_threadsafe(loop.stop)
        if self._thread is not None:
            self._thread.join(timeout=LOOP_TIMEOUT)
            stopped = not self._thread.is_alive()
            self._thread = None
            # Closing releases the selector and self-pipe; a loop still running cannot be closed
            if loop is not None and stopped:
                loop.close()
        self._loop = None
