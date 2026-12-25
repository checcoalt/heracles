package api

import (
	"context"
	"testing"

	"heracles/backend/orchestration/diagnostics"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
)

// fakeDiagnostics is a programmable DiagnosticsRunner for handler tests.
type fakeDiagnostics []diagnostics.Result

// RunAll returns f.
func (f fakeDiagnostics) RunAll(context.Context) []diagnostics.Result { return f }

// TestDiagnosticsRunAllMapsResults checks every field and every level of a
// result reaches the wire, in order.
func TestDiagnosticsRunAllMapsResults(t *testing.T) {
	h := NewDiagnosticsHandler(fakeDiagnostics{
		{ID: "docker", Status: diagnostics.StatusOK},
		{ID: "images", Status: diagnostics.StatusInfo},
		{ID: "kvm", Label: "Virtualization", Status: diagnostics.StatusWarning, Detail: "missing", FixHint: "modprobe", Scope: "vm nodes"},
		{ID: "storage", Status: diagnostics.StatusError},
	})
	resp, err := h.RunAll(context.Background(), connect.NewRequest(&heraclesv1.RunAllRequest{}))
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	want := &heraclesv1.DiagnosticsReport{Checks: []*heraclesv1.CheckResult{
		{Id: "docker", Status: heraclesv1.CheckStatus_CHECK_STATUS_OK},
		{Id: "images", Status: heraclesv1.CheckStatus_CHECK_STATUS_INFO},
		{Id: "kvm", Label: "Virtualization", Status: heraclesv1.CheckStatus_CHECK_STATUS_WARNING, Detail: "missing", FixHint: "modprobe", Scope: "vm nodes"},
		{Id: "storage", Status: heraclesv1.CheckStatus_CHECK_STATUS_ERROR},
	}}
	if !proto.Equal(resp.Msg, want) {
		t.Fatalf("RunAll = %v, want %v", resp.Msg, want)
	}
}
