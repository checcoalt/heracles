package storage

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// typeScenario writes a shared type and a scenario placing one node from it,
// returning the repository and its root.
func typeScenario(t *testing.T, typeBody, descriptor string) (*Repository, string) {
	t.Helper()
	root := t.TempDir()
	r := NewRepository(root, t.TempDir(), t.TempDir())
	if err := r.CreateType(t.Context(), "my_box", []byte(typeBody)); err != nil {
		t.Fatalf("CreateType: %v", err)
	}
	dir := filepath.Join(root, "demo", "src")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte(descriptor), 0o600); err != nil {
		t.Fatalf("write descriptor: %v", err)
	}
	return r, root
}

// TestSaveTopologyKeepsTheTypeReference checks a save writes `type:` back
// with only the fields the node overrides.
func TestSaveTopologyKeepsTheTypeReference(t *testing.T) {
	r, root := typeScenario(t,
		"runtime: image\nimage: debian:12-slim\npublished_ports: [\"8080:80\"]\n",
		"id: demo\nnodes:\n  - name: box1\n    type: my_box\n    url: http://localhost:8080\n")

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := r.SaveTopology(t.Context(), "demo", schema.Topology{Signals: sc.Signals, Nodes: sc.Nodes, Links: sc.Links, Layout: sc.Layout}); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}

	written, err := os.ReadFile(filepath.Join(root, "demo", "src", "scenario.yaml"))
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	got := string(written)
	if !strings.Contains(got, "type: my_box") {
		t.Fatalf("the saved descriptor lost its type reference:\n%s", got)
	}
	if !strings.Contains(got, "url: http://localhost:8080") {
		t.Fatalf("the saved descriptor lost the node's own override:\n%s", got)
	}
	if strings.Contains(got, "published_ports") || strings.Contains(got, "debian:12-slim") {
		t.Fatalf("the saved descriptor inlined fields the type already provides:\n%s", got)
	}
}

// TestSaveTopologyKeepsNetworkDeviceInheritedWhenUntouched checks an
// untouched node from a type with an empty network_device block saves without
// a frozen copy of that block.
func TestSaveTopologyKeepsNetworkDeviceInheritedWhenUntouched(t *testing.T) {
	r, root := typeScenario(t,
		"runtime: network\nimage:\n  packages:\n    base: debian:12-slim\n    apt: [iproute2]\nnetwork_device: {}\n",
		"id: demo\nnodes:\n  - name: switch1\n    type: my_box\n")

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := r.SaveTopology(t.Context(), "demo", schema.Topology{Signals: sc.Signals, Nodes: sc.Nodes, Links: sc.Links, Layout: sc.Layout}); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}

	written, err := os.ReadFile(filepath.Join(root, "demo", "src", "scenario.yaml"))
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	got := string(written)
	if strings.Contains(got, "network_device") {
		t.Fatalf("an untouched node froze network_device into the descriptor instead of keeping it inherited from the type:\n%s", got)
	}
	if !strings.Contains(got, "type: my_box") {
		t.Fatalf("the saved descriptor lost its type reference:\n%s", got)
	}
}

// TestSaveTopologyKeepsEnvKeysInheritedWhenOneIsAdded checks a save writes
// only the env key an instance adds, keeping the type's keys inherited.
func TestSaveTopologyKeepsEnvKeysInheritedWhenOneIsAdded(t *testing.T) {
	r, root := typeScenario(t,
		"runtime: image\nimage: debian:12-slim\nenv: [\"A=1\", \"B=2\"]\n",
		"id: demo\nnodes:\n  - name: box1\n    type: my_box\n")

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	node := sc.Nodes[0]
	node.Env = append(append([]string{}, node.Env...), "C=3")
	if err := r.SaveTopology(t.Context(), "demo", schema.Topology{Signals: sc.Signals, Nodes: []schema.Node{node}, Links: sc.Links, Layout: sc.Layout}); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}

	written, err := os.ReadFile(filepath.Join(root, "demo", "src", "scenario.yaml"))
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	got := string(written)
	if strings.Contains(got, "A=1") || strings.Contains(got, "B=2") {
		t.Fatalf("adding one env key froze the type's own inherited keys into the descriptor:\n%s", got)
	}
	if !strings.Contains(got, "C=3") {
		t.Fatalf("the saved descriptor lost the node's own added env key:\n%s", got)
	}

	reloaded, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load after save: %v", err)
	}
	want := []string{"A=1", "B=2", "C=3"}
	if !reflect.DeepEqual(reloaded.Nodes[0].Env, want) {
		t.Fatalf("Env = %v, want %v (type's keys still inherited, instance's own kept)", reloaded.Nodes[0].Env, want)
	}
}

