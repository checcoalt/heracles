// Package observer records executions of a scenario: a recorded deploy opens
// a Run, a directory under the scenario's observed/ tree, and the collectors
// (packet captures, container logs, CAN frames, signal samples, copied files)
// write into it within one byte budget until the teardown closes it.
package observer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"heracles/backend/logging"
)

// Layout of the observed tree.
const (
	// DirName is the observed tree's directory under a scenario's own one.
	DirName = "observed"
	// runFile is the metadata file at the root of every run directory.
	runFile = "run.json"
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

// closing is when and why a run ended.
type closing struct {
	At     time.Time   `json:"at"`
	Reason CloseReason `json:"reason"`
}

// record is run.json's content; RunInfo documents its fields.
type record struct {
	FormatVersion       int                  `json:"format_version"`
	ID                  string               `json:"id"`
	Scenario            string               `json:"scenario"`
	Revision            string               `json:"revision"`
	Source              *Source              `json:"source,omitempty"`
	Started             time.Time            `json:"started"`
	Start               *RunStart            `json:"start,omitempty"`
	Truncated           bool                 `json:"truncated,omitempty"`
	Notes               []string             `json:"notes,omitempty"`
	NodeExits           []NodeExit           `json:"node_exits,omitempty"`
	ConditioningChanges []ConditioningChange `json:"conditioning_changes,omitempty"`
	Closed              *closing             `json:"closed,omitempty"`
}

// Source identifies the sources a run deployed durably, by content and
// commit, unlike the revision, which is valid only in the process.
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

// Limits bound what one run writes, from config.toml's [observer] section.
type Limits struct {
	// ChunkBytes is the size an append-only stream's file is split at.
	ChunkBytes int64
	// MaxRunBytes is the most every stream of the run writes together.
	MaxRunBytes int64
}

// Run is one execution of a scenario: its directory under observed/ and its
// run.json, rewritten whole on every change.
type Run struct {
	// ID is the run's timestamp id, also its directory name.
	ID string
	// Dir is the run's directory.
	Dir string

	limits Limits
	// used counts the bytes reserved against limits.MaxRunBytes; it is
	// pinned at math.MaxInt64 once a reservation is refused.
	used atomic.Int64

	mu     sync.Mutex
	record record
	// done is closed by the first Close.
	done chan struct{}
}

// Open creates the run of one deploy of scenario at revision, whose sources
// source identifies (nil when unknown), under scenarioDir's observed/ tree,
// bounded by limits, and writes its run.json. The id is now's UTC second; a
// second deploy within the same second gets a numeric suffix. ctx carries the
// logger.
func Open(ctx context.Context, scenarioDir, scenario, revision string, source *Source, now time.Time, limits Limits) (*Run, error) {
	started := now.UTC()
	id, dir, err := claimRunDir(filepath.Join(scenarioDir, DirName), started.Format(idLayout))
	if err != nil {
		return nil, err
	}
	r := &Run{ID: id, Dir: dir, limits: limits, done: make(chan struct{})}
	r.record = record{FormatVersion: FormatVersion, ID: id, Scenario: scenario, Revision: revision, Source: source, Started: started}
	// No other goroutine sees r yet: mu is not needed
	if err := r.writeLocked(); err != nil {
		return nil, err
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

// Close records in run.json that an orderly teardown ended the run at now,
// for reason, and closes Done. Only the first Close counts: a later one
// changes nothing and returns nil. ctx carries the logger.
func (r *Run) Close(ctx context.Context, reason CloseReason, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.record.Closed != nil {
		return nil
	}
	close(r.done)
	r.record.Closed = &closing{At: now.UTC(), Reason: reason}
	if err := r.writeLocked(); err != nil {
		return err
	}
	logging.Trace(ctx, nil, "observer run closed", "run", r.ID, "reason", reason)
	return nil
}

// Done is closed by the first Close, so a live reader of the run knows
// nothing more will be recorded.
func (r *Run) Done() <-chan struct{} {
	return r.done
}

// Reserve claims n bytes of the run's budget before they are written. It
// refuses a negative n or one past what is left; the first refusal marks
// the run truncated in run.json, and every later reservation is refused.
func (r *Run) Reserve(n int64) bool {
	for {
		used := r.used.Load()
		if n < 0 || n > r.limits.MaxRunBytes-used {
			break
		}
		if r.used.CompareAndSwap(used, used+n) {
			return true
		}
	}
	r.used.Store(math.MaxInt64)
	r.markTruncated()
	return false
}

// markTruncated marks the run truncated in run.json, once. A failed rewrite
// is not reported: the flag stays in memory and the next rewrite carries it.
func (r *Run) markTruncated() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.record.Truncated {
		r.record.Truncated = true
		_ = r.writeLocked()
	}
}

// Note records in run.json something the observer could not collect. ctx
// carries the logger.
func (r *Run) Note(ctx context.Context, msg string) error {
	if err := r.update(func(rec *record) { rec.Notes = append(rec.Notes, msg) }); err != nil {
		return err
	}
	logging.Trace(ctx, nil, "observer note recorded", "run", r.ID, "note", msg)
	return nil
}

// RecordStart records in run.json the scenario's start instant, monotonic
// on CLOCK_MONOTONIC and at on the wall clock. ctx carries the logger.
func (r *Run) RecordStart(ctx context.Context, monotonic time.Duration, at time.Time) error {
	start := &RunStart{Monotonic: monotonic, At: at.UTC()}
	if err := r.update(func(rec *record) { rec.Start = start }); err != nil {
		return err
	}
	logging.Trace(ctx, nil, "observer start recorded", "run", r.ID, "monotonic_ns", int64(monotonic), "at", start.At)
	return nil
}

// RecordNodeExit records in run.json that node's container stopped on its
// own at at, with exitCode. The entry counts against the run's budget; past
// it nothing is recorded and ErrTruncated is returned. ctx carries the logger.
func (r *Run) RecordNodeExit(ctx context.Context, node string, exitCode int, at time.Time) error {
	exit := NodeExit{Node: node, ExitCode: exitCode, At: at.UTC()}
	if !r.reserveEntry(exit) {
		return ErrTruncated
	}
	if err := r.update(func(rec *record) { rec.NodeExits = append(rec.NodeExits, exit) }); err != nil {
		return err
	}
	logging.Trace(ctx, nil, "observer node exit recorded", "run", r.ID, "node", node, "exit_code", exitCode)
	return nil
}

// RecordConditioning records in run.json a change of a link's
// conditioning, with At in UTC. The entry counts against the run's budget;
// past it nothing is recorded and ErrTruncated is returned. ctx carries the
// logger.
func (r *Run) RecordConditioning(ctx context.Context, change ConditioningChange) error {
	change.At = change.At.UTC()
	if !r.reserveEntry(change) {
		return ErrTruncated
	}
	if err := r.update(func(rec *record) { rec.ConditioningChanges = append(rec.ConditioningChanges, change) }); err != nil {
		return err
	}
	logging.Trace(ctx, nil, "observer conditioning recorded", "run", r.ID, "node", change.Node, "iface", change.Iface)
	return nil
}

// update applies change to the record under mu and rewrites run.json.
func (r *Run) update(change func(*record)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	change(&r.record)
	return r.writeLocked()
}

// reserveEntry claims the encoded size of one run.json entry against the
// run's budget.
func (r *Run) reserveEntry(entry any) bool {
	data, err := json.Marshal(entry)
	return err == nil && r.Reserve(int64(len(data)))
}

// writeLocked rewrites run.json through a temporary file and a rename, so a
// crash never leaves a torn file. The caller holds mu.
func (r *Run) writeLocked() error {
	data, err := json.MarshalIndent(r.record, "", "  ")
	if err != nil {
		return fmt.Errorf("observer: encode %s: %w", runFile, err)
	}
	tmp, err := os.CreateTemp(r.Dir, runFile+".tmp-*")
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

// Runs maps every running scenario to its open run, so a collector outside
// the session (the model proxy) finds where to write. Safe for concurrent use.
type Runs struct {
	mu   sync.RWMutex
	open map[string]*Run
}

// NewRuns returns an empty Runs.
func NewRuns() *Runs {
	return &Runs{open: map[string]*Run{}}
}

// Add records run as scenario's open run.
func (rs *Runs) Add(scenario string, run *Run) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	rs.open[scenario] = run
}

// Remove forgets scenario's open run; a no-op when it has none.
func (rs *Runs) Remove(scenario string) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	delete(rs.open, scenario)
}

// Get returns scenario's open run, and false when the scenario is not
// running.
func (rs *Runs) Get(scenario string) (*Run, bool) {
	rs.mu.RLock()
	defer rs.mu.RUnlock()
	r, ok := rs.open[scenario]
	return r, ok
}
