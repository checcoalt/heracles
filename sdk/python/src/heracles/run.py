"""A recorded run: one deploy's directory under the scenario's ``observed/``, read lazily."""

from __future__ import annotations

from collections.abc import Generator, Iterable, Iterator
from dataclasses import dataclass
from datetime import UTC, datetime
from pathlib import Path, PurePosixPath, PureWindowsPath

from heracles.conditioning import ConditioningChange
from heracles.connection import Connection
from heracles.errors import (
    HeraclesError,
    InvalidArgumentError,
    NotFoundError,
    UnsupportedFormatError,
)
from heracles.signals import SignalSeries
from heracles.v1 import control_pb2

#: The run layout version this SDK reads (the observer's FormatVersion).
SUPPORTED_FORMAT = 2
#: The largest file ``Run.read`` holds in memory; ``stream`` and ``download`` have no limit.
MAX_READ_BYTES = 64 * 1024 * 1024
#: File names Windows reserves for devices, with or without an extension.
_RESERVED_NAMES = frozenset(
    ["CON", "PRN", "AUX", "NUL"]
    + [f"COM{i}" for i in range(1, 10)]
    + [f"LPT{i}" for i in range(1, 10)]
)


@dataclass(frozen=True)
class NodeExit:
    """A node whose container stopped on its own during a run.

    Not through an operation of ``RunInfo.node_actions`` nor the teardown.
    """

    node: str
    #: The container process's exit status.
    exit_code: int
    at: datetime

    @classmethod
    def from_proto(cls, msg: control_pb2.NodeExit) -> NodeExit:
        """Build the exit from a ``heracles.v1.NodeExit`` message."""
        return cls(node=msg.node, exit_code=msg.exit_code, at=msg.at.ToDatetime(tzinfo=UTC))


@dataclass(frozen=True)
class NodeAction:
    """An operation made on one node while a run went on."""

    node: str
    #: ``stop``, ``start`` or ``reset``.
    action: str
    #: The operation's interval: the node leaves its links, radios and buses within a
    #: stop, and is up again at the end of a start or a reset. The end is None while it
    #: goes on, or when a crash of the backend cut it short.
    start: datetime
    end: datetime | None
    #: Why it failed, empty when it did not; it may have stopped the node all the same.
    error: str

    @classmethod
    def from_proto(cls, msg: control_pb2.NodeAction) -> NodeAction:
        """Build the action from a ``heracles.v1.NodeAction`` message."""
        return cls(
            node=msg.node,
            action=msg.action,
            start=msg.start.ToDatetime(tzinfo=UTC),
            end=msg.end.ToDatetime(tzinfo=UTC) if msg.HasField("end") else None,
            error=msg.error,
        )


@dataclass(frozen=True)
class Pause:
    """An interval in which the nodes of a run were frozen.

    What was recorded in it is not the behavior of a running scenario.
    """

    #: Before the first node froze.
    start: datetime
    #: After the last node thawed; None for a pause that goes on or that the run ended in.
    end: datetime | None
    #: Why the pause failed and was undone, empty for one that did not: some of the
    #: nodes were frozen until ``end``, never all.
    error: str

    @classmethod
    def from_proto(cls, msg: control_pb2.PauseInterval) -> Pause:
        """Build the pause from a ``heracles.v1.PauseInterval`` message."""
        return cls(
            start=msg.start.ToDatetime(tzinfo=UTC),
            end=msg.end.ToDatetime(tzinfo=UTC) if msg.HasField("end") else None,
            error=msg.error,
        )


@dataclass(frozen=True)
class Source:
    """What a run deployed, by content and commit.

    Unlike the revision, a token valid only within the backend process that
    issued it, a source compares across processes and machines: the same
    content always has the same tree.
    """

    #: Git tree id of the deployed sources, the shared node types inlined.
    tree: str
    #: Head of the selected branch of a linked scenario; empty when unlinked.
    commit: str
    #: True when the versioned sources equalled ``commit``'s, ignored files aside.
    clean: bool

    @classmethod
    def from_proto(cls, msg: control_pb2.ObservedSource) -> Source:
        """Build the source from a ``heracles.v1.ObservedSource`` message."""
        return cls(tree=msg.tree, commit=msg.commit, clean=msg.clean)


