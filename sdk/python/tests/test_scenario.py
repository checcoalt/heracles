"""Tests of the client and the Scenario handle against a fake backend."""

from __future__ import annotations

import socket
import time
from datetime import UTC, datetime

import pytest

import heracles
from conftest import Backend
from heracles import NotFoundError, ScenarioNotFoundError
from heracles.v1 import control_pb2 as pb


def test_client_lists_scenarios_and_runs(backend: Backend) -> None:
    """The client lists scenario ids and every scenario's runs."""
    with heracles.connect(backend.target) as h:
        assert h.scenarios() == ["demo"]
        assert [r.run_id for r in h.runs()] == ["20261007T120000Z"]


def test_a_proxy_of_the_environment_is_not_used(
    backend: Backend, monkeypatch: pytest.MonkeyPatch
) -> None:
    """The backend is on the controller's host, which no proxy reaches."""
    for name in ("no_proxy", "NO_PROXY", "no_grpc_proxy"):
        monkeypatch.delenv(name, raising=False)
    monkeypatch.setenv("http_proxy", "http://127.0.0.1:9")
    with heracles.connect(backend.target, call_timeout=5.0) as h:
        assert h.scenarios() == ["demo"]


def test_delete_runs_older_than_names_the_old_ones(backend: Backend) -> None:
    """The runs of every scenario started before the time go, but those in progress.

    One whose start is not known stays.
    """
    live = pb.ObservedRun(scenario_id="other", run_id="live", in_progress=True)
    live.started.FromSeconds(1_000_000_000)
    crashed = pb.ObservedRun(scenario_id="other", run_id="crashed")
    crashed.started.FromSeconds(1_000_000_000)
    unknown = pb.ObservedRun(scenario_id="other", run_id="unknown", load_error="not JSON")
    recent = pb.ObservedRun(scenario_id="other", run_id="recent")
    recent.started.FromDatetime(datetime(2026, 10, 9, tzinfo=UTC))
    backend.control.other_runs = [live, crashed, unknown, recent]
    with heracles.connect(backend.target) as h:
        pruned = h.delete_runs_older_than(datetime(2026, 10, 8, tzinfo=UTC))
    assert pruned.deleted == (("demo", "20261007T120000Z"), ("other", "crashed"))
    assert [(r.scenario_id, r.run_id) for r in backend.control.deletes[0].runs] == list(
        pruned.deleted
    )


@pytest.mark.parametrize(("hour", "deleted"), [(6, 0), (8, 1)])
def test_delete_runs_older_than_a_time_without_a_zone_is_local(
    backend: Backend, monkeypatch: pytest.MonkeyPatch, hour: int, deleted: int
) -> None:
    """A cutoff without a time zone is the user's local time, as in the standard library.

    The run started at 12:00 UTC, 7:00 there.
    """
    monkeypatch.setenv("TZ", "UTC+5")
    time.tzset()
    try:
        with heracles.connect(backend.target) as h:
            pruned = h.delete_runs_older_than(datetime(2026, 10, 7, hour))
    finally:
        monkeypatch.undo()
        time.tzset()
    assert len(pruned.deleted) == deleted


def test_status_tells_why_the_observer_paused(backend: Backend) -> None:
    """A scenario paused on a full disk says so, also when it is deployed on one."""
    backend.control.pause_reason = "the disk has 1.0 GiB free"
    scenario = heracles.Heracles(backend.target).scenario("demo")
    with pytest.raises(heracles.EpisodeFailedError, match=r"paused .*: the disk has"):
        scenario.episode().__enter__()
    backend.control.running = True
    assert scenario.status().pause_reason == "the disk has 1.0 GiB free"


def test_revision_and_unknown_scenario(backend: Backend) -> None:
    """A listed scenario has a revision; an unlisted one is ScenarioNotFoundError."""
    h = heracles.Heracles(backend.target)
    assert h.scenario("demo").revision() == "rev-7"
    with pytest.raises(ScenarioNotFoundError):
        h.scenario("missing").revision()


def test_status_is_one_of_the_phases(backend: Backend) -> None:
    """A scenario that is not deployed is stopped, with no run; an unknown one is an error."""
    h = heracles.Heracles(backend.target)
    assert h.scenario("demo").status() == heracles.Status(phase=heracles.Phase.STOPPED, run_id="")
    with pytest.raises(NotFoundError):
        h.scenario("missing").status()


