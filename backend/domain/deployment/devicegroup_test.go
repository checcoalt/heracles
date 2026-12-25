package deployment

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// testHilDeviceGID is the gid the fake daemon reports for a mapped device,
// the value a typical host's uucp/dialout group has.
const testHilDeviceGID = "984"

// hilProbeDeployer is a fake daemon whose device-group probe finishes at once
// and prints testHilDeviceGID, as stat does for a real serial line.
func hilProbeDeployer() *fakeDeployer {
	zero := 0
	return &fakeDeployer{waitCode: &zero, logsOut: testHilDeviceGID + "\n"}
}

// hilPlant is a hardware-in-the-loop plant on the inventory's "mcu-a" board.
func hilPlant(name string) schema.Node {
	return schema.Node{
		Name:    name,
		Runtime: schema.RuntimePlant,
		Plant:   &schema.Plant{Device: "mcu-a", Sensors: []string{"level"}, Step: 50 * time.Millisecond},
	}
}

// TestDeviceGroupProbesDaemonSide checks the gid is read from a one-shot
// container that maps the device the way the node will, with no network, no
// capability and no new privileges, labelled for the scenario's sweep, and
// removed once read.
func TestDeviceGroupProbesDaemonSide(t *testing.T) {
	dep := hilProbeDeployer()
	m := testManager(dep)

	gid, err := m.deviceGroup(t.Context(), testRunnerImage, "/dev/ttyUSB0")
	if err != nil {
		t.Fatalf("deviceGroup: %v", err)
	}
	if gid != testHilDeviceGID {
		t.Fatalf("gid = %q, want %q", gid, testHilDeviceGID)
	}
	if len(dep.deployed) != 1 {
		t.Fatalf("deployed = %d containers, want one probe", len(dep.deployed))
	}
	probe := dep.deployed[0]
	if err := probe.Validate(); err != nil {
		t.Fatalf("probe spec is invalid: %v", err)
	}
	if !strings.HasPrefix(probe.Name, m.containerName("device-probe")+"-") {
		t.Errorf("Name = %q, want a fresh name under the scenario's prefix", probe.Name)
	}
	if probe.Image != testRunnerImage {
		t.Errorf("Image = %q, want %q", probe.Image, testRunnerImage)
	}
	if !slices.Equal(probe.Devices, []string{"/dev/ttyUSB0:" + deviceProbeMount}) {
		t.Errorf("Devices = %v, want the host device mapped at the probe path", probe.Devices)
	}
	if probe.Entrypoint[0] != "stat" || probe.Entrypoint[len(probe.Entrypoint)-1] != deviceProbeMount {
		t.Errorf("Entrypoint = %v, want stat of the probe path (never an open)", probe.Entrypoint)
	}
	if probe.NetworkName != "none" || !slices.Equal(probe.CapDrop, []string{"ALL"}) ||
		!slices.Equal(probe.SecurityOpt, []string{noNewPrivileges}) || !probe.ReadonlyRootfs {
		t.Errorf("probe = %+v, want no network, no capability, no new privileges, read-only root", probe)
	}
	if probe.Labels[docker.ScenarioLabel] != testScenarioID || probe.Labels[docker.HomeLabel] != testHomeID {
		t.Errorf("Labels = %v, want the scenario and home labels so an orphan is swept", probe.Labels)
	}
	if _, ok := probe.Labels[docker.NodeLabel]; ok {
		t.Errorf("Labels = %v, want no node label: the probe is not a node", probe.Labels)
	}
	if !slices.Equal(dep.removed, []string{"id-" + probe.Name}) {
		t.Errorf("removed = %v, want the probe removed", dep.removed)
	}
}

