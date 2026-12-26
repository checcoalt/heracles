// Package observer records executions of a scenario: a recorded deploy opens
// a Run, a directory under the scenario's observed/ tree, and the collectors
// (packet captures, container logs, CAN frames, signal samples, copied files)
// write into it until the teardown closes it. What one of them could not write is
// told in the run.
package observer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"heracles/backend/logging"
)

// Layout of the observed tree.
const (
	// DirName is the observed tree's directory under a scenario's own one.
	DirName = "observed"
	// runFile is the metadata file at the root of every run directory.
	runFile = "run.json"
	// runTempPrefix starts the name of the temporary file run.json is rewritten
	// through, never part of the run.
	runTempPrefix = runFile + ".tmp-"
	// spareFile holds spareBytes of the disk while the run is open, given back for the
	// last rewrite of run.json: without its closing a run reads as cut short.
	spareFile  = runTempPrefix + "spare"
	spareBytes = 1 << 20
	// idLayout is a run id's timestamp format: UTC, to the second, so ids
	// sort in deploy order.
	idLayout = "20060102T150405Z"
	// dirPerm is the mode of every directory of the observed tree.
	dirPerm = 0o750
)

// FormatVersion is the version of a run's on-disk layout, written into every
// run.json so external readers refuse a layout they do not know.
const FormatVersion = 2

// CloseReason is why an orderly teardown ended a run.
type CloseReason string

// The close reasons. A run with no closing was cut short by a backend crash.
const (
	// CloseDestroy is an explicit Destroy of the scenario.
	CloseDestroy CloseReason = "destroy"
	// CloseShutdown is the backend stopping.
	CloseShutdown CloseReason = "shutdown"
	// CloseFailed is a failed deploy, or a scenario stopped by a fatal error.
	CloseFailed CloseReason = "failed"
)

// Closing is when and why a run ended.
type Closing struct {
	At     time.Time   `json:"at"`
	Reason CloseReason `json:"reason"`
	// FilesBytes is the total size of the run's files but run.json, which are
	// complete by then.
	FilesBytes int64 `json:"files_bytes"`
}

// Record is run.json's content.
type Record struct {
	// FormatVersion is the layout version the run was written with.
	FormatVersion int `json:"format_version"`
	// ID and Scenario name the run.
	ID       string `json:"id"`
	Scenario string `json:"scenario"`
	// Source identifies the deployed sources by content and commit; nil for
	// a run recorded without it.
	Source *Source `json:"source,omitempty"`
	// Started is when the deploy opened the run.
	Started time.Time `json:"started"`
	// Start is the instant the simulated nodes took their first step at;
	// nil for a run that ended before the scenario was ready.
	Start *RunStart `json:"start,omitempty"`
	// Notes are what the observer could not collect, and the faults that took a node off
	// a medium or its egress, one line each.
	Notes []string `json:"notes,omitempty"`
	// NodeExits are the containers that stopped on their own, in order.
	NodeExits []NodeExit `json:"node_exits,omitempty"`
	// NodeActions are the operator's operations on single nodes, in order.
	NodeActions []NodeAction `json:"node_actions,omitempty"`
	// Pauses are the intervals the nodes were frozen in, in order.
	Pauses []Pause `json:"pauses,omitempty"`
	// ConditioningChanges are the links' conditioning changes, in order.
	ConditioningChanges []ConditioningChange `json:"conditioning_changes,omitempty"`
	// Closed is the orderly teardown that ended the run; nil for one in progress or
	// cut short by a crash.
	Closed *Closing `json:"closed,omitempty"`
}

// Source identifies the sources a run deployed durably, by content and
// commit.
type Source struct {
	// Tree is the git tree id of the deploy snapshot's src/.
	Tree string `json:"tree"`
	// Commit is the selected branch's head of a scenario linked to a
	// repository; empty for an unlinked one.
	Commit string `json:"commit,omitempty"`
	// Clean reports that the versioned sources equalled Commit's.
	Clean bool `json:"clean,omitempty"`
}

// RunStart is the instant the simulated nodes take their first step at.
type RunStart struct {
	// Monotonic is the instant on the host's CLOCK_MONOTONIC.
	Monotonic time.Duration `json:"monotonic_ns"`
	// At is its wall-clock equivalent, in UTC.
	At time.Time `json:"at"`
}

// NodeExit is one node's container stopping on its own during the run, not
// through an operation the operator asked for.
type NodeExit struct {
	Node     string    `json:"node"`
	ExitCode int       `json:"exit_code"`
	At       time.Time `json:"at"`
}

// The actions of a NodeAction.
const (
	// ActionStop stops the node's container.
	ActionStop = "stop"
	// ActionStart starts the node's container again, after a stop if it ran.
	ActionStart = "start"
	// ActionReset replaces the node's container with a new one, made from its image.
	ActionReset = "reset"
)

