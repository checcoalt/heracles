package logging

import (
	"context"
	"log/slog"
)

// ctxKey is the unexported key a logger is stored under in a context.
type ctxKey struct{}

// IntoContext returns a copy of ctx carrying logger, for FromContext to
// retrieve further down the call chain.
func IntoContext(ctx context.Context, logger *slog.Logger) context.Context {
	return context.WithValue(ctx, ctxKey{}, logger)
}

// FromContext returns the logger ctx carries, else fallback, else
// slog.Default(); it never returns nil.
func FromContext(ctx context.Context, fallback *slog.Logger) *slog.Logger {
	if logger, ok := ctx.Value(ctxKey{}).(*slog.Logger); ok && logger != nil {
		return logger
	}
	if fallback != nil {
		return fallback
	}
	return slog.Default()
}
