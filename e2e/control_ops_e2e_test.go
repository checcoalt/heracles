//go:build e2e

// This file covers ControlService's operational surface: Docker resources,
// logs, the deploy log and the configuration.
package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// TestControlListDockerResourcesIncludesDeployedContainer checks a deployed
// node's container is listed running, as Heracles' and as this instance's,
// with a home id, and so is the scenario's network.
func TestControlListDockerResourcesIncludesDeployedContainer(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-ops-docker"
	createAndDeploy(t, srv, id)

	c := boxContainer(t, srv, id)
	if !c.GetIsHeracles() || c.GetState() != "running" || c.GetHomeId() == "" {
		t.Errorf("container = %+v, want is_heracles, running and a home id", c)
	}
	if n := scenarioNetwork(t, srv, id); n.GetHomeId() != c.GetHomeId() {
		t.Errorf("network = %+v, want the container's home id %q", n, c.GetHomeId())
	}
}

// scenarioNetwork returns this instance's network of scenario id, failing t
// when ListDockerResources lists none.
func scenarioNetwork(t *testing.T, srv *harness.Server, id string) *heraclesv1.DockerNetworkInfo {
	t.Helper()
	networks := dockerResources(t, srv).GetNetworks()
	for _, n := range networks {
		if n.GetThisHome() && n.GetScenarioId() == id {
			return n
		}
	}
	t.Fatalf("ListDockerResources: no network of this home for scenario %q among %d", id, len(networks))
	return nil
}

// TestControlPruneDockerLeavesRunningScenarioAlone checks a prune of
// containers and networks keeps a running scenario's container and network.
// A prune reaches the whole Docker host, every home's resources included, so
// it runs only with HERACLES_E2E_HOST_PRUNE=1.
func TestControlPruneDockerLeavesRunningScenarioAlone(t *testing.T) {
	if os.Getenv("HERACLES_E2E_HOST_PRUNE") != "1" {
		t.Skip("prunes every stopped container and unused network of the Docker host; set HERACLES_E2E_HOST_PRUNE=1 to run it")
	}
	srv := harness.Start(t)
	const id, node = "e2e-ops-prune", boxNode
	createAndDeploy(t, srv, id)
	before := boxContainer(t, srv, id)
	network := scenarioNetwork(t, srv, id)

	for _, kind := range []heraclesv1.DockerResourceKind{
		heraclesv1.DockerResourceKind_DOCKER_RESOURCE_KIND_CONTAINERS,
		heraclesv1.DockerResourceKind_DOCKER_RESOURCE_KIND_NETWORKS,
	} {
		if _, err := srv.Control.PruneDocker(context.Background(), connect.NewRequest(&heraclesv1.PruneDockerRequest{Kind: kind})); err != nil {
			t.Fatalf("PruneDocker(%v): %v", kind, err)
		}
	}
	if s := status(t, srv, id); s.GetPhase() != "running" || nodeState(s, node) != "running" {
		t.Errorf("Status after the prune = %+v, want the scenario and node running", s)
	}
	if after := boxContainer(t, srv, id); after.GetId() != before.GetId() {
		t.Errorf("container after the prune = %s, want the same %s", after.GetId(), before.GetId())
	}
	if after := scenarioNetwork(t, srv, id); after.GetId() != network.GetId() {
		t.Errorf("network after the prune = %s, want the same %s", after.GetId(), network.GetId())
	}
}

// TestControlLogsStreamsContainerOutput checks a non-following Logs call
// returns what the node's container wrote to stdout.
func TestControlLogsStreamsContainerOutput(t *testing.T) {
	srv := harness.Start(t)
	const id, node = "e2e-ops-logs", boxNode
	box := alpineNode(node)
	box.Cmd = []string{"sh", "-c", "echo e2e-logs-marker; sleep infinity"}
	deployTopology(t, srv, id, &heraclesv1.Topology{Nodes: []*heraclesv1.Node{box}})

	// The container may not have flushed its first line when Deploy ends
	if !waitFor(10*time.Second, 200*time.Millisecond, func() bool {
		return strings.Contains(nodeLog(t, srv, id, node), "e2e-logs-marker")
	}) {
		t.Errorf("Logs never held the marker; log:\n%s", nodeLog(t, srv, id, node))
	}
}

