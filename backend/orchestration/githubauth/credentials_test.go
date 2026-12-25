package githubauth_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"heracles/backend/config"
	domain "heracles/backend/domain/github"
	"heracles/backend/orchestration/githubauth"
	"heracles/backend/orchestration/githubauth/githubauthtest"
)

// expiring is a pair whose access token expires in an hour.
func expiring() domain.Token {
	return domain.Token{AccessToken: "ghu_old", RefreshToken: "ghr_old", ExpiresIn: time.Hour, RefreshTokenExpiresIn: 4380 * time.Hour}
}

// intoRefreshMargin moves the clock to within the refresh margin of an
// access token issued now that expires in an hour.
func (f *fixture) intoRefreshMargin() {
	f.clock.Advance(56 * time.Minute)
}

// verify calls VerifyAccount for b.
func (f *fixture) verify(ctx context.Context, b *browser) (githubauth.Snapshot, error) {
	return f.svc.VerifyAccount(ctx, b.cookies(), b.csrf)
}

// TestVerifyAccountUsesValidCredentialsWithoutRefresh checks verify account uses valid credentials without refresh.
func TestVerifyAccountUsesValidCredentialsWithoutRefresh(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	f.authorize(b, expiring())
	f.waitCall(githubauthtest.MethodUser)
	f.clock.Advance(10 * time.Minute)
	snap, err := f.verify(f.ctx(), b)
	if err != nil || snap.Account.VerifiedAt != start.Add(5*time.Second+10*time.Minute) {
		t.Fatalf("verify = %+v, %v", snap, err)
	}
	if used := f.waitCall(githubauthtest.MethodUser); used != "ghu_old" || f.provider.Count(githubauthtest.MethodRefresh) != 0 {
		t.Fatalf("verified with %q after %d refreshes", used, f.provider.Count(githubauthtest.MethodRefresh))
	}
}

// TestConcurrentRefreshesShareOneRequest checks concurrent refreshes share one request.
func TestConcurrentRefreshesShareOneRequest(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	f.authorize(b, expiring())
	f.waitCall(githubauthtest.MethodUser)
	f.intoRefreshMargin()
	release := make(chan struct{})
	f.provider.OnRefresh(func(_ context.Context, rt string) (domain.Token, error) {
		if rt != "ghr_old" {
			return domain.Token{}, domain.ErrBadRefreshToken
		}
		<-release
		return token("ghu_new", "ghr_new"), nil
	})
	var users sync.Map
	f.provider.OnUser(func(_ context.Context, at string) (domain.User, error) {
		users.Store(at, true)
		return githubauthtest.DefaultUser(), nil
	})
	const callers = 5
	errs := make(chan error, callers)
	for i := 0; i < callers; i++ {
		go func() {
			_, err := f.verify(f.ctx(), b)
			errs <- err
		}()
	}
	f.waitCall(githubauthtest.MethodRefresh)
	// Released only once every caller waits on the refresh in flight: a
	// caller arriving after it ended would need no refresh at all.
	if !f.svc.WaitRefreshJoined(f.ctx(), b.cookie, callers) {
		t.Fatalf("fewer than %d callers wait on one shared refresh", callers)
	}
	close(release)
	for i := 0; i < callers; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("caller %d: %v", i, err)
		}
	}
	if n := f.provider.Count(githubauthtest.MethodRefresh); n != 1 {
		t.Fatalf("%d refresh requests, want one shared by every caller", n)
	}
	if _, old := users.Load("ghu_old"); old {
		t.Fatal("a caller used the replaced access token")
	}
	if _, fresh := users.Load("ghu_new"); !fresh {
		t.Fatal("no caller used the refreshed token")
	}
}

// TestCancelledWaiterDoesNotDisturbTheSharedRefresh checks cancelled waiter does not disturb the shared refresh.
func TestCancelledWaiterDoesNotDisturbTheSharedRefresh(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	f.authorize(b, expiring())
	f.waitCall(githubauthtest.MethodUser)
	f.intoRefreshMargin()
	release := make(chan struct{})
	// Like a real request, the refresh aborts when its context ends; a
	// cancellation that reached it before the release is never hidden.
	f.provider.OnRefresh(func(ctx context.Context, _ string) (domain.Token, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		if err := ctx.Err(); err != nil {
			return domain.Token{}, err
		}
		return token("ghu_new", "ghr_new"), nil
	})
	gone, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan error, 1)
	go func() {
		_, err := f.verify(gone, b)
		first <- err
	}()
	f.waitCall(githubauthtest.MethodRefresh)
	second := make(chan error, 1)
	go func() {
		_, err := f.verify(f.ctx(), b)
		second <- err
	}()
	if !f.svc.WaitRefreshJoined(f.ctx(), b.cookie, 2) {
		t.Fatal("the second waiter did not join the refresh in flight")
	}
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter = %v", err)
	}
	close(release)
	if err := <-second; err != nil {
		t.Fatalf("remaining waiter = %v", err)
	}
	if f.provider.Count(githubauthtest.MethodRefresh) != 1 {
		t.Fatal("the cancelled waiter caused a second refresh")
	}
	snap, err := f.verify(f.ctx(), b)
	if err != nil || snap.Status != githubauth.StatusAuthorized || f.provider.Count(githubauthtest.MethodRefresh) != 1 {
		t.Fatalf("after the refresh = %+v, %v", snap, err)
	}
}

