package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"heracles/backend/logging"
	"heracles/backend/orchestration/vcs"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// authorize resolves the GitHub authorization of the session the request's
// cookie names; write requires the CSRF header too. Nothing is resolved
// from the request body: the identity of a remote operation is the
// session's alone.
func (h *VersionControlHandler) authorize(header http.Header, write bool) (vcs.RemoteAuthorization, error) {
	grant, err := h.auth.Authorize(sessionCookies(header), header.Get(CSRFHeader), write)
	if err != nil {
		return nil, err
	}
	return grant, nil
}

// InspectRemoteRepository reads a GitHub repository and its branches.
func (h *VersionControlHandler) InspectRemoteRepository(ctx context.Context, req *connect.Request[heraclesv1.InspectRemoteRepositoryRequest]) (*connect.Response[heraclesv1.RemoteRepositoryInfo], error) {
	auth, err := h.authorize(req.Header(), false)
	if err != nil {
		return nil, mapVCSError(err)
	}
	info, err := h.svc.InspectRemoteRepository(ctx, auth, req.Msg.GetOwner(), req.Msg.GetName())
	if err != nil {
		return nil, mapVCSError(err)
	}
	r := info.Repository
	out := &heraclesv1.GitHubRepository{
		Identity:      &heraclesv1.RemoteRepository{Id: r.ID, Owner: r.Owner, Name: r.Name},
		Private:       r.Private,
		Archived:      r.Archived,
		Disabled:      r.Disabled,
		DefaultBranch: r.DefaultBranch,
		Fork:          r.Fork,
		CanPull:       r.CanPull,
		CanPush:       r.CanPush,
		HtmlUrl:       r.HTMLURL,
	}
	if r.Parent != nil {
		out.Parent = &heraclesv1.RemoteRepository{Id: r.Parent.ID, Owner: r.Parent.Owner, Name: r.Parent.Name}
	}
	if r.Source != nil {
		out.Source = &heraclesv1.RemoteRepository{Id: r.Source.ID, Owner: r.Source.Owner, Name: r.Source.Name}
	}
	return connect.NewResponse(&heraclesv1.RemoteRepositoryInfo{Repository: out, Branches: toProtoBranches(info.Branches)}), nil
}

// ListRemoteScenarios lists the scenarios on a GitHub branch.
func (h *VersionControlHandler) ListRemoteScenarios(ctx context.Context, req *connect.Request[heraclesv1.ListRemoteScenariosRequest]) (*connect.Response[heraclesv1.ListRemoteScenariosResponse], error) {
	auth, err := h.authorize(req.Header(), false)
	if err != nil {
		return nil, mapVCSError(err)
	}
	list, err := h.svc.ListRemoteScenarios(ctx, auth, req.Msg.GetOwner(), req.Msg.GetName(), req.Msg.GetBranch())
	if err != nil {
		return nil, mapVCSError(err)
	}
	return connect.NewResponse(&heraclesv1.ListRemoteScenariosResponse{Paths: list.Paths, Truncated: list.Truncated}), nil
}

