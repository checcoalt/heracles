"""Tests for the launcher: the rendered plan, the run sequence, privileges and QEMU supervision."""

from __future__ import annotations

import dataclasses
import json
import logging
import os
import pwd
import queue
import signal
import subprocess
import sys
import time
from collections.abc import Callable
from pathlib import Path
from types import FrameType, SimpleNamespace
from typing import Any

import pytest

from conftest import iface_json, make_vm, windows_vm
from qemu_runner import console, launch, spec

#: One guest of every boot path: UEFI+SATA+graphical, BIOS+SATA, BIOS+virtio, kernel on TCG, on KVM.
_GUESTS: dict[str, Callable[[], spec.VMSpec]] = {
    "graphical-sata-uefi": windows_vm,
    "sata-bios": lambda: make_vm(disk_bus="sata", disk="/vm/pfsense.qcow2", nic="e1000"),
    "virtio-bios": make_vm,
    "kernel-emulated-i386": lambda: make_vm(
        boot="kernel",
        accel="emulated",
        arch="i386",
        cpu_model="qemu32,+nx,+pae",
        cpu=1,
        disk="/vm/zephyr.elf",
        memory_mib=256,
    ),
    "kernel-kvm-i386": lambda: make_vm(
        boot="kernel",
        arch="i386",
        cpu=1,
        disk="/vm/rtems.exe",
        nic="e1000",
        memory_mib=128,
        kernel_args="--console=/dev/com1",
    ),
}

#: The launch traits each legacy kind maps to in the backend (domain/scenario,
#: ``legacyVMKinds``), with the CPU model the backend resolves.
_LEGACY_KIND_TRAITS: dict[str, dict[str, str]] = {
    "windows": {"disk_bus": "sata", "display": "graphical"},
    "linux": {},
    "vyos": {},
    "pfsense": {"disk_bus": "sata"},
    "opnsense": {},
    "mikrotik": {},
    "zephyr": {
        "boot": "kernel",
        "arch": "i386",
        "accel": "emulated",
        "cpu_model": "qemu32,+nx,+pae",
    },
    "rtems": {"boot": "kernel", "arch": "i386", "kernel_args": "--console=/dev/com1"},
}

#: The QEMU argv each legacy kind rendered before the launch traits, per firmware and USB image.
_LEGACY_ARGV: dict[str, list[str]] = json.loads(
    (Path(__file__).parent / "legacy_kind_argv.json").read_text(encoding="utf-8")
)


def _value_after(args: tuple[str, ...], flag: str) -> str:
    """Return the argument that follows flag."""
    return args[args.index(flag) + 1]


# Plan: network setup and dnsmasq


def test_setup_bridges_each_veth_with_a_tap_owned_by_the_qemu_user() -> None:
    """Interface i gets bridge vmbr<i> holding its veth and tap vmtap<i>, addressed and up."""
    vm = make_vm(interfaces=[iface_json(1), iface_json(2)])
    assert launch.plan(vm).setup[8:] == (
        ("ip", "link", "add", "vmbr1", "type", "bridge"),
        ("ip", "link", "set", "eth2", "master", "vmbr1"),
        ("ip", "tuntap", "add", "dev", "vmtap1", "mode", "tap", "user", "qemu", "group", "qemu"),
        ("ip", "link", "set", "vmtap1", "master", "vmbr1"),
        ("ip", "addr", "add", "10.20.0.254/24", "dev", "vmbr1"),
        ("ip", "link", "set", "vmbr1", "up"),
        ("ip", "link", "set", "eth2", "up"),
        ("ip", "link", "set", "vmtap1", "up"),
    )


def test_setup_link_names_fit_the_kernel_limit_for_the_longest_iface() -> None:
    """A 15-character veth name still gives bridge and tap names of at most 15 characters."""
    setup = launch.plan(make_vm(interfaces=[iface_json(1, iface="uplink-switch01")])).setup
    created = [cmd[3] for cmd in setup if cmd[1:3] == ("link", "add")]
    created += [cmd[4] for cmd in setup if cmd[1:3] == ("tuntap", "add")]
    assert created == ["vmbr0", "vmtap0"]
    assert all(len(name) <= 15 for name in created)


