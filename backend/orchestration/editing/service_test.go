package editing

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/config"
	"heracles/backend/domain/scenario/storage"
	"heracles/backend/orchestration/sources"
)

// fixture is a Service over one scenario "demo" with a controllable clock.
type fixture struct {
	t     *testing.T
	root  string
	cfg   *config.AppConfig
	repo  *storage.Repository
	coord *sources.Coordinator
	svc   *Service
	clock time.Time
}

// newFixture builds a scenario "demo" in a temp directory and a Service over
// it, with editing.unreachable_after of one minute.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join(root, "demo", "src")
	if err := os.MkdirAll(src, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "scenario.yaml"), []byte("id: demo\nnodes: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.AppConfig{
		Paths:   config.Paths{ScenariosDir: root, NodeTypesDir: t.TempDir(), CustomNodeTypesDir: t.TempDir()},
		Editing: config.Editing{UnreachableAfter: time.Minute},
	}
	repo := storage.NewRepository(root, cfg.Paths.NodeTypesDir, cfg.Paths.CustomNodeTypesDir)
	coord, err := sources.New(t.Context(), repo, nil, slog.New(slog.DiscardHandler), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, root: root, cfg: cfg, repo: repo, coord: coord, clock: time.Unix(1_700_000_000, 0).UTC()}
	f.svc = f.service()
	return f
}

// service builds a Service over the fixture's coordinator, started at the
// clock's current time, as a (re)started backend would be.
func (f *fixture) service() *Service {
	return New(f.cfg, f.coord, func() time.Time { return f.clock })
}

// advance moves the clock.
func (f *fixture) advance(d time.Duration) { f.clock = f.clock.Add(d) }

// open registers sessionID on demo with work and returns its generation.
func (f *fixture) open(sessionID string, work Work) uint64 {
	f.t.Helper()
	gen, err := f.svc.Open(f.t.Context(), "demo", OpenRequest{SessionID: sessionID, Work: work})
	if err != nil {
		f.t.Fatalf("Open(%s): %v", sessionID, err)
	}
	return gen
}

// sessions reads demo's sessions as a removal would.
func (f *fixture) sessions(requester string) []Session {
	f.t.Helper()
	instance, err := f.repo.EnsureInstance(f.t.Context(), "demo")
	if err != nil {
		f.t.Fatal(err)
	}
	out, err := f.svc.Sessions(f.t.Context(), "demo", instance, requester)
	if err != nil {
		f.t.Fatalf("Sessions: %v", err)
	}
	return out
}

// recordPath is demo's editing record on disk.
func (f *fixture) recordPath() string {
	return filepath.Join(f.root, "demo", ".heracles", "editing.json")
}

var (
	clean = Work{Canvas: storage.EditingCanvasSaved}
	dirty = Work{Canvas: storage.EditingCanvasSaved, Buffers: []Buffer{{Path: "files/run.py", State: storage.EditingDirty}}}
)

func TestOpenRegistersAReachableSessionAtGenerationOne(t *testing.T) {
	f := newFixture(t)
	gen, err := f.svc.Open(t.Context(), "demo", OpenRequest{SessionID: "tab-aaaaaaaa", ClientID: "browser-1", Work: clean})
	if err != nil || gen != 1 {
		t.Fatalf("Open = %d, %v", gen, err)
	}
	got := f.sessions("")
	if len(got) != 1 {
		t.Fatalf("sessions = %+v", got)
	}
	s := got[0]
	if s.ID != "tab-aaaaaaaa" || s.ClientID != "browser-1" || s.Generation != 1 || s.Sequence != 0 ||
		!s.OpenedAt.Equal(f.clock) || !s.LastSeen.Equal(f.clock) || !s.Reachable || s.Requester {
		t.Fatalf("session after open = %+v", s)
	}
	// A second tab is another session.
	f.open("tab-bbbbbbbb", clean)
	if got := f.sessions(""); len(got) != 2 {
		t.Fatalf("sessions after a second tab = %+v", got)
	}
}

