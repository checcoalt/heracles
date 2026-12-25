package orchestration

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/observer"
	"heracles/backend/orchestration/session"

	"heracles/backend/schema"
)

// TestOperationsOnAScenarioNotRunning checks every operation that addresses
// a running scenario refuses one that is not running with session.ErrNotRunning.
func TestOperationsOnAScenarioNotRunning(t *testing.T) {
	o := newTestOrch(t, t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	ctx := context.Background()
	tests := []struct {
		name string
		call func() error
	}{
		{"Destroy", func() error { _, err := o.Destroy(ctx, "ghost"); return err }},
		{"Pause", func() error { return o.Pause(ctx, "ghost") }},
		{"Resume", func() error { return o.Resume(ctx, "ghost") }},
		{"Events", func() error { _, err := o.Events(ctx, "ghost"); return err }},
		{"Logs", func() error { _, err := o.Logs(ctx, "ghost", "n", false, 0); return err }},
		{"Metrics", func() error { _, err := o.Metrics(ctx, "ghost", "n"); return err }},
		{"SignalDiagnostics", func() error { _, err := o.SignalDiagnostics(ctx, "ghost", "s"); return err }},
		{"RestartNode", func() error { return o.RestartNode(ctx, "ghost", "n") }},
		{"StopNode", func() error { return o.StopNode(ctx, "ghost", "n") }},
		{"RemoveNode", func() error { return o.RemoveNode(ctx, "ghost", "n") }},
		{"ConditionLink", func() error {
			return o.ConditionLink(ctx, "ghost", "n", "eth0", schema.Conditioning{}, schema.Conditioning{})
		}},
		{"Snapshot", func() error { return o.Snapshot(ctx, "ghost", "n", "s1") }},
		{"RestoreSnapshot", func() error { return o.RestoreSnapshot(ctx, "ghost", "n", "s1") }},
		{"ListSnapshots", func() error { _, err := o.ListSnapshots(ctx, "ghost", "n"); return err }},
		{"Shell", func() error { _, err := o.Shell(ctx, "ghost", "n"); return err }},
		{"Display", func() error { _, err := o.Display(ctx, "ghost", "n"); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); !errors.Is(err, session.ErrNotRunning) {
				t.Errorf("%s(ghost) = %v, want session.ErrNotRunning", tt.name, err)
			}
		})
	}
}

// TestOperationsRefuseAnEndedContext checks the operations that start with
// I/O return the context's error, and do nothing, once it has ended.
func TestOperationsRefuseAnEndedContext(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "nodes: []\n")
	dep := &recordingDeployer{}
	o := newTestOrch(t, root, dep, &recordingLinker{})
	rev := revisionFor(o, "demo")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tests := []struct {
		name string
		call func() error
	}{
		{"Build", func() error { _, err := o.Build(ctx, "demo", rev); return err }},
		{"Deploy", func() error { _, err := o.Deploy(ctx, "demo", rev, true); return err }},
		{"DownloadDeployLog", func() error { _, err := o.DownloadDeployLog(ctx, "demo"); return err }},
		{"ListObservedRuns", func() error { _, err := o.ListObservedRuns(ctx, "", ""); return err }},
		{"ListObservedFiles", func() error { _, err := o.ListObservedFiles(ctx, "demo", "r1"); return err }},
		{"DownloadObservedFile", func() error { _, err := o.DownloadObservedFile(ctx, "demo", "r1", "run.json"); return err }},
		{"DownloadObservedRun", func() error { _, err := o.DownloadObservedRun(ctx, "demo", "r1"); return err }},
		{"DeleteObservedRuns", func() error {
			_, _, err := o.DeleteObservedRuns(ctx, []ObservedRunRef{{Scenario: "demo", RunID: "r1"}}, time.Time{})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); !errors.Is(err, context.Canceled) {
				t.Errorf("%s = %v, want context.Canceled", tt.name, err)
			}
		})
	}
	if o.IsRunning("demo") || len(dep.builtTags()) != 0 {
		t.Fatal("an operation under an ended context still deployed or built")
	}
}

