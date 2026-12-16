package logging

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// TestBindersTagEveryLine checks WithComponent and WithScenario bind their
// attribute on every line the child logger writes, and not on the parent's.
func TestBindersTagEveryLine(t *testing.T) {
	cases := []struct {
		name string
		bind func(*slog.Logger) *slog.Logger
		want string
	}{
		{"WithComponent", func(l *slog.Logger) *slog.Logger { return WithComponent(l, "adapters/docker") }, "component=adapters/docker"},
		{"WithScenario", func(l *slog.Logger) *slog.Logger { return WithScenario(l, "demo") }, "scenario_id=demo"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			root := slog.New(slog.NewTextHandler(&buf, nil))
			child := tc.bind(root)
			child.Info("first")
			child.Info("second")
			root.Info("parent")
			lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
			if len(lines) != 3 || !strings.Contains(lines[0], tc.want) || !strings.Contains(lines[1], tc.want) || strings.Contains(lines[2], tc.want) {
				t.Fatalf("want %q on the two child lines only, got %q", tc.want, lines)
			}
		})
	}
}
