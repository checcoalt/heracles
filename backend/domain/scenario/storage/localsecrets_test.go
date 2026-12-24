package storage

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"heracles/backend/domain/scenario/scenariotest"
	"heracles/backend/schema"
)

// secretTopology returns actorTopology with secret-looking and public env
// entries on its actor.
func secretTopology() schema.Topology {
	t := actorTopology()
	t.Nodes[0].Env = []string{"TOKEN=t0k", "MODE=fast"}
	return t
}

// readDescriptorFile returns scenario "demo"'s src/scenario.yaml under root.
func readDescriptorFile(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "demo", "src", "scenario.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// actorTopology returns a topology with one actor whose chain holds an
// exported key, a key kept local and a keyless provider.
func actorTopology() schema.Topology {
	return schema.Topology{Nodes: []schema.Node{{
		Name:    "agent",
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "agent:latest"},
		Actor:   true,
		ModelProviders: []schema.ModelProvider{
			{Name: "shared", BaseURL: "https://api.example.com/v1", Model: "big", APIKey: "exported-key", ExportKey: true},
			{Name: "private", BaseURL: "https://api.other.com/v1", Model: "mid", APIKey: "local-key"},
			{Name: "ollama", BaseURL: "http://localhost:11434/v1", Model: "small"},
		},
	}}}
}

// TestSaveTopologyKeepsSecretsOutOfTheSource checks every secret but an
// exported provider key leaves src/ as the placeholder, is stored
// owner-only in the local metadata, and comes back on Load and LoadSnapshot.
func TestSaveTopologyKeepsSecretsOutOfTheSource(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())
	topology := secretTopology()

	if err := r.SaveTopology(t.Context(), "demo", scenariotest.Typed(topology)); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}
	if !reflect.DeepEqual(topology, secretTopology()) {
		t.Fatal("SaveTopology changed the caller's topology")
	}
	descriptor := readDescriptorFile(t, root)
	for _, secret := range []string{"local-key", "t0k"} {
		if strings.Contains(descriptor, secret) {
			t.Errorf("descriptor holds %q:\n%s", secret, descriptor)
		}
	}
	for _, public := range []string{"exported-key", "MODE=fast", "TOKEN=" + schema.RedactedSecret} {
		if !strings.Contains(descriptor, public) {
			t.Errorf("descriptor lacks %q:\n%s", public, descriptor)
		}
	}
	info, err := os.Stat(filepath.Join(root, "demo", secretsRel))
	if err != nil {
		t.Fatalf("stat secret store: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("secret store mode = %v, want 0600", info.Mode().Perm())
	}

	want := secretTopology().Nodes[0]
	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := sc.Nodes[0]; !reflect.DeepEqual(got.ModelProviders, want.ModelProviders) || !reflect.DeepEqual(got.Env, want.Env) {
		t.Fatalf("Load = providers %+v env %v, want %+v %v", got.ModelProviders, got.Env, want.ModelProviders, want.Env)
	}
	snap, err := r.CreateSnapshot(t.Context(), "demo", mustObserve(t, r, "demo"))
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	defer func() { _ = snap.Remove(t.Context()) }()
	if sc, err = r.LoadSnapshot(t.Context(), snap); err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	if got := sc.Nodes[0]; !reflect.DeepEqual(got.ModelProviders, want.ModelProviders) || !reflect.DeepEqual(got.Env, want.Env) {
		t.Fatalf("LoadSnapshot = providers %+v env %v, want %+v %v", got.ModelProviders, got.Env, want.ModelProviders, want.Env)
	}
}

// TestSaveTopologyDropsStaleSecrets checks a save without any secret
// removes the store, so a secret cleared or exported in the GUI does not
// linger.
func TestSaveTopologyDropsStaleSecrets(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())
	if err := r.SaveTopology(t.Context(), "demo", scenariotest.Typed(secretTopology())); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}
	topology := actorTopology()
	topology.Nodes[0].ModelProviders[1].ExportKey = true
	if err := r.SaveTopology(t.Context(), "demo", scenariotest.Typed(topology)); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "demo", secretsRel)); !os.IsNotExist(err) {
		t.Fatalf("stat secret store = %v, want it removed", err)
	}
}

// TestSaveTopologyKeepsSecretConfigKeysOut checks a binding config key the
// protocol library marks secret leaves the source, and another one stays.
func TestSaveTopologyKeepsSecretConfigKeysOut(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), WithProtocols(mqttLibrary))
	topology := brokerTopology(map[string]string{"users": "op:cfg-pw", "port": "1883"})

	if err := r.SaveTopology(t.Context(), "demo", scenariotest.Typed(topology)); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}
	descriptor := readDescriptorFile(t, root)
	if strings.Contains(descriptor, "cfg-pw") || !strings.Contains(descriptor, "1883") {
		t.Fatalf("descriptor = %s, want the users out and the port in", descriptor)
	}
	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := sc.Nodes[0].Protocols[0].Config["users"]; got != "op:cfg-pw" {
		t.Fatalf("Load users = %q, want them back", got)
	}
}

