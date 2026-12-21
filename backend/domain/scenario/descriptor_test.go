package scenario

import (
	"slices"
	"strings"
	"testing"

	"heracles/backend/domain/scenario/scenariotest"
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

// TestSetTopologyNeverWritesNodeUI checks a node's ui, which the editor sends
// back as it last read it, is never written: a stale label from before its
// type changed must not turn into an override that hides the type's.
func TestSetTopologyNeverWritesNodeUI(t *testing.T) {
	load := func(id string) ([]byte, bool, error) {
		if id != "kali" {
			return scenariotest.Loader(id)
		}
		return []byte("runtime: image\nimage: {ref: kali:latest}\nui: {icon: terminal, label: Kali}\n"), true, nil
	}
	d := NewDescriptor("s", "s", "", "")
	stale := &schema.NodeUI{Icon: "skull", Label: "Old Kali"}
	d.SetTopology(schema.Topology{Nodes: []schema.Node{
		{Name: "a", Type: "kali", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "kali:latest"}, UI: stale},
		{Name: "b", Type: scenariotest.TypeID, Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}, UI: stale},
	}}, load)
	out, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "ui:") {
		t.Fatalf("scenario.yaml writes a node ui:\n%s", out)
	}
	sc, err := d.Resolve(load)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if ui := sc.Nodes[0].UI; ui == nil || ui.Label != "Kali" {
		t.Fatalf("typed node ui = %+v, want the type's", ui)
	}
}

// TestSetTopologyKeepsBusPositions checks a bus's canvas position, and the bus
// each interface taps, survive a save and a reload, a bus sharing a node's name keeps its own, and the
// entry of a bus no longer in the topology is dropped.
func TestSetTopologyKeepsBusPositions(t *testing.T) {
	load := scenariotest.Loader
	d := NewDescriptor("s", "s", "", "")
	d.SetTopology(schema.Topology{
		Nodes: []schema.Node{
			{Name: "can0", Type: scenariotest.TypeID, Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}},
			{Name: "b", Type: scenariotest.TypeID, Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}},
		},
		Buses: []schema.Bus{{Name: "can0", Kind: schema.BusKindCAN, Members: []string{"can0", "b"}}},
		Layout: map[string]schema.NodeLayout{"can0": {X: 1, Y: 2}, "b": {Interfaces: []schema.InterfaceLayout{
			{Name: "can0", Placement: "bottom"}, {Name: "can1", Placement: "top", Bus: "can0"},
		}}},
		BusLayout: map[string]schema.BusLayout{"can0": {X: 300, Y: 120}, "gone": {X: 9, Y: 9}},
	}, load)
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
	sc, err := reloaded.Resolve(load)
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

// TestWithCategory covers appending a folder category to a type file: only
// when one is given and the file declares none, keeping the bytes verbatim.
func TestWithCategory(t *testing.T) {
	const body = "# keep me\nruntime: image\nimage: {ref: x:latest}\n"
	cases := []struct {
		name, data, category, want string
	}{
		{"appended", body, "debugging", body + "category: debugging\n"},
		{"no trailing newline", "runtime: image\nimage: {ref: x:latest}", "network", "runtime: image\nimage: {ref: x:latest}\ncategory: network\n"},
		{"no category", body, "", body},
		{"declared wins", body + "category: defense\n", "debugging", body + "category: defense\n"},
		{"undecodable kept", "runtime: [image", "debugging", "runtime: [image"},
		{"quoted when needed", body, "a: b", body + "category: 'a: b'\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := string(WithCategory([]byte(c.data), c.category)); got != c.want {
				t.Fatalf("WithCategory = %q, want %q", got, c.want)
			}
		})
	}
}
