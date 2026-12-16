"""The GIL in a free-threaded interpreter: whether it is on, and which module turned it on.

A free-threaded CPython (3.14t) runs without the GIL until it imports an
extension module that does not declare it can; it then enables the GIL and
issues a RuntimeWarning naming that module. `watch` records those warnings
from the start of the process, `report` logs them once logging is set up, and
``python -m runner.gil`` imports every module the runner loads and fails when
the GIL ends up on, the check the image build runs.
"""

from __future__ import annotations

import importlib
import logging
import re
import sys
import sysconfig
import warnings
from typing import TextIO

#: The modules a node can load, at startup or later; the image check imports them all.
RUNTIME_MODULES = (
    "runner.node",
    "runner.openplc_compile",
    "fmpy.fmi2",
    "can.interfaces.socketcan",
    "google.protobuf.message",
)

_ENABLED = re.compile(r"GIL\) has been enabled to load module '([^']+)'")

_logger = logging.getLogger(__name__)


class _Watch:
    """The modules that enabled the GIL, and whether new ones are logged at once."""

    def __init__(self) -> None:
        """Start with no module seen and nothing logged."""
        self.modules: list[str] = []
        self.live = False
        self.installed = False


_watch = _Watch()


def free_threaded() -> bool:
    """Whether this interpreter is a free-threaded build."""
    return bool(sysconfig.get_config_var("Py_GIL_DISABLED"))


def gil_enabled() -> bool:
    """Whether the interpreter runs with the GIL now; a build without the probe always does."""
    is_gil_enabled = getattr(sys, "_is_gil_enabled", None)
    return True if is_gil_enabled is None else bool(is_gil_enabled())


def watch() -> None:
    """Record the module named by every GIL warning from now on; safe to call again.

    Other warnings go to the previous handler unchanged.
    """
    if _watch.installed:
        return
    _watch.installed = True
    previous = warnings.showwarning

    def show(
        message: Warning | str,
        category: type[Warning],
        filename: str,
        lineno: int,
        file: TextIO | None = None,
        line: str | None = None,
    ) -> None:
        """Record a GIL warning's module; hand any other warning to the previous handler."""
        match = _ENABLED.search(str(message)) if issubclass(category, RuntimeWarning) else None
        if match is None:
            previous(message, category, filename, lineno, file, line)
            return
        _watch.modules.append(match[1])
        if _watch.live:
            _logger.warning("GIL enabled", extra={"extension": match[1]})

    warnings.showwarning = show


def enablers() -> tuple[str, ...]:
    """The modules that enabled the GIL since `watch`, in import order."""
    return tuple(_watch.modules)


def report() -> None:
    """Log a WARN naming the modules that enabled the GIL, if a free-threaded build has it on.

    From then on, a module that enables the GIL is logged when it loads.
    """
    _watch.live = True
    if free_threaded() and gil_enabled():
        _logger.warning("GIL enabled", extra={"extension": ",".join(enablers()) or "unknown"})


def check(modules: tuple[str, ...] = RUNTIME_MODULES) -> str | None:
    """Import modules and return why the GIL check fails, or None when it passes.

    It fails on an interpreter that is not free-threaded, and when the GIL is on
    after the imports.
    """
    if not free_threaded():
        return "not a free-threaded interpreter"
    watch()
    for name in modules:
        importlib.import_module(name)
    if gil_enabled():
        return "GIL enabled by " + (",".join(enablers()) or "an unknown module")
    return None


def main(argv: list[str]) -> int:
    """Run `check` on the runner's modules; print the reason and return 1 when it fails."""
    if argv:
        print("usage: python -m runner.gil", file=sys.stderr)
        return 2
    failure = check()
    if failure is not None:
        print(f"heracles-runner: {failure}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
