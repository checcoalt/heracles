package management

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"heracles/backend/domain/scenario/scenariotest"
	"heracles/backend/schema"
)

// redacted returns t as a client reads it: every secret replaced by the
// placeholder.
func redacted(t *testing.T, topo schema.Topology) schema.Topology {
	t.Helper()
	out, err := schema.RedactSecrets(topo, nil)
	if err != nil {
		t.Fatalf("RedactSecrets: %v", err)
	}
	return out
}

// nodeNamed returns the node of topo named name.
func nodeNamed(t *testing.T, topo schema.Topology, name string) schema.Node {
	t.Helper()
	i := slices.IndexFunc(topo.Nodes, func(n schema.Node) bool { return n.Name == name })
	if i < 0 {
		t.Fatalf("no node %q in %+v", name, topo.Nodes)
	}
	return topo.Nodes[i]
}

// TestPutTopologyKeepsRedactedSecrets checks a topology read, redacted and
// written back keeps every stored secret, a new value replaces one, and a
// new node placed from a type keeps the type's secret.
func TestPutTopologyKeepsRedactedSecrets(t *testing.T) {
	scenarios, shared := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(shared, "ca.yaml"), []byte("runtime: image\nimage: {ref: ca:1}\nenv: [CA_PASSWORD=from-type]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeScenario(t, scenarios, "id: demo\nnodes:\n  - {name: a, runtime: image, image: {ref: alpine:3.20}, env: [TOKEN=stored, MODE=x]}\n  - {name: b, runtime: image, image: {ref: alpine:3.20}, env: [TOKEN=old]}\n")
	o := newTestMgmt(t, scenarios, shared, t.TempDir())
	ctx := context.Background()
	current, rev, err := o.GetTopology(ctx, "demo")
	if err != nil {
		t.Fatalf("GetTopology: %v", err)
	}

	next := redacted(t, current)
	next.Nodes[1].Env = []string{"TOKEN=new"}
	next.Nodes = append(next.Nodes, schema.Node{Name: "c", Type: "ca", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "ca:1"}, Env: []string{"CA_PASSWORD=" + schema.RedactedSecret}})
	if _, err := o.PutTopology(ctx, "demo", rev, scenariotest.Typed(next)); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}

	saved, _, err := o.GetTopology(ctx, "demo")
	if err != nil {
		t.Fatalf("GetTopology after put: %v", err)
	}
	for name, want := range map[string][]string{"a": {"TOKEN=stored", "MODE=x"}, "b": {"TOKEN=new"}, "c": {"CA_PASSWORD=from-type"}} {
		if got := nodeNamed(t, saved, name).Env; !slices.Equal(got, want) {
			t.Errorf("node %s env = %v, want %v", name, got, want)
		}
	}
	data, err := os.ReadFile(filepath.Join(scenarios, "demo", "src", "scenario.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"stored", "TOKEN=new", "from-type"} {
		if strings.Contains(string(data), secret) {
			t.Errorf("the descriptor holds the secret %q:\n%s", secret, data)
		}
	}
	if !strings.Contains(string(data), "MODE=x") {
		t.Errorf("the descriptor lost a public env entry:\n%s", data)
	}
}

// TestPutTopologyKeepsSecretConfigKeysOutOfTheSource checks a binding config
// key the protocol library marks secret is written to the local secret
// store, not to the descriptor, and reads back whole.
func TestPutTopologyKeepsSecretConfigKeysOutOfTheSource(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes:\n  - {name: a, runtime: image, image: {ref: alpine:3.20}}\n")
	cfg := testMgmtConfig(scenarios, t.TempDir(), t.TempDir())
	cfg.Paths.ProtocolTypesDir = filepath.Join("..", "..", "..", "protocols")
	o := newLibrary(t, cfg, dummyRunningChecker{})
	ctx := context.Background()
	current, rev, err := o.GetTopology(ctx, "demo")
	if err != nil {
		t.Fatalf("GetTopology: %v", err)
	}
	current.Nodes[0].Protocols = []schema.ProtocolBinding{{Protocol: "mqtt", Role: "broker", Config: map[string]string{"users": "op:cfg-pw", "port": "1883"}}}
	if _, err := o.PutTopology(ctx, "demo", rev, scenariotest.Typed(current)); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(scenarios, "demo", "src", "scenario.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "cfg-pw") || !strings.Contains(string(data), "1883") {
		t.Fatalf("descriptor = %s, want the users out and the port in", data)
	}
	saved, _, err := o.GetTopology(ctx, "demo")
	if err != nil {
		t.Fatalf("GetTopology after put: %v", err)
	}
	if got := saved.Nodes[0].Protocols[0].Config["users"]; got != "op:cfg-pw" {
		t.Fatalf("users read back = %q, want op:cfg-pw", got)
	}
}

