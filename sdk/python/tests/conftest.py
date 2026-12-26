"""A fake backend for the SDK's tests: ControlService and ManagementService over real gRPC.

The run it serves is the fixture the Go observer writes and keeps in sync
(``backend/orchestration/observer/fixture_test.go``), so the SDK is tested
against the exact files the observer produces.
"""

from __future__ import annotations

import json
import threading
import time
from collections.abc import Iterator
from concurrent import futures
from dataclasses import dataclass
from pathlib import Path

import grpc
import pytest

from heracles.v1 import control_pb2 as pb
from heracles.v1 import control_pb2_grpc, management_pb2_grpc
from heracles.v1 import management_pb2 as mpb
from heracles.v1 import topology_pb2 as tpb

#: The recorded run the Go observer writes for these tests.
FIXTURE_RUN = Path(__file__).parent / "fixtures" / "observed" / "20261007T120000Z"

Ctx = grpc.ServicerContext


def _set_conditioning(msg: tpb.LinkConditioning, recorded: object) -> None:
    """Fill a wire direction from its run.json shape (durations in nanoseconds)."""
    assert isinstance(recorded, dict)
    msg.delay.FromNanoseconds(int(recorded.get("delay_ns", 0)))
    msg.jitter.FromNanoseconds(int(recorded.get("jitter_ns", 0)))
    msg.loss_percent = float(recorded.get("loss_percent", 0))
    msg.corrupt_percent = float(recorded.get("corrupt_percent", 0))
    msg.rate_bits_per_sec = int(recorded.get("rate_bits_per_sec", 0))


