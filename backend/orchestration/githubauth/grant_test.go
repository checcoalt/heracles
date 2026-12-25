package githubauth_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	domain "heracles/backend/domain/github"
	"heracles/backend/orchestration/githubauth"
	"heracles/backend/orchestration/githubauth/githubauthtest"
)

// authorized returns a browser whose session is authorized with tok.
func (f *fixture) authorized(tok domain.Token) *browser {
	f.t.Helper()
	b := f.newBrowser()
	f.authorize(b, tok)
	f.waitCall(githubauthtest.MethodUser)
	return b
}

// grant authorizes one remote operation for b.
func (f *fixture) grant(b *browser, requireCSRF bool) *githubauth.Grant {
	f.t.Helper()
	g, err := f.svc.Authorize(b.cookies(), b.csrf, requireCSRF)
	if err != nil {
		f.t.Fatalf("Authorize: %v", err)
	}
	return g
}

// ended reports whether ctx is done.
func ended(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return true
	default:
		return false
	}
}

// TestAuthorizeRequiresSessionCSRFAndAnAuthorization checks authorize requires session CSRF and an authorization.
func TestAuthorizeRequiresSessionCSRFAndAnAuthorization(t *testing.T) {
	f := newFixture(t)
	b := f.newBrowser()
	if _, err := f.svc.Authorize(nil, "", false); !errors.Is(err, githubauth.ErrSessionRequired) {
		t.Fatalf("Authorize without a session = %v", err)
	}
	if _, err := f.svc.Authorize(b.cookies(), b.csrf, false); !errors.Is(err, githubauth.ErrNotAuthorized) {
		t.Fatalf("Authorize unauthenticated = %v", err)
	}
	f.authorize(b, token("ghu_one", "ghr_one"))
	if _, err := f.svc.Authorize(b.cookies(), "", true); !errors.Is(err, githubauth.ErrCSRFInvalid) {
		t.Fatalf("Authorize a write without CSRF = %v", err)
	}
	if _, err := f.svc.Authorize(b.cookies(), "wrong", true); !errors.Is(err, githubauth.ErrCSRFInvalid) {
		t.Fatalf("Authorize a write with a wrong token = %v", err)
	}
	read := f.grant(b, false)
	if tok, err := read.Token(f.ctx()); err != nil || tok != "ghu_one" || read.Login() != githubauthtest.UserLogin || read.Err() != nil {
		t.Fatalf("read grant = %q, %v (login %q)", tok, err, read.Login())
	}
	other := f.newBrowser()
	if _, err := f.svc.Authorize(other.cookies(), other.csrf, true); !errors.Is(err, githubauth.ErrNotAuthorized) {
		t.Fatalf("another profile's session reached the authorization: %v", err)
	}
	disabled := newFixture(t, func(s *githubauth.Settings) { s.State = githubauth.IntegrationDisabled })
	if _, err := disabled.svc.Authorize([]string{randomCookie(t)}, "", false); !errors.Is(err, githubauth.ErrIntegrationDisabled) {
		t.Fatalf("Authorize with the integration disabled = %v", err)
	}
}