// NodeAction is one operation the operator made on a node during the run.
type NodeAction struct {
	Node   string `json:"node"`
	Action string `json:"action"`
	// Start and End bound the operation: the node goes off the media within a stop,
	// and is up again, a vm's guest included, at the end of a start or a reset. End is
	// nil while the operation goes on, or when a crash cut it short.
	Start time.Time  `json:"start"`
	End   *time.Time `json:"end,omitempty"`
	// Error is why the operation failed, empty when it did not. It may have stopped
	// the node all the same.
	Error string `json:"error,omitempty"`
}

// Pause is an interval in which the nodes were frozen, from before the first froze
// until after the last thawed.
type Pause struct {
	Start time.Time `json:"start"`
	// End is nil for a pause that goes on, or that the run ended in.
	End *time.Time `json:"end,omitempty"`
	// Reason is why the observer asked for the pause, empty for the operator's.
	Reason string `json:"reason,omitempty"`
	// Error is why the pause failed and was undone, empty for one that did not: some of
	// the nodes were frozen until End, never all.
	Error string `json:"error,omitempty"`
}

// ConditioningChange is one change of a wired link's conditioning, seen from
// the endpoint it was made through, in force from At on.
type ConditioningChange struct {
	Node     string           `json:"node"`
	Iface    string           `json:"iface"`
	Outbound LinkConditioning `json:"outbound"`
	Inbound  LinkConditioning `json:"inbound"`
	At       time.Time        `json:"at"`
}

// LinkConditioning is what one direction of a link imposes; zero fields
// impose nothing. Durations are in nanoseconds.
type LinkConditioning struct {
	Delay          time.Duration `json:"delay_ns,omitempty"`
	Jitter         time.Duration `json:"jitter_ns,omitempty"`
	LossPercent    float64       `json:"loss_percent,omitempty"`
	CorruptPercent float64       `json:"corrupt_percent,omitempty"`
	RateBitsPerSec uint64        `json:"rate_bits_per_sec,omitempty"`
}

// Run is one execution of a scenario: its directory under observed/ and its
// run.json, rewritten whole on every change.
type Run struct {
	// ID is the run's timestamp id, also its directory name.
	ID string
	// Dir is the run's directory.
	Dir string

	// chunkBytes is the size an append-only stream's file is split at.
	chunkBytes int64

	mu     sync.Mutex
	record Record
}

// Open creates the run of one deploy of scenario, whose sources source identifies
// (nil when unknown), under scenarioDir's observed/ tree, with its streams split into
// files of chunkBytes, and writes its run.json; on failure it leaves nothing. The id
// is now's UTC second; a second deploy within the same second gets a numeric suffix.
// ctx carries the logger.
func Open(ctx context.Context, scenarioDir, scenario string, source *Source, now time.Time, chunkBytes int64) (*Run, error) {
	started := now.UTC()
	id, dir, err := claimRunDir(filepath.Join(scenarioDir, DirName), started.Format(idLayout))
	if err != nil {
		return nil, err
	}
	r := &Run{ID: id, Dir: dir, chunkBytes: chunkBytes}
	r.record = Record{FormatVersion: FormatVersion, ID: id, Scenario: scenario, Source: source, Started: started}
	// No other goroutine sees r yet: mu is not needed
	err = r.writeLocked()
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, spareFile), make([]byte, spareBytes), 0o600)
	}
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(dir))
	}
	logging.Trace(ctx, nil, "observer run opened", "scenario", scenario, "run", id, "dir", dir)
	return r, nil
}

// claimRunDir creates root and, under it, the first free run directory named
// base, base-2, base-3, ...; it returns the id and the directory.
func claimRunDir(root, base string) (string, string, error) {
	if err := os.MkdirAll(root, dirPerm); err != nil {
		return "", "", fmt.Errorf("observer: create %s: %w", DirName, err)
	}
	// Mkdir is the atomic check that the id is free
	for n := 1; ; n++ {
		id := base
		if n > 1 {
			id = base + "-" + strconv.Itoa(n)
		}
		dir := filepath.Join(root, id)
		err := os.Mkdir(dir, dirPerm)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", "", fmt.Errorf("observer: create run %s: %w", id, err)
		}
		return id, dir, nil
	}
}

// Close records in run.json that an orderly teardown ended the run at now, for
// reason, with the size of its files. Only the first Close counts: a later one
// changes nothing and returns nil. ctx carries the logger.
func (r *Run) Close(ctx context.Context, reason CloseReason, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.record.Closed != nil {
		return nil
	}
	// Best-effort: the closing may well fit without it
	_ = os.Remove(filepath.Join(r.Dir, spareFile))
	// A size that cannot be read must not leave the run without its end
	size, sizeErr := filesSize(r.Dir)
	r.record.Closed = &Closing{At: now.UTC(), Reason: reason, FilesBytes: size}
	if err := errors.Join(sizeErr, r.writeLocked()); err != nil {
		return err
	}
	logging.Trace(ctx, nil, "observer run closed", "run", r.ID, "reason", reason)
	return nil
}

// Note records in run.json something a reader of the run must know, once: what the
// observer could not collect, or a fault that took a node off a medium. A note already
// there is not repeated. ctx carries the logger.
func (r *Run) Note(ctx context.Context, msg string) error {
	if err := r.update(func(rec *Record) {
		if !slices.Contains(rec.Notes, msg) {
			rec.Notes = append(rec.Notes, msg)
		}
	}); err != nil {
		return err
	}
	logging.Trace(ctx, nil, "observer note recorded", "run", r.ID, "note", msg)
	return nil
}

