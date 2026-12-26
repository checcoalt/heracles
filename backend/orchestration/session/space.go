package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"heracles/backend/domain/deployment"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// SpaceConfig is how a session watches the disk its run is on.
type SpaceConfig struct {
	// Free returns the free space of the disk that holds dir, in bytes.
	Free func(ctx context.Context, dir string) (uint64, error)
	// Low is the free space under which the session warns, and Reserve the one under
	// which it pauses the scenario.
	Low, Reserve uint64
	// CheckInterval is the time between two checks.
	CheckInterval time.Duration
}

// spaceLevel is how near a disk is to the reserve.
type spaceLevel int

const (
	// spacePlenty calls for nothing.
	spacePlenty spaceLevel = iota
	// spaceLow is under SpaceConfig.Low.
	spaceLow
	// spaceClose is under twice the reserve.
	spaceClose
	// spaceOut is under the reserve.
	spaceOut
)

// level returns how near free bytes are to the reserve.
func (c SpaceConfig) level(free uint64) spaceLevel {
	switch {
	case free < c.Reserve:
		return spaceOut
	case free/2 < c.Reserve:
		return spaceClose
	case free < c.Low:
		return spaceLow
	default:
		return spacePlenty
	}
}

// watchSpace checks the disk of the run at once and then at every interval, until ctx
// ends: it warns each time the space reaches a level nearer to the reserve, and at the
// reserve pauses the scenario as soon as it runs, so nothing goes unrecorded. It
// returns why the scenario must stop, when it cannot be paused.
func (s *Session) watchSpace(ctx context.Context) error {
	ticker := time.NewTicker(s.cfg.Space.CheckInterval)
	defer ticker.Stop()
	told, readable := spacePlenty, true
	for {
		free, err := s.cfg.Space.Free(ctx, s.run.Dir)
		level := s.cfg.Space.level(free)
		switch phase := s.Phase(); {
		case ctx.Err() != nil:
			return nil
		case err != nil:
			if readable {
				s.observerWarning(fmt.Sprintf("observer: the free space for the run cannot be read, so a full disk would not pause the scenario: %v", err))
			}
		case phase == PhasePaused:
			// A resume starts the warnings again
			told = spacePlenty
			if level == spaceOut {
				s.stopPausedCaptures(ctx)
			}
		default:
			if level > told && level < spaceOut {
				s.observerWarning(fmt.Sprintf("observer: the disk of the observer runs has %s free; the scenario is paused under %s", logging.FormatBytes(free), logging.FormatBytes(s.cfg.Space.Reserve)))
			} else if level > told && phase != PhaseRunning {
				s.observerWarning("observer: " + s.noSpace() + "; the scenario is paused as soon as it runs")
			}
			told = max(told, level)
			if level == spaceOut && phase == PhaseRunning {
				if err := s.pauseForSpace(ctx); err != nil {
					return err
				}
			}
		}
		readable = err == nil
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// noSpace says that the disk of the run is under the reserve.
func (s *Session) noSpace() string {
	return fmt.Sprintf("the disk of the observer runs has less than %s free, the space kept for closing the run", logging.FormatBytes(s.cfg.Space.Reserve))
}

// pauseForSpace pauses the scenario because its run's disk is under the reserve. It
// fails when some node may still run: with the reserve left the run can end whole,
// while going on would lose records without end.
func (s *Session) pauseForSpace(ctx context.Context) error {
	reason := s.noSpace()
	err := s.pause(ctx, reason)
	if err == nil {
		s.Emit(slog.LevelWarn, reason+": free some, then resume the scenario, or stop it")
		return nil
	}
	if errors.Is(err, ErrWrongPhase) || ctx.Err() != nil {
		// Paused or stopped by someone else meanwhile
		return nil
	}
	err = fmt.Errorf("stopped because %s, and it could not be paused: %w", reason, err)
	s.warnObserver(s.run.Note(ctx, err.Error()))
	return err
}

// stopPausedCaptures is stopCaptures for a scenario that was paused before its disk went
// under the reserve, if it still is.
func (s *Session) stopPausedCaptures(ctx context.Context) {
	s.ops.Lock()
	defer s.ops.Unlock()
	if s.Phase() == PhasePaused {
		s.stopCaptures(ctx)
	}
}

// stopCaptures ends every capture of a paused scenario on a disk under the reserve, until
// the resume: the network of the nodes stays up while they are frozen, so a real device
// on it would go on filling the disk. The caller holds ops.
func (s *Session) stopCaptures(ctx context.Context) {
	if s.captures == nil || s.uncaptured {
		return
	}
	s.uncaptured = true
	s.captures.Stop()
	if slices.ContainsFunc(s.cfg.Scenario.Nodes, schema.Node.HoldsHostHardware) {
		s.warnInRun(ctx, "nothing is captured until the scenario is resumed: what the real devices send meanwhile is missing")
	}
}

// resumeCaptures starts again the captures stopCaptures ended, if it did, before the
// nodes send. The caller holds ops.
func (s *Session) resumeCaptures(ctx context.Context, mgr *deployment.Manager) {
	if !s.uncaptured {
		return
	}
	s.uncaptured = false
	netnsByNode, faults := s.runningNodes(ctx, mgr)
	for _, f := range faults {
		s.observerFailure(ctx, fmt.Sprintf("some links are not captured after the pause: %v", f.Err))
	}
	for _, l := range s.ethernetMgr.Links() {
		a, b := netnsByNode[l.Current.A.Node], netnsByNode[l.Current.B.Node]
		// A link with a node down has no cable
		if a != "" && b != "" {
			s.captureLink(ctx, l.Current, netnsByNode)
		}
	}
}

// checkSpace refuses with ErrNoSpace to go on recording while the disk of the run is
// under the reserve. It allows a session with no run, and a disk it cannot read, which
// watchSpace tells.
func (s *Session) checkSpace(ctx context.Context) error {
	if s.run == nil {
		return nil
	}
	free, err := s.cfg.Space.Free(ctx, s.run.Dir)
	if err != nil || s.cfg.Space.level(free) < spaceOut {
		return nil //nolint:nilerr // watchSpace tells a disk that cannot be read
	}
	return fmt.Errorf("scenario %q: %w: %s", s.cfg.ID, ErrNoSpace, s.noSpace())
}
