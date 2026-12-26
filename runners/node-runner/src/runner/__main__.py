"""The runner's entry point, ``python -m runner <spec-path>``: run one node until stopped.

It loads the spec, assembles a `NodeRuntime` and runs it on the main thread;
SIGTERM (the backend's stop) or SIGINT ends the loop and tears the node down,
or ends the process at once while the node is still being assembled.
"""

from __future__ import annotations

import logging
import os
import signal
import sys
import traceback
from collections.abc import Callable

from runner import logging_setup
from runner.node import NodeError, NodeRuntime
from runner.spec import SpecError, load_file


def gil_enabled() -> bool:
    """Whether the interpreter runs with the GIL now; a build without the probe always does."""
    probe = getattr(sys, "_is_gil_enabled", None)
    return probe is None or bool(probe())


def main(argv: list[str]) -> int:
    """Load the spec named in ``argv`` and run the node; return the exit code.

    The exit code is 0 after a stop, 2 for a usage error and 1 for any other
    failure, whose cause is the node's last log line. A usage or spec error
    goes to stderr: logging is configured from the spec, so it is not set up yet.
    """
    if len(argv) != 1:
        print("usage: python -m runner <spec-path>", file=sys.stderr)
        return 2
    path = argv[0]
    try:
        spec = load_file(path)
    except (OSError, SpecError) as error:
        print(f"heracles-runner: cannot load spec {path!r}: {error}", file=sys.stderr)
        return 1
    logging_setup.configure(spec.logging.level, spec.logging.format)
    logger = logging.getLogger("runner")
    # Linux drops a signal PID 1 does not handle; nothing assembled outlives the container
    _on_stop(lambda: os._exit(0))
    try:
        runtime = NodeRuntime(spec)
        _on_stop(runtime.stop)
        logger.info(
            "node running",
            extra={"node": spec.name, "runtime": spec.block.runtime, "gil_enabled": gil_enabled()},
        )
        runtime.run()
    except NodeError as error:
        logger.error("node failed", extra={"node": spec.name, "error": str(error)})
        return 1
    except Exception as error:
        # A kind of error nobody foresaw: only its traceback says where it came from
        logger.error(
            "node failed",
            extra={"node": spec.name, "error": repr(error), "trace": traceback.format_exc()},
        )
        return 1
    return 0


def _on_stop(stop: Callable[[], None]) -> None:
    """Call stop on SIGTERM or SIGINT, in place of what they called before."""
    for signum in (signal.SIGTERM, signal.SIGINT):
        signal.signal(signum, lambda _signum, _frame: stop())


if __name__ == "__main__":
    code = main(sys.argv[1:])
    sys.stdout.flush()
    # Not sys.exit: it would wait for a library's thread stuck on a peer or a name lookup
    os._exit(code)
