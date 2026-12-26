package management

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"heracles/backend/domain/scenario/storage"
	"heracles/backend/domain/vmimage"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

var (
	// ErrVMImageExists is returned when a VM image of that name already exists.
	ErrVMImageExists = errors.New("the library already has an image of this name")
	// ErrVMImageNotFound re-exports vmimage.ErrNotFound: no image has the name.
	ErrVMImageNotFound = vmimage.ErrNotFound
)

// VMImage is one disk image of the shared vm/ library (paths.vm_dir), which a
// vm node's `disk` names by file name.
type VMImage struct {
	// Name is the image's file name under VMDir, e.g. "debian12.qcow2".
	Name string
	// File is what the file is: its size, its format, the roles it can fill and,
	// when one is missing, why and what fixes it.
	vmimage.File
}

// VMImageUserKind is the kind of object that uses disk images.
type VMImageUserKind int

// The kinds of VMImageUser.
const (
	// VMImageUserNodeType is a node type of the shared library, built-in or
	// user-authored.
	VMImageUserNodeType VMImageUserKind = iota + 1
	// VMImageUserScenario is a scenario holding a vm node.
	VMImageUserScenario
)

// VMImageUser is one node type or scenario that uses images of the library, or
// that could not be read.
type VMImageUser struct {
	Kind VMImageUserKind
	// ID is the node type's or the scenario's identifier.
	ID string
	// Name is a node type's ui label or a scenario's name; empty when it
	// has none.
	Name string
	// Images are the names it gives as a vm disk, usb image or initrd, once
	// each.
	Images []string
	// LoadError says why it could not be read; it then has no images.
	LoadError string
}

// VMImageListing is the shared vm/ library as ListVMImages reports it.
type VMImageListing struct {
	// Images are the library's images, sorted by name.
	Images []VMImage
	// FreeBytes is the space an upload can still use on the library's
	// filesystem.
	FreeBytes uint64
	// MaxUploadBytes is the largest image an upload may store
	// (management.vm_image_max_bytes).
	MaxUploadBytes int64
	// TotalBytes is the size of the library's filesystem.
	TotalBytes uint64
	// Folder is the library's directory as the configuration names it
	// (paths.vm_dir).
	Folder string
}

// imagePerm is a stored image's mode: the vm runner reads it through a
// read-only bind mount.
const imagePerm = 0o644

// vmLibrary is the shared vm/ image library: its directory and the
// largest image it stores.
type vmLibrary struct {
	dir      string
	maxBytes int64
}

// ListVMImages returns every disk image in the shared vm/ library with what
// it is and what it can be used as, then the library's folder, its filesystem's
// size and free space and the upload size limit.
func (o *Library) ListVMImages(ctx context.Context) (VMImageListing, error) {
	if err := ctx.Err(); err != nil {
		return VMImageListing{}, err
	}
	lib := o.vmImages()
	images, err := lib.list(ctx)
	if err != nil {
		return VMImageListing{}, err
	}
	total, free, err := o.disk.DiskUsage(ctx, lib.dir)
	if err != nil {
		return VMImageListing{}, fmt.Errorf("read the free space of the vm image library: %w", err)
	}
	return VMImageListing{
		Images:         images,
		FreeBytes:      free,
		MaxUploadBytes: lib.maxBytes,
		TotalBytes:     total,
		Folder:         lib.dir,
	}, nil
}

// ListVMImageUsers returns the shared node types and then the scenarios whose vm
// nodes name images of the library, each sorted by id. Every scenario is loaded
// once, as saved, under its source lock. One that does not load is listed with
// why.
func (o *Library) ListVMImageUsers(ctx context.Context) ([]VMImageUser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	types, err := o.repo().ListTypes(ctx)
	if err != nil {
		return nil, err
	}
	var users []VMImageUser
	add := func(u VMImageUser) {
		if len(u.Images) > 0 || u.LoadError != "" {
			users = append(users, u)
		}
	}
	for _, t := range types {
		u := VMImageUser{Kind: VMImageUserNodeType, ID: t.ID, Images: vmImagesOf(t.Node), LoadError: t.LoadError}
		if t.Node.UI != nil {
			u.Name = t.Node.UI.Label
		}
		add(u)
	}
	ids, err := o.repo().IDs(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		u := VMImageUser{Kind: VMImageUserScenario, ID: id}
		_, err := o.sources.Read(ctx, id, func() error {
			sc, err := o.repo().Load(ctx, id)
			if err == nil {
				u.Name, u.Images = sc.Name, vmImagesOf(sc.Nodes...)
			}
			return err
		})
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case errors.Is(err, storage.ErrScenarioNotFound):
			// Deleted since the ids were read
			continue
		case err != nil:
			// A read refused after the load is not known either
			u.Name, u.Images, u.LoadError = "", nil, err.Error()
		}
		add(u)
	}
	return users, nil
}