// TestRefreshWithALostResponseEndsInReauthorization checks refresh with a lost response ends in reauthorization.
func TestRefreshWithALostResponseEndsInReauthorization(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	f.authorize(b, expiring())
	f.waitCall(githubauthtest.MethodUser)
	f.intoRefreshMargin()
	// GitHub processes the first refresh -- rotating the pair -- but the
	// answer never arrives; the old refresh token is then rejected.
	rotated := false
	f.provider.OnRefresh(func(_ context.Context, rt string) (domain.Token, error) {
		if rotated || rt != "ghr_old" {
			return domain.Token{}, domain.ErrBadRefreshToken
		}
		rotated = true
		return domain.Token{}, fmt.Errorf("%w: request timed out", domain.ErrUnavailable)
	})
	snap, err := f.verify(f.ctx(), b)
	if !errors.Is(err, githubauth.ErrProviderUnavailable) || snap.Status != githubauth.StatusAuthorized {
		t.Fatalf("uncertain refresh = %+v, %v", snap, err)
	}
	snap, err = f.verify(f.ctx(), b)
	if !errors.Is(err, githubauth.ErrReauthorizationRequired) || snap.Status != githubauth.StatusReauthorizationRequired {
		t.Fatalf("after the rejected retry = %+v, %v", snap, err)
	}
	if snap.Account == nil || snap.Account.Login != githubauthtest.UserLogin || !errors.Is(snap.ReauthReason, githubauth.ErrReauthorizationRequired) {
		t.Fatalf("the reauthorization keeps the account for the UI: %+v", snap)
	}
	if f.provider.Count(githubauthtest.MethodRefresh) != 2 || f.provider.Count(githubauthtest.MethodUser) != 1 {
		t.Fatalf("%d refreshes and %d identity checks, want 2 and only the one of the authorization", f.provider.Count(githubauthtest.MethodRefresh), f.provider.Count(githubauthtest.MethodUser))
	}
	// Nothing is retried once a new authorization is required.
	if _, err := f.verify(f.ctx(), b); !errors.Is(err, githubauth.ErrReauthorizationRequired) || f.provider.Count(githubauthtest.MethodRefresh) != 2 {
		t.Fatalf("verify after the reauthorization = %v (%d refreshes)", err, f.provider.Count(githubauthtest.MethodRefresh))
	}
}

// notSent is a failure before any connection to GitHub existed.
func notSent() error {
	return fmt.Errorf("%w: %w: connection failed", domain.ErrUnavailable, domain.ErrNotSent)
}

// TestUncertainRefreshesAreBounded checks uncertain refreshes are bounded.
func TestUncertainRefreshesAreBounded(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	f.authorize(b, expiring())
	f.waitCall(githubauthtest.MethodUser)
	f.intoRefreshMargin()
	// Two uncertain outcomes exceed the limit of one; the request never
	// sent between them neither counts nor resets the count.
	answers := []error{
		fmt.Errorf("%w: request timed out", domain.ErrUnavailable),
		notSent(),
		fmt.Errorf("%w: server error", domain.ErrUnavailable),
	}
	f.provider.OnRefresh(func(context.Context, string) (domain.Token, error) {
		err := answers[0]
		answers = answers[1:]
		return domain.Token{}, err
	})
	for i := 0; i < 2; i++ {
		if snap, err := f.verify(f.ctx(), b); !errors.Is(err, githubauth.ErrProviderUnavailable) || snap.Status != githubauth.StatusAuthorized {
			t.Fatalf("refresh %d within the limit = %+v, %v", i+1, snap, err)
		}
	}
	snap, err := f.verify(f.ctx(), b)
	if !errors.Is(err, githubauth.ErrReauthorizationRequired) || snap.Status != githubauth.StatusReauthorizationRequired {
		t.Fatalf("beyond the limit = %+v, %v", snap, err)
	}
	if f.provider.Count(githubauthtest.MethodRefresh) != 3 {
		t.Fatalf("%d refreshes, want the limit plus one uncertain, and the one never sent", f.provider.Count(githubauthtest.MethodRefresh))
	}
}

// TestRefreshNeverSentSpendsNoRetry checks refresh never sent spends no retry.
func TestRefreshNeverSentSpendsNoRetry(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	f.authorize(b, expiring())
	f.waitCall(githubauthtest.MethodUser)
	f.intoRefreshMargin()
	f.provider.OnRefresh(func(context.Context, string) (domain.Token, error) { return domain.Token{}, notSent() })
	for i := 0; i < 4; i++ {
		if snap, err := f.verify(f.ctx(), b); !errors.Is(err, githubauth.ErrProviderUnavailable) || snap.Status != githubauth.StatusAuthorized {
			t.Fatalf("refresh %d never sent = %+v, %v", i+1, snap, err)
		}
	}
	if n := f.provider.Count(githubauthtest.MethodRefresh); n != 4 {
		t.Fatalf("%d refreshes, want each try sent at once", n)
	}
	f.provider.OnRefresh(func(_ context.Context, rt string) (domain.Token, error) {
		if rt != "ghr_old" {
			return domain.Token{}, domain.ErrBadRefreshToken
		}
		return token("ghu_new", "ghr_new"), nil
	})
	if _, err := f.verify(f.ctx(), b); err != nil {
		t.Fatalf("the untouched pair no longer refreshes: %v", err)
	}
}

