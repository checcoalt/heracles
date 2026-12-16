package vmimage

import (
	"encoding/binary"
	"slices"
	"strings"
	"testing"
)

// fixture returns n zero bytes with each part written at its offset.
func fixture(n int, parts map[int][]byte) []byte {
	b := make([]byte, n)
	for at, data := range parts {
		copy(b[at:], data)
	}
	return b
}

// qcow2Fixture returns a qcow2 header of 64 GiB virtual size with the given
// version, backing file offset, crypt method and incompatible features.
func qcow2Fixture(version uint32, backing uint64, crypt uint32, incompatible uint64) []byte {
	b := make([]byte, qcow2V3Header)
	binary.BigEndian.PutUint32(b, qcow2Magic)
	binary.BigEndian.PutUint32(b[4:], version)
	binary.BigEndian.PutUint64(b[8:], backing)
	binary.BigEndian.PutUint64(b[24:], 64<<30)
	binary.BigEndian.PutUint32(b[32:], crypt)
	binary.BigEndian.PutUint64(b[72:], incompatible)
	return b
}

// elfFixture returns an 8 KiB ELF of the given class and machine; multiboot
// places a multiboot v1 header at 0x1000, with a valid checksum when asked.
func elfFixture(class byte, machine uint16, multiboot, checksum bool) []byte {
	b := fixture(0x2000, map[int][]byte{0: {0x7f, 'E', 'L', 'F', class, elfLittleEndian}})
	binary.LittleEndian.PutUint16(b[18:], machine)
	if multiboot {
		const flags = 3
		binary.LittleEndian.PutUint32(b[0x1000:], multibootMagic)
		binary.LittleEndian.PutUint32(b[0x1004:], flags)
		if checksum {
			var sum uint32 = multibootMagic + flags
			binary.LittleEndian.PutUint32(b[0x1008:], -sum)
		}
	}
	return b
}

