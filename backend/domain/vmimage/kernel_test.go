package vmimage

import (
	"encoding/binary"
	"slices"
	"strings"
	"testing"
)

// linuxFixture returns the first kilobyte of a Linux image whose setup
// header gives the boot protocol version.
func linuxFixture(version uint16) []byte {
	b := fixture(0x400, map[int][]byte{0: []byte("MZ"), linuxSignatureAt: []byte("HdrS")})
	binary.LittleEndian.PutUint16(b[linuxVersionAt:], version)
	return b
}

// noteFixture returns one ELF note of the given type, named "Xen", with a
// 4-byte descriptor.
func noteFixture(kind uint32) []byte {
	b := make([]byte, elfNoteHeader+8)
	binary.LittleEndian.PutUint32(b, 4)
	binary.LittleEndian.PutUint32(b[4:], 4)
	binary.LittleEndian.PutUint32(b[8:], kind)
	copy(b[elfNoteHeader:], "Xen\x00")
	return b
}

// segmentedFixture returns an 8 KiB x86 ELF of the given class whose
// program headers are one load segment and one note segment of size bytes
// at noteAt.
func segmentedFixture(class byte, noteAt, size uint64) []byte {
	machine := uint16(elfMachineAMD64)
	if class == elfClass32 {
		machine = elfMachine386
	}
	b := elfFixture(class, machine, false, false)
	le := binary.LittleEndian
	if class == elfClass32 {
		le.PutUint32(b[28:], elf32Header)
		le.PutUint16(b[42:], 32)
		le.PutUint16(b[44:], 2)
		le.PutUint32(b[elf32Header:], 1)
		note := b[elf32Header+32:]
		le.PutUint32(note, elfSegmentNote)
		le.PutUint32(note[4:], uint32(noteAt))
		le.PutUint32(note[16:], uint32(size))
		le.PutUint32(note[28:], 4)
		return b
	}
	le.PutUint64(b[32:], elf64Header)
	le.PutUint16(b[54:], 56)
	le.PutUint16(b[56:], 2)
	le.PutUint32(b[elf64Header:], 1)
	note := b[elf64Header+56:]
	le.PutUint32(note, elfSegmentNote)
	le.PutUint64(note[8:], noteAt)
	le.PutUint64(note[32:], size)
	le.PutUint64(note[48:], 4)
	return b
}

// pvhFixture returns an x86 ELF of the given class with two notes, a
// build id and then one of the given type, past its program headers.
func pvhFixture(class byte, kind uint32) []byte {
	const noteAt = 0x200
	notes := append(noteFixture(3), noteFixture(kind)...)
	b := segmentedFixture(class, noteAt, uint64(len(notes)))
	copy(b[noteAt:], notes)
	return b
}

// farNotesFixture returns the first HeaderBytes of an x86 ELF of the given
// class whose notes start 16 MiB into the file, as a Linux vmlinux's do.
func farNotesFixture(class byte) []byte {
	b := make([]byte, HeaderBytes)
	copy(b, segmentedFixture(class, 16<<20, 64))
	return b
}

// addressedMultiboot writes at 0x1000 of b a multiboot v1 header that
// carries its load addresses.
func addressedMultiboot(b []byte) []byte {
	var sum uint32 = multibootMagic + multibootHasAddress
	binary.LittleEndian.PutUint32(b[0x1000:], multibootMagic)
	binary.LittleEndian.PutUint32(b[0x1004:], multibootHasAddress)
	binary.LittleEndian.PutUint32(b[0x1008:], -sum)
	return b
}