@dataclass(frozen=True)
class Start:
    """The instant every plant, controller and openplc node took its first step at.

    Each such node steps on the grid ``start + k * step`` from then on, with
    its own step, so its k-th step falls at ``at + k * step``. VM and
    hardware nodes keep their own clocks and are not on this grid.
    """

    #: The instant on the host's CLOCK_MONOTONIC, which the containers share:
    #: the clock the nodes log their first step on.
    monotonic_ns: int
    #: Its wall-clock equivalent, read when it was set: what the wall-clock
    #: timestamps of samples, frames and records are placed against.
    at: datetime

    @classmethod
    def from_proto(cls, msg: control_pb2.ObservedStart) -> Start:
        """Build the start from a ``heracles.v1.ObservedStart`` message."""
        return cls(monotonic_ns=msg.monotonic_ns, at=msg.at.ToDatetime(tzinfo=UTC))


@dataclass(frozen=True)
class RunInfo:
    """What run.json and the backend say about a run."""

    scenario_id: str
    run_id: str
    #: The scenario source revision the run deployed: an opaque token.
    revision: str
    #: What the run deployed, by content and commit; None when not identified.
    source: Source | None
    started: datetime
    #: When the simulated nodes took their first step; None for a run that
    #: ended before the scenario was ready.
    start: Start | None
    #: When an orderly teardown ended the run; None while it runs or after a crash.
    closed: datetime | None
    #: ``destroy``, ``shutdown`` or ``failed``; empty when ``closed`` is None.
    close_reason: str
    #: True while the scenario is still writing the run.
    in_progress: bool
    #: True once the run hit the observer's byte budget and its streams stopped.
    truncated: bool
    #: What the observer could not collect, and the faults that took a node off a medium
    #: or its egress, one line each.
    notes: tuple[str, ...]
    size_bytes: int
    #: The run's layout version; 0 for a run recorded before versions existed.
    format_version: int
    #: The nodes whose container stopped on its own, in the order they stopped.
    node_exits: tuple[NodeExit, ...]
    #: The operations made on single nodes, in the order they were made.
    node_actions: tuple[NodeAction, ...]
    #: The intervals in which the nodes were frozen, in order.
    pauses: tuple[Pause, ...]
    #: The changes made to links' conditioning while the scenario ran, in order.
    conditioning_changes: tuple[ConditioningChange, ...]

    @classmethod
    def from_proto(cls, msg: control_pb2.ObservedRun) -> RunInfo:
        """Build the info from a ``heracles.v1.ObservedRun`` message."""
        return cls(
            scenario_id=msg.scenario_id,
            run_id=msg.run_id,
            revision=msg.revision,
            source=Source.from_proto(msg.source) if msg.HasField("source") else None,
            started=msg.started.ToDatetime(tzinfo=UTC),
            start=Start.from_proto(msg.start) if msg.HasField("start") else None,
            closed=msg.closed.ToDatetime(tzinfo=UTC) if msg.HasField("closed") else None,
            close_reason=msg.close_reason,
            in_progress=msg.in_progress,
            truncated=msg.truncated,
            notes=tuple(msg.notes),
            size_bytes=msg.size_bytes,
            format_version=msg.format_version,
            node_exits=tuple(NodeExit.from_proto(e) for e in msg.node_exits),
            node_actions=tuple(NodeAction.from_proto(a) for a in msg.node_actions),
            pauses=tuple(Pause.from_proto(p) for p in msg.pauses),
            conditioning_changes=tuple(
                ConditioningChange.from_proto(c) for c in msg.conditioning_changes
            ),
        )


@dataclass(frozen=True)
class FileInfo:
    """One file of a run."""

    #: Relative to the run's directory, with forward slashes.
    path: str
    size_bytes: int


