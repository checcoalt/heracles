package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"heracles/backend/domain/scenario"
	"heracles/backend/domain/vcs"
	"heracles/backend/logging"
)

// Paths of a scenario directory's local metadata area, a sibling of src/ on
// the same filesystem that is never exported, versioned or deployed.
const (
	localRel     = ".heracles"
	instanceRel  = localRel + "/instance.json"
	localTmpRel  = localRel + "/tmp"
	snapshotsRel = localRel + "/snapshots"
)

// Prefixes of the staging directories Create and Import assemble a scenario
// in, and the marker file naming the directory that identifies one as ours
// (a prefix alone could be a user's scenario id).
const (
	createStagingPrefix = ".create-"
	importStagingPrefix = ".import-"
	stagingMarker       = ".heracles-staging"
)

// instanceIDBytes is the number of random bytes in an instance identity.
const instanceIDBytes = 16

// revisionHexLen is how many hex characters of the SHA-256 digest a revision
// keeps: 128 bits, ample to make an accidental collision irrelevant.
const revisionHexLen = 32

// ErrSourceUnstable reports that a scenario's source changed while it was
// being observed, snapshotted, or streamed by an outside writer.
var ErrSourceUnstable = errors.New("scenario source changed while it was being read")

// EntryKind classifies one entry of a scenario's source tree.
type EntryKind uint8

// The entry kinds ScanSource reports.
const (
	// EntryFile is a regular file.
	EntryFile EntryKind = iota + 1
	// EntryDir is a directory.
	EntryDir
	// EntrySymlink is a symbolic link; it is never followed.
	EntrySymlink
	// EntryOther is anything else (a FIFO, socket, or device).
	EntryOther
)

// Stamp is the metadata fingerprint of one source entry: inode, size,
// modification time and mode. It omits the change time, which snapshot hard
// links would bump; a directory's stamp is its mode alone.
type Stamp struct {
	// Inode identifies the file on its filesystem.
	Inode uint64
	// Size is the file's length in bytes.
	Size int64
	// ModTime is the modification time in nanoseconds since the Unix epoch.
	ModTime int64
	// Mode carries the entry's type and permission bits, executable bits
	// included.
	Mode fs.FileMode
}

// SourceEntry is one entry of a scenario's src/ tree as ScanSource observed
// it.
type SourceEntry struct {
	// Path is relative to src/, slash-separated (e.g. "files/plc/pid.py").
	Path string
	// Kind is the entry's type.
	Kind EntryKind
	// Stamp is the entry's metadata fingerprint.
	Stamp Stamp
	// Target is a symlink's target; empty for every other kind.
	Target string
}

// TypeDependency is one node type a scenario's descriptor references that
// resolves from the shared library rather than its own src/nodes/.
type TypeDependency struct {
	// TypeID is the referenced type id.
	TypeID string
	// Path is the shared-library file the id resolves to; empty when it
	// resolves nowhere.
	Path string
	// Stamp is that file's fingerprint; zero when Path is empty.
	Stamp Stamp
}

// SourceState is everything a scenario's source revision depends on: the
// instance it belongs to, every entry of its src/ tree, and the shared node
// types it resolves against.
type SourceState struct {
	// Instance is the scenario's persistent instance identity
	// (EnsureInstance).
	Instance string
	// Entries are src/'s entries, sorted by Path.
	Entries []SourceEntry
	// Dependencies are the shared types the descriptor references, sorted by
	// TypeID.
	Dependencies []TypeDependency
}

// Revision returns the opaque revision of s within epoch (the observing
// service's lifetime), a digest of metadata fingerprints that reads no file.
func (s SourceState) Revision(epoch string) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "heracles-source-revision-v1\x00%s\x00%s\n", epoch, s.Instance)
	for _, e := range s.Entries {
		_, _ = fmt.Fprintf(h, "e\x00%s\x00%s\n", e.Path, e.fingerprint())
	}
	for _, d := range s.Dependencies {
		_, _ = fmt.Fprintf(h, "t\x00%s\x00%s\n", d.TypeID, d.fingerprint())
	}
	return hex.EncodeToString(h.Sum(nil))[:revisionHexLen]
}

// ModTime returns when s's src/ tree last changed: the newest modification
// time among its regular files, or the zero time when it has none. Shared
// type dependencies are not the scenario's own sources and do not count.
func (s SourceState) ModTime() time.Time {
	var newest int64
	found := false
	for _, e := range s.Entries {
		if e.Kind == EntryFile && (!found || e.Stamp.ModTime > newest) {
			newest, found = e.Stamp.ModTime, true
		}
	}
	if !found {
		return time.Time{}
	}
	return time.Unix(0, newest)
}

