package vmimage

import "slices"

// The remedies of a file used as a role it does not have, when its own
// problem does not answer for that role.
const (
	remedyDiskIsKernel = "Set the node's boot to kernel, or choose a qcow2 disk."
	remedyDisk         = "Choose a qcow2 disk, or convert this image with qemu-img convert -O qcow2."
	remedyKernelIsDisk = "Set the node's boot to disk, or choose a kernel file."
	remedyKernel       = "Choose a kernel QEMU loads: a Linux bzImage, a multiboot image or an ELF with a PVH note."
	remedyUSB          = "Choose a raw disk image or an ISO, or convert this image with qemu-img convert -O raw."
)

// Has reports whether the file can fill role.
func (i Info) Has(role Role) bool {
	return slices.Contains(i.UsableAs, role)
}

// Remedy says in one sentence what to do about a file a vm node uses as
// role when the file cannot fill it. The file's own problem answers when it
// holds whatever the role (a broken or compressed file) or when it is about
// that role; otherwise the remedy names the role's formats.
func (i Info) Remedy(role Role) string {
	if i.Problem != "" && (i.Format == FormatUnknown || i.Fix == FixDecompress) {
		return i.Problem
	}
	switch role {
	case RoleDisk:
		switch {
		case i.Has(RoleKernel):
			return remedyDiskIsKernel
		case i.Problem != "":
			return i.Problem
		}
		return remedyDisk
	case RoleKernel:
		switch {
		case i.Format == FormatELF && i.Problem != "":
			return i.Problem
		case i.Has(RoleDisk):
			return remedyKernelIsDisk
		}
		return remedyKernel
	default:
		return remedyUSB
	}
}
