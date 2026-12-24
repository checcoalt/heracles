package api

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"heracles/backend/domain/scenario" //nolint:depguard // checks the wire against the real grammar of node types
	"heracles/backend/schema"
)

// TestAPlacedNodeKeepsItsTypesValues checks a node placed from each shipped
// type, as a client sends it back over the wire, is saved and read back with
// every value its type gives.
func TestAPlacedNodeKeepsItsTypesValues(t *testing.T) {
	files, err := filepath.Glob("../../nodes/*/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("shipped types = %v, %v", files, err)
	}
	for _, file := range files {
		id := strings.TrimSuffix(filepath.Base(file), ".yaml")
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		nt, err := scenario.DecodeType(data, id, "")
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if nt.Node.Runtime == schema.RuntimeBus {
			continue
		}
		node, err := fromProtoNode(toProtoNode(nt.Node))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		node.ID, node.Name, node.Type = "a", "a", id
		d := scenario.NewDescriptor("s", "", "", "")
		d.SetTopology(schema.Topology{Nodes: []schema.Node{node}})
		out, err := d.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		sc, err := scenario.Parse(out)
		if err != nil {
			t.Fatalf("%s: %v\n%s", id, err, out)
		}
		want := nt.Node
		want.ID, want.Name, want.Type, want.UI = "a", "a", id, nil
		if got := sc.Nodes[0]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s reads back as\n%+v\nwant\n%+v", id, got, want)
		}
	}
}