// TestControlDownloadDeployLog checks a deployed scenario's deploy log
// downloads, non-empty, and that a scenario never deployed has none.
func TestControlDownloadDeployLog(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-ops-deploy-log"
	createAndDeploy(t, srv, id)

	stream, err := srv.Control.DownloadDeployLog(ctx, connect.NewRequest(&heraclesv1.DownloadDeployLogRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("DownloadDeployLog: %v", err)
	}
	var content []byte
	for stream.Receive() {
		content = append(content, stream.Msg().GetChunk()...)
	}
	if err := stream.Err(); err != nil || len(content) == 0 {
		t.Errorf("DownloadDeployLog = %d bytes, %v; want the deploy log", len(content), err)
	}

	const never = "e2e-ops-deploy-log-404"
	createScenario(t, srv, never)
	err = streamErr(srv.Control.DownloadDeployLog(ctx, connect.NewRequest(&heraclesv1.DownloadDeployLogRequest{ScenarioId: never})))
	requireCode(t, "DownloadDeployLog of a scenario never deployed", err, connect.CodeNotFound)
}

// TestControlGetConfigReflectsHarnessConfig checks GetConfig serves the
// configuration the harness wrote: the listener it allocated and its
// scenarios directory.
func TestControlGetConfigReflectsHarnessConfig(t *testing.T) {
	srv := harness.Start(t)
	resp, err := srv.Control.GetConfig(context.Background(), connect.NewRequest(&heraclesv1.GetConfigRequest{}))
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	cfg := resp.Msg.GetConfig()
	if want := strings.TrimPrefix(srv.BaseURL, "http://"); cfg.GetApi().GetAddress() != want {
		t.Errorf("api.address = %q, want %q", cfg.GetApi().GetAddress(), want)
	}
	if want := filepath.Join(filepath.Dir(srv.ConfigPath()), "scenarios"); cfg.GetPaths().GetScenariosDir() != want {
		t.Errorf("paths.scenarios_dir = %q, want %q", cfg.GetPaths().GetScenariosDir(), want)
	}
}

// TestControlPutConfigUpdatesAndPersists checks PutConfig saves a scalar
// edit, which the response and a later GetConfig report as saved while the
// running configuration keeps its boot value.
func TestControlPutConfigUpdatesAndPersists(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()

	put, err := srv.Control.PutConfig(ctx, connect.NewRequest(&heraclesv1.PutConfigRequest{Updates: map[string]string{"logging.level": "debug"}}))
	if err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	if level := put.Msg.GetConfig().GetLogging().GetLevel(); level != "debug" {
		t.Errorf("PutConfig response logging.level = %q, want debug", level)
	}
	got, err := srv.Control.GetConfig(ctx, connect.NewRequest(&heraclesv1.GetConfigRequest{}))
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if got.Msg.GetConfig().GetLogging().GetLevel() != "debug" || got.Msg.GetRunning().GetLogging().GetLevel() == "debug" {
		t.Errorf("GetConfig after PutConfig: saved %q, running %q; want debug saved and the boot value running",
			got.Msg.GetConfig().GetLogging().GetLevel(), got.Msg.GetRunning().GetLogging().GetLevel())
	}
	if data, err := os.ReadFile(srv.ConfigPath()); err != nil || !strings.Contains(string(data), `level = "debug"`) {
		t.Errorf("config.toml after PutConfig lacks level = \"debug\" (%v)", err)
	}
}

// TestControlPutConfigRejectsUnaddressableField checks PutConfig refuses a
// dotted path naming a map ([hardware.ports]) with InvalidArgument.
func TestControlPutConfigRejectsUnaddressableField(t *testing.T) {
	srv := harness.Start(t)
	_, err := srv.Control.PutConfig(context.Background(), connect.NewRequest(&heraclesv1.PutConfigRequest{
		Updates: map[string]string{"hardware.ports": "uplink-a=enp3s0"},
	}))
	requireCode(t, "PutConfig(hardware.ports)", err, connect.CodeInvalidArgument)
}
