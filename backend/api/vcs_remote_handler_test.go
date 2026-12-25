package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"heracles/backend/orchestration/githubauth"
	"heracles/backend/orchestration/githubauth/githubauthtest"
	"heracles/backend/orchestration/vcs"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
)

// authorize runs a device flow for b until its session is authorized with
// the wire access token.
func (s *authServer) authorize(b *apiBrowser) {
	s.t.Helper()
	s.provider.OnPoll(func(context.Context, string) (githubauthtest.Token, error) {
		return githubauthtest.Token{AccessToken: wireAccessToken, RefreshToken: wireRefreshToken, ExpiresIn: 8 * time.Hour}, nil
	})
	start, err := b.github.StartAuthorization(context.Background(), withCSRF(b, &heraclesv1.StartAuthorizationRequest{}))
	if err != nil {
		s.t.Fatalf("StartAuthorization: %v", err)
	}
	b.csrf = start.Msg.GetCsrfToken()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if !s.clock.WaitForWaiters(ctx, 1) {
		s.t.Fatal("the attempt worker is not polling")
	}
	s.clock.Advance(5 * time.Second)
	for {
		if s.open(b).GetSession().GetStatus() == heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_AUTHORIZED {
			return
		}
		select {
		case <-time.After(time.Millisecond):
		case <-ctx.Done():
			s.t.Fatal("never authorized")
		}
	}
}

// githubReasonOf is reasonOf's reason alone.
func githubReasonOf(t *testing.T, err error) heraclesv1.GitHubErrorReason {
	t.Helper()
	_, reason := reasonOf(t, err)
	return reason
}

