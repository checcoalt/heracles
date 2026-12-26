"""Tests for the PLC function-block library: known inputs, known outputs."""

import math

import pytest

from runner.runtimes.blocks import (
    FallingEdge,
    Pid,
    Pt1,
    Ramp,
    RisingEdge,
    TimerOff,
    TimerOn,
)


def test_pid_proportional_only() -> None:
    """With only Kp, the output is the gain times the error, clamped."""
    pid = Pid(2.0, 0.0, 0.0, out_min=-10.0, out_max=10.0)
    assert pid.update(5.0, 3.0, 0.1) == pytest.approx(4.0)


def test_pid_output_is_clamped() -> None:
    """A large error saturates at the output limit, not beyond."""
    pid = Pid(100.0, 0.0, 0.0, out_min=-1.0, out_max=1.0)
    assert pid.update(10.0, 0.0, 0.1) == pytest.approx(1.0)


def test_pid_integral_accumulates() -> None:
    """The integral term grows with sustained error over time."""
    pid = Pid(0.0, 1.0, 0.0, out_min=-100.0, out_max=100.0)
    first = pid.update(1.0, 0.0, 1.0)
    second = pid.update(1.0, 0.0, 1.0)
    assert first == pytest.approx(1.0)
    assert second == pytest.approx(2.0)


@pytest.mark.parametrize("sign", [1.0, -1.0])
def test_pid_does_not_charge_the_integral_at_a_limit(sign: float) -> None:
    """However long the output is at a limit, it leaves it as soon as the error turns."""
    pid = Pid(1.0, 1.0, 0.0, out_min=-1.0, out_max=1.0)
    for _ in range(100):
        assert pid.update(sign * 10.0, 0.0, 0.1) == sign
    assert pid.update(sign * -0.5, 0.0, 0.1) == pytest.approx(sign * -0.55)


def test_pid_holds_the_limit_while_the_proportional_term_asks_for_it() -> None:
    """A measure on its way to the setpoint does not pull the output off its limit early."""
    pid = Pid(2.0, 0.5, 0.0, out_min=0.0, out_max=100.0)
    # The proportional term alone asks for 200 down to 100
    assert [pid.update(100.0, y, 0.1) for y in (0.0, 20.0, 40.0, 50.0)] == [100.0] * 4


@pytest.mark.parametrize("sign", [1.0, -1.0], ids=["direct", "reverse"])
def test_pid_leaves_a_limit_the_error_brings_it_back_from(sign: float) -> None:
    """At a limit, an error that reduces the excess still moves the integral, or it would lock."""
    pid = Pid(0.0, sign, 0.0, out_min=1.0, out_max=2.0)
    outputs = [pid.update(sign * 0.4, 0.0, 1.0) for _ in range(3)]
    assert outputs == pytest.approx([1.0, 1.0, 1.2])


def test_pid_derivative_kick_leaves_the_integral_alone() -> None:
    """A setpoint step that saturates through the derivative does not empty the integral."""
    pid = Pid(1.0, 1.0, 1.0, out_min=0.0, out_max=10.0)
    pid.update(5.0, 0.0, 1.0)  # charges the integral to 5
    assert pid.update(8.0, 0.0, 0.1) == 10.0  # the kick
    assert pid.update(8.0, 0.0, 0.1) == 10.0  # the kick is over


def test_pid_derivative_reacts_to_change() -> None:
    """The derivative term is zero on the first step, then tracks the change."""
    pid = Pid(0.0, 0.0, 1.0, out_min=-100.0, out_max=100.0)
    assert pid.update(0.0, 0.0, 0.1) == pytest.approx(0.0)  # no history yet
    # error jumps from 0 to 1 over dt=0.1 -> derivative 10.
    assert pid.update(1.0, 0.0, 0.1) == pytest.approx(10.0)


def test_pid_reset_clears_state() -> None:
    """Reset clears the integrator so the output starts fresh."""
    pid = Pid(0.0, 1.0, 0.0, out_min=-100.0, out_max=100.0)
    pid.update(1.0, 0.0, 1.0)
    pid.reset()
    assert pid.update(1.0, 0.0, 1.0) == pytest.approx(1.0)


def test_pid_rejects_bad_limits() -> None:
    """Constructing with out_min not below out_max is an error."""
    with pytest.raises(ValueError, match="out_min must be below out_max"):
        Pid(1.0, 0.0, 0.0, out_min=1.0, out_max=1.0)


def test_pid_rejects_non_positive_dt() -> None:
    """Stepping with a non-positive dt is an error."""
    pid = Pid(1.0, 0.0, 0.0, out_min=-1.0, out_max=1.0)
    with pytest.raises(ValueError, match="dt must be positive"):
        pid.update(1.0, 0.0, 0.0)


def test_pt1_approaches_input() -> None:
    """The lag rises toward a step input and reaches it in the steady state."""
    pt1 = Pt1(1.0)
    first = pt1.update(1.0, 1.0)
    assert first == pytest.approx(1.0 - math.exp(-1.0))
    for _ in range(50):
        pt1.update(1.0, 1.0)
    assert pt1.value == pytest.approx(1.0, abs=1e-6)


