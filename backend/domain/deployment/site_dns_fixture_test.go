package deployment

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/domain/scenario/storage"
	"heracles/backend/schema"
)

// Exports real deploy artifacts for the opt-in DNS/MQTT runtime fixture.
func TestSiteDNSDeploymentFixture(t *testing.T) {
	dir := os.Getenv("HERACLES_DNS_RENDER_DIR")
	if dir == "" {
		t.Skip("opt-in site DNS deployment fixture")
	}
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	repo := storage.NewRepository(root+"/scenarios", root+"/nodes", root+"/custom-nodes", nil)
	sc, err := repo.LoadScenarioDir(t.Context(), root+"/scenarios/heracles-testbed", "heracles-testbed")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil, "site-dns-fixture", ManagerConfig{Framework: map[FrameworkImageKey]FrameworkImage{FrameworkFRR: {Ref: "heracles/frr:latest"}, FrameworkRunner: {Ref: "heracles/node-runner:latest"}}})
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	profiles := map[string]any{}
	for name, r := range map[string]schema.Runtime{"network": schema.RuntimeNetwork, "endpoint": schema.RuntimeImage, "dns": schema.RuntimeDNS} {
		p := runtimeProfiles[r]
		profiles[name] = map[string]any{"caps": p.caps, "sysctls": p.sysctls}
	}
	data, err := json.MarshalIndent(profiles, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	write("runtime-profiles.json", data)
	for _, node := range sc.Nodes {
		if node.Name == "site-dns" {
			st, err := stageDNSScript(t.Context(), m, node, sc.Nodes, sc.Links, sc.Buses, Layout{SpecDir: dir})
			if err != nil {
				t.Fatal(err)
			}
			if len(st.Binds) != 1 {
				t.Fatal("DNS script missing")
			}
		}
		if node.Name == "site-dns" || node.Name == "site-mqtt-broker" || node.Name == "eng-workstation" || node.Name == "vendor-proxy" || node.Name == "dam-edge-fw" || node.Name == "dispatch-fw" || node.Name == "isp-a" || node.Name == "isp-b" || node.Name == "internet" {
			_, build, err := m.imagePlan(node)
			if err != nil || build == nil {
				t.Fatalf("image plan for %s: %v", node.Name, err)
			}
			write(node.Name+".Dockerfile", []byte(build.Dockerfile))
		}
		if node.Resolver != "" {
			bind, err := m.resolverBind(t.Context(), node, sc.Nodes, dir)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(strings.SplitN(bind, ":", 2)[0])
			if err != nil || string(data) != "nameserver 10.31.0.53\n" {
				t.Fatalf("resolver for %s: %q, %v", node.Name, data, err)
			}
		}
	}
}
