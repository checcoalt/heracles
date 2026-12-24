package sources

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"heracles/backend/domain/scenario/storage"
	"heracles/backend/logging"
)

// fixture is one scenarios root with a scenario "demo" referencing a shared
// type, and a Coordinator over it.
type fixture struct {
	root, shared string
	repo         *storage.Repository
	coord        *Coordinator
	logs         *syncBuffer
}

// newFixture lays down the scenario and builds a coordinator that never
// reports a slow wait.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{root: t.TempDir(), shared: t.TempDir()}
	src := filepath.Join(f.root, "demo", "src")
	mkdir(t, filepath.Join(src, "files"))
	write(t, filepath.Join(f.shared, "box.yaml"), "runtime: image\nimage: {ref: shared:latest}\n")
	write(t, filepath.Join(src, "scenario.yaml"), "id: demo\nnodes:\n  - {name: a, type: box}\n")
	write(t, filepath.Join(src, "files", "run.py"), "print('v1')\n")
	f.repo = storage.NewRepository(f.root, f.shared, t.TempDir())
	f.coord, f.logs = newCoordinator(t, f.repo, time.Hour)
	return f
}

// newCoordinator builds a coordinator over repo warning after slowWait, and
// the buffer its DEBUG-and-above lines go to.
func newCoordinator(t *testing.T, repo *storage.Repository, slowWait time.Duration) (*Coordinator, *syncBuffer) {
	t.Helper()
	logs := &syncBuffer{}
	coord, err := New(t.Context(), repo, nil, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: logging.LevelTrace})), slowWait)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return coord, logs
}

// path returns the absolute path of a src/-relative path of "demo".
func (f *fixture) path(rel string) string {
	return filepath.Join(f.root, "demo", "src", filepath.FromSlash(rel))
}

// local returns the absolute path of a path in demo's .heracles/ area.
func (f *fixture) local(rel string) string {
	return filepath.Join(f.root, "demo", ".heracles", filepath.FromSlash(rel))
}

// read returns demo's current revision through a no-op coordinated read.
func (f *fixture) read(t *testing.T) string {
	t.Helper()
	rev, err := f.coord.Read(context.Background(), "demo", func() error { return nil })
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	return rev
}

// snapshots lists the snapshot directories left in demo's local area.
func (f *fixture) snapshots(t *testing.T) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(f.local("snapshots"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return entries
}

// mkdir creates dir and its parents.
func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
}

// write writes body to path.
func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// skipIfRoot skips a test that relies on file permissions being enforced.
func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
}

// syncBuffer is a log sink safe to read while the warning timer writes it.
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

// never is an operation body that fails the test if it runs.
func never(t *testing.T) func() error {
	return func() error {
		t.Error("fn ran")
		return nil
	}
}

// TestReadAndMutateRoundTrip checks a revision from a read authorizes one
// write, the write returns a new current revision, and the old one is then
// stale.
func TestReadAndMutateRoundTrip(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	rev := f.read(t)
	next, err := f.coord.Mutate(ctx, "demo", rev, Paths("files/run.py"), func() error {
		return f.repo.WriteFile(t.Context(), "demo", "files/run.py", "print('v2')\n", 1<<20)
	})
	if err != nil {
		t.Fatalf("Mutate: %v", err)
	}
	if next == rev || next != f.read(t) {
		t.Fatalf("Mutate returned %s, current %s, previous %s", next, f.read(t), rev)
	}
	if _, err := f.coord.Mutate(ctx, "demo", rev, Paths("files/run.py"), never(t)); !errors.Is(err, ErrStaleRevision) {
		t.Fatalf("Mutate with the previous revision = %v, want ErrStaleRevision", err)
	}
}

// TestReadStateHandsOverTheObservedState checks ReadState gives its body
// the state its returned revision digests, and passes the body's error on.
func TestReadStateHandsOverTheObservedState(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	var seen storage.SourceState
	rev, err := f.coord.ReadState(ctx, "demo", func(st storage.SourceState) error {
		seen = st
		return nil
	})
	if err != nil {
		t.Fatalf("ReadState: %v", err)
	}
	if rev != f.read(t) {
		t.Fatalf("ReadState revision = %s, want the current %s", rev, f.read(t))
	}
	var paths []string
	for _, e := range seen.Entries {
		paths = append(paths, e.Path)
	}
	if strings.Join(paths, ",") != "files,files/run.py,scenario.yaml" || seen.Instance == "" {
		t.Fatalf("ReadState state = %+v", seen)
	}
	info, err := os.Stat(f.path("files/run.py"))
	if err != nil {
		t.Fatal(err)
	}
	if got := seen.ModTime(); got.Before(info.ModTime()) {
		t.Fatalf("state ModTime = %v, older than a source file's %v", got, info.ModTime())
	}
	boom := errors.New("boom")
	if _, err := f.coord.ReadState(ctx, "demo", func(storage.SourceState) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("ReadState with a failing body = %v, want its error", err)
	}
}

// pinned is one revision-pinned entry point, called with expected.
type pinned struct {
	name string
	call func(ctx context.Context, f *fixture, t *testing.T, expected string) error
}

// pinnedEntryPoints are every entry point that takes an expected revision.
var pinnedEntryPoints = []pinned{
	{"Mutate", func(ctx context.Context, f *fixture, t *testing.T, expected string) error {
		_, err := f.coord.Mutate(ctx, "demo", expected, All(), never(t))
		return err
	}},
	{"Remove", func(ctx context.Context, f *fixture, t *testing.T, expected string) error {
		return f.coord.Remove(ctx, "demo", expected, never(t))
	}},
	{"ReadAt", func(ctx context.Context, f *fixture, t *testing.T, expected string) error {
		_, err := f.coord.ReadAt(ctx, "demo", expected, never(t))
		return err
	}},
	{"SnapshotAt", func(ctx context.Context, f *fixture, t *testing.T, expected string) error {
		_, err := f.coord.SnapshotAt(ctx, "demo", expected, func(*storage.Snapshot) error { return never(t)() })
		return err
	}},
}

