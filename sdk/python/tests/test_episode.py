"""Tests of Episode: one deploy, from the running phase to its teardown."""

from __future__ import annotations

import time
from datetime import UTC, datetime, timedelta

import grpc
import pytest

import heracles
from conftest import Backend
from heracles import EpisodeFailedError
from heracles.run import split_lines


def scenario(backend: Backend) -> heracles.Scenario:
    """Return the fake backend's one scenario."""
    return heracles.Heracles(backend.target).scenario("demo")


def test_episode_deploys_and_always_tears_down(backend: Backend) -> None:
    """Entering deploys at the current revision; leaving destroys, even on an error."""
    with pytest.raises(RuntimeError), scenario(backend).episode() as ep:
        assert backend.control.deployed[0].expected_revision == "rev-7"
        assert backend.control.deployed[0].record
        assert ep.run_id == "20261007T120000Z"
        assert ep.running()
        raise RuntimeError("the controller's own failure")
    assert backend.control.destroyed == 1
    assert not backend.control.running


def test_episode_reads_signals_live(backend: Backend) -> None:
    """A running episode reads one, several or all signals, each time in one request."""
    with scenario(backend).episode() as ep:
        level = ep.signal("level")
        assert (level.value, level.seq, level.time) == (1.5, 1, None)
        assert {i: s.seq for i, s in ep.signals(["level", "flow"]).items()} == {
            "level": 2,
            "flow": 2,
        }
        assert {i: s.seq for i, s in ep.signals().items()} == {"level": 3, "flow": 3, "valve": 3}
        with pytest.raises(heracles.NotFoundError):
            ep.signals(["level", "ghost"])


def test_episode_run_is_readable_after_teardown(backend: Backend) -> None:
    """The episode's run is named by its id and closed once the episode ends."""
    with scenario(backend).episode() as ep:
        assert ep.run.info.in_progress
    run = ep.run
    assert not run.info.in_progress
    assert run.info.close_reason == "destroy"


def test_stop_is_idempotent_and_tolerates_a_stopped_scenario(backend: Backend) -> None:
    """An early stop is not repeated on exit; a scenario already gone is not an error."""
    with scenario(backend).episode() as ep:
        ep.stop()
        ep.stop()
        assert not ep.running()
    assert backend.control.destroyed == 1

    with scenario(backend).episode() as ep:
        backend.control.running = False
    assert backend.control.destroyed == 1


def test_stopping_an_episode_never_entered_destroys_nothing(backend: Backend) -> None:
    """An episode that never deployed does not tear down a scenario someone else runs."""
    backend.control.running = True
    scenario(backend).episode().stop()
    assert backend.control.destroyed == 0
    assert backend.control.running


def test_a_startup_that_fails_says_why(backend: Backend) -> None:
    """A deploy the backend undid is EpisodeFailedError with its reason; nothing is left to stop."""
    backend.control.startup_error = "deploy node plc1: exit status 1"
    with (
        pytest.raises(EpisodeFailedError, match="failed: deploy node plc1: exit status 1") as err,
        scenario(backend).episode(),
    ):
        pass
    assert isinstance(err.value.__cause__, heracles.HeraclesError)
    assert backend.control.destroyed == 0
    assert scenario(backend).status() == heracles.Status(phase=heracles.Phase.FAILED, run_id="")


def test_a_deploy_someone_else_stops_fails(backend: Backend) -> None:
    """A startup another client stopped ends its stream cleanly, yet the episode has nothing."""
    backend.control.stopped_while_starting = True
    with pytest.raises(EpisodeFailedError, match="'demo' is stopped"), scenario(backend).episode():
        pass


def test_a_teardown_that_leaves_something_is_an_error(backend: Backend) -> None:
    """Leaving the block says what stayed on the host, once."""
    backend.control.left_behind = "container plc1: removal in progress"
    ep = scenario(backend).episode()
    with pytest.raises(heracles.HeraclesError, match="container plc1"), ep:
        pass
    ep.stop()
    assert backend.control.destroyed == 1