// TestRateLimitedRefreshDefersTheNextWithoutSpendingRetries checks rate limited refresh defers the next without spending retries.
func TestRateLimitedRefreshDefersTheNextWithoutSpendingRetries(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	f.authorize(b, expiring())
	f.waitCall(githubauthtest.MethodUser)
	f.intoRefreshMargin() // the access token has 4m05s left
	f.provider.OnRefresh(func(context.Context, string) (domain.Token, error) {
		return domain.Token{}, &domain.RateLimitError{RetryAfter: 10 * time.Minute}
	})
	var rl *githubauth.RateLimitedError
	snap, err := f.verify(f.ctx(), b)
	if !errors.As(err, &rl) || rl.RetryAfter != 10*time.Minute || snap.Status != githubauth.StatusAuthorized {
		t.Fatalf("rate-limited refresh = %+v, %v", snap, err)
	}
	refreshes, users := f.provider.Count(githubauthtest.MethodRefresh), f.provider.Count(githubauthtest.MethodUser)
	// While the wait lasts, the access token that has not expired is used
	// as it is.
	if _, err := f.verify(f.ctx(), b); err != nil {
		t.Fatalf("verify with the unexpired token while deferred = %v", err)
	}
	if used := f.waitCall(githubauthtest.MethodUser); used != "ghu_old" || f.provider.Count(githubauthtest.MethodRefresh) != refreshes {
		t.Fatalf("verified with %q after %d refreshes, want the old token and no new refresh", used, f.provider.Count(githubauthtest.MethodRefresh))
	}
	users++
	// Once it expired, every call reports the remaining wait without a
	// request -- and without nearing a new authorization.
	f.clock.Advance(5 * time.Minute)
	for i := 0; i < 3; i++ {
		snap, err := f.verify(f.ctx(), b)
		if !errors.As(err, &rl) || rl.RetryAfter != 5*time.Minute || snap.Status != githubauth.StatusAuthorized {
			t.Fatalf("click %d while deferred = %+v, %v", i+1, snap, err)
		}
	}
	if f.provider.Count(githubauthtest.MethodRefresh) != refreshes || f.provider.Count(githubauthtest.MethodUser) != users {
		t.Fatal("a request was sent before the rate limit's wait ended")
	}
	f.provider.OnRefresh(func(_ context.Context, rt string) (domain.Token, error) {
		if rt != "ghr_old" {
			return domain.Token{}, domain.ErrBadRefreshToken
		}
		return token("ghu_new", "ghr_new"), nil
	})
	f.clock.Advance(5*time.Minute - time.Second)
	if _, err := f.verify(f.ctx(), b); !errors.As(err, &rl) || rl.RetryAfter != time.Second {
		t.Fatalf("a second before the wait ends = %v", err)
	}
	f.clock.Advance(time.Second)
	if _, err := f.verify(f.ctx(), b); err != nil {
		t.Fatalf("refresh once the wait ended = %v", err)
	}
	if used := f.waitCall(githubauthtest.MethodUser); used != "ghu_new" || f.provider.Count(githubauthtest.MethodRefresh) != refreshes+1 {
		t.Fatalf("verified with %q after %d refreshes", used, f.provider.Count(githubauthtest.MethodRefresh))
	}
}

// TestUnauthorizedCallsWithTheSameCredentialsRefreshOnce checks unauthorized calls with the same credentials refresh once.
func TestUnauthorizedCallsWithTheSameCredentialsRefreshOnce(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	f.authorize(b, token("ghu_old", "ghr_old"))
	f.waitCall(githubauthtest.MethodUser)
	// Each identity check with the old token parks until the test releases
	// it, then gets a 401.
	gates := make(chan chan struct{}, 2)
	f.provider.OnUser(func(_ context.Context, at string) (domain.User, error) {
		if at != "ghu_old" {
			return githubauthtest.DefaultUser(), nil
		}
		gate := make(chan struct{})
		gates <- gate
		<-gate
		return domain.User{}, domain.ErrUnauthorized
	})
	f.provider.OnRefresh(func(_ context.Context, rt string) (domain.Token, error) {
		if rt != "ghr_old" {
			return domain.Token{}, domain.ErrBadRefreshToken
		}
		return token("ghu_new", "ghr_new"), nil
	})
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			_, err := f.verify(f.ctx(), b)
			errs <- err
		}()
	}
	first, second := <-gates, <-gates
	// The first 401 refreshes and completes before the second arrives, so
	// the second finds the credentials it saw rejected already replaced.
	close(first)
	if err := <-errs; err != nil {
		t.Fatalf("first caller = %v", err)
	}
	close(second)
	if err := <-errs; err != nil {
		t.Fatalf("second caller = %v", err)
	}
	if n := f.provider.Count(githubauthtest.MethodRefresh); n != 1 {
		t.Fatalf("%d refreshes for two 401s with the same credentials, want one", n)
	}
	if n := f.provider.Count(githubauthtest.MethodUser); n != 5 {
		t.Fatalf("%d identity checks, want the authorization's, two 401s, and two retries", n)
	}
}