// TestPinnedEntryPointsRefuseMissingRevision checks every revision-pinned
// entry point refuses an empty revision before running anything.
func TestPinnedEntryPointsRefuseMissingRevision(t *testing.T) {
	for _, p := range pinnedEntryPoints {
		t.Run(p.name, func(t *testing.T) {
			f := newFixture(t)
			if err := p.call(context.Background(), f, t, ""); !errors.Is(err, ErrRevisionRequired) {
				t.Fatalf("%s without a revision = %v, want ErrRevisionRequired", p.name, err)
			}
		})
	}
}

// TestPinnedEntryPointsRefuseStaleRevision checks every revision-pinned
// entry point refuses a revision an outside edit made stale, with no event
// involved, before running anything or leaving a snapshot behind.
func TestPinnedEntryPointsRefuseStaleRevision(t *testing.T) {
	for _, p := range pinnedEntryPoints {
		t.Run(p.name, func(t *testing.T) {
			f := newFixture(t)
			rev := f.read(t)
			write(t, f.path("files/run.py"), "print('changed on disk, size differs')\n")
			if err := p.call(context.Background(), f, t, rev); !errors.Is(err, ErrStaleRevision) {
				t.Fatalf("%s with a stale revision = %v, want ErrStaleRevision", p.name, err)
			}
			if _, err := os.Stat(f.path("scenario.yaml")); err != nil {
				t.Fatalf("scenario touched despite the stale revision: %v", err)
			}
			if left := f.snapshots(t); len(left) != 0 {
				t.Fatalf("a refused call left snapshots: %v", left)
			}
		})
	}
}

// TestPinnedReadsRunOnCurrentRevision checks ReadAt and SnapshotAt run on
// the current revision and return it.
func TestPinnedReadsRunOnCurrentRevision(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	rev := f.read(t)
	if got, err := f.coord.ReadAt(ctx, "demo", rev, func() error { return nil }); err != nil || got != rev {
		t.Fatalf("ReadAt current = %q, %v; want %q", got, err, rev)
	}
	var snap *storage.Snapshot
	got, err := f.coord.SnapshotAt(ctx, "demo", rev, func(s *storage.Snapshot) error {
		snap = s
		return nil
	})
	if err != nil || got != rev {
		t.Fatalf("SnapshotAt current = %q, %v; want %q", got, err, rev)
	}
	if err := snap.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// TestRevisionTracksSources checks which events change a scenario's revision:
// none for an untouched tree, a new one for any edit of src/ or of a
// referenced shared type, including a type referenced only after a
// descriptor change.
func TestRevisionTracksSources(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(t *testing.T, f *fixture)
		change func(t *testing.T, f *fixture)
		moves  bool
	}{
		{
			name:   "an untouched tree keeps its revision",
			change: func(*testing.T, *fixture) {},
			moves:  false,
		},
		{
			name:   "an outside edit of src/ moves it",
			change: func(t *testing.T, f *fixture) { write(t, f.path("files/run.py"), "print('edited outside')\n") },
			moves:  true,
		},
		{
			name: "an edit of a referenced shared type moves it",
			change: func(t *testing.T, f *fixture) {
				write(t, filepath.Join(f.shared, "box.yaml"), "runtime: image\nimage: {ref: shared:v2}\n")
			},
			moves: true,
		},
		{
			name: "an edit of a type referenced only after a descriptor change moves it",
			setup: func(t *testing.T, f *fixture) {
				write(t, filepath.Join(f.shared, "crate.yaml"), "runtime: image\nimage: {ref: crate:latest}\n")
				f.read(t)
				write(t, f.path("scenario.yaml"), "id: demo\nnodes:\n  - {name: a, type: box}\n  - {name: b, type: crate}\n")
			},
			change: func(t *testing.T, f *fixture) {
				write(t, filepath.Join(f.shared, "crate.yaml"), "runtime: image\nimage: {ref: crate:v2}\n")
			},
			moves: true,
		},
		{
			name: "an edit of an unreferenced shared type keeps it",
			change: func(t *testing.T, f *fixture) {
				write(t, filepath.Join(f.shared, "crate.yaml"), "runtime: image\nimage: {ref: crate:v2}\n")
			},
			moves: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if tt.setup != nil {
				tt.setup(t, f)
			}
			rev := f.read(t)
			tt.change(t, f)
			if moved := f.read(t) != rev; moved != tt.moves {
				t.Fatalf("revision moved = %v, want %v", moved, tt.moves)
			}
		})
	}
}

