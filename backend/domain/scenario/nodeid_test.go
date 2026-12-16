package scenario

import (
	"strings"
	"testing"

	"heracles/backend/domain/scenario/scenariotest"
	"heracles/backend/schema"
)

// TestNodeIDDefaultsToName checks a node without an id reads with its name
// as id, and an explicit id is kept as written.
func TestNodeIDDefaultsToName(t *testing.T) {
	sc, err := Parse([]byte("id: s\nnodes:\n  - {name: a, image: img}\n  - {id: n-1f3e, name: b, image: img}\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := []string{sc.Nodes[0].ID, sc.Nodes[1].ID}; got[0] != "a" || got[1] != "n-1f3e" {
		t.Fatalf("ids = %v, want [a n-1f3e]", got)
	}
}

// TestNodeIDRefusals checks an id outside the charset or the length bound,
// and an id two nodes share (explicit or defaulted), are refused naming it.
func TestNodeIDRefusals(t *testing.T) {
	long := strings.Repeat("x", maxNodeIDLen+1)
	cases := []struct {
		name, yaml, want string
	}{
		{"leading dot", "id: s\nnodes:\n  - {id: .x, name: a, image: img}\n", `id ".x"`},
		{"dot dot", "id: s\nnodes:\n  - {id: '..', name: a, image: img}\n", `id ".."`},
		{"slash", "id: s\nnodes:\n  - {id: a/b, name: a, image: img}\n", `id "a/b"`},
		{"space", "id: s\nnodes:\n  - {id: 'a b', name: a, image: img}\n", `id "a b"`},
		{"too long", "id: s\nnodes:\n  - {id: " + long + ", name: a, image: img}\n", "1 to 128 characters"},
		{"default too long", "id: s\nnodes:\n  - {name: " + long + ", image: img}\n", "1 to 128 characters"},
		{"repeated id", "id: s\nnodes:\n  - {id: k, name: a, image: img}\n  - {id: k, name: b, image: img}\n", `duplicate node id "k"`},
		{"id equal to a defaulted one", "id: s\nnodes:\n  - {name: a, image: img}\n  - {id: a, name: b, image: img}\n", `duplicate node id "a"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Parse([]byte(c.yaml)); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Parse = %v, want an error containing %q", err, c.want)
			}
		})
	}
}

// TestValidNodeID checks the id rule's boundaries: generated ids (UUID,
// nanoid with a leading '-' or '_') pass, the length bound is inclusive.
func TestValidNodeID(t *testing.T) {
	for _, id := range []string{"a", "plc-1", "0b5c2f9e-3d7a-4c1e-9a55-1c2d3e4f5a6b", "-V1StGXR8_Z5jdHi6B-myT", "_x", "a.b", strings.Repeat("x", maxNodeIDLen)} {
		if !validNodeID(id) {
			t.Errorf("validNodeID(%q) = false, want true", id)
		}
	}
	for _, id := range []string{"", ".", "..", ".a", "a/b", "a b", "\u00e9", strings.Repeat("x", maxNodeIDLen+1)} {
		if validNodeID(id) {
			t.Errorf("validNodeID(%q) = true, want false", id)
		}
	}
}

// TestSetTopologyWritesNodeIDs checks a save writes every node's id, its
// name when it had none, so a later rename keeps the id; a node from a type
// keeps its own id, never one from the type.
func TestSetTopologyWritesNodeIDs(t *testing.T) {
	d := NewDescriptor("s", "S", "", "")
	d.SetTopology(schema.Topology{Nodes: []schema.Node{
		{Name: "legacy", Type: scenariotest.TypeID},
		{ID: "k7", Name: "fresh", Type: scenariotest.TypeID},
	}}, scenariotest.Loader)
	sc, err := d.Resolve(scenariotest.Loader)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	sc.Nodes[0].Name = "renamed"
	d.SetTopology(sc.Topology(), scenariotest.Loader)
	out, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	reread, err := DecodeDescriptor(out)
	if err != nil {
		t.Fatal(err)
	}
	sc, err = reread.Resolve(scenariotest.Loader)
	if err != nil {
		t.Fatalf("Resolve after rename: %v\n%s", err, out)
	}
	if sc.Nodes[0].ID != "legacy" || sc.Nodes[0].Name != "renamed" || sc.Nodes[1].ID != "k7" {
		t.Fatalf("nodes = %+v, want the rename to keep id legacy and k7 kept", sc.Nodes)
	}
}

// TestResolveKeepsTheNodeIDOverItsType checks a type file carrying an id
// never lends it to the node placed from it.
func TestResolveKeepsTheNodeIDOverItsType(t *testing.T) {
	d, err := DecodeDescriptor([]byte("id: s\nnodes: [{name: a, type: box}]\n"))
	if err != nil {
		t.Fatal(err)
	}
	sc, err := d.Resolve(func(string) ([]byte, bool, error) { return []byte("id: leak\nimage: img\n"), true, nil })
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if sc.Nodes[0].ID != "a" {
		t.Fatalf("id = %q, want a (the name), not the type's", sc.Nodes[0].ID)
	}
}
