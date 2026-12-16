package api

import (
	"context"
	"fmt"
	"testing"
	"time"

	"heracles/backend/orchestration"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
)

func (f *fakeControl) CheckScenario(ctx context.Context, id string) ([]orchestration.ScenarioProblem, error) {
	if f.checkFn != nil {
		return f.checkFn(ctx, id)
	}
	return nil, nil
}

func (f *fakeControl) ListSnapshots(ctx context.Context, id, node string) ([]orchestration.SnapshotInfo, error) {
	if f.listSnapsFn != nil {
		return f.listSnapsFn(ctx, id, node)
	}
	return nil, nil
}

// TestCheckScenarioOverWire checks every field of each problem reaches the
// wire in order, each target kind on its enum value, and the errors map:
// an empty id InvalidArgument, an unknown scenario NotFound.
func TestCheckScenarioOverWire(t *testing.T) {
	var gotID string
	ctrl := &fakeControl{checkFn: func(_ context.Context, id string) ([]orchestration.ScenarioProblem, error) {
		gotID = id
		return []orchestration.ScenarioProblem{
			{Code: "secret_unset", Target: orchestration.ProblemTarget{Kind: orchestration.ProblemTargetNode, Name: "plc", Field: "Env[TOKEN#0]"}, Section: "secrets", Message: "m1", Remedy: "r1"},
			{Code: "bus_too_few_members", Target: orchestration.ProblemTarget{Kind: orchestration.ProblemTargetBus, Name: "can0"}, Section: "bus", Message: "m2", Remedy: "r2"},
			{Code: "secret_unset", Target: orchestration.ProblemTarget{Kind: orchestration.ProblemTargetScenario}, Message: "m3", Remedy: "r3"},
			{Code: "image_missing", Target: orchestration.ProblemTarget{Kind: orchestration.ProblemTargetImage, Name: "heracles/node-runner:latest"}, Message: "m4", Remedy: "r4"},
			{Code: "odd", Target: orchestration.ProblemTarget{Kind: orchestration.ProblemTargetUnspecified}},
		}, nil
	}}
	client := newTestClient(t, ctrl)
	resp, err := client.CheckScenario(context.Background(), connect.NewRequest(&heraclesv1.CheckScenarioRequest{ScenarioId: " demo "}))
	if err != nil {
		t.Fatalf("CheckScenario: %v", err)
	}
	want := &heraclesv1.CheckScenarioResponse{Problems: []*heraclesv1.ScenarioProblem{
		{Code: "secret_unset", Target: &heraclesv1.ProblemTarget{Kind: heraclesv1.ProblemTargetKind_PROBLEM_TARGET_KIND_NODE, Name: "plc", Field: "Env[TOKEN#0]"}, Section: "secrets", Message: "m1", Remedy: "r1"},
		{Code: "bus_too_few_members", Target: &heraclesv1.ProblemTarget{Kind: heraclesv1.ProblemTargetKind_PROBLEM_TARGET_KIND_BUS, Name: "can0"}, Section: "bus", Message: "m2", Remedy: "r2"},
		{Code: "secret_unset", Target: &heraclesv1.ProblemTarget{Kind: heraclesv1.ProblemTargetKind_PROBLEM_TARGET_KIND_SCENARIO}, Message: "m3", Remedy: "r3"},
		{Code: "image_missing", Target: &heraclesv1.ProblemTarget{Kind: heraclesv1.ProblemTargetKind_PROBLEM_TARGET_KIND_IMAGE, Name: "heracles/node-runner:latest"}, Message: "m4", Remedy: "r4"},
		{Code: "odd", Target: &heraclesv1.ProblemTarget{}},
	}}
	if gotID != "demo" || !proto.Equal(resp.Msg, want) {
		t.Fatalf("CheckScenario(%q) = %v, want %v", gotID, resp.Msg, want)
	}

	if _, err := client.CheckScenario(context.Background(), connect.NewRequest(&heraclesv1.CheckScenarioRequest{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("empty id: code = %v, want InvalidArgument", connect.CodeOf(err))
	}
	missing := &fakeControl{checkFn: func(_ context.Context, id string) ([]orchestration.ScenarioProblem, error) {
		return nil, fmt.Errorf("scenario %q: %w", id, orchestration.ErrScenarioNotFound)
	}}
	if _, err := newTestClient(t, missing).CheckScenario(context.Background(), connect.NewRequest(&heraclesv1.CheckScenarioRequest{ScenarioId: "ghost"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("unknown scenario: code = %v, want NotFound", connect.CodeOf(err))
	}
	empty, err := newTestClient(t, &fakeControl{}).CheckScenario(context.Background(), connect.NewRequest(&heraclesv1.CheckScenarioRequest{ScenarioId: "demo"}))
	if err != nil || len(empty.Msg.GetProblems()) != 0 {
		t.Errorf("ready scenario = %v, %v, want no problem", empty, err)
	}
}

// TestListSnapshotsOverWire checks the snapshots reach the wire in the
// order given (newest first), each date as a Timestamp, and the errors map
// as Snapshot's: a missing node InvalidArgument, a scenario not running
// NotFound, a node that is not a vm FailedPrecondition.
func TestListSnapshotsOverWire(t *testing.T) {
	newer := time.Date(2026, 12, 14, 10, 0, 0, 500, time.UTC)
	older := newer.Add(-time.Hour)
	var gotID, gotNode string
	ctrl := &fakeControl{listSnapsFn: func(_ context.Context, id, node string) ([]orchestration.SnapshotInfo, error) {
		gotID, gotNode = id, node
		return []orchestration.SnapshotInfo{{Name: "b", Taken: newer, SizeBytes: 42}, {Name: "a", Taken: older}}, nil
	}}
	resp, err := newTestClient(t, ctrl).ListSnapshots(context.Background(), connect.NewRequest(&heraclesv1.ListSnapshotsRequest{ScenarioId: "demo", Node: "vm1"}))
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	got := resp.Msg.GetSnapshots()
	if gotID != "demo" || gotNode != "vm1" || len(got) != 2 {
		t.Fatalf("ListSnapshots(%q, %q) = %v", gotID, gotNode, got)
	}
	if got[0].GetName() != "b" || !got[0].GetTaken().AsTime().Equal(newer) || got[0].GetSizeBytes() != 42 ||
		got[1].GetName() != "a" || !got[1].GetTaken().AsTime().Equal(older) || got[1].GetSizeBytes() != 0 {
		t.Fatalf("snapshots = %v, want b (newer, 42 bytes) then a (older, 0)", got)
	}

	cases := []struct {
		name string
		req  *heraclesv1.ListSnapshotsRequest
		err  error
		want connect.Code
	}{
		{"no node", &heraclesv1.ListSnapshotsRequest{ScenarioId: "demo"}, nil, connect.CodeInvalidArgument},
		{"not running", &heraclesv1.ListSnapshotsRequest{ScenarioId: "demo", Node: "vm1"}, orchestration.ErrNotRunning, connect.CodeNotFound},
		{"unknown node", &heraclesv1.ListSnapshotsRequest{ScenarioId: "demo", Node: "ghost"}, orchestration.ErrNodeNotFound, connect.CodeNotFound},
		{"not a vm", &heraclesv1.ListSnapshotsRequest{ScenarioId: "demo", Node: "plc1"}, orchestration.ErrNotAVMNode, connect.CodeFailedPrecondition},
		{"vm still booting", &heraclesv1.ListSnapshotsRequest{ScenarioId: "demo", Node: "vm1"}, orchestration.ErrVMNotReady, connect.CodeUnavailable},
		{"vm monitor held", &heraclesv1.ListSnapshotsRequest{ScenarioId: "demo", Node: "vm1"}, orchestration.ErrVMMonitorBusy, connect.CodeUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := &fakeControl{listSnapsFn: func(context.Context, string, string) ([]orchestration.SnapshotInfo, error) {
				return nil, fmt.Errorf("node: %w", tc.err)
			}}
			_, err := newTestClient(t, ctrl).ListSnapshots(context.Background(), connect.NewRequest(tc.req))
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("code = %v, want %v", connect.CodeOf(err), tc.want)
			}
		})
	}
}
