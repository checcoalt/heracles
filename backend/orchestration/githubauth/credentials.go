package githubauth

import (
	"context"
	"errors"
	"time"

	domain "heracles/backend/domain/github"
	"heracles/backend/logging"
)

// refreshOp is the one refresh in flight for an authorization. What it brought
// is in the session once done is closed.
type refreshOp struct {
	done chan struct{}
	// err is why the credentials were not replaced though the authorization
	// holds; written before done is closed and read only after.
	err error
	// joined counts the callers waiting on this refresh, the one that
	// started it included. Guarded by the session's mu.
	joined int
}

// Logout disconnects the account locally: credentials dropped, any attempt
// cancelled and forgotten, any refresh abandoned. The session stays,
// unauthenticated; the authorization is not revoked on GitHub. It needs the CSRF
// token and succeeds when nothing is connected.
func (s *Service) Logout(cookies []string, csrf string) (Snapshot, error) {
	sess, err := s.authenticate(cookies, csrf, true)
	if err != nil {
		return Snapshot{}, err
	}
	defer sess.mu.Unlock()
	if ph, ok := sess.phase.(*authorizedPhase); ok {
		logging.FromContext(sess.ctx, nil).Debug("github account disconnected", "login", ph.account.Login)
	}
	s.disconnectLocked(sess)
	return s.snapshotLocked(sess), nil
}

// disconnectLocked drops whatever sess holds of GitHub, its last attempt
// included. The caller holds sess.mu.
func (s *Service) disconnectLocked(sess *session) {
	switch ph := sess.phase.(type) {
	case *authorizingPhase:
		sess.attempt.finish(AttemptCancelled, nil)
	case *authorizedPhase:
		ph.cancel()
	}
	sess.phase, sess.attempt = &unauthenticatedPhase{}, nil
	s.bumpLocked(sess)
}

// phaseError is the error an operation that needed an authorization gets
// from the session's current phase. The caller holds sess.mu.
func phaseError(sess *session) error {
	if sess.ctx.Err() != nil {
		return ErrSessionRequired
	}
	switch sess.phase.(type) {
	case *reauthPhase, *authorizedPhase:
		// An authorized phase here is a newer authorization than the
		// caller's.
		return ErrReauthorizationRequired
	default:
		return ErrNotAuthorized
	}
}

// requireReauth drops the credentials of authorization ph if sess still holds
// them at version credVer.
func (s *Service) requireReauth(sess *session, ph *authorizedPhase, credVer uint64) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.holds(ph) && ph.credVer == credVer {
		s.requireReauthLocked(sess, ph)
	}
}

// requireReauthLocked replaces an authorized phase with a required
// re-authorization, abandoning any refresh. The caller holds sess.mu.
func (s *Service) requireReauthLocked(sess *session, ph *authorizedPhase) {
	ph.cancel()
	sess.phase = &reauthPhase{account: ph.account}
	s.bumpLocked(sess)
	logging.FromContext(sess.ctx, nil).Warn("github credentials dropped; a new authorization is required", "login", ph.account.Login)
}

// refreshMargin is how long before its expiry an access token is refreshed ahead of
// use.
const refreshMargin = 5 * time.Minute

// accessToken returns a usable access token of authorization ph and its
// credential version. It refreshes first when the token expires within the
// margin, or when GitHub refused the version refused (0 for none) and it is
// still the current one.
func (s *Service) accessToken(ctx context.Context, sess *session, ph *authorizedPhase, refused uint64) (string, uint64, error) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if !sess.holds(ph) {
		return "", 0, phaseError(sess)
	}
	if ph.credVer == refused || ph.creds.NeedsRefresh(s.clock.Now(), refreshMargin) {
		err := s.refreshLocked(ctx, sess, ph)
		switch {
		case !sess.holds(ph):
			return "", 0, phaseError(sess)
		case ctx.Err() != nil:
			return "", 0, ctx.Err()
		case err != nil && (ph.credVer == refused || ph.creds.AccessExpired(s.clock.Now())):
			if errors.Is(err, ErrReauthorizationRequired) {
				s.requireReauthLocked(sess, ph)
			}
			return "", 0, err
		}
		// An early refresh that failed leaves the token good while it lasts.
	}
	return ph.creds.AccessToken, ph.credVer, nil
}

// refreshLocked refreshes the credentials of ph, whose session is sess: it joins
// the refresh in flight, or starts one, and waits for its outcome as long as ctx
// and the authorization allow. None is sent during a rate limit
// (*RateLimitedError) or without a refresh token (ErrReauthorizationRequired).
// The caller holds sess.mu, which is released during the wait.
func (s *Service) refreshLocked(ctx context.Context, sess *session, ph *authorizedPhase) error {
	now := s.clock.Now()
	switch {
	case ph.refresh != nil:
	case !ph.creds.CanRefresh(now):
		return ErrReauthorizationRequired
	case now.Before(ph.refreshNotBefore):
		return &RateLimitedError{RetryAfter: ph.refreshNotBefore.Sub(now)}
	default:
		ph.refresh = &refreshOp{done: make(chan struct{})}
		s.wg.Add(1)
		go s.runRefresh(sess, ph, ph.refresh, ph.creds.RefreshToken)
	}
	op := ph.refresh
	op.joined++
	sess.mu.Unlock()
	defer sess.mu.Lock()
	select {
	case <-op.done:
		return op.err
	case <-ph.ctx.Done():
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// runRefresh is a refresh's worker. Success replaces both tokens; a rejection or
// a malformed answer requires a new authorization; a transient failure keeps the
// pair, which GitHub rejects at the next refresh if it had consumed it. A result
// for an authorization that ended meanwhile is discarded.
func (s *Service) runRefresh(sess *session, ph *authorizedPhase, op *refreshOp, refreshToken string) {
	defer s.wg.Done()
	tok, err := s.provider.RefreshAccessToken(ph.ctx, refreshToken)
	sess.mu.Lock()
	defer sess.mu.Unlock()
	defer close(op.done)
	if !sess.holds(ph) {
		return
	}
	ph.refresh = nil
	switch {
	case err == nil:
		ph.creds = domain.NewCredentials(s.clock.Now(), tok)
		ph.credVer++
	case domain.Transient(err):
		ph.refreshNotBefore = s.clock.Now().Add(domain.RetryWait(err, 0))
		op.err = serviceError(err)
		logging.FromContext(ph.ctx, nil).Debug("github token refresh failed; credentials kept", "login", ph.account.Login, "not_before", ph.refreshNotBefore, "error", op.err)
	default:
		s.requireReauthLocked(sess, ph)
	}
}