func TestSessionsMarksOnlyTheRequester(t *testing.T) {
	f := newFixture(t)
	f.open("tab-aaaaaaaa", clean)
	f.open("tab-bbbbbbbb", clean)
	for _, tc := range []struct {
		name      string
		requester string
		want      [2]bool
	}{
		{"no requester", "", [2]bool{false, false}},
		{"first tab", "tab-aaaaaaaa", [2]bool{true, false}},
		{"unknown tab", "tab-zzzzzzzz", [2]bool{false, false}},
	} {
		got := f.sessions(tc.requester)
		if got[0].Requester != tc.want[0] || got[1].Requester != tc.want[1] {
			t.Fatalf("%s: requester flags = %v, %v", tc.name, got[0].Requester, got[1].Requester)
		}
	}
}

func TestUpdateAppliesOnlyReportsNewerThanTheLastApplied(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	f.open("tab-aaaaaaaa", clean)
	steps := []struct {
		name     string
		sequence uint64
		work     Work
		wantGen  uint64
		wantWork Work
	}{
		{"first report applied", 1, dirty, 2, dirty},
		{"same sequence ignored", 1, clean, 2, dirty},
		{"newer report applied", 3, clean, 3, clean},
		{"older sequence ignored", 2, dirty, 3, clean},
	}
	for _, st := range steps {
		gen, err := f.svc.Update(ctx, "demo", "tab-aaaaaaaa", st.sequence, st.work)
		if err != nil || gen != st.wantGen {
			t.Fatalf("%s: Update = %d, %v", st.name, gen, err)
		}
		s := f.sessions("")[0]
		if s.Generation != st.wantGen || len(s.Work.Buffers) != len(st.wantWork.Buffers) {
			t.Fatalf("%s: recorded %+v", st.name, s)
		}
	}
	if s := f.sessions("")[0]; s.Sequence != 3 {
		t.Fatalf("sequence = %d, want 3", s.Sequence)
	}
}

func TestReopeningFromTheSameTabResetsTheSessionAndAdvancesItsGeneration(t *testing.T) {
	f := newFixture(t)
	f.open("tab-aaaaaaaa", clean)
	if _, err := f.svc.Update(t.Context(), "demo", "tab-aaaaaaaa", 5, clean); err != nil {
		t.Fatal(err)
	}
	f.advance(time.Second)
	if gen := f.open("tab-aaaaaaaa", dirty); gen != 3 {
		t.Fatalf("reopen generation = %d, want 3", gen)
	}
	got := f.sessions("")
	if len(got) != 1 || got[0].Sequence != 0 || len(got[0].Work.Buffers) != 1 || !got[0].OpenedAt.Equal(f.clock) {
		t.Fatalf("sessions after reopening = %+v", got)
	}
}

