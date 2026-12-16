package nodesignals

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/domain/openplc"
)

// compiledConfiguration is the located-variable table of a compiled
// program: one variable.
const compiledConfiguration = "    { LocatedArea::Input, LocatedSize::DWord, 0, 0, {0, 0, 0}, nullptr },  // LEVEL AT %ID0\n"

// TestDirSources checks files are read confined to the directory and
// capped, and programs are read as compiled or compiled first.
func TestDirSources(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	compiled := zipOf(t, map[string]string{"configuration.cpp": compiledConfiguration, "debug-map.json": `{"leaves": [{"path": "main.level", "type": "real"}]}`})
	write("files/tank.py", "SENSORS = ()\n")
	write("files/big.py", strings.Repeat("x", 100))
	write("files/compiled.zip", compiled)
	write("files/project.zip", zipOf(t, map[string]string{"project.json": "{}"}))
	write("files/not.zip", "text")
	var compiledProjects int
	src := DirSources{Dir: dir, MaxBytes: 64 << 10, Compile: func(context.Context, []byte) ([]byte, error) {
		compiledProjects++
		return []byte(compiled), nil
	}}
	ctx := context.Background()
	if data, err := src.ReadFile(ctx, "files/tank.py"); err != nil || string(data) != "SENSORS = ()\n" {
		t.Errorf("ReadFile = %q, %v", data, err)
	}
	small := src
	small.MaxBytes = 10
	if _, err := small.ReadFile(ctx, "files/big.py"); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("oversized file: err = %v", err)
	}
	if _, err := src.ReadFile(ctx, "../outside"); err == nil {
		t.Error("a path leaving the directory was read")
	}
	if _, err := src.ReadFile(ctx, "files/none.py"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: err = %v", err)
	}
	if _, err := (DirSources{Dir: filepath.Join(dir, "none")}).ReadFile(ctx, "x"); err == nil {
		t.Error("a missing directory was read")
	}
	for _, rel := range []string{"files/compiled.zip", "files/project.zip"} {
		vars, err := src.OpenPLCVariables(ctx, rel)
		if err != nil || len(vars) != 1 || vars[0].Name != "LEVEL" || vars[0].Type != "REAL" {
			t.Errorf("OpenPLCVariables(%s) = %+v, %v", rel, vars, err)
		}
	}
	if compiledProjects != 1 {
		t.Errorf("compiled %d projects, want 1", compiledProjects)
	}
	if _, err := src.OpenPLCVariables(ctx, "files/not.zip"); !errors.Is(err, openplc.ErrNotProgram) {
		t.Errorf("not a program: err = %v", err)
	}
	if _, err := src.OpenPLCVariables(ctx, "files/none.zip"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing program: err = %v", err)
	}
	failing := src
	failing.Compile = func(context.Context, []byte) ([]byte, error) { return nil, errors.New("compiler down") }
	if _, err := failing.OpenPLCVariables(ctx, "files/project.zip"); err == nil || !strings.Contains(err.Error(), "compiler down") {
		t.Errorf("compile failure: err = %v", err)
	}
}