def test_dnsmasq_serves_dhcp_only_with_one_reservation_per_bridge() -> None:
    """Dnsmasq has DNS off, the pinned lease file, and a single-address range per bridge."""
    args = launch.plan(make_vm(interfaces=[iface_json(1), iface_json(2)])).dnsmasq
    assert args[:11] == (
        "dnsmasq",
        "--port=0",
        "--bind-interfaces",
        "--except-interface=lo",
        "--no-resolv",
        "--no-hosts",
        "--dhcp-authoritative",
        "--dhcp-ignore=tag:!known",
        f"--dhcp-leasefile={launch.LEASES_PATH}",
        "--log-dhcp",
        "--log-facility=-",
    )
    assert args[11:] == (
        "--interface=vmbr0",
        "--dhcp-range=set:vmbr0,10.10.0.5,10.10.0.5,255.255.255.0,1h",
        "--dhcp-host=52:54:00:12:34:01,10.10.0.5",
        "--dhcp-option=tag:vmbr0,3",
        "--interface=vmbr1",
        "--dhcp-range=set:vmbr1,10.20.0.5,10.20.0.5,255.255.255.0,1h",
        "--dhcp-host=52:54:00:12:34:02,10.20.0.5",
        "--dhcp-option=tag:vmbr1,3",
    )


def test_dnsmasq_ignores_every_host_but_the_guest_so_it_never_naks_the_link_peer() -> None:
    """Only a --dhcp-host MAC is answered: authoritative dnsmasq NAKs anyone else's REQUEST."""
    args = launch.plan(make_vm()).dnsmasq
    assert "--dhcp-ignore=tag:!known" in args
    assert args.index("--dhcp-ignore=tag:!known") < args.index("--interface=vmbr0")


def test_dnsmasq_hands_out_gateway_on_its_interface_and_resolver_on_all() -> None:
    """Option 3 carries the gateway only where it was set; option 6 appears once."""
    vm = make_vm(dns="10.31.0.53", interfaces=[iface_json(1), iface_json(2, gateway="10.20.0.1")])
    args = launch.plan(vm).dnsmasq
    assert [a for a in args if a.startswith("--dhcp-option=")] == [
        "--dhcp-option=6,10.31.0.53",
        "--dhcp-option=tag:vmbr0,3",
        "--dhcp-option=tag:vmbr1,3,10.20.0.1",
    ]


# Plan: QEMU command line


@pytest.mark.parametrize("guest", list(_GUESTS))
def test_qemu_common_arguments_for_every_guest(guest: str) -> None:
    """Every guest starts with -nodefaults and the sandbox and ends with rng, serial, VNC, QMP."""
    args = launch.plan(_GUESTS[guest]()).qemu
    assert args[1:4] == ("-nodefaults", "-sandbox", launch._SANDBOX)
    assert args[-10:] == (
        "-device",
        "virtio-rng-pci",
        "-display",
        "none",
        "-serial",
        "pty",
        "-vnc",
        "127.0.0.1:0",
        "-qmp",
        f"unix:{launch.QMP_SOCK_PATH},server=on,wait=off",
    )
    assert not any("filter-dump" in a for a in args)  # capture happens host-side


@pytest.mark.parametrize(
    ("guest", "binary", "platform"),
    [
        (
            "graphical-sata-uefi",
            "qemu-system-x86_64",
            ["-enable-kvm", "-cpu", "host", "-smp", "2", "-m", "512"],
        ),
        (
            "virtio-bios",
            "qemu-system-x86_64",
            ["-enable-kvm", "-cpu", "host", "-smp", "2", "-m", "512"],
        ),
        (
            "kernel-emulated-i386",
            "qemu-system-i386",
            ["-cpu", "qemu32,+nx,+pae", "-machine", "q35", "-m", "256", "-no-reboot"],
        ),
        (
            "kernel-kvm-i386",
            "qemu-system-i386",
            ["-enable-kvm", "-cpu", "host", "-machine", "q35", "-m", "128", "-no-reboot"],
        ),
    ],
)
def test_qemu_binary_and_platform_by_guest(guest: str, binary: str, platform: list[str]) -> None:
    """The arch picks the binary, accel adds -enable-kvm, a disk boot adds -smp, a kernel q35."""
    args = launch.plan(_GUESTS[guest]()).qemu
    assert args[0] == binary
    assert list(args[4 : 4 + len(platform)]) == platform


