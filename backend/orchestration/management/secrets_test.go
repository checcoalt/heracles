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

// nodeNamed returns the node of topo named name.
func nodeNamed(t *testing.T, topo schema.Topology, name string) schema.Node {
	t.Helper()
	i := slices.IndexFunc(topo.Nodes, func(n schema.Node) bool { return n.Name == name })
	if i < 0 {
		t.Fatalf("no node %q in %+v", name, topo.Nodes)
	}
	return topo.Nodes[i]
}

// TestPutTopologyKeepsSecretsOutOfTheSource checks a topology read and written
// back keeps every stored secret, a new value replaces one, and none reaches
// the descriptor.
func TestPutTopologyKeepsSecretsOutOfTheSource(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes:\n  - {name: a, runtime: image, image: {ref: alpine:3.20}, env: [TOKEN=stored, MODE=x]}\n  - {name: b, runtime: image, image: {ref: alpine:3.20}, env: [TOKEN=old]}\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()
	next, rev, err := o.GetTopology(ctx, "demo")
	if err != nil {
		t.Fatalf("GetTopology: %v", err)
	}

	next.Nodes[1].Env = []string{"TOKEN=new"}
	if _, err := o.PutTopology(ctx, "demo", rev, scenariotest.Typed(next)); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}

	saved, _, err := o.GetTopology(ctx, "demo")
	if err != nil {
		t.Fatalf("GetTopology after put: %v", err)
	}
	for name, want := range map[string][]string{"a": {"TOKEN=stored", "MODE=x"}, "b": {"TOKEN=new"}} {
		if got := nodeNamed(t, saved, name).Env; !slices.Equal(got, want) {
			t.Errorf("node %s env = %v, want %v", name, got, want)
		}
	}
	data, err := os.ReadFile(filepath.Join(scenarios, "demo", "src", "scenario.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"stored", "TOKEN=new"} {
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
	writeScenario(t, scenarios, "id: demo\nnodes:\n  - {name: a, runtime: controller, controller: {script: c.py, step: 10ms}}\n")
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

// TestSecretsFollowTheirEntry checks a stored secret stays with what it
// belongs to when a client renames its node, its interface or its provider,
// or removes the binding before its own.
func TestSecretsFollowTheirEntry(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, `id: demo
nodes:
  - id: x
    name: a
    runtime: controller
    controller: {script: c.py, step: 10ms}
    env: [TOKEN=t0k]
    interfaces:
      - {name: wlan0, radio: {role: ap, ssid: lab, frequency_mhz: 2437, security: {mode: wpa2-psk, passphrase: passphr4se}}}
    protocols:
      - {protocol: mqtt, role: client, config: {username: op, password: first}}
      - {protocol: mqtt, role: client, config: {username: op, password: second}}
  - id: y
    name: agent
    runtime: image
    image: {ref: alpine:3.20}
    actor: true
    model_providers: [{name: openai, base_url: "https://api.example.invalid/v1", model: m, api_key: k3y}]
`)
	cfg := testMgmtConfig(scenarios, t.TempDir(), t.TempDir())
	cfg.Paths.ProtocolTypesDir = filepath.Join("..", "..", "..", "protocols")
	o := newLibrary(t, cfg, dummyRunningChecker{})
	topo, rev, err := o.GetTopology(t.Context(), "demo")
	if err != nil {
		t.Fatalf("GetTopology: %v", err)
	}
	n, agent := &topo.Nodes[0], &topo.Nodes[1]
	n.Name, n.Interfaces[0].Name = "b", "wlan1"
	agent.Name, agent.ModelProviders[0].Name = "red", "main"
	n.Protocols = n.Protocols[1:]
	if _, err := o.PutTopology(t.Context(), "demo", rev, scenariotest.Typed(topo)); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}

	saved, _, err := o.GetTopology(t.Context(), "demo")
	if err != nil {
		t.Fatalf("GetTopology after put: %v", err)
	}
	got, actor := nodeNamed(t, saved, "b"), nodeNamed(t, saved, "red")
	values := []string{got.Env[0], actor.ModelProviders[0].APIKey, got.Interfaces[0].Radio.Security.Passphrase, got.Protocols[0].Config["password"]}
	if want := []string{"TOKEN=t0k", "k3y", "passphr4se", "second"}; !slices.Equal(values, want) {
		t.Fatalf("secrets after the edit = %v, want %v", values, want)
	}
	data, err := os.ReadFile(filepath.Join(scenarios, "demo", "src", "scenario.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"t0k", "k3y", "passphr4se", "second"} {
		if strings.Contains(string(data), secret) {
			t.Errorf("the descriptor holds the secret %q:\n%s", secret, data)
		}
	}
}
