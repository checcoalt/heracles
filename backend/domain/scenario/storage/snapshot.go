package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"heracles/backend/domain/vcs"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// snapshotPrefix names each snapshot directory under a scenario's
// .heracles/snapshots/.
const snapshotPrefix = "snap-"

// Snapshot is a point-in-time copy of a scenario's src/ that an export or a
// deploy reads instead of the live tree: a tree of hard links (copies where
// linking fails) with the shared node types inlined into src/nodes/.
// Heracles writes by rename, so only an outside in-place edit reaches it.
type Snapshot struct {
	id   string
	root string
	// files is the fingerprint of every regular file in the snapshot, keyed by
	// its src/-relative slash path, as it was when the snapshot was verified.
	files map[string]Stamp
	// links is the target of every symlink in the snapshot, keyed the same
	// way.
	links map[string]string
	// inlined marks, keyed the same way, what the snapshot added to the
	// scenario's own source: the shared types written into src/nodes/, and
	// that directory itself when the scenario had none.
	inlined map[string]bool

	removeOnce sync.Once
	removeErr  error
}

// SrcDir is the snapshot's src/ directory: the source tree a consumer reads.
func (s *Snapshot) SrcDir() string {
	return filepath.Join(s.root, srcRel)
}

// Remove deletes the snapshot. It is idempotent.
func (s *Snapshot) Remove(ctx context.Context) error {
	logging.Trace(ctx, nil, "remove snapshot", "scenario_id", s.id, "dir", s.root)
	return s.remove()
}

// remove deletes the snapshot once and returns the outcome of that one try.
func (s *Snapshot) remove() error {
	s.removeOnce.Do(func() {
		if err := os.RemoveAll(s.root); err != nil {
			s.removeErr = fmt.Errorf("remove snapshot of scenario %q: %w", s.id, err)
		}
	})
	return s.removeErr
}

// CreateSnapshot builds a snapshot of scenario id from the state the caller
// just observed, failing with ErrSourceUnstable when an entry or dependency
// no longer matches its fingerprint. The caller must Remove the snapshot.
func (r *Repository) CreateSnapshot(ctx context.Context, id string, state SourceState) (*Snapshot, error) {
	dir, err := r.existingScenarioDir(id)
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
	snap := &Snapshot{id: id, root: root, files: map[string]Stamp{}, links: map[string]string{}, inlined: map[string]bool{}}
	ok := false
	defer func() {
		if !ok {
			_ = snap.Remove(ctx)
		}
	}()
	srcDir := filepath.Join(dir, srcRel)
	if err := os.Mkdir(snap.SrcDir(), dirPerm); err != nil {
		return nil, fmt.Errorf("prepare snapshot of scenario %q: %w", id, err)
	}
	// Reproduce the entries (sorted, so directories come first), then
	// inline the shared type dependencies.
	for _, e := range state.Entries {
		if err := snap.addEntry(srcDir, e); err != nil {
			return nil, fmt.Errorf("snapshot scenario %q: %w", id, err)
		}
	}
	for _, d := range state.Dependencies {
		if err := snap.addDependency(d); err != nil {
			return nil, fmt.Errorf("snapshot scenario %q: %w", id, err)
		}
	}
	ok = true
	logging.Trace(ctx, nil, "snapshot created", "scenario_id", id, "dir", snap.SrcDir(), "entries", len(state.Entries), "dependencies", len(state.Dependencies))
	return snap, nil
}

// addEntry reproduces one source entry under the snapshot's src/.
func (s *Snapshot) addEntry(srcDir string, e SourceEntry) error {
	source := filepath.Join(srcDir, filepath.FromSlash(e.Path))
	target := filepath.Join(s.SrcDir(), filepath.FromSlash(e.Path))
	switch e.Kind {
	case EntryDir:
		if err := os.Mkdir(target, dirPerm); err != nil {
			return fmt.Errorf("%s: %w", e.Path, err)
		}
		return nil
	case EntrySymlink:
		if err := os.Symlink(e.Target, target); err != nil {
			return fmt.Errorf("%s: %w", e.Path, err)
		}
		s.links[e.Path] = e.Target
		return nil
	case EntryFile:
		stamp, err := linkOrCopy(source, target, e.Stamp)
		if err != nil {
			return fmt.Errorf("%s: %w", e.Path, err)
		}
		s.files[e.Path] = stamp
		return nil
	default:
		return fmt.Errorf("%s is not a regular file, directory, or symlink", e.Path)
	}
}

