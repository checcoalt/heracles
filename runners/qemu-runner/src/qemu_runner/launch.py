"""The VM launcher: build the in-container network, start dnsmasq, then run QEMU.

``plan`` renders every command line from a validated spec and touches nothing.
``run`` executes the plan as root, drops to the unprivileged ``qemu`` user,
starts QEMU and supervises it until it exits. Interface ``i`` of the spec gets
the bridge ``vmbr<i>``, holding the container interface and the tap ``vmtap<i>`` of
the guest's NIC; dnsmasq hands the guest its address on that bridge.
"""

from __future__ import annotations

import contextlib
import ipaddress
import logging
import os
import pwd
import queue
import re
import shutil
import signal
import subprocess  # the launcher drives ip, dnsmasq and qemu, whose CLIs are their only API
import threading
import time
from dataclasses import dataclass
from types import FrameType
from typing import NoReturn

from qemu_runner import console
from qemu_runner.log import LOGGER_NAME, fields
from qemu_runner.spec import VMSpec

#: The unprivileged user the launcher becomes before starting QEMU (see the Dockerfile).
_QEMU_USER = "qemu"
#: The launcher's runtime directory, cleared of the previous boot's state.
RUNTIME_DIR = "/run/qemu-runner"
#: dnsmasq's lease file, read by the readiness probe.
LEASES_PATH = f"{RUNTIME_DIR}/dnsmasq.leases"
#: QEMU's QMP socket, bridged by the backend's ``deployment.FindQMP``.
QMP_SOCK_PATH = f"{RUNTIME_DIR}/qmp.sock"
#: QEMU's VNC server: display 0 (TCP 5900) on the container's loopback.
_VNC_DISPLAY = "127.0.0.1:0"
#: DHCP lease duration of a guest's reservation.
_DHCP_LEASE = "1h"
#: QEMU's announcement of the pty it allocated for ``-serial pty``.
_PTY_ANNOUNCE_RE = re.compile(r"char device redirected to (\S+)")
#: Seconds to wait for that announcement.
_PTY_ANNOUNCE_TIMEOUT_S = 10.0
#: Seconds to wait for the backend to put each scenario interface into the container.
_IFACE_WAIT_TIMEOUT_S = 30.0
#: Seconds between checks for a missing interface.
_IFACE_WAIT_POLL_S = 0.2
#: UEFI firmware code, read-only.
_OVMF_CODE = "/usr/share/OVMF/OVMF_CODE.fd"
#: Pristine UEFI variable store, copied for each boot.
_OVMF_VARS_TEMPLATE = "/usr/share/OVMF/OVMF_VARS.fd"
#: Writable per-boot UEFI variable store.
_OVMF_VARS = f"{RUNTIME_DIR}/OVMF_VARS.fd"
#: The KVM device the container is granted.
_KVM_DEVICE = "/dev/kvm"
#: QEMU device of each spec NIC model.
_NIC_DEVICES = {"e1000": "e1000", "virtio": "virtio-net-pci"}
#: QEMU's seccomp sandbox: no spawning, no privilege changes, no obsolete or rlimit syscalls.
_SANDBOX = "on,obsolete=deny,elevateprivileges=deny,spawn=deny,resourcecontrol=deny"
#: Signals that stop the container.
_STOP_SIGNALS = (signal.SIGTERM, signal.SIGINT)

_log = logging.getLogger(LOGGER_NAME)
_qemu_log = logging.getLogger(f"{LOGGER_NAME}.qemu")


@dataclass(frozen=True)
class Plan:
    """The command lines a run executes, in order: setup, dnsmasq, QEMU."""

    setup: tuple[tuple[str, ...], ...]
    dnsmasq: tuple[str, ...]
    qemu: tuple[str, ...]


def plan(vm: VMSpec) -> Plan:
    """Render the network setup, dnsmasq and QEMU command lines for vm."""
    setup = tuple(
        command
        for index, iface in enumerate(vm.interfaces)
        for command in _link_commands(index, iface.iface, iface.host_address)
    )
    return Plan(setup=setup, dnsmasq=_dnsmasq_argv(vm), qemu=_qemu_argv(vm))


