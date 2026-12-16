package githubauth_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	domain "heracles/backend/domain/github"
	"heracles/backend/logging"
	"heracles/backend/orchestration/githubauth"
	"heracles/backend/orchestration/githubauth/githubauthtest"
)

// start is the fake clock's initial reading.
var start = time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)

// waitBudget bounds every wait of these tests; it is never slept.
const waitBudget = 10 * time.Second

// fixture is one Service over a fake clock and a scripted provider.
type fixture struct {
	t        *testing.T
	clock    *githubauthtest.Clock
	provider *githubauthtest.Provider
	svc      *githubauth.Service
}

// readySettings are the settings every test starts from.
func readySettings() githubauth.Settings {
	return githubauth.Settings{
		State:               githubauth.IntegrationReady,
		RetryLimit:          2,
		RetryBackoff:        2 * time.Second,
		RefreshMargin:       5 * time.Minute,
		RefreshRetryLimit:   1,
		SessionIdleTimeout:  2 * time.Hour,
		SessionMaxLifetime:  12 * time.Hour,
		MaxSessions:         4,
		SessionPollInterval: 5 * time.Second,
		AttemptPollInterval: 2 * time.Second,
		RotationGrace:       20 * time.Second,
	}
}

func newFixture(t *testing.T, edit ...func(*githubauth.Settings)) *fixture {
	t.Helper()
	settings := readySettings()
	for _, e := range edit {
		e(&settings)
	}
	f := &fixture{t: t, clock: githubauthtest.NewClock(start), provider: githubauthtest.NewProvider()}
	f.svc = githubauth.New(settings, f.provider, f.clock, slog.New(slog.DiscardHandler))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), waitBudget)
		defer cancel()
		if err := f.svc.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
	})
	return f
}

// ctx is a context bounded by the wait budget.
func (f *fixture) ctx() context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), waitBudget)
	f.t.Cleanup(cancel)
	return ctx
}

// browser is one browser profile: the cookie its jar holds and the CSRF
// token its tabs hold.
type browser struct {
	cookie string
	csrf   string
}

func (b *browser) cookies() []string {
	if b.cookie == "" {
		return nil
	}
	return []string{b.cookie}
}

// open calls OpenSession for b and stores what a browser would keep.
func (f *fixture) open(b *browser) githubauth.Opened {
	f.t.Helper()
	o, err := f.svc.OpenSession(b.cookies())
	if err != nil {
		f.t.Fatalf("OpenSession: %v", err)
	}
	if o.NewCookie != "" {
		b.cookie = o.NewCookie
	}
	b.csrf = o.CSRFToken
	return o
}

// newBrowser opens a session in a fresh profile.
func (f *fixture) newBrowser() *browser {
	f.t.Helper()
	b := &browser{}
	f.open(b)
	return b
}

// start starts an authorization for b and stores the rotated cookie and
// token.
func (f *fixture) start(b *browser) githubauth.Started {
	f.t.Helper()
	s, err := f.svc.StartAuthorization(f.ctx(), b.cookies(), b.csrf)
	if err != nil {
		f.t.Fatalf("StartAuthorization: %v", err)
	}
	if s.NewCookie != "" {
		b.cookie = s.NewCookie
	}
	b.csrf = s.CSRFToken
	return s
}

// waitFor waits, without sleeping, until b's session satisfies cond.
func (f *fixture) waitFor(b *browser, what string, cond func(githubauth.Snapshot) bool) githubauth.Snapshot {
	f.t.Helper()
	ctx := f.ctx()
	for {
		changed := f.svc.Changed()
		snap, ok := f.svc.Peek(b.cookie)
		if ok && cond(snap) {
			return snap
		}
		select {
		case <-changed:
		case <-ctx.Done():
			f.t.Fatalf("waiting for %s: last snapshot %+v (live %v)", what, snap, ok)
		}
	}
}

// waitAuthorized waits for b's session to be authorized.
func (f *fixture) waitAuthorized(b *browser) githubauth.Snapshot {
	const st = githubauth.StatusAuthorized
	f.t.Helper()
	return f.waitFor(b, fmt.Sprintf("status %d", st), func(s githubauth.Snapshot) bool { return s.Status == st })
}

// tick advances the clock by d once a worker waits on it.
func (f *fixture) tick(d time.Duration) {
	const n = 1
	f.t.Helper()
	if !f.clock.WaitForWaiters(f.ctx(), n) {
		f.t.Fatalf("fewer than %d workers wait on the clock", n)
	}
	f.clock.Advance(d)
}

// waitCall waits for the provider's next call of method.
func (f *fixture) waitCall(method string) string {
	f.t.Helper()
	arg, ok := f.provider.WaitCall(f.ctx(), method)
	if !ok {
		f.t.Fatalf("no %s call", method)
	}
	return arg
}

// idle waits until every worker returned.
func (f *fixture) idle() {
	f.t.Helper()
	if !f.svc.WaitIdle(f.ctx()) {
		f.t.Fatal("workers still running")
	}
}

// token is a pair that expires like GitHub's default ones.
func token(access, refresh string) domain.Token {
	return domain.Token{AccessToken: access, RefreshToken: refresh, ExpiresIn: 8 * time.Hour, RefreshTokenExpiresIn: 4380 * time.Hour}
}

// authorize runs a complete device flow for b that yields tok.
func (f *fixture) authorize(b *browser, tok domain.Token) githubauth.Snapshot {
	f.t.Helper()
	f.provider.OnPoll(func(context.Context, string) (domain.Token, error) { return tok, nil })
	s := f.start(b)
	if s.Attempt.Status != githubauth.AttemptAwaitingUser {
		f.t.Fatalf("attempt = %+v", s.Attempt)
	}
	f.tick(5 * time.Second)
	return f.waitAuthorized(b)
}

