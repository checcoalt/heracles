"""One episode: one deploy of a scenario, from its start to its teardown."""

from __future__ import annotations

import logging
from collections.abc import Generator, Iterable
from dataclasses import dataclass
from datetime import UTC, datetime
from enum import StrEnum
from typing import TYPE_CHECKING

from heracles.conditioning import Conditioning
from heracles.connection import Connection
from heracles.errors import (
    DeadlineExceededError,
    EpisodeFailedError,
    HeraclesError,
    NotFoundError,
    UnavailableError,
)
from heracles.run import Run, split_lines
from heracles.signals import SignalSample
from heracles.v1 import control_pb2

if TYPE_CHECKING:
    from heracles.scenario import Scenario

_log = logging.getLogger(__name__)


class Phase(StrEnum):
    """A scenario's lifecycle stage; each member is also its word, such as ``"running"``."""

    #: A deploy is under way, from its checks on.
    STARTING = "starting"
    RUNNING = "running"
    #: The nodes are frozen.
    PAUSED = "paused"
    #: A teardown is under way, that of a startup that failed included.
    STOPPING = "stopping"
    #: The scenario is not deployed.
    STOPPED = "stopped"
    #: The scenario is not deployed, and its last run failed: its deploy did, it broke
    #: while it ran, or its teardown left something on the host.
    FAILED = "failed"