// TestPutTopologyRefusesAPlaceholderWithoutValue checks a placeholder that
// stands for no stored value fails the write and leaves the source as it
// was.
func TestPutTopologyRefusesAPlaceholderWithoutValue(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()
	rev := revisionOf(t, o)
	next := schema.Topology{Nodes: []schema.Node{{Name: "n", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine:3.20"}, Env: []string{"TOKEN=" + schema.RedactedSecret}}}}

	if _, err := o.PutTopology(ctx, "demo", rev, scenariotest.Typed(next)); err == nil || !strings.Contains(err.Error(), "no current value") {
		t.Fatalf("PutTopology(placeholder) = %v, want a no-current-value error", err)
	}
	if got := revisionOf(t, o); got != rev {
		t.Fatalf("revision after a refused write = %q, want %q", got, rev)
	}
}

// TestNodeTypeWritesKeepRedactedSecrets checks an update sending the
// placeholder keeps the type's stored value, and a new type can take a
// placeholder only from the type its node was placed from.
func TestNodeTypeWritesKeepRedactedSecrets(t *testing.T) {
	custom := t.TempDir()
	o := newTestMgmt(t, t.TempDir(), t.TempDir(), custom)
	ctx := context.Background()
	box := schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine:3.20"}, Env: []string{"TOKEN=stored"}}
	if err := o.CreateNodeType(ctx, "box", box); err != nil {
		t.Fatalf("CreateNodeType: %v", err)
	}
	types, err := o.ListNodeTypes(ctx, "")
	if err != nil || len(types) != 1 {
		t.Fatalf("ListNodeTypes = %+v, %v", types, err)
	}

	edited := box
	edited.Env = []string{"TOKEN=" + schema.RedactedSecret, "MODE=x"}
	if _, err := o.UpdateNodeType(ctx, "box", types[0].Revision, edited); err != nil {
		t.Fatalf("UpdateNodeType: %v", err)
	}
	derived := schema.Node{Type: "box", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine:3.20"}, Env: []string{"TOKEN=" + schema.RedactedSecret}}
	if err := o.CreateNodeType(ctx, "derived", derived); err != nil {
		t.Fatalf("CreateNodeType(from box) = %v", err)
	}
	orphan := schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine:3.20"}, Env: []string{"TOKEN=" + schema.RedactedSecret}}
	if err := o.CreateNodeType(ctx, "orphan", orphan); err == nil || !strings.Contains(err.Error(), "no current value") {
		t.Fatalf("CreateNodeType(placeholder without a type) = %v, want a no-current-value error", err)
	}

	for file, want := range map[string]string{"box.yaml": "TOKEN=stored", "derived.yaml": "TOKEN=stored"} {
		data, err := os.ReadFile(filepath.Join(custom, file))
		if err != nil || !strings.Contains(string(data), want) || strings.Contains(string(data), schema.RedactedSecret) {
			t.Errorf("%s = %q (err %v), want %q and no placeholder", file, data, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(custom, "orphan.yaml")); !os.IsNotExist(err) {
		t.Errorf("orphan.yaml exists after a refused create (stat err %v)", err)
	}
}

// TestPutTopologyKeepsSecretsThroughARename checks a node's secret follows its
// id, not its name: through a rename, a swap of names, a rename onto a deleted
// node's name, and a new node taking a renamed one's name.
func TestPutTopologyKeepsSecretsThroughARename(t *testing.T) {
	const nodeType = "runtime: image\nimage: {ref: alpine:3.20}\nenv: [TOKEN=of-type]\n"
	const nodes = "id: demo\nnodes:\n  - {id: x, name: a, type: gateway, env: [TOKEN=of-a]}\n  - {id: y, name: b, type: gateway, env: [TOKEN=of-b]}\n"
	for name, tc := range map[string]struct {
		edit func(*schema.Topology)
		want map[string]string
	}{
		"rename":        {func(t *schema.Topology) { t.Nodes[0].Name = "c" }, map[string]string{"c": "of-a", "b": "of-b"}},
		"swapped names": {func(t *schema.Topology) { t.Nodes[0].Name, t.Nodes[1].Name = "b", "a" }, map[string]string{"b": "of-a", "a": "of-b"}},
		"rename onto a deleted node's name": {func(t *schema.Topology) {
			t.Nodes = t.Nodes[:1]
			t.Nodes[0].Name = "b"
		}, map[string]string{"b": "of-a"}},
		"new node under a renamed one's name": {func(t *schema.Topology) {
			added := t.Nodes[0]
			added.ID = "z"
			added.Env = slices.Clone(added.Env)
			t.Nodes[0].Name = "c"
			t.Nodes = append(t.Nodes, added)
		}, map[string]string{"c": "of-a", "b": "of-b", "a": "of-type"}},
		"new node under a deleted one's name": {func(t *schema.Topology) { t.Nodes[0].ID = "z" }, map[string]string{"a": "of-type", "b": "of-b"}},
		"client without ids": {func(t *schema.Topology) {
			for i := range t.Nodes {
				t.Nodes[i].ID = ""
			}
		}, map[string]string{"a": "of-a", "b": "of-b"}},
	} {
		t.Run(name, func(t *testing.T) {
			scenarios, shared := t.TempDir(), t.TempDir()
			if err := os.WriteFile(filepath.Join(shared, "gateway.yaml"), []byte(nodeType), 0o600); err != nil {
				t.Fatal(err)
			}
			writeScenario(t, scenarios, nodes)
			o := newTestMgmt(t, scenarios, shared, t.TempDir())
			topo, rev, err := o.GetTopology(t.Context(), "demo")
			if err != nil {
				t.Fatal(err)
			}
			next := redacted(t, topo)
			tc.edit(&next)
			if _, err := o.PutTopology(t.Context(), "demo", rev, next); err != nil {
				t.Fatalf("PutTopology: %v", err)
			}
			got, _, err := o.GetTopology(t.Context(), "demo")
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Nodes) != len(tc.want) {
				t.Fatalf("nodes = %+v, want %v", got.Nodes, tc.want)
			}
			for node, token := range tc.want {
				if env := nodeNamed(t, got, node).Env; !slices.Equal(env, []string{"TOKEN=" + token}) {
					t.Errorf("node %q env = %v, want TOKEN=%s", node, env, token)
				}
			}
		})
	}
}
