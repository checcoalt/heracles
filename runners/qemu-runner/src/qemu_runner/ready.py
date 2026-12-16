"""The readiness probe: is the guest up on the network yet?

The backend runs ``python -m qemu_runner.ready <spec-path>`` inside the
container, where the launcher's bridges sit on the guest's subnets, and polls it
until the guest is ready. With a ``ready.port`` the guest is ready once a TCP
connect to that port succeeds on any of its addresses; without one, once dnsmasq
has leased it an address. Exit codes: 0 ready, 1 not yet, 2 the spec cannot be
read (the backend stops polling).
"""

from __future__ import annotations

import ipaddress
import logging
import socket
import sys

from qemu_runner import log
from qemu_runner.launch import LEASES_PATH
from qemu_runner.spec import SpecError, VMSpec, load_file

#: Seconds a single TCP connect may take before the port counts as closed.
_CONNECT_TIMEOUT_S = 1.0

#: Exit codes: ready, not ready yet (keep polling), fatal (stop polling).
_READY = 0
_NOT_READY = 1
_FATAL = 2

_log = logging.getLogger(f"{log.LOGGER_NAME}.ready")


def ready(vm: VMSpec) -> bool:
    """Report whether the guest is up: its service port answers, or it holds a lease."""
    guests = [str(ipaddress.IPv4Interface(iface.address).ip) for iface in vm.interfaces]
    if vm.ready.port:
        return any(_port_open(guest, vm.ready.port) for guest in guests)
    leased = _leased_addresses()
    return any(guest in leased for guest in guests)


def _port_open(guest: str, port: int) -> bool:
    """Report whether a TCP connect to guest's port succeeds."""
    try:
        with socket.create_connection((guest, port), timeout=_CONNECT_TIMEOUT_S):
            return True
    except OSError:
        return False


def _leased_addresses() -> set[str]:
    """Return the addresses in dnsmasq's lease file, or none when it has no file yet.

    A lease line is ``expiry mac address hostname client-id``.
    """
    try:
        with open(LEASES_PATH, encoding="utf-8", errors="replace") as handle:
            return {fields[2] for fields in map(str.split, handle) if len(fields) >= 3}
    except OSError:
        return set()


def main(argv: list[str]) -> int:
    """Check readiness for the spec named in argv and return the exit code."""
    log.configure(sys.stderr)
    if len(argv) != 1:
        _log.error("wrong arguments", extra=log.fields(usage="python -m qemu_runner.ready <spec>"))
        return _FATAL
    try:
        vm = load_file(argv[0])
    except (SpecError, OSError) as error:
        _log.error("cannot load spec", extra=log.fields(path=argv[0], error=error))
        return _FATAL
    return _READY if ready(vm) else _NOT_READY


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