func TestCloseRemovesTheSessionAndTheLastOneRemovesTheRecord(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	f.open("tab-aaaaaaaa", dirty)
	f.open("tab-bbbbbbbb", clean)
	if err := f.svc.Close(ctx, "demo", "tab-aaaaaaaa"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := f.sessions(""); len(got) != 1 || got[0].ID != "tab-bbbbbbbb" {
		t.Fatalf("sessions after close = %+v", got)
	}
	// Closing again, or a session never opened, is already closed.
	for _, id := range []string{"tab-aaaaaaaa", "tab-zzzzzzzz"} {
		if err := f.svc.Close(ctx, "demo", id); err != nil {
			t.Fatalf("Close(%s) = %v", id, err)
		}
	}
	if err := f.svc.Close(ctx, "demo", "tab-bbbbbbbb"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.recordPath()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the record outlived the last session: %v", err)
	}
	// A closed session is unknown, not released.
	if err := f.svc.Touch(ctx, "demo", "tab-aaaaaaaa"); !errors.Is(err, ErrSessionUnknown) {
		t.Fatalf("Touch after Close = %v", err)
	}
}

func TestOperationsOnAnUnregisteredSessionAreRefusedAsUnknown(t *testing.T) {
	f := newFixture(t)
	f.open("tab-bbbbbbbb", clean)
	ops := map[string]func(ctx context.Context) error{
		"update": func(ctx context.Context) error {
			_, err := f.svc.Update(ctx, "demo", "tab-aaaaaaaa", 1, clean)
			return err
		},
		"touch":   func(ctx context.Context) error { return f.svc.Touch(ctx, "demo", "tab-aaaaaaaa") },
		"release": func(ctx context.Context) error { return f.svc.Release(ctx, "demo", "tab-aaaaaaaa", 1) },
	}
	for name, op := range ops {
		t.Run(name, func(t *testing.T) {
			if err := op(t.Context()); !errors.Is(err, ErrSessionUnknown) {
				t.Fatalf("%s = %v, want ErrSessionUnknown", name, err)
			}
		})
	}
	if got := f.sessions(""); len(got) != 1 || got[0].Generation != 1 {
		t.Fatalf("a refused operation changed the record: %+v", got)
	}
}

func TestOperationsOnAMissingScenarioFailAsNotExist(t *testing.T) {
	f := newFixture(t)
	ops := map[string]func(ctx context.Context) error{
		"open": func(ctx context.Context) error {
			_, err := f.svc.Open(ctx, "ghost", OpenRequest{SessionID: "tab-aaaaaaaa", Work: clean})
			return err
		},
		"update": func(ctx context.Context) error {
			_, err := f.svc.Update(ctx, "ghost", "tab-aaaaaaaa", 1, clean)
			return err
		},
		"touch":   func(ctx context.Context) error { return f.svc.Touch(ctx, "ghost", "tab-aaaaaaaa") },
		"close":   func(ctx context.Context) error { return f.svc.Close(ctx, "ghost", "tab-aaaaaaaa") },
		"release": func(ctx context.Context) error { return f.svc.Release(ctx, "ghost", "tab-aaaaaaaa", 1) },
	}
	for name, op := range ops {
		t.Run(name, func(t *testing.T) {
			if err := op(t.Context()); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("%s = %v, want fs.ErrNotExist", name, err)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(f.root, "ghost")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("an operation created the missing scenario: %v", err)
	}
}

func TestMalformedRequestsAreRefusedAndRecordNothing(t *testing.T) {
	f := newFixture(t)
	f.open("tab-aaaaaaaa", clean)
	odd := Work{Canvas: storage.EditingCanvasSaved, Buffers: []Buffer{{Path: "a", State: "odd"}}}
	blank := Work{Canvas: storage.EditingCanvasSaved, Buffers: []Buffer{{Path: " ", State: storage.EditingDirty}}}
	open := func(req OpenRequest) func(context.Context) error {
		return func(ctx context.Context) error { _, err := f.svc.Open(ctx, "demo", req); return err }
	}
	update := func(sessionID string, work Work) func(context.Context) error {
		return func(ctx context.Context) error { _, err := f.svc.Update(ctx, "demo", sessionID, 9, work); return err }
	}
	for _, tc := range []struct {
		name string
		op   func(context.Context) error
	}{
		{"open with a short id", open(OpenRequest{SessionID: "short", Work: clean})},
		{"open with a path id", open(OpenRequest{SessionID: "../../../x", Work: clean})},
		{"open without a canvas state", open(OpenRequest{SessionID: "tab-bbbbbbbb"})},
		{"open with an unknown buffer state", open(OpenRequest{SessionID: "tab-bbbbbbbb", Work: odd})},
		{"open with a blank buffer path", open(OpenRequest{SessionID: "tab-bbbbbbbb", Work: blank})},
		{"update with a bad id", update("bad id", clean)},
		{"update with an unknown buffer state", update("tab-aaaaaaaa", odd)},
		{"touch with a bad id", func(ctx context.Context) error { return f.svc.Touch(ctx, "demo", "bad id") }},
		{"close with a bad id", func(ctx context.Context) error { return f.svc.Close(ctx, "demo", "bad id") }},
		{"release with a bad id", func(ctx context.Context) error { return f.svc.Release(ctx, "demo", "bad id", 1) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.op(t.Context()); !errors.Is(err, ErrInvalidSession) {
				t.Fatalf("err = %v, want ErrInvalidSession", err)
			}
		})
	}
	if got := f.sessions(""); len(got) != 1 || got[0].Generation != 1 || got[0].Sequence != 0 {
		t.Fatalf("a refused request changed the record: %+v", got)
	}
}

func TestTouchRefusesACancelledContext(t *testing.T) {
	f := newFixture(t)
	f.open("tab-aaaaaaaa", clean)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := f.svc.Touch(ctx, "demo", "tab-aaaaaaaa"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Touch = %v, want context.Canceled", err)
	}
}

func TestOnlyAnUnreachableSessionCanBeReleasedAndOnlyExplicitly(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	gen := f.open("tab-aaaaaaaa", dirty)
	// Heard a moment ago: live, whoever asks.
	if err := f.svc.Release(ctx, "demo", "tab-aaaaaaaa", gen); !errors.Is(err, ErrSessionLive) {
		t.Fatalf("Release of a live session = %v", err)
	}
	f.advance(59 * time.Second)
	if s := f.sessions(""); !s[0].Reachable {
		t.Fatalf("reachable before the silence passed: %+v", s[0])
	}
	// A heartbeat keeps it reachable without touching the record.
	if err := f.svc.Touch(ctx, "demo", "tab-aaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	f.advance(59 * time.Second)
	if s := f.sessions(""); !s[0].Reachable || s[0].Generation != gen || !s[0].LastSeen.Equal(f.clock.Add(-59*time.Second)) {
		t.Fatalf("after a heartbeat: %+v", s[0])
	}
	// Silence of exactly the threshold: not reachable, still blocking,
	// nothing released on its own.
	f.advance(time.Second)
	s := f.sessions("")
	if s[0].Reachable || !s[0].Blocks() {
		t.Fatalf("after the silence: %+v", s[0])
	}
	// A generation other than the one inspected is refused: the tab may
	// have reported since.
	if err := f.svc.Release(ctx, "demo", "tab-aaaaaaaa", gen+5); !errors.Is(err, ErrSessionStale) {
		t.Fatalf("Release at another generation = %v", err)
	}
	if err := f.svc.Release(ctx, "demo", "tab-aaaaaaaa", gen); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if got := f.sessions(""); len(got) != 0 {
		t.Fatalf("sessions after the release = %+v", got)
	}
	// The released tab, coming back, learns it: its text is its own to keep.
	if err := f.svc.Touch(ctx, "demo", "tab-aaaaaaaa"); !errors.Is(err, ErrSessionReleased) {
		t.Fatalf("Touch after the release = %v", err)
	}
	if _, err := f.svc.Update(ctx, "demo", "tab-aaaaaaaa", 7, dirty); !errors.Is(err, ErrSessionReleased) {
		t.Fatalf("Update after the release = %v", err)
	}
	// It may open again, deliberately, as a new session.
	if gen := f.open("tab-aaaaaaaa", dirty); gen != 1 {
		t.Fatalf("Open after the release = generation %d, want 1", gen)
	}
	if err := f.svc.Touch(ctx, "demo", "tab-aaaaaaaa"); err != nil {
		t.Fatalf("Touch after reopening = %v", err)
	}
}

func TestSessionsSurviveARestartAndStayReachableForTheGracePeriod(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	f.open("tab-aaaaaaaa", dirty)
	f.advance(10 * time.Minute)
	// A new process over the same scenarios: the record is on disk, and
	// nothing has been heard since the start, which is the baseline.
	f.svc = f.service()
	s := f.sessions("")
	if len(s) != 1 || !s[0].Reachable || !s[0].LastSeen.IsZero() || len(s[0].Work.Buffers) != 1 {
		t.Fatalf("sessions after a restart = %+v", s)
	}
	if err := f.svc.Release(ctx, "demo", "tab-aaaaaaaa", s[0].Generation); !errors.Is(err, ErrSessionLive) {
		t.Fatalf("Release right after a restart = %v", err)
	}
	f.advance(61 * time.Second)
	if s := f.sessions(""); s[0].Reachable {
		t.Fatalf("still reachable after the silence: %+v", s[0])
	}
	// The tab's heartbeat finds its session and is heard again.
	if err := f.svc.Touch(ctx, "demo", "tab-aaaaaaaa"); err != nil {
		t.Fatalf("Touch after a restart = %v", err)
	}
	if s := f.sessions(""); !s[0].Reachable {
		t.Fatalf("not reachable after a heartbeat: %+v", s[0])
	}
}

func TestAnUnheardSessionOpenedAfterTheStartCountsItsSilenceFromItsOpening(t *testing.T) {
	f := newFixture(t)
	f.advance(10 * time.Minute)
	f.open("tab-aaaaaaaa", clean)
	// Nothing heard in memory (a Close of the same tab may have raced it).
	forgetHeard(f.svc, "demo", "tab-aaaaaaaa")
	f.advance(59 * time.Second)
	if s := f.sessions("")[0]; !s.Reachable || !s.LastSeen.IsZero() {
		t.Fatalf("before the silence from the opening passed: %+v", s)
	}
	f.advance(time.Second)
	if s := f.sessions("")[0]; s.Reachable {
		t.Fatalf("after the silence from the opening: %+v", s)
	}
}

func TestSessionsOfAReplacedScenarioDoNotCount(t *testing.T) {
	f := newFixture(t)
	f.open("tab-aaaaaaaa", dirty)
	// The scenario is removed and re-created under the same id: the new
	// one has another instance identity and no session.
	if err := os.RemoveAll(filepath.Join(f.root, "demo", ".heracles", "instance.json")); err != nil {
		t.Fatal(err)
	}
	if got := f.sessions(""); len(got) != 0 {
		t.Fatalf("sessions of the replaced scenario = %+v", got)
	}
	// The old tab's heartbeat finds no session: it must open again.
	if err := f.svc.Touch(t.Context(), "demo", "tab-aaaaaaaa"); !errors.Is(err, ErrSessionUnknown) {
		t.Fatalf("Touch on a replaced scenario = %v", err)
	}
}

func TestARegistrationDuringARemovalFindsTheScenarioGone(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	opened := make(chan error, 1)
	rev, err := f.coord.Read(ctx, "demo", func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	err = f.coord.Remove(ctx, "demo", rev, func() error {
		// The removal holds the lock: a tab registering now waits for it.
		go func() {
			_, err := f.svc.Open(ctx, "demo", OpenRequest{SessionID: "tab-aaaaaaaa", Work: clean})
			opened <- err
		}()
		instance, err := f.repo.EnsureInstance(ctx, "demo")
		if err != nil {
			return err
		}
		// Nothing registered yet: the removal may go ahead and does.
		if s, err := f.svc.Sessions(ctx, "demo", instance, ""); err != nil || len(s) != 0 {
			return errors.New("a session was registered under the removal's lock")
		}
		return f.repo.Delete(ctx, "demo")
	})
	if err != nil {
		t.Fatalf("removal: %v", err)
	}
	// The registration ran only once the lock was free, on a scenario that
	// is gone: refused, nothing recorded anywhere.
	if err := <-opened; !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Open during the removal = %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.root, "demo")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the scenario is back: %v", err)
	}
}

func TestAnUnreadableRecordNeverPassesForNoSession(t *testing.T) {
	f := newFixture(t)
	f.open("tab-aaaaaaaa", dirty)
	broken := []byte("{broken")
	if err := os.WriteFile(f.recordPath(), broken, 0o600); err != nil {
		t.Fatal(err)
	}
	instance, err := f.repo.EnsureInstance(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	ops := map[string]func(ctx context.Context) error{
		"sessions": func(ctx context.Context) error { _, err := f.svc.Sessions(ctx, "demo", instance, ""); return err },
		"open": func(ctx context.Context) error {
			_, err := f.svc.Open(ctx, "demo", OpenRequest{SessionID: "tab-bbbbbbbb", Work: clean})
			return err
		},
		"update": func(ctx context.Context) error {
			_, err := f.svc.Update(ctx, "demo", "tab-aaaaaaaa", 1, clean)
			return err
		},
		"touch":   func(ctx context.Context) error { return f.svc.Touch(ctx, "demo", "tab-aaaaaaaa") },
		"close":   func(ctx context.Context) error { return f.svc.Close(ctx, "demo", "tab-aaaaaaaa") },
		"release": func(ctx context.Context) error { return f.svc.Release(ctx, "demo", "tab-aaaaaaaa", 1) },
	}
	for name, op := range ops {
		t.Run(name, func(t *testing.T) {
			if err := op(t.Context()); err == nil || errors.Is(err, ErrSessionUnknown) {
				t.Fatalf("%s over an unreadable record = %v", name, err)
			}
		})
	}
	if data, err := os.ReadFile(f.recordPath()); err != nil || string(data) != string(broken) {
		t.Fatalf("the unreadable record was overwritten: %q, %v", data, err)
	}
}

func TestTouchNeverWritesTheScenario(t *testing.T) {
	f := newFixture(t)
	if err := f.svc.Touch(t.Context(), "demo", "tab-aaaaaaaa"); !errors.Is(err, ErrSessionUnknown) {
		t.Fatalf("Touch on a scenario without an identity = %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.root, "demo", ".heracles")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a heartbeat wrote the scenario's local area: %v", err)
	}
}

func TestARaceOfReleaseAndReopenNeverLeavesTheSessionMarkedReleased(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	for i := range 50 {
		gen := f.open("tab-aaaaaaaa", dirty)
		forgetHeard(f.svc, "demo", "tab-aaaaaaaa")
		f.advance(time.Hour)
		released := make(chan error, 1)
		go func() { released <- f.svc.Release(ctx, "demo", "tab-aaaaaaaa", gen) }()
		f.open("tab-aaaaaaaa", dirty)
		if err := <-released; err != nil && !errors.Is(err, ErrSessionLive) && !errors.Is(err, ErrSessionStale) {
			t.Fatalf("round %d: Release = %v", i, err)
		}
		// Whatever the order, the tab holds a session; closed, it is unknown.
		if err := f.svc.Touch(ctx, "demo", "tab-aaaaaaaa"); err != nil {
			t.Fatalf("round %d: Touch of the reopened session = %v", i, err)
		}
		if err := f.svc.Close(ctx, "demo", "tab-aaaaaaaa"); err != nil {
			t.Fatal(err)
		}
		if err := f.svc.Touch(ctx, "demo", "tab-aaaaaaaa"); !errors.Is(err, ErrSessionUnknown) {
			t.Fatalf("round %d: Touch after Close = %v, want ErrSessionUnknown", i, err)
		}
	}
}

func TestMemoryHoldsOnlyRecordedSessionsOfTheCurrentInstance(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	f.open("tab-aaaaaaaa", clean)
	f.open("tab-bbbbbbbb", clean)
	// A heartbeat that raced a Close leaves a stale entry; the next record
	// change drops it.
	if err := f.svc.Close(ctx, "demo", "tab-aaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	markHeard(f.svc, "demo", "tab-aaaaaaaa", f.clock)
	if _, err := f.svc.Update(ctx, "demo", "tab-bbbbbbbb", 1, dirty); err != nil {
		t.Fatal(err)
	}
	if got := remembered(f.svc, "demo"); got != 1 {
		t.Fatalf("remembered after a record change = %d, want 1", got)
	}
	// A replaced scenario: the old instance's sessions are forgotten.
	f.advance(time.Hour)
	if err := f.svc.Release(ctx, "demo", "tab-bbbbbbbb", 2); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(f.root, "demo", ".heracles", "instance.json")); err != nil {
		t.Fatal(err)
	}
	f.open("tab-cccccccc", clean)
	if got := remembered(f.svc, "demo"); got != 1 {
		t.Fatalf("remembered after a replacement = %d, want 1", got)
	}
	if err := f.svc.Touch(ctx, "demo", "tab-bbbbbbbb"); !errors.Is(err, ErrSessionUnknown) {
		t.Fatalf("Touch of the old instance's released session = %v", err)
	}
	// A removed scenario: the first operation that finds it gone forgets it.
	if err := os.RemoveAll(filepath.Join(f.root, "demo")); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Touch(ctx, "demo", "tab-cccccccc"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Touch on a removed scenario = %v", err)
	}
	if got := remembered(f.svc, "demo"); got != 0 {
		t.Fatalf("remembered after the removal = %d, want 0", got)
	}
}

func TestLimitsBoundWhatASessionMayRecord(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	buffers := func(n, pathLen int) Work {
		w := Work{Canvas: storage.EditingCanvasSaved}
		for i := range n {
			w.Buffers = append(w.Buffers, Buffer{Path: fmt.Sprintf("%0*d", pathLen, i), State: storage.EditingDirty})
		}
		return w
	}
	for _, tc := range []struct {
		name string
		req  OpenRequest
		ok   bool
	}{
		{"buffers at the limit", OpenRequest{SessionID: "tab-aaaaaaaa", Work: buffers(MaxBuffers, 8)}, true},
		{"buffers past the limit", OpenRequest{SessionID: "tab-aaaaaaaa", Work: buffers(MaxBuffers+1, 8)}, false},
		{"path at the limit", OpenRequest{SessionID: "tab-aaaaaaaa", Work: buffers(1, MaxBufferPathBytes)}, true},
		{"path past the limit", OpenRequest{SessionID: "tab-aaaaaaaa", Work: buffers(1, MaxBufferPathBytes+1)}, false},
		{"client id at the limit", OpenRequest{SessionID: "tab-aaaaaaaa", ClientID: strings.Repeat("c", MaxClientIDBytes), Work: clean}, true},
		{"client id past the limit", OpenRequest{SessionID: "tab-aaaaaaaa", ClientID: strings.Repeat("c", MaxClientIDBytes+1), Work: clean}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.svc.Open(ctx, "demo", tc.req)
			if tc.ok != (err == nil) || (!tc.ok && !errors.Is(err, ErrInvalidSession)) {
				t.Fatalf("Open = %v, want ok=%v", err, tc.ok)
			}
		})
	}
	if _, err := f.svc.Update(ctx, "demo", "tab-aaaaaaaa", 1, buffers(MaxBuffers+1, 8)); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("Update past the buffer limit = %v", err)
	}
	// Sessions per scenario: a new one past the limit is refused, the
	// sessions already recorded may still reopen.
	for i := 1; i < MaxSessions; i++ {
		f.open(fmt.Sprintf("tab-%08d", i), clean)
	}
	if _, err := f.svc.Open(ctx, "demo", OpenRequest{SessionID: "tab-overflow", Work: clean}); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("Open past the session limit = %v", err)
	}
	if got := len(f.sessions("")); got != MaxSessions {
		t.Fatalf("sessions = %d, want %d", got, MaxSessions)
	}
	f.open("tab-aaaaaaaa", dirty)
}

func TestAFailedWriteChangesNeitherTheRecordNorTheMemory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	ctx := t.Context()
	f := newFixture(t)
	gen := f.open("tab-aaaaaaaa", dirty)
	f.open("tab-bbbbbbbb", clean)
	f.advance(time.Hour)
	tmp := filepath.Join(f.root, "demo", ".heracles", "tmp")
	if err := os.Chmod(tmp, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(tmp, 0o700) }) // #nosec G302 -- a test directory
	if err := f.svc.Release(ctx, "demo", "tab-aaaaaaaa", gen); err == nil {
		t.Fatal("Release succeeded without writing the record")
	}
	if _, err := f.svc.Update(ctx, "demo", "tab-aaaaaaaa", 1, clean); err == nil {
		t.Fatal("Update succeeded without writing the record")
	}
	// The session is still recorded as it was, and not marked released.
	if got := f.sessions(""); len(got) != 2 || got[0].Generation != gen || got[0].Reachable {
		t.Fatalf("sessions after the failed writes = %+v", got)
	}
	if err := f.svc.Touch(ctx, "demo", "tab-aaaaaaaa"); err != nil {
		t.Fatalf("Touch after a failed release = %v", err)
	}
}

