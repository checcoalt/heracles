package storage

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"heracles/backend/logging"
)

// A recovery archive is a gzip'd tar of a linked scenario's sources and Git
// area, whose first entry is a manifest hashing every other entry.

// recoveryFormat is the manifest format.
const recoveryFormat = 1

// tarRecordSize bounds what may follow an archive's end marker: a tar
// writer pads to at most one record of 20 blocks.
const tarRecordSize = 20 * 512

// recoveryExt ends every recovery archive's name.
const recoveryExt = ".heracles-recovery.tar.gz"

// recoveryManifestName is the archive's first entry.
const recoveryManifestName = "manifest.json"

// Archive prefixes: the sources, and the Git area's kept parts.
const (
	recoverySrcPrefix = "src/"
	recoveryGitPrefix = "git/"
	recoveryRepoDir   = "git/repository.git/"
	recoveryBinding   = "git/binding.json"
	recoveryRemote    = "git/remote.json"
)

// The reasons a recovery archive is written.
const (
	// RecoveryForDelete precedes deleting the scenario.
	RecoveryForDelete = "delete"
	// RecoveryForUnlink precedes removing its Git storage.
	RecoveryForUnlink = "unlink"
	// RecoveryForReplace precedes importing over the same local scenario id.
	RecoveryForReplace = "replace"
)

var (
	// ErrRecoveryCorrupt reports an archive that does not match its own
	// manifest, or is not a recovery archive at all.
	ErrRecoveryCorrupt = errors.New("the recovery archive is damaged or incomplete")
	// ErrRecoveryNotFound reports a name that names no recovery archive.
	ErrRecoveryNotFound = errors.New("no such recovery archive")
)

// recoveryNamePattern is a recovery archive's name: scenario id, UTC time,
// random suffix.
var recoveryNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}\.heracles-recovery\.tar\.gz$`)

// RecoveryBranch is a local branch recorded in a manifest.
type RecoveryBranch struct {
	Name string `json:"name"`
	Head string `json:"head"`
}

// RecoveryInfo is what the caller records about the scenario it saves.
type RecoveryInfo struct {
	Reason   string
	Revision string
	Branches []RecoveryBranch
}

// RecoveryEntry is one archived path.
type RecoveryEntry struct {
	// Path is the archive name: under src/ or git/.
	Path string `json:"path"`
	// Type is "file", "dir", or "symlink".
	Type string `json:"type"`
	// Mode is the permission bits.
	Mode   uint32 `json:"mode"`
	Size   int64  `json:"size,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Target string `json:"target,omitempty"`
}

// RecoveryManifest describes a recovery archive.
type RecoveryManifest struct {
	Format    int              `json:"format"`
	Scenario  string           `json:"scenario"`
	Instance  string           `json:"instance_id"`
	Reason    string           `json:"reason"`
	CreatedAt time.Time        `json:"created_at"`
	Revision  string           `json:"revision"`
	Branches  []RecoveryBranch `json:"branches"`
	Entries   []RecoveryEntry  `json:"entries"`
}

// RecoverySummary describes one archive of a recovery directory.
type RecoverySummary struct {
	Name string
	Size int64
	// Manifest is the archive's manifest; zero when Damaged.
	Manifest RecoveryManifest
	// Damaged reports an archive whose manifest cannot be read.
	Damaged bool
}

