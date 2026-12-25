package deployment

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// TestAtOnceBoundsTheCalls checks every index is served, limit at a time.
func TestAtOnceBoundsTheCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var running, most int
		var done []int
		start := time.Now()
		err := atOnce(t.Context(), 3, 7, func(_ context.Context, i int) error {
			mu.Lock()
			running++
			most = max(most, running)
			mu.Unlock()
			time.Sleep(time.Second)
			mu.Lock()
			defer mu.Unlock()
			running--
			done = append(done, i)
			return nil
		})
		slices.Sort(done)
		if err != nil || most != 3 || !slices.Equal(done, []int{0, 1, 2, 3, 4, 5, 6}) || time.Since(start) != 3*time.Second {
			t.Fatalf("atOnce = %v, %d together, served %v in %v", err, most, done, time.Since(start))
		}
	})
}

// TestAtOnceStopsAfterAnError checks no call begins after a failure, and the
// ones under way end before it returns: a rollback must find what they made.
func TestAtOnceStopsAfterAnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var ended []int
		boom := errors.New("boom")
		err := atOnce(t.Context(), 2, 6, func(_ context.Context, i int) error {
			if i == 0 {
				return boom
			}
			time.Sleep(time.Second)
			mu.Lock()
			defer mu.Unlock()
			ended = append(ended, i)
			return nil
		})
		if !errors.Is(err, boom) || len(ended) > 2 {
			t.Fatalf("atOnce = %v after %v ended, want the first error and at most the calls under way", err, ended)
		}
		before := len(ended)
		time.Sleep(10 * time.Second)
		if len(ended) != before {
			t.Fatal("a call outlived atOnce")
		}
	})
}

// TestAtOnceEndsTheOthersAtTheFirstError checks a failure reaches the calls under way
// through their context, so it is not told only when the slowest of them is over.
func TestAtOnceEndsTheOthersAtTheFirstError(t *testing.T) {
	boom := errors.New("boom")
	err := atOnce(t.Context(), 2, 2, func(ctx context.Context, i int) error {
		if i == 0 {
			return boom
		}
		<-ctx.Done()
		return ctx.Err()
	})
	if !errors.Is(err, boom) {
		t.Fatalf("atOnce = %v, want the first error", err)
	}
}
