package api

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"heracles/backend/orchestration"
	"heracles/backend/orchestration/observer"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// started and closed are the fixed instants the observed-run tests use.
var (
	started = time.Date(2026, 10, 7, 15, 30, 12, 0, time.UTC)
	closed  = started.Add(time.Minute)
)

// TestListObservedRunsOverWire checks the runs reach the client with every
// field, a closed run carrying its closing, source and start instant and an
// open one none of them, and the filters reaching Control, the scenario trimmed.
func TestListObservedRunsOverWire(t *testing.T) {
	var gotID, gotRun string
	ctrl := &fakeControl{listRunsFn: func(_ context.Context, id, run string) ([]orchestration.ObservedRun, error) {
		gotID, gotRun = id, run
		return []orchestration.ObservedRun{
			{RunInfo: observer.RunInfo{Scenario: "demo", ID: "r2", Revision: "rev-2", Started: closed}, InProgress: true},
			{RunInfo: observer.RunInfo{Scenario: "demo", ID: "r1", Revision: "rev-1", Source: &observer.Source{Tree: "t1", Commit: "c1", Clean: true}, Started: started, Closed: closed,
				Start: &observer.RunStart{Monotonic: 4761299449337 * time.Nanosecond, At: started.Add(time.Second)}, CloseReason: observer.CloseDestroy, Truncated: true, Notes: []string{"n"}, SizeBytes: 42, FormatVersion: 1,
				NodeExits:   []observer.NodeExit{{Node: "tank", ExitCode: 1, At: closed}},
				NodeActions: []observer.NodeAction{{Node: "plc", Action: observer.ActionReset, Start: started, End: &closed, Error: "boom"}, {Node: "plc", Action: observer.ActionStop, Start: closed}},
				Pauses:      []observer.Pause{{Start: started, End: &closed, Error: "undone"}, {Start: closed}},
				ConditioningChanges: []observer.ConditioningChange{{Node: "rtu", Iface: "eth1",
					Outbound: observer.LinkConditioning{Delay: time.Second, Jitter: time.Millisecond, LossPercent: 1, CorruptPercent: 2, RateBitsPerSec: 8000}, At: closed}}}},
		}, nil
	}}
	client := newTestClient(t, ctrl)

	resp, err := client.ListObservedRuns(context.Background(), connect.NewRequest(&heraclesv1.ListObservedRunsRequest{ScenarioId: " demo ", RunId: "r1"}))
	if err != nil {
		t.Fatalf("ListObservedRuns: %v", err)
	}
	if gotID != "demo" || gotRun != "r1" {
		t.Fatalf("filter = %q, %q", gotID, gotRun)
	}
	runs := resp.Msg.GetRuns()
	if len(runs) != 2 || !runs[0].GetInProgress() || runs[0].GetClosed() != nil || runs[0].GetSource() != nil || runs[0].GetStart() != nil {
		t.Fatalf("open run = %+v", runs[0])
	}
	r := runs[1]
	if r.GetRunId() != "r1" || r.GetScenarioId() != "demo" || r.GetRevision() != "rev-1" || !r.GetStarted().AsTime().Equal(started) ||
		!r.GetClosed().AsTime().Equal(closed) || r.GetCloseReason() != "destroy" || !r.GetTruncated() || r.GetSizeBytes() != 42 || len(r.GetNotes()) != 1 || r.GetFormatVersion() != 1 {
		t.Fatalf("closed run = %+v", r)
	}
	if src := r.GetSource(); src.GetTree() != "t1" || src.GetCommit() != "c1" || !src.GetClean() {
		t.Fatalf("source = %+v", src)
	}
	if st := r.GetStart(); st.GetMonotonicNs() != 4761299449337 || !st.GetAt().AsTime().Equal(started.Add(time.Second)) {
		t.Fatalf("start = %+v", st)
	}
	if exits := r.GetNodeExits(); len(exits) != 1 || exits[0].GetNode() != "tank" || exits[0].GetExitCode() != 1 || !exits[0].GetAt().AsTime().Equal(closed) {
		t.Fatalf("node exits = %+v, want tank's exit with code 1", exits)
	}
	if a := r.GetNodeActions(); len(a) != 2 || a[1].GetEnd() != nil || a[0].GetNode() != "plc" || a[0].GetAction() != "reset" || !a[0].GetStart().AsTime().Equal(started) || !a[0].GetEnd().AsTime().Equal(closed) || a[0].GetError() != "boom" {
		t.Fatalf("node actions = %+v, want plc's reset that failed and its stop, going on", a)
	}
	if p := r.GetPauses(); len(p) != 2 || !p[0].GetStart().AsTime().Equal(started) || !p[0].GetEnd().AsTime().Equal(closed) || !p[1].GetStart().AsTime().Equal(closed) || p[0].GetError() != "undone" || p[1].GetEnd() != nil || p[1].GetError() != "" {
		t.Fatalf("pauses = %+v, want one ended and one that goes on", p)
	}
	changes := r.GetConditioningChanges()
	if len(changes) != 1 || changes[0].GetNode() != "rtu" || changes[0].GetIface() != "eth1" || !changes[0].GetAt().AsTime().Equal(closed) {
		t.Fatalf("conditioning changes = %+v", changes)
	}
	o := changes[0].GetOutbound()
	if o.GetDelay().AsDuration() != time.Second || o.GetJitter().AsDuration() != time.Millisecond || o.GetLossPercent() != 1 || o.GetCorruptPercent() != 2 || o.GetRateBitsPerSec() != 8000 || changes[0].GetInbound() != nil {
		t.Fatalf("change = %+v, want the outbound values and no inbound", changes[0])
	}
}

