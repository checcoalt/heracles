package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"heracles/backend/config"
	"heracles/backend/orchestration"
	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/vcs"
	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// fakeControl is a programmable orchestration.Control for handler tests: each
// method delegates to a function field, defaulting to a benign empty result.
type fakeControl struct {
	// gotExpected is the expected revision the last Build or Deploy received.
	gotExpected string
	// gotRecord is whether the last Deploy was asked to record its run.
	gotRecord bool
	listFn    func(context.Context) ([]orchestration.Summary, error)
	// progressErr is what the Progress of Build, Deploy and Destroy ends with.
	progressErr     error
	buildFn         func(context.Context, string) (<-chan orchestration.Event, error)
	deployFn        func(context.Context, string) (<-chan orchestration.Event, error)
	destroyFn       func(context.Context, string) (<-chan orchestration.Event, error)
	pauseFn         func(context.Context, string) error
	resumeFn        func(context.Context, string) error
	statusFn        func(context.Context, string) (orchestration.Status, error)
	eventsFn        func(context.Context, string) (<-chan orchestration.Event, error)
	logsFn          func(context.Context, string, string, bool, int) (io.ReadCloser, error)
	watchModelFn    func(context.Context, string, string, int, func(orchestration.ModelExchangeEvent) error) error
	restartFn       func(context.Context, string, string) error
	stopNodeFn      func(context.Context, string, string) error
	conditionLinkFn func(context.Context, string, string, string, schema.Conditioning, schema.Conditioning) error
	removeNodeFn    func(context.Context, string, string) error
	snapshotFn      func(context.Context, string, string, string) error
	restoreFn       func(context.Context, string, string, string) error
	listSnapsFn     func(context.Context, string, string) ([]orchestration.SnapshotInfo, error)
	checkFn         func(context.Context, string) ([]orchestration.ScenarioProblem, error)
	shellFn         func(context.Context, string, string) (orchestration.ShellSession, error)
	displayFn       func(context.Context, string, string) (orchestration.ShellSession, error)
	healthFn        func(context.Context) ([]orchestration.Check, error)
	metricsFn       func(context.Context, string, string) (orchestration.NodeMetrics, error)
	linkDiagFn      func(context.Context, string, string, string) (orchestration.LinkDiagnostics, error)
	signalDiagFn    func(context.Context, string, string) (orchestration.SignalDiagnostics, error)
	getConfigFn     func(context.Context) (orchestration.ConfigView, error)
	putConfigFn     func(context.Context, map[string]string, map[string][]string, []string) (orchestration.ResolvedConfig, error)
	listDockerFn    func(context.Context) (orchestration.DockerInventory, error)
	pruneFn         func(context.Context, orchestration.DockerResourceKind) (orchestration.PruneResult, error)
	// removedVolume and removedNetwork are the last volume and network
	// removal's argument.
	removedVolume, removedNetwork string
	// removeDockerErr fails a volume's or a network's removal.
	removeDockerErr   error
	removeContainerFn func(context.Context, string) error
	removeImageFn     func(context.Context, string) error
	downloadLogFn     func(context.Context, string) (io.ReadCloser, error)
	// listRunsFn, listFilesFn, downloadFileFn and deleteRunsFn script the
	// observer-run methods.
	listRunsFn     func(context.Context, string) ([]orchestration.ObservedRun, error)
	listFilesFn    func(context.Context, string, string) ([]orchestration.ObservedFile, error)
	downloadFileFn func(context.Context, string, string, string) (io.ReadCloser, error)
	// downloadRunFn scripts DownloadObservedRun.
	downloadRunFn func(context.Context, string, string) (io.ReadCloser, error)
	deleteRunsFn  func(context.Context, []orchestration.ObservedRunRef, time.Time) ([]orchestration.ObservedRunRef, int64, error)
}

func (f *fakeControl) List(ctx context.Context) ([]orchestration.Summary, error) {
	if f.listFn != nil {
		return f.listFn(ctx)
	}
	return nil, nil
}

func (f *fakeControl) Build(ctx context.Context, id, expected string) (orchestration.Progress, error) {
	f.gotExpected = expected
	if f.buildFn != nil {
		return f.progress(f.buildFn(ctx, id))
	}
	return f.progress(closedEventChan(), nil)
}

func (f *fakeControl) Deploy(ctx context.Context, id, expected string, record bool) (orchestration.Progress, error) {
	f.gotExpected, f.gotRecord = expected, record
	if f.deployFn != nil {
		return f.progress(f.deployFn(ctx, id))
	}
	return f.progress(closedEventChan(), nil)
}

func (f *fakeControl) Destroy(ctx context.Context, id string) (orchestration.Progress, error) {
	if f.destroyFn != nil {
		return f.progress(f.destroyFn(ctx, id))
	}
	return f.progress(closedEventChan(), nil)
}

// progress is the Progress of a fake build, deploy or destroy: its events,
// ending with f.progressErr, or err when it never started.
func (f *fakeControl) progress(events <-chan orchestration.Event, err error) (orchestration.Progress, error) {
	if err != nil {
		return orchestration.Progress{}, err
	}
	return orchestration.NewProgress(events, func() error { return f.progressErr }), nil
}

func (f *fakeControl) Pause(ctx context.Context, id string) error {
	if f.pauseFn != nil {
		return f.pauseFn(ctx, id)
	}
	return nil
}

func (f *fakeControl) Resume(ctx context.Context, id string) error {
	if f.resumeFn != nil {
		return f.resumeFn(ctx, id)
	}
	return nil
}

func (f *fakeControl) Status(ctx context.Context, id string) (orchestration.Status, error) {
	if f.statusFn != nil {
		return f.statusFn(ctx, id)
	}
	return orchestration.Status{}, nil
}

func (f *fakeControl) Events(ctx context.Context, id string) (<-chan orchestration.Event, error) {
	if f.eventsFn != nil {
		return f.eventsFn(ctx, id)
	}
	return closedEventChan(), nil
}

func (f *fakeControl) Logs(ctx context.Context, id, node string, follow bool, tail int) (io.ReadCloser, error) {
	if f.logsFn != nil {
		return f.logsFn(ctx, id, node, follow, tail)
	}
	return io.NopCloser(strings.NewReader("")), nil
}

func (f *fakeControl) WatchModelExchanges(ctx context.Context, id, node string, chunkBytes int, emit func(orchestration.ModelExchangeEvent) error) error {
	if f.watchModelFn != nil {
		return f.watchModelFn(ctx, id, node, chunkBytes, emit)
	}
	return nil
}

func (f *fakeControl) RestartNode(ctx context.Context, id, node string) error {
	if f.restartFn != nil {
		return f.restartFn(ctx, id, node)
	}
	return nil
}

func (f *fakeControl) StopNode(ctx context.Context, id, node string) error {
	if f.stopNodeFn != nil {
		return f.stopNodeFn(ctx, id, node)
	}
	return nil
}

func (f *fakeControl) ConditionLink(ctx context.Context, id, node, iface string, outbound, inbound schema.Conditioning) error {
	if f.conditionLinkFn != nil {
		return f.conditionLinkFn(ctx, id, node, iface, outbound, inbound)
	}
	return nil
}

func (f *fakeControl) RemoveNode(ctx context.Context, id, node string) error {
	if f.removeNodeFn != nil {
		return f.removeNodeFn(ctx, id, node)
	}
	return nil
}

func (f *fakeControl) Snapshot(ctx context.Context, id, node, name string) error {
	if f.snapshotFn != nil {
		return f.snapshotFn(ctx, id, node, name)
	}
	return nil
}

func (f *fakeControl) RestoreSnapshot(ctx context.Context, id, node, name string) error {
	if f.restoreFn != nil {
		return f.restoreFn(ctx, id, node, name)
	}
	return nil
}

func (f *fakeControl) Shell(ctx context.Context, id, node string) (orchestration.ShellSession, error) {
	if f.shellFn != nil {
		return f.shellFn(ctx, id, node)
	}
	return nil, errors.New("fakeControl.Shell not implemented")
}

func (f *fakeControl) Display(ctx context.Context, id, node string) (orchestration.ShellSession, error) {
	if f.displayFn != nil {
		return f.displayFn(ctx, id, node)
	}
	return nil, errors.New("fakeControl.Display not implemented")
}

func (f *fakeControl) Health(ctx context.Context) ([]orchestration.Check, error) {
	if f.healthFn != nil {
		return f.healthFn(ctx)
	}
	return nil, nil
}

func (f *fakeControl) Metrics(ctx context.Context, id, node string) (orchestration.NodeMetrics, error) {
	if f.metricsFn != nil {
		return f.metricsFn(ctx, id, node)
	}
	return orchestration.NodeMetrics{}, nil
}

func (f *fakeControl) LinkDiagnostics(ctx context.Context, id, node, iface string) (orchestration.LinkDiagnostics, error) {
	if f.linkDiagFn != nil {
		return f.linkDiagFn(ctx, id, node, iface)
	}
	return orchestration.LinkDiagnostics{}, nil
}

func (f *fakeControl) SignalDiagnostics(ctx context.Context, id, signalID string) (orchestration.SignalDiagnostics, error) {
	if f.signalDiagFn != nil {
		return f.signalDiagFn(ctx, id, signalID)
	}
	return orchestration.SignalDiagnostics{}, nil
}

func (f *fakeControl) ListDockerResources(ctx context.Context) (orchestration.DockerInventory, error) {
	if f.listDockerFn != nil {
		return f.listDockerFn(ctx)
	}
	return orchestration.DockerInventory{}, nil
}

func (f *fakeControl) PruneDocker(ctx context.Context, kind orchestration.DockerResourceKind) (orchestration.PruneResult, error) {
	if f.pruneFn != nil {
		return f.pruneFn(ctx, kind)
	}
	return orchestration.PruneResult{}, nil
}