def test_every_phase_of_the_backend_has_its_name() -> None:
    """The SDK's phases are the wire's, but for the one never sent."""
    wire = {name.removeprefix("PHASE_").lower() for name in pb.Phase.keys()}  # noqa: SIM118
    assert wire - {"unspecified"} == {str(phase) for phase in heracles.Phase}


def test_put_file_names_the_current_revision(backend: Backend) -> None:
    """A file goes to src/files/ at the scenario's revision; the new one comes back."""
    revision = (
        heracles.Heracles(backend.target)
        .scenario("demo")
        .put_file("files/attacker/policy.json", b"{}")
    )
    assert revision == "rev-8"
    write = backend.management.writes[0]
    assert (write.path, write.content, write.expected_revision) == (
        "files/attacker/policy.json",
        b"{}",
        "rev-7",
    )


def test_runs_and_delete_runs(backend: Backend) -> None:
    """A scenario lists its runs and deletes some by id."""
    scenario = heracles.Heracles(backend.target).scenario("demo")
    assert [r.run_id for r in scenario.runs()] == ["20261007T120000Z"]
    pruned = scenario.delete_runs(["a", "b"])
    assert pruned.deleted == (("demo", "a"), ("demo", "b"))


def test_check_returns_typed_problems(backend: Backend) -> None:
    """Each problem carries its rule, its target, the section to fix, remedy and severity."""
    problems = heracles.Heracles(backend.target).scenario("demo").check()
    assert problems == [
        heracles.Problem(
            code="secret_unset",
            target_kind="node",
            target_name="plc",
            target_field="env.TOKEN",
            section="secrets",
            message="plc has no value for env.TOKEN",
            remedy="Set the secret.",
            severity="error",
        ),
        heracles.Problem(
            code="empty",
            target_kind="",
            target_name="",
            target_field="",
            section="",
            message="no nodes",
            remedy="Add a node.",
            severity="warning",
        ),
    ]


def test_node_signals_are_typed(backend: Backend) -> None:
    """A node's declared signals come back with direction, address, type and source."""
    signals = heracles.Heracles(backend.target).scenario("demo").node_signals("plc")
    assert signals == [
        heracles.NodeSignal(
            name="level_in",
            direction="input",
            address="%ID0",
            type="REAL",
            source="files/plc/program.st",
        ),
        heracles.NodeSignal(
            name="valve", direction="", address="", type="", source="scenario.yaml"
        ),
    ]


def test_node_signals_of_an_unknown_node(backend: Backend) -> None:
    """A node the scenario does not declare is NotFoundError."""
    with pytest.raises(heracles.NotFoundError):
        heracles.Heracles(backend.target).scenario("demo").node_signals("ghost")


def test_node_signals_of_code_that_does_not_say(backend: Backend) -> None:
    """A node whose code does not say its signals is FailedPreconditionError with the reason."""
    with pytest.raises(heracles.FailedPreconditionError, match=r"files/ctl\.py does not exist"):
        heracles.Heracles(backend.target).scenario("demo").node_signals("ctl")


def test_unary_calls_carry_the_call_deadline(backend: Backend) -> None:
    """A unary call reaches the backend with the client's call timeout as its deadline."""
    heracles.Heracles(backend.target).scenarios()
    assert backend.control.deadlines["List"] == pytest.approx(heracles.CALL_TIMEOUT, abs=2)
    heracles.connect(backend.target, call_timeout=2.0).scenarios()
    assert backend.control.deadlines["List"] == pytest.approx(2.0, abs=1)


def test_no_call_deadline_waits_as_long_as_it_takes(backend: Backend) -> None:
    """call_timeout=None sends no deadline."""
    heracles.Heracles(backend.target, call_timeout=None).scenarios()
    assert backend.control.deadlines["List"] > 1e9


def test_a_call_past_its_deadline_is_deadline_exceeded(backend: Backend) -> None:
    """A backend slower than the call timeout fails the call with DeadlineExceededError."""
    backend.control.list_delay = 0.5
    with pytest.raises(heracles.DeadlineExceededError):
        heracles.connect(backend.target, call_timeout=0.1).scenarios()


def test_an_unreachable_backend_is_unavailable() -> None:
    """Nothing listening at the target is UnavailableError, the one a retry loop catches."""
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    with (
        pytest.raises(heracles.UnavailableError),
        heracles.connect(f"127.0.0.1:{port}", call_timeout=5.0) as h,
    ):
        h.scenarios()
