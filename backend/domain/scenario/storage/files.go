package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"heracles/backend/domain/scenario"
	"heracles/backend/domain/vcs"
	"heracles/backend/logging"

	"golang.org/x/sys/unix"
)

var (
	// ErrFileNotFound reports a path of the file API with nothing there.
	ErrFileNotFound = errors.New("file not found")
	// ErrNotEditable is returned by ReadFile for a file whose text could not be
	// saved back as it was read: not UTF-8, or over the limit of a write.
	ErrNotEditable = errors.New("cannot be edited; download the file instead")
	// ErrDirNotEmpty is returned by DeleteFile for a directory with entries.
	ErrDirNotEmpty = errors.New("directory not empty")
	// ErrFileExists refuses to make or move an entry onto another.
	ErrFileExists = errors.New("path already exists")
	// ErrUnsafePath is returned by the file API for a path that does not name an
	// entry of src/files/.
	ErrUnsafePath = errors.New("not a path of the scenario's files")
)

// pathEscapesText is the message of the error os.Root returns for a path
// that resolves outside the root; the os package exports no sentinel for it.
const pathEscapesText = "path escapes from parent"

// confined marks err with ErrUnsafePath when an os.Root operation refused a
// path resolving outside the root, and as refused does otherwise; nil and a
// missing file pass through.
func confined(err error) error {
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for e := err; e != nil; e = errors.Unwrap(e) {
		if e.Error() == pathEscapesText {
			return fmt.Errorf("%w: %w", ErrUnsafePath, err)
		}
	}
	return refused(err)
}

// misfitErrnos are the failures of a path that does not fit the tree it names
// or the file system; every other errno is the host's.
var misfitErrnos = []syscall.Errno{syscall.ENOENT, syscall.ENOTDIR, syscall.EISDIR, syscall.EEXIST, syscall.EINVAL, syscall.ENAMETOOLONG, syscall.ELOOP}

// refused marks err, met while storing what a caller sent, with
// scenario.ErrInvalidContent, unless the host failed.
func refused(err error) error {
	var errno syscall.Errno
	if errors.As(err, &errno) && !slices.Contains(misfitErrnos, errno) {
		return err
	}
	return fmt.Errorf("%w: %w", scenario.ErrInvalidContent, err)
}

// The src/-relative paths of the descriptor and of the directory of its node
// types, one <type id>.yaml each.
const (
	DescriptorFile = "scenario.yaml"
	TypesDir       = "nodes"
)

// FilesDir is the src/ subfolder the file API may read and write; the
// descriptor stays off limits.
const FilesDir = "files"

// filesPath returns rel, a path relative to src/ as scenario.yaml writes it
// ("files/plc/x.py"), cleaned. One that does not name an entry under src/files/
// is ErrUnsafePath.
func filesPath(rel string) (string, error) {
	clean := path.Clean(rel)
	if !strings.HasPrefix(clean, FilesDir+"/") {
		return "", fmt.Errorf("%q does not name an entry of %s/: %w", rel, FilesDir, ErrUnsafePath)
	}
	return clean, nil
}

// newFilePath is filesPath for an entry to create, whose name a commit must
// accept too (vcs.PathProblem).
func newFilePath(rel string) (string, error) {
	clean, err := filesPath(rel)
	if err != nil {
		return "", err
	}
	if why := vcs.PathProblem(clean); why != "" {
		return "", fmt.Errorf("%w: %q: %s", scenario.ErrInvalidContent, rel, why)
	}
	return clean, nil
}

// existingScenarioDir returns id's directory, or ErrScenarioNotFound when the
// scenario does not exist.
func (r *Repository) existingScenarioDir(id string) (string, error) {
	dir, err := r.Dir(id)
	if err != nil {
		return "", err
	}
	_, err = os.Stat(filepath.Join(dir, descriptorRel))
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("scenario %q: %w: %w", id, ErrScenarioNotFound, err)
	}
	if err != nil {
		return "", fmt.Errorf("scenario %q: %w", id, err)
	}
	return dir, nil
}

// openSrcRoot opens the src/ of the scenario at dir as an os.Root, resolved
// inside the scenario directory: no operation through it follows a symlink
// out of src/.
func openSrcRoot(dir string) (*os.Root, error) {
	scenarioRoot, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = scenarioRoot.Close() }()
	return scenarioRoot.OpenRoot(srcRel)
}

// filesRoot opens the src/ of scenario id, which the paths of the file API are
// relative to. The caller closes it.
func (r *Repository) filesRoot(id string) (*os.Root, error) {
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return nil, err
	}
	root, err := openSrcRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("scenario %q: %w", id, err)
	}
	return root, nil
}

// filesTarget resolves rel, the path of an entry already there, and opens the
// root it is relative to (filesRoot).
func (r *Repository) filesTarget(id, rel string) (*os.Root, string, error) {
	clean, err := filesPath(rel)
	if err != nil {
		return nil, "", err
	}
	root, err := r.filesRoot(id)
	return root, clean, err
}

