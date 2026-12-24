package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/session"
	"heracles/backend/orchestration/sources"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
)

// conflictReason extracts the SourceConflict detail of a Connect error, or
// UNSPECIFIED when it carries none.
func conflictReason(t *testing.T, err error) heraclesv1.SourceConflictReason {
	t.Helper()
	var cerr *connect.Error
	if !errors.As(err, &cerr) {
		t.Fatalf("error %v is not a Connect error", err)
	}
	for _, d := range cerr.Details() {
		msg, derr := d.Value()
		if derr != nil {
			t.Fatalf("decode detail: %v", derr)
		}
		if c, ok := msg.(*heraclesv1.SourceConflict); ok {
			return c.GetReason()
		}
	}
	return heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_UNSPECIFIED
}

// TestSourceConflictsCarryCodeAndDetail checks every source-coordination
// sentinel crosses the wire as its documented Connect code with a
// SourceConflict detail naming the reason, even when wrapped.
func TestSourceConflictsCarryCodeAndDetail(t *testing.T) {
	cases := []struct {
		err    error
		code   connect.Code
		reason heraclesv1.SourceConflictReason
	}{
		{sources.ErrRevisionRequired, connect.CodeInvalidArgument, heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_REVISION_REQUIRED},
		{sources.ErrStaleRevision, connect.CodeAborted, heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_STALE_REVISION},
		{sources.ErrSourceUnstable, connect.CodeAborted, heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_SOURCE_UNSTABLE},
		{sources.ErrExternalChange, connect.CodeAborted, heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_EXTERNAL_CHANGE},
	}
	for _, c := range cases {
		mgmt := &fakeManagement{putTopoErr: fmt.Errorf("scenario %q: %w", "demo", c.err)}
		client := newMgmtClient(t, mgmt)
		_, err := client.PutTopology(context.Background(), connect.NewRequest(&heraclesv1.PutTopologyRequest{
			ScenarioId: "demo", ExpectedRevision: "r1", Topology: &heraclesv1.Topology{},
		}))
		if connect.CodeOf(err) != c.code {
			t.Fatalf("%v: code = %v, want %v", c.err, connect.CodeOf(err), c.code)
		}
		if got := conflictReason(t, err); got != c.reason {
			t.Fatalf("%v: reason = %v, want %v", c.err, got, c.reason)
		}
	}
	// An unrelated error carries no conflict detail.
	mgmt := &fakeManagement{putTopoErr: errors.New("invalid topology")}
	_, err := newMgmtClient(t, mgmt).PutTopology(context.Background(), connect.NewRequest(&heraclesv1.PutTopologyRequest{ScenarioId: "demo", Topology: &heraclesv1.Topology{}}))
	if conflictReason(t, err) != heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_UNSPECIFIED {
		t.Fatal("an unrelated error carried a SourceConflict detail")
	}
}

