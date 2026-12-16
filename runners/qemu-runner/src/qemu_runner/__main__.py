"""The launcher's entry point: ``python -m qemu_runner <spec-path>``.

The image runs it as the container's main process. It loads the spec the
backend mounted, then hands over to ``launch.run``, which exits with QEMU's
status; it returns only when the spec cannot be loaded or the guest cannot start.
"""

from __future__ import annotations

import logging
import subprocess
import sys

from qemu_runner import launch, log
from qemu_runner.spec import SpecError, load_file

_log = logging.getLogger(log.LOGGER_NAME)


def main(argv: list[str]) -> int:
    """Load the spec named in argv and boot the VM; return 2 for a usage error, 1 for a failure."""
    log.configure(sys.stderr)
    if len(argv) != 1:
        _log.error("wrong arguments", extra=log.fields(usage="python -m qemu_runner <spec>"))
        return 2
    path = argv[0]
    try:
        spec = load_file(path)
    except (OSError, SpecError) as error:
        _log.error("cannot load spec", extra=log.fields(path=path, error=error))
        return 1
    _log.info(
        "booting vm",
        extra=log.fields(
            vm=spec.name,
            boot=spec.boot,
            arch=spec.arch,
            accel=spec.accel,
            gil_enabled=gil_enabled(),
        ),
    )
    try:
        launch.run(spec)
    except (OSError, RuntimeError, subprocess.CalledProcessError) as error:
        _log.error("cannot start vm", extra=log.fields(vm=spec.name, error=error))
        return 1


def gil_enabled() -> bool:
    """Whether the interpreter runs with the GIL; a build without the probe always does."""
    is_gil_enabled = getattr(sys, "_is_gil_enabled", None)
    return True if is_gil_enabled is None else bool(is_gil_enabled())


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
