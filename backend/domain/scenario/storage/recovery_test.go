package storage

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/gitstore"
)

// recoveryFixture is a linked scenario with a real private storage (branch
// "work" at c1, c2 unreferenced), an executable and a symbolic link in its
// sources, and a recorded remote state.
func recoveryFixture(t *testing.T) (*Repository, string, Binding, string) {
	t.Helper()
	r, dir, b := linkedFixture(t)
	c1, _ := realStore(t, dir)
	writeNested(t, filepath.Join(dir, srcRel, "files", "run.sh"), "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(dir, srcRel, "files", "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("run.py", filepath.Join(dir, srcRel, "files", "alias.py")); err != nil {
		t.Fatal(err)
	}
	b.Remote = Remote{Provider: RemoteProvider, Base: RemoteRepository{ID: 5, Owner: "org", Name: "plant"}, Publication: RemoteRepository{ID: 9, Owner: "me", Name: "plant"}}
	b, err := r.WriteBinding(t.Context(), "demo", b)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.WriteRemoteState(t.Context(), "demo", b.Instance, b.Remote, RemoteState{AttemptedAt: time.Unix(1_700_000_100, 0).UTC(), Failure: "unavailable"}); err != nil {
		t.Fatal(err)
	}
	return r, dir, b, c1
}

// treeDigest renders every entry under dir as path:type:mode:content.
func treeDigest(t *testing.T, dir string) string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		info, err := d.Info()
		if err != nil {
			return err
		}
		line := rel + ":" + info.Mode().String()
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, _ := os.Readlink(p)
			line += ":->" + target
		case d.Type().IsRegular():
			data, _ := os.ReadFile(p)
			line += ":" + string(data)
		}
		out = append(out, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, "\n")
}

