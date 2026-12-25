package management

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"heracles/backend/domain/nodesignals"
	"heracles/backend/domain/scenario/storage"
)

// signalsScenario has a plant, an openplc node, a controller whose script is
// never uploaded and a node with no signals.
const signalsScenario = `id: demo
nodes:
  - name: tank
    runtime: plant
    plant: {script: files/tank.py, step: 100ms}
  - name: plc
    runtime: openplc
    openplc: {program: files/p.zip}
  - name: ctl
    runtime: controller
    controller: {script: files/ctl.py, step: 100ms}
  - {name: web, image: img}
`

// TestListNodeSignals checks every node's signals, or one node's alone, are read
// from its code at rest, code that does not say being that node's problem, and
// that a missing node is ErrNodeNotInScenario.
func TestListNodeSignals(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, signalsScenario)
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()
	for name, data := range map[string][]byte{"tank.py": []byte("SENSORS = ('level',)\nACTUATORS = ()\n"), "p.zip": openPLCProgram(t)} {
		if _, err := o.UploadScenarioFile(ctx, "demo", revisionOf(t, o), name, bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
	}
	level := func(d nodesignals.Direction, address, typ, source string) []nodesignals.Signal {
		return []nodesignals.Signal{{Name: "level", Direction: d, Address: address, Type: typ, Source: source}}
	}
	want := []NodeSignals{
		{Node: "tank", Signals: level(nodesignals.DirectionOutput, "", "", "files/tank.py")},
		{Node: "plc", Signals: level(nodesignals.DirectionInput, "%ID0", "REAL", "files/p.zip")},
		{Node: "ctl", Problem: `Node "ctl": files/ctl.py does not exist, so its signals cannot be read. Add the file under the scenario's files, or point the node at an existing one.`},
		{Node: "web"},
	}
	all, err := o.ListNodeSignals(ctx, "demo", "")
	if err != nil || !reflect.DeepEqual(all, want) {
		t.Fatalf("every node = %+v, %v; want %+v", all, err, want)
	}
	for _, w := range want {
		if got, err := o.ListNodeSignals(ctx, "demo", w.Node); err != nil || !reflect.DeepEqual(got, []NodeSignals{w}) {
			t.Errorf("%s = %+v, %v; want %+v alone", w.Node, got, err, w)
		}
	}
	if _, err := o.ListNodeSignals(ctx, "demo", "ghost"); !errors.Is(err, ErrNodeNotInScenario) {
		t.Errorf("ghost: err = %v, want ErrNodeNotInScenario", err)
	}
	if _, err := o.ListNodeSignals(ctx, "absent", "tank"); !errors.Is(err, storage.ErrScenarioNotFound) {
		t.Errorf("a missing scenario = %v, want ErrScenarioNotFound", err)
	}
}

// compilerFunc is an OpenPLCCompiler from a function.
type compilerFunc func(ctx context.Context, archive []byte) ([]byte, error)

// OpenPLCProgram calls f.
func (f compilerFunc) OpenPLCProgram(ctx context.Context, archive []byte) ([]byte, error) {
	return f(ctx, archive)
}

// TestListNodeSignalsCompilesWithoutTheLock checks the sources can be written
// while a program compiles, and that the answer is that of the files as they were
// read.
func TestListNodeSignalsCompilesWithoutTheLock(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, signalsScenario)
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	upload := func(ctx context.Context, content string) error {
		_, err := o.UploadScenarioFile(ctx, "demo", revisionOf(t, o), "p.zip", strings.NewReader(content))
		return err
	}
	if err := upload(t.Context(), "project"); err != nil {
		t.Fatal(err)
	}
	o.compiler = compilerFunc(func(ctx context.Context, archive []byte) ([]byte, error) {
		if string(archive) != "project" {
			t.Errorf("compiled %q, want the file as it was read", archive)
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return openPLCProgram(t), upload(ctx, "newer")
	})
	got, err := o.ListNodeSignals(t.Context(), "demo", "plc")
	if err != nil || len(got) != 1 || len(got[0].Signals) != 1 {
		t.Fatalf("plc = %+v, %v; want its one signal and a write during the compile", got, err)
	}
}

// TestListNodeSignalsHostFailure checks a compile the host could not run fails
// the call, for one node and for all, instead of passing for a node's problem.
func TestListNodeSignalsHostFailure(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, signalsScenario)
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	if _, err := o.UploadScenarioFile(t.Context(), "demo", revisionOf(t, o), "p.zip", strings.NewReader("project")); err != nil {
		t.Fatal(err)
	}
	for _, host := range []error{errors.New("docker is down"), context.Canceled} {
		o.compiler = compilerFunc(func(context.Context, []byte) ([]byte, error) { return nil, host })
		for _, node := range []string{"", "plc"} {
			if got, err := o.ListNodeSignals(t.Context(), "demo", node); !errors.Is(err, host) {
				t.Errorf("node %q = %+v, %v; want the call to fail with %v", node, got, err, host)
			}
		}
	}
}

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
