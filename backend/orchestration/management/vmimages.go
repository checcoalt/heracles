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
	"sync"
	"syscall"
	"time"

	"heracles/backend/domain/deployment"
	"heracles/backend/domain/vmimage"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

var (
	// ErrVMImageExists is returned when a VM image of that name already exists.
	ErrVMImageExists = errors.New("vm image already exists")
	// ErrVMImageNotFound is returned when a named VM image does not exist.
	ErrVMImageNotFound = errors.New("vm image not found")
	// ErrVMImageHeaderTooLong is returned when InspectVMImage is given more
	// than the vmimage.HeaderBytes a verdict reads.
	ErrVMImageHeaderTooLong = errors.New("vm image header too long")
)

// VMImage is one disk image of the shared vm/ library (paths.vm_dir), which a
// vm node's `disk` names by file name.
type VMImage struct {
	// Name is the image's file name under VMDir, e.g. "debian12.qcow2".
	Name string
	// SizeBytes is the file's size on disk.
	SizeBytes int64
	// ModifiedAt is when the file was last modified.
	ModifiedAt time.Time
	// UsedBy lists what names the image as a vm disk or usb image: the
	// shared node types first, then the scenarios, each sorted by id.
	UsedBy []VMImageUser
	// Info is what the file's first bytes say: its format, the roles it can
	// fill and, when one is missing, why and what fixes it.
	vmimage.Info
	// Unreadable is set when the file could not be read at all (permissions,
	// a link that leaves the library, not a regular file); Problem says why.
	Unreadable bool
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
	// the diagnostics' kvm check establishes it.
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

// vmLibrary is the shared vm/ image library: its directory, the largest
// image it stores and the detections of the images already read.
type vmLibrary struct {
	dir      string
	maxBytes int64
	detected *vmImageCache
}

// The problems of an image whose content could not be read.
const (
	problemLink       = "It is a link that leads nowhere or out of the library folder: replace it with the image itself."
	problemNotRegular = "It is not a regular file: replace it with the image itself."
	problemUnreadable = "Heracles cannot read this file: give the user that runs the server read permission on it."
)

// vmImageCache remembers each image's detection by name, valid while the
// file keeps its size and modification time, so a listing opens only the
// images that changed. It lives in memory for the process's life.
type vmImageCache struct {
	mu      sync.Mutex
	entries map[string]vmImageDetection
}

// vmImageDetection is one image's detection and the file state it was read
// from.
type vmImageDetection struct {
	size     int64
	modified time.Time
	info     vmimage.Info
}

// newVMImageCache returns an empty cache.
func newVMImageCache() *vmImageCache {
	return &vmImageCache{entries: map[string]vmImageDetection{}}
}

// get returns the detection of image name read at that size and
// modification time; an entry read from another state is dropped.
func (c *vmImageCache) get(name string, size int64, modified time.Time) (vmimage.Info, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[name]
	if !ok {
		return vmimage.Info{}, false
	}
	if e.size != size || !e.modified.Equal(modified) {
		delete(c.entries, name)
		return vmimage.Info{}, false
	}
	return cloneInfo(e.info), true
}

// put records the detection of image name read at that size and
// modification time.
func (c *vmImageCache) put(name string, size int64, modified time.Time, info vmimage.Info) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[name] = vmImageDetection{size: size, modified: modified, info: cloneInfo(info)}
}

// retain drops the entry of every image not in listed.
func (c *vmImageCache) retain(listed []VMImage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for name := range c.entries {
		if !slices.ContainsFunc(listed, func(img VMImage) bool { return img.Name == name }) {
			delete(c.entries, name)
		}
	}
}

// cloneInfo copies info with its own roles, so a caller never shares the
// cache's slice.
func cloneInfo(info vmimage.Info) vmimage.Info {
	info.UsableAs = slices.Clone(info.UsableAs)
	return info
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
		KVMUsable:      o.kvm.KVMUsable(ctx),
	}, nil
}

// vmImageUsers returns, by image name, the shared node types and then the
// scenarios whose vm nodes name it, each sorted by id. Every scenario is
// loaded once, under its source lock as ControlService.List loads it; one
// that does not load is left out with a warning, so a broken scenario never
// hides the library.
func (o *Library) vmImageUsers(ctx context.Context) (map[string][]VMImageUser, error) {
	users := map[string][]VMImageUser{}
	types, err := o.repo().ListTypes(ctx, "")
	if err != nil {
		return nil, err
	}
	slices.SortFunc(types, func(a, b schema.NodeType) int { return strings.Compare(a.ID, b.ID) })
	for _, t := range types {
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
		return VMImageInspection{}, fmt.Errorf("%w: got %d bytes, a verdict reads the first %d", ErrVMImageHeaderTooLong, len(header), vmimage.HeaderBytes)
	}
	out := VMImageInspection{Info: vmimage.Detect(header)}
	err := o.vmImages().checkNew(ctx, name)
	var invalid invalidVMImageName
	switch {
	case err == nil:
	case errors.Is(err, ErrVMImageExists):
		out.NameProblem, out.NameTaken = err.Error(), true
	case errors.As(err, &invalid):
		out.NameProblem = err.Error()
	default:
		return VMImageInspection{}, err
	}
	return out, nil
}

