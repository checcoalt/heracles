"""The PLC function-block library: stateful, pure control math.

Each block is a small state machine the scan engine drives once per cycle: it
holds its own state across calls and is stepped by ``update(...)`` with the
cycle's ``dt`` in seconds. The blocks own no clock, no I/O, and no threads, and
are tested by feeding known inputs and a known ``dt`` and asserting the output.

The semantics follow IEC 61131-3 so they match what OpenPLC and OT engineers
expect: a clamped PID with anti-windup, a first-order lag (``PT1``), a slope
limiter (``RAMP``), on/off delay timers (``TON``/``TOF``), and edge detectors
(``R_TRIG``/``F_TRIG``).
"""

from __future__ import annotations

import math

#: How close to its preset, in seconds, a timer counts as there: half the
#: shortest dt, above the rounding error of a dt summed over days of scans.
_TIMER_TOLERANCE = 5e-4


def _require_positive(name: str, value: float) -> float:
    """Return value if strictly positive, else raise ``ValueError``."""
    if value <= 0:
        raise ValueError(f"{name} must be positive, got {value}")
    return value


def _require_non_negative(name: str, value: float) -> float:
    """Return value if zero or positive, else raise ``ValueError``."""
    if value < 0:
        raise ValueError(f"{name} must be non-negative, got {value}")
    return value


def _clamp(value: float, low: float, high: float) -> float:
    """Clamp value into the inclusive ``[low, high]`` range."""
    if value < low:
        return low
    if value > high:
        return high
    return value


def _advance(elapsed: float, dt: float, pt: float) -> float:
    """Return a timer's elapsed time one ``dt`` later, exactly ``pt`` once it gets there."""
    elapsed += dt
    return pt if elapsed > pt - _TIMER_TOLERANCE else elapsed


class Pid:
    """A clamped PID controller with conditional integration.

    Computes ``Kp*e + Ki*integral(e) + Kd*de/dt`` on the error ``setpoint -
    measured`` and clamps the output to ``[out_min, out_max]``. While the output
    is at a limit the integral stands still, unless the error brings the output
    back from it, so it never winds up.
    """

    def __init__(
        self,
        kp: float,
        ki: float,
        kd: float,
        *,
        out_min: float,
        out_max: float,
    ) -> None:
        """Set the gains and the output limits (``out_min`` below ``out_max``)."""
        if out_min >= out_max:
            raise ValueError(f"out_min must be below out_max, got [{out_min}, {out_max}]")
        self._kp = kp
        self._ki = ki
        self._kd = kd
        self._out_min = out_min
        self._out_max = out_max
        self._integral = 0.0
        self._prev_error = 0.0
        self._seen = False

    def update(self, setpoint: float, measured: float, dt: float) -> float:
        """Step the controller for one cycle and return the clamped output."""
        _require_positive("dt", dt)
        error = setpoint - measured
        integral = self._integral + error * dt
        derivative = 0.0 if not self._seen else (error - self._prev_error) / dt
        raw = self._kp * error + self._ki * integral + self._kd * derivative
        output = _clamp(raw, self._out_min, self._out_max)
        # Past a limit, keep the new integral only if this error reduces the excess
        if (raw - output) * self._ki * error <= 0:
            self._integral = integral
        self._prev_error = error
        self._seen = True
        return output

    def reset(self) -> None:
        """Clear the integrator and derivative history (e.g. on a mode change)."""
        self._integral = 0.0
        self._prev_error = 0.0
        self._seen = False


class Pt1:
    """A first-order lag filter with time constant ``tau`` seconds.

    Uses the exact discrete step ``y += (1 - exp(-dt/tau)) * (u - y)``, which is
    stable for any ``dt`` (unlike the Euler form, which diverges when ``dt`` nears
    ``tau``). The output starts at ``initial``.
    """

    def __init__(self, tau: float, *, initial: float = 0.0) -> None:
        """Set the time constant (positive) and the initial output."""
        self._tau = _require_positive("tau", tau)
        self._y = initial

    def update(self, u: float, dt: float) -> float:
        """Filter input ``u`` over one cycle and return the new output."""
        _require_positive("dt", dt)
        alpha = 1.0 - math.exp(-dt / self._tau)
        self._y += alpha * (u - self._y)
        return self._y

    @property
    def value(self) -> float:
        """The current filtered output."""
        return self._y


