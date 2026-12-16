package host

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"

	"heracles/backend/logging"

	"golang.org/x/sys/unix"
)

// KVM ioctls and the stable KVM API version, from include/uapi/linux/kvm.h.
const (
	kvmGetAPIVersion = 0xAE00
	kvmCreateVM      = 0xAE01
	kvmAPIVersion    = 12
)

// OpenKVM proves the KVM device at path works: it opens it read-write, checks
// the API version and creates (then drops) an empty VM. An open failure is an
// *fs.PathError carrying the errno (ENOENT, ENODEV/ENXIO, EACCES/EPERM).
func (p *Probe) OpenKVM(ctx context.Context, path string) error {
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return &fs.PathError{Op: "open", Path: path, Err: err}
	}
	defer func() { _ = unix.Close(fd) }()

	// Check the API version, then create and drop an empty VM
	version, err := unix.IoctlRetInt(fd, kvmGetAPIVersion)
	if err != nil {
		return fmt.Errorf("KVM_GET_API_VERSION on %s: %w", path, err)
	}
	if version != kvmAPIVersion {
		return fmt.Errorf("%s speaks KVM API %d, want %d", path, version, kvmAPIVersion)
	}
	vm, err := unix.IoctlRetInt(fd, kvmCreateVM)
	if err != nil {
		return fmt.Errorf("KVM_CREATE_VM on %s: %w", path, err)
	}
	_ = unix.Close(vm)
	logging.Trace(ctx, nil, "kvm usable", "path", path)
	return nil
}

// VirtualizationExtensions reports whether the CPU advertises hardware
// virtualization (Intel VT-x "vmx" or AMD-V "svm") in /proc/cpuinfo; inside
// a VM it is false unless the hypervisor exposes nested virtualization.
func (p *Probe) VirtualizationExtensions(ctx context.Context) (bool, error) {
	found, err := parseFile(p.paths.cpuinfo, parseVirtualizationFlags)
	if err != nil {
		return false, err
	}
	logging.Trace(ctx, nil, "read cpu virtualization flags", "present", found)
	return found, nil
}

// parseVirtualizationFlags reports whether any "flags" line of a cpuinfo
// stream lists vmx or svm.
func parseVirtualizationFlags(r io.Reader) (bool, error) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		key, val, ok := strings.Cut(scanner.Text(), ":")
		if !ok || strings.TrimSpace(key) != "flags" {
			continue
		}
		flags := strings.Fields(val)
		if slices.Contains(flags, "vmx") || slices.Contains(flags, "svm") {
			return true, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return false, fmt.Errorf("read cpuinfo: %w", err)
	}
	return false, nil
}

// ClockSynchronized reports whether the kernel considers the system clock
// synchronized to a time source (adjtimex(2) not in TIME_ERROR); it only
// reads, never adjusts.
func (p *Probe) ClockSynchronized(ctx context.Context) (bool, error) {
	state, err := unix.Adjtimex(&unix.Timex{})
	if err != nil {
		return false, fmt.Errorf("adjtimex: %w", err)
	}
	logging.Trace(ctx, nil, "read clock state", "state", state)
	return state != unix.TIME_ERROR, nil
}
