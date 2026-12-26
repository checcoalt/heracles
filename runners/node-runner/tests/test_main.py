"""Tests for the runner entry point: argument, spec, and signal-driven exit."""

import json
import os
import signal
import subprocess
import sys
import threading
import time
from collections.abc import Callable, Iterator
from pathlib import Path

import pytest

from conftest import FakeFront
from runner import node
from runner.__main__ import gil_enabled, main
from runner.protocols.base import ProtocolStack

#: A valid logging block, required by every well-shaped spec fixture below.
_LOGGING_JSON = {"level": "info", "format": "text", "io_snapshot_interval_ms": 1000}
#: A valid field-bus block, required by every well-shaped spec fixture below.
_BUS_JSON = {"exchange_timeout_ms": 5000}


@pytest.fixture(autouse=True)
def _restore_stop_signals() -> Iterator[None]:
    """Give the test process back the stop signals `main` takes over."""
    handlers = {signum: signal.getsignal(signum) for signum in (signal.SIGTERM, signal.SIGINT)}
    yield
    for signum, handler in handlers.items():
        signal.signal(signum, handler)


def test_usage_error_without_one_argument() -> None:
    """No path, or more than one, is a usage error (exit 2)."""
    assert main([]) == 2
    assert main(["a", "b"]) == 2


def test_load_error_for_missing_or_bad_spec(tmp_path: Path) -> None:
    """A missing file or a malformed spec exits 1."""
    assert main([str(tmp_path / "absent.json")]) == 1
    bad = tmp_path / "bad.json"
    bad.write_text("{not json", encoding="utf-8")
    assert main([str(bad)]) == 1


def test_assemble_error_for_unsupported_protocol(tmp_path: Path) -> None:
    """A well-shaped spec the runner cannot assemble exits 1."""
    spec = tmp_path / "spec.json"
    spec.write_text(
        json.dumps(
            {
                "name": "plc",
                "controller": {
                    "script": "INPUTS = ()\nOUTPUTS = ()\ndef scan(io, dt):\n    pass\n",
                    "step_ms": 10,
                },
                "protocols": [
                    {
                        "protocol": "profinet",
                        "role": "server",
                        "config": {"host": "127.0.0.1", "port": "44818"},
                        "signals": {},
                    }
                ],
                "logging": _LOGGING_JSON,
                "bus": _BUS_JSON,
            }
        ),
        encoding="utf-8",
    )
    assert main([str(spec)]) == 1


@pytest.mark.parametrize("hold", [False, True])
def test_runs_until_sigterm(
    tmp_path: Path,
    fake_front: Callable[..., FakeFront],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
    runner_log: Callable[[str, str], None],
    hold: bool,
) -> None:
    """A valid node logs that it runs, with the GIL state, and exits 0 on SIGTERM.

    It does so running or still waiting for its start instant.
    """
    monkeypatch.setattr("runner.node._BUS_SOCKET", str(tmp_path / "bus.sock"))
    fake_front(hold=hold)
    spec = tmp_path / "spec.json"
    spec.write_text(
        json.dumps(
            {
                "name": "plc",
                "controller": {
                    "script": "INPUTS = ()\nOUTPUTS = ()\ndef scan(io, dt):\n    pass\n",
                    "step_ms": 10,
                },
                "logging": _LOGGING_JSON,
                "bus": _BUS_JSON,
            }
        ),
        encoding="utf-8",
    )

    timer = threading.Timer(0.2, lambda: os.kill(os.getpid(), signal.SIGTERM))
    timer.start()
    try:
        assert main([str(spec)]) == 0
    finally:
        timer.cancel()
    line = f'msg="node running" node=plc runtime=controller gil_enabled={gil_enabled()}'
    assert line in capsys.readouterr().out


def test_load_error_for_a_non_utf8_spec(tmp_path: Path) -> None:
    """A spec that is not UTF-8 exits 1 rather than crashing."""
    bad = tmp_path / "spec.json"
    bad.write_bytes(b"\xff\xfe{}")
    assert main([str(bad)]) == 1


def _controller_spec(tmp_path: Path, script: str, **extra: object) -> str:
    """Write the spec of a controller running script and return its path."""
    spec = tmp_path / "spec.json"
    controller = {"script": script, "step_ms": 10}
    spec.write_text(
        json.dumps(
            {
                "name": "plc",
                "controller": controller,
                "logging": _LOGGING_JSON,
                "bus": _BUS_JSON,
                **extra,
            }
        ),
        encoding="utf-8",
    )
    return str(spec)