// entryError names rel, the entry err was met on: ErrFileNotFound when nothing
// is there, or err as confined marks it.
func entryError(rel string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%q: %w", rel, ErrFileNotFound)
	}
	return fmt.Errorf("%q: %w", rel, confined(err))
}

// openRegular opens the regular file at rel under root and returns its
// fingerprint, refusing anything else.
func openRegular(root *os.Root, rel string) (*os.File, Stamp, error) {
	// Without blocking: a FIFO would wait for a writer
	f, err := root.OpenFile(rel, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, Stamp{}, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("not a file")
	}
	if err != nil {
		_ = f.Close()
		return nil, Stamp{}, err
	}
	return f, stampOf(info), nil
}

// ReadFile returns the text of scenario id's file at rel. One that is not UTF-8
// text, or that a write limited to maxBytes could not store back, is
// ErrNotEditable.
func (r *Repository) ReadFile(ctx context.Context, id, rel string, maxBytes int64) (string, error) {
	logging.Trace(ctx, nil, "read scenario file", "scenario_id", id, "path", rel)
	root, clean, err := r.filesTarget(id, rel)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	f, stamp, err := openRegular(root, clean)
	if err != nil {
		return "", entryError(rel, err)
	}
	defer func() { _ = f.Close() }()
	if stamp.Size > maxBytes {
		return "", fmt.Errorf("%q is %d bytes, over the %d-byte limit: %w", rel, stamp.Size, maxBytes, ErrNotEditable)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return "", entryError(rel, err)
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("%q is not UTF-8: %w", rel, ErrNotEditable)
	}
	return string(data), nil
}

// WriteFile atomically writes content to scenario id's file at rel, creating
// missing parents and replacing a file there; content over maxBytes is refused.
func (r *Repository) WriteFile(ctx context.Context, id, rel string, content []byte, maxBytes int64) error {
	logging.Trace(ctx, nil, "write scenario file", "scenario_id", id, "path", rel, "bytes", len(content))
	if int64(len(content)) > maxBytes {
		return fmt.Errorf("%w: file %q exceeds the %d-byte limit", scenario.ErrInvalidContent, rel, maxBytes)
	}
	clean, err := newFilePath(rel)
	if err != nil {
		return err
	}
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return err
	}
	return confined(writeSourceFile(dir, clean, content))
}

// DownloadFile opens scenario id's file at rel for streaming; the caller closes
// it. An in-place rewrite during the stream fails it with ErrSourceUnstable at
// EOF.
func (r *Repository) DownloadFile(ctx context.Context, id, rel string) (io.ReadCloser, error) {
	logging.Trace(ctx, nil, "open scenario file for download", "scenario_id", id, "path", rel)
	root, clean, err := r.filesTarget(id, rel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, stamp, err := openRegular(root, clean)
	if err != nil {
		return nil, entryError(rel, err)
	}
	return &stableReader{f: f, opened: stamp}, nil
}

// stableReader streams an opened source file and verifies, at EOF, that the
// file was not modified in place while it was read.
type stableReader struct {
	f      *os.File
	opened Stamp
}

// Read reads from the file; at EOF it reports ErrSourceUnstable if the file is
// no longer the one opened.
func (s *stableReader) Read(p []byte) (int, error) {
	n, err := s.f.Read(p)
	if errors.Is(err, io.EOF) {
		if err := unchanged(s.f, s.opened); err != nil {
			return n, fmt.Errorf("download: %w", err)
		}
	}
	return n, err
}

// Close closes the file.
func (s *stableReader) Close() error {
	return s.f.Close()
}

// DeleteFile removes one file, or one empty directory, of scenario id.
func (r *Repository) DeleteFile(ctx context.Context, id, rel string) error {
	logging.Trace(ctx, nil, "delete scenario file", "scenario_id", id, "path", rel)
	root, clean, err := r.filesTarget(id, rel)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	err = root.Remove(clean)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, syscall.ENOTEMPTY):
		return fmt.Errorf("%q: %w", rel, ErrDirNotEmpty)
	default:
		return entryError(rel, err)
	}
}

// MakeDirectory creates one empty directory of scenario id, and any missing
// parents; a path that already exists is ErrFileExists.
func (r *Repository) MakeDirectory(ctx context.Context, id, rel string) error {
	logging.Trace(ctx, nil, "make scenario directory", "scenario_id", id, "path", rel)
	clean, err := newFilePath(rel)
	if err != nil {
		return err
	}
	root, err := r.filesRoot(id)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	err = mkdirWithParents(root, clean)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%q: %w", rel, ErrFileExists)
	}
	if err != nil {
		return fmt.Errorf("create directory %q: %w", rel, confined(err))
	}
	return nil
}

