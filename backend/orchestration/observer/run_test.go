package observer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"heracles/backend/logging"
)

// at is the fixed instant every run test opens at.
var at = time.Date(2026, 10, 7, 15, 30, 12, 0, time.UTC)

// testLimits are generous limits no run test reaches.
var testLimits = Limits{ChunkBytes: 1 << 20, MaxRunBytes: 1 << 30}

// mustReadRecord parses dir's run.json.
func mustReadRecord(t *testing.T, dir string) record {
	t.Helper()
	rec, err := readRecord(dir)
	if err != nil {
		t.Fatalf("read %s: %v", runFile, err)
	}
	return rec
}

// TestOpenWritesRun checks a run gets the timestamp id, its directory under
// observed/, and a run.json with no closing yet.
func TestOpenWritesRun(t *testing.T) {
	scenarioDir := t.TempDir()
	r, err := Open(t.Context(), scenarioDir, "plant", "rev-1", nil, at, testLimits)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if r.ID != "20261007T153012Z" || r.Dir != filepath.Join(scenarioDir, DirName, r.ID) {
		t.Fatalf("run = %q at %q", r.ID, r.Dir)
	}
	got := mustReadRecord(t, r.Dir)
	want := record{FormatVersion: FormatVersion, ID: r.ID, Scenario: "plant", Revision: "rev-1", Started: at}
	if got.FormatVersion != want.FormatVersion || got.ID != want.ID || got.Scenario != want.Scenario || got.Revision != want.Revision || !got.Started.Equal(at) || got.Closed != nil {
		t.Fatalf("record = %+v, want %+v", got, want)
	}
}

// TestOpenRecordsSource checks a run's source identity is written to
// run.json and read back by ListRuns, and that a run without one leaves the
// field out.
func TestOpenRecordsSource(t *testing.T) {
	scenarioDir := t.TempDir()
	source := &Source{Tree: "4b825dc642cb6eb9a060e54bf8d69288fbee4904", Commit: "0123456789abcdef0123456789abcdef01234567", Clean: true}
	r, err := Open(t.Context(), scenarioDir, "plant", "rev-1", source, at, testLimits)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got := mustReadRecord(t, r.Dir); got.Source == nil || *got.Source != *source {
		t.Fatalf("recorded source = %+v, want %+v", got.Source, source)
	}
	runs, err := ListRuns(t.Context(), scenarioDir)
	if err != nil || len(runs) != 1 || runs[0].Source == nil || *runs[0].Source != *source {
		t.Fatalf("ListRuns = %+v, %v", runs, err)
	}
	bare, err := Open(t.Context(), t.TempDir(), "plant", "rev-1", nil, at, testLimits)
	if err != nil {
		t.Fatalf("Open without a source: %v", err)
	}
	var raw map[string]any
	data, _ := os.ReadFile(filepath.Join(bare.Dir, runFile))
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["source"]; ok {
		t.Fatalf("run.json without a source = %s", data)
	}
}

