// Package githubauth owns the GitHub authorization of each browser session:
// the sessions, the device-flow attempt a session runs, the credentials it
// obtains, their refresh, and the workers and timers behind them. The API
// layer passes in the session cookie and CSRF header it received and
// converts the results. Credentials live only in this package's memory and
// no method returns them.
package githubauth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"heracles/backend/config"
	domain "heracles/backend/domain/github"
	"heracles/backend/logging"
)

// Errors a caller can receive. The API maps each to a Connect code and a
// GitHubError reason; their messages carry no credential or provider text.
var (
	// ErrIntegrationDisabled means [github] enabled is false.
	ErrIntegrationDisabled = errors.New("the GitHub integration is disabled")
	// ErrInsecureConfiguration means the API's exposure does not satisfy
	// the personal local installation model the integration requires.
	ErrInsecureConfiguration = errors.New("the GitHub integration requires a personal local installation; see the integration's problems")
	// ErrSessionRequired means the request carries no live session cookie.
	ErrSessionRequired = errors.New("a browser session is required")
	// ErrSessionRotated means the cookie was replaced moments ago by a new
	// one (an authorization started in another tab); the browser holds the
	// new cookie and the request should be repeated.
	ErrSessionRotated = errors.New("the browser session was just renewed; repeat the request")
	// ErrCSRFInvalid means the CSRF token is missing or does not match.
	ErrCSRFInvalid = errors.New("the request does not carry this session's CSRF token")
	// ErrSessionLimit means the session table is full of sessions that
	// cannot be evicted (connected or connecting).
	ErrSessionLimit = errors.New("too many browser sessions")
	// ErrAttemptNotFound means the attempt is unknown to this session.
	ErrAttemptNotFound = errors.New("no such authorization attempt in this session")
	// ErrAlreadyAuthorized means a GitHub account is already connected.
	ErrAlreadyAuthorized = errors.New("a GitHub account is already connected; log out first")
	// ErrNotAuthorized means no GitHub account is connected.
	ErrNotAuthorized = errors.New("no GitHub account is connected")
	// ErrReauthorizationRequired means the credentials were lost and a new
	// authorization is needed.
	ErrReauthorizationRequired = errors.New("the GitHub authorization must be renewed")
	// ErrCancelled ends an attempt the user cancelled.
	ErrCancelled = errors.New("the authorization was cancelled")
	// ErrExpired ends an attempt whose code expired.
	ErrExpired = errors.New("the authorization code expired")
	// ErrDenied ends an attempt the user denied on GitHub.
	ErrDenied = errors.New("the authorization was denied on GitHub")
	// ErrProviderConfiguration means GitHub refused the app's
	// configuration: device flow disabled, or client ID rejected.
	ErrProviderConfiguration = errors.New("GitHub refused the app configuration (device flow disabled or client ID rejected)")
	// ErrProviderRejected means GitHub rejected a request for a reason this
	// service does not interpret further.
	ErrProviderRejected = errors.New("GitHub rejected the request")
	// ErrProviderUnavailable means GitHub could not be reached or failed.
	ErrProviderUnavailable = errors.New("GitHub is unreachable or failing")
	// ErrRateLimited is matched by every *RateLimitedError.
	ErrRateLimited = errors.New("GitHub's rate limit was reached")
	// ErrInvalidProviderResponse means GitHub answered outside the protocol.
	ErrInvalidProviderResponse = errors.New("GitHub sent an invalid response")
	// ErrForbidden is a 403 that is not a rate limit: the credentials are
	// fine, the request is not allowed.
	ErrForbidden = errors.New("GitHub refused the request")
	// ErrIdentityMismatch means GitHub reports a different user than the
	// connected one; the credentials were dropped.
	ErrIdentityMismatch = errors.New("the GitHub account does not match the connected one")
)

// errClosed is reported after Shutdown.
var errClosed = fmt.Errorf("%w: the service is shutting down", ErrProviderUnavailable)

// RateLimitedError is a GitHub rate limit with the wait it asks for.
type RateLimitedError struct {
	RetryAfter time.Duration
}

