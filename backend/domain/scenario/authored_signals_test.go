package scenario

import (
	"strings"
	"testing"
)

// TestAuthoredSignalLists checks a device plant's signal lists and an openplc
// node's io map are read and written back.
func TestAuthoredSignalLists(t *testing.T) {
	const y = `id: s
nodes:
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
	for i, want := range [][]string{{"sensors:", "actuators:"}, {"LIT101.level", "inputs:"}} {
		body, err := EncodeType(sc.Nodes[i])
		if err != nil {
			t.Fatalf("EncodeType: %v", err)
		}
		for _, w := range want {
			if !strings.Contains(string(body), w) {
				t.Errorf("node %s lacks %s:\n%s", sc.Nodes[i].Name, w, body)
			}
		}
	}
	if sc.Nodes[2].OpenPLC.Step == 0 {
		t.Error("a step without an io map was not kept")
	}
}
