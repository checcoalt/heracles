"""Adapt the pinned OpenPLC Runtime v4 source to the Heracles bridge, at image build.

Run once from the runtime's working directory. Every edit names the exact
upstream text it replaces and exits non-zero unless that text occurs exactly
once, so a changed upstream fails the build instead of being half-patched.
"""

from __future__ import annotations

import sys
from pathlib import Path

#: The bridge's plugin name.
BRIDGE = "heracles_bridge"
#: The bridge's plugin directory, where the image copies heracles_bridge.py.
PLUGIN_DIR = f"./core/src/drivers/plugins/python/{BRIDGE}"
#: The runtime's own Python protocol plugins, removed from its plugin list.
REMOVED = ("modbus_slave", "modbus_master", "opcua")
#: The runtime's plugin list.
PLUGINS_CONF = Path("plugins_default.conf")
#: The two web-server files that disable plugins on a program upload.
PLUGIN_CONFIG_MODEL = Path("webserver/plugin_config_model.py")
PLCAPP_MANAGEMENT = Path("webserver/plcapp_management.py")
#: The PLC task scheduler and its scan watchdog.
STATE_MANAGER = Path("core/src/plc_app/plc_state_manager.cpp")


def replace_once(path: Path, old: str, new: str) -> None:
    """Replace the single occurrence of old in path with new.

    Exits with a message naming path and old unless old occurs exactly once.
    """
    text = path.read_text()
    if text.count(old) != 1:
        sys.exit(f"patch_runtime: {path}: expected one occurrence of {old!r}")
    path.write_text(text.replace(old, new))


def register_bridge(conf: Path) -> None:
    """Drop the runtime's Python protocol plugins from conf and register the bridge, enabled.

    Writes the bridge's empty configuration file. Exits if conf lacks one of
    the plugins to remove or already names the bridge.
    """
    lines = conf.read_text().splitlines()
    names = {line.split(",", 1)[0] for line in lines}
    missing = set(REMOVED) - names
    if missing:
        sys.exit(f"patch_runtime: {conf}: no {sorted(missing)} entries to remove")
    if BRIDGE in names:
        sys.exit(f"patch_runtime: {conf}: {BRIDGE} is already registered")

    # Fields: name, script, enabled, type (0 is Python), config file, venv.
    kept = [line for line in lines if line.split(",", 1)[0] not in REMOVED]
    script, config = f"{PLUGIN_DIR}/{BRIDGE}.py", f"{PLUGIN_DIR}/{BRIDGE}.json"
    kept.append(f"{BRIDGE},{script},1,0,{config},./venvs/{BRIDGE}")
    conf.write_text("\n".join(kept) + "\n")
    Path(PLUGIN_DIR, f"{BRIDGE}.json").write_text("{}\n")


def exempt_bridge() -> None:
    """Keep the bridge enabled through a program upload, in both places that disable plugins."""
    replace_once(
        PLUGIN_CONFIG_MODEL,
        "                # Disable plugin if no config file found\n"
        "                if old_enabled:\n",
        "                # Disable plugin if no config file found\n"
        f"                if old_enabled and plugin.name != {BRIDGE!r}:\n",
    )
    replace_once(
        PLCAPP_MANAGEMENT,
        "        for plugin in plugins_config.plugins:\n            if plugin.enabled:\n"
        "                plugin.enabled = False\n",
        "        for plugin in plugins_config.plugins:\n"
        f"            if plugin.enabled and plugin.name != {BRIDGE!r}:\n"
        "                plugin.enabled = False\n",
    )


def patch_watchdog() -> None:
    """Time a stuck scan on the monotonic clock instead of counting dispatcher ticks.

    The stop message reports the scan's age and the limit.
    """
    replace_once(
        STATE_MANAGER,
        "long st = c->stuck_ticks.fetch_add(1, std::memory_order_relaxed) + 1;\n"
        "                        if (st >= PLC_TASK_STUCK_PERIODS && stuck_idx == SIZE_MAX)",
        "const int64_t elapsed_ns = monotonic_ns() -\n"
        "                            c->release_ns.load(std::memory_order_acquire);\n"
        "                        if (elapsed_ns >= task_stuck_limit_ns(c)"
        " && stuck_idx == SIZE_MAX)",
    )
    replace_once(
        STATE_MANAGER,
        '                    log_error("[task %s] stuck in one scan for %d periods'
        ' (%lld ms): stopping the PLC",\n'
        "                              c->name, PLC_TASK_STUCK_PERIODS,\n"
        "                              (long long)(task_stuck_limit_ns(c) / NS_PER_MS));",
        '                    log_error("[task %s] scan timeout: age_ms=%lld limit_ms=%lld:'
        ' stopping the PLC",\n'
        "                              c->name,\n"
        "                              (long long)((monotonic_ns() - c->release_ns.load())"
        " / NS_PER_MS),\n"
        "                              (long long)(task_stuck_limit_ns(c) / NS_PER_MS));",
    )


def main() -> None:
    """Apply every edit."""
    register_bridge(PLUGINS_CONF)
    exempt_bridge()
    patch_watchdog()


if __name__ == "__main__":
    main()
