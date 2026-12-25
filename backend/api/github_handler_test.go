package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/orchestration/session"

	"heracles/backend/config"
	"heracles/backend/orchestration/githubauth"
	"heracles/backend/orchestration/githubauth/githubauthtest"
	"heracles/backend/orchestration/vcs"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
)

// Credentials the scripted provider hands out in these tests.
const (
	wireAccessToken  = "ghu_wire_access_token_0001"
	wireRefreshToken = "ghr_wire_refresh_token_0001"
)

// syncBuffer is a goroutine-safe log sink.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// wireLog records every exchange a client made: request URLs, response
// headers and bodies.
type wireLog struct {
	mu   sync.Mutex
	text strings.Builder
}

func (l *wireLog) add(s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.text.WriteString(s)
	l.text.WriteString("\n")
}

func (l *wireLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// browserTransport plays a browser: it adds the page's Origin (when set)
// and records each exchange.
type browserTransport struct {
	origin string
	log    *wireLog
}

func (t *browserTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.origin != "" {
		req.Header.Set("Origin", t.origin)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	t.log.add(fmt.Sprintf("%s %s -> %d %v %s", req.Method, req.URL, resp.StatusCode, resp.Header, body))
	return resp, nil
}

// authServer is the GitHub service behind the real handler, the exposure
// policy, and a real HTTP server, with a scripted provider and clock.
type authServer struct {
	t        *testing.T
	addr     string
	url      string
	clock    *githubauthtest.Clock
	provider *githubauthtest.Provider
	svc      *githubauth.Service
	logs     *syncBuffer
	wire     *wireLog
}

func newAuthServer(t *testing.T, state githubauth.IntegrationState, problems ...string) *authServer {
	t.Helper()
	return newAuthServerWith(t, state, nil, problems...)
}

// newAuthServerWith is newAuthServer that also serves VersionControlService
// over svc, with the same GitHub service resolving remote operations'
// sessions; nil serves no version control.
func newAuthServerWith(t *testing.T, state githubauth.IntegrationState, svc vcs.VersionControl, problems ...string) *authServer {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	s := &authServer{t: t, addr: srv.Listener.Addr().String(), clock: githubauthtest.NewClock(time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)), provider: githubauthtest.NewProvider(), logs: &syncBuffer{}, wire: &wireLog{}}
	s.url = "http://" + s.addr
	logger := slog.New(slog.NewTextHandler(s.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s.svc = githubauth.New(githubauth.Settings{
		State: state, Problems: problems, RetryLimit: 2, RetryBackoff: 2 * time.Second, RefreshMargin: 5 * time.Minute,
		RefreshRetryLimit: 1, SessionIdleTimeout: 2 * time.Hour, SessionMaxLifetime: 12 * time.Hour, MaxSessions: 8,
		SessionPollInterval: 5 * time.Second, AttemptPollInterval: 2 * time.Second, RotationGrace: 20 * time.Second,
		InstallationURL: "https://github.com/apps/heracles-example/installations/new",
	}, s.provider, s.clock, logger)
	ctrl := &fakeControl{
		listFn: func(context.Context) ([]session.Summary, error) { return nil, nil },
	}
	mux := http.NewServeMux()
	mux.Handle(NoStore(heraclesv1connect.NewGitHubServiceHandler(NewGitHubHandler(s.svc, logger))))
	mux.Handle(heraclesv1connect.NewControlServiceHandler(NewControlHandler(ctrl, 1024, logger)))
	if svc != nil {
		mux.Handle(heraclesv1connect.NewVersionControlServiceHandler(NewVersionControlHandler(svc, s.svc, logger)))
	}
	origins, hosts := config.API{AllowedOrigins: []string{s.url, "https://" + s.addr}}.AllowedOriginSet()
	srv.Config.Handler = NewOriginPolicy(origins, hosts, logger).Wrap(mux)
	srv.Start()
	t.Cleanup(func() {
		srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.svc.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
	})
	return s
}

// apiBrowser is one browser profile: a cookie jar, the page origin, and
// the CSRF token its tabs hold.
type apiBrowser struct {
	jar     *cookiejar.Jar
	client  *http.Client
	github  heraclesv1connect.GitHubServiceClient
	control heraclesv1connect.ControlServiceClient
	vcs     heraclesv1connect.VersionControlServiceClient
	csrf    string
}

// browser opens a profile whose pages have origin ("" for a non-browser
// client).
func (s *authServer) browser(origin string) *apiBrowser {
	s.t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		s.t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Transport: &browserTransport{origin: origin, log: s.wire}}
	return &apiBrowser{jar: jar, client: client, github: heraclesv1connect.NewGitHubServiceClient(client, s.url), control: heraclesv1connect.NewControlServiceClient(client, s.url), vcs: heraclesv1connect.NewVersionControlServiceClient(client, s.url)}
}

// tab is another tab of the same profile: same jar, its own client.
func (b *apiBrowser) tab(s *authServer) *apiBrowser {
	return &apiBrowser{jar: b.jar, client: b.client, github: heraclesv1connect.NewGitHubServiceClient(b.client, s.url), control: b.control}
}

// cookie is the profile's session cookie value.
func (s *authServer) cookie(b *apiBrowser) string {
	s.t.Helper()
	u, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, s.url, http.NoBody)
	for _, c := range b.jar.Cookies(u.URL) {
		if c.Name == SessionCookieName {
			return c.Value
		}
	}
	return ""
}

// open calls GetSession and keeps the CSRF token.
func (s *authServer) open(b *apiBrowser) *heraclesv1.GetSessionResponse {
	s.t.Helper()
	res, err := b.github.GetSession(context.Background(), connect.NewRequest(&heraclesv1.GetSessionRequest{}))
	if err != nil {
		s.t.Fatalf("GetSession: %v", err)
	}
	b.csrf = res.Msg.GetCsrfToken()
	return res.Msg
}

// withCSRF builds a request carrying b's CSRF token.
func withCSRF[T any](b *apiBrowser, msg *T) *connect.Request[T] {
	req := connect.NewRequest(msg)
	req.Header().Set(CSRFHeader, b.csrf)
	return req
}

// reasonOf extracts the GitHubError detail of err.
func reasonOf(t *testing.T, err error) (connect.Code, heraclesv1.GitHubErrorReason, int64) {
	t.Helper()
	var cerr *connect.Error
	if !errors.As(err, &cerr) {
		t.Fatalf("not a Connect error: %v", err)
	}
	for _, d := range cerr.Details() {
		v, derr := d.Value()
		if derr != nil {
			continue
		}
		if ge, ok := v.(*heraclesv1.GitHubError); ok {
			return cerr.Code(), ge.GetReason(), ge.GetRetryAfterSeconds()
		}
	}
	return cerr.Code(), heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_UNSPECIFIED, 0
}

// rawResponse is what a raw request exposes to a test: status, headers, and
// cookies. The body is read and closed by the helper, so no open response
// crosses the call boundary.
type rawResponse struct {
	status  int
	header  http.Header
	cookies []*http.Cookie
}

// rawGetSession posts GetSession as JSON with the given headers and returns
// its status, headers, and cookies.
func (s *authServer) rawGetSession(headers http.Header) rawResponse {
	s.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, s.url+"/heracles.v1.GitHubService/GetSession", strings.NewReader("{}"))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header[k] = v
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	return rawResponse{status: resp.StatusCode, header: resp.Header, cookies: resp.Cookies()}
}

