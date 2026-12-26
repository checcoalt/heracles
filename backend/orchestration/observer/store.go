package observer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"heracles/backend/logging"
)

// ErrRunNotFound reports a run id with no recorded run behind it.
var ErrRunNotFound = errors.New("observer run not found")

// ErrFileNotFound reports a path that is not a regular file of the run.
var ErrFileNotFound = errors.New("observer file not found")

// RunInfo describes one recorded run: its run.json and its size on disk.
type RunInfo struct {
	Record
	// LoadError is why run.json could not be read; the rest of Record is then empty,
	// but for the ID and the Started it tells.
	LoadError string
	// SizeBytes is the total size of the run's regular files.
	SizeBytes int64
}

// FileInfo is one regular file of a run.
type FileInfo struct {
	// Path is relative to the run directory, with forward slashes.
	Path string
	// SizeBytes is the file's size.
	SizeBytes int64
}

// ListRuns returns the runs recorded under scenarioDir's observed tree, in no
// order, each as ReadRun gives it. A scenario never recorded has none, and an entry
// without a run.json is not a run. ctx stops the listing and carries the logger.
func ListRuns(ctx context.Context, scenarioDir string) ([]RunInfo, error) {
	entries, err := os.ReadDir(filepath.Join(scenarioDir, DirName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("observer: read %s: %w", DirName, err)
	}
	var runs []RunInfo
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := ReadRun(ctx, scenarioDir, e.Name())
		if errors.Is(err, ErrRunNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		runs = append(runs, info)
	}
	logging.Trace(ctx, nil, "observer runs listed", "dir", scenarioDir, "runs", len(runs))
	return runs, nil
}

// ReadRun reads run id of scenarioDir: its run.json and its size, which a closed run
// has in run.json and any other is measured for. A missing run, an invalid id or a
// directory without a run.json is ErrRunNotFound; a run.json that cannot be read is
// told in LoadError, and files that cannot be measured in the Notes. ctx carries the
// logger.
func ReadRun(ctx context.Context, scenarioDir, id string) (RunInfo, error) {
	info, err := readRecord(ctx, scenarioDir, id)
	if err != nil {
		return RunInfo{}, err
	}
	if info.Closed != nil && info.Closed.FilesBytes > 0 {
		info.SizeBytes += info.Closed.FilesBytes
		return info, nil
	}
	size, err := filesSize(filepath.Join(scenarioDir, DirName, id))
	if err != nil {
		info.Notes = append(info.Notes, fmt.Sprintf("the size of the run is not known: %v", err))
	}
	info.SizeBytes += size
	return info, nil
}

// ReadRunFiles is ReadRun with the run's files, as ListFiles gives them; its size is
// theirs. ctx carries the logger.
func ReadRunFiles(ctx context.Context, scenarioDir, id string) (RunInfo, []FileInfo, error) {
	info, err := readRecord(ctx, scenarioDir, id)
	if err != nil {
		return RunInfo{}, nil, err
	}
	files, err := ListFiles(ctx, scenarioDir, id)
	info.SizeBytes = sizeOf(files)
	return info, files, err
}

// readRecord is ReadRun with the size of run.json alone.
func readRecord(ctx context.Context, scenarioDir, id string) (RunInfo, error) {
	dir, err := runDir(scenarioDir, id)
	if err != nil {
		return RunInfo{}, err
	}
	var info RunInfo
	// #nosec G304 -- dir is a validated run directory under the observed tree.
	data, err := os.ReadFile(filepath.Join(dir, runFile))
	if errors.Is(err, fs.ErrNotExist) {
		return RunInfo{}, fmt.Errorf("run %q: %w", id, ErrRunNotFound)
	}
	if err == nil {
		err = json.Unmarshal(data, &info.Record)
	}
	if err != nil {
		info = RunInfo{LoadError: fmt.Sprintf("%s cannot be read: %v", runFile, err)}
		// The id is the UTC second of the deploy, or what a hand made of it
		info.Started, _ = time.Parse(idLayout, strings.SplitN(id, "-", 2)[0])
	}
	info.ID, info.SizeBytes = id, int64(len(data))
	logging.Trace(ctx, nil, "observer run read", "run", id)
	return info, nil
}

// sizeOf sums the sizes of files.
func sizeOf(files []FileInfo) int64 {
	var total int64
	for _, f := range files {
		total += f.SizeBytes
	}
	return total
}

// ListFiles returns every regular file of run id, directory by directory in name
// order. Links and other special files are left out, so nothing listed points outside
// the run. ctx carries the logger.
func ListFiles(ctx context.Context, scenarioDir, id string) ([]FileInfo, error) {
	root, err := openRun(scenarioDir, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	var files []FileInfo
	err = walkRun(root, func(name string, size int64) error {
		files = append(files, FileInfo{Path: name, SizeBytes: size})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("observer: list run %q: %w", id, err)
	}
	logging.Trace(ctx, nil, "observer run files listed", "run", id, "files", len(files))
	return files, nil
}

// OpenFile opens one file of run id, by the path ListFiles reported, from its byte
// offset on; past its end there is nothing to read. Any other path, one that leaves
// the run or names a link or a directory included, is ErrFileNotFound. ctx carries
// the logger.
func OpenFile(ctx context.Context, scenarioDir, id, name string, offset int64) (io.ReadCloser, error) {
	root, err := openRun(scenarioDir, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := openRegular(root, name)
	if err != nil {
		return nil, err
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("observer: read %q from byte %d: %w", name, offset, err)
	}
	logging.Trace(ctx, nil, "observer run file opened", "run", id, "path", name, "offset", offset)
	return f, nil
}

// DeleteRun removes run id of scenarioDir and returns the bytes it held.
// ctx carries the logger.
func DeleteRun(ctx context.Context, scenarioDir, id string) (int64, error) {
	files, err := ListFiles(ctx, scenarioDir, id)
	// Files that go while they are listed are another deletion's of the same run
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	size := sizeOf(files)
	if err := os.RemoveAll(filepath.Join(scenarioDir, DirName, id)); err != nil {
		return 0, fmt.Errorf("observer: delete run %q: %w", id, err)
	}
	logging.Trace(ctx, nil, "observer run deleted", "run", id, "size_bytes", size)
	return size, nil
}

// runDir returns run id's directory, or ErrRunNotFound for an id that is not
// a single path element or names no directory.
func runDir(scenarioDir, id string) (string, error) {
	notFound := fmt.Errorf("run %q: %w", id, ErrRunNotFound)
	if id == "" || id == "." || id == ".." || filepath.Base(id) != id {
		return "", notFound
	}
	dir := filepath.Join(scenarioDir, DirName, id)
	lst, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", notFound
	}
	if err != nil {
		return "", fmt.Errorf("observer: run %q: %w", id, err)
	}
	if !lst.IsDir() {
		return "", notFound
	}
	return dir, nil
}

// openRun opens the directory of run id, so that no path given to it leaves the run.
// The errors are runDir's.
func openRun(scenarioDir, id string) (*os.Root, error) {
	dir, err := runDir(scenarioDir, id)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("observer: open run %q: %w", id, err)
	}
	return root, nil
}

// openRegular opens the regular file name of root; a name that leaves root or names
// anything else, a link included, is ErrFileNotFound.
func openRegular(root *os.Root, name string) (*os.File, error) {
	notFound := fmt.Errorf("file %q: %w", name, ErrFileNotFound)
	if !filepath.IsLocal(name) {
		return nil, notFound
	}
	lst, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || err == nil && !lst.Mode().IsRegular() {
		return nil, notFound
	}
	if err != nil {
		return nil, fmt.Errorf("observer: open file: %w", err)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, fmt.Errorf("observer: open file: %w", err)
	}
	return f, nil
}

// filesSize sums the sizes of the files of the run directory dir but run.json.
func filesSize(dir string) (int64, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, fmt.Errorf("observer: size of the run: %w", err)
	}
	defer func() { _ = root.Close() }()
	var total int64
	err = walkRun(root, func(name string, size int64) error {
		if name != runFile {
			total += size
		}
		return nil
	})
	if err != nil {
		return total, fmt.Errorf("observer: size of the run: %w", err)
	}
	return total, nil
}

// walkRun calls visit with the path and size of every regular file of the run root,
// which are the run's files: a link is none, nor is the temporary file a live run
// rewrites run.json through. A file gone since its directory was read is an error.
func walkRun(root *os.Root, visit func(name string, size int64) error) error {
	return fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() || strings.HasPrefix(name, runTempPrefix) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return visit(name, info.Size())
	})
}
