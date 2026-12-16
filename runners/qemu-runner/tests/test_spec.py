"""Tests for the VM spec: parsing, defaults, and every validation rule."""

from __future__ import annotations

import json
from pathlib import Path
from typing import Any

import pytest

from conftest import iface_json, vm_json
from qemu_runner import spec


def test_load_parses_every_field() -> None:
    """A full spec parses into typed values, interfaces included."""
    payload = vm_json(
        ready={"port": 22},
        usb_image="/vm/usb/stick.img",
        dns="10.31.0.53",
        interfaces=[iface_json(1, gateway="10.10.0.1"), iface_json(2)],
    )
    assert spec.load(json.dumps(payload)) == spec.VMSpec(
        name="box",
        disk="/vm/box.qcow2",
        cpu=2,
        memory_mib=512,
        firmware="bios",
        nic="virtio",
        boot="disk",
        disk_bus="virtio",
        display="serial",
        accel="kvm",
        arch="x86_64",
        cpu_model="host",
        ready=spec.Ready(port=22),
        interfaces=(
            spec.Interface(
                "eth1", "10.10.0.5/24", "52:54:00:12:34:01", "10.10.0.254/24", "10.10.0.1"
            ),
            spec.Interface("eth2", "10.20.0.5/24", "52:54:00:12:34:02", "10.20.0.254/24"),
        ),
        usb_image="/vm/usb/stick.img",
        kernel_args=None,
        dns="10.31.0.53",
        initrd=None,
    )


@pytest.mark.parametrize(
    ("overrides", "field", "value"),
    [
        pytest.param({"boot": "kernel"}, "boot", "kernel", id="kernel boot"),
        pytest.param({"disk_bus": "sata"}, "disk_bus", "sata", id="sata disk"),
        pytest.param({"display": "graphical"}, "display", "graphical", id="graphical display"),
        pytest.param({"accel": "emulated"}, "accel", "emulated", id="emulated"),
        pytest.param({"arch": "i386"}, "arch", "i386", id="i386"),
        pytest.param(
            {"cpu_model": "qemu32,+nx,+pae"}, "cpu_model", "qemu32,+nx,+pae", id="cpu flags"
        ),
        pytest.param(
            {"cpu_model": "Skylake-Client-v4,-hle,kvm=off"},
            "cpu_model",
            "Skylake-Client-v4,-hle,kvm=off",
            id="cpu properties",
        ),
        pytest.param(
            {"boot": "kernel", "kernel_args": "--console=/dev/com1"},
            "kernel_args",
            "--console=/dev/com1",
            id="kernel args",
        ),
        pytest.param({"kernel_args": None}, "kernel_args", None, id="null kernel args"),
        pytest.param(
            {"boot": "kernel", "initrd": "/vm/initrd/initramfs.cpio.gz"},
            "initrd",
            "/vm/initrd/initramfs.cpio.gz",
            id="initrd",
        ),
        pytest.param({"boot": "kernel", "initrd": None}, "initrd", None, id="null initrd"),
        pytest.param({"boot": "kernel"}, "initrd", None, id="absent initrd"),
    ],
)
def test_load_reads_every_launch_trait(
    overrides: dict[str, object], field: str, value: object
) -> None:
    """Each launch trait value the backend writes parses into its field."""
    assert getattr(spec.load(json.dumps(vm_json(**overrides))), field) == value


@pytest.mark.parametrize(
    "overrides",
    [pytest.param({}, id="absent"), pytest.param({"usb_image": None, "dns": None}, id="null")],
)
def test_load_defaults_optional_fields(overrides: dict[str, object]) -> None:
    """Absent or null ready, usb_image, dns and gateway give port 0 and None."""
    vm = spec.load(json.dumps(vm_json(**overrides)))
    assert vm.ready.port == 0
    assert vm.usb_image is None
    assert vm.dns is None
    assert vm.interfaces[0].gateway is None


def _with_iface(**overrides: object) -> dict[str, Any]:
    """Return a spec whose only interface carries overrides."""
    return vm_json(interfaces=[iface_json(1, **overrides)])