class FakeControl(control_pb2_grpc.ControlServiceServicer):
    """A scripted ControlService: one scenario, "demo", whose one run is the fixture."""

    def __init__(self) -> None:
        """Start with the scenario stopped and deploys reaching the running phase."""
        record = json.loads((FIXTURE_RUN / "run.json").read_text())
        self.run_id: str = record["id"]
        self.format_version: int = record["format_version"]
        self.notes: list[str] = record["notes"]
        self.node_exits: list[dict[str, object]] = record["node_exits"]
        self.node_actions: list[dict[str, str]] = record["node_actions"]
        self.pauses: list[dict[str, str]] = record["pauses"]
        self.conditioning_changes: list[dict[str, object]] = record["conditioning_changes"]
        #: The run's source identity, or None to list the run without one.
        self.source: dict[str, object] | None = record["source"]
        #: The run's start instant, or None to list the run without one.
        self.start: dict[str, object] | None = record["start"]
        #: The ConditionLink requests received.
        self.conditioned: list[pb.ConditionLinkRequest] = []
        self.running = False
        #: The phase the scenario is in while it is not deployed.
        self.stopped_phase = pb.PHASE_STOPPED
        #: A code Deploy is refused with, before its first event.
        self.deploy_error: grpc.StatusCode | None = None
        #: Why the startup fails after its first event; empty when it does not.
        self.startup_error = ""
        #: Whether another client stops the scenario while it starts.
        self.stopped_while_starting = False
        #: What a teardown leaves on the host; empty when it leaves nothing.
        self.left_behind = ""
        self.deployed: list[pb.DeployRequest] = []
        self.destroyed = 0
        self.deletes: list[pb.DeleteObservedRunsRequest] = []
        #: Runs listed after the fixture's.
        self.other_runs: list[pb.ObservedRun] = []
        #: Why the observer paused the running scenario; empty when it did not.
        self.pause_reason = ""
        #: Files served next to the fixture's, by path.
        self.extra_files: dict[str, bytes] = {}
        #: When set, a download waits for it between its two chunks.
        self.hold_download: threading.Event | None = None
        #: Set when a download's RPC terminates, however it ends.
        self.download_ended = threading.Event()
        #: Whether the last download sent its second chunk.
        self.download_completed = False
        #: The seconds left before the deadline when each RPC arrived, by RPC name.
        self.deadlines: dict[str, float] = {}
        #: Seconds List sleeps before answering.
        self.list_delay = 0.0
        #: Seconds Deploy sleeps before its first event.
        self.deploy_delay = 0.0
        #: Whether the scenario's nodes are paused.
        self.paused = False
        #: The nodes reset, in order.
        self.reset: list[str] = []
        #: The snapshots each vm node holds, by node, then by name.
        self.snapshots: dict[str, dict[str, int]] = {}
        #: The snapshot each node was last restored to.
        self.restored: dict[str, str] = {}
        self.signal_reads = 0
        #: The chunks of every node's log, and the requests that asked for one.
        self.log: list[bytes] = []
        self.log_requests: list[pb.LogsRequest] = []
        #: Set when the RPC of a followed log terminates.
        self.log_released = threading.Event()

    def List(self, request: pb.ListRequest, context: Ctx) -> pb.ListResponse:  # noqa: N802
        """List the one scenario at revision rev-7, after ``list_delay`` seconds."""
        self._note("List", context)
        time.sleep(self.list_delay)
        return pb.ListResponse(summaries=[pb.Summary(id="demo", revision="rev-7")])

    def Deploy(self, request: pb.DeployRequest, context: Ctx) -> Iterator[pb.Event]:  # noqa: N802
        """Record the deploy and stream its events, ending as the script says."""
        if self.deploy_error is not None:
            context.abort(self.deploy_error, "deploy refused")
        self._note("Deploy", context)
        self.deployed.append(request)
        self.running = True
        time.sleep(self.deploy_delay)
        yield pb.Event(message="checking the scenario")
        if self.startup_error:
            self.running = False
            self.stopped_phase = pb.PHASE_FAILED
            context.abort(grpc.StatusCode.INTERNAL, self.startup_error)
        if self.stopped_while_starting:
            self.running = False
            return
        yield pb.Event(message="running")

    def Status(self, request: pb.StatusRequest, context: Ctx) -> pb.StatusResponse:  # noqa: N802
        """Report the phase and, while it runs, the run id; NOT_FOUND for another scenario."""
        if request.scenario_id != "demo":
            context.abort(grpc.StatusCode.NOT_FOUND, "no such scenario")
        if not self.running:
            return pb.StatusResponse(phase=self.stopped_phase)
        phase = pb.PHASE_PAUSED if self.pause_reason else pb.PHASE_RUNNING
        return pb.StatusResponse(phase=phase, run_id=self.run_id, pause_reason=self.pause_reason)

    def Destroy(self, request: pb.DestroyRequest, context: Ctx) -> Iterator[pb.Event]:  # noqa: N802
        """Stop the scenario, or NOT_FOUND when it is already stopped; it may leave something."""
        if not self.running:
            context.abort(grpc.StatusCode.NOT_FOUND, "scenario not running")
        self._note("Destroy", context)
        self.running = False
        self.destroyed += 1
        yield pb.Event(message="stopping")
        if self.left_behind:
            self.stopped_phase = pb.PHASE_FAILED
            context.abort(grpc.StatusCode.INTERNAL, self.left_behind)
        yield pb.Event(message="stopped")

    def ReadSignals(  # noqa: N802
        self, request: pb.ReadSignalsRequest, context: Ctx
    ) -> pb.ReadSignalsResponse:
        """Report every signal, or those asked for, stamped with the count of this read."""
        if not self.running:
            context.abort(grpc.StatusCode.NOT_FOUND, "scenario not running")
        self.signal_reads += 1
        known = ("level", "flow", "valve")
        for signal_id in request.signal_ids:
            if signal_id not in known:
                context.abort(grpc.StatusCode.NOT_FOUND, f"no signal {signal_id}")
        read = pb.SignalValue(value=1.5, seq=self.signal_reads)
        return pb.ReadSignalsResponse(signals=dict.fromkeys(request.signal_ids or known, read))

    def ConditionLink(  # noqa: N802
        self, request: pb.ConditionLinkRequest, context: Ctx
    ) -> pb.ConditionLinkResponse:
        """Record the change; NOT_FOUND when stopped or for an iface other than eth1."""
        if not self.running or request.iface != "eth1":
            context.abort(grpc.StatusCode.NOT_FOUND, "no wired link at this endpoint")
        self.conditioned.append(request)
        return pb.ConditionLinkResponse()

    def ListObservedRuns(  # noqa: N802
        self, request: pb.ListObservedRunsRequest, context: Ctx
    ) -> pb.ListObservedRunsResponse:
        """List the fixture run and ``other_runs``."""
        return pb.ListObservedRunsResponse(runs=[self._run(), *self.other_runs])

    def GetObservedRun(  # noqa: N802
        self, request: pb.GetObservedRunRequest, context: Ctx
    ) -> pb.GetObservedRunResponse:
        """Return the fixture run and its files; NOT_FOUND for another run."""
        if request.run_id != self.run_id:
            context.abort(grpc.StatusCode.NOT_FOUND, "run not found")
        files = self._files()
        return pb.GetObservedRunResponse(
            run=self._run(),
            files=[pb.ObservedFile(path=p, size_bytes=len(files[p])) for p in sorted(files)],
        )

    def _run(self) -> pb.ObservedRun:
        """Return the fixture run, in progress while the scenario runs."""
        run = pb.ObservedRun(
            scenario_id="demo",
            run_id=self.run_id,
            close_reason="" if self.running else "destroy",
            in_progress=self.running,
            notes=self.notes,
            size_bytes=sum(len(c) for c in self._files().values()),
            format_version=self.format_version,
        )
        if self.source is not None:
            run.source.tree = str(self.source["tree"])
            run.source.commit = str(self.source["commit"])
            run.source.clean = bool(self.source["clean"])
        if self.start is not None:
            run.start.monotonic_ns = int(str(self.start["monotonic_ns"]))
            run.start.at.FromJsonString(str(self.start["at"]))
        for e in self.node_exits:
            exit_msg = run.node_exits.add(node=e["node"], exit_code=e["exit_code"])
            exit_msg.at.FromJsonString(str(e["at"]))
        for a in self.node_actions:
            action = run.node_actions.add(
                node=a["node"], action=a["action"], error=a.get("error", "")
            )
            action.start.FromJsonString(a["start"])
            if "end" in a:
                action.end.FromJsonString(a["end"])
        for p in self.pauses:
            pause = run.pauses.add(error=p.get("error", ""), reason=p.get("reason", ""))
            pause.start.FromJsonString(p["start"])
            if "end" in p:
                pause.end.FromJsonString(p["end"])
        for c in self.conditioning_changes:
            change = run.conditioning_changes.add(node=c["node"], iface=c["iface"])
            for direction in ("outbound", "inbound"):
                _set_conditioning(getattr(change, direction), c[direction])
            change.at.FromJsonString(str(c["at"]))
        run.started.FromSeconds(1_791_374_400)
        if not self.running:
            run.closed.FromSeconds(1_791_374_403)
        return run

    def DownloadObservedFile(  # noqa: N802
        self, request: pb.DownloadObservedFileRequest, context: Ctx
    ) -> Iterator[pb.DownloadObservedFileResponse]:
        """Stream one file of the run in two chunks, waiting on ``hold_download`` between."""
        self._note("DownloadObservedFile", context)
        context.add_callback(self.download_ended.set)
        self.download_completed = False
        data = self._files()[request.path]
        half = len(data) // 2
        yield pb.DownloadObservedFileResponse(chunk=data[:half])
        if self.hold_download is not None:
            self.hold_download.wait(timeout=5)
        yield pb.DownloadObservedFileResponse(chunk=data[half:])
        self.download_completed = True

    def DeleteObservedRuns(  # noqa: N802
        self, request: pb.DeleteObservedRunsRequest, context: Ctx
    ) -> pb.DeleteObservedRunsResponse:
        """Record the request and report what the runs held."""
        self.deletes.append(request)
        return pb.DeleteObservedRunsResponse(space_reclaimed_bytes=10)

    def CheckScenario(  # noqa: N802
        self, request: pb.CheckScenarioRequest, context: Ctx
    ) -> pb.CheckScenarioResponse:
        """Report an error with a node's secret and a warning about the scenario as a whole."""
        return pb.CheckScenarioResponse(
            problems=[
                pb.ScenarioProblem(
                    code="secret_unset",
                    target=pb.ProblemTarget(
                        kind=pb.PROBLEM_TARGET_KIND_NODE, name="plc", field="env.TOKEN"
                    ),
                    section="secrets",
                    message="plc has no value for env.TOKEN",
                    remedy="Set the secret.",
                    severity=pb.PROBLEM_SEVERITY_ERROR,
                ),
                pb.ScenarioProblem(
                    code="empty",
                    message="no nodes",
                    remedy="Add a node.",
                    severity=pb.PROBLEM_SEVERITY_WARNING,
                ),
            ]
        )

    def Pause(self, request: pb.PauseRequest, context: Ctx) -> pb.PauseResponse:  # noqa: N802
        """Pause the running scenario; NOT_FOUND when it is stopped."""
        if not self.running:
            context.abort(grpc.StatusCode.NOT_FOUND, "scenario not running")
        self.paused = True
        return pb.PauseResponse()

    def Resume(self, request: pb.ResumeRequest, context: Ctx) -> pb.ResumeResponse:  # noqa: N802
        """Resume the paused scenario; FAILED_PRECONDITION when it is not paused."""
        if not self.paused:
            context.abort(grpc.StatusCode.FAILED_PRECONDITION, "scenario not paused")
        self.paused = False
        return pb.ResumeResponse()

    def ResetNode(  # noqa: N802
        self, request: pb.ResetNodeRequest, context: Ctx
    ) -> pb.ResetNodeResponse:
        """Reset node plc1; NOT_FOUND for any other."""
        self._note("ResetNode", context)
        if request.node != "plc1":
            context.abort(grpc.StatusCode.NOT_FOUND, "node not found in scenario")
        self.reset.append(request.node)
        return pb.ResetNodeResponse()

    def Snapshot(  # noqa: N802
        self, request: pb.SnapshotRequest, context: Ctx
    ) -> pb.SnapshotResponse:
        """Save a snapshot of node vm1; an all-digit name is INVALID_ARGUMENT."""
        self._note("Snapshot", context)
        self._check_vm(request.node, request.name, context)
        self.snapshots.setdefault(request.node, {})[request.name] = 4096
        return pb.SnapshotResponse()

    def RestoreSnapshot(  # noqa: N802
        self, request: pb.RestoreSnapshotRequest, context: Ctx
    ) -> pb.RestoreSnapshotResponse:
        """Record the restore of a snapshot node vm1 holds."""
        self._note("RestoreSnapshot", context)
        self._check_vm(request.node, request.name, context)
        if request.name not in self.snapshots.get(request.node, {}):
            context.abort(grpc.StatusCode.NOT_FOUND, "snapshot not found")
        self.restored[request.node] = request.name
        return pb.RestoreSnapshotResponse()

    def ListSnapshots(  # noqa: N802
        self, request: pb.ListSnapshotsRequest, context: Ctx
    ) -> pb.ListSnapshotsResponse:
        """List node vm1's snapshots, each taken at the fixture run's start."""
        self._note("ListSnapshots", context)
        response = pb.ListSnapshotsResponse()
        for name, size in sorted(self.snapshots.get(request.node, {}).items()):
            snap = response.snapshots.add(name=name, size_bytes=size)
            snap.taken.FromSeconds(1_791_374_400)
        return response

    def Logs(self, request: pb.LogsRequest, context: Ctx) -> Iterator[pb.LogsResponse]:  # noqa: N802
        """Record the request and stream ``log``'s chunks, holding a followed one open."""
        self.log_requests.append(request)
        for chunk in self.log:
            yield pb.LogsResponse(chunk=chunk)
        if request.follow:
            self.log_released = threading.Event()
            context.add_callback(self.log_released.set)
            self.log_released.wait(10)

    def _check_vm(self, node: str, name: str, context: Ctx) -> None:
        """Abort like the backend for a node other than vm1 or an all-digit name."""
        if node != "vm1":
            context.abort(grpc.StatusCode.FAILED_PRECONDITION, "not a vm node")
        if name.isdigit():
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "snapshot name is all digits")

    def _note(self, rpc: str, context: Ctx) -> None:
        """Record the seconds left before the call's deadline when it arrived."""
        self.deadlines[rpc] = context.time_remaining()

    def _files(self) -> dict[str, bytes]:
        """Every file of the run: the fixture's, then the extra ones."""
        files = {
            p.relative_to(FIXTURE_RUN).as_posix(): p.read_bytes()
            for p in FIXTURE_RUN.rglob("*")
            if p.is_file()
        }
        files.update(self.extra_files)
        return files


