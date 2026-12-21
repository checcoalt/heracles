package observer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"heracles/backend/logging"
)

// ErrRunNotFound reports a run id with no recorded run behind it.
var ErrRunNotFound = errors.New("observer run not found")

// ErrFileNotFound reports a path that is not a regular file of the run.
var ErrFileNotFound = errors.New("observer file not found")

// RunInfo describes one recorded run: its run.json and its size on disk.
type RunInfo struct {
	// Scenario and ID name the run.
	Scenario string
	ID       string
	// FormatVersion is the layout version the run was written with.
	FormatVersion int
	// Revision is the scenario source revision the run deployed.
	Revision string
	// Source identifies the deployed sources by content and commit; nil for
	// a run recorded without it.
	Source *Source
	// Started is when the deploy opened the run.
	Started time.Time
	// Start is the instant the simulated nodes took their first step at;
	// nil for a run that ended before the scenario was ready.
	Start *RunStart
	// Closed and CloseReason record the orderly teardown that ended the run;
	// both are zero for a run in progress or cut short by a crash.
	Closed      time.Time
	CloseReason CloseReason
	// Truncated marks a run that hit its byte budget.
	Truncated bool
	// Notes are what the observer could not collect, one line each.
	Notes []string
	// NodeExits are the containers that stopped on their own, in order.
	NodeExits []NodeExit
	// ConditioningChanges are the links' conditioning changes, in order.
	ConditioningChanges []ConditioningChange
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

// ListRuns returns the runs recorded under scenarioDir's observed tree,
// newest first. A scenario never deployed has none; an entry without a
// readable run.json is not a run and is left out.
// ctx carries the logger.
func ListRuns(ctx context.Context, scenarioDir string) ([]RunInfo, error) {
	entries, err := os.ReadDir(filepath.Join(scenarioDir, DirName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("observer: read %s: %w", DirName, err)
	}
	var runs []RunInfo
	for _, e := range entries {
		if !e.IsDir() {
			continue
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
	slices.SortFunc(runs, func(a, b RunInfo) int { return b.Started.Compare(a.Started) })
	logging.Trace(ctx, nil, "observer runs listed", "dir", scenarioDir, "runs", len(runs))
	return runs, nil
}

// ReadRun reads run id of scenarioDir: its run.json and its size. A missing
// run, an invalid id, or a run.json that does not parse is ErrRunNotFound.
// ctx carries the logger.
func ReadRun(ctx context.Context, scenarioDir, id string) (RunInfo, error) {
	dir, err := runDir(scenarioDir, id)
	if err != nil {
		return RunInfo{}, err
	}
	rec, err := readRecord(dir)
	if err != nil {
		return RunInfo{}, fmt.Errorf("run %q: %w", id, ErrRunNotFound)
	}
	size, err := dirSize(dir)
	if err != nil {
		return RunInfo{}, err
	}
	logging.Trace(ctx, nil, "observer run read", "run", id, "size_bytes", size)
	return rec.info(id, size), nil
}

// readRecord reads and decodes the run.json of the run directory dir.
func readRecord(dir string) (record, error) {
	// #nosec G304 -- dir is a validated run directory under the observed tree.
	data, err := os.ReadFile(filepath.Join(dir, runFile))
	if err != nil {
		return record{}, err
	}
	var rec record
	err = json.Unmarshal(data, &rec)
	return rec, err
}

// info is the RunInfo of the run id, whose files hold size bytes.
func (rec record) info(id string, size int64) RunInfo {
	info := RunInfo{
		Scenario: rec.Scenario, ID: id, FormatVersion: rec.FormatVersion,
		Revision: rec.Revision, Source: rec.Source, Started: rec.Started, Start: rec.Start,
		Truncated: rec.Truncated, Notes: rec.Notes, NodeExits: rec.NodeExits,
		ConditioningChanges: rec.ConditioningChanges, SizeBytes: size,
	}
	if rec.Closed != nil {
		info.Closed, info.CloseReason = rec.Closed.At, rec.Closed.Reason
	}
	return info
}

// ListFiles returns every regular file of run id, sorted by path. Links and
// other special files are left out, so nothing listed points outside the run.
// ctx carries the logger.
func ListFiles(ctx context.Context, scenarioDir, id string) ([]FileInfo, error) {
	dir, err := runDir(scenarioDir, id)
	if err != nil {
		return nil, err
	}
	var files []FileInfo
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if skip, err := walkSkip(p, dir, d, err); skip || err != nil {
			return err
		}
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		files = append(files, FileInfo{Path: filepath.ToSlash(rel), SizeBytes: info.Size()})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("observer: list run %q: %w", id, err)
	}
	logging.Trace(ctx, nil, "observer run files listed", "run", id, "files", len(files))
	return files, nil
}

// OpenFile opens one file of run id, by the path ListFiles reported. The
// path resolves inside the run directory through an os.Root; a path that
// leaves the run, names no file, or names a link or a directory is
// ErrFileNotFound.
// ctx carries the logger.
func OpenFile(ctx context.Context, scenarioDir, id, rel string) (io.ReadCloser, error) {
	dir, err := runDir(scenarioDir, id)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("run %q: %w", id, ErrRunNotFound)
	}
	defer func() { _ = root.Close() }()
	// A rooted, cleaned path names the same file relative to the run
	name := strings.TrimPrefix(path.Clean("/"+rel), "/")
	if name == "" {
		return nil, fmt.Errorf("file %q: %w", rel, ErrFileNotFound)
	}
	// Refuse a link at the target itself, and anything but a regular file
	lst, err := root.Lstat(name)
	if err != nil || !lst.Mode().IsRegular() {
		return nil, fmt.Errorf("file %q: %w", rel, ErrFileNotFound)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, fmt.Errorf("file %q: %w", rel, ErrFileNotFound)
	}
	logging.Trace(ctx, nil, "observer run file opened", "run", id, "path", name)
	return f, nil
}

// DeleteRun removes run id of scenarioDir and returns the bytes it held.
// ctx carries the logger.
func DeleteRun(ctx context.Context, scenarioDir, id string) (int64, error) {
	dir, err := runDir(scenarioDir, id)
	if err != nil {
		return 0, err
	}
	size, err := dirSize(dir)
	if err != nil {
		return 0, err
	}
	if err := os.RemoveAll(dir); err != nil {
		return 0, fmt.Errorf("observer: delete run %q: %w", id, err)
	}
	logging.Trace(ctx, nil, "observer run deleted", "run", id, "size_bytes", size)
	return size, nil
}

// runDir returns run id's directory, or ErrRunNotFound for an id that is not
// a single path element or names no directory.
func runDir(scenarioDir, id string) (string, error) {
	if id == "" || id == "." || id == ".." || filepath.Base(id) != id {
		return "", fmt.Errorf("run %q: %w", id, ErrRunNotFound)
	}
	dir := filepath.Join(scenarioDir, DirName, id)
	lst, err := os.Lstat(dir)
	if err != nil || !lst.IsDir() {
		return "", fmt.Errorf("run %q: %w", id, ErrRunNotFound)
	}
	return dir, nil
}

// dirSize sums the sizes of the regular files under dir.
func dirSize(dir string) (int64, error) {
	var total int64
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if skip, err := walkSkip(p, dir, d, err); skip || err != nil {
			return err
		}
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("observer: size of %s: %w", dir, err)
	}
	return total, nil
}

// walkSkip decides, for one entry of a walk of the run directory dir, whether
// to pass over it: anything but a regular file, the temporary file a live run
// rewrites run.json through, or an entry gone since the directory was read.
// A walk error on dir itself is returned.
func walkSkip(p, dir string, d fs.DirEntry, err error) (bool, error) {
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && p != dir {
			return true, nil
		}
		return true, err
	}
	return !d.Type().IsRegular() || isRunTemp(d.Name()), nil
}

// isRunTemp reports whether name is a temporary copy of run.json that a
// live run writes and renames, never part of the run.
func isRunTemp(name string) bool {
	return strings.HasPrefix(name, runFile+".tmp-")
}
