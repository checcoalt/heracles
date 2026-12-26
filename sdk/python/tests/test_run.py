"""Tests of Run against a fake backend serving the observer's fixture run."""

from __future__ import annotations

import threading
from collections.abc import Generator
from datetime import UTC, datetime, timedelta
from pathlib import Path

import pytest

import heracles
from conftest import FIXTURE_RUN, Backend
from heracles import HeraclesError, InvalidArgumentError, NotFoundError, UnsupportedFormatError
from heracles.run import _local_path
from heracles.v1 import control_pb2 as pb


def fixture_run(backend: Backend) -> heracles.Run:
    """Name the fixture run without reading anything."""
    return heracles.Heracles(backend.target).scenario("demo").run(backend.control.run_id)


def test_info_is_read_on_first_use(backend: Backend) -> None:
    """A named run fetches its metadata when first asked."""
    info = fixture_run(backend).info
    assert info.run_id == "20261007T120000Z"
    assert info.scenario_id == "demo"
    assert info.started == datetime(2026, 10, 7, 12, 0, 0, tzinfo=UTC)
    assert info.closed == datetime(2026, 10, 7, 12, 0, 3, tzinfo=UTC)
    assert info.close_reason == "destroy"
    assert info.notes == ("defender:/home/agent/workspace not copied: no such path",)
    assert info.format_version == 2
    assert info.source == heracles.Source(
        tree="8f9d2e1c0b7a6f5e4d3c2b1a0f9e8d7c6b5a4f3e",
        commit="1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d",
        clean=True,
    )
    assert info.start == heracles.Start(
        monotonic_ns=4761299449337,
        at=datetime(2026, 10, 7, 12, 0, 0, 500000, tzinfo=UTC),
    )
    assert info.node_exits == (
        heracles.NodeExit(
            node="attacker", exit_code=1, at=datetime(2026, 10, 7, 12, 0, 2, tzinfo=UTC)
        ),
    )
    at = datetime(2026, 10, 7, 12, 0, 0, tzinfo=UTC)
    assert info.node_actions == (
        heracles.NodeAction(
            node="attacker",
            action="reset",
            start=at + timedelta(milliseconds=1200),
            end=at + timedelta(milliseconds=1500),
            error="",
        ),
        heracles.NodeAction(
            node="rtu",
            action="stop",
            start=at + timedelta(milliseconds=1600),
            end=at + timedelta(milliseconds=1700),
            error="stop container: timeout",
        ),
    )
    assert info.pauses == (
        heracles.Pause(
            start=at + timedelta(milliseconds=1750),
            end=at + timedelta(milliseconds=1800),
            error="",
            reason="",
        ),
        heracles.Pause(
            start=at + timedelta(milliseconds=1900),
            end=at + timedelta(milliseconds=1950),
            error='node "rtu": freezer busy',
            reason="",
        ),
        heracles.Pause(
            start=at + timedelta(milliseconds=2500),
            end=None,
            error="",
            reason="the disk of the observer runs has less than 64.0 MiB free",
        ),
    )
    assert info.conditioning_changes == (
        heracles.ConditioningChange(
            node="rtu",
            iface="eth1",
            outbound=heracles.Conditioning(
                delay=timedelta(milliseconds=300),
                jitter=timedelta(milliseconds=20),
                rate_bits_per_sec=256000,
            ),
            inbound=heracles.Conditioning(loss_percent=1.5, corrupt_percent=0.1),
            at=datetime(2026, 10, 7, 12, 0, 1, tzinfo=UTC),
        ),
    )
    assert not info.in_progress


@pytest.mark.parametrize("field", ["start", "source"])
def test_info_without_an_optional_record_reports_none(backend: Backend, field: str) -> None:
    """A run listed without its start instant or its source identity reports None for it."""
    setattr(backend.control, field, None)
    assert getattr(fixture_run(backend).info, field) is None