// WriteRecovery writes and verifies a recovery archive of linked scenario id
// in dir, which must lie outside the scenarios root, and returns its path. The
// caller holds the scenario lock; a failure leaves no archive behind.
func (r *Repository) WriteRecovery(ctx context.Context, id, dir string, info RecoveryInfo, now time.Time) (string, error) {
	logging.Trace(ctx, nil, "write recovery archive", "scenario_id", id, "dir", dir, "reason", info.Reason)
	scenarioDir, err := r.existingScenarioDir(id)
	if err != nil {
		return "", err
	}
	if err := r.outsideRoot(dir); err != nil {
		return "", err
	}
	instance, err := r.EnsureInstance(ctx, id)
	if err != nil {
		return "", err
	}
	if _, err := r.ReadBinding(ctx, id, instance); err != nil {
		return "", err
	}
	// Build the manifest from every kept tree.
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return "", fmt.Errorf("create recovery directory: %w", err)
	}
	sources := recoverySources(scenarioDir)
	manifest := RecoveryManifest{
		Format: recoveryFormat, Scenario: id, Instance: instance, Reason: info.Reason,
		CreatedAt: now.UTC(), Revision: info.Revision, Branches: info.Branches,
	}
	for _, s := range sources {
		entries, err := listRecoveryEntries(s.disk, s.archive)
		if err != nil {
			return "", err
		}
		manifest.Entries = append(manifest.Entries, entries...)
	}
	// Write the archive to a temporary file, publish it, then verify it.
	suffix, err := randomHex(4)
	if err != nil {
		return "", err
	}
	final := filepath.Join(dir, fmt.Sprintf("%s-%s-%s%s", id, now.UTC().Format("20060102T150405Z"), suffix, recoveryExt))
	tmp, err := os.CreateTemp(dir, ".tmp-recovery-")
	if err != nil {
		return "", fmt.Errorf("create recovery archive: %w", err)
	}
	committed := false
	defer func() {
		_ = tmp.Close()
		if !committed {
			_ = os.Remove(tmp.Name())
		}
	}()
	if err := writeRecoveryArchive(tmp, manifest, sources); err != nil {
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		return "", fmt.Errorf("write recovery archive: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("write recovery archive: %w", err)
	}
	if err := os.Rename(tmp.Name(), final); err != nil {
		return "", fmt.Errorf("publish recovery archive: %w", err)
	}
	committed = true
	if err := syncDir(dir); err != nil {
		_ = os.Remove(final)
		return "", err
	}
	if _, err := verifyRecovery(final); err != nil {
		_ = os.Remove(final)
		return "", err
	}
	return final, nil
}

// recoverySource is one tree an archive keeps, on disk and in the archive.
type recoverySource struct {
	disk, archive string
}

// recoverySources are the parts of a linked scenario a recovery keeps: the
// sources and the Git repository, binding and remote state.
func recoverySources(scenarioDir string) []recoverySource {
	return []recoverySource{
		{filepath.Join(scenarioDir, srcRel), strings.TrimSuffix(recoverySrcPrefix, "/")},
		{filepath.Join(scenarioDir, filepath.FromSlash(gitRepositoryRel)), strings.TrimSuffix(recoveryRepoDir, "/")},
		{filepath.Join(scenarioDir, filepath.FromSlash(gitBindingRel)), recoveryBinding},
		{filepath.Join(scenarioDir, filepath.FromSlash(gitRemoteStateRel)), recoveryRemote},
	}
}

// listRecoveryEntries walks disk (a directory or a single file; absent is
// empty) and returns its entries under archive name prefix, hashed.
func listRecoveryEntries(disk, prefix string) ([]RecoveryEntry, error) {
	if _, err := os.Lstat(disk); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var out []RecoveryEntry
	err := filepath.WalkDir(disk, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(disk, p)
		if err != nil {
			return err
		}
		name := prefix
		if rel != "." {
			name = prefix + "/" + filepath.ToSlash(rel)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		e := RecoveryEntry{Path: name, Mode: uint32(info.Mode().Perm())}
		switch {
		case d.IsDir():
			e.Type = "dir"
		case d.Type()&fs.ModeSymlink != 0:
			if !strings.HasPrefix(name, recoverySrcPrefix) {
				return fmt.Errorf("symbolic link %q in the Git storage", name)
			}
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			e.Type, e.Target = "symlink", target
		case d.Type().IsRegular():
			sum, size, err := hashFile(p)
			if err != nil {
				return err
			}
			e.Type, e.Size, e.SHA256 = "file", size, sum
		default:
			return fmt.Errorf("%q is not a file, directory, or symbolic link", name)
		}
		out = append(out, e)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list recovery content: %w", err)
	}
	return out, nil
}

// hashFile returns the SHA-256 and size of the file at p.
func hashFile(p string) (string, int64, error) {
	// #nosec G304 -- a path walked under the scenario directory.
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// writeRecoveryArchive writes the manifest, then every entry in manifest
// order, checking each file still has the content the manifest recorded.
func writeRecoveryArchive(w io.Writer, m RecoveryManifest, sources []recoverySource) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("encode recovery manifest: %w", err)
	}
	if err := tw.WriteHeader(&tar.Header{Name: recoveryManifestName, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg, ModTime: m.CreatedAt}); err != nil {
		return fmt.Errorf("write recovery archive: %w", err)
	}
	if _, err := tw.Write(data); err != nil {
		return fmt.Errorf("write recovery archive: %w", err)
	}
	// Write each entry in manifest order.
	for _, e := range m.Entries {
		disk, err := diskPathOf(e.Path, sources)
		if err != nil {
			return err
		}
		hdr := &tar.Header{Name: e.Path, Mode: int64(e.Mode), ModTime: m.CreatedAt}
		switch e.Type {
		case "dir":
			hdr.Typeflag, hdr.Name = tar.TypeDir, e.Path+"/"
		case "symlink":
			hdr.Typeflag, hdr.Linkname = tar.TypeSymlink, e.Target
		default:
			hdr.Typeflag, hdr.Size = tar.TypeReg, e.Size
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return fmt.Errorf("write recovery archive: %w", err)
		}
		if e.Type != "file" {
			continue
		}
		if err := copyChecked(tw, disk, e); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("write recovery archive: %w", err)
	}
	if err := gz.Close(); err != nil {
		return fmt.Errorf("write recovery archive: %w", err)
	}
	return nil
}

