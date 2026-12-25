package storage

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/domain/scenario"
	"heracles/backend/logging"
)

// executables writes files/run.sh, executable, and files/data.txt, which is
// not, under the scenario directory dir.
func executables(t *testing.T, dir string) {
	t.Helper()
	for name, mode := range map[string]fs.FileMode{"run.sh": 0o755, "data.txt": 0o644} {
		path := filepath.Join(dir, "src", "files", name)
		writeNested(t, path, name)
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
}

// TestEveryNewScenarioKeepsTheExecutableBit checks a script stays executable, and
// data does not become so, in a copy of a template, a duplicate and an import.
func TestEveryNewScenarioKeepsTheExecutableBit(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	executables(t, filepath.Join(root, "demo"))
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	if err := r.Create(t.Context(), "created", "Created", "", "", filepath.Join(root, "demo")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := duplicateForTest(t, r, "duplicated", "Duplicated"); err != nil {
		t.Fatalf("Duplicate: %v", err)
	}
	if _, err := r.Import(t.Context(), "imported", exportWith(t, r, false), testLimits); err != nil {
		t.Fatalf("Import: %v", err)
	}
	for _, id := range []string{"created", "duplicated", "imported"} {
		for name, want := range map[string]bool{"run.sh": true, "data.txt": false} {
			info, err := os.Stat(filepath.Join(root, id, "src", "files", name))
			if err != nil || (info.Mode()&0o100 != 0) != want {
				t.Errorf("%s of %s: executable = %v, %v; want %v", name, id, info.Mode(), err, want)
			}
		}
	}
}

// TestDuplicateKeepsTheSecrets checks a duplicate loads with every value of its
// source, stored or in clear in a descriptor written by hand, holds none in its
// own source, and stores them for the owner alone.
func TestDuplicateKeepsTheSecrets(t *testing.T) {
	root := t.TempDir()
	writeSourceFileForTest(t, root, "scenario.yaml", "nodes:\n  - {name: n, image: \"alpine:3.20\", env: [\"TOKEN=t0k\", \"PASSWORD=[REDACTED]\"]}\n")
	writeStoreFile(t, root, `{"Nodes[Name=n].Env[PASSWORD#0]":"st0red"}`)
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	snap, err := r.CreateSnapshot(t.Context(), "demo", mustObserve(t, r, "demo"))
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Remove(t.Context())
	// A save after the snapshot does not reach the copy.
	writeStoreFile(t, root, `{"Nodes[Name=n].Env[PASSWORD#0]":"later"}`)
	if err := r.Duplicate(t.Context(), snap, "copy", "Copy"); err != nil {
		t.Fatalf("Duplicate: %v", err)
	}
	assertSealed(t, "the copy's descriptor", readSourceFile(t, root, "copy", "scenario.yaml"))
	sc, err := r.Load(t.Context(), "copy")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(sc.Nodes[0].Env, " "); got != "TOKEN=t0k PASSWORD=st0red" {
		t.Errorf("the copy's env = %q, want every value of the source", got)
	}
	if info, err := os.Stat(filepath.Join(root, "copy", secretsRel)); err != nil || info.Mode().Perm() != secretPerm {
		t.Errorf("the copy's store = %v, %v; want mode %o", info, err, secretPerm)
	}
}

// TestDuplicateStopsWithItsCaller checks a cancelled duplicate publishes
// nothing.
func TestDuplicateStopsWithItsCaller(t *testing.T) {
	root := t.TempDir()
	r := duplicateFixture(t, root)
	snap, err := r.CreateSnapshot(t.Context(), "demo", mustObserve(t, r, "demo"))
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Remove(t.Context())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.Duplicate(ctx, snap, "copy", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("Duplicate = %v, want the cancellation", err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 {
		t.Fatalf("scenarios root = %v, %v; want only the source", entries, err)
	}
}

// TestSaveMetadataWritesOnlyTheDescriptor checks an edit of the details touches
// neither the secret store, even an unreadable one, nor a topology that does not
// validate.
func TestSaveMetadataWritesOnlyTheDescriptor(t *testing.T) {
	root := t.TempDir()
	writeSourceFileForTest(t, root, "scenario.yaml", "nodes:\n  - {name: n, runtime: ghost, env: [\"TOKEN=t0k\"]}\n")
	writeStoreFile(t, root, "{")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	if err := r.SaveMetadata(t.Context(), "demo", "about", "Gauge"); err != nil {
		t.Fatalf("SaveMetadata: %v", err)
	}
	if got := readSourceFile(t, root, "demo", "scenario.yaml"); !strings.Contains(got, "description: about") || !strings.Contains(got, "TOKEN=t0k") {
		t.Errorf("descriptor = %s", got)
	}
	if got, err := os.ReadFile(filepath.Join(root, "demo", secretsRel)); err != nil || string(got) != "{" {
		t.Errorf("secret store = %q, %v; want it untouched", got, err)
	}
}

// TestDescriptionLimit checks a description past the limit, counted in
// characters, is refused when it is written, and one at the limit is taken.
func TestDescriptionLimit(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir(), nil)
	at, over := strings.Repeat("\u00e8", 280), strings.Repeat("x", 281)
	if err := r.Create(t.Context(), "long", "", over, "", ""); !errors.Is(err, scenario.ErrInvalidContent) {
		t.Errorf("Create = %v, want ErrInvalidContent", err)
	}
	if err := r.Create(t.Context(), "demo", "", at, "", ""); err != nil {
		t.Errorf("Create at the limit = %v", err)
	}
	if err := r.SaveMetadata(t.Context(), "demo", over, ""); !errors.Is(err, scenario.ErrInvalidContent) {
		t.Errorf("SaveMetadata = %v, want ErrInvalidContent", err)
	}
	if err := r.SaveMetadata(t.Context(), "demo", at, ""); err != nil {
		t.Errorf("SaveMetadata at the limit = %v", err)
	}
}

// TestExportWithSecretsUsesTheSnapshotsOwn checks a save between the snapshot
// and the export changes neither the topology nor the values archived.
func TestExportWithSecretsUsesTheSnapshotsOwn(t *testing.T) {
	root := t.TempDir()
	writeClearScenario(t, root)
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	if err := r.sealDir(filepath.Join(root, "demo"), "demo"); err != nil {
		t.Fatal(err)
	}
	snap, err := r.CreateSnapshot(t.Context(), "demo", mustObserve(t, r, "demo"))
	if err != nil {
		t.Fatal(err)
	}
	writeStoreFile(t, root, `{"Nodes[Name=renamed].Env[TOKEN#0]":"later"}`)
	rc, err := r.ExportSnapshot(t.Context(), snap, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := readArchive(t, rc)["src/scenario.yaml"]; !strings.Contains(got, "TOKEN=t0k") {
		t.Errorf("archived descriptor = %s, want the value the snapshot was taken with", got)
	}
}

// TestExportWithoutSecretsNeedsNoStore checks a store that cannot be decoded
// does not stop an export that leaves the secrets out.
func TestExportWithoutSecretsNeedsNoStore(t *testing.T) {
	root := t.TempDir()
	writeClearScenario(t, root)
	writeStoreFile(t, root, "{")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	assertSealed(t, "archived descriptor", readArchive(t, exportWith(t, r, false))["src/scenario.yaml"])
}

// TestExportNamesNoHostUser checks no entry of an archive carries the user or
// the group the backend runs as.
func TestExportNamesNoHostUser(t *testing.T) {
	me, err := user.Current()
	if err != nil {
		t.Skip("the test's user has no name here")
	}
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	gz, err := gzip.NewReader(exportWith(t, r, false))
	if err != nil {
		t.Fatal(err)
	}
	for tr := tar.NewReader(gz); ; {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Uid != 0 || hdr.Gid != 0 || hdr.Uname == me.Username || hdr.Uname != "" || hdr.Gname != "" {
			t.Errorf("%s belongs to %d:%d %q:%q", hdr.Name, hdr.Uid, hdr.Gid, hdr.Uname, hdr.Gname)
		}
	}
}

// TestExportOfAGrowingFileIsUnstable checks a file that grows while the archive
// is written fails the stream as a changed source.
func TestExportOfAGrowingFileIsUnstable(t *testing.T) {
	r, srcDir := sourceFixture(t)
	big := filepath.Join(srcDir, "files", "a-big.bin")
	// Larger than gzip holds back, so the writer waits inside it.
	content := make([]byte, 1<<20)
	_, _ = rand.Read(content)
	writeFile(t, big, string(content))
	rc := exportWith(t, r, false)
	defer func() { _ = rc.Close() }()
	if _, err := io.ReadFull(rc, make([]byte, 1<<17)); err != nil {
		t.Fatal(err)
	}
	appendTo(t, big)
	if _, err := io.Copy(io.Discard, rc); !errors.Is(err, ErrSourceUnstable) {
		t.Errorf("export of a file that grew = %v, want ErrSourceUnstable", err)
	}
}

// TestImportRefusesACorruptedArchive checks an archive whose bytes do not match
// the checksum gzip keeps, or that ends before it, is refused and leaves nothing.
func TestImportRefusesACorruptedArchive(t *testing.T) {
	whole := makeArchive(t, map[string]string{"src/scenario.yaml": "name: X\n"})
	sum := bytes.Clone(whole)
	sum[len(sum)-6] ^= 0xff
	for name, archive := range map[string][]byte{"wrong checksum": sum, "no footer": whole[:len(whole)-8]} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			_, err := NewRepository(root, t.TempDir(), t.TempDir(), nil).Import(t.Context(), "x", bytes.NewReader(archive), testLimits)
			if !errors.Is(err, scenario.ErrInvalidContent) {
				t.Errorf("Import = %v, want ErrInvalidContent", err)
			}
			if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
				t.Errorf("scenarios root = %v, %v; want nothing", entries, err)
			}
		})
	}
}

