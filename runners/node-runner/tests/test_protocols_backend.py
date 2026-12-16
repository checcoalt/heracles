"""Tests for the IoBackend seam and its process-memory implementation."""

import pytest

from runner.process_memory import ProcessMemory
from runner.protocols.backend import IoBackend, PointRef, ProcessMemoryBackend


def test_write_then_read_coerces_real() -> None:
    """A real point round-trips as a float, coercing an integer input."""
    backend = ProcessMemoryBackend(ProcessMemory())
    backend.write_point(PointRef("level"), 5)
    value = backend.read_point(PointRef("level"))
    assert value == 5.0
    assert isinstance(value, float)


def test_int_and_bool_coercion() -> None:
    """Int and bool points coerce their values to the declared type."""
    backend = ProcessMemoryBackend(ProcessMemory())
    backend.write_point(PointRef("count", "int"), 3.9)
    backend.write_point(PointRef("run", "bool"), 1)
    assert backend.read_point(PointRef("count", "int")) == 3
    assert backend.read_point(PointRef("run", "bool")) is True


def test_absent_point_reads_type_zero() -> None:
    """An unwritten point reads as its type's zero value."""
    backend = ProcessMemoryBackend(ProcessMemory())
    assert backend.read_point(PointRef("a", "real")) == 0.0
    assert backend.read_point(PointRef("a", "int")) == 0
    assert backend.read_point(PointRef("a", "bool")) is False


def test_backend_writes_through_to_memory() -> None:
    """A written point is visible in the underlying process memory."""
    memory = ProcessMemory()
    backend = ProcessMemoryBackend(memory)
    backend.write_point(PointRef("level"), 2.5)
    assert memory.snapshot()["level"] == 2.5


def test_iobackend_is_abstract() -> None:
    """IoBackend cannot be instantiated directly; it is a seam."""
    with pytest.raises(TypeError):
        IoBackend()  # type: ignore[abstract]