// TestSaveTopologyWritesOnlyTheOverriddenEnvKey checks a save writes only
// the type env key whose value the instance changes.
func TestSaveTopologyWritesOnlyTheOverriddenEnvKey(t *testing.T) {
	r, root := typeScenario(t,
		"runtime: image\nimage: debian:12-slim\nenv: [\"A=1\", \"B=2\"]\n",
		"id: demo\nnodes:\n  - name: box1\n    type: my_box\n")

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	node := sc.Nodes[0]
	node.Env = []string{"A=9", "B=2"}
	if err := r.SaveTopology(t.Context(), "demo", schema.Topology{Signals: sc.Signals, Nodes: []schema.Node{node}, Links: sc.Links, Layout: sc.Layout}); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}

	written, err := os.ReadFile(filepath.Join(root, "demo", "src", "scenario.yaml"))
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	got := string(written)
	if strings.Contains(got, "B=2") {
		t.Fatalf("overriding one env key froze the type's other, untouched key into the descriptor:\n%s", got)
	}
	if !strings.Contains(got, "A=9") {
		t.Fatalf("the saved descriptor lost the node's own overridden env value:\n%s", got)
	}
}

// TestEditingATypeReachesASavedScenario checks a saved scenario picks up an
// edit to its library type on its next load.
func TestEditingATypeReachesASavedScenario(t *testing.T) {
	r, _ := typeScenario(t,
		"runtime: image\nimage: debian:12-slim\n",
		"id: demo\nnodes:\n  - name: box1\n    type: my_box\n")

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := r.SaveTopology(t.Context(), "demo", schema.Topology{Signals: sc.Signals, Nodes: sc.Nodes, Links: sc.Links, Layout: sc.Layout}); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}

	if _, err := r.UpdateType(t.Context(), "my_box", typeRevision([]byte("runtime: image\nimage: debian:12-slim\n")), []byte("runtime: image\nimage: alpine:3.20\n")); err != nil {
		t.Fatalf("UpdateType: %v", err)
	}

	reloaded, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load after UpdateType: %v", err)
	}
	if reloaded.Nodes[0].Image.Ref != "alpine:3.20" {
		t.Fatalf("image = %q, want the type's new ref to reach the saved scenario",
			reloaded.Nodes[0].Image.Ref)
	}
}

// TestSaveTopologyClearsATypesCmdWhenTheInstanceUsesScript checks an
// instance using `script` under a type setting `cmd` saves an explicit
// `cmd: []`, so the type's cmd is not re-inherited.
func TestSaveTopologyClearsATypesCmdWhenTheInstanceUsesScript(t *testing.T) {
	r, _ := typeScenario(t,
		"runtime: network\nimage: debian:12-slim\ncmd: [\"/bin/sh\", \"-c\", \"echo hi\"]\n",
		"id: demo\nnodes: []\n")

	node := schema.Node{
		Name:    "switch1",
		Type:    "my_box",
		Runtime: schema.RuntimeNetwork,
		Image:   &schema.ImageSource{Ref: "debian:12-slim"},
		Script:  "files/switch1.sh",
	}
	if err := r.SaveTopology(t.Context(), "demo", schema.Topology{Nodes: []schema.Node{node}}); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}

	reloaded, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	got := reloaded.Nodes[0]
	if len(got.Cmd) != 0 {
		t.Fatalf("cmd = %v, want it to stay cleared instead of reinheriting the type's", got.Cmd)
	}
	if got.Script != "files/switch1.sh" {
		t.Fatalf("script = %q, want the instance's own override", got.Script)
	}
}