def _without(key: str) -> dict[str, Any]:
    """Return a spec without key."""
    payload = vm_json()
    del payload[key]
    return payload


def _without_mac() -> dict[str, Any]:
    """Return a spec whose only interface has no MAC."""
    iface = iface_json(1)
    del iface["mac"]
    return vm_json(interfaces=[iface])


@pytest.mark.parametrize(
    "payload",
    [
        pytest.param(vm_json(name=""), id="empty name"),
        pytest.param(vm_json(boot="pxe"), id="unknown boot"),
        pytest.param(vm_json(disk_bus="ide"), id="unknown disk bus"),
        pytest.param(vm_json(display="spice"), id="unknown display"),
        pytest.param(vm_json(accel="hvf"), id="unknown accel"),
        pytest.param(vm_json(arch="aarch64"), id="unknown arch"),
        pytest.param(_without("boot"), id="missing boot"),
        pytest.param(_without("disk_bus"), id="missing disk bus"),
        pytest.param(_without("display"), id="missing display"),
        pytest.param(_without("accel"), id="missing accel"),
        pytest.param(_without("arch"), id="missing arch"),
        pytest.param(_without("cpu_model"), id="missing cpu model"),
        pytest.param(vm_json(cpu_model="host -machine"), id="cpu model with a space"),
        pytest.param(vm_json(cpu_model="host;reboot"), id="cpu model with shell syntax"),
        pytest.param(vm_json(cpu_model="host,,x"), id="cpu model with an empty property"),
        pytest.param(vm_json(cpu_model="host,"), id="cpu model with a trailing comma"),
        pytest.param(vm_json(cpu_model="-machine"), id="cpu model starting with a dash"),
        pytest.param(vm_json(cpu_model="host,+a=b"), id="cpu model flag with a value"),
        pytest.param(vm_json(cpu_model="help"), id="cpu model help"),
        pytest.param(vm_json(cpu_model="a" * 257), id="cpu model too long"),
        pytest.param(vm_json(kernel_args="quiet"), id="kernel args on a disk boot"),
        pytest.param(vm_json(boot="kernel", kernel_args=""), id="empty kernel args"),
        pytest.param(vm_json(boot="kernel", kernel_args="a\tb"), id="kernel args with a tab"),
        pytest.param(vm_json(boot="kernel", kernel_args="caf\u00e9"), id="kernel args not ascii"),
        pytest.param(vm_json(boot="kernel", kernel_args="a" * 2049), id="kernel args too long"),
        pytest.param(vm_json(boot="kernel", disk_bus="sata"), id="sata disk on a kernel boot"),
        pytest.param(vm_json(disk=""), id="empty disk"),
        pytest.param(vm_json(disk="box.qcow2"), id="relative disk"),
        pytest.param(vm_json(disk="nbd:host:10809"), id="disk with a QEMU protocol prefix"),
        pytest.param(vm_json(cpu=0), id="zero cpu"),
        pytest.param(vm_json(cpu=True), id="boolean cpu"),
        pytest.param(vm_json(memory_mib=-1), id="negative memory"),
        pytest.param(vm_json(firmware="coreboot"), id="unknown firmware"),
        pytest.param(vm_json(nic="rtl8139"), id="unknown nic"),
        pytest.param(vm_json(ready={"port": 65536}), id="port above range"),
        pytest.param(vm_json(ready={"port": -1}), id="negative port"),
        pytest.param(vm_json(ready={"port": "22"}), id="string port"),
        pytest.param(vm_json(ready={"port": True}), id="boolean port"),
        pytest.param(vm_json(ready=[]), id="ready not an object"),
        pytest.param(vm_json(initrd="/vm/initrd/initramfs.cpio.gz"), id="initrd on a disk boot"),
        pytest.param(vm_json(boot="kernel", initrd=""), id="empty initrd"),
        pytest.param(vm_json(boot="kernel", initrd=5), id="initrd not a string"),
        pytest.param(vm_json(boot="kernel", initrd="initramfs.cpio.gz"), id="relative initrd"),
        pytest.param(vm_json(usb_image=""), id="empty usb image"),
        pytest.param(vm_json(usb_image=5), id="usb image not a string"),
        pytest.param(vm_json(usb_image="stick.img"), id="relative usb image"),
        pytest.param(vm_json(dns="10.31.0.53/24"), id="dns with prefix"),
        pytest.param(vm_json(dns="dns1"), id="dns a name"),
        pytest.param(vm_json(dns="fd00::53"), id="dns IPv6"),
        pytest.param(vm_json(interfaces=[]), id="no interface"),
        pytest.param(vm_json(interfaces="eth1"), id="interfaces not a list"),
        pytest.param(vm_json(interfaces=["eth1"]), id="interface not an object"),
        pytest.param(
            vm_json(interfaces=[iface_json(1), iface_json(2, iface="eth1")]),
            id="duplicate iface",
        ),
        pytest.param(
            vm_json(
                interfaces=[iface_json(1, gateway="10.10.0.1"), iface_json(2, gateway="10.20.0.1")]
            ),
            id="two gateways",
        ),
        pytest.param(_with_iface(iface=""), id="empty iface"),
        pytest.param(_with_iface(iface="eth1,script=/x"), id="iface with a comma"),
        pytest.param(_with_iface(iface="../../etc"), id="iface with a slash"),
        pytest.param(_with_iface(iface="a23456789012345x"), id="iface over 15 characters"),
        pytest.param(_with_iface(iface="vmbr0"), id="iface named like a launcher bridge"),
        pytest.param(_with_iface(iface="vmtap3"), id="iface named like a launcher tap"),
        pytest.param(_with_iface(mac="52:54:00:12:34:05,romfile=/x"), id="mac with an option"),
        pytest.param(_with_iface(mac="525400123405"), id="mac without colons"),
        pytest.param(_without_mac(), id="missing mac"),
        pytest.param(_with_iface(address="10.10.0.5"), id="address without prefix"),
        pytest.param(_with_iface(address="10.10.0.5/33"), id="address bad prefix"),
        pytest.param(_with_iface(address="fd00::5/64"), id="address IPv6"),
        pytest.param(_with_iface(host_address="x/24"), id="host address not an address"),
        pytest.param(_with_iface(host_address="10.99.0.254/24"), id="host address off subnet"),
        pytest.param(_with_iface(gateway="10.33.0.1"), id="gateway off subnet"),
        pytest.param(_with_iface(gateway=7), id="gateway not a string"),
    ],
)
def test_load_rejects(payload: dict[str, Any]) -> None:
    """Every rule refuses its bad input with a SpecError."""
    with pytest.raises(spec.SpecError):
        spec.load(json.dumps(payload))


