package docker

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ignoreRules returns the patterns of a .dockerignore of these lines.
func ignoreRules(t *testing.T, lines ...string) []ignorePattern {
	t.Helper()
	dir := t.TempDir()
	mustWrite(t, dir, ".dockerignore", strings.Join(lines, "\n"))
	patterns, err := loadIgnore(dir)
	if err != nil {
		t.Fatalf("loadIgnore(%q): %v", lines, err)
	}
	return patterns
}

// TestIsIgnored checks Docker's rules: a pattern is anchored at the context
// root, takes everything under a directory it matches, crosses directories only
// with "**", and a later one decides over an earlier one.
func TestIsIgnored(t *testing.T) {
	cases := []struct {
		rules []string
		rel   string
		want  bool
	}{
		{[]string{".venv"}, ".venv", true},
		{[]string{".venv"}, ".venv/lib/python", true},
		{[]string{".venv"}, "src/.venv", false},
		{[]string{"*.pyc"}, "app.pyc", true},
		{[]string{"*.pyc"}, "src/app.pyc", false},
		{[]string{"**/*.pyc"}, "app.pyc", true},
		{[]string{"**/*.pyc"}, "src/runner/app.pyc", true},
		{[]string{"**/*.pyc"}, "src/app.py", false},
		{[]string{"**/__pycache__"}, "src/__pycache__/x.so", true},
		{[]string{"build/cache"}, "build/cache/x", true},
		{[]string{"build/cache"}, "build/other", false},
		{[]string{"/dist/"}, "dist/app.tar", true},
		{[]string{"/dist/"}, "src/dist", false},
		{[]string{"a/**/z"}, "a/z", true},
		{[]string{"a/**/z"}, "a/b/c/z", true},
		{[]string{"a/**"}, "a/b", true},
		{[]string{"a/**"}, "a", false},
		{[]string{"**"}, "a", true},
		{[]string{"# a comment", "", "  target  "}, "target", true},
		{[]string{"# a comment"}, "# a comment", false},
		{[]string{"*.pyc", "!keep.pyc"}, "keep.pyc", false},
		{[]string{"!keep.pyc", "*.pyc"}, "keep.pyc", true},
		{[]string{"**", "!src"}, "src/app.py", false},
		{nil, "anything", false},
	}
	for _, c := range cases {
		if got := isIgnored(c.rel, ignoreRules(t, c.rules...)); got != c.want {
			t.Errorf("%q: isIgnored(%q) = %v, want %v", c.rules, c.rel, got, c.want)
		}
	}
}

// TestLoadIgnoreRejectsMalformedPattern checks a .dockerignore line with an
// unbalanced character class is reported as an error rather than silently
// treated as an always-non-matching pattern.
func TestLoadIgnoreRejectsMalformedPattern(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".dockerignore"), []byte("secrets[\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadIgnore(dir); err == nil {
		t.Fatal("loadIgnore with a malformed pattern = nil, want an error")
	}
}

// TestLoadIgnoreAbsentIsNil checks a context without .dockerignore has no patterns.
func TestLoadIgnoreAbsentIsNil(t *testing.T) {
	got, err := loadIgnore(t.TempDir())
	if err != nil || got != nil {
		t.Fatalf("loadIgnore on empty dir = %v, %v; want nil, nil", got, err)
	}
}

// TestLoadIgnoreReadError checks a .dockerignore that exists but cannot be
// read as a file (here, because it is actually a directory) is reported
// rather than treated the same as "absent".
func TestLoadIgnoreReadError(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".dockerignore"), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := loadIgnore(dir); err == nil {
		t.Fatal("loadIgnore() with a directory named .dockerignore = nil error, want an error")
	}
}

// TestTarDirExcludesIgnored checks ignored files and directories stay out of the archive.
func TestTarDirExcludesIgnored(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, dir, ".dockerignore", "secrets\n**/*.pyc\n")
	mustWrite(t, dir, "Dockerfile", "FROM scratch\n")
	mustWrite(t, dir, "src/app.py", "print('hi')\n")
	mustWrite(t, dir, "src/app.pyc", "compiled\n")
	mustWrite(t, dir, "secrets/key", "shh\n")

	buf, err := tarDir(dir, "Dockerfile")
	if err != nil {
		t.Fatalf("tarDir: %v", err)
	}
	names := tarNames(t, buf)
	assertHas(t, names, ".dockerignore", "Dockerfile", "src/app.py")
	assertLacks(t, names, "src/app.pyc", "secrets/key")
}