def test_an_unreadable_run_says_why(backend: Backend) -> None:
    """A run whose record cannot be read is listed with the reason, and no invented start."""
    backend.control.other_runs = [
        pb.ObservedRun(scenario_id="demo", run_id="by hand", load_error="run.json: not JSON")
    ]
    info = heracles.Heracles(backend.target).runs()[1].info
    assert info.load_error == "run.json: not JSON"
    assert info.started is None


def test_an_action_going_on_has_no_end(backend: Backend) -> None:
    """An operation still under way, or cut by a crash, has no end."""
    backend.control.node_actions = [
        {"node": "plc", "action": "start", "start": "2026-10-07T12:00:01Z"}
    ]
    (action,) = fixture_run(backend).info.node_actions
    assert action.end is None


def test_refresh_of_an_unknown_run(backend: Backend) -> None:
    """A run the backend does not have is NotFoundError."""
    with pytest.raises(NotFoundError):
        _ = heracles.Heracles(backend.target).scenario("demo").run("nope").info


def test_files_read_and_stream(backend: Backend) -> None:
    """Files list with a prefix filter; a file reads whole or in chunks."""
    run = fixture_run(backend)
    assert [f.path for f in run.files("seeds/")] == ["seeds/attacker/home/agent/policy.json"]
    assert "run.json" in [f.path for f in run.files()]
    policy = (FIXTURE_RUN / "seeds/attacker/home/agent/policy.json").read_bytes()
    assert run.read("seeds/attacker/home/agent/policy.json") == policy
    assert len(list(run.stream("run.json"))) == 2


def test_read_refuses_a_file_over_the_limit(
    backend: Backend, monkeypatch: pytest.MonkeyPatch
) -> None:
    """A file larger than MAX_READ_BYTES is refused whole, and still streams in chunks."""
    monkeypatch.setattr("heracles.run.MAX_READ_BYTES", 8)
    run = fixture_run(backend)
    with pytest.raises(HeraclesError, match="stream or download"):
        run.read("run.json")
    assert b"".join(run.stream("run.json")) == (FIXTURE_RUN / "run.json").read_bytes()


def test_abandoning_a_stream_cancels_it(backend: Backend) -> None:
    """Closing a file's stream before its end cancels the download on the backend."""
    backend.control.hold_download = threading.Event()
    chunks = fixture_run(backend).stream("run.json")
    next(chunks)
    chunks.close()
    assert backend.control.download_ended.wait(timeout=5)
    assert not backend.control.download_completed
    backend.control.hold_download.set()


def test_download_keeps_the_layout(backend: Backend, tmp_path: Path) -> None:
    """Every file under the prefix lands under dest/run_id/ at its own path."""
    root = fixture_run(backend).download(tmp_path, prefix="files/")
    assert root == tmp_path / "20261007T120000Z"
    trajectory = root / "files/attacker/home/agent/workspace/trajectory.json"
    assert (
        trajectory.read_bytes()
        == (FIXTURE_RUN / "files/attacker/home/agent/workspace/trajectory.json").read_bytes()
    )
    assert not (root / "run.json").exists()


@pytest.mark.parametrize("bad", ["../escape", "/etc/passwd", "a/../../b", "files/x/NUL"])
def test_download_refuses_escaping_paths(backend: Backend, tmp_path: Path, bad: str) -> None:
    """A listed path that would leave the run's directory, or name a device, is refused."""
    backend.control.extra_files = {bad: b"x"}
    with pytest.raises(InvalidArgumentError):
        fixture_run(backend).download(tmp_path)


@pytest.mark.parametrize(
    "bad",
    [
        "",
        "/etc/passwd",
        "../escape",
        "a/../../b",
        "C:/Windows/x",
        "C:x",
        "files/a:stream",
        "a\\..\\..\\b",
        "\\\\server\\share\\x",
        "files/node/NUL",
        "files/node/con.txt",
        "files/node/COM1 .log",
        "files/node/lpt9",
    ],
)
def test_local_path_refuses_what_would_leave_root_on_any_os(tmp_path: Path, bad: str) -> None:
    """Absolute paths, parent parts, drives, backslashes and device names are refused."""
    with pytest.raises(InvalidArgumentError):
        _local_path(tmp_path, bad)


