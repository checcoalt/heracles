package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	"vcs.recovery_dir":                true,
	"github.app_slug":                 true,
	"ui.scenario_list_retry_backoff":  true,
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
	keys, _, err := canonicalKeys(canonical, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		t.Run(k.String(), func(t *testing.T) {
			doc := withoutKey(t, string(data), k)
			_, err := Parse([]byte(doc))
			if optionalKeys[k.String()] {
				if err != nil {
					t.Fatalf("Parse without optional %s: %v", k, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), k.String()) {
				t.Fatalf("Parse without %s = %v, want an error naming it", k, err)
			}
		})
	}
}