// brokerTopology is one controller serving MQTT with config.
func brokerTopology(config map[string]string) schema.Topology {
	return schema.Topology{Nodes: []schema.Node{{
		Name:       "broker",
		Runtime:    schema.RuntimeController,
		Controller: &schema.Controller{Script: "files/c.py", Step: 10 * time.Millisecond},
		Protocols:  []schema.ProtocolBinding{{Protocol: "mqtt", Role: "broker", Config: config}},
	}}}
}

// mqttLibrary is a protocol library of one broker with a secret user list
// and a required port.
func mqttLibrary(context.Context) ([]schema.ProtocolType, error) {
	return []schema.ProtocolType{{
		ID:    "mqtt",
		Roles: []schema.ProtocolRole{{ID: "broker"}},
		Config: []schema.FieldSpec{
			{Key: "users", Kind: schema.FieldKindString, Secret: true},
			{Key: "port", Kind: schema.FieldKindInteger, Required: true},
		},
	}}, nil
}

// TestSaveTopologyChecksBindings checks a save refuses a binding setting its
// protocol's descriptor does not allow, leaving the source as it was, and
// takes one still missing a required setting.
func TestSaveTopologyChecksBindings(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), WithProtocols(mqttLibrary))
	save := func(config map[string]string) error {
		return r.SaveTopology(t.Context(), "demo", scenariotest.Typed(brokerTopology(config)))
	}
	before := readDescriptorFile(t, root)
	if err := save(map[string]string{"port": "abc"}); err == nil || !strings.Contains(err.Error(), "port") {
		t.Fatalf("SaveTopology = %v, want the port refused", err)
	}
	if after := readDescriptorFile(t, root); after != before {
		t.Fatalf("a refused save wrote %s", after)
	}
	if err := save(nil); err != nil {
		t.Fatalf("SaveTopology without the port = %v, want an unfinished binding saved", err)
	}
}

// TestLoadLeavesUnheldSecretsAsPlaceholders checks a source whose secrets
// this host never stored, such as an imported one, loads with the
// placeholder, which deploy then refuses.
func TestLoadLeavesUnheldSecretsAsPlaceholders(t *testing.T) {
	root := t.TempDir()
	writeDescriptor(t, root, "demo", "id: demo\nnodes:\n  - {name: n, runtime: image, image: {ref: \"alpine:3.20\"}, env: [\"TOKEN="+schema.RedactedSecret+"\"]}\n")
	r := NewRepository(root, t.TempDir(), t.TempDir())
	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if want := []string{"TOKEN=" + schema.RedactedSecret}; !reflect.DeepEqual(sc.Nodes[0].Env, want) {
		t.Fatalf("env = %v, want %v", sc.Nodes[0].Env, want)
	}
}

// TestLoadValidatesFilledSecrets checks a stored secret is validated once
// filled in, so a store edited by hand cannot inject what a save refuses.
func TestLoadValidatesFilledSecrets(t *testing.T) {
	root := t.TempDir()
	writeDescriptor(t, root, "demo", `id: demo
nodes:
  - name: fw
    runtime: network
    image: {packages: {apt: [wireguard-tools]}}
    network_device:
      vpn: {listen_port: 51820, address: 10.9.0.1/24, private_key: "`+schema.RedactedSecret+`"}
`)
	writeStoreFile(t, root, `{"scenario.yaml": {"Nodes[Name=fw].NetworkDevice.VPN.PrivateKey": "k\nEOF\ntouch /pwned"}}`)
	r := NewRepository(root, t.TempDir(), t.TempDir())
	if _, err := r.Load(t.Context(), "demo"); err == nil || !strings.Contains(err.Error(), "stored secrets") {
		t.Fatalf("Load = %v, want the filled key refused", err)
	}
}

// TestLoadRejectsACorruptSecretStore checks a store that does not decode
// fails the load instead of deploying without its secrets.
func TestLoadRejectsACorruptSecretStore(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	writeStoreFile(t, root, "{")
	r := NewRepository(root, t.TempDir(), t.TempDir())
	if _, err := r.Load(t.Context(), "demo"); err == nil || !strings.Contains(err.Error(), secretsRel) {
		t.Fatalf("Load = %v, want a decode error naming the store", err)
	}
}

// writeDescriptor writes body as scenario id's src/scenario.yaml under root,
// every untyped node given the fixture type that src/nodes/ holds.
func writeDescriptor(t *testing.T, root, id, body string) {
	t.Helper()
	dir := filepath.Join(root, id, "src")
	scenariotest.WriteTypes(t, filepath.Join(dir, "nodes"))
	if err := os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte(scenariotest.TypedYAML(body)), 0o600); err != nil {
		t.Fatal(err)
	}
}

// writeStoreFile writes body as scenario "demo"'s secret store under root.
func writeStoreFile(t *testing.T, root, body string) {
	t.Helper()
	path := filepath.Join(root, "demo", secretsRel)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
