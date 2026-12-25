package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"heracles/backend/domain/vcs"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// snapshotPrefix names each snapshot directory under a scenario's
// .heracles/snapshots/.
const snapshotPrefix = "snap-"

// Snapshot is a point-in-time copy of a scenario's src/ that an export or a
// deploy reads instead of the live tree: a tree of hard links (copies where
// linking fails). Heracles writes by rename, so only an outside in-place edit reaches it.
type Snapshot struct {
	id string
	// root is laid out as a scenario directory: src/ and, when the scenario
	// stores some, its secrets.
	root string
	// entries are the entries of the snapshot's src/, sorted by path, with their
	// fingerprint as it was when the snapshot was verified.
	entries []SourceEntry
}

// SrcDir is the snapshot's src/ directory: the source tree a consumer reads.
func (s *Snapshot) SrcDir() string {
	return filepath.Join(s.root, srcRel)
}

// Remove deletes the snapshot, warning when it cannot: what stays goes at the
// scenario's first access after a restart (RecoverLocal). It is idempotent.
func (s *Snapshot) Remove(ctx context.Context) {
	logging.Trace(ctx, nil, "remove snapshot", "scenario_id", s.id, "dir", s.root)
	if err := os.RemoveAll(s.root); err != nil {
		logging.FromContext(ctx, nil).Warn("cannot remove a snapshot", "scenario_id", s.id, "path", s.root, "error", err)
	}
}

// CreateSnapshot builds a snapshot of scenario id, its stored secrets included,
// from the state the caller just observed, which must pass its Check, failing
// with ErrSourceUnstable when an entry no longer matches its fingerprint. The
// caller holds the scenario's lock, and must Remove the snapshot.
func (r *Repository) CreateSnapshot(ctx context.Context, id string, state SourceState) (*Snapshot, error) {
	if err := state.Check(); err != nil {
		return nil, fmt.Errorf("scenario %q: %w", id, err)
	}
	dir, err := r.ExistingDir(id)
	if err != nil {
		return nil, err
	}
	// Create the snapshot directory, removed again on any failure.
	parent := filepath.Join(dir, snapshotsRel)
	if err := os.MkdirAll(parent, dirPerm); err != nil {
		return nil, fmt.Errorf("prepare snapshot of scenario %q: %w", id, err)
	}
	root, err := os.MkdirTemp(parent, snapshotPrefix)
	if err != nil {
		return nil, fmt.Errorf("prepare snapshot of scenario %q: %w", id, err)
	}
	snap := &Snapshot{id: id, root: root}
	ok := false
	defer func() {
		if !ok {
			snap.Remove(ctx)
		}
	}()
	srcDir := filepath.Join(dir, srcRel)
	for _, d := range []string{snap.SrcDir(), filepath.Join(root, localRel)} {
		if err := os.Mkdir(d, dirPerm); err != nil {
			return nil, fmt.Errorf("prepare snapshot of scenario %q: %w", id, err)
		}
	}
	// The secrets are copied as they are, for whoever needs them to decode.
	// #nosec G304 -- a fixed name under a validated scenario directory.
	secrets, err := os.ReadFile(filepath.Join(dir, secretsRel))
	if err == nil {
		// #nosec G703 -- a fixed name in the snapshot's own directory.
		err = os.WriteFile(filepath.Join(root, secretsRel), secrets, secretPerm)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("snapshot the secrets of scenario %q: %w", id, err)
	}
	// Reproduce the entries (sorted, so directories come first).
	for _, e := range state.Entries {
		if err := snap.addEntry(srcDir, e); err != nil {
			return nil, fmt.Errorf("snapshot scenario %q: %w", id, err)
		}
	}
	ok = true
	logging.Trace(ctx, nil, "snapshot created", "scenario_id", id, "dir", snap.SrcDir(), "entries", len(state.Entries))
	return snap, nil
}

// addEntry reproduces one source entry under the snapshot's src/.
func (s *Snapshot) addEntry(srcDir string, e SourceEntry) error {
	source := filepath.Join(srcDir, filepath.FromSlash(e.Path))
	target := filepath.Join(s.SrcDir(), filepath.FromSlash(e.Path))
	var err error
	if e.Stamp.Mode.IsDir() {
		err = os.Mkdir(target, dirPerm)
	} else {
		e.Stamp, err = linkOrCopy(source, target, e.Stamp)
	}
	if err != nil {
		return wrapPath(e.Path, err)
	}
	s.entries = append(s.entries, e)
	return nil
}

// linkOrCopy hard-links source to target, or copies it where linking
// fails, verifying it matches observed; it returns target's fingerprint.
func linkOrCopy(source, target string, observed Stamp) (Stamp, error) {
	err := os.Link(source, target)
	if errors.Is(err, os.ErrNotExist) {
		return Stamp{}, ErrSourceUnstable
	}
	if err != nil {
		return copyVerified(source, target, observed)
	}
	info, err := os.Lstat(target)
	if err != nil {
		return Stamp{}, err
	}
	if stampOf(info) != observed {
		return Stamp{}, ErrSourceUnstable
	}
	return observed, nil
}

