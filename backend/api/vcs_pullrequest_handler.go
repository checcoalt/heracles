package api

import (
	"context"

	"heracles/backend/logging"
	"heracles/backend/orchestration/vcs"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// PreviewGitHubPullRequest reads what a pull request from the work branch
// would propose. A read: the session is required, the CSRF header is not.
func (h *VersionControlHandler) PreviewGitHubPullRequest(ctx context.Context, req *connect.Request[heraclesv1.PreviewGitHubPullRequestRequest]) (*connect.Response[heraclesv1.GitHubPullRequestPreview], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	auth, err := h.authorize(req.Header(), false)
	if err != nil {
		return nil, mapVCSError(err)
	}
	p, err := h.svc.PreviewPullRequest(ctx, auth, id)
	if err != nil {
		return nil, mapVCSError(err)
	}
	return connect.NewResponse(toProtoPullRequestPreview(p)), nil
}

// CreateGitHubPullRequest opens, or reuses, the pull request a preview
// showed. It changes state on GitHub: session and CSRF header.
func (h *VersionControlHandler) CreateGitHubPullRequest(ctx context.Context, req *connect.Request[heraclesv1.CreateGitHubPullRequestRequest]) (*connect.Response[heraclesv1.GitHubPullRequestResult], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	auth, err := h.authorize(req.Header(), true)
	if err != nil {
		return nil, mapVCSError(err)
	}
	m := req.Msg
	res, err := h.svc.CreatePullRequest(ctx, auth, id, vcs.PullRequestRequest{
		ExpectedBinding: m.GetExpectedBinding(), HeadSHA: m.GetHeadSha(), BaseSHA: m.GetBaseSha(), Title: m.GetTitle(), Body: m.GetBody(),
	})
	if err != nil {
		return nil, mapVCSError(err)
	}
	out := toProtoPullRequestResult(res)
	logging.FromContext(ctx, h.logger).Info("pull request settled", "scenario_id", id, "outcome", out.GetOutcome().String(), "number", out.GetPullRequest().GetNumber())
	return connect.NewResponse(out), nil
}

// ReconcileGitHubPullRequest settles a creation recorded as pending.
// Session and CSRF header.
func (h *VersionControlHandler) ReconcileGitHubPullRequest(ctx context.Context, req *connect.Request[heraclesv1.ReconcileGitHubPullRequestRequest]) (*connect.Response[heraclesv1.GitHubPullRequestResult], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	auth, err := h.authorize(req.Header(), true)
	if err != nil {
		return nil, mapVCSError(err)
	}
	res, err := h.svc.ReconcilePullRequest(ctx, auth, id)
	if err != nil {
		return nil, mapVCSError(err)
	}
	out := toProtoPullRequestResult(res)
	logging.FromContext(ctx, h.logger).Info("pending pull request verified", "scenario_id", id, "outcome", out.GetOutcome().String())
	return connect.NewResponse(out), nil
}

// pullRequestStateToProto maps pull request states.
var pullRequestStateToProto = map[vcs.PullRequestState]heraclesv1.GitHubPullRequestState{
	vcs.PullRequestOpen:   heraclesv1.GitHubPullRequestState_GIT_HUB_PULL_REQUEST_STATE_OPEN,
	vcs.PullRequestClosed: heraclesv1.GitHubPullRequestState_GIT_HUB_PULL_REQUEST_STATE_CLOSED,
	vcs.PullRequestMerged: heraclesv1.GitHubPullRequestState_GIT_HUB_PULL_REQUEST_STATE_MERGED,
}

// pullRequestOutcomeToProto maps creation and verification outcomes.
var pullRequestOutcomeToProto = map[vcs.PullRequestOutcome]heraclesv1.GitHubPullRequestOutcome{
	vcs.PullRequestCreated:        heraclesv1.GitHubPullRequestOutcome_GIT_HUB_PULL_REQUEST_OUTCOME_CREATED,
	vcs.PullRequestReused:         heraclesv1.GitHubPullRequestOutcome_GIT_HUB_PULL_REQUEST_OUTCOME_REUSED,
	vcs.PullRequestNotCreated:     heraclesv1.GitHubPullRequestOutcome_GIT_HUB_PULL_REQUEST_OUTCOME_NOT_CREATED,
	vcs.PullRequestNothingPending: heraclesv1.GitHubPullRequestOutcome_GIT_HUB_PULL_REQUEST_OUTCOME_NOTHING_PENDING,
}

// toProtoPullRequest maps a pull request; nil stays nil.
func toProtoPullRequest(pr *vcs.PullRequestInfo) *heraclesv1.GitHubPullRequest {
	if pr == nil {
		return nil
	}
	return &heraclesv1.GitHubPullRequest{
		Number:    clampInt32(pr.Number),
		State:     pullRequestStateToProto[pr.State],
		Draft:     pr.Draft,
		Title:     pr.Title,
		Url:       pr.URL,
		Author:    pr.Author,
		HeadSha:   pr.HeadSHA,
		BaseSha:   pr.BaseSHA,
		CreatedAt: timestamppb.New(pr.CreatedAt),
	}
}

// toProtoPullRequestSide maps one side of the pair.
func toProtoPullRequestSide(s vcs.PullRequestSide) *heraclesv1.GitHubPullRequestSide {
	return &heraclesv1.GitHubPullRequestSide{Repository: toProtoRemoteRepository(s.Repository), Branch: s.Branch, Sha: s.SHA}
}

// toProtoPullRequestPreview maps a preview, each change with its patch.
func toProtoPullRequestPreview(p vcs.PullRequestPreview) *heraclesv1.GitHubPullRequestPreview {
	out := &heraclesv1.GitHubPullRequestPreview{
		Account:            p.Account,
		Head:               toProtoPullRequestSide(p.Head),
		Base:               toProtoPullRequestSide(p.Base),
		LocalHead:          p.LocalHead,
		Unpublished:        clampInt32(p.Unpublished),
		UnpublishedCapped:  p.UnpublishedCapped,
		MergeBase:          p.MergeBase,
		MultipleMergeBases: p.MultipleMergeBases,
		CommitsCapped:      p.CommitsCapped,
		Changes:            toProtoChanges(p.Changes),
		ChangesComplete:    p.ChangesComplete,
		PatchTruncated:     p.PatchTruncated,
		ScenarioPath:       p.ScenarioPath,
		OutsideChanges:     clampInt32(p.OutsideChanges),
		Uncommitted:        clampInt32(p.Uncommitted),
		Open:               toProtoPullRequest(p.Open),
		ListTruncated:      p.ListTruncated,
		SuggestedTitle:     p.SuggestedTitle,
		SuggestedBody:      p.SuggestedBody,
		BindingState:       p.BindingState,
	}
	for i, c := range p.Changes {
		out.Changes[i].Patch = c.Patch
	}
	for _, c := range p.Commits {
		out.Commits = append(out.Commits, toProtoCommit(c))
	}
	for i := range p.Others {
		out.Others = append(out.Others, toProtoPullRequest(&p.Others[i]))
	}
	if p.Blocked != nil {
		out.Blocked, out.BlockedMessage = versionControlReason(p.Blocked), p.Blocked.Error()
	}
	return out
}

// toProtoPullRequestResult maps a creation's or verification's outcome.
func toProtoPullRequestResult(r vcs.PullRequestResult) *heraclesv1.GitHubPullRequestResult {
	return &heraclesv1.GitHubPullRequestResult{
		Outcome:     pullRequestOutcomeToProto[r.Outcome],
		PullRequest: toProtoPullRequest(r.PullRequest),
		HeadMoved:   r.HeadMoved,
	}
}