// TestDetectKernels checks which files are kernels: a Linux image, an ELF
// QEMU loads by a multiboot header or a PVH note.
func TestDetectKernels(t *testing.T) {
	kernel := []Role{RoleKernel}
	// A note segment that starts in the header and ends past it
	straddling := make([]byte, HeaderBytes)
	copy(straddling, segmentedFixture(2, HeaderBytes-8, 64))
	// The same, with its PVH note in the part the header holds
	straddlingFound := make([]byte, HeaderBytes)
	copy(straddlingFound, segmentedFixture(2, HeaderBytes-64, 128))
	copy(straddlingFound[HeaderBytes-64:], noteFixture(elfNotePVH))
	// The notes lie past HeaderBytes, in bytes a verdict does not look at
	tooLong := make([]byte, HeaderBytes+128)
	copy(tooLong, segmentedFixture(2, HeaderBytes+64, 64))
	copy(tooLong[HeaderBytes+64:], noteFixture(elfNotePVH))
	farTable := make([]byte, HeaderBytes)
	copy(farTable, elfFixture(2, elfMachineAMD64, false, false))
	binary.LittleEndian.PutUint64(farTable[32:], 1<<20)
	binary.LittleEndian.PutUint16(farTable[54:], 56)
	binary.LittleEndian.PutUint16(farTable[56:], 2)
	// With 8-byte alignment the first note's name and descriptor take 8 bytes each
	wideAligned := segmentedFixture(2, 0x200, 2*elfNoteHeader+24)
	binary.LittleEndian.PutUint64(wideAligned[elf64Header+56+48:], 8)
	copy(wideAligned[0x200:], noteFixture(3)[:elfNoteHeader])
	copy(wideAligned[0x200+elfNoteHeader+16:], noteFixture(elfNotePVH))
	shortEntries := pvhFixture(2, elfNotePVH)
	binary.LittleEndian.PutUint16(shortEntries[54:], 8)
	overrunning := pvhFixture(2, 3)
	binary.LittleEndian.PutUint32(overrunning[0x200:], 1<<30)
	cases := []struct {
		name    string
		header  []byte
		format  Format
		text    string
		roles   []Role
		problem string // a fragment of the sentence; empty for none
	}{
		{name: "linux image", header: linuxFixture(0x020f), format: FormatLinuxKernel, text: "Linux kernel (bzImage, boot protocol 2.15)", roles: kernel, problem: "set an initrd on the node unless this kernel carries its own initramfs"},
		{name: "linux image of protocol 2.06", header: linuxFixture(0x0206), format: FormatLinuxKernel, text: "Linux kernel (bzImage, boot protocol 2.06)", roles: kernel, problem: "console=ttyS0"},
		{name: "linux signature in an ELF wins, as in QEMU", header: fixture(0x400, map[int][]byte{0: []byte("\x7fELF"), linuxSignatureAt: []byte("HdrS")}), format: FormatLinuxKernel, text: "Linux kernel (bzImage, boot protocol 0.00)", roles: kernel, problem: "initramfs"},
		{name: "linux image cut inside its version", header: linuxFixture(0x020f)[:linuxHeaderEnd-1], format: FormatUnknown, text: "Truncated Linux kernel", problem: "cut short"},
		{name: "linux signature cut short", header: linuxFixture(0x020f)[:linuxSignatureAt+3], format: FormatRaw, text: "Raw", roles: []Role{RoleUSB}},
		{name: "64-bit PVH ELF", header: pvhFixture(2, elfNotePVH), format: FormatELF, text: "ELF 64-bit x86-64, PVH", roles: kernel, problem: "arch is x86_64"},
		{name: "64-bit PVH ELF with 8-byte note alignment", header: wideAligned, format: FormatELF, text: "ELF 64-bit x86-64, PVH", roles: kernel, problem: "arch is x86_64"},
		{name: "32-bit PVH ELF", header: pvhFixture(elfClass32, elfNotePVH), format: FormatELF, text: "ELF 32-bit i386, PVH", roles: kernel},
		{name: "64-bit ELF with other notes", header: pvhFixture(2, 3), format: FormatELF, text: "ELF 64-bit x86-64", problem: "no PVH note"},
		{name: "32-bit ELF with other notes", header: pvhFixture(elfClass32, 3), format: FormatELF, text: "ELF 32-bit i386", problem: "no multiboot header and no PVH note"},
		{name: "64-bit ELF without segments", header: elfFixture(2, elfMachineAMD64, false, false), format: FormatELF, text: "ELF 64-bit x86-64", problem: "CONFIG_PVH"},
		{name: "64-bit ELF with program headers too short to read", header: shortEntries, format: FormatELF, text: "ELF 64-bit x86-64", problem: "no PVH note"},
		{name: "64-bit ELF with a note that overruns its segment", header: overrunning, format: FormatELF, text: "ELF 64-bit x86-64", problem: "no PVH note"},
		{name: "64-bit ELF with notes past the header", header: farNotesFixture(2), format: FormatELF, text: "ELF 64-bit x86-64", roles: kernel, problem: "cannot confirm"},
		{name: "64-bit ELF with notes in bytes past the header", header: tooLong, format: FormatELF, text: "ELF 64-bit x86-64", roles: kernel, problem: "cannot confirm"},
		{name: "32-bit ELF with notes past the header", header: farNotesFixture(elfClass32), format: FormatELF, text: "ELF 32-bit i386", roles: kernel, problem: "cannot confirm"},
		{name: "64-bit ELF with notes straddling the header", header: straddling, format: FormatELF, text: "ELF 64-bit x86-64", roles: kernel, problem: "cannot confirm"},
		{name: "64-bit ELF with its PVH note before the header ends", header: straddlingFound, format: FormatELF, text: "ELF 64-bit x86-64, PVH", roles: kernel, problem: "arch is x86_64"},
		{name: "64-bit ELF with program headers past the header", header: farTable, format: FormatELF, text: "ELF 64-bit x86-64", roles: kernel, problem: "cannot confirm"},
		{name: "small 64-bit ELF naming notes past its end", header: segmentedFixture(2, 16<<20, 64), format: FormatELF, text: "ELF 64-bit x86-64", problem: "no PVH note"},
		{name: "64-bit ELF with a plain multiboot header", header: elfFixture(2, elfMachineAMD64, true, true), format: FormatELF, text: "ELF 64-bit x86-64, multiboot", problem: "QEMU refuses"},
		{name: "64-bit PVH ELF with a plain multiboot header", header: addMultiboot(pvhFixture(2, elfNotePVH)), format: FormatELF, text: "ELF 64-bit x86-64, multiboot", problem: "QEMU refuses"},
		{name: "64-bit ELF with an addressed multiboot header", header: addressedMultiboot(elfFixture(2, elfMachineAMD64, false, false)), format: FormatELF, text: "ELF 64-bit x86-64, multiboot", roles: kernel},
		{name: "64-bit ELF cut inside its header", header: elfFixture(2, elfMachineAMD64, false, false)[:elf64Header-1], format: FormatUnknown, text: "Truncated ELF", problem: "cut short"},
		{name: "flat binary with a multiboot header", header: addressedMultiboot(make([]byte, 0x2000)), format: FormatRaw, text: "Raw", roles: []Role{RoleUSB}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Detect(c.header)
			if got.Format != c.format || got.FormatText != c.text || !slices.Equal(got.UsableAs, c.roles) || got.Fix != FixNone {
				t.Fatalf("Detect = %+v, want format %d %q, roles %v", got, c.format, c.text, c.roles)
			}
			if (c.problem == "") != (got.Problem == "") || !strings.Contains(got.Problem, c.problem) {
				t.Fatalf("problem = %q, want one holding %q", got.Problem, c.problem)
			}
		})
	}
}