def test_a_failed_teardown_does_not_hide_the_controllers_error(backend: Backend) -> None:
    """An error inside the block stays the one raised, with the teardown's as a note."""
    backend.control.left_behind = "container plc1: removal in progress"
    with pytest.raises(RuntimeError, match="the controller") as err, scenario(backend).episode():
        raise RuntimeError("the controller's own failure")
    assert "container plc1" in err.value.__notes__[0]


def test_a_refused_deploy_fails(backend: Backend) -> None:
    """A deploy the backend refuses is EpisodeFailedError, carrying the refusal."""
    backend.control.deploy_error = grpc.StatusCode.ABORTED
    with (
        pytest.raises(EpisodeFailedError, match="deploy refused") as err,
        scenario(backend).episode(),
    ):
        pass
    assert isinstance(err.value.__cause__, heracles.SourceConflictError)


def test_a_deploy_refused_as_already_running_leaves_the_scenario_alone(backend: Backend) -> None:
    """A scenario another client is running is not torn down by a refused episode."""
    backend.control.running = True
    backend.control.deploy_error = grpc.StatusCode.ALREADY_EXISTS
    with (
        pytest.raises(EpisodeFailedError, match="deploy refused") as err,
        scenario(backend).episode(),
    ):
        pass
    assert isinstance(err.value.__cause__, heracles.AlreadyRunningError)
    assert backend.control.destroyed == 0
    assert backend.control.running


@pytest.mark.parametrize("code", ["ABORTED", "FAILED_PRECONDITION", "INTERNAL"])
def test_a_deploy_refused_before_it_begins_leaves_the_scenario_alone(
    backend: Backend, code: str
) -> None:
    """Sources that cannot be read refuse a deploy while another client runs the scenario."""
    backend.control.running = True
    backend.control.deploy_error = getattr(grpc.StatusCode, code)
    with pytest.raises(EpisodeFailedError, match="deploy refused"), scenario(backend).episode():
        pass
    assert backend.control.destroyed == 0
    assert backend.control.running


def test_a_deploy_whose_answer_is_lost_is_torn_down(backend: Backend) -> None:
    """The backend may have begun a deploy that the client only knows as unavailable."""
    backend.control.running = True
    backend.control.deploy_error = grpc.StatusCode.UNAVAILABLE
    with pytest.raises(EpisodeFailedError), scenario(backend).episode():
        pass
    assert backend.control.destroyed == 1


def test_an_interrupted_deploy_is_torn_down(
    backend: Backend, monkeypatch: pytest.MonkeyPatch
) -> None:
    """An exception other than an SDK error during the deploy still tears it down."""

    def interrupt(_scenario: heracles.Scenario) -> heracles.Status:
        """Fail like a Ctrl-C arriving while the deploy goes on."""
        raise KeyboardInterrupt

    monkeypatch.setattr("heracles.Scenario.status", interrupt)
    with pytest.raises(KeyboardInterrupt), scenario(backend).episode():
        pass
    assert backend.control.destroyed == 1
    assert not backend.control.running


def test_a_reused_episode_tears_down_every_deploy(backend: Backend) -> None:
    """Entering the same episode again deploys again, and leaving tears it down again."""
    ep = scenario(backend).episode()
    with ep:
        pass
    with ep:
        assert ep.running()
    assert len(backend.control.deployed) == 2
    assert backend.control.destroyed == 2
    assert not backend.control.running


