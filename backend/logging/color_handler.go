package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// ANSI escape codes of the console palette, shared by colorHandler and
// cmd/heracles's startup output; scripts/utils.sh uses the same codes
// (docs/cli-output.md).
const (
	ColorReset  = "\033[0m"
	ColorDim    = "\033[2m"
	ColorRed    = "\033[31m"
	ColorGreen  = "\033[32m"
	ColorYellow = "\033[33m"
	ColorCyan   = "\033[36m"
	ColorHeader = "\033[1;34m"

	colorMagenta = "\033[35m"
)

// levelColors maps a level to its ANSI color.
var levelColors = map[slog.Level]string{
	LevelTrace:      ColorDim,
	slog.LevelDebug: ColorCyan,
	slog.LevelInfo:  ColorGreen,
	slog.LevelWarn:  ColorYellow,
	slog.LevelError: ColorRed,
}

// ColorsEnabled reports whether ANSI color should be written to w: false when
// NO_COLOR is non-empty or when w is not an *os.File on a character device.
func ColorsEnabled(w io.Writer) bool {
	if noColor() {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// noColor reports whether the NO_COLOR environment variable is non-empty.
func noColor() bool {
	return os.Getenv("NO_COLOR") != ""
}

// colorHandler is a slog.Handler for the console: one line per record,
// "HH:MM:SS.mmm LEVEL [component] file:line func msg key=val ...", with the
// level and component colorized and lower-trust text quoted.
type colorHandler struct {
	opts  *slog.HandlerOptions
	w     io.Writer
	mu    *sync.Mutex
	attrs []slog.Attr
}

// newColorHandler returns a colorHandler writing to w at opts' level, with the
// call-site column when opts.AddSource is set.
func newColorHandler(w io.Writer, opts *slog.HandlerOptions) *colorHandler {
	return &colorHandler{opts: opts, w: w, mu: &sync.Mutex{}}
}

// Enabled reports whether level is at or above the configured minimum (info
// when opts has none).
func (h *colorHandler) Enabled(_ context.Context, level slog.Level) bool {
	minLevel := slog.LevelInfo
	if h.opts.Level != nil {
		minLevel = h.opts.Level.Level()
	}
	return level >= minLevel
}

// Handle renders r as one line and writes it to w; it returns the write error.
func (h *colorHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s%s%s %s%-5s%s", ColorDim, r.Time.Format("15:04:05.000"), ColorReset, levelColors[r.Level], levelName(r.Level), ColorReset)

	// The component gets its own column; every other attribute trails the message
	component, attrs := splitComponent(h.attrs, r)
	if component != "" {
		fmt.Fprintf(&b, " %s[%s]%s", colorMagenta, quoteIfNeeded(component), ColorReset)
	}
	if h.opts.AddSource {
		if src := sourceOf(r); src != "" {
			fmt.Fprintf(&b, " %s%s%s", ColorDim, src, ColorReset)
		}
	}
	b.WriteByte(' ')
	b.WriteString(quoteIfNeeded(r.Message))
	for _, a := range attrs {
		b.WriteByte(' ')
		b.WriteString(a.Key)
		b.WriteByte('=')
		b.WriteString(quoteIfNeeded(fmt.Sprint(a.Value.Resolve().Any())))
	}
	b.WriteByte('\n')

	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := io.WriteString(h.w, b.String())
	return err
}

// WithAttrs returns a handler sharing w and its lock, with attrs bound after
// the ones already bound.
func (h *colorHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	bound := make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	bound = append(bound, h.attrs...)
	bound = append(bound, attrs...)
	return &colorHandler{opts: h.opts, w: h.w, mu: h.mu, attrs: bound}
}

// WithGroup returns h unchanged: the console renders attribute keys flat.
func (h *colorHandler) WithGroup(_ string) slog.Handler {
	return h
}

// splitComponent returns the component value and the remaining attributes,
// bound ones first. The first bound component wins over later bound ones, and a
// component carried by the record wins over every bound one.
func splitComponent(bound []slog.Attr, r slog.Record) (component string, rest []slog.Attr) {
	rest = make([]slog.Attr, 0, len(bound)+r.NumAttrs())
	for _, a := range bound {
		if a.Key == "component" && component == "" {
			component = a.Value.Resolve().String()
			continue
		}
		rest = append(rest, a)
	}
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "component" {
			component = a.Value.Resolve().String()
			return true
		}
		rest = append(rest, a)
		return true
	})
	return component, rest
}

// quoteIfNeeded returns s Go-quoted when it holds a space, a quote, an "=",
// invalid UTF-8 or a non-printable rune (a terminal control byte among them),
// and s unchanged otherwise.
func quoteIfNeeded(s string) string {
	if !utf8.ValidString(s) || strings.IndexFunc(s, needsQuoting) >= 0 {
		return strconv.Quote(s)
	}
	return s
}

// needsQuoting reports whether r forces its string to be quoted.
func needsQuoting(r rune) bool {
	return r == ' ' || r == '"' || r == '=' || !strconv.IsPrint(r)
}

// sourceOf renders r's call site as "file.go:line func", or "" when r carries
// no program counter.
func sourceOf(r slog.Record) string {
	if r.PC == 0 {
		return ""
	}
	frame, _ := runtime.CallersFrames([]uintptr{r.PC}).Next()
	if frame.File == "" {
		return ""
	}
	fn := frame.Function
	if i := strings.LastIndexByte(fn, '.'); i >= 0 {
		fn = fn[i+1:]
	}
	return fmt.Sprintf("%s:%d %s", filepath.Base(frame.File), frame.Line, fn)
}
