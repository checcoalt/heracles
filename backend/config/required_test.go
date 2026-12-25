package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// optionalKeys are the canonical keys a configuration may leave out: a
// switch whose zero value is off, or a list or path whose absence means
// "none".
var optionalKeys = map[string]bool{
	// Switches whose zero value is off.
	"deployment.pull_always":       true,
	"github.enabled":               true,
	"github.use_environment_proxy": true,
	"logging.color":                true,
	"observer.model_proxy.enabled": true,
	// Lists, paths and names whose absence means none or a default.
	"paths.frontend_dist_dir":              true,
	"api.allowed_origins":                  true,
	"deployment.images.runner.dockerfile":  true,
	"deployment.images.qemu.dockerfile":    true,
	"deployment.images.frr.dockerfile":     true,
	"deployment.images.openplc.dockerfile": true,
	"deployment.bind_mount_allowlist":      true,
	"vcs.local_repository_roots":           true,
	"vcs.author_name":                      true,
	"vcs.author_email":                     true,
	"github.app_slug":                      true,
	"observer.actor_workspace":             true,
}

// TestParseRequiresEveryKey removes each key of the canonical config.toml
// in turn and checks Parse refuses the result naming that key, unless the
// key is optional.
func TestParseRequiresEveryKey(t *testing.T) {
	canonical := filepath.Join("..", "..", "config.toml")
	data, err := os.ReadFile(canonical)
	if err != nil {
		t.Fatal(err)
	}
	if err := decode(data, &AppConfig{}); err != nil {
		t.Fatalf("Parse(canonical): %v", err)
	}
	for _, k := range keysOf(t, data) {
		t.Run(k, func(t *testing.T) {
			err := decode(withoutKey(t, data, k), &AppConfig{})
			if optionalKeys[k] {
				if err != nil {
					t.Fatalf("Parse without optional %s: %v", k, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), k) {
				t.Fatalf("Parse without %s = %v, want an error naming it", k, err)
			}
		})
	}
}

// keysOf returns the dotted path of every value of the TOML document data,
// tables excluded.
func keysOf(t *testing.T, data []byte) []string {
	t.Helper()
	var doc map[string]any
	md, err := toml.Decode(string(data), &doc)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, k := range md.Keys() {
		if md.Type(k...) != "Hash" {
			keys = append(keys, k.String())
		}
	}
	return keys
}

// withoutKey returns the TOML document data without the value at the dotted
// path key.
func withoutKey(t *testing.T, data []byte, key string) []byte {
	t.Helper()
	var doc map[string]any
	if err := toml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	table, parts := doc, strings.Split(key, ".")
	for _, part := range parts[:len(parts)-1] {
		table = table[part].(map[string]any)
	}
	delete(table, parts[len(parts)-1])
	out, err := toml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
