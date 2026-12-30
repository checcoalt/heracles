package modelproxy

import (
	"net/http"
	"testing"

	"heracles/backend/schema"
)

// TestOutcomeOf checks which upstream statuses count against a provider.
func TestOutcomeOf(t *testing.T) {
	for status, want := range map[int]outcome{
		http.StatusOK:                  succeeded,
		http.StatusFound:               succeeded,
		http.StatusSwitchingProtocols:  neutral,
		http.StatusBadRequest:          neutral,
		http.StatusNotFound:            neutral,
		http.StatusUnauthorized:        failed,
		http.StatusPaymentRequired:     failed,
		http.StatusForbidden:           failed,
		http.StatusTooManyRequests:     failed,
		http.StatusInternalServerError: failed,
		http.StatusBadGateway:          failed,
	} {
		if got := outcomeOf(status); got != want {
			t.Errorf("outcomeOf(%d) = %v, want %v", status, got, want)
		}
	}
}

// TestRouteReport checks the failover state machine: consecutive failures
// move the route forward, a success resets the count, a neutral outcome
// leaves it, a stale provider's report is ignored, and the last provider is
// never left.
func TestRouteReport(t *testing.T) {
	rt, err := newRoute(testCaller, []schema.ModelProvider{{Name: "a", BaseURL: "https://a"}, {Name: "b", BaseURL: "https://b"}})
	if err != nil {
		t.Fatal(err)
	}
	const threshold = 2

	steps := []struct {
		index   int
		outcome outcome
		moved   bool
		active  int
	}{
		{0, failed, false, 0},
		{0, succeeded, false, 0}, // reset
		{0, failed, false, 0},
		{0, neutral, false, 0}, // no change
		{0, failed, true, 1},   // second consecutive failure
		{0, failed, false, 1},  // stale: a already left behind
		{1, failed, false, 1},
		{1, failed, false, 1}, // last provider stays
	}
	for i, s := range steps {
		if moved := rt.report(s.index, s.outcome, threshold); moved != s.moved {
			t.Fatalf("step %d: report moved = %v, want %v", i, moved, s.moved)
		}
		if active, p := rt.current(); active != s.active || p.Name != rt.upstreams[s.active].Name {
			t.Fatalf("step %d: current = %d %q, want %d", i, active, p.Name, s.active)
		}
	}
}