// addMultiboot writes at 0x1000 of b a multiboot v1 header without load
// addresses.
func addMultiboot(b []byte) []byte {
	const flags = 3
	var sum uint32 = multibootMagic + flags
	binary.LittleEndian.PutUint32(b[0x1000:], multibootMagic)
	binary.LittleEndian.PutUint32(b[0x1004:], flags)
	binary.LittleEndian.PutUint32(b[0x1008:], -sum)
	return b
}

// TestDetectNeverPanics feeds Detect every prefix of each kernel fixture
// and a header of all ones: a cut or hostile file is judged, never a crash.
func TestDetectNeverPanics(_ *testing.T) {
	ones := make([]byte, HeaderBytes)
	for i := range ones {
		ones[i] = 0xff
	}
	copy(ones, "\x7fELF\x02\x01")
	binary.LittleEndian.PutUint16(ones[18:], elfMachineAMD64)
	Detect(ones)
	copy(ones, "\x7fELF\x01\x01")
	binary.LittleEndian.PutUint16(ones[18:], elfMachine386)
	Detect(ones)
	for _, h := range [][]byte{pvhFixture(2, elfNotePVH), pvhFixture(elfClass32, elfNotePVH), linuxFixture(0x020f)} {
		for n := range len(h) {
			Detect(h[:n])
		}
	}
}
