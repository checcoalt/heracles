package scenariotest_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/domain/scenario"
	"heracles/backend/domain/scenario/scenariotest"
	"heracles/backend/schema"
)

// runtimes is every runtime a fixture node may have.
var runtimes = []schema.Runtime{
	"", schema.RuntimeImage, schema.RuntimePlant, schema.RuntimeController, schema.RuntimeNetwork,
	schema.RuntimeVM, schema.RuntimeHardware, schema.RuntimeOpenPLC, schema.RuntimeProxy,
	schema.RuntimeDNS,
}

// TestEveryFixtureTypeIsAValidType checks each runtime's fixture type loads
// and decodes as a library type, as the store requires of every type.
func TestEveryFixtureTypeIsAValidType(t *testing.T) {
	dir := scenariotest.TypesDir(t)
	for _, r := range runtimes {
		id := scenariotest.TypeFor(r)
		data, found, err := scenariotest.Loader(id)
		if err != nil || !found {
			t.Fatalf("Loader(%q) = found %v, %v", id, found, err)
		}
		if _, err := scenario.DecodeType(data, id, ""); err != nil {
			t.Errorf("DecodeType(%q): %v", id, err)
		}
		onDisk, err := os.ReadFile(filepath.Join(dir, id+".yaml"))
		if err != nil || string(onDisk) != string(data) {
			t.Errorf("%s on disk = %q, %v; want the loader's body", id, onDisk, err)
		}
	}
	if _, found, _ := scenariotest.Loader("absent"); found {
		t.Fatal("Loader found an id it does not serve")
	}
}

// TestTypedResolvesEveryRuntime checks a descriptor typed by TypedYAML
// resolves through the fixture types to its nodes' own runtimes.
func TestTypedResolvesEveryRuntime(t *testing.T) {
	const y = `id: demo
nodes:
  - {name: img, image: {ref: busybox}}
  - name: tank
    runtime: plant
    plant: {script: files/tank.py, step: 10ms}
  - {name: plc, runtime: openplc}
  - {name: kept, type: fixture_openplc, runtime: openplc}
`
	d, err := scenario.DecodeDescriptor([]byte(scenariotest.TypedYAML(y)))
	if err != nil {
		t.Fatal(err)
	}
	sc, err := d.Resolve(scenariotest.Loader)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := map[string]string{"img": "fixture", "tank": "fixture_plant", "plc": "fixture_openplc", "kept": "fixture_openplc"}
	for _, n := range sc.Nodes {
		if n.Type != want[n.Name] {
			t.Errorf("node %s type = %q, want %q", n.Name, n.Type, want[n.Name])
		}
	}
	if sc.Nodes[1].Plant == nil || sc.Nodes[1].Plant.Script != "files/tank.py" {
		t.Fatalf("tank plant = %+v, want its own block", sc.Nodes[1].Plant)
	}
}

// TestTypedYAMLLeavesOtherShapesAlone checks a descriptor without a node
// list, or one that does not parse, comes back byte for byte.
func TestTypedYAMLLeavesOtherShapesAlone(t *testing.T) {
	for _, y := range []string{"id: demo\n", "id: demo\nnodes: {}\n", "nodes: [\n", "id: demo\nnodes:\n  - {name: a, type: x}\n", "- a\n- b\n"} {
		if got := scenariotest.TypedYAML(y); got != y {
			t.Errorf("TypedYAML(%q) = %q", y, got)
		}
	}
	if got := scenariotest.TypedYAML("nodes:\n  - plain\n  - {name: a}\n"); !strings.Contains(got, "type: fixture") || !strings.Contains(got, "- plain") {
		t.Errorf("TypedYAML mixed list = %q", got)
	}
}

// TestTypedKeepsTheInput checks Typed types untyped nodes by runtime,
// keeps a node's own type, and leaves its argument unchanged.
func TestTypedKeepsTheInput(t *testing.T) {
	in := schema.Topology{Nodes: []schema.Node{{Name: "a"}, {Name: "b", Runtime: schema.RuntimeVM}, {Name: "c", Type: "own"}}}
	out := scenariotest.Typed(in)
	if out.Nodes[0].Type != "fixture" || out.Nodes[1].Type != "fixture_vm" || out.Nodes[2].Type != "own" {
		t.Fatalf("Typed = %+v", out.Nodes)
	}
	if in.Nodes[0].Type != "" {
		t.Fatal("Typed modified its argument")
	}
}
