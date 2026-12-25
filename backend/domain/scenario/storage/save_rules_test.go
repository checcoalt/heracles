package storage

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// boxType is a node type named id of a minimal image node.
func boxType(id string) schema.NodeType {
	return schema.NodeType{ID: id, Node: schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "box:1"}}}
}

// newDemo returns a repository over a root holding one scenario, demo, and
// that scenario's directory.
func newDemo(t *testing.T, protocols ...schema.ProtocolType) (*Repository, string) {
	t.Helper()
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	return NewRepository(root, t.TempDir(), t.TempDir(), protocols), filepath.Join(root, "demo")
}

// TestSaveTopologyChecksTheResolvedBindings checks a binding a node takes from
// its type is checked as one of its own.
func TestSaveTopologyChecksTheResolvedBindings(t *testing.T) {
	r, _ := newDemo(t, schema.ProtocolType{ID: "modbus_tcp", Roles: []schema.ProtocolRole{{ID: "server"}}})
	typ := boxType("box")
	typ.Node.Runtime, typ.Node.Image = schema.RuntimeController, nil
	typ.Node.Controller = &schema.Controller{Script: "files/a.py", Step: 1e8}
	typ.Node.Protocols = []schema.ProtocolBinding{{Protocol: "modbus_tcp", Role: "nobody"}}
	err := r.SaveTopology(t.Context(), "demo", schema.Topology{Types: []schema.NodeType{typ}, Nodes: []schema.Node{{Name: "a", Type: "box"}}})
	if !errors.Is(err, scenario.ErrInvalidContent) || !strings.Contains(err.Error(), `no role "nobody"`) {
		t.Fatalf("SaveTopology = %v, want the type's binding refused", err)
	}
}

// TestSaveTopologyRefusesAnUnconfiguredValue checks a value sent in a field the
// node does not configure is refused when it is not its type's, and accepted
// when it is or is unset.
func TestSaveTopologyRefusesAnUnconfiguredValue(t *testing.T) {
	r, _ := newDemo(t)
	typ := boxType("box")
	typ.Node.Env = []string{"LOG=info"}
	save := func(n schema.Node) error {
		n.Name, n.Type = "a", "box"
		return r.SaveTopology(t.Context(), "demo", schema.Topology{Types: []schema.NodeType{typ}, Nodes: []schema.Node{n}})
	}
	for _, n := range []schema.Node{{}, {Env: []string{"LOG=info"}}, {Env: []string{"LOG=debug"}, Configured: []string{"env"}}} {
		if err := save(n); err != nil {
			t.Errorf("SaveTopology of %+v = %v", n, err)
		}
	}
	if err := save(schema.Node{Env: []string{"LOG=debug"}}); !errors.Is(err, scenario.ErrInvalidContent) || !strings.Contains(err.Error(), "env") {
		t.Fatalf("SaveTopology = %v, want the env refused", err)
	}
}

// TestSaveTopologyRefusesALinkedTypesDirectory checks a src/nodes that is a
// symlink is refused, and the files at its target are left alone.
func TestSaveTopologyRefusesALinkedTypesDirectory(t *testing.T) {
	for name, inside := range map[string]bool{"out of the scenario": false, "to the scenario's files": true} {
		t.Run(name, func(t *testing.T) {
			r, dir := newDemo(t)
			target := t.TempDir()
			if inside {
				target = filepath.Join(dir, "src", "files")
				mustMkdir(t, target)
			}
			foreign := filepath.Join(target, "mine.yaml")
			writeFile(t, foreign, "image: box:1\n")
			if err := os.Symlink(target, filepath.Join(dir, "src", "nodes")); err != nil {
				t.Fatal(err)
			}
			if err := r.SaveTopology(t.Context(), "demo", schema.Topology{}); !errors.Is(err, ErrInvalidSource) {
				t.Errorf("SaveTopology = %v, want ErrInvalidSource", err)
			}
			if _, err := os.Stat(foreign); err != nil {
				t.Fatalf("the save touched a file that is no type: %v", err)
			}
		})
	}
}

