package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
)

// wireLinuxType is a node type setting the lists and the url a placed node
// inherits.
const wireLinuxType = "runtime: image\nimage: debian:12.15-slim\ncmd: [sleep, infinity]\nenv: [A=1]\n" +
	"binds: [\"data:/data:ro\"]\npublished_ports: [\"8080:80\"]\nurl: http://localhost:3000\n"

// TestPutTopologyNodeWithoutListsOrURLInheritsTheType checks, over the wire and
// the real storage, that a typed node sent without cmd, env, binds or
// published ports or url (a field without presence: empty means unset)
// is saved without those keys and reads back with the type's values. An
// explicit `cmd: []` would override the type's and the container would run
// the image's default shell, which exits at once.
func TestPutTopologyNodeWithoutListsOrURLInheritsTheType(t *testing.T) {
	cfg := servicesConfig(t)
	if err := os.WriteFile(filepath.Join(cfg.Paths.NodeTypesDir, "linux.yaml"), []byte(wireLinuxType), 0o600); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(cfg.Paths.ScenariosDir, "demo", "src")
	if err := os.MkdirAll(src, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "scenario.yaml"), []byte("id: demo\nnodes: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(testServerHandler(t, cfg, disabledGitHub(t), nil))
	t.Cleanup(srv.Close)
	client := heraclesv1connect.NewManagementServiceClient(srv.Client(), srv.URL)

	got, err := client.GetTopology(t.Context(), connect.NewRequest(&heraclesv1.GetTopologyRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("GetTopology: %v", err)
	}
	box := &heraclesv1.Node{
		Name: "box", Type: "linux", Runtime: heraclesv1.Runtime_RUNTIME_IMAGE,
		Interfaces: []*heraclesv1.Interface{{Name: "eth0"}},
	}
	put := &heraclesv1.PutTopologyRequest{
		ScenarioId:       "demo",
		Topology:         &heraclesv1.Topology{Nodes: []*heraclesv1.Node{box}},
		ExpectedRevision: got.Msg.GetRevision(),
	}
	if _, err := client.PutTopology(t.Context(), connect.NewRequest(put)); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}

	written, err := os.ReadFile(filepath.Join(src, "scenario.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"cmd:", "env:", "binds:", "published_ports:", "url:"} {
		if strings.Contains(string(written), key) {
			t.Fatalf("scenario.yaml writes %q for a field the node left unset:\n%s", key, written)
		}
	}
	got, err = client.GetTopology(t.Context(), connect.NewRequest(&heraclesv1.GetTopologyRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("GetTopology after put: %v", err)
	}
	n := got.Msg.GetNodes()[0]
	if !slices.Equal(n.GetCmd(), []string{"sleep", "infinity"}) || !slices.Equal(n.GetEnv(), []string{"A=1"}) ||
		len(n.GetBinds()) != 1 || len(n.GetPublishedPorts()) != 1 || n.GetUrl() != "http://localhost:3000" {
		t.Fatalf("node = cmd %v env %v binds %v ports %v url %q, want the type's values",
			n.GetCmd(), n.GetEnv(), n.GetBinds(), n.GetPublishedPorts(), n.GetUrl())
	}
}