// TestRestartInvalidatesRevisions checks a revision issued by one
// coordinator (one backend run) is stale for the next, while the scenario's
// persistent instance identity survives.
func TestRestartInvalidatesRevisions(t *testing.T) {
	f := newFixture(t)
	rev := f.read(t)
	instance, err := f.repo.EnsureInstance(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	restarted, _ := newCoordinator(t, f.repo, time.Hour)
	if _, err := restarted.Mutate(context.Background(), "demo", rev, Descriptor(), never(t)); !errors.Is(err, ErrStaleRevision) {
		t.Fatalf("Mutate after restart = %v, want ErrStaleRevision", err)
	}
	if again, err := f.repo.EnsureInstance(t.Context(), "demo"); err != nil || again != instance {
		t.Fatalf("instance after restart = %q, %v; want %q", again, err, instance)
	}
}

// TestDeleteAndRecreateInvalidatesRevisions checks a revision of a deleted
// scenario never becomes valid again for a new scenario created under the
// same id with identical content.
func TestDeleteAndRecreateInvalidatesRevisions(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	create := func() error { return f.repo.Create(t.Context(), "fresh", "Fresh", "", "", "") }
	created, err := f.coord.Create(ctx, "fresh", create)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	rev, err := f.coord.Read(ctx, "fresh", func() error { return nil })
	if err != nil || rev != created {
		t.Fatalf("Read after Create = %q, %v; want the created revision %q", rev, err, created)
	}
	if err := f.coord.Remove(ctx, "fresh", rev, func() error { _, err := f.repo.Delete(t.Context(), "fresh"); return err }); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.root, "fresh")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("removed scenario still on disk: %v", err)
	}
	recreated, err := f.coord.Create(ctx, "fresh", create)
	if err != nil {
		t.Fatalf("re-Create: %v", err)
	}
	if recreated == rev {
		t.Fatal("re-created scenario reissued the deleted one's revision")
	}
	if _, err := f.coord.Mutate(ctx, "fresh", rev, Descriptor(), never(t)); !errors.Is(err, ErrStaleRevision) {
		t.Fatalf("Mutate with the deleted scenario's revision = %v, want ErrStaleRevision", err)
	}
}

// TestConcurrentWritersSameRevision checks two writers holding the same
// revision cannot both succeed: the second waits for the first's critical
// section and then finds its revision stale.
func TestConcurrentWritersSameRevision(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	rev := f.read(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Go(func() {
		_, errs[0] = f.coord.Mutate(ctx, "demo", rev, Paths("files/run.py"), func() error {
			close(entered)
			<-release
			return f.repo.WriteFile(t.Context(), "demo", "files/run.py", "print('first')\n", 1<<20)
		})
	})
	<-entered
	wg.Go(func() {
		_, errs[1] = f.coord.Mutate(ctx, "demo", rev, Paths("files/run.py"), func() error {
			return f.repo.WriteFile(t.Context(), "demo", "files/run.py", "print('second')\n", 1<<20)
		})
	})
	close(release)
	wg.Wait()
	if errs[0] != nil || !errors.Is(errs[1], ErrStaleRevision) {
		t.Fatalf("results = %v, want first success and second ErrStaleRevision", errs)
	}
	if data, err := os.ReadFile(f.path("files/run.py")); err != nil || string(data) != "print('first')\n" {
		t.Fatalf("file = %q, %v; want the first writer's content", data, err)
	}
}

// TestReadDetectsConcurrentExternalChange checks a read during which the
// tree changes outside the coordinator fails instead of pairing content with
// a revision it does not belong to.
func TestReadDetectsConcurrentExternalChange(t *testing.T) {
	f := newFixture(t)
	_, err := f.coord.Read(context.Background(), "demo", func() error {
		write(t, f.path("files/other.py"), "x")
		return nil
	})
	if !errors.Is(err, ErrSourceUnstable) || !strings.Contains(err.Error(), "files/other.py") {
		t.Fatalf("Read = %v, want ErrSourceUnstable naming the changed path", err)
	}
}

// TestMutateReportsChangesOutsideScope checks a change outside the
// mutation's scope during the write is reported as ErrExternalChange naming
// it, with no revision, while the write itself stays applied.
func TestMutateReportsChangesOutsideScope(t *testing.T) {
	saveMetadata := func(f *fixture) error { return f.repo.SaveMetadata(t.Context(), "demo", "applied", "") }
	metadataSaved := func(t *testing.T, f *fixture) {
		if sc, err := f.repo.Load(t.Context(), "demo"); err != nil || sc.Description != "applied" {
			t.Fatalf("the write was not applied: %v, %+v", err, sc)
		}
	}
	tests := []struct {
		name     string
		scope    Scope
		write    func(f *fixture) error
		external func(t *testing.T, f *fixture)
		outside  string
		applied  func(t *testing.T, f *fixture)
	}{
		{
			name:     "a path scope reports an outside edit of the descriptor",
			scope:    Paths("files/deep/new.py"),
			write:    func(f *fixture) error { return f.repo.WriteFile(t.Context(), "demo", "files/deep/new.py", "x", 1<<20) },
			external: func(t *testing.T, f *fixture) { write(t, f.path("scenario.yaml"), "id: demo\nnodes: []\n") },
			outside:  "scenario.yaml",
			applied: func(t *testing.T, f *fixture) {
				if _, err := os.Stat(f.path("files/deep/new.py")); err != nil {
					t.Fatalf("the write was not applied: %v", err)
				}
			},
		},
		{
			name:     "the descriptor scope reports an outside edit of a file",
			scope:    Descriptor(),
			write:    saveMetadata,
			external: func(t *testing.T, f *fixture) { write(t, f.path("files/run.py"), "print('external')\n") },
			outside:  "files/run.py",
			applied:  metadataSaved,
		},
		{
			name:  "the descriptor scope reports an outside edit of a still-referenced shared type",
			scope: Descriptor(),
			write: saveMetadata,
			external: func(t *testing.T, f *fixture) {
				write(t, filepath.Join(f.shared, "box.yaml"), "runtime: image\nimage: {ref: shared:edited-meanwhile}\n")
			},
			outside: storage.DependencyChangePrefix + "box",
			applied: metadataSaved,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			rev, err := f.coord.Mutate(context.Background(), "demo", f.read(t), tt.scope, func() error {
				if err := tt.write(f); err != nil {
					return err
				}
				tt.external(t, f)
				return nil
			})
			if !errors.Is(err, ErrExternalChange) || !strings.Contains(err.Error(), tt.outside) || rev != "" {
				t.Fatalf("Mutate = %q, %v; want ErrExternalChange naming %s", rev, err, tt.outside)
			}
			tt.applied(t, f)
		})
	}
}