// Error implements error.
func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("GitHub's rate limit was reached; retry after %s", e.RetryAfter)
}

// Is makes a *RateLimitedError match ErrRateLimited.
func (e *RateLimitedError) Is(target error) bool { return target == ErrRateLimited }

// IntegrationState is whether the integration can be used at all.
type IntegrationState int

// Integration states.
const (
	// IntegrationDisabled: [github] enabled is false.
	IntegrationDisabled IntegrationState = iota + 1
	// IntegrationUnavailable: enabled, but the exposure model is not met.
	IntegrationUnavailable
	// IntegrationReady: enabled and usable.
	IntegrationReady
)

// Integration is the integration's state and, when unavailable, why.
type Integration struct {
	State    IntegrationState
	Problems []string
	// AuthorizationsURL is GitHub's page where the user revokes the
	// authorization granted to the GitHub App.
	AuthorizationsURL string
	// InstallationURL is the page where a repository's owner installs the
	// GitHub App; empty when no App slug is configured.
	InstallationURL string
}

// AuthStatus is a session's authorization state.
type AuthStatus int

// Authorization states (the sum type of the session's phase).
const (
	StatusUnauthenticated AuthStatus = iota + 1
	StatusAuthorizing
	StatusAuthorized
	StatusReauthorizationRequired
)

// AttemptStatus is the phase or outcome of a device-flow attempt.
type AttemptStatus int

// Attempt phases (the first three) and outcomes.
const (
	AttemptRequestingCode AttemptStatus = iota + 1
	AttemptAwaitingUser
	AttemptVerifying
	AttemptAuthorized
	AttemptDenied
	AttemptExpired
	AttemptCancelled
	AttemptFailed
)

// Active reports whether the attempt has not ended yet.
func (s AttemptStatus) Active() bool {
	return s == AttemptRequestingCode || s == AttemptAwaitingUser || s == AttemptVerifying
}

// Attempt is the public view of a device-flow attempt: no device code.
type Attempt struct {
	ID              string
	Status          AttemptStatus
	UserCode        string
	VerificationURI string
	ExpiresAt       time.Time
	// Failure is the reason of an AttemptFailed outcome (or the outcome's
	// own error for denied, expired, cancelled).
	Failure error
	// Retrying reports a transient failure the polling is retrying.
	Retrying bool
}

// Account is the public identity of the connected GitHub user.
type Account struct {
	ID         int64
	Login      string
	Name       string
	ProfileURL string
	VerifiedAt time.Time
}

// Snapshot is what a tab sees of its session at one state version.
type Snapshot struct {
	// Epoch identifies this backend process; Version orders the snapshots
	// of one epoch (a global counter that every change increments).
	Epoch   string
	Version uint64
	// Integration is always set; the rest only when it is ready and the
	// request carried, or created, a session.
	Integration Integration
	Status      AuthStatus
	// Account is the connected account, or the last one when a new
	// authorization is required.
	Account *Account
	// Attempt is the active attempt, or the last one that ended.
	Attempt      *Attempt
	AuthorizedAt time.Time
	// ReauthReason is why a new authorization is required.
	ReauthReason error
	// SessionExpiresAt is when the session ends at the latest (its idle
	// timeout may end it earlier).
	SessionExpiresAt time.Time
	// SessionPollInterval and AttemptPollInterval tell the tab how often
	// to re-read the session.
	SessionPollInterval time.Duration
	AttemptPollInterval time.Duration
}

// Opened is a resumed or created session.
type Opened struct {
	Snapshot  Snapshot
	CSRFToken string
	// NewCookie is set when a session was created: the API sends it as the
	// session cookie.
	NewCookie string
	// PreviousEnded reports that the request carried a session cookie the
	// service no longer knows (expired, evicted, or from before a restart).
	PreviousEnded bool
}

// Started is the outcome of StartAuthorization.
type Started struct {
	Snapshot  Snapshot
	Attempt   Attempt
	CSRFToken string
	// NewCookie is set when the attempt was created: the session's id was
	// rotated and the API must send the new cookie.
	NewCookie string
}

