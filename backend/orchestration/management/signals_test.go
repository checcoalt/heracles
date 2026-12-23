package management

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"heracles/backend/domain/nodesignals"
)

// signalsScenario has a plant, an openplc node and a controller whose
// script is never uploaded.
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
`

// TestListNodeSignals checks each node's signals are read from its code at
// rest, a missing node is ErrNodeNotInScenario, and code that does not say
// is ErrNodeSignals.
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
	got, err := o.ListNodeSignals(ctx, "demo", "tank")
	if want := []nodesignals.Signal{{Name: "level", Direction: nodesignals.DirectionOutput, Source: "files/tank.py"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("tank = %+v, %v; want %+v", got, err, want)
	}
	got, err = o.ListNodeSignals(ctx, "demo", "plc")
	if want := []nodesignals.Signal{{Name: "level", Direction: nodesignals.DirectionInput, Address: "%ID0", Type: "REAL", Source: "files/p.zip"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("plc = %+v, %v; want %+v", got, err, want)
	}
	if _, err := o.ListNodeSignals(ctx, "demo", "ctl"); !errors.Is(err, ErrNodeSignals) || !strings.Contains(err.Error(), "files/ctl.py") {
		t.Errorf("ctl: err = %v, want ErrNodeSignals naming files/ctl.py", err)
	}
	if _, err := o.ListNodeSignals(ctx, "demo", "ghost"); !errors.Is(err, ErrNodeNotInScenario) {
		t.Errorf("ghost: err = %v, want ErrNodeNotInScenario", err)
	}
	all, err := o.ListAllSignals(ctx, "demo")
	if err != nil || len(all) != 3 || all[0].Node != "tank" || len(all[0].Signals) != 1 || all[1].Node != "plc" || len(all[1].Signals) != 1 {
		t.Fatalf("all = %+v, %v; want tank and plc with a signal each", all, err)
	}
	if all[2].Node != "ctl" || all[2].Err == nil || !strings.Contains(all[2].Err.Error(), "files/ctl.py") {
		t.Errorf("ctl among all = %+v, want an error naming files/ctl.py", all[2])
	}
	if _, err := o.ListNodeSignals(ctx, "absent", "tank"); err == nil {
		t.Error("a missing scenario listed signals")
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