// RecordStart records in run.json the scenario's start instant, monotonic
// on CLOCK_MONOTONIC and at on the wall clock. ctx carries the logger.
func (r *Run) RecordStart(ctx context.Context, monotonic time.Duration, at time.Time) error {
	start := &RunStart{Monotonic: monotonic, At: at.UTC()}
	if err := r.update(func(rec *Record) { rec.Start = start }); err != nil {
		return err
	}
	logging.Trace(ctx, nil, "observer start recorded", "run", r.ID, "monotonic_ns", int64(monotonic), "at", start.At)
	return nil
}

// RecordNodeExit records in run.json that node's container stopped on its
// own at at, with exitCode. ctx carries the logger.
func (r *Run) RecordNodeExit(ctx context.Context, node string, exitCode int, at time.Time) error {
	exit := NodeExit{Node: node, ExitCode: exitCode, At: at.UTC()}
	if err := r.update(func(rec *Record) { rec.NodeExits = append(rec.NodeExits, exit) }); err != nil {
		return err
	}
	logging.Trace(ctx, nil, "observer node exit recorded", "run", r.ID, "node", node, "exit_code", exitCode)
	return nil
}

// RecordConditioning records in run.json a change of a link's
// conditioning, with At in UTC. ctx carries the logger.
func (r *Run) RecordConditioning(ctx context.Context, change ConditioningChange) error {
	change.At = change.At.UTC()
	if err := r.update(func(rec *Record) { rec.ConditioningChanges = append(rec.ConditioningChanges, change) }); err != nil {
		return err
	}
	logging.Trace(ctx, nil, "observer conditioning recorded", "run", r.ID, "node", change.Node, "iface", change.Iface)
	return nil
}

// StartNodeAction records in run.json that action on node begins at at. ctx
// carries the logger.
func (r *Run) StartNodeAction(ctx context.Context, node, action string, at time.Time) error {
	return r.trail(ctx, "node action started", func(rec *Record) {
		rec.NodeActions = append(rec.NodeActions, NodeAction{Node: node, Action: action, Start: at.UTC()})
	})
}

// EndNodeAction records in run.json that the action StartNodeAction recorded last ended
// at at, because of failure unless that is nil. ctx carries the logger.
func (r *Run) EndNodeAction(ctx context.Context, at time.Time, failure error) error {
	return r.trail(ctx, "node action ended", func(rec *Record) {
		last := &rec.NodeActions[len(rec.NodeActions)-1]
		last.End, last.Error = ending(at, failure)
	})
}

// StartPause records in run.json that the nodes are frozen from at on, for reason,
// empty for a pause that was asked for. ctx carries the logger.
func (r *Run) StartPause(ctx context.Context, at time.Time, reason string) error {
	return r.trail(ctx, "pause started", func(rec *Record) {
		rec.Pauses = append(rec.Pauses, Pause{Start: at.UTC(), Reason: reason})
	})
}

// EndPause records in run.json that the nodes of the pause StartPause recorded last run
// again since at, because it failed with failure unless that is nil. ctx carries the
// logger.
func (r *Run) EndPause(ctx context.Context, at time.Time, failure error) error {
	return r.trail(ctx, "pause ended", func(rec *Record) {
		last := &rec.Pauses[len(rec.Pauses)-1]
		last.End, last.Error = ending(at, failure)
	})
}

// ending is the end at at, and the error, of an entry that failure ended.
func ending(at time.Time, failure error) (*time.Time, string) {
	end := at.UTC()
	if failure == nil {
		return &end, ""
	}
	return &end, failure.Error()
}

// trail applies change to the record and traces what it says.
func (r *Run) trail(ctx context.Context, what string, change func(*Record)) error {
	if err := r.update(change); err != nil {
		return err
	}
	logging.Trace(ctx, nil, "observer "+what, "run", r.ID) //nolint:sloglint // one of four fixed messages
	return nil
}

// update applies change to the record under mu and rewrites run.json. A change whose
// rewrite fails, on a full disk, stays in the record: the next rewrite carries it.
func (r *Run) update(change func(*Record)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	change(&r.record)
	return r.writeLocked()
}

// writeLocked rewrites run.json through a temporary file and a rename, so a
// crash never leaves a torn file. The caller holds mu.
func (r *Run) writeLocked() error {
	data, err := json.MarshalIndent(r.record, "", "  ")
	if err != nil {
		return fmt.Errorf("observer: encode %s: %w", runFile, err)
	}
	tmp, err := os.CreateTemp(r.Dir, runTempPrefix+"*")
	if err != nil {
		return fmt.Errorf("observer: write %s: %w", runFile, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // no-op once renamed
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("observer: write %s: %w", runFile, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("observer: write %s: %w", runFile, err)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(r.Dir, runFile)); err != nil {
		return fmt.Errorf("observer: write %s: %w", runFile, err)
	}
	return nil
}