// TestRevisionsRoundTripOverWire checks every read reports the management
// layer's revision and every mutation forwards the request's expected
// revision and reports the resulting one.
func TestRevisionsRoundTripOverWire(t *testing.T) {
	ctx := context.Background()
	mgmt := &fakeManagement{revision: "rev-out", getFileContent: "x"}
	client := newMgmtClient(t, mgmt)

	topo, err := client.GetTopology(ctx, connect.NewRequest(&heraclesv1.GetTopologyRequest{ScenarioId: "demo"}))
	if err != nil || topo.Msg.GetRevision() != "rev-out" {
		t.Fatalf("GetTopology revision = %q, %v", topo.Msg.GetRevision(), err)
	}
	file, err := client.GetScenarioFile(ctx, connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: "demo", Path: "files/a.py"}))
	if err != nil || file.Msg.GetRevision() != "rev-out" {
		t.Fatalf("GetScenarioFile revision = %q, %v", file.Msg.GetRevision(), err)
	}
	list, err := client.ListScenarioFiles(ctx, connect.NewRequest(&heraclesv1.ListScenarioFilesRequest{ScenarioId: "demo"}))
	if err != nil || list.Msg.GetRevision() != "rev-out" {
		t.Fatalf("ListScenarioFiles revision = %q, %v", list.Msg.GetRevision(), err)
	}
	created, err := client.CreateScenario(ctx, connect.NewRequest(&heraclesv1.CreateScenarioRequest{ScenarioId: "fresh"}))
	if err != nil || created.Msg.GetRevision() != "rev-out" {
		t.Fatalf("CreateScenario revision = %q, %v", created.Msg.GetRevision(), err)
	}

	mutations := map[string]func() (string, error){
		"PutTopology": func() (string, error) {
			r, err := client.PutTopology(ctx, connect.NewRequest(&heraclesv1.PutTopologyRequest{ScenarioId: "demo", ExpectedRevision: "rev-in", Topology: &heraclesv1.Topology{}}))
			return r.Msg.GetRevision(), err
		},
		"UpdateMetadata": func() (string, error) {
			r, err := client.UpdateMetadata(ctx, connect.NewRequest(&heraclesv1.UpdateMetadataRequest{ScenarioId: "demo", ExpectedRevision: "rev-in"}))
			return r.Msg.GetRevision(), err
		},
		"PutScenarioFile": func() (string, error) {
			r, err := client.PutScenarioFile(ctx, connect.NewRequest(&heraclesv1.PutScenarioFileRequest{ScenarioId: "demo", ExpectedRevision: "rev-in", Path: "files/a.py"}))
			return r.Msg.GetRevision(), err
		},
		"UploadScenarioFile": func() (string, error) {
			r, err := client.UploadScenarioFile(ctx, connect.NewRequest(&heraclesv1.UploadScenarioFileRequest{ScenarioId: "demo", ExpectedRevision: "rev-in", Path: "a.bin"}))
			return r.Msg.GetRevision(), err
		},
		"DeleteScenarioFile": func() (string, error) {
			r, err := client.DeleteScenarioFile(ctx, connect.NewRequest(&heraclesv1.DeleteScenarioFileRequest{ScenarioId: "demo", ExpectedRevision: "rev-in", Path: "a.bin"}))
			return r.Msg.GetRevision(), err
		},
		"MakeScenarioDirectory": func() (string, error) {
			r, err := client.MakeScenarioDirectory(ctx, connect.NewRequest(&heraclesv1.MakeScenarioDirectoryRequest{ScenarioId: "demo", ExpectedRevision: "rev-in", Path: "d"}))
			return r.Msg.GetRevision(), err
		},
		"RenameScenarioFile": func() (string, error) {
			r, err := client.RenameScenarioFile(ctx, connect.NewRequest(&heraclesv1.RenameScenarioFileRequest{ScenarioId: "demo", ExpectedRevision: "rev-in", OldPath: "a", NewPath: "b"}))
			return r.Msg.GetRevision(), err
		},
	}
	for name, call := range mutations {
		mgmt.gotExpected = ""
		rev, err := call()
		if err != nil || rev != "rev-out" || mgmt.gotExpected != "rev-in" {
			t.Fatalf("%s: revision %q, forwarded %q, err %v", name, rev, mgmt.gotExpected, err)
		}
	}
	mgmt.gotExpected = ""
	if _, err := client.Delete(ctx, connect.NewRequest(&heraclesv1.DeleteRequest{ScenarioId: "demo", ExpectedRevision: "rev-in"})); err != nil || mgmt.gotExpected != "rev-in" {
		t.Fatalf("Delete forwarded %q, err %v", mgmt.gotExpected, err)
	}
}