def test_episode_conditions_a_link(backend: Backend) -> None:
    """A change reaches the backend seen from the endpoint, a clean direction unset."""
    uplink = heracles.Conditioning(delay=timedelta(milliseconds=300), rate_bits_per_sec=256_000)
    with scenario(backend).episode() as ep:
        ep.condition_link("rtu", "eth1", outbound=uplink)
    sent = backend.control.conditioned[0]
    assert (sent.scenario_id, sent.node, sent.iface) == ("demo", "rtu", "eth1")
    assert heracles.Conditioning.from_proto(sent.outbound) == uplink
    assert sent.HasField("inbound")
    assert heracles.Conditioning.from_proto(sent.inbound).is_clean()


def test_a_direction_given_as_none_is_left_alone(backend: Backend) -> None:
    """None leaves a direction out of the request, which the backend then does not touch."""
    with scenario(backend).episode() as ep:
        ep.condition_link("rtu", "eth1", outbound=None)
    sent = backend.control.conditioned[0]
    assert not sent.HasField("outbound")
    assert sent.HasField("inbound")


def test_conditioning_an_unknown_link_fails(backend: Backend) -> None:
    """An endpoint with no wired link is NotFoundError."""
    with scenario(backend).episode() as ep, pytest.raises(heracles.NotFoundError):
        ep.condition_link("rtu", "eth9", inbound=heracles.Conditioning(loss_percent=50))


def test_an_episode_may_deploy_without_recording(backend: Backend) -> None:
    """record=False asks the backend for a deploy that opens no observer run."""
    with scenario(backend).episode(record=False):
        assert not backend.control.deployed[0].record


def test_deploy_and_destroy_carry_the_lifecycle_deadline(backend: Backend) -> None:
    """Deploy and Destroy reach the backend with the client's lifecycle timeout."""
    with heracles.connect(backend.target, lifecycle_timeout=120.0).scenario("demo").episode():
        pass
    for rpc in ("Deploy", "Destroy"):
        assert backend.control.deadlines[rpc] == pytest.approx(120.0, abs=2)
    with scenario(backend).episode():
        pass
    assert backend.control.deadlines["Deploy"] == pytest.approx(heracles.LIFECYCLE_TIMEOUT, abs=2)


def test_a_deploy_past_its_deadline_fails_and_is_torn_down(backend: Backend) -> None:
    """A deploy that runs out of time is EpisodeFailedError, caused by DeadlineExceededError."""
    backend.control.deploy_delay = 0.5
    episode = heracles.connect(backend.target, lifecycle_timeout=0.2).scenario("demo").episode()
    with pytest.raises(EpisodeFailedError) as err, episode:
        pass
    assert isinstance(err.value.__cause__, heracles.DeadlineExceededError)


def test_pause_and_resume(backend: Backend) -> None:
    """A running episode pauses and resumes; resuming what is not paused is refused."""
    with scenario(backend).episode() as ep:
        ep.pause()
        assert backend.control.paused
        ep.resume()
        assert not backend.control.paused
        with pytest.raises(heracles.FailedPreconditionError):
            ep.resume()


def test_reset_node(backend: Backend) -> None:
    """A node of a running episode is reset by name; an unknown one is refused."""
    with scenario(backend).episode() as ep:
        ep.reset_node("plc1")
        assert backend.control.reset == ["plc1"]
        assert backend.control.deadlines["ResetNode"] > heracles.CALL_TIMEOUT
        with pytest.raises(heracles.NotFoundError):
            ep.reset_node("ghost")


def test_pause_after_stop_is_not_found(backend: Backend) -> None:
    """A scenario that no longer runs cannot be paused."""
    with scenario(backend).episode() as ep:
        ep.stop()
        with pytest.raises(heracles.NotFoundError):
            ep.pause()


def test_snapshot_restore_and_list(backend: Backend) -> None:
    """A vm node's state is saved, listed with its time and size, and restored by name."""
    with scenario(backend).episode() as ep:
        ep.snapshot("vm1", "clean")
        ep.restore("vm1", "clean")
        assert ep.snapshots("vm1") == [
            heracles.Snapshot(
                name="clean", taken=datetime(2026, 10, 7, 12, 0, tzinfo=UTC), size_bytes=4096
            )
        ]
    assert backend.control.restored == {"vm1": "clean"}
    for rpc in ("Snapshot", "RestoreSnapshot", "ListSnapshots"):
        assert backend.control.deadlines[rpc] == pytest.approx(heracles.LIFECYCLE_TIMEOUT, abs=2)


