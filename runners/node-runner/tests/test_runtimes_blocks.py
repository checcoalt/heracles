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


def test_pid_anti_windup_stops_integral_charge() -> None:
    """While saturated the integrator does not wind past the clamp.

    With anti-windup, removing the error lets the output recover within one
    step; without it the wound-up integral would hold the output saturated.
    """
    pid = Pid(0.0, 1.0, 0.0, out_min=-1.0, out_max=1.0)
    for _ in range(10):
        pid.update(10.0, 0.0, 1.0)  # drive hard into saturation
    recovered = pid.update(0.0, 0.0, 1.0)  # error gone
    assert recovered == pytest.approx(1.0)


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