// TestSaveTopologyChecksEveryTypeIDFirst checks a type id that is too long
// refuses the save before any type is written.
func TestSaveTopologyChecksEveryTypeIDFirst(t *testing.T) {
	long := strings.Repeat("a", 200)
	// The writes follow a map's order: several rounds meet the good type first.
	for range 8 {
		r, dir := newDemo(t)
		err := r.SaveTopology(t.Context(), "demo", schema.Topology{
			Types: []schema.NodeType{boxType("box"), boxType(long)},
			Nodes: []schema.Node{{Name: "a", Type: "box"}, {Name: "b", Type: long}},
		})
		if !errors.Is(err, scenario.ErrInvalidContent) {
			t.Fatalf("SaveTopology = %v, want ErrInvalidContent", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "src", "nodes", "box.yaml")); !os.IsNotExist(err) {
			t.Fatalf("a refused save wrote a type: %v", err)
		}
	}
}

// secretNodes returns a topology of image nodes, each holding one secret, from
// pairs of a node's name and its secret.
func secretNodes(pairs ...[2]string) schema.Topology {
	var t schema.Topology
	for _, p := range pairs {
		t.Nodes = append(t.Nodes, schema.Node{ID: p[0], Name: p[0], Image: &schema.ImageSource{Ref: "box:1"}, Env: []string{"DB_PASSWORD=" + p[1]}})
	}
	return t
}

// TestAFailedSaveKeepsEverySecret checks a save that cannot write the
// descriptor leaves each node of the one on disk its own secret, and that the
// save that succeeds keeps its own secrets alone.
func TestAFailedSaveKeepsEverySecret(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	for name, tc := range map[string]struct{ old, sent schema.Topology }{
		"a changed secret":     {secretNodes([2]string{"a", "old"}), secretNodes([2]string{"a", "new"})},
		"two names swapped":    {secretNodes([2]string{"a", "one"}, [2]string{"b", "two"}), secretNodes([2]string{"b", "one"}, [2]string{"a", "two"})},
		"a renamed node":       {secretNodes([2]string{"a", "old"}), secretNodes([2]string{"b", "old"})},
		"the first secret set": {secretNodes(), secretNodes([2]string{"a", "new"})},
	} {
		t.Run(name, func(t *testing.T) {
			r, dir := newDemo(t)
			if err := r.SaveTopology(t.Context(), "demo", tc.old); err != nil {
				t.Fatal(err)
			}
			before, err := readSecretStore(dir)
			if err != nil || len(before) != len(tc.old.Nodes) {
				t.Fatalf("store = %v, %v, want a secret for each node", before, err)
			}
			restore := chmodRestore(t, filepath.Join(dir, "src"), 0o500)
			err = r.SaveTopology(t.Context(), "demo", tc.sent)
			restore()
			if err == nil {
				t.Fatal("a save into a read-only source succeeded")
			}
			if after, err := readSecretStore(dir); err != nil || !maps.Equal(after, before) {
				t.Errorf("store after a failed save = %v, %v, want %v", after, err, before)
			}
			assertSecrets(t, r, tc.old)
			if err := r.SaveTopology(t.Context(), "demo", tc.sent); err != nil {
				t.Fatal(err)
			}
			if store, err := readSecretStore(dir); err != nil || len(store) != len(tc.sent.Nodes) {
				t.Errorf("store = %v, %v, want the current secrets alone", store, err)
			}
			assertSecrets(t, r, tc.sent)
		})
	}
}

// assertSecrets fails unless scenario demo loads with each node of want holding
// its own environment.
func assertSecrets(t *testing.T, r *Repository, want schema.Topology) {
	t.Helper()
	sc, err := r.Load(t.Context(), "demo")
	if err != nil || len(sc.Nodes) != len(want.Nodes) {
		t.Fatalf("Load = %+v, %v, want %d nodes", sc, err, len(want.Nodes))
	}
	for i, n := range want.Nodes {
		if got := sc.Nodes[i]; got.Name != n.Name || !slices.Equal(got.Env, n.Env) {
			t.Errorf("node %q holds %v, want %q with %v", got.Name, got.Env, n.Name, n.Env)
		}
	}
}
