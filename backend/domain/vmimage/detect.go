package vmimage

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// HeaderBytes is how much of a file Detect needs: the ISO 9660 volume
// descriptor sits at 32 KiB, every other signature before it.
const HeaderBytes = 64 * 1024

// Format is a file's format as its first bytes tell it, never its name.
type Format int

// The formats Detect knows.
const (
	// FormatUnknown is a file too short to tell, or one nobody could read.
	FormatUnknown Format = iota + 1
	// FormatQcow2 is a QEMU qcow2 disk.
	FormatQcow2
	// FormatELF is an ELF executable, a kernel when QEMU can load it: by a
	// multiboot header or by a PVH note.
	FormatELF
	// FormatISO is an ISO 9660 image.
	FormatISO
	// FormatRaw is any file with no known signature.
	FormatRaw
	// FormatVMDK is a VMware sparse disk.
	FormatVMDK
	// FormatVDI is a VirtualBox disk.
	FormatVDI
	// FormatVHDX is a Hyper-V disk.
	FormatVHDX
	// FormatGzip, FormatXZ and FormatZstd are compressed files.
	FormatGzip
	FormatXZ
	FormatZstd
	// FormatLinuxKernel is a Linux x86 kernel image (bzImage).
	FormatLinuxKernel
)

// Role is one use a vm node can make of a file.
type Role int

// The roles of a file.
const (
	// RoleDisk is the disk a node boots (vm.disk with boot: disk).
	RoleDisk Role = iota + 1
	// RoleKernel is a kernel QEMU loads (vm.disk with boot: kernel).
	RoleKernel
	// RoleUSB is a USB stick (vm.usb_image).
	RoleUSB
)

// Fix is the operation that makes a file usable, when one command can.
type Fix int

// The fixes of a file; FixNone when nothing is wrong or no command helps.
const (
	FixNone Fix = iota
	// FixConvert converts another disk format to qcow2.
	FixConvert
	// FixFlatten rewrites a qcow2 that needs a second file as one file.
	FixFlatten
	// FixDecompress unpacks a compressed file.
	FixDecompress
)

// Info is what a file's header says about it.
type Info struct {
	Format Format
	// FormatText names the format for a person, such as "qcow2 v3".
	FormatText string
	// VirtualBytes is the guest's disk size, for a qcow2; 0 when the format
	// has none.
	VirtualBytes uint64
	// UsableAs lists the roles the file can fill; empty when none.
	UsableAs []Role
	// Problem is one sentence on why a role is missing, with the remedy, or
	// on what a role it has still needs from the node; empty when nothing
	// needs saying.
	Problem string
	// Fix is what repairs Problem, FixNone when no command does.
	Fix Fix
}

// The signatures and offsets Detect reads.
const (
	qcow2Magic = 0x514649fb
	// qcow2V2Header and qcow2V3Header are the header lengths of the two
	// versions; the v3 one holds the feature bits.
	qcow2V2Header = 72
	qcow2V3Header = 104
	// qcow2ExternalData is the incompatible feature bit of an image that
	// keeps its clusters in a second file.
	qcow2ExternalData = 1 << 2
	isoDescriptorAt   = 0x8001
	vdiSignatureAt    = 0x40
	vdiSignature      = 0xbeda107f
)

