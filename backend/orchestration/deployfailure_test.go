package orchestration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"heracles/backend/adapters/docker"
)

// failureScenario is a one-node scenario for the deploy failure tests.
const failureScenario = `
id: demo
signals:
  - id: s
nodes:
  - {name: plc1, image: img}
`

// TestFailureReason checks a session's message is cut to its first line and
// to the row's length, on a character boundary.
func TestFailureReason(t *testing.T) {
	long := strings.Repeat("x", maxFailureReasonBytes+50)
	// Two-byte characters, so a cut at an odd offset would split one
	accented := strings.Repeat("\xc3\xa8", maxFailureReasonBytes)
	cases := []struct{ name, msg, want string }{
		{"empty", "", ""},
		{"one line", "deploy node \"plc1\": boom", "deploy node \"plc1\": boom"},
		{"joined errors", "wire links: veth boom\nrollback nodes: remove boom", "wire links: veth boom"},
		{"surrounding space", "\n  boom  \nmore", "boom"},
		{"at the limit", long[:maxFailureReasonBytes], long[:maxFailureReasonBytes]},
		{"too long", long, long[:maxFailureReasonBytes-len(reasonEllipsis)] + reasonEllipsis},
	}
	for _, c := range cases {
		if got := failureReason(c.msg); got != c.want {
			t.Errorf("%s: failureReason() = %q, want %q", c.name, got, c.want)
		}
	}
	got := failureReason(accented)
	if !utf8.ValidString(got) || len(got) > maxFailureReasonBytes || !strings.HasSuffix(got, reasonEllipsis) {
		t.Errorf("multi-byte reason cut to %d bytes, valid %v: %q", len(got), utf8.ValidString(got), got)
	}
}

// TestDeployFailureRecordRoundTrip checks a record is written under var/ in
// its documented shape, read back, replaced by a later one and removed,
// leaving no temporary file behind.
func TestDeployFailureRecordRoundTrip(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	if reason, failed, err := readDeployFailure(ctx, dir); reason != "" || failed || err != nil {
		t.Fatalf("read without a record = %q, %v, %v; want none", reason, failed, err)
	}
	when := time.Date(2026, 12, 15, 10, 30, 0, 0, time.FixedZone("CET", 3600))
	if err := writeDeployFailure(ctx, dir, "first", when); err != nil {
		t.Fatalf("writeDeployFailure: %v", err)
	}
	if err := writeDeployFailure(ctx, dir, "deploy node \"plc1\": boom", when); err != nil {
		t.Fatalf("writeDeployFailure over a record: %v", err)
	}
	path := filepath.Join(dir, "var", "deploy-failure.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the record file: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("the record is not JSON: %v\n%s", err, raw)
	}
	want := map[string]any{"version": float64(1), "outcome": "failed", "reason": "deploy node \"plc1\": boom", "time": "2026-12-15T09:30:00Z"}
	if len(fields) != len(want) {
		t.Fatalf("record = %s, want exactly the fields %v", raw, want)
	}
	for k, v := range want {
		if fields[k] != v {
			t.Errorf("record %s = %v, want %v", k, fields[k], v)
		}
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != deployLogPerm {
		t.Errorf("record mode = %v, %v; want the deploy log's %o", info.Mode().Perm(), err, deployLogPerm)
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "var")); err != nil || len(entries) != 1 {
		t.Errorf("var/ holds %d entries (%v), want the record alone", len(entries), err)
	}
	if reason, failed, err := readDeployFailure(ctx, dir); reason != "deploy node \"plc1\": boom" || !failed || err != nil {
		t.Fatalf("read = %q, %v, %v; want the latest reason", reason, failed, err)
	}

	if err := removeDeployFailure(ctx, dir); err != nil {
		t.Fatalf("removeDeployFailure: %v", err)
	}
	if _, failed, err := readDeployFailure(ctx, dir); failed || err != nil {
		t.Fatalf("read after removal = %v, %v; want none", failed, err)
	}
	if err := removeDeployFailure(ctx, dir); err != nil {
		t.Fatalf("removeDeployFailure without a record = %v, want nil", err)
	}
}