// Settings configure the Service. SettingsFrom derives them from config.
type Settings struct {
	State    IntegrationState
	Problems []string
	// InstallationURL is the GitHub App's installation page, from its
	// configured slug.
	InstallationURL string
	// RetryLimit and RetryBackoff bound transient failures during polling
	// and identity verification.
	RetryLimit   int
	RetryBackoff time.Duration
	// RefreshMargin is how early an access token is refreshed;
	// RefreshRetryLimit how many uncertain refreshes are tolerated.
	RefreshMargin     time.Duration
	RefreshRetryLimit int
	// Session limits.
	SessionIdleTimeout time.Duration
	SessionMaxLifetime time.Duration
	MaxSessions        int
	// Poll intervals served to the tabs.
	SessionPollInterval time.Duration
	AttemptPollInterval time.Duration
	// RotationGrace is how long a cookie replaced by a rotation is answered
	// with ErrSessionRotated instead of being treated as unknown: the
	// longest a tab's request sent with the old cookie can still arrive.
	RotationGrace time.Duration
}

// SettingsFrom derives the Service's settings from the configuration: the
// integration is ready only when enabled and config.GitHubExposureProblems
// finds nothing. The rotation grace is one request timeout plus one session
// poll interval.
func SettingsFrom(cfg *config.AppConfig) Settings {
	g := cfg.GitHub
	s := Settings{
		RetryLimit:          g.RetryLimit,
		RetryBackoff:        g.RetryBackoff,
		RefreshMargin:       g.RefreshMargin,
		RefreshRetryLimit:   g.RefreshRetryLimit,
		SessionIdleTimeout:  g.SessionIdleTimeout,
		SessionMaxLifetime:  g.SessionMaxLifetime,
		MaxSessions:         g.MaxSessions,
		SessionPollInterval: g.SessionPollInterval,
		AttemptPollInterval: g.AttemptPollInterval,
		RotationGrace:       g.RequestTimeout + g.SessionPollInterval,
		InstallationURL:     domain.InstallationURL(g.AppSlug),
	}
	switch problems := config.GitHubExposureProblems(cfg); {
	case !g.Enabled:
		s.State = IntegrationDisabled
	case len(problems) > 0:
		s.State, s.Problems = IntegrationUnavailable, problems
	default:
		s.State = IntegrationReady
	}
	return s
}

// Service owns every browser session's GitHub authorization. Service.mu is
// taken before a session's mu, and neither is held across a provider call
// or a wait.
type Service struct {
	settings Settings
	provider domain.Provider
	clock    Clock
	epoch    string
	versions atomic.Uint64
	// changes is signalled at every new state version.
	changes notifier

	// ctx is the root of every session's context and carries the service's
	// logger; Shutdown cancels it.
	ctx    context.Context
	cancel context.CancelFunc
	// wg counts the attempt and refresh workers.
	wg sync.WaitGroup

	mu       sync.Mutex
	sessions map[string]*session
	retired  map[string]retiredCookie
	closed   bool
}

// New builds the Service. provider may be nil when the integration is not
// ready: no method then reaches it. Every worker's context carries logger,
// so the provider's calls log through it too.
func New(settings Settings, provider domain.Provider, clock Clock, logger *slog.Logger) *Service {
	root := logging.IntoContext(context.Background(), logging.WithComponent(logger, "orchestration/githubauth"))
	ctx, cancel := context.WithCancel(root)
	return &Service{
		settings: settings,
		provider: provider,
		clock:    clock,
		epoch:    randomHex(),
		ctx:      ctx,
		cancel:   cancel,
		sessions: map[string]*session{},
		retired:  map[string]retiredCookie{},
		changes:  notifier{ch: make(chan struct{})},
	}
}

// notifier wakes every waiter at each signal: wait returns a channel that
// the next signal closes. Its mutex is a leaf: taken under a session's mu,
// it takes no other lock.
type notifier struct {
	mu sync.Mutex
	ch chan struct{}
}

// signal wakes the current waiters.
func (n *notifier) signal() {
	n.mu.Lock()
	defer n.mu.Unlock()
	close(n.ch)
	n.ch = make(chan struct{})
}

