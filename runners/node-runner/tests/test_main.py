"""Tests for the runner entry point: argument, spec, and signal-driven exit."""

import json
import os
import signal
import threading
from collections.abc import Callable
from pathlib import Path

import pytest

from conftest import FakeFront
from runner.__main__ import main
from runner.gil import gil_enabled

#: A valid logging block, required by every well-shaped spec fixture below.
_LOGGING_JSON = {"level": "info", "format": "text", "io_snapshot_interval_ms": 1000}
#: A valid field-bus block, required by every well-shaped spec fixture below.
_BUS_JSON = {"exchange_timeout_ms": 5000}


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
                "runtime": "controller",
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
                "runtime": "controller",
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

    old_term = signal.getsignal(signal.SIGTERM)
    old_int = signal.getsignal(signal.SIGINT)
    timer = threading.Timer(0.2, lambda: os.kill(os.getpid(), signal.SIGTERM))
    timer.start()
    try:
        assert main([str(spec)]) == 0
    finally:
        timer.cancel()
        signal.signal(signal.SIGTERM, old_term)
        signal.signal(signal.SIGINT, old_int)
    line = f'msg="node running" node=plc runtime=controller gil_enabled={gil_enabled()}'
    assert line in capsys.readouterr().out


def test_load_error_for_a_non_utf8_spec(tmp_path: Path) -> None:
    """A spec that is not UTF-8 exits 1 rather than crashing."""
    bad = tmp_path / "spec.json"
    bad.write_bytes(b"\xff\xfe{}")
    assert main([str(bad)]) == 1


def test_assemble_error_for_a_failing_controller_script(tmp_path: Path) -> None:
    """A controller script whose top-level code raises exits 1 rather than crashing."""
    spec = tmp_path / "spec.json"
    spec.write_text(
        json.dumps(
            {
                "name": "plc",
                "runtime": "controller",
                "controller": {"script": "1 / 0", "step_ms": 10},
                "logging": _LOGGING_JSON,
                "bus": _BUS_JSON,
            }
        ),
        encoding="utf-8",
    )
    assert main([str(spec)]) == 1
