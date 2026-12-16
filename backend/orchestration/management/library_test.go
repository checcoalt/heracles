package management

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"heracles/backend/domain/scenario/storage"
	"heracles/backend/domain/tutorial"
	"heracles/backend/orchestration/sources"
)

// TestNewLibraryRefusesMissingCollaborators checks every collaborator is
// required.
func TestNewLibraryRefusesMissingCollaborators(t *testing.T) {
	cfg := testMgmtConfig(t.TempDir(), t.TempDir(), t.TempDir())
	coord, err := sources.New(t.Context(), storage.NewRepository(cfg.Paths.ScenariosDir, cfg.Paths.NodeTypesDir, cfg.Paths.CustomNodeTypesDir), nil, slog.New(slog.DiscardHandler), time.Hour)
	if err != nil {
		t.Fatalf("sources.New: %v", err)
	}
	logger := slog.New(slog.DiscardHandler)
	if _, err := NewLibrary(cfg, logger, dummyRunningChecker{}, coord, nil, &fakeCompiler{}, &tutorial.Catalog{}, fakeDisk{}, fakeKVM(true)); err == nil {
		t.Fatal("NewLibrary without a guard succeeded")
	}
	if _, err := NewLibrary(nil, logger, dummyRunningChecker{}, coord, &recordingGuard{}, &fakeCompiler{}, &tutorial.Catalog{}, fakeDisk{}, fakeKVM(true)); err == nil {
		t.Fatal("NewLibrary without a config succeeded")
	}
	if _, err := NewLibrary(cfg, logger, dummyRunningChecker{}, coord, &recordingGuard{}, &fakeCompiler{}, &tutorial.Catalog{}, nil, fakeKVM(true)); err == nil {
		t.Fatal("NewLibrary without a disk probe succeeded")
	}
	if _, err := NewLibrary(cfg, logger, dummyRunningChecker{}, coord, &recordingGuard{}, &fakeCompiler{}, &tutorial.Catalog{}, fakeDisk{}, nil); err == nil {
		t.Fatal("NewLibrary without a KVM probe succeeded")
	}
}

// TestCloseWithoutWatcher checks Close is a no-op before any watch.
func TestCloseWithoutWatcher(t *testing.T) {
	o := newTestMgmt(t, t.TempDir(), t.TempDir(), t.TempDir())
	if err := o.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
}

