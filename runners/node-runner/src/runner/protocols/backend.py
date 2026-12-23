"""The I/O seam between a protocol stack and a node's local data.

A protocol stack and the field-bus client read and write a node's data table
through an `IoBackend`, so the same stacks run over any data source: a Python
plant's or controller's process memory (`ProcessMemoryBackend`, here) or an
OpenPLC runtime's image table (`runner.openplc.OpenPLCBackend`). A point is
addressed by a `PointRef` carrying its name and signal type; the backend
coerces values to that type on the way in and out, and reads an absent point as
the type's zero.
"""

from __future__ import annotations

import abc
import math
import time
from dataclasses import dataclass, replace
from typing import Literal

from runner.process_memory import PointSample, ProcessMemory, SignalValue

#: A signal's type: a real (a float on the wire), an integer, or a bit.
SignalDType = Literal["real", "int", "bool"]


@dataclass(frozen=True)
class PointRef:
    """A typed coordinate into a backend's data table."""

    name: str
    dtype: SignalDType = "real"


def coerce(value: SignalValue, dtype: SignalDType) -> SignalValue:
    """Coerce a value to a signal type."""
    if dtype == "real":
        return float(value)
    if dtype == "int":
        return int(value)
    return bool(value)


def _coerce_read(value: SignalValue, dtype: SignalDType) -> SignalValue:
    """Coerce a stored value, leaving NaN and infinity to the wire type of an int point."""
    return coerce(value, dtype) if dtype != "int" or math.isfinite(value) else value


def zero(dtype: SignalDType) -> SignalValue:
    """Return the zero value of a signal type."""
    if dtype == "real":
        return 0.0
    if dtype == "int":
        return 0
    return False


class IoBackend(abc.ABC):
    """The seam a protocol stack syncs its data table through."""

    @abc.abstractmethod
    def read_point(self, ref: PointRef) -> SignalValue:
        """Return the value at ref, typed to its dtype."""

    @abc.abstractmethod
    def write_point(self, ref: PointRef, value: SignalValue) -> None:
        """Write value to ref, coerced to its dtype."""

    def sample(self, ref: PointRef) -> PointSample:
        """Acquire from a live backend; memory backends preserve original age."""
        return PointSample(self.read_point(ref), 0, int(time.time() * 1000), time.monotonic_ns())

    def write_sample(
        self,
        ref: PointRef,
        value: SignalValue,
        *,
        timestamp_ms: int | None = None,
        valid: bool = True,
    ) -> None:
        """Write received data; backends with process memory also retain metadata."""
        self.write_point(ref, value)

    @abc.abstractmethod
    def snapshot(self) -> dict[str, SignalValue]:
        """Return every point the table holds, by name, for the node's I/O log line."""


class ProcessMemoryBackend(IoBackend):
    """An `IoBackend` bound to a node's process memory."""

    def __init__(self, memory: ProcessMemory) -> None:
        """Bind to the node's process memory."""
        self._memory = memory

    def read_point(self, ref: PointRef) -> SignalValue:
        """Read ref from process memory; an absent point reads as the type's zero."""
        return _coerce_read(self._memory.get(ref.name, zero(ref.dtype)), ref.dtype)

    def write_point(self, ref: PointRef, value: SignalValue) -> None:
        """Write value to ref in process memory, coerced to its dtype."""
        self._memory.write(ref.name, coerce(value, ref.dtype))

    def sample(self, ref: PointRef) -> PointSample:
        """Read a sample with the source's original acquisition age."""
        sample = self._memory.sample(ref.name)
        return replace(sample, value=_coerce_read(sample.value, ref.dtype))

    def write_sample(
        self,
        ref: PointRef,
        value: SignalValue,
        *,
        timestamp_ms: int | None = None,
        valid: bool = True,
    ) -> None:
        """Preserve metadata from protocol messages."""
        self._memory.write_sample(
            ref.name, coerce(value, ref.dtype), timestamp_ms=timestamp_ms, valid=valid
        )

    def snapshot(self) -> dict[str, SignalValue]:
        """Return every value in process memory."""
        return self._memory.snapshot()