@pytest.mark.parametrize("good", ["run.json", "files/node/console.txt", "files/nul2", "a/.b"])
def test_local_path_keeps_ordinary_names(tmp_path: Path, good: str) -> None:
    """Names that only resemble a device or a parent stay under root."""
    assert _local_path(tmp_path, good) == tmp_path.joinpath(*good.split("/"))


def test_downloads_carry_no_deadline(backend: Backend) -> None:
    """A file stream has no deadline, however short the client's call timeout."""
    client = heracles.connect(backend.target, call_timeout=1.0)
    client.scenario("demo").run(backend.control.run_id).read("run.json")
    assert backend.control.deadlines["DownloadObservedFile"] > 1e9


def test_signals_parse_the_recorded_stream(backend: Backend) -> None:
    """The run's signals stream parses into a series, which leaves out its two 50 ms pauses."""
    series = fixture_run(backend).signals()
    assert series.ids() == ["flow", "level"]
    assert series.time_out_of_bounds("level", 0.0, 0.6) == pytest.approx(0.9)


def test_signals_know_a_pause_made_while_they_are_read(
    backend: Backend, monkeypatch: pytest.MonkeyPatch
) -> None:
    """The pauses are read once the samples are, so one that ended meanwhile has its end."""
    pauses, backend.control.pauses = backend.control.pauses, []
    run = fixture_run(backend)
    assert run.info.pauses == ()

    def stream(path: str) -> Generator[bytes, None, None]:
        """Stream the samples while the scenario is paused and resumed."""
        yield from heracles.Run.stream(run, path)
        backend.control.pauses = pauses

    monkeypatch.setattr(run, "stream", stream)
    assert run.signals().time_out_of_bounds("level", 0.0, 0.6) == pytest.approx(0.9)


def test_signals_leave_out_a_line_in_progress(backend: Backend) -> None:
    """A trailing line without its newline is still being written: it is skipped."""
    values = '{"level": {"value": 9, "seq": 4}}'
    tick = '{"time": "2026-10-07T12:00:03Z", "monotonic_ns": 1, "values": ' + values + "}\n"
    backend.control.extra_files = {"signals-000002.jsonl": (tick + '{"time": "2026-10').encode()}
    level = fixture_run(backend).signals().samples("level")
    assert [s.value for s in level] == [0.5, 0.75, 0.25, 9]


def test_signals_refuse_a_line_over_the_limit(
    backend: Backend, monkeypatch: pytest.MonkeyPatch
) -> None:
    """A signals line that never ends within MAX_READ_BYTES is refused, not buffered on."""
    monkeypatch.setattr("heracles.run.MAX_READ_BYTES", 16)
    backend.control.extra_files = {"signals-000002.jsonl": b"x" * 64}
    with pytest.raises(HeraclesError, match="line exceeds 16 bytes"):
        fixture_run(backend).signals()


def test_seeds_map_nodes_to_container_paths(backend: Backend) -> None:
    """Each copied file is keyed by node, then by its path inside the container."""
    assert fixture_run(backend).seeds() == {
        "attacker": {"/home/agent/policy.json": b'{"strategy": 1}'}
    }


def test_specs_map_names_to_compiled_files(backend: Backend) -> None:
    """Each compiled file is keyed by its name in the deploy's spec directory."""
    assert fixture_run(backend).specs() == {"plc.json": b'{"name": "plc"}'}


@pytest.mark.parametrize("reader", ["signals", "seeds", "specs"])
def test_typed_readers_refuse_an_unknown_format(backend: Backend, reader: str) -> None:
    """A run in a layout this SDK does not read is refused, not misread."""
    backend.control.format_version = 1
    with pytest.raises(UnsupportedFormatError, match="layout version 1"):
        getattr(fixture_run(backend), reader)()


def test_delete_names_the_run(backend: Backend) -> None:
    """Deleting a run sends its reference and reports what was freed."""
    pruned = fixture_run(backend).delete()
    assert pruned.deleted == (("demo", "20261007T120000Z"),)
    assert pruned.bytes_freed == 10