func TestRemoteOperationsResolveTheSessionByEffect(t *testing.T) {
	fake := &fakeVersionControl{status: vcs.Status{Revision: "r1"}}
	s := newAuthServerWith(t, githubauth.IntegrationReady, fake)
	ctx := context.Background()
	fetch := &heraclesv1.FetchRemoteRequest{ScenarioId: "plant"}
	inspect := &heraclesv1.InspectRemoteRepositoryRequest{Owner: "lab", Name: "plant"}

	// No cookie at all.
	anonymous := s.browser(s.url)
	if _, err := anonymous.vcs.FetchRemote(ctx, connect.NewRequest(fetch)); githubReasonOf(t, err) != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_SESSION_REQUIRED {
		t.Fatalf("FetchRemote without a session = %v", err)
	}
	b := s.browser(s.url)
	s.open(b)
	// A write without the CSRF token; then with it, but nothing connected.
	if _, err := b.vcs.FetchRemote(ctx, connect.NewRequest(fetch)); githubReasonOf(t, err) != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_CSRF_INVALID {
		t.Fatalf("FetchRemote without CSRF = %v", err)
	}
	if _, err := b.vcs.FetchRemote(ctx, withCSRF(b, fetch)); githubReasonOf(t, err) != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_NOT_AUTHORIZED {
		t.Fatalf("FetchRemote unauthenticated = %v", err)
	}
	if _, err := b.vcs.InspectRemoteRepository(ctx, connect.NewRequest(inspect)); githubReasonOf(t, err) != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_NOT_AUTHORIZED {
		t.Fatalf("InspectRemoteRepository unauthenticated = %v", err)
	}
	if fake.gotMethod != "" {
		t.Fatalf("the service ran %s without an authorization", fake.gotMethod)
	}

	s.authorize(b)
	// A read needs the session alone; the service receives the session's
	// own authorization, never anything from the request body.
	if _, err := b.vcs.InspectRemoteRepository(ctx, connect.NewRequest(inspect)); err != nil || fake.gotMethod != "InspectRemoteRepository" || fake.gotToken != wireAccessToken {
		t.Fatalf("InspectRemoteRepository authorized = %v (method %q, token %q)", err, fake.gotMethod, fake.gotToken)
	}
	writes := map[string]func(*connect.Request[heraclesv1.FetchRemoteRequest]) error{
		"FetchRemote": func(r *connect.Request[heraclesv1.FetchRemoteRequest]) error {
			_, err := b.vcs.FetchRemote(ctx, r)
			return err
		},
	}
	for name, call := range writes {
		fake.gotMethod = ""
		if err := call(connect.NewRequest(fetch)); githubReasonOf(t, err) != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_CSRF_INVALID || fake.gotMethod != "" {
			t.Fatalf("%s without CSRF = %v (ran %q)", name, err, fake.gotMethod)
		}
		if err := call(withCSRF(b, fetch)); err != nil || fake.gotMethod != name {
			t.Fatalf("%s with CSRF = %v (ran %q)", name, err, fake.gotMethod)
		}
	}
	for _, write := range []func() error{
		func() error {
			_, err := b.vcs.Push(ctx, connect.NewRequest(&heraclesv1.PushRequest{ScenarioId: "plant"}))
			return err
		},
		func() error {
			_, err := b.vcs.ImportRemoteScenario(ctx, connect.NewRequest(&heraclesv1.ImportRemoteScenarioRequest{ScenarioId: "x", Owner: "o", Name: "r"}))
			return err
		},
		func() error {
			_, err := b.vcs.LinkRemoteScenario(ctx, connect.NewRequest(&heraclesv1.LinkRemoteScenarioRequest{ScenarioId: "x"}))
			return err
		},
	} {
		if err := write(); githubReasonOf(t, err) != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_CSRF_INVALID {
			t.Fatalf("a remote write without CSRF = %v", err)
		}
	}
	// Another profile shares nothing: no global account.
	other := s.browser(s.url)
	s.open(other)
	if _, err := other.vcs.FetchRemote(ctx, withCSRF(other, fetch)); githubReasonOf(t, err) != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_NOT_AUTHORIZED {
		t.Fatalf("another profile = %v", err)
	}
	// A hostile page is refused by the exposure policy before anything.
	hostile := s.browser("http://evil.example")
	if _, err := hostile.vcs.InspectRemoteRepository(ctx, connect.NewRequest(inspect)); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("hostile origin = %v", err)
	}
	// UpdateBranch uses no credential and needs no session.
	if _, err := anonymous.vcs.UpdateBranch(ctx, connect.NewRequest(&heraclesv1.UpdateBranchRequest{ScenarioId: "plant"})); err != nil || fake.gotMethod != "UpdateBranch" {
		t.Fatalf("UpdateBranch without a session = %v", err)
	}
	// After a logout the session's authorization is gone.
	if _, err := b.github.Logout(ctx, withCSRF(b, &heraclesv1.LogoutRequest{})); err != nil {
		t.Fatal(err)
	}
	if _, err := b.vcs.FetchRemote(ctx, withCSRF(b, fetch)); githubReasonOf(t, err) != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_NOT_AUTHORIZED {
		t.Fatalf("FetchRemote after logout = %v", err)
	}
	for where, text := range map[string]string{"wire": s.wire.String(), "logs": s.logs.String()} {
		if strings.Contains(text, wireAccessToken) || strings.Contains(text, wireRefreshToken) {
			t.Fatalf("%s carries a credential", where)
		}
	}
}

func TestRemoteOperationsWithTheIntegrationDisabled(t *testing.T) {
	fake := &fakeVersionControl{}
	client := newVCSClient(t, fake)
	_, err := client.FetchRemote(context.Background(), connect.NewRequest(&heraclesv1.FetchRemoteRequest{ScenarioId: "plant"}))
	if code, reason := reasonOf(t, err); code != connect.CodeFailedPrecondition || reason != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_INTEGRATION_DISABLED {
		t.Fatalf("FetchRemote disabled = %v %v", code, reason)
	}
	if fake.gotMethod != "" {
		t.Fatal("the service ran without the integration")
	}
}