// diskPathOf maps an archive name back to its file on disk.
func diskPathOf(name string, sources []recoverySource) (string, error) {
	for _, s := range sources {
		if name == s.archive {
			return s.disk, nil
		}
		if rest, ok := strings.CutPrefix(name, s.archive+"/"); ok {
			return filepath.Join(s.disk, filepath.FromSlash(rest)), nil
		}
	}
	return "", fmt.Errorf("recovery entry %q has no source", name)
}

// copyChecked copies the file at disk into w, failing when its size or
// hash is no longer the manifest's.
func copyChecked(w io.Writer, disk string, e RecoveryEntry) error {
	// #nosec G304 -- a path the manifest walk found under the scenario.
	f, err := os.Open(disk)
	if err != nil {
		return fmt.Errorf("write recovery archive: %w", err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(f, e.Size+1))
	if err != nil {
		return fmt.Errorf("write recovery archive: %w", err)
	}
	if n != e.Size || hex.EncodeToString(h.Sum(nil)) != e.SHA256 {
		return fmt.Errorf("%q changed while it was archived", e.Path)
	}
	return nil
}

// syncDir flushes a directory entry to disk.
func syncDir(dir string) error {
	// #nosec G304 -- the recovery directory the caller configured.
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("sync recovery directory: %w", err)
	}
	defer func() { _ = d.Close() }()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("sync recovery directory: %w", err)
	}
	return nil
}

// outsideRoot refuses a recovery directory inside the scenarios root.
func (r *Repository) outsideRoot(dir string) error {
	if dir == "" {
		return errors.New("no recovery directory is configured")
	}
	root, err := filepath.Abs(r.root)
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(root, abs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("the recovery directory %q lies inside the scenarios root", dir)
	}
	return nil
}

// RecoveryPath returns the path of recovery archive name in dir, or
// ErrRecoveryNotFound for an invalid or missing name or an empty dir.
func RecoveryPath(ctx context.Context, dir, name string) (string, error) {
	logging.Trace(ctx, nil, "find recovery archive", "dir", dir, "name", name)
	if !recoveryNamePattern.MatchString(name) || dir == "" {
		return "", fmt.Errorf("%q: %w", name, ErrRecoveryNotFound)
	}
	p := filepath.Join(dir, name)
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("%q: %w", name, ErrRecoveryNotFound)
	}
	return p, nil
}

// ListRecoveries lists the recovery archives of dir, newest first, reading
// only each manifest; an archive whose manifest is unreadable is listed as
// damaged. An absent dir lists nothing.
func ListRecoveries(ctx context.Context, dir string) ([]RecoverySummary, error) {
	logging.Trace(ctx, nil, "list recovery archives", "dir", dir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read recovery directory: %w", err)
	}
	var out []RecoverySummary
	for _, e := range entries {
		if e.IsDir() || !recoveryNamePattern.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		s := RecoverySummary{Name: e.Name(), Size: info.Size()}
		if m, err := readRecoveryManifest(filepath.Join(dir, e.Name())); err == nil {
			s.Manifest = m
		} else {
			s.Damaged = true
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Manifest.CreatedAt.After(out[j].Manifest.CreatedAt) || (out[i].Manifest.CreatedAt.Equal(out[j].Manifest.CreatedAt) && out[i].Name > out[j].Name)
	})
	return out, nil
}

