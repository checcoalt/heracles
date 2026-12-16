package scenario

import (
	"errors"
	"fmt"
	"regexp"

	"heracles/backend/schema"
)

// legacyVMKinds maps each legacy vm `kind:` to the launch traits it drove in
// qemu-runner; the kinds left out of a trait take its default.
var legacyVMKinds = map[string]rawVM{
	"windows":  {DiskBus: string(schema.VMDiskBusSATA), Display: string(schema.VMDisplayGraphical)},
	"linux":    {},
	"vyos":     {},
	"pfsense":  {DiskBus: string(schema.VMDiskBusSATA)},
	"opnsense": {},
	"mikrotik": {},
	"zephyr":   {Boot: string(schema.VMBootKernel), Arch: string(schema.VMArchI386), Accel: string(schema.VMAccelEmulated)},
	// RTEMS prints nothing unless told its console is the first serial port
	"rtems": {Boot: string(schema.VMBootKernel), Arch: string(schema.VMArchI386), KernelArgs: "--console=/dev/com1"},
}

// cpuModelRE is a QEMU -cpu value: a model name, then comma-separated
// +flag, -flag or key=value properties, with no character QEMU or a shell
// would read as syntax.
var cpuModelRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*(,([+-]?[A-Za-z0-9_.-]+|[A-Za-z0-9_.-]+=[A-Za-z0-9_.-]+))*$`)

// maxCPUModelLen and maxKernelArgsLen bound the two free-text traits that
// reach QEMU's command line; 2048 is x86 Linux's command-line limit.
const (
	maxCPUModelLen   = 256
	maxKernelArgsLen = 2048
)

// validate checks a vm block: a disk under its resolution root, positive
// cpu and memory, firmware, a card defaulting to DefaultVMNIC, the launch
// traits (or a legacy kind standing for them), a readiness probe, an
// optional USB image and, for a kernel boot only, an optional initrd.
func (rv *rawVM) validate() (schema.VMSource, error) {
	if rv.Disk == "" {
		return schema.VMSource{}, errors.New("disk is required")
	}
	if err := validateDiskName("disk", rv.Disk); err != nil {
		return schema.VMSource{}, err
	}
	if rv.CPU <= 0 {
		return schema.VMSource{}, fmt.Errorf("cpu must be positive, got %d", rv.CPU)
	}
	if rv.MemoryMiB <= 0 {
		return schema.VMSource{}, fmt.Errorf("memory_mib must be positive, got %d", rv.MemoryMiB)
	}
	firmware := schema.Firmware(rv.Firmware)
	if !firmware.Valid() {
		return schema.VMSource{}, fmt.Errorf("unknown firmware %q, want uefi or bios", rv.Firmware)
	}
	nic := schema.VMNIC(rv.NIC)
	if nic == "" {
		nic = schema.DefaultVMNIC
	}
	if !nic.Valid() {
		return schema.VMSource{}, fmt.Errorf("unknown nic %q, want e1000 or virtio", nic)
	}
	ready, err := rv.Ready.validate()
	if err != nil {
		return schema.VMSource{}, err
	}
	if rv.USBImage != "" {
		if err := validateDiskName("usb_image", rv.USBImage); err != nil {
			return schema.VMSource{}, err
		}
	}
	traits, err := rv.launchTraits()
	if err != nil {
		return schema.VMSource{}, err
	}
	if rv.Initrd != "" {
		// Judged on the resolved boot, so a legacy kind that boots a kernel takes one
		if traits.Boot != schema.VMBootKernel {
			return schema.VMSource{}, errors.New("initrd needs boot: kernel")
		}
		if err := validateDiskName("initrd", rv.Initrd); err != nil {
			return schema.VMSource{}, err
		}
	}
	traits.Disk = rv.Disk
	traits.CPU = rv.CPU
	traits.MemoryMiB = rv.MemoryMiB
	traits.Firmware = firmware
	traits.NIC = nic
	traits.Ready = ready
	traits.USBImage = rv.USBImage
	traits.Initrd = rv.Initrd
	return traits, nil
}

// launchTraits returns the block's launch traits with their defaults, from
// the trait fields or from a legacy kind. A kind next to any trait is
// refused: which of the two was meant cannot be told.
func (rv *rawVM) launchTraits() (schema.VMSource, error) {
	traits := *rv
	if rv.Kind != "" {
		if rv.hasTraits() {
			return schema.VMSource{}, errors.New("kind is replaced by boot, disk_bus, display, accel, arch, cpu_model and kernel_args: drop kind or the traits")
		}
		legacy, ok := legacyVMKinds[rv.Kind]
		if !ok {
			return schema.VMSource{}, fmt.Errorf("unknown kind %q", rv.Kind)
		}
		traits = legacy
	}
	vm := schema.VMSource{
		Boot:       schema.VMBoot(traits.Boot),
		DiskBus:    schema.VMDiskBus(traits.DiskBus),
		Display:    schema.VMDisplay(traits.Display),
		Accel:      schema.VMAccel(traits.Accel),
		Arch:       schema.VMArch(traits.Arch),
		KernelArgs: traits.KernelArgs,
		CPUModel:   traits.CPUModel,
	}.WithDefaults()
	if err := validateLaunchTraits(vm, traits.DiskBus != ""); err != nil {
		return schema.VMSource{}, err
	}
	return vm, nil
}

// hasTraits reports whether the block sets any launch trait.
func (rv *rawVM) hasTraits() bool {
	return rv.Boot != "" || rv.DiskBus != "" || rv.Display != "" || rv.Accel != "" ||
		rv.Arch != "" || rv.KernelArgs != "" || rv.CPUModel != ""
}

// validateLaunchTraits checks defaulted launch traits: known values, kernel
// arguments and an explicit disk bus only with the boot that uses them, and
// free-text values that stay one QEMU argument. diskBusSet says the block
// named a disk bus itself.
func validateLaunchTraits(vm schema.VMSource, diskBusSet bool) error {
	switch {
	case !vm.Boot.Valid():
		return fmt.Errorf("unknown boot %q, want disk or kernel", vm.Boot)
	case !vm.DiskBus.Valid():
		return fmt.Errorf("unknown disk_bus %q, want virtio or sata", vm.DiskBus)
	case !vm.Display.Valid():
		return fmt.Errorf("unknown display %q, want serial or graphical", vm.Display)
	case !vm.Accel.Valid():
		return fmt.Errorf("unknown accel %q, want kvm or emulated", vm.Accel)
	case !vm.Arch.Valid():
		return fmt.Errorf("unknown arch %q, want x86_64 or i386", vm.Arch)
	case vm.KernelArgs != "" && vm.Boot != schema.VMBootKernel:
		return errors.New("kernel_args needs boot: kernel")
	case diskBusSet && vm.Boot == schema.VMBootKernel:
		return errors.New("disk_bus does not apply to boot: kernel, which attaches no disk")
	}
	if err := validateKernelArgs(vm.KernelArgs); err != nil {
		return err
	}
	return validateCPUModel(vm.CPUModel)
}

// validateKernelArgs checks a kernel command line is printable ASCII within
// maxKernelArgsLen; it reaches QEMU as the single argument of -append.
func validateKernelArgs(args string) error {
	if len(args) > maxKernelArgsLen {
		return fmt.Errorf("kernel_args is %d bytes, at most %d", len(args), maxKernelArgsLen)
	}
	for _, r := range args {
		if r < ' ' || r > '~' {
			return fmt.Errorf("kernel_args must be printable ASCII, got %q", r)
		}
	}
	return nil
}

// validateCPUModel checks an optional -cpu value against cpuModelRE, and
// refuses "help", which makes QEMU print the models and exit.
func validateCPUModel(model string) error {
	if model == "" {
		return nil
	}
	if len(model) > maxCPUModelLen || !cpuModelRE.MatchString(model) || model == "help" {
		return fmt.Errorf("cpu_model %q is not a QEMU CPU model with +flag, -flag or key=value properties", model)
	}
	return nil
}