class FakeManagement(management_pb2_grpc.ManagementServiceServicer):
    """A ManagementService that records written scenario files."""

    def __init__(self) -> None:
        """Start with nothing written."""
        self.writes: list[mpb.PutScenarioFileRequest] = []

    def PutScenarioFile(  # noqa: N802
        self, request: mpb.PutScenarioFileRequest, context: Ctx
    ) -> mpb.PutScenarioFileResponse:
        """Record the write and report the revision it produced."""
        self.writes.append(request)
        return mpb.PutScenarioFileResponse(revision="rev-8")

    def ListNodeSignals(  # noqa: N802
        self, request: mpb.ListNodeSignalsRequest, context: Ctx
    ) -> mpb.ListNodeSignalsResponse:
        """List an OpenPLC input and an untyped script output for node plc, a fault for ctl."""
        if request.node == "ctl":
            return mpb.ListNodeSignalsResponse(
                nodes=[mpb.NodeSignals(node="ctl", error="files/ctl.py does not exist")]
            )
        if request.node != "plc":
            context.abort(grpc.StatusCode.NOT_FOUND, "node not found")
        signals = [
            mpb.NodeSignal(
                name="level_in",
                direction=mpb.SIGNAL_DIRECTION_INPUT,
                address="%ID0",
                type="REAL",
                source="files/plc/program.st",
            ),
            mpb.NodeSignal(name="valve", source="scenario.yaml"),
        ]
        return mpb.ListNodeSignalsResponse(nodes=[mpb.NodeSignals(node="plc", signals=signals)])


@dataclass
class Backend:
    """A running fake backend and its address."""

    control: FakeControl
    management: FakeManagement
    target: str


@pytest.fixture
def backend() -> Iterator[Backend]:
    """Serve a fake backend on a free local port."""
    control, management = FakeControl(), FakeManagement()
    server = grpc.server(futures.ThreadPoolExecutor(max_workers=4))
    control_pb2_grpc.add_ControlServiceServicer_to_server(control, server)
    management_pb2_grpc.add_ManagementServiceServicer_to_server(management, server)
    port = server.add_insecure_port("127.0.0.1:0")
    server.start()
    yield Backend(control, management, f"127.0.0.1:{port}")
    server.stop(grace=None)
