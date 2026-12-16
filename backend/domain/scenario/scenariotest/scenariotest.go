// Package scenariotest is test support: minimal library node types that
// fixture nodes reference, since every scenario node must come from a type.
// There is one type per runtime, each the smallest valid node of it; a
// fixture node sets its own runtime block, which replaces the type's, so it
// reads as it would without the reference.
package scenariotest

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// TypeID is the fixture type of an image node, and the prefix of the
// others: TypeFor gives each runtime's id.
const TypeID = "fixture"

// types maps each fixture type id to its file. The image type also serves
// network, proxy and dns nodes, which set their own runtime and image.
var types = map[string]string{
	TypeID:                 "image:\n  ref: fixture\n",
	TypeID + "_plant":      "runtime: plant\nplant:\n  script: files/fixture.py\n  step: 100ms\n",
	TypeID + "_controller": "runtime: controller\ncontroller:\n  script: files/fixture.py\n  step: 100ms\n",
	TypeID + "_vm":         "runtime: vm\nvm:\n  disk: fixture.qcow2\n  kind: linux\n  cpu: 1\n  memory_mib: 512\n  firmware: bios\n",
	TypeID + "_hardware":   "runtime: hardware\nhardware:\n  kind: ethernet\n  port: fixture\n  mode: macvlan\n",
	TypeID + "_openplc":    "runtime: openplc\n",
}

// TypeFor returns the id of the fixture type a node of runtime references.
func TypeFor(runtime schema.Runtime) string {
	switch runtime {
	case schema.RuntimePlant, schema.RuntimeController, schema.RuntimeVM,
		schema.RuntimeHardware, schema.RuntimeOpenPLC:
		return TypeID + "_" + string(runtime)
	}
	return TypeID
}

// WriteTypes writes every fixture type into dir, a type library or a
// scenario's src/nodes/, creating dir, and returns dir.
func WriteTypes(t testing.TB, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	for id, body := range types {
		if err := os.WriteFile(filepath.Join(dir, id+".yaml"), []byte(body), 0o600); err != nil {
			t.Fatalf("write fixture type %s: %v", id, err)
		}
	}
	return dir
}

// TypesDir returns a fresh temporary type library holding the fixture types.
func TypesDir(t testing.TB) string {
	t.Helper()
	return WriteTypes(t, t.TempDir())
}

// Loader serves the fixture types and nothing else, in the shape of
// scenario.TypeLoader.
func Loader(id string) ([]byte, bool, error) {
	body, ok := types[id]
	if !ok {
		return nil, false, nil
	}
	return []byte(body), true, nil
}

// Typed returns topo with every node that has no type referencing its
// runtime's fixture type; topo itself is not modified.
func Typed(topo schema.Topology) schema.Topology {
	nodes := make([]schema.Node, len(topo.Nodes))
	for i, n := range topo.Nodes {
		if n.Type == "" {
			n.Type = TypeFor(n.Runtime)
		}
		nodes[i] = n
	}
	topo.Nodes = nodes
	return topo
}

// TypedYAML returns the scenario.yaml descriptor with a `type:` added to
// every node that has none, naming its runtime's fixture type. A descriptor
// that does not parse, or whose nodes are not a list of mappings, is
// returned unchanged, so a test of a malformed file still sees its bytes.
func TypedYAML(descriptor string) string {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(descriptor), &doc); err != nil || len(doc.Content) != 1 {
		return descriptor
	}
	nodes := mappingValue(doc.Content[0], "nodes")
	if nodes == nil || nodes.Kind != yaml.SequenceNode {
		return descriptor
	}
	changed := false
	for _, n := range nodes.Content {
		if n.Kind != yaml.MappingNode || mappingValue(n, "type") != nil {
			continue
		}
		var runtime schema.Runtime
		if r := mappingValue(n, "runtime"); r != nil {
			runtime = schema.Runtime(r.Value)
		}
		n.Content = append([]*yaml.Node{
			{Kind: yaml.ScalarNode, Value: "type"},
			{Kind: yaml.ScalarNode, Value: TypeFor(runtime)},
		}, n.Content...)
		changed = true
	}
	if !changed {
		return descriptor
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return descriptor
	}
	return out.String()
}

// mappingValue returns the value of key in the mapping m, or nil.
func mappingValue(m *yaml.Node, key string) *yaml.Node {
	if m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}
