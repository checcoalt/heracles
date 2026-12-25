package githubauth

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"sync"
	"time"

	domain "heracles/backend/domain/github"
	"heracles/backend/logging"
)

// sessionIDBytes and csrfTokenBytes size the random session cookie value
// and CSRF token: 256 bits each.
const (
	sessionIDBytes = 32
	csrfTokenBytes = 32
)

// session is one browser session. Service.mu is always taken before the
// session's own mu when both are needed.
type session struct {
	// Guarded by Service.mu.
	cookie   string // current cookie value, its key in Service.sessions
	lastUsed time.Time
	// timer calls expire no later than the session's next deadline.
	timer Timer

	// lifetimeEnd is when the session ends at the latest. It is written only
	// with both mutexes held, so either one guards a read.
	lifetimeEnd time.Time

	// Immutable: the session's lifetime context, parent of its workers'.
	ctx    context.Context
	cancel context.CancelFunc

	// Guarded by mu.
	mu      sync.Mutex
	csrf    string
	gen     uint64
	version uint64
	phase   phase
	// attempt is the active attempt or the last that ended, nil if none.
	attempt *attempt
}

// retiredCookie is a cookie replaced by a rotation, remembered for the
// rotation grace so that a request still carrying it is told to repeat.
type retiredCookie struct {
	sess *session
	at   time.Time
}

// phase is a session's authorization state: exactly one of the four types
// below.
type phase interface {
	// status is the public name of the phase.
	status() AuthStatus
}

// unauthenticatedPhase holds no credentials and runs no attempt.
type unauthenticatedPhase struct{}

// authorizingPhase runs the session's attempt; previous is the phase to
// restore if the attempt ends without an authorization.
type authorizingPhase struct {
	previous phase
}

// authorizedPhase holds the credentials and the verified account.
type authorizedPhase struct {
	// ctx ends with this authorization, and with it every remote operation
	// granted under it.
	ctx          context.Context
	cancel       context.CancelFunc
	creds        domain.Credentials
	credVer      uint64
	account      Account
	authorizedAt time.Time
	// refresh is the one refresh in flight, if any.
	refresh *refreshOp
	// uncertain counts consecutive refreshes with an unknown outcome.
	uncertain int
	// refreshNotBefore is when GitHub's last rate limit allows the next
	// refresh.
	refreshNotBefore time.Time
}

// reauthPhase has lost its credentials; account and reason remain for the
// UI.
type reauthPhase struct {
	account Account
	reason  error
}

func (*unauthenticatedPhase) status() AuthStatus { return StatusUnauthenticated }
func (*authorizingPhase) status() AuthStatus     { return StatusAuthorizing }
func (*authorizedPhase) status() AuthStatus      { return StatusAuthorized }
func (*reauthPhase) status() AuthStatus          { return StatusReauthorizationRequired }

// end cancels the authorization's context and its refresh in flight, if
// any. The caller holds the session's mu.
func (p *authorizedPhase) end() {
	if p.refresh != nil {
		p.refresh.cancel()
	}
	p.cancel()
}

// newCookie returns a fresh session cookie value.
func newCookie() string {
	return base64.RawURLEncoding.EncodeToString(randomBytes(sessionIDBytes))
}

// newCSRFToken returns a fresh CSRF token.
func newCSRFToken() string {
	return base64.RawURLEncoding.EncodeToString(randomBytes(csrfTokenBytes))
}