// TestWriteDeployFailureNeedsAVarDirectory checks a record that cannot be
// written is an error, and removing under such a var/ is one too.
func TestWriteDeployFailureNeedsAVarDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "var"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeDeployFailure(t.Context(), dir, "boom", time.Now()); err == nil {
		t.Fatal("writeDeployFailure under a var/ that is a file = nil, want an error")
	}
	if err := removeDeployFailure(t.Context(), dir); err == nil {
		t.Fatal("removeDeployFailure under a var/ that is a file = nil, want an error")
	}
}

// TestReadDeployFailureRefusesWhatIsNotARecord checks a corrupt record, one
// of another version or outcome, an oversized one and anything but a plain
// file are errors, never a failure to report.
func TestReadDeployFailureRefusesWhatIsNotARecord(t *testing.T) {
	contents := map[string]string{
		"corrupt":         `{"version":1,"outcome":"fai`,
		"empty":           "",
		"unknown version": `{"version":2,"outcome":"failed","reason":"boom","time":"2026-12-15T09:30:00Z"}`,
		"no version":      `{"outcome":"failed","reason":"boom"}`,
		"unknown outcome": `{"version":1,"outcome":"succeeded","reason":"","time":"2026-12-15T09:30:00Z"}`,
		"oversized":       `{"version":1,"outcome":"failed","reason":"` + strings.Repeat("x", maxDeployFailureBytes) + `"}`,
	}
	for name, content := range contents {
		dir := t.TempDir()
		writeFailureFile(t, dir, content)
		if reason, failed, err := readDeployFailure(t.Context(), dir); err == nil || failed || reason != "" {
			t.Errorf("%s: read = %q, %v, %v; want an error and no failure", name, reason, failed, err)
		}
	}

	linked := t.TempDir()
	writeFailureFile(t, linked, `{"version":1,"outcome":"failed","reason":"boom"}`)
	target := filepath.Join(linked, "elsewhere.json")
	if err := os.Rename(filepath.Join(linked, deployFailureRel), target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(linked, deployFailureRel)); err != nil {
		t.Fatal(err)
	}
	if _, failed, err := readDeployFailure(t.Context(), linked); err == nil || failed {
		t.Errorf("symlink: read = %v, %v; want an error", failed, err)
	}

	asDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(asDir, deployFailureRel), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, failed, err := readDeployFailure(t.Context(), asDir); err == nil || failed {
		t.Errorf("directory: read = %v, %v; want an error", failed, err)
	}
}

// TestReadDeployFailureCutsALongReason checks a record edited by hand to a
// long, multi-line reason still yields one row-sized line.
func TestReadDeployFailureCutsALongReason(t *testing.T) {
	dir := t.TempDir()
	writeFailureFile(t, dir, `{"version":1,"outcome":"failed","reason":"boom\nrollback: bang","time":"2026-12-15T09:30:00Z"}`)
	if reason, failed, err := readDeployFailure(t.Context(), dir); reason != "boom" || !failed || err != nil {
		t.Fatalf("read = %q, %v, %v; want the first line", reason, failed, err)
	}
}

