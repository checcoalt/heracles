package orchestration

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"heracles/backend/orchestration/events"
)

// TestSessionLoggingPublishesThroughToCaller checks the scenario logger
// publishes every accepted record as a structured event carrying the
// orchestration component once, and writes the component once to deploy.log.
func TestSessionLoggingPublishesThroughToCaller(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo")
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})

	var got []events.Event
	sessLog := o.sessionLogging(t.Context(), "demo", dir, func(e events.Event) { got = append(got, e) })
	sessLog.Logger.Warn("container slow", "container", "plc1")
	_ = sessLog.DeployLogFile.Close()

	if len(got) != 1 {
		t.Fatalf("published %d events, want 1: %+v", len(got), got)
	}
	e := got[0]
	want := []events.Attr{{Key: "container", Value: "plc1"}}
	if e.Kind != events.EventWarning || e.Level != "WARN" || e.Component != "orchestration" || e.Message != "container slow" || !reflect.DeepEqual(e.Attrs, want) {
		t.Fatalf("event = %+v, want a WARN from orchestration with container=plc1", e)
	}
	data, err := os.ReadFile(filepath.Join(dir, deployLogRel))
	if err != nil {
		t.Fatalf("read deploy.log: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.Contains(line, "container slow") && strings.Count(line, "component=orchestration") != 1 {
			t.Fatalf("deploy.log line %q, want the component once", line)
		}
	}
}

// TestSessionLoggingWritesDeployLog checks a logged line also lands in the
// scenario's own var/deploy.log file, alongside being published.
func TestSessionLoggingWritesDeployLog(t *testing.T) {
	root := t.TempDir()
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	dir := filepath.Join(root, "demo")

	sessLog := o.sessionLogging(t.Context(), "demo", dir, func(events.Event) {})
	if sessLog.DeployLogFile == nil {
		t.Fatal("expected a deploy.log file to have been opened")
	}
	sessLog.Logger.Info("hello")
	_ = sessLog.DeployLogFile.Close()

	data, err := os.ReadFile(filepath.Join(dir, "var", "deploy.log"))
	if err != nil {
		t.Fatalf("read deploy.log: %v", err)
	}
	if !strings.Contains(string(data), "hello") {
		t.Fatalf("deploy.log = %q, want it to contain %q", data, "hello")
	}
}

// TestSessionLoggingStartsAFreshLogAndRefusesASymlink checks each session
// truncates deploy.log and never writes through a planted symlink.
func TestSessionLoggingStartsAFreshLogAndRefusesASymlink(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo")
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	logPath := filepath.Join(dir, deployLogRel)
	if err := os.MkdirAll(filepath.Dir(logPath), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, []byte("previous run\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sessLog := o.sessionLogging(t.Context(), "demo", dir, func(events.Event) {})
	if sessLog.DeployLogFile == nil {
		t.Fatal("no deploy log opened")
	}
	_ = sessLog.DeployLogFile.Close()
	if data, _ := os.ReadFile(logPath); strings.Contains(string(data), "previous run") {
		t.Fatalf("deploy.log kept the previous run: %q", data)
	}

	outside := filepath.Join(root, "outside")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, logPath); err != nil {
		t.Fatal(err)
	}
	if sessLog := o.sessionLogging(t.Context(), "demo", dir, func(events.Event) {}); sessLog.DeployLogFile != nil {
		t.Fatal("deploy.log was opened through a symlink")
	}
	if data, _ := os.ReadFile(outside); string(data) != "keep" {
		t.Fatalf("the symlink target was changed: %q", data)
	}
}

// TestSessionLoggingOverlappingLogsLeaveNoHole checks a build started while
// a deploy still writes deploy.log truncates it without the deploy's later
// lines leaving a run of NUL bytes where the old content was.
func TestSessionLoggingOverlappingLogsLeaveNoHole(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo")
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	deploy := o.sessionLogging(t.Context(), "demo", dir, func(events.Event) {})
	deploy.Logger.Info("deploy line before the build, long enough to leave a hole")
	build := o.sessionLogging(t.Context(), "demo", dir, func(events.Event) {})
	build.Logger.Info("build line")
	deploy.Logger.Info("deploy line after the build")
	_ = build.DeployLogFile.Close()
	_ = deploy.DeployLogFile.Close()

	data, err := os.ReadFile(filepath.Join(dir, deployLogRel))
	if err != nil {
		t.Fatalf("read deploy.log: %v", err)
	}
	if strings.ContainsRune(string(data), 0) {
		t.Fatalf("deploy.log holds NUL bytes: %q", data)
	}
	for _, want := range []string{"build line", "deploy line after the build"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("deploy.log = %q, want it to contain %q", data, want)
		}
	}
}
