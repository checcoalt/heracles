package management

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"heracles/backend/domain/vmimage"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

var (
	// ErrVMImageExists is returned when a VM image of that name already exists.
	ErrVMImageExists = errors.New("vm image already exists")
	// ErrVMImageNotFound re-exports vmimage.ErrNotFound: no image has the name.
	ErrVMImageNotFound = vmimage.ErrNotFound
)

// VMImage is one disk image of the shared vm/ library (paths.vm_dir), which a
// vm node's `disk` names by file name.
type VMImage struct {
	// Name is the image's file name under VMDir, e.g. "debian12.qcow2".
	Name string
	// UsedBy lists what names the image as a vm disk or usb image: the
	// shared node types first, then the scenarios, each sorted by id.
	UsedBy []VMImageUser
	// File is what the file is: its size, its format, the roles it can fill and,
	// when one is missing, why and what fixes it.
	vmimage.File
}

// VMImageUserKind is the kind of object that uses a disk image.
type VMImageUserKind int

// The kinds of VMImageUser.
const (
	// VMImageUserNodeType is a node type of the shared library, built-in or
	// user-authored.
	VMImageUserNodeType VMImageUserKind = iota + 1
	// VMImageUserScenario is a scenario holding a vm node that names the
	// image, as the node resolves against its type.
	VMImageUserScenario
)

// VMImageUser is one node type or scenario that uses a disk image.
type VMImageUser struct {
	Kind VMImageUserKind
	// ID is the node type's or the scenario's identifier.
	ID string
	// Name is a node type's ui label or a scenario's name; empty when it
	// has none.
	Name string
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
	// KVMUsable reports whether this host can run a vm node under KVM, as
	// the last run of the diagnostics' kvm check found it.
	KVMUsable bool
}