// writeFailureFile writes content as dir's deploy failure record.
func writeFailureFile(t *testing.T, dir, content string) {
	t.Helper()
	path := filepath.Join(dir, deployFailureRel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// shutdownAtCleanup stops o's scenarios before the test's temporary
// directory goes: a session writes under it until its teardown ends.
func shutdownAtCleanup(t *testing.T, o *Orchestrator) {
	t.Helper()
	t.Cleanup(func() {
		if err := o.Shutdown(context.Background()); err != nil {
			t.Errorf("Shutdown() = %v", err)
		}
	})
}

// listed returns the demo scenario's phase and failure as List reports them.
func listed(t *testing.T, o *Orchestrator) (phase, failure string) {
	t.Helper()
	summaries, err := o.List(context.Background())
	if err != nil || len(summaries) != 1 {
		t.Fatalf("List() = %+v, %v; want the one scenario", summaries, err)
	}
	return summaries[0].Phase, summaries[0].Failure
}

// failDeploy deploys the demo scenario on o, whose deployer refuses every
// container, and waits until the failed session has left the registry.
func failDeploy(t *testing.T, o *Orchestrator) {
	t.Helper()
	progress, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), false)
	stream := progress.Events
	if err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	drainUntilClosed(t, stream)
	waitNotRunning(t, o)
}

// waitNotRunning fails unless the demo scenario leaves the registry soon.
func waitNotRunning(t *testing.T, o *Orchestrator) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for o.IsRunning("demo") {
		select {
		case <-deadline:
			t.Fatal("the scenario never left the registry")
		case <-time.After(time.Millisecond):
		}
	}
}

// TestListReportsAFailedDeployUntilANewAttempt checks a failed deploy is
// listed as failed with its reason, in one line, at every moment from the
// failure on; that Destroy changes nothing; that an orchestrator started
// later on the same directory still reports it; and that a new deploy
// drops it.
func TestListReportsAFailedDeployUntilANewAttempt(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", failureScenario)
	dep := &recordingDeployer{deployErr: errors.New("image boom")}
	o := newTestOrch(t, root, dep, &recordingLinker{})
	shutdownAtCleanup(t, o)
	ctx := context.Background()
	if phase, failure := listed(t, o); phase != "stopped" || failure != "" {
		t.Fatalf("before any deploy: phase %q, failure %q; want stopped", phase, failure)
	}

	progress, err := o.Deploy(ctx, "demo", revisionFor(o, "demo"), false)
	stream := progress.Events
	if err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	var failedEvent string
	for e := range stream {
		if e.Kind == EventError {
			failedEvent = e.Message
		}
	}
	if !strings.Contains(failedEvent, "image boom") {
		t.Fatalf("failed event = %q, want the deploy error", failedEvent)
	}
	// The session is failed from here on, in the registry or out of it
	want := failureReason(failedEvent)
	for range 200 {
		if phase, failure := listed(t, o); phase != "failed" || failure != want {
			t.Fatalf("after the failed deploy: phase %q, failure %q; want failed, %q", phase, failure, want)
		}
		if !o.IsRunning("demo") {
			break
		}
		time.Sleep(time.Millisecond)
	}
	waitNotRunning(t, o)
	if phase, failure := listed(t, o); phase != "failed" || failure != want || strings.Contains(failure, "\n") {
		t.Fatalf("with no session: phase %q, failure %q; want failed, %q", phase, failure, want)
	}
	if st, err := o.Status(ctx, "demo"); err != nil || st.Phase != "" || st.Failure != want {
		t.Fatalf("Status() = %+v, %v; want no phase and the failure", st, err)
	}

	if _, err := o.Destroy(ctx, "demo"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Destroy() = %v, want ErrNotRunning", err)
	}
	if phase, failure := listed(t, o); phase != "failed" || failure != want {
		t.Fatalf("after Destroy: phase %q, failure %q; want it unchanged", phase, failure)
	}

	// A restarted backend reads the same record
	restarted := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	shutdownAtCleanup(t, restarted)
	if phase, failure := listed(t, restarted); phase != "failed" || failure != want {
		t.Fatalf("after a restart: phase %q, failure %q; want failed, %q", phase, failure, want)
	}

	if _, err := restarted.Deploy(ctx, "demo", revisionFor(restarted, "demo"), false); err != nil {
		t.Fatalf("second Deploy() = %v", err)
	}
	if phase, failure := listed(t, restarted); (phase != "starting" && phase != "running") || failure != "" {
		t.Fatalf("once a new deploy started: phase %q, failure %q; want its own phase", phase, failure)
	}
	if _, err := os.Stat(filepath.Join(root, "demo", deployFailureRel)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the record survived a new deploy: %v", err)
	}
	if err := restarted.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown() = %v", err)
	}
	if phase, failure := listed(t, restarted); phase != "stopped" || failure != "" {
		t.Fatalf("after the new deploy stopped: phase %q, failure %q; want stopped", phase, failure)
	}
}