@pytest.mark.parametrize(
    ("node", "name", "error"),
    [
        ("vm1", "42", heracles.InvalidArgumentError),
        ("plc", "clean", heracles.FailedPreconditionError),
    ],
    ids=["all_digit_name", "not_a_vm_node"],
)
def test_snapshot_refusals(
    backend: Backend, node: str, name: str, error: type[heracles.HeraclesError]
) -> None:
    """An all-digit name and a node that is not a vm are refused with their own errors."""
    with scenario(backend).episode() as ep, pytest.raises(error):
        ep.snapshot(node, name)


def test_restore_of_an_unknown_snapshot_is_not_found(backend: Backend) -> None:
    """Restoring a name the guest does not hold says so."""
    with scenario(backend).episode() as ep, pytest.raises(heracles.NotFoundError):
        ep.restore("vm1", "typo")


def test_log_yields_lines(backend: Backend) -> None:
    """Lines and characters cut between two chunks arrive whole, and so does an open last line."""
    text = "one\n\ncitt\u00e0 two\nlast"
    data = text.encode()
    backend.control.log = [data[i : i + 1] for i in range(len(data))]
    with scenario(backend).episode() as ep:
        assert list(ep.log("plc", tail=5)) == ["one", "", "citt\u00e0 two", "last"]
    request = backend.control.log_requests[0]
    assert (request.scenario_id, request.node, request.follow, request.tail) == (
        "demo",
        "plc",
        False,
        5,
    )


def test_log_drops_the_carriage_return_of_a_serial_console(backend: Backend) -> None:
    """One carriage return before a line end goes, wherever the log is cut; any other stays."""
    backend.control.log = [b"boot\r", b"\n50%\r60%\r\n", b"two\r\r\nlogin:\r"]
    with scenario(backend).episode() as ep:
        assert list(ep.log("vm1")) == ["boot", "50%\r60%", "two\r", "login:"]


def test_log_refuses_a_line_past_the_limit(
    backend: Backend, monkeypatch: pytest.MonkeyPatch
) -> None:
    """A line that never ends is an error once it is past the limit, after the lines before it."""
    monkeypatch.setattr("heracles.run.MAX_READ_BYTES", 8)
    backend.control.log = [b"one\n1234", b"5678", b"9"]
    with scenario(backend).episode() as ep:
        lines = ep.log("plc")
        assert next(lines) == "one"
        with pytest.raises(heracles.HeraclesError, match="a line exceeds 8 bytes"):
            next(lines)


def test_log_joins_a_long_line_in_linear_time() -> None:
    """A long line in many chunks is not copied and searched again at each of them."""
    start = time.monotonic()
    assert [len(line) for line in split_lines([b"x" * 1024] * 40_000)] == [40_000 * 1024]
    assert time.monotonic() - start < 5


def test_log_replaces_what_is_not_utf8(backend: Backend) -> None:
    """A byte that is no character is shown as one, not an error."""
    backend.control.log = [b"citt\xe0 ok\nnext\n"]
    with scenario(backend).episode() as ep:
        assert list(ep.log("plc")) == ["citt\ufffd ok", "next"]


def test_followed_log_is_live_and_ends_with_its_iterator(backend: Backend) -> None:
    """A followed log yields each line as it comes; closing the iterator ends the call."""
    backend.control.log = [b"one\n", b"two\n"]
    with scenario(backend).episode() as ep:
        lines = ep.log("plc", follow=True)
        assert [next(lines), next(lines)] == ["one", "two"]
        lines.close()
        assert backend.control.log_released.wait(10)
