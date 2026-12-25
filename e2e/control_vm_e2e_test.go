//go:build e2e

// This file covers Build of a Dockerfile-sourced image and the vm-only
// surface: Snapshot, RestoreSnapshot, ListSnapshots and a VNC display
// session on a real QEMU guest, under KVM or, without it, emulated.
package e2e

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"connectrpc.com/connect"
	"github.com/coder/websocket"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// TestControlBuildBuildsCustomImage checks Build compiles a node's
// Dockerfile-sourced image without deploying, and a later Deploy runs it.
func TestControlBuildBuildsCustomImage(t *testing.T) {
	srv := harness.Start(t)
	const id, node = "e2e-build", "custom"
	createScenario(t, srv, id)
	putTopology(t, srv, id, &heraclesv1.Topology{Nodes: []*heraclesv1.Node{{
		Name:    node,
		Runtime: "image",
		Image: &heraclesv1.ImageSource{Source: &heraclesv1.ImageSource_Build{Build: &heraclesv1.ImageBuild{
			Dockerfile: "FROM alpine:3.20\nCMD [\"sleep\", \"infinity\"]\n",
		}}},
	}}})

	stream, err := srv.Control.Build(context.Background(), connect.NewRequest(&heraclesv1.BuildRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	drainEvents(t, "Build", stream)
	if phase := status(t, srv, id).GetPhase(); phase != heraclesv1.Phase_PHASE_STOPPED {
		t.Fatalf("phase after Build = %v, want nothing deployed", phase)
	}

	deploy(t, srv, id)
	if s := status(t, srv, id); s.GetPhase() != heraclesv1.Phase_PHASE_RUNNING || nodeState(s, node) != "running" {
		t.Errorf("Status after Deploy = %+v, want the built node running", s)
	}
}

// vmScenario and vmNode name the scenario deployVMScenario deploys and its
// vm node.
const (
	vmScenario = "e2e-vm"
	vmNode     = "vm1"
)

// deployVMScenario deploys vmScenario: vmNode booting a blank qcow2 disk,
// linked to a plain node, with the given display. The guest is emulated, or runs under KVM with
// HERACLES_E2E_KVM=1; the test skips only without qemu-img to create the disk.
func deployVMScenario(t *testing.T, srv *harness.Server, display string) {
	t.Helper()
	if _, err := exec.LookPath("qemu-img"); err != nil {
		t.Skip("qemu-img is not on PATH to create a disk image")
	}
	ctx := context.Background()
	scenarioID, node := vmScenario, vmNode
	const diskName = "e2e-blank-disk.qcow2"

	// A blank disk in the vm library: QEMU starts without a bootable guest
	diskPath := filepath.Join(t.TempDir(), "blank.qcow2")
	// #nosec G204 -- fixed program and arguments.
	if out, err := exec.CommandContext(ctx, "qemu-img", "create", "-f", "qcow2", diskPath, "64M").CombinedOutput(); err != nil {
		t.Fatalf("qemu-img create: %v: %s", err, out)
	}
	data, err := os.ReadFile(diskPath) // #nosec G304 -- the file just created.
	if err != nil {
		t.Fatalf("read disk image: %v", err)
	}
	if err := upload(ctx, srv.Management, vmImageTarget(diskName), data); err != nil {
		t.Fatalf("vm image upload: %v", err)
	}
	t.Cleanup(func() {
		_, _ = srv.Management.DeleteVMImage(context.Background(), connect.NewRequest(&heraclesv1.DeleteVMImageRequest{Name: diskName}))
	})
	// Emulated unless asked: on a host that is itself a virtual machine, KVM can harm it
	accel := "emulated"
	if os.Getenv("HERACLES_E2E_KVM") == "1" {
		accel = "kvm"
	}

	// The library ships no vm type: the node comes from a custom one
	const vmType = "e2e_vm"
	createNodeType(t, srv, vmType, &heraclesv1.Node{
		Runtime: "vm",
		Vm: &heraclesv1.VmSource{
			Disk: diskName, Cpu: 1, MemoryMib: 256, Firmware: "bios", Nic: "e1000", Accel: accel, Display: display,
		},
	})
	users, err := srv.Management.ListVMImageUsers(ctx, connect.NewRequest(&heraclesv1.ListVMImageUsersRequest{}))
	if err != nil || !slices.ContainsFunc(users.Msg.GetUsers(), func(u *heraclesv1.VMImageUser) bool {
		return u.GetId() == vmType && slices.Contains(u.GetImages(), diskName)
	}) {
		t.Fatalf("ListVMImageUsers = %v, %v; want %s with its disk", users, err, vmType)
	}
	vm := &heraclesv1.Node{
		Name: node, Type: vmType, Runtime: "vm", Configured: []string{"interfaces"},
		Interfaces: []*heraclesv1.Interface{{Name: "eth1", Address: "10.55.0.5/24"}},
	}
	deployTopology(t, srv, scenarioID, &heraclesv1.Topology{
		Types: []*heraclesv1.NodeType{nodeType(t, srv, vmType)},
		Nodes: []*heraclesv1.Node{alpineNode("gw", &heraclesv1.Interface{Name: "eth1", Address: "10.55.0.1/24"}), vm},
		Links: []*heraclesv1.Link{{
			A: &heraclesv1.Endpoint{Node: "gw", Iface: "eth1"},
			B: &heraclesv1.Endpoint{Node: node, Iface: "eth1"},
		}},
	})
	if s := status(t, srv, scenarioID); s.GetPhase() != heraclesv1.Phase_PHASE_RUNNING || nodeState(s, node) != "running" {
		t.Fatalf("Status = %+v, want the vm node running (accel %v)", s, accel)
	}
}

// TestControlSnapshotRestoreSnapshot checks Snapshot saves a running
// guest's state under a name ListSnapshots then lists, and RestoreSnapshot
// loads it back with the node still running.
func TestControlSnapshotRestoreSnapshot(t *testing.T) {
	srv := harness.Start(t)
	deployVMScenario(t, srv, "graphical")
	scenarioID, node := vmScenario, vmNode
	ctx := context.Background()

	if list := snapshots(t, srv); len(list) != 0 {
		t.Fatalf("snapshots of a new guest = %+v, want none", list)
	}
	if _, err := srv.Control.Snapshot(ctx, connect.NewRequest(&heraclesv1.SnapshotRequest{ScenarioId: scenarioID, Node: node, Name: "e2e-snap"})); err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	list := snapshots(t, srv)
	if len(list) != 1 || list[0].GetName() != "e2e-snap" || list[0].GetTaken() == nil {
		t.Fatalf("snapshots after Snapshot = %+v, want e2e-snap with its time", list)
	}
	if _, err := srv.Control.RestoreSnapshot(ctx, connect.NewRequest(&heraclesv1.RestoreSnapshotRequest{ScenarioId: scenarioID, Node: node, Name: "e2e-snap"})); err != nil {
		t.Fatalf("RestoreSnapshot: %v", err)
	}
	if s := status(t, srv, scenarioID); s.GetPhase() != heraclesv1.Phase_PHASE_RUNNING || nodeState(s, node) != "running" {
		t.Errorf("Status after RestoreSnapshot = %+v, want the vm node running", s)
	}
}

// snapshots returns ListSnapshots for vmNode of vmScenario.
func snapshots(t *testing.T, srv *harness.Server) []*heraclesv1.SnapshotInfo {
	t.Helper()
	resp, err := srv.Control.ListSnapshots(context.Background(), connect.NewRequest(&heraclesv1.ListSnapshotsRequest{ScenarioId: vmScenario, Node: vmNode}))
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	return resp.Msg.GetSnapshots()
}

// TestControlRestoreSnapshotRefusals checks restoring a name never saved answers
// NOT_FOUND, with the node still running, and that a stopped vm refuses the
// snapshot calls.
func TestControlRestoreSnapshotRefusals(t *testing.T) {
	srv := harness.Start(t)
	deployVMScenario(t, srv, "graphical")
	ctx := context.Background()

	_, err := srv.Control.RestoreSnapshot(ctx, connect.NewRequest(&heraclesv1.RestoreSnapshotRequest{ScenarioId: vmScenario, Node: vmNode, Name: "never-saved"}))
	requireCode(t, "RestoreSnapshot of an unknown name", err, connect.CodeNotFound)
	if state := nodeState(status(t, srv, vmScenario), vmNode); state != "running" {
		t.Errorf("vm after a refused restore = %q, want it running", state)
	}
	if _, err := srv.Control.StopNode(ctx, connect.NewRequest(&heraclesv1.StopNodeRequest{ScenarioId: vmScenario, Node: vmNode})); err != nil {
		t.Fatalf("StopNode: %v", err)
	}
	_, err = srv.Control.ListSnapshots(ctx, connect.NewRequest(&heraclesv1.ListSnapshotsRequest{ScenarioId: vmScenario, Node: vmNode}))
	requireCode(t, "ListSnapshots of a stopped vm", err, connect.CodeFailedPrecondition)
	requireSocketRefusal(t, "display of a stopped vm", dialNodeSocket(t, srv.DisplayURL(vmScenario, vmNode)))
}

// TestDisplayOfAVM checks the display WebSocket of a running vm node carries QEMU's
// VNC server, whose first bytes are the RFB protocol version string, "RFB ".
func TestDisplayOfAVM(t *testing.T) {
	srv := harness.Start(t)
	deployVMScenario(t, srv, "graphical")
	conn := dialNodeSocket(t, srv.DisplayURL(vmScenario, vmNode))
	ctx, cancel := context.WithTimeout(context.Background(), socketTimeout)
	defer cancel()
	typ, data, err := conn.Read(ctx)
	if err != nil || typ != websocket.MessageBinary || !bytes.HasPrefix(data, []byte("RFB ")) {
		t.Errorf("first display message = %v %q, %v; want the RFB version as bytes", typ, data, err)
	}
}

// TestDisplayOfASerialVM checks a vm with a serial console alone refuses its display.
func TestDisplayOfASerialVM(t *testing.T) {
	srv := harness.Start(t)
	deployVMScenario(t, srv, "serial")
	requireSocketRefusal(t, "display of a serial vm", dialNodeSocket(t, srv.DisplayURL(vmScenario, vmNode)))
}