func TestReleasesRememberedPerScenarioAreBounded(t *testing.T) {
	m := &memory{seen: map[string]time.Time{}, released: map[string]struct{}{}}
	for i := range MaxSessions + 10 {
		m.markReleased(fmt.Sprintf("tab-%08d", i))
	}
	if len(m.released) != MaxSessions {
		t.Fatalf("released = %d, want %d", len(m.released), MaxSessions)
	}
	if _, ok := m.released[fmt.Sprintf("tab-%08d", MaxSessions+9)]; !ok {
		t.Fatal("the latest release was not kept")
	}
}

// remembered counts the sessions the service holds in memory for scenario
// id: heard and released.
func remembered(s *Service, id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.scenarios[id]
	if m == nil {
		return 0
	}
	return len(m.seen) + len(m.released)
}

// markHeard records session of scenario id as heard at when.
func markHeard(s *Service, id, session string, when time.Time) {
	s.mu.Lock()
	s.scenarios[id].seen[session] = when
	s.mu.Unlock()
}

// forgetHeard drops what the service heard of session of scenario id.
func forgetHeard(s *Service, id, session string) {
	s.mu.Lock()
	delete(s.scenarios[id].seen, session)
	s.mu.Unlock()
}

func TestRefuseRemoval(t *testing.T) {
	when := time.Unix(1_700_000_000, 0)
	session := func(id string, work Work, reachable, requester bool) Session {
		return Session{EditingSession: storage.EditingSession{ID: id, OpenedAt: when, Work: work}, Reachable: reachable, Requester: requester}
	}
	for _, tc := range []struct {
		name     string
		sessions []Session
		want     string
	}{
		{"no session allows", nil, ""},
		{"the requester's clean session allows", []Session{session("tab-aaaaaaaa", clean, true, true)}, ""},
		{"the requester's dirty session refuses", []Session{session("tab-aaaaaaaa", dirty, true, true)},
			"an editing session holds the scenario: 1 open (1 with unsaved work, 0 not reachable)"},
		{"another tab's clean session refuses", []Session{session("tab-cccccccc", clean, true, false)},
			"an editing session holds the scenario: 1 open (0 with unsaved work, 0 not reachable)"},
		{"blocking sessions are counted by kind", []Session{
			session("tab-aaaaaaaa", clean, false, true),
			session("tab-bbbbbbbb", dirty, false, false),
			session("tab-cccccccc", clean, true, false),
		}, "an editing session holds the scenario: 2 open (1 with unsaved work, 1 not reachable)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := RefuseRemoval(tc.sessions)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("RefuseRemoval = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, ErrEditingInProgress) || err.Error() != tc.want {
				t.Fatalf("RefuseRemoval = %v, want %q", err, tc.want)
			}
		})
	}
}
