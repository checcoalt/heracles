"""The base of every runtime the node loop drives, and the idle one."""

from __future__ import annotations

from abc import ABC, abstractmethod

#: Milliseconds in a second.
MS_PER_SECOND = 1000.0


class StepperError(Exception):
    """What stops a node's runtime: a bad script or FMU, a failed step, a silent board."""


class Stepper(ABC):
    """A runtime loop advanced one fixed ``dt``, in seconds, per ``step``.

    Calling ``step`` at the wall-clock cadence is the node loop's concern.
    """

    #: Whether the outputs already hold their initial values before the first step.
    has_initial_outputs = False

    def __init__(self, step_ms: int) -> None:
        """Set the cycle time from the spec's ``step_ms``."""
        self.dt = step_ms / MS_PER_SECOND

    @abstractmethod
    def step(self) -> None:
        """Advance the loop one cycle."""

    def close(self) -> None:  # noqa: B027 -- most steppers hold nothing
        """Release anything the stepper holds."""


class IdleStepper(Stepper):
    """The step of a node whose own runtime scans by itself: an OpenPLC PLC.

    It does nothing but set the cycle the node's field bus is synced at.
    """

    def step(self) -> None:
        """Nothing to advance: the PLC scans on its own."""
