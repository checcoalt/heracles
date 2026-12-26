package orchestration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"heracles/backend/logging"
	"heracles/backend/orchestration/observer"
)

// ErrRunInProgress refuses deleting the run a running scenario is still writing.
var ErrRunInProgress = errors.New("observer run in progress")

// ObservedRun is one observer run as Control reports it: what its run.json
// and the disk say, plus whether the scenario is still writing it.
type ObservedRun struct {
	observer.RunInfo
	// InProgress marks the run a running scenario is still writing. A run
	// with no closing that is not in progress was cut short by a crash.
	InProgress bool
}

// ObservedRunRef names one run of one scenario.
type ObservedRunRef struct {
	Scenario string
	RunID    string
}

// ListObservedRuns lists the runs of scenarioID, or of every scenario when
// it is empty, newest first. A listing of every scenario leaves out, with a warning,
// one it may not read.
func (o *Orchestrator) ListObservedRuns(ctx context.Context, scenarioID string) ([]ObservedRun, error) {
	ids := []string{scenarioID}
	if scenarioID == "" {
		var err error
		if ids, err = o.sources.Repo().IDs(ctx); err != nil {
			return nil, err
		}
	}
	var out []ObservedRun
	for _, id := range ids {
		dir, err := o.sources.Repo().Dir(id)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(filepath.Join(dir, observer.DirName)); scenarioID == "" && errors.Is(err, fs.ErrPermission) {
			logging.FromContext(ctx, o.logger).Warn("observed runs: skipping a scenario that cannot be read", "scenario_id", id, "error", err)
			continue
		}
		writing := o.writingRun(id)
		runs, err := observer.ListRuns(ctx, dir)
		if err != nil {
			return nil, fmt.Errorf("scenario %q: %w", id, err)
		}
		for _, r := range runs {
			out = append(out, o.observedRun(id, r, writing))
		}
	}
	slices.SortStableFunc(out, func(a, b ObservedRun) int { return b.Started.Compare(a.Started) })
	return out, nil
}

// GetObservedRun returns run runID of scenarioID with its files.
func (o *Orchestrator) GetObservedRun(ctx context.Context, scenarioID, runID string) (ObservedRun, []observer.FileInfo, error) {
	dir, err := o.sources.Repo().Dir(scenarioID)
	if err != nil {
		return ObservedRun{}, nil, err
	}
	writing := o.writingRun(scenarioID)
	run, files, err := observer.ReadRunFiles(ctx, dir, runID)
	return o.observedRun(scenarioID, run, writing), files, err
}

// observedRun is run as Control reports it. writing is the run its scenario wrote before
// run was read: one that ended, or was opened, meanwhile is still reported in progress,
// never as cut short by a crash.
func (o *Orchestrator) observedRun(scenario string, run observer.RunInfo, writing string) ObservedRun {
	// The directory a run lives in is what addresses it
	run.Scenario = scenario
	inProgress := run.Closed == nil && (run.ID == writing || run.ID == o.writingRun(scenario))
	return ObservedRun{RunInfo: run, InProgress: inProgress}
}

// DownloadObservedFile opens one file of a run, from its byte offset on. The caller
// closes the reader.
func (o *Orchestrator) DownloadObservedFile(ctx context.Context, scenarioID, runID, path string, offset int64) (io.ReadCloser, error) {
	dir, err := o.sources.Repo().Dir(scenarioID)
	if err != nil {
		return nil, err
	}
	return observer.OpenFile(ctx, dir, runID, path, offset)
}

// DownloadObservedRun opens run runID of scenarioID whole, as a
// gzip-compressed tar of its files; a run in progress yields a snapshot.
// The caller closes the reader.
func (o *Orchestrator) DownloadObservedRun(ctx context.Context, scenarioID, runID string) (io.ReadCloser, error) {
	dir, err := o.sources.Repo().Dir(scenarioID)
	if err != nil {
		return nil, err
	}
	return observer.ArchiveRun(ctx, dir, runID)
}

// DeleteObservedRuns deletes the runs named in refs, after checking none is
// in progress, so a refused request deletes nothing, and returns the bytes they held.
// A run already gone counts as deleted.
func (o *Orchestrator) DeleteObservedRuns(ctx context.Context, refs []ObservedRunRef) (int64, error) {
	for _, r := range refs {
		if r.RunID == o.writingRun(r.Scenario) {
			return 0, fmt.Errorf("scenario %q run %q: %w", r.Scenario, r.RunID, ErrRunInProgress)
		}
	}
	var freed int64
	for _, r := range refs {
		dir, err := o.sources.Repo().Dir(r.Scenario)
		if err != nil {
			return 0, err
		}
		n, err := observer.DeleteRun(ctx, dir, r.RunID)
		if err != nil && !errors.Is(err, observer.ErrRunNotFound) {
			return 0, fmt.Errorf("scenario %q: %w", r.Scenario, err)
		}
		freed += n
	}
	return freed, nil
}

// writingRun returns the id of the run scenario is writing now, empty for none.
func (o *Orchestrator) writingRun(scenario string) string {
	if run := o.CurrentRun(scenario); run != nil {
		return run.ID
	}
	return ""
}
