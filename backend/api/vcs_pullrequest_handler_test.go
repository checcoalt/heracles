package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"heracles/backend/orchestration/githubauth"
	"heracles/backend/orchestration/vcs"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
)

// newVCSClientWithSession serves the handler behind an authorized session
// and returns a client that sends the session's cookie and CSRF token.
func newVCSClientWithSession(t *testing.T, svc vcs.VersionControl) heraclesv1connect.VersionControlServiceClient {
	t.Helper()
	s := newAuthServerWith(t, githubauth.IntegrationReady, svc)
	b := s.browser(s.url)
	s.open(b)
	s.authorize(b)
	csrf := connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			req.Header().Set(CSRFHeader, b.csrf)
			return next(ctx, req)
		}
	})
	return heraclesv1connect.NewVersionControlServiceClient(b.client, s.url, connect.WithInterceptors(csrf))
}

func TestPullRequestCallsResolveTheSessionByEffect(t *testing.T) {
	fake := &fakeVersionControl{prResult: vcs.PullRequestResult{Outcome: vcs.PullRequestCreated, PullRequest: &vcs.PullRequestInfo{Number: 4}}}
	s := newAuthServerWith(t, githubauth.IntegrationReady, fake)
	ctx := context.Background()
	preview := &heraclesv1.PreviewGitHubPullRequestRequest{ScenarioId: "plant"}
	create := &heraclesv1.CreateGitHubPullRequestRequest{ScenarioId: "plant", ExpectedBinding: "tok", HeadSha: "abc", BaseSha: "def", Title: "T", Body: "B"}

	anonymous := s.browser(s.url)
	if _, err := anonymous.vcs.PreviewGitHubPullRequest(ctx, connect.NewRequest(preview)); githubReasonOf(t, err) != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_SESSION_REQUIRED {
		t.Fatalf("preview without a session = %v", err)
	}
	b := s.browser(s.url)
	s.open(b)
	if _, err := b.vcs.PreviewGitHubPullRequest(ctx, connect.NewRequest(preview)); githubReasonOf(t, err) != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_NOT_AUTHORIZED {
		t.Fatalf("preview unauthenticated = %v", err)
	}
	s.authorize(b)
	// The preview is a read: the session alone.
	if _, err := b.vcs.PreviewGitHubPullRequest(ctx, connect.NewRequest(preview)); err != nil || fake.gotMethod != "PreviewPullRequest" || fake.gotToken != wireAccessToken {
		t.Fatalf("preview = %v (method %q, token %q)", err, fake.gotMethod, fake.gotToken)
	}
	// The creation changes state on GitHub: the CSRF token too, or the
	// service is never reached.
	fake.gotMethod = ""
	if _, err := b.vcs.CreateGitHubPullRequest(ctx, connect.NewRequest(create)); githubReasonOf(t, err) != heraclesv1.GitHubErrorReason_GIT_HUB_ERROR_REASON_CSRF_INVALID || fake.gotMethod != "" {
		t.Fatalf("creation without CSRF = %v (ran %q)", err, fake.gotMethod)
	}
	res, err := b.vcs.CreateGitHubPullRequest(ctx, withCSRF(b, create))
	if err != nil || fake.gotMethod != "CreatePullRequest" || fake.gotToken != wireAccessToken ||
		fake.gotPullRequest != (vcs.PullRequestRequest{ExpectedBinding: "tok", HeadSHA: "abc", BaseSHA: "def", Title: "T", Body: "B"}) ||
		res.Msg.GetOutcome() != heraclesv1.GitHubPullRequestOutcome_GIT_HUB_PULL_REQUEST_OUTCOME_CREATED || res.Msg.GetPullRequest().GetNumber() != 4 {
		t.Fatalf("creation = %+v, %v (got %+v)", res, err, fake.gotPullRequest)
	}
	// Its old verification says what replaces it.
	if _, err := b.vcs.ReconcileGitHubPullRequest(ctx, withCSRF(b, &heraclesv1.ReconcileGitHubPullRequestRequest{ScenarioId: "plant"})); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("verification = %v, want Unimplemented", err)
	}
	// A blank scenario id is refused before the session is even read.
	if _, err := b.vcs.CreateGitHubPullRequest(ctx, withCSRF(b, &heraclesv1.CreateGitHubPullRequestRequest{ScenarioId: " "})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("creation with a blank id = %v", err)
	}
	if _, err := b.vcs.PreviewGitHubPullRequest(ctx, connect.NewRequest(&heraclesv1.PreviewGitHubPullRequestRequest{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("preview with a blank id = %v", err)
	}
	for where, text := range map[string]string{"wire": s.wire.String(), "logs": s.logs.String()} {
		if strings.Contains(text, wireAccessToken) || strings.Contains(text, wireRefreshToken) {
			t.Fatalf("%s carries a credential", where)
		}
	}
}

func TestPullRequestPreviewAndResultsOverTheWire(t *testing.T) {
	ctx := context.Background()
	repo := vcs.RemoteRepository{ID: 100, Owner: "owner", Name: "repo"}
	fork := vcs.RemoteRepository{ID: 200, Owner: "me", Name: "repo"}
	open := &vcs.PullRequestInfo{Number: 3, Draft: true, Title: "Open", URL: "https://github.com/owner/repo/pull/3", Author: "me", HeadSHA: "h", BaseSHA: "b", CreatedAt: when}
	fake := &fakeVersionControl{prPreview: vcs.PullRequestPreview{
		Account: "me", BindingState: "tok",
		Head:      vcs.PullRequestSide{Repository: fork, Branch: "work", SHA: "h"},
		Base:      vcs.PullRequestSide{Repository: repo, Branch: "trunk", SHA: "b"},
		LocalHead: "l", Unpublished: 2, UnpublishedCapped: true, MergeBase: "m", MultipleMergeBases: true,
		Commits: []vcs.CommitInfo{commit}, CommitsCapped: true,
		Changes: []vcs.Change{
			{Path: "scenarios/plant/src/b.py", FromPath: "scenarios/plant/src/a.py", Kind: vcs.ChangeRenamed, Textual: true, Patch: "@@ -1 +1 @@\n"},
			{Path: "docs/x.bin", Kind: vcs.ChangeAdded},
		},
		ChangesComplete: false, PatchTruncated: true, ScenarioPath: "scenarios/plant", OutsideChanges: 1, Uncommitted: 5,
		Open:           open,
		Blocked:        fmt.Errorf("%w: too many files", vcs.ErrPreviewIncomplete),
		SuggestedTitle: "Title", SuggestedBody: "- m\n",
	}}
	client := newVCSClientWithSession(t, fake)
	got, err := client.PreviewGitHubPullRequest(ctx, connect.NewRequest(&heraclesv1.PreviewGitHubPullRequestRequest{ScenarioId: "plant"}))
	if err != nil {
		t.Fatal(err)
	}
	p := got.Msg
	if p.GetAccount() != "me" || p.GetBindingState() != "tok" || p.GetHead().GetRepository().GetId() != 200 || p.GetHead().GetBranch() != "work" || p.GetHead().GetSha() != "h" ||
		p.GetBase().GetRepository().GetOwner() != "owner" || p.GetBase().GetBranch() != "trunk" || p.GetLocalHead() != "l" || p.GetUnpublished() != 2 || !p.GetUnpublishedCapped() ||
		p.GetMergeBase() != "m" || !p.GetMultipleMergeBases() || len(p.GetCommits()) != 1 || !p.GetCommitsCapped() || p.GetChangesComplete() || !p.GetPatchTruncated() ||
		p.GetScenarioPath() != "scenarios/plant" || p.GetOutsideChanges() != 1 || p.GetUncommitted() != 5 ||
		p.GetSuggestedTitle() != "Title" || p.GetSuggestedBody() != "- m\n" {
		t.Fatalf("preview = %+v", p)
	}
	if c := p.GetChanges(); len(c) != 2 || c[0].GetKind() != heraclesv1.ChangeKind_CHANGE_KIND_RENAMED || c[0].GetFromPath() != "scenarios/plant/src/a.py" ||
		c[0].GetPatch() != "@@ -1 +1 @@\n" || c[1].GetTextual() || c[1].GetPatch() != "" {
		t.Fatalf("changes = %+v", c)
	}
	if o := p.GetOpen(); o.GetNumber() != 3 || o.GetState() != heraclesv1.GitHubPullRequestState_GIT_HUB_PULL_REQUEST_STATE_OPEN || !o.GetDraft() ||
		o.GetUrl() != "https://github.com/owner/repo/pull/3" || o.GetAuthor() != "me" || o.GetHeadSha() != "h" || o.GetBaseSha() != "b" || !o.GetCreatedAt().AsTime().Equal(when) {
		t.Fatalf("open = %+v", o)
	}
	if p.GetBlocked() != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PREVIEW_INCOMPLETE || !strings.Contains(p.GetBlockedMessage(), "too many files") {
		t.Fatalf("blocked = %v %q", p.GetBlocked(), p.GetBlockedMessage())
	}
	// Patches travel with a pull request preview only.
	fake.status = vcs.Status{Revision: "r1", Linked: true, Binding: binding, Base: commit, Current: commit, Changes: fake.prPreview.Changes}
	st, err := client.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: "plant"}))
	if err != nil || st.Msg.GetChanges()[0].GetPatch() != "" || st.Msg.GetChanges()[0].GetFromPath() != "scenarios/plant/src/a.py" {
		t.Fatalf("status changes = %+v, %v", st.Msg.GetChanges(), err)
	}
	// An unblocked preview without an open pull request.
	fake.prPreview = vcs.PullRequestPreview{Head: vcs.PullRequestSide{Repository: repo}, Base: vcs.PullRequestSide{Repository: repo}}
	if got, err := client.PreviewGitHubPullRequest(ctx, connect.NewRequest(&heraclesv1.PreviewGitHubPullRequestRequest{ScenarioId: "plant"})); err != nil ||
		got.Msg.GetBlocked() != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_UNSPECIFIED || got.Msg.GetOpen() != nil {
		t.Fatalf("plain preview = %+v, %v", got, err)
	}
	for outcome, want := range map[vcs.PullRequestOutcome]heraclesv1.GitHubPullRequestOutcome{
		vcs.PullRequestCreated: heraclesv1.GitHubPullRequestOutcome_GIT_HUB_PULL_REQUEST_OUTCOME_CREATED,
		vcs.PullRequestReused:  heraclesv1.GitHubPullRequestOutcome_GIT_HUB_PULL_REQUEST_OUTCOME_REUSED,
		0:                      heraclesv1.GitHubPullRequestOutcome_GIT_HUB_PULL_REQUEST_OUTCOME_UNSPECIFIED,
	} {
		fake.prResult = vcs.PullRequestResult{Outcome: outcome, HeadMoved: outcome == vcs.PullRequestCreated}
		res, err := client.CreateGitHubPullRequest(ctx, connect.NewRequest(&heraclesv1.CreateGitHubPullRequestRequest{ScenarioId: "plant"}))
		if err != nil || res.Msg.GetOutcome() != want || res.Msg.GetHeadMoved() != (outcome == vcs.PullRequestCreated) || res.Msg.GetPullRequest() != nil {
			t.Fatalf("outcome %v = %+v, %v", outcome, res, err)
		}
	}
}