def test_pt1_honours_initial() -> None:
    """The lag starts at its initial value before any step."""
    pt1 = Pt1(2.0, initial=5.0)
    assert pt1.value == pytest.approx(5.0)


def test_pt1_rejects_non_positive_tau() -> None:
    """A non-positive time constant is an error."""
    with pytest.raises(ValueError, match="tau must be positive"):
        Pt1(0.0)


def test_ramp_limits_rise_and_fall() -> None:
    """The output chases the target at the bounded per-cycle step."""
    ramp = Ramp(rate_up=2.0, rate_down=1.0)
    assert ramp.update(10.0, 1.0) == pytest.approx(2.0)  # rise capped at 2/s
    assert ramp.update(10.0, 1.0) == pytest.approx(4.0)
    assert ramp.update(0.0, 1.0) == pytest.approx(3.0)  # fall capped at 1/s
    assert ramp.value == pytest.approx(3.0)


def test_ramp_does_not_overshoot() -> None:
    """A reachable target is met exactly, without overshoot."""
    ramp = Ramp(rate_up=100.0, rate_down=100.0)
    assert ramp.update(1.0, 1.0) == pytest.approx(1.0)


def test_ramp_rejects_non_positive_rate() -> None:
    """A non-positive rate is an error."""
    with pytest.raises(ValueError, match="rate_down must be positive"):
        Ramp(rate_up=1.0, rate_down=0.0)


def test_timer_on_delays_then_holds() -> None:
    """Q goes true only after IN has held for the preset, and a drop resets it."""
    ton = TimerOn(1.0)
    assert ton.update(True, 0.4) is False
    assert ton.update(True, 0.4) is False
    assert ton.elapsed == pytest.approx(0.8)
    assert ton.update(True, 0.4) is True  # 1.2s >= 1.0s preset
    assert ton.q is True
    assert ton.update(False, 0.4) is False  # input drop resets
    assert ton.elapsed == pytest.approx(0.0)


def test_timer_off_holds_then_drops() -> None:
    """Q follows IN up at once, then holds for the preset after IN drops."""
    tof = TimerOff(1.0)
    assert tof.update(True, 0.4) is True
    assert tof.update(False, 0.4) is True  # within hold
    assert tof.update(False, 0.4) is True  # 0.8s < 1.0s
    assert tof.update(False, 0.4) is False  # 1.2s >= 1.0s
    assert tof.q is False
    assert tof.update(False, 0.4) is False  # stays expired
    assert tof.elapsed == pytest.approx(1.0)


def test_timer_off_starts_low_without_input() -> None:
    """IN false from the first scan never raises Q: there was no falling edge."""
    tof = TimerOff(1.0)
    assert tof.update(False, 0.4) is False
    assert tof.q is False
    assert tof.elapsed == pytest.approx(0.0)


def test_timer_rejects_negative_preset() -> None:
    """A negative preset is an error."""
    with pytest.raises(ValueError, match="pt must be non-negative"):
        TimerOn(-1.0)


def test_rising_edge_pulses_once() -> None:
    """R_TRIG pulses on the false-to-true transition and only then."""
    edge = RisingEdge()
    assert edge.update(True) is True  # starts low: first true is an edge
    assert edge.update(True) is False  # held true
    assert edge.update(False) is False
    assert edge.update(True) is True  # rises again


def test_falling_edge_pulses_once() -> None:
    """F_TRIG pulses on the true-to-false transition, not at startup."""
    edge = FallingEdge()
    assert edge.update(False) is False  # starts high: first false is not an edge
    assert edge.update(True) is False
    assert edge.update(False) is True  # falls
    assert edge.update(False) is False  # held false


@pytest.mark.parametrize("dt_ms", [1, 10, 20, 50, 100, 200, 500])
def test_timers_last_their_preset_in_whole_scans(dt_ms: int) -> None:
    """A preset of n scans is reached at the n-th, whatever the rounding of the summed dt."""
    for scans in (*range(1, 31), 1000):
        on, off = (timer(scans * dt_ms / 1000) for timer in (TimerOn, TimerOff))
        off.update(True, dt_ms / 1000)
        held = [on.update(True, dt_ms / 1000) for _ in range(scans)]
        kept = [off.update(False, dt_ms / 1000) for _ in range(scans)]
        assert held == [False] * (scans - 1) + [True]
        assert kept == [True] * (scans - 1) + [False]
        assert on.elapsed == off.elapsed == scans * dt_ms / 1000


def test_a_timer_of_hours_lasts_its_preset() -> None:
    """The rounding summed over millions of scans does not delay a long timer."""
    dt, scans = 0.005, 3_100_000  # 4.3 hours
    on = TimerOn(scans * dt)
    early = any(on.update(True, dt) for _ in range(scans - 1))
    assert not early
    assert on.update(True, dt)


def test_a_preset_between_two_scans_is_reached_at_the_later() -> None:
    """A preset that is no multiple of dt ends at the first scan past it."""
    on = TimerOn(0.25)
    assert [on.update(True, 0.1) for _ in range(3)] == [False, False, True]
