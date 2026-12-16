package storage

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"heracles/backend/domain/scenario/scenariotest"
	"heracles/backend/schema"
)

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

// TestLoadMigratesLegacySecrets checks a scenario from before the secret
// store, its secrets in the descriptor and its provider keys in
// model-keys.json, loads whole, and its first save moves every secret to
// the store and drops the old file.
func TestLoadMigratesLegacySecrets(t *testing.T) {
	root := t.TempDir()
	writeDescriptor(t, root, "demo", `id: demo
nodes:
  - name: agent
    runtime: image
    image: {ref: "agent:latest"}
    actor: true
    env: ["TOKEN=t0k"]
    model_providers:
      - {name: shared, base_url: "https://api.example.com/v1", model: big, api_key: exported-key, export_key: true}
      - {name: private, base_url: "https://api.other.com/v1", model: mid}
      - {name: ollama, base_url: "http://localhost:11434/v1", model: small}
`)
	legacy := filepath.Join(root, "demo", modelKeysRel)
	if err := os.MkdirAll(filepath.Dir(legacy), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte(`{"agent":{"private":"local-key"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewRepository(root, t.TempDir(), t.TempDir())
	want := actorTopology().Nodes[0].ModelProviders

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := sc.Nodes[0]; !reflect.DeepEqual(got.ModelProviders, want) || !reflect.DeepEqual(got.Env, []string{"TOKEN=t0k"}) {
		t.Fatalf("Load = providers %+v env %v, want %+v and the token", got.ModelProviders, got.Env, want)
	}
	if err := r.SaveTopology(t.Context(), "demo", scenariotest.Typed(sc.Topology())); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}
	if descriptor := readDescriptorFile(t, root); strings.Contains(descriptor, "t0k") || strings.Contains(descriptor, "local-key") {
		t.Fatalf("descriptor after the first save = %s, want no secret", descriptor)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("stat legacy key store = %v, want it removed", err)
	}
	if sc, err = r.Load(t.Context(), "demo"); err != nil {
		t.Fatalf("Load after the save: %v", err)
	}
	if got := sc.Nodes[0]; !reflect.DeepEqual(got.ModelProviders, want) || !reflect.DeepEqual(got.Env, []string{"TOKEN=t0k"}) {
		t.Fatalf("Load after the save = providers %+v env %v", got.ModelProviders, got.Env)
	}
}

// TestReadModelKeysRejectsACorruptStore checks a legacy store that does not
// decode fails the load instead of deploying actors without their keys.
func TestReadModelKeysRejectsACorruptStore(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())
	path := filepath.Join(root, "demo", modelKeysRel)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Load(t.Context(), "demo"); err == nil {
		t.Fatal("Load with a corrupt key store succeeded")
	}
}
