package sources

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/domain/scenario/storage"
	"heracles/backend/domain/vcs"
)

// watch starts watching demo and closes the watcher when the test ends. It
// returns the first revision the watcher reports.
func (f *fixture) watch(t *testing.T) (*Watcher, string) {
	t.Helper()
	w, err := f.coord.Watch(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	t.Cleanup(w.Close)
	return w, next(t, w)
}

// mutate writes body to demo's src/-relative path rel at its current
// revision and returns the new revision.
func (f *fixture) mutate(t *testing.T, rel, body string) string {
	t.Helper()
	rev, err := f.coord.Mutate(t.Context(), "demo", f.read(t), Paths(rel), func() error {
		return os.WriteFile(f.path(rel), []byte(body), 0o600)
	})
	if err != nil {
		t.Fatalf("Mutate %s: %v", rel, err)
	}
	return rev
}

// next returns w's next revision, failing the test after a second.
func next(t *testing.T, w *Watcher) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	rev, err := w.Next(ctx)
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	return rev
}

// quiet checks w has no revision to report.
func quiet(t *testing.T, w *Watcher) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if rev, err := w.Next(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Next = %s, %v; want nothing", rev, err)
	}
}

// TestWatchReportsEachWrite checks the first revision is the current one, then
// each write is reported with the revision it returned.
func TestWatchReportsEachWrite(t *testing.T) {
	f := newFixture(t)
	w, first := f.watch(t)
	if first != f.read(t) {
		t.Fatalf("first = %s, want the current revision", first)
	}
	for rel, body := range map[string]string{"files/run.py": "print('v2')\n", "scenario.yaml": "id: demo\ndescription: d\nnodes: []\n"} {
		rev := f.mutate(t, rel, body)
		if got := next(t, w); got != rev {
			t.Fatalf("after writing %s = %s, want %s", rel, got, rev)
		}
	}
	quiet(t, w)
}

// TestWatchCoalesces checks writes made before Next arrive as one revision, the
// latest, and a change undone before it as none.
func TestWatchCoalesces(t *testing.T) {
	f := newFixture(t)
	w, _ := f.watch(t)
	f.mutate(t, "files/run.py", "print('v2')\n")
	rev := f.mutate(t, "notes.md", "notes\n")
	if got := next(t, w); got != rev {
		t.Fatalf("Next = %s, want %s", got, rev)
	}
	for _, change := range []func() error{
		func() error { return os.Mkdir(f.path("empty"), 0o750) },
		func() error { return os.Remove(f.path("empty")) },
	} {
		if _, err := f.coord.Mutate(t.Context(), "demo", f.read(t), Paths("empty"), change); err != nil {
			t.Fatal(err)
		}
	}
	quiet(t, w)
}

// TestWatchReportsWhatAFailedWriteLeft checks a write that fails after
// changing the sources is still reported, and one that changed nothing is
// not.
func TestWatchReportsWhatAFailedWriteLeft(t *testing.T) {
	f := newFixture(t)
	w, _ := f.watch(t)
	boom := errors.New("boom")
	if _, err := f.coord.Mutate(t.Context(), "demo", f.read(t), Paths("files"), func() error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("Mutate = %v, want boom", err)
	}
	quiet(t, w)
	if _, err := f.coord.Mutate(t.Context(), "demo", f.read(t), Paths("files"), func() error {
		write(t, f.path("files/half.py"), "x\n")
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("Mutate = %v, want boom", err)
	}
	if got := next(t, w); got != f.read(t) {
		t.Fatalf("Next = %s, want the half-written revision", got)
	}
}

// TestWatchReportsAWriteOutsideItsScope checks a write that also caught an
// outside change, refused with ErrExternalChange but applied, is reported.
func TestWatchReportsAWriteOutsideItsScope(t *testing.T) {
	f := newFixture(t)
	w, _ := f.watch(t)
	_, err := f.coord.Mutate(t.Context(), "demo", f.read(t), Paths("files/run.py"), func() error {
		write(t, f.path("files/run.py"), "print('v2')\n")
		write(t, f.path("scenario.yaml"), "id: demo\ndescription: outside\nnodes:\n  - {name: a, image: box:1}\n")
		return nil
	})
	if !errors.Is(err, ErrExternalChange) {
		t.Fatalf("Mutate = %v, want ErrExternalChange", err)
	}
	if got := next(t, w); got != f.read(t) {
		t.Fatalf("Next = %s, want the current revision", got)
	}
}

// TestWatchEndsOnRemoval checks a deletion ends every watcher of the
// scenario with ErrScenarioRemoved, a not-found error, and forgets them.
func TestWatchEndsOnRemoval(t *testing.T) {
	f := newFixture(t)
	w, _ := f.watch(t)
	f.mutate(t, "files/run.py", "print('v2')\n")
	if err := f.coord.Remove(t.Context(), "demo", f.read(t), func() error { _, err := f.repo.Delete(t.Context(), "demo"); return err }); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	_, err := w.Next(t.Context())
	if !errors.Is(err, ErrScenarioRemoved) || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Next = %v, want ErrScenarioRemoved", err)
	}
	if len(f.coord.watchers) != 0 {
		t.Fatalf("watchers left after removal: %v", f.coord.watchers)
	}
	w.Close()
}

