package logging

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// failingWriter rejects every write.
type failingWriter struct{}

// Write fails.
func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

// failingHandler takes every record and fails it.
type failingHandler struct{ slog.Handler }

// Enabled takes every level.
func (failingHandler) Enabled(context.Context, slog.Level) bool { return true }

// Handle fails.
func (failingHandler) Handle(context.Context, slog.Record) error { return errors.New("broken") }

// TestNewEncodesByFormat checks json selects the JSON encoding and every other
// format, unknown ones included, the text encoding.
func TestNewEncodesByFormat(t *testing.T) {
	cases := []struct {
		name   string
		format string
		want   string
	}{
		{"json", "json", `"msg":"hello"`},
		{"text", "text", "msg=hello"},
		{"unknown format is text", "yaml", "msg=hello"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			New("info", tc.format, false, &buf).Info("hello")
			if !strings.Contains(buf.String(), tc.want) {
				t.Fatalf("output %q does not contain %q", buf.String(), tc.want)
			}
		})
	}
}

// TestNewFiltersBelowConfiguredLevel checks each level name emits its own
// level and above and drops everything below, TRACE printed by name.
func TestNewFiltersBelowConfiguredLevel(t *testing.T) {
	all := []string{"TRACE", "DEBUG", "INFO", "WARN", "ERROR"}
	cases := []struct {
		level   string
		lowest  int
		comment string
	}{
		{"trace", 0, "every level"},
		{"debug", 1, "debug and above"},
		{"info", 2, "info and above"},
		{"warn", 3, "warn and above"},
		{"error", 4, "error only"},
	}
	for _, tc := range cases {
		t.Run(tc.level, func(t *testing.T) {
			var buf bytes.Buffer
			logger := New(tc.level, "text", false, &buf)
			ctx := context.Background()
			logger.Log(ctx, LevelTrace, "m")
			logger.Debug("m")
			logger.Info("m")
			logger.Warn("m")
			logger.Error("m")
			for i, name := range all {
				got := strings.Contains(buf.String(), "level="+name+" ")
				if got != (i >= tc.lowest) {
					t.Fatalf("%s (%s): level=%s present=%v in %q", tc.level, tc.comment, name, got, buf.String())
				}
			}
		})
	}
}

// TestNewUnknownLevelFallsBackToInfoWithWarning checks an unknown level keeps
// info lines, drops debug ones and logs the substitution.
func TestNewUnknownLevelFallsBackToInfoWithWarning(t *testing.T) {
	var buf bytes.Buffer
	logger := New("verbose", "text", false, &buf)
	logger.Debug("dropped")
	logger.Info("kept")
	out := buf.String()
	if !strings.Contains(out, "msg=kept") || strings.Contains(out, "dropped") {
		t.Fatalf("want info kept and debug dropped, got %q", out)
	}
	if !strings.Contains(out, "unrecognized logging level") || !strings.Contains(out, "level=verbose") {
		t.Fatalf("want a warning naming the unknown level, got %q", out)
	}
}

// TestNewRecordsSourceOnlyAtDebugAndBelow checks the call-site source is
// written at trace and debug and omitted at info.
func TestNewRecordsSourceOnlyAtDebugAndBelow(t *testing.T) {
	cases := []struct {
		level string
		want  bool
	}{
		{"trace", true},
		{"debug", true},
		{"info", false},
	}
	for _, tc := range cases {
		t.Run(tc.level, func(t *testing.T) {
			var buf bytes.Buffer
			New(tc.level, "text", false, &buf).Error("m")
			if got := strings.Contains(buf.String(), "source="); got != tc.want {
				t.Fatalf("source present=%v, want %v in %q", got, tc.want, buf.String())
			}
		})
	}
}

// TestNewWritesEveryExtraWriter checks each extra writer receives the line.
func TestNewWritesEveryExtraWriter(t *testing.T) {
	var a, b bytes.Buffer
	New("info", "text", false, &a, &b).Info("both")
	if !strings.Contains(a.String(), "both") || !strings.Contains(b.String(), "both") {
		t.Fatalf("want both extra writers to get the line: a=%q b=%q", a.String(), b.String())
	}
}

