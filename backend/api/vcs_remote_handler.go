package api

import (
	"context"
	"net/http"

	"heracles/backend/logging"
	"heracles/backend/orchestration/vcs"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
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
func (h *VersionControlHandler) InspectRemoteRepository(ctx context.Context, req *connect.Request[heraclesv1.InspectRemoteRepositoryRequest]) (*connect.Response[heraclesv1.InspectRemoteRepositoryResponse], error) {
	auth, err := h.authorize(req.Header(), false)
	if err != nil {
		return nil, mapVCSError(err)
	}
	info, err := h.svc.InspectRemoteRepository(ctx, auth, req.Msg.GetOwner(), req.Msg.GetName())
	if err != nil {
		return nil, mapVCSError(err)
	}
	return connect.NewResponse(&heraclesv1.InspectRemoteRepositoryResponse{Owner: info.Owner, Name: info.Name, DefaultBranch: info.DefaultBranch, Branches: branchNames(info.Branches)}), nil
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
		Replacement: importReplacement(m.GetReplacement()),
	})
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario imported from GitHub", "scenario_id", id, "repository", res.Binding.Remote.Owner+"/"+res.Binding.Remote.Name, "branch", res.Binding.BaseBranch)
	return connect.NewResponse(&heraclesv1.ImportScenarioResponse{Revision: res.Revision, Binding: toProtoBinding(res.Binding)}), nil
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
	logging.FromContext(ctx, h.logger).Info("scenario linked to GitHub", "scenario_id", id, "repository", res.Binding.Remote.Owner+"/"+res.Binding.Remote.Name, "branch", res.Binding.BaseBranch)
	return connect.NewResponse(&heraclesv1.LinkScenarioResponse{Revision: res.Revision, Binding: toProtoBinding(res.Binding)}), nil
}

// FetchRemote reads what GitHub has of the scenario's branches.
func (h *VersionControlHandler) FetchRemote(ctx context.Context, req *connect.Request[heraclesv1.FetchRemoteRequest]) (*connect.Response[heraclesv1.FetchRemoteResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	auth, err := h.authorize(req.Header(), true)
	if err != nil {
		return nil, mapVCSError(err)
	}
	if err := h.svc.FetchRemote(ctx, auth, id); err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("remote branches fetched", "scenario_id", id)
	return connect.NewResponse(&heraclesv1.FetchRemoteResponse{}), nil
}

// Push publishes the selected branch at the commit reviewed.
func (h *VersionControlHandler) Push(ctx context.Context, req *connect.Request[heraclesv1.PushRequest]) (*connect.Response[heraclesv1.PushResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	auth, err := h.authorize(req.Header(), true)
	if err != nil {
		return nil, mapVCSError(err)
	}
	if err := h.svc.Push(ctx, auth, id, req.Msg.GetExpectedBinding(), req.Msg.GetExpectedHead()); err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("push published", "scenario_id", id, "commit", req.Msg.GetExpectedHead())
	return connect.NewResponse(&heraclesv1.PushResponse{}), nil
}

// UpdateBranch fast-forwards the selected branch to a fetched branch of GitHub.
func (h *VersionControlHandler) UpdateBranch(ctx context.Context, req *connect.Request[heraclesv1.UpdateBranchRequest]) (*connect.Response[heraclesv1.UpdateBranchResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	m := req.Msg
	res, err := h.svc.UpdateBranch(ctx, id, m.GetExpectedRevision(), m.GetExpectedBinding(), m.GetSourceBranch())
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("branch updated", "scenario_id", id, "source_branch", m.GetSourceBranch(), "sources_replaced", res.SourcesReplaced)
	return connect.NewResponse(&heraclesv1.UpdateBranchResponse{Revision: res.Revision, SourcesReplaced: res.SourcesReplaced}), nil
}

// toProtoRemoteRepository maps a repository identity; the zero one is nil.
func toProtoRemoteRepository(r vcs.RemoteRepository) *heraclesv1.RemoteRepository {
	if !r.IsSet() {
		return nil
	}
	return &heraclesv1.RemoteRepository{Owner: r.Owner, Name: r.Name}
}

// toProtoVCSStatus maps a version-control status.
func toProtoVCSStatus(st vcs.Status) *heraclesv1.VersionControlStatus {
	out := &heraclesv1.VersionControlStatus{Revision: st.Revision}
	if !st.Linked {
		return out
	}
	out.Binding = toProtoBinding(st.Binding)
	out.Base = toProtoCommit(st.Base)
	out.Current = toProtoCommit(st.Current)
	out.Changes = mapSlice(st.Changes, toProtoChange)
	out.Branches = mapSlice(st.Branches, func(b vcs.Branch) *heraclesv1.LocalBranch {
		return &heraclesv1.LocalBranch{Name: b.Name, OnGithub: b.OnGitHub}
	})
	out.History, out.HistoryMore = mapSlice(st.History, toProtoCommit), st.HistoryMore
	if st.Remote != nil {
		out.Remote = toProtoRemoteStatus(*st.Remote)
	}
	return out
}

// toProtoRemoteStatus maps what this installation knows of the remote.
func toProtoRemoteStatus(r vcs.RemoteStatus) *heraclesv1.RemoteStatus {
	return &heraclesv1.RemoteStatus{
		VerifiedAt: optionalTimestamp(r.VerifiedAt),
		FailedAt:   optionalTimestamp(r.FailedAt),
		Freshness:  freshnessToProto[r.Freshness],
		Base:       toProtoComparison(r.Base),
		Branch:     toProtoComparison(r.Branch),
	}
}

// freshnessToProto maps freshness values.
var freshnessToProto = map[vcs.Freshness]heraclesv1.RemoteFreshness{
	vcs.FreshnessUnknown:      heraclesv1.RemoteFreshness_REMOTE_FRESHNESS_UNKNOWN,
	vcs.FreshnessCurrent:      heraclesv1.RemoteFreshness_REMOTE_FRESHNESS_CURRENT,
	vcs.FreshnessStale:        heraclesv1.RemoteFreshness_REMOTE_FRESHNESS_STALE,
	vcs.FreshnessUnverifiable: heraclesv1.RemoteFreshness_REMOTE_FRESHNESS_UNVERIFIABLE,
}

// toProtoComparison maps a comparison; nil stays nil.
func toProtoComparison(c *vcs.Comparison) *heraclesv1.Comparison {
	if c == nil {
		return nil
	}
	return &heraclesv1.Comparison{LocalOnly: clampInt32(c.LocalOnly), RemoteOnly: clampInt32(c.RemoteOnly)}
}
