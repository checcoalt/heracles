package githubauth

import (
	"context"
	"errors"
	"time"

	domain "heracles/backend/domain/github"
	"heracles/backend/logging"
)

// attempt is one device-flow attempt, guarded by its session's mu. The
// device code is not among its fields: it stays in the worker's variables.
type attempt struct {
	id              string
	status          AttemptStatus
	userCode        string
	verificationURI string
	expiresAt       time.Time
	failure         error
	retrying        bool
	// codeReady is closed once the attempt leaves AttemptRequestingCode,
	// releasing every StartAuthorization waiting for the code.
	codeReady  chan struct{}
	codeClosed bool
	// cancel stops the attempt's worker.
	cancel context.CancelFunc
}

// publicView is the attempt as any holder of the session sees it: without
// the user code and verification URI, which only StartAuthorization returns.
func (a *attempt) publicView() Attempt {
	v := a.view()
	v.UserCode, v.VerificationURI = "", ""
	return v
}

// view is the attempt as a StartAuthorization response carries it.
func (a *attempt) view() Attempt {
	return Attempt{
		ID:              a.id,
		Status:          a.status,
		UserCode:        a.userCode,
		VerificationURI: a.verificationURI,
		ExpiresAt:       a.expiresAt,
		Failure:         a.failure,
		Retrying:        a.retrying,
	}
}

// releaseWaiters closes codeReady once.
func (a *attempt) releaseWaiters() {
	if !a.codeClosed {
		a.codeClosed = true
		close(a.codeReady)
	}
}

// finish records the outcome of the active attempt, releases its waiters,
// and stops its worker. The caller holds the session's mu.
func (a *attempt) finish(status AttemptStatus, failure error) {
	a.status, a.failure, a.retrying = status, failure, false
	a.releaseWaiters()
	a.cancel()
}

// StartAuthorization starts a device-flow attempt for the session, or joins
// the one in progress, and rotates the session's cookie and CSRF token. It
// returns once GitHub's user code is known or the attempt ended; a failed
// code request is reported in the returned Attempt, not as an error. It
// needs the CSRF token and refuses when an account is already connected.
func (s *Service) StartAuthorization(ctx context.Context, cookies []string, csrf string) (Started, error) {
	sess, att, started, err := s.startOrJoin(cookies, csrf)
	if err != nil {
		return Started{}, err
	}
	select {
	case <-att.codeReady:
	case <-ctx.Done():
		return started, ctx.Err()
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	started.Snapshot, started.Attempt = s.snapshotLocked(sess), att.view()
	return started, nil
}

// startOrJoin authenticates the call, starts an attempt or takes the one in
// progress, and rotates the session. The returned Started carries only the
// new cookie and CSRF token.
func (s *Service) startOrJoin(cookies []string, csrf string) (*session, *attempt, Started, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, err := s.authenticateLocked(cookies, csrf, true)
	if err != nil {
		return nil, nil, Started{}, err
	}
	defer sess.mu.Unlock()
	var att *attempt
	switch ph := sess.phase.(type) {
	case *authorizedPhase:
		return nil, nil, Started{}, ErrAlreadyAuthorized
	case *authorizingPhase:
		att = ph.att
	default:
		att = s.beginAttemptLocked(sess, ph)
	}
	cookie := s.rotateLocked(sess, s.clock.Now())
	return sess, att, Started{CSRFToken: sess.csrf, NewCookie: cookie}, nil
}

// beginAttemptLocked creates an attempt, moves sess to authorizing, and
// starts the attempt's worker. The caller holds s.mu and sess.mu.
func (s *Service) beginAttemptLocked(sess *session, previous phase) *attempt {
	ctx, cancel := context.WithCancel(sess.ctx)
	att := &attempt{
		id:        randomHex(),
		status:    AttemptRequestingCode,
		codeReady: make(chan struct{}),
		cancel:    cancel,
	}
	sess.gen++
	sess.phase = &authorizingPhase{att: att, previous: previous}
	s.bumpLocked(sess)
	s.wg.Add(1)
	go s.runAttempt(ctx, sess, att)
	logging.FromContext(ctx, nil).Debug("github authorization started", "attempt_id", att.id)
	return att
}

// GetAuthorization returns the session's attempt named attemptID, in
// progress or the last that ended, without its user code. It never contacts
// GitHub.
func (s *Service) GetAuthorization(cookies []string, attemptID string) (Attempt, Snapshot, error) {
	sess, err := s.authenticate(cookies, "", false)
	if err != nil {
		return Attempt{}, Snapshot{}, err
	}
	defer sess.mu.Unlock()
	att := sess.phase.lastAttempt()
	if att == nil || att.id != attemptID {
		return Attempt{}, Snapshot{}, ErrAttemptNotFound
	}
	return att.publicView(), s.snapshotLocked(sess), nil
}

// CancelAuthorization cancels the session's attempt in progress; for an
// attempt that already ended it changes nothing and succeeds. It needs the
// CSRF token.
func (s *Service) CancelAuthorization(cookies []string, csrf, attemptID string) (Snapshot, error) {
	sess, err := s.authenticate(cookies, csrf, true)
	if err != nil {
		return Snapshot{}, err
	}
	defer sess.mu.Unlock()
	att := sess.phase.lastAttempt()
	if att == nil || att.id != attemptID {
		return Snapshot{}, ErrAttemptNotFound
	}
	if ph, ok := sess.phase.(*authorizingPhase); ok {
		s.endAttemptLocked(sess, ph, AttemptCancelled, ErrCancelled)
		logging.FromContext(sess.ctx, nil).Debug("github authorization cancelled", "attempt_id", att.id)
	}
	return s.snapshotLocked(sess), nil
}

// endAttemptLocked ends the attempt in progress with an outcome and
// restores the phase it started from. The caller holds sess.mu.
func (s *Service) endAttemptLocked(sess *session, ph *authorizingPhase, status AttemptStatus, failure error) {
	ph.att.finish(status, failure)
	if prev, ok := ph.previous.(*reauthPhase); ok {
		sess.phase = &reauthPhase{account: prev.account, reason: prev.reason, last: ph.att}
	} else {
		sess.phase = &unauthenticatedPhase{last: ph.att}
	}
	sess.gen++
	s.bumpLocked(sess)
}

// currentAttemptLocked returns sess's authorizing phase when att is still
// the attempt it runs. The caller holds sess.mu.
func currentAttemptLocked(sess *session, att *attempt) (*authorizingPhase, bool) {
	ph, ok := sess.phase.(*authorizingPhase)
	if !ok || ph.att != att {
		return nil, false
	}
	return ph, true
}

// runAttempt is an attempt's worker: device code, polling, identity
// verification. Each result is published only while att is current.
func (s *Service) runAttempt(ctx context.Context, sess *session, att *attempt) {
	defer s.wg.Done()
	da, err := s.provider.RequestDeviceCode(ctx)
	deadline, ok := s.publishCode(ctx, sess, att, da, err)
	if !ok {
		return
	}
	tok, ok := s.pollToken(ctx, sess, att, da.DeviceCode, da.Interval, deadline)
	if !ok || !s.markVerifying(sess, att) {
		return
	}
	user, err := s.verifyIdentity(ctx, tok.AccessToken, deadline)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		s.failAttempt(ctx, sess, att, AttemptFailed, serviceError(err))
		return
	}
	s.publishAuthorized(ctx, sess, att, tok, user)
}

