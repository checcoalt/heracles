package logging

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// captureStdout redirects os.Stdout to a pipe while fn runs and returns what
// was written; New always writes its console handler to os.Stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	defer func() { os.Stdout = orig }()

	fn()

	if err := w.Close(); err != nil {
		t.Fatalf("close pipe writer: %v", err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read pipe: %v", err)
	}
	return string(out)
}

// fixedTime is the record time the line-shape tests render.
var fixedTime = time.Date(2026, 1, 2, 12, 34, 56, 789_000_000, time.UTC)

// infoPrefix is the time and level columns renderColor produces at info.
const infoPrefix = "\033[2m12:34:56.789\033[0m \033[32mINFO \033[0m"

// renderColor has h handle a record at level with msg and attrs, timed at
// fixedTime and carrying no source.
func renderColor(t *testing.T, h slog.Handler, level slog.Level, msg string, attrs ...any) {
	t.Helper()
	r := slog.NewRecord(fixedTime, level, msg, 0)
	r.Add(attrs...)
	if err := h.Handle(context.Background(), r); err != nil {
		t.Fatalf("Handle: %v", err)
	}
}

// TestColorsEnabled checks color is allowed only on a character device with
// NO_COLOR unset.
func TestColorsEnabled(t *testing.T) {
	regular, err := os.CreateTemp(t.TempDir(), "colors")
	if err != nil {
		t.Fatalf("create temp file: %v", err)
	}
	defer func() { _ = regular.Close() }()
	closed, err := os.CreateTemp(t.TempDir(), "closed")
	if err != nil {
		t.Fatalf("create temp file: %v", err)
	}
	_ = closed.Close()
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open %s: %v", os.DevNull, err)
	}
	defer func() { _ = devNull.Close() }()

	cases := []struct {
		name    string
		w       io.Writer
		noColor string
		want    bool
	}{
		{"buffer is not a terminal", &bytes.Buffer{}, "", false},
		{"regular file is not a terminal", regular, "", false},
		{"unstattable file is not a terminal", closed, "", false},
		{"character device allows color", devNull, "", true},
		{"NO_COLOR vetoes a character device", devNull, "1", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NO_COLOR", tc.noColor)
			if got := ColorsEnabled(tc.w); got != tc.want {
				t.Fatalf("ColorsEnabled = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestColorHandlerLineShape checks the exact line: dim time, colored level,
// magenta component, message, then bound and record attributes in order.
func TestColorHandlerLineShape(t *testing.T) {
	var buf bytes.Buffer
	h := newColorHandler(&buf, &slog.HandlerOptions{}).WithAttrs([]slog.Attr{
		slog.String("component", "orchestration"), slog.String("scenario_id", "demo"),
	})
	renderColor(t, h, slog.LevelInfo, "started", "nodes", 3)
	want := infoPrefix + " \033[35m[orchestration]\033[0m started scenario_id=demo nodes=3\n"
	if buf.String() != want {
		t.Fatalf("line = %q, want %q", buf.String(), want)
	}
}

// TestColorHandlerLevelNamesAndColors checks every level prints its full name
// in its own color, TRACE included.
func TestColorHandlerLevelNamesAndColors(t *testing.T) {
	cases := []struct {
		level slog.Level
		name  string
		color string
	}{
		{LevelTrace, "TRACE", ColorDim},
		{LevelTrace + 3, "TRACE", ""},
		{slog.LevelDebug, "DEBUG", ColorCyan},
		{slog.LevelInfo, "INFO ", ColorGreen},
		{slog.LevelWarn, "WARN ", ColorYellow},
		{slog.LevelError, "ERROR", ColorRed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			renderColor(t, newColorHandler(&buf, &slog.HandlerOptions{Level: LevelTrace}), tc.level, "m")
			if !strings.Contains(buf.String(), tc.color+tc.name+ColorReset) {
				t.Fatalf("line %q lacks %q in its color", buf.String(), tc.name)
			}
		})
	}
}

// TestColorHandlerEnabled checks the minimum level defaults to info and
// follows opts.Level when set.
func TestColorHandlerEnabled(t *testing.T) {
	cases := []struct {
		name  string
		opts  *slog.HandlerOptions
		level slog.Level
		want  bool
	}{
		{"default takes info", &slog.HandlerOptions{}, slog.LevelInfo, true},
		{"default drops debug", &slog.HandlerOptions{}, slog.LevelDebug, false},
		{"warn minimum drops info", &slog.HandlerOptions{Level: slog.LevelWarn}, slog.LevelInfo, false},
		{"trace minimum takes trace", &slog.HandlerOptions{Level: LevelTrace}, LevelTrace, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := newColorHandler(io.Discard, tc.opts).Enabled(context.Background(), tc.level); got != tc.want {
				t.Fatalf("Enabled = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestColorHandlerComponentColumn checks which component fills the bracketed
// column and where any other component goes.
func TestColorHandlerComponentColumn(t *testing.T) {
	cases := []struct {
		name   string
		bound  []string
		record []any
		want   string
	}{
		{"no component, no column", nil, nil, " m\n"},
		{"bound component", []string{"adapters/docker"}, nil, " \033[35m[adapters/docker]\033[0m m\n"},
		{"record component wins over bound", []string{"orchestration"}, []any{"component", "adapters/docker"}, " \033[35m[adapters/docker]\033[0m m\n"},
		{"first bound wins, second trails", []string{"orchestration", "domain"}, nil, " \033[35m[orchestration]\033[0m m component=domain\n"},
		{"component with a space is quoted", []string{"a b"}, nil, " \033[35m[\"a b\"]\033[0m m\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			var h slog.Handler = newColorHandler(&buf, &slog.HandlerOptions{})
			for _, c := range tc.bound {
				h = h.WithAttrs([]slog.Attr{slog.String("component", c)})
			}
			renderColor(t, h, slog.LevelInfo, "m", tc.record...)
			if want := infoPrefix + tc.want; buf.String() != want {
				t.Fatalf("line = %q, want %q", buf.String(), want)
			}
		})
	}
}

// TestColorHandlerQuotesLowerTrustText checks the message and every value are
// written raw when plain and Go-quoted when they hold a separator, a control
// byte or invalid UTF-8, whatever the value's type.
func TestColorHandlerQuotesLowerTrustText(t *testing.T) {
	cases := []struct {
		name string
		msg  string
		val  any
		want string
	}{
		{"plain message and value stay raw", "start", "plc1", ` start k=plc1`},
		{"number stays raw", "start", 42, ` start k=42`},
		{"space is quoted", "two words", "hello world", ` "two words" k="hello world"`},
		{"equals sign is quoted", "m", "a=b", ` m k="a=b"`},
		{"tab is quoted", "m", "a\tb", ` m k="a\tb"`},
		{"ANSI escape in message is quoted", "\x1b[2J", "v", ` "\x1b[2J" k=v`},
		{"ANSI escape in value is quoted", "m", "\x1b[2J", ` m k="\x1b[2J"`},
		{"escape inside an error is quoted", "m", errors.New("bad\x1b[31mred"), ` m k="bad\x1b[31mred"`},
		{"raw C1 byte is quoted", "m", "a\x9b2J", ` m k="a\x9b2J"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			renderColor(t, newColorHandler(&buf, &slog.HandlerOptions{}), slog.LevelInfo, tc.msg, "k", tc.val)
			if want := infoPrefix + tc.want + "\n"; buf.String() != want {
				t.Fatalf("line = %q, want %q", buf.String(), want)
			}
		})
	}
}

// TestColorHandlerSourceColumn checks the "file:line func" column appears only
// with AddSource and a record that carries a program counter.
func TestColorHandlerSourceColumn(t *testing.T) {
	pc, _, line, _ := runtime.Caller(0)
	cases := []struct {
		name      string
		addSource bool
		pc        uintptr
		want      string
	}{
		{"source on", true, pc, " \033[2mcolor_handler_test.go:" + strconv.Itoa(line) + " TestColorHandlerSourceColumn\033[0m m\n"},
		{"source off", false, pc, " m\n"},
		{"no program counter", true, 0, " m\n"},
		{"unresolvable program counter", true, 1, " m\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			h := newColorHandler(&buf, &slog.HandlerOptions{AddSource: tc.addSource})
			if err := h.Handle(context.Background(), slog.NewRecord(fixedTime, slog.LevelInfo, "m", tc.pc)); err != nil {
				t.Fatalf("Handle: %v", err)
			}
			if want := infoPrefix + tc.want; buf.String() != want {
				t.Fatalf("line = %q, want %q", buf.String(), want)
			}
		})
	}
}

// TestColorHandlerWithGroupRendersKeysFlat checks a group does not prefix the
// keys on the console.
func TestColorHandlerWithGroupRendersKeysFlat(t *testing.T) {
	var buf bytes.Buffer
	renderColor(t, newColorHandler(&buf, &slog.HandlerOptions{}).WithGroup("node"), slog.LevelInfo, "m", "name", "plc1")
	if want := infoPrefix + " m name=plc1\n"; buf.String() != want {
		t.Fatalf("line = %q, want %q", buf.String(), want)
	}
}

// TestColorHandlerWithAttrsLeavesParentUnchanged checks attributes bound on a
// child do not appear on the parent's lines.
func TestColorHandlerWithAttrsLeavesParentUnchanged(t *testing.T) {
	var buf bytes.Buffer
	parent := newColorHandler(&buf, &slog.HandlerOptions{})
	_ = parent.WithAttrs([]slog.Attr{slog.String("node", "plc1")})
	renderColor(t, parent, slog.LevelInfo, "m")
	if want := infoPrefix + " m\n"; buf.String() != want {
		t.Fatalf("line = %q, want %q", buf.String(), want)
	}
}

// TestColorHandlerReturnsWriteError checks a failing writer's error is
// returned by Handle.
func TestColorHandlerReturnsWriteError(t *testing.T) {
	h := newColorHandler(failingWriter{}, &slog.HandlerOptions{})
	if err := h.Handle(context.Background(), slog.NewRecord(fixedTime, slog.LevelInfo, "m", 0)); err == nil {
		t.Fatal("Handle returned nil on a failing writer")
	}
}

// TestPaletteMatchesShellHelpers checks every console color is the same ANSI
// code as its scripts/utils.sh counterpart, so Go and Bash output never drift.
func TestPaletteMatchesShellHelpers(t *testing.T) {
	data, err := os.ReadFile("../../scripts/utils.sh")
	if err != nil {
		t.Fatalf("read scripts/utils.sh: %v", err)
	}
	shell := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^([A-Z_]+)='(\\033\[[0-9;]+m)'$`).FindAllStringSubmatch(string(data), -1) {
		shell[m[1]] = strings.ReplaceAll(m[2], `\033`, "\033")
	}
	palette := map[string]string{
		"RESET":   ColorReset,
		"DIM":     ColorDim,
		"RED":     ColorRed,
		"GREEN":   ColorGreen,
		"YELLOW":  ColorYellow,
		"CYAN":    ColorCyan,
		"HEADER":  ColorHeader,
		"MAGENTA": colorMagenta,
	}
	for name, code := range palette {
		if shell[name] != code {
			t.Errorf("scripts/utils.sh %s = %q, want %q", name, shell[name], code)
		}
	}
}
