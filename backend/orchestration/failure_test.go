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

	"heracles/backend/orchestration/session"

	"heracles/backend/adapters/docker"
)

// failureScenario is a one-node scenario for the failure tests.
const failureScenario = `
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
	if got := failureReason("caf\xe9 boom"); !utf8.ValidString(got) || !strings.HasSuffix(got, " boom") {
		t.Errorf("failureReason of a text that is not UTF-8 = %q, want it valid", got)
	}
	got := failureReason(accented)
	if !utf8.ValidString(got) || len(got) > maxFailureReasonBytes || !strings.HasSuffix(got, reasonEllipsis) {
		t.Errorf("multi-byte reason cut to %d bytes, valid %v: %q", len(got), utf8.ValidString(got), got)
	}
}

// TestFailureRecordRoundTrip checks a record is written under var/ in
// its documented shape, read back, replaced by a later one and removed,
// leaving no temporary file behind.
func TestFailureRecordRoundTrip(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	if reason, failed, err := readFailure(ctx, dir); reason != "" || failed || err != nil {
		t.Fatalf("read without a record = %q, %v, %v; want none", reason, failed, err)
	}
	if err := writeFailure(ctx, dir, "first"); err != nil {
		t.Fatalf("writeFailure: %v", err)
	}
	if err := writeFailure(ctx, dir, "deploy node \"plc1\": boom"); err != nil {
		t.Fatalf("writeFailure over a record: %v", err)
	}
	path := filepath.Join(dir, "var", "failure.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the record file: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("the record is not JSON: %v\n%s", err, raw)
	}
	want := map[string]any{"reason": "deploy node \"plc1\": boom"}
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
	if reason, failed, err := readFailure(ctx, dir); reason != "deploy node \"plc1\": boom" || !failed || err != nil {
		t.Fatalf("read = %q, %v, %v; want the latest reason", reason, failed, err)
	}

	if err := removeFailure(ctx, dir); err != nil {
		t.Fatalf("removeFailure: %v", err)
	}
	if _, failed, err := readFailure(ctx, dir); failed || err != nil {
		t.Fatalf("read after removal = %v, %v; want none", failed, err)
	}
	if err := removeFailure(ctx, dir); err != nil {
		t.Fatalf("removeFailure without a record = %v, want nil", err)
	}
}

// TestWriteFailureNeedsAVarDirectory checks a record that cannot be
// written is an error, and removing under such a var/ is one too.
func TestWriteFailureNeedsAVarDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "var"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeFailure(t.Context(), dir, "boom"); err == nil {
		t.Fatal("writeFailure under a var/ that is a file = nil, want an error")
	}
	if err := removeFailure(t.Context(), dir); err == nil {
		t.Fatal("removeFailure under a var/ that is a file = nil, want an error")
	}
}

// TestReadFailureRefusesWhatIsNotARecord checks a corrupt record and
// a directory in its place are errors, never a failure to report.
func TestReadFailureRefusesWhatIsNotARecord(t *testing.T) {
	contents := map[string]string{
		"corrupt": `{"reason":"bo`,
		"empty":   "",
	}
	for name, content := range contents {
		dir := t.TempDir()
		writeFailureFile(t, dir, content)
		if reason, failed, err := readFailure(t.Context(), dir); err == nil || failed || reason != "" {
			t.Errorf("%s: read = %q, %v, %v; want an error and no failure", name, reason, failed, err)
		}
	}

	asDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(asDir, failureRel), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, failed, err := readFailure(t.Context(), asDir); err == nil || failed {
		t.Errorf("directory: read = %v, %v; want an error", failed, err)
	}
}

