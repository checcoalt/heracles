"""The openplc-runner image's Docker health check: exit 0 when healthy, 1 otherwise.

A node whose spec configures the bridge is healthy only while the bridge keeps
exchanging I/O; a bare runtime is healthy while its REST API answers.
"""

from __future__ import annotations

import json
import sys
import time
from pathlib import Path

#: Where the backend mounts the node's spec (runner.openplc.SPEC_PATH).
SPEC_PATH = Path("/heracles/spec.json")
#: Where the bridge records its health (heracles_bridge.HEALTH_PATH).
HEALTH_PATH = Path("/run/heracles-bridge-health.json")
#: The runtime's REST API version endpoint, on its fixed port.
API_URL = "https://127.0.0.1:8443/api/version"
#: Seconds the API may take to answer.
API_TIMEOUT_S = 2


def has_bridge(spec_path: Path) -> bool:
    """Report whether a spec is mounted at spec_path with an ``openplc`` block.

    Raises:
        OSError: if the spec exists but cannot be read.
        ValueError: if the spec is not JSON.
    """
    if not spec_path.exists():
        return False
    spec = json.loads(spec_path.read_text(encoding="utf-8"))
    return isinstance(spec, dict) and bool(spec.get("openplc"))


def bridge_healthy(health_path: Path, now: float) -> bool:
    """Report whether the bridge's health record says running, error-free and fresh at now.

    now is a ``time.monotonic()`` reading, the clock the bridge stamps ``at`` with.

    Raises:
        OSError: if the record exists but cannot be read.
        ValueError: if the record is not JSON.
    """
    if not health_path.exists():
        return False
    health = json.loads(health_path.read_text(encoding="utf-8"))
    if not isinstance(health, dict):
        return False
    at, max_age = health.get("at"), health.get("max_age")
    if not isinstance(at, (int, float)) or not isinstance(max_age, (int, float)):
        return False
    return bool(health.get("running")) and not health.get("error") and 0 <= now - at <= max_age


def api_healthy(url: str) -> bool:
    """Report whether the runtime's REST API answers 200 at url.

    The runtime's certificate is self-signed, so it is not verified.

    Raises:
        OSError: if the API cannot be reached or answers an HTTP error.
        ValueError: if url is not https.
    """
    # The check starts every 2 s, and these are over half its cost: a node with a bridge skips them
    import ssl
    import urllib.request

    if not url.startswith("https://"):
        raise ValueError(f"the API url {url!r} is not https")
    context = ssl.create_default_context()
    context.check_hostname = False
    context.verify_mode = ssl.CERT_NONE
    with urllib.request.urlopen(url, context=context, timeout=API_TIMEOUT_S) as response:  # noqa: S310 -- https checked above
        return bool(response.status == 200)


def main() -> int:
    """Check the bridge if the spec configures one, else the REST API; return the exit code."""
    try:
        if has_bridge(SPEC_PATH):
            healthy = bridge_healthy(HEALTH_PATH, time.monotonic())
        else:
            healthy = api_healthy(API_URL)
    except (OSError, ValueError):
        return 1
    return 0 if healthy else 1


if __name__ == "__main__":
    sys.exit(main())
