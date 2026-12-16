// Package logging builds the backend's structured slog logger and the helpers
// every layer uses to scope it: a component or scenario attribute, a logger
// carried on a context, and the per-function TRACE level.
package logging

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
)

// LevelTrace is one tier below slog.LevelDebug: the level at which every
// instrumented function logs its own passage (see Trace).
const LevelTrace = slog.Level(-8)

// levels maps a configured level name to its slog.Level.
var levels = map[string]slog.Level{
	"trace": LevelTrace,
	"debug": slog.LevelDebug,
	"info":  slog.LevelInfo,
	"warn":  slog.LevelWarn,
	"error": slog.LevelError,
}

// New builds a logger at level ("trace", "debug", "info", "warn", "error")
// encoded as format ("json", anything else is text) on stdout, colorized when
// color is set and NO_COLOR is not. Each extra writer (a scenario's
// var/deploy.log) gets the same lines in plain text or JSON through its own
// handler, so a failing destination never starves another. An unknown level
// falls back to info and logs a warning; call-site source is recorded at debug
// and trace only.
func New(level, format string, color bool, extra ...io.Writer) *slog.Logger {
	lvl, known := levels[level]
	if !known {
		lvl = slog.LevelInfo
	}
	opts := handlerOptions(lvl)
	handler := consoleHandler(format, color, opts)
	if len(extra) > 0 {
		handler = &fanoutHandler{handlers: []slog.Handler{plainHandler(format, io.MultiWriter(extra...), opts), handler}}
	}
	logger := slog.New(handler)
	if !known {
		logger.Warn("unrecognized logging level, defaulting to info", "level", level)
	}
	return logger
}

// handlerOptions returns the options shared by every handler New builds: the
// minimum level, source at debug and below, and level names that include TRACE.
func handlerOptions(level slog.Level) *slog.HandlerOptions {
	return &slog.HandlerOptions{
		Level:     level,
		AddSource: level <= slog.LevelDebug,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key != slog.LevelKey {
				return a
			}
			if lvl, ok := a.Value.Any().(slog.Level); ok {
				a.Value = slog.StringValue(levelName(lvl))
			}
			return a
		},
	}
}

// levelName returns the label printed for level: TRACE for LevelTrace, slog's
// own name otherwise.
func levelName(level slog.Level) string {
	if level == LevelTrace {
		return "TRACE"
	}
	return level.String()
}

// consoleHandler returns the stdout handler: colorized text when color is set,
// format is not json and NO_COLOR is unset, plain otherwise.
func consoleHandler(format string, color bool, opts *slog.HandlerOptions) slog.Handler {
	if color && format != "json" && !noColor() {
		return newColorHandler(os.Stdout, opts)
	}
	return plainHandler(format, os.Stdout, opts)
}

// plainHandler returns a JSON handler on w when format is json, a text handler
// otherwise.
func plainHandler(format string, w io.Writer, opts *slog.HandlerOptions) slog.Handler {
	if format == "json" {
		return slog.NewJSONHandler(w, opts)
	}
	return slog.NewTextHandler(w, opts)
}

// fanoutHandler dispatches every record to each of its handlers, one per
// destination, so each keeps its own encoding and its own write errors.
type fanoutHandler struct {
	handlers []slog.Handler
}

// Enabled reports whether any handler takes level.
func (h *fanoutHandler) Enabled(ctx context.Context, level slog.Level) bool {
	for _, sub := range h.handlers {
		if sub.Enabled(ctx, level) {
			return true
		}
	}
	return false
}

// Handle gives r to every handler that takes its level, even after one fails,
// and returns their errors joined.
func (h *fanoutHandler) Handle(ctx context.Context, r slog.Record) error {
	var errs []error
	for _, sub := range h.handlers {
		if sub.Enabled(ctx, r.Level) {
			errs = append(errs, sub.Handle(ctx, r.Clone()))
		}
	}
	return errors.Join(errs...)
}

// WithAttrs binds attrs on every handler.
func (h *fanoutHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := make([]slog.Handler, len(h.handlers))
	for i, sub := range h.handlers {
		next[i] = sub.WithAttrs(attrs)
	}
	return &fanoutHandler{handlers: next}
}

// WithGroup opens group name on every handler.
func (h *fanoutHandler) WithGroup(name string) slog.Handler {
	next := make([]slog.Handler, len(h.handlers))
	for i, sub := range h.handlers {
		next[i] = sub.WithGroup(name)
	}
	return &fanoutHandler{handlers: next}
}
