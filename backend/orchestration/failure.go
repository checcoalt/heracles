package orchestration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"heracles/backend/domain/deployment"
	"heracles/backend/logging"
	"heracles/backend/orchestration/session"
)

// The failure record's place under a scenario's directory, next to the deploy log
// that explains it, and the shape of its reason.
const (
	failureRel = "var/failure.json"
	// maxFailureReasonBytes keeps a reason short enough for a list row.
	maxFailureReasonBytes = 240
	// reasonEllipsis ends a reason that was cut.
	reasonEllipsis = "..."
)

// failureRecord says that a scenario's last run failed: its deploy did, it broke
// while it ran, or its teardown left something on the host. It stays until the next
// deploy.
type failureRecord struct {
	// Reason is why, in one line.
	Reason string `json:"reason"`
}

// failureReason cuts msg, why a session failed, down to the one line a list row
// shows: its first line, which is the failure itself (what the teardown left behind
// follows on its own lines), as valid UTF-8, at most maxFailureReasonBytes long.
func failureReason(msg string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(msg), "\n")
	line = strings.TrimSpace(strings.ToValidUTF8(line, "\uFFFD"))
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

// writeFailure records in scenarioDir's var/ that the last run failed for reason,
// replacing any earlier record. It writes a
// temporary file and renames it, so a reader never sees half a record.
func writeFailure(ctx context.Context, scenarioDir, reason string) error {
	path := filepath.Join(scenarioDir, failureRel)
	logging.Trace(ctx, nil, "write failure record", "path", path)
	data, err := json.Marshal(failureRecord{Reason: reason})
	if err != nil {
		return fmt.Errorf("encode failure record: %w", err)
	}
	dir := filepath.Dir(path)
	// #nosec G301 -- var/ also holds the signal bus socket, created with this mode.
	if err := os.MkdirAll(dir, varDirPerm); err != nil {
		return fmt.Errorf("create failure record dir: %w", err)
	}
	// CreateTemp opens the file 0600, the deploy log's mode
	tmp, err := os.CreateTemp(dir, ".tmp-failure-")
	if err != nil {
		return fmt.Errorf("write failure record: %w", err)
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
		return fmt.Errorf("write failure record: %w", err)
	}
	return nil
}

// readFailure returns the reason recorded in scenarioDir's var/ for a last run that
// failed, and whether there is such a record. A record that cannot be read or
// understood is an error.
func readFailure(ctx context.Context, scenarioDir string) (string, bool, error) {
	path := filepath.Join(scenarioDir, failureRel)
	logging.Trace(ctx, nil, "read failure record", "path", path)
	data, err := os.ReadFile(path) // #nosec G304 -- the path is the scenario's own var/failure.json.
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	var rec failureRecord
	if err == nil {
		err = json.Unmarshal(data, &rec)
	}
	if err != nil {
		return "", false, fmt.Errorf("read failure record: %w", err)
	}
	return rec.Reason, true, nil
}

// removeFailure deletes scenarioDir's failure record, if any.
func removeFailure(ctx context.Context, scenarioDir string) error {
	path := filepath.Join(scenarioDir, failureRel)
	logging.Trace(ctx, nil, "remove failure record", "path", path)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove failure record: %w", err)
	}
	return nil
}

// recordFailure remembers that the last run of scenario id failed because of err. A
// record that cannot be written is logged and nothing else: the failure itself has
// already been reported.
func (o *Orchestrator) recordFailure(ctx context.Context, id, dir string, err error) {
	if err := writeFailure(ctx, dir, failureReason(err.Error())); err != nil {
		o.logger.Warn("cannot record why the scenario failed", "scenario_id", id, "error", err)
	}
}

// clearLeftovers removes the containers an earlier run of scenario id left on the
// host, then gives back what they held and drops the record of the failure. On an
// error all three stay.
func (o *Orchestrator) clearLeftovers(ctx context.Context, id, dir string) error {
	if err := deployment.NewManager(o.deployer, id, o.deploymentConfig()).Sweep(ctx); err != nil {
		return err
	}
	o.claims.Release(id)
	o.forgetFailure(ctx, id, dir)
	return nil
}

// ClearLeftovers removes what the last run of scenario id left on the host, for the
// removal of the scenario: no deploy of it would. Only one recorded as failed can have
// left something, so Docker is not asked about any other. A daemon that is unreachable
// or slower than the cleanup timeout keeps no scenario from going: a container that is
// still there is removed when Heracles next starts.
func (o *Orchestrator) ClearLeftovers(ctx context.Context, id string) error {
	dir, err := o.sources.Repo().Dir(id)
	if err != nil {
		return err
	}
	if _, failed, err := readFailure(ctx, dir); err == nil && !failed {
		return nil
	}
	sweepCtx, cancel := context.WithTimeout(ctx, o.cfg.Deployment.CleanupTimeout)
	defer cancel()
	err = session.DockerError(o.clearLeftovers(sweepCtx, id, dir))
	switch {
	case err == nil:
		return nil
	case ctx.Err() == nil && (errors.Is(err, session.ErrDockerUnreachable) || sweepCtx.Err() != nil):
		logging.FromContext(ctx, o.logger).Warn("removing a scenario whose containers could not be cleared", "scenario_id", id, "error", err)
		o.claims.Release(id)
		return nil
	default:
		return fmt.Errorf("scenario %q: clear what its last run left: %w", id, err)
	}
}

// forgetFailure drops scenario id's failure record. One that cannot be removed is
// logged and nothing else.
func (o *Orchestrator) forgetFailure(ctx context.Context, id, dir string) {
	if err := removeFailure(ctx, dir); err != nil {
		logging.FromContext(ctx, o.logger).Warn("cannot remove the failure record", "scenario_id", id, "error", err)
	}
}

// endedPhase returns the phase of scenario id, which has no session and whose
// directory is dir: stopped, or failed, with the reason, while its last run is
// recorded as failed. An unreadable record counts as none.
func (o *Orchestrator) endedPhase(ctx context.Context, id, dir string) (phase session.Phase, failure string) {
	reason, failed, err := readFailure(ctx, dir)
	if err != nil {
		logging.FromContext(ctx, o.logger).Warn("ignoring the failure record", "scenario_id", id, "error", err)
	}
	if !failed {
		return session.PhaseStopped, ""
	}
	return session.PhaseFailed, reason
}
