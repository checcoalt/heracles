"""Tests for the protocol-stack base: the periodic worker helper and shared points."""

import asyncio
import math
import threading
import time

import pytest

from runner.protocols.base import (
    RETRY_INTERVAL,
    EventLoopThread,
    PeriodicThread,
    SharedPoints,
    parse_qualifiers,
    saturate,
    to_float32,
)


def test_shared_points_tell_who_changed_a_point() -> None:
    """The side that moved since the last agreement is named; the peer when both did."""
    points = SharedPoints()
    assert points.changed_by("setpoint", 0, 5.0) == "node"  # never agreed: the node's value stands
    points.agree("setpoint", 5, 5.0)
    assert points.changed_by("setpoint", 5, 5.0) is None
    assert points.changed_by("setpoint", 5, 6.0) == "node"
    assert points.changed_by("setpoint", 7, 5.0) == "peer"
    assert points.changed_by("setpoint", 7, 6.0) == "peer"


def test_shared_points_compare_each_side_with_itself() -> None:
    """A wire value that only rounds or encodes the node's is no change; points are independent."""
    points = SharedPoints()
    points.agree("a", [16576, 0], 5.0)
    points.agree("b", 5.099999904632568, 5.1)
    assert points.changed_by("a", [16576, 0], 5.0) is None
    assert points.changed_by("b", 5.099999904632568, 5.1) is None


def test_periodic_thread_runs_and_stops() -> None:
    """The worker calls back at least once and stops cleanly."""
    calls = 0
    done = threading.Event()

    def tick() -> None:
        nonlocal calls
        calls += 1
        done.set()

    worker = PeriodicThread(0.01, tick)
    assert not worker.is_running
    worker.start()
    assert worker.is_running
    assert done.wait(timeout=2)
    worker.stop()
    assert not worker.is_running
    after_stop = calls
    # No further callbacks run after stop returns.
    threading.Event().wait(0.05)
    assert calls == after_stop


def test_periodic_thread_start_is_idempotent() -> None:
    """A second start while running does not spawn a second thread."""
    worker = PeriodicThread(0.01, lambda: None)
    worker.start()
    thread = worker._thread
    worker.start()
    assert worker._thread is thread
    worker.stop()


def test_periodic_thread_rejects_nonpositive_interval() -> None:
    """A non-positive interval is rejected at construction."""
    with pytest.raises(ValueError, match="interval must be positive"):
        PeriodicThread(0, lambda: None)


def test_stop_without_start_is_safe() -> None:
    """Stopping a worker that never started does not raise."""
    PeriodicThread(0.01, lambda: None).stop()


def test_periodic_thread_survives_a_raising_callback() -> None:
    """A callback that raises is logged and skipped, not left to kill the thread.

    A stack polls a real medium, where a malformed or corrupted reply is an
    expected event (e.g. a contested RTU bus), not a bug -- one bad cycle
    must cost a stale reading, not every cycle after it.
    """
    calls = 0
    done = threading.Event()

    def flaky() -> None:
        nonlocal calls
        calls += 1
        if calls == 1:
            raise RuntimeError("simulated malformed reply")
        if calls >= 2:
            done.set()

    worker = PeriodicThread(0.01, flaky)
    worker.start()
    try:
        assert done.wait(timeout=2)
    finally:
        worker.stop()
    assert calls >= 2
    assert worker.is_running is False


def test_periodic_thread_logs_a_failed_cycle_with_its_callback(
    caplog: pytest.LogCaptureFixture,
) -> None:
    """A failing cycle is one WARN line naming the callback and error; the thread goes on."""
    calls: list[int] = []

    def flaky() -> None:
        calls.append(1)
        raise RuntimeError("bad frame")

    worker = PeriodicThread(0.01, flaky)
    with caplog.at_level("WARNING", logger="runner.protocols.base"):
        worker.start()
        deadline = time.monotonic() + 2
        while len(calls) < 2 and time.monotonic() < deadline:
            time.sleep(0.01)
        worker.stop()
    record = caplog.records[0]
    assert record.levelname == "WARNING"
    assert record.__dict__["callback"].endswith("flaky")
    assert record.__dict__["error"] == "RuntimeError('bad frame')"
    assert len(calls) >= 2


