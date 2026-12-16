package orchestration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"time"

	"heracles/backend/orchestration/observer"
)

var (
	// ErrRunInProgress refuses deleting the run a running scenario is still
	// writing.
	ErrRunInProgress = errors.New("observer run in progress")
	// ErrNothingToDelete refuses a delete that names no run and no age.
	ErrNothingToDelete = errors.New("no observer runs selected: name runs or give an age")
)

// ObservedRun is one observer run as Control reports it: what its run.json
// and the disk say, plus whether the scenario is still writing it.
type ObservedRun struct {
	observer.RunInfo
	// InProgress marks the run a running scenario is still writing. A run
	// with no closing that is not in progress was cut short by a crash.
	InProgress bool
}

// ObservedConditioning aliases observer.LinkConditioning: one direction of
// a link as a run recorded it.
type ObservedConditioning = observer.LinkConditioning

// ObservedFile aliases observer.FileInfo: one regular file of a run.
type ObservedFile = observer.FileInfo

// ObservedRunRef names one run of one scenario.
type ObservedRunRef struct {
	Scenario string
	RunID    string
}

// ListObservedRuns lists the runs of scenarioID, or of every scenario when
// it is empty, newest first.
func (o *Orchestrator) ListObservedRuns(ctx context.Context, scenarioID string) ([]ObservedRun, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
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
		runs, err := observer.ListRuns(ctx, dir)
		if err != nil {
			return nil, fmt.Errorf("scenario %q: %w", id, err)
		}
		for _, r := range runs {
			// The directory a run lives in is what addresses it
			r.Scenario = id
			out = append(out, ObservedRun{RunInfo: r, InProgress: o.inProgress(id, r.ID)})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Started.After(out[j].Started) })
	return out, nil
}

// ListObservedFiles lists every file of run runID of scenarioID.
func (o *Orchestrator) ListObservedFiles(ctx context.Context, scenarioID, runID string) ([]ObservedFile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := o.sources.Repo().Dir(scenarioID)
	if err != nil {
		return nil, err
	}
	return observer.ListFiles(ctx, dir, runID)
}

// DownloadObservedFile opens one file of a run. The reader is closed early
// if ctx ends before the caller is done with it.
func (o *Orchestrator) DownloadObservedFile(ctx context.Context, scenarioID, runID, path string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := o.sources.Repo().Dir(scenarioID)
	if err != nil {
		return nil, err
	}
	rc, err := observer.OpenFile(ctx, dir, runID, path)
	if err != nil {
		return nil, err
	}
	return closeOnDone(ctx, rc), nil
}

// DownloadObservedRun opens run runID of scenarioID whole, as a
// gzip-compressed tar of its files; a run in progress yields a snapshot.
// The reader is closed early if ctx ends before the caller is done with it.
func (o *Orchestrator) DownloadObservedRun(ctx context.Context, scenarioID, runID string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := o.sources.Repo().Dir(scenarioID)
	if err != nil {
		return nil, err
	}
	rc, err := observer.ArchiveRun(ctx, dir, runID)
	if err != nil {
		return nil, err
	}
	return closeOnDone(ctx, rc), nil
}

// DeleteObservedRuns deletes the runs named in refs, after checking none is
// in progress, so a refused request deletes nothing; with no refs, every run
// not in progress that started before olderThan. It returns the runs deleted
// and the bytes they held.
func (o *Orchestrator) DeleteObservedRuns(ctx context.Context, refs []ObservedRunRef, olderThan time.Time) ([]ObservedRunRef, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	// Pick the runs: the named ones, or the old enough ones
	switch {
	case len(refs) > 0:
		for _, r := range refs {
			if o.inProgress(r.Scenario, r.RunID) {
				return nil, 0, fmt.Errorf("scenario %q run %q: %w", r.Scenario, r.RunID, ErrRunInProgress)
			}
		}
	case !olderThan.IsZero():
		runs, err := o.ListObservedRuns(ctx, "")
		if err != nil {
			return nil, 0, err
		}
		for _, r := range runs {
			if !r.InProgress && r.Started.Before(olderThan) {
				refs = append(refs, ObservedRunRef{Scenario: r.Scenario, RunID: r.ID})
			}
		}
	default:
		return nil, 0, ErrNothingToDelete
	}

	var deleted []ObservedRunRef
	var freed int64
	for _, r := range refs {
		dir, err := o.sources.Repo().Dir(r.Scenario)
		if err != nil {
			return deleted, freed, err
		}
		n, err := observer.DeleteRun(ctx, dir, r.RunID)
		if err != nil {
			return deleted, freed, fmt.Errorf("scenario %q: %w", r.Scenario, err)
		}
		deleted = append(deleted, r)
		freed += n
	}
	return deleted, freed, nil
}

// inProgress reports whether runID is the run scenario is writing now.
func (o *Orchestrator) inProgress(scenario, runID string) bool {
	run, ok := o.runs.Get(scenario)
	return ok && run.ID == runID
}
