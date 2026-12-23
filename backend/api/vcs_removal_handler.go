package api

import (
	"context"
	"errors"

	"heracles/backend/logging"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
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

// UnlinkScenario removes a scenario's Git storage and keeps its sources.
func (h *VersionControlHandler) UnlinkScenario(ctx context.Context, req *connect.Request[heraclesv1.UnlinkScenarioRequest]) (*connect.Response[heraclesv1.UnlinkScenarioResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	revision, err := h.svc.UnlinkScenario(ctx, id, req.Msg.GetExpectedRevision(), req.Msg.GetRemovalToken(), req.Msg.GetEditingSession())
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario unlinked", "scenario_id", id)
	return connect.NewResponse(&heraclesv1.UnlinkScenarioResponse{Revision: revision}), nil
}

// ListRecoveries is deprecated: ManagementHandler.ListTrash replaces it.
func (h *VersionControlHandler) ListRecoveries(context.Context, *connect.Request[heraclesv1.ListRecoveriesRequest]) (*connect.Response[heraclesv1.ListRecoveriesResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("deleted scenarios are listed by ManagementService.ListTrash"))
}

// RestoreRecovery is deprecated: ManagementHandler.RestoreFromTrash replaces it.
func (h *VersionControlHandler) RestoreRecovery(context.Context, *connect.Request[heraclesv1.RestoreRecoveryRequest]) (*connect.Response[heraclesv1.RestoreRecoveryResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("deleted scenarios are restored by ManagementService.RestoreFromTrash"))
}
