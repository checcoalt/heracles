package github

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// Secrets the fake GitHub hands out; no error message may ever contain one.
const (
	testClientID     = "Iv23liTestClient0001"
	testDeviceCode   = "3584d83530557fdd1f46af8289938c8ef79f9dc5"
	testAccessToken  = "ghu_fixture_access_token_0001"
	testRefreshToken = "ghr_fixture_refresh_token_0001"
	testDescription  = "SECRET-PROVIDER-DESCRIPTION"
)

// recorded is one request the fake transport saw.
type recorded struct {
	method string
	url    string
	header http.Header
	body   string
}

// fakeTransport answers every request with respond and records it.
type fakeTransport struct {
	mu       sync.Mutex
	requests []recorded
	respond  func(req *http.Request) (*http.Response, error)
}

// RoundTrip records or answers req as the test configured.
func (f *fakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
	}
	f.mu.Lock()
	f.requests = append(f.requests, recorded{method: req.Method, url: req.URL.String(), header: req.Header.Clone(), body: string(body)})
	f.mu.Unlock()
	return f.respond(req)
}

// seen returns the recorded requests.
func (f *fakeTransport) seen() []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recorded(nil), f.requests...)
}

// jsonHeader builds a JSON content-type header with the given extra pairs.
func jsonHeader(headers ...string) http.Header {
	h := http.Header{"Content-Type": {"application/json"}}
	for i := 0; i+1 < len(headers); i += 2 {
		h.Set(headers[i], headers[i+1])
	}
	return h
}

// newTestClient builds a Client over a transport that answers every request
// with a fresh JSON response built from status, body and header pairs. Each
// request gets its own body, and the response is constructed inside the
// transport rather than handed in by the test, so no response value ever
// crosses a test's own scope.
func newTestClient(t *testing.T, status int, body string, headers ...string) (*Client, *fakeTransport) {
	t.Helper()
	return newTestClientFunc(t, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: jsonHeader(headers...), Body: io.NopCloser(strings.NewReader(body))}, nil
	})
}

// newTestClientFunc builds a Client over a transport that answers with respond,
// for the few tests that need a transport error or a hand-built body.
func newTestClientFunc(t *testing.T, respond func(*http.Request) (*http.Response, error)) (*Client, *fakeTransport) {
	t.Helper()
	ft := &fakeTransport{respond: respond}
	c, err := New(Options{
		ClientID:            testClientID,
		RequestTimeout:      time.Second,
		MaxResponseBytes:    4096,
		ListingMaxBytes:     1 << 20,
		PullRequestMaxBytes: 1 << 20,
		MessageMaxBytes:     200,
		Transport:           ft,
		Now:                 func() time.Time { return time.Unix(1_700_000_000, 0) },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c, ft
}

// assertNoSecrets fails when err's message carries any secret or provider
// text.
func assertNoSecrets(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	for _, secret := range []string{testDeviceCode, testAccessToken, testRefreshToken, testDescription, testClientID} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error %q leaks %q", err, secret)
		}
	}
}

// formOf decodes a recorded form body.
func formOf(t *testing.T, r recorded) url.Values {
	t.Helper()
	v, err := url.ParseQuery(r.body)
	if err != nil {
		t.Fatalf("body %q is not a form: %v", r.body, err)
	}
	return v
}

// TestNewValidatesOptions covers: new validates options.
func TestNewValidatesOptions(t *testing.T) {
	if _, err := New(Options{RequestTimeout: time.Second, MaxResponseBytes: 1, ListingMaxBytes: 1, PullRequestMaxBytes: 1, MessageMaxBytes: 1}); err == nil {
		t.Fatal("missing client ID accepted")
	}
	if _, err := New(Options{ClientID: "x", MaxResponseBytes: 1, ListingMaxBytes: 1, PullRequestMaxBytes: 1, MessageMaxBytes: 1}); err == nil {
		t.Fatal("zero timeout accepted")
	}
	if _, err := New(Options{ClientID: "x", RequestTimeout: time.Second}); err == nil {
		t.Fatal("zero response limit accepted")
	}
	c, err := New(Options{ClientID: "x", RequestTimeout: time.Second, MaxResponseBytes: 1, ListingMaxBytes: 1, PullRequestMaxBytes: 1, MessageMaxBytes: 1})
	if err != nil {
		t.Fatalf("New with the production transport: %v", err)
	}
	if _, ok := c.http.Transport.(*http.Transport); !ok || c.now == nil {
		t.Fatalf("production defaults not applied: %T", c.http.Transport)
	}
}