@pytest.mark.parametrize(
    ("overrides", "binary", "platform"),
    [
        pytest.param(
            {"accel": "emulated", "cpu_model": "qemu64"},
            "qemu-system-x86_64",
            ["-cpu", "qemu64", "-smp", "2", "-m", "512", "-drive"],
            id="emulated disk boot",
        ),
        pytest.param(
            {"arch": "i386"},
            "qemu-system-i386",
            ["-enable-kvm", "-cpu", "host", "-smp", "2", "-m", "512", "-drive"],
            id="i386 disk boot",
        ),
        pytest.param(
            {"boot": "kernel", "cpu": 4, "disk": "/vm/k.elf"},
            "qemu-system-x86_64",
            ["-enable-kvm", "-cpu", "host", "-machine", "q35", "-smp", "4", "-m", "512"],
            id="x86_64 kernel boot on four cores",
        ),
        pytest.param(
            {"cpu_model": "Skylake-Client,-hle"},
            "qemu-system-x86_64",
            ["-enable-kvm", "-cpu", "Skylake-Client,-hle", "-smp", "2"],
            id="explicit cpu model",
        ),
    ],
)
def test_qemu_traits_combine_freely(
    overrides: dict[str, object], binary: str, platform: list[str]
) -> None:
    """Each trait shapes its own arguments, whatever the others are."""
    args = launch.plan(make_vm(**overrides)).qemu
    assert args[0] == binary
    assert list(args[4 : 4 + len(platform)]) == platform


@pytest.mark.parametrize(
    ("guest", "kernel", "append"),
    [
        ("kernel-emulated-i386", "/vm/zephyr.elf", None),
        ("kernel-kvm-i386", "/vm/rtems.exe", "--console=/dev/com1"),
    ],
)
def test_qemu_kernel_boot_loads_the_image_without_disk_or_firmware(
    guest: str, kernel: str, append: str | None
) -> None:
    """A kernel boot loads its image with -kernel; -append only carries declared kernel_args."""
    args = launch.plan(_GUESTS[guest]()).qemu
    assert _value_after(args, "-kernel") == kernel
    assert "-drive" not in args
    assert ("-append" in args) == (append is not None)
    if append is not None:
        assert _value_after(args, "-append") == append


@pytest.mark.parametrize(
    ("initrd", "tail"),
    [
        pytest.param(
            None, ["-kernel", "/vm/rtems.exe", "-append", "--console=/dev/com1"], id="none"
        ),
        pytest.param(
            "/vm/initrd/initramfs,v2.cpio.gz",
            [
                "-kernel",
                "/vm/rtems.exe",
                "-append",
                "--console=/dev/com1",
                "-initrd",
                "/vm/initrd/initramfs,v2.cpio.gz",
            ],
            id="named, path as it is",
        ),
    ],
)
def test_qemu_kernel_boot_passes_the_initrd(initrd: str | None, tail: list[str]) -> None:
    """A kernel boot passes its initrd after the kernel and its arguments, and none without one."""
    vm = dataclasses.replace(_GUESTS["kernel-kvm-i386"](), initrd=initrd)
    args = list(launch.plan(vm).qemu)
    start = args.index("-kernel")
    assert args[start : start + len(tail)] == tail
    assert ("-initrd" in args) == (initrd is not None)


@pytest.mark.parametrize(
    ("guest", "disk_args"),
    [
        (
            "graphical-sata-uefi",
            [
                "-drive",
                f"if=pflash,format=raw,readonly=on,file={launch._OVMF_CODE}",
                "-drive",
                f"if=pflash,format=raw,file={launch._OVMF_VARS}",
                "-drive",
                "file=/vm/win10.qcow2,if=none,id=disk0,format=qcow2,snapshot=on",
                "-device",
                "ich9-ahci,id=ahci",
                "-device",
                "ide-hd,drive=disk0,bus=ahci.0",
            ],
        ),
        (
            "sata-bios",
            [
                "-drive",
                "file=/vm/pfsense.qcow2,if=none,id=disk0,format=qcow2,snapshot=on",
                "-device",
                "ich9-ahci,id=ahci",
                "-device",
                "ide-hd,drive=disk0,bus=ahci.0",
            ],
        ),
        ("virtio-bios", ["-drive", "file=/vm/box.qcow2,if=virtio,format=qcow2,snapshot=on"]),
    ],
)
def test_qemu_disk_boot_attaches_firmware_and_disk(guest: str, disk_args: list[str]) -> None:
    """UEFI adds the OVMF pair; disk_bus picks AHCI or virtio; always snapshot=on."""
    args = launch.plan(_GUESTS[guest]()).qemu
    start = 4 + 7  # after the binary, -nodefaults, the sandbox and the platform arguments
    assert list(args[start : start + len(disk_args)]) == disk_args