def test_periodic_thread_retries_soon_after_an_unreached_peer() -> None:
    """A callback that did not reach its peer runs again after RETRY_INTERVAL, not its interval."""
    calls: list[int] = []
    second = threading.Event()

    def poll() -> bool:
        calls.append(time.monotonic_ns())
        if len(calls) >= 2:
            second.set()
        return len(calls) > 1

    worker = PeriodicThread(30.0, poll)
    worker.start()
    try:
        assert second.wait(timeout=2)
    finally:
        worker.stop()
    assert calls[1] - calls[0] < 1_000_000_000


def test_periodic_thread_keeps_its_interval_after_a_reached_peer() -> None:
    """A callback that reached its peer runs again only after the full interval."""
    calls: list[int] = []

    def poll() -> bool:
        calls.append(1)
        return True

    worker = PeriodicThread(30.0, poll)
    worker.start()
    try:
        time.sleep(3 * RETRY_INTERVAL)
    finally:
        worker.stop()
    assert calls == [1]


@pytest.mark.parametrize(("interval", "retry"), [(30.0, RETRY_INTERVAL), (0.01, 0.01)])
def test_periodic_thread_never_retries_later_than_its_interval(
    interval: float, retry: float
) -> None:
    """The retry delay is RETRY_INTERVAL, or the interval when that is shorter."""
    assert PeriodicThread(interval, lambda: False)._retry == retry


_TYPES = ("BOOL", "DINT", "REAL")


@pytest.mark.parametrize(
    ("address", "parsed"),
    [
        ("Level", ("Level", "REAL", "input")),
        ("Level:dint", ("Level", "DINT", "input")),
        ("Level:output:BOOL", ("Level", "BOOL", "output")),
        ("Level:BOOL:OUTPUT", ("Level", "BOOL", "output")),
        # Colons inside the head stay in the head: only trailing qualifiers are peeled
        ("ns=6;s=::Program:var", ("ns=6;s=::Program:var", "REAL", "input")),
        ("ns=6;s=::Program:var:DINT:output", ("ns=6;s=::Program:var", "DINT", "output")),
        ("Program:MainProgram.X", ("Program:MainProgram.X", "REAL", "input")),
        ("Program:MainProgram.X:output", ("Program:MainProgram.X", "REAL", "output")),
        ("Tag:string", ("Tag:string", "REAL", "input")),
        # A qualifier name in the middle is part of the head
        ("A:output:B", ("A:output:B", "REAL", "input")),
        # A lone qualifier word is a name, not a qualifier
        ("output", ("output", "REAL", "input")),
    ],
)
def test_parse_qualifiers_peels_trailing_qualifiers_only(
    address: str, parsed: tuple[str, str, str]
) -> None:
    """Only trailing type/direction segments are qualifiers; the head keeps its colons."""
    assert parse_qualifiers(address, _TYPES, "REAL") == parsed


@pytest.mark.parametrize(
    ("address", "match"),
    [
        ("Level:REAL:dint", "type more than once"),
        ("Level:input:output", "direction more than once"),
        (":output", "empty name"),
    ],
)
def test_parse_qualifiers_rejects_malformed_addresses(address: str, match: str) -> None:
    """A repeated qualifier kind or an empty head raises."""
    with pytest.raises(ValueError, match=match):
        parse_qualifiers(address, _TYPES, "REAL")


def test_event_loop_run_cancels_a_timed_out_coroutine() -> None:
    """A cycle that overruns its timeout is cancelled, not left to overlap the next one."""
    loop = EventLoopThread()
    loop.start()
    cancelled = asyncio.Event()

    async def overrun() -> None:
        try:
            await asyncio.sleep(10)
        except asyncio.CancelledError:
            cancelled.set()
            raise

    async def was_cancelled() -> bool:
        await asyncio.wait_for(cancelled.wait(), timeout=2)
        return cancelled.is_set()

    try:
        with pytest.raises(TimeoutError, match=r"overrun did not finish within 0\.05s"):
            loop.run(overrun(), timeout=0.05)
        assert loop.run(was_cancelled())
    finally:
        loop.stop()