// randomCookie is a well-formed session cookie value no service issued.
func randomCookie(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// assertNoSecrets fails when any value the provider handed out appears in
// the printed form of v.
func assertNoSecrets(t *testing.T, v any, secrets ...string) {
	t.Helper()
	printed := fmt.Sprintf("%+v", v)
	for _, s := range append(secrets, githubauthtest.DeviceCode, githubauthtest.AccessToken, githubauthtest.RefreshToken) {
		if strings.Contains(printed, s) {
			t.Fatalf("%q leaks into %s", s, printed)
		}
	}
}

// TestIntegrationNotReadyCreatesNothing checks integration not ready creates nothing.
func TestIntegrationNotReadyCreatesNothing(t *testing.T) {
	cases := []struct {
		state    githubauth.IntegrationState
		problems []string
		want     error
	}{
		{githubauth.IntegrationDisabled, nil, githubauth.ErrIntegrationDisabled},
		{githubauth.IntegrationUnavailable, []string{"api.address must bind a loopback IP literal"}, githubauth.ErrInsecureConfiguration},
	}
	for _, c := range cases {
		f := newFixture(t, func(s *githubauth.Settings) { s.State, s.Problems = c.state, c.problems })
		o, err := f.svc.OpenSession([]string{randomCookie(t)})
		if err != nil || o.NewCookie != "" || o.CSRFToken != "" || o.Snapshot.Status != 0 || o.Snapshot.Integration.State != c.state {
			t.Fatalf("OpenSession = %+v, %v", o, err)
		}
		if !reflect.DeepEqual(o.Snapshot.Integration.Problems, c.problems) || o.Snapshot.Epoch == "" {
			t.Fatalf("integration = %+v", o.Snapshot.Integration)
		}
		ctx := f.ctx()
		_, startErr := f.svc.StartAuthorization(ctx, nil, "")
		_, _, getErr := f.svc.GetAuthorization(nil, "x")
		_, cancelErr := f.svc.CancelAuthorization(nil, "", "x")
		_, logoutErr := f.svc.Logout(nil, "")
		_, verifyErr := f.svc.VerifyAccount(ctx, nil, "")
		for _, err := range []error{startErr, getErr, cancelErr, logoutErr, verifyErr} {
			if !errors.Is(err, c.want) {
				t.Fatalf("state %d: %v, want %v", c.state, err, c.want)
			}
		}
		if f.provider.Count(githubauthtest.MethodDeviceCode) != 0 || f.svc.SessionCount() != 0 {
			t.Fatal("a session or a GitHub request despite the integration not being ready")
		}
	}
}

// TestSessionsAreCreatedResumedAndIsolated checks sessions are created resumed and isolated.
func TestSessionsAreCreatedResumedAndIsolated(t *testing.T) {
	// Room for every session below: eviction is tested on its own.
	f := newFixture(t, func(s *githubauth.Settings) { s.MaxSessions = 8 })
	a := &browser{}
	oa := f.open(a)
	if oa.NewCookie == "" || oa.CSRFToken == "" || oa.PreviousEnded || oa.Snapshot.Status != githubauth.StatusUnauthenticated || oa.Snapshot.Integration.State != githubauth.IntegrationReady {
		t.Fatalf("first open = %+v", oa)
	}
	if oa.Snapshot.SessionPollInterval != 5*time.Second || oa.Snapshot.AttemptPollInterval != 2*time.Second || !oa.Snapshot.SessionExpiresAt.Equal(start.Add(12*time.Hour)) {
		t.Fatalf("served intervals and expiry = %+v", oa.Snapshot)
	}
	// A second tab of the same profile resumes the same session.
	tab := *a
	if o := f.open(&tab); o.NewCookie != "" || o.CSRFToken != a.csrf || o.PreviousEnded {
		t.Fatalf("second tab = %+v", o)
	}
	// A separate profile is a separate session.
	b := f.newBrowser()
	if b.cookie == a.cookie || b.csrf == a.csrf || f.svc.SessionCount() != 2 {
		t.Fatal("two profiles share a session")
	}
	// A cookie the service never issued, well formed or not, is replaced.
	for _, value := range []string{randomCookie(t), "not-a-session-cookie", ""} {
		forged := &browser{cookie: value}
		o := f.open(forged)
		if o.NewCookie == "" || o.NewCookie == value || o.PreviousEnded != (value != "") {
			t.Fatalf("cookie %q: %+v", value, o)
		}
	}
	// Starting in one profile leaves the other untouched.
	f.start(a)
	if snap, _ := f.svc.Peek(b.cookie); snap.Status != githubauth.StatusUnauthenticated || snap.Attempt != nil {
		t.Fatalf("the other profile changed: %+v", snap)
	}
}

// TestDeviceFlowAuthorizesAndRotatesTheSession checks device flow authorizes and rotates the session.
func TestDeviceFlowAuthorizesAndRotatesTheSession(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	oldCookie, oldCSRF := b.cookie, b.csrf
	polls := 0
	f.provider.OnPoll(func(context.Context, string) (domain.Token, error) {
		polls++
		if polls < 3 {
			return domain.Token{}, domain.ErrAuthorizationPending
		}
		return token(githubauthtest.AccessToken, githubauthtest.RefreshToken), nil
	})
	s := f.start(b)
	if s.NewCookie == "" || s.NewCookie == oldCookie || s.CSRFToken == "" || s.CSRFToken == oldCSRF {
		t.Fatalf("no rotation: %+v", s)
	}
	want := githubauth.Attempt{ID: s.Attempt.ID, Status: githubauth.AttemptAwaitingUser, UserCode: githubauthtest.UserCode, VerificationURI: domain.VerificationURI, ExpiresAt: start.Add(15 * time.Minute)}
	if s.Attempt.ID == "" || !reflect.DeepEqual(s.Attempt, want) || s.Snapshot.Status != githubauth.StatusAuthorizing {
		t.Fatalf("started = %+v", s)
	}
	assertNoSecrets(t, s)
	// A tab's request still carrying the old cookie is told to repeat: it
	// neither creates a session (whose cookie would overwrite the new one)
	// nor reaches the rotated one.
	if _, err := f.svc.OpenSession([]string{oldCookie}); !errors.Is(err, githubauth.ErrSessionRotated) {
		t.Fatalf("old cookie = %v, want ErrSessionRotated", err)
	}
	if _, err := f.svc.StartAuthorization(f.ctx(), []string{oldCookie}, oldCSRF); !errors.Is(err, githubauth.ErrSessionRotated) {
		t.Fatalf("Start with the old cookie = %v", err)
	}
	if _, err := f.svc.Logout(b.cookies(), oldCSRF); !errors.Is(err, githubauth.ErrCSRFInvalid) {
		t.Fatalf("the old CSRF token still works: %v", err)
	}
	for i := 0; i < 3; i++ {
		f.tick(5 * time.Second)
		if code := f.waitCall(githubauthtest.MethodPoll); code != githubauthtest.DeviceCode {
			t.Fatalf("polled with %q", code)
		}
	}
	if used := f.waitCall(githubauthtest.MethodUser); used != githubauthtest.AccessToken {
		t.Fatalf("identity verified with %q", used)
	}
	snap := f.waitAuthorized(b)
	account := githubauth.Account{ID: githubauthtest.UserID, Login: githubauthtest.UserLogin, Name: "The Octocat", ProfileURL: "https://github.com/octocat", VerifiedAt: start.Add(15 * time.Second)}
	if snap.Account == nil || *snap.Account != account || !snap.AuthorizedAt.Equal(start.Add(15*time.Second)) || snap.Attempt.Status != githubauth.AttemptAuthorized {
		t.Fatalf("authorized snapshot = %+v (account %+v)", snap, snap.Account)
	}
	assertNoSecrets(t, snap)
	// Once the grace passed, the old cookie is simply unknown.
	f.clock.Advance(20 * time.Second)
	if o, err := f.svc.OpenSession([]string{oldCookie}); err != nil || o.NewCookie == "" || !o.PreviousEnded {
		t.Fatalf("old cookie after the grace = %+v, %v", o, err)
	}
	if f.provider.Count(githubauthtest.MethodDeviceCode) != 1 {
		t.Fatalf("%d device codes requested", f.provider.Count(githubauthtest.MethodDeviceCode))
	}
}

// TestConcurrentStartsShareOneAttempt checks concurrent starts share one attempt.
func TestConcurrentStartsShareOneAttempt(t *testing.T) {
	f := newFixture(t)
	release := make(chan struct{})
	f.provider.OnDeviceCode(func(ctx context.Context) (domain.DeviceAuthorization, error) {
		select {
		case <-release:
			return githubauthtest.DefaultDeviceAuthorization(), nil
		case <-ctx.Done():
			return domain.DeviceAuthorization{}, ctx.Err()
		}
	})
	b := f.newBrowser()
	const tabs = 8
	type result struct {
		s   githubauth.Started
		err error
	}
	results := make(chan result, tabs)
	var wg sync.WaitGroup
	for i := 0; i < tabs; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := f.svc.StartAuthorization(f.ctx(), []string{b.cookie}, b.csrf)
			results <- result{s, err}
		}()
	}
	f.waitCall(githubauthtest.MethodDeviceCode)
	close(release)
	wg.Wait()
	close(results)
	var winner githubauth.Started
	winners := 0
	for r := range results {
		switch {
		case r.err == nil && r.s.NewCookie != "":
			winners++
			winner = r.s
		case errors.Is(r.err, githubauth.ErrSessionRotated):
		default:
			t.Fatalf("concurrent Start = %+v, %v", r.s, r.err)
		}
	}
	if winners != 1 || f.provider.Count(githubauthtest.MethodDeviceCode) != 1 {
		t.Fatalf("%d attempts created, %d device codes requested", winners, f.provider.Count(githubauthtest.MethodDeviceCode))
	}
	// Repeated with the new cookie, a losing tab joins the same attempt
	// without another device code; joining rotates the session again, so
	// the authorization lands on an id only the joining browser received.
	again, err := f.svc.StartAuthorization(f.ctx(), []string{winner.NewCookie}, winner.CSRFToken)
	if err != nil || again.Attempt.ID != winner.Attempt.ID || again.NewCookie == "" || again.NewCookie == winner.NewCookie || again.CSRFToken == winner.CSRFToken {
		t.Fatalf("repeated Start = %+v, %v", again, err)
	}
	if again.Attempt.UserCode != githubauthtest.UserCode {
		t.Fatalf("the joining Start got no code: %+v", again.Attempt)
	}
	if f.provider.Count(githubauthtest.MethodDeviceCode) != 1 {
		t.Fatal("the repeated Start requested another device code")
	}
}

