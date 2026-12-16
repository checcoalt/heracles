package config

import (
	"cmp"
	"errors"
	"fmt"
	"time"
)

// GitHub holds the optional GitHub integration: the public client ID of the
// GitHub App a user authorizes through the device flow, the limits of every
// request to GitHub, and the browser sessions that carry an authorization.
// No credential is configured here.
type GitHub struct {
	// Enabled turns the integration and the local exposure policy on; when
	// false the rest is not validated.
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
	// RefreshRetryLimit is how many consecutive refreshes with an uncertain
	// outcome a session tolerates before it requires a new authorization.
	RefreshRetryLimit int `toml:"refresh_retry_limit"`
	// SessionIdleTimeout ends a browser session that sees no request for
	// this long.
	SessionIdleTimeout time.Duration `toml:"session_idle_timeout"`
	// SessionMaxLifetime ends a browser session this long after it was
	// created, active or not.
	SessionMaxLifetime time.Duration `toml:"session_max_lifetime"`
	// MaxSessions caps the browser sessions held at once.
	MaxSessions int `toml:"max_sessions"`
	// SessionPollInterval is how often each browser tab re-reads its session.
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
	// PullRequestPageSize is the pull requests one listing page asks for
	// (at most 100), and PullRequestMaxPages the pages one listing reads.
	PullRequestPageSize int `toml:"pull_request_page_size"`
	PullRequestMaxPages int `toml:"pull_request_max_pages"`
	// PullRequestResponseMaxBytes caps one pull request response read.
	PullRequestResponseMaxBytes int64 `toml:"pull_request_response_max_bytes"`
	// PullRequestMaxFiles caps the changed files a pull request preview lists.
	PullRequestMaxFiles int `toml:"pull_request_max_files"`
	// PullRequestDiffMaxBytes caps the patch text of a preview as a whole.
	PullRequestDiffMaxBytes int64 `toml:"pull_request_diff_max_bytes"`
	// PullRequestTitleMaxBytes and PullRequestBodyMaxBytes cap a new pull
	// request's title and description.
	PullRequestTitleMaxBytes int `toml:"pull_request_title_max_bytes"`
	PullRequestBodyMaxBytes  int `toml:"pull_request_body_max_bytes"`
	// PullRequestRenameSimilarity is the similarity percentage from which a
	// preview pairs a deletion with an addition as a rename, and
	// PullRequestRenameLimit the files compared to find renames.
	PullRequestRenameSimilarity int `toml:"pull_request_rename_similarity"`
	PullRequestRenameLimit      int `toml:"pull_request_rename_limit"`
}

// maxClientIDLength bounds a GitHub client ID.
const maxClientIDLength = 128

// maxAppSlugLength bounds a GitHub App slug, as GitHub does.
const maxAppSlugLength = 34

// maxPullRequestPageSize is the largest page GitHub's pull request listing
// serves.
const maxPullRequestPageSize = 100

// validate checks an enabled integration's client ID, App slug and limits.
// The API's exposure is checked separately, by GitHubExposureProblems.
func (g GitHub) validate() error {
	if !g.Enabled {
		return nil
	}
	if g.ClientID == "" {
		return errors.New("config: github.client_id is required when github.enabled is true")
	}
	if len(g.ClientID) > maxClientIDLength || !validClientID(g.ClientID) {
		return fmt.Errorf("config: github.client_id must be at most %d letters, digits, dots, hyphens, or underscores", maxClientIDLength)
	}
	if len(g.AppSlug) > maxAppSlugLength || !validAppSlug(g.AppSlug) {
		return fmt.Errorf("config: github.app_slug must be at most %d lowercase letters, digits, or hyphens", maxAppSlugLength)
	}
	if err := cmp.Or(
		positive("github.request_timeout", g.RequestTimeout),
		positive("github.max_response_bytes", g.MaxResponseBytes),
		positive("github.retry_limit", g.RetryLimit),
		positive("github.retry_backoff", g.RetryBackoff),
		positive("github.refresh_margin", g.RefreshMargin),
		positive("github.refresh_retry_limit", g.RefreshRetryLimit),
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
		positive("github.pull_request_page_size", g.PullRequestPageSize),
		positive("github.pull_request_max_pages", g.PullRequestMaxPages),
		positive("github.pull_request_response_max_bytes", g.PullRequestResponseMaxBytes),
		positive("github.pull_request_max_files", g.PullRequestMaxFiles),
		positive("github.pull_request_diff_max_bytes", g.PullRequestDiffMaxBytes),
		positive("github.pull_request_title_max_bytes", g.PullRequestTitleMaxBytes),
		positive("github.pull_request_body_max_bytes", g.PullRequestBodyMaxBytes),
		positive("github.pull_request_rename_similarity", g.PullRequestRenameSimilarity),
		positive("github.pull_request_rename_limit", g.PullRequestRenameLimit),
	); err != nil {
		return err
	}
	if g.PullRequestPageSize > maxPullRequestPageSize {
		return fmt.Errorf("config: github.pull_request_page_size must not exceed %d, GitHub's largest page", maxPullRequestPageSize)
	}
	if g.PullRequestRenameSimilarity > 100 {
		return errors.New("config: github.pull_request_rename_similarity is a percentage, at most 100")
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

// validClientID reports whether id holds only letters, digits, dots,
// hyphens, and underscores.
func validClientID(id string) bool {
	for _, r := range id {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '.' && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

// GitHubExposureProblems lists what keeps cfg's API exposure outside the
// personal local installation the GitHub integration requires: a loopback
// listener, at least one allowed origin, every allowed origin on a loopback
// host, and CORS off or limited to one of them. Empty means the integration
// may run; github.enabled is not looked at.
func GitHubExposureProblems(cfg *AppConfig) []string {
	var problems []string
	if !isLoopbackListenAddress(cfg.API.Address) {
		problems = append(problems, fmt.Sprintf("api.address %q must bind a loopback IP literal (127.0.0.1 or [::1]): any other bind is reachable from other hosts", cfg.API.Address))
	}
	if len(cfg.API.AllowedOrigins) == 0 {
		problems = append(problems, "api.allowed_origins is empty: list the exact browser origins of this installation, e.g. \"http://127.0.0.1:8080\"")
	}
	allowed := map[string]bool{}
	for _, raw := range cfg.API.AllowedOrigins {
		o, err := parseOrigin(raw)
		if err != nil {
			problems = append(problems, fmt.Sprintf("api.allowed_origins entry %q is not an exact origin", raw))
			continue
		}
		if !o.IsLoopback() {
			problems = append(problems, fmt.Sprintf("api.allowed_origins entry %q is not on a loopback host (localhost, 127.0.0.1, [::1])", raw))
		}
		allowed[o.String()] = true
	}
	if cors := cfg.API.CORSOrigin; cors != "" {
		if o, err := parseOrigin(cors); err != nil || !allowed[o.String()] {
			problems = append(problems, fmt.Sprintf("api.cors_origin %q is not one of api.allowed_origins", cors))
		}
	}
	return problems
}

// validAppSlug reports whether slug holds only lowercase letters, digits,
// and hyphens; the empty slug is valid.
func validAppSlug(slug string) bool {
	for _, r := range slug {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}
