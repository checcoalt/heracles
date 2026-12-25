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
// type, as a client sends both over the wire, is saved as its name and type
// alone and read back with every value its type gives.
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
		node, err := scenario.DecodeType(data, id, "")
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if node.Runtime == schema.RuntimeBus {
			continue
		}
		sent, err := fromProtoTopology(toProtoTopology(schema.Topology{Types: []schema.NodeType{{ID: id, Node: node}}}))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		d := scenario.NewDescriptor("s", "", "", "")
		d.SetTopology(schema.Topology{Types: sent.Types, Nodes: []schema.Node{{Name: "a", Type: id}}})
		out, err := d.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		files, err := d.TypeFiles()
		if err != nil {
			t.Fatal(err)
		}
		types, err := scenario.DecodeTypes(files)
		if err != nil {
			t.Fatal(err)
		}
		back, err := scenario.DecodeDescriptor(out, types)
		if err != nil {
			t.Fatal(err)
		}
		sc, err := back.Scenario()
		if err != nil {
			t.Fatalf("%s: %v\n%s", id, err, out)
		}
		want := node
		want.ID, want.Name, want.Type = "a", "a", id
		if got := sc.Nodes[0]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s reads back as\n%+v\nwant\n%+v", id, got, want)
		}
	}
}
