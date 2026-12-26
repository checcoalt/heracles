package logging

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
)

// failingWriter rejects every write.
type failingWriter struct{}

// Write fails.
func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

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
			out := captureStdout(t, func() { New("info", tc.format).Info("hello") })
			if !strings.Contains(out, tc.want) {
				t.Fatalf("output %q does not contain %q", out, tc.want)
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
			out := captureStdout(t, func() {
				logger := New(tc.level, "text")
				logger.Log(context.Background(), LevelTrace, "m")
				logger.Debug("m")
				logger.Info("m")
				logger.Warn("m")
				logger.Error("m")
			})
			for i, name := range all {
				got := strings.Contains(out, "level="+name+" ")
				if got != (i >= tc.lowest) {
					t.Fatalf("%s (%s): level=%s present=%v in %q", tc.level, tc.comment, name, got, out)
				}
			}
		})
	}
}

// TestNewUnknownLevelFallsBackToInfoWithWarning checks an unknown level keeps
// info lines, drops debug ones and logs the substitution.
func TestNewUnknownLevelFallsBackToInfoWithWarning(t *testing.T) {
	out := captureStdout(t, func() {
		logger := New("verbose", "text")
		logger.Debug("dropped")
		logger.Info("kept")
	})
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
			out := captureStdout(t, func() { New(tc.level, "text").Error("m") })
			if got := strings.Contains(out, "source="); got != tc.want {
				t.Fatalf("source present=%v, want %v in %q", got, tc.want, out)
			}
		})
	}
}

// TestConsoleHandlerColorsATerminal checks text is colorized on a terminal alone,
// unless NO_COLOR is set, and JSON never is. The null device stands for a terminal: it
// is a character device too.
func TestConsoleHandlerColorsATerminal(t *testing.T) {
	terminal, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = terminal.Close() }()
	cases := []struct {
		name    string
		format  string
		w       io.Writer
		noColor string
		want    bool
	}{
		{"text on a terminal", "text", terminal, "", true},
		{"text elsewhere", "text", io.Discard, "", false},
		{"json on a terminal", "json", terminal, "", false},
		{"NO_COLOR on a terminal", "text", terminal, "1", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NO_COLOR", tc.noColor)
			if _, got := consoleHandler(tc.format, tc.w, handlerOptions(slog.LevelInfo)).(*colorHandler); got != tc.want {
				t.Fatalf("colorized = %v, want %v", got, tc.want)
			}
		})
	}
}
