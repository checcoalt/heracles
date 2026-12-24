"""Tests of the translation of gRPC failures into SDK errors."""

from __future__ import annotations

from collections.abc import Iterator

import grpc
import pytest

from heracles import errors
from heracles.connection import Connection


class FakeRpcError(grpc.RpcError):
    """A failed call carrying a status code and its details."""

    def __init__(self, code: grpc.StatusCode, details: str) -> None:
        """Hold the status the call failed with."""
        super().__init__()
        self._code = code
        self._details = details

    def code(self) -> grpc.StatusCode:
        """Return the status code."""
        return self._code

    def details(self) -> str:
        """Return the details the server sent."""
        return self._details


@pytest.mark.parametrize(
    ("code", "cls"),
    [
        (grpc.StatusCode.NOT_FOUND, errors.NotFoundError),
        (grpc.StatusCode.ALREADY_EXISTS, errors.AlreadyRunningError),
        (grpc.StatusCode.ABORTED, errors.SourceConflictError),
        (grpc.StatusCode.FAILED_PRECONDITION, errors.FailedPreconditionError),
        (grpc.StatusCode.INVALID_ARGUMENT, errors.InvalidArgumentError),
        (grpc.StatusCode.UNAVAILABLE, errors.UnavailableError),
        (grpc.StatusCode.DEADLINE_EXCEEDED, errors.DeadlineExceededError),
        (grpc.StatusCode.RESOURCE_EXHAUSTED, errors.ResourceExhaustedError),
        (grpc.StatusCode.INTERNAL, errors.HeraclesError),
        (grpc.StatusCode.PERMISSION_DENIED, errors.HeraclesError),
    ],
    ids=lambda value: value.name if isinstance(value, grpc.StatusCode) else "",
)
def test_translate_maps_each_code(code: grpc.StatusCode, cls: type[errors.HeraclesError]) -> None:
    """Every mapped code gets its class, any other code the base class."""
    err = errors.translate(FakeRpcError(code, "why"))
    assert type(err) is cls
    assert str(err) == "why"


def test_translate_without_details_names_the_code() -> None:
    """A failure the server sent no details for still says something."""
    assert "NOT_FOUND" in str(errors.translate(FakeRpcError(grpc.StatusCode.NOT_FOUND, "")))


def test_calls_raise_sdk_errors_and_pass_the_deadline() -> None:
    """Both call shapes hand the deadline to grpc and surface its failure, chained."""
    deadlines: list[float | None] = []

    def failing(_request: object, timeout: float | None) -> object:
        """Fail like a refused unary call."""
        deadlines.append(timeout)
        raise FakeRpcError(grpc.StatusCode.ABORTED, "stale")

    def failing_stream(_request: object, timeout: float | None) -> Iterator[int]:
        """Yield once, then fail like a broken stream."""
        deadlines.append(timeout)
        yield 1
        raise FakeRpcError(grpc.StatusCode.NOT_FOUND, "gone")

    conn = Connection(None, None, call_timeout=3.0, lifecycle_timeout=None)
    with pytest.raises(errors.SourceConflictError) as unary_err:
        conn.call(failing, None)
    assert isinstance(unary_err.value.__cause__, grpc.RpcError)

    seen: list[int] = []
    with pytest.raises(errors.NotFoundError):
        seen.extend(conn.lifecycle_stream(failing_stream, None))
    assert seen == [1]
    assert deadlines == [3.0, None]
