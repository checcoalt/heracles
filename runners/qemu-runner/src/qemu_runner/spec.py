"""The VM spec: the JSON the backend writes for a ``vm`` node, read and validated.

``backend/domain/deployment`` (``vmspec.go``) writes it; the launcher and the
readiness probe read it. Every value that reaches a command line (an interface
name, a MAC, an address, a file path, a CPU model, a kernel command line) is
checked here, so no spec value can add an option to ``ip``, ``dnsmasq`` or QEMU.
"""

from __future__ import annotations

import ipaddress
import json
import re
from dataclasses import dataclass
from typing import Any, cast

#: What a guest starts from: its disk through the firmware, or the disk file as a kernel.
_BOOTS = frozenset({"disk", "kernel"})
#: The controller a booted disk sits on.
_DISK_BUSES = frozenset({"virtio", "sata"})
#: The guest's console: serial only, or with a VGA adapter and a USB tablet.
_DISPLAYS = frozenset({"serial", "graphical"})
#: How the guest CPU runs: KVM, or QEMU's TCG emulator.
_ACCELS = frozenset({"kvm", "emulated"})
#: Guest architectures, each the suffix of its ``qemu-system-*`` binary.
_ARCHES = frozenset({"x86_64", "i386"})
#: A QEMU ``-cpu`` value: a model, then ``+flag``, ``-flag`` or ``key=value`` properties.
_CPU_MODEL_RE = re.compile(
    r"[A-Za-z0-9][A-Za-z0-9_.-]*(,([+-]?[A-Za-z0-9_.-]+|[A-Za-z0-9_.-]+=[A-Za-z0-9_.-]+))*"
)
#: The longest ``-cpu`` value accepted.
_MAX_CPU_MODEL_LEN = 256
#: The longest kernel command line accepted, x86 Linux's limit.
_MAX_KERNEL_ARGS_LEN = 2048
#: A kernel command line: printable ASCII only.
_KERNEL_ARGS_RE = re.compile(r"[ -~]*")
#: Firmware a disk-booting guest starts from.
_FIRMWARES = frozenset({"uefi", "bios"})
#: Network card models, by their spec name.
_NICS = frozenset({"e1000", "virtio"})
#: The highest TCP port; port 0 selects the DHCP-lease readiness check.
_MAX_PORT = 65535
#: A Linux interface name of the backend's grammar, at most 15 characters.
_IFACE_RE = re.compile(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,14}")
#: Names the launcher gives its own bridges and taps (``vmbr<i>``, ``vmtap<i>``).
_RESERVED_IFACE_RE = re.compile(r"(vmbr|vmtap)[0-9]+")
#: A MAC-48 address in colon-hex notation.
_MAC_RE = re.compile(r"([0-9A-Fa-f]{2}:){5}[0-9A-Fa-f]{2}")


class SpecError(ValueError):
    """The VM spec is missing a field, has a wrong type, or is inconsistent."""


@dataclass(frozen=True)
class Interface:
    """One guest interface: the container's own, the guest's address and MAC, and the DHCP side.

    ``address`` (IPv4 CIDR) is handed to the guest by DHCP on ``mac``.
    ``host_address`` (IPv4 CIDR, same subnet) is the container's bridge address
    dnsmasq serves from. ``gateway`` is the guest's default router, set on at
    most one interface.
    """

    iface: str
    address: str
    mac: str
    host_address: str
    gateway: str | None = None


@dataclass(frozen=True)
class Ready:
    """The readiness check: a TCP port on the guest, or 0 for the DHCP lease."""

    port: int


@dataclass(frozen=True)
class VMSpec:
    """A validated VM spec: what to boot, how, with how much, and with which interfaces.

    ``disk``, ``usb_image`` and ``initrd`` are absolute paths inside the
    container; with ``boot`` ``kernel``, ``disk`` is the kernel image,
    ``kernel_args`` its optional command line and ``initrd`` its optional
    initial ramdisk. ``boot``, ``disk_bus``, ``display``, ``accel``,
    ``arch`` and ``cpu_model`` are the launch traits, all explicit. ``dns`` is
    the resolver handed to the guest by DHCP, or None.
    """

    name: str
    disk: str
    cpu: int
    memory_mib: int
    firmware: str
    nic: str
    boot: str
    disk_bus: str
    display: str
    accel: str
    arch: str
    cpu_model: str
    ready: Ready
    interfaces: tuple[Interface, ...]
    usb_image: str | None
    kernel_args: str | None = None
    dns: str | None = None
    initrd: str | None = None