// fingerprint is e's comparable identity apart from its path.
func (e SourceEntry) fingerprint() string {
	return fmt.Sprintf("%d\x00%d\x00%d\x00%d\x00%o\x00%s", e.Kind, e.Stamp.Inode, e.Stamp.Size, e.Stamp.ModTime, uint32(e.Stamp.Mode), e.Target)
}

// fingerprint is d's comparable identity apart from its type id.
func (d TypeDependency) fingerprint() string {
	return fmt.Sprintf("%s\x00%d\x00%d\x00%d\x00%o", d.Path, d.Stamp.Inode, d.Stamp.Size, d.Stamp.ModTime, uint32(d.Stamp.Mode))
}

// DependencyChangePrefix marks a Changes entry that names a shared type
// dependency rather than a src/ path; its leading slash is one no
// src/-relative path carries.
const DependencyChangePrefix = "/type:"

// Changes returns, sorted, the src/-relative path of every entry and
// DependencyChangePrefix+id of every shared dependency that differs between
// s and next; an instance change is reported as the empty path "".
func (s SourceState) Changes(next SourceState) []string {
	// Diff the instance, then the entries, then the dependencies.
	changed := map[string]bool{}
	if s.Instance != next.Instance {
		changed[""] = true
	}
	before := make(map[string]string, len(s.Entries))
	for _, e := range s.Entries {
		before[e.Path] = e.fingerprint()
	}
	for _, e := range next.Entries {
		if fp, ok := before[e.Path]; !ok || fp != e.fingerprint() {
			changed[e.Path] = true
		}
		delete(before, e.Path)
	}
	for p := range before {
		changed[p] = true
	}
	deps := make(map[string]string, len(s.Dependencies))
	for _, d := range s.Dependencies {
		deps[d.TypeID] = d.fingerprint()
	}
	for _, d := range next.Dependencies {
		if fp, ok := deps[d.TypeID]; !ok || fp != d.fingerprint() {
			changed[DependencyChangePrefix+d.TypeID] = true
		}
		delete(deps, d.TypeID)
	}
	for id := range deps {
		changed[DependencyChangePrefix+id] = true
	}
	out := make([]string, 0, len(changed))
	for p := range changed {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// stampOf fingerprints one lstat result (see Stamp).
func stampOf(info fs.FileInfo) Stamp {
	st := Stamp{Mode: info.Mode()}
	switch {
	case info.Mode().IsRegular():
		st.Inode = inodeOf(info)
		st.Size = info.Size()
		st.ModTime = info.ModTime().UnixNano()
	case info.IsDir(), info.Mode()&fs.ModeSymlink != 0:
		// A directory's entries and a symlink's target carry the rest.
	default:
		st.Inode = inodeOf(info)
	}
	return st
}

// inodeOf returns info's inode number, or 0 on a platform whose FileInfo
// carries none.
func inodeOf(info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Ino
	}
	return 0
}

// kindOf classifies an lstat mode.
func kindOf(mode fs.FileMode) EntryKind {
	switch {
	case mode.IsRegular():
		return EntryFile
	case mode.IsDir():
		return EntryDir
	case mode&fs.ModeSymlink != 0:
		return EntrySymlink
	default:
		return EntryOther
	}
}

// ScanSource lists every entry under scenario id's src/ with its metadata
// fingerprint, sorted by path, without following symlinks. An entry that
// vanishes mid-scan is reported as ErrSourceUnstable.
func (r *Repository) ScanSource(ctx context.Context, id string) ([]SourceEntry, error) {
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return nil, err
	}
	srcDir := filepath.Join(dir, srcRel)
	var entries []SourceEntry
	walkErr := filepath.WalkDir(srcDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == srcDir {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		e := SourceEntry{Path: filepath.ToSlash(rel), Kind: kindOf(info.Mode()), Stamp: stampOf(info)}
		if e.Kind == EntrySymlink {
			if e.Target, err = os.Readlink(p); err != nil {
				return err
			}
		}
		entries = append(entries, e)
		return nil
	})
	if walkErr != nil {
		if errors.Is(walkErr, fs.ErrNotExist) {
			return nil, fmt.Errorf("scan scenario %q: %w: %w", id, ErrSourceUnstable, walkErr)
		}
		return nil, fmt.Errorf("scan scenario %q: %w", id, walkErr)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	logging.Trace(ctx, nil, "sources scanned", "scenario_id", id, "entries", len(entries))
	return entries, nil
}

// DescriptorTypes returns the distinct node-type ids scenario id's
// descriptor references, in first-seen order.
func (r *Repository) DescriptorTypes(ctx context.Context, id string) ([]string, error) {
	logging.Trace(ctx, nil, "read descriptor types", "scenario_id", id)
	dir, err := r.Dir(id)
	if err != nil {
		return nil, err
	}
	d, err := readDescriptor(dir, id)
	if err != nil {
		return nil, err
	}
	return d.TypeRefs(), nil
}

// TypeDependencies fingerprints the shared-library file each of typeIDs
// resolves to for scenario id, sorted by type id, skipping ids its own
// src/nodes/ provides. An id that resolves nowhere has an empty Path.
func (r *Repository) TypeDependencies(ctx context.Context, id string, typeIDs []string) ([]TypeDependency, error) {
	dir, err := r.Dir(id)
	if err != nil {
		return nil, err
	}
	deps, err := r.sharedDependencies(filepath.Join(dir, localNodesRel), typeIDs)
	if err != nil {
		return nil, err
	}
	sort.Slice(deps, func(i, j int) bool { return deps[i].TypeID < deps[j].TypeID })
	logging.Trace(ctx, nil, "type dependencies resolved", "scenario_id", id, "types", len(typeIDs), "shared", len(deps))
	return deps, nil
}

// sharedDependencies resolves each of typeIDs not present in localDir
// against the shared library, in the given order; an invalid id resolves
// nowhere (empty Path).
func (r *Repository) sharedDependencies(localDir string, typeIDs []string) ([]TypeDependency, error) {
	var deps []TypeDependency
	for _, typeID := range typeIDs {
		// An invalid id names no file: it resolves nowhere.
		if !scenario.ValidID(typeID) {
			deps = append(deps, TypeDependency{TypeID: typeID})
			continue
		}
		if _, found, err := findTypeFile(localDir, typeID, false); err != nil {
			return nil, err
		} else if found {
			continue
		}
		path, found, err := r.findSharedTypeFile(typeID)
		if err != nil {
			return nil, err
		}
		dep := TypeDependency{TypeID: typeID}
		if found {
			info, err := os.Lstat(path)
			if err != nil {
				return nil, fmt.Errorf("stat node type %q: %w", typeID, err)
			}
			dep.Path, dep.Stamp = path, stampOf(info)
		}
		deps = append(deps, dep)
	}
	return deps, nil
}

// instanceFile is the on-disk shape of .heracles/instance.json.
type instanceFile struct {
	Format     int    `json:"format"`
	InstanceID string `json:"instance_id"`
}

// instanceFormat is the instance.json format this code writes and reads.
const instanceFormat = 1

// EnsureInstance returns scenario id's persistent instance identity, creating
// it when missing without overwriting a concurrent one, and replacing a
// malformed file with a fresh identity.
func (r *Repository) EnsureInstance(ctx context.Context, id string) (string, error) {
	logging.Trace(ctx, nil, "ensure instance identity", "scenario_id", id)
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, instanceRel)
	if current, ok := readInstance(path); ok {
		return current, nil
	}
	// Create exclusively; on a race re-read, and replace only if still malformed.
	fresh, err := writeInstance(dir, false)
	if errors.Is(err, fs.ErrExist) {
		if current, ok := readInstance(path); ok {
			return current, nil
		}
		return writeInstance(dir, true)
	}
	if err != nil {
		return "", fmt.Errorf("scenario %q: %w", id, err)
	}
	return fresh, nil
}

