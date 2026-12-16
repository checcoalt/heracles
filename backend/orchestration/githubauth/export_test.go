package githubauth

import (
	"context"
	"runtime"
)

// Peek returns the snapshot of the live session cookie names without
// touching it (no idle refresh, no creation); false when there is none.
func (s *Service) Peek(cookie string) (Snapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.sessions[cookieKey(cookie)]
	if sess == nil {
		return Snapshot{}, false
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	return s.snapshotLocked(sess), true
}

// SessionCount is the number of live sessions.
func (s *Service) SessionCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// WaitRefreshJoined waits until at least n callers took, as theirs, the
// outcome of the refresh in flight for the session cookie names, or ctx
// ends; it reports whether the count was reached. A test releases a scripted
// refresh only after it, so the callers it means to share the refresh are
// known to wait on it rather than arrive once it ended. It yields instead
// of sleeping: the count changes under the session's lock with no signal.
func (s *Service) WaitRefreshJoined(ctx context.Context, cookie string, n int) bool {
	for ctx.Err() == nil {
		if s.refreshJoined(cookie) >= n {
			return true
		}
		runtime.Gosched()
	}
	return false
}

// refreshJoined is the joined count of the refresh in flight for the
// session cookie names; zero when there is none.
func (s *Service) refreshJoined(cookie string) int {
	s.mu.Lock()
	sess := s.sessions[cookieKey(cookie)]
	s.mu.Unlock()
	if sess == nil {
		return 0
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if ph, ok := sess.phase.(*authorizedPhase); ok && ph.refresh != nil {
		return ph.refresh.joined
	}
	return 0
}

// WaitIdle waits until no attempt or refresh worker runs, or ctx ends. A
// test calls it only when it starts no new worker meanwhile.
func (s *Service) WaitIdle(ctx context.Context) bool { return s.waitWorkers(ctx) }

// RetiredCount is the number of retired cookies the service remembers.
func (s *Service) RetiredCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.retired)
}

// ServiceError exposes serviceError to the external tests.
var ServiceError = serviceError
