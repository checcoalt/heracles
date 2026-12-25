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

// TestPutTopologyKeepsWhatTheNodeEmptied checks, over the wire and the real
// storage, a node placed from a type and saved with its published ports
// removed: the ports stay removed, and everything else is still inherited.
func TestPutTopologyKeepsWhatTheNodeEmptied(t *testing.T) {
	cfg := servicesConfig(t)
	if err := os.Mkdir(filepath.Join(cfg.Paths.NodeTypesDir, "endpoints"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.Paths.NodeTypesDir, "endpoints", "linux.yaml"), []byte(wireLinuxType), 0o600); err != nil {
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

	got, err := client.GetScenario(t.Context(), connect.NewRequest(&heraclesv1.GetScenarioRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("GetScenario: %v", err)
	}
	types, err := client.ListNodeTypes(t.Context(), connect.NewRequest(&heraclesv1.ListNodeTypesRequest{}))
	if err != nil {
		t.Fatalf("ListNodeTypes: %v", err)
	}
	var linux *heraclesv1.NodeType
	for _, nt := range types.Msg.GetTypes() {
		if nt.GetId() == "linux" {
			linux = nt
		}
	}
	if len(linux.GetNode().GetPublishedPorts()) != 1 {
		t.Fatalf("the linux type = %+v, want its published port", linux)
	}
	box := &heraclesv1.Node{Name: "box", Type: "linux", Runtime: linux.GetNode().GetRuntime(), Configured: []string{"published_ports"}}
	put := &heraclesv1.PutTopologyRequest{
		ScenarioId:       "demo",
		Topology:         &heraclesv1.Topology{Types: []*heraclesv1.NodeType{linux}, Nodes: []*heraclesv1.Node{box}},
		ExpectedRevision: got.Msg.GetRevision(),
	}
	if _, err := client.PutTopology(t.Context(), connect.NewRequest(put)); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}

	written, err := os.ReadFile(filepath.Join(src, "scenario.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(written), "published_ports: []") || strings.Contains(string(written), "env:") {
		t.Fatalf("scenario.yaml =\n%s\nwant the emptied ports and no default", written)
	}
	got, err = client.GetScenario(t.Context(), connect.NewRequest(&heraclesv1.GetScenarioRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("GetScenario after put: %v", err)
	}
	n := got.Msg.GetScenario().GetTopology().GetNodes()[0]
	if !slices.Equal(n.GetCmd(), []string{"sleep", "infinity"}) || !slices.Equal(n.GetEnv(), []string{"A=1"}) ||
		len(n.GetBinds()) != 1 || len(n.GetPublishedPorts()) != 0 || n.GetUrl() != "http://localhost:3000" {
		t.Fatalf("node = cmd %v env %v binds %v ports %v url %q, want the type's values without its port",
			n.GetCmd(), n.GetEnv(), n.GetBinds(), n.GetPublishedPorts(), n.GetUrl())
	}
}