// TestDeviceGroupErrors checks every way a probe can fail names the device,
// and that a probe container that was created is still removed.
func TestDeviceGroupErrors(t *testing.T) {
	zero, one := 0, 1
	cases := []struct {
		name        string
		dep         *fakeDeployer
		ctxDone     bool
		want        string
		wantRemoved bool
	}{
		{name: "deploy", dep: &fakeDeployer{failAt: 1}, want: "deploy failed"},
		{name: "wait", dep: &fakeDeployer{}, ctxDone: true, want: "context canceled", wantRemoved: true},
		{name: "logs", dep: &fakeDeployer{waitCode: &zero, logsErr: true}, want: "logs failed", wantRemoved: true},
		{name: "stat fails", dep: &fakeDeployer{waitCode: &one, logsOut: "stat: cannot statx: No such file"}, want: "code 1: stat: cannot statx", wantRemoved: true},
		{name: "not a gid", dep: &fakeDeployer{waitCode: &zero, logsOut: "dialout"}, want: `unexpected output "dialout"`, wantRemoved: true},
		{name: "empty output", dep: &fakeDeployer{waitCode: &zero, logsOut: " \n"}, want: `unexpected output ""`, wantRemoved: true},
		{name: "root group", dep: &fakeDeployer{waitCode: &zero, logsOut: "0\n"}, want: "group 0", wantRemoved: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.ctxDone {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			_, err := testManager(tc.dep).deviceGroup(ctx, testRunnerImage, "/dev/ttyUSB0")
			if err == nil {
				t.Fatal("deviceGroup succeeded, want an error")
			}
			if !strings.Contains(err.Error(), "/dev/ttyUSB0") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to name the device and %q", err, tc.want)
			}
			if got := len(tc.dep.removed) == 1; got != tc.wantRemoved {
				t.Fatalf("removed = %v, want removal %v", tc.dep.removed, tc.wantRemoved)
			}
		})
	}
}

// TestDeviceProbePresent checks a device is looked at and never opened, in a
// container of the home's own that no scenario's sweep would take, whoever
// owns it, and that what the container printed says why it is not there.
func TestDeviceProbePresent(t *testing.T) {
	zero, two := 0, 2
	dep := &fakeDeployer{waitCode: &zero, logsOut: "0\n"}
	if err := NewDeviceProbe(dep, testHomeID, 64, time.Second).Present(t.Context(), "qemu", "/dev/kvm"); err != nil {
		t.Fatalf("Present = %v", err)
	}
	probe := dep.deployed[0]
	if err := probe.Validate(); err != nil {
		t.Fatalf("probe spec is invalid: %v", err)
	}
	if !slices.Equal(probe.Entrypoint, []string{"stat", "-L", "-c", "%g", deviceProbeMount}) || !slices.Equal(probe.Devices, []string{"/dev/kvm:" + deviceProbeMount}) || probe.PidsLimit != 64 {
		t.Errorf("probe = %+v, want stat of the mapped device, never an open", probe)
	}
	if want := map[string]string{docker.HomeLabel: testHomeID}; !maps.Equal(probe.Labels, want) || !strings.HasPrefix(probe.Name, "heracles-"+testHomeID+"-device-probe-") {
		t.Errorf("probe %s labels = %v, want %v and the home's prefix", probe.Name, probe.Labels, want)
	}
	if !slices.Equal(dep.removed, []string{"id-" + probe.Name}) {
		t.Errorf("removed = %v, want the probe removed", dep.removed)
	}
	refused := &fakeDeployer{waitCode: &two, logsOut: "stat: cannot statx: No such file"}
	if err := NewDeviceProbe(refused, testHomeID, 64, time.Second).Present(t.Context(), "qemu", "/dev/kvm"); err == nil || !strings.Contains(err.Error(), "No such file") {
		t.Errorf("Present of an absent device = %v, want what stat said", err)
	}
}

// TestDeviceGroupRefusesRootGroup checks a device owned by group 0 is refused
// with the sentinel, rather than handing an untrusted node the root group.
func TestDeviceGroupRefusesRootGroup(t *testing.T) {
	if _, err := parseDeviceGID("/dev/ttyUSB0", "0"); !errors.Is(err, errDeviceRootGroup) {
		t.Fatalf("parseDeviceGID(0) = %v, want errDeviceRootGroup", err)
	}
	if gid, err := parseDeviceGID("/dev/ttyUSB0", "4294967295"); err != nil || gid != "4294967295" {
		t.Fatalf("parseDeviceGID(max uint32) = %q, %v, want it accepted", gid, err)
	}
	if _, err := parseDeviceGID("/dev/ttyUSB0", "4294967296"); err == nil {
		t.Fatal("parseDeviceGID accepted a gid beyond 32 bits")
	}
}

// TestSpecForHILPlantProbeFailureFailsTheSpec checks a device whose group
// cannot be read fails the node's spec with the node named, instead of
// starting a runner that cannot open its line.
func TestSpecForHILPlantProbeFailureFailsTheSpec(t *testing.T) {
	zero := 0
	m := testManager(&fakeDeployer{waitCode: &zero, logsOut: "0"})
	_, err := m.specFor(t.Context(), hilPlant("tank"), nil, nil, nil, Layout{SpecDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), `node "tank"`) || !errors.Is(err, errDeviceRootGroup) {
		t.Fatalf("specFor = %v, want the node named and the root-group refusal", err)
	}
}

