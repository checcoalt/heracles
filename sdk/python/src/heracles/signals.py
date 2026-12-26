"""The process twin's signals: a live reading, or a run's recorded series."""

from __future__ import annotations

import itertools
import json
from collections.abc import Iterable
from dataclasses import dataclass
from datetime import datetime

#: An interval of wall-clock time; an end of None is one that did not end.
Interval = tuple[datetime, datetime | None]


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

    def __init__(
        self, samples: dict[str, list[SignalSample]], pauses: Iterable[Interval] = ()
    ) -> None:
        """Hold the samples of each signal, keyed by signal id, and the run's pauses."""
        self._samples = samples
        self._pauses = tuple(pauses)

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

    def with_pauses(self, pauses: Iterable[Interval]) -> SignalSeries:
        """Return the series of a run paused in ``pauses``, which its lines do not say."""
        return SignalSeries(self._samples, pauses)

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
        the series does not say how long it lasted. The run's pauses do not
        count. Seconds are those of the monotonic clock, which nothing sets; a
        pause's length is known on the wall clock only.
        """
        seconds = 0.0
        for current, following in itertools.pairwise(self._samples.get(signal_id, [])):
            if current.monotonic_ns is None or following.monotonic_ns is None:
                continue
            if not low <= current.value <= high:
                held = (following.monotonic_ns - current.monotonic_ns) / 1e9
                seconds += max(0.0, held - self._paused(current.time, following.time))
        return seconds

    def _paused(self, since: datetime | None, until: datetime | None) -> float:
        """Return how many seconds between two samples the run was paused."""
        if since is None or until is None:
            return 0.0
        return sum(
            max(0.0, (min(until, end or until) - max(since, start)).total_seconds())
            for start, end in self._pauses
        )