// publishCode records the device code's public part and returns its
// expiry, or ends the attempt when the request failed: a code request is
// never retried, since GitHub limits how many an app may request.
func (s *Service) publishCode(ctx context.Context, sess *session, att *attempt, da domain.DeviceAuthorization, err error) (time.Time, bool) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	ph, ok := currentAttemptLocked(sess, att)
	if !ok {
		return time.Time{}, false
	}
	if err != nil {
		failure := serviceError(err)
		s.endAttemptLocked(sess, ph, AttemptFailed, failure)
		logging.FromContext(ctx, nil).Warn("github device code request failed", "attempt_id", att.id, "error", failure)
		return time.Time{}, false
	}
	att.status = AttemptAwaitingUser
	att.userCode = da.UserCode
	att.verificationURI = domain.VerificationURI
	att.expiresAt = s.clock.Now().Add(da.ExpiresIn)
	att.releaseWaiters()
	s.bumpLocked(sess)
	return att.expiresAt, true
}

// pollToken polls until the user completes the flow, the code expires, or
// the attempt ends. It honours the interval and every slow_down, waits as
// long as a rate limit asks, and retries transient failures up to the
// configured limit.
func (s *Service) pollToken(ctx context.Context, sess *session, att *attempt, deviceCode string, interval time.Duration, deadline time.Time) (domain.Token, bool) {
	if interval <= 0 {
		interval = domain.DefaultPollInterval
	}
	wait, failures := interval, 0
	for {
		if !s.sleep(ctx, wait, deadline) {
			if ctx.Err() == nil {
				s.failAttempt(ctx, sess, att, AttemptExpired, ErrExpired)
			}
			return domain.Token{}, false
		}
		tok, err := s.provider.PollAccessToken(ctx, deviceCode)
		if ctx.Err() != nil {
			return domain.Token{}, false
		}
		var slow *domain.SlowDownError
		switch {
		case err == nil:
			return tok, true
		case errors.Is(err, domain.ErrAuthorizationPending):
			failures, wait = 0, interval
			s.setRetrying(sess, att, false)
		case errors.As(err, &slow):
			failures = 0
			interval = domain.NextPollInterval(interval, slow)
			wait = interval
			s.setRetrying(sess, att, false)
		case domain.Transient(err):
			// Retry after the longer of the interval, the back-off and the
			// rate limit's wait, until the retry limit.
			failures++
			if failures > s.settings.RetryLimit {
				s.failAttempt(ctx, sess, att, AttemptFailed, serviceError(err))
				return domain.Token{}, false
			}
			s.setRetrying(sess, att, true)
			wait = domain.RetryWait(err, max(interval, s.settings.RetryBackoff))
			logging.FromContext(ctx, nil).Debug("github token poll retried", "attempt_id", att.id, "failures", failures, "wait", wait, "error", serviceError(err))
		case errors.Is(err, domain.ErrAccessDenied):
			s.failAttempt(ctx, sess, att, AttemptDenied, ErrDenied)
			return domain.Token{}, false
		case errors.Is(err, domain.ErrExpiredToken):
			s.failAttempt(ctx, sess, att, AttemptExpired, ErrExpired)
			return domain.Token{}, false
		default:
			s.failAttempt(ctx, sess, att, AttemptFailed, serviceError(err))
			return domain.Token{}, false
		}
	}
}