// TestStartWaiterCancellationLeavesTheAttemptRunning checks start waiter cancellation leaves the attempt running.
func TestStartWaiterCancellationLeavesTheAttemptRunning(t *testing.T) {
	f := newFixture(t)
	release := make(chan struct{})
	f.provider.OnDeviceCode(func(context.Context) (domain.DeviceAuthorization, error) {
		<-release
		return githubauthtest.DefaultDeviceAuthorization(), nil
	})
	b := f.newBrowser()
	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		s   githubauth.Started
		err error
	}
	done := make(chan result, 1)
	go func() {
		s, err := f.svc.StartAuthorization(ctx, b.cookies(), b.csrf)
		done <- result{s, err}
	}()
	f.waitCall(githubauthtest.MethodDeviceCode)
	cancel()
	r := <-done
	if !errors.Is(r.err, context.Canceled) || r.s.NewCookie == "" || r.s.CSRFToken == "" {
		t.Fatalf("cancelled waiter = %+v, %v", r.s, r.err)
	}
	b.cookie, b.csrf = r.s.NewCookie, r.s.CSRFToken
	if snap, _ := f.svc.Peek(b.cookie); snap.Attempt == nil || snap.Attempt.Status != githubauth.AttemptRequestingCode {
		t.Fatalf("attempt after the waiter left = %+v", snap.Attempt)
	}
	close(release)
	f.waitFor(b, "code", func(s githubauth.Snapshot) bool {
		return s.Attempt != nil && s.Attempt.Status == githubauth.AttemptAwaitingUser
	})
}

// TestOperationsRequireSessionAndCSRF checks operations require session and CSRF.
func TestOperationsRequireSessionAndCSRF(t *testing.T) {
	f := newFixture(t)
	ctx := f.ctx()
	if _, err := f.svc.StartAuthorization(ctx, nil, "x"); !errors.Is(err, githubauth.ErrSessionRequired) {
		t.Fatalf("Start without a cookie = %v", err)
	}
	if _, _, err := f.svc.GetAuthorization([]string{randomCookie(t)}, "x"); !errors.Is(err, githubauth.ErrSessionRequired) {
		t.Fatalf("Get with an unknown cookie = %v", err)
	}
	b := f.newBrowser()
	other := f.newBrowser()
	for name, csrf := range map[string]string{"missing": "", "wrong": "nope", "other session": other.csrf} {
		_, startErr := f.svc.StartAuthorization(ctx, b.cookies(), csrf)
		_, cancelErr := f.svc.CancelAuthorization(b.cookies(), csrf, "x")
		_, logoutErr := f.svc.Logout(b.cookies(), csrf)
		_, verifyErr := f.svc.VerifyAccount(ctx, b.cookies(), csrf)
		for _, err := range []error{startErr, cancelErr, logoutErr, verifyErr} {
			if !errors.Is(err, githubauth.ErrCSRFInvalid) {
				t.Fatalf("%s CSRF token: %v", name, err)
			}
		}
	}
	if f.provider.Count(githubauthtest.MethodDeviceCode) != 0 {
		t.Fatal("a refused request reached GitHub")
	}
	if _, _, err := f.svc.GetAuthorization(b.cookies(), "unknown"); !errors.Is(err, githubauth.ErrAttemptNotFound) {
		t.Fatalf("unknown attempt = %v", err)
	}
	f.authorize(b, token(githubauthtest.AccessToken, githubauthtest.RefreshToken))
	if _, err := f.svc.StartAuthorization(ctx, b.cookies(), b.csrf); !errors.Is(err, githubauth.ErrAlreadyAuthorized) {
		t.Fatalf("Start when connected = %v", err)
	}
}

