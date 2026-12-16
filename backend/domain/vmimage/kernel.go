package vmimage

import (
	"encoding/binary"
	"fmt"
)

// The signatures and offsets of the kernels QEMU's -kernel loads on x86, in
// the order it tries them: a Linux image, a multiboot v1 header, an ELF with
// a PVH note.
const (
	// linuxSignatureAt is where a Linux image's setup header says "HdrS";
	// the boot protocol version follows it.
	linuxSignatureAt = 0x202
	linuxVersionAt   = 0x206
	linuxHeaderEnd   = 0x208

	// elf32Header and elf64Header are the lengths of the two ELF headers.
	elf32Header     = 52
	elf64Header     = 64
	elfClass32      = 1
	elfLittleEndian = 1
	elfMachine386   = 3
	elfMachineAMD64 = 62
	// elfSegmentNote is the type of a program header that holds notes.
	elfSegmentNote = 4
	// elfNotePVH is XEN_ELFNOTE_PHYS32_ENTRY, the note that gives a PVH
	// kernel's 32-bit entry point. QEMU matches it by type alone.
	elfNotePVH = 18
	// elfNoteHeader is the length of a note's three size and type words.
	elfNoteHeader = 12

	multibootMagic = 0x1badb002
	// multibootSearch is where QEMU stops looking for a multiboot v1
	// header: its 48 bytes must end within the first 8 KiB.
	multibootSearch = 8192 - 48
	// multibootHasAddress is the flag of a header that carries the load
	// addresses itself, so QEMU loads the file without reading it as an ELF.
	multibootHasAddress = 1 << 16
)

// The sentences of a kernel that has its role and still needs something
// from the node, or that Detect could not confirm.
const (
	noteLinuxKernel = "The vm runner attaches no disk to a kernel boot: set an initrd on the node unless this kernel carries its own initramfs, and put console=ttyS0 in the node's kernel arguments to show its console."
	notePVH64       = "A 64-bit PVH kernel loads only on a node whose arch is x86_64, the default."
	noteUnconfirmed = "Its ELF notes lie past the first 64 KiB, so Heracles cannot confirm it: QEMU loads it only if it carries a PVH note."
)

// isLinuxKernel reports whether h starts like a Linux x86 kernel image: QEMU
// takes any file with the setup header's signature for one, whatever else it
// looks like.
func isLinuxKernel(h []byte) bool {
	return len(h) >= linuxSignatureAt+4 && string(h[linuxSignatureAt:linuxSignatureAt+4]) == "HdrS"
}

// linuxKernel reads a Linux image's boot protocol version. QEMU loads every
// version, so the image is a kernel; what the runner does not pass is said
// in the problem.
func linuxKernel(h []byte) Info {
	if len(h) < linuxHeaderEnd {
		return truncated("Linux kernel")
	}
	version := binary.LittleEndian.Uint16(h[linuxVersionAt:])
	return Info{
		Format:     FormatLinuxKernel,
		FormatText: fmt.Sprintf("Linux kernel (bzImage, boot protocol %d.%02d)", version>>8, version&0xff),
		UsableAs:   []Role{RoleKernel},
		Problem:    noteLinuxKernel,
	}
}

// elf reads an ELF executable as QEMU's -kernel does. A multiboot header
// comes first: it loads a 32-bit ELF, or any file when it carries the load
// addresses, and makes QEMU refuse a 64-bit ELF otherwise. Without one, the
// ELF loads by its PVH note.
func elf(h []byte) Info {
	if len(h) < elf32Header {
		return truncated("ELF")
	}
	var order binary.ByteOrder = binary.BigEndian
	if h[5] == elfLittleEndian {
		order = binary.LittleEndian
	}
	is32 := h[4] == elfClass32
	if !is32 && len(h) < elf64Header {
		return truncated("ELF")
	}
	text, machine := "ELF 64-bit x86-64", uint16(elfMachineAMD64)
	if is32 {
		text, machine = "ELF 32-bit i386", elfMachine386
	}
	if order.Uint16(h[18:]) != machine {
		text = "ELF 64-bit, not x86-64"
		if is32 {
			text = "ELF 32-bit, not i386"
		}
		return unusable(FormatELF, text,
			"A kernel must be built for x86, as a 32-bit i386 or a 64-bit x86-64 ELF: rebuild it for that target.", FixNone)
	}
	if flags, ok := multiboot(h); ok {
		if !is32 && flags&multibootHasAddress == 0 {
			return unusable(FormatELF, text+", multiboot",
				"QEMU refuses a 64-bit ELF whose multiboot header gives no load addresses: build the kernel as a 32-bit ELF, or without the multiboot header so that its PVH note is used.", FixNone)
		}
		return Info{Format: FormatELF, FormatText: text + ", multiboot", UsableAs: []Role{RoleKernel}}
	}
	switch pvhNote(h, order, is32) {
	case notePresent:
		info := Info{Format: FormatELF, FormatText: text + ", PVH", UsableAs: []Role{RoleKernel}}
		if !is32 {
			info.Problem = notePVH64
		}
		return info
	case noteOutOfReach:
		return Info{Format: FormatELF, FormatText: text, UsableAs: []Role{RoleKernel}, Problem: noteUnconfirmed}
	}
	if is32 {
		return unusable(FormatELF, text,
			"It has no multiboot header and no PVH note, so QEMU cannot load it as a kernel: rebuild it with multiboot or PVH enabled.", FixNone)
	}
	return unusable(FormatELF, text,
		"It has no PVH note, so QEMU cannot load it as a kernel: build it with PVH support (CONFIG_PVH for Linux), or as a 32-bit multiboot ELF.", FixNone)
}