// readRecoveryManifest reads only an archive's manifest.
func readRecoveryManifest(p string) (RecoveryManifest, error) {
	// #nosec G304 -- a recovery archive of the configured directory.
	f, err := os.Open(p)
	if err != nil {
		return RecoveryManifest{}, err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return RecoveryManifest{}, fmt.Errorf("%w: %w", ErrRecoveryCorrupt, err)
	}
	return readManifestEntry(tar.NewReader(gz))
}

// readManifestEntry reads the first entry of tr as a manifest.
func readManifestEntry(tr *tar.Reader) (RecoveryManifest, error) {
	hdr, err := tr.Next()
	if err != nil || hdr.Name != recoveryManifestName || hdr.Typeflag != tar.TypeReg {
		return RecoveryManifest{}, fmt.Errorf("%w: no manifest first", ErrRecoveryCorrupt)
	}
	var m RecoveryManifest
	if err := json.NewDecoder(tr).Decode(&m); err != nil || m.Format != recoveryFormat || m.Scenario == "" {
		return RecoveryManifest{}, fmt.Errorf("%w: unreadable manifest", ErrRecoveryCorrupt)
	}
	return m, nil
}

// verifyRecovery reads a whole archive and checks it against its manifest:
// every entry present once, in order, with the recorded type, mode, size,
// hash, and link target, and nothing else.
func verifyRecovery(p string) (RecoveryManifest, error) {
	return walkRecovery(p, func(RecoveryEntry, io.Reader) error { return nil })
}

// walkRecovery verifies archive p against its manifest, handing each entry's
// content to visit (nil for a directory or link); a file's hash is checked
// after visit returns, so visit must not keep the reader.
func walkRecovery(p string, visit func(RecoveryEntry, io.Reader) error) (RecoveryManifest, error) {
	// #nosec G304 -- a recovery archive of the configured directory.
	f, err := os.Open(p)
	if err != nil {
		return RecoveryManifest{}, fmt.Errorf("open recovery archive: %w", err)
	}
	defer func() { _ = f.Close() }()
	br := bufio.NewReader(f)
	gz, err := gzip.NewReader(br)
	if err != nil {
		return RecoveryManifest{}, fmt.Errorf("%w: %w", ErrRecoveryCorrupt, err)
	}
	gz.Multistream(false)
	tr := tar.NewReader(gz)
	m, err := readManifestEntry(tr)
	if err != nil {
		return RecoveryManifest{}, err
	}
	// Refuse entries beneath a symlink and symlinks outside the sources, so
	// nothing is written outside the destination.
	var links []string
	for _, want := range m.Entries {
		if err := validRecoveryName(want.Path); err != nil {
			return RecoveryManifest{}, err
		}
		for _, l := range links {
			if strings.HasPrefix(want.Path, l+"/") {
				return RecoveryManifest{}, fmt.Errorf("%w: %q lies beneath the symbolic link %q", ErrRecoveryCorrupt, want.Path, l)
			}
		}
		if want.Type == "symlink" {
			if !strings.HasPrefix(want.Path, recoverySrcPrefix) {
				return RecoveryManifest{}, fmt.Errorf("%w: symbolic link %q outside the sources", ErrRecoveryCorrupt, want.Path)
			}
			links = append(links, want.Path)
		}
		hdr, err := tr.Next()
		if err != nil {
			return RecoveryManifest{}, fmt.Errorf("%w: %s missing", ErrRecoveryCorrupt, want.Path)
		}
		if err := checkRecoveryHeader(hdr, want); err != nil {
			return RecoveryManifest{}, err
		}
		if want.Type != "file" {
			if err := visit(want, nil); err != nil {
				return RecoveryManifest{}, err
			}
			continue
		}
		// Hand the file to visit, then check its size and hash.
		h := sha256.New()
		counted := &countingReader{r: io.TeeReader(corruptReader{r: tr, path: want.Path}, h)}
		if err := visit(want, counted); err != nil {
			return RecoveryManifest{}, err
		}
		if _, err := io.Copy(io.Discard, counted); err != nil {
			return RecoveryManifest{}, fmt.Errorf("%w: %s unreadable", ErrRecoveryCorrupt, want.Path)
		}
		if counted.n != want.Size || hex.EncodeToString(h.Sum(nil)) != want.SHA256 {
			return RecoveryManifest{}, fmt.Errorf("%w: %s does not match its hash", ErrRecoveryCorrupt, want.Path)
		}
	}
	if _, err := tr.Next(); !errors.Is(err, io.EOF) {
		return RecoveryManifest{}, fmt.Errorf("%w: entries beyond the manifest", ErrRecoveryCorrupt)
	}
	// Read the trailing padding so the gzip checksum covers every byte, and
	// refuse anything after it.
	n, err := io.CopyN(io.Discard, gz, tarRecordSize+1)
	switch {
	case n > tarRecordSize:
		return RecoveryManifest{}, fmt.Errorf("%w: data after the archive", ErrRecoveryCorrupt)
	case !errors.Is(err, io.EOF):
		return RecoveryManifest{}, fmt.Errorf("%w: %w", ErrRecoveryCorrupt, err)
	}
	if _, err := br.ReadByte(); !errors.Is(err, io.EOF) {
		return RecoveryManifest{}, fmt.Errorf("%w: data after the archive", ErrRecoveryCorrupt)
	}
	return m, nil
}