// VMImageInspection is the verdict on a file before it is uploaded: what its
// first bytes say, and whether the library can take it under its name.
type VMImageInspection struct {
	// Info is what the header says, as a listed image's.
	vmimage.Info
	// NameProblem is why an upload under the name would be refused, in the
	// words BeginUpload uses; empty when the name is valid and free.
	NameProblem string
	// NameTaken is set when NameProblem is an image that already has the
	// name.
	NameTaken bool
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
// it is, what it can be used as and the node types and scenarios that use
// it, then the library's folder, its filesystem's size and free space, the
// upload size limit and whether the host can run vm nodes under KVM.
func (o *Library) ListVMImages(ctx context.Context) (VMImageListing, error) {
	if err := ctx.Err(); err != nil {
		return VMImageListing{}, err
	}
	lib := o.vmImages()
	images, err := lib.list(ctx)
	if err != nil {
		return VMImageListing{}, err
	}
	// Without images there is no user to look for.
	if len(images) > 0 {
		users, err := o.vmImageUsers(ctx)
		if err != nil {
			return VMImageListing{}, err
		}
		for i := range images {
			images[i].UsedBy = users[images[i].Name]
		}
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
		KVMUsable:      o.kvm.KVMUsable(),
	}, nil
}

// vmImageUsers returns, by image name, the shared node types and then the
// scenarios whose vm nodes name it, each sorted by id. Every scenario is
// loaded once, under its source lock as ControlService.List loads it. A type
// or a scenario that does not load is left out with a warning, so a broken one
// never hides the library.
func (o *Library) vmImageUsers(ctx context.Context) (map[string][]VMImageUser, error) {
	users := map[string][]VMImageUser{}
	types, err := o.repo().ListTypes(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range types {
		if t.LoadError != "" {
			logging.FromContext(ctx, o.logger).Warn("vm image users: skipping a node type that cannot be used", "type_id", t.ID, "error", t.LoadError)
			continue
		}
		var label string
		if t.Node.UI != nil {
			label = t.Node.UI.Label
		}
		for _, image := range vmImagesOf(t.Node) {
			users[image] = append(users[image], VMImageUser{Kind: VMImageUserNodeType, ID: t.ID, Name: label})
		}
	}
	ids, err := o.repo().IDs(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		var sc *schema.Scenario
		_, err := o.sources.Read(ctx, id, func() error {
			var err error
			sc, err = o.repo().Load(ctx, id)
			return err
		})
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err != nil {
			logging.FromContext(ctx, o.logger).Warn("vm image users: skipping a scenario that does not load", "scenario_id", id, "error", err)
			continue
		}
		for _, image := range scenarioVMImages(sc) {
			users[image] = append(users[image], VMImageUser{Kind: VMImageUserScenario, ID: id, Name: sc.Name})
		}
	}
	return users, nil
}

// scenarioVMImages returns the distinct image names sc's vm nodes use.
func scenarioVMImages(sc *schema.Scenario) []string {
	var images []string
	for _, n := range sc.Nodes {
		for _, image := range vmImagesOf(n) {
			if !slices.Contains(images, image) {
				images = append(images, image)
			}
		}
	}
	return images
}

// vmImagesOf returns the distinct names n gives as its vm disk, usb image
// and initrd. A name under files/ is the scenario's own file: it is returned
// too, and matches no library image.
func vmImagesOf(n schema.Node) []string {
	if n.VM == nil {
		return nil
	}
	var images []string
	for _, name := range []string{n.VM.Disk, n.VM.USBImage, n.VM.Initrd} {
		if name != "" && !slices.Contains(images, name) {
			images = append(images, name)
		}
	}
	return images
}

// InspectVMImage judges a file before it is uploaded as image name: header,
// its first bytes (at most vmimage.HeaderBytes, all of a shorter file),
// gets the verdict a listed image has, and name the checks BeginUpload runs,
// reported in the result rather than as an error. Nothing is read but the
// library's entry of that name, and nothing is written.
func (o *Library) InspectVMImage(ctx context.Context, name string, header []byte) (VMImageInspection, error) {
	if err := ctx.Err(); err != nil {
		return VMImageInspection{}, err
	}
	if len(header) > vmimage.HeaderBytes {
		return VMImageInspection{}, fmt.Errorf("%w: vm image header too long: got %d bytes, a verdict reads the first %d", ErrInvalidContent, len(header), vmimage.HeaderBytes)
	}
	out := VMImageInspection{Info: vmimage.Detect(header)}
	err := o.vmImages().checkNew(ctx, name)
	switch {
	case err == nil:
	case errors.Is(err, ErrVMImageExists):
		out.NameProblem, out.NameTaken = err.Error(), true
	case errors.Is(err, ErrInvalidContent):
		out.NameProblem = err.Error()
	default:
		return VMImageInspection{}, err
	}
	return out, nil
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
		return nil, fmt.Errorf("read vm image library %q: %w", l.dir, err)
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
	slices.SortFunc(images, func(a, b VMImage) int { return strings.Compare(a.Name, b.Name) })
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

// validateVMImageName rejects any name that could escape the library: it
// must be a bare file name the file system takes, and not start with "." (dot
// files are the library's staged images).
func validateVMImageName(name string) error {
	if name == "" {
		return invalidVMImageName("vm image name must not be empty")
	}
	if name != filepath.Base(name) {
		return invalidVMImageName(fmt.Sprintf("vm image name %q must be a bare file name", name))
	}
	if strings.HasPrefix(name, ".") {
		return invalidVMImageName(fmt.Sprintf("vm image name %q must not start with %q", name, "."))
	}
	if len(name) > maxImageNameBytes || strings.ContainsRune(name, 0) {
		return invalidVMImageName(fmt.Sprintf("vm image name %q must be at most %d bytes and hold no NUL", name, maxImageNameBytes))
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

// storeStaged publishes the staged upload at path as image name by linking
// it in place, or by a capped copy when path is on another filesystem.
func (l vmLibrary) storeStaged(ctx context.Context, path, name string) error {
	if err := l.checkNew(ctx, name); err != nil {
		return err
	}
	err := l.publish(ctx, path, name)
	if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	logging.FromContext(ctx, nil).Debug("staged vm image is on another filesystem, copying it", "name", name, "dir", l.dir)
	// #nosec G304 -- path is the backend-generated staging path.
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open staged vm image %q: %w", name, err)
	}
	defer func() { _ = f.Close() }()
	return l.save(ctx, name, f)
}

// save stores src as image name, capped at the library's maxBytes: it is
// written to a hidden temporary file and then linked to its name, so a
// partial image is never visible; an existing image is ErrVMImageExists.
func (l vmLibrary) save(ctx context.Context, name string, src io.Reader) error {
	tmp, err := os.CreateTemp(l.dir, ".tmp-")
	if err != nil {
		return fmt.Errorf("stage vm image %q: %w", name, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	// Copy at most one byte past the cap, so an oversized image is detected
	limit := l.maxBytes
	if limit < math.MaxInt64 {
		limit++
	}
	n, copyErr := io.Copy(tmp, io.LimitReader(src, limit))
	closeErr := tmp.Close()
	switch {
	case copyErr != nil:
		return fmt.Errorf("stage vm image %q: %w", name, copyErr)
	case n > l.maxBytes:
		return fmt.Errorf("vm image %q: %w: over the %d byte limit", name, ErrInvalidContent, l.maxBytes)
	case closeErr != nil:
		return fmt.Errorf("stage vm image %q: %w", name, closeErr)
	}
	return l.publish(ctx, tmp.Name(), name)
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

// remove deletes image name. A name list never returns, such as a
// directory, is ErrVMImageNotFound.
func (l vmLibrary) remove(ctx context.Context, name string) error {
	logging.Trace(ctx, nil, "delete vm image", "dir", l.dir, "name", name)
	if err := validateVMImageName(name); err != nil {
		return err
	}
	dst := filepath.Join(l.dir, name)
	info, err := os.Lstat(dst)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && info.IsDir()) {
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