// wait returns the channel the next signal closes.
func (n *notifier) wait() <-chan struct{} {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.ch
}

// Changed returns a channel closed at the next state change of any
// session; a waiter re-reads the state it cares about after each close.
func (s *Service) Changed() <-chan struct{} { return s.changes.wait() }

// Integration reports whether the integration is usable, and why not.
func (s *Service) Integration() Integration {
	return Integration{State: s.settings.State, Problems: append([]string(nil), s.settings.Problems...), AuthorizationsURL: domain.AuthorizationsURL, InstallationURL: s.settings.InstallationURL}
}

// Shutdown ends every session (credentials dropped, workers cancelled) and
// waits, within ctx, for every worker to return. Calls after the first
// return at once.
func (s *Service) Shutdown(ctx context.Context) error {
	ended, first := s.detachSessions()
	if !first {
		return nil
	}
	for _, sess := range ended {
		sess.mu.Lock()
		s.endLocked(sess)
		sess.mu.Unlock()
	}
	s.cancel()
	if !s.waitWorkers(ctx) {
		return fmt.Errorf("github authorization workers did not stop: %w", ctx.Err())
	}
	return nil
}

// detachSessions marks the service closed and empties its tables,
// returning the sessions it held; first is false when it was already
// closed.
func (s *Service) detachSessions() (ended []*session, first bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, false
	}
	s.closed = true
	for _, sess := range s.sessions {
		sess.idleTimer.Stop()
		sess.lifeTimer.Stop()
		ended = append(ended, sess)
	}
	s.sessions = map[string]*session{}
	s.retired = map[string]retiredCookie{}
	return ended, true
}

// waitWorkers waits until no attempt or refresh worker runs, or ctx ends;
// it reports whether the workers stopped.
func (s *Service) waitWorkers(ctx context.Context) bool {
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// readyLocked refuses every session operation unless the integration is
// ready and the service open. The caller holds s.mu.
func (s *Service) readyLocked() error {
	switch {
	case s.settings.State == IntegrationDisabled:
		return ErrIntegrationDisabled
	case s.settings.State != IntegrationReady:
		return ErrInsecureConfiguration
	case s.closed:
		return errClosed
	}
	return nil
}

// baseSnapshot is the session-independent part of every snapshot.
func (s *Service) baseSnapshot() Snapshot {
	return Snapshot{
		Epoch:               s.epoch,
		Integration:         s.Integration(),
		SessionPollInterval: s.settings.SessionPollInterval,
		AttemptPollInterval: s.settings.AttemptPollInterval,
	}
}

// serviceError maps a non-nil provider error to this service's error, which
// carries no provider text.
func serviceError(err error) error {
	var rl *domain.RateLimitError
	var oauth *domain.OAuthError
	switch {
	case errors.As(err, &rl):
		return &RateLimitedError{RetryAfter: rl.RetryAfter}
	case errors.Is(err, domain.ErrDeviceFlowDisabled), errors.Is(err, domain.ErrClientRejected):
		return ErrProviderConfiguration
	case errors.Is(err, domain.ErrAccessDenied):
		return ErrDenied
	case errors.Is(err, domain.ErrExpiredToken):
		return ErrExpired
	case errors.Is(err, domain.ErrForbidden):
		return ErrForbidden
	case errors.Is(err, domain.ErrInvalidResponse):
		return ErrInvalidProviderResponse
	case errors.Is(err, domain.ErrUnavailable):
		return ErrProviderUnavailable
	case errors.As(err, &oauth), errors.Is(err, domain.ErrBadRefreshToken), errors.Is(err, domain.ErrUnauthorized):
		return ErrProviderRejected
	default:
		return ErrProviderUnavailable
	}
}

// randomHex returns 128 random bits in hex (attempt ids, the epoch).
func randomHex() string {
	return hex.EncodeToString(randomBytes(16))
}

// randomBytes returns n bytes of cryptographic randomness. crypto/rand.Read
// never returns an error: it crashes the process instead.
func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}