// TestRecoveryRestoresSourcesHistoryAndLink checks a written recovery archive
// restores the sources, the Git storage and the binding.
func TestRecoveryRestoresSourcesHistoryAndLink(t *testing.T) {
	r, dir, b, c1 := recoveryFixture(t)
	recoveries := t.TempDir()
	now := time.Unix(1_700_000_200, 0)
	path, err := r.WriteRecovery(t.Context(), "demo", recoveries, RecoveryInfo{Reason: RecoveryForDelete, Revision: "rev-1", Branches: []RecoveryBranch{{Name: "work", Head: c1}}}, now)
	if err != nil {
		t.Fatalf("WriteRecovery: %v", err)
	}
	if filepath.Dir(path) != recoveries || !strings.HasPrefix(filepath.Base(path), "demo-"+now.UTC().Format("20060102T150405Z")+"-") {
		t.Fatalf("archive path = %s", path)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(recoveries, ".tmp-*")); len(leftovers) != 0 {
		t.Fatalf("temporary files left: %v", leftovers)
	}
	list, err := ListRecoveries(t.Context(), recoveries)
	if err != nil || len(list) != 1 || list[0].Damaged || list[0].Manifest.Scenario != "demo" || list[0].Manifest.Reason != RecoveryForDelete ||
		list[0].Manifest.Revision != "rev-1" || list[0].Manifest.Branches[0].Head != c1 || !list[0].Manifest.CreatedAt.Equal(now) {
		t.Fatalf("ListRecoveries = %+v, %v", list, err)
	}
	if got, err := RecoveryPath(t.Context(), recoveries, list[0].Name); err != nil || got != path {
		t.Fatalf("RecoveryPath = %s, %v", got, err)
	}
	sourcesBefore := treeDigest(t, filepath.Join(dir, srcRel))

	// The scenario goes away; the archive brings it back under a new id.
	if err := r.Delete(t.Context(), "demo"); err != nil {
		t.Fatal(err)
	}
	staging, err := r.NewImportStaging(t.Context(), "restored", false)
	if err != nil {
		t.Fatal(err)
	}
	defer staging.Discard()
	restored, state, manifest, err := staging.ExtractRecovery(t.Context(), path)
	if err != nil {
		t.Fatalf("ExtractRecovery: %v", err)
	}
	if manifest.Scenario != "demo" || restored.Path != b.Path || restored.BaseBranch != b.BaseBranch || restored.Instance != "" || state.Failure != "unavailable" {
		t.Fatalf("extracted binding %+v, state %+v", restored, state)
	}
	if err := staging.Publish(t.Context(), r, "restored", restored, state); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	newDir := filepath.Join(filepath.Dir(dir), "restored")
	if got := treeDigest(t, filepath.Join(newDir, srcRel)); got != sourcesBefore {
		t.Fatalf("restored sources differ:\n%s\nwant\n%s", got, sourcesBefore)
	}
	instance, err := r.EnsureInstance(t.Context(), "restored")
	if err != nil || instance == b.Instance {
		t.Fatalf("restored instance = %q, %v; want a new one", instance, err)
	}
	binding, err := r.ReadBinding(t.Context(), "restored", instance)
	if err != nil || binding.Path != b.Path || binding.BaseBranch != b.BaseBranch || binding.Remote != b.Remote {
		t.Fatalf("restored binding = %+v, %v", binding, err)
	}
	if st, err := r.ReadRemoteState(t.Context(), "restored", instance, binding.Remote); err != nil || st.Failure != "unavailable" {
		t.Fatalf("restored remote state = %+v, %v", st, err)
	}
	store, err := gitstore.Open(t.Context(), filepath.Join(newDir, filepath.FromSlash(gitRepositoryRel)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if head, err := store.Branch("work"); err != nil || head != c1 {
		t.Fatalf("restored branch work = %s, %v; want %s", head, err, c1)
	}
}

// TestWriteRecoveryRefusals checks WriteRecovery refuses a directory inside
// the root or unset, an unlinked scenario and an unwritable directory, and
// RecoveryPath refuses invalid or missing names.
func TestWriteRecoveryRefusals(t *testing.T) {
	r, dir, _, _ := recoveryFixture(t)
	root := filepath.Dir(dir)
	for name, d := range map[string]string{"the scenarios root": root, "inside the root": filepath.Join(root, "keep"), "not configured": ""} {
		if _, err := r.WriteRecovery(t.Context(), "demo", d, RecoveryInfo{Reason: RecoveryForDelete}, time.Now()); err == nil {
			t.Fatalf("a recovery directory in %s was accepted", name)
		}
	}
	unlinked, srcDir, _ := sourceFixture(t)
	_ = srcDir
	if _, err := unlinked.WriteRecovery(t.Context(), "demo", t.TempDir(), RecoveryInfo{}, time.Now()); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("recovery of an unlinked scenario = %v, want ErrNotLinked", err)
	}
	// An unwritable directory: the write fails and leaves nothing.
	locked := t.TempDir()
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(locked, 0o700) }()
	if _, err := r.WriteRecovery(t.Context(), "demo", locked, RecoveryInfo{Reason: RecoveryForDelete}, time.Now()); err == nil {
		t.Fatal("a recovery into an unwritable directory succeeded")
	}
	if entries, _ := os.ReadDir(locked); len(entries) != 0 {
		t.Fatalf("a failed write left %v", entries)
	}
	if _, err := RecoveryPath(t.Context(), t.TempDir(), "../../etc/passwd"); !errors.Is(err, ErrRecoveryNotFound) {
		t.Fatalf("RecoveryPath(traversal) = %v", err)
	}
	if _, err := RecoveryPath(t.Context(), t.TempDir(), "demo-20231114T222320Z-0123abcd.heracles-recovery.tar.gz"); !errors.Is(err, ErrRecoveryNotFound) {
		t.Fatalf("RecoveryPath(missing) = %v", err)
	}
	// An unconfigured directory never resolves against the working
	// directory, even when an archive of that name is there.
	const name = "demo-20231114T222320Z-0123abcd.heracles-recovery.tar.gz"
	t.Chdir(t.TempDir())
	if err := os.WriteFile(name, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RecoveryPath(t.Context(), "", name); !errors.Is(err, ErrRecoveryNotFound) {
		t.Fatalf("RecoveryPath(unconfigured) = %v", err)
	}
	if list, err := ListRecoveries(t.Context(), filepath.Join(t.TempDir(), "absent")); err != nil || len(list) != 0 {
		t.Fatalf("ListRecoveries(absent) = %v, %v", list, err)
	}
}

// rewriteArchive decompresses archive src, lets edit change its entries,
// and writes the result to a new file, returning its path.
func rewriteArchive(t *testing.T, src string, edit func(hdrs []*tar.Header, bodies [][]byte) ([]*tar.Header, [][]byte)) string {
	t.Helper()
	f, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var hdrs []*tar.Header
	var bodies [][]byte
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(tr)
		hdrs, bodies = append(hdrs, h), append(bodies, body)
	}
	hdrs, bodies = edit(hdrs, bodies)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for i, h := range hdrs {
		h.Size = int64(len(bodies[i]))
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write(bodies[i])
	}
	_ = tw.Close()
	_ = zw.Close()
	out := filepath.Join(t.TempDir(), filepath.Base(src))
	if err := os.WriteFile(out, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestRecoveryDetectsEveryDamage checks verifyRecovery rejects each kind of
// tampered or truncated archive.
func TestRecoveryDetectsEveryDamage(t *testing.T) {
	r, _, _, _ := recoveryFixture(t)
	path, err := r.WriteRecovery(t.Context(), "demo", t.TempDir(), RecoveryInfo{Reason: RecoveryForUnlink}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	indexOf := func(hdrs []*tar.Header, name string) int {
		for i, h := range hdrs {
			if h.Name == name {
				return i
			}
		}
		t.Fatalf("no entry %s", name)
		return -1
	}
	damaged := map[string]string{
		"a flipped byte": func() string {
			bad := append([]byte(nil), data...)
			bad[len(bad)/2] ^= 0xff
			p := filepath.Join(t.TempDir(), "x.tar.gz")
			_ = os.WriteFile(p, bad, 0o600)
			return p
		}(),
		"a truncated archive": func() string {
			p := filepath.Join(t.TempDir(), "x.tar.gz")
			_ = os.WriteFile(p, data[:len(data)/2], 0o600)
			return p
		}(),
		"a cut gzip trailer": func() string {
			p := filepath.Join(t.TempDir(), "x.tar.gz")
			_ = os.WriteFile(p, data[:len(data)-4], 0o600)
			return p
		}(),
		"data after the archive": func() string {
			p := filepath.Join(t.TempDir(), "x.tar.gz")
			_ = os.WriteFile(p, append(append([]byte(nil), data...), 0x1f, 0x8b), 0o600)
			return p
		}(),
		"not gzip": func() string {
			p := filepath.Join(t.TempDir(), "x.tar.gz")
			_ = os.WriteFile(p, []byte("plain text"), 0o600)
			return p
		}(),
		"altered content": rewriteArchive(t, path, func(h []*tar.Header, b [][]byte) ([]*tar.Header, [][]byte) {
			b[indexOf(h, "src/files/run.py")] = []byte("print('evil')\n")
			return h, b
		}),
		"an extra entry": rewriteArchive(t, path, func(h []*tar.Header, b [][]byte) ([]*tar.Header, [][]byte) {
			return append(h, &tar.Header{Name: "src/extra", Mode: 0o600, Typeflag: tar.TypeReg}), append(b, []byte("x"))
		}),
		"a missing entry": rewriteArchive(t, path, func(h []*tar.Header, b [][]byte) ([]*tar.Header, [][]byte) {
			i := indexOf(h, "git/binding.json")
			return append(h[:i:i], h[i+1:]...), append(b[:i:i], b[i+1:]...)
		}),
		"no manifest first": rewriteArchive(t, path, func(h []*tar.Header, b [][]byte) ([]*tar.Header, [][]byte) {
			return h[1:], b[1:]
		}),
		"an unsafe name": rewriteArchive(t, path, func(h []*tar.Header, b [][]byte) ([]*tar.Header, [][]byte) {
			var m RecoveryManifest
			_ = json.Unmarshal(b[0], &m)
			m.Entries = append([]RecoveryEntry{{Path: "src/../../escape", Type: "file"}}, m.Entries...)
			b[0], _ = json.Marshal(m)
			return h, b
		}),
		"a changed mode": rewriteArchive(t, path, func(h []*tar.Header, b [][]byte) ([]*tar.Header, [][]byte) {
			h[indexOf(h, "src/files/run.sh")].Mode = 0o644
			return h, b
		}),
	}
	for name, p := range damaged {
		if _, err := verifyRecovery(p); err == nil {
			t.Fatalf("%s: verifyRecovery accepted it", name)
		}
		staging, err := r.NewImportStaging(t.Context(), "broken", false)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := staging.ExtractRecovery(t.Context(), p); err == nil {
			t.Fatalf("%s: ExtractRecovery accepted it", name)
		}
		staging.Discard()
		if ids, _ := r.IDs(t.Context()); len(ids) != 1 {
			t.Fatalf("%s: a damaged restore left scenarios %v", name, ids)
		}
	}
	// A listing shows a damaged archive as such instead of failing.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "demo-20231114T222320Z-0123abcd.heracles-recovery.tar.gz"), []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if list, err := ListRecoveries(t.Context(), dir); err != nil || len(list) != 1 || !list[0].Damaged {
		t.Fatalf("listing of a damaged archive = %+v, %v", list, err)
	}
}

// TestAFlippedByteThatChangesTheContentIsCorruption checks damage anywhere
// in the compressed stream, an entry's content included, is
// ErrRecoveryCorrupt whenever it changes what the stream decodes to. A flip
// inside a redundant part of the deflate encoding decodes to the same bytes
// under a valid checksum: there is nothing to detect, and the archive must
// still extract.
func TestAFlippedByteThatChangesTheContentIsCorruption(t *testing.T) {
	r, _, _, _ := recoveryFixture(t)
	path, err := r.WriteRecovery(t.Context(), "demo", t.TempDir(), RecoveryInfo{Reason: RecoveryForUnlink}, time.Unix(1_700_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	original, ok := decompressed(data)
	if !ok {
		t.Fatal("the written archive does not decompress")
	}
	// Past the 10-byte gzip header, before the 8-byte trailer; the archive
	// is fixed, so the sampled offsets are too.
	step := max(1, (len(data)-18)/128)
	for at := 10; at < len(data)-8; at += step {
		bad := append([]byte(nil), data...)
		bad[at] ^= 0xff
		p := filepath.Join(t.TempDir(), "x.tar.gz")
		if err := os.WriteFile(p, bad, 0o600); err != nil {
			t.Fatal(err)
		}
		staging, err := r.NewImportStaging(t.Context(), "broken", false)
		if err != nil {
			t.Fatal(err)
		}
		_, _, _, err = staging.ExtractRecovery(t.Context(), p)
		staging.Discard()
		if errors.Is(err, ErrRecoveryCorrupt) {
			continue
		}
		if same, ok := decompressed(bad); !ok || !bytes.Equal(same, original) {
			t.Fatalf("byte %d flipped changes the content: ExtractRecovery = %v, want ErrRecoveryCorrupt", at, err)
		}
		if err != nil {
			t.Fatalf("byte %d flipped leaves the content intact: ExtractRecovery = %v, want success", at, err)
		}
	}
}

// decompressed returns the single gzip member data decodes to, and whether
// it decodes whole under a valid checksum.
func decompressed(data []byte) ([]byte, bool) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	gz.Multistream(false)
	out, err := io.ReadAll(gz)
	return out, err == nil
}

// TestARecoveryNeverReachesOutsideItsDestination checks crafted symlink
// TestARecoveryNeverReachesOutsideItsDestination checks a crafted archive
// whose manifest agrees with its content can neither write outside the
// staging nor restore a symlink that resolves outside the restored src/.
func TestARecoveryNeverReachesOutsideItsDestination(t *testing.T) {
	r, _, _, _ := recoveryFixture(t)
	path, err := r.WriteRecovery(t.Context(), "demo", t.TempDir(), RecoveryInfo{Reason: RecoveryForUnlink}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	crafted := func(entries []RecoveryEntry, bodies [][]byte) string {
		return rewriteArchive(t, path, func(h []*tar.Header, b [][]byte) ([]*tar.Header, [][]byte) {
			var m RecoveryManifest
			if err := json.Unmarshal(b[0], &m); err != nil {
				t.Fatal(err)
			}
			for i, e := range entries {
				m.Entries = append(m.Entries, e)
				hdr := &tar.Header{Name: e.Path, Mode: int64(e.Mode), Typeflag: tar.TypeReg}
				switch e.Type {
				case "symlink":
					hdr.Typeflag, hdr.Linkname = tar.TypeSymlink, e.Target
				case "dir":
					hdr.Typeflag, hdr.Name = tar.TypeDir, e.Path+"/"
				}
				h, b = append(h, hdr), append(b, bodies[i])
			}
			b[0], _ = json.Marshal(m)
			return h, b
		})
	}
	sum := sha256.Sum256([]byte("x"))
	file := func(p string) RecoveryEntry {
		return RecoveryEntry{Path: p, Type: "file", Mode: 0o600, Size: 1, SHA256: hex.EncodeToString(sum[:])}
	}
	link := func(p, target string) RecoveryEntry {
		return RecoveryEntry{Path: p, Type: "symlink", Mode: 0o777, Target: target}
	}
	dir := RecoveryEntry{Path: "src/a", Type: "dir", Mode: 0o750}
	cases := []struct {
		name     string
		entries  []RecoveryEntry
		bodies   [][]byte
		verified bool
		ok       bool
	}{
		{"an entry beneath a link", []RecoveryEntry{link("src/evil", outside), file("src/evil/x")}, [][]byte{nil, []byte("x")}, false, false},
		{"a link in the Git storage", []RecoveryEntry{link("git/repository.git/evil", outside)}, [][]byte{nil}, false, false},
		{"an absolute link target", []RecoveryEntry{link("src/evil", outside)}, [][]byte{nil}, true, false},
		{"a lexical escape", []RecoveryEntry{link("src/evil", "../../x")}, [][]byte{nil}, true, false},
		{"an escape through another link", []RecoveryEntry{dir, link("src/a/b", ".."), link("src/c", "a/b/../..")}, [][]byte{nil, nil, nil}, true, false},
		{"a link resolving inside src", []RecoveryEntry{link("src/alias", "scenario.yaml")}, [][]byte{nil}, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			archive := crafted(tc.entries, tc.bodies)
			if _, err := verifyRecovery(archive); (err == nil) != tc.verified {
				t.Fatalf("verifyRecovery = %v, want verified %v", err, tc.verified)
			}
			staging, err := r.NewImportStaging(t.Context(), "crafted", false)
			if err != nil {
				t.Fatal(err)
			}
			defer staging.Discard()
			_, _, _, err = staging.ExtractRecovery(t.Context(), archive)
			if tc.ok && err != nil {
				t.Fatalf("ExtractRecovery = %v", err)
			}
			if !tc.ok && !errors.Is(err, ErrRecoveryCorrupt) {
				t.Fatalf("ExtractRecovery = %v, want ErrRecoveryCorrupt", err)
			}
			if entries, _ := os.ReadDir(outside); len(entries) != 0 {
				t.Fatalf("the archive wrote %v outside its destination", entries)
			}
		})
	}
}

// TestCopyCheckedRefusesAFileThatChanged checks copyChecked refuses a hash mismatch.
func TestCopyCheckedRefusesAFileThatChanged(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	writeFile(t, p, "now")
	sum, size, err := hashFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := copyChecked(&out, p, RecoveryEntry{Path: "src/f", Size: size, SHA256: sum}); err != nil || out.String() != "now" {
		t.Fatalf("copyChecked = %v, %q", err, out.String())
	}
	if err := copyChecked(&out, p, RecoveryEntry{Path: "src/f", Size: size, SHA256: strings.Repeat("0", 64)}); err == nil {
		t.Fatal("a changed file was archived")
	}
	if _, err := diskPathOf("elsewhere/f", recoverySources("/s")); err == nil {
		t.Fatal("an entry without a source was mapped")
	}
}
