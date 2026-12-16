"""Link conditioning: what one direction of a wired link imposes on its frames."""

from __future__ import annotations

from dataclasses import dataclass
from datetime import UTC, datetime, timedelta

from heracles.v1 import control_pb2, topology_pb2


@dataclass(frozen=True)
class Conditioning:
    """What one direction of a wired link imposes on its frames; all zero is clean."""

    #: Fixed latency added to every frame.
    delay: timedelta = timedelta(0)
    #: Random variation around ``delay``; requires ``delay``.
    jitter: timedelta = timedelta(0)
    #: Probability, from 0 to 100, that a frame is dropped.
    loss_percent: float = 0.0
    #: Probability, from 0 to 100, that a frame has a bit flipped.
    corrupt_percent: float = 0.0
    #: Bandwidth cap in bits per second; 0 is line rate.
    rate_bits_per_sec: int = 0

    def is_clean(self) -> bool:
        """Return whether the direction imposes nothing."""
        return self == Conditioning()

    def to_proto(self) -> topology_pb2.LinkConditioning | None:
        """Build the wire message, or None for a clean direction, which stays unset."""
        if self.is_clean():
            return None
        msg = topology_pb2.LinkConditioning(
            loss_percent=self.loss_percent,
            corrupt_percent=self.corrupt_percent,
            rate_bits_per_sec=self.rate_bits_per_sec,
        )
        msg.delay.FromTimedelta(self.delay)
        msg.jitter.FromTimedelta(self.jitter)
        return msg

    @classmethod
    def from_proto(cls, msg: topology_pb2.LinkConditioning) -> Conditioning:
        """Build the direction from a ``heracles.v1.LinkConditioning`` message."""
        return cls(
            delay=msg.delay.ToTimedelta(),
            jitter=msg.jitter.ToTimedelta(),
            loss_percent=msg.loss_percent,
            corrupt_percent=msg.corrupt_percent,
            rate_bits_per_sec=msg.rate_bits_per_sec,
        )


@dataclass(frozen=True)
class ConditioningChange:
    """One change of a wired link's conditioning during a run.

    It is seen from the endpoint it was made through: ``outbound`` is what the
    frames leaving ``node``'s ``iface`` were subjected to from ``at`` on,
    ``inbound`` what the frames arriving at it were.
    """

    node: str
    iface: str
    outbound: Conditioning
    inbound: Conditioning
    at: datetime

    @classmethod
    def from_proto(cls, msg: control_pb2.ConditioningChange) -> ConditioningChange:
        """Build the change from a ``heracles.v1.ConditioningChange`` message."""
        return cls(
            node=msg.node,
            iface=msg.iface,
            outbound=Conditioning.from_proto(msg.outbound),
            inbound=Conditioning.from_proto(msg.inbound),
            at=msg.at.ToDatetime(tzinfo=UTC),
        )
