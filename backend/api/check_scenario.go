package api

import (
	"context"

	"heracles/backend/orchestration"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
)

// CheckScenario returns every problem that keeps a scenario from deploying.
func (h *ControlHandler) CheckScenario(ctx context.Context, req *connect.Request[heraclesv1.CheckScenarioRequest]) (*connect.Response[heraclesv1.CheckScenarioResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	problems, err := h.control.CheckScenario(ctx, id)
	if err != nil {
		return nil, mapControlError(err)
	}
	out := make([]*heraclesv1.ScenarioProblem, len(problems))
	for i, p := range problems {
		out[i] = toProtoScenarioProblem(p)
	}
	return connect.NewResponse(&heraclesv1.CheckScenarioResponse{Problems: out}), nil
}

// problemTargetKinds maps each target kind onto its wire value; an unknown
// one is UNSPECIFIED.
var problemTargetKinds = map[orchestration.ProblemTargetKind]heraclesv1.ProblemTargetKind{
	orchestration.ProblemTargetNode:     heraclesv1.ProblemTargetKind_PROBLEM_TARGET_KIND_NODE,
	orchestration.ProblemTargetBus:      heraclesv1.ProblemTargetKind_PROBLEM_TARGET_KIND_BUS,
	orchestration.ProblemTargetImage:    heraclesv1.ProblemTargetKind_PROBLEM_TARGET_KIND_IMAGE,
	orchestration.ProblemTargetScenario: heraclesv1.ProblemTargetKind_PROBLEM_TARGET_KIND_SCENARIO,
}

// toProtoScenarioProblem maps one deploy problem onto its proto message.
func toProtoScenarioProblem(p orchestration.ScenarioProblem) *heraclesv1.ScenarioProblem {
	return &heraclesv1.ScenarioProblem{
		Code: p.Code,
		Target: &heraclesv1.ProblemTarget{
			Kind:  problemTargetKinds[p.Target.Kind],
			Name:  p.Target.Name,
			Field: p.Target.Field,
		},
		Section: p.Section,
		Message: p.Message,
		Remedy:  p.Remedy,
	}
}