func TestGitHubSessionCookieAttributesAndNoStore(t *testing.T) {
	s := newAuthServer(t, githubauth.IntegrationReady)
	resp := s.rawGetSession(http.Header{"Origin": {s.url}})
	if resp.status != http.StatusOK || len(resp.cookies) != 1 {
		t.Fatalf("GetSession = %d, cookies %v", resp.status, resp.cookies)
	}
	c := resp.cookies[0]
	if c.Name != SessionCookieName || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" || c.Secure || !c.Expires.IsZero() || c.MaxAge != 0 || len(c.Value) != 43 {
		t.Fatalf("cookie = %+v", c)
	}
	if resp.header.Get("Cache-Control") != "no-store" || resp.header.Get("Pragma") != "no-cache" {
		t.Fatalf("cache headers = %v", resp.header)
	}
	secure := s.rawGetSession(http.Header{"Origin": {"https://" + s.addr}})
	if len(secure.cookies) != 1 || !secure.cookies[0].Secure {
		t.Fatalf("cookie for an https origin = %+v", secure.cookies)
	}
	// A refusal is not cacheable either.
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, s.url+"/heracles.v1.GitHubService/StartAuthorization", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	refused, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = refused.Body.Close() }()
	if refused.StatusCode != http.StatusUnauthorized || refused.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("refusal = %d %v", refused.StatusCode, refused.Header)
	}
}