// copyVerified copies source to target with the observed permission bits,
// failing with ErrSourceUnstable if source is not, or stops being, the
// observed file.
func copyVerified(source, target string, observed Stamp) (Stamp, error) {
	// #nosec G304 -- source is an entry of the scenario's own src/ tree.
	in, err := os.Open(source)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Stamp{}, ErrSourceUnstable
		}
		return Stamp{}, err
	}
	defer func() { _ = in.Close() }()
	if err := unchanged(in, observed); err != nil {
		return Stamp{}, err
	}
	// Copy, then re-check the source did not change meanwhile.
	// #nosec G304 G302 -- target is under the snapshot; the mode is the source's own.
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, observed.Mode.Perm())
	if err != nil {
		return Stamp{}, err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return Stamp{}, err
	}
	if err := out.Close(); err != nil {
		return Stamp{}, err
	}
	if err := unchanged(in, observed); err != nil {
		return Stamp{}, err
	}
	info, err := os.Lstat(target)
	if err != nil {
		return Stamp{}, err
	}
	return stampOf(info), nil
}

// unchanged reports ErrSourceUnstable when the open file f no longer has the
// fingerprint want.
func unchanged(f *os.File, want Stamp) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if stampOf(info) != want {
		return ErrSourceUnstable
	}
	return nil
}

// WorkingFiles lists every file of the snapshot's src/ with its
// blob id, sorted by path, as cache remembers it, when non-nil, or hashing actual
// bytes. A file whose fingerprint changed fails with ErrSourceUnstable; ctx
// cancellation stops it.
func (s *Snapshot) WorkingFiles(ctx context.Context, cache *BlobCache) ([]vcs.WorkingFile, error) {
	files := make([]vcs.WorkingFile, 0, len(s.entries))
	for _, e := range s.entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if e.Stamp.Mode.IsDir() {
			continue
		}
		f, err := hashedFile(s.SrcDir(), e.Path, e.Stamp, cache)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, nil
}

// Changed returns, sorted, the src/-relative path of every snapshot file
// rewritten in place or removed since the snapshot, reading only metadata.
func (s *Snapshot) Changed(ctx context.Context) ([]string, error) {
	var changed []string
	for _, e := range s.entries {
		if e.Stamp.Mode.IsDir() {
			continue
		}
		info, err := os.Lstat(filepath.Join(s.SrcDir(), filepath.FromSlash(e.Path)))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("check snapshot of scenario %q: %w", s.id, err)
		}
		if err != nil || stampOf(info) != e.Stamp {
			changed = append(changed, e.Path)
		}
	}
	logging.Trace(ctx, nil, "snapshot changes checked", "scenario_id", s.id, "changed", len(changed))
	return changed, nil
}

// LoadSnapshot decodes and validates the scenario a snapshot holds, its stored
// secrets included, exactly as Load does for the live tree.
func (r *Repository) LoadSnapshot(ctx context.Context, s *Snapshot) (*schema.Scenario, error) {
	logging.Trace(ctx, nil, "load snapshot", "scenario_id", s.id)
	return loadWithSecrets(s.root, s.id)
}

// ExportSnapshot streams snapshot s's src/ as a gzip'd tar archive written
// by a goroutine into a pipe. The descriptor is archived
// sealed, so no clear secret leaves, or, when includeSecrets, carrying every
// value the scenario stores. A file that changed fails the stream with
// ErrSourceUnstable. Closing the reader removes the snapshot; after an error the
// caller does.
func (r *Repository) ExportSnapshot(ctx context.Context, s *Snapshot, includeSecrets bool) (io.ReadCloser, error) {
	logging.Trace(ctx, nil, "export snapshot", "scenario_id", s.id, "include_secrets", includeSecrets)
	published, err := r.publishedFiles(s.root, s.id, includeSecrets)
	if err != nil {
		return nil, fmt.Errorf("export scenario %q: %w", s.id, err)
	}
	// Write the archive into a pipe in the background.
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = pw.CloseWithError(writeArchive(pw, s, published))
	}()
	return &snapshotExport{PipeReader: pr, done: done, remove: func() { s.Remove(context.WithoutCancel(ctx)) }}, nil
}

// snapshotExport is the reader ExportSnapshot returns.
type snapshotExport struct {
	*io.PipeReader
	done   chan struct{}
	remove func()
}

// Close stops the archive writer, waits for it, and removes the snapshot.
func (e *snapshotExport) Close() error {
	_ = e.PipeReader.Close()
	<-e.done
	e.remove()
	return nil
}
