"""Tests for runners/openplc-runner/patch_runtime.py, loaded by path.

The fixture is a stand-in runtime tree holding each upstream text the script
edits exactly once, so every edit and every refusal can be checked offline.
"""

from __future__ import annotations

import importlib.util
import types
from pathlib import Path

import pytest

_SCRIPT = Path(__file__).resolve().parents[2] / "openplc-runner" / "patch_runtime.py"


def _load() -> types.ModuleType:
    spec = importlib.util.spec_from_file_location("patch_runtime", _SCRIPT)
    assert spec is not None and spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


patch = _load()

#: The runtime's plugin list: its three Python protocol plugins and a native one.
_CONF = (
    "modbus_slave,a.py,1,0,a.json,v\nmodbus_master,b.py,1,0,b.json,v\n"
    "opcua,c.py,1,0,c.json,v\ns7comm,d.so,0,1,d.json,\n"
)
#: The upstream watchdog lines the script replaces.
_WATCHDOG = (
    "long st = c->stuck_ticks.fetch_add(1, std::memory_order_relaxed) + 1;\n"
    "                        if (st >= PLC_TASK_STUCK_PERIODS && stuck_idx == SIZE_MAX)",
    '                    log_error("[task %s] stuck in one scan for %d periods'
    ' (%lld ms): stopping the PLC",\n'
    "                              c->name, PLC_TASK_STUCK_PERIODS,\n"
    "                              (long long)(task_stuck_limit_ns(c) / NS_PER_MS));",
)
#: Every other upstream line of the scheduler the script anchors on.
_SCHEDULER = (
    "#include <exception>",
    "    clock_gettime(CLOCK_MONOTONIC, &next_tick);",
    "        watchdog_feed();",
)
#: Every upstream text, by file.
_UPSTREAM: dict[Path, tuple[str, ...]] = {
    patch.PLUGIN_CONFIG_MODEL: (
        "                # Disable plugin if no config file found\n"
        "                if old_enabled:\n",
    ),
    patch.PLCAPP_MANAGEMENT: (
        "        for plugin in plugins_config.plugins:\n            if plugin.enabled:\n"
        "                plugin.enabled = False\n",
    ),
    patch.STATE_MANAGER: _SCHEDULER + _WATCHDOG + patch.WORKER_STAGES,
    patch.STATE_MANAGER_H: ("    sem_t                 go;",),
}
#: Every (file, text) pair main must find exactly once.
_ANCHORS = [(path, text) for path, texts in _UPSTREAM.items() for text in texts]


def _write_upstream(root: Path, skip: str | None = None) -> None:
    """Write the stand-in tree under root, leaving out the text skip."""
    (root / patch.PLUGIN_DIR).mkdir(parents=True)
    (root / patch.PLUGINS_CONF).write_text(_CONF)
    for path, texts in _UPSTREAM.items():
        (root / path).parent.mkdir(parents=True, exist_ok=True)
        (root / path).write_text("\n// upstream\n".join(t for t in texts if t != skip) + "\n")