// TestVerificationOfAReplacedAuthorizationKeepsTheNewOne checks verification of a replaced authorization keeps the new one.
func TestVerificationOfAReplacedAuthorizationKeepsTheNewOne(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	f.authorize(b, token("ghu_old", "ghr_old"))
	f.waitCall(githubauthtest.MethodUser)
	// The check with the old token answers, late, with another user.
	release := make(chan struct{})
	f.provider.OnUser(func(_ context.Context, at string) (domain.User, error) {
		if at != "ghu_old" {
			return githubauthtest.DefaultUser(), nil
		}
		<-release
		u := githubauthtest.DefaultUser()
		u.ID = 7
		return u, nil
	})
	cookies, csrf := b.cookies(), b.csrf
	stale := make(chan error, 1)
	go func() {
		_, err := f.svc.VerifyAccount(f.ctx(), cookies, csrf)
		stale <- err
	}()
	f.waitCall(githubauthtest.MethodUser)
	if _, err := f.svc.Logout(b.cookies(), b.csrf); err != nil {
		t.Fatal(err)
	}
	f.authorize(b, token("ghu_new", "ghr_new"))
	f.waitCall(githubauthtest.MethodUser)
	close(release)
	if err := <-stale; errors.Is(err, githubauth.ErrIdentityMismatch) || !errors.Is(err, githubauth.ErrReauthorizationRequired) {
		t.Fatalf("verification of the replaced authorization = %v, want it discarded", err)
	}
	snap, _ := f.svc.Peek(b.cookie)
	if snap.Status != githubauth.StatusAuthorized || snap.Account == nil || snap.Account.ID != githubauthtest.UserID {
		t.Fatalf("the new authorization was dropped: %+v", snap)
	}
	if _, err := f.verify(f.ctx(), b); err != nil {
		t.Fatalf("verify with the new authorization = %v", err)
	}
	if used := f.waitCall(githubauthtest.MethodUser); used != "ghu_new" {
		t.Fatalf("verified with %q", used)
	}
}

// TestShutdownEndsAVerificationInFlight checks shutdown ends a verification in flight.
func TestShutdownEndsAVerificationInFlight(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	f.authorize(b, token("ghu_live", "ghr_live"))
	f.waitCall(githubauthtest.MethodUser)
	// GitHub never answers: only the end of the call's context releases it.
	f.provider.OnUser(func(ctx context.Context, _ string) (domain.User, error) {
		<-ctx.Done()
		return domain.User{}, ctx.Err()
	})
	cookies, csrf := b.cookies(), b.csrf
	verified := make(chan error, 1)
	go func() {
		// The caller never gives up: only the session's end can stop it.
		_, err := f.svc.VerifyAccount(context.Background(), cookies, csrf)
		verified <- err
	}()
	f.waitCall(githubauthtest.MethodUser)
	if err := f.svc.Shutdown(f.ctx()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	select {
	case err := <-verified:
		if !errors.Is(err, githubauth.ErrSessionRequired) {
			t.Fatalf("verification after shutdown = %v, want the session ended", err)
		}
	case <-f.ctx().Done():
		t.Fatal("the verification outlived the shutdown")
	}
}

// TestRefreshRejectionOrMalformedAnswerRequiresReauthorization checks refresh rejection or malformed answer requires reauthorization.
func TestRefreshRejectionOrMalformedAnswerRequiresReauthorization(t *testing.T) {
	for name, refreshErr := range map[string]error{
		"rejected":  domain.ErrBadRefreshToken,
		"malformed": fmt.Errorf("%w: token response is not JSON", domain.ErrInvalidResponse),
		"oauth":     &domain.OAuthError{Code: "unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			b := f.newBrowser()
			f.authorize(b, expiring())
			f.waitCall(githubauthtest.MethodUser)
			f.intoRefreshMargin()
			f.provider.OnRefresh(func(context.Context, string) (domain.Token, error) { return domain.Token{}, refreshErr })
			snap, err := f.verify(f.ctx(), b)
			if !errors.Is(err, githubauth.ErrReauthorizationRequired) || snap.Status != githubauth.StatusReauthorizationRequired {
				t.Fatalf("refresh %s = %+v, %v", name, snap, err)
			}
		})
	}
}

// TestLogoutDuringRefreshDiscardsTheNewCredentials checks logout during refresh discards the new credentials.
func TestLogoutDuringRefreshDiscardsTheNewCredentials(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	f.authorize(b, expiring())
	f.waitCall(githubauthtest.MethodUser)
	f.intoRefreshMargin()
	release := make(chan struct{})
	f.provider.OnRefresh(func(context.Context, string) (domain.Token, error) {
		<-release // GitHub answers after the logout, ignoring it.
		return token("ghu_new", "ghr_new"), nil
	})
	waiter := make(chan error, 1)
	go func() {
		_, err := f.verify(f.ctx(), b)
		waiter <- err
	}()
	f.waitCall(githubauthtest.MethodRefresh)
	snap, err := f.svc.Logout(b.cookies(), b.csrf)
	if err != nil || snap.Status != githubauth.StatusUnauthenticated || snap.Account != nil {
		t.Fatalf("logout = %+v, %v", snap, err)
	}
	close(release)
	if err := <-waiter; !errors.Is(err, githubauth.ErrNotAuthorized) {
		t.Fatalf("waiter after logout = %v", err)
	}
	f.idle()
	if after, _ := f.svc.Peek(b.cookie); after.Status != githubauth.StatusUnauthenticated || after.Version != snap.Version {
		t.Fatalf("a late refresh restored credentials: %+v", after)
	}
	if _, err := f.verify(f.ctx(), b); !errors.Is(err, githubauth.ErrNotAuthorized) {
		t.Fatalf("verify after logout = %v", err)
	}
}

