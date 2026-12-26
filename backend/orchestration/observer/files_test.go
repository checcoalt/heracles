package observer

import (
	"archive/tar"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// tarOf builds an archive from entries; a name ending in "/" is a directory,
// and a content of "->x" makes a symlink to x.
func tarOf(t *testing.T, entries ...[2]string) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		name, content := e[0], e[1]
		hdr := &tar.Header{Name: name, Mode: 0o644}
		switch {
		case strings.HasSuffix(name, "/"):
			hdr.Typeflag = tar.TypeDir
		case strings.HasPrefix(content, "->"):
			hdr.Typeflag, hdr.Linkname = tar.TypeSymlink, strings.TrimPrefix(content, "->")
		default:
			hdr.Typeflag, hdr.Size = tar.TypeReg, int64(len(content))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

// TestCollectFilesExtractsUnderTheContainerPath checks a copied directory
// lands under files/<node>/ at its container path, links are skipped, an
// entry climbing out with ".." stays under the copied path's parent, and a
// file copied twice is overwritten.
func TestCollectFilesExtractsUnderTheContainerPath(t *testing.T) {
	r := openTestRun(t, 1<<20)
	archive := tarOf(t,
		[2]string{"workspace/", ""},
		[2]string{"workspace/notebook.md", "# notes\n"},
		[2]string{"workspace/tools/scan.py", "print()\n"},
		[2]string{"workspace/link", "->/etc/passwd"},
		[2]string{"../../escape", "x"},
	)
	if err := r.CollectFiles(t.Context(), FilesDir("attacker"), "/home/agent/workspace", archive); err != nil {
		t.Fatalf("CollectFiles: %v", err)
	}
	root := filepath.Join(r.Dir, filesDir, "attacker", "home", "agent", "workspace")
	if got := readChunk(t, filepath.Join(root, "notebook.md")); got != "# notes\n" {
		t.Fatalf("notebook = %q", got)
	}
	if got := readChunk(t, filepath.Join(root, "tools", "scan.py")); got != "print()\n" {
		t.Fatalf("script = %q", got)
	}
	if _, err := os.Lstat(filepath.Join(root, "link")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the symlink was extracted (lstat err %v)", err)
	}
	if got := readChunk(t, filepath.Join(r.Dir, filesDir, "attacker", "home", "agent", "escape")); got != "x" {
		t.Fatalf("climbing entry = %q, want it under the copied path's parent", got)
	}

	// A copied file inside the workspace is copied again: same path, overwritten
	if err := r.CollectFiles(t.Context(), FilesDir("attacker"), "/home/agent/workspace/notebook.md", tarOf(t, [2]string{"notebook.md", "# final\n"})); err != nil {
		t.Fatalf("CollectFiles of the single file: %v", err)
	}
	if got := readChunk(t, filepath.Join(root, "notebook.md")); got != "# final\n" {
		t.Fatalf("notebook after the second copy = %q", got)
	}
}

// TestCollectFilesErrors checks a corrupt or truncated archive and an unwritable
// destination are reported.
func TestCollectFilesErrors(t *testing.T) {
	r := openTestRun(t, 1<<20)
	if err := r.CollectFiles(t.Context(), FilesDir("n"), "/f", strings.NewReader("not a tar archive at all, really not")); err == nil {
		t.Fatal("a corrupt archive was accepted")
	}

	// An archive cut inside a file's content
	cut := tarOf(t, [2]string{"f", strings.Repeat("x", 2048)})
	if err := r.CollectFiles(t.Context(), FilesDir("n"), "/f", bytes.NewReader(cut.Bytes()[:1024])); err == nil {
		t.Fatal("a truncated archive entry was accepted")
	}

	blocked := openTestRun(t, 1<<20)
	if err := os.WriteFile(filepath.Join(blocked.Dir, filesDir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := blocked.CollectFiles(t.Context(), FilesDir("n"), "/f", tarOf(t, [2]string{"f", "x"})); err == nil {
		t.Fatal("a file was written under a regular file")
	}
	if err := blocked.CollectFiles(t.Context(), FilesDir("n"), "/d", tarOf(t, [2]string{"d/", ""})); err == nil {
		t.Fatal("a directory was created under a regular file")
	}
}

// TestNoteRecordsMissingFiles checks notes accumulate in run.json.
func TestNoteRecordsMissingFiles(t *testing.T) {
	r := openTestRun(t, 1<<20)
	if err := r.Note(t.Context(), "attacker: /home/agent/workspace not copied"); err != nil {
		t.Fatal(err)
	}
	if err := r.Note(t.Context(), "second"); err != nil {
		t.Fatal(err)
	}
	if got := mustReadRecord(t, r.Dir).Notes; len(got) != 2 || got[1] != "second" {
		t.Fatalf("notes = %q", got)
	}
}

// TestRecordSeedKeepsTheFirstSeeding checks a seed lands under seeds/<node>/
// at its container path, a repeat of the same bytes changes nothing, and
// different bytes are noted while the first copy is kept.
func TestRecordSeedKeepsTheFirstSeeding(t *testing.T) {
	r := openTestRun(t, 1<<20)
	if err := r.RecordSeed(t.Context(), "attacker", "/home/agent/policy.json", []byte(`{"strategy":1}`)); err != nil {
		t.Fatalf("RecordSeed: %v", err)
	}
	seed := filepath.Join(r.Dir, seedsDir, "attacker", "home", "agent", "policy.json")
	if got := readChunk(t, seed); got != `{"strategy":1}` {
		t.Fatalf("seed = %q", got)
	}

	// The node recreated from the same source: nothing to record
	if err := r.RecordSeed(t.Context(), "attacker", "/home/agent/policy.json", []byte(`{"strategy":1}`)); err != nil {
		t.Fatalf("RecordSeed of the same bytes: %v", err)
	}
	if got := mustReadRecord(t, r.Dir).Notes; len(got) != 0 {
		t.Fatalf("notes after an identical reseed = %q", got)
	}

	// Recreated from an edited source: the first copy stays, the change is noted
	if err := r.RecordSeed(t.Context(), "attacker", "/home/agent/policy.json", []byte(`{"strategy":2}`)); err != nil {
		t.Fatalf("RecordSeed of different bytes: %v", err)
	}
	if got := readChunk(t, seed); got != `{"strategy":1}` {
		t.Fatalf("seed after a changed reseed = %q, want the first", got)
	}
	if got := mustReadRecord(t, r.Dir).Notes; len(got) != 1 || !strings.Contains(got[0], "attacker:/home/agent/policy.json") {
		t.Fatalf("notes = %q", got)
	}
}

// TestRecordSeedErrors checks a path naming no file and an unwritable destination are
// reported.
func TestRecordSeedErrors(t *testing.T) {
	r := openTestRun(t, 1<<20)
	if err := r.RecordSeed(t.Context(), "n", "/", []byte("x")); err == nil {
		t.Fatal("a seed at the container root was recorded")
	}

	blocked := openTestRun(t, 1<<20)
	if err := os.WriteFile(filepath.Join(blocked.Dir, seedsDir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := blocked.RecordSeed(t.Context(), "n", "/f", []byte("x")); err == nil {
		t.Fatal("a seed was written under a regular file")
	}
}

// TestRecordSpecKeepsTheFirstVersion checks a spec lands under specs/ with
// its var/specs name, a repeat of the same bytes changes nothing, and a
// different version is noted while the first is kept.
func TestRecordSpecKeepsTheFirstVersion(t *testing.T) {
	r := openTestRun(t, 1<<20)
	if err := r.RecordSpec(t.Context(), "plc-a.json", []byte(`{"v":1}`)); err != nil {
		t.Fatalf("RecordSpec: %v", err)
	}
	spec := filepath.Join(r.Dir, specsDir, "plc-a.json")
	if got := readChunk(t, spec); got != `{"v":1}` {
		t.Fatalf("spec = %q", got)
	}
	if err := r.RecordSpec(t.Context(), "plc-a.json", []byte(`{"v":1}`)); err != nil {
		t.Fatalf("RecordSpec of the same bytes: %v", err)
	}
	if got := mustReadRecord(t, r.Dir).Notes; len(got) != 0 {
		t.Fatalf("notes after an identical rewrite = %q", got)
	}
	if err := r.RecordSpec(t.Context(), "plc-a.json", []byte(`{"v":2}`)); err != nil {
		t.Fatalf("RecordSpec of different bytes: %v", err)
	}
	if got := readChunk(t, spec); got != `{"v":1}` {
		t.Fatalf("spec after a changed rewrite = %q, want the first", got)
	}
	if got := mustReadRecord(t, r.Dir).Notes; len(got) != 1 || !strings.Contains(got[0], "plc-a.json") {
		t.Fatalf("notes after a changed rewrite = %q", got)
	}
}

// TestRecordSpecErrors checks a name naming no file and a full disk are reported.
func TestRecordSpecErrors(t *testing.T) {
	if !alone(t) {
		return
	}
	r := openTestRun(t, 1<<20)
	if err := r.RecordSpec(t.Context(), "", []byte("x")); err == nil {
		t.Fatal("a spec with no name was recorded")
	}
	lift := limitFileSize(t, 3)
	err := r.RecordSpec(t.Context(), "n.json", []byte("too large"))
	lift()
	if err == nil {
		t.Fatal("a spec was recorded on a full disk")
	}
	if _, err := os.Stat(filepath.Join(r.Dir, specsDir, "n.json")); !os.IsNotExist(err) {
		t.Fatalf("a spec cut short was left in the run: %v", err)
	}
}

// TestCollectFilesEscapesANameThatIsNotUTF8 checks a name the API cannot carry is
// written escaped, listed, and noted once.
func TestCollectFilesEscapesANameThatIsNotUTF8(t *testing.T) {
	scenarioDir := t.TempDir()
	r, err := Open(t.Context(), scenarioDir, "plant", nil, at, testChunk)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.CollectFiles(t.Context(), FilesDir("agent"), "/data", tarOf(t, [2]string{"data/caf\xe9.txt", "x"}, [2]string{"data/\xc3\xa9\xff", "y"}, [2]string{"data/plain", "z"})); err != nil {
		t.Fatalf("CollectFiles: %v", err)
	}
	files, err := ListFiles(t.Context(), scenarioDir, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	if want := []string{"files/agent/data/caf%E9.txt", "files/agent/data/plain", "files/agent/data/\u00e9%FF", "run.json"}; !slices.Equal(paths, want) {
		t.Errorf("paths = %q, want %q", paths, want)
	}
	if notes := mustReadRecord(t, r.Dir).Notes; len(notes) != 1 || !strings.Contains(notes[0], "2 names of /data under files/agent are not UTF-8") {
		t.Errorf("notes = %q", notes)
	}
}

// TestCollectFilesTellsANameThatIsTaken checks a name that escapes to another file's, in
// either order, keeps the first and counts the second as not written.
func TestCollectFilesTellsANameThatIsTaken(t *testing.T) {
	for _, names := range [][2]string{{"work/\xff", "work/%FF"}, {"work/%FF", "work/\xff"}} {
		r := openTestRun(t, 1<<20)
		err := r.CollectFiles(t.Context(), FilesDir("agent"), "/work", tarOf(t, [2]string{names[0], "first"}, [2]string{names[1], "second"}))
		if err == nil || !strings.Contains(err.Error(), "1 of 2 entries not written") || !strings.Contains(err.Error(), "taken") {
			t.Errorf("CollectFiles(%q) = %v, want the second counted", names, err)
		}
		if got := readChunk(t, filepath.Join(r.Dir, filesDir, "agent", "work", "%FF")); got != "first" {
			t.Errorf("content of %q = %q, want the first", names, got)
		}
	}
}

// TestResetDirIsNewForEachReset checks the files of each container a reset replaces have
// a place of their own, counted by node and by reset, a failed one included.
func TestResetDirIsNewForEachReset(t *testing.T) {
	r := openTestRun(t, 1<<20)
	for _, step := range []struct{ node, action, want string }{
		{"plc", ActionReset, "resets/plc/1"}, {"plc", ActionStop, "resets/plc/1"},
		{"hmi", ActionReset, "resets/hmi/1"}, {"plc", ActionReset, "resets/plc/2"},
	} {
		if err := errors.Join(r.StartNodeAction(t.Context(), step.node, step.action, at), r.EndNodeAction(t.Context(), at, errors.New("boom"))); err != nil {
			t.Fatalf("record: %v", err)
		}
		if got := r.ResetDir(step.node); got != step.want {
			t.Errorf("ResetDir(%s) after its %s = %q, want %q", step.node, step.action, got, step.want)
		}
	}
}