// TestListObservedFilesOverWire checks a run's files reach the client, and
// a missing run is NotFound.
func TestListObservedFilesOverWire(t *testing.T) {
	ctrl := &fakeControl{listFilesFn: func(_ context.Context, _, run string) ([]observer.FileInfo, error) {
		if run == "missing" {
			return nil, observer.ErrRunNotFound
		}
		return []observer.FileInfo{{Path: "run.json", SizeBytes: 3}}, nil
	}}
	client := newTestClient(t, ctrl)

	resp, err := client.ListObservedFiles(context.Background(), connect.NewRequest(&heraclesv1.ListObservedFilesRequest{ScenarioId: "demo", RunId: "r1"}))
	if err != nil || len(resp.Msg.GetFiles()) != 1 || resp.Msg.GetFiles()[0].GetPath() != "run.json" {
		t.Fatalf("ListObservedFiles = %v, %v", resp, err)
	}
	_, err = client.ListObservedFiles(context.Background(), connect.NewRequest(&heraclesv1.ListObservedFilesRequest{ScenarioId: "demo", RunId: "missing"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing run = %v, want NotFound", err)
	}
	_, err = client.ListObservedFiles(context.Background(), connect.NewRequest(&heraclesv1.ListObservedFilesRequest{RunId: "r1"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("no scenario = %v, want InvalidArgument", err)
	}
}

// TestDownloadObservedFileStreams checks a file streams whole to the
// client, and a missing one is NotFound.
func TestDownloadObservedFileStreams(t *testing.T) {
	var got [3]string
	ctrl := &fakeControl{downloadFileFn: func(_ context.Context, id, run, path string) (io.ReadCloser, error) {
		got = [3]string{id, run, path}
		if path == "missing" {
			return nil, observer.ErrFileNotFound
		}
		return io.NopCloser(strings.NewReader("capture bytes")), nil
	}}
	client := newTestClient(t, ctrl)

	stream, err := client.DownloadObservedFile(context.Background(), connect.NewRequest(&heraclesv1.DownloadObservedFileRequest{ScenarioId: "demo", RunId: "r1", Path: "pcap/a/eth1-000001.pcap"}))
	if err != nil {
		t.Fatal(err)
	}
	var data []byte
	for stream.Receive() {
		data = append(data, stream.Msg().GetChunk()...)
	}
	if err := stream.Err(); err != nil || string(data) != "capture bytes" || got != [3]string{"demo", "r1", "pcap/a/eth1-000001.pcap"} {
		t.Fatalf("download = %q (%v), args %v", data, err, got)
	}

	missing, err := client.DownloadObservedFile(context.Background(), connect.NewRequest(&heraclesv1.DownloadObservedFileRequest{ScenarioId: "demo", RunId: "r1", Path: "missing"}))
	if err != nil {
		t.Fatal(err)
	}
	for missing.Receive() {
	}
	if connect.CodeOf(missing.Err()) != connect.CodeNotFound {
		t.Fatalf("missing file = %v, want NotFound", missing.Err())
	}
}

// TestDownloadObservedRunStreams checks a run's archive streams whole to
// the client in chunks, an unknown run is NotFound, a failure while
// archiving reaches the client, and a missing scenario id is refused.
func TestDownloadObservedRunStreams(t *testing.T) {
	// Larger than one chunk of the test handler
	archive := strings.Repeat("archive bytes ", 10000)
	var got [2]string
	ctrl := &fakeControl{downloadRunFn: func(_ context.Context, id, run string) (io.ReadCloser, error) {
		got = [2]string{id, run}
		switch run {
		case "missing":
			return nil, observer.ErrRunNotFound
		case "broken":
			return io.NopCloser(iotest.ErrReader(errors.New("disk gone"))), nil
		}
		return io.NopCloser(strings.NewReader(archive)), nil
	}}
	client := newTestClient(t, ctrl)
	ctx := context.Background()

	stream, err := client.DownloadObservedRun(ctx, connect.NewRequest(&heraclesv1.DownloadObservedRunRequest{ScenarioId: "demo", RunId: "r1"}))
	if err != nil {
		t.Fatal(err)
	}
	var data []byte
	chunks := 0
	for stream.Receive() {
		data = append(data, stream.Msg().GetChunk()...)
		chunks++
	}
	if err := stream.Err(); err != nil || string(data) != archive || chunks < 2 || got != [2]string{"demo", "r1"} {
		t.Fatalf("download = %d bytes in %d chunks (%v), args %v", len(data), chunks, err, got)
	}

	for run, want := range map[string]connect.Code{"missing": connect.CodeNotFound, "broken": connect.CodeInternal} {
		failed, err := client.DownloadObservedRun(ctx, connect.NewRequest(&heraclesv1.DownloadObservedRunRequest{ScenarioId: "demo", RunId: run}))
		if err != nil {
			t.Fatal(err)
		}
		for failed.Receive() {
		}
		if connect.CodeOf(failed.Err()) != want {
			t.Errorf("run %q = %v, want %v", run, failed.Err(), want)
		}
	}

	noScenario, err := client.DownloadObservedRun(ctx, connect.NewRequest(&heraclesv1.DownloadObservedRunRequest{RunId: "r1"}))
	if err != nil {
		t.Fatal(err)
	}
	for noScenario.Receive() {
	}
	if connect.CodeOf(noScenario.Err()) != connect.CodeInvalidArgument {
		t.Fatalf("no scenario = %v, want InvalidArgument", noScenario.Err())
	}
}

// TestDeleteObservedRunsOverWire checks named runs and an age reach Control,
// the result comes back, and Control's refusals map to the right codes.
func TestDeleteObservedRunsOverWire(t *testing.T) {
	var gotRefs []orchestration.ObservedRunRef
	var gotAge time.Time
	ctrl := &fakeControl{deleteRunsFn: func(_ context.Context, refs []orchestration.ObservedRunRef, olderThan time.Time) ([]orchestration.ObservedRunRef, int64, error) {
		gotRefs, gotAge = refs, olderThan
		switch {
		case len(refs) == 1 && refs[0].RunID == "live":
			return nil, 0, orchestration.ErrRunInProgress
		case len(refs) == 0 && olderThan.IsZero():
			return nil, 0, orchestration.ErrNothingToDelete
		}
		return refs, 64, nil
	}}
	client := newTestClient(t, ctrl)
	ctx := context.Background()

	resp, err := client.DeleteObservedRuns(ctx, connect.NewRequest(&heraclesv1.DeleteObservedRunsRequest{
		Runs: []*heraclesv1.ObservedRunRef{{ScenarioId: "demo", RunId: "r1"}},
	}))
	if err != nil || resp.Msg.GetSpaceReclaimedBytes() != 64 || len(resp.Msg.GetDeleted()) != 1 || resp.Msg.GetDeleted()[0].GetRunId() != "r1" {
		t.Fatalf("delete named = %v, %v", resp, err)
	}
	if len(gotRefs) != 1 || gotRefs[0] != (orchestration.ObservedRunRef{Scenario: "demo", RunID: "r1"}) || !gotAge.IsZero() {
		t.Fatalf("Control got %v, %v", gotRefs, gotAge)
	}

	if _, err := client.DeleteObservedRuns(ctx, connect.NewRequest(&heraclesv1.DeleteObservedRunsRequest{OlderThan: timestamppb.New(started)})); err != nil || !gotAge.Equal(started) {
		t.Fatalf("delete by age = %v, age %v", err, gotAge)
	}

	cases := map[string]struct {
		req  *heraclesv1.DeleteObservedRunsRequest
		code connect.Code
	}{
		"in progress": {&heraclesv1.DeleteObservedRunsRequest{Runs: []*heraclesv1.ObservedRunRef{{ScenarioId: "demo", RunId: "live"}}}, connect.CodeFailedPrecondition},
		"nothing":     {&heraclesv1.DeleteObservedRunsRequest{}, connect.CodeInvalidArgument},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := client.DeleteObservedRuns(ctx, connect.NewRequest(tc.req))
			var ce *connect.Error
			if !errors.As(err, &ce) || ce.Code() != tc.code {
				t.Fatalf("err = %v, want %s", err, tc.code)
			}
		})
	}
}