@dataclass(frozen=True)
class Snapshot:
    """One saved state of a running vm node, from ``Episode.snapshots``."""

    name: str
    #: When it was written, by the host's clock.
    taken: datetime
    #: Size of the saved guest state (RAM and devices).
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
            EpisodeFailedError: When the scenario does not reach the running phase,
                with the backend's reason; it is torn down first. A deploy refused
                before it began, as of a scenario already running, leaves it alone.
        """
        request = control_pb2.DeployRequest(
            scenario_id=self._scenario.id,
            expected_revision=self._scenario.revision(),
            record=self._record,
        )
        self._run_id = ""
        self._stopped = False
        begun = False
        try:
            for _ in self._conn.lifecycle_stream(self._conn.control.Deploy, request):
                begun = True
            status = self._scenario.status()
        except HeraclesError as err:
            # A refusal comes before any event, and what runs is then another client's;
            # a call lost or late may have begun a deploy all the same
            lost = isinstance(err, (UnavailableError, DeadlineExceededError))
            self._stopped = not begun and not lost
            failure = EpisodeFailedError(f"deploy of {self._scenario.id!r} failed: {err}")
            self._stop_after(failure)
            raise failure from err
        except BaseException as err:
            self._stop_after(err)
            raise
        if status.phase != Phase.RUNNING:
            why = f": {status.pause_reason}" if status.pause_reason else ""
            failure = EpisodeFailedError(
                f"scenario {self._scenario.id!r} is {status.phase} right after its deploy{why}"
            )
            self._stop_after(failure)
            raise failure
        self._run_id = status.run_id
        return self

    def __exit__(
        self, _type: type[BaseException] | None, error: BaseException | None, _trace: object
    ) -> None:
        """Tear the scenario down, whatever happened inside the block.

        Raises:
            HeraclesError: As ``stop``. When the block raised, its own exception goes on
                instead, with the teardown's failure as a note.
        """
        if error is None:
            self.stop()
        else:
            self._stop_after(error)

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
        return self._scenario.status().phase == Phase.RUNNING

    def signal(self, signal_id: str) -> SignalSample:
        """Read one signal of the running scenario's twin now.

        Raises:
            NotFoundError: As ``signals``.
        """
        return self.signals([signal_id])[signal_id]

    def signals(self, signal_ids: Iterable[str] = ()) -> dict[str, SignalSample]:
        """Read signals now, by id: those named, or every one of the scenario.

        The samples are of one instant: what a node writes together is read together.

        Raises:
            NotFoundError: When the scenario has no such signal, or is not running.
        """
        request = control_pb2.ReadSignalsRequest(
            scenario_id=self._scenario.id, signal_ids=signal_ids
        )
        response = self._conn.call(self._conn.control.ReadSignals, request)
        return {
            signal_id: SignalSample(value=s.value, seq=s.seq)
            for signal_id, s in response.signals.items()
        }

    def log(self, node: str, *, follow: bool = False, tail: int = 0) -> Generator[str, None, None]:
        """Yield the lines of ``node``'s container log, stdout and stderr together.

        Bytes that are not UTF-8 are replaced, and the carriage return a vm's serial
        console writes before a line end is dropped. The log starts from its last ``tail``
        lines, or from its first line when 0, and ends with what the node has
        written, or, when ``follow`` is set, with the node: closing the iterator stops
        it earlier.

        Raises:
            NotFoundError: When the scenario is not running or has no such node.
            FailedPreconditionError: When the node's container is gone.
            HeraclesError: When a line grows past ``MAX_READ_BYTES`` (64 MiB) without
                an end.
        """
        request = control_pb2.LogsRequest(
            scenario_id=self._scenario.id, node=node, follow=follow, tail=tail
        )
        slices = self._conn.download(self._conn.control.Logs, request)
        for line in split_lines(piece.chunk for piece in slices):
            yield line.removesuffix(b"\n").removesuffix(b"\r").decode(errors="replace")

    def condition_link(
        self,
        node: str,
        iface: str,
        outbound: Conditioning | None = Conditioning(),  # noqa: B008 -- immutable
        inbound: Conditioning | None = Conditioning(),  # noqa: B008 -- immutable
    ) -> None:
        """Change the conditioning of the wired link ending at ``node``'s ``iface``.

        The scenario runs or is paused. ``outbound`` applies to the frames leaving that
        endpoint, ``inbound`` to those arriving at it; a clean ``Conditioning()``, the
        default, lifts a direction's conditioning, and None leaves it as it is. The
        values last until teardown, also when a node of the link is started again or
        reset, and the run records what both directions are subjected to.

        Raises:
            NotFoundError: When the endpoint terminates no wired link, or the
                scenario is not running.
            InvalidArgumentError: When no link can take the values.
            FailedPreconditionError: When one of the link's nodes is down.
        """
        request = control_pb2.ConditionLinkRequest(
            scenario_id=self._scenario.id,
            node=node,
            iface=iface,
            outbound=None if outbound is None else outbound.to_proto(),
            inbound=None if inbound is None else inbound.to_proto(),
        )
        self._conn.call(self._conn.control.ConditionLink, request)

    def pause(self) -> None:
        """Freeze every node of the running scenario; memory and links stay in place.

        The run records the interval in ``RunInfo.pauses``.

        Raises:
            NotFoundError: When the scenario is not deployed.
            FailedPreconditionError: When it is in another phase, such as paused.
            HeraclesError: When a node cannot be frozen, naming each; the scenario
                runs on, with no node frozen.
        """
        request = control_pb2.PauseRequest(scenario_id=self._scenario.id)
        self._conn.call(self._conn.control.Pause, request)

    def resume(self) -> None:
        """Thaw every node of the paused scenario.

        Raises:
            NotFoundError: When the scenario is not deployed.
            FailedPreconditionError: When it is not paused.
            HeraclesError: When a node cannot be thawed, naming each; the scenario
                stays paused, and ``resume`` can be called again.
        """
        request = control_pb2.ResumeRequest(scenario_id=self._scenario.id)
        self._conn.call(self._conn.control.Resume, request)

    def reset_node(self, node: str) -> None:
        """Start ``node`` again from its image while the others go on, and wait until it is up.

        The files the scenario copies into it are made again and what the node wrote is
        erased; a recorded run keeps the replaced container's files under ``resets/``
        and lists the reset in ``RunInfo.node_actions``.

        Raises:
            NotFoundError: When the scenario is not deployed or has no such node.
            FailedPreconditionError: When it is not running, or ``node`` holds a port or
                a radio of the host.
        """
        request = control_pb2.ResetNodeRequest(scenario_id=self._scenario.id, node=node)
        self._conn.lifecycle_call(self._conn.control.ResetNode, request)

    def snapshot(self, node: str, name: str) -> None:
        """Save the running vm ``node``'s whole state under ``name``, overwriting one so named.

        The snapshot lives in QEMU's temporary overlay: it vanishes when the
        node stops, so it serves resets within one episode, not across deploys.

        Raises:
            InvalidArgumentError: When ``name`` is not one word, starts with a
                quote or is all digits.
            FailedPreconditionError: When ``node`` is not a vm node, or does not run.
            UnavailableError: When the vm is still booting.
        """
        request = control_pb2.SnapshotRequest(scenario_id=self._scenario.id, node=node, name=name)
        self._conn.lifecycle_call(self._conn.control.Snapshot, request)

    def restore(self, node: str, name: str) -> None:
        """Return the running vm ``node`` to the state ``snapshot`` saved under ``name``.

        Raises:
            NotFoundError: When the guest holds no snapshot so named; it runs on.
            FailedPreconditionError: When ``node`` is not a vm node, or does not run.
            UnavailableError: When the vm is still booting.
            HeraclesError: When QEMU fails to load the snapshot; the node is then stopped.
        """
        request = control_pb2.RestoreSnapshotRequest(
            scenario_id=self._scenario.id, node=node, name=name
        )
        self._conn.lifecycle_call(self._conn.control.RestoreSnapshot, request)

    def snapshots(self, node: str) -> list[Snapshot]:
        """List the snapshots the running vm ``node`` holds, newest first.

        Raises:
            FailedPreconditionError: When ``node`` is not a vm node, or does not run.
            UnavailableError: When the vm is still booting.
        """
        request = control_pb2.ListSnapshotsRequest(scenario_id=self._scenario.id, node=node)
        response = self._conn.lifecycle_call(self._conn.control.ListSnapshots, request)
        return [Snapshot.from_proto(s) for s in response.snapshots]

    def stop(self) -> None:
        """Tear the scenario down now, closing its run; a second call does nothing.

        A scenario that already stopped on its own is not an error.

        Raises:
            HeraclesError: When the teardown left something on the host, such as a
                container. The scenario's next deploy removes the containers left, and
                nothing else.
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

    def _stop_after(self, error: BaseException) -> None:
        """Tear the scenario down because of ``error``, noting on it a failure to."""
        try:
            self.stop()
        except HeraclesError as err:
            error.add_note(f"tearing {self._scenario.id!r} down failed: {err}")
