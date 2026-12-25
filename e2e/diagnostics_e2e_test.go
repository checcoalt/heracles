//go:build e2e

package e2e

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// TestDiagnosticsRunAllAfterStartup checks RunAll reports every check id, each
// with a level, and no error on a host that passed the startup preflight.
func TestDiagnosticsRunAllAfterStartup(t *testing.T) {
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

	for _, id := range []string{"docker", "net_admin", "storage", "disk_space", "home_path", "network_modules", "clock", "vm_storage", "tun", "kvm", "can", "wireless", "hardware", "images"} {
		if _, ok := byID[id]; !ok {
			t.Errorf("RunAll: missing check %q, got %d checks", id, len(checks))
		}
	}

	// A check in error stops the backend at startup
	for _, c := range checks {
		if s := c.GetStatus(); s == heraclesv1.CheckStatus_CHECK_STATUS_ERROR || s == heraclesv1.CheckStatus_CHECK_STATUS_UNSPECIFIED {
			t.Errorf("RunAll: check %q = %v on a server that started (detail: %s)", c.GetId(), s, c.GetDetail())
		}
	}
	for _, id := range []string{"docker", "net_admin", "storage", "home_path"} {
		if c := byID[id]; c.GetStatus() != heraclesv1.CheckStatus_CHECK_STATUS_OK {
			t.Errorf("RunAll: check %q = %v, want ok (detail: %s)", id, c.GetStatus(), c.GetDetail())
		}
	}
}