// TestUnauthorizedIsHandledOnceAndDeterministically checks unauthorized is handled once and deterministically.
func TestUnauthorizedIsHandledOnceAndDeterministically(t *testing.T) {
	t.Run("refresh then success", func(t *testing.T) {
		f := newFixture(t)
		b := f.newBrowser()
		f.authorize(b, token("ghu_old", "ghr_old"))
		f.waitCall(githubauthtest.MethodUser)
		f.provider.OnRefresh(func(context.Context, string) (domain.Token, error) { return token("ghu_new", "ghr_new"), nil })
		f.provider.OnUser(func(_ context.Context, at string) (domain.User, error) {
			if at == "ghu_old" {
				return domain.User{}, domain.ErrUnauthorized
			}
			return githubauthtest.DefaultUser(), nil
		})
		if _, err := f.verify(f.ctx(), b); err != nil {
			t.Fatalf("verify after a 401 = %v", err)
		}
		if f.provider.Count(githubauthtest.MethodRefresh) != 1 || f.provider.Count(githubauthtest.MethodUser) != 3 {
			t.Fatalf("%d refreshes, %d identity checks", f.provider.Count(githubauthtest.MethodRefresh), f.provider.Count(githubauthtest.MethodUser))
		}
	})
	t.Run("second 401", func(t *testing.T) {
		f := newFixture(t)
		b := f.newBrowser()
		f.authorize(b, token("ghu_old", "ghr_old"))
		f.waitCall(githubauthtest.MethodUser)
		f.provider.OnRefresh(func(context.Context, string) (domain.Token, error) { return token("ghu_new", "ghr_new"), nil })
		f.provider.OnUser(func(context.Context, string) (domain.User, error) { return domain.User{}, domain.ErrUnauthorized })
		snap, err := f.verify(f.ctx(), b)
		if !errors.Is(err, githubauth.ErrReauthorizationRequired) || snap.Status != githubauth.StatusReauthorizationRequired {
			t.Fatalf("two 401s = %+v, %v", snap, err)
		}
		if f.provider.Count(githubauthtest.MethodRefresh) != 1 || f.provider.Count(githubauthtest.MethodUser) != 3 {
			t.Fatalf("a refresh loop: %d refreshes, %d identity checks", f.provider.Count(githubauthtest.MethodRefresh), f.provider.Count(githubauthtest.MethodUser))
		}
	})
	t.Run("no refresh token", func(t *testing.T) {
		f := newFixture(t)
		b := f.newBrowser()
		f.authorize(b, domain.Token{AccessToken: "ghu_only"})
		f.waitCall(githubauthtest.MethodUser)
		f.provider.OnUser(func(context.Context, string) (domain.User, error) { return domain.User{}, domain.ErrUnauthorized })
		if _, err := f.verify(f.ctx(), b); !errors.Is(err, githubauth.ErrReauthorizationRequired) || f.provider.Count(githubauthtest.MethodRefresh) != 0 {
			t.Fatalf("401 without a refresh token = %v after %d refreshes", err, f.provider.Count(githubauthtest.MethodRefresh))
		}
	})
}

// TestForbiddenRateLimitsAndOutagesKeepTheSession checks forbidden rate limits and outages keep the session.
func TestForbiddenRateLimitsAndOutagesKeepTheSession(t *testing.T) {
	cases := map[string]struct {
		err  error
		want error
	}{
		"forbidden":    {domain.ErrForbidden, githubauth.ErrForbidden},
		"rate limited": {&domain.RateLimitError{RetryAfter: 42 * time.Second}, githubauth.ErrRateLimited},
		"unavailable":  {fmt.Errorf("%w: server error", domain.ErrUnavailable), githubauth.ErrProviderUnavailable},
		"malformed":    {fmt.Errorf("%w: x", domain.ErrInvalidResponse), githubauth.ErrInvalidProviderResponse},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			b := f.newBrowser()
			f.authorize(b, token("ghu_old", "ghr_old"))
			f.waitCall(githubauthtest.MethodUser)
			f.provider.OnUser(func(context.Context, string) (domain.User, error) { return domain.User{}, c.err })
			snap, err := f.verify(f.ctx(), b)
			if !errors.Is(err, c.want) || snap.Status != githubauth.StatusAuthorized {
				t.Fatalf("verify = %+v, %v", snap, err)
			}
			var rl *githubauth.RateLimitedError
			if errors.As(err, &rl) && rl.RetryAfter != 42*time.Second {
				t.Fatalf("retry after = %s", rl.RetryAfter)
			}
			if f.provider.Count(githubauthtest.MethodRefresh) != 0 {
				t.Fatal("a non-401 failure triggered a refresh")
			}
		})
	}
}