func TestGitHubSessionsAreIsolatedAndTabsShareThem(t *testing.T) {
	s := newAuthServer(t, githubauth.IntegrationReady)
	a, b := s.browser(s.url), s.browser(s.url)
	ra, rb := s.open(a), s.open(b)
	if ra.GetCsrfToken() == "" || ra.GetCsrfToken() == rb.GetCsrfToken() || s.cookie(a) == s.cookie(b) {
		t.Fatal("two profiles share a session")
	}
	tab := a.tab(s)
	if r := s.open(tab); r.GetCsrfToken() != ra.GetCsrfToken() {
		t.Fatalf("a second tab got another session: %+v", r)
	}
	start, err := a.github.StartAuthorization(context.Background(), withCSRF(a, &heraclesv1.StartAuthorizationRequest{}))
	if err != nil {
		t.Fatalf("StartAuthorization: %v", err)
	}
	if got := s.open(b); got.GetSession().GetStatus() != heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_UNAUTHENTICATED || got.GetSession().GetAttempt() != nil {
		t.Fatalf("the other profile saw the attempt: %+v", got.GetSession())
	}
	// The other tab of the same profile sees it, with the rotated token.
	if got := s.open(tab); got.GetSession().GetAttempt().GetAttemptId() != start.Msg.GetSession().GetAttempt().GetAttemptId() || got.GetCsrfToken() != start.Msg.GetCsrfToken() {
		t.Fatalf("the second tab did not follow the rotation: %+v", got)
	}
}

func TestGitHubRefusalsCarryCodesAndReasons(t *testing.T) {
	s := newAuthServer(t, githubauth.IntegrationReady)
	b := s.browser(s.url)
	_, err := b.github.StartAuthorization(context.Background(), connect.NewRequest(&heraclesv1.StartAuthorizationRequest{}))
	if code, reason, _ := reasonOf(t, err); code != connect.CodeUnauthenticated || reason != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_SESSION_REQUIRED {
		t.Fatalf("no session = %v %v", code, reason)
	}
	s.open(b)
	_, err = b.github.CancelAuthorization(context.Background(), withCSRF(b, &heraclesv1.CancelAuthorizationRequest{AttemptId: "nope"}))
	if code, reason, _ := reasonOf(t, err); code != connect.CodeNotFound || reason != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_ATTEMPT_NOT_FOUND {
		t.Fatalf("unknown attempt = %v %v", code, reason)
	}
	for name, token := range map[string]string{"missing": "", "wrong": "x"} {
		b.csrf = token
		_, err := b.github.Logout(context.Background(), withCSRF(b, &heraclesv1.LogoutRequest{}))
		if code, reason, _ := reasonOf(t, err); code != connect.CodePermissionDenied || reason != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_CSRF_INVALID {
			t.Fatalf("%s CSRF = %v %v", name, code, reason)
		}
	}
	// A cookie the server never issued is replaced, never adopted.
	forged := strings.Repeat("A", 43)
	resp := s.rawGetSession(http.Header{"Origin": {s.url}, "Cookie": {SessionCookieName + "=" + forged}})
	if len(resp.cookies) != 1 || resp.cookies[0].Value == forged {
		t.Fatalf("forged cookie = %+v", resp.cookies)
	}
}