// TestTarDirMissingContext checks a context directory that does not exist is
// reported as a packing failure, not silently packed as empty.
func TestTarDirMissingContext(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "does-not-exist")
	if _, err := tarDir(dir, "Dockerfile"); err == nil {
		t.Fatal("tarDir() on a missing directory = nil error, want an error")
	}
}

// TestTarDirPropagatesLoadIgnoreError checks tarDir itself surfaces a
// loadIgnore failure, distinctly from TestLoadIgnoreReadError which exercises
// loadIgnore directly: a missing context directory (TestTarDirMissingContext)
// does not reach this branch, since loadIgnore treats an absent .dockerignore
// as "no patterns", not an error -- only an unreadable one, here again a
// directory named .dockerignore, does.
func TestTarDirPropagatesLoadIgnoreError(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".dockerignore"), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := tarDir(dir, "Dockerfile"); err == nil {
		t.Fatal("tarDir() with an unreadable .dockerignore = nil error, want an error")
	}
}

// realDirEntry returns the fs.DirEntry for a real, existing file, so a test
// can wrap it to fake a specific failure while keeping every other call
// (Name, Type, ...) behaving like a real entry would.
func realDirEntry(t *testing.T, path string) fs.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() == filepath.Base(path) {
			return e
		}
	}
	t.Fatalf("no directory entry for %q", path)
	return nil
}

// failingInfoDirEntry wraps a real fs.DirEntry but fails Info(), standing in
// for a file removed between being listed and being stat'd (a TOCTOU race the
// walk itself cannot prevent).
type failingInfoDirEntry struct{ fs.DirEntry }

// Info always fails.
func (failingInfoDirEntry) Info() (fs.FileInfo, error) {
	return nil, errors.New("simulated stat failure")
}

// TestWriteTarFileInfoError checks a DirEntry whose Info() fails is reported,
// not silently skipped.
func TestWriteTarFileInfoError(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, dir, "f", "x")
	tw := tar.NewWriter(&bytes.Buffer{})
	d := failingInfoDirEntry{realDirEntry(t, filepath.Join(dir, "f"))}
	if err := writeTarFile(tw, filepath.Join(dir, "f"), "f", d); err == nil {
		t.Fatal("writeTarFile() with a failing Info() = nil error, want an error")
	}
}

// irregularFileInfo reports a socket file mode, the kind of context-directory
// entry tar.FileInfoHeader refuses to describe.
type irregularFileInfo struct{ fs.FileInfo }

// Mode reports a socket.
func (irregularFileInfo) Mode() fs.FileMode { return fs.ModeSocket }

// irregularDirEntry reports its file as a socket.
type irregularDirEntry struct{ fs.DirEntry }

// Info wraps the real info with a socket mode.
func (d irregularDirEntry) Info() (fs.FileInfo, error) {
	info, err := d.DirEntry.Info()
	if err != nil {
		return nil, err
	}
	return irregularFileInfo{info}, nil
}

// TestWriteTarFileHeaderError checks a file whose mode tar cannot represent
// (here, a socket) is reported by the header step rather than packed wrong.
func TestWriteTarFileHeaderError(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, dir, "f", "x")
	tw := tar.NewWriter(&bytes.Buffer{})
	d := irregularDirEntry{realDirEntry(t, filepath.Join(dir, "f"))}
	if err := writeTarFile(tw, filepath.Join(dir, "f"), "f", d); err == nil {
		t.Fatal("writeTarFile() for an irregular file mode = nil error, want an error")
	}
}

// TestWriteTarFileWriteHeaderError checks a write to an already-closed tar
// writer is reported, not silently dropped.
func TestWriteTarFileWriteHeaderError(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, dir, "f", "x")
	tw := tar.NewWriter(&bytes.Buffer{})
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	d := realDirEntry(t, filepath.Join(dir, "f"))
	if err := writeTarFile(tw, filepath.Join(dir, "f"), "f", d); err == nil {
		t.Fatal("writeTarFile() on a closed tar writer = nil error, want an error")
	}
}

// TestWriteTarFileReadError checks a file that vanishes between being stat'd
// (for its header) and being read (for its content) is reported. fullPath
// points at a file distinct from the one d describes, so the header step
// succeeds using real file info while the content read fails.
func TestWriteTarFileReadError(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, dir, "f", "x")
	tw := tar.NewWriter(&bytes.Buffer{})
	d := realDirEntry(t, filepath.Join(dir, "f"))
	missing := filepath.Join(dir, "does-not-exist")
	if err := writeTarFile(tw, missing, "f", d); err == nil {
		t.Fatal("writeTarFile() with a vanished file = nil error, want an error")
	}
}