// TestGetAuthorizationOnlyFindsTheSessionsOwnAttempt checks get authorization only finds the sessions own attempt.
func TestGetAuthorizationOnlyFindsTheSessionsOwnAttempt(t *testing.T) {
	f := newFixture(t)
	a, b := f.newBrowser(), f.newBrowser()
	sa := f.start(a)
	att, snap, err := f.svc.GetAuthorization(a.cookies(), sa.Attempt.ID)
	if err != nil || att.ID != sa.Attempt.ID || att.Status != sa.Attempt.Status || snap.Status != githubauth.StatusAuthorizing {
		t.Fatalf("own attempt = %+v %+v, %v", att, snap, err)
	}
	if att.UserCode != "" || att.VerificationURI != "" || snap.Attempt.UserCode != "" {
		t.Fatalf("the user code travels outside StartAuthorization: %+v / %+v", att, snap.Attempt)
	}
	if _, _, err := f.svc.GetAuthorization(b.cookies(), sa.Attempt.ID); !errors.Is(err, githubauth.ErrAttemptNotFound) {
		t.Fatalf("another session's attempt = %v", err)
	}
	if _, err := f.svc.CancelAuthorization(b.cookies(), b.csrf, sa.Attempt.ID); !errors.Is(err, githubauth.ErrAttemptNotFound) {
		t.Fatalf("cancelling another session's attempt = %v", err)
	}
}

// TestCancelledAttemptDiscardsTheLateResponse checks cancelled attempt discards the late response.
func TestCancelledAttemptDiscardsTheLateResponse(t *testing.T) {
	f := newFixture(t)
	release := make(chan struct{})
	f.provider.OnPoll(func(context.Context, string) (domain.Token, error) {
		// GitHub answers after the cancellation, ignoring it.
		<-release
		return token(githubauthtest.AccessToken, githubauthtest.RefreshToken), nil
	})
	b := f.newBrowser()
	s := f.start(b)
	f.tick(5 * time.Second)
	f.waitCall(githubauthtest.MethodPoll)
	snap, err := f.svc.CancelAuthorization(b.cookies(), b.csrf, s.Attempt.ID)
	if err != nil || snap.Status != githubauth.StatusUnauthenticated || snap.Attempt.Status != githubauth.AttemptCancelled || !errors.Is(snap.Attempt.Failure, githubauth.ErrCancelled) {
		t.Fatalf("cancel = %+v, %v", snap, err)
	}
	cancelled := snap.Version
	close(release)
	f.idle()
	after, _ := f.svc.Peek(b.cookie)
	if after.Status != githubauth.StatusUnauthenticated || after.Version != cancelled || f.provider.Count(githubauthtest.MethodUser) != 0 {
		t.Fatalf("the late token was used: %+v, %d identity checks", after, f.provider.Count(githubauthtest.MethodUser))
	}
	// Cancelling again succeeds and changes nothing.
	if again, err := f.svc.CancelAuthorization(b.cookies(), b.csrf, s.Attempt.ID); err != nil || again.Version != cancelled {
		t.Fatalf("second cancel = %+v, %v", again, err)
	}
}

// TestPollingOutcomes checks polling outcomes.
func TestPollingOutcomes(t *testing.T) {
	cases := map[string]struct {
		poll    error
		status  githubauth.AttemptStatus
		failure error
	}{
		"denied":          {domain.ErrAccessDenied, githubauth.AttemptDenied, githubauth.ErrDenied},
		"expired":         {domain.ErrExpiredToken, githubauth.AttemptExpired, githubauth.ErrExpired},
		"flow disabled":   {domain.ErrDeviceFlowDisabled, githubauth.AttemptFailed, githubauth.ErrProviderConfiguration},
		"client rejected": {domain.ErrClientRejected, githubauth.AttemptFailed, githubauth.ErrProviderConfiguration},
		"bad device code": {&domain.OAuthError{Code: "incorrect_device_code"}, githubauth.AttemptFailed, githubauth.ErrProviderRejected},
		"malformed":       {fmt.Errorf("%w: token response is not JSON", domain.ErrInvalidResponse), githubauth.AttemptFailed, githubauth.ErrInvalidProviderResponse},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.provider.OnPoll(func(context.Context, string) (domain.Token, error) { return domain.Token{}, c.poll })
			b := f.newBrowser()
			f.start(b)
			f.tick(5 * time.Second)
			snap := f.waitFor(b, "outcome", func(s githubauth.Snapshot) bool { return !s.Attempt.Status.Active() })
			if snap.Status != githubauth.StatusUnauthenticated || snap.Attempt.Status != c.status || !errors.Is(snap.Attempt.Failure, c.failure) {
				t.Fatalf("outcome = %+v (attempt %+v)", snap, snap.Attempt)
			}
			f.idle()
			if f.provider.Count(githubauthtest.MethodPoll) != 1 || f.provider.Count(githubauthtest.MethodUser) != 0 {
				t.Fatal("polling went on after a definitive answer")
			}
		})
	}
}