func TestRemoteRoundTripsOverTheWire(t *testing.T) {
	ctx := context.Background()
	b := binding
	b.Remote = vcs.RemoteRepository{ID: 100, Owner: "owner", Name: "repo"}
	fake := &fakeVersionControl{
		status: vcs.Status{Revision: "r1", Linked: true, Binding: b, Base: commit, Current: commit, Remote: &vcs.RemoteStatus{
			VerifiedAt: when, FailedAt: when.Add(time.Hour), Freshness: vcs.FreshnessUnverifiable, Base: &vcs.Comparison{LocalOnly: 1, RemoteOnly: 2},
		}},
		update: vcs.UpdateResult{Revision: "r2", SourcesReplaced: true},
	}
	client := newVCSClient(t, fake)
	st, err := client.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: "plant"}))
	if err != nil {
		t.Fatal(err)
	}
	rs := st.Msg.GetRemote()
	if r := st.Msg.GetBinding().GetRemote(); r.GetOwner() != "owner" || r.GetName() != "repo" || rs.GetFreshness() != heraclesv1.RemoteFreshness_REMOTE_FRESHNESS_UNVERIFIABLE ||
		rs.GetBase().GetLocalOnly() != 1 || rs.GetBase().GetRemoteOnly() != 2 || rs.GetBranch() != nil ||
		!rs.GetVerifiedAt().AsTime().Equal(when) || !rs.GetFailedAt().AsTime().Equal(when.Add(time.Hour)) {
		t.Fatalf("remote status = %+v", rs)
	}
	res, err := client.UpdateBranch(ctx, connect.NewRequest(&heraclesv1.UpdateBranchRequest{ScenarioId: "plant", ExpectedRevision: "r1", ExpectedBinding: "tok", SourceBranch: "main"}))
	if err != nil || res.Msg.GetRevision() != "r2" || !res.Msg.GetSourcesReplaced() || fake.gotRevision != "r1" || fake.gotBinding != "tok" || fake.gotSource != "main" {
		t.Fatalf("UpdateBranch = %+v, %v", res, err)
	}
	if _, err := client.UpdateBranch(ctx, connect.NewRequest(&heraclesv1.UpdateBranchRequest{ScenarioId: " "})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("UpdateBranch with a blank id = %v", err)
	}
}

func TestRemoteRefusalsCarryReasonsAndDetails(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		err    error
		code   connect.Code
		reason heraclesv1.VersionControlReason
	}{
		{vcs.ErrNotRemote, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_NOT_REMOTE},
		{vcs.ErrInvalidRemoteName, connect.CodeInvalidArgument, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_INVALID_REMOTE_NAME},
		{vcs.ErrRemoteUnavailable, connect.CodeUnavailable, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_UNAVAILABLE},
		{vcs.ErrRemoteNotFound, connect.CodeNotFound, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_NOT_FOUND},
		{vcs.ErrRemoteAccessDenied, connect.CodePermissionDenied, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_ACCESS_DENIED},
		{vcs.ErrRemoteMoved, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_MOVED},
		{vcs.ErrPushRejected, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PUSH_REJECTED},
		{vcs.ErrPushUncertain, connect.CodeUnavailable, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PUSH_UNCERTAIN},
		{vcs.ErrRemoteOperationPending, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_OPERATION_PENDING},
		{vcs.ErrRemoteNotFetched, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_NOT_FETCHED},
		{vcs.ErrRemoteAhead, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_AHEAD},
		{vcs.ErrDiverged, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_DIVERGED},
		{vcs.ErrRemoteRateLimited, connect.CodeResourceExhausted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_RATE_LIMITED},
	}
	for _, c := range cases {
		fake := &fakeVersionControl{err: fmt.Errorf("scenario %q: %w", "plant", c.err)}
		_, err := newVCSClient(t, fake).UpdateBranch(ctx, connect.NewRequest(&heraclesv1.UpdateBranchRequest{ScenarioId: "plant"}))
		if connect.CodeOf(err) != c.code || vcsReason(t, err) != c.reason {
			t.Fatalf("%v: %v / %v, want %v / %v", c.err, connect.CodeOf(err), vcsReason(t, err), c.code, c.reason)
		}
	}
	if versionControlError(errors.New("other")) != nil {
		t.Fatal("an unrelated error became a refusal")
	}
}

