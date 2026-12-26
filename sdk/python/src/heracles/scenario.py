"""A handle on one scenario, so its id is named once."""

from __future__ import annotations

from dataclasses import dataclass

from heracles.connection import Connection
from heracles.episode import Episode, Phase
from heracles.errors import FailedPreconditionError, ScenarioNotFoundError
from heracles.run import Pruned, Run, delete_runs, list_runs
from heracles.v1 import control_pb2, management_pb2


@dataclass(frozen=True)
class Status:
    """A scenario's lifecycle phase and the run it is writing."""

    phase: Phase
    #: The run of the current deploy; empty when the scenario is not deployed or the
    #: deploy does not record.
    run_id: str
    #: Why the observer paused the scenario, on a disk nearly full; empty otherwise.
    pause_reason: str = ""


@dataclass(frozen=True)
class Problem:
    """One error or warning about the scenario as it stands, from ``Scenario.check``."""

    #: The stable snake_case id of the rule, such as ``secret_unset`` or ``host_port_taken``.
    code: str
    #: ``node`` or ``bus``.
    target_kind: str
    #: The node's or the bus's name.
    target_name: str
    #: What narrows the target, such as a secret's path or ``vm.disk``; often empty.
    target_field: str
    #: The configuration section the problem is fixed in.
    section: str
    #: The problem in one sentence, with the compiler's lines for a program that does not compile.
    message: str
    #: What to do, in one sentence.
    remedy: str
    #: ``error``, which a deploy is refused for, or ``warning``, which it goes on with.
    severity: str

    @classmethod
    def from_proto(cls, msg: control_pb2.ScenarioProblem) -> Problem:
        """Build the problem from a ``heracles.v1.ScenarioProblem`` message."""
        kind = control_pb2.ProblemTargetKind.Name(msg.target.kind)
        return cls(
            code=msg.code,
            target_kind=_enum_word(kind, "PROBLEM_TARGET_KIND_"),
            target_name=msg.target.name,
            target_field=msg.target.field,
            section=msg.section,
            message=msg.message,
            remedy=msg.remedy,
            severity=_enum_word(
                control_pb2.ProblemSeverity.Name(msg.severity), "PROBLEM_SEVERITY_"
            ),
        )


@dataclass(frozen=True)
class NodeSignal:
    """One signal a node's code declares, from ``Scenario.node_signals``."""

    name: str
    #: ``input`` (read from the field bus), ``output`` (published on it) or
    #: ``memory`` (an OpenPLC %M variable).
    direction: str
    #: An OpenPLC variable's located address, such as ``%ID0``; empty otherwise.
    address: str
    #: The IEC or FMI type; empty when the code does not say.
    type: str
    #: The file it was read from, relative to the scenario's ``src/``.
    source: str

    @classmethod
    def from_proto(cls, msg: management_pb2.NodeSignal) -> NodeSignal:
        """Build the signal from a ``heracles.v1.NodeSignal`` message."""
        direction = management_pb2.SignalDirection.Name(msg.direction)
        return cls(
            name=msg.name,
            direction=_enum_word(direction, "SIGNAL_DIRECTION_"),
            address=msg.address,
            type=msg.type,
            source=msg.source,
        )


class Scenario:
    """One scenario of a backend.

    Args:
        conn: The backend's stubs and deadlines.
        scenario_id: The scenario's id.
    """

    def __init__(self, conn: Connection, scenario_id: str) -> None:
        """Bind the handle to one scenario; nothing is read until asked."""
        self._conn = conn
        self.id = scenario_id

    def revision(self) -> str:
        """Return the scenario's current source revision, which a deploy must name.

        Raises:
            ScenarioNotFoundError: When the backend lists no such scenario.
        """
        listing = self._conn.call(self._conn.control.List, control_pb2.ListRequest())
        for summary in listing.summaries:
            if summary.id == self.id:
                return str(summary.revision)
        raise ScenarioNotFoundError(f"scenario {self.id!r} not found")

    def status(self) -> Status:
        """Return the scenario's phase and run.

        Raises:
            NotFoundError: When the backend has no such scenario.
        """
        request = control_pb2.StatusRequest(scenario_id=self.id)
        r = self._conn.call(self._conn.control.Status, request)
        phase = _enum_word(control_pb2.Phase.Name(r.phase), "PHASE_")
        return Status(phase=Phase(phase), run_id=r.run_id, pause_reason=r.pause_reason)

    def check(self) -> list[Problem]:
        """Return the errors a deploy would be refused for, then the warnings it goes on with."""
        request = control_pb2.CheckScenarioRequest(scenario_id=self.id)
        response = self._conn.call(self._conn.control.CheckScenario, request)
        return [Problem.from_proto(p) for p in response.problems]

    def node_signals(self, node: str) -> list[NodeSignal]:
        """Return the signals ``node`` declares in its code, read from the sources at rest.

        An input that a binding of the node writes is left out: it is not read from the field bus.

        Raises:
            NotFoundError: When the scenario has no such node.
            FailedPreconditionError: When the node's code does not say its signals.
        """
        request = management_pb2.ListNodeSignalsRequest(scenario_id=self.id, node=node)
        response = self._conn.call(self._conn.management.ListNodeSignals, request)
        (entry,) = response.nodes
        if entry.error:
            raise FailedPreconditionError(entry.error)
        return [NodeSignal.from_proto(s) for s in entry.signals]

    def episode(self, *, record: bool = True) -> Episode:
        """Prepare one deploy, run by entering the returned context manager.

        Args:
            record: Whether the deploy opens an observer run; a scenario with an
                actor node records regardless.
        """
        return Episode(self, self._conn, record=record)

    def put_file(self, path: str, content: bytes) -> str:
        """Write a file into the scenario's ``src/files/``, e.g. a policy a node gets a copy of.

        Args:
            path: Under ``files/``, as a node's ``binds`` entry names it,
                e.g. ``files/attacker/policy.json``.
            content: The file's bytes, at most ``management.max_file_bytes``.

        Returns:
            The scenario's new source revision.

        Raises:
            ScenarioNotFoundError: When the backend lists no such scenario.
            SourceConflictError: When the sources changed between reading the
                revision and writing the file.
            InvalidArgumentError: When the path, a name in it or the size is refused.
        """
        request = management_pb2.PutScenarioFileRequest(
            scenario_id=self.id, path=path, content=content, expected_revision=self.revision()
        )
        return str(self._conn.call(self._conn.management.PutScenarioFile, request).revision)

    def runs(self) -> list[Run]:
        """List the scenario's recorded runs, newest first."""
        return list_runs(self._conn, self.id)

    def run(self, run_id: str) -> Run:
        """Name one run of the scenario; nothing is read until asked."""
        return Run(self._conn, self.id, run_id)

    def delete_runs(self, run_ids: list[str]) -> Pruned:
        """Delete runs of the scenario by id.

        Nothing is deleted if one is in progress (FailedPreconditionError); one already
        gone counts as deleted.
        """
        return delete_runs(self._conn, [(self.id, run_id) for run_id in run_ids])


def _enum_word(name: str, prefix: str) -> str:
    """Return a proto enum value's name as a lower-case word; empty for the unspecified one."""
    word = name.removeprefix(prefix).lower()
    return "" if word == "unspecified" else word