// TestRequestDeviceCode covers: request device code.
func TestRequestDeviceCode(t *testing.T) {
	c, ft := newTestClient(t, 200, `{"device_code":"`+testDeviceCode+`","user_code":"WDJB-MJHT","verification_uri":"https://github.com/login/device","expires_in":900,"interval":5}`)
	da, err := c.RequestDeviceCode(context.Background())
	if err != nil {
		t.Fatalf("RequestDeviceCode: %v", err)
	}
	want := DeviceAuthorization{DeviceCode: testDeviceCode, UserCode: "WDJB-MJHT", ExpiresIn: 900 * time.Second, Interval: 5 * time.Second}
	if da != want {
		t.Fatalf("device authorization = %+v, want %+v", da, want)
	}
	reqs := ft.seen()
	if len(reqs) != 1 || reqs[0].method != http.MethodPost || reqs[0].url != deviceCodeURL {
		t.Fatalf("requests = %+v", reqs)
	}
	h := reqs[0].header
	if h.Get("Accept") != "application/json" || h.Get("Content-Type") != "application/x-www-form-urlencoded" || h.Get("User-Agent") != userAgent || h.Get("Authorization") != "" {
		t.Fatalf("headers = %v", h)
	}
	if f := formOf(t, reqs[0]); f.Get("client_id") != testClientID || len(f) != 1 {
		t.Fatalf("form = %v", f)
	}
}

// TestRequestDeviceCodeDefaultsAndRefusals covers: request device code defaults and refusals.
func TestRequestDeviceCodeDefaultsAndRefusals(t *testing.T) {
	ok := func(fields string) string {
		return `{"device_code":"` + testDeviceCode + `","user_code":"WDJB-MJHT","verification_uri":"https://github.com/login/device","expires_in":900` + fields + `}`
	}
	for name, body := range map[string]string{"absent": ok(""), "zero": ok(`,"interval":0`)} {
		c, _ := newTestClient(t, 200, body)
		da, err := c.RequestDeviceCode(context.Background())
		if err != nil || da.Interval != defaultPollInterval {
			t.Fatalf("interval %s = %v, %v; want the protocol default", name, da.Interval, err)
		}
	}
	invalidBodies := map[string]string{
		"not json":           `<html>`,
		"negative interval":  ok(`,"interval":-1`),
		"no device code":     `{"user_code":"WDJB-MJHT","verification_uri":"https://github.com/login/device","expires_in":900}`,
		"spaced device code": `{"device_code":"a b","user_code":"WDJB-MJHT","verification_uri":"https://github.com/login/device","expires_in":900}`,
		"no user code":       `{"device_code":"x","verification_uri":"https://github.com/login/device","expires_in":900}`,
		"bad user code":      `{"device_code":"x","user_code":"<script>","verification_uri":"https://github.com/login/device","expires_in":900}`,
		"foreign uri":        `{"device_code":"x","user_code":"WDJB-MJHT","verification_uri":"https://evil.example/login/device","expires_in":900}`,
		"http uri":           `{"device_code":"x","user_code":"WDJB-MJHT","verification_uri":"http://github.com/login/device","expires_in":900}`,
		"longer uri":         `{"device_code":"x","user_code":"WDJB-MJHT","verification_uri":"https://github.com/login/device/evil","expires_in":900}`,
		"no expiry":          `{"device_code":"x","user_code":"WDJB-MJHT","verification_uri":"https://github.com/login/device"}`,
		"zero expiry":        `{"device_code":"x","user_code":"WDJB-MJHT","verification_uri":"https://github.com/login/device","expires_in":0}`,
	}
	for name, body := range invalidBodies {
		t.Run(name, func(t *testing.T) {
			c, _ := newTestClient(t, 200, body)
			if _, err := c.RequestDeviceCode(context.Background()); !errors.Is(err, ErrInvalidResponse) {
				t.Fatalf("%v, want ErrInvalidResponse", err)
			}
		})
	}
	oauth := map[string]error{
		`{"error":"device_flow_disabled","error_description":"` + testDescription + `"}`:         ErrDeviceFlowDisabled,
		`{"error":"incorrect_client_credentials","error_description":"` + testDescription + `"}`: ErrClientRejected,
	}
	for body, want := range oauth {
		c, _ := newTestClient(t, 200, body)
		_, err := c.RequestDeviceCode(context.Background())
		if !errors.Is(err, want) {
			t.Fatalf("%s: %v, want %v", body, err, want)
		}
		assertNoSecrets(t, err)
	}
	c, _ := newTestClient(t, 200, `{"error":"Weird Code!","error_description":"`+testDescription+`"}`)
	_, err := c.RequestDeviceCode(context.Background())
	var oe *OAuthError
	if !errors.As(err, &oe) || oe.Code != "unknown" {
		t.Fatalf("unrecognized code = %v, want OAuthError unknown", err)
	}
	assertNoSecrets(t, err)
}