// TestIdentityMismatchDropsTheCredentials checks identity mismatch drops the credentials.
func TestIdentityMismatchDropsTheCredentials(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	f.authorize(b, token("ghu_old", "ghr_old"))
	f.waitCall(githubauthtest.MethodUser)
	f.provider.OnUser(func(context.Context, string) (domain.User, error) {
		u := githubauthtest.DefaultUser()
		u.ID = 7
		return u, nil
	})
	snap, err := f.verify(f.ctx(), b)
	if !errors.Is(err, githubauth.ErrIdentityMismatch) || snap.Status != githubauth.StatusReauthorizationRequired || !errors.Is(snap.ReauthReason, githubauth.ErrIdentityMismatch) {
		t.Fatalf("mismatch = %+v, %v", snap, err)
	}
}

// TestTokensWithoutOptionalFields checks tokens without optional fields.
func TestTokensWithoutOptionalFields(t *testing.T) {
	t.Run("no expiry, no refresh token", func(t *testing.T) {
		f := newFixture(t, func(s *githubauth.Settings) {
			s.SessionIdleTimeout, s.SessionMaxLifetime = 40*24*time.Hour, 40*24*time.Hour
		})
		b := f.newBrowser()
		f.authorize(b, domain.Token{AccessToken: "ghu_forever"})
		f.waitCall(githubauthtest.MethodUser)
		f.clock.Advance(30 * 24 * time.Hour)
		if _, err := f.verify(f.ctx(), b); err != nil || f.provider.Count(githubauthtest.MethodRefresh) != 0 {
			t.Fatalf("verify = %v after %d refreshes", err, f.provider.Count(githubauthtest.MethodRefresh))
		}
	})
	t.Run("expiry without refresh token", func(t *testing.T) {
		f := newFixture(t)
		b := f.newBrowser()
		f.authorize(b, domain.Token{AccessToken: "ghu_short", ExpiresIn: time.Hour})
		f.waitCall(githubauthtest.MethodUser)
		f.intoRefreshMargin()
		if _, err := f.verify(f.ctx(), b); err != nil {
			t.Fatalf("an expiring token that cannot be refreshed is still used: %v", err)
		}
		f.clock.Advance(5 * time.Minute)
		users := f.provider.Count(githubauthtest.MethodUser)
		snap, err := f.verify(f.ctx(), b)
		if !errors.Is(err, githubauth.ErrReauthorizationRequired) || snap.Status != githubauth.StatusReauthorizationRequired || f.provider.Count(githubauthtest.MethodUser) != users {
			t.Fatalf("expired and not refreshable = %+v, %v", snap, err)
		}
	})
	t.Run("refresh token expired", func(t *testing.T) {
		f := newFixture(t)
		b := f.newBrowser()
		f.authorize(b, domain.Token{AccessToken: "ghu_a", RefreshToken: "ghr_a", ExpiresIn: time.Hour, RefreshTokenExpiresIn: 30 * time.Minute})
		f.waitCall(githubauthtest.MethodUser)
		f.intoRefreshMargin()
		if _, err := f.verify(f.ctx(), b); err != nil || f.provider.Count(githubauthtest.MethodRefresh) != 0 {
			t.Fatalf("an unexpired access token with an expired refresh token = %v (%d refreshes)", err, f.provider.Count(githubauthtest.MethodRefresh))
		}
		f.clock.Advance(5 * time.Minute)
		if _, err := f.verify(f.ctx(), b); !errors.Is(err, githubauth.ErrReauthorizationRequired) || f.provider.Count(githubauthtest.MethodRefresh) != 0 {
			t.Fatalf("expired pair = %v (%d refreshes)", err, f.provider.Count(githubauthtest.MethodRefresh))
		}
	})
}

// TestReauthorizationSurvivesAFailedAttemptAndAcceptsANewOne checks reauthorization survives a failed attempt and accepts a new one.
func TestReauthorizationSurvivesAFailedAttemptAndAcceptsANewOne(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	f.authorize(b, token("ghu_old", "ghr_old"))
	f.waitCall(githubauthtest.MethodUser)
	f.provider.OnUser(func(context.Context, string) (domain.User, error) {
		u := githubauthtest.DefaultUser()
		u.ID = 7
		return u, nil
	})
	if _, err := f.verify(f.ctx(), b); !errors.Is(err, githubauth.ErrIdentityMismatch) {
		t.Fatal(err)
	}
	f.provider.OnPoll(func(context.Context, string) (domain.Token, error) { return domain.Token{}, domain.ErrAccessDenied })
	f.start(b)
	f.tick(5 * time.Second)
	snap := f.waitFor(b, "denied", func(s githubauth.Snapshot) bool { return !s.Attempt.Status.Active() })
	if snap.Status != githubauth.StatusReauthorizationRequired || snap.Account == nil || snap.Attempt.Status != githubauth.AttemptDenied {
		t.Fatalf("a failed attempt must restore the reauthorization state: %+v", snap)
	}
	f.provider.OnUser(func(context.Context, string) (domain.User, error) { return githubauthtest.DefaultUser(), nil })
	if snap := f.authorize(b, token("ghu_new", "ghr_new")); snap.Account.Login != githubauthtest.UserLogin {
		t.Fatalf("reauthorized = %+v", snap)
	}
}