// TestGrantEndsWithItsAuthorization checks grant ends with its authorization.
func TestGrantEndsWithItsAuthorization(t *testing.T) {
	t.Run("logout", func(t *testing.T) {
		f := newFixture(t)
		b := f.authorized(token("ghu_one", "ghr_one"))
		g := f.grant(b, true)
		if _, err := f.svc.Logout(b.cookies(), b.csrf); err != nil {
			t.Fatal(err)
		}
		if !ended(g.Context()) || !errors.Is(g.Err(), githubauth.ErrNotAuthorized) {
			t.Fatalf("grant after logout: ended %v, err %v", ended(g.Context()), g.Err())
		}
		if _, err := g.Token(f.ctx()); !errors.Is(err, githubauth.ErrNotAuthorized) {
			t.Fatalf("Token after logout = %v", err)
		}
	})
	t.Run("new login of the same session", func(t *testing.T) {
		f := newFixture(t)
		b := f.authorized(token("ghu_one", "ghr_one"))
		g := f.grant(b, true)
		if _, err := f.svc.Logout(b.cookies(), b.csrf); err != nil {
			t.Fatal(err)
		}
		f.authorize(b, token("ghu_two", "ghr_two"))
		if _, err := g.Token(f.ctx()); !errors.Is(err, githubauth.ErrReauthorizationRequired) {
			t.Fatalf("an old grant used a later authorization's token: %v", err)
		}
	})
	t.Run("a late 401 after a new login", func(t *testing.T) {
		f := newFixture(t)
		b := f.authorized(token("ghu_one", "ghr_one"))
		g := f.grant(b, true)
		if _, err := f.svc.Logout(b.cookies(), b.csrf); err != nil {
			t.Fatal(err)
		}
		f.authorize(b, token("ghu_two", ""))
		for range 2 {
			if _, err := g.Rejected(f.ctx()); !errors.Is(err, githubauth.ErrReauthorizationRequired) {
				t.Fatalf("Rejected = %v", err)
			}
		}
		if snap, _ := f.svc.Peek(b.cookie); snap.Status != githubauth.StatusAuthorized || f.provider.Count(githubauthtest.MethodRefresh) != 0 {
			t.Fatalf("the old token's 401 fell on the new authorization: %+v", snap)
		}
	})
	t.Run("shutdown", func(t *testing.T) {
		f := newFixture(t)
		b := f.authorized(token("ghu_one", "ghr_one"))
		g := f.grant(b, false)
		if err := f.svc.Shutdown(f.ctx()); err != nil {
			t.Fatal(err)
		}
		if !ended(g.Context()) || !errors.Is(g.Err(), githubauth.ErrSessionRequired) {
			t.Fatalf("grant after shutdown: ended %v, err %v", ended(g.Context()), g.Err())
		}
	})
	t.Run("required re-authorization", func(t *testing.T) {
		f := newFixture(t)
		b := f.authorized(token("ghu_one", "ghr_one"))
		g := f.grant(b, false)
		f.provider.OnRefresh(func(context.Context, string) (domain.Token, error) { return token("ghu_two", "ghr_two"), nil })
		if tok, err := g.Rejected(f.ctx()); err != nil || tok != "ghu_two" {
			t.Fatalf("first 401 = %q, %v; want one refresh", tok, err)
		}
		if _, err := g.Rejected(f.ctx()); !errors.Is(err, githubauth.ErrReauthorizationRequired) {
			t.Fatalf("second 401 = %v", err)
		}
		if !ended(g.Context()) {
			t.Fatal("the grant outlived the dropped credentials")
		}
		if snap, _ := f.svc.Peek(b.cookie); snap.Status != githubauth.StatusReauthorizationRequired {
			t.Fatalf("session after two 401s = %+v", snap)
		}
		if n := f.provider.Count(githubauthtest.MethodRefresh); n != 1 {
			t.Fatalf("%d refreshes, want exactly one", n)
		}
	})
}

// TestGrantSessionExpiryEndsIt checks grant session expiry ends it.
func TestGrantSessionExpiryEndsIt(t *testing.T) {
	f := newFixture(t)
	b := f.authorized(token("ghu_one", "ghr_one"))
	g := f.grant(b, false)
	f.clock.Advance(2 * time.Hour)
	if !ended(g.Context()) {
		t.Fatal("the grant outlived its session's idle expiry")
	}
	if _, err := g.Token(f.ctx()); !errors.Is(err, githubauth.ErrSessionRequired) {
		t.Fatalf("Token after expiry = %v", err)
	}
}

// TestGrantTokensShareTheSessionsRefresh checks grant tokens share the sessions refresh.
func TestGrantTokensShareTheSessionsRefresh(t *testing.T) {
	f := newFixture(t)
	b := f.authorized(expiring())
	f.intoRefreshMargin()
	release := make(chan struct{})
	f.provider.OnRefresh(func(context.Context, string) (domain.Token, error) {
		<-release
		return token("ghu_new", "ghr_new"), nil
	})
	const grants = 4
	var wg sync.WaitGroup
	tokens := make(chan string, grants)
	for i := 0; i < grants; i++ {
		g := f.grant(b, false)
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok, err := g.Token(f.ctx())
			if err != nil {
				t.Error(err)
			}
			tokens <- tok
		}()
	}
	f.waitCall(githubauthtest.MethodRefresh)
	if !f.svc.WaitRefreshJoined(f.ctx(), b.cookie, grants) {
		t.Fatal("the grants did not share one refresh")
	}
	close(release)
	wg.Wait()
	close(tokens)
	for tok := range tokens {
		if tok != "ghu_new" {
			t.Fatalf("a grant got %q", tok)
		}
	}
	if n := f.provider.Count(githubauthtest.MethodRefresh); n != 1 {
		t.Fatalf("%d refreshes", n)
	}
}

