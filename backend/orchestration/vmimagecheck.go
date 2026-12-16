package orchestration

import (
	"context"
	"errors"
	"fmt"

	"heracles/backend/domain/scenario"
	"heracles/backend/domain/vmimage"
	"heracles/backend/orchestration/management"
	"heracles/backend/schema"
)

// NodeVMImages tells what the file a vm node names as its disk, USB image
// or initrd is (the management library): management.ErrVMImageNotFound when nothing
// has the name, an unreadable image when the file cannot be read.
type NodeVMImages interface {
	NodeVMImage(ctx context.Context, srcDir, name string) (management.VMImage, error)
}

// UseVMImages installs the reader of the vm nodes' image files, which every
// later check and deploy judges them through; call it once before serving
// (its implementation is built over o).
func (o *Orchestrator) UseVMImages(images NodeVMImages) {
	o.vmImages = images
}

// vmImageProblems reports, for each vm node in order, a disk, kernel, USB
// image or initrd that does not exist or cannot be read, and a disk, kernel
// or USB image of a format the vm runner cannot use that way: it opens a
// disk as a qcow2, hands a kernel to QEMU's -kernel and attaches a USB
// image raw. An initrd is any file, so its format is not judged. Files
// under files/ are read from srcDir. Only each file's header is read.
func (o *Orchestrator) vmImageProblems(ctx context.Context, srcDir string, nodes []schema.Node) ([]ScenarioProblem, error) {
	if o.vmImages == nil {
		return nil, nil
	}
	var out []ScenarioProblem
	for _, n := range nodes {
		if n.VM == nil {
			continue
		}
		vm := n.VM.WithDefaults()
		uses := []vmImageUse{{scenario.VMImageDisk, vmimage.RoleDisk, vm.Disk}}
		if vm.Boot == schema.VMBootKernel {
			uses[0] = vmImageUse{scenario.VMImageKernel, vmimage.RoleKernel, vm.Disk}
		}
		if vm.USBImage != "" {
			uses = append(uses, vmImageUse{scenario.VMImageUSB, vmimage.RoleUSB, vm.USBImage})
		}
		if vm.Initrd != "" {
			uses = append(uses, vmImageUse{use: scenario.VMImageInitrd, name: vm.Initrd})
		}
		for _, u := range uses {
			problem, ok, err := o.vmImageProblem(ctx, srcDir, n.Name, u)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, problem)
			}
		}
	}
	return out, nil
}

// vmImageUse is one file a vm node names: what the node uses it as, the
// role the file must fill for that (none for a use any file fills), and its
// name.
type vmImageUse struct {
	use  scenario.VMImageUse
	role vmimage.Role
	name string
}

// vmImageProblem judges one file of node; ok is false when the file can be
// used as the node uses it.
func (o *Orchestrator) vmImageProblem(ctx context.Context, srcDir, node string, u vmImageUse) (ScenarioProblem, bool, error) {
	img, err := o.vmImages.NodeVMImage(ctx, srcDir, u.name)
	switch {
	case errors.Is(err, management.ErrVMImageNotFound):
		return scenario.VMImageMissingProblem(node, u.use, u.name), true, nil
	case err != nil:
		return ScenarioProblem{}, false, fmt.Errorf("node %q: inspect vm image %q: %w", node, u.name, err)
	case img.Unreadable:
		return scenario.VMImageUnreadableProblem(node, u.use, u.name, img.Problem), true, nil
	case u.role != 0 && !img.Has(u.role):
		return scenario.VMImageUnusableProblem(node, u.use, u.name, img.FormatText, img.Remedy(u.role)), true, nil
	}
	return ScenarioProblem{}, false, nil
}