// writeFailureFile writes content as dir's failure record.
func writeFailureFile(t *testing.T, dir, content string) {
	t.Helper()
	path := filepath.Join(dir, failureRel)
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
func listed(t *testing.T, o *Orchestrator) (phase session.Phase, failure string) {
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
// listed as failed with its reason, in one line, once its stream has ended; that Destroy changes nothing; that an orchestrator started
// later on the same directory still reports it; and that a new deploy
// drops it.
func TestListReportsAFailedDeployUntilANewAttempt(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", failureScenario)
	dep := &recordingDeployer{deployErr: errors.New("image boom")}
	o := newTestOrch(t, root, dep, &recordingLinker{})
	shutdownAtCleanup(t, o)
	ctx := context.Background()
	if phase, failure := listed(t, o); phase != session.PhaseStopped || failure != "" {
		t.Fatalf("before any deploy: phase %q, failure %q; want stopped", phase, failure)
	}

	progress, err := o.Deploy(ctx, "demo", revisionFor(o, "demo"), false)
	stream := progress.Events
	if err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	var failedEvent string
	for e := range stream {
		if e.Level == slog.LevelError {
			failedEvent = e.Message
		}
	}
	if !strings.Contains(failedEvent, "image boom") {
		t.Fatalf("failed event = %q, want the deploy error", failedEvent)
	}
	want := failureReason(failedEvent)
	if phase, failure := listed(t, o); phase != session.PhaseFailed || failure != want || strings.Contains(failure, "\n") {
		t.Fatalf("with no session: phase %q, failure %q; want failed, %q", phase, failure, want)
	}
	if st, err := o.Status(ctx, "demo"); err != nil || st.Phase != session.PhaseFailed || st.Failure != want {
		t.Fatalf("Status() = %+v, %v; want the same", st, err)
	}

	if _, err := o.Destroy(ctx, "demo"); !errors.Is(err, session.ErrNotRunning) {
		t.Fatalf("Destroy() = %v, want session.ErrNotRunning", err)
	}
	if phase, failure := listed(t, o); phase != session.PhaseFailed || failure != want {
		t.Fatalf("after Destroy: phase %q, failure %q; want it unchanged", phase, failure)
	}

	// A restarted backend reads the same record
	restarted := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	shutdownAtCleanup(t, restarted)
	if phase, failure := listed(t, restarted); phase != session.PhaseFailed || failure != want {
		t.Fatalf("after a restart: phase %q, failure %q; want failed, %q", phase, failure, want)
	}

	if _, err := restarted.Deploy(ctx, "demo", revisionFor(restarted, "demo"), false); err != nil {
		t.Fatalf("second Deploy() = %v", err)
	}
	if phase, failure := listed(t, restarted); (phase != session.PhaseStarting && phase != session.PhaseRunning) || failure != "" {
		t.Fatalf("once a new deploy started: phase %q, failure %q; want its own phase", phase, failure)
	}
	if _, err := os.Stat(filepath.Join(root, "demo", failureRel)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the record survived a new deploy: %v", err)
	}
	if err := restarted.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown() = %v", err)
	}
	if phase, failure := listed(t, restarted); phase != session.PhaseStopped || failure != "" {
		t.Fatalf("after the new deploy stopped: phase %q, failure %q; want stopped", phase, failure)
	}
}

// TestFailedBuildLeavesNoRecord checks a build that fails does not mark the
// scenario as failed.
func TestFailedBuildLeavesNoRecord(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - name: plc
    runtime: plant
    plant: {script: p.py, step: 10ms}
    image: {packages: {pip: [numpy]}}
`)
	o := newTestOrch(t, root, &recordingDeployer{buildErr: errors.New("build boom")}, &recordingLinker{})
	progress, err := o.Build(context.Background(), "demo")
	stream := progress.Events
	if err != nil {
		t.Fatalf("Build() = %v", err)
	}
	var sawError bool
	for e := range stream {
		sawError = sawError || e.Level == slog.LevelError
	}
	if !sawError {
		t.Fatal("the build did not fail")
	}
	if phase, failure := listed(t, o); phase != session.PhaseStopped || failure != "" {
		t.Fatalf("after a failed build: phase %q, failure %q; want stopped", phase, failure)
	}
	if _, err := os.Stat(filepath.Join(root, "demo", failureRel)); !errors.Is(err, os.ErrNotExist) {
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
	o := newOrch(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, cfg), logger)

	if phase, failure := listed(t, o); phase != session.PhaseStopped || failure != "" {
		t.Fatalf("with a corrupt record: phase %q, failure %q; want stopped", phase, failure)
	}
	if got := strings.Count(logs.String(), "level=WARN"); got != 1 || !strings.Contains(logs.String(), "ignoring the failure record") {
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
	o := newOrch(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, cfg), logger)
	shutdownAtCleanup(t, o)

	progress, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), false)
	stream := progress.Events
	if err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	var failedEvent string
	for e := range stream {
		if e.Level == slog.LevelError {
			failedEvent = e.Message
		}
	}
	if !strings.Contains(failedEvent, "prepare bus dir") {
		t.Fatalf("failed event = %q, want the startup's own error", failedEvent)
	}
	waitNotRunning(t, o)
	if !strings.Contains(logs.String(), "cannot record why the scenario failed") {
		t.Fatalf("the unwritable record was not logged:\n%s", logs.String())
	}
	if phase, failure := listed(t, o); phase != session.PhaseStopped || failure != "" {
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
	o := newOrch(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: dep, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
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
	if phase, failure := listed(t, o); phase != session.PhaseStopped || failure != "" {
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
	waitOrchPhase(t, o, session.PhaseRunning)
	if phase, failure := listed(t, o); phase != session.PhaseRunning || failure != "" {
		t.Fatalf("running: phase %q, failure %q; want no failure", phase, failure)
	}

	dep.mu.Lock()
	dep.pauseErr = errors.New("daemon unreachable")
	dep.mu.Unlock()
	if err := o.Pause(ctx, "demo"); err == nil {
		t.Fatal("Pause() = nil, want an error")
	}
	phase, failure := listed(t, o)
	if phase != session.PhaseFailed || !strings.Contains(failure, "daemon unreachable") || strings.Contains(failure, "\n") {
		t.Fatalf("after the failed pause: phase %q, failure %q; want failed with the reason", phase, failure)
	}

	if err := destroy(ctx, o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	waitNotRunning(t, o)
	if phase, failure := listed(t, o); phase != session.PhaseStopped || failure != "" {
		t.Fatalf("after Destroy: phase %q, failure %q; want stopped", phase, failure)
	}
}