def run(vm: VMSpec) -> NoReturn:
    """Execute the plan for vm, then supervise QEMU until it exits.

    Raises:
        SystemExit: with QEMU's exit status, or 128 plus the signal number
            when a stop signal arrives before QEMU serves its console.
        RuntimeError: if an interface never appears, QEMU never announces its
            console, or the qemu user is missing.
        OSError: if a setup step or the console fails.
        subprocess.CalledProcessError: if a setup command fails.
    """
    _exit_on_stop_signals()
    _ensure_runtime_dir()
    rendered = plan(vm)
    for iface in vm.interfaces:
        _wait_for_iface(iface.iface)
    for command in rendered.setup:
        _run(command)
    if vm.firmware == "uefi":
        _prepare_ovmf_vars()
    _prepare_kvm_access()
    _run(rendered.dnsmasq)  # dnsmasq daemonizes, so this returns
    _log.info("network ready", extra=fields(interfaces=len(vm.interfaces)))
    _run_qemu(rendered.qemu)


def _run_qemu(argv: tuple[str, ...]) -> NoReturn:
    """Start QEMU as the qemu user, serve its console, and exit with its status.

    A failure or a stop signal before the console is served terminates QEMU;
    after it, a stop signal is forwarded to QEMU.
    """
    _drop_privileges()
    process = subprocess.Popen(  # noqa: S603 -- list argv that plan builds from the validated spec
        argv,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    try:
        server, pty_fd = console.open_console(_await_console_pty(_relay_output(process)))
        _forward_signals(process)
    except BaseException:
        process.terminate()
        process.wait()
        raise
    threading.Thread(target=console.serve, args=(server, pty_fd), daemon=True).start()
    console.publish()
    _log.info("qemu running", extra=fields(pid=process.pid, console=console.CONSOLE_SOCK_PATH))
    status = _exit_status(process.wait())
    level = logging.INFO if status == 0 else logging.ERROR
    _log.log(level, "qemu exited", extra=fields(status=status))
    raise SystemExit(status)


def _relay_output(process: subprocess.Popen[str]) -> queue.Queue[str | None]:
    """Log QEMU's output on a thread; return a queue that gets the console pty, or None at EOF.

    Raises:
        RuntimeError: if process's stdout is not a pipe.
    """
    stdout = process.stdout
    if stdout is None:
        raise RuntimeError("qemu's output is not a pipe")
    announced: queue.Queue[str | None] = queue.Queue(maxsize=1)

    def relay() -> None:
        pty_path: str | None = None
        for line in stdout:
            _qemu_log.info(line.rstrip("\n"), extra={"component": "qemu"})
            match = _PTY_ANNOUNCE_RE.search(line)
            if pty_path is None and match:
                pty_path = match.group(1)
                announced.put(pty_path)
        if pty_path is None:
            announced.put(None)

    threading.Thread(target=relay, daemon=True).start()
    return announced


def _await_console_pty(announced: queue.Queue[str | None]) -> str:
    """Return the pty QEMU announced for its serial console.

    Raises:
        RuntimeError: if QEMU exits or stays silent past _PTY_ANNOUNCE_TIMEOUT_S.
    """
    try:
        pty_path = announced.get(timeout=_PTY_ANNOUNCE_TIMEOUT_S)
    except queue.Empty:
        raise RuntimeError("qemu did not announce a console pty in time") from None
    if pty_path is None:
        raise RuntimeError("qemu exited before announcing a console pty")
    return pty_path


def _exit_status(returncode: int) -> int:
    """Return a child's return code as a shell reports it: 128 plus the signal for a kill."""
    return 128 - returncode if returncode < 0 else returncode


def _exit_on_stop_signals() -> None:
    """Make a stop signal end the launcher; as PID 1 it would otherwise be ignored."""

    def stop(signum: int, _frame: FrameType | None) -> None:
        raise SystemExit(128 + signum)

    for signum in _STOP_SIGNALS:
        signal.signal(signum, stop)


def _forward_signals(process: subprocess.Popen[str]) -> None:
    """Forward stop signals to QEMU, which shuts the guest down and exits."""

    def forward(signum: int, _frame: FrameType | None) -> None:
        process.send_signal(signum)

    for signum in _STOP_SIGNALS:
        signal.signal(signum, forward)


def _wait_for_iface(iface: str) -> None:
    """Block until iface exists here: the backend puts it in after the container starts.

    Raises:
        RuntimeError: if it does not appear within _IFACE_WAIT_TIMEOUT_S.
    """
    deadline = time.monotonic() + _IFACE_WAIT_TIMEOUT_S
    path = f"/sys/class/net/{iface}"
    while not os.path.exists(path):
        if time.monotonic() >= deadline:
            raise RuntimeError(
                f"interface {iface!r} did not appear within {_IFACE_WAIT_TIMEOUT_S}s"
            )
        time.sleep(_IFACE_WAIT_POLL_S)


def _bridge(index: int) -> str:
    """Return the name of interface index's bridge."""
    return f"vmbr{index}"


def _tap(index: int) -> str:
    """Return the name of interface index's tap."""
    return f"vmtap{index}"


def _link_commands(index: int, veth: str, host_address: str) -> tuple[tuple[str, ...], ...]:
    """Return the ip commands that bridge veth with a fresh tap owned by the qemu user."""
    bridge, tap = _bridge(index), _tap(index)
    return (
        ("ip", "link", "add", bridge, "type", "bridge"),
        ("ip", "link", "set", veth, "master", bridge),
        ("ip", "tuntap", "add", "dev", tap, "mode", "tap", "user", _QEMU_USER, "group", _QEMU_USER),
        ("ip", "link", "set", tap, "master", bridge),
        ("ip", "addr", "add", host_address, "dev", bridge),
        ("ip", "link", "set", bridge, "up"),
        ("ip", "link", "set", veth, "up"),
        ("ip", "link", "set", tap, "up"),
    )


def _dnsmasq_argv(vm: VMSpec) -> tuple[str, ...]:
    """Return the dnsmasq command: DHCP only, for the guest's MACs, one reservation per bridge.

    Option 3 (router) carries the gateway on its own interface and is empty on
    the others; option 6 (resolver) is the node's resolver on every interface,
    or absent.
    """
    args = [
        "dnsmasq",
        "--port=0",  # no DNS server, so dnsmasq never advertises itself as resolver
        "--bind-interfaces",
        "--except-interface=lo",
        "--no-resolv",
        "--no-hosts",
        "--dhcp-authoritative",
        # The bridge also reaches the link peer: answer only the guest's MAC, never NAK the peer
        "--dhcp-ignore=tag:!known",
        f"--dhcp-leasefile={LEASES_PATH}",
        "--log-dhcp",
        "--log-facility=-",
    ]
    if vm.dns is not None:
        args.append(f"--dhcp-option=6,{vm.dns}")
    for index, iface in enumerate(vm.interfaces):
        addr = ipaddress.IPv4Interface(iface.address)
        tag = _bridge(index)
        router = f",{iface.gateway}" if iface.gateway is not None else ""
        args += [
            f"--interface={tag}",
            f"--dhcp-range=set:{tag},{addr.ip},{addr.ip},{addr.netmask},{_DHCP_LEASE}",
            f"--dhcp-host={iface.mac},{addr.ip}",
            f"--dhcp-option=tag:{tag},3{router}",
        ]
    return tuple(args)


def _qemu_argv(vm: VMSpec) -> tuple[str, ...]:
    """Return the QEMU command: platform, USB, one NIC per interface, then console and control.

    ``-nodefaults`` drops every device not added here; serial, VNC and QMP are
    the same for every guest.
    """
    args = [f"qemu-system-{vm.arch}", "-nodefaults", "-sandbox", _SANDBOX]
    args += _platform_args(vm)
    args += _usb_args(vm)
    nic_device = _NIC_DEVICES[vm.nic]
    for index, iface in enumerate(vm.interfaces):
        args += [
            "-netdev",
            f"tap,id=n{index},ifname={_tap(index)},script=no,downscript=no",
            "-device",
            f"{nic_device},netdev=n{index},mac={iface.mac}",
        ]
    if vm.display == "graphical":
        args += ["-device", "VGA"]
    args += [
        "-device",
        "virtio-rng-pci",
        "-display",
        "none",
        "-serial",
        "pty",
        "-vnc",
        _VNC_DISPLAY,
        "-qmp",
        f"unix:{QMP_SOCK_PATH},server=on,wait=off",
    ]
    return tuple(args)


def _platform_args(vm: VMSpec) -> list[str]:
    """Return the acceleration, CPU, memory and boot arguments.

    A kernel boot runs on a q35 machine with ``-no-reboot``, so a crashed
    kernel stops the guest instead of looping; it gets ``-smp`` only above one
    core, QEMU's default, and no firmware or disk. Its initrd, when the spec
    names one, is the whole value of ``-initrd``.
    """
    args = ["-enable-kvm"] if vm.accel == "kvm" else []
    args += ["-cpu", vm.cpu_model]
    if vm.boot == "kernel":
        args += ["-machine", "q35"]
        if vm.cpu > 1:
            args += ["-smp", str(vm.cpu)]
        args += ["-m", str(vm.memory_mib), "-no-reboot", "-kernel", vm.disk]
        if vm.kernel_args is not None:
            args += ["-append", vm.kernel_args]
        if vm.initrd is not None:
            args += ["-initrd", vm.initrd]
        return args
    args += ["-smp", str(vm.cpu), "-m", str(vm.memory_mib)]
    args += _firmware_args(vm.firmware)
    args += _disk_args(vm)
    return args


def _firmware_args(firmware: str) -> list[str]:
    """Return the OVMF code and vars pflash pair for UEFI, nothing for BIOS."""
    if firmware == "uefi":
        return [
            "-drive",
            f"if=pflash,format=raw,readonly=on,file={_OVMF_CODE}",
            "-drive",
            f"if=pflash,format=raw,file={_OVMF_VARS}",
        ]
    return []


def _disk_args(vm: VMSpec) -> list[str]:
    """Return the disk on AHCI or virtio, with ``snapshot=on`` so the image is never written."""
    disk = _option_value(vm.disk)
    if vm.disk_bus == "sata":
        return [
            "-drive",
            f"file={disk},if=none,id=disk0,format=qcow2,snapshot=on",
            "-device",
            "ich9-ahci,id=ahci",
            "-device",
            "ide-hd,drive=disk0,bus=ahci.0",
        ]
    return ["-drive", f"file={disk},if=virtio,format=qcow2,snapshot=on"]


def _usb_args(vm: VMSpec) -> list[str]:
    """Return the xhci bus with a tablet for a graphical display and the USB image, or nothing.

    The tablet is an absolute pointer, so a VNC click lands under the cursor;
    the raw USB image is opened with ``snapshot=on`` like the disk.
    """
    devices: list[str] = []
    if vm.display == "graphical":
        devices += ["-device", "usb-tablet,bus=usb-bus.0"]
    if vm.usb_image is not None:
        devices += [
            "-drive",
            f"file={_option_value(vm.usb_image)},if=none,id=usbstick,format=raw,snapshot=on",
            "-device",
            "usb-storage,drive=usbstick,bus=usb-bus.0",
        ]
    if not devices:
        return []
    return ["-device", "qemu-xhci,id=usb-bus", *devices]


def _option_value(value: str) -> str:
    """Escape value for a QEMU ``key=value,...`` option, where ``,,`` is a literal comma."""
    return value.replace(",", ",,")


def _ensure_runtime_dir() -> None:
    """Create RUNTIME_DIR, clear the previous boot's lease and console record, share it with qemu.

    The directory stays root's, mode 0770 with the qemu user's group, so QEMU
    can create its QMP socket there; the mode is set before the group changes.
    """
    os.makedirs(RUNTIME_DIR, exist_ok=True)
    for stale in (LEASES_PATH, console.CONSOLE_RECORD_PATH):
        with contextlib.suppress(FileNotFoundError):
            os.remove(stale)
    os.chmod(RUNTIME_DIR, 0o770)  # noqa: S103 -- root and the qemu group only, for QMP's socket
    os.chown(RUNTIME_DIR, -1, _qemu_ids()[1])


def _prepare_ovmf_vars() -> None:
    """Copy the pristine UEFI variable store for this boot, owned by the qemu user.

    A previous boot's copy belongs to the qemu user, so it is unlinked rather
    than overwritten, which would need DAC_OVERRIDE.
    """
    with contextlib.suppress(FileNotFoundError):
        os.remove(_OVMF_VARS)
    shutil.copyfile(_OVMF_VARS_TEMPLATE, _OVMF_VARS)
    _chown_to_qemu_user(_OVMF_VARS)


def _prepare_kvm_access() -> None:
    """Give the KVM device to the qemu user alone, whatever group the host gave it.

    The mode is set first: once the qemu user owns it, a chmod would need FOWNER.
    """
    os.chmod(_KVM_DEVICE, 0o600)
    _chown_to_qemu_user(_KVM_DEVICE)


def _drop_privileges() -> None:
    """Become the qemu user for good: groups, then gid, then uid, which also clears capabilities.

    Raises:
        RuntimeError: if the image has no qemu user.
        OSError: if a step is refused.
    """
    uid, gid = _qemu_ids()
    os.setgroups([])
    os.setgid(gid)
    os.setuid(uid)


def _chown_to_qemu_user(path: str) -> None:
    """Give path to the qemu user and its group."""
    uid, gid = _qemu_ids()
    os.chown(path, uid, gid)


def _qemu_ids() -> tuple[int, int]:
    """Return the qemu user's uid and primary gid.

    Raises:
        RuntimeError: if the image has no such user.
    """
    try:
        entry = pwd.getpwnam(_QEMU_USER)
    except KeyError as error:
        raise RuntimeError(f"the {_QEMU_USER!r} user is missing from the image") from error
    return entry.pw_uid, entry.pw_gid


def _run(command: tuple[str, ...]) -> None:
    """Run a setup command to completion, raising CalledProcessError if it fails."""
    subprocess.run(list(command), check=True)  # noqa: S603 -- list argv from plan, no shell
