package api

import (
	"context"
	"fmt"
	"testing"

	"heracles/backend/orchestration"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
)

// TestUnsafeScenarioPathIsInvalidArgument checks a file path refused for
// leaving src/files/ is the caller's InvalidArgument, whatever the
// handler's default, on every read RPC of a scenario file.
func TestUnsafeScenarioPathIsInvalidArgument(t *testing.T) {
	refused := fmt.Errorf("read script %q: %w", "../x", orchestration.ErrScenarioFileUnsafe)
	if got := mapManagementError(refused, connect.CodeInternal).Code(); got != connect.CodeInvalidArgument {
		t.Fatalf("mapManagementError = %v, want InvalidArgument", got)
	}
	client := newMgmtClient(t, &fakeManagement{getFileErr: refused, downloadErr: refused, openplcErr: refused})
	ctx := context.Background()
	calls := map[string]func() error{
		"GetScenarioFile": func() error {
			_, err := client.GetScenarioFile(ctx, connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: "demo", Path: "../x"}))
			return err
		},
		"DownloadScenarioFile": func() error {
			stream, err := client.DownloadScenarioFile(ctx, connect.NewRequest(&heraclesv1.DownloadScenarioFileRequest{ScenarioId: "demo", Path: "../x"}))
			if err != nil {
				return err
			}
			for stream.Receive() { //nolint:revive // draining to reach the terminal error
			}
			return stream.Err()
		},
		"ListOpenPlcVariables": func() error {
			_, err := client.ListOpenPlcVariables(ctx, connect.NewRequest(&heraclesv1.ListOpenPlcVariablesRequest{ScenarioId: "demo", Path: "../x"}))
			return err
		},
	}
	for name, call := range calls {
		if got := connect.CodeOf(call()); got != connect.CodeInvalidArgument {
			t.Errorf("%s = %v, want InvalidArgument", name, got)
		}
	}
}
