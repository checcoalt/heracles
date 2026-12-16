package orchestration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"heracles/backend/logging"
	"heracles/backend/orchestration/session"
)

// The deploy failure record's place under a scenario's directory, next to
// the deploy log that explains it, and its format.
const (
	deployFailureRel = "var/deploy-failure.json"
	// deployFailureVersion is the only record format read and written.
	deployFailureVersion = 1
	// deployFailureOutcome is the one outcome recorded so far.
	deployFailureOutcome = "failed"
	// maxDeployFailureBytes bounds what is read back: a record is one short
	// line, so anything larger is not one.
	maxDeployFailureBytes = 16 << 10
	// maxFailureReasonBytes keeps a reason short enough for a list row.
	maxFailureReasonBytes = 240
	// reasonEllipsis ends a reason that was cut.
	reasonEllipsis = "..."
)

// deployFailure is the record of a scenario's last deploy, kept while that
// deploy is the latest attempt and it failed.
type deployFailure struct {
	// Version is the record's format version.
	Version int `json:"version"`
	// Outcome is how the deploy ended; always deployFailureOutcome.
	Outcome string `json:"outcome"`
	// Reason is why, in one line.
	Reason string `json:"reason"`
	// Time is when the deploy failed.
	Time time.Time `json:"time"`
}

// failureReason cuts msg, a failed session's message, down to the one line
// a list row shows: its first line, which is the failure itself (the errors
// of the rollback follow on their own lines), at most maxFailureReasonBytes
// long.
func failureReason(msg string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(msg), "\n")
	line = strings.TrimSpace(line)
	if len(line) <= maxFailureReasonBytes {
		return line
	}
	cut := maxFailureReasonBytes - len(reasonEllipsis)
	// Never split a multi-byte character
	for cut > 0 && !utf8.RuneStart(line[cut]) {
		cut--
	}
	return strings.TrimSpace(line[:cut]) + reasonEllipsis
}

// writeDeployFailure records in scenarioDir's var/ that the latest deploy
// failed at when for reason, replacing any earlier record. It writes a
// temporary file and renames it, so a reader never sees half a record.
func writeDeployFailure(ctx context.Context, scenarioDir, reason string, when time.Time) error {
	path := filepath.Join(scenarioDir, deployFailureRel)
	logging.Trace(ctx, nil, "write deploy failure record", "path", path)
	data, err := json.Marshal(deployFailure{Version: deployFailureVersion, Outcome: deployFailureOutcome, Reason: reason, Time: when.UTC()})
	if err != nil {
		return fmt.Errorf("encode deploy failure record: %w", err)
	}
	dir := filepath.Dir(path)
	// #nosec G301 -- var/ also holds the signal bus socket, created with this mode.
	if err := os.MkdirAll(dir, varDirPerm); err != nil {
		return fmt.Errorf("create deploy failure record dir: %w", err)
	}
	// CreateTemp opens the file 0600, the deploy log's mode
	tmp, err := os.CreateTemp(dir, ".tmp-deploy-failure-")
	if err != nil {
		return fmt.Errorf("write deploy failure record: %w", err)
	}
	_, err = tmp.Write(append(data, '\n'))
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("write deploy failure record: %w", err)
	}
	return nil
}

// readDeployFailure returns the reason recorded in scenarioDir's var/ for a
// failed latest deploy, and whether there is such a record. A record that
// cannot be read or understood is an error.
func readDeployFailure(ctx context.Context, scenarioDir string) (string, bool, error) {
	path := filepath.Join(scenarioDir, deployFailureRel)
	logging.Trace(ctx, nil, "read deploy failure record", "path", path)
	// Never through a symlink, and never waiting on a FIFO put in its place
	// #nosec G304 -- the path is the scenario's own var/deploy-failure.json.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("open deploy failure record: %w", err)
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return "", false, errors.New("deploy failure record is not a plain file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxDeployFailureBytes+1))
	if err != nil {
		return "", false, fmt.Errorf("read deploy failure record: %w", err)
	}
	if len(data) > maxDeployFailureBytes {
		return "", false, fmt.Errorf("deploy failure record is larger than %d bytes", maxDeployFailureBytes)
	}
	var rec deployFailure
	if err := json.Unmarshal(data, &rec); err != nil {
		return "", false, fmt.Errorf("decode deploy failure record: %w", err)
	}
	if rec.Version != deployFailureVersion {
		return "", false, fmt.Errorf("deploy failure record has unknown version %d", rec.Version)
	}
	if rec.Outcome != deployFailureOutcome {
		return "", false, fmt.Errorf("deploy failure record has unknown outcome %q", rec.Outcome)
	}
	// The same cut as at writing, so a record edited by hand still fits a row
	return failureReason(rec.Reason), true, nil
}

// removeDeployFailure deletes scenarioDir's deploy failure record, if any:
// a new attempt is starting.
func removeDeployFailure(ctx context.Context, scenarioDir string) error {
	path := filepath.Join(scenarioDir, deployFailureRel)
	logging.Trace(ctx, nil, "remove deploy failure record", "path", path)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove deploy failure record: %w", err)
	}
	return nil
}

// recordDeployFailure remembers that scenario id's deploy failed with the
// session's message msg. A record that cannot be written is logged and
// nothing else: the deploy's own error has already been reported.
func (o *Orchestrator) recordDeployFailure(ctx context.Context, id, dir, msg string) {
	if err := writeDeployFailure(ctx, dir, failureReason(msg), time.Now()); err != nil {
		o.logger.Warn("cannot record the failed deploy", "scenario_id", id, "error", err)
	}
}

// forgetDeployFailure drops scenario id's deploy failure record as a new
// build or deploy starts. A record that cannot be removed is logged: the
// attempt goes on.
func (o *Orchestrator) forgetDeployFailure(ctx context.Context, id, dir string) {
	if err := removeDeployFailure(ctx, dir); err != nil {
		logging.FromContext(ctx, o.logger).Warn("cannot remove the deploy failure record", "scenario_id", id, "error", err)
	}
}

// listedPhase returns the phase the listing shows for scenario id, whose
// directory is dir, and why when that phase is "failed". A live session
// reports its own; without one the scenario is stopped, or failed while its
// last deploy is recorded as failed. An unreadable record counts as none.
func (o *Orchestrator) listedPhase(ctx context.Context, id, dir string) (phase, failure string) {
	if rs := o.registry.Get(id); rs != nil {
		return rs.Session.Phase().String(), failureReason(rs.Session.Failure())
	}
	reason, failed, err := readDeployFailure(ctx, dir)
	if err != nil {
		logging.FromContext(ctx, o.logger).Warn("ignoring the deploy failure record", "scenario_id", id, "error", err)
	}
	if !failed {
		return session.PhaseStopped.String(), ""
	}
	return session.PhaseFailed.String(), reason
}