// TestPollAccessTokenOutcomes covers: poll access token outcomes.
func TestPollAccessTokenOutcomes(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
		check  func(error) bool
	}{
		"pending":          {200, `{"error":"authorization_pending"}`, func(e error) bool { return errors.Is(e, ErrAuthorizationPending) }},
		"expired":          {200, `{"error":"expired_token"}`, func(e error) bool { return errors.Is(e, ErrExpiredToken) }},
		"token expired":    {200, `{"error":"token_expired"}`, func(e error) bool { return errors.Is(e, ErrExpiredToken) }},
		"denied":           {200, `{"error":"access_denied"}`, func(e error) bool { return errors.Is(e, ErrAccessDenied) }},
		"flow disabled":    {200, `{"error":"device_flow_disabled"}`, func(e error) bool { return errors.Is(e, ErrDeviceFlowDisabled) }},
		"client rejected":  {200, `{"error":"incorrect_client_credentials"}`, func(e error) bool { return errors.Is(e, ErrClientRejected) }},
		"bad device code":  {200, `{"error":"incorrect_device_code"}`, isOAuth("incorrect_device_code")},
		"bad grant":        {200, `{"error":"unsupported_grant_type"}`, isOAuth("unsupported_grant_type")},
		"error with 400":   {400, `{"error":"access_denied"}`, func(e error) bool { return errors.Is(e, ErrAccessDenied) }},
		"400 without body": {400, `{}`, func(e error) bool { return errors.Is(e, ErrInvalidResponse) }},
		"no access token":  {200, `{"token_type":"bearer"}`, func(e error) bool { return errors.Is(e, ErrInvalidResponse) }},
		"not bearer":       {200, `{"access_token":"` + testAccessToken + `","token_type":"mac"}`, func(e error) bool { return errors.Is(e, ErrInvalidResponse) }},
		"zero expiry":      {200, `{"access_token":"` + testAccessToken + `","expires_in":0}`, func(e error) bool { return errors.Is(e, ErrInvalidResponse) }},
		"bad refresh":      {200, `{"access_token":"` + testAccessToken + `","refresh_token":"a b"}`, func(e error) bool { return errors.Is(e, ErrInvalidResponse) }},
		"bad refresh life": {200, `{"access_token":"` + testAccessToken + `","refresh_token":"` + testRefreshToken + `","refresh_token_expires_in":-5}`, func(e error) bool { return errors.Is(e, ErrInvalidResponse) }},
		"html":             {200, `<html>oops</html>`, func(e error) bool { return errors.Is(e, ErrInvalidResponse) }},
		"server error":     {502, `{"error":"x"}`, func(e error) bool { return errors.Is(e, ErrUnavailable) }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			cl, _ := newTestClient(t, c.status, c.body)
			_, err := cl.PollAccessToken(context.Background(), testDeviceCode)
			if !c.check(err) {
				t.Fatalf("unexpected error %v", err)
			}
			assertNoSecrets(t, err)
		})
	}
	for body, want := range map[string]time.Duration{`{"error":"slow_down","interval":10}`: 10 * time.Second, `{"error":"slow_down"}`: 0} {
		cl, _ := newTestClient(t, 200, body)
		_, err := cl.PollAccessToken(context.Background(), testDeviceCode)
		var sd *SlowDownError
		if !errors.As(err, &sd) || sd.Interval != want {
			t.Fatalf("%s: %v, want slow down with %s", body, err, want)
		}
	}
}