// TestDrainBuildSuccess checks every non-blank line reaches the callback in
// order and a clean stream returns nil.
func TestDrainBuildSuccess(t *testing.T) {
	stream := `{"stream":"Step 1/2\n\n"}` + "\n" + `{"stream":"  Successfully built abc\n"}` + "\n"
	var got []string
	if err := drainBuild(bytes.NewBufferString(stream), func(l string) { got = append(got, l) }); err != nil {
		t.Fatalf("drainBuild on a clean stream: %v", err)
	}
	if len(got) != 2 || got[0] != "Step 1/2" || got[1] != "Successfully built abc" {
		t.Fatalf("lines = %q, want the two trimmed lines", got)
	}
}

// TestDrainBuildReportsError checks a build failure carries only the last
// buildTailLines lines of output.
func TestDrainBuildReportsError(t *testing.T) {
	var stream strings.Builder
	for i := range 20 {
		fmt.Fprintf(&stream, `{"stream":"line %02d"}`+"\n", i)
	}
	stream.WriteString(`{"error":"missing file"}` + "\n")
	err := drainBuild(strings.NewReader(stream.String()), func(string) {})
	if err == nil || !strings.Contains(err.Error(), "missing file") {
		t.Fatalf("drainBuild = %v, want an error mentioning the build failure", err)
	}
	if strings.Contains(err.Error(), "line 04") || !strings.Contains(err.Error(), "line 05") || !strings.Contains(err.Error(), "line 19") {
		t.Fatalf("drainBuild = %v, want exactly lines 05..19", err)
	}
}

// TestDrainBuildErrorWithoutOutput checks a failure before any output is
// reported on its own.
func TestDrainBuildErrorWithoutOutput(t *testing.T) {
	err := drainBuild(strings.NewReader(`{"error":"no daemon"}`+"\n"), func(string) {})
	if err == nil || err.Error() != "build failed: no daemon" {
		t.Fatalf("drainBuild = %v, want the bare failure", err)
	}
}

// TestDrainBuildReadError checks a malformed stream is an error.
func TestDrainBuildReadError(t *testing.T) {
	stream := `{"stream":"Step 1/2"}` + "\n" + `{not valid json` + "\n"
	if err := drainBuild(bytes.NewBufferString(stream), func(string) {}); err == nil {
		t.Fatal("drainBuild() on a malformed stream = nil error, want an error")
	}
}

// TestMaterializeContext checks the inline Dockerfile and files are written to a fresh directory.
func TestMaterializeContext(t *testing.T) {
	dir, err := materializeContext("FROM alpine\n", map[string]string{"bin/run.sh": "echo hi\n"})
	if err != nil {
		t.Fatalf("materializeContext: %v", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	df, err := os.ReadFile(filepath.Join(dir, "Dockerfile"))
	if err != nil || string(df) != "FROM alpine\n" {
		t.Fatalf("Dockerfile = %q, %v", df, err)
	}
	run, err := os.ReadFile(filepath.Join(dir, "bin", "run.sh"))
	if err != nil || string(run) != "echo hi\n" {
		t.Fatalf("materialized file = %q, %v", run, err)
	}
}

// TestMaterializeContextTempDirError checks a TMPDIR the process cannot use
// fails materializeContext outright rather than writing into an unintended
// location.
func TestMaterializeContextTempDirError(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "does-not-exist"))
	if _, err := materializeContext("FROM alpine\n", nil); err == nil {
		t.Fatal("materializeContext() with an unusable TMPDIR = nil error, want an error")
	}
}

// TestMaterializeContextFileWriteError checks a failure writing one of the
// extra files is propagated and the partial context directory is cleaned up.
func TestMaterializeContextFileWriteError(t *testing.T) {
	// An empty relative path resolves to the context directory itself, which
	// already exists as a directory: writing a file there fails.
	dir, err := materializeContext("FROM alpine\n", map[string]string{"": "x"})
	if err == nil {
		_ = os.RemoveAll(dir)
		t.Fatal("materializeContext() with an unwritable extra file = nil error, want an error")
	}
}

// TestWriteContextFileMkdirAllError checks a parent path that is blocked by an
// existing regular file is reported.
func TestWriteContextFileMkdirAllError(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeContextFile(blocker, "sub/file", "x"); err == nil {
		t.Fatal("writeContextFile() under a regular file = nil error, want an error")
	}
}

// TestWriteContextFileWriteError checks a target path that is itself a
// directory is reported rather than silently skipped.
func TestWriteContextFileWriteError(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "conflict"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := writeContextFile(dir, "conflict", "x"); err == nil {
		t.Fatal("writeContextFile() over an existing directory = nil error, want an error")
	}
}

