// Package github is Heracles' HTTP client of GitHub: the GitHub App device
// flow, repository, tree and pull-request REST calls, and the guarded HTTP
// client of Git traffic. Every endpoint is a constant; credentials go only to
// github.com and api.github.com over verified TLS.
package github

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"heracles/backend/logging"
)

// GitHub protocol constants.
const (
	deviceCodeURL  = "https://github.com/login/device/code"
	accessTokenURL = "https://github.com/login/oauth/access_token" // #nosec G101 -- an endpoint URL, not a credential.
	userURL        = "https://api.github.com/user"

	// VerificationURI is the one page a user is ever sent to: GitHub's
	// device verification page. A device code response naming any other
	// URI is refused as invalid.
	VerificationURI = "https://github.com/login/device"
	// profileBaseURL prefixes a verified login to form its profile page.
	profileBaseURL = "https://github.com/"
	// AuthorizationsURL is GitHub's page where a user reviews and revokes
	// the authorizations granted to GitHub Apps.
	AuthorizationsURL = "https://github.com/settings/apps/authorizations"
	// appsBaseURL prefixes a GitHub App's slug to form its public page.
	appsBaseURL = "https://github.com/apps/"

	// apiVersion is the REST API version sent in X-GitHub-Api-Version.
	apiVersion = "2026-03-10"
	userAgent  = "Heracles"

	deviceGrantType  = "urn:ietf:params:oauth:grant-type:device_code"
	refreshGrantType = "refresh_token"

	// DefaultPollInterval is the polling interval GitHub specifies when a
	// device code response carries none.
	DefaultPollInterval = 5 * time.Second
	// SlowDownIncrement is what each slow_down adds to the polling
	// interval.
	SlowDownIncrement = 5 * time.Second
	// defaultRateLimitWait is the wait GitHub prescribes after a rate-limit
	// response that names no retry time.
	defaultRateLimitWait = time.Minute
	// maxSeconds is the largest count of seconds a time.Duration holds.
	maxSeconds = math.MaxInt64 / int64(time.Second)
)

// Errors a GitHub call can report. Each is matched with errors.Is; the
// transient ones are ErrUnavailable and a *RateLimitError. An ErrUnavailable
// that also matches ErrNotSent failed before the request left this process.
var (
	// ErrAuthorizationPending means the user has not entered the code yet.
	ErrAuthorizationPending = errors.New("github: authorization pending")
	// ErrExpiredToken means the device code expired; a new one is needed.
	ErrExpiredToken = errors.New("github: device code expired")
	// ErrAccessDenied means the user cancelled the authorization on GitHub.
	ErrAccessDenied = errors.New("github: authorization denied by the user")
	// ErrDeviceFlowDisabled means the GitHub App does not enable the
	// device flow.
	ErrDeviceFlowDisabled = errors.New("github: the device flow is not enabled for this GitHub App")
	// ErrClientRejected means GitHub did not accept the client ID.
	ErrClientRejected = errors.New("github: the client ID was rejected")
	// ErrBadRefreshToken means the refresh token is incorrect, expired,
	// revoked, or already used.
	ErrBadRefreshToken = errors.New("github: the refresh token was rejected")
	// ErrUnauthorized means GitHub rejected the access token (HTTP 401).
	ErrUnauthorized = errors.New("github: the access token was rejected")
	// ErrForbidden is an HTTP 403 that is not a rate limit: the token is
	// valid, the request is not allowed.
	ErrForbidden = errors.New("github: the request is forbidden")
	// ErrUnavailable covers network failures, timeouts, and server errors:
	// the outcome of the request is unknown.
	ErrUnavailable = errors.New("github: unavailable")
	// ErrNotSent accompanies an ErrUnavailable raised before any connection
	// existed: GitHub received nothing.
	ErrNotSent = errors.New("github: request not sent")
	// ErrInvalidResponse means the response does not follow the protocol
	// (malformed, missing fields, too large, unexpected status).
	ErrInvalidResponse = errors.New("github: invalid response")
	// ErrRateLimited is matched by every *RateLimitError.
	ErrRateLimited = errors.New("github: rate limited")
	// ErrMoved is a redirect GitHub answered (a renamed or transferred
	// repository); it is never followed.
	ErrMoved = errors.New("github: redirect refused (the resource moved)")
)

