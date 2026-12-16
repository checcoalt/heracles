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
		changed := s.svc.Changed()
		if s.open(b).GetSession().GetStatus() == heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_AUTHORIZED {
			return
		}
		select {
		case <-changed:
		case <-ctx.Done():
			s.t.Fatal("never authorized")
		}
	}
}

// githubReasonOf is reasonOf's reason alone.
func githubReasonOf(t *testing.T, err error) heraclesv1.GitHubErrorReason {
	t.Helper()
	_, reason, _ := reasonOf(t, err)
	return reason
}

func TestRemoteOperationsResolveTheSessionByEffect(t *testing.T) {
	fake := &fakeVersionControl{status: vcs.Status{Revision: "r1"}}
	s := newAuthServerWith(t, githubauth.IntegrationReady, fake)
	ctx := context.Background()
	fetch := &heraclesv1.FetchRemoteRequest{ScenarioId: "plant"}
	preview := &heraclesv1.PreviewPushRequest{ScenarioId: "plant"}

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
	if _, err := b.vcs.PreviewPush(ctx, connect.NewRequest(preview)); githubReasonOf(t, err) != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_NOT_AUTHORIZED {
		t.Fatalf("PreviewPush unauthenticated = %v", err)
	}
	if fake.gotMethod != "" {
		t.Fatalf("the service ran %s without an authorization", fake.gotMethod)
	}

	s.authorize(b)
	// A read needs the session alone; the service receives the session's
	// own authorization, never anything from the request body.
	if _, err := b.vcs.PreviewPush(ctx, connect.NewRequest(preview)); err != nil || fake.gotMethod != "PreviewPush" || fake.gotToken != wireAccessToken {
		t.Fatalf("PreviewPush authorized = %v (method %q, token %q)", err, fake.gotMethod, fake.gotToken)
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
			_, err := b.vcs.ReconcilePush(ctx, connect.NewRequest(&heraclesv1.ReconcilePushRequest{ScenarioId: "plant"}))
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
		func() error {
			_, err := b.vcs.SetPublication(ctx, connect.NewRequest(&heraclesv1.SetPublicationRequest{ScenarioId: "x"}))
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
	if _, err := hostile.vcs.PreviewPush(ctx, connect.NewRequest(preview)); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("hostile origin = %v", err)
	}
	// Pull and UpdateFromBase use no credential and need no session.
	fake.update = vcs.UpdateResult{BranchResult: vcs.BranchResult{Revision: "r2", Binding: binding}, Outcome: vcs.UpdateUnchanged}
	if _, err := anonymous.vcs.Pull(ctx, connect.NewRequest(&heraclesv1.PullRequest{ScenarioId: "plant"})); err != nil || fake.gotMethod != "Pull" {
		t.Fatalf("Pull without a session = %v", err)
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
	if code, reason, _ := reasonOf(t, err); code != connect.CodeFailedPrecondition || reason != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_INTEGRATION_DISABLED {
		t.Fatalf("FetchRemote disabled = %v %v", code, reason)
	}
	if fake.gotMethod != "" {
		t.Fatal("the service ran without the integration")
	}
}

func TestRemoteRoundTripsOverTheWire(t *testing.T) {
	ctx := context.Background()
	remote := vcs.Remote{Provider: "github.com", Base: vcs.RemoteRepository{ID: 100, Owner: "owner", Name: "repo"}, Publication: vcs.RemoteRepository{ID: 200, Owner: "me", Name: "repo"}}
	b := binding
	b.Remote = remote
	fake := &fakeVersionControl{
		status: vcs.Status{Revision: "r1", Linked: true, Binding: b, Base: commit, Current: commit, Remote: &vcs.RemoteStatus{
			BaseHead: "abc", PublicationHead: "def", VerifiedAt: when, AttemptedAt: when, Failure: "unavailable",
			Freshness:   vcs.FreshnessUnverifiable,
			Base:        vcs.Comparison{Known: true, Kind: vcs.RelationBehind, RemoteOnly: 2, MergeBase: "abc"},
			Publication: vcs.Comparison{Known: true, Kind: vcs.RelationAhead, LocalOnly: 1},
			Pending:     &vcs.PendingPush{Branch: "feature", Old: "def", New: "abc", StartedAt: when, Uncertain: true},
		}},
		update: vcs.UpdateResult{BranchResult: vcs.BranchResult{Revision: "r2", Binding: b, SourcesReplaced: true}, Outcome: vcs.UpdateFastForwarded, BaseAdvanced: true},
	}
	client := newVCSClient(t, fake)
	st, err := client.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: "plant"}))
	if err != nil {
		t.Fatal(err)
	}
	rs := st.Msg.GetRemote()
	if st.Msg.GetBinding().GetRemote().GetPublication().GetId() != 200 || rs.GetFreshness() != heraclesv1.RemoteFreshness_REMOTE_FRESHNESS_UNVERIFIABLE ||
		rs.GetBase().GetKind() != heraclesv1.RelationKind_RELATION_KIND_BEHIND || rs.GetBase().GetRemoteOnly() != 2 || rs.GetPublication().GetLocalOnly() != 1 ||
		!rs.GetPending().GetUncertain() || rs.GetPending().GetNewCommit() != "abc" || rs.GetVerifiedAt() == nil || rs.GetFailure() != "unavailable" {
		t.Fatalf("remote status = %+v", rs)
	}
	req := &heraclesv1.UpdateFromBaseRequest{ScenarioId: "plant", ExpectedRevision: "r1", ExpectedBinding: "tok", ExpectedHead: "abc", ExpectedTarget: "def"}
	res, err := client.UpdateFromBase(ctx, connect.NewRequest(req))
	if err != nil || res.Msg.GetOutcome() != heraclesv1.UpdateOutcome_UPDATE_OUTCOME_FAST_FORWARDED || !res.Msg.GetBaseAdvanced() || !res.Msg.GetSourcesReplaced() {
		t.Fatalf("UpdateFromBase = %+v, %v", res, err)
	}
	if fake.gotUpdate != (vcs.UpdateRequest{ExpectedRevision: "r1", ExpectedBinding: "tok", ExpectedHead: "abc", ExpectedTarget: "def"}) {
		t.Fatalf("request = %+v", fake.gotUpdate)
	}
	for outcome, want := range map[vcs.UpdateOutcome]heraclesv1.UpdateOutcome{vcs.UpdateUnchanged: heraclesv1.UpdateOutcome_UPDATE_OUTCOME_UNCHANGED, vcs.UpdateAlreadyAhead: heraclesv1.UpdateOutcome_UPDATE_OUTCOME_ALREADY_AHEAD, 0: heraclesv1.UpdateOutcome_UPDATE_OUTCOME_UNSPECIFIED} {
		fake.update.Outcome = outcome
		res, err := client.Pull(ctx, connect.NewRequest(&heraclesv1.PullRequest{ScenarioId: "plant"}))
		if err != nil || res.Msg.GetOutcome() != want {
			t.Fatalf("Pull outcome %v = %+v, %v", outcome, res, err)
		}
	}
	for outcome, want := range map[vcs.PushOutcome]heraclesv1.PushOutcome{vcs.PushPublished: heraclesv1.PushOutcome_PUSH_OUTCOME_PUBLISHED, vcs.PushNotPublished: heraclesv1.PushOutcome_PUSH_OUTCOME_NOT_PUBLISHED, vcs.PushNothingPending: heraclesv1.PushOutcome_PUSH_OUTCOME_NOTHING_PENDING, 0: heraclesv1.PushOutcome_PUSH_OUTCOME_UNSPECIFIED} {
		if got := toProtoPushOutcome(outcome); got != want {
			t.Fatalf("push outcome %v = %v", outcome, got)
		}
	}
	if out := toProtoPushResult(vcs.PushResult{Outcome: vcs.PushPublished, Commit: "abc", Status: fake.status}); out.GetStatus().GetRemote() == nil || out.GetCommit() != "abc" {
		t.Fatalf("push result = %+v", out)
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
		{vcs.ErrRemoteChanged, connect.CodeAborted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_CHANGED},
		{vcs.ErrPushRejected, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PUSH_REJECTED},
		{vcs.ErrPushUncertain, connect.CodeUnavailable, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PUSH_UNCERTAIN},
		{vcs.ErrPushPending, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PUSH_PENDING},
		{vcs.ErrTargetChanged, connect.CodeAborted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_TARGET_CHANGED},
		{vcs.ErrRemoteNotFetched, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_NOT_FETCHED},
		{vcs.ErrPublicationRequired, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PUBLICATION_REQUIRED},
		{vcs.ErrPublicationInvalid, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PUBLICATION_INVALID},
		{vcs.ErrNothingToPush, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_NOTHING_TO_PUSH},
		{vcs.ErrRemoteAhead, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_AHEAD},
		{&vcs.RemoteRateLimitedError{RetryAfter: 1500 * time.Millisecond}, connect.CodeResourceExhausted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_RATE_LIMITED},
	}
	for _, c := range cases {
		fake := &fakeVersionControl{err: fmt.Errorf("scenario %q: %w", "plant", c.err)}
		_, err := newVCSClient(t, fake).UpdateFromBase(ctx, connect.NewRequest(&heraclesv1.UpdateFromBaseRequest{ScenarioId: "plant"}))
		if connect.CodeOf(err) != c.code || vcsReason(t, err) != c.reason {
			t.Fatalf("%v: %v / %v, want %v / %v", c.err, connect.CodeOf(err), vcsReason(t, err), c.code, c.reason)
		}
	}
	diverged := &vcs.DivergedError{Local: "aaa", Remote: "bbb", MergeBase: "ccc", LocalOnly: 2, RemoteOnly: 3}
	_, err := newVCSClient(t, &fakeVersionControl{err: diverged}).Pull(ctx, connect.NewRequest(&heraclesv1.PullRequest{ScenarioId: "plant"}))
	detail := vcsDetail(t, err)
	if detail.GetReason() != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_DIVERGED || detail.GetLocalCommit() != "aaa" || detail.GetRemoteCommit() != "bbb" || detail.GetMergeBase() != "ccc" || detail.GetLocalOnly() != 2 || detail.GetRemoteOnly() != 3 {
		t.Fatalf("divergence detail = %+v", detail)
	}
	_, err = newVCSClient(t, &fakeVersionControl{err: &vcs.RemoteRateLimitedError{RetryAfter: 1500 * time.Millisecond}}).Pull(ctx, connect.NewRequest(&heraclesv1.PullRequest{ScenarioId: "plant"}))
	if vcsDetail(t, err).GetRetryAfterSeconds() != 2 {
		t.Fatalf("rate limit detail = %+v", vcsDetail(t, err))
	}
	if versionControlReason(errors.New("other")) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_UNSPECIFIED {
		t.Fatal("an unrelated error got a reason")
	}
}