// TestMutateInScopeReturnsNewRevision checks a write that stays inside its
// scope, creating parent directories, returns the new current revision.
func TestMutateInScopeReturnsNewRevision(t *testing.T) {
	f := newFixture(t)
	before := f.read(t)
	rev, err := f.coord.Mutate(context.Background(), "demo", before, Paths("files/deep/new.py"), func() error {
		return f.repo.WriteFile(t.Context(), "demo", "files/deep/new.py", "x", 1<<20)
	})
	if err != nil || rev == before || rev != f.read(t) {
		t.Fatalf("Mutate = %q, %v; want the new current revision", rev, err)
	}
}

// TestCreateRefusalPassesThrough checks Create surfaces fn's own refusal
// (an existing id) without inventing a revision.
func TestCreateRefusalPassesThrough(t *testing.T) {
	f := newFixture(t)
	rev, err := f.coord.Create(context.Background(), "demo", func() error { return f.repo.Create(t.Context(), "demo", "", "", "", "") })
	if !errors.Is(err, storage.ErrExists) || rev != "" {
		t.Fatalf("Create over an existing id = %q, %v; want ErrExists", rev, err)
	}
}

// TestOperationErrorsPassThrough checks every entry point returns its
// body's error unchanged, issues no revision, and leaves the scenario
// unlocked.
func TestOperationErrorsPassThrough(t *testing.T) {
	boom := errors.New("boom")
	fail := func() error { return boom }
	tests := []struct {
		name string
		call func(ctx context.Context, f *fixture, rev string) (string, error)
	}{
		{"Read", func(ctx context.Context, f *fixture, _ string) (string, error) {
			return f.coord.Read(ctx, "demo", fail)
		}},
		{"Mutate", func(ctx context.Context, f *fixture, rev string) (string, error) {
			return f.coord.Mutate(ctx, "demo", rev, All(), fail)
		}},
		{"Remove", func(ctx context.Context, f *fixture, rev string) (string, error) {
			return "", f.coord.Remove(ctx, "demo", rev, fail)
		}},
		{"Create", func(ctx context.Context, f *fixture, _ string) (string, error) {
			return f.coord.Create(ctx, "fresh", fail)
		}},
		{"Snapshot", func(ctx context.Context, f *fixture, _ string) (string, error) {
			return f.coord.Snapshot(ctx, "demo", func(*storage.Snapshot) error { return boom })
		}},
		{"UpdateCatalog", func(ctx context.Context, f *fixture, _ string) (string, error) {
			return "", f.coord.UpdateCatalog(ctx, fail)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			rev, err := tt.call(context.Background(), f, f.read(t))
			if !errors.Is(err, boom) || rev != "" {
				t.Fatalf("%s = %q, %v; want fn's error and no revision", tt.name, rev, err)
			}
			f.read(t)
			if left := f.snapshots(t); len(left) != 0 {
				t.Fatalf("a failed call left snapshots: %v", left)
			}
		})
	}
}

// TestFailedObservationAfterTheBody checks an operation whose body leaves no
// observable scenario fails instead of issuing a revision.
func TestFailedObservationAfterTheBody(t *testing.T) {
	tests := []struct {
		name string
		call func(ctx context.Context, f *fixture, rev string) (string, error)
	}{
		{"Read", func(ctx context.Context, f *fixture, _ string) (string, error) {
			return f.coord.Read(ctx, "demo", func() error { _, err := f.repo.Delete(t.Context(), "demo"); return err })
		}},
		{"Mutate", func(ctx context.Context, f *fixture, rev string) (string, error) {
			return f.coord.Mutate(ctx, "demo", rev, All(), func() error { _, err := f.repo.Delete(t.Context(), "demo"); return err })
		}},
		{"Create", func(ctx context.Context, f *fixture, _ string) (string, error) {
			return f.coord.Create(ctx, "fresh", func() error { return nil })
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if rev, err := tt.call(context.Background(), f, f.read(t)); !errors.Is(err, fs.ErrNotExist) || rev != "" {
				t.Fatalf("%s = %q, %v; want fs.ErrNotExist and no revision", tt.name, rev, err)
			}
		})
	}
}

// TestObservationFailuresRefuseTheOperation checks a scenario whose sources
// cannot be observed is refused before the body runs: an invalid id, a
// missing scenario, an unresolvable local type, an instance identity that
// cannot be written.
func TestObservationFailuresRefuseTheOperation(t *testing.T) {
	tests := []struct {
		name  string
		id    string
		setup func(t *testing.T, f *fixture)
	}{
		{name: "an invalid id", id: "../escape"},
		{name: "a missing scenario", id: "ghost"},
		{
			name: "an unwritable local area",
			id:   "demo",
			setup: func(t *testing.T, f *fixture) {
				skipIfRoot(t)
				mkdir(t, f.local(""))
				if err := os.Chmod(f.local(""), 0o500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(f.local(""), 0o700) })
			},
		},
		{
			// The shared type the descriptor references cannot be looked up.
			name: "an unsearchable shared library",
			id:   "demo",
			setup: func(t *testing.T, f *fixture) {
				skipIfRoot(t)
				if err := os.Chmod(f.shared, 0o000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(f.shared, 0o700) })
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if tt.setup != nil {
				tt.setup(t, f)
			}
			if _, err := f.coord.Read(context.Background(), tt.id, never(t)); err == nil {
				t.Fatal("Read succeeded")
			}
			if _, err := f.coord.Snapshot(context.Background(), tt.id, func(*storage.Snapshot) error { return never(t)() }); err == nil {
				t.Fatal("Snapshot succeeded")
			}
		})
	}
}