// isOAuth matches an *OAuthError with code.
func isOAuth(code string) func(error) bool {
	return func(e error) bool {
		var oe *OAuthError
		return errors.As(e, &oe) && oe.Code == code
	}
}

// TestPollAccessTokenSuccess covers: poll access token success.
func TestPollAccessTokenSuccess(t *testing.T) {
	c, ft := newTestClient(t, 200, `{"access_token":"`+testAccessToken+`","expires_in":28800,"refresh_token":"`+testRefreshToken+`","refresh_token_expires_in":15897600,"token_type":"bearer","scope":""}`)
	tok, err := c.PollAccessToken(context.Background(), testDeviceCode)
	if err != nil {
		t.Fatalf("PollAccessToken: %v", err)
	}
	want := Token{AccessToken: testAccessToken, RefreshToken: testRefreshToken, ExpiresIn: 8 * time.Hour, RefreshTokenExpiresIn: 15897600 * time.Second}
	if tok != want {
		t.Fatalf("token = %+v, want %+v", tok, want)
	}
	r := ft.seen()[0]
	f := formOf(t, r)
	if r.url != accessTokenURL || f.Get("client_id") != testClientID || f.Get("device_code") != testDeviceCode || f.Get("grant_type") != deviceGrantType || f.Has("client_secret") {
		t.Fatalf("request = %s %v", r.url, f)
	}
	if strings.Contains(r.url, testDeviceCode) || strings.Contains(r.url, "?") {
		t.Fatalf("a credential reached the URL: %s", r.url)
	}

	// Token expiration disabled on the app: no refresh token, no expiry.
	c, _ = newTestClient(t, 200, `{"access_token":"`+testAccessToken+`","token_type":"bearer","scope":"","refresh_token":""}`)
	tok, err = c.PollAccessToken(context.Background(), testDeviceCode)
	if err != nil || tok != (Token{AccessToken: testAccessToken}) {
		t.Fatalf("non-expiring token = %+v, %v", tok, err)
	}
}

// TestRefreshAccessToken covers: refresh access token.
func TestRefreshAccessToken(t *testing.T) {
	c, ft := newTestClient(t, 200, `{"access_token":"ghu_new","expires_in":28800,"refresh_token":"ghr_new","refresh_token_expires_in":15897600,"token_type":"bearer"}`)
	tok, err := c.RefreshAccessToken(context.Background(), testRefreshToken)
	if err != nil || tok.AccessToken != "ghu_new" || tok.RefreshToken != "ghr_new" {
		t.Fatalf("refresh = %+v, %v", tok, err)
	}
	f := formOf(t, ft.seen()[0])
	if f.Get("grant_type") != refreshGrantType || f.Get("refresh_token") != testRefreshToken || f.Get("client_id") != testClientID || f.Has("client_secret") || len(f) != 3 {
		t.Fatalf("refresh form = %v", f)
	}
	for _, status := range []int{200, 400} {
		c, _ := newTestClient(t, status, `{"error":"bad_refresh_token","error_description":"`+testDescription+`"}`)
		_, err := c.RefreshAccessToken(context.Background(), testRefreshToken)
		if !errors.Is(err, ErrBadRefreshToken) {
			t.Fatalf("bad refresh token with %d = %v", status, err)
		}
		assertNoSecrets(t, err)
	}
}