def test_event_loop_run_tells_a_timeout_inside_the_work_from_its_own() -> None:
    """A request that gave up on its own is not reported as the whole limit spent."""
    loop = EventLoopThread()
    loop.start()

    async def request() -> None:
        raise TimeoutError

    try:
        with pytest.raises(TimeoutError, match="request got no answer in time"):
            loop.run(request(), timeout=30)
    finally:
        loop.stop()


def test_event_loop_run_refuses_work_when_not_running() -> None:
    """Work handed to a loop never started, or stopped, fails instead of hanging."""
    loop = EventLoopThread()

    async def work() -> None:
        return None

    with pytest.raises(RuntimeError, match="not running"):
        loop.run(work())


def test_event_loop_stop_cancels_pending_tasks() -> None:
    """Stopping the loop cancels and awaits tasks left on it (asyncua's watchdogs)."""
    loop = EventLoopThread()
    loop.start()
    ended: list[str] = []

    async def background() -> None:
        try:
            await asyncio.sleep(10)
        except asyncio.CancelledError:
            ended.append("cancelled")
            raise

    async def spawn() -> asyncio.Task[None]:
        return asyncio.create_task(background())

    task = loop.run(spawn())
    loop.stop()
    assert ended == ["cancelled"]
    assert task.cancelled()


def test_event_loop_stop_closes_the_loop() -> None:
    """Stopping releases the loop's selector and self-pipe, not only its thread."""
    loop = EventLoopThread()
    loop.start()

    async def current() -> asyncio.AbstractEventLoop:
        return asyncio.get_running_loop()

    inner = loop.run(current())
    loop.stop()
    assert inner.is_closed()
    assert not loop.running


@pytest.mark.parametrize(
    ("value", "expected"),
    [
        (12.6, (13, False)),
        (127.4, (127, False)),
        (128, (127, True)),
        (-1e300, (-128, True)),
        (float("inf"), (127, True)),
        (float("-inf"), (-128, True)),
        (float("nan"), (0, True)),
    ],
)
def test_saturate_rounds_into_the_range(value: float, expected: tuple[int, bool]) -> None:
    """A value rounds, stops at the range's limits, and NaN becomes 0; both are flagged."""
    assert saturate(value, -128, 127) == expected


def test_saturate_keeps_a_large_integer_exact() -> None:
    """An integer beyond a double's 53 bits is not rounded through one."""
    assert saturate(2**63 - 1, -(2**63), 2**63 - 1) == (2**63 - 1, False)


def test_to_float32_overflows_to_infinity() -> None:
    """A finite value past single precision becomes infinity, flagged; infinity itself is not."""
    assert to_float32(1.5) == (1.5, False)
    assert to_float32(-1e39) == (float("-inf"), True)
    assert to_float32(float("inf")) == (float("inf"), False)


def test_periodic_thread_counts_the_interval_from_cycle_start() -> None:
    """A cycle's own duration does not lengthen the period, and an overrun starts no burst."""
    starts: list[float] = []

    def cycle() -> None:
        starts.append(time.monotonic())
        time.sleep(0.25 if len(starts) == 5 else 0.03)

    worker = PeriodicThread(0.05, cycle)
    worker.start()
    time.sleep(0.8)
    worker.stop()
    assert starts[4] - starts[0] == pytest.approx(0.2, abs=0.06)
    assert starts[5] - starts[4] >= 0.25
    assert starts[7] - starts[5] == pytest.approx(0.1, abs=0.06)


def test_shared_points_take_two_nans_as_the_same_value() -> None:
    """NaN is no change from NaN, or a point that once held it would follow the peer for ever."""
    points = SharedPoints()
    points.agree("level", math.nan, math.nan)
    assert points.changed_by("level", float("nan"), float("nan")) is None
    assert points.changed_by("level", math.nan, 6.0) == "node"
