package scenario

import (
	"slices"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestValidID covers the Docker-safe id charset and the path-element guards.
func TestValidID(t *testing.T) {
	cases := []struct {
		id   string
		want bool
	}{
		{"openplc-tank", true},
		{"Lab_1.v2", true},
		{"a", true},
		{strings.Repeat("a", maxIDLen), true},
		{strings.Repeat("a", maxIDLen+1), false},
		{strings.Repeat("a", 500), false},
		{"", false},
		{".", false},
		{"..", false},
		{"a b", false},
		{"a/b", false},
		{`a\b`, false},
		{"a\x00b", false},
		{"plc:1", false},
		{"naïve", false},
	}
	for _, c := range cases {
		if got := ValidID(c.id); got != c.want {
			t.Errorf("ValidID(%q) = %v, want %v", c.id, got, c.want)
		}
	}
}

// TestNodeUIBelongsToTheType checks a node's ui, which the editor sends back
// as it last read it, is never written, and refused in a descriptor.
func TestNodeUIBelongsToTheType(t *testing.T) {
	d := NewDescriptor("s", "s", "", "")
	d.SetTopology(schema.Topology{Nodes: []schema.Node{
		{Name: "a", Type: "kali", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}, UI: &schema.NodeUI{Label: "Old Kali"}},
	}})
	out, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "ui:") {
		t.Fatalf("scenario.yaml writes a node ui:\n%s", out)
	}
	_, err = Parse([]byte("id: s\nnodes: [{name: a, image: img, ui: {label: A}}]\n"))
	if err == nil || !strings.Contains(err.Error(), `node 0 ("a"): ui belongs to its node type`) {
		t.Fatalf("Parse = %v, want the ui refused", err)
	}
}

// TestSetTopologyKeepsBusPositions checks a bus's canvas position, and the bus
// each interface taps, survive a save and a reload, a bus sharing a node's name keeps its own, and the
// entry of a bus no longer in the topology is dropped.
func TestSetTopologyKeepsBusPositions(t *testing.T) {
	d := NewDescriptor("s", "s", "", "")
	d.SetTopology(schema.Topology{
		Nodes: []schema.Node{
			{Name: "can0", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}},
			{Name: "b", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}},
		},
		Buses: []schema.Bus{{Name: "can0", Kind: schema.BusKindCAN, Members: []string{"can0", "b"}}},
		Layout: map[string]schema.NodeLayout{"can0": {X: 1, Y: 2}, "b": {Interfaces: []schema.InterfaceLayout{
			{Name: "can0", Placement: "bottom"}, {Name: "can1", Placement: "top", Bus: "can0"},
		}}},
		BusLayout: map[string]schema.BusLayout{"can0": {X: 300, Y: 120}, "gone": {X: 9, Y: 9}},
	})
	out, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "gone") {
		t.Fatalf("scenario.yaml keeps the position of an absent bus:\n%s", out)
	}
	reloaded, err := DecodeDescriptor(out)
	if err != nil {
		t.Fatal(err)
	}
	sc, err := reloaded.Scenario()
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got := sc.BusLayout; len(got) != 1 || got["can0"] != (schema.BusLayout{X: 300, Y: 120}) {
		t.Fatalf("bus layout = %+v, want can0 at 300,120", got)
	}
	if got := sc.Layout["can0"]; got.X != 1 || got.Y != 2 {
		t.Fatalf("node can0 layout = %+v, want 1,2", got)
	}
	// The bus an interface taps is kept, an interface tapping none has none
	want := []schema.InterfaceLayout{{Name: "can0", Placement: "bottom"}, {Name: "can1", Placement: "top", Bus: "can0"}}
	if got := sc.Layout["b"].Interfaces; !slices.Equal(got, want) {
		t.Fatalf("node b interfaces = %+v, want %+v", got, want)
	}
}