// TestAuthenticatedUser covers: authenticated user.
func TestAuthenticatedUser(t *testing.T) {
	c, ft := newTestClient(t, 200, `{"id":583231,"login":"octocat","name":"The Octocat","html_url":"https://evil.example/x","type":"User"}`)
	u, err := c.AuthenticatedUser(context.Background(), testAccessToken)
	if err != nil {
		t.Fatalf("AuthenticatedUser: %v", err)
	}
	if u != (User{Login: "octocat", Name: "The Octocat", ProfileURL: "https://github.com/octocat"}) {
		t.Fatalf("user = %+v (the profile URL must come from the login, not the response)", u)
	}
	r := ft.seen()[0]
	if r.method != http.MethodGet || r.url != userURL || r.header.Get("Authorization") != "Bearer "+testAccessToken || r.header.Get("X-GitHub-Api-Version") != apiVersion || r.header.Get("Accept") != "application/vnd.github+json" || r.header.Get("User-Agent") != userAgent {
		t.Fatalf("request = %+v", r)
	}
	if strings.Contains(r.url, testAccessToken) {
		t.Fatal("the access token reached the URL")
	}
	// An account an enterprise manages carries its short code.
	c, _ = newTestClient(t, 200, `{"id":8,"login":"mona-cat_octo","name":null}`)
	if u, err := c.AuthenticatedUser(context.Background(), testAccessToken); err != nil || u.Login != "mona-cat_octo" {
		t.Fatalf("managed user = %+v, %v", u, err)
	}
	c, _ = newTestClient(t, 200, `{"id":7,"login":"no-name","name":null}`)
	if u, err := c.AuthenticatedUser(context.Background(), testAccessToken); err != nil || u.Name != "" || u.Login != "no-name" {
		t.Fatalf("null name = %+v, %v", u, err)
	}
	for name, body := range map[string]string{
		"not json":  `[`,
		"no login":  `{"name":"The Octocat"}`,
		"bad login": `{"login":"octo cat"}`,
	} {
		c, _ := newTestClient(t, 200, body)
		if _, err := c.AuthenticatedUser(context.Background(), testAccessToken); !errors.Is(err, ErrInvalidResponse) {
			t.Fatalf("%s: %v, want ErrInvalidResponse", name, err)
		}
	}
}