@pytest.fixture
def runtime_dir(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Path:
    """A stand-in runtime working directory, the current directory for the test."""
    _write_upstream(tmp_path)
    monkeypatch.chdir(tmp_path)
    return tmp_path


def test_main_registers_the_bridge_as_the_only_python_plugin(runtime_dir: Path) -> None:
    """The runtime's Python plugins go, other entries stay, the bridge is appended enabled."""
    patch.main()
    assert (runtime_dir / patch.PLUGINS_CONF).read_text().splitlines() == [
        "s7comm,d.so,0,1,d.json,",
        "heracles_bridge,./core/src/drivers/plugins/python/heracles_bridge/heracles_bridge.py,"
        "1,0,./core/src/drivers/plugins/python/heracles_bridge/heracles_bridge.json,"
        "./venvs/heracles_bridge",
    ]
    assert (runtime_dir / patch.PLUGIN_DIR / "heracles_bridge.json").read_text() == "{}\n"


def test_main_exempts_the_bridge_from_both_upload_disables(runtime_dir: Path) -> None:
    """Both places that disable plugins on an upload skip the bridge."""
    patch.main()
    exemption = "and plugin.name != 'heracles_bridge':"
    assert f"if old_enabled {exemption}" in (runtime_dir / patch.PLUGIN_CONFIG_MODEL).read_text()
    assert f"if plugin.enabled {exemption}" in (runtime_dir / patch.PLCAPP_MANAGEMENT).read_text()


def test_main_times_the_watchdog_on_the_monotonic_clock(runtime_dir: Path) -> None:
    """The stuck check compares elapsed monotonic time, and the tick counter is gone."""
    patch.main()
    source = (runtime_dir / patch.STATE_MANAGER).read_text()
    assert "elapsed_ns >= task_stuck_limit_ns(c) && stuck_idx == SIZE_MAX" in source
    assert "stuck_ticks" not in source
    assert "scan timeout: age_us=%lld limit_us=%lld" in source
    assert "stuck in one scan" not in source


def test_main_records_every_worker_stage_in_order(runtime_dir: Path) -> None:
    """The header gains the phase field and each stage is stored right before its line."""
    patch.main()
    assert "plc_atomic_long_t     phase;" in (runtime_dir / patch.STATE_MANAGER_H).read_text()
    source = (runtime_dir / patch.STATE_MANAGER).read_text()
    positions: list[int] = []
    for stage, line in enumerate(patch.WORKER_STAGES, start=1):
        assert source.count(f"ctx->phase.store({stage});") == 1
        positions += [source.index(f"ctx->phase.store({stage});"), source.index(line)]
    assert positions == sorted(positions)


def test_main_gates_the_diagnostics_on_the_environment(runtime_dir: Path) -> None:
    """Both diagnostics read HERACLES_PLC_DIAGNOSTICS once, not on every scan."""
    patch.main()
    source = (runtime_dir / patch.STATE_MANAGER).read_text()
    assert source.count('std::getenv("HERACLES_PLC_DIAGNOSTICS")') == 2
    assert "const bool heracles_diag = std::getenv(" in source
    assert "static const bool heracles_wake_diag =" in source
    assert "#include <exception>\n#include <fcntl.h>" in source
    assert "progress mono_ns=%lld" in source and "delayed wake: age_us=%lld" in source


def test_main_refuses_an_already_patched_tree(runtime_dir: Path) -> None:
    """A second run fails instead of patching twice."""
    patch.main()
    with pytest.raises(SystemExit, match="entries to remove"):
        patch.main()


@pytest.mark.parametrize(
    ("path", "text"), _ANCHORS, ids=[f"{p.name}:{t.strip()[:40]}" for p, t in _ANCHORS]
)
def test_main_fails_when_an_upstream_text_is_missing(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch, path: Path, text: str
) -> None:
    """Every edit refuses an upstream that no longer holds its text, naming the file."""
    _write_upstream(tmp_path, skip=text)
    monkeypatch.chdir(tmp_path)
    with pytest.raises(SystemExit, match=f"{path}: expected one occurrence"):
        patch.main()


@pytest.mark.parametrize(
    ("conf", "message"),
    [
        ("modbus_slave,a.py,1,0,a.json,v\n", r"no \['modbus_master', 'opcua'\] entries"),
        (_CONF + "heracles_bridge,x.py,1,0,x.json,v\n", "already registered"),
    ],
    ids=["a runtime plugin is missing", "the bridge is already listed"],
)
def test_register_bridge_refuses_an_unexpected_plugin_list(
    runtime_dir: Path, conf: str, message: str
) -> None:
    """A plugin list that is not upstream's fails the build and is left untouched."""
    path = runtime_dir / patch.PLUGINS_CONF
    path.write_text(conf)
    with pytest.raises(SystemExit, match=message):
        patch.register_bridge(path)
    assert path.read_text() == conf


@pytest.mark.parametrize(
    ("content", "replaced"),
    [("a\nb\n", "a\nc\n"), ("a\n", None), ("b\nb\n", None)],
    ids=["one occurrence is replaced", "absent fails", "repeated fails"],
)
def test_replace_once_needs_exactly_one_occurrence(
    tmp_path: Path, content: str, replaced: str | None
) -> None:
    """Only a text found exactly once is replaced; otherwise the file is left as it was."""
    path = tmp_path / "f.py"
    path.write_text(content)
    if replaced is None:
        with pytest.raises(SystemExit, match="expected one occurrence of 'b"):
            patch.replace_once(path, "b\n", "c\n")
        assert path.read_text() == content
    else:
        patch.replace_once(path, "b\n", "c\n")
        assert path.read_text() == replaced
