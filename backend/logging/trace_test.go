package logging

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// TestTraceEmitsOnlyAtTraceLevel checks Trace writes its line with its
// arguments at trace level and nothing at any higher level.
func TestTraceEmitsOnlyAtTraceLevel(t *testing.T) {
	cases := []struct {
		level string
		want  bool
	}{
		{"trace", true},
		{"debug", false},
		{"info", false},
	}
	for _, tc := range cases {
		t.Run(tc.level, func(t *testing.T) {
			var buf bytes.Buffer
			Trace(context.Background(), New(tc.level, "text", false, &buf), "did the thing", "node", "plc1")
			out := buf.String()
			got := strings.Contains(out, "level=TRACE ") && strings.Contains(out, `msg="did the thing" node=plc1`)
			if got != tc.want {
				t.Fatalf("emitted=%v, want %v in %q", got, tc.want, out)
			}
		})
	}
}

// TestTraceRecordsTheCallersSource checks the source points at the caller of
// Trace, not at trace.go.
func TestTraceRecordsTheCallersSource(t *testing.T) {
	var buf bytes.Buffer
	Trace(context.Background(), New("trace", "text", false, &buf), "traced")
	if out := buf.String(); strings.Contains(out, "trace.go") || !strings.Contains(out, "trace_test.go") {
		t.Fatalf("want the source in trace_test.go, got %q", out)
	}
}

// TestTraceUsesTheContextLogger checks Trace writes through the context's
// logger rather than the fallback.
func TestTraceUsesTheContextLogger(t *testing.T) {
	var fallbackBuf, scopedBuf bytes.Buffer
	fallback := New("trace", "text", false, &fallbackBuf)
	ctx := IntoContext(context.Background(), New("trace", "text", false, &scopedBuf))
	Trace(ctx, fallback, "scoped trace")
	if fallbackBuf.Len() != 0 || !strings.Contains(scopedBuf.String(), "scoped trace") {
		t.Fatalf("fallback got %q, context logger got %q; want only the context logger", fallbackBuf.String(), scopedBuf.String())
	}
}
