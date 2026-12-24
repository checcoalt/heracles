package scenario

import (
	"slices"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// linuxType is a type with a default for each kind of field: a list, a block
// and a scalar.
const linuxType = `ui: {icon: Terminal, label: Linux}
category: endpoints
image: debian:12-slim
env: [LOG=info]
resources: {cpu: 1, memory_mib: 256}
url: http://localhost:3000
`

// decodeWithLinux decodes a scenario of the one node line, over linuxType.
func decodeWithLinux(t *testing.T, node string) *Descriptor {
	t.Helper()
	types, err := DecodeTypes(map[string][]byte{"linux": []byte(linuxType)})
	if err != nil {
		t.Fatal(err)
	}
	d, err := DecodeDescriptor([]byte("id: s\nnodes:\n  - "+node+"\n"), types)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// TestConfiguredFieldsReplaceTheDefaults checks a node reads as its type but
// for the fields it configures, each one whole and an empty one included, and
// is written back with those alone.
func TestConfiguredFieldsReplaceTheDefaults(t *testing.T) {
	cases := map[string]struct {
		node       string
		env        []string
		memory     int
		url        string
		configured []string
	}{
		"nothing configured": {node: "{id: a, name: a, type: linux}", env: []string{"LOG=info"}, memory: 256, url: "http://localhost:3000"},
		"a list":             {node: "{id: a, name: a, type: linux, env: [X=1]}", env: []string{"X=1"}, memory: 256, url: "http://localhost:3000", configured: []string{"env"}},
		"an emptied list":    {node: "{id: a, name: a, type: linux, env: []}", memory: 256, url: "http://localhost:3000", configured: []string{"env"}},
		"a block, whole":     {node: "{id: a, name: a, type: linux, resources: {cpu: 2}}", env: []string{"LOG=info"}, url: "http://localhost:3000", configured: []string{"resources"}},
		"an emptied block":   {node: "{id: a, name: a, type: linux, resources: null}", env: []string{"LOG=info"}, url: "http://localhost:3000", configured: []string{"resources"}},
		"an emptied text":    {node: `{id: a, name: a, type: linux, url: ""}`, env: []string{"LOG=info"}, memory: 256, configured: []string{"url"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			d := decodeWithLinux(t, tc.node)
			// The second round reads what the first one wrote.
			for range 2 {
				sc, err := d.Scenario()
				if err != nil {
					t.Fatal(err)
				}
				n, memory := sc.Nodes[0], 0
				if n.Resources != nil {
					memory = n.Resources.MemoryMiB
				}
				if !slices.Equal(n.Env, tc.env) || memory != tc.memory || n.URL != tc.url || !slices.Equal(n.Configured, tc.configured) {
					t.Fatalf("env %v, memory %d, url %q, configured %v; want %+v", n.Env, memory, n.URL, n.Configured, tc)
				}
				if n.UI == nil || n.UI.Label != "Linux" || n.Category != "endpoints" {
					t.Fatalf("ui %+v, category %q, want the type's", n.UI, n.Category)
				}
				d.SetTopology(sc.Topology())
				out, err := d.Marshal()
				if err != nil {
					t.Fatal(err)
				}
				if d, err = DecodeDescriptor(out, d.Types()); err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
			}
		})
	}
}

// TestScenarioRefusesAMisplacedField checks a node cannot name a type the
// scenario lacks, nor set what is its type's alone.
func TestScenarioRefusesAMisplacedField(t *testing.T) {
	for node, want := range map[string]string{
		"{name: a, type: absent}":                    `"absent" has no descriptor`,
		"{name: a, type: linux, ui: {icon: X}}":      `"ui" is not a field a node configures`,
		"{name: a, type: linux, category: attack}":   `"category" is not a field a node configures`,
		"{name: a, category: attack, image: alpine}": `"category" is not a field a node configures`,
	} {
		if _, err := decodeWithLinux(t, node).Scenario(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %v, want %q", node, err, want)
		}
	}
}

// TestSetTopologyTakesTheTypesSent checks a save adds a type the scenario
// lacks, replaces one sent otherwise than it is held, keeps one not sent, and
// drops one no node names.
func TestSetTopologyTakesTheTypesSent(t *testing.T) {
	d := decodeWithLinux(t, "{name: a, type: linux}")
	other := func(id string) schema.NodeType {
		return schema.NodeType{ID: id, Node: schema.Node{Name: id, Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "sent:1"}}}
	}
	sent := []schema.NodeType{other("linux"), other("kali"), other("unused")}
	d.SetTopology(schema.Topology{Types: sent, Nodes: []schema.Node{{Name: "a", Type: "linux"}, {Name: "b", Type: "kali"}}})
	sc, err := d.Scenario()
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.Types) != 2 || sc.Nodes[0].Image.Ref != "sent:1" || sc.Nodes[1].Image.Ref != "sent:1" {
		t.Fatalf("types %+v, nodes %+v", sc.Types, sc.Nodes)
	}
	// Sent without its types, the topology keeps the ones it holds.
	d.SetTopology(schema.Topology{Nodes: []schema.Node{{Name: "b", Type: "kali"}}})
	if sc, err := d.Scenario(); err != nil || sc.Nodes[0].Image.Ref != "sent:1" {
		t.Fatalf("Scenario = %+v, %v", sc, err)
	}
	if files, err := d.TypeFiles(); err != nil || len(files) != 1 || files["kali"] == nil {
		t.Fatalf("TypeFiles = %v, %v, want kali alone", files, err)
	}
}