func TestGitHubDeviceFlowOverTheWire(t *testing.T) {
	s := newAuthServer(t, githubauth.IntegrationReady)
	s.provider.OnPoll(func(context.Context, string) (githubauthtest.Token, error) {
		return githubauthtest.Token{AccessToken: wireAccessToken, RefreshToken: wireRefreshToken, ExpiresIn: 8 * time.Hour}, nil
	})
	b := s.browser(s.url)
	opened := s.open(b)
	oldCookie, oldCSRF := s.cookie(b), b.csrf
	if opened.GetSession().GetIntegration().GetAuthorizationsUrl() != "https://github.com/settings/apps/authorizations" || opened.GetSession().GetIntegration().GetInstallationUrl() != "https://github.com/apps/heracles-example/installations/new" || opened.GetSession().GetSessionPollIntervalMs() != 5000 || opened.GetSession().GetAttemptPollIntervalMs() != 2000 {
		t.Fatalf("session = %+v", opened.GetSession())
	}
	start, err := b.github.StartAuthorization(context.Background(), withCSRF(b, &heraclesv1.StartAuthorizationRequest{}))
	if err != nil {
		t.Fatalf("StartAuthorization: %v", err)
	}
	att := start.Msg.GetSession().GetAttempt()
	if att.GetStatus() != heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_AWAITING_USER || att.GetUserCode() != githubauthtest.UserCode || att.GetVerificationUri() != "https://github.com/login/device" || att.GetExpiresAt() == nil {
		t.Fatalf("attempt = %+v", att)
	}
	if s.cookie(b) == oldCookie || start.Msg.GetCsrfToken() == oldCSRF || start.Msg.GetSession().GetStateVersion() <= opened.GetSession().GetStateVersion() {
		t.Fatal("the session was not rotated")
	}
	b.csrf = start.Msg.GetCsrfToken()
	// Every later read carries the same attempt, code included: a reloaded
	// page shows it again.
	if again := s.open(b).GetSession().GetAttempt(); !proto.Equal(again, att) {
		t.Fatalf("attempt after a reload = %+v, want %+v", again, att)
	}
	// A tab's request still carrying the old cookie is told to repeat.
	resp := s.rawGetSession(http.Header{"Origin": {s.url}, "Cookie": {SessionCookieName + "=" + oldCookie}})
	if resp.status != http.StatusConflict || len(resp.cookies) != 0 {
		t.Fatalf("old cookie = %d (cookies %v), want 409 ABORTED and no new cookie", resp.status, resp.cookies)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if !s.clock.WaitForWaiters(ctx, 1) {
		t.Fatal("the attempt worker is not polling")
	}
	s.clock.Advance(5 * time.Second)
	var session *heraclesv1.GitHubSession
	for session.GetStatus() != heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_AUTHORIZED {
		session = s.open(b).GetSession()
		if session.GetStatus() == heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_AUTHORIZED {
			break
		}
		select {
		case <-time.After(time.Millisecond):
		case <-ctx.Done():
			t.Fatalf("never authorized: %+v", session)
		}
	}
	acct := session.GetAccount()
	if acct.GetId() != githubauthtest.UserID || acct.GetLogin() != githubauthtest.UserLogin || acct.GetProfileUrl() != "https://github.com/octocat" || acct.GetVerifiedAt() == nil || session.GetAuthorizedAt() == nil {
		t.Fatalf("account = %+v", acct)
	}
	if ended := session.GetAttempt(); ended.GetAttemptId() != att.GetAttemptId() || ended.GetStatus() != heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_AUTHORIZED {
		t.Fatalf("attempt after the authorization = %+v", ended)
	}
	if _, err := b.github.VerifyAccount(context.Background(), withCSRF(b, &heraclesv1.VerifyAccountRequest{})); err != nil {
		t.Fatalf("VerifyAccount: %v", err)
	}
	out, err := b.github.Logout(context.Background(), withCSRF(b, &heraclesv1.LogoutRequest{}))
	if err != nil || out.Msg.GetSession().GetStatus() != heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_UNAUTHENTICATED || out.Msg.GetSession().GetAccount() != nil {
		t.Fatalf("Logout = %+v, %v", out, err)
	}
	_, err = b.github.VerifyAccount(context.Background(), withCSRF(b, &heraclesv1.VerifyAccountRequest{}))
	if code, reason, _ := reasonOf(t, err); code != connect.CodeFailedPrecondition || reason != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_NOT_AUTHORIZED {
		t.Fatalf("verify after logout = %v %v", code, reason)
	}
	// Nothing that crossed the wire, and nothing logged, carries a
	// credential; no request put one in a URL.
	for where, text := range map[string]string{"wire": s.wire.String(), "logs": s.logs.String()} {
		for _, secret := range []string{wireAccessToken, wireRefreshToken, githubauthtest.DeviceCode} {
			if strings.Contains(text, secret) {
				t.Fatalf("%s carries %q:\n%s", where, secret, text)
			}
		}
	}
	if strings.Contains(s.logs.String(), oldCookie) || strings.Contains(s.logs.String(), b.csrf) {
		t.Fatal("a cookie or CSRF token reached the logs")
	}
}

func TestGitHubCancelOverTheWire(t *testing.T) {
	s := newAuthServer(t, githubauth.IntegrationReady)
	b := s.browser(s.url)
	s.open(b)
	start, err := b.github.StartAuthorization(context.Background(), withCSRF(b, &heraclesv1.StartAuthorizationRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	b.csrf = start.Msg.GetCsrfToken()
	res, err := b.github.CancelAuthorization(context.Background(), withCSRF(b, &heraclesv1.CancelAuthorizationRequest{AttemptId: start.Msg.GetSession().GetAttempt().GetAttemptId()}))
	if err != nil {
		t.Fatalf("CancelAuthorization: %v", err)
	}
	if att := res.Msg.GetSession().GetAttempt(); att.GetStatus() != heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_CANCELLED || att.GetFailure() != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_CANCELLED {
		t.Fatalf("cancelled attempt = %+v", att)
	}
}

func TestGitHubRateLimitDetail(t *testing.T) {
	s := newAuthServer(t, githubauth.IntegrationReady)
	s.provider.OnPoll(func(context.Context, string) (githubauthtest.Token, error) {
		return githubauthtest.Token{AccessToken: wireAccessToken}, nil
	})
	b := s.browser(s.url)
	s.open(b)
	start, err := b.github.StartAuthorization(context.Background(), withCSRF(b, &heraclesv1.StartAuthorizationRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	b.csrf = start.Msg.GetCsrfToken()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if !s.clock.WaitForWaiters(ctx, 1) {
		t.Fatal("no worker")
	}
	s.clock.Advance(5 * time.Second)
	for s.open(b).GetSession().GetStatus() != heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_AUTHORIZED {
		select {
		case <-time.After(time.Millisecond):
		case <-ctx.Done():
			t.Fatal("never authorized")
		}
	}
	s.provider.OnUser(func(context.Context, string) (githubauthtest.User, error) {
		return githubauthtest.User{}, &githubauthtest.RateLimitError{RetryAfter: 42*time.Second + 400*time.Millisecond}
	})
	_, err = b.github.VerifyAccount(context.Background(), withCSRF(b, &heraclesv1.VerifyAccountRequest{}))
	if code, reason, wait := reasonOf(t, err); code != connect.CodeResourceExhausted || reason != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_RATE_LIMITED || wait != 43 {
		t.Fatalf("rate limit = %v %v %d", code, reason, wait)
	}
}

func TestGitHubIntegrationNotReadyOverTheWire(t *testing.T) {
	for state, want := range map[githubauth.IntegrationState]struct {
		wire   heraclesv1.GitHubIntegrationState
		reason heraclesv1.GitHubErrorReason
	}{
		githubauth.IntegrationDisabled:    {heraclesv1.GitHubIntegrationState_GIT_HUB_INTEGRATION_STATE_DISABLED, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_INTEGRATION_DISABLED},
		githubauth.IntegrationUnavailable: {heraclesv1.GitHubIntegrationState_GIT_HUB_INTEGRATION_STATE_UNAVAILABLE, heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_INSECURE_CONFIGURATION},
	} {
		s := newAuthServer(t, state, "api.address must bind a loopback IP literal")
		resp := s.rawGetSession(http.Header{"Origin": {s.url}})
		if len(resp.cookies) != 0 {
			t.Fatalf("state %v set a cookie", state)
		}
		b := s.browser(s.url)
		got := s.open(b)
		if got.GetSession().GetIntegration().GetState() != want.wire || got.GetCsrfToken() != "" || got.GetSession().GetStatus() != heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_UNSPECIFIED {
			t.Fatalf("state %v: %+v", state, got)
		}
		if state == githubauth.IntegrationUnavailable && len(got.GetSession().GetIntegration().GetProblems()) != 1 {
			t.Fatalf("problems = %v", got.GetSession().GetIntegration().GetProblems())
		}
		_, err := b.github.StartAuthorization(context.Background(), withCSRF(b, &heraclesv1.StartAuthorizationRequest{}))
		if code, reason, _ := reasonOf(t, err); code != connect.CodeFailedPrecondition || reason != want.reason {
			t.Fatalf("state %v: Start = %v %v", state, code, reason)
		}
	}
}

// TestOriginPolicyGuardsPrivilegedAPIs checks the policy in front of a real
// privileged service, not only the GitHub one: a page on another origin is
// refused, a page on an allowed origin and a local non-browser client are
// not.
func TestOriginPolicyGuardsPrivilegedAPIs(t *testing.T) {
	s := newAuthServer(t, githubauth.IntegrationReady)
	hostile := s.browser("https://evil.example")
	_, err := hostile.control.List(context.Background(), connect.NewRequest(&heraclesv1.ListRequest{}))
	var cerr *connect.Error
	if !errors.As(err, &cerr) || cerr.Code() != connect.CodePermissionDenied || !strings.Contains(cerr.Message(), "origin not allowed") {
		t.Fatalf("hostile page = %v", err)
	}
	if _, err := hostile.github.GetSession(context.Background(), connect.NewRequest(&heraclesv1.GetSessionRequest{})); !errors.As(err, &cerr) || cerr.Code() != connect.CodePermissionDenied {
		t.Fatalf("hostile bootstrap = %v", err)
	}
	for name, b := range map[string]*apiBrowser{"allowed page": s.browser(s.url), "local client": s.browser("")} {
		if _, err := b.control.List(context.Background(), connect.NewRequest(&heraclesv1.ListRequest{})); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, s.url+"/heracles.v1.ControlService/List", strings.NewReader("{}"))
	req.Host = "rebound.example:" + strings.Split(s.addr, ":")[1]
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("rebinding host = %d", resp.StatusCode)
	}
}

func TestGitHubErrorMapping(t *testing.T) {
	for _, c := range githubErrors {
		err := githubError(fmt.Errorf("wrapped: %w", c.err), "", http.Header{})
		if code, reason, _ := reasonOf(t, err); code != c.code || reason != c.reason {
			t.Fatalf("%v = %v %v, want %v %v", c.err, code, reason, c.code, c.reason)
		}
	}
	for err, want := range map[error]connect.Code{context.Canceled: connect.CodeCanceled, context.DeadlineExceeded: connect.CodeDeadlineExceeded, errors.New("other"): connect.CodeInternal} {
		var cerr *connect.Error
		if !errors.As(githubError(err, "", http.Header{}), &cerr) || cerr.Code() != want {
			t.Fatalf("%v = %v, want %v", err, cerr, want)
		}
	}
	// A refusal after a rotation still hands the browser the new cookie.
	var cerr *connect.Error
	if !errors.As(githubError(context.Canceled, "new-cookie", http.Header{}), &cerr) || !strings.Contains(cerr.Meta().Get("Set-Cookie"), "new-cookie") {
		t.Fatal("the rotated cookie was dropped from the refusal")
	}
	if toProtoGitHubAttempt(nil) != nil || optionalTimestamp(time.Time{}) != nil {
		t.Fatal("empty values are not left unset")
	}
	if integrationStateToProto[0] != heraclesv1.GitHubIntegrationState_GIT_HUB_INTEGRATION_STATE_UNSPECIFIED || authStatusToProto[0] != heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_UNSPECIFIED || attemptStatusToProto[0] != heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_UNSPECIFIED {
		t.Fatal("an unknown state is not UNSPECIFIED")
	}
	for _, st := range []githubauth.AttemptStatus{githubauth.AttemptRequestingCode, githubauth.AttemptVerifying, githubauth.AttemptDenied, githubauth.AttemptExpired, githubauth.AttemptFailed} {
		if attemptStatusToProto[st] == heraclesv1.GitHubAttemptStatus_GIT_HUB_ATTEMPT_STATUS_UNSPECIFIED {
			t.Fatalf("attempt status %d unmapped", st)
		}
	}
	if authStatusToProto[githubauth.StatusReauthorizationRequired] == heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_UNSPECIFIED {
		t.Fatal("reauthorization unmapped")
	}
}
