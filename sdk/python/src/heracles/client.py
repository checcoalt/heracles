"""The connection to one Heracles backend, over gRPC on plain-text HTTP/2."""

from __future__ import annotations

from datetime import datetime
from typing import Any

import grpc

from heracles.connection import CALL_TIMEOUT, LIFECYCLE_TIMEOUT, Connection
from heracles.run import Pruned, Run, delete_runs, list_runs
from heracles.scenario import Scenario
from heracles.v1 import control_pb2, control_pb2_grpc, management_pb2_grpc


class Heracles:
    """A connection to one Heracles backend.

    Args:
        target: The backend's API address as ``host:port`` (its
            ``api.address``), reached over plain-text HTTP/2.
        channel: An already-open channel to use instead of dialling
            ``target``; the caller then owns its lifetime.
        call_timeout: Seconds a unary call may take; None for no deadline.
        lifecycle_timeout: Seconds a Deploy, Destroy, VM snapshot or restore may
            take; None for no deadline. File downloads have no deadline.
    """

    def __init__(
        self,
        target: str = "127.0.0.1:8080",
        channel: grpc.Channel | None = None,
        *,
        call_timeout: float | None = CALL_TIMEOUT,
        lifecycle_timeout: float | None = LIFECYCLE_TIMEOUT,
    ) -> None:
        """Open a channel to ``target``, or adopt ``channel``."""
        self._owns_channel = channel is None
        self._channel = channel if channel is not None else grpc.insecure_channel(target)
        #: The generated ControlService stub, for any RPC the handles do not cover.
        self.control: Any = control_pb2_grpc.ControlServiceStub(self._channel)
        #: The generated ManagementService stub, for any RPC the handles do not cover.
        self.management: Any = management_pb2_grpc.ManagementServiceStub(self._channel)
        self._conn = Connection(self.control, self.management, call_timeout, lifecycle_timeout)

    @property
    def channel(self) -> grpc.Channel:
        """The underlying gRPC channel, to build other service stubs on."""
        return self._channel

    def close(self) -> None:
        """Close the channel this client opened; an adopted one is left open."""
        if self._owns_channel:
            self._channel.close()

    def __enter__(self) -> Heracles:
        """Use the client as a context manager that closes it on exit."""
        return self

    def __exit__(self, *_exc: object) -> None:
        """Close the client."""
        self.close()

    def scenario(self, scenario_id: str) -> Scenario:
        """Return a handle on one scenario; nothing is read until asked."""
        return Scenario(self._conn, scenario_id)

    def scenarios(self) -> list[str]:
        """Return the ids of the backend's scenarios."""
        listing = self._conn.call(self.control.List, control_pb2.ListRequest())
        return [s.id for s in listing.summaries]

    def runs(self) -> list[Run]:
        """List the recorded runs of every scenario, newest first."""
        return list_runs(self._conn, "")

    def delete_runs_older_than(self, when: datetime) -> Pruned:
        """Delete every closed run of every scenario started before ``when``."""
        return delete_runs(self._conn, [], when)
