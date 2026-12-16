package management

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// openPLCProgram builds a compiled program archive declaring one REAL input.
func openPLCProgram(t *testing.T) []byte {
	t.Helper()
	return zipOf(t, map[string]string{
		"configuration.cpp": "    { LocatedArea::Input, LocatedSize::DWord, 0, 0, {0, 0, 0}, nullptr }  // LEVEL AT %ID0\n",
		"debug-map.json":    `{"leaves": [{"path": "INSTANCE0.LEVEL", "type": "REAL"}]}`,
	})
}

// zipOf builds a zip archive of files, by archive path.
func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, content := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestListOpenPLCVariables checks a program uploaded under src/files/ lists
// its located variables, a file that is not a program is
// ErrNotOpenPLCProgram, a missing one ErrScenarioFileNotFound, and one past
// the file cap is refused.
func TestListOpenPLCVariables(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()
	if _, err := o.UploadScenarioFile(ctx, "demo", revisionOf(t, o), "tank.zip", bytes.NewReader(openPLCProgram(t))); err != nil {
		t.Fatal(err)
	}
	vars, err := o.ListOpenPLCVariables(ctx, "demo", "tank.zip")
	if err != nil || len(vars) != 1 || vars[0].Name != "LEVEL" || vars[0].Address != "%ID0" || !vars[0].Supported() {
		t.Fatalf("ListOpenPLCVariables = %+v, %v", vars, err)
	}

	if _, err := o.UploadScenarioFile(ctx, "demo", revisionOf(t, o), "notes.txt", strings.NewReader("hello")); err != nil {
		t.Fatal(err)
	}
	if _, err := o.ListOpenPLCVariables(ctx, "demo", "notes.txt"); !errors.Is(err, ErrNotOpenPLCProgram) {
		t.Fatalf("a text file = %v, want ErrNotOpenPLCProgram", err)
	}
	if _, err := o.ListOpenPLCVariables(ctx, "demo", "absent.zip"); !errors.Is(err, ErrScenarioFileNotFound) {
		t.Fatalf("a missing file = %v, want ErrScenarioFileNotFound", err)
	}

	big := filepath.Join(scenarios, "demo", "src", "files", "big.zip")
	if err := os.WriteFile(big, make([]byte, (1<<20)+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := o.ListOpenPLCVariables(ctx, "demo", "big.zip"); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("a file past the cap = %v, want it refused for its size", err)
	}
}

// TestListOpenPLCVariablesCompilesAProject checks an Editor project lists the
// variables of the program it compiles to, a compiled program is never
// compiled again, and a compile error is the caller's.
func TestListOpenPLCVariablesCompilesAProject(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	compiler := &fakeCompiler{out: openPLCProgram(t)}
	o.compiler = compiler
	ctx := context.Background()
	for name, data := range map[string][]byte{"project.zip": zipOf(t, map[string]string{"tank/project.json": "{}"}), "tank.zip": openPLCProgram(t)} {
		if _, err := o.UploadScenarioFile(ctx, "demo", revisionOf(t, o), name, bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
	}
	vars, err := o.ListOpenPLCVariables(ctx, "demo", "project.zip")
	if err != nil || len(vars) != 1 || vars[0].Name != "LEVEL" || compiler.calls != 1 {
		t.Fatalf("project = %+v, %v after %d compiles; want its program's variables", vars, err, compiler.calls)
	}
	if _, err := o.ListOpenPLCVariables(ctx, "demo", "tank.zip"); err != nil || compiler.calls != 1 {
		t.Fatalf("compiled program = %v after %d compiles; want it read as it is", err, compiler.calls)
	}
	compiler.err = ErrOpenPLCCompile
	if _, err := o.ListOpenPLCVariables(ctx, "demo", "project.zip"); !errors.Is(err, ErrOpenPLCCompile) {
		t.Fatalf("failing project = %v, want ErrOpenPLCCompile", err)
	}
}