// TestPollingHonoursSlowDownAndRateLimits checks polling honours slow down and rate limits.
func TestPollingHonoursSlowDownAndRateLimits(t *testing.T) {
	f := newFixture(t)
	answers := []error{&domain.SlowDownError{}, &domain.SlowDownError{Interval: 30 * time.Second}, &domain.RateLimitError{RetryAfter: time.Minute}}
	f.provider.OnPoll(func(context.Context, string) (domain.Token, error) {
		if len(answers) == 0 {
			return domain.Token{}, domain.ErrAuthorizationPending
		}
		err := answers[0]
		answers = answers[1:]
		return domain.Token{}, err
	})
	b := f.newBrowser()
	f.start(b)
	expectPollAfter := func(wait time.Duration, polls int) {
		t.Helper()
		if !f.clock.WaitForWaiters(f.ctx(), 1) {
			t.Fatal("the worker is not waiting")
		}
		f.clock.Advance(wait - time.Second)
		if f.provider.Count(githubauthtest.MethodPoll) != polls-1 {
			t.Fatalf("polled %d times before the %s wait ended", f.provider.Count(githubauthtest.MethodPoll), wait)
		}
		f.clock.Advance(time.Second)
		f.waitCall(githubauthtest.MethodPoll)
	}
	expectPollAfter(5*time.Second, 1)  // slow_down without an interval: 5s + 5s
	expectPollAfter(10*time.Second, 2) // slow_down naming 30s
	expectPollAfter(30*time.Second, 3) // rate limited for a minute
	snap := f.waitFor(b, "retrying", func(s githubauth.Snapshot) bool { return s.Attempt.Retrying })
	if snap.Attempt.Status != githubauth.AttemptAwaitingUser {
		t.Fatalf("attempt while rate limited = %+v", snap.Attempt)
	}
	expectPollAfter(time.Minute, 4) // pending again: back to the 30s interval
	f.waitFor(b, "not retrying", func(s githubauth.Snapshot) bool { return !s.Attempt.Retrying })
	expectPollAfter(30*time.Second, 5)
}

// TestSlowDownEndsTheRetrying checks slow down ends the retrying.
func TestSlowDownEndsTheRetrying(t *testing.T) {
	f := newFixture(t)
	answers := []error{fmt.Errorf("%w: connection failed", domain.ErrUnavailable), &domain.SlowDownError{}}
	f.provider.OnPoll(func(context.Context, string) (domain.Token, error) {
		if len(answers) == 0 {
			return domain.Token{}, domain.ErrAuthorizationPending
		}
		err := answers[0]
		answers = answers[1:]
		return domain.Token{}, err
	})
	b := f.newBrowser()
	f.start(b)
	f.tick(5 * time.Second)
	f.waitFor(b, "retrying", func(s githubauth.Snapshot) bool { return s.Attempt.Retrying })
	f.tick(5 * time.Second)
	f.waitCall(githubauthtest.MethodPoll)
	f.waitCall(githubauthtest.MethodPoll)
	// The worker waits for its next poll only once it recorded the answer.
	if !f.clock.WaitForWaiters(f.ctx(), 1) {
		t.Fatal("the worker is not waiting for the next poll")
	}
	if snap, _ := f.svc.Peek(b.cookie); snap.Attempt.Retrying || snap.Attempt.Status != githubauth.AttemptAwaitingUser {
		t.Fatalf("a slow_down answered, but the attempt still reports a retry: %+v", snap.Attempt)
	}
}

// TestPollingGivesUpAfterTheRetryLimit checks polling gives up after the retry limit.
func TestPollingGivesUpAfterTheRetryLimit(t *testing.T) {
	f := newFixture(t)
	f.provider.OnPoll(func(context.Context, string) (domain.Token, error) {
		return domain.Token{}, fmt.Errorf("%w: connection failed", domain.ErrUnavailable)
	})
	b := f.newBrowser()
	f.start(b)
	for i := 0; i < 3; i++ {
		f.tick(5 * time.Second)
		f.waitCall(githubauthtest.MethodPoll)
		if i == 0 {
			f.waitFor(b, "retrying", func(s githubauth.Snapshot) bool { return s.Attempt.Retrying })
		}
	}
	snap := f.waitFor(b, "failure", func(s githubauth.Snapshot) bool { return !s.Attempt.Status.Active() })
	if snap.Attempt.Status != githubauth.AttemptFailed || !errors.Is(snap.Attempt.Failure, githubauth.ErrProviderUnavailable) || snap.Attempt.Retrying {
		t.Fatalf("after the retry limit = %+v", snap.Attempt)
	}
}

// TestCodeExpiryEndsPolling checks code expiry ends polling.
func TestCodeExpiryEndsPolling(t *testing.T) {
	f := newFixture(t)
	f.provider.OnDeviceCode(func(context.Context) (domain.DeviceAuthorization, error) {
		da := githubauthtest.DefaultDeviceAuthorization()
		da.ExpiresIn = 12 * time.Second
		return da, nil
	})
	b := f.newBrowser()
	f.start(b)
	f.tick(5 * time.Second)
	f.waitCall(githubauthtest.MethodPoll)
	f.tick(5 * time.Second)
	f.waitCall(githubauthtest.MethodPoll)
	// Two seconds remain, less than the interval: no third poll, expiry.
	f.tick(2 * time.Second)
	snap := f.waitFor(b, "expiry", func(s githubauth.Snapshot) bool { return !s.Attempt.Status.Active() })
	if snap.Attempt.Status != githubauth.AttemptExpired || !errors.Is(snap.Attempt.Failure, githubauth.ErrExpired) || f.provider.Count(githubauthtest.MethodPoll) != 2 {
		t.Fatalf("expiry = %+v after %d polls", snap.Attempt, f.provider.Count(githubauthtest.MethodPoll))
	}
}

// TestDeviceCodeFailuresEndTheAttemptWithoutRetry checks device code failures end the attempt without retry.
func TestDeviceCodeFailuresEndTheAttemptWithoutRetry(t *testing.T) {
	cases := map[string]struct {
		err  error
		want error
	}{
		"flow disabled": {domain.ErrDeviceFlowDisabled, githubauth.ErrProviderConfiguration},
		"unavailable":   {fmt.Errorf("%w: request timed out", domain.ErrUnavailable), githubauth.ErrProviderUnavailable},
		"rate limited":  {&domain.RateLimitError{RetryAfter: 90 * time.Second}, githubauth.ErrRateLimited},
		"malformed":     {fmt.Errorf("%w: x", domain.ErrInvalidResponse), githubauth.ErrInvalidProviderResponse},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.provider.OnDeviceCode(func(context.Context) (domain.DeviceAuthorization, error) { return domain.DeviceAuthorization{}, c.err })
			b := f.newBrowser()
			s := f.start(b)
			if s.NewCookie == "" || s.Attempt.Status != githubauth.AttemptFailed || !errors.Is(s.Attempt.Failure, c.want) || s.Snapshot.Status != githubauth.StatusUnauthenticated {
				t.Fatalf("Start = %+v", s)
			}
			var rl *githubauth.RateLimitedError
			if errors.As(s.Attempt.Failure, &rl) && rl.RetryAfter != 90*time.Second {
				t.Fatalf("retry after = %s", rl.RetryAfter)
			}
			f.idle()
			if f.provider.Count(githubauthtest.MethodDeviceCode) != 1 || f.provider.Count(githubauthtest.MethodPoll) != 0 {
				t.Fatal("the device code request was retried or polled")
			}
			// A new attempt can start right away.
			f.provider.OnDeviceCode(func(context.Context) (domain.DeviceAuthorization, error) {
				return githubauthtest.DefaultDeviceAuthorization(), nil
			})
			if again := f.start(b); again.Attempt.Status != githubauth.AttemptAwaitingUser || again.Attempt.ID == s.Attempt.ID {
				t.Fatalf("new attempt = %+v", again.Attempt)
			}
		})
	}
}