// TestAuthenticatedUserStatuses covers: authenticated user statuses.
func TestAuthenticatedUserStatuses(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cases := map[string]struct {
		status  int
		body    string
		headers []string
		check   func(error) bool
	}{
		"401":               {401, `{"message":"` + testDescription + `"}`, nil, func(e error) bool { return errors.Is(e, ErrUnauthorized) }},
		"403 plain":         {403, `{"message":"` + testDescription + `"}`, nil, func(e error) bool { return errors.Is(e, ErrForbidden) }},
		"403 remaining 0":   {403, `{}`, []string{"X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "1700000042"}, waitIs(42 * time.Second)},
		"403 remaining 0 x": {403, `{}`, []string{"X-RateLimit-Remaining", "0"}, waitIs(defaultRateLimitWait)},
		"403 retry-after":   {403, `{}`, []string{"Retry-After", "17"}, waitIs(17 * time.Second)},
		"429 retry-after":   {429, `{}`, []string{"Retry-After", "30"}, waitIs(30 * time.Second)},
		"429 date":          {429, `{}`, []string{"Retry-After", now.Add(90 * time.Second).UTC().Format(http.TimeFormat)}, waitIs(90 * time.Second)},
		"429 past reset":    {429, `{}`, []string{"X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "1600000000"}, waitIs(0)},
		"429 bare":          {429, `{}`, nil, waitIs(defaultRateLimitWait)},
		"500":               {500, `oops`, nil, func(e error) bool { return errors.Is(e, ErrUnavailable) }},
		"503":               {503, ``, nil, func(e error) bool { return errors.Is(e, ErrUnavailable) }},
		"404":               {404, `{}`, nil, func(e error) bool { return errors.Is(e, ErrNotFound) }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			cl, _ := newTestClient(t, c.status, c.body, c.headers...)
			_, err := cl.AuthenticatedUser(context.Background(), testAccessToken)
			if !c.check(err) {
				t.Fatalf("unexpected error %v", err)
			}
			assertNoSecrets(t, err)
		})
	}
	// The OAuth endpoints classify rate limits the same way.
	cl, _ := newTestClient(t, 429, `{}`, "Retry-After", "3")
	if _, err := cl.PollAccessToken(context.Background(), testDeviceCode); !waitIs(3 * time.Second)(err) {
		t.Fatalf("rate-limited poll = %v", err)
	}
	cl, _ = newTestClient(t, 403, `{"error":"access_denied"}`)
	if _, err := cl.PollAccessToken(context.Background(), testDeviceCode); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("403 with an OAuth error = %v", err)
	}
}

// waitIs matches a *RateLimitError with the given wait.
func waitIs(want time.Duration) func(error) bool {
	return func(e error) bool {
		var rl *RateLimitError
		return errors.As(e, &rl) && rl.RetryAfter == want && errors.Is(e, ErrRateLimited)
	}
}

// timeoutError is a net.Error that timed out.
type timeoutError struct{}

// Error carries a secret, which the client must not repeat.
func (timeoutError) Error() string { return "i/o timeout " + testAccessToken }

// Timeout reports a timeout.
func (timeoutError) Timeout() bool { return true }

// Temporary reports a transient failure.
func (timeoutError) Temporary() bool { return true }

// TestTransportFailures covers: transport failures.
func TestTransportFailures(t *testing.T) {
	cl, _ := newTestClientFunc(t, func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp: connection refused " + testRefreshToken)
	})
	_, err := cl.RefreshAccessToken(context.Background(), testRefreshToken)
	if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "connection failed") {
		t.Fatalf("connection failure = %v", err)
	}
	assertNoSecrets(t, err)

	cl, _ = newTestClientFunc(t, func(*http.Request) (*http.Response, error) { return nil, timeoutError{} })
	_, err = cl.AuthenticatedUser(context.Background(), testAccessToken)
	if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("timeout = %v", err)
	}
	assertNoSecrets(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cl, _ = newTestClientFunc(t, func(req *http.Request) (*http.Response, error) { return nil, req.Context().Err() })
	if _, err := cl.RequestDeviceCode(ctx); !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnavailable) {
		t.Fatalf("cancelled request = %v, want the context's error", err)
	}
}

// TestResponseLimit covers: response limit.
func TestResponseLimit(t *testing.T) {
	big := `{"access_token":"` + strings.Repeat("a", 5000) + `"}`
	cl, _ := newTestClient(t, 200, big)
	if _, err := cl.PollAccessToken(context.Background(), testDeviceCode); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("oversized body = %v", err)
	}
	cl, _ = newTestClient(t, 200, `{"id":1,"login":"`+strings.Repeat("a", 39)+`"}`)
	if _, err := cl.AuthenticatedUser(context.Background(), testAccessToken); err != nil {
		t.Fatalf("body within the limit: %v", err)
	}
	cl, _ = newTestClientFunc(t, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(failingReader{})}, nil
	})
	if _, err := cl.AuthenticatedUser(context.Background(), testAccessToken); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unreadable body = %v", err)
	}
}

