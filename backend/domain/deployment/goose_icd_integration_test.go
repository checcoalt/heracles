//go:build integration

package deployment

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/adapters/netlink"
	"heracles/backend/domain/medium/ethernet"
	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// gooseIcdModelCfgPath returns the real libiec61850 model config this file's
// fixture bind-mounts, the same one runners/node-runner's own
// GooseIcdStack tests use (see tests/fixtures/README.md there for its
// provenance) -- reused here instead of authoring a second throwaway one.
func gooseIcdModelCfgPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(runnerDir(t), "tests", "fixtures", "simpleIO_direct_control_goose.cfg")
}

// gooseIcdRef is the object reference this file's fixture model.cfg exposes
// under LD "GenericIO", LN "GGIO1" -- see gooseIcdModelCfgPath's own fixture.
const gooseIcdRef = "goose_icd:simpleIOGenericIO/GGIO1.SPCSO1.stVal"

// mmsRef is the same attribute as an MMS client maps it.
const mmsRef = "mms:simpleIOGenericIO/GGIO1.SPCSO1.stVal"

// TestGooseIcdPublisherReachesSubscriberOverMMS is a Tier-4 test: a
// controller serves a real IEC 61850 model (loaded from a real ".cfg") over
// GOOSE and MMS, and a second controller subscribes to one of its
// attributes as a plain MMS client -- both real containers riding the real
// pyiec61850/libiec61850 wire, proving the whole goose_icd chain: the Go
// domain protocol, the model_config asset bind-mount (compileBindings'
// rewrite plus stageRunner's mount), the capability-carrying interpreter
// dispatch shared with positional GOOSE, and GooseIcdStack's own
// disable/enable GoEna transition and periodic-task driving (see that
// class's own doc comment for why both are needed).
//
// Only the publisher needs a scenario.Link/CAP_NET_RAW: its IedServer still
// attempts to open a real GOOSE raw socket on start (the model's control
// block is real, even though this test only asserts the MMS side), the same
// requirement positional GOOSE's own T4 test has -- see
// TestGoosePublisherReachesSubscriber's doc comment for the full
// capability/entrypoint-dispatch investigation, which applies identically
// here since the dispatch decision is keyed on CAP_NET_RAW, not the
// protocol name. The MMS client is a plain TCP client and needs
// neither; it reaches the publisher by its node name, resolved by the
// scenario's own per-deployment Docker network (Manager.EnsureNetwork),
// the same way any other IP-based protocol binding's two nodes would.
func TestGooseIcdPublisherReachesSubscriberOverMMS(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("goose_icd integration test needs root to wire the scenario.Link veth pair")
	}
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()
	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	suffix := strconv.FormatInt(time.Now().UnixNano()%1_000_000, 10)
	pubName, subName := "icdpub"+suffix, "icdsub"+suffix

	srcDir := t.TempDir()
	filesDir := filepath.Join(srcDir, "files")
	if err := os.MkdirAll(filesDir, 0o750); err != nil {
		t.Fatalf("create fixture files dir: %v", err)
	}
	// It turns every 7 steps: a client that reads every 10 sees both values
	const pubScript = `"""Toggles a boolean, served over the model's GOOSE/MMS server."""

_steps = 0


def scan(io, dt):
    global _steps
    _steps += 1
    io.data.write("trip", _steps // 7 % 2 == 1)
`
	if err := os.WriteFile(filepath.Join(filesDir, "pub.py"), []byte(pubScript), 0o640); err != nil {
		t.Fatalf("write pub.py fixture: %v", err)
	}
	const subScript = "def scan(io, dt):\n    pass\n"
	if err := os.WriteFile(filepath.Join(filesDir, "sub.py"), []byte(subScript), 0o640); err != nil {
		t.Fatalf("write sub.py fixture: %v", err)
	}
	modelCfg, err := os.ReadFile(gooseIcdModelCfgPath(t))
	if err != nil {
		t.Fatalf("read model config fixture: %v", err)
	}
	// Unlike pub.py/sub.py above (read host-side and inlined into the
	// compiled spec, never opened by the container itself), model.cfg is
	// bind-mounted and opened directly by the container's non-root "runner"
	// user -- it needs the same world-readable permission specFilePerm
	// already uses for the spec file the guest also opens directly.
	if err := os.WriteFile(filepath.Join(filesDir, "model.cfg"), modelCfg, specFilePerm); err != nil {
		t.Fatalf("write model.cfg fixture: %v", err)
	}

	nodes := []schema.Node{
		{
			Name:       pubName,
			Interfaces: []schema.Interface{{Name: "eth1", Address: "10.94.0.1/24"}},
			Runtime:    schema.RuntimeController,
			Controller: &schema.Controller{Script: "files/pub.py", Step: 100 * time.Millisecond},
			Protocols: []schema.ProtocolBinding{{
				Protocol: scenario.GooseIcdProtocol,
				Role:     "publisher",
				Config:   map[string]string{"iface": "eth1", "model_config": "files/model.cfg", "port": "102"},
				Signals:  map[string]string{"trip": gooseIcdRef},
			}},
		},
		{
			Name:       subName,
			Interfaces: []schema.Interface{{Name: "eth1", Address: "10.94.0.2/24"}},
			Runtime:    schema.RuntimeController,
			Controller: &schema.Controller{Script: "files/sub.py", Step: 100 * time.Millisecond},
			Protocols: []schema.ProtocolBinding{{
				Protocol: scenario.MmsProtocol,
				Role:     scenario.MmsRoleClient,
				Config:   map[string]string{"host": "10.94.0.1", "port": "102"},
				Signals:  map[string]string{"trip": mmsRef},
			}},
		},
	}
	links := []schema.Link{
		{
			A: schema.Endpoint{Node: pubName, Iface: "eth1"},
			B: schema.Endpoint{Node: subName, Iface: "eth1"},
		},
	}

	config := itestConfig(itestImage, runnerDir(t), "", "", "")
	config.Logging.IOSnapshotIntervalMs = 100
	mgr := NewManager(cli, testScenarioID, config)
	layout := Layout{Mounts: startedSignalBus(t, nodes), SrcDir: srcDir, SpecDir: t.TempDir()}
	if err := mgr.Deploy(ctx, nodes, links, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Logf("teardown: %v", err)
		}
	}()
	netnsByNode, err := mgr.RunningNamespaces(ctx, []string{pubName, subName})
	if err != nil {
		t.Fatalf("Namespaces: %v", err)
	}
	ethernetMgr := ethernet.NewManager(netlink.New(1000), links, nodes, nil, nil)
	if faults := ethernetMgr.Attach(t.Context(), netnsByNode, quiet); len(faults) != 0 {
		t.Fatalf("wire link: %v", faults)
	}
	defer func() {
		if err := ethernetMgr.Teardown(t.Context()); err != nil {
			t.Logf("ethernet teardown: %v", err)
		}
	}()
	pubID, ok := mgr.ContainerID(pubName)
	if !ok {
		t.Fatal("publisher container id not found after deploy")
	}
	subID, ok := mgr.ContainerID(subName)
	if !ok {
		t.Fatal("subscriber container id not found after deploy")
	}

	waitUntil(t, "both containers running", func() bool {
		pubSt, err := cli.Inspect(ctx, pubID)
		if err != nil || pubSt.State != docker.StatusRunning {
			return false
		}
		subSt, err := cli.Inspect(ctx, subID)
		return err == nil && subSt.State == docker.StatusRunning
	})

	// The subscriber's own periodic io log must show both trip=True and
	// trip=False at least once each: proof the publisher's toggling reached
	// it over a real MMS connection (IedConnection polling the model
	// IedServer_updateAttributeValue wrote into), not just an initial value
	// it happened to start with.
	waitUntil(t, "subscriber observed both trip values over MMS", func() bool {
		r, err := cli.Logs(ctx, subID, false, 200)
		if err != nil {
			return false
		}
		defer func() { _ = r.Close() }()
		data, _ := io.ReadAll(r)
		logs := string(data)
		return strings.Contains(logs, "trip=True") && strings.Contains(logs, "trip=False")
	})
}
