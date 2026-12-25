package nodesignals

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// compiledProgram is a program the Editor compiled: two supported I/O points, a
// memory word, and an input whose type the program does not state.
func compiledProgram(t *testing.T) string {
	t.Helper()
	return zipOf(t, map[string]string{
		"configuration.cpp": "// LEVEL AT %ID0\n// INFLOW AT %QD0\n// COUNT AT %MD1\n// RAW AT %IB2\n",
		"debug-map.json":    `{"leaves": [{"path": "main.level", "type": "real"}, {"path": "main.inflow", "type": "real"}, {"path": "main.count", "type": "dint"}]}`,
	})
}

// asIs is a program step that takes every archive for a compiled one.
func asIs(_ context.Context, archive []byte) ([]byte, error) { return archive, nil }

// writeSource writes files under a fresh src/ directory and returns it.
func writeSource(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// readCode reads the code of nodes out of files, each OpenPLC archive becoming
// the program program returns.
func readCode(t *testing.T, files map[string]string, program func(context.Context, []byte) ([]byte, error), nodes ...schema.Node) Code {
	t.Helper()
	code, err := ReadCode(t.Context(), writeSource(t, files), nodes, 64<<10, program)
	if err != nil {
		t.Fatalf("ReadCode: %v", err)
	}
	return code
}

// TestReadCode checks the files the nodes name are read at once, confined to the
// directory and capped, each failure kept with its file, and that nothing is
// compiled.
func TestReadCode(t *testing.T) {
	dir := writeSource(t, map[string]string{"files/plc.py": "INPUTS = ()\n", "files/big.fmu": strings.Repeat("x", 100), "files/p.zip": "project"})
	nodes := []schema.Node{
		{Name: "a", Controller: &schema.Controller{Script: "files/plc.py"}},
		{Name: "b", Controller: &schema.Controller{Script: "files/plc.py"}},
		{Name: "big", Plant: &schema.Plant{FMU: "files/big.fmu"}},
		{Name: "out", Plant: &schema.Plant{Script: "../outside"}},
		{Name: "gone", Plant: &schema.Plant{Script: "files/none.py"}},
		{Name: "plc", OpenPLC: &schema.OpenPLCSource{Program: "files/p.zip"}},
		{Name: "unprogrammed", OpenPLC: &schema.OpenPLCSource{}},
		{Name: "device", Plant: &schema.Plant{Device: "mcu"}},
		{Name: "web", Runtime: schema.RuntimeImage},
	}
	code, err := ReadCode(t.Context(), dir, nodes, 20, func(context.Context, []byte) ([]byte, error) {
		t.Error("reading the code compiled a program")
		return nil, nil
	})
	if err != nil {
		t.Fatalf("ReadCode: %v", err)
	}
	if len(code.files) != 5 || string(code.files["files/plc.py"].data) != "INPUTS = ()\n" || string(code.files["files/p.zip"].data) != "project" {
		t.Errorf("files = %+v, want the five the nodes name", code.files)
	}
	for rel, want := range map[string]string{"files/big.fmu": "larger than 20 bytes", "../outside": "escapes", "files/none.py": "no such file"} {
		if err := code.files[rel].err; !errors.Is(err, errFile) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want an unreadable file saying %q", rel, err, want)
		}
	}
	if err := code.files["files/none.py"].err; !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing file = %v, want fs.ErrNotExist", err)
	}
}

// TestReadCodeFails checks a source directory that cannot be opened and an ended
// context fail the read.
func TestReadCodeFails(t *testing.T) {
	nodes := []schema.Node{{Controller: &schema.Controller{Script: "files/plc.py"}}}
	if _, err := ReadCode(t.Context(), filepath.Join(t.TempDir(), "none"), nodes, 20, asIs); err == nil {
		t.Error("a missing directory was read")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReadCode(ctx, t.TempDir(), nodes, 20, asIs); !errors.Is(err, context.Canceled) {
		t.Errorf("ReadCode with an ended context = %v, want context.Canceled", err)
	}
}