// TestLogoutFromEveryState checks logout from every state.
func TestLogoutFromEveryState(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	f.authorize(b, token("ghu_old", "ghr_old"))
	f.waitCall(githubauthtest.MethodUser)
	f.provider.OnUser(func(context.Context, string) (domain.User, error) { return domain.User{}, domain.ErrUnauthorized })
	f.provider.OnRefresh(func(context.Context, string) (domain.Token, error) { return domain.Token{}, domain.ErrBadRefreshToken })
	if _, err := f.verify(f.ctx(), b); !errors.Is(err, githubauth.ErrReauthorizationRequired) {
		t.Fatal(err)
	}
	snap, err := f.svc.Logout(b.cookies(), b.csrf)
	if err != nil || snap.Status != githubauth.StatusUnauthenticated || snap.Account != nil {
		t.Fatalf("logout from reauthorization = %+v, %v", snap, err)
	}
	// From an attempt that started out of a reauthorization, logout ends
	// unauthenticated, not back in the reauthorization.
	f.provider.OnUser(func(context.Context, string) (domain.User, error) { return githubauthtest.DefaultUser(), nil })
	c := f.newBrowser()
	f.authorize(c, token("ghu_c", "ghr_c"))
	f.waitCall(githubauthtest.MethodUser)
	f.provider.OnUser(func(context.Context, string) (domain.User, error) {
		u := githubauthtest.DefaultUser()
		u.ID = 9
		return u, nil
	})
	if _, err := f.verify(f.ctx(), c); !errors.Is(err, githubauth.ErrIdentityMismatch) {
		t.Fatal(err)
	}
	f.provider.OnPoll(func(context.Context, string) (domain.Token, error) {
		return domain.Token{}, domain.ErrAuthorizationPending
	})
	f.start(c)
	snap, err = f.svc.Logout(c.cookies(), c.csrf)
	if err != nil || snap.Status != githubauth.StatusUnauthenticated || snap.Attempt.Status != githubauth.AttemptCancelled {
		t.Fatalf("logout during a reauthorization attempt = %+v, %v", snap, err)
	}
}

// TestIdleSessionExpiryDropsCredentials checks idle session expiry drops credentials.
func TestIdleSessionExpiryDropsCredentials(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	f.authorize(b, token("ghu_old", "ghr_old"))
	f.waitCall(githubauthtest.MethodUser)
	f.clock.Advance(2 * time.Hour)
	if _, live := f.svc.Peek(b.cookie); live {
		t.Fatal("an idle session outlived its timeout")
	}
	if _, err := f.verify(f.ctx(), b); !errors.Is(err, githubauth.ErrSessionRequired) {
		t.Fatalf("verify on an expired session = %v", err)
	}
	o := f.open(b)
	if o.NewCookie == "" || o.Snapshot.Status != githubauth.StatusUnauthenticated {
		t.Fatalf("reopen after expiry = %+v", o)
	}
}

// TestSessionExpiryStopsTheAttemptWorker checks session expiry stops the attempt worker.
func TestSessionExpiryStopsTheAttemptWorker(t *testing.T) {
	f := newFixture(t, func(s *githubauth.Settings) { s.SessionIdleTimeout = 3 * time.Second })
	b := f.newBrowser()
	f.start(b)
	if !f.clock.WaitForWaiters(f.ctx(), 1) {
		t.Fatal("the worker is not waiting")
	}
	f.clock.Advance(3 * time.Second) // the idle deadline comes before the 5s poll
	f.idle()
	if f.provider.Count(githubauthtest.MethodPoll) != 0 || f.clock.Waiters() != 0 {
		t.Fatalf("the worker outlived its session: %d polls, %d waiters", f.provider.Count(githubauthtest.MethodPoll), f.clock.Waiters())
	}
}

// TestSessionMaxLifetimeEndsAnActiveSession checks session max lifetime ends an active session.
func TestSessionMaxLifetimeEndsAnActiveSession(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	for i := 0; i < 11; i++ {
		f.clock.Advance(time.Hour)
		if o := f.open(b); o.NewCookie != "" {
			t.Fatalf("hour %d: the active session was replaced", i+1)
		}
	}
	f.clock.Advance(time.Hour)
	if _, live := f.svc.Peek(b.cookie); live {
		t.Fatal("an active session outlived its maximum lifetime")
	}
}

// TestRotationRestartsTheLifetime checks that an authorization started late
// in a session's lifetime gives the session a whole new one.
func TestRotationRestartsTheLifetime(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	use := func(hours int) {
		t.Helper()
		for i := range hours {
			f.clock.Advance(time.Hour)
			if o := f.open(b); o.NewCookie != "" {
				t.Fatalf("hour %d: the active session was replaced", i+1)
			}
		}
	}
	use(11)
	if s := f.start(b); !s.Snapshot.SessionExpiresAt.Equal(start.Add(23 * time.Hour)) {
		t.Fatalf("lifetime ends at %s, want 12h after the rotation", s.Snapshot.SessionExpiresAt)
	}
	use(11)
	f.clock.Advance(time.Hour)
	if _, live := f.svc.Peek(b.cookie); live {
		t.Fatal("the session outlived its renewed lifetime")
	}
}

