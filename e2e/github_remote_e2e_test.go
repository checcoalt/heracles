//go:build e2e

package e2e

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"testing"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"heracles/e2e/harness"
)

// csrfHeader is the header a state-changing GitHub or remote call carries.
const csrfHeader = "X-Heracles-CSRF"

// remoteCall is one remote RPC, sent with csrf in its header when not empty.
type remoteCall struct {
	name  string
	write bool
	call  func(ctx context.Context, vc heraclesv1connect.VersionControlServiceClient, csrf string) error
}

// withCSRF wraps msg in a request carrying csrf, when there is one.
func withCSRF[T any](msg *T, csrf string) *connect.Request[T] {
	req := connect.NewRequest(msg)
	if csrf != "" {
		req.Header().Set(csrfHeader, csrf)
	}
	return req
}

// sessionCalls are the remote RPCs that need the session's GitHub
// authorization: the reads the session alone, the writes its CSRF token
// too. Every one names a scenario or repository that does not matter: the
// refusals under test come before anything is looked up.
func sessionCalls(scenario string) []remoteCall {
	return []remoteCall{
		{"InspectRemoteRepository", false, func(ctx context.Context, vc heraclesv1connect.VersionControlServiceClient, csrf string) error {
			_, err := vc.InspectRemoteRepository(ctx, withCSRF(&heraclesv1.InspectRemoteRepositoryRequest{Owner: "lab", Name: "plant"}, csrf))
			return err
		}},
		{"ListRemoteScenarios", false, func(ctx context.Context, vc heraclesv1connect.VersionControlServiceClient, csrf string) error {
			_, err := vc.ListRemoteScenarios(ctx, withCSRF(&heraclesv1.ListRemoteScenariosRequest{Owner: "lab", Name: "plant", Branch: "trunk"}, csrf))
			return err
		}},
		{"PreviewPush", false, func(ctx context.Context, vc heraclesv1connect.VersionControlServiceClient, csrf string) error {
			_, err := vc.PreviewPush(ctx, withCSRF(&heraclesv1.PreviewPushRequest{ScenarioId: scenario}, csrf))
			return err
		}},
		{"ImportRemoteScenario", true, func(ctx context.Context, vc heraclesv1connect.VersionControlServiceClient, csrf string) error {
			_, err := vc.ImportRemoteScenario(ctx, withCSRF(&heraclesv1.ImportRemoteScenarioRequest{Owner: "lab", Name: "plant", Branch: "trunk", ScenarioPath: "scenarios/plant", ScenarioId: refusedImportID}, csrf))
			return err
		}},
		{"LinkRemoteScenario", true, func(ctx context.Context, vc heraclesv1connect.VersionControlServiceClient, csrf string) error {
			_, err := vc.LinkRemoteScenario(ctx, withCSRF(&heraclesv1.LinkRemoteScenarioRequest{ScenarioId: scenario, Owner: "lab", Name: "plant", Branch: "trunk", ScenarioPath: "scenarios/plant"}, csrf))
			return err
		}},
		{"SetPublication", true, func(ctx context.Context, vc heraclesv1connect.VersionControlServiceClient, csrf string) error {
			_, err := vc.SetPublication(ctx, withCSRF(&heraclesv1.SetPublicationRequest{ScenarioId: scenario, Owner: "lab", Name: "plant"}, csrf))
			return err
		}},
		{"FetchRemote", true, func(ctx context.Context, vc heraclesv1connect.VersionControlServiceClient, csrf string) error {
			_, err := vc.FetchRemote(ctx, withCSRF(&heraclesv1.FetchRemoteRequest{ScenarioId: scenario}, csrf))
			return err
		}},
		{"Push", true, func(ctx context.Context, vc heraclesv1connect.VersionControlServiceClient, csrf string) error {
			_, err := vc.Push(ctx, withCSRF(&heraclesv1.PushRequest{ScenarioId: scenario}, csrf))
			return err
		}},
		{"ReconcilePush", true, func(ctx context.Context, vc heraclesv1connect.VersionControlServiceClient, csrf string) error {
			_, err := vc.ReconcilePush(ctx, withCSRF(&heraclesv1.ReconcilePushRequest{ScenarioId: scenario}, csrf))
			return err
		}},
		{"PreviewGitHubPullRequest", false, func(ctx context.Context, vc heraclesv1connect.VersionControlServiceClient, csrf string) error {
			_, err := vc.PreviewGitHubPullRequest(ctx, withCSRF(&heraclesv1.PreviewGitHubPullRequestRequest{ScenarioId: scenario}, csrf))
			return err
		}},
		{"CreateGitHubPullRequest", true, func(ctx context.Context, vc heraclesv1connect.VersionControlServiceClient, csrf string) error {
			_, err := vc.CreateGitHubPullRequest(ctx, withCSRF(&heraclesv1.CreateGitHubPullRequestRequest{ScenarioId: scenario, Title: "t", HeadSha: "h", BaseSha: "b"}, csrf))
			return err
		}},
		{"ReconcileGitHubPullRequest", true, func(ctx context.Context, vc heraclesv1connect.VersionControlServiceClient, csrf string) error {
			_, err := vc.ReconcileGitHubPullRequest(ctx, withCSRF(&heraclesv1.ReconcileGitHubPullRequestRequest{ScenarioId: scenario}, csrf))
			return err
		}},
	}
}