// corruptReader reports a failed read of archive entry path, a damaged
// compressed stream, as ErrRecoveryCorrupt.
type corruptReader struct {
	r    io.Reader
	path string
}

// Read implements io.Reader.
func (c corruptReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = fmt.Errorf("%w: %s unreadable: %w", ErrRecoveryCorrupt, c.path, err)
	}
	return n, err
}

// countingReader counts the bytes read through it.
type countingReader struct {
	r io.Reader
	n int64
}

// Read implements io.Reader.
func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// validRecoveryName accepts only clean names under src/ or git/.
func validRecoveryName(name string) error {
	if name == "" || path.Clean(name) != name || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") ||
		name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "/../") {
		return fmt.Errorf("%w: unsafe entry %q", ErrRecoveryCorrupt, name)
	}
	if name != strings.TrimSuffix(recoverySrcPrefix, "/") && !strings.HasPrefix(name, recoverySrcPrefix) && !strings.HasPrefix(name, recoveryGitPrefix) {
		return fmt.Errorf("%w: unexpected entry %q", ErrRecoveryCorrupt, name)
	}
	return nil
}

// checkRecoveryHeader compares a tar header with its manifest entry.
func checkRecoveryHeader(hdr *tar.Header, want RecoveryEntry) error {
	name := strings.TrimSuffix(hdr.Name, "/")
	ok := name == want.Path && hdr.Mode&0o777 == int64(want.Mode&0o777)
	switch want.Type {
	case "dir":
		ok = ok && hdr.Typeflag == tar.TypeDir
	case "symlink":
		ok = ok && hdr.Typeflag == tar.TypeSymlink && hdr.Linkname == want.Target
	case "file":
		ok = ok && hdr.Typeflag == tar.TypeReg && hdr.Size == want.Size
	default:
		ok = false
	}
	if !ok {
		return fmt.Errorf("%w: %s does not match its manifest entry", ErrRecoveryCorrupt, want.Path)
	}
	return nil
}