// TestNewColorKeepsExtraWritersPlain checks that with color on, an extra
// writer gets plain text at the configured level with the bound attributes.
func TestNewColorKeepsExtraWritersPlain(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	var extra bytes.Buffer
	captureStdout(t, func() {
		logger := WithScenario(New("warn", "text", true, &extra), "demo")
		logger.Info("below level")
		logger.Warn("at level")
	})
	out := extra.String()
	if strings.Contains(out, "\033[") {
		t.Fatalf("extra writer received ANSI codes: %q", out)
	}
	if strings.Contains(out, "below level") {
		t.Fatalf("info line reached the extra writer at warn level: %q", out)
	}
	if !strings.Contains(out, "at level") || !strings.Contains(out, "scenario_id=demo") {
		t.Fatalf("want the warn line with scenario_id, got %q", out)
	}
}

// TestNewSelectsColorOnStdout checks stdout is colorized only for text format
// with color on and NO_COLOR unset.
func TestNewSelectsColorOnStdout(t *testing.T) {
	cases := []struct {
		name    string
		format  string
		color   bool
		noColor string
		want    bool
	}{
		{"text with color", "text", true, "", true},
		{"color off", "text", false, "", false},
		{"json ignores color", "json", true, "", false},
		{"NO_COLOR overrides color", "text", true, "1", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NO_COLOR", tc.noColor)
			out := captureStdout(t, func() {
				New("info", tc.format, tc.color).Info("hello")
			})
			if !strings.Contains(out, "hello") {
				t.Fatalf("stdout missing the line: %q", out)
			}
			if got := strings.Contains(out, "\033["); got != tc.want {
				t.Fatalf("ANSI present=%v, want %v in %q", got, tc.want, out)
			}
		})
	}
}

// TestNewFailingExtraWriterKeepsStdout checks a failing extra writer does not
// stop the line from reaching stdout, with or without color.
func TestNewFailingExtraWriterKeepsStdout(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	for _, color := range []bool{false, true} {
		out := captureStdout(t, func() {
			New("info", "text", color, failingWriter{}).Info("kept")
		})
		if !strings.Contains(out, "kept") {
			t.Fatalf("color=%v: stdout lost the line when the extra writer failed: %q", color, out)
		}
	}
}

// TestFanoutHandlerContinuesPastAFailure checks the second handler still gets
// the record when the first fails, and the failure is returned.
func TestFanoutHandlerContinuesPastAFailure(t *testing.T) {
	var buf bytes.Buffer
	h := &fanoutHandler{handlers: []slog.Handler{failingHandler{}, slog.NewTextHandler(&buf, nil)}}
	err := h.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "kept", 0))
	if err == nil || !strings.Contains(buf.String(), "kept") {
		t.Fatalf("err = %v, second handler got %q; want both", err, buf.String())
	}
}

// TestFanoutHandlerSkipsHandlersBelowTheirLevel checks Enabled is true when
// any handler takes the level and Handle skips a handler that does not.
func TestFanoutHandlerSkipsHandlersBelowTheirLevel(t *testing.T) {
	var debugBuf, warnBuf bytes.Buffer
	h := &fanoutHandler{handlers: []slog.Handler{
		slog.NewTextHandler(&debugBuf, &slog.HandlerOptions{Level: slog.LevelDebug}),
		slog.NewTextHandler(&warnBuf, &slog.HandlerOptions{Level: slog.LevelWarn}),
	}}
	ctx := context.Background()
	if !h.Enabled(ctx, slog.LevelDebug) || h.Enabled(ctx, LevelTrace) {
		t.Fatalf("Enabled(debug)=%v Enabled(trace)=%v, want true false", h.Enabled(ctx, slog.LevelDebug), h.Enabled(ctx, LevelTrace))
	}
	if err := h.Handle(ctx, slog.NewRecord(time.Now(), slog.LevelInfo, "info line", 0)); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if !strings.Contains(debugBuf.String(), "info line") || warnBuf.Len() != 0 {
		t.Fatalf("debug handler got %q, warn handler got %q; want only the debug one", debugBuf.String(), warnBuf.String())
	}
}

// TestFanoutHandlerWithGroupQualifiesEveryHandler checks a group opened on the
// fanout prefixes the keys written by every handler.
func TestFanoutHandlerWithGroupQualifiesEveryHandler(t *testing.T) {
	var a, b bytes.Buffer
	h := &fanoutHandler{handlers: []slog.Handler{slog.NewTextHandler(&a, nil), slog.NewTextHandler(&b, nil)}}
	slog.New(h).WithGroup("node").Info("m", "name", "plc1")
	if !strings.Contains(a.String(), "node.name=plc1") || !strings.Contains(b.String(), "node.name=plc1") {
		t.Fatalf("want node.name=plc1 in both: a=%q b=%q", a.String(), b.String())
	}
}