@pytest.mark.parametrize(
    ("guest", "usb_image", "usb_args"),
    [
        (
            "graphical-sata-uefi",
            None,
            ["-device", "qemu-xhci,id=usb-bus", "-device", "usb-tablet,bus=usb-bus.0"],
        ),
        (
            "graphical-sata-uefi",
            "/vm/usb/stick.img",
            [
                "-device",
                "qemu-xhci,id=usb-bus",
                "-device",
                "usb-tablet,bus=usb-bus.0",
                "-drive",
                "file=/vm/usb/stick.img,if=none,id=usbstick,format=raw,snapshot=on",
                "-device",
                "usb-storage,drive=usbstick,bus=usb-bus.0",
            ],
        ),
        (
            "virtio-bios",
            "/vm/usb/stick.img",
            [
                "-device",
                "qemu-xhci,id=usb-bus",
                "-drive",
                "file=/vm/usb/stick.img,if=none,id=usbstick,format=raw,snapshot=on",
                "-device",
                "usb-storage,drive=usbstick,bus=usb-bus.0",
            ],
        ),
        ("virtio-bios", None, []),
    ],
)
def test_qemu_usb_bus_only_for_a_tablet_or_an_image(
    guest: str, usb_image: str | None, usb_args: list[str]
) -> None:
    """A graphical display gets a tablet, an image usb-storage; neither means no USB bus."""
    vm = dataclasses.replace(_GUESTS[guest](), usb_image=usb_image)
    args = launch.plan(vm).qemu
    netdev = args.index("-netdev")
    assert list(args[netdev - len(usb_args) : netdev]) == usb_args
    assert ("qemu-xhci,id=usb-bus" in args) == bool(usb_args)


@pytest.mark.parametrize("guest", list(_GUESTS))
def test_qemu_vga_only_for_a_graphical_display(guest: str) -> None:
    """-nodefaults drops the default VGA: only a graphical display gets one back."""
    vm = _GUESTS[guest]()
    assert ("VGA" in launch.plan(vm).qemu) == (vm.display == "graphical")


def test_legacy_kind_table_covers_every_golden_argv() -> None:
    """The golden file holds every legacy kind, both firmwares, with and without a USB image."""
    assert sorted(_LEGACY_ARGV) == sorted(
        f"{kind}-{firmware}-{usb}"
        for kind in _LEGACY_KIND_TRAITS
        for firmware in ("bios", "uefi")
        for usb in ("usb", "nousb")
    )


@pytest.mark.parametrize("case", sorted(_LEGACY_ARGV))
def test_qemu_argv_of_each_legacy_kind_is_unchanged(case: str) -> None:
    """A legacy kind's traits render byte for byte the argv the kind rendered before them."""
    kind, firmware, usb = case.split("-")
    overrides: dict[str, object] = {
        "firmware": firmware,
        "cpu": 1 if kind in ("zephyr", "rtems") else 2,
        "interfaces": [iface_json(1), iface_json(2)],
        **_LEGACY_KIND_TRAITS[kind],
    }
    if usb == "usb":
        overrides["usb_image"] = "/vm/usb/stick.img"
    assert list(launch.plan(make_vm(**overrides)).qemu) == _LEGACY_ARGV[case]


