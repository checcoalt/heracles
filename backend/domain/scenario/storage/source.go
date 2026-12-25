package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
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
	// Stamp is the entry's metadata fingerprint, its type included
	// (SourceState.Check).
	Stamp Stamp
}

// SourceState is everything a scenario's source revision depends on: the
// instance it belongs to and every entry of its src/ tree.
type SourceState struct {
	// Instance is the scenario's persistent instance identity
	// (EnsureInstance).
	Instance string
	// Entries are src/'s entries, sorted by Path.
	Entries []SourceEntry
}

// Revision returns the opaque revision of s within epoch (the observing
// service's lifetime), a digest of metadata fingerprints that reads no file.
func (s SourceState) Revision(epoch string) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "heracles-source-revision-v1\x00%s\x00%s\n", epoch, s.Instance)
	for _, e := range s.Entries {
		_, _ = fmt.Fprintf(h, "e\x00%s\x00%s\n", e.Path, e.fingerprint())
	}
	return hex.EncodeToString(h.Sum(nil))[:revisionHexLen]
}

// ModTime returns when s's src/ tree last changed: the newest modification
// time among its regular files, or the zero time when it has none.
func (s SourceState) ModTime() time.Time {
	var newest int64
	found := false
	for _, e := range s.Entries {
		if e.Stamp.Mode.IsRegular() && (!found || e.Stamp.ModTime > newest) {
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
	return fmt.Sprintf("%d\x00%d\x00%d\x00%o", e.Stamp.Inode, e.Stamp.Size, e.Stamp.ModTime, uint32(e.Stamp.Mode))
}

// Changes returns, sorted, the src/-relative path of every entry that
// differs between s and next; an instance change is reported as the empty path "".
func (s SourceState) Changes(next SourceState) []string {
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
	out := make([]string, 0, len(changed))
	for p := range changed {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// stampOf fingerprints one lstat result (see Stamp).
func stampOf(info fs.FileInfo) Stamp {
	if !info.Mode().IsRegular() {
		return Stamp{Mode: info.Mode()}
	}
	return Stamp{Inode: inodeOf(info), Size: info.Size(), ModTime: info.ModTime().UnixNano(), Mode: info.Mode()}
}

// checkEntry refuses, as ErrInvalidSource, the entry at rel, relative to src/,
// when mode is neither a regular file's nor a directory's: all a source may
// hold. vcs.CheckPortability applies the same rule to a Git tree.
func checkEntry(rel string, mode fs.FileMode) error {
	if mode.IsRegular() || mode.IsDir() {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrInvalidSource, vcs.NotSource(path.Join(srcRel, rel)))
}

// Check refuses a source a hand-made change left with an entry no source may
// hold (checkEntry). Such a source has a revision all the same, so its scenario
// can be deleted.
func (s SourceState) Check() error {
	for _, e := range s.Entries {
		if err := checkEntry(e.Path, e.Stamp.Mode); err != nil {
			return fmt.Errorf("%w; remove it from the scenario's folder on the host", err)
		}
	}
	return nil
}

// inodeOf returns info's inode number, or 0 on a platform whose FileInfo
// carries none.
func inodeOf(info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Ino
	}
	return 0
}

// ScanSource lists every entry under scenario id's src/ with its metadata
// fingerprint, sorted by path, without following links; a src/ that is no
// directory is the one entry ".". An entry that vanishes mid-scan is reported as
// ErrSourceUnstable.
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
		if p == srcDir && d.IsDir() {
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
		entries = append(entries, SourceEntry{Path: filepath.ToSlash(rel), Stamp: stampOf(info)})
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

// instanceFile is the on-disk shape of .heracles/instance.json.
type instanceFile struct {
	Format     int    `json:"format"`
	InstanceID string `json:"instance_id"`
}

// instanceFormat is the instance.json format this code writes and reads.
const instanceFormat = 1

// EnsureInstance returns scenario id's persistent instance identity, creating
// a fresh one when the file is missing or malformed. The caller holds the
// scenario's lock.
func (r *Repository) EnsureInstance(ctx context.Context, id string) (string, error) {
	logging.Trace(ctx, nil, "ensure instance identity", "scenario_id", id)
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return "", err
	}
	if current, ok := readInstance(filepath.Join(dir, instanceRel)); ok {
		return current, nil
	}
	fresh, err := writeInstance(dir)
	if err != nil {
		return "", fmt.Errorf("scenario %q: %w", id, err)
	}
	return fresh, nil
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
// instance.json, replacing an existing one, and returns it.
func writeInstance(scenarioDir string) (string, error) {
	id, err := randomHex(instanceIDBytes)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(instanceFile{Format: instanceFormat, InstanceID: id})
	if err != nil {
		return "", fmt.Errorf("encode instance id: %w", err)
	}
	tmpDir, err := ensureLocalTmp(scenarioDir)
	if err != nil {
		return "", err
	}
	if err := writeFileAtomic(tmpDir, filepath.Join(scenarioDir, instanceRel), data, filePerm); err != nil {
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
// Create or Import left in the scenarios root, and warns of each scenario IDs
// leaves out because its directory's name is no valid id. It runs at startup,
// before any Create or Import; a missing root is a no-op.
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
		dir := filepath.Join(r.root, e.Name())
		if e.IsDir() && r.isOwnedStaging(e.Name()) {
			if err := os.RemoveAll(dir); err != nil {
				return fmt.Errorf("remove staging directory %q: %w", e.Name(), err)
			}
		}
		if e.IsDir() && !scenario.ValidID(e.Name()) {
			if _, err := os.Stat(filepath.Join(dir, descriptorRel)); err == nil {
				logging.FromContext(ctx, nil).Warn("ignoring a scenario whose directory name is not a valid id: rename it", "path", dir)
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