// TestSaveTopologyClearsATypesURL checks an instance can drop the web GUI
// address its type declares: the save writes an explicit `url: ""` rather
// than omitting the key, which the next load would read as "inherit".
func TestSaveTopologyClearsATypesURL(t *testing.T) {
	r, root := typeScenario(t,
		"runtime: image\nimage: grafana/grafana:11.0.0\nurl: http://localhost:3000\n",
		"id: demo\nnodes:\n  - name: grafana1\n    type: my_box\n")

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if sc.Nodes[0].URL != "http://localhost:3000" {
		t.Fatalf("url = %q, want the type's", sc.Nodes[0].URL)
	}
	node := sc.Nodes[0]
	node.URL = ""
	if err := r.SaveTopology(t.Context(), "demo", schema.Topology{Signals: sc.Signals, Nodes: []schema.Node{node}, Links: sc.Links, Layout: sc.Layout}); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}

	written, err := os.ReadFile(filepath.Join(root, "demo", "src", "scenario.yaml"))
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !strings.Contains(string(written), `url: ""`) {
		t.Fatalf("the saved descriptor does not clear the type's url:\n%s", written)
	}
	reloaded, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load after save: %v", err)
	}
	if got := reloaded.Nodes[0].URL; got != "" {
		t.Fatalf("url = %q, want it to stay cleared instead of reinheriting the type's", got)
	}
}

// TestSaveTopologyOverridesATypesURL checks an instance's own web GUI address
// replaces the type's and survives a save and reload.
func TestSaveTopologyOverridesATypesURL(t *testing.T) {
	r, _ := typeScenario(t,
		"runtime: image\nimage: grafana/grafana:11.0.0\nurl: http://localhost:3000\n",
		"id: demo\nnodes:\n  - name: grafana1\n    type: my_box\n")

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	node := sc.Nodes[0]
	node.URL = "http://localhost:3001"
	if err := r.SaveTopology(t.Context(), "demo", schema.Topology{Signals: sc.Signals, Nodes: []schema.Node{node}, Links: sc.Links, Layout: sc.Layout}); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}
	reloaded, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load after save: %v", err)
	}
	if got := reloaded.Nodes[0].URL; got != "http://localhost:3001" {
		t.Fatalf("url = %q, want the instance's own", got)
	}
}

// TestSaveTopologyRefusesAReferenceToAMissingType checks a node whose library
// type was deleted keeps its reference: the save is refused naming the type,
// the descriptor on disk is left as it was, and Load reports the same.
func TestSaveTopologyRefusesAReferenceToAMissingType(t *testing.T) {
	r, root := typeScenario(t,
		"runtime: image\nimage: debian:12-slim\n",
		"id: demo\nnodes:\n  - name: box1\n    type: my_box\n")

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := r.DeleteType(t.Context(), "my_box", typeRevision([]byte("runtime: image\nimage: debian:12-slim\n"))); err != nil {
		t.Fatalf("DeleteType: %v", err)
	}
	before := readDescriptorFile(t, root)
	err = r.SaveTopology(t.Context(), "demo", schema.Topology{Signals: sc.Signals, Nodes: sc.Nodes, Links: sc.Links, Layout: sc.Layout})
	if err == nil || !strings.Contains(err.Error(), `node "box1" references unknown type "my_box"`) {
		t.Fatalf("SaveTopology after the type was deleted = %v, want the unknown type named", err)
	}
	if after := readDescriptorFile(t, root); after != before {
		t.Fatalf("a refused save rewrote the descriptor:\n%s", after)
	}
	if _, err := r.Load(t.Context(), "demo"); err == nil || !strings.Contains(err.Error(), `unknown type "my_box"`) {
		t.Fatalf("Load after the type was deleted = %v, want the unknown type named", err)
	}
}

// TestEveryNodeNeedsAType checks a node without a library type is refused
// on save, leaving the descriptor as it was, and on load.
func TestEveryNodeNeedsAType(t *testing.T) {
	const want = `node "n1" has no type: every node comes from a library node type, built-in or custom`
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())
	before := readDescriptorFile(t, root)
	untyped := schema.Topology{Nodes: []schema.Node{{Name: "n1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine:3.20"}}}}
	if err := r.SaveTopology(t.Context(), "demo", untyped); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("SaveTopology = %v, want %q", err, want)
	}
	if after := readDescriptorFile(t, root); after != before {
		t.Fatalf("a refused save rewrote the descriptor:\n%s", after)
	}
	dir := filepath.Join(root, "demo", "src", "scenario.yaml")
	if err := os.WriteFile(dir, []byte("id: demo\nnodes:\n  - {name: n1, image: {ref: alpine}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Load(t.Context(), "demo"); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Load = %v, want %q", err, want)
	}
}
