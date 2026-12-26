"""Tests of SignalSeries over the observer's recorded signals stream."""

from __future__ import annotations

import json
from datetime import UTC, datetime, timedelta

import pytest

from conftest import FIXTURE_RUN
from heracles import SignalSample, SignalSeries

T0 = datetime(2026, 10, 7, 12, 0, 0, tzinfo=UTC)
#: The fixture's first tick on CLOCK_MONOTONIC, 500ms before its run's start.
M0 = 4760799449337


def fixture_series() -> SignalSeries:
    """Parse the fixture run's signals stream: level 0.5, 0.75, 0.25 one second apart."""
    return SignalSeries.parse((FIXTURE_RUN / "signals-000001.jsonl").read_text().splitlines())


def test_parse_reads_every_signal_in_order() -> None:
    """Each signal gets its samples with their times, values and step."""
    series = fixture_series()
    assert series.ids() == ["flow", "level"]
    level = series.samples("level")
    assert [s.value for s in level] == [0.5, 0.75, 0.25]
    assert [s.seq for s in level] == [1, 2, 3]
    assert [s.time for s in level] == [T0, T0 + timedelta(seconds=1), T0 + timedelta(seconds=2)]
    assert [s.monotonic_ns for s in level] == [M0, M0 + 1_000_000_000, M0 + 2_000_000_000]
    assert series.samples("unknown") == []


def test_parse_places_samples_against_the_start_on_the_monotonic_clock() -> None:
    """Seconds since the run's start come from CLOCK_MONOTONIC, the start's own clock."""
    start_ns = 4761299449337
    level = fixture_series().samples("level")
    assert [(s.monotonic_ns - start_ns) / 1e9 for s in level if s.monotonic_ns] == [-0.5, 0.5, 1.5]


def test_parse_reads_one_tick() -> None:
    """A tick's value, step, wall-clock and monotonic times land in the sample."""
    line = (
        '{"time": "2026-10-07T12:00:00Z", "monotonic_ns": 7, '
        '"values": {"x": {"value": 1, "seq": 3}}}'
    )
    (sample,) = SignalSeries.parse([line]).samples("x")
    assert sample == SignalSample(1, 3, T0, 7)


def test_parse_skips_blank_lines() -> None:
    """Blank lines carry no tick."""
    tick = '{"time": "2026-10-07T12:00:00Z", "monotonic_ns": 0, "values": {}}'
    series = SignalSeries.parse(["", tick, "  "])
    assert series.ids() == []


def test_at_returns_the_last_sample_not_after() -> None:
    """A time between ticks reads the earlier tick; before the first, nothing."""
    series = fixture_series()
    sample = series.at("level", T0 + timedelta(seconds=1, milliseconds=500))
    assert sample is not None
    assert sample.value == 0.75
    last = series.at("level", T0 + timedelta(hours=1))
    assert last is not None
    assert last.value == 0.25
    assert series.at("level", T0 - timedelta(seconds=1)) is None
    assert series.at("unknown", T0) is None


def test_time_out_of_bounds_holds_each_sample_until_the_next() -> None:
    """Only the 0.75 sample is outside [0, 0.6], and it held for one second."""
    series = fixture_series()
    assert series.time_out_of_bounds("level", 0.0, 0.6) == 1.0
    assert series.time_out_of_bounds("level", 0.0, 1.0) == 0.0
    # The last sample adds nothing: how long it lasted is unknown
    assert series.time_out_of_bounds("level", 0.3, 1.0) == 0.0
    assert series.time_out_of_bounds("unknown", 0.0, 1.0) == 0.0


def test_time_out_of_bounds_ignores_untimed_samples() -> None:
    """Live readings carry no time, so they span nothing."""
    series = SignalSeries({"x": [SignalSample(5.0, 1), SignalSample(5.0, 2)]})
    assert series.time_out_of_bounds("x", 0.0, 1.0) == 0.0


def _out_of_bounds(ticks: list[tuple[float, float]]) -> list[str]:
    """Lines of a signal at 5, one per (wall seconds, monotonic seconds)."""
    start = datetime(2026, 1, 1, tzinfo=UTC)
    return [
        json.dumps(
            {
                "time": (start + timedelta(seconds=wall)).isoformat(),
                "monotonic_ns": int(monotonic * 1e9),
                "values": {"x": {"value": 5.0, "seq": 1}},
            }
        )
        for wall, monotonic in ticks
    ]


@pytest.mark.parametrize("step", [2.9, -2.9])
def test_time_out_of_bounds_does_not_follow_a_wall_clock_that_steps(step: float) -> None:
    """Seconds are counted on the monotonic clock, which nothing sets."""
    series = SignalSeries.parse(_out_of_bounds([(0, 10), (1, 11), (2 + step, 12)]))
    assert series.time_out_of_bounds("x", 0.0, 1.0) == 2.0


def test_time_out_of_bounds_leaves_out_every_sample_of_a_pause_undone() -> None:
    """Sampling goes on while a pause fails, with some of the nodes frozen."""
    start = datetime(2026, 1, 1, tzinfo=UTC)
    pause = (start + timedelta(seconds=0.5), start + timedelta(seconds=2.5))
    lines = _out_of_bounds([(0, 0), (1, 1), (2, 2), (3, 3)])
    series = SignalSeries.parse(lines).with_pauses([pause])
    assert series.time_out_of_bounds("x", 0.0, 1.0) == pytest.approx(1.0)


@pytest.mark.parametrize(("end", "seconds"), [(61.05, 2.1), (None, 1.05)])
def test_time_out_of_bounds_leaves_out_a_pause(end: float | None, seconds: float) -> None:
    """Nothing is sampled while the nodes are frozen, and the value does not hold meanwhile."""
    start = datetime(2026, 1, 1, tzinfo=UTC)
    pause = (
        start + timedelta(seconds=1.05),
        None if end is None else start + timedelta(seconds=end),
    )
    lines = _out_of_bounds([(0, 0), (1, 1), (61.1, 61.1), (62.1, 62.1)])
    measured = SignalSeries.parse(lines).with_pauses([pause]).time_out_of_bounds("x", 0.0, 1.0)
    assert measured == pytest.approx(seconds)
