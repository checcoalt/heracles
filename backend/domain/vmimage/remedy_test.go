package vmimage

import (
	"strings"
	"testing"
)

// TestRemedy checks the sentence a file gets for each role it cannot fill:
// its own problem when that answers for the role, the role's formats
// otherwise.
func TestRemedy(t *testing.T) {
	iso := fixture(0x8010, map[int][]byte{isoDescriptorAt: []byte("CD001")})
	cases := []struct {
		name   string
		header []byte
		role   Role
		want   string // a fragment of the sentence
	}{
		{name: "raw image as a disk", header: make([]byte, 512), role: RoleDisk, want: "-O qcow2"},
		{name: "vmdk as a disk", header: []byte("KDMV"), role: RoleDisk, want: "convert it to qcow2"},
		{name: "qcow2 with a backing file as a disk", header: qcow2Fixture(3, 0x200, 0, 0), role: RoleDisk, want: "flatten it"},
		{name: "iso as a disk", header: iso, role: RoleDisk, want: "ISO cannot be a node's disk"},
		{name: "multiboot kernel as a disk", header: elfFixture(elfClass32, elfMachine386, true, true), role: RoleDisk, want: "boot to kernel"},
		{name: "linux kernel as a disk", header: linuxFixture(0x020f), role: RoleDisk, want: "boot to kernel"},
		{name: "compressed file as a disk", header: []byte{0x1f, 0x8b, 0, 0}, role: RoleDisk, want: "decompress it"},
		{name: "qcow2 as a kernel", header: qcow2Fixture(3, 0, 0, 0), role: RoleKernel, want: "boot to disk"},
		{name: "raw image as a kernel", header: make([]byte, 512), role: RoleKernel, want: "Linux bzImage"},
		{name: "vmdk as a kernel", header: []byte("KDMV"), role: RoleKernel, want: "Linux bzImage"},
		{name: "ELF without a PVH note as a kernel", header: elfFixture(2, elfMachineAMD64, false, false), role: RoleKernel, want: "CONFIG_PVH"},
		{name: "cut ELF as a kernel", header: []byte("\x7fELF"), role: RoleKernel, want: "cut short"},
		{name: "qcow2 as a USB stick", header: qcow2Fixture(3, 0, 0, 0), role: RoleUSB, want: "-O raw"},
		{name: "vmdk as a USB stick", header: []byte("KDMV"), role: RoleUSB, want: "-O raw"},
		{name: "ELF as a USB stick", header: elfFixture(elfClass32, elfMachine386, true, true), role: RoleUSB, want: "raw disk image or an ISO"},
		{name: "compressed file as a USB stick", header: []byte{0x28, 0xb5, 0x2f, 0xfd}, role: RoleUSB, want: "decompress it"},
		{name: "empty file as a USB stick", header: nil, role: RoleUSB, want: "is empty"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			info := Detect(c.header)
			if info.Has(c.role) {
				t.Fatalf("%q already fills the role", info.FormatText)
			}
			got := info.Remedy(c.role)
			if !strings.Contains(got, c.want) || !strings.HasSuffix(got, ".") {
				t.Fatalf("Remedy = %q, want one sentence holding %q", got, c.want)
			}
		})
	}
}
