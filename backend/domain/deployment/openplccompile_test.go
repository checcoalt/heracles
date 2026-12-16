package deployment

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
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

// testOpenPLCProjectMaxBytes bounds the unpacked project in the compiler tests.
const testOpenPLCProjectMaxBytes = 1 << 20

// testCompiler is a compiler over f with the test openplc-runner image.
func testCompiler(f *fakeDeployer, timeout time.Duration) *OpenPLCCompiler {
	image := FrameworkImage{Ref: testOpenPLCImage, ContextDir: testOpenPLCContext, Dockerfile: testOpenPLCDockerfile}
	return NewOpenPLCCompiler(f, image, timeout, testOpenPLCProjectMaxBytes, 512, 20)
}

// TestOpenPLCCompilerCompiles checks a compile builds the image, runs the
// project in a one-shot container with no network or capability, returns the
// program read back from it and removes it.
func TestOpenPLCCompilerCompiles(t *testing.T) {
	zero := 0
	f := &fakeDeployer{waitCode: &zero, copyOut: tarOf(t, "heracles-program.zip", []byte("program"))}
	got, err := testCompiler(f, time.Second).Compile(context.Background(), []byte("project"))
	if err != nil || string(got) != "program" {
		t.Fatalf("Compile = %q, %v", got, err)
	}
	if len(f.buildSpecs) != 1 || f.buildSpecs[0].DockerfilePath != testOpenPLCDockerfile {
		t.Fatalf("builds = %+v, want the openplc-runner image", f.buildSpecs)
	}
	spec := f.deployed[0]
	if spec.Image != testOpenPLCImage || spec.NetworkName != "none" || len(spec.CapDrop) != 1 || spec.CapDrop[0] != "ALL" ||
		spec.PidsLimit != 512 || !strings.HasPrefix(spec.Name, "heracles-openplc-compile-") {
		t.Fatalf("spec = %+v", spec)
	}
	if strings.Join(spec.Entrypoint, " ") != openplcCompilePython+" -m runner.openplc_compile "+openplcCompileProject+" "+openplcCompileProgram+" 1048576" {
		t.Fatalf("entrypoint = %v", spec.Entrypoint)
	}
	if len(spec.Files) != 1 || spec.Files[0].Path != openplcCompileProject || string(spec.Files[0].Content) != "project" {
		t.Fatalf("files = %+v, want the project seeded", spec.Files)
	}
	if len(f.removed) != 1 || f.removed[0] != "id-"+spec.Name {
		t.Fatalf("removed = %v, want the compile container", f.removed)
	}
}

// TestOpenPLCCompilerReportsTheEditorsErrors checks a project that does not
// compile is ErrOpenPLCCompile carrying the container's output.
func TestOpenPLCCompilerReportsTheEditorsErrors(t *testing.T) {
	one := 1
	f := &fakeDeployer{waitCode: &one, logsOut: "error: main.st:3:7: error: Unexpected `;`\n"}
	_, err := testCompiler(f, time.Second).Compile(context.Background(), []byte("project"))
	if !errors.Is(err, ErrOpenPLCCompile) || !strings.Contains(err.Error(), "main.st:3:7") {
		t.Fatalf("Compile = %v, want ErrOpenPLCCompile with the Editor's error", err)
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
		{"build", &fakeDeployer{buildErr: true}, 0},
		{"deploy", &fakeDeployer{failAt: 1}, 0},
		{"timeout", &fakeDeployer{}, 1},
		{"copy", &fakeDeployer{waitCode: &zero, copyErr: true}, 1},
		{"no program", &fakeDeployer{waitCode: &zero, copyOut: []byte{}}, 1},
	}
	for _, c := range cases {
		if _, err := testCompiler(c.f, 10*time.Millisecond).Compile(context.Background(), []byte("p")); err == nil {
			t.Fatalf("%s: Compile = nil, want an error", c.name)
		}
		if len(c.f.removed) != c.removed {
			t.Fatalf("%s: removed = %v, want %d", c.name, c.f.removed, c.removed)
		}
	}
}

// TestOpenPLCCompilerQuotesNoOutputWhenLogsFail checks a failed compile whose
// output cannot be read still says it failed.
func TestOpenPLCCompilerQuotesNoOutputWhenLogsFail(t *testing.T) {
	one := 1
	f := &fakeDeployer{waitCode: &one, logsErr: true}
	_, err := testCompiler(f, time.Second).Compile(context.Background(), []byte("p"))
	if !errors.Is(err, ErrOpenPLCCompile) || !strings.Contains(err.Error(), "no output") {
		t.Fatalf("Compile = %v", err)
	}
}
