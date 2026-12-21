package api

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"heracles/backend/orchestration"

	"connectrpc.com/connect"
)

// TestHostPortTakenOverWire checks a host_port_taken problem reaches the
// wire with its node target, binding field and container section, and a
// deploy it refuses is FailedPrecondition naming the port and its holder.
func TestHostPortTakenOverWire(t *testing.T) {
	p := orchestration.ScenarioProblem{
		Code:    "host_port_taken",
		Target:  orchestration.ProblemTarget{Kind: orchestration.ProblemTargetNode, Name: "influx", Field: "127.0.0.1:8086/tcp"},
		Section: "container",
		Message: `Node "influx": host port 127.0.0.1:8086/tcp is already taken by scenario "plant", node "historian".`,
		Remedy:  "Change the node's published port, or stop what holds it.",
	}
	w := toProtoScenarioProblem(p)
	if w.GetCode() != p.Code || w.GetSection() != "container" || w.GetTarget().GetField() != "127.0.0.1:8086/tcp" || w.GetTarget().GetName() != "influx" {
		t.Errorf("wire problem = %v", w)
	}
	cerr := mapControlError(fmt.Errorf("scenario %q: %w: %w", "demo", orchestration.ErrNotDeployable, errors.Join(p)))
	if cerr.Code() != connect.CodeFailedPrecondition || !strings.Contains(cerr.Message(), "127.0.0.1:8086/tcp") || !strings.Contains(cerr.Message(), `scenario "plant"`) {
		t.Errorf("deploy refusal = %v (%v)", cerr.Message(), cerr.Code())
	}
}
