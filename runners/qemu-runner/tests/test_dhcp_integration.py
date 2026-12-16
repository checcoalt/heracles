"""T4: the launcher's real dnsmasq on a bridge, probed from the link peer and the guest.

Runs only with HERACLES_INTEGRATION_TESTS=1. Needs dnsmasq, iproute2 and
unprivileged user namespaces (``unshare -rn``); no root and no KVM.
"""

from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
from pathlib import Path

import pytest

from conftest import iface_json, make_vm
from qemu_runner import launch

pytestmark = [
    pytest.mark.integration,
    pytest.mark.skipif(
        os.environ.get("HERACLES_INTEGRATION_TESTS") != "1",
        reason="T4: set HERACLES_INTEGRATION_TESTS=1",
    ),
]

_HARNESS = Path(__file__).with_name("dhcp_harness.py")
_NAK, _OFFER = 6, 2


def _run_harness(tmp_path: Path) -> dict[str, object]:
    """Run the harness in a fresh user and network namespace with the launcher's dnsmasq argv."""
    for tool in ("unshare", "ip", "dnsmasq"):
        if shutil.which(tool) is None:
            pytest.skip(f"{tool} not found")
    vm = make_vm(interfaces=[iface_json(1)])
    iface = vm.interfaces[0]
    argv = [
        arg.replace(launch.LEASES_PATH, str(tmp_path / "leases"))
        for arg in launch._dnsmasq_argv(vm)
    ]
    argv[0] = shutil.which("dnsmasq") or "dnsmasq"
    config = {
        "dnsmasq": argv,
        "host_address": iface.host_address,
        "guest_mac": iface.mac,
        "peer_ip": "10.10.0.7",  # the link peer's own static address, on the guest's subnet
    }
    done = subprocess.run(
        ["unshare", "-rn", sys.executable, str(_HARNESS), json.dumps(config)],
        capture_output=True,
        text=True,
        timeout=60,
        check=False,
    )
    assert done.returncode == 0, done.stderr
    result: dict[str, object] = json.loads(done.stdout)
    return result


def test_dnsmasq_serves_the_guest_and_stays_silent_to_the_link_peer(tmp_path: Path) -> None:
    """The guest gets its reserved address; the peer's REQUEST and DISCOVER get no reply."""
    result = _run_harness(tmp_path)
    log = result["dnsmasq_log"]
    assert result["guest_discover"] == [[_OFFER, "10.10.0.5"]], log
    assert result["peer_init_reboot"] == [], log  # a NAK here would drop the peer's lease
    assert result["peer_discover"] == [], log
