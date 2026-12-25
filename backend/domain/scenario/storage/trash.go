package storage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"heracles/backend/logging"
)

// A deleted scenario's directory moves, whole, to the trash beside the
// scenarios root, under a name that says which scenario it was and when. An
// unlinked one leaves a copy there, with its Git area.

// ErrNotInTrash reports a name that names no scenario in the trash.
var ErrNotInTrash = errors.New("no such scenario in the trash")

// trashTimeFormat is the UTC time in a trash entry's name.
const trashTimeFormat = "20060102T150405Z"

// trashNamePattern is a trash entry's name: scenario id, time, random suffix.
var trashNamePattern = regexp.MustCompile(`^([A-Za-z0-9_.-]+)-([0-9]{8}T[0-9]{6}Z)-[0-9a-f]{8}$`)

// TrashedScenario is a deleted scenario still in the trash.
type TrashedScenario struct {
	// Name identifies the entry.
	Name string
	// Scenario is the id it had.
	Scenario  string
	DeletedAt time.Time
}

// trashDir is the trash: beside the scenarios root, so that a move there is
// one rename.
func (r *Repository) trashDir() (string, error) {
	root, err := filepath.Abs(r.root)
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(root), "trash"), nil
}

// Delete moves scenario id's directory to the trash and returns the entry's
// name, refusing an id that does not name an existing scenario.
func (r *Repository) Delete(ctx context.Context, id string) (string, error) {
	logging.Trace(ctx, nil, "delete scenario", "scenario_id", id)
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return "", err
	}
	entry, err := r.moveToTrash(dir, id)
	if err != nil {
		return "", fmt.Errorf("delete scenario %q: %w", id, err)
	}
	return filepath.Base(entry), nil
}

// moveToTrash renames dir, scenario id's or a copy of it, into the trash and
// returns the entry's path.
func (r *Repository) moveToTrash(dir, id string) (string, error) {
	trash, err := r.trashDir()
	if err != nil {
		return "", err
	}
	suffix, err := randomHex(4)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(trash, dirPerm); err != nil {
		return "", err
	}
	entry := filepath.Join(trash, fmt.Sprintf("%s-%s-%s", id, time.Now().UTC().Format(trashTimeFormat), suffix))
	return entry, os.Rename(dir, entry)
}

// Unlink takes scenario id's Git area away and keeps everything else. The
// trash gets the scenario as it was, its recorded runs apart: a copy of its
// sources, secrets and identity, with the Git area itself. A process killed
// before the last step leaves the scenario linked, and that copy without a
// Git area. The caller holds the scenario lock.
func (r *Repository) Unlink(ctx context.Context, id string) error {
	logging.Trace(ctx, nil, "unlink scenario", "scenario_id", id)
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return err
	}
	if err := requireUnlinked(id, dir); err == nil {
		return fmt.Errorf("scenario %q: %w", id, ErrNotLinked)
	} else if !errors.Is(err, ErrAlreadyLinked) {
		return err
	}
	copied, err := newLocalTmpDir(dir, "unlinked-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(copied) }()
	if err := copyWithoutRuns(ctx, dir, copied); err != nil {
		return fmt.Errorf("unlink scenario %q: %w", id, err)
	}
	entry, err := r.moveToTrash(copied, id)
	if err != nil {
		return fmt.Errorf("unlink scenario %q: %w", id, err)
	}
	if err := os.Rename(filepath.Join(dir, gitRel), filepath.Join(entry, gitRel)); err != nil {
		return errors.Join(fmt.Errorf("unlink scenario %q: %w", id, err), os.RemoveAll(entry))
	}
	return nil
}

// copyWithoutRuns copies the sources, the secrets and the identity of the
// scenario rooted at dir into the empty directory dst. The last two are linked,
// since every write replaces those files, and so is an entry of the sources
// that is no file or directory. It stops with ctx's error once ctx is done.
func copyWithoutRuns(ctx context.Context, dir, dst string) error {
	src := filepath.Join(dir, srcRel)
	if err := filepath.WalkDir(src, func(path string, e fs.DirEntry, err error) error {
		if err = errors.Join(err, ctx.Err()); err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, srcRel, rel)
		switch {
		case e.IsDir():
			return os.Mkdir(target, dirPerm)
		case !e.Type().IsRegular():
			return os.Link(path, target) // #nosec G122 -- the entry itself is linked, never followed, into a private directory
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		_, err = copyVerified(path, target, stampOf(info))
		return err
	}); err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(dst, localRel), dirPerm); err != nil {
		return err
	}
	for _, rel := range []string{instanceRel, secretsRel} {
		if err := os.Link(filepath.Join(dir, rel), filepath.Join(dst, rel)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return os.Chmod(dst, dirPerm)
}

// ListTrash lists the deleted scenarios, newest first.
func (r *Repository) ListTrash(ctx context.Context) ([]TrashedScenario, error) {
	logging.Trace(ctx, nil, "list trash")
	trash, err := r.trashDir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(trash)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read trash: %w", err)
	}
	var out []TrashedScenario
	for _, e := range entries {
		m := trashNamePattern.FindStringSubmatch(e.Name())
		if m == nil || !e.IsDir() {
			continue
		}
		at, err := time.Parse(trashTimeFormat, m[2])
		if err != nil {
			continue
		}
		out = append(out, TrashedScenario{Name: e.Name(), Scenario: m[1], DeletedAt: at})
	}
	slices.SortFunc(out, func(a, b TrashedScenario) int {
		if c := b.DeletedAt.Compare(a.DeletedAt); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

// RestoreTrashed moves trash entry name back into the scenarios root as id,
// which must be free (ErrExists). The caller holds id's lock.
func (r *Repository) RestoreTrashed(ctx context.Context, name, id string) error {
	logging.Trace(ctx, nil, "restore scenario from trash", "scenario_id", id, "name", name)
	path, err := r.trashedPath(name)
	if err != nil {
		return err
	}
	if err := r.CheckImportTarget(ctx, id); err != nil {
		return err
	}
	if err := os.Rename(path, filepath.Join(r.root, id)); err != nil {
		return fmt.Errorf("restore scenario %q: %w", id, err)
	}
	return nil
}

// PurgeTrashed removes trash entry name for good.
func (r *Repository) PurgeTrashed(ctx context.Context, name string) error {
	logging.Trace(ctx, nil, "purge scenario from trash", "name", name)
	path, err := r.trashedPath(name)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(path); err != nil {
		return fmt.Errorf("remove %q from the trash: %w", name, err)
	}
	return nil
}

// trashedPath returns the directory of trash entry name, or ErrNotInTrash.
func (r *Repository) trashedPath(name string) (string, error) {
	trash, err := r.trashDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(trash, name)
	if !trashNamePattern.MatchString(name) {
		return "", fmt.Errorf("%q: %w", name, ErrNotInTrash)
	}
	if info, err := os.Lstat(path); err != nil || !info.IsDir() {
		return "", fmt.Errorf("%q: %w", name, ErrNotInTrash)
	}
	return path, nil
}