def load(data: str | bytes) -> VMSpec:
    """Parse and validate a VM spec from JSON text.

    Raises:
        SpecError: if the text is not a valid, well-shaped VM spec.
    """
    try:
        raw = json.loads(data)
    except json.JSONDecodeError as exc:
        raise SpecError(f"spec is not valid JSON: {exc}") from exc
    return _vm(_obj(raw, "spec"))


def load_file(path: str) -> VMSpec:
    """Read and validate a VM spec from a file.

    Raises:
        OSError: if the file cannot be read.
        SpecError: if the file is not UTF-8 or not a valid VM spec.
    """
    with open(path, encoding="utf-8") as handle:
        try:
            text = handle.read()
        except UnicodeDecodeError as error:
            raise SpecError(f"spec is not UTF-8: {error}") from error
    return load(text)


def _vm(d: dict[str, Any]) -> VMSpec:
    """Build a VMSpec from the decoded spec object, checking the interfaces as a set."""
    interfaces = tuple(_interface(_obj(i, "interface")) for i in _list(d, "interfaces"))
    if not interfaces:
        raise SpecError("a vm spec needs at least one interface")
    if len({i.iface for i in interfaces}) != len(interfaces):
        raise SpecError("interface names must be unique")
    if sum(i.gateway is not None for i in interfaces) > 1:
        raise SpecError("at most one interface may carry the gateway")
    boot = _enum(d, "boot", _BOOTS)
    disk_bus = _enum(d, "disk_bus", _DISK_BUSES)
    kernel_args = _kernel_args(d, "kernel_args")
    if kernel_args is not None and boot != "kernel":
        raise SpecError("'kernel_args' needs boot 'kernel'")
    initrd = _optional_absolute_path(d, "initrd")
    if initrd is not None and boot != "kernel":
        raise SpecError("'initrd' needs boot 'kernel'")
    # The backend leaves a kernel boot's bus at the default: it attaches no disk
    if boot == "kernel" and disk_bus != "virtio":
        raise SpecError("'disk_bus' must stay 'virtio' for boot 'kernel', which attaches no disk")
    return VMSpec(
        name=_str(d, "name"),
        disk=_absolute_path(d, "disk"),
        cpu=_positive_int(d, "cpu"),
        memory_mib=_positive_int(d, "memory_mib"),
        firmware=_enum(d, "firmware", _FIRMWARES),
        nic=_enum(d, "nic", _NICS),
        boot=boot,
        disk_bus=disk_bus,
        display=_enum(d, "display", _DISPLAYS),
        accel=_enum(d, "accel", _ACCELS),
        arch=_enum(d, "arch", _ARCHES),
        cpu_model=_cpu_model(d, "cpu_model"),
        ready=_ready(_obj(d.get("ready", {}), "ready")),
        interfaces=interfaces,
        usb_image=_optional_absolute_path(d, "usb_image"),
        kernel_args=kernel_args,
        dns=_optional_ipv4(d, "dns"),
        initrd=initrd,
    )


def _cpu_model(d: dict[str, Any], key: str) -> str:
    """Read a QEMU ``-cpu`` value; ``help`` is refused, as it makes QEMU list models and exit."""
    value = _str(d, key)
    if len(value) > _MAX_CPU_MODEL_LEN or not _CPU_MODEL_RE.fullmatch(value) or value == "help":
        raise SpecError(f"{key!r} must be a QEMU CPU model with properties, got {value!r}")
    return value


def _kernel_args(d: dict[str, Any], key: str) -> str | None:
    """Read an optional kernel command line of printable ASCII, the one argument of ``-append``."""
    value = _optional_str(d, key)
    if value is None:
        return None
    if len(value) > _MAX_KERNEL_ARGS_LEN or not _KERNEL_ARGS_RE.fullmatch(value):
        raise SpecError(
            f"{key!r} must be printable ASCII of at most {_MAX_KERNEL_ARGS_LEN} characters"
        )
    return value


