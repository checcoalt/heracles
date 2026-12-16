package logging

import (
	"context"
	"log/slog"
	"runtime"
	"time"
)

// Trace logs msg and args at LevelTrace through FromContext(ctx, logger),
// recording the caller's source rather than this function's. A disabled trace
// costs one Enabled check.
func Trace(ctx context.Context, logger *slog.Logger, msg string, args ...any) {
	l := FromContext(ctx, logger)
	if !l.Enabled(ctx, LevelTrace) {
		return
	}
	var pcs [1]uintptr
	runtime.Callers(2, pcs[:]) //nolint:mnd // 2 = skip [Callers, Trace] per runtime.Callers' own convention
	r := slog.NewRecord(time.Now(), LevelTrace, msg, pcs[0])
	r.Add(args...)
	_ = l.Handler().Handle(ctx, r)
}