// TestImportBoundsOneFile checks a file over the limit of one is refused.
func TestImportBoundsOneFile(t *testing.T) {
	limits := testLimits
	limits.MaxFileBytes = 10
	for body, ok := range map[string]bool{"0123456789": true, "0123456789a": false} {
		archive := makeArchive(t, map[string]string{"src/scenario.yaml": "nodes: []\n", "src/files/a": body})
		_, err := NewRepository(t.TempDir(), t.TempDir(), t.TempDir(), nil).Import(t.Context(), "x", bytes.NewReader(archive), limits)
		if (err == nil) != ok || !ok && !errors.Is(err, scenario.ErrInvalidContent) {
			t.Errorf("Import of a file of %d bytes = %v, want accepted %v", len(body), err, ok)
		}
	}
}

// TestImportBoundsThePathsAndFolders checks an entry whose path is over the
// limit is refused, and that the folders an entry needs count as entries.
func TestImportBoundsThePathsAndFolders(t *testing.T) {
	deep := strings.Repeat("d/", 511)
	for _, tc := range []struct {
		name, path string
		entries    int
		want       string
	}{
		{"path at the limit", deep + "ab", testMaxEntries, ""},
		{"path over the limit", deep + "abc", testMaxEntries, "longer than 1024 bytes"},
		{"folders within the entries", "a/b/c", 4, ""},
		{"folders over the entries", "a/b/c/d", 4, "more than 4 entries"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			archive := makeArchive(t, map[string]string{"src/scenario.yaml": "nodes: []\n", "src/" + tc.path: "x"})
			_, err := NewRepository(root, t.TempDir(), t.TempDir(), nil).Import(t.Context(), "x", bytes.NewReader(archive), withLimits(testMaxBytes, tc.entries))
			if tc.want == "" {
				if err != nil {
					t.Fatalf("Import = %v", err)
				}
				return
			}
			if !errors.Is(err, scenario.ErrInvalidContent) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Import = %v, want ErrInvalidContent saying %q", err, tc.want)
			}
			if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
				t.Errorf("scenarios root = %v, %v; want nothing", entries, err)
			}
		})
	}
}