// csrfMatches compares a presented token with the session's in constant
// time; an empty token never matches.
func csrfMatches(want, got string) bool {
	return got != "" && subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

// OpenSession resumes the session one of cookies names, or creates one. An
// unknown cookie is replaced, never adopted. When the integration is not
// ready it returns the integration's state and creates nothing.
func (s *Service) OpenSession(cookies []string) (Opened, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settings.State != IntegrationReady {
		return Opened{Snapshot: s.baseSnapshot()}, nil
	}
	if s.closed {
		return Opened{}, errClosed
	}
	out := Opened{}
	sess, err := s.lookupLocked(cookies)
	switch {
	case err == nil:
	case errors.Is(err, ErrSessionRotated):
		return Opened{}, err
	default:
		if sess, err = s.createLocked(s.clock.Now()); err != nil {
			return Opened{}, err
		}
		out.NewCookie = sess.cookie
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	out.Snapshot = s.snapshotLocked(sess)
	out.CSRFToken = sess.csrf
	return out, nil
}

// authenticate finds the live session of cookies and, when checkCSRF is
// set, checks csrf. On success it returns with sess.mu held.
func (s *Service) authenticate(cookies []string, csrf string, checkCSRF bool) (*session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authenticateLocked(cookies, csrf, checkCSRF)
}

// authenticateLocked is authenticate for a caller that holds s.mu.
func (s *Service) authenticateLocked(cookies []string, csrf string, checkCSRF bool) (*session, error) {
	if err := s.readyLocked(); err != nil {
		return nil, err
	}
	sess, err := s.lookupLocked(cookies)
	if err != nil {
		return nil, err
	}
	sess.mu.Lock()
	if checkCSRF && !csrfMatches(sess.csrf, csrf) {
		sess.mu.Unlock()
		return nil, ErrCSRFInvalid
	}
	return sess, nil
}

// lookupLocked finds the live session one of cookies names and marks it
// used. It returns ErrSessionRotated when the only match is a cookie retired
// within the grace, ErrSessionRequired otherwise. The caller holds s.mu.
func (s *Service) lookupLocked(cookies []string) (*session, error) {
	now := s.clock.Now()
	rotated := false
	for _, c := range cookies {
		if sess := s.sessions[c]; sess != nil {
			sess.lastUsed = now
			return sess, nil
		}
		if r, ok := s.retired[c]; ok && now.Sub(r.at) < s.settings.RotationGrace {
			rotated = true
		}
	}
	if rotated {
		return nil, ErrSessionRotated
	}
	return nil, ErrSessionRequired
}

// deadlineLocked is when sess ends unless it is used again: its idle deadline
// or the end of its lifetime. The caller holds s.mu.
func (s *Service) deadlineLocked(sess *session) time.Time {
	if idle := sess.lastUsed.Add(s.settings.SessionIdleTimeout); idle.Before(sess.lifetimeEnd) {
		return idle
	}
	return sess.lifetimeEnd
}

// createLocked creates a session, evicting from a full table the least
// recently used one that is neither connected nor connecting. The caller
// holds s.mu.
func (s *Service) createLocked(now time.Time) (*session, error) {
	s.pruneRetiredLocked(now)
	if len(s.sessions) >= s.settings.MaxSessions {
		victim := s.evictableLocked()
		if victim == nil {
			return nil, ErrSessionLimit
		}
		s.removeLocked(victim)
	}
	ctx, cancel := context.WithCancel(s.ctx)
	sess := &session{
		cookie:      newCookie(),
		lastUsed:    now,
		lifetimeEnd: now.Add(s.settings.SessionMaxLifetime),
		ctx:         ctx,
		cancel:      cancel,
		csrf:        newCSRFToken(),
		phase:       &unauthenticatedPhase{},
	}
	s.bumpLocked(sess)
	sess.timer = s.clock.AfterFunc(s.deadlineLocked(sess).Sub(now), func() { s.expire(sess) })
	s.sessions[sess.cookie] = sess
	return sess, nil
}

// pruneRetiredLocked forgets the retired cookies whose grace has passed.
// The caller holds s.mu.
func (s *Service) pruneRetiredLocked(now time.Time) {
	for cookie, r := range s.retired {
		if now.Sub(r.at) >= s.settings.RotationGrace {
			delete(s.retired, cookie)
		}
	}
}

// evictableLocked returns the least recently used session that is neither
// connected nor connecting, or nil. The caller holds s.mu.
func (s *Service) evictableLocked() *session {
	var victim *session
	for _, sess := range s.sessions {
		sess.mu.Lock()
		st := sess.phase.status()
		sess.mu.Unlock()
		if st == StatusAuthorized || st == StatusAuthorizing {
			continue
		}
		if victim == nil || sess.lastUsed.Before(victim.lastUsed) {
			victim = sess
		}
	}
	return victim
}

// expire is a session's timer callback: it ends sess if it really passed its
// deadline, and re-arms the timer otherwise (a request may have used the
// session, or an authorization renewed it, since the timer was armed).
func (s *Service) expire(sess *session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions[sess.cookie] != sess {
		return
	}
	if left := s.deadlineLocked(sess).Sub(s.clock.Now()); left > 0 {
		sess.timer.Reset(left)
		return
	}
	logging.FromContext(sess.ctx, nil).Debug("browser session expired", "last_used", sess.lastUsed, "lifetime_end", sess.lifetimeEnd)
	s.removeLocked(sess)
}

// removeLocked takes a live session out of the tables and ends it. The
// caller holds s.mu.
func (s *Service) removeLocked(sess *session) {
	delete(s.sessions, sess.cookie)
	for cookie, r := range s.retired {
		if r.sess == sess {
			delete(s.retired, cookie)
		}
	}
	sess.timer.Stop()
	sess.mu.Lock()
	s.endLocked(sess)
	sess.mu.Unlock()
}

// endLocked ends sess, already out of the tables: credentials dropped,
// attempt and refresh cancelled with the session's context. The caller holds
// sess.mu.
func (s *Service) endLocked(sess *session) {
	switch ph := sess.phase.(type) {
	case *authorizingPhase:
		sess.attempt.finish(AttemptCancelled, ErrSessionRequired)
	case *authorizedPhase:
		ph.end()
	}
	sess.phase = &unauthenticatedPhase{}
	sess.gen++
	s.bumpLocked(sess)
	sess.cancel()
}

// rotateLocked gives sess a new cookie and CSRF token, retires the old
// cookie, and restarts its lifetime. The caller holds s.mu and sess.mu.
func (s *Service) rotateLocked(sess *session, now time.Time) {
	s.pruneRetiredLocked(now)
	delete(s.sessions, sess.cookie)
	s.retired[sess.cookie] = retiredCookie{sess: sess, at: now}
	sess.cookie = newCookie()
	s.sessions[sess.cookie] = sess
	sess.csrf = newCSRFToken()
	sess.lifetimeEnd = now.Add(s.settings.SessionMaxLifetime)
}

// bumpLocked gives sess's state a new version. The caller holds sess.mu, or sess is not shared yet.
func (s *Service) bumpLocked(sess *session) {
	sess.version = s.versions.Add(1)
}

// snapshotLocked is sess's public state. The caller holds sess.mu.
func (s *Service) snapshotLocked(sess *session) Snapshot {
	snap := s.baseSnapshot()
	snap.Version = sess.version
	snap.Status = sess.phase.status()
	snap.SessionExpiresAt = sess.lifetimeEnd
	switch ph := sess.phase.(type) {
	case *authorizedPhase:
		account := ph.account
		snap.Account = &account
		snap.AuthorizedAt = ph.authorizedAt
	case *reauthPhase:
		account := ph.account
		snap.Account = &account
		snap.ReauthReason = ph.reason
	}
	if sess.attempt != nil {
		snap.Attempt = sess.attempt.view()
	}
	return snap
}