@pytest.mark.parametrize(("nic", "device"), [("virtio", "virtio-net-pci"), ("e1000", "e1000")])
def test_qemu_one_nic_per_interface_on_its_tap(nic: str, device: str) -> None:
    """Interface i is netdev n<i> on tap vmtap<i>, with the spec's MAC and NIC model."""
    args = launch.plan(make_vm(nic=nic, interfaces=[iface_json(1), iface_json(2)])).qemu
    netdevs = [args[i + 1] for i, a in enumerate(args) if a == "-netdev"]
    assert netdevs == [
        "tap,id=n0,ifname=vmtap0,script=no,downscript=no",
        "tap,id=n1,ifname=vmtap1,script=no,downscript=no",
    ]
    assert f"{device},netdev=n0,mac=52:54:00:12:34:01" in args
    assert f"{device},netdev=n1,mac=52:54:00:12:34:02" in args


def test_qemu_drive_file_names_escape_commas() -> None:
    """A comma in a file name stays in the name instead of adding a -drive option."""
    args = launch.plan(
        windows_vm(disk="/vm/a,file.locking=off.qcow2", usb_image="/vm/usb/c,d.img")
    ).qemu
    assert "file=/vm/a,,file.locking=off.qcow2,if=none,id=disk0,format=qcow2,snapshot=on" in args
    assert "file=/vm/usb/c,,d.img,if=none,id=usbstick,format=raw,snapshot=on" in args


# Run sequence


def _record_run(monkeypatch: pytest.MonkeyPatch) -> list[object]:
    """Replace every host step of run with a recorder and return the recorded calls."""
    calls: list[object] = []
    monkeypatch.setattr(launch, "_exit_on_stop_signals", lambda: calls.append("signals"))
    monkeypatch.setattr(launch, "_ensure_runtime_dir", lambda: calls.append("runtime dir"))
    monkeypatch.setattr(launch, "_wait_for_iface", lambda iface: calls.append(("wait", iface)))
    monkeypatch.setattr(launch, "_run", lambda command: calls.append(command[0]))
    monkeypatch.setattr(launch, "_prepare_ovmf_vars", lambda: calls.append("ovmf"))
    monkeypatch.setattr(launch, "_prepare_kvm_access", lambda: calls.append("kvm"))
    monkeypatch.setattr(launch, "_run_qemu", lambda argv: calls.append(argv[0]))
    return calls


