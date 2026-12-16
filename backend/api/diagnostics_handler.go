package api

import (
	"context"
	"fmt"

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
	// RunOne runs a single check by id, reporting false when none matches.
	RunOne(ctx context.Context, id string) (diagnostics.Result, bool)
}

// DiagnosticsHandler serves the DiagnosticsService contract by delegating to a
// DiagnosticsRunner. Each method is pure translation between proto and the Go
// diagnostics types.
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
	checks := make([]*heraclesv1.CheckResult, 0, len(results))
	for _, r := range results {
		checks = append(checks, toProtoCheckResult(r))
	}
	return connect.NewResponse(&heraclesv1.DiagnosticsReport{Checks: checks}), nil
}

// RunCheck re-runs a single check by id, returning NotFound when no check
// carries that id.
func (h *DiagnosticsHandler) RunCheck(ctx context.Context, req *connect.Request[heraclesv1.RunCheckRequest]) (*connect.Response[heraclesv1.CheckResult], error) {
	id := req.Msg.GetId()
	result, ok := h.diag.RunOne(ctx, id)
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no diagnostic check with id %q", id))
	}
	return connect.NewResponse(toProtoCheckResult(result)), nil
}

// toProtoCheckResult encodes a diagnostics.Result into its wire form. The
// disk figures stay unset when the check carries none.
func toProtoCheckResult(r diagnostics.Result) *heraclesv1.CheckResult {
	var disk *heraclesv1.DiskFigures
	if r.Disk != nil {
		disk = &heraclesv1.DiskFigures{
			UsedBytes:      clampToInt64(r.Disk.Used),
			TotalBytes:     clampToInt64(r.Disk.Total),
			ThresholdBytes: clampToInt64(r.Disk.Threshold),
		}
	}
	return &heraclesv1.CheckResult{
		Id:      r.ID,
		Label:   r.Label,
		Status:  string(r.Status),
		Detail:  r.Detail,
		FixHint: r.FixHint,
		Group:   string(r.Group),
		Scope:   r.Scope,
		Disk:    disk,
	}
}
