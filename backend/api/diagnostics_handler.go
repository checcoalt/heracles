package api

import (
	"context"

	"heracles/backend/orchestration/diagnostics"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
)

// DiagnosticsRunner is the orchestration surface the handler delegates to. It is
// the narrow slice of the diagnostics service the api layer needs, so the
// handler can be tested against a fake.
type DiagnosticsRunner interface {
	// RunAll runs every check and returns the results in registration order.
	RunAll(ctx context.Context) []diagnostics.Result
}

// DiagnosticsHandler serves the DiagnosticsService contract by delegating to a
// DiagnosticsRunner.
type DiagnosticsHandler struct {
	diag DiagnosticsRunner
}

// NewDiagnosticsHandler builds a handler over the given diagnostics runner.
func NewDiagnosticsHandler(diag DiagnosticsRunner) *DiagnosticsHandler {
	return &DiagnosticsHandler{diag: diag}
}

// DiagnosticsHandler implements the generated Connect server interface.
var _ heraclesv1connect.DiagnosticsServiceHandler = (*DiagnosticsHandler)(nil)

// RunAll runs every host-readiness check and returns the full report.
func (h *DiagnosticsHandler) RunAll(ctx context.Context, _ *connect.Request[heraclesv1.RunAllRequest]) (*connect.Response[heraclesv1.DiagnosticsReport], error) {
	results := h.diag.RunAll(ctx)
	checks := mapSlice(results, toProtoCheckResult)
	return connect.NewResponse(&heraclesv1.DiagnosticsReport{Checks: checks}), nil
}

// checkStatuses maps the outcome levels to the wire's.
var checkStatuses = map[diagnostics.Status]heraclesv1.CheckStatus{
	diagnostics.StatusOK:      heraclesv1.CheckStatus_CHECK_STATUS_OK,
	diagnostics.StatusInfo:    heraclesv1.CheckStatus_CHECK_STATUS_INFO,
	diagnostics.StatusWarning: heraclesv1.CheckStatus_CHECK_STATUS_WARNING,
	diagnostics.StatusError:   heraclesv1.CheckStatus_CHECK_STATUS_ERROR,
}

// toProtoCheckResult encodes a diagnostics.Result into its wire form.
func toProtoCheckResult(r diagnostics.Result) *heraclesv1.CheckResult {
	return &heraclesv1.CheckResult{
		Id:      r.ID,
		Label:   r.Label,
		Status:  checkStatuses[r.Status],
		Detail:  r.Detail,
		FixHint: r.FixHint,
		Scope:   r.Scope,
	}
}