// RenameFile moves a file or directory of scenario id from oldRel to newRel,
// creating parents, and points at it every field of the topology that names it
// or a file under it (schema.Topology.RenameFile). An occupied newRel and a
// directory moved into itself are refused. If the topology cannot be written
// the entry goes back, and so do the bytes of the descriptor and the types.
func (r *Repository) RenameFile(ctx context.Context, id, oldRel, newRel string) error {
	logging.Trace(ctx, nil, "rename scenario file", "scenario_id", id, "from", oldRel, "to", newRel)
	from, err := filesPath(oldRel)
	if err != nil {
		return err
	}
	to, err := newFilePath(newRel)
	if err != nil {
		return err
	}
	dir, err := r.Dir(id)
	if err != nil {
		return err
	}
	root, err := r.filesRoot(id)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	sc, err := r.Load(ctx, id)
	if err != nil {
		return err
	}
	restore, err := keepTopology(dir)
	if err != nil {
		return err
	}
	moveBack, err := moveEntry(root, from, to)
	if err != nil {
		return err
	}
	if !sc.RenameFile(from, to) {
		return nil
	}
	if err := r.SaveTopology(ctx, id, sc.Topology); err != nil {
		return errors.Join(fmt.Errorf("point the nodes at %q: %w", newRel, err), restore(), moveBack())
	}
	return nil
}

// keepTopology reads the descriptor and the type files of the scenario rooted
// at dir, and returns the way to put back what they hold.
func keepTopology(dir string) (func() error, error) {
	src, err := readSource(dir)
	if err != nil {
		return nil, err
	}
	types, err := readTypeFiles(dir)
	if err != nil {
		return nil, err
	}
	return func() error {
		return errors.Join(writeTypes(dir, types), writeIfChanged(dir, DescriptorFile, src.data))
	}, nil
}

// moveEntry moves the entry from, relative to root, to the free path to,
// creating its missing parents, and returns the way to undo both.
func moveEntry(root *os.Root, from, to string) (func() error, error) {
	if _, err := root.Lstat(from); err != nil {
		return nil, entryError(from, err)
	}
	if _, err := root.Lstat(to); err == nil {
		return nil, fmt.Errorf("%q: %w", to, ErrFileExists)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, entryError(to, err)
	}
	if strings.HasPrefix(to, from+"/") {
		return nil, fmt.Errorf("%w: cannot move directory %q into itself", scenario.ErrInvalidContent, from)
	}
	undo, err := mkdirParents(root, to)
	if err != nil {
		return nil, fmt.Errorf("create the folder of %q: %w", to, confined(err))
	}
	if err := root.Rename(from, to); err != nil {
		undo()
		return nil, fmt.Errorf("rename %q to %q: %w", from, to, confined(err))
	}
	return func() error {
		defer undo()
		return root.Rename(to, from)
	}, nil
}

// mkdirWithParents creates the directory rel under root and its missing
// parents, which it removes again if the directory cannot be made.
func mkdirWithParents(root *os.Root, rel string) error {
	undo, err := mkdirParents(root, rel)
	if err != nil {
		return err
	}
	if err := root.Mkdir(rel, dirPerm); err != nil {
		undo()
		return err
	}
	return nil
}

// publishStaged renames the staged file tmpName onto rel under root,
// creating missing parents first and removing them again if the rename
// fails. A file that replaces an executable one is executable.
func publishStaged(root *os.Root, tmpName, rel string) error {
	if old, err := root.Lstat(rel); err == nil && old.Mode().IsRegular() && old.Mode()&0o111 != 0 {
		// #nosec G302 G703 -- a scenario's source is non-secret; its scripts run in containers; tmpName is os.CreateTemp's.
		if err := os.Chmod(tmpName, execPerm); err != nil {
			return err
		}
	}
	undo, err := mkdirParents(root, rel)
	if err != nil {
		return err
	}
	if err := renameInto(root, tmpName, rel); err != nil {
		undo()
		return err
	}
	return nil
}

// renameInto renames the file at the OS path tmpName onto rel under root:
// rel's directory is resolved inside root, and its last element is
// replaced, never followed.
func renameInto(root *os.Root, tmpName, rel string) error {
	dir, err := root.Open(filepath.Dir(rel))
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	// #nosec G115 -- a file descriptor always fits in an int.
	if err := unix.Renameat(unix.AT_FDCWD, tmpName, int(dir.Fd()), filepath.Base(rel)); err != nil {
		return &os.LinkError{Op: "rename", Old: tmpName, New: rel, Err: err}
	}
	return nil
}

// mkdirParents creates every missing ancestor directory of rel under root,
// outermost first, and returns a function that removes exactly the ones it
// created, innermost first. On a failure it removes them itself.
func mkdirParents(root *os.Root, rel string) (func(), error) {
	var missing []string
	for dir := filepath.Dir(rel); dir != "."; dir = filepath.Dir(dir) {
		if _, err := root.Lstat(dir); err == nil {
			break
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		missing = append(missing, dir)
	}
	// Create them outermost first, remembering each for undo.
	var created []string
	undo := func() {
		for i := len(created) - 1; i >= 0; i-- {
			_ = root.Remove(created[i])
		}
	}
	for i := len(missing) - 1; i >= 0; i-- {
		if err := root.Mkdir(missing[i], dirPerm); err != nil {
			undo()
			return nil, err
		}
		created = append(created, missing[i])
	}
	return undo, nil
}