// Instance returns scenario id's instance identity without writing
// anything: "" when it is missing or malformed, which no record can belong
// to. It fails when the scenario does not exist.
func (r *Repository) Instance(ctx context.Context, id string) (string, error) {
	logging.Trace(ctx, nil, "read instance identity", "scenario_id", id)
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return "", err
	}
	current, _ := readInstance(filepath.Join(dir, instanceRel))
	return current, nil
}

// readInstance returns the instance identity at path and whether the file
// was readable and well-formed.
func readInstance(path string) (string, bool) {
	// #nosec G304 -- path is a fixed name under a validated scenario directory.
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var f instanceFile
	if err := json.Unmarshal(data, &f); err != nil || f.Format != instanceFormat || f.InstanceID == "" {
		return "", false
	}
	return f.InstanceID, true
}

// writeInstance writes a fresh random identity to scenarioDir's
// instance.json and returns it. With replace false the file must not exist
// yet (fs.ErrExist otherwise); with replace true an existing file is
// atomically replaced.
func writeInstance(scenarioDir string, replace bool) (string, error) {
	raw := make([]byte, instanceIDBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate instance id: %w", err)
	}
	id := hex.EncodeToString(raw)
	data, err := json.Marshal(instanceFile{Format: instanceFormat, InstanceID: id})
	if err != nil {
		return "", fmt.Errorf("encode instance id: %w", err)
	}
	tmpDir, err := ensureLocalTmp(scenarioDir)
	if err != nil {
		return "", err
	}
	path := filepath.Join(scenarioDir, instanceRel)
	if replace {
		return id, writeFileAtomic(tmpDir, path, data)
	}
	// Hard-link a staged file into place, which fails if one already exists.
	tmp, err := stageFile(tmpDir, filepath.Base(path), data)
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(tmp) }()
	if err := os.Link(tmp, path); err != nil {
		return "", fmt.Errorf("write instance id: %w", err)
	}
	return id, nil
}

