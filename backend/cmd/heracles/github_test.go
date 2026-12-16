package main

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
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
		API: config.API{Address: "127.0.0.1:8080", AllowedOrigins: []string{"http://127.0.0.1:8080", "http://localhost:5173"}},
		GitHub: config.GitHub{
			Enabled: true, ClientID: "Iv23liComposition1", RequestTimeout: 15 * time.Second, MaxResponseBytes: 65536,
			RetryLimit: 3, RetryBackoff: 2 * time.Second, RefreshMargin: 5 * time.Minute, RefreshRetryLimit: 2,
			SessionIdleTimeout: 2 * time.Hour, SessionMaxLifetime: 12 * time.Hour, MaxSessions: 32,
			SessionPollInterval: 5 * time.Second, AttemptPollInterval: 2 * time.Second,
			FetchMaxBytes: 64 << 20, FetchMaxObjects: 10_000, ObjectMaxBytes: 16 << 20, PushMaxBytes: 64 << 20,
			ListingMaxBytes: 1 << 20, RemoteOperationTimeout: 30 * time.Second, RemoteStaleAfter: 15 * time.Minute,
			RemoteMessageMaxBytes: 512, PullRequestPageSize: 100, PullRequestMaxPages: 3, PullRequestResponseMaxBytes: 1 << 20,
			PullRequestMaxFiles: 100, PullRequestDiffMaxBytes: 1 << 20, PullRequestTitleMaxBytes: 256, PullRequestBodyMaxBytes: 4096,
			PullRequestRenameSimilarity: 50, PullRequestRenameLimit: 1000,
		},
	}
}

// disabledGitHub is a GitHub service with the integration off.
func disabledGitHub(t *testing.T) *githubauth.Service {
	t.Helper()
	gh, err := newGitHubIntegration(&config.AppConfig{}, slog.New(slog.DiscardHandler))
	if err != nil || gh.policy != nil || gh.repos != nil || gh.gitHTTP != nil {
		t.Fatalf("newGitHubIntegration(disabled) = %+v, %v", gh, err)
	}
	t.Cleanup(func() { _ = gh.auth.Shutdown(context.Background()) })
	return gh.auth
}

// TestNewGitHubAuthArmsOnlyAReadyIntegration checks the clients and the
// exposure policy exist only for a ready integration, that an unsafe API
// exposure leaves it unavailable with its problems, and that an unusable
// client configuration fails.
func TestNewGitHubAuthArmsOnlyAReadyIntegration(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	if svc := disabledGitHub(t); svc.Integration().State != githubauth.IntegrationDisabled {
		t.Fatalf("disabled = %+v", svc.Integration())
	}
	insecure := githubConfig()
	insecure.API.Address = "0.0.0.0:8080"
	gh, err := newGitHubIntegration(insecure, logger)
	if err != nil || gh.policy != nil || gh.repos != nil || gh.gitHTTP != nil || gh.auth.Integration().State != githubauth.IntegrationUnavailable || len(gh.auth.Integration().Problems) == 0 {
		t.Fatalf("insecure = %+v, %v", gh, err)
	}
	_ = gh.auth.Shutdown(context.Background())
	gh, err = newGitHubIntegration(githubConfig(), logger)
	if err != nil || gh.policy == nil || gh.repos == nil || gh.gitHTTP == nil || gh.auth.Integration().State != githubauth.IntegrationReady {
		t.Fatalf("ready = %+v, %v", gh, err)
	}
	defer func() { _ = gh.auth.Shutdown(context.Background()) }()
	if opened, err := gh.auth.OpenSession(nil); err != nil || opened.NewCookie == "" {
		t.Fatalf("a ready integration does not open sessions: %+v, %v", opened, err)
	}
	broken := githubConfig()
	broken.GitHub.RequestTimeout = 0
	if _, err := newGitHubIntegration(broken, logger); err == nil {
		t.Fatal("an unusable GitHub client configuration was accepted")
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
		{githubauth.Integration{State: githubauth.IntegrationUnavailable, Problems: []string{"api.address bad", "api.cors_origin bad"}}, "  [WARN] GitHub integration - requested but not enabled, the rest of Heracles runs as usual: api.address bad; api.cors_origin bad"},
		{githubauth.Integration{State: githubauth.IntegrationReady}, "  [OK]   GitHub integration - enabled; local exposure policy active for http://127.0.0.1:8080, http://localhost:5173"},
	}
	for _, c := range cases {
		var buf bytes.Buffer
		printGitHubIntegration(&buf, c.integration, []string{"http://127.0.0.1:8080", "http://localhost:5173"})
		if !strings.Contains(buf.String(), c.want) {
			t.Fatalf("printed %q, want it to contain %q", buf.String(), c.want)
		}
	}
}

// TestServerHandlerPutsThePolicyOutermost checks that with the policy a
// hostile page is refused even for a CORS preflight, and that without it
// the chain is exactly the CORS one of before.
func TestServerHandlerPutsThePolicyOutermost(t *testing.T) {
	cfg := githubConfig()
	cfg.API.CORSOrigin = "http://localhost:5173"
	gh, err := newGitHubIntegration(cfg, slog.New(slog.DiscardHandler))
	policy := gh.policy
	if err != nil || policy == nil {
		t.Fatalf("policy = %v, %v", policy, err)
	}
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	request := func(h http.Handler, method, host, origin string) int {
		req := httptest.NewRequestWithContext(context.Background(), method, "/heracles.v1.ControlService/List", http.NoBody)
		req.Host = host
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	guarded := serverHandler(cfg, inner, policy)
	if code := request(guarded, http.MethodOptions, "127.0.0.1:8080", "https://evil.example"); code != http.StatusForbidden {
		t.Fatalf("hostile preflight = %d", code)
	}
	if code := request(guarded, http.MethodPost, "evil.example", ""); code != http.StatusForbidden {
		t.Fatalf("rebinding host = %d", code)
	}
	if code := request(guarded, http.MethodPost, "localhost:5173", "http://localhost:5173"); code != http.StatusNoContent {
		t.Fatalf("allowed page = %d", code)
	}
	open := serverHandler(cfg, inner, nil)
	if code := request(open, http.MethodPost, "evil.example", "https://evil.example"); code != http.StatusNoContent {
		t.Fatalf("without the integration the chain changed: %d", code)
	}
}