def _interface(d: dict[str, Any]) -> Interface:
    """Build an Interface, keeping the bridge address and gateway on the guest's subnet."""
    address = _ipv4_cidr(d, "address")
    host_address = _ipv4_cidr(d, "host_address")
    subnet = ipaddress.IPv4Interface(address).network
    if ipaddress.IPv4Interface(host_address).network != subnet:
        raise SpecError(f"'host_address' {host_address} is outside the subnet of {address}")
    gateway = _optional_ipv4(d, "gateway")
    if gateway is not None and ipaddress.IPv4Address(gateway) not in subnet:
        raise SpecError(f"'gateway' {gateway} is outside the subnet of {address}")
    return Interface(
        iface=_iface_name(d, "iface"),
        address=address,
        mac=_mac(d, "mac"),
        host_address=host_address,
        gateway=gateway,
    )


def _iface_name(d: dict[str, Any], key: str) -> str:
    """Read an interface name that Linux accepts and the launcher does not use itself."""
    value = _str(d, key)
    if not _IFACE_RE.fullmatch(value):
        raise SpecError(f"{key!r} must be an interface name, got {value!r}")
    if _RESERVED_IFACE_RE.fullmatch(value):
        raise SpecError(f"{key!r} {value!r} is reserved for the launcher's own links")
    return value


def _mac(d: dict[str, Any], key: str) -> str:
    """Read a MAC-48 address in colon-hex notation."""
    value = _str(d, key)
    if not _MAC_RE.fullmatch(value):
        raise SpecError(f"{key!r} must be a colon-hex MAC address, got {value!r}")
    return value


def _ipv4_cidr(d: dict[str, Any], key: str) -> str:
    """Read an IPv4 address with its prefix length, such as ``10.0.0.5/24``."""
    value = _str(d, key)
    try:
        ipaddress.IPv4Interface(value)
    except ValueError as error:
        raise SpecError(f"{key!r} must be an IPv4 CIDR address, got {value!r}") from error
    if "/" not in value:
        raise SpecError(f"{key!r} must carry a prefix length, got {value!r}")
    return value


def _optional_ipv4(d: dict[str, Any], key: str) -> str | None:
    """Read an optional bare IPv4 address, such as ``10.0.0.1``."""
    value = _optional_str(d, key)
    if value is None:
        return None
    try:
        ipaddress.IPv4Address(value)
    except ValueError as error:
        raise SpecError(f"{key!r} must be a bare IPv4 address, got {value!r}") from error
    return value


def _absolute_path(d: dict[str, Any], key: str) -> str:
    """Read an absolute path; the leading ``/`` also keeps QEMU from reading a protocol prefix."""
    value = _str(d, key)
    if not value.startswith("/"):
        raise SpecError(f"{key!r} must be an absolute path, got {value!r}")
    return value


def _optional_absolute_path(d: dict[str, Any], key: str) -> str | None:
    """Read an optional absolute path; absent or null means None."""
    if d.get(key) is None:
        return None
    return _absolute_path(d, key)


def _ready(d: dict[str, Any]) -> Ready:
    """Read the readiness block; an absent port is 0."""
    port = d.get("port", 0)
    if not isinstance(port, int) or isinstance(port, bool) or not 0 <= port <= _MAX_PORT:
        raise SpecError(f"'port' must be an integer in [0, {_MAX_PORT}]")
    return Ready(port=port)


def _obj(value: object, what: str) -> dict[str, Any]:
    """Return value as a JSON object, or raise naming what it should have been."""
    if not isinstance(value, dict):
        raise SpecError(f"{what} must be a JSON object")
    return cast("dict[str, Any]", value)


def _str(d: dict[str, Any], key: str) -> str:
    """Read a required non-empty string."""
    value = d.get(key)
    if not isinstance(value, str) or not value:
        raise SpecError(f"{key!r} must be a non-empty string")
    return value


def _optional_str(d: dict[str, Any], key: str) -> str | None:
    """Read an optional non-empty string; absent or null means None."""
    if d.get(key) is None:
        return None
    return _str(d, key)


def _enum(d: dict[str, Any], key: str, allowed: frozenset[str]) -> str:
    """Read a string that must be one of allowed."""
    value = _str(d, key)
    if value not in allowed:
        raise SpecError(f"{key!r} must be one of {sorted(allowed)}, got {value!r}")
    return value


def _positive_int(d: dict[str, Any], key: str) -> int:
    """Read a positive integer; a boolean is refused."""
    value = d.get(key)
    if not isinstance(value, int) or isinstance(value, bool) or value <= 0:
        raise SpecError(f"{key!r} must be a positive integer")
    return value


def _list(d: dict[str, Any], key: str) -> list[Any]:
    """Read a list; absent means empty."""
    value = d.get(key, [])
    if not isinstance(value, list):
        raise SpecError(f"{key!r} must be a list")
    return value
