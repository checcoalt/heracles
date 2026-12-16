"""Shared builders for VM specs, and a guard that restores the process's signal handlers."""

from __future__ import annotations

import json
import logging
import signal
from collections.abc import Iterator
from typing import Any

import pytest

from qemu_runner import log, spec


def iface_json(index: int = 1, **overrides: object) -> dict[str, Any]:
    """Return interface ``eth<index>`` on 10.<index>0.0.0/24 as spec JSON, with overrides."""
    return {
        "iface": f"eth{index}",
        "address": f"10.{index}0.0.5/24",
        "mac": f"52:54:00:12:34:{index:02x}",
        "host_address": f"10.{index}0.0.254/24",
        **overrides,
    }


def vm_json(**overrides: object) -> dict[str, Any]:
    """Return a one-interface BIOS guest with the default launch traits as spec JSON."""
    return {
        "name": "box",
        "disk": "/vm/box.qcow2",
        "cpu": 2,
        "memory_mib": 512,
        "firmware": "bios",
        "nic": "virtio",
        "boot": "disk",
        "disk_bus": "virtio",
        "display": "serial",
        "accel": "kvm",
        "arch": "x86_64",
        "cpu_model": "host",
        "interfaces": [iface_json(1)],
        **overrides,
    }


def make_vm(**overrides: object) -> spec.VMSpec:
    """Return vm_json(**overrides) parsed into a VMSpec."""
    return spec.load(json.dumps(vm_json(**overrides)))


def windows_vm(**overrides: object) -> spec.VMSpec:
    """Return a UEFI Windows-like guest: SATA disk, graphical display, e1000, readiness port."""
    defaults: dict[str, object] = {
        "name": "workstation",
        "disk_bus": "sata",
        "display": "graphical",
        "disk": "/vm/win10.qcow2",
        "firmware": "uefi",
        "nic": "e1000",
        "ready": {"port": 3389},
    }
    return make_vm(**{**defaults, **overrides})


@pytest.fixture
def restore_signals() -> Iterator[None]:
    """Restore SIGTERM and SIGINT handlers after a test that installs its own."""
    saved = {signum: signal.getsignal(signum) for signum in (signal.SIGTERM, signal.SIGINT)}
    yield
    for signum, handler in saved.items():
        signal.signal(signum, handler)


@pytest.fixture(autouse=True)
def _reset_launcher_logger() -> Iterator[None]:
    """Undo log.configure after each test, so caplog sees the launcher's records again."""
    yield
    logger = logging.getLogger(log.LOGGER_NAME)
    logger.handlers = []
    logger.setLevel(logging.NOTSET)
    logger.propagate = True
