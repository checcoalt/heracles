package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"unicode/utf8"

	"heracles/backend/domain/scenario"
	"heracles/backend/logging"

	"golang.org/x/sys/unix"
)

var (
	// ErrFileNotFound is returned by DeleteFile when the target does not
	// exist.
	ErrFileNotFound = errors.New("file not found")
	// ErrNotText is returned by ReadFile for a file that is not UTF-8 text,
	// which a client could only read, and then save, altered.
	ErrNotText = errors.New("not UTF-8 text; download the file instead")
	// ErrDirNotEmpty is returned by DeleteFile when the target is a
	// non-empty directory.
	ErrDirNotEmpty = errors.New("directory not empty")
	// ErrFileExists is returned by MakeDirectory when the target path
	// already exists.
	ErrFileExists = errors.New("path already exists")
	// ErrUnsafePath is returned by the file API for a path that leaves
	// src/files/, lexically or through a symlink leading out of src/.
	ErrUnsafePath = errors.New("path leaves the scenario's files")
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

// FileEntry is one file or directory under a scenario's src/files/.
type FileEntry struct {
	// Path is relative to src/files/, using forward slashes (e.g.
	// "plc/level_pid.py").
	Path string
	// IsDir marks a directory entry; SizeBytes is 0 for one.
	IsDir bool
	// SizeBytes is the file's size on disk; meaningless for a directory.
	SizeBytes int64
}

// FilesDir is the src/ subfolder the file API may read and write; the
// descriptor stays off limits.
const FilesDir = "files"

// safeFilesPath resolves rel, relative to srcDir (the Plant.Script
// convention, "files/x.py"), refusing a path that leaves srcDir/files/.
func safeFilesPath(srcDir, rel string) (string, error) {
	return safeUnder(srcDir, filepath.Join(srcDir, FilesDir), rel)
}

// safeFilesTreePath resolves rel, relative to srcDir/files/ (the
// ListFiles convention, "plc/x.py"), refusing a path that leaves it.
func safeFilesTreePath(srcDir, rel string) (string, error) {
	filesBase := filepath.Join(srcDir, FilesDir)
	return safeUnder(filesBase, filesBase, rel)
}

// safeUnder joins rel to base and returns the OS path, refusing an absolute
// path, a ".." escape, or a result outside limit.
func safeUnder(base, limit, rel string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(rel))
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("unsafe path %q: %w", rel, ErrUnsafePath)
	}
	full := filepath.Join(base, clean)
	if full != limit && !strings.HasPrefix(full, limit+string(os.PathSeparator)) {
		return "", fmt.Errorf("path %q must be under %s/: %w", rel, FilesDir, ErrUnsafePath)
	}
	return full, nil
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

// srcRelativeOf returns path, an OS path under srcDir, relative to srcDir.
func srcRelativeOf(srcDir, path string) (string, error) {
	rel, err := filepath.Rel(srcDir, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("path %q is outside %s/: %w", path, srcRel, ErrUnsafePath)
	}
	return rel, nil
}

// filesTarget resolves a file-API path of scenario id with resolve (one of
// safeFilesPath, safeFilesTreePath) and opens the scenario's src/ root; it
// returns the root and the path relative to it. The caller closes the root.
func (r *Repository) filesTarget(id, rel string, resolve func(srcDir, rel string) (string, error)) (*os.Root, string, error) {
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return nil, "", err
	}
	srcDir := filepath.Join(dir, srcRel)
	path, err := resolve(srcDir, rel)
	if err != nil {
		return nil, "", err
	}
	inSrc, err := srcRelativeOf(srcDir, path)
	if err != nil {
		return nil, "", err
	}
	root, err := openSrcRoot(dir)
	if err != nil {
		return nil, "", fmt.Errorf("scenario %q: %w", id, err)
	}
	return root, inSrc, nil
}

// ReadFile returns the content of scenario id's file at rel, relative to
// src/ and confined to src/files/.
func (r *Repository) ReadFile(ctx context.Context, id, rel string) (string, error) {
	logging.Trace(ctx, nil, "read scenario file", "scenario_id", id, "path", rel)
	root, path, err := r.filesTarget(id, rel, safeFilesPath)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read script %q: %w", rel, confined(err))
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("file %q: %w", rel, ErrNotText)
	}
	return string(data), nil
}

