"""Heracles Python SDK: drive the control plane from an experiment controller.

``heracles.connect()`` opens a client; ``heracles.v1`` holds the generated
messages and gRPC stubs for anything the client's handles do not cover.
"""

from heracles.client import Heracles
from heracles.conditioning import Conditioning, ConditioningChange
from heracles.connection import CALL_TIMEOUT, LIFECYCLE_TIMEOUT
from heracles.episode import Episode, Phase, Snapshot
from heracles.errors import (
    AlreadyRunningError,
    DeadlineExceededError,
    EpisodeFailedError,
    FailedPreconditionError,
    HeraclesError,
    InvalidArgumentError,
    NotFoundError,
    ResourceExhaustedError,
    ScenarioNotFoundError,
    SourceConflictError,
    UnavailableError,
    UnsupportedFormatError,
)
from heracles.run import (
    FileInfo,
    NodeAction,
    NodeExit,
    Pause,
    Pruned,
    Run,
    RunInfo,
    Source,
    Start,
)
from heracles.scenario import NodeSignal, Problem, Scenario, Status
from heracles.signals import SignalSample, SignalSeries

__all__ = [
    "CALL_TIMEOUT",
    "LIFECYCLE_TIMEOUT",
    "AlreadyRunningError",
    "Conditioning",
    "ConditioningChange",
    "DeadlineExceededError",
    "Episode",
    "EpisodeFailedError",
    "FailedPreconditionError",
    "FileInfo",
    "Heracles",
    "HeraclesError",
    "InvalidArgumentError",
    "NodeAction",
    "NodeExit",
    "NodeSignal",
    "NotFoundError",
    "Pause",
    "Phase",
    "Problem",
    "Pruned",
    "ResourceExhaustedError",
    "Run",
    "RunInfo",
    "Scenario",
    "ScenarioNotFoundError",
    "SignalSample",
    "SignalSeries",
    "Snapshot",
    "Source",
    "SourceConflictError",
    "Start",
    "Status",
    "UnavailableError",
    "UnsupportedFormatError",
    "connect",
]


def connect(
    target: str = "127.0.0.1:8080",
    *,
    call_timeout: float | None = CALL_TIMEOUT,
    lifecycle_timeout: float | None = LIFECYCLE_TIMEOUT,
) -> Heracles:
    """Open a client of the backend at ``target`` (``host:port``), with its deadlines."""
    return Heracles(target, call_timeout=call_timeout, lifecycle_timeout=lifecycle_timeout)