// verifyIdentity reads the user a fresh access token belongs to, retrying
// transient failures up to the configured limit. A retry whose wait would
// reach deadline, the code's expiry, is not made.
func (s *Service) verifyIdentity(ctx context.Context, accessToken string, deadline time.Time) (domain.User, error) {
	for failures := 0; ; failures++ {
		user, err := s.provider.AuthenticatedUser(ctx, accessToken)
		if err == nil || !domain.Transient(err) || ctx.Err() != nil || failures >= s.settings.RetryLimit {
			return user, err
		}
		wait := domain.RetryWait(err, s.settings.RetryBackoff)
		if !s.clock.Now().Add(wait).Before(deadline) {
			return user, err
		}
		logging.FromContext(ctx, nil).Debug("github identity check retried", "failures", failures+1, "wait", wait, "error", serviceError(err))
		if !s.sleep(ctx, wait, time.Time{}) {
			return domain.User{}, ctx.Err()
		}
	}
}

// sleep waits d and reports true, or reports false when ctx ends first or
// when waiting d would cross deadline (zero: none).
func (s *Service) sleep(ctx context.Context, d time.Duration, deadline time.Time) bool {
	expires := false
	if !deadline.IsZero() {
		left := deadline.Sub(s.clock.Now())
		if left <= 0 {
			return false
		}
		if d >= left {
			d, expires = left, true
		}
	}
	t := s.clock.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C():
		return !expires
	case <-ctx.Done():
		return false
	}
}

// failAttempt ends att with an outcome if it is still current.
func (s *Service) failAttempt(ctx context.Context, sess *session, att *attempt, status AttemptStatus, failure error) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if ph, ok := currentAttemptLocked(sess, att); ok {
		s.endAttemptLocked(sess, ph, status, failure)
		logging.FromContext(ctx, nil).Info("github authorization ended", "attempt_id", att.id, "status", status, "outcome", failure)
	}
}

// setRetrying records whether att's polling is retrying a transient
// failure.
func (s *Service) setRetrying(sess *session, att *attempt, retrying bool) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if _, ok := currentAttemptLocked(sess, att); ok && att.retrying != retrying {
		att.retrying = retrying
		s.bumpLocked(sess)
	}
}

// markVerifying records that att obtained a token and is verifying whose
// it is; false when att is no longer current.
func (s *Service) markVerifying(sess *session, att *attempt) bool {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if _, ok := currentAttemptLocked(sess, att); !ok {
		return false
	}
	att.status, att.retrying = AttemptVerifying, false
	s.bumpLocked(sess)
	return true
}

// publishAuthorized makes sess authorized with tok and the verified user if
// att is still current; otherwise tok is dropped unused.
func (s *Service) publishAuthorized(ctx context.Context, sess *session, att *attempt, tok domain.Token, user domain.User) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if _, ok := currentAttemptLocked(sess, att); !ok {
		return
	}
	now := s.clock.Now()
	att.status, att.retrying = AttemptAuthorized, false
	att.cancel()
	authCtx, cancel := context.WithCancel(sess.ctx)
	sess.phase = &authorizedPhase{
		ctx:          authCtx,
		cancel:       cancel,
		creds:        domain.NewCredentials(now, tok),
		credVer:      1,
		account:      accountOf(user, now),
		authorizedAt: now,
		last:         att,
	}
	sess.gen++
	s.bumpLocked(sess)
	logging.FromContext(ctx, nil).Info("github account connected", "attempt_id", att.id, "login", user.Login)
}

// accountOf is the public account of user, verified at now.
func accountOf(user domain.User, now time.Time) Account {
	return Account{ID: user.ID, Login: user.Login, Name: user.Name, ProfileURL: user.ProfileURL, VerifiedAt: now}
}