// TestOperationsRefuseAnInvalidScenarioID checks every operation addressing
// a scenario's directory refuses an id that cannot name one.
func TestOperationsRefuseAnInvalidScenarioID(t *testing.T) {
	o := newTestOrch(t, t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	ctx := context.Background()
	const bad = "../escape"
	tests := []struct {
		name string
		call func() error
	}{
		{"Build", func() error { _, err := o.Build(ctx, bad, "rev"); return err }},
		{"Deploy", func() error { _, err := o.Deploy(ctx, bad, "rev", false); return err }},
		{"DownloadDeployLog", func() error { _, err := o.DownloadDeployLog(ctx, bad); return err }},
		{"ListObservedRuns", func() error { _, err := o.ListObservedRuns(ctx, bad, ""); return err }},
		{"ListObservedFiles", func() error { _, err := o.ListObservedFiles(ctx, bad, "r1"); return err }},
		{"DownloadObservedFile", func() error { _, err := o.DownloadObservedFile(ctx, bad, "r1", "run.json"); return err }},
		{"DownloadObservedRun", func() error { _, err := o.DownloadObservedRun(ctx, bad, "r1"); return err }},
		{"DeleteObservedRuns", func() error {
			_, _, err := o.DeleteObservedRuns(ctx, []ObservedRunRef{{Scenario: bad, RunID: "r1"}}, time.Time{})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); err == nil || !strings.Contains(err.Error(), "invalid scenario id") {
				t.Errorf("%s(%q) = %v, want an invalid scenario id error", tt.name, bad, err)
			}
		})
	}
}

// TestListingsFailOnAnUnreadableScenariosRoot checks List, the observed-run
// listing and the age-based deletion fail, and Health reports it, when the
// scenarios root cannot be listed.
func TestListingsFailOnAnUnreadableScenariosRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scenarios")
	if err := os.Mkdir(root, 0o750); err != nil {
		t.Fatal(err)
	}
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	// The root turns into a file after the coordinator has started
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := o.List(ctx); err == nil {
		t.Error("List = nil error, want the listing failure")
	}
	if _, err := o.ListObservedRuns(ctx, "", ""); err == nil {
		t.Error("ListObservedRuns = nil error, want the listing failure")
	}
	if _, _, err := o.DeleteObservedRuns(ctx, nil, time.Now()); err == nil {
		t.Error("DeleteObservedRuns by age = nil error, want the listing failure")
	}
}

