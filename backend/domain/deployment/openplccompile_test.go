package deployment

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/domain/openplc"
)

// tarOf is the tar stream a container copy of one file streams.
func tarOf(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	if err := w.WriteHeader(&tar.Header{Name: "x", Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// openPLCProject is an Editor project archive whose project.json holds content.
func openPLCProject(t *testing.T, content string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(openPLCArchive(t, "p.zip", map[string]string{"project.json": content}), "files", "p.zip"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// testOpenPLCProjectMaxBytes bounds the unpacked project in the compiler tests.
const testOpenPLCProjectMaxBytes = 1 << 20

// testCompiler is a compiler over f with the test openplc-runner image.
func testCompiler(f *fakeDeployer, timeout time.Duration) *OpenPLCCompiler {
	image := FrameworkImage{Ref: testOpenPLCImage, ContextDir: testOpenPLCContext, Dockerfile: testOpenPLCDockerfile}
	return NewOpenPLCCompiler(f, testHomeID, image, timeout, testOpenPLCProjectMaxBytes, 512, 20)
}

// TestOpenPLCCompilerCompiles checks a compile builds the image, runs the
// project in a one-shot container with no network or capability, returns the
// program read back from it and removes it.
func TestOpenPLCCompilerCompiles(t *testing.T) {
	zero := 0
	f := &fakeDeployer{waitCode: &zero, copyOut: tarOf(t, "heracles-program.zip", []byte("program"))}
	got, err := testCompiler(f, time.Second).Program(context.Background(), openPLCProject(t, "a"))
	if err != nil || string(got) != "program" {
		t.Fatalf("Program = %q, %v", got, err)
	}
	if len(f.buildSpecs) != 1 || f.buildSpecs[0].DockerfilePath != testOpenPLCDockerfile {
		t.Fatalf("builds = %+v, want the openplc-runner image", f.buildSpecs)
	}
	spec := f.deployed[0]
	if spec.Image != testOpenPLCImage || spec.NetworkName != "none" || len(spec.CapDrop) != 1 || spec.CapDrop[0] != "ALL" ||
		spec.PidsLimit != 512 || !strings.HasPrefix(spec.Name, "heracles-"+testHomeID+"-openplc-compile-") {
		t.Fatalf("spec = %+v", spec)
	}
	if strings.Join(spec.Entrypoint, " ") != openplcCompilePython+" -m runner.openplc_compile "+openplcCompileProject+" "+openplcCompileProgram+" 1048576" {
		t.Fatalf("entrypoint = %v", spec.Entrypoint)
	}
	if len(spec.Files) != 1 || spec.Files[0].Path != openplcCompileProject || !bytes.Equal(spec.Files[0].Content, openPLCProject(t, "a")) {
		t.Fatalf("files = %+v, want the project seeded", spec.Files)
	}
	// The sweep at startup goes by this label: a leftover is not lost
	if spec.Labels[docker.HomeLabel] != testHomeID {
		t.Fatalf("labels = %v, want the owner's home", spec.Labels)
	}
	if len(f.removed) != 1 || f.removed[0] != "id-"+spec.Name {
		t.Fatalf("removed = %v, want the compile container", f.removed)
	}
}

// TestOpenPLCCompilerRemembersItsResults checks a project compiles once, a
// refusal included, and again when it or the image changes, without building the
// image for one it remembers; a compile that could not run is tried again.
func TestOpenPLCCompilerRemembersItsResults(t *testing.T) {
	code := 0
	f := &fakeDeployer{imageID: "one", waitCode: &code, copyOut: tarOf(t, "p.zip", []byte("program"))}
	c := testCompiler(f, 50*time.Millisecond)
	compile := func(project string, wantRuns int, wantErr error) {
		t.Helper()
		if _, err := c.Program(t.Context(), openPLCProject(t, project)); !errors.Is(err, wantErr) {
			t.Fatalf("Program(%s) = %v, want %v", project, err, wantErr)
		}
		if len(f.deployed) != wantRuns {
			t.Fatalf("after %s: %d compiles, want %d", project, len(f.deployed), wantRuns)
		}
	}
	compile("a", 1, nil)
	compile("a", 1, nil)
	if len(f.built) != 1 {
		t.Fatalf("builds = %v, want none for a remembered project", f.built)
	}
	code = 1
	compile("broken", 2, openplc.ErrCompile)
	compile("broken", 2, openplc.ErrCompile)
	code = 0
	f.imageID = "two"
	compile("a", 3, nil)

	// Only the newest results are kept
	for i := range openplcCompilesKept {
		compile(strconv.Itoa(i), 4+i, nil)
	}
	compile("a", 4+openplcCompilesKept, nil)

	// No result in time is a refusal of the project too, and is not run again
	f.waitCode = nil
	compile("endless", 5+openplcCompilesKept, openplc.ErrCompile)
	compile("endless", 5+openplcCompilesKept, openplc.ErrCompile)
	f.waitCode = &code

	f.copyOut = nil
	if _, err := c.Program(t.Context(), openPLCProject(t, "unread")); err == nil {
		t.Fatal("a compile whose program cannot be read succeeded")
	}
	f.copyOut = tarOf(t, "p.zip", []byte("program"))
	compile("unread", 7+openplcCompilesKept, nil)
}

// TestOpenPLCCompilerCompilesAProjectOnceAtATime checks two requests for one
// project that arrive together compile it once, and that one waiting for its turn
// ends with its context.
func TestOpenPLCCompilerCompilesAProjectOnceAtATime(t *testing.T) {
	zero := 0
	f := &fakeDeployer{waitCode: &zero, copyOut: tarOf(t, "p.zip", []byte("program"))}
	c := testCompiler(f, time.Second)
	running, release := make(chan struct{}), make(chan struct{})
	f.onDeploy = func() {
		close(running)
		<-release
	}
	project := openPLCProject(t, "a")
	results := make(chan error, 2)
	compile := func() {
		_, err := c.Program(t.Context(), project)
		results <- err
	}
	go compile()
	<-running
	go compile()
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Program(cancelled, openPLCProject(t, "b")); !errors.Is(err, context.Canceled) {
		t.Fatalf("Program while another compiles = %v, want context.Canceled", err)
	}
	close(release)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatalf("Program: %v", err)
		}
	}
	if len(f.deployed) != 1 {
		t.Fatalf("%d compiles, want one for both requests", len(f.deployed))
	}
}

// TestOpenPLCCompilerReportsTheEditorsErrors checks a project that does not
// compile is openplc.ErrCompile carrying the container's output.
func TestOpenPLCCompilerReportsTheEditorsErrors(t *testing.T) {
	one := 1
	f := &fakeDeployer{waitCode: &one, logsOut: "error: main.st:3:7: error: Unexpected `;`\n"}
	_, err := testCompiler(f, time.Second).Program(context.Background(), openPLCProject(t, "a"))
	if !errors.Is(err, openplc.ErrCompile) || !strings.Contains(err.Error(), "main.st:3:7") {
		t.Fatalf("Program = %v, want openplc.ErrCompile with the Editor's error", err)
	}
	if len(f.removed) != 1 {
		t.Fatalf("removed = %v, want the failed container removed too", f.removed)
	}
}

// TestOpenPLCCompilerFailures checks every other way a compile can fail is an
// error, and never leaves its container behind once it exists.
func TestOpenPLCCompilerFailures(t *testing.T) {
	zero := 0
	cases := []struct {
		name    string
		f       *fakeDeployer
		removed int
	}{
		{"image", &fakeDeployer{imageErr: errors.New("docker is down")}, 0},
		{"build", &fakeDeployer{buildErr: true}, 0},
		{"deploy", &fakeDeployer{failAt: 1}, 0},
		{"copy", &fakeDeployer{waitCode: &zero, copyErr: true}, 1},
		{"no program", &fakeDeployer{waitCode: &zero, copyOut: []byte{}}, 1},
	}
	for _, c := range cases {
		if _, err := testCompiler(c.f, 10*time.Millisecond).Program(context.Background(), openPLCProject(t, "a")); err == nil {
			t.Fatalf("%s: Program = nil, want an error", c.name)
		}
		if len(c.f.removed) != c.removed {
			t.Fatalf("%s: removed = %v, want %d", c.name, c.f.removed, c.removed)
		}
	}
}

// TestOpenPLCCompilerWithoutAResult checks a compile that runs out of its own time
// is a refusal naming the setting, and one whose request ended is not.
func TestOpenPLCCompilerWithoutAResult(t *testing.T) {
	f := &fakeDeployer{}
	_, err := testCompiler(f, time.Millisecond).Program(t.Context(), openPLCProject(t, "a"))
	if !errors.Is(err, openplc.ErrCompile) || !strings.Contains(err.Error(), "deployment.openplc_compile_timeout") || len(f.removed) != 1 {
		t.Fatalf("Program = %v, removed %v; want a refusal naming the timeout and the container removed", err, f.removed)
	}
	ctx, cancel := context.WithCancel(t.Context())
	f = &fakeDeployer{onDeploy: cancel}
	if _, err := testCompiler(f, time.Minute).Program(ctx, openPLCProject(t, "a")); errors.Is(err, openplc.ErrCompile) || !errors.Is(err, context.Canceled) {
		t.Fatalf("Program of an ended request = %v, want context.Canceled alone", err)
	}
}

// TestOpenPLCCompilerQuotesNoOutputWhenLogsFail checks a failed compile whose
// output cannot be read still says it failed.
func TestOpenPLCCompilerQuotesNoOutputWhenLogsFail(t *testing.T) {
	one := 1
	f := &fakeDeployer{waitCode: &one, logsErr: true}
	_, err := testCompiler(f, time.Second).Program(context.Background(), openPLCProject(t, "a"))
	if !errors.Is(err, openplc.ErrCompile) || !strings.Contains(err.Error(), "no output") {
		t.Fatalf("Program = %v", err)
	}
}
