package scenario

import (
	"strings"
	"testing"

	"heracles/backend/schema"
)

// vmScenario returns a one-node scenario whose vm block holds the base
// fields plus extra, a YAML flow fragment such as "boot: kernel".
func vmScenario(extra string) string {
	block := "disk: d.qcow2, cpu: 1, memory_mib: 256"
	if extra != "" {
		block += ", " + extra
	}
	return "nodes:\n  - name: box\n    runtime: vm\n    vm: {" + block + "}\n"
}

// parseVM parses vmScenario(extra) and returns its vm source.
func parseVM(t *testing.T, extra string) schema.VMSource {
	t.Helper()
	sc, err := Parse([]byte(vmScenario(extra)))
	if err != nil {
		t.Fatalf("Parse(%s): %v", extra, err)
	}
	return *sc.Nodes[0].VM
}

// traitsOf returns the launch traits of vm, the rest zeroed.
func traitsOf(vm schema.VMSource) schema.VMSource {
	return schema.VMSource{
		Boot: vm.Boot, Firmware: vm.Firmware, DiskBus: vm.DiskBus, Display: vm.Display, Accel: vm.Accel,
		Arch: vm.Arch, KernelArgs: vm.KernelArgs, CPUModel: vm.CPUModel,
	}
}

// defaultTraits are the launch traits of a vm block that names none.
var defaultTraits = schema.VMSource{
	Boot: schema.VMBootDisk, Firmware: schema.FirmwareBIOS, DiskBus: schema.VMDiskBusVirtio, Display: schema.VMDisplaySerial,
	Accel: schema.VMAccelKVM, Arch: schema.VMArchAMD64,
}

// with returns defaultTraits changed by set.
func with(set func(*schema.VMSource)) schema.VMSource {
	vm := defaultTraits
	set(&vm)
	return vm
}