// ImportRemoteScenario imports a scenario from GitHub.
func (h *VersionControlHandler) ImportRemoteScenario(ctx context.Context, req *connect.Request[heraclesv1.ImportRemoteScenarioRequest]) (*connect.Response[heraclesv1.ImportScenarioResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	auth, err := h.authorize(req.Header(), true)
	if err != nil {
		return nil, mapVCSError(err)
	}
	m := req.Msg
	res, err := h.svc.ImportRemoteScenario(ctx, auth, vcs.RemoteImportRequest{
		Owner: m.GetOwner(), Name: m.GetName(), Branch: m.GetBranch(), ScenarioPath: m.GetScenarioPath(), ScenarioID: id,
		PublicationOwner: m.GetPublicationOwner(), PublicationName: m.GetPublicationName(),
		Replacement: importReplacement(m.GetReplacement()),
	})
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario imported from GitHub", "scenario_id", id, "repository", res.Binding.Remote.Base.Owner+"/"+res.Binding.Remote.Base.Name, "branch", res.Binding.BaseBranch)
	return connect.NewResponse(&heraclesv1.ImportScenarioResponse{Revision: res.Revision, Binding: toProtoBinding(res.Binding), Recovery: res.Recovery}), nil
}

// LinkRemoteScenario links a local scenario to GitHub.
func (h *VersionControlHandler) LinkRemoteScenario(ctx context.Context, req *connect.Request[heraclesv1.LinkRemoteScenarioRequest]) (*connect.Response[heraclesv1.LinkScenarioResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	auth, err := h.authorize(req.Header(), true)
	if err != nil {
		return nil, mapVCSError(err)
	}
	m := req.Msg
	res, err := h.svc.LinkRemoteScenario(ctx, auth, id, m.GetExpectedRevision(), vcs.RemoteLinkRequest{Owner: m.GetOwner(), Name: m.GetName(), Branch: m.GetBranch(), ScenarioPath: m.GetScenarioPath()})
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario linked to GitHub", "scenario_id", id, "repository", m.GetOwner()+"/"+m.GetName(), "branch", res.Binding.BaseBranch)
	return connect.NewResponse(&heraclesv1.LinkScenarioResponse{Revision: res.Revision, Binding: toProtoBinding(res.Binding), MaterializedTypes: res.Materialized}), nil
}

// SetPublication chooses the publication repository.
func (h *VersionControlHandler) SetPublication(ctx context.Context, req *connect.Request[heraclesv1.SetPublicationRequest]) (*connect.Response[heraclesv1.SetPublicationResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	auth, err := h.authorize(req.Header(), true)
	if err != nil {
		return nil, mapVCSError(err)
	}
	b, err := h.svc.SetPublication(ctx, auth, id, req.Msg.GetExpectedBinding(), req.Msg.GetOwner(), req.Msg.GetName())
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("publication repository set", "scenario_id", id, "repository", req.Msg.GetOwner()+"/"+req.Msg.GetName())
	return connect.NewResponse(&heraclesv1.SetPublicationResponse{Binding: toProtoBinding(b)}), nil
}

// FetchRemote fetches the scenario's remote branches.
func (h *VersionControlHandler) FetchRemote(ctx context.Context, req *connect.Request[heraclesv1.FetchRemoteRequest]) (*connect.Response[heraclesv1.VersionControlStatus], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	auth, err := h.authorize(req.Header(), true)
	if err != nil {
		return nil, mapVCSError(err)
	}
	st, err := h.svc.FetchRemote(ctx, auth, id)
	if err != nil {
		return nil, mapVCSError(err)
	}
	return connect.NewResponse(toProtoVCSStatus(st)), nil
}

// PreviewPush reads what a push would do.
func (h *VersionControlHandler) PreviewPush(ctx context.Context, req *connect.Request[heraclesv1.PreviewPushRequest]) (*connect.Response[heraclesv1.PushPreview], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	auth, err := h.authorize(req.Header(), false)
	if err != nil {
		return nil, mapVCSError(err)
	}
	p, err := h.svc.PreviewPush(ctx, auth, id)
	if err != nil {
		return nil, mapVCSError(err)
	}
	out := &heraclesv1.PushPreview{
		Destination:    toProtoRemoteRepository(p.Destination),
		Branch:         p.Branch,
		RemoteHead:     p.RemoteHead,
		LocalHead:      p.LocalHead,
		CommitsCapped:  p.CommitsCapped,
		Changes:        toProtoChanges(p.Changes),
		ChangesCapped:  p.ChangesCapped,
		OutsideChanges: toProtoChanges(p.OutsideChanges),
		OutsideCapped:  p.OutsideCapped,
	}
	for _, c := range p.Commits {
		out.Commits = append(out.Commits, toProtoCommit(c))
	}
	if p.Blocked != nil {
		out.Blocked, out.BlockedMessage = versionControlReason(p.Blocked), p.Blocked.Error()
	}
	return connect.NewResponse(out), nil
}

// Push publishes the work branch.
func (h *VersionControlHandler) Push(ctx context.Context, req *connect.Request[heraclesv1.PushRequest]) (*connect.Response[heraclesv1.PushResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	auth, err := h.authorize(req.Header(), true)
	if err != nil {
		return nil, mapVCSError(err)
	}
	m := req.Msg
	res, err := h.svc.Push(ctx, auth, id, vcs.PushRequest{ExpectedBinding: m.GetExpectedBinding(), ExpectedLocalHead: m.GetExpectedLocalHead(), ExpectedRemoteHead: m.GetExpectedRemoteHead()})
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("push published", "scenario_id", id, "commit", res.Commit)
	return connect.NewResponse(toProtoPushResult(res)), nil
}

// ReconcilePush verifies a pending push.
func (h *VersionControlHandler) ReconcilePush(ctx context.Context, req *connect.Request[heraclesv1.ReconcilePushRequest]) (*connect.Response[heraclesv1.PushResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	auth, err := h.authorize(req.Header(), true)
	if err != nil {
		return nil, mapVCSError(err)
	}
	res, err := h.svc.ReconcilePush(ctx, auth, id)
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("pending push verified", "scenario_id", id, "outcome", toProtoPushOutcome(res.Outcome).String())
	return connect.NewResponse(toProtoPushResult(res)), nil
}

// Pull fast-forwards the work branch from the fetched publication branch.
func (h *VersionControlHandler) Pull(ctx context.Context, req *connect.Request[heraclesv1.PullRequest]) (*connect.Response[heraclesv1.UpdateResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	m := req.Msg
	res, err := h.svc.Pull(ctx, id, vcs.UpdateRequest{ExpectedRevision: m.GetExpectedRevision(), ExpectedBinding: m.GetExpectedBinding(), ExpectedHead: m.GetExpectedHead(), ExpectedTarget: m.GetExpectedTarget()})
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("pull applied", "scenario_id", id, "outcome", toProtoUpdateOutcome(res.Outcome).String())
	return connect.NewResponse(toProtoUpdateResult(res)), nil
}

// UpdateFromBase fast-forwards from the fetched base branch.
func (h *VersionControlHandler) UpdateFromBase(ctx context.Context, req *connect.Request[heraclesv1.UpdateFromBaseRequest]) (*connect.Response[heraclesv1.UpdateResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	m := req.Msg
	res, err := h.svc.UpdateFromBase(ctx, id, vcs.UpdateRequest{ExpectedRevision: m.GetExpectedRevision(), ExpectedBinding: m.GetExpectedBinding(), ExpectedHead: m.GetExpectedHead(), ExpectedTarget: m.GetExpectedTarget()})
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("update from base applied", "scenario_id", id, "outcome", toProtoUpdateOutcome(res.Outcome).String(), "base_advanced", res.BaseAdvanced)
	return connect.NewResponse(toProtoUpdateResult(res)), nil
}

// remoteErrorDetail fills the detail fields a remote refusal carries
// besides its reason.
func remoteErrorDetail(err error, detail *heraclesv1.VersionControlError) {
	var diverged *vcs.DivergedError
	if errors.As(err, &diverged) {
		detail.LocalCommit, detail.RemoteCommit, detail.MergeBase = diverged.Local, diverged.Remote, diverged.MergeBase
		detail.LocalOnly, detail.RemoteOnly = clampInt32(diverged.LocalOnly), clampInt32(diverged.RemoteOnly)
	}
	var rl *vcs.RemoteRateLimitedError
	if errors.As(err, &rl) {
		detail.RetryAfterSeconds = int64((rl.RetryAfter + time.Second - 1) / time.Second)
	}
}

// toProtoRemoteRepository maps a repository identity; the zero one is nil.
func toProtoRemoteRepository(r vcs.RemoteRepository) *heraclesv1.RemoteRepository {
	if r.ID == 0 {
		return nil
	}
	return &heraclesv1.RemoteRepository{Id: r.ID, Owner: r.Owner, Name: r.Name}
}

// toProtoVCSStatus maps a version-control status.
func toProtoVCSStatus(st vcs.Status) *heraclesv1.VersionControlStatus {
	out := &heraclesv1.VersionControlStatus{Revision: st.Revision, Linked: st.Linked}
	if !st.Linked {
		return out
	}
	out.Binding = toProtoBinding(st.Binding)
	out.Base = toProtoCommit(st.Base)
	out.Current = toProtoCommit(st.Current)
	out.Changes = toProtoChanges(st.Changes)
	if st.Remote != nil {
		out.Remote = toProtoRemoteStatus(*st.Remote)
	}
	return out
}

// toProtoRemoteStatus maps what this installation knows of the remote.
func toProtoRemoteStatus(r vcs.RemoteStatus) *heraclesv1.RemoteStatus {
	out := &heraclesv1.RemoteStatus{
		BaseHead:            r.BaseHead,
		PublicationHead:     r.PublicationHead,
		VerifiedAt:          optionalTimestamp(r.VerifiedAt),
		AttemptedAt:         optionalTimestamp(r.AttemptedAt),
		Failure:             r.Failure,
		Freshness:           freshnessToProto[r.Freshness],
		Base:                toProtoComparison(r.Base),
		Publication:         toProtoComparison(r.Publication),
		PushInFlight:        r.PushInFlight,
		PullRequestInFlight: r.PullRequestInFlight,
	}
	if p := r.Pending; p != nil {
		out.Pending = &heraclesv1.PendingPush{Branch: p.Branch, OldCommit: p.Old, NewCommit: p.New, StartedAt: timestamppb.New(p.StartedAt), Uncertain: p.Uncertain}
	}
	if p := r.PendingPullRequest; p != nil {
		out.PendingPullRequest = &heraclesv1.PendingGitHubPullRequest{
			HeadBranch: p.HeadBranch, HeadSha: p.HeadSHA, BaseBranch: p.BaseBranch, BaseSha: p.BaseSHA,
			Title: p.Title, StartedAt: timestamppb.New(p.StartedAt), Uncertain: p.Uncertain,
		}
	}
	return out
}

// freshnessToProto maps freshness values.
var freshnessToProto = map[vcs.Freshness]heraclesv1.RemoteFreshness{
	vcs.FreshnessUnknown:      heraclesv1.RemoteFreshness_REMOTE_FRESHNESS_UNKNOWN,
	vcs.FreshnessCurrent:      heraclesv1.RemoteFreshness_REMOTE_FRESHNESS_CURRENT,
	vcs.FreshnessStale:        heraclesv1.RemoteFreshness_REMOTE_FRESHNESS_STALE,
	vcs.FreshnessUnverifiable: heraclesv1.RemoteFreshness_REMOTE_FRESHNESS_UNVERIFIABLE,
}

// relationToProto maps relation kinds.
var relationToProto = map[vcs.RelationKind]heraclesv1.RelationKind{
	vcs.RelationSame:     heraclesv1.RelationKind_RELATION_KIND_SAME,
	vcs.RelationAhead:    heraclesv1.RelationKind_RELATION_KIND_AHEAD,
	vcs.RelationBehind:   heraclesv1.RelationKind_RELATION_KIND_BEHIND,
	vcs.RelationDiverged: heraclesv1.RelationKind_RELATION_KIND_DIVERGED,
}

// toProtoComparison maps a comparison.
func toProtoComparison(c vcs.Comparison) *heraclesv1.Comparison {
	return &heraclesv1.Comparison{
		Known:        c.Known,
		Kind:         relationToProto[c.Kind],
		LocalOnly:    clampInt32(c.LocalOnly),
		RemoteOnly:   clampInt32(c.RemoteOnly),
		LocalCapped:  c.LocalCapped,
		RemoteCapped: c.RemoteCapped,
		MergeBase:    c.MergeBase,
	}
}

// toProtoPushOutcome maps a push outcome.
func toProtoPushOutcome(o vcs.PushOutcome) heraclesv1.PushOutcome {
	switch o {
	case vcs.PushPublished:
		return heraclesv1.PushOutcome_PUSH_OUTCOME_PUBLISHED
	case vcs.PushNotPublished:
		return heraclesv1.PushOutcome_PUSH_OUTCOME_NOT_PUBLISHED
	case vcs.PushNothingPending:
		return heraclesv1.PushOutcome_PUSH_OUTCOME_NOTHING_PENDING
	}
	return heraclesv1.PushOutcome_PUSH_OUTCOME_UNSPECIFIED
}

// toProtoPushResult maps a push result.
func toProtoPushResult(r vcs.PushResult) *heraclesv1.PushResponse {
	out := &heraclesv1.PushResponse{Outcome: toProtoPushOutcome(r.Outcome), Commit: r.Commit}
	if r.Status.Revision != "" {
		out.Status = toProtoVCSStatus(r.Status)
	}
	return out
}

// toProtoUpdateOutcome maps an update outcome.
func toProtoUpdateOutcome(o vcs.UpdateOutcome) heraclesv1.UpdateOutcome {
	switch o {
	case vcs.UpdateUnchanged:
		return heraclesv1.UpdateOutcome_UPDATE_OUTCOME_UNCHANGED
	case vcs.UpdateAlreadyAhead:
		return heraclesv1.UpdateOutcome_UPDATE_OUTCOME_ALREADY_AHEAD
	case vcs.UpdateFastForwarded:
		return heraclesv1.UpdateOutcome_UPDATE_OUTCOME_FAST_FORWARDED
	}
	return heraclesv1.UpdateOutcome_UPDATE_OUTCOME_UNSPECIFIED
}

// toProtoUpdateResult maps an update result.
func toProtoUpdateResult(r vcs.UpdateResult) *heraclesv1.UpdateResponse {
	return &heraclesv1.UpdateResponse{
		Revision:        r.Revision,
		Binding:         toProtoBinding(r.Binding),
		SourcesReplaced: r.SourcesReplaced,
		Outcome:         toProtoUpdateOutcome(r.Outcome),
		BaseAdvanced:    r.BaseAdvanced,
	}
}
