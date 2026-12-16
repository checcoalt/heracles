"""One episode: one deploy of a scenario, from its start to its teardown."""

from __future__ import annotations

import json
import logging
from collections.abc import Iterable
from dataclasses import dataclass
from datetime import UTC, datetime
from typing import TYPE_CHECKING

from heracles.conditioning import Conditioning
from heracles.connection import Connection
from heracles.errors import (
    AlreadyRunningError,
    EpisodeFailedError,
    HeraclesError,
    NotFoundError,
)
from heracles.run import Run
from heracles.signals import SignalSample
from heracles.v1 import control_pb2

if TYPE_CHECKING:
    from heracles.scenario import Scenario, Status

_log = logging.getLogger(__name__)


@dataclass(frozen=True)
class Snapshot:
    """One saved state of a running vm node, from ``Episode.snapshots``."""

    name: str
    #: When it was written, by the host's clock.
    taken: datetime
    #: Size of the saved guest state (RAM and devices); 0 when QEMU does not report it.
    size_bytes: int

    @classmethod
    def from_proto(cls, msg: control_pb2.SnapshotInfo) -> Snapshot:
        """Build the snapshot from a ``heracles.v1.SnapshotInfo`` message."""
        return cls(name=msg.name, taken=msg.taken.ToDatetime(tzinfo=UTC), size_bytes=msg.size_bytes)