// SlowDownError is the device flow's request to poll less often. Interval
// is the new interval GitHub named, or zero when it named none.
type SlowDownError struct {
	Interval time.Duration
}

// Error implements error.
func (e *SlowDownError) Error() string { return "github: slow down" }

// RateLimitError is a rate-limit response; RetryAfter is how long to wait
// before the next request.
type RateLimitError struct {
	RetryAfter time.Duration
}

// Error implements error.
func (e *RateLimitError) Error() string {
	return fmt.Sprintf("github: rate limited, retry after %s", e.RetryAfter)
}

// Is makes a *RateLimitError match ErrRateLimited.
func (e *RateLimitError) Is(target error) bool { return target == ErrRateLimited }

// OAuthError is an OAuth error code this client does not interpret. Code is
// the code itself when it is a plain identifier, otherwise "unknown": the
// provider's error description is never carried.
type OAuthError struct {
	Code string
}

// Error implements error.
func (e *OAuthError) Error() string { return "github: oauth error " + e.Code }

// DeviceAuthorization is a started device flow. DeviceCode is a secret that
// only ever goes back to GitHub; the user is shown UserCode and sent to
// VerificationURI.
type DeviceAuthorization struct {
	DeviceCode string
	UserCode   string
	ExpiresIn  time.Duration
	Interval   time.Duration
}

// Token is a user access token and, when the app expires tokens, its
// refresh token. A zero ExpiresIn or RefreshTokenExpiresIn means GitHub
// named no expiry; an empty RefreshToken means the token cannot be
// refreshed.
type Token struct {
	AccessToken           string
	RefreshToken          string
	ExpiresIn             time.Duration
	RefreshTokenExpiresIn time.Duration
}

// User is the public identity of the authenticated user: the stable id and
// what a UI shows.
type User struct {
	ID    int64
	Login string
	// Name is the display name, reduced to printable characters.
	Name string
	// ProfileURL is derived from Login.
	ProfileURL string
}

// Options configure a Client. Every value comes from config.toml's [github]
// section except Transport and Now, which tests replace. The client traces
// on the logger of each call's context.
type Options struct {
	// ClientID is the GitHub App's public client ID.
	ClientID string
	// RequestTimeout bounds one request, from dial to the last byte read.
	RequestTimeout time.Duration
	// MaxResponseBytes caps the bytes read from one response.
	MaxResponseBytes int64
	// UseEnvironmentProxy routes requests through the environment's
	// HTTPS_PROXY; false connects directly whatever the environment says.
	UseEnvironmentProxy bool
	// Transport replaces the production transport (tests only).
	Transport http.RoundTripper
	// Now replaces time.Now when a rate-limit reset is converted to a wait
	// (tests only).
	Now func() time.Time
}

// Client calls GitHub's device flow, token, user, repository and pull
// request endpoints.
type Client struct {
	clientID string
	http     *http.Client
	maxBytes int64
	now      func() time.Time
}