// TestDetect checks each format's text, roles, fix and problem from byte
// fixtures, including the headers that end too early.
func TestDetect(t *testing.T) {
	iso := fixture(0x8010, map[int][]byte{isoDescriptorAt: []byte("CD001")})
	lateMultiboot := elfFixture(elfClass32, elfMachine386, false, false)
	binary.LittleEndian.PutUint32(lateMultiboot[multibootSearch:], multibootMagic)
	var magic uint32 = multibootMagic
	binary.LittleEndian.PutUint32(lateMultiboot[multibootSearch+8:], -magic)
	cases := []struct {
		name    string
		header  []byte
		format  Format
		text    string
		roles   []Role
		fix     Fix
		problem string // a fragment of the sentence; empty for none
		virtual uint64
	}{
		{name: "empty file", header: nil, format: FormatUnknown, text: "Empty file", problem: "is empty"},
		{name: "three bytes", header: []byte("QFI"), format: FormatUnknown, text: "Unknown", problem: "too short"},
		{name: "qcow2 v3", header: qcow2Fixture(3, 0, 0, 0), format: FormatQcow2, text: "qcow2 v3", roles: []Role{RoleDisk}, virtual: 64 << 30},
		{name: "qcow2 v2 with a v2 header", header: qcow2Fixture(2, 0, 0, 0)[:qcow2V2Header], format: FormatQcow2, text: "qcow2 v2", roles: []Role{RoleDisk}, virtual: 64 << 30},
		{name: "qcow2 with a backing file", header: qcow2Fixture(3, 0x200, 0, 0), format: FormatQcow2, text: "qcow2 v3", fix: FixFlatten, problem: "backing file", virtual: 64 << 30},
		{name: "qcow2 with a backing file past 4 GiB", header: qcow2Fixture(2, 1<<32, 0, 0), format: FormatQcow2, text: "qcow2 v2", fix: FixFlatten, problem: "backing file", virtual: 64 << 30},
		{name: "encrypted qcow2", header: qcow2Fixture(3, 0, 1, 0), format: FormatQcow2, text: "qcow2 v3", problem: "encrypted", virtual: 64 << 30},
		{name: "qcow2 with an external data file", header: qcow2Fixture(3, 0, 0, qcow2ExternalData), format: FormatQcow2, text: "qcow2 v3", fix: FixFlatten, problem: "second file", virtual: 64 << 30},
		{name: "qcow2 v2 ignores the v3 feature bytes", header: qcow2Fixture(2, 0, 0, qcow2ExternalData), format: FormatQcow2, text: "qcow2 v2", roles: []Role{RoleDisk}, virtual: 64 << 30},
		{name: "qcow2 of an unknown version", header: qcow2Fixture(9, 0, 0, 0), format: FormatQcow2, text: "qcow2 v9", problem: "version 9 is not supported", virtual: 64 << 30},
		{name: "qcow2 magic alone", header: qcow2Fixture(3, 0, 0, 0)[:4], format: FormatUnknown, text: "Truncated qcow2", problem: "cut short"},
		{name: "qcow2 cut inside the v2 header", header: qcow2Fixture(3, 0, 0, 0)[:qcow2V2Header-1], format: FormatUnknown, text: "Truncated qcow2", problem: "cut short"},
		{name: "qcow2 v3 cut inside the v3 header", header: qcow2Fixture(3, 0, 0, 0)[:qcow2V3Header-1], format: FormatUnknown, text: "Truncated qcow2", problem: "cut short"},
		{name: "multiboot i386 ELF", header: elfFixture(elfClass32, elfMachine386, true, true), format: FormatELF, text: "ELF 32-bit i386, multiboot", roles: []Role{RoleKernel}},
		{name: "multiboot magic without its checksum", header: elfFixture(elfClass32, elfMachine386, true, false), format: FormatELF, text: "ELF 32-bit i386", problem: "no multiboot header"},
		{name: "multiboot header past the search window", header: lateMultiboot, format: FormatELF, text: "ELF 32-bit i386", problem: "no multiboot header"},
		{name: "i386 ELF without multiboot", header: elfFixture(elfClass32, elfMachine386, false, false), format: FormatELF, text: "ELF 32-bit i386", problem: "no multiboot header"},
		{name: "32-bit ELF of another machine", header: elfFixture(elfClass32, 40, true, true), format: FormatELF, text: "ELF 32-bit, not i386", problem: "built for x86"},
		{name: "64-bit ELF of another machine", header: elfFixture(2, 183, true, true), format: FormatELF, text: "ELF 64-bit, not x86-64", problem: "built for x86"},
		{name: "ELF cut inside its header", header: elfFixture(elfClass32, elfMachine386, false, false)[:elf32Header-1], format: FormatUnknown, text: "Truncated ELF", problem: "cut short"},
		{name: "vmdk", header: fixture(64, map[int][]byte{0: []byte("KDMV")}), format: FormatVMDK, text: "VMware disk (vmdk)", fix: FixConvert, problem: "convert it to qcow2"},
		{name: "vhdx", header: fixture(64, map[int][]byte{0: []byte("vhdxfile")}), format: FormatVHDX, text: "Hyper-V disk (vhdx)", fix: FixConvert, problem: "convert it to qcow2"},
		{name: "vdi", header: fixture(128, map[int][]byte{vdiSignatureAt: {0x7f, 0x10, 0xda, 0xbe}}), format: FormatVDI, text: "VirtualBox disk (vdi)", fix: FixConvert, problem: "convert it to qcow2"},
		{name: "gzip", header: fixture(16, map[int][]byte{0: {0x1f, 0x8b}}), format: FormatGzip, text: "gzip", fix: FixDecompress, problem: "compressed (gzip)"},
		{name: "xz", header: fixture(16, map[int][]byte{0: {0xfd, '7', 'z', 'X', 'Z', 0}}), format: FormatXZ, text: "xz", fix: FixDecompress, problem: "compressed (xz)"},
		{name: "zstd", header: fixture(16, map[int][]byte{0: {0x28, 0xb5, 0x2f, 0xfd}}), format: FormatZstd, text: "zstd", fix: FixDecompress, problem: "compressed (zstd)"},
		{name: "iso", header: iso, format: FormatISO, text: "ISO 9660", roles: []Role{RoleUSB}, problem: "USB stick"},
		{name: "iso cut before its descriptor", header: iso[:isoDescriptorAt+4], format: FormatRaw, text: "Raw", roles: []Role{RoleUSB}},
		{name: "raw", header: make([]byte, 512), format: FormatRaw, text: "Raw", roles: []Role{RoleUSB}},
		{name: "four unknown bytes", header: []byte("abcd"), format: FormatRaw, text: "Raw", roles: []Role{RoleUSB}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Detect(c.header)
			if got.Format != c.format || got.FormatText != c.text || !slices.Equal(got.UsableAs, c.roles) || got.Fix != c.fix || got.VirtualBytes != c.virtual {
				t.Fatalf("Detect = %+v, want format %d %q, roles %v, fix %d, virtual %d", got, c.format, c.text, c.roles, c.fix, c.virtual)
			}
			if (c.problem == "") != (got.Problem == "") || !strings.Contains(got.Problem, c.problem) {
				t.Fatalf("problem = %q, want one holding %q", got.Problem, c.problem)
			}
		})
	}
}

// TestProblemSentences checks every problem is one ASCII sentence ending in
// a period, so a client can show it as it is.
func TestProblemSentences(t *testing.T) {
	headers := [][]byte{
		nil, []byte("ab"), qcow2Fixture(3, 1, 0, 0), qcow2Fixture(3, 0, 1, 0), qcow2Fixture(3, 0, 0, qcow2ExternalData),
		qcow2Fixture(9, 0, 0, 0), qcow2Fixture(3, 0, 0, 0)[:8], elfFixture(2, elfMachineAMD64, false, false), elfFixture(elfClass32, elfMachine386, false, false),
		elfFixture(2, elfMachineAMD64, true, true), elfFixture(2, 183, false, false), linuxFixture(0x020f), pvhFixture(2, elfNotePVH), farNotesFixture(2),
		[]byte("KDMV"), {0x1f, 0x8b, 0, 0}, fixture(0x8010, map[int][]byte{isoDescriptorAt: []byte("CD001")}),
	}
	for _, h := range headers {
		p := Detect(h).Problem
		if p == "" || !strings.HasSuffix(p, ".") || strings.Count(p, ". ") != 0 {
			t.Errorf("problem %q is not one sentence ending in a period", p)
		}
		for _, r := range p {
			if r < ' ' || r > '~' {
				t.Errorf("problem %q holds the non-ASCII or control character %q", p, r)
			}
		}
	}
}
