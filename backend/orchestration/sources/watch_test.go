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
)

// watch starts watching demo and closes the watcher when the test ends.
func (f *fixture) watch(t *testing.T) (*Watcher, Change) {
	t.Helper()
	w, first, err := f.coord.Watch(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	t.Cleanup(w.Close)
	return w, first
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

// next returns w's next change, failing the test after a second.
func next(t *testing.T, w *Watcher) Change {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	change, err := w.Next(ctx)
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	return change
}

// quiet checks w has no change to report.
func quiet(t *testing.T, w *Watcher) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if change, err := w.Next(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Next = %+v, %v; want no change", change, err)
	}
}

// TestWatchReportsEachWrite checks the first change is the current revision
// without parts, then each write is reported with the revision it returned
// and the area it touched.
func TestWatchReportsEachWrite(t *testing.T) {
	f := newFixture(t)
	w, first := f.watch(t)
	if first != (Change{Revision: f.read(t)}) {
		t.Fatalf("first = %+v, want the current revision and no parts", first)
	}
	rev := f.mutate(t, "files/run.py", "print('v2')\n")
	if got := next(t, w); got != (Change{Revision: rev, Parts: PartFiles}) {
		t.Fatalf("after a file write = %+v, want %s with PartFiles", got, rev)
	}
	rev = f.mutate(t, "scenario.yaml", "id: demo\ndescription: d\nnodes:\n  - {name: a, type: box}\n")
	if got := next(t, w); got != (Change{Revision: rev, Parts: PartDescriptor}) {
		t.Fatalf("after a descriptor write = %+v, want %s with PartDescriptor", got, rev)
	}
	quiet(t, w)
}

// TestWatchCoalesces checks writes made before Next arrive as one change:
// the latest revision and the union of the areas.
func TestWatchCoalesces(t *testing.T) {
	f := newFixture(t)
	w, _ := f.watch(t)
	f.mutate(t, "files/run.py", "print('v2')\n")
	f.mutate(t, "notes.md", "notes\n")
	rev := f.mutate(t, "scenario.yaml", "id: demo\ndescription: d\nnodes:\n  - {name: a, type: box}\n")
	if got := next(t, w); got != (Change{Revision: rev, Parts: PartFiles | PartOther | PartDescriptor}) {
		t.Fatalf("Next = %+v, want %s with files, other and descriptor", got, rev)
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
	if got := next(t, w); got != (Change{Revision: f.read(t), Parts: PartFiles}) {
		t.Fatalf("Next = %+v, want the half-written revision with PartFiles", got)
	}
}

// TestWatchReportsAWriteOutsideItsScope checks a write that also caught an
// outside change, refused with ErrExternalChange but applied, is reported.
func TestWatchReportsAWriteOutsideItsScope(t *testing.T) {
	f := newFixture(t)
	w, _ := f.watch(t)
	_, err := f.coord.Mutate(t.Context(), "demo", f.read(t), Paths("files/run.py"), func() error {
		write(t, f.path("files/run.py"), "print('v2')\n")
		write(t, f.path("scenario.yaml"), "id: demo\ndescription: outside\nnodes:\n  - {name: a, type: box}\n")
		return nil
	})
	if !errors.Is(err, ErrExternalChange) {
		t.Fatalf("Mutate = %v, want ErrExternalChange", err)
	}
	if got := next(t, w); got != (Change{Revision: f.read(t), Parts: PartFiles | PartDescriptor}) {
		t.Fatalf("Next = %+v, want the current revision with files and descriptor", got)
	}
}

// TestWatchReportsSharedTypeChanges checks a library write that changes a
// type the scenario uses is reported as PartNodeTypes, and one that changes
// an unused type is not.
func TestWatchReportsSharedTypeChanges(t *testing.T) {
	f := newFixture(t)
	w, _ := f.watch(t)
	library := func(name, body string) {
		t.Helper()
		if err := f.coord.UpdateCatalog(t.Context(), func() error {
			return os.WriteFile(filepath.Join(f.shared, name), []byte(body), 0o600)
		}); err != nil {
			t.Fatalf("UpdateCatalog: %v", err)
		}
	}
	library("crate.yaml", "runtime: image\nimage: {ref: crate:v2}\n")
	quiet(t, w)
	library("box.yaml", "runtime: image\nimage: {ref: shared:v2}\n")
	if got := next(t, w); got != (Change{Revision: f.read(t), Parts: PartNodeTypes}) {
		t.Fatalf("Next = %+v, want the new revision with PartNodeTypes", got)
	}
}

// TestWatchKeepsAWriteThatRacesALibraryWrite checks a file written while Next
// waits to re-read the revision, after a library write, is reported as
// PartFiles and not as a node-type change alone.
func TestWatchKeepsAWriteThatRacesALibraryWrite(t *testing.T) {
	f := newFixture(t)
	w, _ := f.watch(t)
	if err := f.coord.UpdateCatalog(t.Context(), func() error { return nil }); err != nil {
		t.Fatalf("UpdateCatalog: %v", err)
	}
	got := make(chan Change, 1)
	rev, err := f.coord.Mutate(t.Context(), "demo", f.read(t), Paths("files/run.py"), func() error {
		go func() {
			change, _ := w.Next(t.Context())
			got <- change
		}()
		// Next has taken the library write and now waits for this one's lock
		for taken := false; !taken; time.Sleep(time.Millisecond) {
			f.coord.mu.Lock()
			taken = !w.recheck
			f.coord.mu.Unlock()
		}
		return os.WriteFile(f.path("files/run.py"), []byte("print('v2')\n"), 0o600)
	})
	if err != nil {
		t.Fatalf("Mutate: %v", err)
	}
	if change := <-got; change.Revision != rev || change.Parts&PartFiles == 0 {
		t.Fatalf("Next = %+v, want %s with PartFiles", change, rev)
	}
}

// TestWatchEndsOnRemoval checks a deletion ends every watcher of the
// scenario with ErrScenarioRemoved, a not-found error, and frees their
// slots.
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
	if f.coord.watched("demo") || f.coord.watcherCount != 0 {
		t.Fatalf("watchers left after removal: %d", f.coord.watcherCount)
	}
	w.Close()
}

// TestWatchRefusals checks an unknown scenario and a context already done
// are refused without registering anything.
func TestWatchRefusals(t *testing.T) {
	f := newFixture(t)
	if _, _, err := f.coord.Watch(t.Context(), "absent"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Watch absent = %v, want not found", err)
	}
	done, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := f.coord.Watch(done, "demo"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Watch with a done context = %v, want Canceled", err)
	}
	if f.coord.watcherCount != 0 {
		t.Fatalf("watcherCount = %d after refusals, want 0", f.coord.watcherCount)
	}
}

// TestWatchBounds checks the per-scenario and total bounds refuse with
// ErrTooManyWatchers, and Close, idempotent, frees a slot.
func TestWatchBounds(t *testing.T) {
	f := newFixture(t)
	watchers := make([]*Watcher, maxScenarioWatchers)
	for i := range watchers {
		watchers[i], _ = f.watch(t)
	}
	if _, _, err := f.coord.Watch(t.Context(), "demo"); !errors.Is(err, ErrTooManyWatchers) {
		t.Fatalf("Watch past the scenario bound = %v, want ErrTooManyWatchers", err)
	}
	watchers[0].Close()
	watchers[0].Close()
	if f.coord.watcherCount != maxScenarioWatchers-1 {
		t.Fatalf("watcherCount = %d after Close, want %d", f.coord.watcherCount, maxScenarioWatchers-1)
	}
	f.watch(t)

	f.coord.mu.Lock()
	f.coord.watcherCount = maxWatchers
	f.coord.mu.Unlock()
	if _, _, err := f.coord.Watch(t.Context(), "demo"); !errors.Is(err, ErrTooManyWatchers) {
		t.Fatalf("Watch past the total bound = %v, want ErrTooManyWatchers", err)
	}
	f.coord.mu.Lock()
	f.coord.watcherCount = maxScenarioWatchers
	f.coord.mu.Unlock()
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
		rev := first.Revision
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
	seen := first.Revision
	for seen != final {
		got := next(t, reader)
		if got.Revision == seen || got.Parts != PartFiles {
			t.Fatalf("Next = %+v after %s, want a new revision with PartFiles", got, seen)
		}
		seen = got.Revision
	}
	if got := next(t, idle); got.Revision != final {
		t.Fatalf("idle watcher's Next = %+v, want the final revision %s", got, final)
	}
}

// TestPartOf checks each Changes entry maps to its area.
func TestPartOf(t *testing.T) {
	cases := map[string]Part{
		"scenario.yaml":                        PartDescriptor,
		"files":                                PartFiles,
		"files/plc/pid.py":                     PartFiles,
		"nodes":                                PartNodeTypes,
		"nodes/box.yaml":                       PartNodeTypes,
		storage.DependencyChangePrefix + "box": PartNodeTypes,
		"":                                     PartOther,
		"README.md":                            PartOther,
		"filesystem.txt":                       PartOther,
	}
	for change, want := range cases {
		if got := partOf(change); got != want {
			t.Errorf("partOf(%q) = %d, want %d", change, got, want)
		}
	}
}