// WriteFile atomically writes content to scenario id's file at rel,
// relative to src/ and confined to src/files/, creating missing parents;
// content over maxBytes is rejected.
func (r *Repository) WriteFile(ctx context.Context, id, rel, content string, maxBytes int64) error {
	logging.Trace(ctx, nil, "write scenario file", "scenario_id", id, "path", rel, "bytes", len(content))
	if int64(len(content)) > maxBytes {
		return fmt.Errorf("%w: script %q exceeds the %d-byte limit", scenario.ErrInvalidContent, rel, maxBytes)
	}
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return err
	}
	path, err := safeFilesPath(filepath.Join(dir, srcRel), rel)
	if err != nil {
		return err
	}
	return confined(writeSourceFile(dir, path, []byte(content)))
}

// ListFiles returns every file and directory under a scenario's src/files/,
// recursively, sorted by path. A scenario with no src/files/ yet returns an
// empty list, not an error.
func (r *Repository) ListFiles(ctx context.Context, id string) ([]FileEntry, error) {
	logging.Trace(ctx, nil, "list scenario files", "scenario_id", id)
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return nil, err
	}
	base := filepath.Join(dir, srcRel, FilesDir)
	if _, err := os.Stat(base); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("stat %s: %w", FilesDir, err)
	}
	// Walk the tree, recording each entry's size.
	var entries []FileEntry
	walkErr := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == base {
			return nil
		}
		rel, err := filepath.Rel(base, p)
		if err != nil {
			return err
		}
		var size int64
		if !d.IsDir() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			size = info.Size()
		}
		entries = append(entries, FileEntry{Path: filepath.ToSlash(rel), IsDir: d.IsDir(), SizeBytes: size})
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("list files: %w", walkErr)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

// UploadFile atomically writes src to src/files/rel, creating parents and
// overwriting an existing file; an upload over maxBytes is rejected.
func (r *Repository) UploadFile(ctx context.Context, id, rel string, src io.Reader, maxBytes int64) error {
	logging.Trace(ctx, nil, "upload scenario file", "scenario_id", id, "path", rel)
	root, path, err := r.filesTarget(id, rel, safeFilesTreePath)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	// Stage and size-check the payload before touching src/.
	dir, err := r.Dir(id)
	if err != nil {
		return err
	}
	tmpDir, err := ensureLocalTmp(dir)
	if err != nil {
		return err
	}
	tmpName, err := stageReader(tmpDir, src, maxBytes)
	if errors.Is(err, errTooLarge) {
		return fmt.Errorf("%w: file %q exceeds the %d-byte limit", scenario.ErrInvalidContent, rel, maxBytes)
	}
	if err != nil {
		return fmt.Errorf("upload file %q: %w", rel, err)
	}
	if err := publishStaged(root, tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("upload file %q: %w", rel, confined(err))
	}
	return nil
}

// DownloadFile opens src/files/rel for streaming; the caller closes it. An
// in-place rewrite during the stream fails it with ErrSourceUnstable at EOF.
func (r *Repository) DownloadFile(ctx context.Context, id, rel string) (io.ReadCloser, error) {
	logging.Trace(ctx, nil, "open scenario file for download", "scenario_id", id, "path", rel)
	root, path, err := r.filesTarget(id, rel, safeFilesTreePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("file %q: %w", rel, ErrFileNotFound)
		}
		return nil, fmt.Errorf("download file %q: %w", rel, confined(err))
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("download file %q: %w", rel, err)
	}
	if info.IsDir() {
		_ = f.Close()
		return nil, fmt.Errorf("%w: path %q is a directory", scenario.ErrInvalidContent, rel)
	}
	return &stableReader{f: f, rel: rel, opened: stampOf(info)}, nil
}

// stableReader streams an opened source file and verifies, at EOF, that the
// file was not modified in place while it was read.
type stableReader struct {
	f      *os.File
	rel    string
	opened Stamp
}

