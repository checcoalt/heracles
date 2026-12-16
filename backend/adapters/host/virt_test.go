package host

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// TestOpenKVMErrors checks an absent node surfaces as fs.ErrNotExist inside a
// PathError and a file that is not a KVM device fails its first ioctl.
func TestOpenKVMErrors(t *testing.T) {
	p := New()
	err := p.OpenKVM(t.Context(), filepath.Join(t.TempDir(), "kvm"))
	var pathErr *fs.PathError
	if !errors.Is(err, fs.ErrNotExist) || !errors.As(err, &pathErr) {
		t.Fatalf("OpenKVM(absent) = %v, want a PathError wrapping ErrNotExist", err)
	}
	if err := p.OpenKVM(t.Context(), writeFixture(t, "file", "")); !errors.Is(err, unix.ENOTTY) {
		t.Fatalf("OpenKVM(regular file) = %v, want ENOTTY from KVM_GET_API_VERSION", err)
	}
}

// TestOpenKVMRealDevice creates a VM through the real /dev/kvm when this
// process may open it; it skips on hosts without a usable KVM node.
func TestOpenKVMRealDevice(t *testing.T) {
	const dev = "/dev/kvm"
	f, err := os.OpenFile(dev, os.O_RDWR, 0)
	if err != nil {
		t.Skipf("%s not openable here: %v", dev, err)
	}
	_ = f.Close()
	if err := New().OpenKVM(t.Context(), dev); err != nil {
		t.Fatalf("OpenKVM(%s) = %v, want nil", dev, err)
	}
}

// TestParseVirtualizationFlags finds vmx or svm on any core's flags line and
// ignores a lookalike flag or another key.
func TestParseVirtualizationFlags(t *testing.T) {
	cases := []struct {
		name    string
		cpuinfo string
		want    bool
	}{
		{"vmx on the flags line", "processor\t: 0\nflags\t\t: fpu vme sse vmx\n", true},
		{"svm on a later core", "processor\t: 0\nflags\t\t: fpu\n\nflags\t\t: fpu svm\n", true},
		{"lookalike flag", "flags\t\t: fpu vme hypervisor vmxx\n", false},
		{"other key naming vmx", "vmx flags\t: vnmi preemption_timer\n", false},
		{"empty cpuinfo", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := parseVirtualizationFlags(strings.NewReader(tc.cpuinfo)); err != nil || got != tc.want {
				t.Fatalf("parseVirtualizationFlags(%q) = %v, %v, want %v", tc.cpuinfo, got, err, tc.want)
			}
		})
	}
	if _, err := parseVirtualizationFlags(errReader{err: errors.New("read failed")}); err == nil {
		t.Fatal("parseVirtualizationFlags(failing reader) = nil error, want an error")
	}
}

// TestVirtualizationExtensions reads the flag from a cpuinfo file and reports
// a missing or unreadable one.
func TestVirtualizationExtensions(t *testing.T) {
	cases := []struct {
		name    string
		cpuinfo func(t *testing.T) string
		want    bool
		wantErr bool
	}{
		{name: "svm present", cpuinfo: func(t *testing.T) string { return writeFixture(t, "cpuinfo", "flags\t: fpu svm\n") }, want: true},
		{name: "no flag", cpuinfo: func(t *testing.T) string { return writeFixture(t, "cpuinfo", "flags\t: fpu\n") }},
		{name: "missing file is an error", cpuinfo: func(t *testing.T) string { return filepath.Join(t.TempDir(), "absent") }, wantErr: true},
		{name: "directory is an error", cpuinfo: func(t *testing.T) string { return t.TempDir() }, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := New()
			p.paths.cpuinfo = tc.cpuinfo(t)
			if got, err := p.VirtualizationExtensions(t.Context()); (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("VirtualizationExtensions() = %v, %v; want %v, error %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

// TestClockSynchronized matches the kernel's own adjtimex state, read
// directly, without privileges.
func TestClockSynchronized(t *testing.T) {
	state, err := unix.Adjtimex(&unix.Timex{})
	if err != nil {
		t.Skipf("adjtimex unavailable: %v", err)
	}
	got, err := New().ClockSynchronized(t.Context())
	if err != nil || got != (state != unix.TIME_ERROR) {
		t.Fatalf("ClockSynchronized() = %v, %v; want %v (adjtimex state %d)", got, err, state != unix.TIME_ERROR, state)
	}
}
