"""The node's process memory: the thread-safe table of signal samples.

The runtime loop and the protocol stacks run on different threads and meet
here. Each name holds its latest sample: the value as written (types are the
`IoBackend`'s concern), a sequence number and the acquisition time that makes
freshness checks possible. One lock guards every operation.
"""

from __future__ import annotations

import math
import threading
import time
from dataclasses import dataclass

#: A signal value: an analog real, an integer, or a bit.
SignalValue = float | int | bool


@dataclass(frozen=True)
class PointSample:
    """A value with its write sequence, acquisition wall time (ms) and age at receipt.

    ``received_ns`` is CLOCK_MONOTONIC at the write, so the age keeps growing
    correctly across wall-clock steps.
    """

    value: SignalValue
    sequence: int
    timestamp_ms: int
    received_ns: int
    age_at_receive: float = 0.0
    valid: bool = True

    def age(self) -> float:
        """Return the sample's age in seconds: its age at receipt plus the time since."""
        return self.age_at_receive + max(0.0, (time.monotonic_ns() - self.received_ns) / 1e9)

    def is_valid(self, max_age: float) -> bool:
        """Report whether the sample is marked valid and no older than max_age seconds."""
        return self.valid and self.age() <= max_age


#: How far ahead of the local clock a sample's timestamp may be and still count as valid, in ms.
_FUTURE_TOLERANCE_MS = 2000


class ProcessMemory:
    """A thread-safe table of named signal samples, shared by the loop and the stacks."""

    def __init__(self) -> None:
        """Create an empty process memory."""
        self._lock = threading.Lock()
        self._samples: dict[str, PointSample] = {}

    def write(self, name: str, value: SignalValue) -> None:
        """Store a value acquired now; a constant value still advances the sequence."""
        self.write_sample(name, value)

    def write_sample(
        self,
        name: str,
        value: SignalValue,
        *,
        timestamp_ms: int | None = None,
        valid: bool = True,
    ) -> None:
        """Store a value acquired at timestamp_ms (now when None), keeping its original age.

        The sample is invalid when valid is false, when it is stamped more than
        `_FUTURE_TOLERANCE_MS` ahead, or when it is a non-finite float.
        """
        now_ms = int(time.time() * 1000)
        timestamp = now_ms if timestamp_ms is None else timestamp_ms
        age = max(0.0, (now_ms - timestamp) / 1000)
        valid = (
            valid
            and timestamp <= now_ms + _FUTURE_TOLERANCE_MS
            and not (isinstance(value, float) and not math.isfinite(value))
        )
        with self._lock:
            previous = self._samples.get(name)
            sequence = previous.sequence + 1 if previous is not None else 1
            self._samples[name] = PointSample(
                value, sequence, timestamp, time.monotonic_ns(), age, valid
            )

    def sample(self, name: str) -> PointSample:
        """Return name's latest sample; a name never written is an invalid zero."""
        with self._lock:
            sample = self._samples.get(name)
        return sample or PointSample(0.0, 0, 0, time.monotonic_ns(), valid=False)

    def get(self, name: str, default: SignalValue = 0.0) -> SignalValue:
        """Return the value stored under name, or default if there is none."""
        with self._lock:
            sample = self._samples.get(name)
        return default if sample is None else sample.value

    def snapshot(self) -> dict[str, SignalValue]:
        """Return a copy of every current value, taken atomically."""
        with self._lock:
            return {name: sample.value for name, sample in self._samples.items()}
