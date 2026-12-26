package api

import (
	"context"

	"heracles/backend/orchestration"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
)

// CheckScenario returns every problem of a scenario, errors and warnings.
func (h *ControlHandler) CheckScenario(ctx context.Context, req *connect.Request[heraclesv1.CheckScenarioRequest]) (*connect.Response[heraclesv1.CheckScenarioResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	problems, err := h.control.CheckScenario(ctx, id)
	if err != nil {
		return nil, mapControlError(err)
	}
	out := mapSlice(problems, toProtoScenarioProblem)
	return connect.NewResponse(&heraclesv1.CheckScenarioResponse{Problems: out}), nil
}

// problemTargetKinds maps each target kind onto its wire value; an unknown
// one is UNSPECIFIED.
var problemTargetKinds = map[orchestration.ProblemTargetKind]heraclesv1.ProblemTargetKind{
	orchestration.ProblemTargetNode: heraclesv1.ProblemTargetKind_PROBLEM_TARGET_KIND_NODE,
	orchestration.ProblemTargetBus:  heraclesv1.ProblemTargetKind_PROBLEM_TARGET_KIND_BUS,
}

// problemSeverities maps each severity onto its wire value.
var problemSeverities = map[orchestration.ProblemSeverity]heraclesv1.ProblemSeverity{
	orchestration.ProblemSeverityError:   heraclesv1.ProblemSeverity_PROBLEM_SEVERITY_ERROR,
	orchestration.ProblemSeverityWarning: heraclesv1.ProblemSeverity_PROBLEM_SEVERITY_WARNING,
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
		Section:  p.Section,
		Message:  p.Message,
		Remedy:   p.Remedy,
		Severity: problemSeverities[p.Severity()],
	}
}