// TestListingsKeepAnUnreadableScenario checks a scenario directory that cannot be
// opened is listed with the reason, and does not hide the runs of the others.
func TestListingsKeepAnUnreadableScenario(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens a directory of any mode")
	}
	root := t.TempDir()
	imageScenario(t, root)
	writeScenario(t, root, "locked", "nodes: []\n")
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	run := deployedRunID(t, o)
	if err := destroy(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(root, "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	// #nosec G302 -- a directory needs its execute bit.
	defer func() { _ = os.Chmod(locked, 0o750) }()

	list, err := o.List(t.Context())
	if err != nil || len(list) != 2 || list[1].ID != "locked" || !strings.Contains(list[1].LoadError, "permission denied") {
		t.Errorf("List() = %+v, %v; want locked with the reason", list, err)
	}
	runs, err := o.ListObservedRuns(t.Context(), "", "")
	if err != nil || len(runs) != 1 || runs[0].ID != run {
		t.Errorf("ListObservedRuns() = %+v, %v; want the run of the other scenario", runs, err)
	}
	if _, err := o.ListObservedRuns(t.Context(), "locked", ""); err == nil {
		t.Error("ListObservedRuns(locked) = nil error, want the reason")
	}
	// Runs that cannot be read in a scenario that can are no scenario left out
	observed := filepath.Join(root, "demo", observer.DirName)
	if err := os.Chmod(observed, 0); err != nil {
		t.Fatal(err)
	}
	// #nosec G302 -- a directory needs its execute bit.
	defer func() { _ = os.Chmod(observed, 0o750) }()
	if _, err := o.ListObservedRuns(t.Context(), "", ""); err == nil {
		t.Error("ListObservedRuns() = nil error, want the runs that cannot be read")
	}
}

// TestObservedRunErrorsNameTheScenario checks a missing run or run file is
// reported with the observer's sentinel, and a failed deletion deletes
// nothing it does not report.
func TestObservedRunErrorsNameTheScenario(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "nodes: []\n")
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	ctx := context.Background()
	if _, err := o.DownloadObservedFile(ctx, "demo", "missing-run", "run.json"); !errors.Is(err, observer.ErrRunNotFound) && !errors.Is(err, observer.ErrFileNotFound) {
		t.Errorf("DownloadObservedFile of a missing run = %v, want a not-found sentinel", err)
	}
	if _, err := o.DownloadObservedRun(ctx, "demo", "missing-run"); !errors.Is(err, observer.ErrRunNotFound) {
		t.Errorf("DownloadObservedRun of a missing run = %v, want observer.ErrRunNotFound", err)
	}
	if _, err := o.DownloadObservedRun(ctx, "absent", "r1"); !errors.Is(err, observer.ErrRunNotFound) {
		t.Errorf("DownloadObservedRun of an unknown scenario = %v, want observer.ErrRunNotFound", err)
	}
	deleted, freed, err := o.DeleteObservedRuns(ctx, []ObservedRunRef{{Scenario: "demo", RunID: "missing-run"}}, time.Time{})
	if err == nil || !strings.Contains(err.Error(), `scenario "demo"`) {
		t.Errorf("DeleteObservedRuns of a missing run = %v, want an error naming the scenario", err)
	}
	if len(deleted) != 0 || freed != 0 {
		t.Errorf("DeleteObservedRuns reported %v deleted, %d bytes, want nothing", deleted, freed)
	}
}

// TestSessionLoggingWithoutADeployLog checks a scenario whose var/ cannot be
// created still gets a logger that publishes, with no deploy.log.
func TestSessionLoggingWithoutADeployLog(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "var"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	var published []string
	sessLog := o.sessionLogging(t.Context(), "demo", dir, func(e events.Event) { published = append(published, e.Message) })
	if sessLog.DeployLogFile != nil {
		t.Fatal("a deploy.log was opened under a var/ that is a file")
	}
	sessLog.Logger.Info("still published")
	if len(published) != 1 || published[0] != "still published" {
		t.Fatalf("published = %q, want the one line", published)
	}
}

// TestDeployRefusals checks a deploy refused before its session starts
// leaves the scenario not running and free to deploy again.
func TestDeployRefusals(t *testing.T) {
	tests := []struct {
		name  string
		yaml  string
		setup func(t *testing.T, dir string)
		want  string
	}{
		{
			name: "a hardware port missing from the inventory",
			yaml: "nodes:\n  - {name: hw, runtime: hardware, hardware: {kind: ethernet, port: lab, mode: macvlan}}\n",
			want: "lab",
		},
		{
			name: "an observer run that cannot be opened",
			yaml: "nodes:\n  - {name: plc1, image: img}\n",
			setup: func(t *testing.T, dir string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, "observed"), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want: "observed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeScenario(t, root, "demo", tt.yaml)
			if tt.setup != nil {
				tt.setup(t, filepath.Join(root, "demo"))
			}
			o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
			_, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Deploy = %v, want an error mentioning %q", err, tt.want)
			}
			if o.IsRunning("demo") {
				t.Fatal("a refused deploy left the scenario registered")
			}
		})
	}
}