// TestIDRule checks the ids a new scenario takes, and that a directory with any
// other name is no scenario.
func TestIDRule(t *testing.T) {
	root := t.TempDir()
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	for _, id := range []string{"a", "7", "swat-stage-2", strings.Repeat("a", 48)} {
		if err := r.Create(t.Context(), id, "", "", "", ""); err != nil {
			t.Errorf("Create(%q) = %v", id, err)
		}
	}
	for _, id := range []string{"", ".", "..", ".create-lab", "-a", "Plant", "my_plant", "lab.v2", "a/b", strings.Repeat("a", 49)} {
		if err := r.Create(t.Context(), id, "", "", "", ""); !errors.Is(err, ErrInvalidID) {
			t.Errorf("Create(%q) = %v, want ErrInvalidID", id, err)
		}
	}
	writeScenarioDir(t, root, "My_Plant")
	if ids, err := r.IDs(t.Context()); err != nil || len(ids) != 4 {
		t.Errorf("IDs = %v, %v; want the 4 created", ids, err)
	}
}

// TestFailedPurgeIsNeitherListedNorRestored checks what a purge could not
// remove is out of the trash's list and restores to nothing, and that the start
// removes it once it can.
func TestFailedPurgeIsNeitherListedNorRestored(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scenarios")
	writeScenarioDir(t, root, "demo")
	stuck := filepath.Join(root, "demo", "var", "stuck")
	writeNested(t, filepath.Join(stuck, "file"), "x")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	name, err := r.Delete(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	trash := filepath.Join(filepath.Dir(root), "trash")
	chmodStuck := func(mode fs.FileMode) {
		entries, err := os.ReadDir(trash)
		if err != nil || len(entries) != 1 {
			t.Fatalf("trash = %v, %v; want one entry", entries, err)
		}
		if err := os.Chmod(filepath.Join(trash, entries[0].Name(), "var", "stuck"), mode); err != nil {
			t.Fatal(err)
		}
	}
	chmodStuck(0o500)
	t.Cleanup(func() {
		if entries, _ := os.ReadDir(trash); len(entries) == 1 {
			chmodStuck(0o700)
		}
	})
	if err := r.PurgeTrashed(t.Context(), name); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("PurgeTrashed = %v, want the failed removal", err)
	}
	if list, err := r.ListTrash(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("ListTrash = %v, %v; want nothing", list, err)
	}
	if err := r.RestoreTrashed(t.Context(), name, "back"); !errors.Is(err, ErrNotInTrash) {
		t.Errorf("RestoreTrashed = %v, want ErrNotInTrash", err)
	}
	// A start that still cannot remove it says so and goes on.
	var logged bytes.Buffer
	ctx := logging.IntoContext(t.Context(), slog.New(slog.NewTextHandler(&logged, nil)))
	if err := r.RecoverStaging(ctx); err != nil || !strings.Contains(logged.String(), "level=WARN") {
		t.Errorf("RecoverStaging = %v, logged %q; want a warning", err, logged.String())
	}
	chmodStuck(0o700)
	if err := r.RecoverStaging(t.Context()); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(trash); err != nil || len(entries) != 0 {
		t.Errorf("trash after the start = %v, %v; want nothing", entries, err)
	}
}

