package api

import (
	"context"

	"heracles/backend/logging"
	"heracles/backend/orchestration/vcs"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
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
		ExpectedBinding: m.GetExpectedBinding(), HeadSHA: m.GetHeadSha(), Title: m.GetTitle(), Body: m.GetBody(),
	})
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("pull request open", "scenario_id", id, "number", res.PullRequest.Number, "reused", res.Reused)
	return connect.NewResponse(&heraclesv1.GitHubPullRequestResult{PullRequest: toProtoPullRequest(&res.PullRequest), Reused: res.Reused}), nil
}

// toProtoPullRequest maps an open pull request; nil stays nil.
func toProtoPullRequest(pr *vcs.PullRequest) *heraclesv1.GitHubPullRequest {
	if pr == nil {
		return nil
	}
	return &heraclesv1.GitHubPullRequest{Number: clampInt32(pr.Number), Title: pr.Title, Url: pr.HTMLURL}
}

// toProtoPullRequestPreview maps a preview.
func toProtoPullRequestPreview(p vcs.PullRequestPreview) *heraclesv1.GitHubPullRequestPreview {
	out := &heraclesv1.GitHubPullRequestPreview{
		Account:        p.Account,
		Binding:        toProtoBinding(p.Binding),
		HeadSha:        p.HeadSHA,
		Open:           toProtoPullRequest(p.Open),
		Commits:        clampInt32(p.Commits),
		Files:          clampInt32(p.Files),
		SuggestedTitle: p.SuggestedTitle,
		SuggestedBody:  p.SuggestedBody,
	}
	if p.Blocked != nil {
		out.Blocked = p.Blocked.Error()
	}
	return out
}