// Read reads from the file; at EOF it re-stats the file and reports
// ErrSourceUnstable if its fingerprint changed since it was opened.
func (s *stableReader) Read(p []byte) (int, error) {
	n, err := s.f.Read(p)
	if errors.Is(err, io.EOF) {
		info, statErr := s.f.Stat()
		if statErr != nil {
			return n, fmt.Errorf("download file %q: %w", s.rel, statErr)
		}
		if stampOf(info) != s.opened {
			return n, fmt.Errorf("download file %q: %w", s.rel, ErrSourceUnstable)
		}
	}
	return n, err
}

// Close closes the file.
func (s *stableReader) Close() error {
	return s.f.Close()
}

// DeleteFile removes one file, or one empty directory, from a scenario's
// src/files/.
func (r *Repository) DeleteFile(ctx context.Context, id, rel string) error {
	logging.Trace(ctx, nil, "delete scenario file", "scenario_id", id, "path", rel)
	root, path, err := r.filesTarget(id, rel, safeFilesTreePath)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := root.Remove(path); err != nil {
		switch {
		case os.IsNotExist(err):
			return fmt.Errorf("file %q: %w", rel, ErrFileNotFound)
		case errors.Is(err, syscall.ENOTEMPTY):
			return fmt.Errorf("directory %q: %w", rel, ErrDirNotEmpty)
		default:
			return fmt.Errorf("delete %q: %w", rel, confined(err))
		}
	}
	return nil
}

// MakeDirectory creates one empty directory, and any missing parents, under
// a scenario's src/files/. It refuses to overwrite a path that already
// exists.
func (r *Repository) MakeDirectory(ctx context.Context, id, rel string) error {
	logging.Trace(ctx, nil, "make scenario directory", "scenario_id", id, "path", rel)
	root, path, err := r.filesTarget(id, rel, safeFilesTreePath)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if _, err := root.Lstat(path); err == nil {
		return fmt.Errorf("path %q: %w", rel, ErrFileExists)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat %q: %w", rel, confined(err))
	}
	if err := root.MkdirAll(path, dirPerm); err != nil {
		return fmt.Errorf("create directory %q: %w", rel, confined(err))
	}
	return nil
}

// RenameFile moves a file or directory under src/files/ from oldRel to
// newRel, creating parents, refusing an existing newRel and a move of a
// directory into its own subtree.
func (r *Repository) RenameFile(ctx context.Context, id, oldRel, newRel string) error {
	logging.Trace(ctx, nil, "rename scenario file", "scenario_id", id, "from", oldRel, "to", newRel)
	root, oldPath, err := r.filesTarget(id, oldRel, safeFilesTreePath)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	newPath, err := safeFilesTreePath(".", newRel)
	if err != nil {
		return err
	}
	// Check the source exists, the target is free and not inside the source.
	oldInfo, err := root.Lstat(oldPath)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("file %q: %w", oldRel, ErrFileNotFound)
		}
		return fmt.Errorf("stat %q: %w", oldRel, confined(err))
	}
	if _, err := root.Lstat(newPath); err == nil {
		return fmt.Errorf("path %q: %w", newRel, ErrFileExists)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat %q: %w", newRel, confined(err))
	}
	if oldInfo.IsDir() && (newPath == oldPath || strings.HasPrefix(newPath, oldPath+string(os.PathSeparator))) {
		return fmt.Errorf("%w: cannot move directory %q into its own subtree %q", scenario.ErrInvalidContent, oldRel, newRel)
	}
	undo, err := mkdirParents(root, newPath)
	if err != nil {
		return fmt.Errorf("create parent directory for %q: %w", newRel, confined(err))
	}
	if err := root.Rename(oldPath, newPath); err != nil {
		undo()
		return fmt.Errorf("rename %q to %q: %w", oldRel, newRel, confined(err))
	}
	return nil
}

// publishStaged renames the staged file tmpName onto rel under root,
// creating missing parents first and removing them again if the rename
// fails. A file that replaces an executable one is executable.
func publishStaged(root *os.Root, tmpName, rel string) error {
	if old, err := root.Lstat(rel); err == nil && old.Mode().IsRegular() && old.Mode()&0o111 != 0 {
		// #nosec G302 -- a scenario's source is non-secret; its scripts run in containers.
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
