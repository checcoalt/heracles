"""The Heracles bridge's entry points, as the OpenPLC Runtime v4 loads a Python plugin.

The runtime calls ``init`` once with a capsule carrying its buffer pointers,
``start_loop`` when the PLC starts, ``stop_loop`` when it stops (a program
upload included) and ``cleanup`` on unload. The bridge itself is
``runner.openplc.Bridge``; this file only hands it the runtime's buffer
accessor. Without a mounted spec the bridge stays idle.
"""

from __future__ import annotations

import os
import sys

# The runtime's shared plugin helpers live next to this plugin's directory.
sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))

from runner.node import NodeError
from runner.openplc import SPEC_PATH, Bridge, BufferAccessTable, NativeImageReader, OpenPLCError
from runner.spec import SpecError
from shared import SafeBufferAccess, safe_extract_runtime_args_from_capsule

#: Where the bridge records its health for the image's health check.
HEALTH_PATH = "/run/heracles-bridge-health.json"

_bridge: Bridge | None = None


def init(capsule: object) -> bool:
    """Build the bridge over the runtime's buffers; False tells the runtime it failed.

    True without building anything when no spec is mounted.
    """
    global _bridge
    if not os.path.exists(SPEC_PATH):
        print("heracles_bridge: no Heracles spec mounted; the bridge stays idle", file=sys.stderr)
        return True

    # Reach the runtime's image table through its own accessor.
    args, error = safe_extract_runtime_args_from_capsule(capsule)
    if args is None:
        print(f"heracles_bridge: no runtime arguments: {error}", file=sys.stderr)
        return False
    access = SafeBufferAccess(args)
    if not access.is_valid:
        print(f"heracles_bridge: no buffer access: {access.error_msg}", file=sys.stderr)
        return False

    try:
        _bridge = Bridge(
            BufferAccessTable(access, NativeImageReader()), SPEC_PATH, health_path=HEALTH_PATH
        )
    except (SpecError, OSError) as error:
        print(f"heracles_bridge: cannot load the Heracles spec: {error}", file=sys.stderr)
        return False
    return True


def start_loop() -> int:
    """Start the bridge with the PLC; non-zero tells the runtime it failed.

    It returns at the node's first step, so the PLC's first scan follows the
    scenario's start instant.
    """
    if _bridge is None:
        return 0
    try:
        _bridge.start()
    except (NodeError, OpenPLCError) as error:
        print(f"heracles_bridge: cannot start the bridge: {error}", file=sys.stderr)
        return 1
    return 0


def stop_loop() -> bool:
    """Stop the bridge with the PLC; True tells the runtime it stopped cleanly."""
    if _bridge is not None:
        _bridge.stop()
    return True


def cleanup() -> None:
    """Stop and drop the bridge when the runtime unloads the plugin."""
    global _bridge
    if _bridge is not None:
        _bridge.stop()
    _bridge = None