// ensureLocalTmp creates scenarioDir's local staging directory and returns
// it.
func ensureLocalTmp(scenarioDir string) (string, error) {
	dir := filepath.Join(scenarioDir, localTmpRel)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return "", fmt.Errorf("prepare %s: %w", localTmpRel, err)
	}
	return dir, nil
}

// RecoverLocal removes the staged writes and snapshots an interrupted
// operation left in scenario id's local area, then recovers its
// version-control area. No operation of this process may still use them.
func (r *Repository) RecoverLocal(ctx context.Context, id string, stores vcs.StoreOpener) error {
	logging.Trace(ctx, nil, "recover local area", "scenario_id", id)
	dir, err := r.Dir(id)
	if err != nil {
		return err
	}
	for _, rel := range []string{localTmpRel, snapshotsRel} {
		if err := os.RemoveAll(filepath.Join(dir, rel)); err != nil {
			return fmt.Errorf("recover scenario %q: %w", id, err)
		}
	}
	if err := recoverGit(ctx, dir, stores); err != nil {
		return fmt.Errorf("recover scenario %q: %w", id, err)
	}
	return nil
}

// RecoverTransactions replays scenario id's transaction journals and touches
// nothing else, so it is safe while snapshots of the scenario are in use.
func (r *Repository) RecoverTransactions(ctx context.Context, id string, stores vcs.StoreOpener) error {
	logging.Trace(ctx, nil, "replay transactions", "scenario_id", id)
	dir, err := r.Dir(id)
	if err != nil {
		return err
	}
	if err := replayTransactions(ctx, dir, stores); err != nil {
		return fmt.Errorf("recover scenario %q: %w", id, err)
	}
	return nil
}

// RecoverStaging removes the marked staging directories an interrupted
// Create or Import left in the scenarios root. It runs at startup, before
// any Create or Import; a missing root is a no-op.
func (r *Repository) RecoverStaging(ctx context.Context) error {
	logging.Trace(ctx, nil, "recover staging directories", "root", r.root)
	entries, err := os.ReadDir(r.root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read scenarios root %q: %w", r.root, err)
	}
	for _, e := range entries {
		if e.IsDir() && r.isOwnedStaging(e.Name()) {
			if err := os.RemoveAll(filepath.Join(r.root, e.Name())); err != nil {
				return fmt.Errorf("remove staging directory %q: %w", e.Name(), err)
			}
		}
	}
	return nil
}

// isOwnedStaging reports whether the scenarios-root entry name is a staging
// directory Heracles created: it has a staging prefix and carries a marker
// that names it.
func (r *Repository) isOwnedStaging(name string) bool {
	if !strings.HasPrefix(name, createStagingPrefix) && !strings.HasPrefix(name, importStagingPrefix) {
		return false
	}
	// #nosec G304 -- name is a scenarios-root entry and the marker name is fixed.
	data, err := os.ReadFile(filepath.Join(r.root, name, stagingMarker))
	return err == nil && string(data) == name
}

// staging is a new scenario being assembled under the scenarios root before
// Create or Import publishes it under its id.
type staging struct {
	path      string
	published bool
}

// newStaging creates a marked staging directory for scenario id.
func (r *Repository) newStaging(prefix, id string) (*staging, error) {
	path, err := os.MkdirTemp(r.root, prefix+id+"-")
	if err != nil {
		return nil, err
	}
	st := &staging{path: path}
	// #nosec G306 -- the marker holds only the directory's own name.
	if err := os.WriteFile(filepath.Join(path, stagingMarker), []byte(filepath.Base(path)), 0o600); err != nil {
		st.discard()
		return nil, err
	}
	return st, nil
}

// publish moves the staged scenario into place as id: it drops the marker,
// re-checks that id is still free (CheckImportTarget), and renames.
func (st *staging) publish(ctx context.Context, r *Repository, id string) error {
	if err := os.Chmod(st.path, dirPerm); err != nil {
		return fmt.Errorf("finalize scenario %q: %w", id, err)
	}
	if err := os.Remove(filepath.Join(st.path, stagingMarker)); err != nil {
		return fmt.Errorf("finalize scenario %q: %w", id, err)
	}
	if err := r.CheckImportTarget(ctx, id); err != nil {
		return err
	}
	if err := os.Rename(st.path, filepath.Join(r.root, id)); err != nil {
		return fmt.Errorf("commit scenario %q: %w", id, err)
	}
	st.published = true
	return nil
}

// discard removes the staging directory unless it was published.
func (st *staging) discard() {
	if !st.published {
		_ = os.RemoveAll(st.path)
	}
}
