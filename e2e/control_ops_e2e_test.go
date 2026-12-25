//go:build e2e

// This file covers ControlService's operational surface: Docker resources,
// logs, the deploy log and the configuration.
package e2e

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// TestControlListDockerResourcesIncludesDeployedContainer checks a deployed
// node's container is listed running, as Heracles' and under its scenario, and
// so is the scenario's network.
func TestControlListDockerResourcesIncludesDeployedContainer(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-ops-docker"
	createAndDeploy(t, srv, id)

	c := boxContainer(t, srv, id)
	if !c.GetIsHeracles() || c.GetState() != "running" {
		t.Errorf("container = %+v, want is_heracles and running", c)
	}
	scenarioNetwork(t, srv, id)
}

// scenarioNetwork returns this instance's network of scenario id, failing t
// when ListDockerResources lists none.
func scenarioNetwork(t *testing.T, srv *harness.Server, id string) *heraclesv1.DockerNetworkInfo {
	t.Helper()
	networks := dockerResources(t, srv).GetNetworks()
	for _, n := range networks {
		if n.GetScenarioId() == id {
			return n
		}
	}
	t.Fatalf("ListDockerResources: no network of this instance for scenario %q among %d", id, len(networks))
	return nil
}

// TestControlPruneDockerLeavesAScenarioAlone checks a prune of containers and
// networks keeps the container of a stopped node and the network no live
// container is attached to, which Docker's own rule would both remove, so the
// node starts again. A prune reaches the whole Docker host, so the test runs
// only with HERACLES_E2E_HOST_PRUNE=1.
func TestControlPruneDockerLeavesAScenarioAlone(t *testing.T) {
	if os.Getenv("HERACLES_E2E_HOST_PRUNE") != "1" {
		t.Skip("prunes every stopped container and unused network of the Docker host; set HERACLES_E2E_HOST_PRUNE=1 to run it")
	}
	srv := harness.Start(t)
	const id, node = "e2e-ops-prune", boxNode
	createAndDeploy(t, srv, id)
	if _, err := srv.Control.StopNode(context.Background(), connect.NewRequest(&heraclesv1.StopNodeRequest{ScenarioId: id, Node: node})); err != nil {
		t.Fatalf("StopNode: %v", err)
	}
	before := boxContainer(t, srv, id)
	network := scenarioNetwork(t, srv, id)
	if network.GetInUse() {
		t.Errorf("network = %+v, want it unused with its only node stopped", network)
	}

	for _, kind := range []heraclesv1.DockerResourceKind{
		heraclesv1.DockerResourceKind_DOCKER_RESOURCE_KIND_CONTAINERS,
		heraclesv1.DockerResourceKind_DOCKER_RESOURCE_KIND_NETWORKS,
	} {
		if _, err := srv.Control.PruneDocker(context.Background(), connect.NewRequest(&heraclesv1.PruneDockerRequest{Kind: kind})); err != nil {
			t.Fatalf("PruneDocker(%v): %v", kind, err)
		}
	}
	if after := boxContainer(t, srv, id); after.GetId() != before.GetId() {
		t.Errorf("container after the prune = %s, want the same %s", after.GetId(), before.GetId())
	}
	if after := scenarioNetwork(t, srv, id); after.GetId() != network.GetId() {
		t.Errorf("network after the prune = %s, want the same %s", after.GetId(), network.GetId())
	}
	if _, err := srv.Control.RestartNode(context.Background(), connect.NewRequest(&heraclesv1.RestartNodeRequest{ScenarioId: id, Node: node})); err != nil {
		t.Fatalf("RestartNode after the prune: %v", err)
	}
	if s := status(t, srv, id); s.GetPhase() != heraclesv1.Phase_PHASE_RUNNING || nodeState(s, node) != "running" {
		t.Errorf("Status after the restart = %+v, want the scenario and node running", s)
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

// TestControlDownloadDeployLog checks a deployed scenario's deploy log holds its
// events from the first to "running", and that a scenario never deployed has none.
func TestControlDownloadDeployLog(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-ops-deploy-log"
	createAndDeploy(t, srv, id)

	stream, err := srv.Control.DownloadDeployLog(ctx, connect.NewRequest(&heraclesv1.DownloadDeployLogRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("DownloadDeployLog: %v", err)
	}
	var messages []string
	for stream.Receive() {
		messages = append(messages, stream.Msg().GetMessage())
	}
	if err := stream.Err(); err != nil || len(messages) == 0 || messages[0] != "checking the scenario" || !slices.Contains(messages, "running") {
		t.Errorf("DownloadDeployLog = %q, %v; want the deploy's events", messages, err)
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
	values := resp.Msg.GetConfig().GetSaved().GetValues()
	if want := strings.TrimPrefix(srv.BaseURL, "http://"); values["api.address"] != want {
		t.Errorf("api.address = %q, want %q", values["api.address"], want)
	}
	if want := filepath.Join(filepath.Dir(srv.ConfigPath()), "scenarios"); values["paths.scenarios_dir"] != want {
		t.Errorf("paths.scenarios_dir = %q, want %q", values["paths.scenarios_dir"], want)
	}
}

// TestControlPutConfigUpdatesAndPersists checks PutConfig saves a scalar
// edit and answers what a later GetConfig does: saved, while the running
// configuration keeps its boot value.
func TestControlPutConfigUpdatesAndPersists(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()

	put, err := srv.Control.PutConfig(ctx, connect.NewRequest(&heraclesv1.PutConfigRequest{Updates: map[string]string{"logging.level": "debug"}}))
	if err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	got, err := srv.Control.GetConfig(ctx, connect.NewRequest(&heraclesv1.GetConfigRequest{}))
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	view := got.Msg.GetConfig()
	if !proto.Equal(put.Msg.GetConfig(), view) {
		t.Errorf("PutConfig answered %v, GetConfig then %v", put.Msg.GetConfig(), view)
	}
	saved, running := view.GetSaved().GetValues()["logging.level"], view.GetRunning().GetValues()["logging.level"]
	if saved != "debug" || running == "debug" {
		t.Errorf("GetConfig after PutConfig: saved %q, running %q; want debug saved and the boot value running", saved, running)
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