// ExtractRecovery verifies archive p while restoring its sources into the
// staging's src/ and its Git storage into RepositoryDir, and returns the
// recorded binding, remote state and manifest.
func (is *ImportStaging) ExtractRecovery(ctx context.Context, p string) (Binding, RemoteState, RecoveryManifest, error) {
	logging.Trace(ctx, nil, "extract recovery archive", "archive", p)
	var bindingData, remoteData bytes.Buffer
	var links []string
	srcDir, repoDir := is.SrcDir(), is.RepositoryDir()
	// Restore each verified entry, then check every restored symlink
	// resolves inside src/.
	m, err := walkRecovery(p, func(e RecoveryEntry, content io.Reader) error {
		var dest string
		switch {
		case e.Path == recoveryBinding:
			_, err := io.Copy(&bindingData, content)
			return err
		case e.Path == recoveryRemote:
			_, err := io.Copy(&remoteData, content)
			return err
		case e.Path == strings.TrimSuffix(recoverySrcPrefix, "/"):
			dest = srcDir
		case strings.HasPrefix(e.Path, recoverySrcPrefix):
			dest = filepath.Join(srcDir, filepath.FromSlash(strings.TrimPrefix(e.Path, recoverySrcPrefix)))
		case e.Path == strings.TrimSuffix(recoveryRepoDir, "/"):
			dest = repoDir
		case strings.HasPrefix(e.Path, recoveryRepoDir):
			dest = filepath.Join(repoDir, filepath.FromSlash(strings.TrimPrefix(e.Path, recoveryRepoDir)))
		default:
			return fmt.Errorf("%w: unexpected entry %q", ErrRecoveryCorrupt, e.Path)
		}
		if e.Type == "symlink" {
			links = append(links, strings.TrimPrefix(e.Path, recoverySrcPrefix))
		}
		return restoreEntry(dest, e, content)
	})
	if err == nil {
		err = restoredLinksInside(srcDir, links)
	}
	if err != nil {
		return Binding{}, RemoteState{}, RecoveryManifest{}, err
	}
	// Decode the recorded binding and remote state.
	var b Binding
	if err := json.Unmarshal(bindingData.Bytes(), &b); err != nil || b.Format != bindingFormat || b.Path == "" || b.BaseBranch == "" || !b.Remote.valid() {
		return Binding{}, RemoteState{}, RecoveryManifest{}, fmt.Errorf("%w: no valid binding", ErrRecoveryCorrupt)
	}
	var st RemoteState
	if remoteData.Len() > 0 {
		if err := json.Unmarshal(remoteData.Bytes(), &st); err != nil {
			return Binding{}, RemoteState{}, RecoveryManifest{}, fmt.Errorf("%w: unreadable remote state", ErrRecoveryCorrupt)
		}
	}
	if _, err := os.Stat(filepath.Join(repoDir, "HEAD")); err != nil {
		return Binding{}, RemoteState{}, RecoveryManifest{}, fmt.Errorf("%w: no Git storage", ErrRecoveryCorrupt)
	}
	b.Instance, b.State = "", ""
	return b, st, m, nil
}

// restoredLinksInside refuses, as ErrRecoveryCorrupt, a restored symlink
// under srcDir that resolves outside it through other symlinks.
func restoredLinksInside(srcDir string, links []string) error {
	if len(links) == 0 {
		return nil
	}
	root, err := os.OpenRoot(srcDir)
	if err != nil {
		return fmt.Errorf("restore sources: %w", err)
	}
	defer func() { _ = root.Close() }()
	if err := symlinksResolveInside(root, links); err != nil {
		return fmt.Errorf("%w: %w", ErrRecoveryCorrupt, err)
	}
	return nil
}

// restoreEntry recreates one verified entry at dest; a symlink whose target
// is absolute or leaves src/ lexically is ErrRecoveryCorrupt.
func restoreEntry(dest string, e RecoveryEntry, content io.Reader) error {
	perm := fs.FileMode(e.Mode) & fs.ModePerm
	switch e.Type {
	case "dir":
		if err := os.MkdirAll(dest, dirPerm); err != nil {
			return fmt.Errorf("restore %s: %w", e.Path, err)
		}
		return nil
	case "symlink":
		if err := symlinkInsideSrc(e.Path, e.Target); err != nil {
			return fmt.Errorf("%w: %w", ErrRecoveryCorrupt, err)
		}
		if err := os.MkdirAll(filepath.Dir(dest), dirPerm); err != nil {
			return fmt.Errorf("restore %s: %w", e.Path, err)
		}
		if err := os.Symlink(e.Target, dest); err != nil {
			return fmt.Errorf("restore %s: %w", e.Path, err)
		}
		return nil
	default:
		if err := os.MkdirAll(filepath.Dir(dest), dirPerm); err != nil {
			return fmt.Errorf("restore %s: %w", e.Path, err)
		}
		// #nosec G304 -- a verified archive name under the restore staging.
		f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm|0o600)
		if err != nil {
			return fmt.Errorf("restore %s: %w", e.Path, err)
		}
		if _, err := io.Copy(f, content); err != nil {
			_ = f.Close()
			return fmt.Errorf("restore %s: %w", e.Path, err)
		}
		if err := f.Close(); err != nil {
			return fmt.Errorf("restore %s: %w", e.Path, err)
		}
		return nil
	}
}
