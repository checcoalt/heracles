"""The process twin's signals: a live reading, or a run's recorded series."""

from __future__ import annotations

import itertools
import json
from collections.abc import Iterable
from dataclasses import dataclass
from datetime import datetime


@dataclass(frozen=True, slots=True)
class SignalSample:
    """One signal's value at one instant."""

    #: The signal's value on the field bus.
    value: float
    #: The number of writes that produced the value: 0 for a signal never written, and
    #: the same as before for a repeat.
    seq: int
    #: When the run recorded it, on the wall clock; None for a live reading.
    time: datetime | None = None
    #: When the run recorded it, in nanoseconds on the host's CLOCK_MONOTONIC;
    #: None for a live reading.
    monotonic_ns: int | None = None


class SignalSeries:
    """Every recorded sample of a run's signals, in time order per signal."""

    def __init__(self, samples: dict[str, list[SignalSample]]) -> None:
        """Hold the samples of each signal, keyed by signal id."""
        self._samples = samples

    @classmethod
    def parse(cls, lines: Iterable[str]) -> SignalSeries:
        """Build the series from the lines of ``signals-N.jsonl``, in recording order.

        Each line is one tick: ``{"time", "monotonic_ns", "values": {<id>: {"value", "seq"}}}``.
        """
        samples: dict[str, list[SignalSample]] = {}
        for line in lines:
            if not line.strip():
                continue
            tick = json.loads(line)
            at = datetime.fromisoformat(tick["time"])
            monotonic_ns = tick["monotonic_ns"]
            for signal_id, value in tick["values"].items():
                sample = SignalSample(value["value"], value["seq"], at, monotonic_ns)
                samples.setdefault(signal_id, []).append(sample)
        return cls(samples)

    def ids(self) -> list[str]:
        """Return the ids of the signals the series holds, sorted."""
        return sorted(self._samples)

    def samples(self, signal_id: str) -> list[SignalSample]:
        """Return every sample of one signal, oldest first; none for an unknown id."""
        return list(self._samples.get(signal_id, []))

    def at(self, signal_id: str, when: datetime) -> SignalSample | None:
        """Return the signal's last sample taken at or before ``when``, if any."""
        last = None
        for sample in self._samples.get(signal_id, []):
            if sample.time is not None and sample.time > when:
                break
            last = sample
        return last

    def time_out_of_bounds(self, signal_id: str, low: float, high: float) -> float:
        """Return how many seconds the signal's value spent outside ``[low, high]``.

        Each sample holds until the next one, so the last sample adds nothing:
        the series does not say how long it lasted.
        """
        seconds = 0.0
        for current, following in itertools.pairwise(self._samples.get(signal_id, [])):
            if current.time is None or following.time is None:
                continue
            if not low <= current.value <= high:
                seconds += (following.time - current.time).total_seconds()
        return seconds
