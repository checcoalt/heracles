package medium

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
)

// recorder logs the names of the resources released, in release order.
type recorder struct {
	released []string
}

// resource returns a Resource tagged tag whose Release records name and
// returns err.
func (r *recorder) resource(tag any, name string, err error) Resource {
	return Resource{Tag: tag, Release: func(context.Context) error {
		r.released = append(r.released, name)
		return err
	}}
}

// TestLedgerReleaseAll checks ReleaseAll's order, best-effort error and
// emptying of the ledger.
func TestLedgerReleaseAll(t *testing.T) {
	errFirst := errors.New("first boom")
	errSecond := errors.New("second boom")
	tests := []struct {
		name      string
		errs      []error
		wantOrder []string
		wantErr   error
	}{
		{name: "empty ledger releases nothing", wantOrder: nil},
		{name: "releases in reverse acquisition order", errs: []error{nil, nil, nil}, wantOrder: []string{"r2", "r1", "r0"}},
		{name: "attempts every release and returns the first error met", errs: []error{errFirst, errSecond}, wantOrder: []string{"r1", "r0"}, wantErr: errSecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var l Ledger
			var rec recorder
			for i, err := range tt.errs {
				l.Add(rec.resource(nil, "r"+strconv.Itoa(i), err))
			}
			err := l.ReleaseAll(t.Context())
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("ReleaseAll() = %v, want %v", err, tt.wantErr)
			}
			if !slices.Equal(rec.released, tt.wantOrder) {
				t.Errorf("released %v, want %v", rec.released, tt.wantOrder)
			}

			// A second call finds the ledger empty, failures included
			rec.released = nil
			if err := l.ReleaseAll(t.Context()); err != nil || len(rec.released) != 0 {
				t.Errorf("second ReleaseAll() = %v, released %v, want a no-op", err, rec.released)
			}
		})
	}
}

// TestLedgerReleaseMatching checks ReleaseMatching releases only the matching
// resources, newest first, and keeps the rest and the failures in order.
func TestLedgerReleaseMatching(t *testing.T) {
	errBusy := errors.New("busy")
	tests := []struct {
		name         string
		add          func(*recorder) []Resource
		tag          string
		wantReleased []string
		wantErr      error
		wantLeft     []string
	}{
		{
			name: "releases only the matching tag, newest first",
			add: func(r *recorder) []Resource {
				return []Resource{r.resource("a", "a1", nil), r.resource("b", "b1", nil), r.resource("a", "a2", nil)}
			},
			tag:          "a",
			wantReleased: []string{"a2", "a1"},
			wantLeft:     []string{"b1"},
		},
		{
			name: "no match releases nothing and keeps everything",
			add: func(r *recorder) []Resource {
				return []Resource{r.resource("a", "a1", nil), r.resource("b", "b1", nil)}
			},
			tag:      "z",
			wantLeft: []string{"b1", "a1"},
		},
		{
			name: "a failed release is attempted, reported and kept",
			add: func(r *recorder) []Resource {
				return []Resource{r.resource("a", "a1", nil), r.resource("a", "a2", errBusy), r.resource("b", "b1", nil)}
			},
			tag:          "a",
			wantReleased: []string{"a2", "a1"},
			wantErr:      errBusy,
			wantLeft:     []string{"b1", "a2"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var l Ledger
			var rec recorder
			for _, r := range tt.add(&rec) {
				l.Add(r)
			}
			err := l.ReleaseMatching(t.Context(), func(tag any) bool { return tag == tt.tag })
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("ReleaseMatching() = %v, want %v", err, tt.wantErr)
			}
			if !slices.Equal(rec.released, tt.wantReleased) {
				t.Errorf("released %v, want %v", rec.released, tt.wantReleased)
			}

			// What stayed tracked is released by a later ReleaseAll, newest first
			rec.released = nil
			_ = l.ReleaseAll(t.Context())
			if !slices.Equal(rec.released, tt.wantLeft) {
				t.Errorf("left on the ledger %v, want %v", rec.released, tt.wantLeft)
			}
		})
	}
}