// vcsDetail extracts the whole VersionControlError detail of err.
func vcsDetail(t *testing.T, err error) *heraclesv1.VersionControlError {
	t.Helper()
	var cerr *connect.Error
	if !errors.As(err, &cerr) {
		t.Fatalf("not a Connect error: %v", err)
	}
	for _, d := range cerr.Details() {
		if v, derr := d.Value(); derr == nil {
			if ve, ok := v.(*heraclesv1.VersionControlError); ok {
				return ve
			}
		}
	}
	t.Fatalf("no VersionControlError detail in %v", err)
	return nil
}

func TestRemoteReadsAndWritesCarryTheirArguments(t *testing.T) {
	fake := &fakeVersionControl{status: vcs.Status{Revision: "r1"}}
	repo := &fake.remoteInfo.Repository
	repo.ID, repo.Owner, repo.Name = 7, "lab", "plant"
	repo.Private, repo.Fork, repo.DefaultBranch, repo.CanPull, repo.CanPush, repo.HTMLURL = true, true, "trunk", true, false, "https://github.com/lab/plant"
	parent := repo.RepositoryRef
	parent.ID, parent.Owner = 5, "org"
	repo.Parent, repo.Source = &parent, &parent
	fake.remoteInfo.Branches = []vcs.Ref{{Name: "trunk", Hash: "abc"}, {Name: "dev", Hash: "def"}}
	fake.remoteList = vcs.RemoteScenarioList{Paths: []string{"scenarios/plant", "scenarios/grid"}, Truncated: true}
	fake.link = vcs.LinkResult{Revision: "r2", Binding: binding}
	fake.push = vcs.PushResult{Outcome: vcs.PushNotPublished, Commit: "abc"}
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
	r := info.Msg.GetRepository()
	if r.GetIdentity().GetId() != 7 || r.GetIdentity().GetOwner() != "lab" || !r.GetPrivate() || !r.GetFork() || r.GetDefaultBranch() != "trunk" ||
		!r.GetCanPull() || r.GetCanPush() || r.GetParent().GetId() != 5 || r.GetSource().GetOwner() != "org" || r.GetHtmlUrl() != "https://github.com/lab/plant" ||
		len(info.Msg.GetBranches()) != 2 || info.Msg.GetBranches()[1].GetName() != "dev" {
		t.Fatalf("repository info = %+v", info.Msg)
	}
	list, err := b.vcs.ListRemoteScenarios(ctx, connect.NewRequest(&heraclesv1.ListRemoteScenariosRequest{Owner: "lab", Name: "plant", Branch: "dev"}))
	if err != nil || fake.gotBranch != "dev" || !list.Msg.GetTruncated() || len(list.Msg.GetPaths()) != 2 {
		t.Fatalf("ListRemoteScenarios = %+v, %v", list, err)
	}
	// A push preview crosses the wire whole: the branch (the base itself
	// here), every changed path and the ones outside the scenario, each with
	// its cap, and the blocking reason.
	inside := vcs.Change{Path: "src/files/run.py", Kind: vcs.ChangeModified, FromMode: vcs.ModeRegular, ToMode: vcs.ModeRegular, FromSize: 1, ToSize: 2, Textual: true}
	outside := vcs.Change{Path: "README.md", Kind: vcs.ChangeAdded, ToMode: vcs.ModeRegular, ToSize: 3}
	fake.preview = vcs.PushPreview{
		Destination: vcs.RemoteRepository{ID: 200, Owner: "me", Name: "repo"}, Branch: "main", RemoteHead: "def", LocalHead: "abc",
		Commits: []vcs.CommitInfo{commit}, CommitsCapped: true,
		Changes: []vcs.Change{inside, outside}, ChangesCapped: true,
		OutsideChanges: []vcs.Change{outside}, OutsideCapped: true,
		Blocked: vcs.ErrRemoteAhead,
	}
	p, err := b.vcs.PreviewPush(ctx, connect.NewRequest(&heraclesv1.PreviewPushRequest{ScenarioId: "plant"}))
	if err != nil {
		t.Fatalf("PreviewPush: %v", err)
	}
	m := p.Msg
	if m.GetDestination().GetId() != 200 || m.GetBranch() != "main" || m.GetRemoteHead() != "def" || m.GetLocalHead() != "abc" ||
		len(m.GetCommits()) != 1 || !m.GetCommitsCapped() ||
		len(m.GetChanges()) != 2 || m.GetChanges()[0].GetPath() != "src/files/run.py" || m.GetChanges()[1].GetPath() != "README.md" || !m.GetChangesCapped() ||
		len(m.GetOutsideChanges()) != 1 || m.GetOutsideChanges()[0].GetPath() != "README.md" || m.GetOutsideChanges()[0].GetKind() != heraclesv1.ChangeKind_CHANGE_KIND_ADDED || !m.GetOutsideCapped() ||
		m.GetBlocked() != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_AHEAD || m.GetBlockedMessage() == "" {
		t.Fatalf("push preview on the wire = %+v", m)
	}

	// Writes carry their arguments through, with the CSRF token.
	imported, err := b.vcs.ImportRemoteScenario(ctx, withCSRF(b, &heraclesv1.ImportRemoteScenarioRequest{
		Owner: "lab", Name: "plant", Branch: "trunk", ScenarioPath: "scenarios/plant", ScenarioId: "plant", PublicationOwner: "me", PublicationName: "plant",
	}))
	if err != nil || imported.Msg.GetRevision() != "r2" ||
		fake.gotRemoteImport != (vcs.RemoteImportRequest{Owner: "lab", Name: "plant", Branch: "trunk", ScenarioPath: "scenarios/plant", ScenarioID: "plant", PublicationOwner: "me", PublicationName: "plant"}) {
		t.Fatalf("ImportRemoteScenario = %+v, %v (got %+v)", imported, err, fake.gotRemoteImport)
	}
	fake.link.Recovery = "previous.heracles-recovery.tar.gz"
	confirmed, err := b.vcs.ImportRemoteScenario(ctx, withCSRF(b, &heraclesv1.ImportRemoteScenarioRequest{
		Owner: "lab", Name: "plant", Branch: "trunk", ScenarioPath: ".", ScenarioId: "plant",
		Replacement: &heraclesv1.ImportReplacement{ExpectedRevision: "old-revision", RemovalToken: "reviewed-token", EditingSession: "tab-aaaaaaaa"},
	}))
	if err != nil || fake.gotRemoteImport.Replacement == nil || *fake.gotRemoteImport.Replacement != (vcs.ImportReplacement{ExpectedRevision: "old-revision", RemovalToken: "reviewed-token", EditingSession: "tab-aaaaaaaa"}) || confirmed.Msg.GetRecovery() != fake.link.Recovery {
		t.Fatalf("replacement on the wire = %+v, %v; received %+v", confirmed, err, fake.gotRemoteImport)
	}
	linked, err := b.vcs.LinkRemoteScenario(ctx, withCSRF(b, &heraclesv1.LinkRemoteScenarioRequest{
		ScenarioId: "plant", ExpectedRevision: "r1", Owner: "lab", Name: "plant", Branch: "trunk", ScenarioPath: "scenarios/plant",
	}))
	if err != nil || linked.Msg.GetRevision() != "r2" || fake.gotRevision != "r1" ||
		fake.gotRemoteLink != (vcs.RemoteLinkRequest{Owner: "lab", Name: "plant", Branch: "trunk", ScenarioPath: "scenarios/plant"}) {
		t.Fatalf("LinkRemoteScenario = %+v, %v (got %+v)", linked, err, fake.gotRemoteLink)
	}
	published, err := b.vcs.SetPublication(ctx, withCSRF(b, &heraclesv1.SetPublicationRequest{ScenarioId: "plant", ExpectedBinding: "tok", Owner: "me", Name: "plant"}))
	if err != nil || published.Msg.GetBinding().GetState() != binding.State || fake.gotBinding != "tok" || fake.gotName != "me/plant" {
		t.Fatalf("SetPublication = %+v, %v", published, err)
	}
	reconciled, err := b.vcs.ReconcilePush(ctx, withCSRF(b, &heraclesv1.ReconcilePushRequest{ScenarioId: "plant"}))
	if err != nil || reconciled.Msg.GetOutcome() != heraclesv1.PushOutcome_PUSH_OUTCOME_NOT_PUBLISHED || reconciled.Msg.GetCommit() != "abc" {
		t.Fatalf("ReconcilePush = %+v, %v", reconciled, err)
	}
}
