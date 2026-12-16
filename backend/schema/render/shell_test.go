package render

import (
	"slices"
	"strings"
	"testing"
)

// TestShQuote checks any value becomes exactly one single-quoted shell word.
func TestShQuote(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"plain word", "eth1", `'eth1'`},
		{"empty string", "", `''`},
		{"metacharacters stay literal", "a $(x); b", `'a $(x); b'`},
		{"single quote is closed, escaped and reopened", "a'b", `'a'\''b'`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shQuote(tc.in); got != tc.want {
				t.Fatalf("shQuote(%q) = %s, want %s", tc.in, got, tc.want)
			}
		})
	}
}

// TestPollLoop checks a body is wrapped in a backgrounded one-second loop,
// and no body gives no loop.
func TestPollLoop(t *testing.T) {
	if got := pollLoop(nil); got != nil {
		t.Fatalf("pollLoop(nil) = %q, want nil", got)
	}
	got := pollLoop([]string{"  step"})
	want := []string{"(while :; do", "  step", "  sleep 1", "done) &"}
	if !slices.Equal(got, want) {
		t.Fatalf("pollLoop() = %q, want %q", got, want)
	}
}

// TestCreateWhenParentExists checks the steps run only when the parent exists
// and the interface does not, chained so a failure deletes the interface.
func TestCreateWhenParentExists(t *testing.T) {
	cases := []struct {
		name  string
		steps []string
		want  string
	}{
		{"one step falls back directly", []string{"step one"},
			"  if [ ! -e /sys/class/net/'eth1.10' ] && [ -e /sys/class/net/'eth1' ]; then\n" +
				"    step one ||\n" +
				"    ip link del 'eth1.10' 2>/dev/null || true\n" +
				"  fi"},
		{"steps are chained with and", []string{"step one", "step two"},
			"  if [ ! -e /sys/class/net/'eth1.10' ] && [ -e /sys/class/net/'eth1' ]; then\n" +
				"    step one &&\n" +
				"    step two ||\n" +
				"    ip link del 'eth1.10' 2>/dev/null || true\n" +
				"  fi"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := strings.Join(createWhenParentExists("eth1.10", "eth1", tc.steps), "\n"); got != tc.want {
				t.Fatalf("createWhenParentExists() =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}