// TestLedgerReleaseMatchingRetriesAFailure checks a release that failed is
// retried by the next ReleaseMatching and, once it succeeds, forgotten.
func TestLedgerReleaseMatchingRetriesAFailure(t *testing.T) {
	var l Ledger
	calls := 0
	l.Add(Resource{Tag: "link", Release: func(context.Context) error {
		calls++
		if calls == 1 {
			return errors.New("busy")
		}
		return nil
	}})
	match := func(tag any) bool { return tag == "link" }
	if err := l.ReleaseMatching(t.Context(), match); err == nil {
		t.Fatal("first ReleaseMatching() = nil, want the release error")
	}
	if err := l.ReleaseMatching(t.Context(), match); err != nil {
		t.Fatalf("second ReleaseMatching() = %v, want the retry to succeed", err)
	}
	if err := l.ReleaseAll(t.Context()); err != nil || calls != 2 {
		t.Fatalf("ReleaseAll() = %v after %d calls, want the released resource forgotten", err, calls)
	}
}

// ctxKey keys the value TestLedgerReleaseIgnoresCancellation threads through.
type ctxKey struct{}

// TestLedgerReleaseIgnoresCancellation checks both release paths hand Release
// the caller's context values without its cancellation.
func TestLedgerReleaseIgnoresCancellation(t *testing.T) {
	tests := []struct {
		name    string
		release func(context.Context, *Ledger) error
	}{
		{name: "ReleaseAll", release: func(ctx context.Context, l *Ledger) error { return l.ReleaseAll(ctx) }},
		{name: "ReleaseMatching", release: func(ctx context.Context, l *Ledger) error {
			return l.ReleaseMatching(ctx, func(any) bool { return true })
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.WithValue(t.Context(), ctxKey{}, "session"))
			cancel()
			var l Ledger
			var gotErr error
			var gotValue any
			l.Add(Resource{Release: func(ctx context.Context) error {
				gotErr, gotValue = ctx.Err(), ctx.Value(ctxKey{})
				return nil
			}})
			if err := tt.release(ctx, &l); err != nil {
				t.Fatalf("release = %v", err)
			}
			if gotErr != nil || gotValue != "session" {
				t.Errorf("Release saw ctx.Err() = %v and value %v, want no cancellation and the caller's value", gotErr, gotValue)
			}
		})
	}
}

// TestLedgerAddRefusesAResourceWithoutRelease checks Add panics at
// acquisition, not at teardown.
func TestLedgerAddRefusesAResourceWithoutRelease(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("Add without Release did not panic")
		}
	}()
	var l Ledger
	l.Add(Resource{Tag: 1})
}

// TestLedgerConcurrentAdd checks resources added from concurrent goroutines
// are all tracked and released.
func TestLedgerConcurrentAdd(t *testing.T) {
	const n = 64
	var l Ledger
	var released atomic.Int32
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			l.Add(Resource{Release: func(context.Context) error {
				released.Add(1)
				return nil
			}})
		})
	}
	wg.Wait()
	if err := l.ReleaseAll(t.Context()); err != nil || released.Load() != n {
		t.Fatalf("ReleaseAll() = %v after %d releases, want %d", err, released.Load(), n)
	}
}

// TestLedgerHolds checks a tag is found while its resource is tracked,
// failed releases included, and not after its release.
func TestLedgerHolds(t *testing.T) {
	var l Ledger
	var rec recorder
	is := func(want int) func(any) bool { return func(tag any) bool { return tag == want } }
	l.Add(rec.resource(1, "a", nil))
	l.Add(rec.resource(2, "b", errors.New("boom")))
	if !l.Holds(is(1)) || l.Holds(is(3)) {
		t.Fatal("Holds: want 1 tracked and 3 not")
	}
	_ = l.ReleaseMatching(t.Context(), func(any) bool { return true })
	if l.Holds(is(1)) || !l.Holds(is(2)) {
		t.Fatal("Holds after release: want 1 gone and the failed 2 kept")
	}
}
