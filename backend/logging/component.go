package logging

import "log/slog"

// WithComponent returns a child logger tagging every line with component=name,
// the layer it came from (e.g. "adapters/docker"). A second call on the same
// chain adds a second component attribute rather than replacing the first.
func WithComponent(logger *slog.Logger, name string) *slog.Logger {
	return logger.With("component", name)
}

// WithScenario returns a child logger tagging every line with
// scenario_id=scenarioID.
func WithScenario(logger *slog.Logger, scenarioID string) *slog.Logger {
	return logger.With("scenario_id", scenarioID)
}