// TestSessionLimitEvictsOnlySessionsHoldingNothing checks session limit evicts only sessions holding nothing.
func TestSessionLimitEvictsOnlySessionsHoldingNothing(t *testing.T) {
	f := newFixture(t, func(s *githubauth.Settings) { s.MaxSessions = 3 })
	connected := f.newBrowser()
	f.authorize(connected, token("ghu_a", "ghr_a"))
	connecting := f.newBrowser()
	f.start(connecting)
	idle := f.newBrowser()
	f.clock.Advance(time.Minute)
	newer := f.newBrowser()
	if _, live := f.svc.Peek(idle.cookie); live {
		t.Fatal("the least recently used idle session was not evicted")
	}
	for _, b := range []*browser{connected, connecting, newer} {
		if _, live := f.svc.Peek(b.cookie); !live {
			t.Fatal("a session holding an authorization, or newer, was evicted")
		}
	}
	f.start(newer)
	if _, err := f.svc.OpenSession(nil); !errors.Is(err, githubauth.ErrSessionLimit) {
		t.Fatalf("a full table of busy sessions = %v, want ErrSessionLimit", err)
	}
}

// TestShutdownStopsEveryWorker checks shutdown stops every worker.
func TestShutdownStopsEveryWorker(t *testing.T) {
	f := newFixture(t)
	polling := f.newBrowser()
	f.start(polling)
	refreshing := f.newBrowser()
	f.authorize(refreshing, expiring())
	f.waitCall(githubauthtest.MethodUser)
	f.intoRefreshMargin()
	f.provider.OnRefresh(func(ctx context.Context, _ string) (domain.Token, error) {
		<-ctx.Done()
		return domain.Token{}, ctx.Err()
	})
	waiter := make(chan error, 1)
	go func() {
		_, err := f.verify(f.ctx(), refreshing)
		waiter <- err
	}()
	f.waitCall(githubauthtest.MethodRefresh)
	ctx, cancel := context.WithTimeout(context.Background(), waitBudget)
	defer cancel()
	if err := f.svc.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := <-waiter; !errors.Is(err, githubauth.ErrSessionRequired) {
		t.Fatalf("waiter after shutdown = %v", err)
	}
	if f.clock.Waiters() != 0 {
		t.Fatal("a worker still waits on the clock")
	}
	if _, err := f.svc.OpenSession(nil); !errors.Is(err, githubauth.ErrProviderUnavailable) {
		t.Fatalf("OpenSession after shutdown = %v", err)
	}
	if _, err := f.svc.StartAuthorization(ctx, polling.cookies(), polling.csrf); !errors.Is(err, githubauth.ErrProviderUnavailable) {
		t.Fatalf("Start after shutdown = %v", err)
	}
	if err := f.svc.Shutdown(ctx); err != nil {
		t.Fatalf("second Shutdown: %v", err)
	}
}

// TestSettingsFrom checks settings from.
func TestSettingsFrom(t *testing.T) {
	cfg := &config.AppConfig{
		API: config.API{Address: "127.0.0.1:8080", AllowedOrigins: []string{"http://127.0.0.1:8080"}},
		GitHub: config.GitHub{
			Enabled: true, ClientID: "Iv23liX", AppSlug: "heracles-example", RequestTimeout: 15 * time.Second, RetryLimit: 3, RetryBackoff: 2 * time.Second,
			RefreshMargin: 5 * time.Minute, RefreshRetryLimit: 2, SessionIdleTimeout: 2 * time.Hour, SessionMaxLifetime: 12 * time.Hour,
			MaxSessions: 32, SessionPollInterval: 5 * time.Second, AttemptPollInterval: 2 * time.Second,
		},
	}
	s := githubauth.SettingsFrom(cfg)
	if s.State != githubauth.IntegrationReady || len(s.Problems) != 0 || s.RotationGrace != 20*time.Second || s.MaxSessions != 32 || s.AttemptPollInterval != 2*time.Second {
		t.Fatalf("ready settings = %+v", s)
	}
	cfg.API.Address = "0.0.0.0:8080"
	if s := githubauth.SettingsFrom(cfg); s.State != githubauth.IntegrationUnavailable || len(s.Problems) != 1 {
		t.Fatalf("insecure settings = %+v", s)
	}
	cfg.GitHub.Enabled = false
	if s := githubauth.SettingsFrom(cfg); s.State != githubauth.IntegrationDisabled || len(s.Problems) != 0 {
		t.Fatalf("disabled settings = %+v", s)
	}
	svc := githubauth.New(githubauth.SettingsFrom(cfg), nil, githubauth.SystemClock{}, slog.New(slog.DiscardHandler))
	if got := svc.Integration(); got.State != githubauth.IntegrationDisabled || got.InstallationURL != "https://github.com/apps/heracles-example/installations/new" {
		t.Fatalf("integration = %+v, want disabled with the App's installation page", got)
	}
	cfg.GitHub.AppSlug = ""
	if s := githubauth.SettingsFrom(cfg); s.InstallationURL != "" {
		t.Fatalf("installation page without a slug = %q, want empty", s.InstallationURL)
	}
	if err := svc.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// TestErrorsDescribeThemselves checks errors describe themselves.
func TestErrorsDescribeThemselves(t *testing.T) {
	if (&githubauth.RateLimitedError{RetryAfter: time.Second}).Error() == "" {
		t.Fatal("empty message")
	}
	for _, st := range []githubauth.AttemptStatus{githubauth.AttemptAuthorized, githubauth.AttemptDenied, githubauth.AttemptExpired, githubauth.AttemptCancelled, githubauth.AttemptFailed} {
		if st.Active() {
			t.Fatalf("outcome %d reported active", st)
		}
	}
}