// Detect tells the format and the roles of a file from header, its first
// HeaderBytes (all of it when it is shorter). It looks at no byte past those.
func Detect(header []byte) Info {
	header = header[:min(len(header), HeaderBytes)]
	switch {
	case len(header) == 0:
		return unusable(FormatUnknown, "Empty file", "The file is empty: delete it and upload the image again.", FixNone)
	case len(header) < 4:
		return unusable(FormatUnknown, "Unknown", "The file is too short to be an image: delete it and upload the image again.", FixNone)
	case binary.BigEndian.Uint32(header) == qcow2Magic:
		return qcow2(header)
	case isLinuxKernel(header):
		return linuxKernel(header)
	case bytes.HasPrefix(header, []byte("\x7fELF")):
		return elf(header)
	case bytes.HasPrefix(header, []byte("KDMV")):
		return convertible(FormatVMDK, "VMware disk (vmdk)")
	case bytes.HasPrefix(header, []byte("vhdxfile")):
		return convertible(FormatVHDX, "Hyper-V disk (vhdx)")
	case len(header) >= vdiSignatureAt+4 && binary.LittleEndian.Uint32(header[vdiSignatureAt:]) == vdiSignature:
		return convertible(FormatVDI, "VirtualBox disk (vdi)")
	case bytes.HasPrefix(header, []byte{0x1f, 0x8b}):
		return compressed(FormatGzip, "gzip")
	case bytes.HasPrefix(header, []byte{0xfd, '7', 'z', 'X', 'Z', 0x00}):
		return compressed(FormatXZ, "xz")
	case bytes.HasPrefix(header, []byte{0x28, 0xb5, 0x2f, 0xfd}):
		return compressed(FormatZstd, "zstd")
	case len(header) >= isoDescriptorAt+5 && string(header[isoDescriptorAt:isoDescriptorAt+5]) == "CD001":
		return Info{
			Format:     FormatISO,
			FormatText: "ISO 9660",
			UsableAs:   []Role{RoleUSB},
			Problem:    "An ISO cannot be a node's disk: attach it as a USB stick, or install it to a qcow2 disk first.",
		}
	default:
		return Info{Format: FormatRaw, FormatText: "Raw", UsableAs: []Role{RoleUSB}}
	}
}

// unusable is a file that fills no role.
func unusable(format Format, text, problem string, fix Fix) Info {
	return Info{Format: format, FormatText: text, Problem: problem, Fix: fix}
}

// convertible is a disk of another hypervisor: qemu-img turns it into a qcow2.
func convertible(format Format, text string) Info {
	return unusable(format, text, text+" is not a format QEMU boots here: convert it to qcow2.", FixConvert)
}

// compressed is a compressed file, which must be unpacked first.
func compressed(format Format, text string) Info {
	return unusable(format, text, "It is compressed ("+text+"): decompress it to use the file inside.", FixDecompress)
}

// qcow2 reads a qcow2 header: version, virtual size, backing file,
// encryption and, in version 3, an external data file. Only a self-contained
// plain image is a disk: the node's container mounts that one file.
func qcow2(h []byte) Info {
	if len(h) < qcow2V2Header {
		return truncated("qcow2")
	}
	version := binary.BigEndian.Uint32(h[4:])
	info := Info{
		Format:       FormatQcow2,
		FormatText:   fmt.Sprintf("qcow2 v%d", version),
		VirtualBytes: binary.BigEndian.Uint64(h[24:]),
	}
	if version != 2 && version != 3 {
		info.Problem = fmt.Sprintf("qcow2 version %d is not supported: export the disk again as qcow2 version 3.", version)
		return info
	}
	if version == 3 && len(h) < qcow2V3Header {
		return truncated("qcow2")
	}
	switch {
	case binary.BigEndian.Uint64(h[8:]) != 0:
		info.Problem = "It depends on a backing file: flatten it into one file with qemu-img convert."
		info.Fix = FixFlatten
	case binary.BigEndian.Uint32(h[32:]) != 0:
		info.Problem = "It is encrypted and QEMU cannot boot it unattended: save a copy without encryption with qemu-img convert."
	case version == 3 && binary.BigEndian.Uint64(h[72:])&qcow2ExternalData != 0:
		info.Problem = "It keeps its data in a second file: flatten it into one file with qemu-img convert."
		info.Fix = FixFlatten
	default:
		info.UsableAs = []Role{RoleDisk}
	}
	return info
}

// truncated is a file that starts like kind and ends inside its header.
func truncated(kind string) Info {
	return unusable(FormatUnknown, "Truncated "+kind,
		"It starts like a "+kind+" file but its header is cut short: delete it and upload the image again.", FixNone)
}