// TestDownloadRevisionOnFirstFrameOnly checks the download stream reports
// its revision on the first frame only, and that an empty file still
// produces that one frame.
func TestDownloadRevisionOnFirstFrameOnly(t *testing.T) {
	for _, body := range []string{"abcdefghijklmnopqrstuvwxyz", ""} {
		mgmt := &fakeManagement{revision: "rev-out", downloadBody: body}
		stream, err := newMgmtClient(t, mgmt).DownloadScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.DownloadScenarioFileRequest{ScenarioId: "demo", Path: "a.bin"}))
		if err != nil {
			t.Fatal(err)
		}
		var frames []*heraclesv1.DownloadScenarioFileResponse
		for stream.Receive() {
			frames = append(frames, stream.Msg())
		}
		if err := stream.Err(); err != nil && !errors.Is(err, io.EOF) {
			t.Fatalf("stream: %v", err)
		}
		if len(frames) == 0 || frames[0].GetRevision() != "rev-out" {
			t.Fatalf("body %q: frames = %d, first revision %q", body, len(frames), frames[0].GetRevision())
		}
		var got strings.Builder
		for i, f := range frames {
			if i > 0 && f.GetRevision() != "" {
				t.Fatalf("frame %d repeats the revision", i)
			}
			got.Write(f.GetChunk())
		}
		if got.String() != body {
			t.Fatalf("downloaded %q, want %q", got.String(), body)
		}
	}
}

// TestListSummaryRevisionAndControlConflicts checks List carries each
// summary's revision and a control call refused for an unstable source maps
// to the same conflict detail management uses.
func TestListSummaryRevisionAndControlConflicts(t *testing.T) {
	ctrl := &fakeControl{
		listFn: func(context.Context) ([]session.Summary, error) {
			return []session.Summary{{ID: "alpha", Revision: "rev-a"}}, nil
		},
		deployFn: func(context.Context, string) (<-chan events.Event, error) {
			return nil, fmt.Errorf("scenario %q: %w", "alpha", sources.ErrSourceUnstable)
		},
	}
	client := newTestClient(t, ctrl)
	resp, err := client.List(context.Background(), connect.NewRequest(&heraclesv1.ListRequest{}))
	if err != nil || resp.Msg.GetSummaries()[0].GetRevision() != "rev-a" {
		t.Fatalf("List revision = %v, %v", resp, err)
	}
	stream, err := client.Deploy(context.Background(), connect.NewRequest(&heraclesv1.DeployRequest{ScenarioId: "alpha"}))
	if err == nil {
		for stream.Receive() {
		}
		err = stream.Err()
	}
	if connect.CodeOf(err) != connect.CodeAborted || conflictReason(t, err) != heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_SOURCE_UNSTABLE {
		t.Fatalf("Deploy refusal = %v", err)
	}
}

// TestBuildAndDeployForwardTheExpectedRevision checks the revision a client
// means to build or run reaches the orchestrator unchanged.
func TestBuildAndDeployForwardTheExpectedRevision(t *testing.T) {
	ctrl := &fakeControl{}
	client := newTestClient(t, ctrl)
	drain := func(s interface {
		Receive() bool
		Err() error
	}) {
		for s.Receive() {
		}
	}
	deploy, err := client.Deploy(context.Background(), connect.NewRequest(&heraclesv1.DeployRequest{ScenarioId: "demo", ExpectedRevision: "rev-d", Record: true}))
	if err != nil {
		t.Fatal(err)
	}
	drain(deploy)
	if ctrl.gotExpected != "rev-d" || !ctrl.gotRecord {
		t.Fatalf("Deploy forwarded %q, record %v; want rev-d, recording", ctrl.gotExpected, ctrl.gotRecord)
	}
	build, err := client.Build(context.Background(), connect.NewRequest(&heraclesv1.BuildRequest{ScenarioId: "demo", ExpectedRevision: "rev-b"}))
	if err != nil {
		t.Fatal(err)
	}
	drain(build)
	if ctrl.gotExpected != "rev-b" {
		t.Fatalf("Build forwarded %q", ctrl.gotExpected)
	}
}
