//go:build e2e

package e2e

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// TestDiagnosticsRunAllReportsCoreChecksOK checks RunAll reports every check
// id, and the core checks ok on a host that passed the startup preflight.
func TestDiagnosticsRunAllReportsCoreChecksOK(t *testing.T) {
	srv := harness.Start(t)

	resp, err := srv.Diagnostics.RunAll(context.Background(), connect.NewRequest(&heraclesv1.RunAllRequest{}))
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	checks := resp.Msg.GetChecks()

	byID := make(map[string]*heraclesv1.CheckResult, len(checks))
	for _, c := range checks {
		byID[c.GetId()] = c
	}

	for _, id := range []string{"docker", "net_admin", "storage", "disk_space", "home_path", "network_modules", "clock", "kvm", "can", "wireless", "hardware", "images"} {
		if _, ok := byID[id]; !ok {
			t.Errorf("RunAll: missing check %q, got %d checks", id, len(checks))
		}
	}

	// A core check that fails stops the backend at startup
	for _, id := range []string{"docker", "net_admin", "storage", "home_path"} {
		c, ok := byID[id]
		if !ok {
			continue
		}
		if c.GetStatus() != "ok" {
			t.Errorf("RunAll: core check %q = %q, want %q (detail: %s)", id, c.GetStatus(), "ok", c.GetDetail())
		}
	}
	// network_modules fails startup only on a missing module, not on a warning
	if c := byID["network_modules"]; c.GetStatus() == "error" {
		t.Errorf("RunAll: network_modules = error on a server that started (detail: %s)", c.GetDetail())
	}
}

// TestDiagnosticsRunCheckMatchesRunAll checks RunCheck's single-row refresh
// returns the same result RunAll reports for that id.
func TestDiagnosticsRunCheckMatchesRunAll(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()

	all, err := srv.Diagnostics.RunAll(ctx, connect.NewRequest(&heraclesv1.RunAllRequest{}))
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	var want *heraclesv1.CheckResult
	for _, c := range all.Msg.GetChecks() {
		if c.GetId() == "docker" {
			want = c
			break
		}
	}
	if want == nil {
		t.Fatal("RunAll: no \"docker\" check in report")
	}

	got, err := srv.Diagnostics.RunCheck(ctx, connect.NewRequest(&heraclesv1.RunCheckRequest{Id: "docker"}))
	if err != nil {
		t.Fatalf("RunCheck(docker): %v", err)
	}
	if got.Msg.GetStatus() != want.GetStatus() || got.Msg.GetLabel() != want.GetLabel() {
		t.Errorf("RunCheck(docker) = %+v, want status/label matching RunAll's %+v", got.Msg, want)
	}
}

// TestDiagnosticsRunCheckUnknownIDIsNotFound checks an unknown check id is
// NotFound, not an empty result.
func TestDiagnosticsRunCheckUnknownIDIsNotFound(t *testing.T) {
	srv := harness.Start(t)

	_, err := srv.Diagnostics.RunCheck(context.Background(), connect.NewRequest(&heraclesv1.RunCheckRequest{Id: "not-a-real-check"}))
	requireCode(t, "RunCheck of an unknown id", err, connect.CodeNotFound)
}