// TestIdentityVerificationRetriesTransientFailures checks identity verification retries transient failures.
func TestIdentityVerificationRetriesTransientFailures(t *testing.T) {
	f := newFixture(t)
	answers := []error{fmt.Errorf("%w: connection failed", domain.ErrUnavailable), &domain.RateLimitError{RetryAfter: 3 * time.Second}}
	f.provider.OnUser(func(context.Context, string) (domain.User, error) {
		if len(answers) == 0 {
			return githubauthtest.DefaultUser(), nil
		}
		err := answers[0]
		answers = answers[1:]
		return domain.User{}, err
	})
	f.provider.OnPoll(func(context.Context, string) (domain.Token, error) {
		return token(githubauthtest.AccessToken, githubauthtest.RefreshToken), nil
	})
	b := f.newBrowser()
	f.start(b)
	f.tick(5 * time.Second)
	f.waitCall(githubauthtest.MethodUser)
	if snap := f.waitFor(b, "verifying", func(s githubauth.Snapshot) bool { return s.Attempt.Status == githubauth.AttemptVerifying }); snap.Status != githubauth.StatusAuthorizing {
		t.Fatalf("verifying = %+v", snap)
	}
	f.tick(2 * time.Second) // the configured back-off
	f.waitCall(githubauthtest.MethodUser)
	f.tick(3 * time.Second) // the rate limit's wait, longer than the back-off
	f.waitCall(githubauthtest.MethodUser)
	f.waitAuthorized(b)
}

// TestIdentityVerificationNeverWaitsPastTheAttempt checks identity verification never waits past the attempt.
func TestIdentityVerificationNeverWaitsPastTheAttempt(t *testing.T) {
	f := newFixture(t)
	f.provider.OnPoll(func(context.Context, string) (domain.Token, error) {
		return token(githubauthtest.AccessToken, githubauthtest.RefreshToken), nil
	})
	// The code expires 15 minutes after it was issued; GitHub asks for 20.
	f.provider.OnUser(func(context.Context, string) (domain.User, error) {
		return domain.User{}, &domain.RateLimitError{RetryAfter: 20 * time.Minute}
	})
	b := f.newBrowser()
	f.start(b)
	f.tick(5 * time.Second)
	snap := f.waitFor(b, "failure", func(s githubauth.Snapshot) bool { return !s.Attempt.Status.Active() })
	var rl *githubauth.RateLimitedError
	if snap.Status != githubauth.StatusUnauthenticated || snap.Attempt.Status != githubauth.AttemptFailed || !errors.As(snap.Attempt.Failure, &rl) || rl.RetryAfter != 20*time.Minute {
		t.Fatalf("outcome = %+v", snap.Attempt)
	}
	f.idle()
	if f.provider.Count(githubauthtest.MethodUser) != 1 || f.clock.Waiters() != 0 {
		t.Fatalf("%d identity checks, %d waits on the clock, want one check and no wait", f.provider.Count(githubauthtest.MethodUser), f.clock.Waiters())
	}
}

// TestIdentityVerificationFailures checks identity verification failures.
func TestIdentityVerificationFailures(t *testing.T) {
	cases := map[string]struct {
		err  error
		want error
	}{
		"token rejected": {domain.ErrUnauthorized, githubauth.ErrProviderRejected},
		"malformed":      {fmt.Errorf("%w: x", domain.ErrInvalidResponse), githubauth.ErrInvalidProviderResponse},
		"forbidden":      {domain.ErrForbidden, githubauth.ErrForbidden},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.provider.OnPoll(func(context.Context, string) (domain.Token, error) {
				return token(githubauthtest.AccessToken, githubauthtest.RefreshToken), nil
			})
			f.provider.OnUser(func(context.Context, string) (domain.User, error) { return domain.User{}, c.err })
			b := f.newBrowser()
			f.start(b)
			f.tick(5 * time.Second)
			snap := f.waitFor(b, "failure", func(s githubauth.Snapshot) bool { return !s.Attempt.Status.Active() })
			if snap.Status != githubauth.StatusUnauthenticated || snap.Attempt.Status != githubauth.AttemptFailed || !errors.Is(snap.Attempt.Failure, c.want) {
				t.Fatalf("outcome = %+v", snap.Attempt)
			}
		})
	}
}

// TestLogoutDuringPollingStopsTheWorker checks logout during polling stops the worker.
func TestLogoutDuringPollingStopsTheWorker(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	f.start(b)
	f.tick(5 * time.Second)
	f.waitCall(githubauthtest.MethodPoll)
	if !f.clock.WaitForWaiters(f.ctx(), 1) {
		t.Fatal("the worker is not waiting for the next poll")
	}
	snap, err := f.svc.Logout(b.cookies(), b.csrf)
	if err != nil || snap.Status != githubauth.StatusUnauthenticated || snap.Attempt.Status != githubauth.AttemptCancelled {
		t.Fatalf("logout = %+v, %v", snap, err)
	}
	f.idle()
	if f.clock.Waiters() != 0 || f.provider.Count(githubauthtest.MethodPoll) != 1 {
		t.Fatalf("polling continued after logout: %d waiters, %d polls", f.clock.Waiters(), f.provider.Count(githubauthtest.MethodPoll))
	}
}

// TestLogoutDuringIdentityVerificationDiscardsTheResult checks logout during identity verification discards the result.
func TestLogoutDuringIdentityVerificationDiscardsTheResult(t *testing.T) {
	f := newFixture(t)
	release := make(chan struct{})
	f.provider.OnPoll(func(context.Context, string) (domain.Token, error) {
		return token(githubauthtest.AccessToken, githubauthtest.RefreshToken), nil
	})
	f.provider.OnUser(func(context.Context, string) (domain.User, error) {
		<-release
		return githubauthtest.DefaultUser(), nil
	})
	b := f.newBrowser()
	f.start(b)
	f.tick(5 * time.Second)
	f.waitCall(githubauthtest.MethodUser)
	snap, err := f.svc.Logout(b.cookies(), b.csrf)
	if err != nil || snap.Status != githubauth.StatusUnauthenticated {
		t.Fatalf("logout = %+v, %v", snap, err)
	}
	close(release)
	f.idle()
	if after, _ := f.svc.Peek(b.cookie); after.Status != githubauth.StatusUnauthenticated || after.Version != snap.Version || after.Account != nil {
		t.Fatalf("a late identity restored the authorization: %+v", after)
	}
}