// NodeVMImage returns what the file a vm node names as its disk or USB
// image is, read as a listing reads it: name is looked up under srcDir (a
// scenario's src/) when it starts with files/, in the shared library
// otherwise, where its detection is kept between calls. A name with no
// file behind it is ErrVMImageNotFound; a file that cannot be read comes
// back Unreadable with the reason, never as an error.
func (o *Library) NodeVMImage(ctx context.Context, srcDir, name string) (VMImage, error) {
	if err := ctx.Err(); err != nil {
		return VMImage{}, err
	}
	if strings.HasPrefix(name, deployment.VMFilesPrefix) {
		// A scenario's own file is read each time: no listing ever drops its entry
		return vmLibrary{dir: srcDir, detected: newVMImageCache()}.one(ctx, name)
	}
	return o.vmImages().one(ctx, name)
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
	return vmLibrary{dir: o.cfg.Paths.VMDir, maxBytes: o.cfg.Management.VMImageMaxBytes, detected: o.vmDetected}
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
	// The root confines every open to the library, links included
	root, err := os.OpenRoot(l.dir)
	if err != nil {
		return nil, fmt.Errorf("open vm image library %q: %w", l.dir, err)
	}
	defer func() { _ = root.Close() }()
	images := make([]VMImage, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := e.Info()
		// An image deleted since ReadDir is simply not listed.
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("stat vm image %q: %w", e.Name(), err)
		}
		img := VMImage{Name: e.Name(), SizeBytes: info.Size(), ModifiedAt: info.ModTime()}
		img.Info, img.Unreadable = l.inspect(ctx, root, e.Name(), info)
		images = append(images, img)
	}
	l.detected.retain(images)
	slices.SortFunc(images, func(a, b VMImage) int { return strings.Compare(a.Name, b.Name) })
	return images, nil
}

// inspect returns what the image at name under root is, from the cache
// while its file is unchanged and from its header otherwise; info is the
// file's own state, a link's when it is one. The second result is true when
// the file could not be read; that outcome is not cached, since fixing a
// permission changes neither size nor time.
func (l vmLibrary) inspect(ctx context.Context, root *os.Root, name string, info fs.FileInfo) (vmimage.Info, bool) {
	// A link is judged by the file it leads to, which must stay in the library
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := root.Stat(name)
		if err != nil {
			logging.FromContext(ctx, nil).Debug("vm image link not followed", "name", name, "error", err)
			return unreadableImage(problemLink), true
		}
		info = target
	}
	if !info.Mode().IsRegular() {
		return unreadableImage(problemNotRegular), true
	}
	if cached, ok := l.detected.get(name, info.Size(), info.ModTime()); ok {
		return cached, false
	}
	logging.Trace(ctx, nil, "read vm image header", "dir", l.dir, "name", name)
	header, err := readImageHeader(root, name)
	if err != nil {
		logging.FromContext(ctx, nil).Debug("vm image not readable", "name", name, "error", err)
		return unreadableImage(problemUnreadable), true
	}
	detected := vmimage.Detect(header)
	l.detected.put(name, info.Size(), info.ModTime(), detected)
	return detected, false
}

// one returns what the image at name under the library is, as a listing
// would say it: ErrVMImageNotFound when nothing has the name, an unreadable
// image when the file cannot be read or name leads out of the library.
func (l vmLibrary) one(ctx context.Context, name string) (VMImage, error) {
	logging.Trace(ctx, nil, "inspect vm image", "dir", l.dir, "name", name)
	root, err := os.OpenRoot(l.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return VMImage{}, fmt.Errorf("vm image %q: %w", name, ErrVMImageNotFound)
	}
	if err != nil {
		return VMImage{}, fmt.Errorf("open vm image folder %q: %w", l.dir, err)
	}
	defer func() { _ = root.Close() }()
	img := VMImage{Name: name}
	info, err := root.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return VMImage{}, fmt.Errorf("vm image %q: %w", name, ErrVMImageNotFound)
	case err != nil:
		// Besides a permission, the root refuses a name that leaves it through a link
		logging.FromContext(ctx, nil).Debug("vm image not reachable", "name", name, "error", err)
		problem := problemLink
		if errors.Is(err, fs.ErrPermission) {
			problem = problemUnreadable
		}
		img.Info, img.Unreadable = unreadableImage(problem), true
		return img, nil
	}
	img.SizeBytes, img.ModifiedAt = info.Size(), info.ModTime()
	img.Info, img.Unreadable = l.inspect(ctx, root, name, info)
	return img, nil
}

// unreadableImage is the detection of a file nobody could read.
func unreadableImage(problem string) vmimage.Info {
	return vmimage.Info{Format: vmimage.FormatUnknown, FormatText: "Unreadable", Problem: problem}
}

// readImageHeader returns the first vmimage.HeaderBytes of image name under
// root, fewer when the file is shorter. It never blocks on a file swapped
// for a pipe since the listing.
func readImageHeader(root *os.Root, name string) ([]byte, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%q is not a regular file", name)
	}
	header := make([]byte, vmimage.HeaderBytes)
	n, err := io.ReadFull(f, header)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	return header[:n], nil
}

// invalidVMImageName is why a name cannot be an image's.
type invalidVMImageName string

// Error returns the reason.
func (e invalidVMImageName) Error() string { return string(e) }

// validateVMImageName rejects any name that could escape the library: it
// must be a bare file name, and not start with "." (dot files are the
// library's staged images).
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
	tmp, err := os.CreateTemp(l.dir, ".tmp-"+name+"-")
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
		return fmt.Errorf("vm image %q exceeds the %d byte limit", name, l.maxBytes)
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