// TestBrokenDescriptorStillHasRevision checks a scenario whose descriptor
// does not decode or references an invalid type id can still be observed -- so it can be fixed or deleted -- while a read that needs
// the descriptor reports the problem itself.
func TestBrokenDescriptorStillHasRevision(t *testing.T) {
	tests := []struct {
		name    string
		corrupt func(t *testing.T, f *fixture)
	}{
		{"undecodable", func(t *testing.T, f *fixture) { write(t, f.path("scenario.yaml"), "not: [valid") }},
		{"invalid type id", func(t *testing.T, f *fixture) {
			write(t, f.path("scenario.yaml"), "id: demo\nnodes:\n  - {name: a, type: \"Bad Type\"}\n")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			tt.corrupt(t, f)
			rev := f.read(t)
			if _, err := f.coord.Read(context.Background(), "demo", func() error {
				_, err := f.repo.Load(t.Context(), "demo")
				return err
			}); err == nil {
				t.Fatal("expected the load to report the broken descriptor")
			}
			if err := f.coord.Remove(context.Background(), "demo", rev, func() error { _, err := f.repo.Delete(t.Context(), "demo"); return err }); err != nil {
				t.Fatalf("Remove of a broken scenario: %v", err)
			}
		})
	}
}

// TestNodesFileKeepsTheScenarioObservable checks a src/nodes that is a
// regular file provides no local type, so the scenario still has a revision
// and can be removed.
func TestNodesFileKeepsTheScenarioObservable(t *testing.T) {
	f := newFixture(t)
	if err := os.RemoveAll(f.path("nodes")); err != nil {
		t.Fatal(err)
	}
	write(t, f.path("nodes"), "x")
	rev := f.read(t)
	if err := f.coord.Remove(t.Context(), "demo", rev, func() error { _, err := f.repo.Delete(t.Context(), "demo"); return err }); err != nil {
		t.Fatalf("Remove: %v", err)
	}
}

// TestLockReleasedAfterPanic checks a panicking critical section never
// leaves the scenario locked.
func TestLockReleasedAfterPanic(t *testing.T) {
	f := newFixture(t)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the body's panic did not propagate")
			}
		}()
		_, _ = f.coord.Mutate(context.Background(), "demo", f.read(t), Descriptor(), func() error { panic("boom") })
	}()
	done := make(chan struct{})
	go func() {
		f.read(t)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("scenario stayed locked after a panicking section")
	}
}

// TestAcquireHonorsCancellation checks a caller waiting for the lock gives up
// when its context ends.
func TestAcquireHonorsCancellation(t *testing.T) {
	f := newFixture(t)
	holding := make(chan struct{})
	release := make(chan struct{})
	held := make(chan error, 1)
	go func() {
		_, err := f.coord.Read(context.Background(), "demo", func() error {
			close(holding)
			<-release
			return nil
		})
		held <- err
	}()
	<-holding
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := f.coord.Read(ctx, "demo", never(t)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Read while locked = %v, want context.DeadlineExceeded", err)
	}
	close(release)
	if err := <-held; err != nil {
		t.Fatalf("holding Read: %v", err)
	}
}

// TestCancelledContextNeverRuns checks every entry point refuses an
// already-cancelled context without running its body, even when nothing
// holds the locks.
func TestCancelledContextNeverRuns(t *testing.T) {
	tests := []struct {
		name string
		call func(ctx context.Context, f *fixture, t *testing.T, rev string) error
	}{
		{"Read", func(ctx context.Context, f *fixture, t *testing.T, _ string) error {
			_, err := f.coord.Read(ctx, "demo", never(t))
			return err
		}},
		{"Mutate", func(ctx context.Context, f *fixture, t *testing.T, rev string) error {
			_, err := f.coord.Mutate(ctx, "demo", rev, All(), never(t))
			return err
		}},
		{"Remove", func(ctx context.Context, f *fixture, t *testing.T, rev string) error {
			return f.coord.Remove(ctx, "demo", rev, never(t))
		}},
		{"Create", func(ctx context.Context, f *fixture, t *testing.T, _ string) error {
			_, err := f.coord.Create(ctx, "fresh", never(t))
			return err
		}},
		{"Snapshot", func(ctx context.Context, f *fixture, t *testing.T, _ string) error {
			_, err := f.coord.Snapshot(ctx, "demo", func(*storage.Snapshot) error { return never(t)() })
			return err
		}},
		{"UpdateCatalog", func(ctx context.Context, f *fixture, t *testing.T, _ string) error {
			return f.coord.UpdateCatalog(ctx, never(t))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			rev := f.read(t)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			// The lock and the context are both ready: repeat to exercise
			// either choice of the select.
			for range 20 {
				if err := tt.call(ctx, f, t, rev); !errors.Is(err, context.Canceled) {
					t.Fatalf("%s with a cancelled context = %v, want context.Canceled", tt.name, err)
				}
			}
		})
	}
}

// TestNormalReadOpensNoAuthoredFile checks a coordinated read observes the
// tree from metadata alone: a binary in src/files/ that no process may open
// (mode 000) does not disturb a topology read or its revision.
func TestNormalReadOpensNoAuthoredFile(t *testing.T) {
	skipIfRoot(t)
	f := newFixture(t)
	blob := f.path("files/disk.img")
	write(t, blob, strings.Repeat("x", 1<<16))
	if err := os.Chmod(blob, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blob, 0o600) })
	first := f.read(t)
	if _, err := f.coord.Read(context.Background(), "demo", func() error {
		_, err := f.repo.Load(t.Context(), "demo")
		return err
	}); err != nil {
		t.Fatalf("topology read beside an unreadable binary: %v", err)
	}
	if f.read(t) != first {
		t.Fatal("revision changed across reads of an untouched tree")
	}
}

// TestFirstAccessRecoversLocalArea checks the first coordinated access of a
// scenario in a process removes snapshots and staged files a previous run
// left behind, and later accesses never do.
func TestFirstAccessRecoversLocalArea(t *testing.T) {
	f := newFixture(t)
	leftover := f.local("snapshots/snap-old")
	mkdir(t, leftover)
	f.read(t)
	if _, err := os.Stat(leftover); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("leftover snapshot survived the first access: %v", err)
	}
	mkdir(t, leftover)
	f.read(t)
	if _, err := os.Stat(leftover); err != nil {
		t.Fatalf("a later access swept the local area again: %v", err)
	}
}

