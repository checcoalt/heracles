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
)

// started and closed are the fixed instants the observed-run tests use.
var (
	started = time.Date(2026, 10, 7, 15, 30, 12, 0, time.UTC)
	closed  = started.Add(time.Minute)
)

// TestListObservedRunsOverWire checks the runs reach the client with every
// field, a closed run carrying its closing, source and start instant and an
// open one none of them, and the scenario reaching Control trimmed.
func TestListObservedRunsOverWire(t *testing.T) {
	var gotID string
	ctrl := &fakeControl{listRunsFn: func(_ context.Context, id string) ([]orchestration.ObservedRun, error) {
		gotID = id
		return []orchestration.ObservedRun{
			{RunInfo: observer.RunInfo{Record: observer.Record{Scenario: "demo", ID: "r2", Started: closed}}, InProgress: true},
			{RunInfo: observer.RunInfo{SizeBytes: 42, Record: observer.Record{Scenario: "demo", ID: "r1", Source: &observer.Source{Tree: "t1", Commit: "c1", Clean: true}, Started: started, Closed: &observer.Closing{At: closed, Reason: observer.CloseDestroy},
				Start: &observer.RunStart{Monotonic: 4761299449337 * time.Nanosecond, At: started.Add(time.Second)}, Notes: []string{"n"}, FormatVersion: 1,
				NodeExits:   []observer.NodeExit{{Node: "tank", ExitCode: 1, At: closed}},
				NodeActions: []observer.NodeAction{{Node: "plc", Action: observer.ActionReset, Start: started, End: &closed, Error: "boom"}, {Node: "plc", Action: observer.ActionStop, Start: closed}},
				Pauses:      []observer.Pause{{Start: started, End: &closed, Error: "undone"}, {Start: closed, Reason: "disk full"}},
				ConditioningChanges: []observer.ConditioningChange{{Node: "rtu", Iface: "eth1",
					Outbound: observer.LinkConditioning{Delay: time.Second, Jitter: time.Millisecond, LossPercent: 1, CorruptPercent: 2, RateBitsPerSec: 8000}, At: closed}}}}},
			{RunInfo: observer.RunInfo{LoadError: "run.json cannot be read", Record: observer.Record{Scenario: "demo", ID: "hand made"}}},
		}, nil
	}}
	client := newTestClient(t, ctrl)

	resp, err := client.ListObservedRuns(context.Background(), connect.NewRequest(&heraclesv1.ListObservedRunsRequest{ScenarioId: " demo "}))
	if err != nil {
		t.Fatalf("ListObservedRuns: %v", err)
	}
	if gotID != "demo" {
		t.Fatalf("scenario = %q", gotID)
	}
	runs := resp.Msg.GetRuns()
	if len(runs) != 3 || !runs[0].GetInProgress() || runs[0].GetClosed() != nil || runs[0].GetSource() != nil || runs[0].GetStart() != nil {
		t.Fatalf("open run = %+v", runs[0])
	}
	if runs[2].GetLoadError() != "run.json cannot be read" || runs[2].GetStarted() != nil {
		t.Fatalf("unreadable run = %+v", runs[2])
	}
	r := runs[1]
	if r.GetRunId() != "r1" || r.GetScenarioId() != "demo" || !r.GetStarted().AsTime().Equal(started) ||
		!r.GetClosed().AsTime().Equal(closed) || r.GetCloseReason() != "destroy" || r.GetSizeBytes() != 42 || len(r.GetNotes()) != 1 || r.GetFormatVersion() != 1 {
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

// TestGetObservedRunOverWire checks a run reaches the client with its files, a missing one
// is NotFound, and a request that names none is refused.
func TestGetObservedRunOverWire(t *testing.T) {
	ctrl := &fakeControl{getRunFn: func(_ context.Context, id, run string) (orchestration.ObservedRun, []observer.FileInfo, error) {
		if run == "missing" {
			return orchestration.ObservedRun{}, nil, observer.ErrRunNotFound
		}
		return orchestration.ObservedRun{RunInfo: observer.RunInfo{Record: observer.Record{Scenario: id, ID: run}}, InProgress: true}, []observer.FileInfo{{Path: "run.json", SizeBytes: 3}}, nil
	}}
	client := newTestClient(t, ctrl)
	get := func(scenario, run string) (*connect.Response[heraclesv1.GetObservedRunResponse], error) {
		return client.GetObservedRun(t.Context(), connect.NewRequest(&heraclesv1.GetObservedRunRequest{ScenarioId: scenario, RunId: run}))
	}

	resp, err := get("demo", " r1 ")
	if err != nil {
		t.Fatalf("GetObservedRun: %v", err)
	}
	if r, files := resp.Msg.GetRun(), resp.Msg.GetFiles(); r.GetRunId() != "r1" || !r.GetInProgress() || len(files) != 1 || files[0].GetPath() != "run.json" || files[0].GetSizeBytes() != 3 {
		t.Fatalf("GetObservedRun = %+v", resp.Msg)
	}
	if _, err := get("demo", "missing"); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing run = %v, want NotFound", err)
	}
	for _, ref := range [][2]string{{"", "r1"}, {"demo", " "}} {
		if _, err := get(ref[0], ref[1]); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("GetObservedRun(%q) = %v, want InvalidArgument", ref, err)
		}
	}
}

