package githubauth

import (
	"context"
	"errors"

	domain "heracles/backend/domain/github"
	"heracles/backend/logging"
)

// refreshOp is the one refresh in flight for a session. Its result fields
// are written before done is closed and read only after.
type refreshOp struct {
	done   chan struct{}
	cancel context.CancelFunc
	// gen and credVer are the session generation and credential version
	// the refresh started from.
	gen     uint64
	credVer uint64
	// joined counts the callers waiting on this refresh, the one that
	// started it included. Guarded by the session's mu.
	joined int

	token  string
	outVer uint64
	err    error
}

// Logout disconnects the account locally: credentials dropped, any attempt
// cancelled, any refresh abandoned. The session stays, unauthenticated; the
// authorization is not revoked on GitHub. It needs the CSRF token and
// succeeds when nothing is connected.
func (s *Service) Logout(cookies []string, csrf string) (Snapshot, error) {
	sess, err := s.authenticate(cookies, csrf, true)
	if err != nil {
		return Snapshot{}, err
	}
	defer sess.mu.Unlock()
	switch ph := sess.phase.(type) {
	case *authorizingPhase:
		ph.att.finish(AttemptCancelled, ErrCancelled)
		sess.phase = &unauthenticatedPhase{last: ph.att}
	case *authorizedPhase:
		ph.end()
		sess.phase = &unauthenticatedPhase{last: ph.last}
		logging.FromContext(sess.ctx, nil).Debug("github account disconnected locally", "login", ph.account.Login)
	case *reauthPhase:
		sess.phase = &unauthenticatedPhase{last: ph.last}
	default:
		return s.snapshotLocked(sess), nil
	}
	sess.gen++
	s.bumpLocked(sess)
	return s.snapshotLocked(sess), nil
}

// VerifyAccount re-reads from GitHub the user the session's credentials
// belong to, refreshing them first when they are about to expire. A 401 is
// retried once after a forced refresh; a second one requires a new
// authorization, and so does a different user id. Other failures leave the
// session as it is. It needs the CSRF token.
func (s *Service) VerifyAccount(ctx context.Context, cookies []string, csrf string) (Snapshot, error) {
	sess, err := s.authenticate(cookies, csrf, true)
	if err != nil {
		return Snapshot{}, err
	}
	sess.mu.Unlock()
	// The calls to GitHub end with the request or with the session.
	callerCtx := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(sess.ctx, cancel)()
	token, gen, credVer, err := s.accessToken(ctx, sess, false, 0)
	if err != nil {
		return s.verifyFailure(callerCtx, sess, err)
	}
	user, err := s.provider.AuthenticatedUser(ctx, token)
	// A 401: one forced refresh and one more try.
	if errors.Is(err, domain.ErrUnauthorized) {
		if token, gen, credVer, err = s.accessToken(ctx, sess, true, credVer); err != nil {
			return s.verifyFailure(callerCtx, sess, err)
		}
		user, err = s.provider.AuthenticatedUser(ctx, token)
		if errors.Is(err, domain.ErrUnauthorized) {
			s.requireReauth(sess, gen, credVer, ErrReauthorizationRequired)
			return s.snapshot(sess), ErrReauthorizationRequired
		}
	}
	if err != nil {
		return s.verifyFailure(callerCtx, sess, serviceError(err))
	}
	return s.publishVerified(sess, gen, user)
}

// verifyFailure is what a failed VerifyAccount step reports: the caller's
// own cancellation as it is, the end of the session as its phase's error,
// and anything else as err.
func (s *Service) verifyFailure(callerCtx context.Context, sess *session, err error) (Snapshot, error) {
	if ctxErr := callerCtx.Err(); ctxErr != nil {
		return s.snapshot(sess), ctxErr
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.ctx.Err() != nil {
		return s.snapshotLocked(sess), phaseError(sess)
	}
	return s.snapshotLocked(sess), err
}

// snapshot reads sess's public state.
func (s *Service) snapshot(sess *session) Snapshot {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	return s.snapshotLocked(sess)
}

// publishVerified records the verified user if the authorization it was
// read with is still the session's; a different user id drops the
// credentials.
func (s *Service) publishVerified(sess *session, gen uint64, user domain.User) (Snapshot, error) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	ph, ok := sess.phase.(*authorizedPhase)
	if !sess.alive || !ok || sess.gen != gen {
		return s.snapshotLocked(sess), phaseError(sess)
	}
	if user.ID != ph.account.ID {
		s.requireReauthLocked(sess, ph, ErrIdentityMismatch)
		return s.snapshotLocked(sess), ErrIdentityMismatch
	}
	ph.account = accountOf(user, s.clock.Now())
	s.bumpLocked(sess)
	return s.snapshotLocked(sess), nil
}

