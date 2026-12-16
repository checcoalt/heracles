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
#: The PLC task scheduler: its dispatcher, workers and scan watchdog.
STATE_MANAGER = Path("core/src/plc_app/plc_state_manager.cpp")
STATE_MANAGER_H = Path("core/src/plc_app/plc_state_manager.h")

#: The worker loop's upstream lines, in order; stage n is recorded before the n-th.
WORKER_STAGES = (
    "        while (sem_wait(&ctx->go) != 0 && errno == EINTR)",
    "        if (plc_get_state() != PLC_STATE_RUNNING) break;\n\n        /* Apply",
    "        scan_cycle_tracker_start(&ctx->tracker);",
    "            /* 1. Copy-in located inputs (image_lock drains the journal). */",
    "            ctx->holding_mutex = 1;",
    "            ctx->in_body = 1;",
    "            /* 3. Copy-out: journal changed located outputs",
    "        scan_cycle_tracker_end(&ctx->tracker);",
    "        ctx->completed.fetch_add(1, std::memory_order_release);",
    "        worker_scan_done();\n    }\n\n    log_info",
)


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

    The stop message reports the scan's age, the limit and the worker's state.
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
        "                {\n"
        "                    const int64_t now = monotonic_ns();\n"
        "                    int pending = -1; sem_getvalue(&c->go, &pending);\n"
        '                    log_error("[task %s] scan timeout: age_us=%lld limit_us=%lld "\n'
        '                              "dispatcher_late_us=%lld phase=%ld pending=%d'
        ' in_body=%d holding_mutex=%d "\n'
        '                              "released=%ld completed=%ld: stopping the PLC",\n'
        "                              c->name,\n"
        "                              (long long)((now - c->release_ns.load()) / 1000),\n"
        "                              (long long)(task_stuck_limit_ns(c) / 1000),\n"
        "                              (long long)((now - ((int64_t)next_tick.tv_sec"
        " * 1000000000LL + next_tick.tv_nsec)) / 1000),\n"
        "                              c->phase.load(), pending, (int)c->in_body,"
        " (int)c->holding_mutex,\n"
        "                              c->released.load(), c->completed.load());\n"
        "                }",
    )


def patch_worker_diagnostics() -> None:
    """Add a phase field to each task and record the worker's progress stage in it."""
    replace_once(
        STATE_MANAGER_H,
        "    sem_t                 go;",
        "    plc_atomic_long_t     phase; /* diagnostic: worker progress stage */\n"
        "    sem_t                 go;",
    )
    for stage, old in enumerate(WORKER_STAGES, start=1):
        replace_once(STATE_MANAGER, old, f"        ctx->phase.store({stage});\n" + old)


def patch_progress_diagnostics() -> None:
    """Log each task's scan counters once a second when HERACLES_PLC_DIAGNOSTICS is set."""
    replace_once(
        STATE_MANAGER,
        "    clock_gettime(CLOCK_MONOTONIC, &next_tick);",
        "    clock_gettime(CLOCK_MONOTONIC, &next_tick);\n"
        "    int64_t heracles_diag_ns = 0;\n"
        '    const bool heracles_diag = std::getenv("HERACLES_PLC_DIAGNOSTICS") != nullptr;',
    )
    replace_once(
        STATE_MANAGER,
        "        watchdog_feed();",
        "        watchdog_feed();\n"
        "        const int64_t diag_now = monotonic_ns();\n"
        "        if (heracles_diag && diag_now - heracles_diag_ns >= 1000000000LL)\n"
        "        {\n"
        "            heracles_diag_ns = diag_now;\n"
        "            for (size_t di = 0; di < plc_task_count; ++di)\n"
        "            {\n"
        "                PlcTaskCtx *dc = &plc_tasks[di];\n"
        "                int pending = -1; sem_getvalue(&dc->go, &pending);\n"
        '                log_info("[task %s] progress mono_ns=%lld released=%ld completed=%ld "\n'
        '                         "phase=%ld pending=%d", dc->name, (long long)diag_now,\n'
        "                         dc->released.load(), dc->completed.load(),\n"
        "                         dc->phase.load(), pending);\n"
        "            }\n"
        "        }",
    )


def patch_wake_diagnostics() -> None:
    """Warn when a worker wakes a full period late, when HERACLES_PLC_DIAGNOSTICS is set.

    The warning carries the thread's schedstat, to tell a late wake from a
    blocked scan body. Needs the phase stores of patch_worker_diagnostics.
    """
    replace_once(STATE_MANAGER, "#include <exception>", "#include <exception>\n#include <fcntl.h>")
    replace_once(
        STATE_MANAGER,
        "        ctx->phase.store(2);",
        "        ctx->phase.store(2);\n"
        "        static const bool heracles_wake_diag =\n"
        '            std::getenv("HERACLES_PLC_DIAGNOSTICS") != nullptr;\n'
        "        if (heracles_wake_diag && ctx->released.load() > ctx->completed.load())\n"
        "        {\n"
        "            const int64_t wake_age = monotonic_ns() - ctx->release_ns.load();\n"
        "            if (wake_age >= ctx->interval_ns)\n"
        "            {\n"
        "                char path[96], stats[256] = {};\n"
        "                snprintf(path, sizeof path,"
        ' "/proc/self/task/%ld/schedstat", (long)gettid());\n'
        "                int fd = open(path, O_RDONLY);\n"
        "                if (fd >= 0) {\n"
        "                    const ssize_t nread = read(fd, stats, sizeof stats - 1);\n"
        "                    if (nread < 0) stats[0] = 0;\n"
        "                    close(fd);\n"
        "                }\n"
        '                log_warn("[task %s] delayed wake: age_us=%lld schedstat=%s",\n'
        "                         ctx->name, (long long)(wake_age / 1000), stats);\n"
        "            }\n"
        "        }",
    )


def main() -> None:
    """Apply every edit; the wake diagnostics come after the phase stores they anchor on."""
    register_bridge(PLUGINS_CONF)
    exempt_bridge()
    patch_watchdog()
    patch_worker_diagnostics()
    patch_progress_diagnostics()
    patch_wake_diagnostics()


if __name__ == "__main__":
    main()