class Episode:
    """A deploy of one scenario, used as a context manager.

    Args:
        scenario: The scenario to deploy.
        conn: The backend's stubs and deadlines; Deploy and Destroy take the
            lifecycle deadline.
        record: Whether the deploy opens an observer run, which an experiment
            reads afterwards; a scenario with an actor node records regardless.
    """

    def __init__(self, scenario: Scenario, conn: Connection, *, record: bool = True) -> None:
        """Prepare the episode; nothing is deployed until it is entered."""
        self._scenario = scenario
        self._conn = conn
        self._record = record
        self._run_id = ""
        self._stopped = True

    def __enter__(self) -> Episode:
        """Deploy at the scenario's current revision and wait until it runs.

        An episode can be entered again after it exits: each entry is a new deploy.

        Raises:
            ScenarioNotFoundError: When the backend lists no such scenario.
            EpisodeFailedError: When the scenario does not reach the running phase;
                whatever the deploy left behind is torn down first. A scenario that
                was already running is left alone.
        """
        request = control_pb2.DeployRequest(
            scenario_id=self._scenario.id,
            expected_revision=self._scenario.revision(),
            record=self._record,
        )
        self._run_id = ""
        self._stopped = False
        try:
            status, last = self._deploy(request)
        except AlreadyRunningError as err:
            # The running scenario belongs to another deploy: leave it alone
            self._stopped = True
            raise EpisodeFailedError(
                f"scenario {self._scenario.id!r} is already running: {err}"
            ) from err
        except HeraclesError as err:
            self.stop()
            raise EpisodeFailedError(f"deploy of {self._scenario.id!r} failed: {err}") from err
        except BaseException:
            self.stop()
            raise
        if status.phase != "running":
            self.stop()
            raise EpisodeFailedError(
                f"scenario {self._scenario.id!r} is {status.phase or 'not running'}: {last}"
            )
        self._run_id = status.run_id
        return self

    def __exit__(self, *_exc: object) -> None:
        """Tear the scenario down, whatever happened inside the block."""
        self.stop()

    @property
    def run_id(self) -> str:
        """The id of the run this deploy opened; empty when it did not record."""
        return self._run_id

    @property
    def run(self) -> Run:
        """The run this deploy opened; readable while it is written, and after."""
        return self._scenario.run(self._run_id)

    def running(self) -> bool:
        """Return whether the scenario is still in the running phase."""
        return self._scenario.status().phase == "running"

    def signal(self, signal_id: str) -> SignalSample:
        """Read one signal of the running scenario's twin now."""
        request = control_pb2.SignalDiagnosticsRequest(
            scenario_id=self._scenario.id, signal_id=signal_id
        )
        r = self._conn.call(self._conn.control.SignalDiagnostics, request)
        return SignalSample(value=r.value, seq=r.seq)

    def signals(self, signal_ids: Iterable[str]) -> dict[str, SignalSample]:
        """Read several signals now, by id."""
        return {signal_id: self.signal(signal_id) for signal_id in signal_ids}

    def condition_link(
        self,
        node: str,
        iface: str,
        outbound: Conditioning = Conditioning(),  # noqa: B008 -- immutable
        inbound: Conditioning = Conditioning(),  # noqa: B008 -- immutable
    ) -> None:
        """Change the conditioning of the running wired link ending at ``node``'s ``iface``.

        ``outbound`` applies to the frames leaving that endpoint, ``inbound`` to
        those arriving at it; a clean ``Conditioning()`` lifts a direction's
        conditioning. The change lasts until teardown and the run records it.

        Raises:
            NotFoundError: When the endpoint terminates no wired link, or the
                scenario is not running.
            InvalidArgumentError: When the link cannot take the values.
        """
        request = control_pb2.ConditionLinkRequest(
            scenario_id=self._scenario.id,
            node=node,
            iface=iface,
            outbound=outbound.to_proto(),
            inbound=inbound.to_proto(),
        )
        self._conn.call(self._conn.control.ConditionLink, request)

    def pause(self) -> None:
        """Freeze every node of the scenario; namespaces and links stay in place.

        Raises:
            NotFoundError: When the scenario is not running.
        """
        request = control_pb2.PauseRequest(scenario_id=self._scenario.id)
        self._conn.call(self._conn.control.Pause, request)

    def resume(self) -> None:
        """Thaw the nodes of a paused scenario.

        Raises:
            FailedPreconditionError: When the scenario is not paused.
        """
        request = control_pb2.ResumeRequest(scenario_id=self._scenario.id)
        self._conn.call(self._conn.control.Resume, request)

    def snapshot(self, node: str, name: str) -> None:
        """Save the running vm ``node``'s whole state under ``name``, overwriting one so named.

        The snapshot lives in QEMU's temporary overlay: it vanishes when the
        node stops, so it serves resets within one episode, not across deploys.

        Raises:
            InvalidArgumentError: When ``name`` is not one word, starts with a
                quote or is all digits.
            FailedPreconditionError: When ``node`` is not a vm node.
        """
        request = control_pb2.SnapshotRequest(scenario_id=self._scenario.id, node=node, name=name)
        self._conn.lifecycle_call(self._conn.control.Snapshot, request)

    def restore(self, node: str, name: str) -> None:
        """Return the running vm ``node`` to the state ``snapshot`` saved under ``name``.

        Raises:
            InvalidArgumentError: When ``name`` is refused, as by ``snapshot``.
            FailedPreconditionError: When ``node`` is not a vm node.
        """
        request = control_pb2.RestoreSnapshotRequest(
            scenario_id=self._scenario.id, node=node, name=name
        )
        self._conn.lifecycle_call(self._conn.control.RestoreSnapshot, request)

    def snapshots(self, node: str) -> list[Snapshot]:
        """List the snapshots the running vm ``node`` holds."""
        request = control_pb2.ListSnapshotsRequest(scenario_id=self._scenario.id, node=node)
        response = self._conn.call(self._conn.control.ListSnapshots, request)
        return [Snapshot.from_proto(s) for s in response.snapshots]

    def stop(self) -> None:
        """Tear the scenario down now, closing its run; a second call does nothing.

        A scenario that already stopped on its own is not an error.
        """
        if self._stopped:
            return
        self._stopped = True
        request = control_pb2.DestroyRequest(scenario_id=self._scenario.id)
        try:
            for _ in self._conn.lifecycle_stream(self._conn.control.Destroy, request):
                pass
        except NotFoundError:
            _log.debug("scenario already stopped", extra={"scenario_id": self._scenario.id})

    def _deploy(self, request: control_pb2.DeployRequest) -> tuple[Status, str]:
        """Run the deploy stream to its end, then read the phase it left.

        Returns:
            The scenario's status, and the deploy's last event as text.
        """
        last = ""
        for event in self._conn.lifecycle_stream(self._conn.control.Deploy, request):
            last = _event_text(event)
        return self._scenario.status(), last


def _event_text(event: control_pb2.Event) -> str:
    """Render an event as its message followed by its attributes as key=value.

    Args:
        event: The event to render.

    Returns:
        The message, then each attribute in order; a value that is empty or
        holds a space, a quote, an equals sign or a non-printable character
        is quoted.
    """
    parts = [event.message]
    parts.extend(f"{attr.key}={_quote_value(attr.value)}" for attr in event.attrs)
    return " ".join(parts)


def _quote_value(value: str) -> str:
    """Quote value as a JSON string when a reader could misread it bare."""
    if value == "" or any(c in ' "=' or not c.isprintable() for c in value):
        return json.dumps(value)
    return value