// TestNewRecoversStaging checks construction removes Create and Import
// staging directories, accepts a root that does not exist yet, and fails on
// one it cannot read.
func TestNewRecoversStaging(t *testing.T) {
	root := t.TempDir()
	mkdir(t, filepath.Join(root, ".import-demo-1", "src"))
	write(t, filepath.Join(root, ".import-demo-1", ".heracles-staging"), ".import-demo-1")
	write(t, filepath.Join(root, "file"), "x")
	tests := []struct {
		name    string
		root    string
		wantErr bool
	}{
		{name: "staging directories are removed", root: root},
		{name: "a missing root is accepted", root: filepath.Join(root, "absent")},
		{name: "a root that is not a directory fails", root: filepath.Join(root, "file"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(t.Context(), storage.NewRepository(tt.root, "", ""), nil, slog.New(slog.DiscardHandler), time.Hour)
			if (err != nil) != tt.wantErr {
				t.Fatalf("New = %v, want error %v", err, tt.wantErr)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(root, ".import-demo-1")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("staging directory survived construction: %v", err)
	}
}

// TestSnapshotHandsOverOrRemoves checks fn receives a verified snapshot it
// then owns, at the current revision, and that a failing fn has its snapshot
// removed.
func TestSnapshotHandsOverOrRemoves(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	var kept *storage.Snapshot
	rev, err := f.coord.Snapshot(ctx, "demo", func(s *storage.Snapshot) error {
		kept = s
		return nil
	})
	if err != nil || rev != f.read(t) {
		t.Fatalf("Snapshot = %q, %v; want the current revision", rev, err)
	}
	t.Cleanup(func() { _ = kept.Remove(t.Context()) })
	if data, err := os.ReadFile(filepath.Join(kept.SrcDir(), "files", "run.py")); err != nil || string(data) != "print('v1')\n" {
		t.Fatalf("snapshot content = %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(kept.SrcDir(), "nodes", "box.yaml")); err != nil {
		t.Fatalf("snapshot lacks the inlined shared type: %v", err)
	}
	var dropped *storage.Snapshot
	boom := errors.New("boom")
	if _, err := f.coord.Snapshot(ctx, "demo", func(s *storage.Snapshot) error {
		dropped = s
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("Snapshot = %v, want fn's error", err)
	}
	if _, err := os.Stat(dropped.SrcDir()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("snapshot of a failed fn survived: %v", err)
	}
}

// TestSnapshotCreationFailure checks a snapshot that cannot be created
// fails before fn runs.
func TestSnapshotCreationFailure(t *testing.T) {
	f := newFixture(t)
	f.read(t)
	write(t, f.local("snapshots"), "not a directory")
	if _, err := f.coord.Snapshot(context.Background(), "demo", func(*storage.Snapshot) error { return never(t)() }); err == nil {
		t.Fatal("Snapshot succeeded without a snapshot area")
	}
}

// TestSnapshotRemovalFailureIsJoined checks a refused snapshot that cannot
// be removed reports the removal failure together with fn's error.
func TestSnapshotRemovalFailureIsJoined(t *testing.T) {
	skipIfRoot(t)
	f := newFixture(t)
	boom := errors.New("boom")
	area := f.local("snapshots")
	t.Cleanup(func() { _ = os.Chmod(area, 0o700) })
	_, err := f.coord.Snapshot(context.Background(), "demo", func(*storage.Snapshot) error {
		if err := os.Chmod(area, 0o500); err != nil {
			t.Fatal(err)
		}
		return boom
	})
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "remove snapshot") {
		t.Fatalf("Snapshot = %v, want fn's error joined with the removal failure", err)
	}
}

// TestCatalogWritesWaitForScenarioOperations checks a library write cannot
// land inside a coordinated scenario operation: it waits until the operation
// releases its locks, and the scenario's revision then changes.
func TestCatalogWritesWaitForScenarioOperations(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	inside := make(chan struct{})
	release := make(chan struct{})
	readDone := make(chan string, 1)
	go func() {
		rev, err := f.coord.Read(ctx, "demo", func() error {
			close(inside)
			<-release
			return nil
		})
		if err != nil {
			t.Errorf("Read: %v", err)
		}
		readDone <- rev
	}()
	<-inside
	wrote := make(chan error, 1)
	go func() {
		wrote <- f.coord.UpdateCatalog(ctx, func() error {
			return os.WriteFile(filepath.Join(f.shared, "box.yaml"), []byte("runtime: image\nimage: {ref: shared:v3}\n"), 0o600)
		})
	}()
	select {
	case err := <-wrote:
		t.Fatalf("a library write landed inside a coordinated read: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	before := <-readDone
	if err := <-wrote; err != nil {
		t.Fatalf("UpdateCatalog: %v", err)
	}
	if before == "" || f.read(t) == before {
		t.Fatal("the library write did not change the scenario revision")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := f.coord.UpdateCatalog(cancelled, never(t)); !errors.Is(err, context.Canceled) {
		t.Fatalf("UpdateCatalog with a cancelled context = %v", err)
	}
}

// TestReaderCancelledWhileWaitingForCatalog checks a scenario operation
// cancelled while it waits for a library write gives up with the context's
// error, never runs, and releases the scenario lock it already held.
func TestReaderCancelledWhileWaitingForCatalog(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	writing := make(chan struct{})
	release := make(chan struct{})
	writeDone := make(chan error, 1)
	go func() {
		writeDone <- f.coord.UpdateCatalog(ctx, func() error {
			close(writing)
			<-release
			return nil
		})
	}()
	<-writing

	waitCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := f.coord.Read(waitCtx, "demo", never(t)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Read waiting for the catalog = %v, want context.DeadlineExceeded", err)
	}
	// The scenario lock must be free again while the write still holds the
	// catalog.
	if refsOf(f.coord, "demo") != 0 {
		t.Fatal("a cancelled read left the scenario locked")
	}

	close(release)
	if err := <-writeDone; err != nil {
		t.Fatalf("UpdateCatalog: %v", err)
	}
	f.read(t)
}

// TestWriterCancelledWhileWaitingForCatalog checks a library write cancelled
// while it waits for scenario operations gives up with the context's error
// and never runs, not even once the catalog frees up, while the next write
// proceeds normally.
func TestWriterCancelledWhileWaitingForCatalog(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	reading := make(chan struct{})
	release := make(chan struct{})
	readDone := make(chan error, 1)
	go func() {
		_, err := f.coord.Read(ctx, "demo", func() error {
			close(reading)
			<-release
			return nil
		})
		readDone <- err
	}()
	<-reading

	waitCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	var ran atomic.Bool
	if err := f.coord.UpdateCatalog(waitCtx, func() error {
		ran.Store(true)
		return nil
	}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("UpdateCatalog waiting for a read = %v, want context.DeadlineExceeded", err)
	}

	close(release)
	if err := <-readDone; err != nil {
		t.Fatalf("Read: %v", err)
	}
	next := false
	if err := f.coord.UpdateCatalog(ctx, func() error {
		next = true
		return nil
	}); err != nil || !next {
		t.Fatalf("UpdateCatalog after the cancelled one = %v (ran: %v)", err, next)
	}
	if ran.Load() {
		t.Fatal("a cancelled library write ran its callback once the catalog freed up")
	}
}

// TestRecoveryNeededIsRecoveredUnderTheLock checks that an operation which
// leaves a journaled transaction half-way (reporting ErrRecoveryNeeded) has
// the scenario recovered before its lock is released, without touching a
// snapshot in use, and that a recovery which cannot complete keeps the
// scenario refused until it can.
func TestRecoveryNeededIsRecoveredUnderTheLock(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	var kept *storage.Snapshot
	if _, err := f.coord.Snapshot(ctx, "demo", func(s *storage.Snapshot) error {
		kept = s
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = kept.Remove(t.Context()) })
	txDir := f.local("git/transactions/replace-sources-x")
	_, err := f.coord.Mutate(ctx, "demo", f.read(t), All(), func() error {
		mkdir(t, txDir)
		write(t, filepath.Join(txDir, "journal.json"), `{"format":1,"op":"replace-sources","state":"publishing","binding":{"format":1}}`)
		if err := os.Rename(f.path(""), filepath.Join(txDir, "src.old")); err != nil {
			t.Fatal(err)
		}
		if err := os.CopyFS(filepath.Join(txDir, "src"), os.DirFS(filepath.Join(txDir, "src.old"))); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(txDir, "src", "files", "run.py"), "print('journaled')\n")
		return storage.ErrRecoveryNeeded
	})
	if !errors.Is(err, storage.ErrRecoveryNeeded) {
		t.Fatalf("Mutate = %v, want ErrRecoveryNeeded", err)
	}
	// Rolled forward at once: the new sources are in place and the journal gone.
	if data, err := os.ReadFile(f.path("files/run.py")); err != nil || !strings.Contains(string(data), "journaled") {
		t.Fatalf("transaction not completed under the lock: %q, %v", data, err)
	}
	if _, err := os.Stat(txDir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("completed transaction kept")
	}
	if data, err := os.ReadFile(filepath.Join(kept.SrcDir(), "files", "run.py")); err != nil || string(data) != "print('v1')\n" {
		t.Fatalf("the snapshot in use was touched by the recovery: %q, %v", data, err)
	}
	if !strings.Contains(f.logs.String(), "half-applied source transaction replayed") {
		t.Fatalf("the replay was not reported: %q", f.logs.String())
	}

	// An unresolvable transaction keeps the scenario refused until resolved.
	crafted := f.local("git/transactions/crafted")
	_, err = f.coord.Mutate(ctx, "demo", f.read(t), Paths("files/run.py"), func() error {
		mkdir(t, crafted)
		write(t, filepath.Join(crafted, "journal.json"), `{"format":1,"op":"replace-sources","state":"weird"}`)
		return storage.ErrRecoveryNeeded
	})
	if !errors.Is(err, storage.ErrRecoveryNeeded) || !strings.Contains(err.Error(), "recovery failed") {
		t.Fatalf("Mutate with an unresolvable journal = %v", err)
	}
	if _, err := f.coord.Read(ctx, "demo", never(t)); !errors.Is(err, storage.ErrRecoveryNeeded) {
		t.Fatalf("Read after a failed recovery = %v, want ErrRecoveryNeeded", err)
	}
	if err := os.RemoveAll(crafted); err != nil {
		t.Fatal(err)
	}
	f.read(t)
	if _, err := os.Stat(kept.SrcDir()); err != nil {
		t.Fatalf("the snapshot in use did not survive the retried recovery: %v", err)
	}
}

// refsOf returns how many operations hold or wait for id's record, 0 when
// there is none.
func refsOf(c *Coordinator, id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if st, ok := c.states[id]; ok {
		return st.refs
	}
	return 0
}

// recordedIDs returns the ids the coordinator keeps a record for.
func recordedIDs(c *Coordinator) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	ids := make([]string, 0, len(c.states))
	for id := range c.states {
		ids = append(ids, id)
	}
	return ids
}

// TestRecordsShrinkBack checks the per-id records of scenarios that were
// never observed -- invalid ids, missing scenarios, cancelled waiters -- are
// dropped once nothing holds or waits for them, while an observed scenario
// keeps its record until it is removed.
func TestRecordsShrinkBack(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.read(t)
	var wg sync.WaitGroup
	for i := range 200 {
		wg.Go(func() {
			ids := []string{fmt.Sprintf("ghost-%d", i), fmt.Sprintf("Bad Id %d", i)}
			for _, id := range ids {
				if _, err := f.coord.Read(ctx, id, never(t)); err == nil {
					t.Errorf("Read(%q) succeeded", id)
				}
			}
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			_, _ = f.coord.Create(cancelled, fmt.Sprintf("late-%d", i), never(t))
			if _, err := f.coord.Read(ctx, "demo", func() error { return nil }); err != nil {
				t.Errorf("Read(demo): %v", err)
			}
		})
	}
	wg.Wait()
	if got := recordedIDs(f.coord); !slices.Equal(got, []string{"demo"}) {
		t.Fatalf("records after many distinct ids = %d (%v...), want only demo", len(got), got[:min(len(got), 5)])
	}
	if err := f.coord.Remove(ctx, "demo", f.read(t), func() error { _, err := f.repo.Delete(t.Context(), "demo"); return err }); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if got := recordedIDs(f.coord); len(got) != 0 {
		t.Fatalf("records after removing demo = %v, want none", got)
	}
}

// TestWaiterKeepsTheRecord checks a record is kept while an operation waits
// for its lock, so the holder and the waiter always share one lock.
func TestWaiterKeepsTheRecord(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	holding, release := make(chan struct{}), make(chan struct{})
	first := make(chan error, 1)
	go func() {
		_, err := f.coord.Create(ctx, "fresh", func() error {
			close(holding)
			<-release
			return errors.New("refused")
		})
		first <- err
	}()
	<-holding
	second := make(chan error, 1)
	go func() {
		_, err := f.coord.Create(ctx, "fresh", func() error { return f.repo.Create(t.Context(), "fresh", "Fresh", "", "", "") })
		second <- err
	}()
	// Wait until the second Create is queued behind the first.
	deadline := time.Now().Add(5 * time.Second)
	for refsOf(f.coord, "fresh") < 2 {
		if time.Now().After(deadline) {
			close(release)
			t.Fatalf("the waiting Create holds no reference: refs = %d", refsOf(f.coord, "fresh"))
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	if err := <-first; err == nil {
		t.Fatal("first Create succeeded")
	}
	if err := <-second; err != nil {
		t.Fatalf("second Create: %v", err)
	}
	if got := recordedIDs(f.coord); !slices.Contains(got, "fresh") {
		t.Fatalf("records = %v, want the created scenario kept", got)
	}
}

// TestRepoReturnsTheRepository checks Repo returns the coordinator's
// repository.
func TestRepoReturnsTheRepository(t *testing.T) {
	f := newFixture(t)
	if f.coord.Repo() != f.repo {
		t.Fatal("Repo() is not the coordinator's repository")
	}
}

// TestSlowWaitNamesTheHolder checks an operation waiting for a scenario's
// sources longer than slowWait logs a warning naming the operation holding
// them, and that an uncontended operation logs no warning.
func TestSlowWaitNamesTheHolder(t *testing.T) {
	f := newFixture(t)
	coord, logs := newCoordinator(t, f.repo, 20*time.Millisecond)
	ctx := context.Background()
	if _, err := coord.Read(ctx, "demo", func() error { return nil }); err != nil {
		t.Fatalf("Read: %v", err)
	}
	if strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("an uncontended read warned: %q", logs.String())
	}

	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := coord.Snapshot(ctx, "demo", func(s *storage.Snapshot) error {
			close(held)
			<-release
			return s.Remove(t.Context())
		})
		done <- err
	}()
	<-held
	time.AfterFunc(100*time.Millisecond, func() { close(release) })
	if _, err := coord.Read(ctx, "demo", func() error { return nil }); err != nil {
		t.Fatalf("Read behind the snapshot: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	got := logs.String()
	for _, want := range []string{`msg="still waiting"`, `for="scenario sources"`, "scenario_id=demo", "op=read", "held_by=snapshot", "held_for="} {
		if !strings.Contains(got, want) {
			t.Fatalf("log %q lacks %q", got, want)
		}
	}
}

// TestSlowWaitForTheLibrary checks a node-type library write waiting behind
// a scenario operation, and an operation waiting behind that write, are each
// reported.
func TestSlowWaitForTheLibrary(t *testing.T) {
	f := newFixture(t)
	coord, logs := newCoordinator(t, f.repo, 20*time.Millisecond)
	ctx := context.Background()
	held, release := make(chan struct{}), make(chan struct{})
	readDone := make(chan error, 1)
	go func() {
		_, err := coord.Read(ctx, "demo", func() error {
			close(held)
			<-release
			return nil
		})
		readDone <- err
	}()
	<-held
	writing, finish := make(chan struct{}), make(chan struct{})
	writeDone := make(chan error, 1)
	go func() {
		writeDone <- coord.UpdateCatalog(ctx, func() error {
			close(writing)
			<-finish
			return nil
		})
	}()
	time.AfterFunc(60*time.Millisecond, func() { close(release) })
	if err := <-readDone; err != nil {
		t.Fatalf("Read: %v", err)
	}
	<-writing
	time.AfterFunc(60*time.Millisecond, func() { close(finish) })
	if _, err := coord.Read(ctx, "demo", func() error { return nil }); err != nil {
		t.Fatalf("Read behind the library write: %v", err)
	}
	if err := <-writeDone; err != nil {
		t.Fatalf("UpdateCatalog: %v", err)
	}
	got := logs.String()
	for _, want := range []string{`for="every scenario operation to end"`, `for="node-type library"`, `held_by="node-type library write"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("log %q lacks %q", got, want)
		}
	}
}
