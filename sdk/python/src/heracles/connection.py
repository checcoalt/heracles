"""The backend's services and the deadline of each kind of call, shared by every handle."""

from __future__ import annotations

from collections.abc import Callable, Iterable, Iterator
from dataclasses import dataclass
from typing import Any, TypeVar

from heracles.errors import stream, unary

#: Default deadline, in seconds, of a unary call.
CALL_TIMEOUT = 30.0
#: Default deadline, in seconds, of a call that builds, starts, stops or saves nodes:
#: Deploy, Destroy, Snapshot and RestoreSnapshot.
LIFECYCLE_TIMEOUT = 600.0

#: A call's result type.
T = TypeVar("T")


@dataclass(frozen=True)
class Connection:
    """The generated stubs of one backend and the client's deadlines.

    A deadline of None waits as long as the call takes.
    """

    #: The ``ControlService`` stub.
    control: Any
    #: The ``ManagementService`` stub.
    management: Any
    #: Seconds a unary call may take.
    call_timeout: float | None
    #: Seconds a lifecycle call may take.
    lifecycle_timeout: float | None

    def call(self, method: Callable[..., T], request: object) -> T:
        """Make a unary call under the call deadline."""
        return unary(method, request, self.call_timeout)

    def lifecycle_call(self, method: Callable[..., T], request: object) -> T:
        """Make a unary lifecycle call (a VM snapshot or restore) under the lifecycle deadline."""
        return unary(method, request, self.lifecycle_timeout)

    def lifecycle_stream(self, method: Callable[..., Iterable[T]], request: object) -> Iterator[T]:
        """Iterate a lifecycle stream (Deploy, Destroy) under the lifecycle deadline."""
        return stream(method, request, self.lifecycle_timeout)

    def download(self, method: Callable[..., Iterable[T]], request: object) -> Iterator[T]:
        """Iterate a download stream, with no deadline; closing it cancels the call."""
        return stream(method, request, None)
