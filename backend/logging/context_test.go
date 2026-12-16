package logging

import (
	"context"
	"log/slog"
	"testing"
)

// TestFromContext checks the lookup order: the context's logger, then the
// fallback, then slog.Default().
func TestFromContext(t *testing.T) {
	bound := slog.New(slog.DiscardHandler)
	fallback := slog.New(slog.DiscardHandler)
	bg := context.Background()
	cases := []struct {
		name     string
		ctx      context.Context
		fallback *slog.Logger
		want     *slog.Logger
	}{
		{"context logger wins over fallback", IntoContext(bg, bound), fallback, bound},
		{"no context logger returns fallback", bg, fallback, fallback},
		{"nil context logger returns fallback", IntoContext(bg, nil), fallback, fallback},
		{"nothing at all returns slog.Default", bg, nil, slog.Default()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FromContext(tc.ctx, tc.fallback); got != tc.want {
				t.Fatalf("FromContext returned %p, want %p", got, tc.want)
			}
		})
	}
}