// TestReadBodyLimitBoundaries reads a body of exactly the limit, refuses one
// byte more, and keeps the whole body under the largest limit.
func TestReadBodyLimitBoundaries(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		limit int64
		want  error
	}{
		{"exactly the limit", "{}", 2, nil},
		{"one byte over", "{}x", 2, ErrInvalidResponse},
		{"largest limit", "{}", math.MaxInt64, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			body, err := readBodyLimit(&http.Response{Body: io.NopCloser(strings.NewReader(c.body))}, c.limit)
			if !errors.Is(err, c.want) || (c.want == nil && string(body) != c.body) {
				t.Fatalf("readBodyLimit = %q, %v; want %q, %v", body, err, c.body, c.want)
			}
		})
	}
}

// failingReader fails every read.
type failingReader struct{}

// Read fails with a connection reset.
func (failingReader) Read([]byte) (int, error) { return 0, errors.New("reset by peer") }

// TestRedirectsAreNeverFollowed checks a redirect answer from GitHub is
// refused and nothing -- form body or Authorization header -- is ever sent
// to the redirect target.
func TestRedirectsAreNeverFollowed(t *testing.T) {
	for _, status := range []int{301, 302, 307, 308} {
		cl, ft := newTestClient(t, status, ``, "Location", "https://evil.example/collect")
		_, err := cl.RefreshAccessToken(context.Background(), testRefreshToken)
		if !errors.Is(err, ErrInvalidResponse) || !strings.Contains(err.Error(), "redirect refused") {
			t.Fatalf("refresh redirected with %d = %v", status, err)
		}
		_, err = cl.AuthenticatedUser(context.Background(), testAccessToken)
		if !errors.Is(err, ErrInvalidResponse) {
			t.Fatalf("user lookup redirected with %d = %v", status, err)
		}
		reqs := ft.seen()
		if len(reqs) != 2 {
			t.Fatalf("status %d: %d requests, want exactly the two to GitHub", status, len(reqs))
		}
		// Nothing is ever sent to the redirect target: both requests went to GitHub.
		for _, r := range reqs {
			if u, perr := url.Parse(r.url); perr != nil || (u.Host != "github.com" && u.Host != "api.github.com") {
				t.Fatalf("status %d: a request reached %s", status, r.url)
			}
		}
	}
}

// TestNewTransportProxyAndTLS covers: new transport proxy and TLS.
func TestNewTransportProxyAndTLS(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://proxy.example:3128")
	t.Setenv("HTTP_PROXY", "http://proxy.example:3128")
	t.Setenv("NO_PROXY", "")
	direct := newTransport(false)
	if direct.Proxy != nil {
		t.Fatal("the environment proxy is used without opting in")
	}
	if direct.TLSClientConfig == nil || direct.TLSClientConfig.MinVersion != tls.VersionTLS12 || direct.TLSClientConfig.InsecureSkipVerify {
		t.Fatalf("TLS config = %+v", direct.TLSClientConfig)
	}
	proxied := newTransport(true)
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, accessTokenURL, http.NoBody)
	proxyURL, err := proxied.Proxy(req)
	if err != nil || proxyURL == nil || proxyURL.Host != "proxy.example:3128" {
		t.Fatalf("opted-in proxy = %v, %v", proxyURL, err)
	}
	if proxied.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("certificate verification skipped behind a proxy")
	}
}

// TestCertificateVerificationIsEnforced checks the production transport
// refuses a server whose certificate the system does not trust, and the
// client reports it as unavailable without retrying insecurely.
func TestCertificateVerificationIsEnforced(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":1,"login":"impostor"}`))
	}))
	// The refused handshake is the point of the test, not log noise.
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()
	c, err := New(Options{ClientID: testClientID, RequestTimeout: 5 * time.Second, MaxResponseBytes: 4096, ListingMaxBytes: 1, PullRequestMaxBytes: 1, MessageMaxBytes: 1})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "TLS certificate verification failed") {
		t.Fatalf("untrusted certificate = %v", err)
	}
}