// TestBuildDropsTheDeployFailure checks a build started after a failed
// deploy, even one that fails itself, takes the scenario back to stopped.
func TestBuildDropsTheDeployFailure(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", failureScenario)
	dep := &recordingDeployer{deployErr: errors.New("image boom"), buildErr: errors.New("build boom")}
	o := newTestOrch(t, root, dep, &recordingLinker{})
	shutdownAtCleanup(t, o)
	failDeploy(t, o)
	if phase, _ := listed(t, o); phase != "failed" {
		t.Fatalf("after the failed deploy: phase %q, want failed", phase)
	}

	progress, err := o.Build(context.Background(), "demo", revisionFor(o, "demo"))
	stream := progress.Events
	if err != nil {
		t.Fatalf("Build() = %v", err)
	}
	drainUntilClosed(t, stream)
	if phase, failure := listed(t, o); phase != "stopped" || failure != "" {
		t.Fatalf("after a build: phase %q, failure %q; want stopped", phase, failure)
	}
}

// TestFailedBuildLeavesNoRecord checks a build that fails does not mark the
// scenario as failed.
func TestFailedBuildLeavesNoRecord(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
id: demo
signals:
  - id: s
nodes:
  - name: plc
    runtime: plant
    plant: {script: p.py, sensors: [s], actuators: [a], step: 10ms}
    image: {packages: {pip: [numpy]}}
`)
	o := newTestOrch(t, root, &recordingDeployer{buildErr: errors.New("build boom")}, &recordingLinker{})
	progress, err := o.Build(context.Background(), "demo", revisionFor(o, "demo"))
	stream := progress.Events
	if err != nil {
		t.Fatalf("Build() = %v", err)
	}
	var sawError bool
	for e := range stream {
		sawError = sawError || e.Kind == EventError
	}
	if !sawError {
		t.Fatal("the build did not fail")
	}
	if phase, failure := listed(t, o); phase != "stopped" || failure != "" {
		t.Fatalf("after a failed build: phase %q, failure %q; want stopped", phase, failure)
	}
	if _, err := os.Stat(filepath.Join(root, "demo", deployFailureRel)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a failed build left a record: %v", err)
	}
}

// TestListIgnoresAnUnreadableRecord checks a corrupt record never fails the
// listing: the scenario is listed as stopped and one WARN line says why.
func TestListIgnoresAnUnreadableRecord(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", failureScenario)
	writeFailureFile(t, filepath.Join(root, "demo"), "{not json")
	var logs bytes.Buffer
	cfg := testOrchConfig(root)
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	o := New(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, cfg), logger)

	if phase, failure := listed(t, o); phase != "stopped" || failure != "" {
		t.Fatalf("with a corrupt record: phase %q, failure %q; want stopped", phase, failure)
	}
	if got := strings.Count(logs.String(), "level=WARN"); got != 1 || !strings.Contains(logs.String(), "ignoring the deploy failure record") {
		t.Fatalf("logged %d WARN lines, want the one about the record:\n%s", got, logs.String())
	}
}

// TestUnwritableRecordDoesNotMaskTheDeployError checks a failed deploy
// whose record cannot be written still reports its own error on the
// stream, logs the record's, and leaves the listing working.
func TestUnwritableRecordDoesNotMaskTheDeployError(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", failureScenario)
	// A file where var/ should be fails the startup and the record alike
	if err := os.WriteFile(filepath.Join(root, "demo", "var"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var logs syncBuffer
	cfg := testOrchConfig(root)
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	o := New(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, cfg), logger)
	shutdownAtCleanup(t, o)

	progress, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), false)
	stream := progress.Events
	if err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	var failedEvent string
	for e := range stream {
		if e.Kind == EventError {
			failedEvent = e.Message
		}
	}
	if !strings.Contains(failedEvent, "prepare bus dir") {
		t.Fatalf("failed event = %q, want the startup's own error", failedEvent)
	}
	waitNotRunning(t, o)
	if !strings.Contains(logs.String(), "cannot record the failed deploy") {
		t.Fatalf("the unwritable record was not logged:\n%s", logs.String())
	}
	if phase, failure := listed(t, o); phase != "stopped" || failure != "" {
		t.Fatalf("without a record: phase %q, failure %q; want stopped", phase, failure)
	}
}

// syncBuffer is a log sink a session's goroutine and the test share.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends p under the lock.
func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String returns what was written so far.
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// stallingDeployer never finishes deploying a container: Deploy returns
// only when its context ends, so a test can interrupt a startup.
type stallingDeployer struct {
	*recordingDeployer
	entered chan struct{}
}

// Deploy signals it was reached, then waits for ctx to end.
func (d *stallingDeployer) Deploy(ctx context.Context, _ docker.ContainerSpec) (string, error) {
	select {
	case d.entered <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return "", ctx.Err()
}

// TestInterruptedStartupLeavesNoRecord checks a deploy the operator
// destroys while it starts is not remembered as a failed deploy.
func TestInterruptedStartupLeavesNoRecord(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", failureScenario)
	dep := &stallingDeployer{recordingDeployer: &recordingDeployer{}, entered: make(chan struct{}, 1)}
	cfg := testOrchConfig(root)
	o := New(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: dep, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
	shutdownAtCleanup(t, o)
	ctx := context.Background()
	if _, err := o.Deploy(ctx, "demo", revisionFor(o, "demo"), false); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	select {
	case <-dep.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the deploy never reached its node")
	}
	if err := destroy(ctx, o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	waitNotRunning(t, o)
	if phase, failure := listed(t, o); phase != "stopped" || failure != "" {
		t.Fatalf("after an interrupted startup: phase %q, failure %q; want stopped", phase, failure)
	}
}

// TestListCarriesALiveSessionsFailure checks a session that failed while
// still registered is listed with its reason, and that the failure of a
// scenario that had come up is not remembered once it is destroyed.
func TestListCarriesALiveSessionsFailure(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", failureScenario)
	dep := &recordingDeployer{}
	o := newTestOrch(t, root, dep, &recordingLinker{})
	shutdownAtCleanup(t, o)
	ctx := context.Background()
	if _, err := o.Deploy(ctx, "demo", revisionFor(o, "demo"), false); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	waitOrchPhase(t, o, "running")
	if phase, failure := listed(t, o); phase != "running" || failure != "" {
		t.Fatalf("running: phase %q, failure %q; want no failure", phase, failure)
	}

	dep.mu.Lock()
	dep.pauseErr = errors.New("daemon unreachable")
	dep.mu.Unlock()
	if err := o.Pause(ctx, "demo"); err == nil {
		t.Fatal("Pause() = nil, want an error")
	}
	phase, failure := listed(t, o)
	if phase != "failed" || !strings.Contains(failure, "daemon unreachable") || strings.Contains(failure, "\n") {
		t.Fatalf("after the failed pause: phase %q, failure %q; want failed with the reason", phase, failure)
	}

	if err := destroy(ctx, o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	waitNotRunning(t, o)
	if phase, failure := listed(t, o); phase != "stopped" || failure != "" {
		t.Fatalf("after Destroy: phase %q, failure %q; want stopped", phase, failure)
	}
}