// addDependency writes one shared type dependency into the snapshot's
// src/nodes/, verifying the file it read is the one that was observed.
func (s *Snapshot) addDependency(d TypeDependency) error {
	if d.Path == "" {
		return fmt.Errorf("node type %q not found in the shared library", d.TypeID)
	}
	// #nosec G304 -- d.Path is a type file resolved under the configured libraries.
	f, err := os.Open(d.Path)
	if err != nil {
		return fmt.Errorf("read node type %q: %w", d.TypeID, err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(f)
	if err != nil {
		return fmt.Errorf("read node type %q: %w", d.TypeID, err)
	}
	if err := unchanged(f, d.Stamp); err != nil {
		return fmt.Errorf("node type %q: %w", d.TypeID, err)
	}
	// Write the verified content into src/nodes/ and record its stamp.
	nodesDir := filepath.Join(s.SrcDir(), nodesRel)
	if _, err := os.Lstat(nodesDir); errors.Is(err, os.ErrNotExist) {
		s.inlined[nodesRel] = true
	}
	if err := os.MkdirAll(nodesDir, dirPerm); err != nil {
		return fmt.Errorf("prepare %s: %w", localNodesRel, err)
	}
	rel := nodesRel + "/" + d.TypeID + ".yaml"
	s.inlined[rel] = true
	target := filepath.Join(nodesDir, d.TypeID+".yaml")
	// #nosec G306 G703 -- target is a validID-checked type id under the
	// snapshot; a node type is non-secret scenario source, kept world-readable.
	if err := os.WriteFile(target, data, filePerm); err != nil {
		return fmt.Errorf("write node type %q: %w", d.TypeID, err)
	}
	info, err := os.Lstat(target)
	if err != nil {
		return fmt.Errorf("stat node type %q: %w", d.TypeID, err)
	}
	s.files[rel] = stampOf(info)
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

// WorkingFiles lists every file and symlink of the snapshot's src/ with its
// blob id, sorted by path, hashing actual bytes. A file whose fingerprint
// changed fails with ErrSourceUnstable; ctx cancellation stops it.
func (s *Snapshot) WorkingFiles(ctx context.Context) ([]vcs.WorkingFile, error) {
	files := make([]vcs.WorkingFile, 0, len(s.files)+len(s.links))
	for rel, stamp := range s.files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f, err := hashedFile(s.SrcDir(), rel, stamp, nil)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	// A symlink's blob is its target string.
	for rel, target := range s.links {
		hash, err := vcs.HashBlob(strings.NewReader(target), int64(len(target)))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", rel, err)
		}
		files = append(files, vcs.WorkingFile{Path: rel, Mode: vcs.ModeSymlink, Hash: hash, Size: int64(len(target))})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

// Changed returns, sorted, the src/-relative path of every snapshot file
// rewritten in place or removed since the snapshot, reading only metadata.
func (s *Snapshot) Changed(ctx context.Context) ([]string, error) {
	var changed []string
	for rel, stamp := range s.files {
		info, err := os.Lstat(filepath.Join(s.SrcDir(), filepath.FromSlash(rel)))
		if errors.Is(err, os.ErrNotExist) {
			changed = append(changed, rel)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("check snapshot of scenario %q: %w", s.id, err)
		}
		if stampOf(info) != stamp {
			changed = append(changed, rel)
		}
	}
	sort.Strings(changed)
	logging.Trace(ctx, nil, "snapshot changes checked", "scenario_id", s.id, "changed", len(changed))
	return changed, nil
}

// LoadSnapshot decodes, resolves, and validates the scenario a snapshot
// holds, exactly as Load does for the live tree, secrets from the
// scenario's local metadata included.
func (r *Repository) LoadSnapshot(ctx context.Context, s *Snapshot) (*schema.Scenario, error) {
	logging.Trace(ctx, nil, "load snapshot", "scenario_id", s.id)
	dir, err := r.Dir(s.id)
	if err != nil {
		return nil, err
	}
	return r.loadWithSecrets(s.SrcDir(), dir, s.id)
}

// ExportSnapshot streams snapshot s's src/ as a gzip'd tar archive written
// by a goroutine into a pipe. The descriptor and node types are archived
// sealed, so no clear secret leaves, or, when includeSecrets, carrying every
// value the scenario stores. A file that changed fails the stream with
// ErrSourceUnstable. Closing the reader removes the snapshot, and so does a
// source that cannot be sealed.
func (r *Repository) ExportSnapshot(ctx context.Context, s *Snapshot, includeSecrets bool) (io.ReadCloser, error) {
	logging.Trace(ctx, nil, "export snapshot", "scenario_id", s.id, "include_secrets", includeSecrets)
	dir, err := r.Dir(s.id)
	var published map[string][]byte
	if err == nil {
		published, err = r.publishedFiles(ctx, s.SrcDir(), dir, s.id, includeSecrets)
	}
	if err != nil {
		_ = s.Remove(ctx)
		return nil, fmt.Errorf("export scenario %q: %w", s.id, err)
	}
	// Write the archive into a pipe in the background.
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = pw.CloseWithError(writeArchive(pw, s.SrcDir(), s.files, s.links, published))
	}()
	return &snapshotExport{pr: pr, done: done, snap: s}, nil
}

// snapshotExport is the reader Snapshot.Export returns.
type snapshotExport struct {
	pr   *io.PipeReader
	done chan struct{}
	snap *Snapshot
}

// Read reads the next slice of the archive.
func (e *snapshotExport) Read(p []byte) (int, error) {
	return e.pr.Read(p)
}

// Close stops the archive writer, waits for it, and removes the snapshot.
func (e *snapshotExport) Close() error {
	_ = e.pr.Close()
	<-e.done
	return e.snap.remove()
}
