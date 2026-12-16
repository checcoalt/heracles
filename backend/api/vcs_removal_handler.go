package api

import (
	"context"

	"heracles/backend/logging"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// InspectRemoval reports what deleting or unlinking a scenario would put at
// risk, and the token that confirms that state.
func (h *VersionControlHandler) InspectRemoval(ctx context.Context, req *connect.Request[heraclesv1.InspectRemovalRequest]) (*connect.Response[heraclesv1.RemovalReport], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	r, err := h.svc.InspectRemoval(ctx, id, req.Msg.GetEditingSession())
	if err != nil {
		return nil, mapVCSError(err)
	}
	out := &heraclesv1.RemovalReport{
		Revision:        r.Revision,
		Linked:          r.Linked,
		Uncommitted:     toProtoChanges(r.Uncommitted),
		RemotePending:   r.RemotePending,
		RecoveryDir:     r.RecoveryDir,
		Token:           r.Token,
		EditingSessions: toProtoEditingSessions(r.Sessions),
	}
	for _, b := range r.Branches {
		out.Branches = append(out.Branches, &heraclesv1.RemovalBranch{
			Name: b.Name, Head: b.Head, Unpublished: clampInt32(b.Unpublished), Capped: b.Capped, Selected: b.Selected, Base: b.Base,
		})
	}
	if r.Remote != nil {
		out.Remote = toProtoRemoteStatus(*r.Remote)
	}
	return connect.NewResponse(out), nil
}

// UnlinkScenario removes a scenario's Git storage after writing its
// recovery archive.
func (h *VersionControlHandler) UnlinkScenario(ctx context.Context, req *connect.Request[heraclesv1.UnlinkScenarioRequest]) (*connect.Response[heraclesv1.UnlinkScenarioResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	res, err := h.svc.UnlinkScenario(ctx, id, req.Msg.GetExpectedRevision(), req.Msg.GetRemovalToken(), req.Msg.GetEditingSession())
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario unlinked", "scenario_id", id, "recovery", res.Recovery)
	return connect.NewResponse(&heraclesv1.UnlinkScenarioResponse{Revision: res.Revision, Recovery: res.Recovery}), nil
}

// ListRecoveries lists the recovery archives, newest first.
func (h *VersionControlHandler) ListRecoveries(ctx context.Context, _ *connect.Request[heraclesv1.ListRecoveriesRequest]) (*connect.Response[heraclesv1.ListRecoveriesResponse], error) {
	list, err := h.svc.ListRecoveries(ctx)
	if err != nil {
		return nil, mapVCSError(err)
	}
	out := &heraclesv1.ListRecoveriesResponse{Configured: list.Configured}
	for _, r := range list.Recoveries {
		rec := &heraclesv1.Recovery{
			Name: r.Name, Size: r.Size, Scenario: r.Scenario, Reason: r.Reason, Revision: r.Revision, Damaged: r.Damaged,
		}
		if !r.CreatedAt.IsZero() {
			rec.CreatedAt = timestamppb.New(r.CreatedAt)
		}
		for _, b := range r.Branches {
			rec.Branches = append(rec.Branches, &heraclesv1.Branch{Name: b.Name, Commit: b.Head})
		}
		out.Recoveries = append(out.Recoveries, rec)
	}
	return connect.NewResponse(out), nil
}

// RestoreRecovery brings a saved scenario back under a new id.
func (h *VersionControlHandler) RestoreRecovery(ctx context.Context, req *connect.Request[heraclesv1.RestoreRecoveryRequest]) (*connect.Response[heraclesv1.RestoreRecoveryResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	res, err := h.svc.RestoreRecovery(ctx, req.Msg.GetName(), id)
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario restored from recovery", "scenario_id", id, "recovery", req.Msg.GetName())
	return connect.NewResponse(&heraclesv1.RestoreRecoveryResponse{Revision: res.Revision, Binding: toProtoBinding(res.Binding)}), nil
}
