package management

import (
	"errors"
	"log/slog"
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
	coord, err := sources.New(t.Context(), storage.NewRepository(cfg.Paths.ScenariosDir, cfg.Paths.NodeTypesDir, cfg.Paths.CustomNodeTypesDir, nil), nil, slog.New(slog.DiscardHandler), time.Hour)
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
