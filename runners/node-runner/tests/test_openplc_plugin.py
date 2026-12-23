"""Tests for the OpenPLC runtime plugin's entry points (runners/openplc-runner/heracles_bridge.py).

The plugin imports the runtime's own ``shared`` package, which exists only in
the OpenPLC image, so a stub stands in for it here.
"""

import importlib.util
import json
import sys
import types
from collections.abc import Iterator
from pathlib import Path

import pytest

from runner.node import NodeError

_PLUGIN = Path(__file__).resolve().parents[2] / "openplc-runner" / "heracles_bridge.py"

#: A valid logging block, required by every well-shaped spec fixture below.
_LOGGING_JSON = {"level": "info", "format": "text", "io_snapshot_interval_ms": 1000}
#: A valid field-bus block, required by every well-shaped spec fixture below.
_BUS_JSON = {"exchange_timeout_ms": 5000}


class _Access:
    """A stand-in for the runtime's SafeBufferAccess."""

    def __init__(self, args: object) -> None:
        self.is_valid = args == "valid"
        self.error_msg = "" if self.is_valid else "bad pointers"


@pytest.fixture
def plugin(monkeypatch: pytest.MonkeyPatch) -> Iterator[types.ModuleType]:
    """Load the plugin against a stub ``shared`` package."""
    shared = types.ModuleType("shared")
    shared.SafeBufferAccess = _Access  # type: ignore[attr-defined]
    shared.safe_extract_runtime_args_from_capsule = lambda capsule: (  # type: ignore[attr-defined]
        (capsule, "") if capsule is not None else (None, "no capsule")
    )
    monkeypatch.setitem(sys.modules, "shared", shared)
    spec = importlib.util.spec_from_file_location("heracles_bridge", _PLUGIN)
    assert spec is not None and spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    # The native library exists only in the image
    module.NativeImageReader = lambda: None  # type: ignore[attr-defined]
    yield module
    module.cleanup()


def _write_spec(tmp_path: Path, runtime: str = "openplc") -> str:
    data: dict[str, object] = {
        "name": "plc",
        "runtime": runtime,
        "logging": _LOGGING_JSON,
        "bus": _BUS_JSON,
    }
    if runtime == "openplc":
        data["openplc"] = {"io": {"level": "%ID0"}, "step_ms": 100}
    else:
        data["controller"] = {"script": "def scan(io, dt):\n    pass\n", "step_ms": 10}
    path = tmp_path / "spec.json"
    path.write_text(json.dumps(data), encoding="utf-8")
    return str(path)


def test_init_stays_idle_without_a_spec(
    plugin: types.ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """No mounted spec leaves the bridge idle, whatever the capsule, and the runtime running."""
    monkeypatch.setattr(plugin, "SPEC_PATH", str(tmp_path / "absent.json"))
    assert plugin.init(None) is True
    assert plugin.start_loop() == 0
    assert plugin.stop_loop() is True


def test_stop_loop_reports_a_clean_stop(
    plugin: types.ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """A running bridge stops and answers True, which the runtime reads as a clean stop."""
    monkeypatch.setattr(plugin, "SPEC_PATH", _write_spec(tmp_path))
    assert plugin.init("valid") is True
    stopped: list[bool] = []
    monkeypatch.setattr(plugin.Bridge, "stop", lambda self: stopped.append(True))
    assert plugin.stop_loop() is True
    assert stopped == [True]


@pytest.mark.parametrize("capsule", [None, "invalid"])
def test_init_fails_without_usable_buffers(
    plugin: types.ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsule: object
) -> None:
    """A capsule without runtime arguments or valid buffers fails init."""
    monkeypatch.setattr(plugin, "SPEC_PATH", _write_spec(tmp_path))
    assert plugin.init(capsule) is False


def test_init_fails_on_a_spec_that_is_not_an_openplc_nodes(
    plugin: types.ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """A spec the bridge cannot use is reported as a failed init, not raised into the runtime."""
    path = _write_spec(tmp_path, runtime="controller")
    monkeypatch.setattr(plugin, "SPEC_PATH", path)
    assert plugin.init("valid") is False


def test_start_loop_reports_a_failed_assembly(
    plugin: types.ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """An assembly failure at PLC start is a non-zero return, not an exception."""
    path = _write_spec(tmp_path)
    monkeypatch.setattr(plugin, "SPEC_PATH", path)
    assert plugin.init("valid") is True

    def refuse(self: object) -> None:
        raise NodeError("bad binding")

    monkeypatch.setattr(plugin.Bridge, "start", refuse)
    assert plugin.start_loop() == 1


def test_start_loop_starts_the_bridge_and_cleanup_drops_it(
    plugin: types.ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """A started bridge answers 0; cleanup stops it, and a later start finds nothing to run."""
    monkeypatch.setattr(plugin, "SPEC_PATH", _write_spec(tmp_path))
    assert plugin.init("valid") is True
    calls: list[str] = []
    monkeypatch.setattr(plugin.Bridge, "start", lambda self: calls.append("start"))
    monkeypatch.setattr(plugin.Bridge, "stop", lambda self: calls.append("stop"))
    assert plugin.start_loop() == 0
    plugin.cleanup()
    assert plugin.start_loop() == 0
    assert calls == ["start", "stop"]


def test_init_hands_the_bridge_the_health_path(
    plugin: types.ModuleType, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """The bridge records its health where the image's health check reads it."""
    monkeypatch.setattr(plugin, "SPEC_PATH", _write_spec(tmp_path))
    seen: list[str | None] = []
    original = plugin.Bridge.__init__

    def record(self: object, table: object, spec_path: str, *, health_path: str | None) -> None:
        seen.append(health_path)
        original(self, table, spec_path, health_path=health_path)

    monkeypatch.setattr(plugin.Bridge, "__init__", record)
    assert plugin.init("valid") is True
    assert seen == ["/run/heracles-bridge-health.json"]
