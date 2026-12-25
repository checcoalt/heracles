package config

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// GitHub holds the optional GitHub integration: the public client ID of the
// GitHub App a user authorizes through the device flow, the limits of every
// request to GitHub, and the browser sessions that carry an authorization.
// No credential is configured here.
type GitHub struct {
	// Enabled turns the integration on.
	Enabled bool `toml:"enabled"`
	// ClientID is the GitHub App's public client ID (not its app ID).
	ClientID string `toml:"client_id"`
	// AppSlug is the GitHub App's URL name (github.com/apps/<slug>), used to
	// link its installation page; empty offers no link.
	AppSlug string `toml:"app_slug"`
	// UseEnvironmentProxy routes requests to GitHub through the process's
	// HTTPS_PROXY/HTTP_PROXY.
	UseEnvironmentProxy bool `toml:"use_environment_proxy"`
	// RequestTimeout bounds one HTTP request to GitHub.
	RequestTimeout time.Duration `toml:"request_timeout"`
	// MaxResponseBytes caps the bytes read from one GitHub response.
	MaxResponseBytes int64 `toml:"max_response_bytes"`
	// RetryLimit is how many consecutive transient failures device-flow
	// polling and identity verification tolerate.
	RetryLimit int `toml:"retry_limit"`
	// RetryBackoff is the least wait after a transient failure that came
	// with no indication from GitHub.
	RetryBackoff time.Duration `toml:"retry_backoff"`
	// RefreshMargin is how long before its expiry an access token is
	// refreshed ahead of use.
	RefreshMargin time.Duration `toml:"refresh_margin"`
	// SessionIdleTimeout ends a browser session that sees no request for
	// this long.
	SessionIdleTimeout time.Duration `toml:"session_idle_timeout"`
	// SessionMaxLifetime ends a browser session this long after it was
	// created, active or not.
	SessionMaxLifetime time.Duration `toml:"session_max_lifetime"`
	// MaxSessions caps the browser sessions held at once.
	MaxSessions int `toml:"max_sessions"`
	// SessionPollInterval is how often each browser tab re-reads its session
	// while an account is connected.
	SessionPollInterval time.Duration `toml:"session_poll_interval"`
	// AttemptPollInterval is how often a tab re-reads its session while an
	// authorization attempt is in progress.
	AttemptPollInterval time.Duration `toml:"attempt_poll_interval"`
	// FetchMaxBytes caps the bytes one remote Git operation reads from GitHub.
	FetchMaxBytes int64 `toml:"fetch_max_bytes"`
	// FetchMaxObjects caps the objects one received packfile may declare.
	FetchMaxObjects int64 `toml:"fetch_max_objects"`
	// ObjectMaxBytes caps one inflated object of a received packfile.
	ObjectMaxBytes int64 `toml:"object_max_bytes"`
	// PushMaxBytes caps the packfile one push sends.
	PushMaxBytes int64 `toml:"push_max_bytes"`
	// ListingMaxBytes caps the REST tree listing read to find the scenarios
	// of a remote branch.
	ListingMaxBytes int64 `toml:"listing_max_bytes"`
	// RemoteOperationTimeout bounds one remote operation as a whole.
	RemoteOperationTimeout time.Duration `toml:"remote_operation_timeout"`
	// RemoteStaleAfter is how long a verified remote state is shown as current.
	RemoteStaleAfter time.Duration `toml:"remote_stale_after"`
	// RemoteMessageMaxBytes caps a Git server's refusal text kept in an error.
	RemoteMessageMaxBytes int64 `toml:"remote_message_max_bytes"`
	// PullRequestResponseMaxBytes caps one pull request response read.
	PullRequestResponseMaxBytes int64 `toml:"pull_request_response_max_bytes"`
}

// clientIDPattern is the form of a GitHub client ID.
var clientIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// appSlugPattern is the form of a GitHub App slug, bounded as GitHub does;
// empty offers no installation link.
var appSlugPattern = regexp.MustCompile(`^[a-z0-9-]{0,34}$`)

// validate checks the client ID, which only an enabled integration needs, the
// App slug and the limits. The API's exposure is checked separately, by
// GitHubExposureProblems.
func (g GitHub) validate() error {
	if (g.Enabled || g.ClientID != "") && !clientIDPattern.MatchString(g.ClientID) {
		return errors.New("config: github.client_id must be 1 to 128 letters, digits, dots, hyphens, or underscores; only github.enabled = false goes without it")
	}
	if !appSlugPattern.MatchString(g.AppSlug) {
		return errors.New("config: github.app_slug must be at most 34 lowercase letters, digits, or hyphens")
	}
	if err := cmp.Or(
		positive("github.request_timeout", g.RequestTimeout),
		positive("github.max_response_bytes", g.MaxResponseBytes),
		positive("github.retry_limit", g.RetryLimit),
		positive("github.retry_backoff", g.RetryBackoff),
		positive("github.refresh_margin", g.RefreshMargin),
		positive("github.session_idle_timeout", g.SessionIdleTimeout),
		positive("github.session_max_lifetime", g.SessionMaxLifetime),
		positive("github.max_sessions", g.MaxSessions),
		positive("github.fetch_max_bytes", g.FetchMaxBytes),
		positive("github.fetch_max_objects", g.FetchMaxObjects),
		positive("github.object_max_bytes", g.ObjectMaxBytes),
		positive("github.push_max_bytes", g.PushMaxBytes),
		positive("github.listing_max_bytes", g.ListingMaxBytes),
		positive("github.remote_operation_timeout", g.RemoteOperationTimeout),
		positive("github.remote_stale_after", g.RemoteStaleAfter),
		positive("github.remote_message_max_bytes", g.RemoteMessageMaxBytes),
		positive("github.pull_request_response_max_bytes", g.PullRequestResponseMaxBytes),
	); err != nil {
		return err
	}
	if g.SessionIdleTimeout > g.SessionMaxLifetime {
		return errors.New("config: github.session_idle_timeout must not exceed github.session_max_lifetime")
	}
	// The tab receives the poll intervals in whole milliseconds.
	return cmp.Or(
		atLeastMillisecond("github.session_poll_interval", g.SessionPollInterval),
		atLeastMillisecond("github.attempt_poll_interval", g.AttemptPollInterval),
	)
}

// GitHubExposureProblems lists what keeps cfg's API exposure outside the
// personal local installation the GitHub integration requires: a loopback
// listener and every allowed origin on a loopback host. Empty means the
// integration may run; github.enabled is not looked at.
func GitHubExposureProblems(cfg *AppConfig) []string {
	var problems []string
	if !isLoopbackListenAddress(cfg.API.Address) {
		problems = append(problems, fmt.Sprintf("api.address %q must bind a loopback IP literal (127.0.0.1 or [::1]): any other bind is reachable from other hosts", cfg.API.Address))
	}
	for _, raw := range cfg.API.AllowedOrigins {
		if o, err := parseOrigin(raw); err != nil || !o.IsLoopback() {
			problems = append(problems, fmt.Sprintf("api.allowed_origins entry %q is not an origin on a loopback host (localhost, 127.0.0.1, [::1])", raw))
		}
	}
	return problems
}