// multiboot returns the flags of the multiboot v1 header h holds where QEMU
// looks for one: 4-byte aligned in the first 8 KiB, its magic, flags and
// checksum summing to zero.
func multiboot(h []byte) (flags uint32, ok bool) {
	for at := 0; at < multibootSearch && at+12 <= len(h); at += 4 {
		if binary.LittleEndian.Uint32(h[at:]) != multibootMagic {
			continue
		}
		flags := binary.LittleEndian.Uint32(h[at+4:])
		checksum := binary.LittleEndian.Uint32(h[at+8:])
		if multibootMagic+flags+checksum == 0 {
			return flags, true
		}
	}
	return 0, false
}

// noteSearch is what looking for a PVH note in a header found.
type noteSearch int

const (
	// noteAbsent is an ELF whose notes were all read and hold no PVH entry.
	noteAbsent noteSearch = iota
	// notePresent is an ELF with a PVH note.
	notePresent
	// noteOutOfReach is an ELF whose notes, or program headers, lie past
	// the bytes Detect is given.
	noteOutOfReach
)

// pvhNote looks for a PVH note in the note segments of the ELF h, as QEMU
// does. Only a header of full length can leave notes out of reach: a
// shorter one is the whole file.
func pvhNote(h []byte, order binary.ByteOrder, is32 bool) noteSearch {
	whole := len(h) < HeaderBytes
	// The table and each segment are read at the offsets of the ELF class
	// and kept unsigned, as the file gives them.
	var tableAt, entry, count, offsetAt, sizeAt, alignAt, entryMin uint64
	if is32 {
		tableAt, entry, count = uint64(order.Uint32(h[28:])), uint64(order.Uint16(h[42:])), uint64(order.Uint16(h[44:]))
		offsetAt, sizeAt, alignAt, entryMin = 4, 16, 28, 32
	} else {
		tableAt, entry, count = order.Uint64(h[32:]), uint64(order.Uint16(h[54:])), uint64(order.Uint16(h[56:]))
		offsetAt, sizeAt, alignAt, entryMin = 8, 32, 48, 56
	}
	size := uint64(len(h)) // #nosec G115 -- a length is never negative
	word := func(at uint64) uint64 {
		if is32 {
			return uint64(order.Uint32(h[at:]))
		}
		return order.Uint64(h[at:])
	}
	if entry < entryMin {
		return noteAbsent
	}
	found := noteAbsent
	for i := range count {
		at := tableAt + i*entry
		if at < tableAt || size < entryMin || at > size-entryMin {
			return outOfReach(found, whole)
		}
		if order.Uint32(h[at:]) != elfSegmentNote {
			continue
		}
		start, size := word(at+uint64(offsetAt)), word(at+uint64(sizeAt))
		end := start + size
		// A segment that overflows or ends past the header is read as far as it goes
		if end < start || end > uint64(len(h)) {
			found = outOfReach(found, whole)
			end = uint64(len(h))
		}
		if start < end && hasPVHNote(h[start:end], order, word(at+uint64(alignAt))) {
			return notePresent
		}
	}
	return found
}

// outOfReach is the search's outcome once something lies past the header:
// unknown when the file goes on, unchanged when the header is all of it.
func outOfReach(found noteSearch, whole bool) noteSearch {
	if whole {
		return found
	}
	return noteOutOfReach
}

// hasPVHNote reports whether the note segment notes holds a PVH entry. Name
// and descriptor are padded to the segment's alignment, 4 bytes unless it
// says 8.
func hasPVHNote(notes []byte, order binary.ByteOrder, align uint64) bool {
	if align != 8 {
		align = 4
	}
	pad := func(n uint32) uint64 { return (uint64(n) + align - 1) &^ (align - 1) }
	for uint64(len(notes)) >= elfNoteHeader {
		if order.Uint32(notes[8:]) == elfNotePVH {
			return true
		}
		next := elfNoteHeader + pad(order.Uint32(notes)) + pad(order.Uint32(notes[4:]))
		if next > uint64(len(notes)) {
			return false
		}
		notes = notes[next:]
	}
	return false
}