// TestDownloadObservedFileStreams checks a file streams whole to the
// client, and a missing one is NotFound.
func TestDownloadObservedFileStreams(t *testing.T) {
	var got [3]string
	var gotOffset int64
	ctrl := &fakeControl{downloadFileFn: func(_ context.Context, id, run, path string, offset int64) (io.ReadCloser, error) {
		got = [3]string{id, run, path}
		gotOffset = offset
		if path == "missing" {
			return nil, observer.ErrFileNotFound
		}
		return io.NopCloser(strings.NewReader("capture bytes")), nil
	}}
	client := newTestClient(t, ctrl)

	stream, err := client.DownloadObservedFile(context.Background(), connect.NewRequest(&heraclesv1.DownloadObservedFileRequest{ScenarioId: "demo", RunId: "r1", Path: "pcap/a/eth1-000001.pcap", Offset: 7}))
	if err != nil {
		t.Fatal(err)
	}
	var data []byte
	for stream.Receive() {
		data = append(data, stream.Msg().GetChunk()...)
	}
	if err := stream.Err(); err != nil || string(data) != "capture bytes" || got != [3]string{"demo", "r1", "pcap/a/eth1-000001.pcap"} || gotOffset != 7 {
		t.Fatalf("download = %q (%v), args %v from %d", data, err, got, gotOffset)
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

// TestDeleteObservedRunsOverWire checks the named runs reach Control and the bytes freed
// come back, a run in progress is a failed precondition, and one with no id is refused.
func TestDeleteObservedRunsOverWire(t *testing.T) {
	var got []orchestration.ObservedRunRef
	ctrl := &fakeControl{deleteRunsFn: func(_ context.Context, refs []orchestration.ObservedRunRef) (int64, error) {
		got = refs
		if refs[0].RunID == "live" {
			return 0, orchestration.ErrRunInProgress
		}
		return 64, nil
	}}
	client := newTestClient(t, ctrl)
	remove := func(run string) (*connect.Response[heraclesv1.DeleteObservedRunsResponse], error) {
		return client.DeleteObservedRuns(t.Context(), connect.NewRequest(&heraclesv1.DeleteObservedRunsRequest{Runs: []*heraclesv1.ObservedRunRef{{ScenarioId: "demo", RunId: run}}}))
	}

	if resp, err := remove("r1"); err != nil || resp.Msg.GetSpaceReclaimedBytes() != 64 {
		t.Fatalf("DeleteObservedRuns = %v, %v", resp, err)
	}
	if len(got) != 1 || got[0] != (orchestration.ObservedRunRef{Scenario: "demo", RunID: "r1"}) {
		t.Fatalf("Control got %v", got)
	}
	if _, err := remove("live"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("live run = %v, want FailedPrecondition", err)
	}
	if _, err := remove(""); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("no run id = %v, want InvalidArgument", err)
	}
}