// importLocal imports the localRepository scenario under id, removed when
// the test ends, and returns its status.
func importLocal(t *testing.T, srv *harness.Server, id string) *heraclesv1.VersionControlStatus {
	t.Helper()
	ctx := context.Background()
	repoDir, _ := localRepository(t, srv)
	t.Cleanup(func() { teardownScenario(srv, id) })
	if _, err := srv.VersionControl.ImportScenario(ctx, connect.NewRequest(&heraclesv1.ImportScenarioRequest{RepositoryPath: repoDir, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioId: id})); err != nil {
		t.Fatalf("ImportScenario: %v", err)
	}
	status, err := srv.VersionControl.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("GetStatus: %v", err)
	}
	return status.Msg
}

// fastForwardsRefuseALocalLink checks that Pull and UpdateFromBase, which
// need no session, refuse a scenario linked to a local repository and
// change nothing.
func fastForwardsRefuseALocalLink(t *testing.T, srv *harness.Server, vc heraclesv1connect.VersionControlServiceClient, id string, status *heraclesv1.VersionControlStatus) {
	t.Helper()
	ctx := context.Background()
	if status.GetRemote() != nil || status.GetBinding().GetRemote() != nil {
		t.Fatalf("a local link reports a remote: %+v", status)
	}
	pull := &heraclesv1.PullRequest{ScenarioId: id, ExpectedRevision: status.GetRevision(), ExpectedBinding: status.GetBinding().GetState(), ExpectedHead: status.GetCurrent().GetHash()}
	if _, err := vc.Pull(ctx, connect.NewRequest(pull)); connect.CodeOf(err) != connect.CodeFailedPrecondition || vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_NOT_REMOTE {
		t.Fatalf("Pull on a local link = %v, want FAILED_PRECONDITION / NOT_REMOTE", err)
	}
	update := &heraclesv1.UpdateFromBaseRequest{ScenarioId: id, ExpectedRevision: status.GetRevision(), ExpectedBinding: status.GetBinding().GetState(), ExpectedHead: status.GetCurrent().GetHash()}
	if _, err := vc.UpdateFromBase(ctx, connect.NewRequest(update)); vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_NOT_REMOTE {
		t.Fatalf("UpdateFromBase on a local link = %v, want NOT_REMOTE", err)
	}
	after, err := srv.VersionControl.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: id}))
	if err != nil || after.Msg.GetRevision() != status.GetRevision() || after.Msg.GetCurrent().GetHash() != status.GetCurrent().GetHash() || after.Msg.GetBinding().GetState() != status.GetBinding().GetState() {
		t.Fatalf("status after the refusals = %+v, %v (nothing may change)", after, err)
	}
}

// refusedImportID is the scenario a refused ImportRemoteScenario names.
const refusedImportID = "e2e-remote-refused"