// TestNewLoginWhileAnOldAttemptFinishes checks new login while an old attempt finishes.
func TestNewLoginWhileAnOldAttemptFinishes(t *testing.T) {
	f := newFixture(t)
	codes := []string{"device-A", "device-B"}
	f.provider.OnDeviceCode(func(context.Context) (domain.DeviceAuthorization, error) {
		da := githubauthtest.DefaultDeviceAuthorization()
		da.DeviceCode, codes = codes[0], codes[1:]
		return da, nil
	})
	releaseA := make(chan struct{})
	f.provider.OnPoll(func(_ context.Context, code string) (domain.Token, error) {
		if code == "device-A" {
			<-releaseA
			return token("ghu_A", "ghr_A"), nil
		}
		return token("ghu_B", "ghr_B"), nil
	})
	b := f.newBrowser()
	first := f.start(b)
	f.tick(5 * time.Second)
	if f.waitCall(githubauthtest.MethodPoll) != "device-A" {
		t.Fatal("the first attempt polled with another code")
	}
	if _, err := f.svc.CancelAuthorization(b.cookies(), b.csrf, first.Attempt.ID); err != nil {
		t.Fatal(err)
	}
	second := f.start(b)
	if second.Attempt.ID == first.Attempt.ID || second.NewCookie == "" {
		t.Fatalf("second attempt = %+v", second)
	}
	f.tick(5 * time.Second)
	if f.waitCall(githubauthtest.MethodPoll) != "device-B" {
		t.Fatal("the second attempt polled with another code")
	}
	if used := f.waitCall(githubauthtest.MethodUser); used != "ghu_B" {
		t.Fatalf("identity verified with %q", used)
	}
	snap := f.waitAuthorized(b)
	close(releaseA)
	f.idle()
	after, _ := f.svc.Peek(b.cookie)
	if after.Attempt.ID != second.Attempt.ID || after.Version != snap.Version || f.provider.Count(githubauthtest.MethodUser) != 1 {
		t.Fatalf("the old attempt's late token changed the session: %+v", after)
	}
}

// TestVersionsAreMonotonicAndEpochIsPerProcess checks versions are monotonic and epoch is per process.
func TestVersionsAreMonotonicAndEpochIsPerProcess(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	opened, _ := f.svc.Peek(b.cookie)
	started := f.start(b).Snapshot
	logout, err := f.svc.Logout(b.cookies(), b.csrf)
	if err != nil {
		t.Fatal(err)
	}
	if opened.Version >= started.Version || started.Version >= logout.Version {
		t.Fatalf("versions %d, %d, %d are not increasing", opened.Version, started.Version, logout.Version)
	}
	if opened.Epoch == "" || opened.Epoch != logout.Epoch {
		t.Fatal("the epoch changed within a process")
	}
	other := newFixture(t)
	if o := other.open(&browser{}); o.Snapshot.Epoch == opened.Epoch {
		t.Fatal("two processes share an epoch")
	}
	// A logout with nothing connected changes nothing.
	again, err := f.svc.Logout(b.cookies(), b.csrf)
	if err != nil || again.Version != logout.Version {
		t.Fatalf("idempotent logout = %+v, %v", again, err)
	}
}

// TestRotationForgetsCookiesPastTheGrace checks that rotating a session
// drops the retired cookies whose grace has passed, so repeated joins keep
// the table bounded.
func TestRotationForgetsCookiesPastTheGrace(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	for range 3 {
		f.start(b)
	}
	if n := f.svc.RetiredCount(); n != 3 {
		t.Fatalf("retired after three rotations = %d, want 3", n)
	}
	f.clock.Advance(21 * time.Second)
	f.start(b)
	if n := f.svc.RetiredCount(); n != 1 {
		t.Fatalf("retired after the grace = %d, want only the latest", n)
	}
}

// TestLogoutWhileTheDeviceCodeIsRequestedDiscardsIt checks that a device
// code GitHub returns after the user logged out is never published or
// polled.
func TestLogoutWhileTheDeviceCodeIsRequestedDiscardsIt(t *testing.T) {
	f := newFixture(t)
	release := make(chan struct{})
	f.provider.OnDeviceCode(func(context.Context) (domain.DeviceAuthorization, error) {
		<-release
		return githubauthtest.DefaultDeviceAuthorization(), nil
	})
	b := f.newBrowser()
	ctx, cancel := context.WithCancel(f.ctx())
	done := make(chan githubauth.Started, 1)
	go func() {
		s, _ := f.svc.StartAuthorization(ctx, b.cookies(), b.csrf)
		done <- s
	}()
	f.waitCall(githubauthtest.MethodDeviceCode)
	cancel()
	s := <-done
	b.cookie, b.csrf = s.NewCookie, s.CSRFToken
	snap, err := f.svc.Logout(b.cookies(), b.csrf)
	if err != nil || snap.Attempt == nil || snap.Attempt.Status != githubauth.AttemptCancelled {
		t.Fatalf("logout = %+v, %v", snap, err)
	}
	close(release)
	f.idle()
	after, _ := f.svc.Peek(b.cookie)
	if after.Version != snap.Version || after.Attempt.Status != githubauth.AttemptCancelled || f.provider.Count(githubauthtest.MethodPoll) != 0 {
		t.Fatalf("the late device code changed the session: %+v, %d polls", after.Attempt, f.provider.Count(githubauthtest.MethodPoll))
	}
}

// TestShutdownReportsWorkersThatOutliveItsContext checks that Shutdown
// returns ctx's error when a worker ignores its cancellation.
func TestShutdownReportsWorkersThatOutliveItsContext(t *testing.T) {
	f := newFixture(t)
	release := make(chan struct{})
	f.provider.OnDeviceCode(func(context.Context) (domain.DeviceAuthorization, error) {
		<-release
		return githubauthtest.DefaultDeviceAuthorization(), nil
	})
	b := f.newBrowser()
	started := make(chan error, 1)
	go func() {
		_, err := f.svc.StartAuthorization(f.ctx(), b.cookies(), b.csrf)
		started <- err
	}()
	f.waitCall(githubauthtest.MethodDeviceCode)
	expired, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.svc.Shutdown(expired); !errors.Is(err, context.Canceled) {
		t.Fatalf("Shutdown with a stuck worker = %v, want context.Canceled", err)
	}
	if err := <-started; err != nil {
		t.Fatalf("the waiting Start was not released by the shutdown: %v", err)
	}
	close(release)
	f.idle()
}

