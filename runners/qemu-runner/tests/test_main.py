"""Tests for the launcher's entry point: arguments, spec loading, boot failures and its log."""

from __future__ import annotations

import json
import subprocess
import sys
from collections.abc import Callable
from pathlib import Path

import pytest

from conftest import vm_json
from qemu_runner import launch
from qemu_runner.__main__ import main
from qemu_runner.spec import VMSpec


@pytest.fixture
def spec_path(tmp_path: Path) -> str:
    """Write a valid spec and return its path."""
    path = tmp_path / "spec.json"
    path.write_text(json.dumps(vm_json()), encoding="utf-8")
    return str(path)


@pytest.mark.parametrize("argv", [[], ["a", "b"]], ids=["no argument", "two arguments"])
def test_wrong_arguments_exit_two(argv: list[str], capsys: pytest.CaptureFixture[str]) -> None:
    """Anything but one spec path is a usage error: exit 2 and an ERROR line with the usage."""
    assert main(argv) == 2
    assert 'usage="python -m qemu_runner <spec>"' in capsys.readouterr().err


@pytest.mark.parametrize(
    "content", [None, b"{not json", b"\xff\xfe"], ids=["missing", "not JSON", "not UTF-8"]
)
def test_unloadable_spec_exits_one(
    tmp_path: Path, capsys: pytest.CaptureFixture[str], content: bytes | None
) -> None:
    """A spec that cannot be loaded exits 1 with a single ERROR line, not a traceback."""
    path = tmp_path / "spec.json"
    if content is not None:
        path.write_bytes(content)
    assert main([str(path)]) == 1
    lines = capsys.readouterr().err.splitlines()
    assert len(lines) == 1
    assert ' ERROR [qemu-runner] "cannot load spec" path=' in lines[0]


def test_valid_spec_boots_and_exits_with_the_launcher(
    monkeypatch: pytest.MonkeyPatch, spec_path: str, capsys: pytest.CaptureFixture[str]
) -> None:
    """A valid spec is logged and handed to launch.run, whose SystemExit ends the process."""
    booted: list[str] = []

    def run(vm: VMSpec) -> None:
        booted.append(vm.name)
        raise SystemExit(0)

    monkeypatch.setattr(launch, "run", run)
    with pytest.raises(SystemExit) as raised:
        main([spec_path])
    assert raised.value.code == 0
    assert booted == ["box"]
    assert (
        ' INFO  [qemu-runner] "booting vm" vm=box boot=disk arch=x86_64 accel=kvm gil_enabled='
        in capsys.readouterr().err
    )


@pytest.mark.parametrize(
    ("probe", "want"),
    [(None, "True"), (lambda: True, "True"), (lambda: False, "False")],
    ids=["no-probe", "gil", "free-threaded"],
)
def test_boot_line_reports_the_gil(
    monkeypatch: pytest.MonkeyPatch,
    spec_path: str,
    capsys: pytest.CaptureFixture[str],
    probe: Callable[[], bool] | None,
    want: str,
) -> None:
    """The boot line says whether the interpreter runs with the GIL; without the probe it does."""
    if probe is None:
        monkeypatch.delattr(sys, "_is_gil_enabled", raising=False)
    else:
        monkeypatch.setattr(sys, "_is_gil_enabled", probe, raising=False)

    def run(_vm: VMSpec) -> None:
        raise SystemExit(0)

    monkeypatch.setattr(launch, "run", run)
    with pytest.raises(SystemExit):
        main([spec_path])
    want_line = f'"booting vm" vm=box boot=disk arch=x86_64 accel=kvm gil_enabled={want}\n'
    assert want_line in capsys.readouterr().err


@pytest.mark.parametrize(
    "error",
    [
        subprocess.CalledProcessError(1, ["ip"]),
        RuntimeError("qemu did not announce a console pty in time"),
        OSError("no console"),
    ],
    ids=["setup command", "launcher", "console"],
)
def test_boot_failure_exits_one(
    monkeypatch: pytest.MonkeyPatch,
    spec_path: str,
    capsys: pytest.CaptureFixture[str],
    error: Exception,
) -> None:
    """A guest that cannot start exits 1 with an ERROR line carrying the cause."""

    def fail(vm: VMSpec) -> None:
        raise error

    monkeypatch.setattr(launch, "run", fail)
    assert main([spec_path]) == 1
    assert ' ERROR [qemu-runner] "cannot start vm" vm=box error=' in capsys.readouterr().err