class Ramp:
    """A slope limiter: the output chases ``target`` at a bounded rate.

    Rise and fall rates are separate (units per second), so a value can be made to
    increase quickly and decrease slowly, or vice versa. The output starts at
    ``initial`` and never overshoots the target within a cycle.
    """

    def __init__(self, rate_up: float, rate_down: float, *, initial: float = 0.0) -> None:
        """Set the rise and fall rates (both positive) and the initial output."""
        self._rate_up = _require_positive("rate_up", rate_up)
        self._rate_down = _require_positive("rate_down", rate_down)
        self._y = initial

    def update(self, target: float, dt: float) -> float:
        """Move the output toward ``target`` by at most one cycle's step."""
        _require_positive("dt", dt)
        delta = target - self._y
        max_up = self._rate_up * dt
        max_down = self._rate_down * dt
        self._y += _clamp(delta, -max_down, max_up)
        return self._y

    @property
    def value(self) -> float:
        """The current ramped output."""
        return self._y


class TimerOn:
    """An on-delay timer (``TON``): ``Q`` goes true after ``IN`` holds for ``PT``.

    While ``IN`` is true the elapsed time accrues toward the preset ``pt`` seconds;
    ``Q`` is true once it reaches the preset. A false ``IN`` resets both the output
    and the elapsed time at once.
    """

    def __init__(self, pt: float) -> None:
        """Set the preset delay ``pt`` in seconds (non-negative)."""
        self._pt = _require_non_negative("pt", pt)
        self._elapsed = 0.0
        self._q = False

    def update(self, in_: bool, dt: float) -> bool:
        """Step the timer with the input and cycle time; return ``Q``."""
        _require_positive("dt", dt)
        if in_:
            self._elapsed = _advance(self._elapsed, dt, self._pt)
            self._q = self._elapsed >= self._pt
        else:
            self._elapsed = 0.0
            self._q = False
        return self._q

    @property
    def elapsed(self) -> float:
        """The elapsed time (``ET``), capped at the preset, in seconds."""
        return self._elapsed

    @property
    def q(self) -> bool:
        """The current output."""
        return self._q


class TimerOff:
    """An off-delay timer (``TOF``): ``Q`` stays true for ``PT`` after ``IN`` drops.

    ``Q`` follows ``IN`` true immediately; when ``IN`` goes false the elapsed time
    accrues toward the preset ``pt`` seconds and ``Q`` holds true until it
    reaches the preset. ``IN`` false from the start leaves ``Q`` false.
    """

    def __init__(self, pt: float) -> None:
        """Set the preset delay ``pt`` in seconds (non-negative)."""
        self._pt = _require_non_negative("pt", pt)
        self._elapsed = 0.0
        self._q = False

    def update(self, in_: bool, dt: float) -> bool:
        """Step the timer with the input and cycle time; return ``Q``."""
        _require_positive("dt", dt)
        if in_:
            self._elapsed = 0.0
            self._q = True
        elif self._q:
            self._elapsed = _advance(self._elapsed, dt, self._pt)
            self._q = self._elapsed < self._pt
        return self._q

    @property
    def elapsed(self) -> float:
        """The elapsed time (``ET``) since ``IN`` dropped, in seconds."""
        return self._elapsed

    @property
    def q(self) -> bool:
        """The current output."""
        return self._q


class RisingEdge:
    """A rising-edge detector (``R_TRIG``): ``Q`` pulses on a false-to-true clock.

    The remembered clock starts false, so a first call with a true clock is a
    rising edge, matching the IEC ``R_TRIG`` startup.
    """

    def __init__(self) -> None:
        """Start with the remembered clock low."""
        self._prev = False

    def update(self, clk: bool) -> bool:
        """Return true for the one call on which the clock rises."""
        q = clk and not self._prev
        self._prev = clk
        return q


class FallingEdge:
    """A falling-edge detector (``F_TRIG``): ``Q`` pulses on a true-to-false clock.

    The remembered clock starts false, so a first call with a false clock is not a
    falling edge (it takes a true then a false), matching the IEC ``F_TRIG``
    startup.
    """

    def __init__(self) -> None:
        """Start with the remembered clock low."""
        self._prev = False

    def update(self, clk: bool) -> bool:
        """Return true for the one call on which the clock falls."""
        q = self._prev and not clk
        self._prev = clk
        return q