@pytest.mark.parametrize(
    ("script", "cause"),
    [
        ("1 / 0", "at line 1: ZeroDivisionError"),
        ("import sys\nsys.exit(0)\n", "at line 2: SystemExit(0)"),
        ("def scan(io, dt):\n    1 / 0\n", "at line 2: ZeroDivisionError"),
        ("def scan(io, dt):\n    raise SystemExit\n", "at line 2: SystemExit()"),
    ],
    ids=["load-raises", "load-exits", "scan-raises", "scan-exits"],
)
def test_a_script_that_ends_the_node_is_a_failure(
    tmp_path: Path,
    fake_front: Callable[..., FakeFront],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
    runner_log: Callable[[str, str], None],
    script: str,
    cause: str,
) -> None:
    """A script that raises or exits, at load or mid-run, exits 1 with one line naming its line."""
    monkeypatch.setattr("runner.node._BUS_SOCKET", str(tmp_path / "bus.sock"))
    fake_front()
    assert main([_controller_spec(tmp_path, script)]) == 1
    out = capsys.readouterr().out
    last = out.splitlines()[-1]
    assert out.count("level=ERROR") == 1
    assert 'level=ERROR msg="node failed" node=plc error=' in last
    assert cause in last
    assert "trace=" not in last


@pytest.mark.parametrize("assembling", [True, False], ids=["assembling", "running"])
def test_an_unforeseen_error_is_one_line_with_its_trace(
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
    runner_log: Callable[[str, str], None],
    assembling: bool,
) -> None:
    """An error of a kind the runner does not expect still ends in one line, with its traceback."""

    class Broken(ProtocolStack):
        """A stack whose library raises a kind of error of its own."""

        def prepare(self) -> None:
            """Fail as a library with a bug does."""
            raise RecursionError("maximum depth")

        def start(self) -> None:
            """Never reached."""

        def stop(self) -> None:
            """Nothing to release."""

    def build(*_: object) -> ProtocolStack:
        """Fail at once, or return the stack that fails when prepared."""
        if assembling:
            raise RecursionError("maximum depth")
        return Broken()

    monkeypatch.setitem(node._STACK_BUILDERS, "modbus_tcp", build)
    path = _controller_spec(
        tmp_path,
        "def scan(io, dt):\n    pass\n",
        protocols=[{"protocol": "modbus_tcp", "role": "server"}],
    )
    assert main([path]) == 1
    captured = capsys.readouterr()
    last = captured.out.splitlines()[-1]
    assert captured.out.count("level=ERROR") == 1
    assert 'level=ERROR msg="node failed" node=plc error="RecursionError(' in last
    assert 'trace="Traceback' in last
    assert "in build" in last if assembling else "in prepare" in last
    assert captured.err == ""


@pytest.mark.parametrize("stop", [signal.SIGTERM, signal.SIGINT])
def test_a_stop_while_the_node_is_assembled_ends_it_at_once(
    tmp_path: Path, stop: signal.Signals
) -> None:
    """A stop that lands while a slow script loads exits 0 at once, with no failure logged."""
    loading = tmp_path / "loading"
    script = f"import pathlib, time\npathlib.Path({str(loading)!r}).touch()\ntime.sleep(30)\n"
    with subprocess.Popen(
        [sys.executable, "-m", "runner", _controller_spec(tmp_path, script)],
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
    ) as process:
        try:
            deadline = time.monotonic() + 20
            while not loading.exists() and time.monotonic() < deadline:
                time.sleep(0.01)
            process.send_signal(stop)
            output, _ = process.communicate(timeout=5)
        finally:
            process.kill()
    assert (process.returncode, output) == (0, "")


def test_a_thread_left_behind_does_not_hold_the_process(tmp_path: Path) -> None:
    """The process ends with its node, though a library's thread is still waiting."""
    script = (
        "import threading, time\nthreading.Thread(target=time.sleep, args=(30,)).start()\n1 / 0\n"
    )
    done = subprocess.run(
        [sys.executable, "-m", "runner", _controller_spec(tmp_path, script)],
        capture_output=True,
        text=True,
        timeout=10,
        check=False,
    )
    assert done.returncode == 1
    assert 'msg="node failed"' in done.stdout
