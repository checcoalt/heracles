package deployment

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"heracles/backend/schema"
)

// TestBackboneRuntimeFixture exports production creation settings for the
// root-only FRR fixture, so ARP/forwarding policy cannot drift from Deploy.
func TestBackboneRuntimeFixture(t *testing.T) {
	dir := os.Getenv("HERACLES_BACKBONE_RENDER_DIR")
	if dir == "" {
		t.Skip("opt-in backbone runtime fixture")
	}
	profiles := map[string]any{}
	for name, runtime := range map[string]schema.Runtime{"network": schema.RuntimeNetwork, "endpoint": schema.RuntimeImage} {
		profile := runtimeProfiles[runtime]
		profiles[name] = map[string]any{"caps": profile.caps, "sysctls": profile.sysctls}
	}
	data, err := json.MarshalIndent(profiles, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "runtime-profiles.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}
