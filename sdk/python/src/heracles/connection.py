"""The backend's services and the deadline of each kind of call, shared by every handle."""

from __future__ import annotations

from collections.abc import Callable, Iterable, Iterator
from dataclasses import dataclass
from typing import Any, TypeVar

import grpc

from heracles.errors import translate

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
        return _unary(method, request, self.call_timeout)

    def lifecycle_call(self, method: Callable[..., T], request: object) -> T:
        """Make a unary lifecycle call (a VM snapshot or restore) under the lifecycle deadline."""
        return _unary(method, request, self.lifecycle_timeout)

    def lifecycle_stream(self, method: Callable[..., Iterable[T]], request: object) -> Iterator[T]:
        """Iterate a lifecycle stream (Deploy, Destroy) under the lifecycle deadline."""
        return _stream(method, request, self.lifecycle_timeout)

    def download(self, method: Callable[..., Iterable[T]], request: object) -> Iterator[T]:
        """Iterate a download stream, with no deadline; closing it cancels the call."""
        return _stream(method, request, None)


def _unary(method: Callable[..., T], request: object, timeout: float | None) -> T:
    """Call a unary RPC within ``timeout`` seconds (None: no deadline), raising SDK errors."""
    try:
        return method(request, timeout=timeout)
    except grpc.RpcError as err:
        raise translate(err) from err


def _stream(
    method: Callable[..., Iterable[T]], request: object, timeout: float | None
) -> Iterator[T]:
    """Iterate a server-streaming RPC within ``timeout`` seconds, raising SDK errors."""
    try:
        yield from method(request, timeout=timeout)
    except grpc.RpcError as err:
        raise translate(err) from err