// noRefusedImport checks the refused imports created no scenario.
func noRefusedImport(t *testing.T, srv *harness.Server) {
	t.Helper()
	_, err := srv.Management.GetTopology(context.Background(), connect.NewRequest(&heraclesv1.GetTopologyRequest{ScenarioId: refusedImportID}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("scenario %s after a refused import: %v, want NOT_FOUND", refusedImportID, err)
	}
}

// TestGitHubRemoteDisabledAgainstTheBinary checks the integration turned
// off: every remote RPC that needs GitHub is refused as
// INTEGRATION_DISABLED before anything runs, the fast-forwards (which need
// no GitHub) refuse a local link as NOT_REMOTE, and local version control is
// unaffected.
func TestGitHubRemoteDisabledAgainstTheBinary(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-remote-off"
	status := importLocal(t, srv, id)
	ctx := context.Background()
	for _, c := range sessionCalls(id) {
		err := c.call(ctx, srv.VersionControl, "")
		if code, reason := githubReason(t, err); code != connect.CodeFailedPrecondition || reason != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_INTEGRATION_DISABLED {
			t.Fatalf("%s with the integration off = %v %v", c.name, code, reason)
		}
	}
	noRefusedImport(t, srv)
	fastForwardsRefuseALocalLink(t, srv, srv.VersionControl, id, status)
}

// TestGitHubRemoteSessionContractAgainstTheBinary checks, with the
// integration enabled and no GitHub authorization, that every remote RPC is
// refused with its reason and without effect: no session cookie, a write
// without the CSRF token, a session not connected; plus the provenance
// policy on a remote RPC and the fast-forwards on a local link.
func TestGitHubRemoteSessionContractAgainstTheBinary(t *testing.T) {
	srv := harness.Start(t, harness.WithGitHub())
	const id = "e2e-remote-session"
	status := importLocal(t, srv, id)
	ctx := context.Background()

	// No cookie: the harness's own client holds none.
	for _, c := range sessionCalls(id) {
		if _, reason := githubReason(t, c.call(ctx, srv.VersionControl, "")); reason != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_SESSION_REQUIRED {
			t.Fatalf("%s without a session = %v", c.name, reason)
		}
	}

	// A browser profile with a session, not connected to GitHub.
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	session, err := heraclesv1connect.NewGitHubServiceClient(client, srv.BaseURL).GetSession(ctx, connect.NewRequest(&heraclesv1.GetSessionRequest{}))
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	csrf := session.Msg.GetCsrfToken()
	if session.Msg.GetSession().GetStatus() != heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_UNAUTHENTICATED || csrf == "" {
		t.Fatalf("session = %+v", session.Msg)
	}
	vc := heraclesv1connect.NewVersionControlServiceClient(client, srv.BaseURL)
	for _, c := range sessionCalls(id) {
		if c.write {
			if _, reason := githubReason(t, c.call(ctx, vc, "")); reason != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_CSRF_INVALID {
				t.Fatalf("%s without the CSRF token = %v", c.name, reason)
			}
			if _, reason := githubReason(t, c.call(ctx, vc, "not-the-token")); reason != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_CSRF_INVALID {
				t.Fatalf("%s with a wrong CSRF token = %v", c.name, reason)
			}
		}
		if code, reason := githubReason(t, c.call(ctx, vc, csrf)); code != connect.CodeFailedPrecondition || reason != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_NOT_AUTHORIZED {
			t.Fatalf("%s not connected = %v %v", c.name, code, reason)
		}
	}
	noRefusedImport(t, srv)

	// The provenance policy guards the remote RPCs like every other one.
	if resp := rawPost(t, srv.BaseURL+"/heracles.v1.VersionControlService/FetchRemote", "", map[string]string{"Origin": "https://evil.example", csrfHeader: csrf}); resp.status != http.StatusForbidden {
		t.Fatalf("FetchRemote from a hostile origin = %d, want 403", resp.status)
	}

	fastForwardsRefuseALocalLink(t, srv, vc, id, status)
}