// TestLateRefreshAfterLogoutRestoresNothing checks late refresh after logout restores nothing.
func TestLateRefreshAfterLogoutRestoresNothing(t *testing.T) {
	f := newFixture(t)
	b := f.authorized(expiring())
	f.intoRefreshMargin()
	release := make(chan struct{})
	f.provider.OnRefresh(func(context.Context, string) (domain.Token, error) {
		<-release
		return token("ghu_late", "ghr_late"), nil
	})
	g := f.grant(b, true)
	errs := make(chan error, 1)
	go func() {
		_, err := g.Token(context.Background())
		errs <- err
	}()
	f.waitCall(githubauthtest.MethodRefresh)
	if _, err := f.svc.Logout(b.cookies(), b.csrf); err != nil {
		t.Fatal(err)
	}
	if err := <-errs; !errors.Is(err, githubauth.ErrNotAuthorized) {
		t.Fatalf("Token during a logout = %v", err)
	}
	close(release)
	f.idle()
	if snap, _ := f.svc.Peek(b.cookie); snap.Status != githubauth.StatusUnauthenticated {
		t.Fatalf("a late refresh restored the authorization: %+v", snap)
	}
	if _, err := f.svc.Authorize(b.cookies(), b.csrf, true); !errors.Is(err, githubauth.ErrNotAuthorized) {
		t.Fatalf("Authorize after the late refresh = %v", err)
	}
}

// TestALateRefusedRefreshLeavesTheNextLogin checks GitHub refusing the refresh of
// an authorization that ended does not end the one of a login made since.
func TestALateRefusedRefreshLeavesTheNextLogin(t *testing.T) {
	f := newFixture(t)
	b := f.authorized(expiring())
	f.intoRefreshMargin()
	refuse := make(chan struct{})
	f.provider.OnRefresh(func(context.Context, string) (domain.Token, error) {
		<-refuse
		return domain.Token{}, domain.ErrBadRefreshToken
	})
	g := f.grant(b, true)
	go func() { _, _ = g.Token(context.Background()) }()
	f.waitCall(githubauthtest.MethodRefresh)
	if _, err := f.svc.Logout(b.cookies(), b.csrf); err != nil {
		t.Fatal(err)
	}
	f.authorize(b, token("ghu_new", "ghr_new"))
	close(refuse)
	f.idle()
	if tok, err := f.grant(b, true).Token(t.Context()); err != nil || tok != "ghu_new" {
		t.Fatalf("Token of the new login = %q, %v", tok, err)
	}
}

// TestPlantedSessionIsLostToThePlanterOnceJoined checks that whoever put
// its own session, with an attempt in progress, into the user's browser
// (cookies ignore ports) reaches nothing once the user joined the attempt:
// joining rotates the session away from the planted cookie.
func TestPlantedSessionIsLostToThePlanterOnceJoined(t *testing.T) {
	f := newFixture(t)
	f.provider.OnPoll(func(context.Context, string) (domain.Token, error) {
		return token(githubauthtest.AccessToken, githubauthtest.RefreshToken), nil
	})
	planter := f.newBrowser()
	planted := f.start(planter)
	// The user's page reads the planted session, then joins with the token
	// that read gave it, as the interface does.
	user := &browser{cookie: planter.cookie}
	f.open(user)
	joined := f.start(user)
	if joined.Snapshot.Attempt.ID != planted.Snapshot.Attempt.ID || joined.NewCookie == planter.cookie || joined.CSRFToken == planter.csrf {
		t.Fatalf("join = %+v", joined)
	}
	f.tick(5 * time.Second)
	f.waitAuthorized(user)
	refused := func(want error) {
		t.Helper()
		_, authorizeErr := f.svc.Authorize(planter.cookies(), planter.csrf, false)
		_, startErr := f.svc.StartAuthorization(planter.cookies(), planter.csrf)
		_, logoutErr := f.svc.Logout(planter.cookies(), planter.csrf)
		for _, err := range []error{authorizeErr, startErr, logoutErr} {
			if !errors.Is(err, want) {
				t.Fatalf("the planter's cookie = %v, want %v", err, want)
			}
		}
	}
	// Within the grace the old cookie is told to repeat, and learns nothing.
	refused(githubauth.ErrSessionRotated)
	if o, err := f.svc.OpenSession(planter.cookies()); !errors.Is(err, githubauth.ErrSessionRotated) || o.CSRFToken != "" || o.Snapshot.Status != 0 {
		t.Fatalf("the planter's cookie within the grace = %+v, %v", o, err)
	}
	f.clock.Advance(20 * time.Second)
	refused(githubauth.ErrSessionRequired)
	if o := f.open(planter); o.NewCookie == "" || o.Snapshot.Status != githubauth.StatusUnauthenticated || o.Snapshot.Attempt != nil {
		t.Fatalf("the planter's cookie after the grace opens %+v, want a new empty session", o)
	}
	if _, err := f.svc.Authorize(user.cookies(), user.csrf, true); err != nil {
		t.Fatalf("the user's own session = %v", err)
	}
}