// TestProviderCallsCarryTheServiceLoggerAndNoSecretIsLogged checks that the
// provider's ctx carries the service's component logger, and that a full
// device flow logs no device code, user code or token.
func TestProviderCallsCarryTheServiceLoggerAndNoSecretIsLogged(t *testing.T) {
	var buf syncBuffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.Level(-8)}))
	clock := githubauthtest.NewClock(start)
	provider := githubauthtest.NewProvider()
	svc := githubauth.New(readySettings(), provider, clock, logger)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), waitBudget)
		defer cancel()
		if err := svc.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
	})
	f := &fixture{t: t, clock: clock, provider: provider, svc: svc}
	provider.OnDeviceCode(func(ctx context.Context) (domain.DeviceAuthorization, error) {
		logging.FromContext(ctx, nil).Info("provider probe")
		return githubauthtest.DefaultDeviceAuthorization(), nil
	})
	b := f.newBrowser()
	f.authorize(b, token(githubauthtest.AccessToken, githubauthtest.RefreshToken))
	f.idle()
	out := buf.String()
	if !strings.Contains(out, "msg=\"provider probe\" component=orchestration/githubauth") {
		t.Fatalf("the provider's ctx carries no service logger:\n%s", out)
	}
	if !strings.Contains(out, "github account connected") {
		t.Fatalf("the connection was not logged:\n%s", out)
	}
	for _, secret := range []string{githubauthtest.DeviceCode, githubauthtest.UserCode, githubauthtest.AccessToken, githubauthtest.RefreshToken, b.cookie, b.csrf} {
		if strings.Contains(out, secret) {
			t.Fatalf("%q leaks into the log:\n%s", secret, out)
		}
	}
}

// syncBuffer is a bytes.Buffer safe for the service's concurrent writers.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write implements io.Writer.
func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String returns what was written so far.
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestServiceErrorMapsEveryProviderError checks the provider-to-service
// error mapping, which never passes provider text through.
func TestServiceErrorMapsEveryProviderError(t *testing.T) {
	cases := map[string]struct {
		in   error
		want error
	}{
		"rate limit":        {&domain.RateLimitError{RetryAfter: time.Minute}, githubauth.ErrRateLimited},
		"flow disabled":     {domain.ErrDeviceFlowDisabled, githubauth.ErrProviderConfiguration},
		"client rejected":   {domain.ErrClientRejected, githubauth.ErrProviderConfiguration},
		"access denied":     {domain.ErrAccessDenied, githubauth.ErrDenied},
		"expired code":      {domain.ErrExpiredToken, githubauth.ErrExpired},
		"forbidden":         {domain.ErrForbidden, githubauth.ErrForbidden},
		"invalid response":  {fmt.Errorf("%w: secret-body", domain.ErrInvalidResponse), githubauth.ErrInvalidProviderResponse},
		"unavailable":       {fmt.Errorf("%w: secret-body", domain.ErrUnavailable), githubauth.ErrProviderUnavailable},
		"oauth error":       {&domain.OAuthError{Code: "incorrect_client_credentials"}, githubauth.ErrProviderRejected},
		"bad refresh token": {domain.ErrBadRefreshToken, githubauth.ErrProviderRejected},
		"unauthorized":      {domain.ErrUnauthorized, githubauth.ErrProviderRejected},
		"unknown":           {errors.New("secret-body"), githubauth.ErrProviderUnavailable},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := githubauth.ServiceError(c.in)
			if !errors.Is(got, c.want) || strings.Contains(got.Error(), "secret-body") {
				t.Fatalf("ServiceError(%v) = %v, want %v", c.in, got, c.want)
			}
		})
	}
	var rl *githubauth.RateLimitedError
	if !errors.As(githubauth.ServiceError(&domain.RateLimitError{RetryAfter: time.Minute}), &rl) || rl.RetryAfter != time.Minute {
		t.Fatal("the rate limit's wait was lost")
	}
}

// TestLogoutDuringTheIdentityBackoffStopsTheWorker checks that a logout
// while the worker waits to retry the identity check ends it without
// another check.
func TestLogoutDuringTheIdentityBackoffStopsTheWorker(t *testing.T) {
	f := newFixture(t)
	f.provider.OnPoll(func(context.Context, string) (domain.Token, error) {
		return token(githubauthtest.AccessToken, githubauthtest.RefreshToken), nil
	})
	f.provider.OnUser(func(context.Context, string) (domain.User, error) {
		return domain.User{}, fmt.Errorf("%w: connection failed", domain.ErrUnavailable)
	})
	b := f.newBrowser()
	f.start(b)
	f.tick(5 * time.Second)
	f.waitCall(githubauthtest.MethodUser)
	if !f.clock.WaitForWaiters(f.ctx(), 1) {
		t.Fatal("the worker is not waiting to retry")
	}
	if _, err := f.svc.Logout(b.cookies(), b.csrf); err != nil {
		t.Fatal(err)
	}
	f.idle()
	if snap, _ := f.svc.Peek(b.cookie); snap.Status != githubauth.StatusUnauthenticated || f.provider.Count(githubauthtest.MethodUser) != 1 {
		t.Fatalf("after logout = %+v, %d identity checks", snap, f.provider.Count(githubauthtest.MethodUser))
	}
}

// TestPollAnsweredAfterTheCodeExpiredEndsTheAttempt checks that a poll
// whose answer arrives past the code's expiry ends the attempt as expired
// without waiting again.
func TestPollAnsweredAfterTheCodeExpiredEndsTheAttempt(t *testing.T) {
	f := newFixture(t)
	f.provider.OnPoll(func(context.Context, string) (domain.Token, error) {
		f.clock.Advance(20 * time.Minute)
		return domain.Token{}, domain.ErrAuthorizationPending
	})
	b := f.newBrowser()
	f.start(b)
	f.tick(5 * time.Second)
	snap := f.waitFor(b, "expiry", func(s githubauth.Snapshot) bool { return !s.Attempt.Status.Active() })
	if snap.Attempt.Status != githubauth.AttemptExpired || f.provider.Count(githubauthtest.MethodPoll) != 1 {
		t.Fatalf("outcome = %+v after %d polls", snap.Attempt, f.provider.Count(githubauthtest.MethodPoll))
	}
}
