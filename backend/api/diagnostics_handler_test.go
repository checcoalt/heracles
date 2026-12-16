package api

import (
	"context"
	"math"
	"testing"

	"heracles/backend/orchestration/diagnostics"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
)

// fakeDiagnostics is a programmable DiagnosticsRunner for handler tests.
type fakeDiagnostics struct {
	all   []diagnostics.Result
	one   diagnostics.Result
	oneOK bool
}

func (f *fakeDiagnostics) RunAll(context.Context) []diagnostics.Result { return f.all }

func (f *fakeDiagnostics) RunOne(context.Context, string) (diagnostics.Result, bool) {
	return f.one, f.oneOK
}

func TestDiagnosticsRunAllMapsResults(t *testing.T) {
	runner := &fakeDiagnostics{all: []diagnostics.Result{
		{ID: "docker", Label: "Docker daemon", Status: diagnostics.StatusOK, Detail: "up", Group: diagnostics.GroupCore},
		{ID: "qemu", Label: "QEMU (x86_64)", Status: diagnostics.StatusWarning, Detail: "missing", FixHint: "apt install", Group: diagnostics.GroupCapabilities, Scope: "vm nodes"},
	}}
	h := NewDiagnosticsHandler(runner)

	resp, err := h.RunAll(context.Background(), connect.NewRequest(&heraclesv1.RunAllRequest{}))
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	checks := resp.Msg.GetChecks()
	if len(checks) != 2 {
		t.Fatalf("got %d checks, want 2", len(checks))
	}
	if checks[0].GetId() != "docker" || checks[0].GetStatus() != "ok" || checks[0].GetGroup() != "core" {
		t.Fatalf("checks[0] = %+v", checks[0])
	}
	if checks[1].GetScope() != "vm nodes" || checks[1].GetFixHint() != "apt install" {
		t.Fatalf("checks[1] = %+v", checks[1])
	}
}

func TestDiagnosticsRunCheckFound(t *testing.T) {
	runner := &fakeDiagnostics{
		one:   diagnostics.Result{ID: "storage", Label: "Scenario storage", Status: diagnostics.StatusError, Detail: "read-only"},
		oneOK: true,
	}
	h := NewDiagnosticsHandler(runner)

	resp, err := h.RunCheck(context.Background(), connect.NewRequest(&heraclesv1.RunCheckRequest{Id: "storage"}))
	if err != nil {
		t.Fatalf("RunCheck: %v", err)
	}
	if resp.Msg.GetId() != "storage" || resp.Msg.GetStatus() != "error" {
		t.Fatalf("result = %+v", resp.Msg)
	}
}

func TestDiagnosticsRunCheckNotFound(t *testing.T) {
	h := NewDiagnosticsHandler(&fakeDiagnostics{oneOK: false})

	_, err := h.RunCheck(context.Background(), connect.NewRequest(&heraclesv1.RunCheckRequest{Id: "nope"}))
	if err == nil {
		t.Fatal("RunCheck of an unknown id returned nil error")
	}
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

// TestDiagnosticsDiskFigures carries the disk figures of a check that has
// them, saturating at the wire's int64, and leaves them unset otherwise.
func TestDiagnosticsDiskFigures(t *testing.T) {
	runner := &fakeDiagnostics{all: []diagnostics.Result{
		{ID: "docker", Status: diagnostics.StatusOK},
		{ID: "disk_space", Status: diagnostics.StatusOK, Disk: &diagnostics.DiskFigures{Used: 70, Total: math.MaxUint64, Threshold: 20}},
	}}
	resp, err := NewDiagnosticsHandler(runner).RunAll(context.Background(), connect.NewRequest(&heraclesv1.RunAllRequest{}))
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	checks := resp.Msg.GetChecks()
	if checks[0].GetDisk() != nil {
		t.Fatalf("docker check carries disk figures: %+v", checks[0].GetDisk())
	}
	disk := checks[1].GetDisk()
	if disk == nil || disk.GetUsedBytes() != 70 || disk.GetTotalBytes() != math.MaxInt64 || disk.GetThresholdBytes() != 20 {
		t.Fatalf("disk figures = %+v; want 70 used, MaxInt64 total, 20 threshold", disk)
	}
}
