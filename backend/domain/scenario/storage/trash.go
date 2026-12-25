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
var trashNamePattern = regexp.MustCompile(`^([^/]+)-([0-9]{8}T[0-9]{6}Z)-[0-9a-f]{8}$`)

// purgedPrefix starts the name an entry has while a purge removes it, which is
// no trash entry's.
const purgedPrefix = ".purged-"

// TrashedScenario is a deleted scenario still in the trash.
type TrashedScenario struct {
	// Name identifies the entry.
	Name string
	// Scenario is the id it had.
	Scenario  string
	DeletedAt time.Time
}

// parseTrashName returns the entry a name of the trash describes; false for any
// other name.
func parseTrashName(name string) (TrashedScenario, bool) {
	m := trashNamePattern.FindStringSubmatch(name)
	if m == nil || strings.HasPrefix(name, purgedPrefix) {
		return TrashedScenario{}, false
	}
	at, err := time.Parse(trashTimeFormat, m[2])
	return TrashedScenario{Name: name, Scenario: m[1], DeletedAt: at}, err == nil
}

// trashDir is the trash: beside the scenarios root, so that a move there is
// one rename.
func (r *Repository) trashDir() string {
	return filepath.Join(filepath.Dir(r.root), "trash")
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
	trash := r.trashDir()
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
// since every write replaces those files. It stops with ctx's error once ctx is
// done.
func copyWithoutRuns(ctx context.Context, dir, dst string) error {
	src := filepath.Join(dir, srcRel)
	entries, err := scanTree(src)
	if err != nil {
		return err
	}
	if err := copyTree(ctx, src, filepath.Join(dst, srcRel), entries); err != nil {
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
	entries, err := os.ReadDir(r.trashDir())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read trash: %w", err)
	}
	var out []TrashedScenario
	for _, e := range entries {
		if t, ok := parseTrashName(e.Name()); ok && e.IsDir() {
			out = append(out, t)
		}
	}
	slices.SortStableFunc(out, func(a, b TrashedScenario) int { return b.DeletedAt.Compare(a.DeletedAt) })
	return out, nil
}

// RestoreTrashed moves trash entry name back into the scenarios root as id,
// which must be free (ErrExists). The caller holds id's lock.
func (r *Repository) RestoreTrashed(ctx context.Context, name, id string) error {
	logging.Trace(ctx, nil, "restore scenario from trash", "scenario_id", id, "name", name)
	if err := r.CheckFree(ctx, id); err != nil {
		return err
	}
	return r.takeFromTrash(name, filepath.Join(r.root, id))
}

// PurgeTrashed removes trash entry name for good. It first takes the entry out
// of the trash's names, so one half removed is never listed nor restored: what a
// purge leaves behind goes at the next start (RecoverStaging).
func (r *Repository) PurgeTrashed(ctx context.Context, name string) error {
	logging.Trace(ctx, nil, "purge scenario from trash", "name", name)
	doomed := filepath.Join(r.trashDir(), purgedPrefix+name)
	if err := r.takeFromTrash(name, doomed); err != nil {
		return err
	}
	if err := os.RemoveAll(doomed); err != nil {
		return fmt.Errorf("remove %q from the trash: %w", name, err)
	}
	return nil
}

// takeFromTrash renames trash entry name to target, or fails with ErrNotInTrash
// when there is none. Of two calls for one entry, one succeeds.
func (r *Repository) takeFromTrash(name, target string) error {
	if _, ok := parseTrashName(name); !ok {
		return fmt.Errorf("%q: %w", name, ErrNotInTrash)
	}
	err := os.Rename(filepath.Join(r.trashDir(), name), target)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%q: %w", name, ErrNotInTrash)
	}
	if err != nil {
		return fmt.Errorf("take %q from the trash: %w", name, err)
	}
	return nil
}
