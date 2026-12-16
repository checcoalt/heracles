"""Tests for the process memory: the thread-safe signal table."""

import threading
import time

import pytest

from runner.process_memory import ProcessMemory


def test_write_then_read() -> None:
    """A written value reads back unchanged, of any signal type."""
    mem = ProcessMemory()
    mem.write("level", 4.2)
    mem.write("running", True)
    mem.write("count", 7)
    assert mem.snapshot()["level"] == 4.2
    assert mem.snapshot()["running"] is True
    assert mem.snapshot()["count"] == 7


def test_write_replaces() -> None:
    """A second write to a name replaces the first value."""
    mem = ProcessMemory()
    mem.write("level", 1.0)
    mem.write("level", 2.0)
    assert mem.snapshot()["level"] == 2.0


def test_get_returns_default_when_absent() -> None:
    """Absent names yield the default; present names yield their stored value."""
    mem = ProcessMemory()
    assert mem.get("missing") == 0.0
    assert mem.get("missing", -1.0) == -1.0
    mem.write("level", 3.0)
    assert mem.get("level", -1.0) == 3.0


def test_snapshot_is_a_copy() -> None:
    """A snapshot is a detached copy that does not alias the store."""
    mem = ProcessMemory()
    mem.write("a", 1.0)
    snap = mem.snapshot()
    snap["a"] = 99.0
    snap["b"] = 5.0
    assert mem.snapshot() == {"a": 1.0}


def test_concurrent_writes_are_all_recorded() -> None:
    """Many threads writing distinct names all land, with readers interleaving.

    Exercises the lock: every writer's final value is present, and a concurrent
    reader taking snapshots never raises.
    """
    mem = ProcessMemory()
    writers = 16
    per_writer = 500

    def write_many(index: int) -> None:
        name = f"sig{index}"
        for i in range(per_writer):
            mem.write(name, float(i))

    def read_loop(stop: threading.Event) -> None:
        while not stop.is_set():
            assert isinstance(mem.snapshot(), dict)

    stop = threading.Event()
    reader = threading.Thread(target=read_loop, args=(stop,))
    reader.start()
    threads = [threading.Thread(target=write_many, args=(i,)) for i in range(writers)]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    stop.set()
    reader.join()

    assert mem.snapshot() == {f"sig{i}": float(per_writer - 1) for i in range(writers)}


@pytest.mark.parametrize(
    ("value", "ahead_ms", "valid", "want"),
    [
        (1.0, 0, True, True),
        (1.0, 1000, True, True),
        (1.0, 5000, True, False),
        (float("nan"), 0, True, False),
        (float("inf"), 0, True, False),
        (1.0, 0, False, False),
    ],
    ids=["now", "slightly-ahead", "far-ahead", "nan", "infinite", "marked-invalid"],
)
def test_write_sample_validity(value: float, ahead_ms: int, valid: bool, want: bool) -> None:
    """A sample is valid unless marked invalid, stamped well in the future, or not finite."""
    mem = ProcessMemory()
    stamp = int(time.time() * 1000) + ahead_ms
    mem.write_sample("x", value, timestamp_ms=stamp, valid=valid)
    sample = mem.sample("x")
    assert sample.valid is want
    assert sample.timestamp_ms == stamp
    assert mem.get("x") is value


def test_sample_of_an_unwritten_name_is_an_invalid_zero() -> None:
    """A name never written samples as zero, sequence 0, never valid."""
    sample = ProcessMemory().sample("missing")
    assert (sample.value, sample.sequence, sample.valid) == (0.0, 0, False)
    assert not sample.is_valid(max_age=1e9)