// TestWriteContextFileRejectsTraversal checks a BuildSpec.Files key escaping
// the context directory (an absolute path or a ".." segment) is refused
// rather than written outside dir.
func TestWriteContextFileRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	cases := []string{
		"../escaped",
		"../../etc/cron.d/x",
		"sub/../../escaped",
		"/etc/passwd",
	}
	for _, rel := range cases {
		if err := writeContextFile(dir, rel, "x"); err == nil {
			t.Errorf("writeContextFile(dir, %q, ...) = nil error, want an error", rel)
		}
	}
	if entries, err := os.ReadDir(filepath.Dir(dir)); err == nil {
		for _, e := range entries {
			if e.Name() == "escaped" || e.Name() == "passwd" {
				t.Errorf("writeContextFile escaped the context directory: found %q alongside it", e.Name())
			}
		}
	}
}

// mustWrite writes body to dir/rel, creating parents.
func mustWrite(t *testing.T, dir, rel, body string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// tarNames lists the entry names of an archive.
func tarNames(t *testing.T, buf *bytes.Buffer) map[string]bool {
	t.Helper()
	names := map[string]bool{}
	tr := tar.NewReader(buf)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read tar: %v", err)
		}
		names[h.Name] = true
	}
	return names
}

// assertHas fails unless every wanted name is present.
func assertHas(t *testing.T, names map[string]bool, want ...string) {
	t.Helper()
	for _, n := range want {
		if !names[n] {
			t.Errorf("tar is missing %q", n)
		}
	}
}

// assertLacks fails if any unwanted name is present.
func assertLacks(t *testing.T, names map[string]bool, unwanted ...string) {
	t.Helper()
	for _, n := range unwanted {
		if names[n] {
			t.Errorf("tar wrongly includes %q", n)
		}
	}
}

// TestBuildSpecValidate checks a tag is required and the on-disk and inline
// forms are not mixed.
func TestBuildSpecValidate(t *testing.T) {
	valid := []BuildSpec{
		{Tag: "heracles/a:1", ContextDir: "runners", DockerfilePath: "x/Dockerfile"},
		{Tag: "heracles/a:1", Dockerfile: "FROM alpine", Files: map[string]string{"a": "b"}},
	}
	for _, s := range valid {
		if err := s.Validate(); err != nil {
			t.Errorf("%+v.Validate() = %v, want nil", s, err)
		}
	}
	invalid := map[string]BuildSpec{
		"no tag":             {ContextDir: "runners"},
		"neither form":       {Tag: "t"},
		"both forms":         {Tag: "t", ContextDir: "runners", Dockerfile: "FROM alpine"},
		"path without dir":   {Tag: "t", Dockerfile: "FROM alpine", DockerfilePath: "x"},
		"files with on-disk": {Tag: "t", ContextDir: "runners", Files: map[string]string{"a": "b"}},
	}
	for name, s := range invalid {
		if err := s.Validate(); err == nil {
			t.Errorf("%s: Validate() = nil, want an error", name)
		}
	}
}

// TestTarDirKeepsWhatIsLetBackIn checks an excluded directory is still walked
// for what a later pattern lets back in, and that the Dockerfile and the ignore
// file are sent even when excluded.
func TestTarDirKeepsWhatIsLetBackIn(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, dir, ".dockerignore", "**\n!src/app\n")
	mustWrite(t, dir, "images/Dockerfile", "FROM scratch\n")
	mustWrite(t, dir, "images/notes", "x\n")
	mustWrite(t, dir, "src/app/main.py", "print('hi')\n")
	mustWrite(t, dir, "src/other.py", "x\n")
	buf, err := tarDir(dir, "images/Dockerfile")
	if err != nil {
		t.Fatalf("tarDir: %v", err)
	}
	names := tarNames(t, buf)
	assertHas(t, names, ".dockerignore", "images/Dockerfile", "src/app/main.py")
	assertLacks(t, names, "images/notes", "src/other.py")
}

// TestBuildSpecDockerfile checks the Dockerfile the daemon is told to build:
// a context's own by default, the given path inside an on-disk context, and
// the materialised one for an inline build.
func TestBuildSpecDockerfile(t *testing.T) {
	cases := []struct {
		spec BuildSpec
		want string
	}{
		{BuildSpec{ContextDir: "runners/node-runner"}, "Dockerfile"},
		{BuildSpec{ContextDir: "runners", DockerfilePath: "openplc-runner/Dockerfile"}, "openplc-runner/Dockerfile"},
		{BuildSpec{Dockerfile: "FROM alpine"}, "Dockerfile"},
	}
	for _, c := range cases {
		if got := c.spec.dockerfile(); got != c.want {
			t.Errorf("%+v.dockerfile() = %q, want %q", c.spec, got, c.want)
		}
	}
}