@pytest.mark.parametrize(
    "text", [pytest.param("not json {", id="not JSON"), pytest.param("[1, 2]", id="not an object")]
)
def test_load_rejects_malformed_json(text: str) -> None:
    """Text that is not a JSON object is a SpecError."""
    with pytest.raises(spec.SpecError):
        spec.load(text)


@pytest.mark.parametrize("iface", ["eth1", "ens3.100", "a23456789012345", "vmbr", "br-lan_0"])
def test_load_accepts_interface_names(iface: str) -> None:
    """Names of the backend's grammar up to 15 characters pass, unless the launcher owns them."""
    vm = spec.load(json.dumps(_with_iface(iface=iface)))
    assert vm.interfaces[0].iface == iface


def test_load_file_reads_a_spec(tmp_path: Path) -> None:
    """load_file reads and validates a spec on disk."""
    path = tmp_path / "spec.json"
    path.write_text(json.dumps(vm_json()), encoding="utf-8")
    assert spec.load_file(str(path)).name == "box"


def test_load_file_rejects_non_utf8(tmp_path: Path) -> None:
    """A spec file that is not UTF-8 is a SpecError, not a decode error."""
    path = tmp_path / "spec.json"
    path.write_bytes(b"\xff\xfe{}")
    with pytest.raises(spec.SpecError, match="not UTF-8"):
        spec.load_file(str(path))


def test_load_file_missing_is_oserror(tmp_path: Path) -> None:
    """A missing file raises OSError, which callers tell apart from a bad spec."""
    with pytest.raises(OSError):
        spec.load_file(str(tmp_path / "absent.json"))
