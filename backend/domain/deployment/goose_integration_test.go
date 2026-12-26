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
	"heracles/backend/schema"
)

// gooseConfig returns the GoCB identity every node in this file's fixture
// authors identically in its own protocol binding config -- both ends of a
// GOOSE exchange must agree on it to be the same instance (see
// runner.protocols.goose's module docstring). iface is "eth1", the
// scenario.Link endpoint this file wires below, never Docker's own default
// network interface ("eth0", or one added after the fact with `docker
// network connect`): a live investigation found that every interface Docker
// itself creates and attaches to a container -- by any name, at any index --
// has txqueuelen 0, and GoosePublisher_createEx fails on it (a clean `None`,
// or a crash) in a way that is not fixable from inside the container
// (SIOCSIFTXQLEN on such an interface returns EPERM even with CAP_NET_ADMIN
// and --privileged: changing it needs the capability in the network
// namespace that *created* the veth, which for a Docker-attached interface
// is the host's default namespace, never the container's own). A
// scenario.Link's veth pair, built host-side by this package's own netlink
// client, gets the kernel's ordinary default queue length instead, once
// adapters/netlink.Client.Create built its peer side via nl.NewVeth rather
// than a bare struct literal (see that fix's own comment for why the peer
// side needed it specifically).
func gooseConfig() map[string]string {
	return map[string]string{
		"iface":       "eth1",
		"dst_mac":     "01:0c:cd:01:00:01",
		"appid":       "1000",
		"gocbref":     "IED1LD0/LLN0$GO$gcb01",
		"dataset_ref": "IED1LD0/LLN0$goose1",
	}
}

// TestGoosePublisherReachesSubscriber is a Tier-4 test: a controller
// publishes a toggling boolean over GOOSE, and a second controller on a
// directly wired scenario.Link subscribes to it -- both as real containers
// riding the real libiec61850/pyiec61850 wire (raw L2 multicast), not the
// in-process veth-pair loopback runner.protocols.goose's own tests use, and
// not Docker's own per-scenario network (see gooseConfig's doc comment for
// why). It needs root: wiring a scenario.Link's veth pair from the host
// touches network namespaces directly, the same requirement
// TestBridgeConnectsTwoPeersThroughSwitch already has. It skips when Docker
// is unavailable or the host lacks root.
//
// A veth end moved into a container namespace keeps the ifindex it was
// allocated at creation time; an earlier version of this comment suspected
// that value growing large on a long-uptime host as the failure cause. Live
// debugging disproved it: the publisher failed even at a freshly minted
// low ifindex with a correct txqueuelen and carrier state. The real cause
// was in the node-runner image, not this test or adapters/netlink -- see
// the node-runner Dockerfile's own comments on the two issues found (a file
// capability needed for CAP_NET_RAW to reach a non-root process's effective
// set, and glibc's dynamic linker ignoring LD_LIBRARY_PATH once that
// capability puts the process in secure-execution mode).
func TestGoosePublisherReachesSubscriber(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("goose integration test needs root to wire the scenario.Link veth pair")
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
	pubName, subName := "goosepub"+suffix, "goosesub"+suffix

	srcDir := t.TempDir()
	filesDir := filepath.Join(srcDir, "files")
	if err := os.MkdirAll(filesDir, 0o750); err != nil {
		t.Fatalf("create fixture files dir: %v", err)
	}
	const pubScript = `"""Toggles a boolean every scan; published over GOOSE."""

_trip = False


def scan(io, dt):
    global _trip
    _trip = not _trip
    io.data.write("trip", _trip)
`
	if err := os.WriteFile(filepath.Join(filesDir, "pub.py"), []byte(pubScript), 0o640); err != nil {
		t.Fatalf("write pub.py fixture: %v", err)
	}
	// The subscriber never touches "trip" itself: GooseStack's subscriber role
	// writes it directly into process memory, and _log_signals snapshots the
	// whole table regardless of declared inputs (see runner/node.py), so an
	// empty scan is enough to observe it in this node's own log output.
	const subScript = "def scan(io, dt):\n    pass\n"
	if err := os.WriteFile(filepath.Join(filesDir, "sub.py"), []byte(subScript), 0o640); err != nil {
		t.Fatalf("write sub.py fixture: %v", err)
	}

	// Both endpoints need an address or neither (scenario.go's rule); GOOSE
	// is pure L2, so neither -- the link exists only to give each container a
	// real, host-created "eth1" with a sane txqueuelen.
	capNetRaw := &schema.ContainerSecurity{CapAdd: []schema.Capability{schema.CapabilityNetRaw}}
	nodes := []schema.Node{
		{
			Name:       pubName,
			Runtime:    schema.RuntimeController,
			Controller: &schema.Controller{Script: "files/pub.py", Step: 100 * time.Millisecond},
			Security:   capNetRaw,
			Protocols: []schema.ProtocolBinding{{
				Protocol: "goose",
				Role:     "publisher",
				Config:   gooseConfig(),
				Signals:  map[string]string{"trip": "goose:0:bool"},
			}},
		},
		{
			Name:       subName,
			Runtime:    schema.RuntimeController,
			Controller: &schema.Controller{Script: "files/sub.py", Step: 100 * time.Millisecond},
			Security:   capNetRaw,
			Protocols: []schema.ProtocolBinding{{
				Protocol: "goose",
				Role:     "subscriber",
				Config:   gooseConfig(),
				Signals:  map[string]string{"trip": "goose:0:bool"},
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
	// it over the real GOOSE wire (raw L2 multicast, real stNum/sqNum
	// retransmission), not just an initial value it happened to start with.
	waitUntil(t, "subscriber observed both trip values over goose", func() bool {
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