@dataclass(frozen=True)
class Pruned:
    """What a deletion of runs removed."""

    #: Each deleted run as ``(scenario_id, run_id)``.
    deleted: tuple[tuple[str, str], ...]
    bytes_freed: int

    @classmethod
    def from_proto(cls, msg: control_pb2.DeleteObservedRunsResponse) -> Pruned:
        """Build the result from a ``DeleteObservedRunsResponse``."""
        deleted = tuple((ref.scenario_id, ref.run_id) for ref in msg.deleted)
        return cls(deleted=deleted, bytes_freed=msg.space_reclaimed_bytes)


def delete_runs(
    conn: Connection,
    refs: Iterable[tuple[str, str]],
    older_than: datetime | None,
) -> Pruned:
    """Delete the named runs, or every closed run older than a time, on any scenario."""
    request = control_pb2.DeleteObservedRunsRequest(
        runs=[control_pb2.ObservedRunRef(scenario_id=s, run_id=r) for s, r in refs]
    )
    if older_than is not None:
        # protobuf would read a datetime without a zone as UTC
        request.older_than.FromDatetime(older_than.astimezone(UTC))
    return Pruned.from_proto(conn.call(conn.control.DeleteObservedRuns, request))


def list_runs(conn: Connection, scenario_id: str, run_id: str = "") -> list[Run]:
    """List the runs of one scenario, or of every scenario for an empty id, newest first.

    A ``run_id`` keeps only that run.
    """
    request = control_pb2.ListObservedRunsRequest(scenario_id=scenario_id, run_id=run_id)
    runs = conn.call(conn.control.ListObservedRuns, request).runs
    return [Run(conn, msg.scenario_id, msg.run_id, RunInfo.from_proto(msg)) for msg in runs]