// TestWatchRefusals checks an unknown scenario and a context already done
// are refused and leave no watcher.
func TestWatchRefusals(t *testing.T) {
	f := newFixture(t)
	if _, err := f.coord.Watch(t.Context(), "absent"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Watch absent = %v, want not found", err)
	}
	done, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := f.coord.Watch(done, "demo"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Watch with a done context = %v, want Canceled", err)
	}
	if len(f.coord.watchers) != 0 {
		t.Fatalf("watchers left after refusals: %v", f.coord.watchers)
	}
}

// TestWatchNextHonorsCancellation checks Next returns ctx's error once ctx
// ends while it waits.
func TestWatchNextHonorsCancellation(t *testing.T) {
	f := newFixture(t)
	w, _ := f.watch(t)
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(10*time.Millisecond, cancel)
	if _, err := w.Next(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Next = %v, want Canceled", err)
	}
}

// TestWatchNeverBlocksWriters checks a watcher that does not read lets a
// burst of writes through, and a reader racing the writers ends on the
// last revision without ever seeing one twice in a row.
func TestWatchNeverBlocksWriters(t *testing.T) {
	f := newFixture(t)
	idle, _ := f.watch(t)
	reader, first := f.watch(t)
	const writes = 20
	last := make(chan string, 1)
	go func() {
		rev := first
		for i := range writes {
			var err error
			rev, err = f.coord.Mutate(context.Background(), "demo", rev, Paths("files/run.py"), func() error {
				return os.WriteFile(f.path("files/run.py"), []byte(fmt.Sprintf("print(%d)\n%s", i, strings.Repeat("#", i))), 0o600)
			})
			if err != nil {
				t.Errorf("Mutate %d: %v", i, err)
				break
			}
		}
		last <- rev
	}()
	final := <-last
	seen := first
	for seen != final {
		got := next(t, reader)
		if got == seen {
			t.Fatalf("Next = %s twice in a row", got)
		}
		seen = got
	}
	if got := next(t, idle); got != final {
		t.Fatalf("idle watcher's Next = %s, want the final revision %s", got, final)
	}
}

// TestMutateAppliedButUnreadable checks a write whose sources cannot be read
// after it is reported as applied, to be reloaded, and that the next reader
// tells the watchers.
func TestMutateAppliedButUnreadable(t *testing.T) {
	skipIfRoot(t)
	f := newFixture(t)
	w, _ := f.watch(t)
	dir := f.path("files")
	_, err := f.coord.Mutate(t.Context(), "demo", f.read(t), Paths("files/run.py"), func() error {
		write(t, f.path("files/run.py"), "print('v2')\n")
		return os.Chmod(dir, 0)
	})
	if chmodErr := os.Chmod(dir, 0o750); chmodErr != nil {
		t.Fatal(chmodErr)
	}
	if !errors.Is(err, ErrExternalChange) {
		t.Fatalf("Mutate = %v, want ErrExternalChange", err)
	}
	rev := f.read(t)
	if got := next(t, w); got != rev {
		t.Fatalf("Next = %s, want the revision %s of the write", got, rev)
	}
}

// liveStores opens stores for a live context only.
type liveStores struct{ vcs.Store }

// Open returns the store itself, or ctx's error.
func (s liveStores) Open(ctx context.Context, _ string) (vcs.Store, error) { return s, ctx.Err() }

// ApplyRefMoves moves nothing.
func (liveStores) ApplyRefMoves([]vcs.RefMove) error { return nil }

// Close releases nothing.
func (liveStores) Close() error { return nil }

// TestMutateOutlivesItsCaller checks a write whose caller goes away halfway
// through a source replacement is completed, and reported.
func TestMutateOutlivesItsCaller(t *testing.T) {
	f := newFixture(t)
	f.coord.stores = liveStores{}
	w, first := f.watch(t)
	tx := f.local("git/transactions/replace-sources-x")
	ctx, cancel := context.WithCancel(t.Context())
	_, err := f.coord.Mutate(ctx, "demo", first, All(), func() error {
		mkdir(t, filepath.Join(tx, "src"))
		write(t, filepath.Join(tx, "journal.json"), `{"format":1,"op":"replace-sources","state":"publishing","binding":{"format":1},"refs":[{}]}`)
		write(t, filepath.Join(tx, "src", "scenario.yaml"), "id: demo\nnodes: []\n")
		cancel()
		return errors.Join(storage.ErrRecoveryNeeded, os.Rename(f.path(""), filepath.Join(tx, "src.old")))
	})
	if !errors.Is(err, storage.ErrRecoveryNeeded) || !errors.Is(err, context.Canceled) {
		t.Fatalf("Mutate = %v, want its replay stopped by the caller's cancellation", err)
	}
	if got := next(t, w); got == first || got != f.read(t) {
		t.Fatalf("Next = %s after %s, want the revision of the replaced sources", got, first)
	}
}

// TestWatchReportsWhatAReadFinds checks a change made outside Heracles is
// reported once an operation observes it.
func TestWatchReportsWhatAReadFinds(t *testing.T) {
	f := newFixture(t)
	w, _ := f.watch(t)
	write(t, f.path("files/outside.py"), "x\n")
	quiet(t, w)
	rev := f.read(t)
	if got := next(t, w); got != rev {
		t.Fatalf("Next = %s, want %s", got, rev)
	}
}
