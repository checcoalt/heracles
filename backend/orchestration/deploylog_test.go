package orchestration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"heracles/backend/orchestration/events"
)

// deployLogOf returns the events of the demo scenario's deploy log.
func deployLogOf(t *testing.T, o *Orchestrator) []events.Event {
	t.Helper()
	log, err := o.DownloadDeployLog(t.Context(), "demo")
	if err != nil {
		t.Fatalf("DownloadDeployLog = %v", err)
	}
	return log
}

// TestDeployLogHoldsTheEvents checks the deploy log gives back the very events the
// deploy and its teardown streamed, after the scenario has stopped too, and that the
// next deploy starts another file, whoever still reads the first keeping it whole.
func TestDeployLogHoldsTheEvents(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "nodes:\n  - {name: plc1, image: img}\n")
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	shutdownAtCleanup(t, o)
	if _, err := o.Deploy(t.Context(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	stream, err := o.Events(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	var streamed []events.Event
	for e := range stream {
		// The wall clock alone goes into a file
		e.Time = e.Time.Round(0)
		streamed = append(streamed, e)
	}
	logged := deployLogOf(t, o)
	for i := range logged {
		logged[i].Time = logged[i].Time.Round(0)
	}
	if len(logged) != len(streamed) || logged[len(logged)-1].Message != "stopped" {
		t.Fatalf("logged %d events, streamed %d: %+v", len(logged), len(streamed), logged)
	}
	for i := range logged {
		if !logged[i].Time.Equal(streamed[i].Time) {
			t.Fatalf("event %d logged at %v, streamed at %v", i, logged[i].Time, streamed[i].Time)
		}
		logged[i].Time = streamed[i].Time
	}
	if !reflect.DeepEqual(logged, streamed) {
		t.Fatalf("logged %+v\nstreamed %+v", logged, streamed)
	}

	reader, err := os.Open(filepath.Join(root, "demo", deployLogRel))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	if _, err := o.Deploy(t.Context(), "demo", revisionFor(o, "demo"), false); err != nil {
		t.Fatalf("second Deploy: %v", err)
	}
	if old, err := events.ReadLog(reader); err != nil || len(old) != len(logged) {
		t.Errorf("the first log read during the second deploy = %d events, %v; want its %d", len(old), err, len(logged))
	}
}

// TestDeployLogUnreadable checks a scenario never deployed has no log, and that one
// that is there but cannot be read, or holds no events, is an error of its own.
func TestDeployLogUnreadable(t *testing.T) {
	never := t.TempDir()
	if _, err := readDeployLog(t.Context(), never); !errors.Is(err, ErrDeployLogNotFound) {
		t.Errorf("never deployed: %v, want ErrDeployLogNotFound", err)
	}
	directory := t.TempDir()
	if err := os.MkdirAll(filepath.Join(directory, deployLogRel), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := readDeployLog(t.Context(), directory); err == nil || errors.Is(err, ErrDeployLogNotFound) {
		t.Errorf("a directory in its place: %v, want a failure to read it", err)
	}
	other := t.TempDir()
	if err := os.MkdirAll(filepath.Join(other, "var"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, deployLogRel), []byte("time=10:00 msg=hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readDeployLog(t.Context(), other); err == nil || !strings.Contains(err.Error(), "line 1") {
		t.Errorf("another format: %v, want the line named", err)
	}
}