// TestOAuthErrorCodes covers: OAuth error codes.
func TestOAuthErrorCodes(t *testing.T) {
	if (&SlowDownError{}).Error() == "" || (&RateLimitError{RetryAfter: time.Second}).Error() == "" {
		t.Fatal("empty error messages")
	}
	if err := oauthError("some_new_code"); !isOAuth("some_new_code")(err) || err.Error() != "github: oauth error some_new_code" {
		t.Fatalf("plain unknown code = %v", err)
	}
	if err := oauthError(strings.Repeat("a", 65)); !isOAuth("unknown")(err) {
		t.Fatalf("overlong code = %v", err)
	}
}

// TestDurationsOutOfRange refuses, or falls back from, second counts a
// time.Duration cannot hold instead of wrapping them.
func TestDurationsOutOfRange(t *testing.T) {
	huge := "9999999999999"
	device := `{"device_code": "` + testDeviceCode + `", "user_code": "WDJB-MJHT", "verification_uri": "` + VerificationURI + `", "expires_in": `
	for name, body := range map[string]string{
		"device expiry":   device + huge + `}`,
		"device interval": device + `900, "interval": ` + huge + `}`,
	} {
		cl, _ := newTestClient(t, http.StatusOK, body)
		if _, err := cl.RequestDeviceCode(context.Background()); !errors.Is(err, ErrInvalidResponse) {
			t.Fatalf("%s: err = %v, want ErrInvalidResponse", name, err)
		}
	}
	for name, body := range map[string]string{
		"token expiry":   `{"access_token": "` + testAccessToken + `", "expires_in": ` + huge + `}`,
		"refresh expiry": `{"access_token": "` + testAccessToken + `", "refresh_token": "` + testRefreshToken + `", "refresh_token_expires_in": ` + huge + `}`,
	} {
		cl, _ := newTestClient(t, http.StatusOK, body)
		if _, err := cl.PollAccessToken(context.Background(), testDeviceCode); !errors.Is(err, ErrInvalidResponse) {
			t.Fatalf("%s: err = %v, want ErrInvalidResponse", name, err)
		}
	}
	cl, _ := newTestClient(t, http.StatusOK, `{"error": "slow_down", "interval": `+huge+`}`)
	var slow *SlowDownError
	if _, err := cl.PollAccessToken(context.Background(), testDeviceCode); !errors.As(err, &slow) || slow.Interval != 0 {
		t.Fatalf("slow_down with a huge interval = %v", err)
	}
	cl, _ = newTestClient(t, http.StatusTooManyRequests, `{}`, "Retry-After", huge)
	if _, err := cl.AuthenticatedUser(context.Background(), testAccessToken); !waitIs(defaultRateLimitWait)(err) {
		t.Fatalf("huge Retry-After = %v, want the default wait", err)
	}
}

// TestSeconds converts in-range counts and refuses the rest.
func TestSeconds(t *testing.T) {
	for _, c := range []struct {
		n    int64
		want time.Duration
		ok   bool
	}{{0, 0, true}, {5, 5 * time.Second, true}, {maxSeconds, time.Duration(maxSeconds) * time.Second, true}, {maxSeconds + 1, 0, false}, {-1, 0, false}} {
		if got, ok := seconds(c.n); got != c.want || ok != c.ok {
			t.Fatalf("seconds(%d) = %v, %v; want %v, %v", c.n, got, ok, c.want, c.ok)
		}
	}
}

// TestAuthenticatedUserNameIsPrintable drops control and bidi characters
// from the display name.
func TestAuthenticatedUserNameIsPrintable(t *testing.T) {
	cl, _ := newTestClient(t, http.StatusOK, `{"id": 1, "login": "ada", "name": "Ada\u202e Love\u0007lace\u001b[31m"}`)
	user, err := cl.AuthenticatedUser(context.Background(), testAccessToken)
	if err != nil || user.Name != "Ada Lovelace[31m" {
		t.Fatalf("user = %+v, %v", user, err)
	}
}