// blockingDeployer holds every container removal until release closes, so a
// teardown outlasts a caller's deadline.
type blockingDeployer struct {
	*recordingDeployer
	release chan struct{}
}

// Remove waits for release, then removes id.
func (d *blockingDeployer) Remove(ctx context.Context, id string) error {
	<-d.release
	return d.recordingDeployer.Remove(ctx, id)
}

// TestShutdownGivesUpAtItsDeadline checks Shutdown returns the context's
// error when a teardown outlasts it, while the teardown still completes.
func TestShutdownGivesUpAtItsDeadline(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "nodes:\n  - {name: plc1, image: img}\n")
	dep := &blockingDeployer{recordingDeployer: &recordingDeployer{}, release: make(chan struct{})}
	cfg := testOrchConfig(root)
	o := New(cfg, testConfigFile(root), Adapters{Deployer: dep, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
	progress, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), false)
	stream := progress.Events
	if err != nil {
		t.Fatalf("Deploy = %v", err)
	}
	drainUntilClosed(t, stream)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := o.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown = %v, want context.DeadlineExceeded", err)
	}
	close(dep.release)
	if err := o.Shutdown(context.Background()); err != nil {
		t.Fatalf("second Shutdown = %v", err)
	}
	if o.IsRunning("demo") {
		t.Fatal("the scenario is still registered after its teardown")
	}
}

// TestDownloadDeployLogReadsTheLatestLog checks the deploy log a build wrote
// is what DownloadDeployLog serves.
func TestDownloadDeployLogReadsTheLatestLog(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "nodes:\n  - {name: plc1, image: img}\n")
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	progress, err := o.Build(context.Background(), "demo", revisionFor(o, "demo"))
	stream := progress.Events
	if err != nil {
		t.Fatalf("Build = %v", err)
	}
	drainUntilClosed(t, stream)
	rc, err := o.DownloadDeployLog(context.Background(), "demo")
	if err != nil {
		t.Fatalf("DownloadDeployLog = %v", err)
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read = %v", err)
	}
	if !strings.Contains(string(data), "build complete") {
		t.Fatalf("deploy.log = %q, want the build's outcome", data)
	}
}

// TestRemoveDockerResource checks a removal reaches the deployer with the
// resource named, and returns the deployer's failure.
func TestRemoveDockerResource(t *testing.T) {
	for _, want := range []error{nil, errors.New("boom")} {
		dep := &recordingDeployer{removeResourceErr: want}
		o := newTestOrch(t, t.TempDir(), dep, &recordingLinker{})
		if err := o.RemoveDockerResource(context.Background(), DockerVolumes, "data"); !errors.Is(err, want) {
			t.Fatalf("RemoveDockerResource = %v, want %v", err, want)
		}
		if !slices.Equal(dep.removedResources, []string{"volumes data"}) {
			t.Fatalf("removed = %v, want the volume named", dep.removedResources)
		}
	}
}

// TestDiagnosticsOfARunningScenario checks signal diagnostics reach the running
// scenario's session: a value for a declared signal, a refusal for another.
func TestDiagnosticsOfARunningScenario(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - {name: a, image: img, interfaces: [{name: eth1}]}
  - {name: b, image: img, interfaces: [{name: eth1}]}
links:
  - endpoints: [{node: a, iface: eth1}, {node: b, iface: eth1}]
`)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), false); err != nil {
		t.Fatalf("Deploy = %v", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()
	waitOrchPhase(t, o, "running")

	if _, err := o.SignalDiagnostics(context.Background(), "demo", "s"); err != nil {
		t.Fatalf("SignalDiagnostics(s) = %v", err)
	}
	if _, err := o.SignalDiagnostics(context.Background(), "demo", "nope"); !errors.Is(err, session.ErrSignalNotFound) {
		t.Fatalf("SignalDiagnostics(nope) = %v, want session.ErrSignalNotFound", err)
	}
}