// TestOpenSameSecondGetsSuffix checks two deploys in one second get distinct
// ids, the second suffixed.
func TestOpenSameSecondGetsSuffix(t *testing.T) {
	scenarioDir := t.TempDir()
	first, err := Open(t.Context(), scenarioDir, "plant", "r", nil, at, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Open(t.Context(), scenarioDir, "plant", "r", nil, at, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	third, err := Open(t.Context(), scenarioDir, "plant", "r", nil, at, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != "20261007T153012Z" || second.ID != "20261007T153012Z-2" || third.ID != "20261007T153012Z-3" {
		t.Fatalf("ids = %q, %q, %q", first.ID, second.ID, third.ID)
	}
}

// TestCloseRecordsReason checks Close writes when and why the run ended, and
// leaves no temporary file behind.
func TestCloseRecordsReason(t *testing.T) {
	r, err := Open(t.Context(), t.TempDir(), "plant", "r", nil, at, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	end := at.Add(time.Minute)
	if err := r.Close(t.Context(), CloseDestroy, end); err != nil {
		t.Fatalf("Close: %v", err)
	}
	got := mustReadRecord(t, r.Dir)
	if got.Closed == nil || got.Closed.Reason != CloseDestroy || !got.Closed.At.Equal(end) {
		t.Fatalf("closed = %+v", got.Closed)
	}
	entries, _ := os.ReadDir(r.Dir)
	if len(entries) != 1 {
		t.Fatalf("run dir holds %d entries, want only %s", len(entries), runFile)
	}
}

// TestRecordNodeExitKeepsEveryExit checks each recorded node exit lands in
// run.json, in order, and reads back through ReadRun.
func TestRecordNodeExitKeepsEveryExit(t *testing.T) {
	scenarioDir := t.TempDir()
	r, err := Open(t.Context(), scenarioDir, "plant", "r", nil, at, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	first, second := at.Add(time.Second), at.Add(2*time.Second)
	if err := r.RecordNodeExit(t.Context(), "tank", 1, first); err != nil {
		t.Fatalf("RecordNodeExit: %v", err)
	}
	if err := r.RecordNodeExit(t.Context(), "attacker", 0, second); err != nil {
		t.Fatalf("RecordNodeExit: %v", err)
	}
	want := []NodeExit{{Node: "tank", ExitCode: 1, At: first}, {Node: "attacker", ExitCode: 0, At: second}}
	got := mustReadRecord(t, r.Dir).NodeExits
	info, err := ReadRun(t.Context(), scenarioDir, r.ID)
	if err != nil {
		t.Fatalf("ReadRun: %v", err)
	}
	for name, exits := range map[string][]NodeExit{"run.json": got, "ReadRun": info.NodeExits} {
		if len(exits) != len(want) {
			t.Fatalf("%s node exits = %+v, want %+v", name, exits, want)
		}
		for i := range want {
			if exits[i].Node != want[i].Node || exits[i].ExitCode != want[i].ExitCode || !exits[i].At.Equal(want[i].At) {
				t.Fatalf("%s node exit %d = %+v, want %+v", name, i, exits[i], want[i])
			}
		}
	}
}

// TestRecordStartWritesBothClocks checks the start instant lands in run.json
// as CLOCK_MONOTONIC nanoseconds and a UTC wall-clock time, reads back
// through ReadRun, and is absent from a run that never recorded one.
func TestRecordStartWritesBothClocks(t *testing.T) {
	scenarioDir := t.TempDir()
	r, err := Open(t.Context(), scenarioDir, "plant", "r", nil, at, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustReadRecord(t, r.Dir).Start; got != nil {
		t.Fatalf("start before RecordStart = %+v, want none", got)
	}
	wall := at.Add(3 * time.Second).In(time.FixedZone("CEST", 2*60*60))
	if err := r.RecordStart(t.Context(), 4761299449337*time.Nanosecond, wall); err != nil {
		t.Fatalf("RecordStart: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(r.Dir, runFile))
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Start map[string]any `json:"start"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if raw.Start["monotonic_ns"] != float64(4761299449337) || raw.Start["at"] != "2026-10-07T15:30:15Z" {
		t.Fatalf("run.json start = %v", raw.Start)
	}
	info, err := ReadRun(t.Context(), scenarioDir, r.ID)
	if err != nil {
		t.Fatalf("ReadRun: %v", err)
	}
	if info.Start == nil || info.Start.Monotonic != 4761299449337*time.Nanosecond || !info.Start.At.Equal(wall) {
		t.Fatalf("ReadRun start = %+v", info.Start)
	}
}

// TestRecordConditioningKeepsEveryChange checks each conditioning change
// lands in run.json in order, with its time in UTC, and reads back through
// ReadRun.
func TestRecordConditioningKeepsEveryChange(t *testing.T) {
	scenarioDir := t.TempDir()
	r, err := Open(t.Context(), scenarioDir, "plant", "r", nil, at, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	local := time.FixedZone("EDT", -4*3600)
	changes := []ConditioningChange{
		{Node: "rtu", Iface: "eth1", Outbound: LinkConditioning{Delay: 300 * time.Millisecond, RateBitsPerSec: 256000}, At: at.Add(time.Second).In(local)},
		{Node: "rtu", Iface: "eth1", Inbound: LinkConditioning{LossPercent: 50, Jitter: time.Millisecond, CorruptPercent: 1}, At: at.Add(2 * time.Second)},
	}
	for _, c := range changes {
		if err := r.RecordConditioning(t.Context(), c); err != nil {
			t.Fatalf("RecordConditioning: %v", err)
		}
	}
	info, err := ReadRun(t.Context(), scenarioDir, r.ID)
	if err != nil {
		t.Fatalf("ReadRun: %v", err)
	}
	for name, got := range map[string][]ConditioningChange{"run.json": mustReadRecord(t, r.Dir).ConditioningChanges, "ReadRun": info.ConditioningChanges} {
		if len(got) != len(changes) {
			t.Fatalf("%s changes = %+v, want %+v", name, got, changes)
		}
		for i, want := range changes {
			if got[i].Node != want.Node || got[i].Outbound != want.Outbound || got[i].Inbound != want.Inbound || !got[i].At.Equal(want.At) || got[i].At.Location() != time.UTC {
				t.Fatalf("%s change %d = %+v, want %+v in UTC", name, i, got[i], want)
			}
		}
	}
}

// TestOpenErrors checks Open reports a scenario directory it cannot write.
func TestOpenErrors(t *testing.T) {
	// observed/ cannot be created under a regular file
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(t.Context(), file, "plant", "r", nil, at, testLimits); err == nil {
		t.Fatal("Open succeeded under a regular file")
	}

	// The run directory cannot be created inside a read-only observed/
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, DirName), 0o500); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		if _, err := Open(t.Context(), dir, "plant", "r", nil, at, testLimits); err == nil {
			t.Fatal("Open succeeded in a read-only observed/")
		}
	}
}

// TestCloseWriteError checks Close reports a run.json it cannot rewrite.
func TestCloseWriteError(t *testing.T) {
	r, err := Open(t.Context(), t.TempDir(), "plant", "r", nil, at, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(r.Dir); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(t.Context(), CloseFailed, at); err == nil {
		t.Fatal("Close succeeded without its directory")
	}
}

// TestRecordNodeExitCountsAgainstTheBudget stops recording run.json entries
// once the run's budget is spent.
func TestRecordNodeExitCountsAgainstTheBudget(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 1 << 20, MaxRunBytes: 100})
	at := time.Unix(1_700_000_000, 0)
	if err := r.RecordNodeExit(t.Context(), "plc", 1, at); err != nil {
		t.Fatalf("first exit: %v", err)
	}
	var err error
	for range 10 {
		if err = r.RecordNodeExit(t.Context(), "plc", 1, at); err != nil {
			break
		}
	}
	if !errors.Is(err, ErrTruncated) {
		t.Fatalf("exits past the budget = %v, want ErrTruncated", err)
	}
	if err := r.RecordConditioning(t.Context(), ConditioningChange{Node: "plc", Iface: "eth0", At: at}); err != nil || len(mustReadRecord(t, r.Dir).ConditioningChanges) != 1 {
		t.Fatalf("change past the budget = %v, want it recorded", err)
	}
}

// TestReserveRefusesWhatCannotFit checks a reservation larger than what is
// left, or negative, is refused and marks the run truncated, even when its
// size would overflow the byte counter.
func TestReserveRefusesWhatCannotFit(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 1 << 20, MaxRunBytes: 100})
	if !r.Reserve(10) {
		t.Fatal("a reservation within the budget was refused")
	}
	if r.Reserve(math.MaxInt64) {
		t.Fatal("a reservation overflowing the counter was granted")
	}
	if r.Reserve(1) {
		t.Fatal("a reservation after the budget ran out was granted")
	}
	if !mustReadRecord(t, r.Dir).Truncated {
		t.Fatal("run.json not marked truncated")
	}
	fresh := openTestRun(t, Limits{ChunkBytes: 1 << 20, MaxRunBytes: 100})
	if fresh.Reserve(-50) {
		t.Fatal("a negative reservation was granted")
	}
}

// TestActionsAndPausesOutliveTheBudget checks what the operator did to the nodes is
// recorded in a run that is out of budget, in UTC, what goes on without an end.
func TestActionsAndPausesOutliveTheBudget(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 1 << 20, MaxRunBytes: 1})
	r.Reserve(2)
	local := at.In(time.FixedZone("east", 3600))
	if err := errors.Join(
		r.StartNodeAction(t.Context(), "plc", ActionStop, local),
		r.EndNodeAction(t.Context(), local.Add(time.Second), nil),
		r.StartNodeAction(t.Context(), "hmi", ActionStart, local),
		r.StartPause(t.Context(), local),
		r.EndPause(t.Context(), local.Add(time.Minute), errors.New("freezer busy")),
		r.StartPause(t.Context(), local.Add(time.Hour)),
	); err != nil {
		t.Fatalf("record: %v", err)
	}
	rec, stopped, end := mustReadRecord(t, r.Dir), at.Add(time.Second), at.Add(time.Minute)
	if want := []NodeAction{{Node: "plc", Action: ActionStop, Start: at, End: &stopped}, {Node: "hmi", Action: ActionStart, Start: at}}; !reflect.DeepEqual(rec.NodeActions, want) {
		t.Errorf("node actions = %+v, want %+v", rec.NodeActions, want)
	}
	if want := []Pause{{Start: at, End: &end, Error: "freezer busy"}, {Start: at.Add(time.Hour)}}; !reflect.DeepEqual(rec.Pauses, want) {
		t.Errorf("pauses = %+v, want %+v", rec.Pauses, want)
	}
}

// TestRewriteFailsWhenRunJSONIsBlocked checks every record that rewrites
// run.json fails when run.json cannot be replaced.
func TestRewriteFailsWhenRunJSONIsBlocked(t *testing.T) {
	records := map[string]func(context.Context, *Run) error{
		"Note":        func(ctx context.Context, r *Run) error { return r.Note(ctx, "lost") },
		"RecordStart": func(ctx context.Context, r *Run) error { return r.RecordStart(ctx, time.Second, at) },
		"RecordNodeExit": func(ctx context.Context, r *Run) error {
			return r.RecordNodeExit(ctx, "plc", 1, at)
		},
		"StartNodeAction": func(ctx context.Context, r *Run) error { return r.StartNodeAction(ctx, "plc", ActionStop, at) },
		"StartPause":      func(ctx context.Context, r *Run) error { return r.StartPause(ctx, at) },
		"EndPause": func(ctx context.Context, r *Run) error {
			_ = r.StartPause(ctx, at) // it fails too; the pause is kept in memory
			return r.EndPause(ctx, at, nil)
		},
		"RecordConditioning": func(ctx context.Context, r *Run) error {
			return r.RecordConditioning(ctx, ConditioningChange{Node: "plc", Iface: "eth0", At: at})
		},
	}
	for name, record := range records {
		t.Run(name, func(t *testing.T) {
			r := openTestRun(t, testLimits)
			target := filepath.Join(r.Dir, runFile)
			if err := os.Remove(target); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(target, "x"), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := record(t.Context(), r); err == nil {
				t.Fatalf("%s succeeded over a directory named run.json", name)
			}
		})
	}
}

// TestCloseFirstWins checks a second Close leaves run.json's closing as the
// first one wrote it and returns nil.
func TestCloseFirstWins(t *testing.T) {
	r := openTestRun(t, testLimits)
	if err := r.Close(t.Context(), CloseDestroy, at); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := r.Close(t.Context(), CloseShutdown, at.Add(time.Hour)); err != nil {
		t.Fatalf("second Close = %v, want nil", err)
	}
	got := mustReadRecord(t, r.Dir).Closed
	if got == nil || got.Reason != CloseDestroy || !got.At.Equal(at) {
		t.Fatalf("closed = %+v, want the first closing", got)
	}
}

// TestTracesThroughTheContextLogger checks the run's I/O traces at TRACE
// through the logger ctx carries, naming the run.
func TestTracesThroughTheContextLogger(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: logging.LevelTrace}))
	ctx := logging.IntoContext(t.Context(), logger)
	scenarioDir := t.TempDir()
	r, err := Open(ctx, scenarioDir, "plant", "r", nil, at, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(ctx, CloseDestroy, at); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRun(ctx, scenarioDir, r.ID); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"observer run opened", "observer run closed", "observer run read", "run=" + r.ID} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("trace output lacks %q:\n%s", want, buf.String())
		}
	}
}
