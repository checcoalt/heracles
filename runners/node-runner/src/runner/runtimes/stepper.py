"""The contract the node loop drives every runtime through, and the idle one."""

from __future__ import annotations

from typing import Protocol

#: Milliseconds in a second.
MS_PER_SECOND = 1000.0


def dt_seconds(step_ms: int) -> float:
    """Convert a spec's ``step_ms`` into the stepper's ``dt`` in seconds.

    Raises:
        ValueError: if ``step_ms`` is not positive.
    """
    if step_ms <= 0:
        raise ValueError(f"step_ms must be positive, got {step_ms}")
    return step_ms / MS_PER_SECOND


class Stepper(Protocol):
    """A runtime loop advanced one fixed ``dt`` per ``step``; ``close`` releases what it holds."""

    @property
    def dt(self) -> float:
        """The fixed cycle time in seconds taken each ``step``."""

    def step(self) -> None:
        """Advance the loop one cycle."""

    def close(self) -> None:
        """Release anything the stepper holds."""


class IdleStepper:
    """The step of a node whose own runtime scans by itself: an OpenPLC PLC.

    It does nothing but set the cycle the node's field bus is synced at.
    """

    def __init__(self, step_ms: int) -> None:
        """Set the cycle time from the spec's ``step_ms``.

        Raises:
            ValueError: if ``step_ms`` is not positive.
        """
        self._dt = dt_seconds(step_ms)

    @property
    def dt(self) -> float:
        """The fixed cycle time in seconds."""
        return self._dt

    def step(self) -> None:
        """Nothing to advance: the PLC scans on its own."""

    def close(self) -> None:
        """Nothing to release."""
