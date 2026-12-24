package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/domain/scenario" //nolint:depguard // checks the wire against the real grammar of node types
	"heracles/backend/schema"
)

// TestAPlacedNodeStaysAReferenceToItsType checks a node of every shipped type
// survives the wire whole: saved as a client got it, it is its type reference
// alone. A field the wire lost would be written as an override or a clear.
func TestAPlacedNodeStaysAReferenceToItsType(t *testing.T) {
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
		d.SetTopology(schema.Topology{Nodes: []schema.Node{node}}, func(string) ([]byte, bool, error) { return data, true, nil })
		out, err := d.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		if want := "id: s\nnodes:\n    - id: a\n      name: a\n      type: " + id + "\n"; string(out) != want {
			t.Errorf("%s is saved as\n%s\nwant\n%s", id, out, want)
		}
	}
}
