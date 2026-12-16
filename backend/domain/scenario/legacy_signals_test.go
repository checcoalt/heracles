package scenario

import (
	"strings"
	"testing"
)

// TestLegacySignalListsAreNeverWrittenBack checks a script plant's and a
// controller's legacy lists are read but not written back, while a device
// plant's lists and an openplc node's legacy io map are kept.
func TestLegacySignalListsAreNeverWrittenBack(t *testing.T) {
	const y = `id: s
signals: [{id: level}, {id: valve}]
nodes:
  - name: tank
    runtime: plant
    plant: {script: files/tank.py, sensors: [level], actuators: [valve], step: 100ms}
  - name: ctl
    runtime: controller
    controller: {script: files/ctl.py, inputs: [level], outputs: [valve], step: 50ms}
  - name: mcu
    runtime: plant
    plant: {device: board, sensors: [level], actuators: [valve], step: 100ms}
  - name: plc
    runtime: openplc
    openplc: {program: files/p.zip, io: {LIT101.level: "%ID0"}, inputs: [LIT101.level], step: 20ms}
  - name: plc2
    runtime: openplc
    openplc: {program: files/p.zip, step: 20ms}
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := sc.Nodes[0].Plant.Sensors; len(got) != 1 {
		t.Fatalf("legacy sensors not read: %q", got)
	}
	for i, wantLists := range []bool{false, false, true} {
		body, err := EncodeType(sc.Nodes[i])
		if err != nil {
			t.Fatalf("EncodeType: %v", err)
		}
		text := string(body)
		has := strings.Contains(text, "sensors:") || strings.Contains(text, "inputs:")
		if has != wantLists {
			t.Errorf("node %s writes lists = %v, want %v:\n%s", sc.Nodes[i].Name, has, wantLists, text)
		}
	}
	body, err := EncodeType(sc.Nodes[3])
	if err != nil {
		t.Fatalf("EncodeType: %v", err)
	}
	if !strings.Contains(string(body), "LIT101.level") || !strings.Contains(string(body), "inputs:") {
		t.Errorf("legacy io map not written back:\n%s", body)
	}
	if sc.Nodes[4].OpenPLC.Step == 0 {
		t.Error("a step without an io map was not kept")
	}
}
