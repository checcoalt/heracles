package logging

import (
	"bytes"
	"context"
	"log/slog"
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
			out := captureStdout(t, func() {
				Trace(context.Background(), New(tc.level, "text", false), "did the thing", "node", "plc1")
			})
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
	out := captureStdout(t, func() { Trace(context.Background(), New("trace", "text", false), "traced") })
	if strings.Contains(out, "trace.go") || !strings.Contains(out, "trace_test.go") {
		t.Fatalf("want the source in trace_test.go, got %q", out)
	}
}

// TestTraceUsesTheContextLogger checks Trace writes through the context's
// logger rather than the fallback.
func TestTraceUsesTheContextLogger(t *testing.T) {
	var fallbackBuf, scopedBuf bytes.Buffer
	at := handlerOptions(LevelTrace)
	fallback := slog.New(slog.NewTextHandler(&fallbackBuf, at))
	ctx := IntoContext(context.Background(), slog.New(slog.NewTextHandler(&scopedBuf, at)))
	Trace(ctx, fallback, "scoped trace")
	if fallbackBuf.Len() != 0 || !strings.Contains(scopedBuf.String(), "scoped trace") {
		t.Fatalf("fallback got %q, context logger got %q; want only the context logger", fallbackBuf.String(), scopedBuf.String())
	}
}
