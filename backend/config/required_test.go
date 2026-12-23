package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
)

// optionalKeys are the canonical keys a configuration may leave out: a
// switch whose zero value is off, a list or path whose absence means
// "none", or a key whose section is disabled in the canonical file.
var optionalKeys = map[string]bool{
	// Switches whose zero value is off.
	"deployment.pull_always":       true,
	"github.enabled":               true,
	"github.use_environment_proxy": true,
	"logging.color":                true,
	"observer.model_proxy.enabled": true,
	// Lists, paths and names whose absence means none or a default.
	"paths.frontend_dist_dir":         true,
	"api.cors_origin":                 true,
	"api.allowed_origins":             true,
	"deployment.openplc_dockerfile":   true,
	"deployment.bind_mount_allowlist": true,
	"vcs.local_repository_roots":      true,
	"vcs.author_name":                 true,
	"vcs.author_email":                true,
	"github.app_slug":                 true,
	"observer.actor_workspace":        true,
	// Required only once a port or device is declared; the canonical
	// file declares none (TestParseHardwareInvalid covers them).
	"hardware.image":             true,
	"hardware.idle_cmd":          true,
	"hardware.handshake_timeout": true,
	// Required only while the proxy is enabled; the canonical file
	// disables it (TestParseModelProxyInvalid covers them).
	"observer.model_proxy.listen":              true,
	"observer.model_proxy.read_header_timeout": true,
	"observer.model_proxy.read_timeout":        true,
	"observer.model_proxy.idle_timeout":        true,
	"observer.model_proxy.allowed_paths":       true,
	"observer.model_proxy.failover_errors":     true,
	"observer.model_proxy.max_request_bytes":   true,
	"observer.model_proxy.watch_buffer_events": true,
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
	if _, err := Parse(data); err != nil {
		t.Fatalf("Parse(canonical): %v", err)
	}
	for _, k := range keysOf(t, data) {
		t.Run(k, func(t *testing.T) {
			_, err := Parse(withoutKey(t, data, k))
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

// TestLoadOverDefaults checks a file over defaults: what it sets wins, an
// empty list included, what it lacks keeps its default, the user's own
// inventories never come from the defaults, and the file is left as it is.
func TestLoadOverDefaults(t *testing.T) {
	defaults := canonicalConfig(t)
	defaults.Hardware.Ports = map[string]string{"theirs": "eth9"}
	defaults.Hardware.Devices = map[string]string{"theirs": "/dev/ttyACM9"}
	defaults.Deployment.BuildArgs.FRR = map[string]string{"FRR_VERSION": "theirs"}
	const text = `
[deployment]
stop_timeout = "9s"
[deployment.build_args.runner]
PYTHON = "mine"
[diagnostics]
wireless_binaries = ["iw"]
[vcs]
local_repository_roots = []
[hardware.ports]
mine = "eth1"
[ui]
toast_duration = "4s"
`
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadOver(path, *defaults)
	if err != nil {
		t.Fatalf("LoadOver: %v", err)
	}
	want := *canonicalConfig(t)
	want.Deployment.StopTimeout = 9 * time.Second
	want.Deployment.BuildArgs = BuildArgs{Runner: map[string]string{"PYTHON": "mine"}}
	want.Diagnostics.WirelessBinaries = []string{"iw"}
	want.VCS.LocalRepositoryRoots = []string{}
	want.Hardware.Ports, want.Hardware.Devices = map[string]string{"mine": "eth1"}, nil
	if !reflect.DeepEqual(*cfg, want) {
		t.Fatalf("LoadOver = %+v\nwant %+v", *cfg, want)
	}
	if now, err := os.ReadFile(path); err != nil || string(now) != text {
		t.Fatalf("the file changed: %v", err)
	}
	// Alone, the same file is not a configuration
	if _, err := Load(path); err == nil {
		t.Fatal("Load accepted an incomplete file")
	}
}
