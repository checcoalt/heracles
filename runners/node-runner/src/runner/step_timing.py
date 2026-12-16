"""Per-step timing of a node's loop against its step grid.

For every step it keeps how late the loop woke past the grid instant and when
the field-bus read and write ended, as offsets from that instant, plus the grid
instants an overrun skipped. `flush` hands a window of them out as one record,
which the node logs as its ``step timing`` line.
"""

from __future__ import annotations

from typing import Any

_NS_PER_US = 1_000


class StepTiming:
    """Accumulate a node's step timing on its grid and flush it as one record per window."""

    def __init__(self, start_ns: int, period_ns: int) -> None:
        """Time steps on the grid ``start_ns + k * period_ns``.

        Raises:
            ValueError: if period_ns is not positive.
        """
        if period_ns <= 0:
            raise ValueError(f"step period must be positive, got {period_ns} ns")
        self._start_ns = start_ns
        self._period_ns = period_ns
        self._last_k: int | None = None
        self._reset()

    def _reset(self) -> None:
        """Start an empty window."""
        self._k0: int | None = None
        self._late_us: list[int] = []
        self._read_us: list[int] = []
        self._done_us: list[int] = []
        self._skips: list[list[int]] = []
        self._missed = 0

    def record(self, deadline_ns: int, woke_ns: int, read_ns: int, done_ns: int) -> None:
        """Record one step due at the grid instant deadline_ns.

        ``woke_ns`` is when the loop woke for it, ``read_ns`` when it had
        pulled its inputs from the field bus and ``done_ns`` when it had
        pushed its outputs. Grid instants between the previous step and this
        one are counted as missed; a node's first step is not compared with
        anything, so a late join is not a miss.
        """
        k = (deadline_ns - self._start_ns) // self._period_ns
        if self._k0 is None:
            self._k0 = k
        if self._last_k is not None and k > self._last_k + 1:
            gap = k - self._last_k - 1
            self._skips.append([len(self._late_us), gap])
            self._missed += gap
        self._last_k = k
        self._late_us.append((woke_ns - deadline_ns) // _NS_PER_US)
        self._read_us.append((read_ns - deadline_ns) // _NS_PER_US)
        self._done_us.append((done_ns - deadline_ns) // _NS_PER_US)

    def flush(self) -> dict[str, Any] | None:
        """Return the window's record and start a new window; None for an empty window.

        The record carries ``period_us``, ``k0`` (the grid index of the
        window's first step), ``steps``, ``missed`` (grid instants skipped),
        ``skips`` (``[position, missed]`` for each step that followed a gap)
        and, per step, ``late_us``, ``read_us`` and ``done_us``: microseconds
        from the step's grid instant to its wake, to the end of its field-bus
        read and to the end of its field-bus write.
        """
        if self._k0 is None:
            return None
        record = {
            "period_us": self._period_ns // _NS_PER_US,
            "k0": self._k0,
            "steps": len(self._late_us),
            "missed": self._missed,
            "skips": self._skips,
            "late_us": self._late_us,
            "read_us": self._read_us,
            "done_us": self._done_us,
        }
        self._reset()
        return record