// TestUnreadableTrashIsNoMissingEntry checks a trash that cannot be read fails
// a restore and a purge as itself.
func TestUnreadableTrashIsNoMissingEntry(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scenarios")
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	name, err := r.Delete(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	defer chmodRestore(t, filepath.Join(filepath.Dir(root), "trash"), 0)()
	if err := r.RestoreTrashed(t.Context(), name, "back"); !errors.Is(err, fs.ErrPermission) || errors.Is(err, ErrNotInTrash) {
		t.Errorf("RestoreTrashed = %v, want the permission error", err)
	}
	if err := r.PurgeTrashed(t.Context(), name); !errors.Is(err, fs.ErrPermission) || errors.Is(err, ErrNotInTrash) {
		t.Errorf("PurgeTrashed = %v, want the permission error", err)
	}
}

// TestDescriptorWithAnIDIsRefused checks scenario.yaml has no id: the directory
// names the scenario.
func TestDescriptorWithAnIDIsRefused(t *testing.T) {
	root := t.TempDir()
	writeSourceFileForTest(t, root, "scenario.yaml", "id: demo\nname: Demo\n")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	if _, err := r.Load(t.Context(), "demo"); !errors.Is(err, ErrInvalidSource) || !strings.Contains(err.Error(), "field id not found") {
		t.Errorf("Load = %v, want the field refused", err)
	}
	writeSourceFileForTest(t, root, "scenario.yaml", "name: Demo\n")
	if sc, err := r.Load(t.Context(), "demo"); err != nil || sc.Name != "Demo" {
		t.Errorf("Load without an id = %+v, %v", sc, err)
	}
}