class Run:
    """One recorded run, read from the backend on demand."""

    def __init__(
        self,
        conn: Connection,
        scenario_id: str,
        run_id: str,
        info: RunInfo | None = None,
    ) -> None:
        """Name a run; ``info`` is what a listing already returned, if any."""
        self._conn = conn
        self.scenario_id = scenario_id
        self.run_id = run_id
        self._info = info

    @property
    def info(self) -> RunInfo:
        """The run's metadata, fetched on first use; ``refresh`` reads it again."""
        if self._info is None:
            return self.refresh()
        return self._info

    def refresh(self) -> RunInfo:
        """Read the run's metadata again, e.g. once its scenario was destroyed.

        Raises:
            NotFoundError: When the backend lists no such run.
        """
        for run in list_runs(self._conn, self.scenario_id, self.run_id):
            self._info = run.info
            return run.info
        raise NotFoundError(f"run {self.run_id!r} of scenario {self.scenario_id!r} not found")

    def files(self, prefix: str = "") -> list[FileInfo]:
        """List the run's files whose path starts with ``prefix``, sorted by path."""
        request = control_pb2.ListObservedFilesRequest(
            scenario_id=self.scenario_id, run_id=self.run_id
        )
        listing = self._conn.call(self._conn.control.ListObservedFiles, request).files
        return [FileInfo(f.path, f.size_bytes) for f in listing if f.path.startswith(prefix)]

    def stream(self, path: str) -> Generator[bytes, None, None]:
        """Yield one file of the run in chunks; closing the iterator early cancels the download."""
        request = control_pb2.DownloadObservedFileRequest(
            scenario_id=self.scenario_id, run_id=self.run_id, path=path
        )
        for chunk in self._conn.download(self._conn.control.DownloadObservedFile, request):
            yield chunk.chunk

    def read(self, path: str) -> bytes:
        """Return one file of the run, whole.

        Raises:
            HeraclesError: When the file is larger than ``MAX_READ_BYTES``.
        """
        data = bytearray()
        for chunk in self.stream(path):
            data += chunk
            if len(data) > MAX_READ_BYTES:
                raise HeraclesError(
                    f"run file {path!r} exceeds {MAX_READ_BYTES} bytes: use stream or download"
                )
        return bytes(data)

    def download(self, dest: Path, prefix: str = "") -> Path:
        """Copy the run's files under ``prefix`` into ``dest/<run_id>/``, keeping the layout.

        Returns:
            The run's local directory.

        Raises:
            InvalidArgumentError: When the backend lists a path that would leave it.
        """
        root = dest / self.run_id
        for f in self.files(prefix):
            target = _local_path(root, f.path)
            target.parent.mkdir(parents=True, exist_ok=True)
            with target.open("wb") as out:
                for chunk in self.stream(f.path):
                    out.write(chunk)
        return root

    def signals(self) -> SignalSeries:
        """Parse the run's recorded signals stream.

        A line still being written when the run is read is left out.

        Raises:
            UnsupportedFormatError: When the run's layout version is not one this SDK reads.
        """
        self._require_format()
        return SignalSeries.parse(
            line for f in self.files("signals-") for line in _whole_lines(self.stream(f.path))
        )

    def seeds(self) -> dict[str, dict[str, bytes]]:
        """Return the files copied into each node before it started (its ``:copy`` binds).

        Returns:
            For each node, each copied file's container path mapped to its bytes.

        Raises:
            UnsupportedFormatError: When the run's layout version is not one this SDK reads.
        """
        self._require_format()
        seeds: dict[str, dict[str, bytes]] = {}
        for f in self.files("seeds/"):
            node, _, rel = f.path.removeprefix("seeds/").partition("/")
            seeds.setdefault(node, {})["/" + rel] = self.read(f.path)
        return seeds

    def specs(self) -> dict[str, bytes]:
        """Return the files the deploy compiled for the nodes, as each node received them.

        A node's spec (``<node>.json``), its generated network, proxy or DNS
        script (``<node>.sh``, ``<node>.proxy.sh``, ``<node>.dns.sh``), its
        resolver file and the scenario files it mounts read-only.

        Returns:
            Each file's name mapped to its bytes.

        Raises:
            UnsupportedFormatError: When the run's layout version is not one this SDK reads.
        """
        self._require_format()
        return {f.path.removeprefix("specs/"): self.read(f.path) for f in self.files("specs/")}

    def delete(self) -> Pruned:
        """Delete the run; the run of a running scenario is refused (FailedPreconditionError)."""
        return delete_runs(self._conn, [(self.scenario_id, self.run_id)], None)

    def _require_format(self) -> None:
        """Refuse to parse a run recorded in a layout this SDK does not read."""
        version = self.info.format_version
        if version != SUPPORTED_FORMAT:
            raise UnsupportedFormatError(
                f"run {self.run_id!r} has layout version {version}; "
                f"this SDK reads {SUPPORTED_FORMAT}"
            )


def _whole_lines(chunks: Iterable[bytes]) -> Iterator[str]:
    """Yield the newline-terminated lines of a chunked file, leaving out an unterminated tail.

    Raises:
        HeraclesError: When a line grows past ``MAX_READ_BYTES``.
    """
    pending = b""
    for chunk in chunks:
        *lines, pending = (pending + chunk).split(b"\n")
        yield from (line.decode() for line in lines)
        if len(pending) > MAX_READ_BYTES:
            raise HeraclesError(f"a line exceeds {MAX_READ_BYTES} bytes")


def _local_path(root: Path, remote: str) -> Path:
    """Map a run file's path onto ``root``, refusing one that would leave it on any OS.

    Raises:
        InvalidArgumentError: For an empty or absolute path, a ``..`` part, a
            backslash or colon (a Windows separator or drive), or a Windows
            reserved device name.
    """
    rel = PurePosixPath(remote)
    if not rel.parts or rel.is_absolute() or any(_unsafe_part(p) for p in rel.parts):
        raise InvalidArgumentError(f"refusing run file path {remote!r}")
    return root.joinpath(*rel.parts)


def _unsafe_part(part: str) -> bool:
    """Return whether one path part could leave its directory or name a device on Windows."""
    # A colon is a drive or a stream on Windows; a backslash splits the part there
    if part == ".." or ":" in part or len(PureWindowsPath(part).parts) != 1:
        return True
    return part.split(".")[0].rstrip(" ").upper() in _RESERVED_NAMES