// TestParseVMTraits checks explicit traits are kept and omitted ones take
// their defaults.
func TestParseVMTraits(t *testing.T) {
	cases := []struct {
		name, extra string
		want        schema.VMSource
	}{
		{"none", "", defaultTraits},
		{"explicit defaults", "boot: disk, firmware: bios, disk_bus: virtio, display: serial, accel: kvm, arch: x86_64", defaultTraits},
		{"uefi", "firmware: uefi", with(func(v *schema.VMSource) { v.Firmware = schema.FirmwareUEFI })},
		{"graphical sata disk", "disk_bus: sata, display: graphical", with(func(v *schema.VMSource) {
			v.DiskBus, v.Display = schema.VMDiskBusSATA, schema.VMDisplayGraphical
		})},
		{"emulated kernel", "boot: kernel, accel: emulated, arch: i386, kernel_args: console=ttyS0 quiet, cpu_model: 'qemu32,+nx,+pae'", with(func(v *schema.VMSource) {
			v.Boot, v.Accel, v.Arch = schema.VMBootKernel, schema.VMAccelEmulated, schema.VMArchI386
			v.KernelArgs, v.CPUModel = "console=ttyS0 quiet", "qemu32,+nx,+pae"
		})},
		{"cpu model with properties", "cpu_model: 'Skylake-Client-v4,-hle,kvm=off'", with(func(v *schema.VMSource) {
			v.CPUModel = "Skylake-Client-v4,-hle,kvm=off"
		})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := traitsOf(parseVM(t, tc.extra)); got != tc.want {
				t.Errorf("traits = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestParseVMTraitRefusals checks each refused combination or value names
// what is wrong.
func TestParseVMTraitRefusals(t *testing.T) {
	cases := []struct{ name, extra, want string }{
		{"unknown boot", "boot: pxe", `unknown boot "pxe"`},
		{"unknown disk bus", "disk_bus: ide", `unknown disk_bus "ide"`},
		{"unknown display", "display: spice", `unknown display "spice"`},
		{"unknown accel", "accel: hvf", `unknown accel "hvf"`},
		{"unknown arch", "arch: aarch64", `unknown arch "aarch64"`},
		{"kernel args on a disk boot", "kernel_args: quiet", "kernel_args needs boot: kernel"},
		{"initrd on a disk boot", "initrd: initramfs.cpio.gz", "initrd needs boot: kernel"},
		{"absolute initrd", "boot: kernel, initrd: /boot/initrd.img", `initrd "/boot/initrd.img" must be a relative path`},
		{"initrd leaving its root", "boot: kernel, initrd: ../initrd.img", `initrd "../initrd.img" must not contain ".."`},
		{"disk bus on a kernel boot", "boot: kernel, disk_bus: sata", "disk_bus does not apply"},
		{"virtio named on kernel boot", "boot: kernel, disk_bus: virtio", "disk_bus does not apply"},
		{"kernel args control char", `boot: kernel, kernel_args: "a\tb"`, "printable ASCII"},
		{"kernel args non ascii", `boot: kernel, kernel_args: "caf\u00e9"`, "printable ASCII"},
		{"kernel args too long", "boot: kernel, kernel_args: " + strings.Repeat("a", maxKernelArgsLen+1), "at most 2048"},
		{"cpu model with a space", "cpu_model: 'host rm'", "not a QEMU CPU model"},
		{"cpu model shell syntax", "cpu_model: 'host;reboot'", "not a QEMU CPU model"},
		{"cpu model empty property", "cpu_model: 'host,,x'", "not a QEMU CPU model"},
		{"cpu model leading dash", "cpu_model: '-machine'", "not a QEMU CPU model"},
		{"cpu model trailing comma", "cpu_model: 'host,'", "not a QEMU CPU model"},
		{"cpu model help", "cpu_model: help", "not a QEMU CPU model"},
		{"cpu model too long", "cpu_model: " + strings.Repeat("a", maxCPUModelLen+1), "not a QEMU CPU model"},
		{"cpu model property and flag", "cpu_model: 'host,+a=b'", "not a QEMU CPU model"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(vmScenario(tc.extra)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse(%s) = %v, want an error containing %q", tc.extra, err, tc.want)
			}
		})
	}
}

// TestVMTraitsRoundTrip checks a vm type's traits are written back and decode
// to the same source.
func TestVMTraitsRoundTrip(t *testing.T) {
	const body = "runtime: vm\nvm:\n  disk: rtems.exe\n  boot: kernel\n  arch: i386\n  kernel_args: --console=/dev/com1\n  cpu: 1\n  memory_mib: 128\n"
	typ, err := DecodeType([]byte(body), "rtems", "control")
	if err != nil {
		t.Fatalf("DecodeType: %v", err)
	}
	out, err := EncodeType(typ)
	if err != nil {
		t.Fatalf("EncodeType: %v", err)
	}
	text := string(out)
	for _, want := range []string{"boot: kernel", "arch: i386", "kernel_args: --console=/dev/com1"} {
		if !strings.Contains(text, want) {
			t.Errorf("encoded type lacks %q:\n%s", want, text)
		}
	}
	again, err := DecodeType(out, "rtems", "control")
	if err != nil {
		t.Fatalf("DecodeType(re-encoded): %v", err)
	}
	if *again.VM != *typ.VM {
		t.Errorf("re-decoded vm = %+v, want %+v", *again.VM, *typ.VM)
	}
}

// TestEncodeVMLeavesDefaultTraitsOut checks a vm whose traits are all
// defaults encodes none of them, explicit or empty.
func TestEncodeVMLeavesDefaultTraitsOut(t *testing.T) {
	for name, vm := range map[string]schema.VMSource{"explicit": defaultTraits, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			if raw := vmSourceToRaw(&vm); *raw != (rawVM{}) {
				t.Errorf("raw = %+v, want nothing written", raw)
			}
		})
	}
}

// TestParseVMInitrd checks a kernel boot takes an initrd from the VM images
// or from the scenario's files, and that a save writes it back.
func TestParseVMInitrd(t *testing.T) {
	cases := []struct{ name, extra, want string }{
		{"none", "boot: kernel", ""},
		{"library file", "boot: kernel, initrd: initramfs.cpio.gz", "initramfs.cpio.gz"},
		{"scenario file", "boot: kernel, initrd: files/boot/initrd.img", "files/boot/initrd.img"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vm := parseVM(t, tc.extra)
			if vm.Initrd != tc.want {
				t.Fatalf("Initrd = %q, want %q", vm.Initrd, tc.want)
			}
			out, err := EncodeType(schema.Node{Runtime: schema.RuntimeVM, VM: &vm})
			if err != nil {
				t.Fatalf("EncodeType: %v", err)
			}
			if got := strings.Contains(string(out), "initrd: "+tc.want); got != (tc.want != "") {
				t.Errorf("encoded type names the initrd = %v, want %v:\n%s", got, tc.want != "", out)
			}
			again, err := DecodeType(out, "t", "control")
			if err != nil {
				t.Fatalf("DecodeType(re-encoded): %v", err)
			}
			if again.VM.Initrd != tc.want {
				t.Errorf("re-decoded Initrd = %q, want %q", again.VM.Initrd, tc.want)
			}
		})
	}
}