// TestConcurrent401sShareOneRefresh checks concurrent401s share one refresh.
func TestConcurrent401sShareOneRefresh(t *testing.T) {
	f := newFixture(t)
	b := f.authorized(token("ghu_old", "ghr_old"))
	release := make(chan struct{})
	f.provider.OnRefresh(func(context.Context, string) (domain.Token, error) {
		<-release
		return token("ghu_new", "ghr_new"), nil
	})
	grants := []*githubauth.Grant{f.grant(b, false), f.grant(b, false)}
	for _, g := range grants {
		if tok, err := g.Token(f.ctx()); err != nil || tok != "ghu_old" {
			t.Fatalf("Token = %q, %v", tok, err)
		}
	}
	// Both operations meet a 401 with the same token at once.
	var wg sync.WaitGroup
	tokens := make(chan string, len(grants))
	for _, g := range grants {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok, err := g.Rejected(f.ctx())
			if err != nil {
				t.Error(err)
			}
			tokens <- tok
		}()
	}
	f.waitCall(githubauthtest.MethodRefresh)
	if !f.svc.WaitRefreshJoined(f.ctx(), b.cookie, len(grants)) {
		t.Fatal("the two 401s did not share one refresh")
	}
	close(release)
	wg.Wait()
	close(tokens)
	for tok := range tokens {
		if tok != "ghu_new" {
			t.Fatalf("a grant got %q after the refresh", tok)
		}
	}
	if n := f.provider.Count(githubauthtest.MethodRefresh); n != 1 {
		t.Fatalf("%d refreshes, want one", n)
	}
}

// TestSecondRejectionDuringTheForcedRefreshAbandonsIt checks that a second
// 401 while the first one's refresh is in flight drops the credentials and
// ends that refresh with a required re-authorization.
func TestSecondRejectionDuringTheForcedRefreshAbandonsIt(t *testing.T) {
	f := newFixture(t)
	b := f.authorized(token("ghu_one", "ghr_one"))
	f.provider.OnRefresh(func(ctx context.Context, _ string) (domain.Token, error) {
		<-ctx.Done()
		return domain.Token{}, ctx.Err()
	})
	g := f.grant(b, false)
	if _, err := g.Token(f.ctx()); err != nil {
		t.Fatal(err)
	}
	first := make(chan error, 1)
	go func() {
		_, err := g.Rejected(f.ctx())
		first <- err
	}()
	f.waitCall(githubauthtest.MethodRefresh)
	if _, err := g.Rejected(f.ctx()); !errors.Is(err, githubauth.ErrReauthorizationRequired) {
		t.Fatalf("second rejection = %v", err)
	}
	if err := <-first; !errors.Is(err, githubauth.ErrReauthorizationRequired) {
		t.Fatalf("the abandoned refresh's caller = %v", err)
	}
	snap, _ := f.svc.Peek(b.cookie)
	if snap.Status != githubauth.StatusReauthorizationRequired || f.provider.Count(githubauthtest.MethodRefresh) != 1 {
		t.Fatalf("after the second rejection = %+v, %d refreshes", snap, f.provider.Count(githubauthtest.MethodRefresh))
	}
}

// TestGrantTokenReportsARateLimitedRefresh checks that a grant whose token
// expired while refreshes are rate limited gets the remaining wait.
func TestGrantTokenReportsARateLimitedRefresh(t *testing.T) {
	f := newFixture(t)
	b := f.authorized(domain.Token{AccessToken: "ghu_one", RefreshToken: "ghr_one", ExpiresIn: time.Hour, RefreshTokenExpiresIn: 4380 * time.Hour})
	f.provider.OnRefresh(func(context.Context, string) (domain.Token, error) {
		return domain.Token{}, &domain.RateLimitError{RetryAfter: 10 * time.Minute}
	})
	g := f.grant(b, false)
	f.clock.Advance(time.Hour)
	var rl *githubauth.RateLimitedError
	if _, err := g.Token(f.ctx()); !errors.As(err, &rl) || rl.RetryAfter != 10*time.Minute {
		t.Fatalf("token during a rate limit = %v", err)
	}
	if _, err := g.Token(f.ctx()); !errors.As(err, &rl) || f.provider.Count(githubauthtest.MethodRefresh) != 1 {
		t.Fatalf("second token = %v after %d refreshes, want the wait and no new request", err, f.provider.Count(githubauthtest.MethodRefresh))
	}
	if g.Err() != nil {
		t.Fatalf("a rate limit ended the grant: %v", g.Err())
	}
}