func TestPullRequestRefusalsCarryReasons(t *testing.T) {
	ctx := context.Background()
	fake := &fakeVersionControl{}
	client := newVCSClientWithSession(t, fake)
	for _, c := range []struct {
		err    error
		code   connect.Code
		reason heraclesv1.VersionControlReason
	}{
		{vcs.ErrHeadNotPublished, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_HEAD_NOT_PUBLISHED},
		{vcs.ErrPreviewStale, connect.CodeAborted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PREVIEW_STALE},
		{vcs.ErrNothingToPropose, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_NOTHING_TO_PROPOSE},
		{vcs.ErrPreviewIncomplete, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PREVIEW_INCOMPLETE},
		{vcs.ErrPullRequestUncertain, connect.CodeUnavailable, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PULL_REQUEST_UNCERTAIN},
		{vcs.ErrPullRequestRejected, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PULL_REQUEST_REJECTED},
		{vcs.ErrPullRequestInvalid, connect.CodeInvalidArgument, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PULL_REQUEST_INVALID},
		{vcs.ErrRemoteAccessDenied, connect.CodePermissionDenied, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_ACCESS_DENIED},
	} {
		fake.err = fmt.Errorf("scenario %q: %w", "plant", c.err)
		_, err := client.CreateGitHubPullRequest(ctx, connect.NewRequest(&heraclesv1.CreateGitHubPullRequestRequest{ScenarioId: "plant"}))
		if connect.CodeOf(err) != c.code || vcsReason(t, err) != c.reason {
			t.Fatalf("%v: %v / %v, want %v / %v", c.err, connect.CodeOf(err), vcsReason(t, err), c.code, c.reason)
		}
	}
}
