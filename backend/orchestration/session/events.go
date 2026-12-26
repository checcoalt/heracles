package session

import (
	"context"
	"log/slog"
)

// transition moves the session to phase p and emits msg as an event at level.
func (s *Session) transition(p Phase, level slog.Level, msg string) {
	s.setPhase(p)
	s.Emit(level, msg)
}

// setPhase moves the session to phase p.
func (s *Session) setPhase(p Phase) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ph = p
}

// fail moves the session to PhaseFailed because of err, which its error event and
// Failure carry.
func (s *Session) fail(err error) {
	s.mu.Lock()
	s.failure = err
	s.mu.Unlock()
	s.transition(PhaseFailed, slog.LevelError, err.Error())
}

// Up returns a channel that closes when the startup ends with the scenario
// running, after its "running" event; it never does for a startup that fails or is
// stopped.
func (s *Session) Up() <-chan struct{} {
	return s.up
}

// progress emits msg as an info event: the report callback the deploy steps
// announce their progress through.
func (s *Session) progress(msg string) {
	s.Emit(slog.LevelInfo, msg)
}

// Emit logs msg at level through the session's logger, which publishes it as a
// scenario event.
func (s *Session) Emit(level slog.Level, msg string) {
	s.cfg.Logger.Log(context.Background(), level, msg) //nolint:sloglint // the message is the progress text the clients show
}
