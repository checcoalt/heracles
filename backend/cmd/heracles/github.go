package main

import (
	"io"
	"log/slog"
	"net/http"
	"strings"

	"heracles/backend/adapters/github"
	"heracles/backend/api"
	"heracles/backend/config"
	domaingithub "heracles/backend/domain/github"
	"heracles/backend/orchestration/diagnostics"
	"heracles/backend/orchestration/githubauth"
)

// gitHubIntegration is the authorization service and, only when the
// integration is ready, the GitHub clients and the exposure policy.
type gitHubIntegration struct {
	auth    *githubauth.Service
	policy  *api.OriginPolicy
	repos   domaingithub.Repositories
	gitHTTP *http.Client
	// origins are the browser origins the policy admits.
	origins []string
}

// newGitHubIntegration builds the authorization service, plus the GitHub
// clients and exposure policy only when the integration is ready; otherwise
// the API behaves as without it.
func newGitHubIntegration(cfg *config.AppConfig, logger *slog.Logger) (gitHubIntegration, error) {
	settings := githubauth.SettingsFrom(cfg)
	if settings.State != githubauth.IntegrationReady {
		return gitHubIntegration{auth: githubauth.New(settings, nil, githubauth.SystemClock{}, logger)}, nil
	}
	client, err := github.New(github.Options{
		ClientID:            cfg.GitHub.ClientID,
		RequestTimeout:      cfg.GitHub.RequestTimeout,
		MaxResponseBytes:    cfg.GitHub.MaxResponseBytes,
		ListingMaxBytes:     cfg.GitHub.ListingMaxBytes,
		PullRequestMaxBytes: cfg.GitHub.PullRequestResponseMaxBytes,
		MessageMaxBytes:     cfg.GitHub.RemoteMessageMaxBytes,
		UseEnvironmentProxy: cfg.GitHub.UseEnvironmentProxy,
	})
	if err != nil {
		return gitHubIntegration{}, err
	}
	origins, hosts := cfg.API.AllowedOriginSet()
	return gitHubIntegration{
		auth:    githubauth.New(settings, client, githubauth.SystemClock{}, logger),
		policy:  api.NewOriginPolicy(origins, hosts, logger),
		repos:   client,
		origins: origins,
		// GitHub answers a push only after the whole pack, so a Git response
		// is awaited as long as the remote operation may last.
		gitHTTP: github.NewGitHTTPClient(github.GitClientOptions{
			ResponseHeaderTimeout: cfg.GitHub.RemoteOperationTimeout,
			UseEnvironmentProxy:   cfg.GitHub.UseEnvironmentProxy,
		}),
	}, nil
}

// printGitHubIntegration reports the integration's state as one startup
// line in the shared vocabulary: [INFO] disabled, [WARN] requested but
// refused (with every problem, so the operator can fix the configuration),
// [OK] enabled with the origins the exposure policy admits.
func printGitHubIntegration(w io.Writer, integration githubauth.Integration, origins []string) {
	r := diagnostics.Result{Label: "GitHub integration"}
	switch integration.State {
	case githubauth.IntegrationReady:
		r.Status = diagnostics.StatusOK
		r.Detail = "enabled; local exposure policy active for " + strings.Join(origins, ", ")
	case githubauth.IntegrationUnavailable:
		r.Status = diagnostics.StatusWarning
		r.Detail = "requested but not enabled, the rest of Heracles runs as usual: " + strings.Join(integration.Problems, "; ")
	default:
		r.Status = diagnostics.StatusInfo
		r.Detail = "disabled (github.enabled = false)"
	}
	printCheckResult(w, r)
}
