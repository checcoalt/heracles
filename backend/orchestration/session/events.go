package session

import (
	"time"

	"heracles/backend/orchestration/events"
)

// transition moves the session to phase p and emits msg as an event of
// kind; a move to PhaseFailed keeps msg for Failure. The first transition
// out of PhaseStarting closes startupDone.
func (s *Session) transition(p Phase, kind events.EventKind, msg string) {
	s.mu.Lock()
	wasStarting := s.ph == PhaseStarting
	s.ph = p
	if p == PhaseFailed {
		s.failure = msg
	}
	s.mu.Unlock()
	s.Emit(kind, msg)
	if wasStarting {
		s.startupDoneOnce.Do(func() { close(s.startupDone) })
	}
}

// fail moves the session to PhaseFailed with msg as its failure message
// and error event, keeping err, the error behind it, for FailureErr.
func (s *Session) fail(msg string, err error) {
	s.mu.Lock()
	s.failureErr = err
	s.mu.Unlock()
	s.transition(PhaseFailed, events.EventError, msg)
}

// StartupDone returns a channel closed once the startup has ended, in
// PhaseRunning or PhaseFailed, so a caller following only the deploy knows
// when to stop reading the events.
func (s *Session) StartupDone() <-chan struct{} {
	return s.startupDone
}

// progress emits msg as an info event: the report callback the deploy steps
// announce their progress through.
func (s *Session) progress(msg string) {
	s.Emit(events.EventInfo, msg)
}

// Emit logs msg at kind's level through the session's logger, which
// publishes it as a scenario event; a session without a logger publishes it
// straight to its bus.
func (s *Session) Emit(kind events.EventKind, msg string) {
	if s.logger == nil {
		s.bus.Publish(events.Event{Kind: kind, Scenario: s.id, Message: msg, Time: time.Now()})
		return
	}
	// The message is the progress text the deploy shell shows, so it cannot be a constant.
	switch kind {
	case events.EventWarning:
		s.logger.Warn(msg) //nolint:sloglint // progress text, see above
	case events.EventError:
		s.logger.Error(msg) //nolint:sloglint // progress text, see above
	default:
		s.logger.Info(msg) //nolint:sloglint // progress text, see above
	}
}