// phaseError is the error an operation that needed an authorization gets
// from the session's current phase. The caller holds sess.mu.
func phaseError(sess *session) error {
	if !sess.alive {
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

// requireReauth drops sess's credentials if they are still those of gen
// and credVer.
func (s *Service) requireReauth(sess *session, gen, credVer uint64, reason error) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if ph, ok := sess.phase.(*authorizedPhase); ok && sess.alive && sess.gen == gen && ph.credVer == credVer {
		s.requireReauthLocked(sess, ph, reason)
	}
}

// requireReauthLocked replaces an authorized phase with a required
// re-authorization, abandoning any refresh. The caller holds sess.mu.
func (s *Service) requireReauthLocked(sess *session, ph *authorizedPhase, reason error) {
	ph.end()
	sess.phase = &reauthPhase{account: ph.account, reason: reason, last: ph.last}
	sess.gen++
	s.bumpLocked(sess)
	logging.FromContext(sess.ctx, nil).Warn("github credentials dropped; a new authorization is required", "login", ph.account.Login, "reason", reason)
}

// accessToken returns a usable access token with the generation and
// credential version it belongs to, refreshing first when the token expires
// within the margin, or when force is set and the credentials are still
// those of staleVer. At most one refresh runs per session; during a rate
// limit none is sent.
func (s *Service) accessToken(ctx context.Context, sess *session, force bool, staleVer uint64) (string, uint64, uint64, error) {
	sess.mu.Lock()
	ph, ok := sess.phase.(*authorizedPhase)
	if !sess.alive || !ok {
		err := phaseError(sess)
		sess.mu.Unlock()
		return "", 0, 0, err
	}
	now := s.clock.Now()
	usable := !force && !ph.creds.AccessExpired(now)
	refreshable := ph.creds.CanRefresh(now)
	deferred := now.Before(ph.refreshNotBefore)
	switch {
	case force && ph.credVer != staleVer, !force && !ph.creds.NeedsRefresh(now, s.settings.RefreshMargin):
		// No refresh needed, or another call already replaced the
		// rejected credentials.
	case !refreshable && !usable:
		s.requireReauthLocked(sess, ph, ErrReauthorizationRequired)
		sess.mu.Unlock()
		return "", 0, 0, ErrReauthorizationRequired
	case refreshable && !deferred:
		return s.awaitRefresh(ctx, sess, ph)
	case deferred && !usable:
		wait := ph.refreshNotBefore.Sub(now)
		sess.mu.Unlock()
		return "", 0, 0, &RateLimitedError{RetryAfter: wait}
	}
	// Current, or expiring soon but not refreshable yet: use it while it
	// lasts.
	token, gen, ver := ph.creds.AccessToken, sess.gen, ph.credVer
	sess.mu.Unlock()
	return token, gen, ver, nil
}

// awaitRefresh joins the refresh in flight, starting it if there is none,
// and waits for its outcome as long as ctx allows. The caller holds sess.mu,
// which awaitRefresh releases.
func (s *Service) awaitRefresh(ctx context.Context, sess *session, ph *authorizedPhase) (string, uint64, uint64, error) {
	op := ph.refresh
	if op == nil {
		refreshCtx, cancel := context.WithCancel(sess.ctx)
		op = &refreshOp{done: make(chan struct{}), cancel: cancel, gen: sess.gen, credVer: ph.credVer}
		ph.refresh = op
		s.wg.Add(1)
		go s.runRefresh(refreshCtx, sess, op, ph.creds.RefreshToken)
	}
	op.joined++
	sess.mu.Unlock()
	select {
	case <-op.done:
		return op.token, op.gen, op.outVer, op.err
	case <-ctx.Done():
		return "", 0, 0, ctx.Err()
	}
}

// runRefresh is a refresh's worker. Success replaces both tokens; a
// rejection or a malformed answer requires a new authorization; a request
// GitHub provably did not process keeps the old pair; any other transient
// failure keeps it too, up to the configured number of such failures. A
// result for an authorization that changed meanwhile is discarded.
func (s *Service) runRefresh(ctx context.Context, sess *session, op *refreshOp, refreshToken string) {
	defer s.wg.Done()
	defer op.cancel()
	tok, err := s.provider.RefreshAccessToken(ctx, refreshToken)
	sess.mu.Lock()
	defer sess.mu.Unlock()
	defer close(op.done)
	ph, ok := sess.phase.(*authorizedPhase)
	if !sess.alive || !ok || ph.refresh != op || sess.gen != op.gen {
		op.err = phaseError(sess)
		return
	}
	ph.refresh = nil
	log := logging.FromContext(ctx, nil)
	switch {
	case err == nil:
		ph.creds = domain.NewCredentials(s.clock.Now(), tok)
		ph.credVer++
		ph.uncertain = 0
		op.token, op.gen, op.outVer = ph.creds.AccessToken, sess.gen, ph.credVer
	case ctx.Err() != nil:
		// A cancellation is never a verdict on the credentials.
		op.err = ErrProviderUnavailable
	case domain.NotProcessed(err):
		// Rate limited or never sent: the old pair is intact.
		ph.refreshNotBefore = s.clock.Now().Add(domain.RetryWait(err, 0))
		op.err = serviceError(err)
		log.Debug("github token refresh not processed; credentials kept", "login", ph.account.Login, "not_before", ph.refreshNotBefore, "error", op.err)
	case domain.Transient(err):
		// Outcome unknown: keep the old pair for a bounded number of tries.
		ph.uncertain++
		if ph.uncertain > s.settings.RefreshRetryLimit {
			s.requireReauthLocked(sess, ph, ErrReauthorizationRequired)
			op.err = ErrReauthorizationRequired
			return
		}
		op.err = serviceError(err)
		log.Debug("github token refresh failed; credentials kept", "login", ph.account.Login, "uncertain", ph.uncertain, "error", op.err)
	default:
		s.requireReauthLocked(sess, ph, ErrReauthorizationRequired)
		op.err = ErrReauthorizationRequired
	}
}
