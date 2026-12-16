"""Tests for the per-step timing of a node's loop against its grid."""

import pytest

from runner.step_timing import StepTiming

_MS = 1_000_000
_US = 1_000


def test_empty_window_flushes_nothing() -> None:
    """A window with no step has no record."""
    assert StepTiming(0, 100 * _MS).flush() is None


def test_rejects_a_non_positive_period() -> None:
    """The grid needs a positive period."""
    with pytest.raises(ValueError, match="positive"):
        StepTiming(0, 0)


def test_records_offsets_from_each_grid_instant() -> None:
    """Wake, read and write are microseconds after the step's own grid instant."""
    timing = StepTiming(1000 * _MS, 100 * _MS)
    timing.record(1000 * _MS, 1000 * _MS + 120 * _US, 1000 * _MS + 300 * _US, 1000 * _MS + 2 * _MS)
    timing.record(1100 * _MS, 1100 * _MS + 80 * _US, 1100 * _MS + 200 * _US, 1100 * _MS + 1 * _MS)
    assert timing.flush() == {
        "period_us": 100_000,
        "k0": 0,
        "steps": 2,
        "missed": 0,
        "skips": [],
        "late_us": [120, 80],
        "read_us": [300, 200],
        "done_us": [2000, 1000],
    }


def test_counts_grid_instants_skipped_by_an_overrun() -> None:
    """A gap in the grid is a miss, placed at the step that followed it."""
    timing = StepTiming(0, 10 * _MS)
    for k in (0, 1, 4, 5, 7):
        at = k * 10 * _MS
        timing.record(at, at, at, at)
    record = timing.flush()
    assert record is not None
    assert record["steps"] == 5
    assert record["missed"] == 3
    assert record["skips"] == [[2, 2], [4, 1]]


def test_a_late_join_is_not_a_miss() -> None:
    """The first step of a node that joined late starts its window without a miss."""
    timing = StepTiming(0, 10 * _MS)
    timing.record(50 * _MS, 50 * _MS, 50 * _MS, 50 * _MS)
    record = timing.flush()
    assert record is not None
    assert record["k0"] == 5
    assert record["missed"] == 0


def test_flush_starts_a_new_window_and_keeps_counting_gaps() -> None:
    """Each window holds only its own steps; a gap across two windows is still counted."""
    timing = StepTiming(0, 10 * _MS)
    timing.record(0, 0, 0, 0)
    first = timing.flush()
    timing.record(30 * _MS, 30 * _MS, 30 * _MS, 30 * _MS)
    second = timing.flush()
    assert first is not None and second is not None
    assert first["steps"] == 1
    assert second["k0"] == 3
    assert second["missed"] == 2
    assert second["skips"] == [[0, 2]]
    assert timing.flush() is None