func TestRemoteReadsAndWritesCarryTheirArguments(t *testing.T) {
	fake := &fakeVersionControl{status: vcs.Status{Revision: "r1"}}
	fake.remoteInfo = vcs.RemoteRepositoryInfo{Owner: "Lab", Name: "plant", DefaultBranch: "trunk", Branches: []vcs.Ref{{Name: "trunk", Hash: "abc"}, {Name: "dev", Hash: "def"}}}
	fake.remoteList = vcs.RemoteScenarioList{Paths: []string{"scenarios/plant", "scenarios/grid"}, Truncated: true}
	fake.link = vcs.BindingResult{Revision: "r2", Binding: binding}
	s := newAuthServerWith(t, githubauth.IntegrationReady, fake)
	ctx := context.Background()
	b := s.browser(s.url)
	s.open(b)
	s.authorize(b)

	// Reads need the session only: no CSRF header is sent.
	info, err := b.vcs.InspectRemoteRepository(ctx, connect.NewRequest(&heraclesv1.InspectRemoteRepositoryRequest{Owner: "lab", Name: "plant"}))
	if err != nil || fake.gotMethod != "InspectRemoteRepository" || fake.gotToken != wireAccessToken {
		t.Fatalf("InspectRemoteRepository = %v (method %q)", err, fake.gotMethod)
	}
	if m := info.Msg; m.GetOwner() != "Lab" || m.GetName() != "plant" || m.GetDefaultBranch() != "trunk" || strings.Join(m.GetBranches(), ",") != "trunk,dev" {
		t.Fatalf("repository = %+v", m)
	}
	list, err := b.vcs.ListRemoteScenarios(ctx, connect.NewRequest(&heraclesv1.ListRemoteScenariosRequest{Owner: "lab", Name: "plant", Branch: "dev"}))
	if err != nil || fake.gotBranch != "dev" || !list.Msg.GetTruncated() || len(list.Msg.GetPaths()) != 2 {
		t.Fatalf("ListRemoteScenarios = %+v, %v", list, err)
	}
	// Writes carry their arguments through, with the CSRF token.
	imported, err := b.vcs.ImportRemoteScenario(ctx, withCSRF(b, &heraclesv1.ImportRemoteScenarioRequest{
		Owner: "lab", Name: "plant", Branch: "trunk", ScenarioPath: "scenarios/plant", ScenarioId: "plant",
	}))
	if err != nil || imported.Msg.GetRevision() != "r2" ||
		fake.gotRemoteImport != (vcs.RemoteImportRequest{Owner: "lab", Name: "plant", Branch: "trunk", ScenarioPath: "scenarios/plant", ScenarioID: "plant"}) {
		t.Fatalf("ImportRemoteScenario = %+v, %v (got %+v)", imported, err, fake.gotRemoteImport)
	}
	confirmed, err := b.vcs.ImportRemoteScenario(ctx, withCSRF(b, &heraclesv1.ImportRemoteScenarioRequest{
		Owner: "lab", Name: "plant", Branch: "trunk", ScenarioPath: ".", ScenarioId: "plant",
		Replacement: &heraclesv1.ImportReplacement{ExpectedRevision: "old-revision", RemovalToken: "reviewed-token"},
	}))
	if err != nil || fake.gotRemoteImport.Replacement == nil || *fake.gotRemoteImport.Replacement != (vcs.ImportReplacement{ExpectedRevision: "old-revision", RemovalToken: "reviewed-token"}) {
		t.Fatalf("replacement on the wire = %+v, %v; received %+v", confirmed, err, fake.gotRemoteImport)
	}
	linked, err := b.vcs.LinkRemoteScenario(ctx, withCSRF(b, &heraclesv1.LinkRemoteScenarioRequest{
		ScenarioId: "plant", ExpectedRevision: "r1", Owner: "lab", Name: "plant", Branch: "trunk", ScenarioPath: "scenarios/plant",
	}))
	if err != nil || linked.Msg.GetRevision() != "r2" || fake.gotRevision != "r1" ||
		fake.gotRemoteLink != (vcs.RemoteLinkRequest{Owner: "lab", Name: "plant", Branch: "trunk", ScenarioPath: "scenarios/plant"}) {
		t.Fatalf("LinkRemoteScenario = %+v, %v (got %+v)", linked, err, fake.gotRemoteLink)
	}
	if _, err := b.vcs.Push(ctx, withCSRF(b, &heraclesv1.PushRequest{ScenarioId: "plant", ExpectedBinding: "tok", ExpectedHead: "abc"})); err != nil || fake.gotMethod != "Push" || fake.gotBinding != "tok" || fake.gotHead != "abc" {
		t.Fatalf("Push = %v (binding %q, head %q)", err, fake.gotBinding, fake.gotHead)
	}
}