func (f *fakeControl) RemoveDockerVolume(_ context.Context, name string) error {
	f.removedVolume = name
	return f.removeDockerErr
}

func (f *fakeControl) RemoveDockerNetwork(_ context.Context, id string) error {
	f.removedNetwork = id
	return f.removeDockerErr
}

func (f *fakeControl) RemoveDockerContainer(ctx context.Context, id string) error {
	if f.removeContainerFn != nil {
		return f.removeContainerFn(ctx, id)
	}
	return nil
}

func (f *fakeControl) RemoveDockerImage(ctx context.Context, id string) error {
	if f.removeImageFn != nil {
		return f.removeImageFn(ctx, id)
	}
	return nil
}

func (f *fakeControl) DownloadDeployLog(ctx context.Context, id string) (io.ReadCloser, error) {
	if f.downloadLogFn != nil {
		return f.downloadLogFn(ctx, id)
	}
	return io.NopCloser(strings.NewReader("")), nil
}

// ListObservedRuns runs listRunsFn, or lists nothing.
func (f *fakeControl) ListObservedRuns(ctx context.Context, id string) ([]orchestration.ObservedRun, error) {
	if f.listRunsFn != nil {
		return f.listRunsFn(ctx, id)
	}
	return nil, nil
}

// ListObservedFiles runs listFilesFn, or lists nothing.
func (f *fakeControl) ListObservedFiles(ctx context.Context, id, run string) ([]orchestration.ObservedFile, error) {
	if f.listFilesFn != nil {
		return f.listFilesFn(ctx, id, run)
	}
	return nil, nil
}

// DownloadObservedFile runs downloadFileFn, or serves an empty file.
func (f *fakeControl) DownloadObservedFile(ctx context.Context, id, run, path string) (io.ReadCloser, error) {
	if f.downloadFileFn != nil {
		return f.downloadFileFn(ctx, id, run, path)
	}
	return io.NopCloser(strings.NewReader("")), nil
}

// DownloadObservedRun runs downloadRunFn, or serves an empty archive.
func (f *fakeControl) DownloadObservedRun(ctx context.Context, id, run string) (io.ReadCloser, error) {
	if f.downloadRunFn != nil {
		return f.downloadRunFn(ctx, id, run)
	}
	return io.NopCloser(strings.NewReader("")), nil
}

// DeleteObservedRuns runs deleteRunsFn, or deletes nothing.
func (f *fakeControl) DeleteObservedRuns(ctx context.Context, refs []orchestration.ObservedRunRef, olderThan time.Time) ([]orchestration.ObservedRunRef, int64, error) {
	if f.deleteRunsFn != nil {
		return f.deleteRunsFn(ctx, refs, olderThan)
	}
	return nil, 0, nil
}

func (f *fakeControl) GetConfig(ctx context.Context) (orchestration.ConfigView, error) {
	if f.getConfigFn != nil {
		return f.getConfigFn(ctx)
	}
	return orchestration.ConfigView{Saved: orchestration.ResolvedConfig{AppConfig: &config.AppConfig{}}, Running: orchestration.ResolvedConfig{AppConfig: &config.AppConfig{}}}, nil
}

func (f *fakeControl) PutConfig(ctx context.Context, updates map[string]string, lists map[string][]string, removals []string) (orchestration.ResolvedConfig, error) {
	if f.putConfigFn != nil {
		return f.putConfigFn(ctx, updates, lists, removals)
	}
	return orchestration.ResolvedConfig{AppConfig: &config.AppConfig{}}, nil
}

func TestControlHandlerGetConfig(t *testing.T) {
	saved := &config.AppConfig{
		Paths: config.Paths{ScenariosDir: "test_scenarios"},
		API:   config.API{Address: "0.0.0.0:9090"},
	}
	running := &config.AppConfig{
		Paths: config.Paths{ScenariosDir: "boot_scenarios"},
	}
	ctrl := &fakeControl{
		getConfigFn: func(context.Context) (orchestration.ConfigView, error) {
			return orchestration.ConfigView{Saved: orchestration.ResolvedConfig{AppConfig: saved}, Running: orchestration.ResolvedConfig{AppConfig: running}}, nil
		},
	}
	client := newTestClient(t, ctrl)

	res, err := client.GetConfig(context.Background(), connect.NewRequest(&heraclesv1.GetConfigRequest{}))
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if res.Msg.Config.Paths.ScenariosDir != "test_scenarios" {
		t.Fatalf("ScenariosDir = %q, want test_scenarios", res.Msg.Config.Paths.ScenariosDir)
	}
	if res.Msg.Running.Paths.ScenariosDir != "boot_scenarios" {
		t.Fatalf("running ScenariosDir = %q, want boot_scenarios", res.Msg.Running.Paths.ScenariosDir)
	}
	// The listener is reported like every other key, so Settings can edit it.
	if res.Msg.Config.Api.Address != "0.0.0.0:9090" {
		t.Fatalf("Api.Address = %q, want 0.0.0.0:9090", res.Msg.Config.Api.Address)
	}
}

// TestControlHandlerPutConfig checks a successful edit's updates and list
// updates reach Control unchanged (a list entry with a comma stays whole) and
// the resulting saved config crosses the wire intact.
func TestControlHandlerPutConfig(t *testing.T) {
	var gotUpdates map[string]string
	var gotLists map[string][]string
	var gotRemovals []string
	ctrl := &fakeControl{
		putConfigFn: func(_ context.Context, updates map[string]string, lists map[string][]string, removals []string) (orchestration.ResolvedConfig, error) {
			gotUpdates = updates
			gotLists = lists
			gotRemovals = removals
			return orchestration.ResolvedConfig{AppConfig: &config.AppConfig{Logging: config.Logging{Level: "debug"}}}, nil
		},
	}
	client := newTestClient(t, ctrl)

	res, err := client.PutConfig(context.Background(), connect.NewRequest(&heraclesv1.PutConfigRequest{
		Updates: map[string]string{"logging.level": "debug"},
		ListUpdates: map[string]*heraclesv1.ConfigList{
			"diagnostics.wireless_binaries": {Items: []string{"iw", "a,b"}},
		},
		Removals: []string{"hardware.ports.old"},
	}))
	if err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	if gotUpdates["logging.level"] != "debug" {
		t.Fatalf("Control.PutConfig received updates = %v, want logging.level=debug", gotUpdates)
	}
	if got := gotLists["diagnostics.wireless_binaries"]; len(got) != 2 || got[1] != "a,b" {
		t.Fatalf("Control.PutConfig received lists = %v, want [iw a,b]", gotLists)
	}
	if len(gotRemovals) != 1 || gotRemovals[0] != "hardware.ports.old" {
		t.Fatalf("Control.PutConfig received removals = %v, want [hardware.ports.old]", gotRemovals)
	}
	if res.Msg.Config.Logging.Level != "debug" {
		t.Fatalf("PutConfig response Config.Logging.Level = %q, want debug", res.Msg.Config.Logging.Level)
	}
}

