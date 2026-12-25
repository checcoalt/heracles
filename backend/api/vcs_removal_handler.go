package api

import (
	"context"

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
	r, err := h.svc.InspectRemoval(ctx, id)
	if err != nil {
		return nil, mapVCSError(err)
	}
	out := &heraclesv1.RemovalReport{
		Revision:       r.Revision,
		Linked:         r.Linked,
		Uncommitted:    mapSlice(r.Uncommitted, toProtoChange),
		StorageDamaged: r.StorageDamaged,
		RemotePending:  r.RemotePending,
		Token:          r.Token,
	}
	for _, b := range r.Branches {
		out.Branches = append(out.Branches, &heraclesv1.RemovalBranch{Name: b.Name, Unpublished: clampInt32(b.Unpublished)})
	}
	return connect.NewResponse(out), nil
}

// UnlinkScenario takes a scenario's Git storage away and keeps its sources.
func (h *VersionControlHandler) UnlinkScenario(ctx context.Context, req *connect.Request[heraclesv1.UnlinkScenarioRequest]) (*connect.Response[heraclesv1.UnlinkScenarioResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	if err := h.svc.UnlinkScenario(ctx, id, req.Msg.GetExpectedRevision()); err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario unlinked", "scenario_id", id)
	return connect.NewResponse(&heraclesv1.UnlinkScenarioResponse{}), nil
}