// TestSpecForVMNodeJoinsNoDeviceGroup checks the devices a vm node maps
// (/dev/kvm, /dev/net/tun) are left to qemu-runner, which re-owns them while
// still root: no probe runs and no supplementary group is added.
func TestSpecForVMNodeJoinsNoDeviceGroup(t *testing.T) {
	dep := &fakeDeployer{}
	m := testManager(dep)
	node, nodes, links := vmTopology("workstation", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})
	spec, err := m.specFor(t.Context(), node, nodes, links, nil, Layout{SpecDir: t.TempDir(), VMDir: t.TempDir()})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if len(spec.Devices) == 0 {
		t.Fatalf("Devices = %v, want the vm's own devices mapped", spec.Devices)
	}
	if len(spec.GroupAdd) != 0 || len(dep.deployed) != 0 {
		t.Fatalf("GroupAdd = %v, probes = %d, want neither for a vm node", spec.GroupAdd, len(dep.deployed))
	}
}

// TestDeployHILPlantJoinsDeviceGroup checks the whole deploy path: the probe
// runs and is removed before the node starts, and the node's container
// carries the device's gid.
func TestDeployHILPlantJoinsDeviceGroup(t *testing.T) {
	dep := hilProbeDeployer()
	m := testManager(dep)
	if err := m.Deploy(t.Context(), []schema.Node{hilPlant("tank")}, nil, nil, Layout{SpecDir: t.TempDir()}, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if len(dep.deployed) != 2 {
		t.Fatalf("deployed = %d containers, want the probe then the node", len(dep.deployed))
	}
	probe, node := dep.deployed[0], dep.deployed[1]
	if !slices.Contains(dep.removed, "id-"+probe.Name) {
		t.Errorf("removed = %v, want the probe removed", dep.removed)
	}
	if node.Name != m.containerName("tank") || !slices.Equal(node.GroupAdd, []string{testHilDeviceGID}) {
		t.Fatalf("node = %s GroupAdd %v, want %s joining [%s]", node.Name, node.GroupAdd, m.containerName("tank"), testHilDeviceGID)
	}
	if ids := m.containerIDs(); len(ids) != 1 || ids[0] != "id-"+node.Name {
		t.Fatalf("ids = %v, want only the node, never the probe", ids)
	}
}

// TestRemoveOneShotOutlivesTheRequestWithinItsLimit checks the removal goes on
// when the request was cancelled, and carries a deadline of its own, so a
// daemon that hangs does not hold the caller.
func TestRemoveOneShotOutlivesTheRequestWithinItsLimit(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	dep := &fakeDeployer{honorCtx: true}
	removeOneShot(ctx, dep, "probe-1", time.Second)
	if !slices.Equal(dep.removed, []string{"probe-1"}) {
		t.Errorf("removed = %v, want the container gone though the request was cancelled", dep.removed)
	}
	hung := hungRemoval{&fakeDeployer{}}
	done := make(chan struct{})
	go func() { removeOneShot(ctx, hung, "probe-2", 20*time.Millisecond); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("removeOneShot did not return at its limit")
	}
}

// hungRemoval is a daemon whose removals last until their context ends.
type hungRemoval struct{ *fakeDeployer }

// Remove waits for ctx.
func (hungRemoval) Remove(ctx context.Context, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

// TestRemoveOneShotWarnsOnFailure checks a one-shot container that cannot be
// removed is logged at WARN with its id.
func TestRemoveOneShotWarnsOnFailure(t *testing.T) {
	var buf bytes.Buffer
	ctx := logging.IntoContext(context.Background(), slog.New(slog.NewTextHandler(&buf, nil)))
	removeOneShot(ctx, &fakeDeployer{removeErr: true}, "probe-1", time.Second)
	if out := buf.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, "container=probe-1") {
		t.Fatalf("log = %q, want a WARN line naming the container", out)
	}
	buf.Reset()
	removeOneShot(ctx, &fakeDeployer{}, "probe-2", time.Second)
	if buf.Len() != 0 {
		t.Fatalf("log = %q, want nothing for a removed container", buf.String())
	}
}