// TestControlHandlerPutConfigRejected checks a Control-layer rejection (an
// unknown path, an invalid value) is reported as CodeInvalidArgument, not
// controlError's CodeInternal default -- the caller sent a bad edit, the
// server did not fail.
func TestControlHandlerPutConfigRejected(t *testing.T) {
	ctrl := &fakeControl{
		putConfigFn: func(context.Context, map[string]string, map[string][]string, []string) (orchestration.ResolvedConfig, error) {
			return orchestration.ResolvedConfig{}, errors.New("config: path \"nope.nope\": unknown field")
		},
	}
	client := newTestClient(t, ctrl)

	_, err := client.PutConfig(context.Background(), connect.NewRequest(&heraclesv1.PutConfigRequest{
		Updates: map[string]string{"nope.nope": "x"},
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("PutConfig error code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

// TestControlHandlerPutConfigSaveFailureIsInternal checks a genuine
// host-level fault persisting config.toml (orchestration.ErrConfigSaveFailed)
// is reported as CodeInternal, unlike every other PutConfig rejection above
// -- the caller's edit was valid, the server failed to durably apply it.
func TestControlHandlerPutConfigSaveFailureIsInternal(t *testing.T) {
	ctrl := &fakeControl{
		putConfigFn: func(context.Context, map[string]string, map[string][]string, []string) (orchestration.ResolvedConfig, error) {
			return orchestration.ResolvedConfig{}, fmt.Errorf("%w: %w", orchestration.ErrConfigSaveFailed, errors.New("permission denied"))
		},
	}
	client := newTestClient(t, ctrl)

	_, err := client.PutConfig(context.Background(), connect.NewRequest(&heraclesv1.PutConfigRequest{
		Updates: map[string]string{"logging.level": "debug"},
	}))
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("PutConfig error code = %v, want Internal", connect.CodeOf(err))
	}
}

// TestListDockerResourcesOverWire checks the wire response carries every
// kind of the Control layer's inventory, and that a Control failure is mapped
// through controlError (Internal, the default for an unrecognised error).
func TestListDockerResourcesOverWire(t *testing.T) {
	inv := orchestration.DockerInventory{
		Containers: []orchestration.HostContainer{{ID: "c1", Name: "heracles-h1-demo-plc1", Status: "Up 2 hours", SizeBytes: 64, IsHeracles: true, Home: "h1", ThisHome: true, Scenario: "demo", Node: "plc1"}, {ID: "c2", Name: "other"}},
		Images:     []orchestration.HostImage{{ID: "i1", Repository: "heracles/node-runner", Tag: "test", SizeBytes: 2048, InUse: true}},
		Volumes:    []orchestration.HostVolume{{Name: "v1", Driver: "local", SizeBytes: -1, InUse: true, Home: "h1", ThisHome: true, Scenario: "demo"}},
		Networks:   []orchestration.HostNetwork{{ID: "n1", Name: "bridge", Builtin: true}, {ID: "n2", Name: "heracles-h2-demo-net", IsHeracles: true, Home: "h2", Scenario: "demo", InUse: true}},
		BuildCache: orchestration.BuildCache{Records: 3, SizeBytes: 900, ReclaimableBytes: 600},
	}
	ctrl := &fakeControl{listDockerFn: func(context.Context) (orchestration.DockerInventory, error) { return inv, nil }}
	client := newTestClient(t, ctrl)

	resp, err := client.ListDockerResources(context.Background(), connect.NewRequest(&heraclesv1.ListDockerResourcesRequest{}))
	if err != nil {
		t.Fatalf("ListDockerResources: %v", err)
	}
	m := resp.Msg
	if len(m.Containers) != 2 || m.Containers[0].Id != "c1" || m.Containers[0].SizeBytes != 64 || !m.Containers[0].IsHeracles {
		t.Fatalf("containers = %+v", m.Containers)
	}
	// A labelled resource names its scenario and node; an unlabelled one is empty
	if c := m.Containers; c[0].GetScenarioId() != "demo" || c[0].GetNode() != "plc1" || c[1].GetScenarioId() != "" || c[1].GetNode() != "" {
		t.Fatalf("container owners = %+v", c)
	}
	// Each resource names its home and whether it is the answering instance's
	if c := m.Containers; c[0].GetHomeId() != "h1" || !c[0].GetThisHome() || c[1].GetHomeId() != "" || c[1].GetThisHome() {
		t.Fatalf("container homes = %+v", c)
	}
	if v, n := m.Volumes[0], m.Networks[1]; v.GetHomeId() != "h1" || !v.GetThisHome() || n.GetHomeId() != "h2" || n.GetThisHome() {
		t.Fatalf("volume home = %+v, network home = %+v", v, n)
	}
	if len(m.Images) != 1 || m.Images[0].SizeBytes != 2048 || !m.Images[0].InUse {
		t.Fatalf("images = %+v", m.Images)
	}
	if len(m.Volumes) != 1 || m.Volumes[0].Name != "v1" || m.Volumes[0].SizeBytes != -1 || !m.Volumes[0].InUse || m.Volumes[0].GetScenarioId() != "demo" {
		t.Fatalf("volumes = %+v", m.Volumes)
	}
	if n := m.Networks; len(n) != 2 || n[0].Id != "n1" || !n[0].Builtin || n[0].GetScenarioId() != "" || n[0].GetInUse() ||
		n[1].GetScenarioId() != "demo" || !n[1].GetInUse() || !n[1].GetIsHeracles() {
		t.Fatalf("networks = %+v", m.Networks)
	}
	if b := m.BuildCache; b.GetRecords() != 3 || b.GetSizeBytes() != 900 || b.GetReclaimableBytes() != 600 {
		t.Fatalf("build cache = %+v", b)
	}
}

func TestListDockerResourcesError(t *testing.T) {
	ctrl := &fakeControl{listDockerFn: func(context.Context) (orchestration.DockerInventory, error) {
		return orchestration.DockerInventory{}, errors.New("daemon unreachable")
	}}
	client := newTestClient(t, ctrl)

	_, err := client.ListDockerResources(context.Background(), connect.NewRequest(&heraclesv1.ListDockerResourcesRequest{}))
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", connect.CodeOf(err))
	}
}

// TestPruneDockerOverWire checks every wire kind reaches Control and the
// result maps back, while an unspecified kind is refused.
func TestPruneDockerOverWire(t *testing.T) {
	var gotKind orchestration.DockerResourceKind
	ctrl := &fakeControl{pruneFn: func(_ context.Context, kind orchestration.DockerResourceKind) (orchestration.PruneResult, error) {
		gotKind = kind
		return orchestration.PruneResult{Deleted: 3, SpaceReclaimedBytes: 4096}, nil
	}}
	client := newTestClient(t, ctrl)

	for wire, want := range dockerKinds {
		resp, err := client.PruneDocker(context.Background(), connect.NewRequest(&heraclesv1.PruneDockerRequest{Kind: wire}))
		if err != nil {
			t.Fatalf("PruneDocker(%v): %v", wire, err)
		}
		if gotKind != want {
			t.Fatalf("PruneDocker(%v) reached Control as %q", wire, gotKind)
		}
		if resp.Msg.Deleted != 3 || resp.Msg.SpaceReclaimedBytes != 4096 {
			t.Fatalf("PruneDocker response = %+v", resp.Msg)
		}
	}
	if len(dockerKinds) != 5 {
		t.Fatalf("dockerKinds maps %d kinds, want every one but the unspecified", len(dockerKinds))
	}
	_, err := client.PruneDocker(context.Background(), connect.NewRequest(&heraclesv1.PruneDockerRequest{}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("unspecified kind: code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

// TestPruneDockerError checks a daemon failure is Internal.
func TestPruneDockerError(t *testing.T) {
	ctrl := &fakeControl{pruneFn: func(context.Context, orchestration.DockerResourceKind) (orchestration.PruneResult, error) {
		return orchestration.PruneResult{}, errors.New("prune boom")
	}}
	client := newTestClient(t, ctrl)
	req := &heraclesv1.PruneDockerRequest{Kind: heraclesv1.DockerResourceKind_DOCKER_RESOURCE_KIND_IMAGES}
	if _, err := client.PruneDocker(context.Background(), connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", connect.CodeOf(err))
	}
}

// TestRemoveDockerVolumeAndNetworkOverWire checks the volume's name and the
// network's id reach Control, and an empty one is refused.
func TestRemoveDockerVolumeAndNetworkOverWire(t *testing.T) {
	ctrl := &fakeControl{}
	client := newTestClient(t, ctrl)

	if _, err := client.RemoveDockerVolume(context.Background(), connect.NewRequest(&heraclesv1.RemoveDockerVolumeRequest{Name: "data"})); err != nil || ctrl.removedVolume != "data" {
		t.Fatalf("RemoveDockerVolume = %v, removed %q", err, ctrl.removedVolume)
	}
	if _, err := client.RemoveDockerNetwork(context.Background(), connect.NewRequest(&heraclesv1.RemoveDockerNetworkRequest{Id: "n1"})); err != nil || ctrl.removedNetwork != "n1" {
		t.Fatalf("RemoveDockerNetwork = %v, removed %q", err, ctrl.removedNetwork)
	}
	if _, err := client.RemoveDockerVolume(context.Background(), connect.NewRequest(&heraclesv1.RemoveDockerVolumeRequest{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("empty volume name: code = %v, want InvalidArgument", connect.CodeOf(err))
	}
	if _, err := client.RemoveDockerNetwork(context.Background(), connect.NewRequest(&heraclesv1.RemoveDockerNetworkRequest{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("empty network id: code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

func TestRemoveDockerContainerOverWire(t *testing.T) {
	var gotID string
	ctrl := &fakeControl{removeContainerFn: func(_ context.Context, id string) error {
		gotID = id
		return nil
	}}
	client := newTestClient(t, ctrl)

	_, err := client.RemoveDockerContainer(context.Background(), connect.NewRequest(&heraclesv1.RemoveDockerContainerRequest{Id: "abc123"}))
	if err != nil {
		t.Fatalf("RemoveDockerContainer: %v", err)
	}
	if gotID != "abc123" {
		t.Fatalf("id reached Control as %q, want abc123", gotID)
	}
}

func TestRemoveDockerContainerError(t *testing.T) {
	ctrl := &fakeControl{removeContainerFn: func(context.Context, string) error {
		return errors.New("remove boom")
	}}
	client := newTestClient(t, ctrl)

	_, err := client.RemoveDockerContainer(context.Background(), connect.NewRequest(&heraclesv1.RemoveDockerContainerRequest{Id: "abc123"}))
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", connect.CodeOf(err))
	}
}

func TestRemoveDockerImageOverWire(t *testing.T) {
	var gotID string
	ctrl := &fakeControl{removeImageFn: func(_ context.Context, id string) error {
		gotID = id
		return nil
	}}
	client := newTestClient(t, ctrl)

	_, err := client.RemoveDockerImage(context.Background(), connect.NewRequest(&heraclesv1.RemoveDockerImageRequest{Id: "sha256:abc"}))
	if err != nil {
		t.Fatalf("RemoveDockerImage: %v", err)
	}
	if gotID != "sha256:abc" {
		t.Fatalf("id reached Control as %q, want sha256:abc", gotID)
	}
}

func TestRemoveDockerImageError(t *testing.T) {
	ctrl := &fakeControl{removeImageFn: func(context.Context, string) error {
		return errors.New("remove image boom")
	}}
	client := newTestClient(t, ctrl)

	_, err := client.RemoveDockerImage(context.Background(), connect.NewRequest(&heraclesv1.RemoveDockerImageRequest{Id: "sha256:abc"}))
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", connect.CodeOf(err))
	}
}

func closedEventChan() <-chan orchestration.Event {
	ch := make(chan orchestration.Event)
	close(ch)
	return ch
}

// newTestClient stands up the Connect handler over an in-memory HTTP server and
// returns a client wired to it, plus the server for cleanup.
func newTestClient(t *testing.T, ctrl orchestration.Control) heraclesv1connect.ControlServiceClient {
	t.Helper()
	mux := http.NewServeMux()
	path, handler := heraclesv1connect.NewControlServiceHandler(NewControlHandler(ctrl, 65536, slog.New(slog.DiscardHandler)))
	mux.Handle(path, handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return heraclesv1connect.NewControlServiceClient(srv.Client(), srv.URL)
}

// T3: Connect boundary.

func TestListOverWire(t *testing.T) {
	ctrl := &fakeControl{listFn: func(context.Context) ([]orchestration.Summary, error) {
		return []orchestration.Summary{
			{
				ID: "alpha", NodeCount: 2, LinkCount: 1, SignalCount: 3,
				Name: "Alpha", Description: "The alpha scenario.", Icon: "Gauge",
				RuntimeCounts:    []orchestration.RuntimeCount{{Runtime: "plant", Count: 2}},
				NodeTypes:        []orchestration.NodeTypeCount{{Type: "plant", Category: "field", Count: 2}},
				GitHubRepository: vcs.RemoteRepository{ID: 7, Owner: "org", Name: "plant"},
				Phase:            "running",
				UpdatedAt:        time.Unix(1700000000, 5).UTC(),
			},
			{ID: "bravo", Phase: "stopped"},
			{ID: "charlie", Phase: "failed", Failure: "deploy node \"plc\": image boom"},
		}, nil
	}}
	client := newTestClient(t, ctrl)

	resp, err := client.List(context.Background(), connect.NewRequest(&heraclesv1.ListRequest{}))
	if err != nil {
		t.Fatalf("List() = %v", err)
	}
	got := resp.Msg.GetSummaries()
	if len(got) != 3 {
		t.Fatalf("got %d summaries, want 3", len(got))
	}
	// The reason travels with the failed phase, and with no other
	if got[2].GetPhase() != "failed" || got[2].GetFailure() != "deploy node \"plc\": image boom" || got[0].GetFailure() != "" {
		t.Errorf("charlie phase = %q, failure = %q; alpha failure = %q", got[2].GetPhase(), got[2].GetFailure(), got[0].GetFailure())
	}
	if got[0].GetId() != "alpha" || got[0].GetNodeCount() != 2 || got[0].GetSignalCount() != 3 {
		t.Errorf("alpha summary = %+v", got[0])
	}
	if got[0].GetName() != "Alpha" || got[0].GetDescription() != "The alpha scenario." ||
		got[0].GetIcon() != "Gauge" {
		t.Errorf("alpha summary metadata = %+v", got[0])
	}
	rc := got[0].GetRuntimeCounts()
	if len(rc) != 1 || rc[0].GetRuntime() != "plant" || rc[0].GetCount() != 2 {
		t.Errorf("alpha runtime counts = %+v", rc)
	}
	if got[0].GetPhase() != "running" || !got[0].GetUpdatedAt().AsTime().Equal(time.Unix(1700000000, 5)) {
		t.Errorf("alpha phase = %q, updated_at = %v", got[0].GetPhase(), got[0].GetUpdatedAt())
	}
	// An unknown time stays unset on the wire, never the epoch
	if got[1].GetPhase() != "stopped" || got[1].GetUpdatedAt() != nil {
		t.Errorf("bravo phase = %q, updated_at = %v", got[1].GetPhase(), got[1].GetUpdatedAt())
	}
	nt := got[0].GetNodeTypes()
	if len(nt) != 1 || nt[0].GetType() != "plant" || nt[0].GetCategory() != "field" || nt[0].GetCount() != 2 {
		t.Errorf("alpha node types = %+v", nt)
	}
	if len(got[1].GetNodeTypes()) != 0 {
		t.Errorf("bravo node types = %+v, want none", got[1].GetNodeTypes())
	}
	if r := got[0].GetGithubRepository(); r.GetId() != 7 || r.GetOwner() != "org" || r.GetName() != "plant" {
		t.Errorf("alpha GitHub repository = %+v", r)
	}
	// A scenario without a GitHub remote carries none on the wire.
	if got[1].GithubRepository != nil {
		t.Errorf("bravo GitHub repository = %+v, want unset", got[1].GetGithubRepository())
	}
}

func TestStatusOverWire(t *testing.T) {
	ctrl := &fakeControl{statusFn: func(_ context.Context, id string) (orchestration.Status, error) {
		return orchestration.Status{
			ScenarioID: id,
			Phase:      "running",
			Nodes:      []orchestration.NodeStatus{{Name: "plc", Image: "openplc:latest", State: "running", Health: "unhealthy", ExitCode: 0, IP: "172.20.0.5"}},
			Links: []orchestration.LinkStatus{{
				A: "plc", B: "hmi",
			}},
		}, nil
	}}
	client := newTestClient(t, ctrl)

	resp, err := client.Status(context.Background(), connect.NewRequest(&heraclesv1.StatusRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("Status() = %v", err)
	}
	msg := resp.Msg
	if msg.GetScenarioId() != "demo" || msg.GetPhase() != "running" {
		t.Errorf("status header = %q/%q", msg.GetScenarioId(), msg.GetPhase())
	}
	if n := msg.GetNodes(); len(n) != 1 || n[0].GetImage() != "openplc:latest" ||
		n[0].GetState() != "running" || n[0].GetHealth() != "unhealthy" || n[0].GetIp() != "172.20.0.5" {
		t.Errorf("nodes = %+v", n)
	}
	l := msg.GetLinks()
	if len(l) != 1 || l[0].GetA() != "plc" || l[0].GetB() != "hmi" {
		t.Errorf("links = %+v", l)
	}
}

// TestStatusOfNotRunningScenarioIsNotAnError checks Status reports a
// not-running scenario (including one that was simply never deployed) as a
// normal empty-phase snapshot rather than an error -- a client polling
// Status has no way to know in advance whether the scenario it names is
// deployed, so treating that as an error would make every poll of an idle
// scenario fail (surfacing as a wire-level error status on every request,
// forever, for as long as the scenario stays undeployed).
func TestStatusOfNotRunningScenarioIsNotAnError(t *testing.T) {
	ctrl := &fakeControl{statusFn: func(_ context.Context, id string) (orchestration.Status, error) {
		return orchestration.Status{}, fmt.Errorf("scenario %q: %w", id, orchestration.ErrNotRunning)
	}}
	client := newTestClient(t, ctrl)

	resp, err := client.Status(context.Background(), connect.NewRequest(&heraclesv1.StatusRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("Status() of a not-running scenario = %v, want no error", err)
	}
	if resp.Msg.GetScenarioId() != "demo" || resp.Msg.GetPhase() != "" {
		t.Errorf("status = %+v, want scenario_id=demo, phase=\"\"", resp.Msg)
	}
	if len(resp.Msg.GetNodes()) != 0 || len(resp.Msg.GetLinks()) != 0 {
		t.Errorf("status = %+v, want no nodes/links", resp.Msg)
	}
}

func TestDeployStreamsEvents(t *testing.T) {
	ch := make(chan orchestration.Event, 2)
	ch <- orchestration.Event{Kind: orchestration.EventInfo, Scenario: "demo", Message: "starting", Time: time.Now()}
	ch <- orchestration.Event{Kind: orchestration.EventError, Scenario: "demo", Message: "boom", Time: time.Now()}
	close(ch)
	ctrl := &fakeControl{deployFn: func(context.Context, string) (<-chan orchestration.Event, error) {
		return ch, nil
	}}
	client := newTestClient(t, ctrl)

	stream, err := client.Deploy(context.Background(), connect.NewRequest(&heraclesv1.DeployRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	var msgs []*heraclesv1.Event
	for stream.Receive() {
		msgs = append(msgs, stream.Msg())
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("got %d events, want 2", len(msgs))
	}
	if msgs[0].GetMessage() != "starting" || msgs[0].GetKind() != heraclesv1.EventKind_EVENT_KIND_INFO {
		t.Errorf("event 0 = %+v", msgs[0])
	}
	if msgs[1].GetKind() != heraclesv1.EventKind_EVENT_KIND_ERROR {
		t.Errorf("event 1 kind = %v", msgs[1].GetKind())
	}
}

func TestBuildStreamsEvents(t *testing.T) {
	ch := make(chan orchestration.Event, 2)
	ch <- orchestration.Event{Kind: orchestration.EventInfo, Scenario: "demo", Message: "building heracles/node-runner:test", Time: time.Now()}
	ch <- orchestration.Event{Kind: orchestration.EventInfo, Scenario: "demo", Message: "build complete", Time: time.Now()}
	close(ch)
	var gotID string
	ctrl := &fakeControl{buildFn: func(_ context.Context, id string) (<-chan orchestration.Event, error) {
		gotID = id
		return ch, nil
	}}
	client := newTestClient(t, ctrl)

	stream, err := client.Build(context.Background(), connect.NewRequest(&heraclesv1.BuildRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("Build() = %v", err)
	}
	var msgs []*heraclesv1.Event
	for stream.Receive() {
		msgs = append(msgs, stream.Msg())
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if gotID != "demo" {
		t.Errorf("scenario id = %q, want demo", gotID)
	}
	if len(msgs) != 2 || msgs[1].GetMessage() != "build complete" {
		t.Fatalf("events = %+v", msgs)
	}
}

func TestLogsStreamsLines(t *testing.T) {
	var gotFollow bool
	var gotTail int
	var gotNode string
	ctrl := &fakeControl{logsFn: func(_ context.Context, _, node string, follow bool, tail int) (io.ReadCloser, error) {
		gotNode, gotFollow, gotTail = node, follow, tail
		return io.NopCloser(strings.NewReader("line one\nline two\n")), nil
	}}
	client := newTestClient(t, ctrl)

	stream, err := client.Logs(context.Background(), connect.NewRequest(&heraclesv1.LogsRequest{
		ScenarioId: "demo", Node: "plc1", Follow: true, Tail: 50,
	}))
	if err != nil {
		t.Fatalf("Logs() = %v", err)
	}
	var lines []string
	for stream.Receive() {
		lines = append(lines, stream.Msg().GetText())
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if len(lines) != 2 || lines[0] != "line one" || lines[1] != "line two" {
		t.Fatalf("log lines = %v, want [line one, line two]", lines)
	}
	if gotNode != "plc1" || !gotFollow || gotTail != 50 {
		t.Errorf("args passed: node=%q follow=%v tail=%d; want plc1, true, 50", gotNode, gotFollow, gotTail)
	}
}

func TestMetricsOverWire(t *testing.T) {
	var gotID, gotNode string
	ctrl := &fakeControl{metricsFn: func(_ context.Context, id, node string) (orchestration.NodeMetrics, error) {
		gotID, gotNode = id, node
		return orchestration.NodeMetrics{
			Node: node, CPUPercent: 12.5, MemBytes: 4096, MemLimitBytes: 8192,
			NetRxBytes: 10, NetTxBytes: 20, UptimeSeconds: 42,
		}, nil
	}}
	client := newTestClient(t, ctrl)

	resp, err := client.Metrics(context.Background(), connect.NewRequest(&heraclesv1.MetricsRequest{ScenarioId: "demo", Node: "plc1"}))
	if err != nil {
		t.Fatalf("Metrics() = %v", err)
	}
	if gotID != "demo" || gotNode != "plc1" {
		t.Errorf("args: id=%q node=%q", gotID, gotNode)
	}
	m := resp.Msg
	if m.GetNode() != "plc1" || m.GetCpuPercent() != 12.5 || m.GetMemBytes() != 4096 ||
		m.GetNetRxBytes() != 10 || m.GetUptimeSeconds() != 42 {
		t.Errorf("metrics = %+v", m)
	}

	// An empty node is rejected before reaching the control plane.
	_, err = client.Metrics(context.Background(), connect.NewRequest(&heraclesv1.MetricsRequest{ScenarioId: "demo", Node: " "}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("Metrics empty node: code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

func TestLinkDiagnosticsOverWire(t *testing.T) {
	var gotID, gotNode, gotIface string
	ctrl := &fakeControl{linkDiagFn: func(_ context.Context, id, node, iface string) (orchestration.LinkDiagnostics, error) {
		gotID, gotNode, gotIface = id, node, iface
		return orchestration.LinkDiagnostics{TxPackets: 10, RxPackets: 8, TxDropped: 1, RxDropped: 0}, nil
	}}
	client := newTestClient(t, ctrl)

	resp, err := client.LinkDiagnostics(context.Background(), connect.NewRequest(&heraclesv1.LinkDiagnosticsRequest{ScenarioId: "demo", Node: "plc1", Iface: "eth1"}))
	if err != nil {
		t.Fatalf("LinkDiagnostics() = %v", err)
	}
	if gotID != "demo" || gotNode != "plc1" || gotIface != "eth1" {
		t.Errorf("args: id=%q node=%q iface=%q", gotID, gotNode, gotIface)
	}
	d := resp.Msg
	if d.GetTxPackets() != 10 || d.GetRxPackets() != 8 || d.GetTxDropped() != 1 {
		t.Errorf("diagnostics = %+v", d)
	}

	// An empty iface is rejected before reaching the control plane.
	_, err = client.LinkDiagnostics(context.Background(), connect.NewRequest(&heraclesv1.LinkDiagnosticsRequest{ScenarioId: "demo", Node: "plc1", Iface: " "}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("LinkDiagnostics empty iface: code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

// TestConditionLinkOverWire checks a change reaches Control with both
// directions converted, an unset direction as zero, a missing iface is
// refused before it, and Control's refusals map to their codes.
func TestConditionLinkOverWire(t *testing.T) {
	var gotID, gotNode, gotIface string
	var gotOut, gotIn schema.Conditioning
	ctrl := &fakeControl{conditionLinkFn: func(_ context.Context, id, node, iface string, out, in schema.Conditioning) error {
		gotID, gotNode, gotIface, gotOut, gotIn = id, node, iface, out, in
		switch iface {
		case "eth9":
			return orchestration.ErrLinkNotFound
		case "eth8":
			return orchestration.ErrInvalidConditioning
		}
		return nil
	}}
	client := newTestClient(t, ctrl)
	ctx := context.Background()

	// A change with one direction set
	out := &heraclesv1.LinkConditioning{Delay: durationpb.New(300 * time.Millisecond), LossPercent: 2, RateBitsPerSec: 256000}
	if _, err := client.ConditionLink(ctx, connect.NewRequest(&heraclesv1.ConditionLinkRequest{ScenarioId: "demo", Node: "rtu", Iface: "eth1", Outbound: out})); err != nil {
		t.Fatalf("ConditionLink() = %v", err)
	}
	wantOut := schema.Conditioning{Delay: 300 * time.Millisecond, LossPercent: 2, RateBitsPerSec: 256000}
	if gotID != "demo" || gotNode != "rtu" || gotIface != "eth1" || gotOut != wantOut || !gotIn.IsZero() {
		t.Fatalf("args: id=%q node=%q iface=%q out=%+v in=%+v", gotID, gotNode, gotIface, gotOut, gotIn)
	}

	// Refusals and their codes
	cases := map[string]struct {
		iface string
		code  connect.Code
	}{
		"empty iface":   {" ", connect.CodeInvalidArgument},
		"no link":       {"eth9", connect.CodeNotFound},
		"invalid value": {"eth8", connect.CodeInvalidArgument},
	}
	for name, tc := range cases {
		_, err := client.ConditionLink(ctx, connect.NewRequest(&heraclesv1.ConditionLinkRequest{ScenarioId: "demo", Node: "rtu", Iface: tc.iface}))
		if connect.CodeOf(err) != tc.code {
			t.Errorf("%s: code = %v, want %v", name, connect.CodeOf(err), tc.code)
		}
	}
}

func TestSignalDiagnosticsOverWire(t *testing.T) {
	var gotID, gotSignal string
	ctrl := &fakeControl{signalDiagFn: func(_ context.Context, id, signalID string) (orchestration.SignalDiagnostics, error) {
		gotID, gotSignal = id, signalID
		return orchestration.SignalDiagnostics{Value: 3.5, Seq: 7}, nil
	}}
	client := newTestClient(t, ctrl)

	resp, err := client.SignalDiagnostics(context.Background(), connect.NewRequest(&heraclesv1.SignalDiagnosticsRequest{ScenarioId: "demo", SignalId: "temp"}))
	if err != nil {
		t.Fatalf("SignalDiagnostics() = %v", err)
	}
	if gotID != "demo" || gotSignal != "temp" {
		t.Errorf("args: id=%q signal=%q", gotID, gotSignal)
	}
	d := resp.Msg
	if d.GetValue() != 3.5 || d.GetSeq() != 7 {
		t.Errorf("diagnostics = %+v", d)
	}

	// An empty signal_id is rejected before reaching the control plane.
	_, err = client.SignalDiagnostics(context.Background(), connect.NewRequest(&heraclesv1.SignalDiagnosticsRequest{ScenarioId: "demo", SignalId: " "}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("SignalDiagnostics empty signal_id: code = %v, want InvalidArgument", connect.CodeOf(err))
	}

	// ErrSignalNotFound maps to NotFound.
	ctrl.signalDiagFn = func(context.Context, string, string) (orchestration.SignalDiagnostics, error) {
		return orchestration.SignalDiagnostics{}, orchestration.ErrSignalNotFound
	}
	_, err = client.SignalDiagnostics(context.Background(), connect.NewRequest(&heraclesv1.SignalDiagnosticsRequest{ScenarioId: "demo", SignalId: "missing"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("SignalDiagnostics unknown signal: code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestHealthOverWire(t *testing.T) {
	ctrl := &fakeControl{healthFn: func(context.Context) ([]orchestration.Check, error) {
		return []orchestration.Check{
			{ID: "docker", OK: true, Detail: "daemon reachable"},
			{ID: "scenarios", OK: false, Detail: "missing dir"},
		}, nil
	}}
	client := newTestClient(t, ctrl)

	resp, err := client.Health(context.Background(), connect.NewRequest(&heraclesv1.HealthRequest{}))
	if err != nil {
		t.Fatalf("Health() = %v", err)
	}
	checks := resp.Msg.GetChecks()
	if len(checks) != 2 {
		t.Fatalf("got %d checks, want 2", len(checks))
	}
	if checks[0].GetId() != "docker" || !checks[0].GetOk() {
		t.Errorf("docker check = %+v", checks[0])
	}
	if checks[1].GetId() != "scenarios" || checks[1].GetOk() || checks[1].GetDetail() != "missing dir" {
		t.Errorf("scenarios check = %+v", checks[1])
	}
}

func TestNodeActionsOverWire(t *testing.T) {
	var gotID, gotNode, gotOp string
	ctrl := &fakeControl{
		restartFn: func(_ context.Context, id, node string) error {
			gotID, gotNode, gotOp = id, node, "restart"
			return nil
		},
		stopNodeFn: func(_ context.Context, id, node string) error {
			gotID, gotNode, gotOp = id, node, "stop"
			return nil
		},
		removeNodeFn: func(_ context.Context, id, node string) error {
			gotID, gotNode, gotOp = id, node, "remove"
			return nil
		},
	}
	client := newTestClient(t, ctrl)

	if _, err := client.RestartNode(context.Background(), connect.NewRequest(&heraclesv1.RestartNodeRequest{ScenarioId: "demo", Node: "plc1"})); err != nil {
		t.Fatalf("RestartNode() = %v", err)
	}
	if gotOp != "restart" || gotID != "demo" || gotNode != "plc1" {
		t.Errorf("restart args: op=%q id=%q node=%q", gotOp, gotID, gotNode)
	}

	if _, err := client.StopNode(context.Background(), connect.NewRequest(&heraclesv1.StopNodeRequest{ScenarioId: "demo", Node: "hmi"})); err != nil {
		t.Fatalf("StopNode() = %v", err)
	}
	if gotOp != "stop" || gotNode != "hmi" {
		t.Errorf("stop args: op=%q node=%q", gotOp, gotNode)
	}

	if _, err := client.RemoveNode(context.Background(), connect.NewRequest(&heraclesv1.RemoveNodeRequest{ScenarioId: "demo", Node: "sim1"})); err != nil {
		t.Fatalf("RemoveNode() = %v", err)
	}
	if gotOp != "remove" || gotNode != "sim1" {
		t.Errorf("remove args: op=%q node=%q", gotOp, gotNode)
	}

	// An empty node is rejected before reaching the control plane.
	_, err := client.RestartNode(context.Background(), connect.NewRequest(&heraclesv1.RestartNodeRequest{ScenarioId: "demo", Node: "  "}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("RestartNode empty node: code = %v, want InvalidArgument", connect.CodeOf(err))
	}
	_, err = client.RemoveNode(context.Background(), connect.NewRequest(&heraclesv1.RemoveNodeRequest{ScenarioId: "  ", Node: "sim1"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("RemoveNode empty scenario_id: code = %v, want InvalidArgument", connect.CodeOf(err))
	}

	// A not-running scenario maps to NotFound.
	downCtrl := &fakeControl{stopNodeFn: func(_ context.Context, id, _ string) error {
		return fmt.Errorf("scenario %q: %w", id, orchestration.ErrNotRunning)
	}}
	_, err = newTestClient(t, downCtrl).StopNode(context.Background(), connect.NewRequest(&heraclesv1.StopNodeRequest{ScenarioId: "demo", Node: "plc1"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("StopNode not-running: code = %v, want NotFound", connect.CodeOf(err))
	}
}

// TestSnapshotOverWire checks Snapshot/RestoreSnapshot forward their three
// arguments and map errors the same way the other node actions do.
func TestSnapshotOverWire(t *testing.T) {
	var gotID, gotNode, gotName, gotOp string
	ctrl := &fakeControl{
		snapshotFn: func(_ context.Context, id, node, name string) error {
			gotID, gotNode, gotName, gotOp = id, node, name, "snapshot"
			return nil
		},
		restoreFn: func(_ context.Context, id, node, name string) error {
			gotID, gotNode, gotName, gotOp = id, node, name, "restore"
			return nil
		},
	}
	client := newTestClient(t, ctrl)

	if _, err := client.Snapshot(context.Background(), connect.NewRequest(&heraclesv1.SnapshotRequest{ScenarioId: "demo", Node: "vm1", Name: "episode-1"})); err != nil {
		t.Fatalf("Snapshot() = %v", err)
	}
	if gotOp != "snapshot" || gotID != "demo" || gotNode != "vm1" || gotName != "episode-1" {
		t.Errorf("snapshot args: op=%q id=%q node=%q name=%q", gotOp, gotID, gotNode, gotName)
	}

	if _, err := client.RestoreSnapshot(context.Background(), connect.NewRequest(&heraclesv1.RestoreSnapshotRequest{ScenarioId: "demo", Node: "vm1", Name: "episode-1"})); err != nil {
		t.Fatalf("RestoreSnapshot() = %v", err)
	}
	if gotOp != "restore" || gotName != "episode-1" {
		t.Errorf("restore args: op=%q name=%q", gotOp, gotName)
	}

	// An empty name is rejected before reaching the control plane.
	_, err := client.Snapshot(context.Background(), connect.NewRequest(&heraclesv1.SnapshotRequest{ScenarioId: "demo", Node: "vm1", Name: "  "}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("Snapshot empty name: code = %v, want InvalidArgument", connect.CodeOf(err))
	}

	// A non-vm node maps to FailedPrecondition.
	notVMCtrl := &fakeControl{snapshotFn: func(_ context.Context, id, _, _ string) error {
		return fmt.Errorf("scenario %q: %w", id, orchestration.ErrNotAVMNode)
	}}
	_, err = newTestClient(t, notVMCtrl).Snapshot(context.Background(), connect.NewRequest(&heraclesv1.SnapshotRequest{ScenarioId: "demo", Node: "plc1", Name: "episode-1"}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("Snapshot not-a-vm: code = %v, want FailedPrecondition", connect.CodeOf(err))
	}

	// A vm whose monitor is not up yet maps to Unavailable: retry later.
	bootingCtrl := &fakeControl{restoreFn: func(_ context.Context, id, _, _ string) error {
		return fmt.Errorf("scenario %q: %w", id, orchestration.ErrVMNotReady)
	}}
	_, err = newTestClient(t, bootingCtrl).RestoreSnapshot(context.Background(), connect.NewRequest(&heraclesv1.RestoreSnapshotRequest{ScenarioId: "demo", Node: "vm1", Name: "episode-1"}))
	if connect.CodeOf(err) != connect.CodeUnavailable || !strings.Contains(err.Error(), "try again when the vm has booted") {
		t.Errorf("RestoreSnapshot on a booting vm = %v, want Unavailable naming the wait", err)
	}
}

// TestSnapshotNameRefusals checks a name QMP would not read as one literal
// argument is InvalidArgument on both calls, before the control plane.
func TestSnapshotNameRefusals(t *testing.T) {
	called := false
	ctrl := &fakeControl{
		snapshotFn: func(context.Context, string, string, string) error { called = true; return nil },
		restoreFn:  func(context.Context, string, string, string) error { called = true; return nil },
	}
	client := newTestClient(t, ctrl)
	for name, raw := range map[string]string{
		"empty":            "  ",
		"inner space":      "two words",
		"tab":              "a\tb",
		"control":          "a\x01b",
		"leading quote":    `"snap`,
		"non-breaking gap": "a\u00a0b",
		"all digits":       "1",
		"long digits":      "0042",
	} {
		_, snapErr := client.Snapshot(context.Background(), connect.NewRequest(&heraclesv1.SnapshotRequest{ScenarioId: "demo", Node: "vm1", Name: raw}))
		_, restoreErr := client.RestoreSnapshot(context.Background(), connect.NewRequest(&heraclesv1.RestoreSnapshotRequest{ScenarioId: "demo", Node: "vm1", Name: raw}))
		if connect.CodeOf(snapErr) != connect.CodeInvalidArgument || connect.CodeOf(restoreErr) != connect.CodeInvalidArgument {
			t.Errorf("%s: Snapshot = %v, RestoreSnapshot = %v, want InvalidArgument", name, snapErr, restoreErr)
		}
	}
	if called {
		t.Error("a refused name reached the control plane")
	}
	// An all-digit name says why: QEMU would read it as a snapshot id.
	_, err := client.Snapshot(context.Background(), connect.NewRequest(&heraclesv1.SnapshotRequest{ScenarioId: "demo", Node: "vm1", Name: "1"}))
	if want := `snapshot name "1" is all digits; QEMU would match it against snapshot ids, so use a name with a letter`; connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), want) {
		t.Errorf("Snapshot(1) = %v, want InvalidArgument %q", err, want)
	}
	// A digit with a letter is a name.
	if _, err := client.Snapshot(context.Background(), connect.NewRequest(&heraclesv1.SnapshotRequest{ScenarioId: "demo", Node: "vm1", Name: "v1"})); err != nil {
		t.Errorf("Snapshot(v1) = %v, want accepted", err)
	}
	// Surrounding blanks are trimmed and an inner quote is a plain character.
	if _, err := client.Snapshot(context.Background(), connect.NewRequest(&heraclesv1.SnapshotRequest{ScenarioId: "demo", Node: "vm1", Name: ` it's `})); err != nil {
		t.Errorf("Snapshot(it's) = %v, want accepted", err)
	}
}

func TestPauseResumeOverWire(t *testing.T) {
	var gotID, gotOp string
	ctrl := &fakeControl{
		pauseFn: func(_ context.Context, id string) error {
			gotID, gotOp = id, "pause"
			return nil
		},
		resumeFn: func(_ context.Context, id string) error {
			gotID, gotOp = id, "resume"
			return nil
		},
	}
	client := newTestClient(t, ctrl)

	if _, err := client.Pause(context.Background(), connect.NewRequest(&heraclesv1.PauseRequest{ScenarioId: "demo"})); err != nil {
		t.Fatalf("Pause() = %v", err)
	}
	if gotOp != "pause" || gotID != "demo" {
		t.Errorf("pause args: op=%q id=%q", gotOp, gotID)
	}

	if _, err := client.Resume(context.Background(), connect.NewRequest(&heraclesv1.ResumeRequest{ScenarioId: "demo"})); err != nil {
		t.Fatalf("Resume() = %v", err)
	}
	if gotOp != "resume" || gotID != "demo" {
		t.Errorf("resume args: op=%q id=%q", gotOp, gotID)
	}

	// An empty scenario id is rejected before reaching the control plane.
	_, err := client.Pause(context.Background(), connect.NewRequest(&heraclesv1.PauseRequest{ScenarioId: "  "}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("Pause empty id: code = %v, want InvalidArgument", connect.CodeOf(err))
	}

	// A scenario that is not paused maps Resume to FailedPrecondition.
	notPaused := &fakeControl{resumeFn: func(_ context.Context, id string) error {
		return fmt.Errorf("scenario %q: %w", id, orchestration.ErrNotPaused)
	}}
	_, err = newTestClient(t, notPaused).Resume(context.Background(), connect.NewRequest(&heraclesv1.ResumeRequest{ScenarioId: "demo"}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("Resume not-paused: code = %v, want FailedPrecondition", connect.CodeOf(err))
	}
}

func TestErrorCodesOverWire(t *testing.T) {
	ctrl := &fakeControl{
		deployFn: func(_ context.Context, id string) (<-chan orchestration.Event, error) {
			return nil, fmt.Errorf("scenario %q: %w", id, orchestration.ErrAlreadyRunning)
		},
	}
	client := newTestClient(t, ctrl)
	ctx := context.Background()

	// For a server-streaming RPC the handler's error surfaces when the client
	// drains the stream, not on the opening call.
	stream, err := client.Deploy(ctx, connect.NewRequest(&heraclesv1.DeployRequest{ScenarioId: "demo"}))
	if err == nil {
		for stream.Receive() { //nolint:revive // draining to reach the terminal error
		}
		err = stream.Err()
	}
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("Deploy already-running: code = %v, want AlreadyExists", connect.CodeOf(err))
	}

	// Status is the one operation where ErrNotRunning is the answer, not an
	// error: see TestStatusOfNotRunningScenarioIsNotAnError below.

	_, err = client.Status(ctx, connect.NewRequest(&heraclesv1.StatusRequest{ScenarioId: "  "}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("Status empty id: code = %v, want InvalidArgument", connect.CodeOf(err))
	}

	// Logs of an unknown node maps to NotFound; the error surfaces on drain.
	nodeCtrl := &fakeControl{logsFn: func(_ context.Context, _, node string, _ bool, _ int) (io.ReadCloser, error) {
		return nil, fmt.Errorf("node %q: %w", node, orchestration.ErrNodeNotFound)
	}}
	logStream, lerr := newTestClient(t, nodeCtrl).Logs(ctx, connect.NewRequest(&heraclesv1.LogsRequest{ScenarioId: "demo", Node: "ghost"}))
	if lerr == nil {
		for logStream.Receive() { //nolint:revive // draining to reach the terminal error
		}
		lerr = logStream.Err()
	}
	if connect.CodeOf(lerr) != connect.CodeNotFound {
		t.Errorf("Logs unknown node: code = %v, want NotFound", connect.CodeOf(lerr))
	}

	// Logs with an empty node is rejected before reaching the control plane.
	emptyStream, eerr := newTestClient(t, ctrl).Logs(ctx, connect.NewRequest(&heraclesv1.LogsRequest{ScenarioId: "demo", Node: "  "}))
	if eerr == nil {
		for emptyStream.Receive() { //nolint:revive // draining to reach the terminal error
		}
		eerr = emptyStream.Err()
	}
	if connect.CodeOf(eerr) != connect.CodeInvalidArgument {
		t.Errorf("Logs empty node: code = %v, want InvalidArgument", connect.CodeOf(eerr))
	}
}

func TestDestroyStreamsEvents(t *testing.T) {
	ch := make(chan orchestration.Event, 1)
	ch <- orchestration.Event{Kind: orchestration.EventInfo, Scenario: "demo", Message: "stopping", Time: time.Now()}
	close(ch)
	ctrl := &fakeControl{destroyFn: func(context.Context, string) (<-chan orchestration.Event, error) {
		return ch, nil
	}}
	stream, err := newTestClient(t, ctrl).Destroy(context.Background(), connect.NewRequest(&heraclesv1.DestroyRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	var msgs []*heraclesv1.Event
	for stream.Receive() {
		msgs = append(msgs, stream.Msg())
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if len(msgs) != 1 || msgs[0].GetMessage() != "stopping" {
		t.Fatalf("Destroy events = %+v, want one 'stopping'", msgs)
	}
}

func TestEventsStreamsEvents(t *testing.T) {
	ch := make(chan orchestration.Event, 1)
	ch <- orchestration.Event{Kind: orchestration.EventWarning, Scenario: "demo", Message: "tick", Time: time.Now()}
	close(ch)
	ctrl := &fakeControl{eventsFn: func(context.Context, string) (<-chan orchestration.Event, error) {
		return ch, nil
	}}
	stream, err := newTestClient(t, ctrl).Events(context.Background(), connect.NewRequest(&heraclesv1.EventsRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("Events() = %v", err)
	}
	var msgs []*heraclesv1.Event
	for stream.Receive() {
		msgs = append(msgs, stream.Msg())
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if len(msgs) != 1 || msgs[0].GetKind() != heraclesv1.EventKind_EVENT_KIND_WARNING {
		t.Fatalf("Events = %+v, want one warning", msgs)
	}
}

// TestStreamingErrorCodes checks the streaming RPCs map control errors and reject
// blank arguments before reaching the control plane. Each handler's error
// surfaces when the client drains the stream, not on the opening call.
func TestStreamingErrorCodes(t *testing.T) {
	ctx := context.Background()
	drain := func(recv func() bool, errf func() error) connect.Code {
		for recv() { //nolint:revive // draining to reach the terminal error
		}
		return connect.CodeOf(errf())
	}

	notRunning := &fakeControl{
		destroyFn: func(_ context.Context, id string) (<-chan orchestration.Event, error) {
			return nil, fmt.Errorf("scenario %q: %w", id, orchestration.ErrNotRunning)
		},
		eventsFn: func(_ context.Context, id string) (<-chan orchestration.Event, error) {
			return nil, fmt.Errorf("scenario %q: %w", id, orchestration.ErrNotRunning)
		},
	}
	client := newTestClient(t, notRunning)

	ds, _ := client.Destroy(ctx, connect.NewRequest(&heraclesv1.DestroyRequest{ScenarioId: "demo"}))
	if code := drain(ds.Receive, ds.Err); code != connect.CodeNotFound {
		t.Errorf("Destroy not-running: code = %v, want NotFound", code)
	}
	es, _ := client.Events(ctx, connect.NewRequest(&heraclesv1.EventsRequest{ScenarioId: "demo"}))
	if code := drain(es.Receive, es.Err); code != connect.CodeNotFound {
		t.Errorf("Events not-running: code = %v, want NotFound", code)
	}

	// Blank scenario ids are rejected with InvalidArgument across every streaming
	// RPC, before the control plane is consulted.
	blank := newTestClient(t, &fakeControl{})
	dblank, _ := blank.Destroy(ctx, connect.NewRequest(&heraclesv1.DestroyRequest{ScenarioId: " "}))
	if code := drain(dblank.Receive, dblank.Err); code != connect.CodeInvalidArgument {
		t.Errorf("Destroy blank id: code = %v, want InvalidArgument", code)
	}
	eblank, _ := blank.Events(ctx, connect.NewRequest(&heraclesv1.EventsRequest{ScenarioId: "\t"}))
	if code := drain(eblank.Receive, eblank.Err); code != connect.CodeInvalidArgument {
		t.Errorf("Events blank id: code = %v, want InvalidArgument", code)
	}
	depblank, _ := blank.Deploy(ctx, connect.NewRequest(&heraclesv1.DeployRequest{ScenarioId: ""}))
	if code := drain(depblank.Receive, depblank.Err); code != connect.CodeInvalidArgument {
		t.Errorf("Deploy blank id: code = %v, want InvalidArgument", code)
	}
	lblank, _ := blank.Logs(ctx, connect.NewRequest(&heraclesv1.LogsRequest{ScenarioId: "  ", Node: "n"}))
	if code := drain(lblank.Receive, lblank.Err); code != connect.CodeInvalidArgument {
		t.Errorf("Logs blank scenario id: code = %v, want InvalidArgument", code)
	}
	bblank, _ := blank.Build(ctx, connect.NewRequest(&heraclesv1.BuildRequest{ScenarioId: " "}))
	if code := drain(bblank.Receive, bblank.Err); code != connect.CodeInvalidArgument {
		t.Errorf("Build blank id: code = %v, want InvalidArgument", code)
	}
}

// TestListErrorOverWire checks a List failure maps to Internal (no sentinel).
func TestListErrorOverWire(t *testing.T) {
	ctrl := &fakeControl{listFn: func(context.Context) ([]orchestration.Summary, error) {
		return nil, errors.New("scenarios root unreadable")
	}}
	_, err := newTestClient(t, ctrl).List(context.Background(), connect.NewRequest(&heraclesv1.ListRequest{}))
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Errorf("List error: code = %v, want Internal", connect.CodeOf(err))
	}
}

// T1: relay loops (relay / forwardLogs) over a fake sender.

// countingEventSender records sent events and optionally fails after a count, so
// the relay's send-error path is exercised without a live Connect stream.
type countingEventSender struct {
	sent     int
	failAt   int // 1-based index of the send that fails; 0 never fails
	failWith error
}

func (s *countingEventSender) Send(*heraclesv1.Event) error {
	s.sent++
	if s.failAt != 0 && s.sent == s.failAt {
		return s.failWith
	}
	return nil
}

func TestForwardEventsSendError(t *testing.T) {
	ch := make(chan orchestration.Event, 2)
	ch <- orchestration.Event{Message: "one"}
	ch <- orchestration.Event{Message: "two"}
	close(ch)
	boom := errors.New("client gone")
	snd := &countingEventSender{failAt: 1, failWith: boom}
	if err := relay(context.Background(), ch, snd, toProtoEvent); !errors.Is(err, boom) {
		t.Fatalf("forwardEvents send error = %v, want %v", err, boom)
	}
	if snd.sent != 1 {
		t.Errorf("sent %d events, want 1 (stopped on send error)", snd.sent)
	}
}

func TestForwardEventsContextCancel(t *testing.T) {
	ch := make(chan orchestration.Event) // never closes, never sends
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := relay(ctx, ch, &countingEventSender{}, toProtoEvent); !errors.Is(err, context.Canceled) {
		t.Fatalf("relay cancelled = %v, want context.Canceled", err)
	}
}

// countingLogSender mirrors countingEventSender for log lines.
type countingLogSender struct {
	sent     int
	failAt   int
	failWith error
}

func (s *countingLogSender) Send(*heraclesv1.LogLine) error {
	s.sent++
	if s.failAt != 0 && s.sent == s.failAt {
		return s.failWith
	}
	return nil
}

// TestForwardLogsSplitsLongLines checks a line longer than the cap arrives
// in pieces and the lines after it still arrive.
func TestForwardLogsSplitsLongLines(t *testing.T) {
	snd := &recordingLogSender{}
	rc := io.NopCloser(strings.NewReader(strings.Repeat("x", 100) + "\nnext\n"))
	if err := forwardLogs(context.Background(), rc, 64, snd); err != nil {
		t.Fatalf("forwardLogs: %v", err)
	}
	if strings.Join(snd.lines, "|") != strings.Repeat("x", 64)+"|"+strings.Repeat("x", 36)+"|next" {
		t.Fatalf("lines = %q", snd.lines)
	}
}

// recordingLogSender keeps every line sent.
type recordingLogSender struct{ lines []string }

// Send records l.
func (s *recordingLogSender) Send(l *heraclesv1.LogLine) error {
	s.lines = append(s.lines, l.GetText())
	return nil
}

// TestForwardLogsSendError checks a failed send ends the relay with that error.
func TestForwardLogsSendError(t *testing.T) {
	boom := errors.New("client gone")
	snd := &countingLogSender{failAt: 1, failWith: boom}
	rc := io.NopCloser(strings.NewReader("a\nb\nc\n"))
	if err := forwardLogs(context.Background(), rc, 64, snd); !errors.Is(err, boom) {
		t.Fatalf("forwardLogs send error = %v, want %v", err, boom)
	}
	if snd.sent != 1 {
		t.Errorf("sent %d lines, want 1 (stopped on send error)", snd.sent)
	}
}

func TestForwardLogsScannerError(t *testing.T) {
	boom := errors.New("read fault")
	rc := io.NopCloser(&errReader{err: boom})
	err := forwardLogs(context.Background(), rc, 64, &countingLogSender{})
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("forwardLogs scanner error: code = %v, want Internal", connect.CodeOf(err))
	}
}

func TestForwardLogsContextCancel(t *testing.T) {
	// A reader that yields one line then blocks until ctx is cancelled, returning
	// EOF, so the scanner exits cleanly and the context error is what's reported.
	ctx, cancel := context.WithCancel(context.Background())
	rc := io.NopCloser(&blockingReader{ctx: ctx, first: "line\n"})
	go cancel()
	if err := forwardLogs(ctx, rc, 64, &countingLogSender{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("forwardLogs cancelled = %v, want context.Canceled", err)
	}
}

// closeTrackingCloser asserts forwardLogs always closes the reader it is given.
type closeTrackingCloser struct {
	io.Reader
	closed bool
}

func (c *closeTrackingCloser) Close() error { c.closed = true; return nil }

func TestForwardLogsClosesReader(t *testing.T) {
	rc := &closeTrackingCloser{Reader: strings.NewReader("x\n")}
	if err := forwardLogs(context.Background(), rc, 64, &countingLogSender{}); err != nil {
		t.Fatalf("forwardLogs = %v", err)
	}
	if !rc.closed {
		t.Error("forwardLogs did not close the reader")
	}
}

// errReader fails every Read, to drive the scanner-error path.
type errReader struct{ err error }

func (r *errReader) Read([]byte) (int, error) { return 0, r.err }

// blockingReader returns first once, then blocks until ctx is done and reports
// EOF, modelling a follow that the caller stops by cancelling its context.
type blockingReader struct {
	ctx   context.Context
	first string
	done  bool
}

func (r *blockingReader) Read(p []byte) (int, error) {
	if !r.done {
		r.done = true
		return copy(p, r.first), nil
	}
	<-r.ctx.Done()
	return 0, io.EOF
}

// T1: pure translation.

func TestToProtoEventKind(t *testing.T) {
	cases := map[orchestration.EventKind]heraclesv1.EventKind{
		orchestration.EventInfo:     heraclesv1.EventKind_EVENT_KIND_INFO,
		orchestration.EventWarning:  heraclesv1.EventKind_EVENT_KIND_WARNING,
		orchestration.EventError:    heraclesv1.EventKind_EVENT_KIND_ERROR,
		orchestration.EventKind(99): heraclesv1.EventKind_EVENT_KIND_UNSPECIFIED,
	}
	for in, want := range cases {
		if got := toProtoEventKind(in); got != want {
			t.Errorf("toProtoEventKind(%v) = %v, want %v", in, got, want)
		}
	}
}

// TestToProtoEventCarriesTheStructure checks an event reaches the wire with
// its level, component and attributes as fields, in order, and its message
// bare: the attributes are never appended to it.
func TestToProtoEventCarriesTheStructure(t *testing.T) {
	at := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	attrs := []events.Attr{{Key: "node", Value: "plc1"}, {Key: "error", Value: "exit status 1"}}
	got := toProtoEvent(orchestration.Event{
		Kind: orchestration.EventError, Scenario: "s1", Message: "build failed", Time: at,
		Level: "ERROR", Component: "deployment", Attrs: attrs,
	})
	want := &heraclesv1.Event{
		Kind: heraclesv1.EventKind_EVENT_KIND_ERROR, Scenario: "s1", Message: "build failed", Time: timestamppb.New(at),
		Level: heraclesv1.EventLevel_EVENT_LEVEL_ERROR, Component: "deployment",
		Attrs: []*heraclesv1.EventAttr{{Key: "node", Value: "plc1"}, {Key: "error", Value: "exit status 1"}},
	}
	if !proto.Equal(got, want) {
		t.Fatalf("toProtoEvent = %v, want %v", got, want)
	}
}

// TestToProtoEventLevel checks every level name an event carries maps to
// its wire level, a level between two names to the lower one, and an
// event no log record produced to the unspecified level.
func TestToProtoEventLevel(t *testing.T) {
	cases := []struct {
		level string
		want  heraclesv1.EventLevel
	}{
		{"TRACE", heraclesv1.EventLevel_EVENT_LEVEL_TRACE},
		{"DEBUG", heraclesv1.EventLevel_EVENT_LEVEL_DEBUG},
		{"INFO", heraclesv1.EventLevel_EVENT_LEVEL_INFO},
		{"WARN", heraclesv1.EventLevel_EVENT_LEVEL_WARN},
		{"ERROR", heraclesv1.EventLevel_EVENT_LEVEL_ERROR},
		{"INFO+2", heraclesv1.EventLevel_EVENT_LEVEL_INFO},
		{"ERROR+4", heraclesv1.EventLevel_EVENT_LEVEL_ERROR},
		{"", heraclesv1.EventLevel_EVENT_LEVEL_UNSPECIFIED},
		{"NOTICE", heraclesv1.EventLevel_EVENT_LEVEL_UNSPECIFIED},
	}
	for _, tc := range cases {
		t.Run(cmp.Or(tc.level, "none"), func(t *testing.T) {
			if got := toProtoEvent(orchestration.Event{Level: tc.level}).GetLevel(); got != tc.want {
				t.Errorf("level %q = %v, want %v", tc.level, got, tc.want)
			}
		})
	}
}

// TestControlErrorMapping checks each orchestration sentinel, wrapped, maps
// to its connect code, and anything else to Internal.
func TestControlErrorMapping(t *testing.T) {
	cases := []struct {
		err  error
		want connect.Code
	}{
		{fmt.Errorf("x: %w", orchestration.ErrNotRunning), connect.CodeNotFound},
		{fmt.Errorf("x: %w", orchestration.ErrAlreadyRunning), connect.CodeAlreadyExists},
		{fmt.Errorf("x: %w", orchestration.ErrNotPaused), connect.CodeFailedPrecondition},
		{fmt.Errorf("x: %w", orchestration.ErrNodeNotFound), connect.CodeNotFound},
		{fmt.Errorf("x: %w", orchestration.ErrHardwareNode), connect.CodeFailedPrecondition},
		{fmt.Errorf("x: %w", orchestration.ErrLinkNotWired), connect.CodeFailedPrecondition},
		{fmt.Errorf("x: %w", orchestration.ErrShuttingDown), connect.CodeUnavailable},
		{fmt.Errorf("x: %w", orchestration.ErrVMNotReady), connect.CodeUnavailable},
		{fmt.Errorf("x: %w", orchestration.ErrVMMonitorBusy), connect.CodeUnavailable},
		{errors.New("disk on fire"), connect.CodeInternal},
	}
	for _, c := range cases {
		if got := mapControlError(c.err).Code(); got != c.want {
			t.Errorf("mapControlError(%v) code = %v, want %v", c.err, got, c.want)
		}
	}
}

func TestDownloadDeployLogStreamsChunks(t *testing.T) {
	var gotID string
	ctrl := &fakeControl{downloadLogFn: func(_ context.Context, id string) (io.ReadCloser, error) {
		gotID = id
		return io.NopCloser(strings.NewReader("deploy log lines")), nil
	}}
	client := newTestClient(t, ctrl)

	stream, err := client.DownloadDeployLog(context.Background(), connect.NewRequest(&heraclesv1.DownloadDeployLogRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("DownloadDeployLog() = %v", err)
	}
	var got []byte
	for stream.Receive() {
		got = append(got, stream.Msg().GetChunk()...)
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if string(got) != "deploy log lines" || gotID != "demo" {
		t.Fatalf("downloaded %q for %q, want the log of demo", got, gotID)
	}
}

func TestDownloadDeployLogMissingIsNotFound(t *testing.T) {
	ctrl := &fakeControl{downloadLogFn: func(context.Context, string) (io.ReadCloser, error) {
		return nil, orchestration.ErrDeployLogNotFound
	}}
	client := newTestClient(t, ctrl)

	stream, err := client.DownloadDeployLog(context.Background(), connect.NewRequest(&heraclesv1.DownloadDeployLogRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("DownloadDeployLog() = %v", err)
	}
	stream.Receive()
	if connect.CodeOf(stream.Err()) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(stream.Err()))
	}
}

// TestRequiredFieldsTrimAndRefuseBlanks checks a request id is trimmed and
// a blank one is InvalidArgument naming the field.
func TestRequiredFieldsTrimAndRefuseBlanks(t *testing.T) {
	if id, err := scenarioID("  demo  "); err != nil || id != "demo" {
		t.Errorf("scenarioID(spaced) = %q, %v; want demo, nil", id, err)
	}
	if _, err := scenarioID("   "); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "scenario_id is required") {
		t.Errorf("scenarioID(blank) = %v, want InvalidArgument naming scenario_id", err)
	}
	if _, node, err := scenarioAndNode("demo", "  plc1 "); err != nil || node != "plc1" {
		t.Errorf("scenarioAndNode(spaced node) = %q, %v; want plc1, nil", node, err)
	}
	if _, _, err := scenarioAndNode("demo", "  "); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "node is required") {
		t.Errorf("scenarioAndNode(blank node) = %v, want InvalidArgument naming node", err)
	}
}