def test_run_clears_state_and_handles_stop_before_anything_else(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """Stop signals and the previous boot's state are handled before the veth wait."""
    calls = _record_run(monkeypatch)
    launch.run(windows_vm())
    assert calls == [
        "signals",
        "runtime dir",
        ("wait", "eth1"),
        *["ip"] * 8,
        "ovmf",
        "kvm",
        "dnsmasq",
        "qemu-system-x86_64",
    ]


def test_run_skips_the_uefi_vars_for_bios(monkeypatch: pytest.MonkeyPatch) -> None:
    """A BIOS guest gets no OVMF variable store."""
    calls = _record_run(monkeypatch)
    launch.run(make_vm())
    assert "ovmf" not in calls


def test_wait_for_iface_polls_until_the_veth_appears(monkeypatch: pytest.MonkeyPatch) -> None:
    """It checks /sys/class/net/<iface> and sleeps between checks until it exists."""
    checks: list[str] = []

    def exists(path: str) -> bool:
        checks.append(path)
        return len(checks) == 3

    monkeypatch.setattr(os.path, "exists", exists)
    slept: list[float] = []
    monkeypatch.setattr(time, "sleep", slept.append)
    launch._wait_for_iface("eth1")
    assert checks == ["/sys/class/net/eth1"] * 3
    assert slept == [launch._IFACE_WAIT_POLL_S] * 2


def test_wait_for_iface_gives_up_after_the_timeout(monkeypatch: pytest.MonkeyPatch) -> None:
    """A veth that never appears raises RuntimeError naming it."""
    clock = [0.0]
    monkeypatch.setattr(os.path, "exists", lambda path: False)
    monkeypatch.setattr(time, "monotonic", lambda: clock[0])
    monkeypatch.setattr(time, "sleep", lambda s: clock.__setitem__(0, clock[0] + 31.0))
    with pytest.raises(RuntimeError, match="'eth1'"):
        launch._wait_for_iface("eth1")


def test_run_command_raises_on_failure() -> None:
    """_run returns for a zero exit and raises CalledProcessError otherwise."""
    launch._run(("true",))
    with pytest.raises(subprocess.CalledProcessError):
        launch._run(("false",))


# Host preparation and privileges


def _record_ownership(monkeypatch: pytest.MonkeyPatch) -> list[tuple[object, ...]]:
    """Resolve the qemu user to 1000:1001 and record chmod and chown calls in order."""
    monkeypatch.setattr(pwd, "getpwnam", lambda name: SimpleNamespace(pw_uid=1000, pw_gid=1001))
    calls: list[tuple[object, ...]] = []
    monkeypatch.setattr(os, "chmod", lambda path, mode: calls.append(("chmod", str(path), mode)))
    monkeypatch.setattr(os, "chown", lambda path, u, g: calls.append(("chown", str(path), u, g)))
    return calls


def test_ensure_runtime_dir_clears_stale_state_and_shares_the_group(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """It removes the old lease and console record, then sets 0770 before the qemu group."""
    runtime = tmp_path / "run"
    runtime.mkdir()
    leases, record = runtime / "dnsmasq.leases", runtime / "console.path"
    leases.write_text("1 52:54:00:12:34:01 10.10.0.5 * *\n", encoding="ascii")
    record.write_text("/run/qemu-runner/console.sock\n", encoding="ascii")
    monkeypatch.setattr(launch, "RUNTIME_DIR", str(runtime))
    monkeypatch.setattr(launch, "LEASES_PATH", str(leases))
    monkeypatch.setattr(console, "CONSOLE_RECORD_PATH", str(record))
    calls = _record_ownership(monkeypatch)
    launch._ensure_runtime_dir()
    assert not leases.exists()
    assert not record.exists()
    assert calls == [("chmod", str(runtime), 0o770), ("chown", str(runtime), -1, 1001)]


def test_ensure_runtime_dir_creates_a_missing_directory(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """A first boot creates the runtime directory."""
    runtime = tmp_path / "run"
    monkeypatch.setattr(launch, "RUNTIME_DIR", str(runtime))
    monkeypatch.setattr(launch, "LEASES_PATH", str(runtime / "dnsmasq.leases"))
    monkeypatch.setattr(console, "CONSOLE_RECORD_PATH", str(runtime / "console.path"))
    _record_ownership(monkeypatch)
    launch._ensure_runtime_dir()
    assert runtime.is_dir()


@pytest.mark.parametrize("previous", [None, b"previous boot"], ids=["first boot", "restart"])
def test_prepare_ovmf_vars_copies_a_fresh_store_for_the_qemu_user(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path, previous: bytes | None
) -> None:
    """The pristine store replaces any previous copy by unlink, then goes to the qemu user."""
    template, target = tmp_path / "OVMF_VARS.fd", tmp_path / "vars.fd"
    template.write_bytes(b"pristine")
    if previous is not None:
        target.write_bytes(previous)
        target.chmod(0o400)  # not writable, as the qemu user's copy is to root here
    monkeypatch.setattr(launch, "_OVMF_VARS_TEMPLATE", str(template))
    monkeypatch.setattr(launch, "_OVMF_VARS", str(target))
    calls = _record_ownership(monkeypatch)
    launch._prepare_ovmf_vars()
    assert target.read_bytes() == b"pristine"
    assert calls == [("chown", str(target), 1000, 1001)]


def test_prepare_kvm_access_sets_the_mode_before_the_owner(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """/dev/kvm becomes 0600 while root owns it, then the qemu user's."""
    calls = _record_ownership(monkeypatch)
    launch._prepare_kvm_access()
    assert calls == [("chmod", "/dev/kvm", 0o600), ("chown", "/dev/kvm", 1000, 1001)]


def test_drop_privileges_clears_groups_then_gid_then_uid(monkeypatch: pytest.MonkeyPatch) -> None:
    """The only order that works: the uid goes last."""
    monkeypatch.setattr(pwd, "getpwnam", lambda name: SimpleNamespace(pw_uid=1000, pw_gid=1001))
    calls: list[tuple[str, object]] = []
    monkeypatch.setattr(os, "setgroups", lambda groups: calls.append(("setgroups", groups)))
    monkeypatch.setattr(os, "setgid", lambda gid: calls.append(("setgid", gid)))
    monkeypatch.setattr(os, "setuid", lambda uid: calls.append(("setuid", uid)))
    launch._drop_privileges()
    assert calls == [("setgroups", []), ("setgid", 1001), ("setuid", 1000)]


@pytest.mark.parametrize(
    "step",
    [launch._drop_privileges, lambda: launch._chown_to_qemu_user("/x")],
    ids=["drop privileges", "chown"],
)
def test_missing_qemu_user_is_a_runtime_error(
    monkeypatch: pytest.MonkeyPatch, step: Callable[[], None]
) -> None:
    """Without the qemu user nothing changes and the error names the user."""

    def missing(name: str) -> SimpleNamespace:
        raise KeyError(name)

    monkeypatch.setattr(pwd, "getpwnam", missing)
    changed: list[str] = []
    monkeypatch.setattr(os, "setgroups", lambda groups: changed.append("setgroups"))
    monkeypatch.setattr(os, "chown", lambda *a: changed.append("chown"))
    with pytest.raises(RuntimeError, match="'qemu' user is missing"):
        step()
    assert changed == []


# QEMU supervision


def _popen(script: str) -> subprocess.Popen[str]:
    """Start a Python child printing like QEMU, with the launcher's pipe settings."""
    return subprocess.Popen(
        [sys.executable, "-c", script],
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        encoding="utf-8",
        errors="replace",
    )


_ANNOUNCE = "char device redirected to /dev/pts/4 (label serial0)"


def test_relay_output_announces_the_pty_and_logs_every_line(
    caplog: pytest.LogCaptureFixture,
) -> None:
    """Every QEMU line is logged as component qemu, before and after the announcement."""
    script = (
        "import time; print('early warning', flush=True);"
        f"print({_ANNOUNCE!r}, flush=True); time.sleep(0.2);"
        "[print(f'late {i}', flush=True) for i in range(3)]"
    )
    caplog.set_level(logging.INFO, logger="qemu_runner")
    process = _popen(script)
    assert launch._await_console_pty(launch._relay_output(process)) == "/dev/pts/4"
    process.wait()
    _wait_until(lambda: len(caplog.records) == 5)
    assert [r.getMessage() for r in caplog.records] == [
        "early warning",
        _ANNOUNCE,
        "late 0",
        "late 1",
        "late 2",
    ]
    assert {getattr(r, "component", None) for r in caplog.records} == {"qemu"}


def test_relay_output_needs_the_stdout_pipe() -> None:
    """A process whose output is not a pipe cannot announce its console: refused."""
    process = subprocess.Popen([sys.executable, "-c", "pass"], text=True)
    process.wait(timeout=5)
    with pytest.raises(RuntimeError, match="not a pipe"):
        launch._relay_output(process)


def test_relay_output_survives_bytes_that_are_not_utf8() -> None:
    """An undecodable byte is replaced, and the announcement after it still arrives."""
    script = (
        "import sys; sys.stdout.buffer.write(b'\\xff bad\\n'); sys.stdout.flush();"
        f"print({_ANNOUNCE!r}, flush=True)"
    )
    process = _popen(script)
    assert launch._await_console_pty(launch._relay_output(process)) == "/dev/pts/4"
    process.wait()


def test_await_console_pty_fails_when_qemu_exits_silently() -> None:
    """EOF before the announcement is a RuntimeError."""
    process = _popen("print('no console here')")
    with pytest.raises(RuntimeError, match="exited before"):
        launch._await_console_pty(launch._relay_output(process))
    process.wait()


def test_await_console_pty_times_out(monkeypatch: pytest.MonkeyPatch) -> None:
    """A QEMU that never announces is a RuntimeError after the timeout, not a hang."""
    monkeypatch.setattr(launch, "_PTY_ANNOUNCE_TIMEOUT_S", 0.05)
    with pytest.raises(RuntimeError, match="in time"):
        launch._await_console_pty(queue.Queue())


@pytest.mark.parametrize(("returncode", "status"), [(0, 0), (3, 3), (-9, 137), (-15, 143)])
def test_exit_status_maps_a_kill_to_128_plus_the_signal(returncode: int, status: int) -> None:
    """A normal exit keeps its code; a signal kill becomes 128 plus the signal, as a shell shows."""
    assert launch._exit_status(returncode) == status


class _FakeQemu:
    """A stand-in for QEMU's Popen: a pid, a scripted exit code, a record of terminate."""

    pid = 4242
    stdout = None

    def __init__(self, returncode: int = 0) -> None:
        self.returncode = returncode
        self.terminated = False
        self.signals: list[int] = []

    def wait(self) -> int:
        return self.returncode

    def terminate(self) -> None:
        self.terminated = True

    def send_signal(self, signum: int) -> None:
        self.signals.append(signum)


def _stub_qemu(
    monkeypatch: pytest.MonkeyPatch,
    process: _FakeQemu,
    *,
    console_error: BaseException | None = None,
) -> list[str]:
    """Replace the privilege drop, Popen and console with stubs; return the steps taken."""
    steps: list[str] = []
    monkeypatch.setattr(launch, "_drop_privileges", lambda: steps.append("drop"))

    def popen(*args: object, **kwargs: object) -> _FakeQemu:
        steps.append("popen")
        return process

    def open_console(pty_path: str) -> tuple[object, int]:
        if console_error is not None:
            raise console_error
        steps.append(f"console {pty_path}")
        return object(), 9

    monkeypatch.setattr(subprocess, "Popen", popen)
    monkeypatch.setattr(launch, "_relay_output", lambda p: queue.Queue())
    monkeypatch.setattr(launch, "_await_console_pty", lambda announced: "/dev/pts/9")
    monkeypatch.setattr(console, "open_console", open_console)
    monkeypatch.setattr(console, "serve", lambda server, fd: steps.append("serve"))
    monkeypatch.setattr(console, "publish", lambda: steps.append("publish"))
    return steps


@pytest.mark.usefixtures("restore_signals")
@pytest.mark.parametrize(("returncode", "status"), [(0, 0), (1, 1), (-9, 137)])
def test_run_qemu_serves_the_console_and_exits_with_qemu_status(
    monkeypatch: pytest.MonkeyPatch, returncode: int, status: int
) -> None:
    """The launcher drops privileges, then serves and publishes the console, then exits as QEMU."""
    process = _FakeQemu(returncode)
    steps = _stub_qemu(monkeypatch, process)
    with pytest.raises(SystemExit) as raised:
        launch._run_qemu(("qemu-system-x86_64",))
    assert raised.value.code == status
    _wait_until(lambda: "serve" in steps)
    assert steps[:3] == ["drop", "popen", "console /dev/pts/9"]
    assert set(steps[3:]) == {"serve", "publish"}
    _handler(signal.SIGTERM)(signal.SIGTERM, None)
    assert process.signals == [signal.SIGTERM]  # stop signals now reach QEMU


@pytest.mark.usefixtures("restore_signals")
@pytest.mark.parametrize(
    "error",
    [OSError("no console"), RuntimeError("no pty"), SystemExit(143)],
    ids=["console fails", "no announcement", "stop signal"],
)
def test_run_qemu_terminates_qemu_when_the_console_is_not_served(
    monkeypatch: pytest.MonkeyPatch, error: BaseException
) -> None:
    """Any failure or stop before the console is served terminates QEMU and publishes nothing."""
    process = _FakeQemu()
    steps = _stub_qemu(monkeypatch, process, console_error=error)
    with pytest.raises(type(error)):
        launch._run_qemu(("qemu-system-x86_64",))
    assert process.terminated
    assert "publish" not in steps


@pytest.mark.usefixtures("restore_signals")
@pytest.mark.parametrize("signum", [signal.SIGTERM, signal.SIGINT])
def test_exit_on_stop_signals_exits_with_128_plus_the_signal(signum: int) -> None:
    """Before QEMU runs, a stop signal ends the launcher, which as PID 1 would ignore it."""
    launch._exit_on_stop_signals()
    with pytest.raises(SystemExit) as raised:
        _handler(signum)(signum, None)
    assert raised.value.code == 128 + signum


def _handler(signum: int) -> Callable[[int, FrameType | None], Any]:
    """Return the Python handler installed for signum."""
    handler = signal.getsignal(signum)
    assert callable(handler)
    return handler


def _wait_until(predicate: Callable[[], bool], timeout_s: float = 2.0) -> None:
    """Poll predicate until it holds, failing the test after timeout_s."""
    deadline = time.monotonic() + timeout_s
    while not predicate():
        if time.monotonic() > deadline:
            raise AssertionError("condition never became true")
        time.sleep(0.01)