// New builds a Client. The production transport is a clone of Go's default
// one with TLS 1.2 as the floor and the proxy decided by
// opts.UseEnvironmentProxy; the client follows no redirect.
func New(opts Options) (*Client, error) {
	if opts.ClientID == "" {
		return nil, errors.New("github: a client ID is required")
	}
	if opts.RequestTimeout <= 0 || opts.MaxResponseBytes <= 0 {
		return nil, errors.New("github: request timeout and response limit must be positive")
	}
	transport := opts.Transport
	if transport == nil {
		transport = newTransport(opts.UseEnvironmentProxy)
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Client{
		clientID: opts.ClientID,
		http: &http.Client{
			Transport: transport,
			Timeout:   opts.RequestTimeout,
			// Return a 3xx as is; do refuses it
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		maxBytes: opts.MaxResponseBytes,
		now:      now,
	}, nil
}

// newTransport returns the production transport: Go's default transport
// settings, TLS 1.2 minimum with the system's certificate verification, and
// the environment's proxy only when useEnvironmentProxy is set.
func newTransport(useEnvironmentProxy bool) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	if useEnvironmentProxy {
		t.Proxy = http.ProxyFromEnvironment
	}
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	return t
}

// RequestDeviceCode starts a device flow. It returns the device
// authorization, or an *OAuthError, *RateLimitError, ErrUnavailable or
// ErrInvalidResponse.
func (c *Client) RequestDeviceCode(ctx context.Context) (DeviceAuthorization, error) {
	body, err := c.postForm(ctx, deviceCodeURL, url.Values{"client_id": {c.clientID}})
	if err != nil {
		return DeviceAuthorization{}, err
	}
	da, err := parseDeviceAuthorization(body)
	logging.Trace(ctx, nil, "requested device code", "expires_in", da.ExpiresIn, "interval", da.Interval, "error", err)
	return da, err
}

// PollAccessToken asks once whether the user completed the device flow. It
// returns the token, or one of ErrAuthorizationPending, *SlowDownError,
// ErrExpiredToken, ErrAccessDenied, ErrDeviceFlowDisabled,
// ErrClientRejected, *OAuthError, *RateLimitError, ErrUnavailable,
// ErrInvalidResponse.
func (c *Client) PollAccessToken(ctx context.Context, deviceCode string) (Token, error) {
	body, err := c.postForm(ctx, accessTokenURL, url.Values{
		"client_id":   {c.clientID},
		"device_code": {deviceCode},
		"grant_type":  {deviceGrantType},
	})
	if err != nil {
		return Token{}, err
	}
	tok, err := parseToken(body)
	logging.Trace(ctx, nil, "polled access token", "refreshable", tok.RefreshToken != "", "expires_in", tok.ExpiresIn, "error", err)
	return tok, err
}

// RefreshAccessToken trades a refresh token for a new access token and,
// usually, a new refresh token: once used, the old pair no longer works. It
// returns ErrBadRefreshToken for a rejected refresh token, otherwise the
// same errors as PollAccessToken.
func (c *Client) RefreshAccessToken(ctx context.Context, refreshToken string) (Token, error) {
	body, err := c.postForm(ctx, accessTokenURL, url.Values{
		"client_id":     {c.clientID},
		"grant_type":    {refreshGrantType},
		"refresh_token": {refreshToken},
	})
	if err != nil {
		return Token{}, err
	}
	tok, err := parseToken(body)
	logging.Trace(ctx, nil, "refreshed access token", "refreshable", tok.RefreshToken != "", "expires_in", tok.ExpiresIn, "error", err)
	return tok, err
}

// AuthenticatedUser returns the user an access token belongs to, or
// ErrUnauthorized, ErrForbidden, *RateLimitError, ErrUnavailable or
// ErrInvalidResponse.
func (c *Client) AuthenticatedUser(ctx context.Context, accessToken string) (User, error) {
	body, err := c.restGet(ctx, accessToken, userURL, c.maxBytes)
	if errors.Is(err, ErrNotFound) {
		// The user endpoint always exists: a 404 is outside the protocol
		return User{}, invalid("unexpected status 404")
	}
	if err != nil {
		return User{}, err
	}
	user, err := parseUser(body)
	logging.Trace(ctx, nil, "read authenticated user", "user_id", user.ID, "login", user.Login, "error", err)
	return user, err
}

// parseDeviceAuthorization decodes a device code response: a started flow,
// or the OAuth error it carries.
func parseDeviceAuthorization(body []byte) (DeviceAuthorization, error) {
	var r struct {
		Error           *string `json:"error"`
		DeviceCode      *string `json:"device_code"`
		UserCode        *string `json:"user_code"`
		VerificationURI *string `json:"verification_uri"`
		ExpiresIn       *int64  `json:"expires_in"`
		Interval        *int64  `json:"interval"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return DeviceAuthorization{}, invalid("device code response is not JSON")
	}
	if r.Error != nil {
		return DeviceAuthorization{}, oauthError(*r.Error)
	}
	// Validate every field before trusting any of them
	if r.DeviceCode == nil || !validOpaque(*r.DeviceCode) {
		return DeviceAuthorization{}, invalid("device code missing or malformed")
	}
	if r.UserCode == nil || !userCodePattern.MatchString(*r.UserCode) {
		return DeviceAuthorization{}, invalid("user code missing or malformed")
	}
	if r.VerificationURI == nil || *r.VerificationURI != VerificationURI {
		return DeviceAuthorization{}, invalid("verification URI is not GitHub's device page")
	}
	if r.ExpiresIn == nil || *r.ExpiresIn <= 0 {
		return DeviceAuthorization{}, invalid("device code expiry missing or not positive")
	}
	expiresIn, ok := seconds(*r.ExpiresIn)
	if !ok {
		return DeviceAuthorization{}, invalid("device code expiry out of range")
	}
	interval := DefaultPollInterval
	if r.Interval != nil && *r.Interval != 0 {
		if interval, ok = seconds(*r.Interval); !ok {
			return DeviceAuthorization{}, invalid("polling interval negative or out of range")
		}
	}
	return DeviceAuthorization{DeviceCode: *r.DeviceCode, UserCode: *r.UserCode, ExpiresIn: expiresIn, Interval: interval}, nil
}

// parseUser decodes and validates the authenticated user response.
func parseUser(body []byte) (User, error) {
	var r struct {
		ID    *int64  `json:"id"`
		Login *string `json:"login"`
		Name  *string `json:"name"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return User{}, invalid("user response is not JSON")
	}
	if r.ID == nil || *r.ID <= 0 {
		return User{}, invalid("user id missing or not positive")
	}
	if r.Login == nil || !loginPattern.MatchString(*r.Login) {
		return User{}, invalid("user login missing or malformed")
	}
	name := ""
	if r.Name != nil {
		name = printableText(*r.Name)
	}
	return User{ID: *r.ID, Login: *r.Login, Name: name, ProfileURL: profileBaseURL + *r.Login}, nil
}

// parseToken decodes a token endpoint response: a token, or the OAuth error
// it carries.
func parseToken(body []byte) (Token, error) {
	var r struct {
		Error                 *string `json:"error"`
		Interval              *int64  `json:"interval"`
		AccessToken           *string `json:"access_token"`
		TokenType             *string `json:"token_type"`
		ExpiresIn             *int64  `json:"expires_in"`
		RefreshToken          *string `json:"refresh_token"`
		RefreshTokenExpiresIn *int64  `json:"refresh_token_expires_in"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return Token{}, invalid("token response is not JSON")
	}
	// An OAuth error replaces the token; slow_down may name a new interval
	if r.Error != nil {
		if *r.Error == "slow_down" {
			var interval time.Duration
			if r.Interval != nil {
				interval, _ = seconds(*r.Interval)
			}
			return Token{}, &SlowDownError{Interval: interval}
		}
		return Token{}, oauthError(*r.Error)
	}
	if r.AccessToken == nil || !validOpaque(*r.AccessToken) {
		return Token{}, invalid("access token missing or malformed")
	}
	if r.TokenType != nil && !strings.EqualFold(*r.TokenType, "bearer") {
		return Token{}, invalid("token type is not bearer")
	}
	tok := Token{AccessToken: *r.AccessToken}
	// Expiries are optional; when present they must be positive and fit
	if r.ExpiresIn != nil {
		d, ok := seconds(*r.ExpiresIn)
		if !ok || d == 0 {
			return Token{}, invalid("token expiry not positive or out of range")
		}
		tok.ExpiresIn = d
	}
	if r.RefreshToken != nil && *r.RefreshToken != "" {
		if !validOpaque(*r.RefreshToken) {
			return Token{}, invalid("refresh token malformed")
		}
		tok.RefreshToken = *r.RefreshToken
		if r.RefreshTokenExpiresIn != nil {
			d, ok := seconds(*r.RefreshTokenExpiresIn)
			if !ok || d == 0 {
				return Token{}, invalid("refresh token expiry not positive or out of range")
			}
			tok.RefreshTokenExpiresIn = d
		}
	}
	return tok, nil
}

// oauthError maps an OAuth error code to its typed error.
func oauthError(code string) error {
	switch code {
	case "authorization_pending":
		return ErrAuthorizationPending
	case "expired_token", "token_expired":
		return ErrExpiredToken
	case "access_denied":
		return ErrAccessDenied
	case "device_flow_disabled":
		return ErrDeviceFlowDisabled
	case "incorrect_client_credentials":
		return ErrClientRejected
	case "bad_refresh_token":
		return ErrBadRefreshToken
	}
	if !oauthCodePattern.MatchString(code) {
		code = "unknown"
	}
	return &OAuthError{Code: code}
}

// postForm sends an OAuth form request and returns the body of a response
// that may carry a token or an OAuth error. Rate limits, server errors, and
// unexpected statuses become typed errors here.
func (c *Client) postForm(ctx context.Context, endpoint string, form url.Values) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("github: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if err := c.rateLimitError(resp); err != nil {
		return nil, err
	}
	if resp.StatusCode >= http.StatusInternalServerError {
		return nil, fmt.Errorf("%w: server error", ErrUnavailable)
	}
	body, err := readBodyLimit(resp, c.maxBytes)
	if err != nil {
		return nil, err
	}
	// An OAuth error may come with 200 or a 4xx; any other non-200 is outside the protocol
	if resp.StatusCode != http.StatusOK && !hasOAuthError(body) {
		return nil, invalid("unexpected status " + strconv.Itoa(resp.StatusCode))
	}
	return body, nil
}

// hasOAuthError reports whether body is a JSON object with an error
// member, the OAuth error an endpoint may return with any status. Its
// description is never decoded or surfaced.
func hasOAuthError(body []byte) bool {
	var r struct {
		Error *string `json:"error"`
	}
	return json.Unmarshal(body, &r) == nil && r.Error != nil
}

// do sends req; a transport failure is ErrUnavailable (also ErrNotSent when
// no connection was obtained), a cancelled context its own error, a 3xx
// ErrInvalidResponse wrapping ErrMoved.
func (c *Client) do(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	var connected atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }}
	resp, err := c.http.Do(req.WithContext(httptrace.WithClientTrace(ctx, trace)))
	if err == nil {
		logging.Trace(ctx, nil, "github request answered", "method", req.Method, "path", req.URL.Path, "status", resp.StatusCode)
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			_ = resp.Body.Close()
			return nil, fmt.Errorf("%w: %w", ErrInvalidResponse, ErrMoved)
		}
		return resp, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	logging.FromContext(ctx, nil).DebugContext(ctx, "github request failed", "method", req.Method, "path", req.URL.Path, "sent", connected.Load(), "cause", transportFailure(err))
	if !connected.Load() {
		return nil, fmt.Errorf("%w: %w: %s", ErrUnavailable, ErrNotSent, transportFailure(err))
	}
	return nil, fmt.Errorf("%w: %s", ErrUnavailable, transportFailure(err))
}

// transportFailure names a transport error's kind without its text.
func transportFailure(err error) string {
	var netErr net.Error
	var certErr *tls.CertificateVerificationError
	switch {
	case errors.As(err, &certErr):
		return "TLS certificate verification failed"
	case errors.As(err, &netErr) && netErr.Timeout():
		return "request timed out"
	default:
		return "connection failed"
	}
}

// readBodyLimit reads at most maxBytes of resp's body; a longer body is
// ErrInvalidResponse, a failed read ErrUnavailable.
func readBodyLimit(resp *http.Response, maxBytes int64) ([]byte, error) {
	// Read one byte past the limit to detect a longer body, without overflowing
	window := maxBytes
	if window < math.MaxInt64 {
		window++
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, window))
	if err != nil {
		return nil, fmt.Errorf("%w: reading the response failed", ErrUnavailable)
	}
	if int64(len(body)) > maxBytes {
		return nil, invalid("response exceeds the configured limit")
	}
	return body, nil
}

// rateLimitError returns a *RateLimitError when resp is a rate-limit
// answer: a 429 always, a 403 only when its headers say so; nil otherwise.
func (c *Client) rateLimitError(resp *http.Response) error {
	if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusForbidden {
		return nil
	}
	if wait, limited := c.rateLimitWait(resp); limited || resp.StatusCode == http.StatusTooManyRequests {
		return &RateLimitError{RetryAfter: wait}
	}
	return nil
}

// rateLimitWait reports whether resp is a rate-limit response and how long
// to wait: retry-after when present, the reset time when no requests
// remain, otherwise GitHub's prescribed minute.
func (c *Client) rateLimitWait(resp *http.Response) (time.Duration, bool) {
	if v := resp.Header.Get("Retry-After"); v != "" {
		if secs, err := strconv.ParseInt(v, 10, 64); err == nil {
			if d, ok := seconds(secs); ok {
				return d, true
			}
		}
		if at, err := http.ParseTime(v); err == nil {
			return nonNegative(at.Sub(c.now())), true
		}
	}
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			return nonNegative(time.Unix(reset, 0).Sub(c.now())), true
		}
		return defaultRateLimitWait, true
	}
	return defaultRateLimitWait, false
}

// Patterns of the values this client accepts from GitHub.
var (
	// userCodePattern is a short code of capitals, digits, and hyphens
	// (GitHub's is XXXX-XXXX).
	userCodePattern = regexp.MustCompile(`^[A-Z0-9]{2,16}(-[A-Z0-9]{2,16}){0,3}$`)
	// loginPattern is a GitHub login: letters, digits, and single inner
	// hyphens, at most 39 characters. One managed by an enterprise ends in an
	// underscore and the enterprise's short code.
	loginPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9]|[-_][A-Za-z0-9]){0,38}$`)
	// oauthCodePattern is a plain OAuth error identifier.
	oauthCodePattern = regexp.MustCompile(`^[a-z_]{1,64}$`)
	// opaquePattern is a device code or token: printable, no spaces.
	opaquePattern = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{1,1000}$`)
)

// validOpaque reports whether s can be a device code or token.
func validOpaque(s string) bool { return opaquePattern.MatchString(s) }

// invalid wraps ErrInvalidResponse with a short reason.
func invalid(reason string) error { return fmt.Errorf("%w: %s", ErrInvalidResponse, reason) }

// seconds converts a protocol count of seconds to a duration; ok is false
// for a negative count or one a time.Duration cannot hold.
func seconds(n int64) (d time.Duration, ok bool) {
	if n < 0 || n > maxSeconds {
		return 0, false
	}
	return time.Duration(n) * time.Second, true
}

// nonNegative clamps d at zero.
func nonNegative(d time.Duration) time.Duration {
	if d < 0 {
		return 0
	}
	return d
}

// printableText keeps the printable runes of s, dropping control, format
// (bidi override) and invalid characters.
func printableText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == unicode.ReplacementChar || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
}

// InstallationURL is the page where an account owner installs the GitHub
// App named slug on chosen repositories; empty when slug is empty. The slug
// is validated by the configuration.
func InstallationURL(slug string) string {
	if slug == "" {
		return ""
	}
	return appsBaseURL + slug + "/installations/new"
}