// vmImagesOf returns the distinct images of the library that nodes give as their
// vm disk, usb image and initrd; one under files/ is the scenario's own.
func vmImagesOf(nodes ...schema.Node) []string {
	var images []string
	for _, n := range nodes {
		n.EachFile(func(use schema.FileUse, name string) string {
			if use == schema.FileVMImage && !strings.Contains(name, "/") && !slices.Contains(images, name) {
				images = append(images, name)
			}
			return name
		})
	}
	return images
}

// DeleteVMImage removes a disk image from the shared vm/ library; a node
// still naming it is refused its next deploy with a missing-image problem.
func (o *Library) DeleteVMImage(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return o.vmImages().remove(ctx, name)
}

// vmImages returns the vm/ library the configuration names.
func (o *Library) vmImages() vmLibrary {
	return vmLibrary{dir: o.cfg.Paths.VMDir, maxBytes: o.cfg.Management.VMImageMaxBytes}
}

// list returns every image directly under the library, sorted by name, with
// what its first bytes say; a directory or a hidden file (a staged image)
// is not one. An image that cannot be read is listed as unreadable.
func (l vmLibrary) list(ctx context.Context) ([]VMImage, error) {
	logging.Trace(ctx, nil, "list vm images", "dir", l.dir)
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		// Not wrapped: a missing library is not a missing image
		return nil, errors.New("read the vm image library: " + err.Error())
	}
	images := make([]VMImage, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		file, err := vmimage.Read(ctx, l.dir, e.Name())
		// An image deleted since ReadDir is simply not listed.
		if errors.Is(err, ErrVMImageNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		images = append(images, VMImage{Name: e.Name(), File: file})
	}
	return images, nil
}

// invalidVMImageName is why a name cannot be an image's.
type invalidVMImageName string

// Error returns the reason.
func (e invalidVMImageName) Error() string { return string(e) }

// Is reports the refusal as an ErrInvalidContent.
func (invalidVMImageName) Is(target error) bool { return target == ErrInvalidContent }

// maxImageNameBytes is the longest file name Linux takes.
const maxImageNameBytes = 255

// validateVMImageName rejects a name for a new image that could escape the
// library or be misread: it must be a bare file name the file system takes,
// without spaces at its ends or control characters, and not start with "." (dot
// files are the library's staged images).
func validateVMImageName(name string) error {
	if name == "" {
		return invalidVMImageName("vm image name must not be empty")
	}
	if strings.ContainsAny(name, "/\\") {
		return invalidVMImageName(fmt.Sprintf("vm image name %q must be a file name, without folders", name))
	}
	if name != strings.TrimSpace(name) {
		return invalidVMImageName(fmt.Sprintf("vm image name %q must not start or end with a space", name))
	}
	if strings.HasPrefix(name, ".") {
		return invalidVMImageName(fmt.Sprintf("vm image name %q must not start with %q", name, "."))
	}
	if len(name) > maxImageNameBytes || strings.ContainsFunc(name, unicode.IsControl) {
		return invalidVMImageName(fmt.Sprintf("vm image name %q must be at most %d bytes and hold no control character", name, maxImageNameBytes))
	}
	return nil
}

// checkNew reports whether an image named name could be stored right now: the
// name must be valid and not already taken (ErrVMImageExists).
func (l vmLibrary) checkNew(ctx context.Context, name string) error {
	logging.Trace(ctx, nil, "check new vm image", "dir", l.dir, "name", name)
	if err := validateVMImageName(name); err != nil {
		return err
	}
	dst := filepath.Join(l.dir, name)
	_, err := os.Lstat(dst)
	if err == nil {
		return fmt.Errorf("vm image %q: %w", name, ErrVMImageExists)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("stat %q: %w", dst, err)
	}
	return nil
}

// publish gives the file at path the image mode and links it as image name,
// never overwriting one (ErrVMImageExists).
func (l vmLibrary) publish(ctx context.Context, path, name string) error {
	logging.Trace(ctx, nil, "publish vm image", "dir", l.dir, "name", name)
	if err := os.Chmod(path, imagePerm); err != nil {
		return fmt.Errorf("publish vm image %q: %w", name, err)
	}
	if err := os.Link(path, filepath.Join(l.dir, name)); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("vm image %q: %w", name, ErrVMImageExists)
		}
		return fmt.Errorf("publish vm image %q: %w", name, err)
	}
	return nil
}

// remove deletes image name. A name list never returns, such as a directory's or
// one in another folder, is ErrVMImageNotFound.
func (l vmLibrary) remove(ctx context.Context, name string) error {
	logging.Trace(ctx, nil, "delete vm image", "dir", l.dir, "name", name)
	dst := filepath.Join(l.dir, name)
	info, err := os.Lstat(dst)
	listable := !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, "/\x00") && len(name) <= maxImageNameBytes
	if !listable || errors.Is(err, fs.ErrNotExist) || (err == nil && info.IsDir()) {
		return fmt.Errorf("vm image %q: %w", name, ErrVMImageNotFound)
	}
	if err != nil {
		return fmt.Errorf("stat %q: %w", dst, err)
	}
	if err := os.Remove(dst); err != nil {
		return fmt.Errorf("remove %q: %w", dst, err)
	}
	return nil
}
