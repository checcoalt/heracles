"""Typed errors of the SDK: one class per gRPC status code it maps, plus its own."""

from __future__ import annotations

from collections.abc import Callable, Iterable, Iterator
from typing import TypeVar, cast

import grpc


class HeraclesError(Exception):
    """Base of every error the SDK raises."""


class NotFoundError(HeraclesError):
    """A named scenario, run, file, signal or node is unknown, or not running."""


class AlreadyRunningError(HeraclesError):
    """The scenario is already running, so it cannot be deployed again."""


class SourceConflictError(HeraclesError):
    """The scenario's sources changed since their revision was read: read it again."""


class FailedPreconditionError(HeraclesError):
    """The request is valid but the state forbids it, e.g. deleting the run in progress."""


class InvalidArgumentError(HeraclesError):
    """The request itself is malformed, e.g. a delete that names nothing."""


class UnavailableError(HeraclesError):
    """The backend is unreachable or shutting down: the error a retry loop catches."""


class DeadlineExceededError(HeraclesError):
    """A call ran past its deadline, the client's timeout for its kind of call."""


class ResourceExhaustedError(HeraclesError):
    """The backend refused a call over one of its limits, e.g. a model watcher's."""


class ScenarioNotFoundError(NotFoundError):
    """The backend lists no scenario with the given id."""


class EpisodeFailedError(HeraclesError):
    """A deploy ended without the scenario reaching the running phase."""


class UnsupportedFormatError(HeraclesError):
    """A run was recorded in a layout version this SDK cannot read."""


#: The SDK class for each status code; any other code is a plain HeraclesError.
_BY_CODE: dict[grpc.StatusCode, type[HeraclesError]] = {
    grpc.StatusCode.NOT_FOUND: NotFoundError,
    grpc.StatusCode.ALREADY_EXISTS: AlreadyRunningError,
    grpc.StatusCode.ABORTED: SourceConflictError,
    grpc.StatusCode.FAILED_PRECONDITION: FailedPreconditionError,
    grpc.StatusCode.INVALID_ARGUMENT: InvalidArgumentError,
    grpc.StatusCode.UNAVAILABLE: UnavailableError,
    grpc.StatusCode.DEADLINE_EXCEEDED: DeadlineExceededError,
    grpc.StatusCode.RESOURCE_EXHAUSTED: ResourceExhaustedError,
}


#: A call's result type.
T = TypeVar("T")


def translate(err: grpc.RpcError) -> HeraclesError:
    """Return the SDK error for a failed gRPC call."""
    # Every RpcError grpc raises is also a Call, which carries the status
    call = cast("grpc.Call", err)
    code = call.code()
    return _BY_CODE.get(code, HeraclesError)(call.details() or str(code))


def unary(method: Callable[..., T], request: object, timeout: float | None) -> T:
    """Call a unary RPC within ``timeout`` seconds (None: no deadline), raising SDK errors."""
    try:
        return method(request, timeout=timeout)
    except grpc.RpcError as err:
        raise translate(err) from err


def stream(
    method: Callable[..., Iterable[T]], request: object, timeout: float | None
) -> Iterator[T]:
    """Iterate a server-streaming RPC within ``timeout`` seconds, raising SDK errors."""
    try:
        yield from method(request, timeout=timeout)
    except grpc.RpcError as err:
        raise translate(err) from err