// TestWatchNodeTypesStreamsLibraryChanges checks a custom type written on
// disk reaches a watcher, and Close ends the stream.
func TestWatchNodeTypesStreamsLibraryChanges(t *testing.T) {
	custom := t.TempDir()
	o := newTestMgmt(t, t.TempDir(), t.TempDir(), custom)

	events, err := o.WatchNodeTypes(context.Background(), "")
	if err != nil {
		t.Fatalf("WatchNodeTypes: %v", err)
	}
	if err := os.WriteFile(filepath.Join(custom, "my_box.yaml"), []byte("runtime: image\nimage: alpine:3.20\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-events:
		if ev.TypeID != "my_box" || ev.ScenarioID != "" {
			t.Fatalf("event = %+v, want my_box in the shared library", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event for a written custom type")
	}

	if err := o.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
	drainTypeEvents(events)
}

// TestWatchNodeTypesEndsWithContext checks a cancelled watch closes its
// channel and a cancelled context is refused up front.
func TestWatchNodeTypesEndsWithContext(t *testing.T) {
	o := newTestMgmt(t, t.TempDir(), t.TempDir(), t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	events, err := o.WatchNodeTypes(ctx, "demo")
	if err != nil {
		t.Fatalf("WatchNodeTypes: %v", err)
	}
	cancel()
	drainTypeEvents(events)
	if _, err := o.WatchNodeTypes(ctx, "demo"); !errors.Is(err, context.Canceled) {
		t.Fatalf("WatchNodeTypes(cancelled) = %v, want context.Canceled", err)
	}
}

// TestWatchNodeTypesWatcherFailure checks a watcher that cannot start is
// reported.
func TestWatchNodeTypesWatcherFailure(t *testing.T) {
	custom := t.TempDir()
	if err := os.Chmod(custom, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(custom, 0o700) })
	o := newTestMgmt(t, t.TempDir(), t.TempDir(), custom)
	if _, err := o.WatchNodeTypes(context.Background(), ""); err == nil {
		t.Fatal("WatchNodeTypes over an unreadable custom types dir succeeded")
	}
}

// TestForwardTypeEventsFiltersByScenario checks other scenarios' local
// changes are dropped while library and own changes pass.
func TestForwardTypeEventsFiltersByScenario(t *testing.T) {
	in := make(chan storage.TypeChangedEvent, 3)
	out := make(chan storage.TypeChangedEvent, 3)
	in <- storage.TypeChangedEvent{TypeID: "a"}
	in <- storage.TypeChangedEvent{TypeID: "b", ScenarioID: "other"}
	in <- storage.TypeChangedEvent{TypeID: "c", ScenarioID: "demo"}
	close(in)

	forwardTypeEvents(context.Background(), in, out, "demo")
	close(out)

	var got []string
	for ev := range out {
		got = append(got, ev.TypeID)
	}
	if fmt.Sprint(got) != "[a c]" {
		t.Fatalf("forwarded %v, want [a c]", got)
	}
}

// TestForwardTypeEventsStopsWhenBlocked checks a cancelled context releases
// a forwarder whose reader went away.
func TestForwardTypeEventsStopsWhenBlocked(t *testing.T) {
	in := make(chan storage.TypeChangedEvent, 1)
	in <- storage.TypeChangedEvent{TypeID: "a"}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		forwardTypeEvents(ctx, in, make(chan storage.TypeChangedEvent), "")
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("forwarder did not stop on cancellation")
	}
}

// TestFileErrorMapsSentinels checks each storage file error maps to this
// package's and names the right path.
func TestFileErrorMapsSentinels(t *testing.T) {
	other := errors.New("boom")
	cases := []struct {
		in   error
		want error
		path string
	}{
		{storage.ErrFileNotFound, ErrScenarioFileNotFound, "src"},
		{storage.ErrDirNotEmpty, ErrScenarioFileNotEmpty, "src"},
		{storage.ErrFileExists, ErrScenarioFileExists, "dst"},
		{other, other, ""},
		{nil, nil, ""},
	}
	for _, c := range cases {
		got := fileError("src", "dst", c.in)
		if !errors.Is(got, c.want) || (c.want == nil && got != nil) {
			t.Errorf("fileError(%v) = %v, want %v", c.in, got, c.want)
		}
		if c.path != "" && !strings.Contains(got.Error(), strconv.Quote(c.path)) {
			t.Errorf("fileError(%v) = %q, want it to name %q", c.in, got, c.path)
		}
	}
}

// drainTypeEvents reads ch until it closes.
func drainTypeEvents(ch <-chan storage.TypeChangedEvent) {
	for {
		if _, ok := <-ch; !ok {
			return
		}
	}
}

// TestWatchNodeTypesAfterClose checks a closed Library refuses a new watch
// instead of starting a watcher nothing would close.
func TestWatchNodeTypesAfterClose(t *testing.T) {
	o := newTestMgmt(t, t.TempDir(), t.TempDir(), t.TempDir())
	if _, err := o.WatchNodeTypes(context.Background(), ""); err != nil {
		t.Fatalf("WatchNodeTypes: %v", err)
	}
	if err := o.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
	if _, err := o.WatchNodeTypes(context.Background(), ""); !errors.Is(err, errClosed) {
		t.Fatalf("WatchNodeTypes after Close = %v, want errClosed", err)
	}
	if o.watcher != nil {
		t.Fatal("a watcher was started after Close")
	}
}
