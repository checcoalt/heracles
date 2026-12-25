package main

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/config"
	"heracles/backend/orchestration/githubauth"
)

// githubConfig is a configuration whose [github] section is enabled and
// whose [api] meets the personal local model.
func githubConfig() *config.AppConfig {
	return &config.AppConfig{
		Paths: config.Paths{ProtocolTypesDir: filepath.Join("..", "..", "..", "protocols")},
		API:   config.API{Address: "127.0.0.1:8080"},
		GitHub: config.GitHub{
			Enabled: true, ClientID: "Iv23liComposition1", RequestTimeout: 15 * time.Second, MaxResponseBytes: 65536,
			RetryLimit: 3, RetryBackoff: 2 * time.Second, RefreshMargin: 5 * time.Minute,
			SessionIdleTimeout: 2 * time.Hour, SessionMaxLifetime: 12 * time.Hour, MaxSessions: 32,
			SessionPollInterval: 5 * time.Second, AttemptPollInterval: 2 * time.Second,
			FetchMaxBytes: 64 << 20, FetchMaxObjects: 10_000, ObjectMaxBytes: 16 << 20, PushMaxBytes: 64 << 20,
			ListingMaxBytes: 1 << 20, RemoteOperationTimeout: 30 * time.Second, RemoteStaleAfter: 15 * time.Minute,
			RemoteMessageMaxBytes: 512, PullRequestResponseMaxBytes: 1 << 20,
		},
	}
}

// disabledGitHub is a GitHub service with the integration off.
func disabledGitHub(t *testing.T) *githubauth.Service {
	t.Helper()
	gh := newGitHubIntegration(&config.AppConfig{}, slog.New(slog.DiscardHandler))
	if gh.repos != nil || gh.gitHTTP != nil {
		t.Fatalf("newGitHubIntegration(disabled) = %+v", gh)
	}
	t.Cleanup(func() { _ = gh.auth.Shutdown(context.Background()) })
	return gh.auth
}

// TestNewGitHubAuthArmsOnlyAReadyIntegration checks the clients exist only for
// a ready integration, and that an unsafe API exposure leaves it unavailable
// with its problems.
func TestNewGitHubAuthArmsOnlyAReadyIntegration(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	if svc := disabledGitHub(t); svc.Integration().State != githubauth.IntegrationDisabled {
		t.Fatalf("disabled = %+v", svc.Integration())
	}
	insecure := githubConfig()
	insecure.API.Address = "0.0.0.0:8080"
	gh := newGitHubIntegration(insecure, logger)
	if gh.repos != nil || gh.gitHTTP != nil || gh.auth.Integration().State != githubauth.IntegrationUnavailable || len(gh.auth.Integration().Problems) == 0 {
		t.Fatalf("insecure = %+v", gh)
	}
	_ = gh.auth.Shutdown(context.Background())
	gh = newGitHubIntegration(githubConfig(), logger)
	if gh.repos == nil || gh.gitHTTP == nil || gh.auth.Integration().State != githubauth.IntegrationReady {
		t.Fatalf("ready = %+v", gh)
	}
	defer func() { _ = gh.auth.Shutdown(context.Background()) }()
	if opened, err := gh.auth.OpenSession(nil); err != nil || opened.NewCookie == "" {
		t.Fatalf("a ready integration does not open sessions: %+v, %v", opened, err)
	}
}

// TestPrintGitHubIntegration checks each integration state prints one line
// under its tag.
func TestPrintGitHubIntegration(t *testing.T) {
	cases := []struct {
		integration githubauth.Integration
		want        string
	}{
		{githubauth.Integration{State: githubauth.IntegrationDisabled}, "  [INFO] GitHub integration - disabled"},
		{githubauth.Integration{State: githubauth.IntegrationUnavailable, Problems: []string{"api.address bad", "api.allowed_origins bad"}}, "  [WARN] GitHub integration - requested but not enabled, the rest of Heracles runs as usual: api.address bad; api.allowed_origins bad"},
		{githubauth.Integration{State: githubauth.IntegrationReady}, "  [OK]   GitHub integration - enabled\n"},
	}
	for _, c := range cases {
		var buf bytes.Buffer
		printGitHubIntegration(&buf, c.integration)
		if !strings.Contains(buf.String(), c.want) {
			t.Fatalf("printed %q, want it to contain %q", buf.String(), c.want)
		}
	}
}
