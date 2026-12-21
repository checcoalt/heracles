package api

import (
	"context"
	"fmt"
	"io/fs"
	"strings"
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

// TestMalformedScenarioIDIsInvalidArgument checks path traversal, NUL bytes
// and overly long scenario ids are refused with InvalidArgument across both
// required and optional scenario_id RPCs, including Status, and never leak host
// filesystem paths.
func TestMalformedScenarioIDIsInvalidArgument(t *testing.T) {
	badIDs := []string{"../etc", "a/b", "a\x00b", "..", strings.Repeat("a", 500)}
	mgmt := newMgmtClient(t, &fakeManagement{})
	ctrl := newTestClient(t, &fakeControl{})
	ctx := context.Background()
	for _, bad := range badIDs {
		if _, err := mgmt.GetTopology(ctx, connect.NewRequest(&heraclesv1.GetTopologyRequest{ScenarioId: bad})); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("GetTopology(%q) = %v, want InvalidArgument", bad, connect.CodeOf(err))
		}
		if _, err := mgmt.ListNodeTypes(ctx, connect.NewRequest(&heraclesv1.ListNodeTypesRequest{ScenarioId: bad})); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("ListNodeTypes(%q) = %v, want InvalidArgument", bad, connect.CodeOf(err))
		}
		if _, err := ctrl.Status(ctx, connect.NewRequest(&heraclesv1.StatusRequest{ScenarioId: bad})); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("Status(%q) = %v, want InvalidArgument", bad, connect.CodeOf(err))
		}
		if _, err := ctrl.ListObservedRuns(ctx, connect.NewRequest(&heraclesv1.ListObservedRunsRequest{ScenarioId: bad})); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("ListObservedRuns(%q) = %v, want InvalidArgument", bad, connect.CodeOf(err))
		}
		if _, err := ctrl.DeleteObservedRuns(ctx, connect.NewRequest(&heraclesv1.DeleteObservedRunsRequest{
			Runs: []*heraclesv1.ObservedRunRef{{ScenarioId: bad, RunId: "r1"}},
		})); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("DeleteObservedRuns(%q) = %v, want InvalidArgument", bad, connect.CodeOf(err))
		}
	}

	// Defense-in-depth mapping of ErrInvalidScenarioID and host-path stripping.
	inv := fmt.Errorf("dir: %w", orchestration.ErrInvalidScenarioID)
	if got := mapControlError(inv).Code(); got != connect.CodeInvalidArgument {
		t.Errorf("mapControlError(ErrInvalidScenarioID) = %v, want InvalidArgument", got)
	}
	if got := mapManagementReadError(inv).Code(); got != connect.CodeInvalidArgument {
		t.Errorf("mapManagementReadError(ErrInvalidScenarioID) = %v, want InvalidArgument", got)
	}
	leak := fmt.Errorf("scenario %q: %w", "demo", &fs.PathError{Op: "open", Path: "/srv/secret/demo/src/scenario.yaml", Err: fs.ErrNotExist})
	if msg := mapManagementReadError(leak).Message(); strings.Contains(msg, "/srv/secret") {
		t.Errorf("mapManagementReadError leaked host path: %q", msg)
	}
}
