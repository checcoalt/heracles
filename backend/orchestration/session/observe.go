package session

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"heracles/backend/domain/capture"
	"heracles/backend/domain/deployment"
	"heracles/backend/domain/medium/signalloop"
	"heracles/backend/logging"
	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// startObserving starts recording into the session's observer run once the
// links are wired: the traffic of every wired link in links (netnsByNode
// locates each endpoint) and, for a scenario with signals, the twin's signal
// values. A no-op for a session with no run. ctx carries the logger.
func (s *Session) startObserving(ctx context.Context, links []schema.Link, netnsByNode map[string]string) {
	if s.captures != nil {
		s.captures.Start(ctx, capture.Targets(links, netnsByNode))
	}
	if s.run != nil && len(s.cfg.Scenario.Signals) > 0 {
		sampler := s.run.StartSignalSampler(s.cfg.SignalSampleInterval, sampleClock, s.sampleSignals, s.tellRun)
		s.mu.Lock()
		s.signals = sampler
		s.mu.Unlock()
	}
}

// stopObserving ends every capture and the signal sampler; a no-op for what
// was never started.
func (s *Session) stopObserving() {
	if s.captures != nil {
		s.captures.Stop()
	}
	s.mu.Lock()
	sampler := s.signals
	s.signals = nil
	s.mu.Unlock()
	if sampler != nil {
		sampler.Stop()
	}
}

// sampleClock reads a sample's time on the wall clock and on
// CLOCK_MONOTONIC, the clock of the start instant.
func sampleClock() (time.Time, time.Duration, error) {
	monotonic, err := signalloop.MonotonicNow()
	return time.Now(), monotonic, err
}

// sampleSignals reads every declared signal from the medium, keyed by id; a
// signal the medium does not hold yet is left out of the tick. A paused scenario,
// whose signals stand still, gives nil.
func (s *Session) sampleSignals() map[string]observer.SignalSample {
	if s.Phase() == PhasePaused {
		return nil
	}
	out := make(map[string]observer.SignalSample, len(s.cfg.Scenario.Signals))
	for _, sig := range s.cfg.Scenario.Signals {
		if value, seq, ok := s.sigMgr.Read(sig.ID); ok {
			out[sig.ID] = observer.SignalSample{Value: value, Seq: seq}
		}
	}
	return out
}

// recapture starts the captures of links again after they were rewired or
// their conditioning changed, which moves an endpoint's transmissions onto
// its tap or back; netnsByNode holds the namespaces of the links' nodes now.
// Each endpoint's stream continues. Captures that wait for a resume stay stopped.
func (s *Session) recapture(ctx context.Context, links []schema.Link, netnsByNode map[string]string) {
	if s.captures != nil && !s.uncaptured {
		s.captures.Start(ctx, capture.Targets(links, netnsByNode))
	}
}

// followLog follows node's log from containerID into the observer run; a
// no-op for a session with no run.
func (s *Session) followLog(node, containerID string) {
	if s.logs != nil {
		s.logs.Follow(node, containerID)
	}
}

// collectEvidence copies the observed files out of mgr's containers within
// the evidence timeout, so a wedged copy cannot hold the teardown that
// removes them.
func (s *Session) collectEvidence(ctx context.Context, mgr *deployment.Manager) {
	ctx, cancel := context.WithTimeout(ctx, s.cfg.EvidenceTimeout)
	defer cancel()
	s.collectFiles(ctx, mgr)
}

// collectFiles copies, out of every node's container and into the run, the
// final state of its copied files and, for an actor, its workspace. It runs
// in teardown while the containers still exist. A path that cannot be
// copied is a warning and a note in run.json, never a teardown error.
func (s *Session) collectFiles(ctx context.Context, mgr *deployment.Manager) {
	if s.run == nil {
		return
	}
	for _, n := range s.cfg.Scenario.Nodes {
		id, ok := mgr.ContainerID(n.Name)
		if !ok {
			continue
		}
		for _, p := range observedPaths(n, s.cfg.ActorWorkspace) {
			if err := s.collectPath(ctx, n.Name, id, p); err != nil {
				s.observerFailure(ctx, fmt.Sprintf("%s:%s not copied: %v", n.Name, p, err))
			}
		}
	}
}

// collectPath copies one path out of container id into the run.
func (s *Session) collectPath(ctx context.Context, node, id, p string) error {
	rc, err := s.cfg.Deployer.CopyFrom(ctx, id, p)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	return s.run.CollectFiles(ctx, node, p, rc)
}

// observedPaths is what the observer copies out of node's container: the
// container path of each file copied into it and, for an actor, the workspace.
func observedPaths(n schema.Node, workspace string) []string {
	var paths []string
	for _, b := range n.Binds {
		if b.Mode == schema.BindCopy {
			paths = append(paths, b.Path)
		}
	}
	if n.Actor && workspace != "" {
		paths = append(paths, workspace)
	}
	return paths
}

// closeMedia writes out and closes the CAN recordings; a no-op for a
// session with no run.
func (s *Session) closeMedia() {
	if s.mediaRec != nil {
		s.mediaRec.Close()
	}
}

// openLog opens the followed log stream of a container, from its first line.
func (s *Session) openLog(ctx context.Context, containerID string) (io.ReadCloser, error) {
	return s.cfg.Deployer.Logs(ctx, containerID, true, 0)
}

// stopLogs ends every log follower, once the containers are gone and their
// last lines are written.
func (s *Session) stopLogs() {
	if s.logs != nil {
		s.logs.Stop()
	}
}

// runRecorder is what the deployment tells every copied and compiled file
// to: the run's seeds/ and specs/ records, or nothing for a session without
// a run.
func (s *Session) runRecorder() deployment.Recorder {
	if s.run == nil {
		return nil
	}
	return runFiles{s}
}

// runFiles records copied and compiled files into the session's run.
type runFiles struct {
	s *Session
}

// CopiedFile records one copied file; a failure is reported, never returned,
// since it must not fail the deploy.
func (r runFiles) CopiedFile(ctx context.Context, node, containerPath string, content []byte) {
	if err := r.s.run.RecordSeed(ctx, node, containerPath, content); err != nil {
		r.s.observerFailure(ctx, fmt.Sprintf("%s:%s seed not recorded: %v", node, containerPath, err))
	}
}

// SpecFile records one compiled file; a failure is reported, never
// returned, since it must not fail the deploy.
func (r runFiles) SpecFile(ctx context.Context, name string, content []byte) {
	if err := r.s.run.RecordSpec(ctx, name, content); err != nil {
		r.s.observerFailure(ctx, fmt.Sprintf("spec %s not recorded: %v", name, err))
	}
}

// SourceChanges reports the files of a session's source tree that no longer
// have the content they were deployed with (scenario.Snapshot).
type SourceChanges interface {
	Changed(ctx context.Context) ([]string, error)
}

// noteSourceChanges records, as a warning and a note in the run, the source
// files rewritten in place since the deploy; when names the moment of the
// check. Nothing changed is nothing to note.
func (s *Session) noteSourceChanges(ctx context.Context, when string) {
	if s.run == nil {
		return
	}
	changed, err := s.cfg.Sources.Changed(ctx)
	if err != nil {
		s.observerFailure(ctx, fmt.Sprintf("sources not checked %s: %v", when, err))
		return
	}
	if len(changed) > 0 {
		s.observerFailure(ctx, fmt.Sprintf("sources changed in place since the deploy, %s: %s", when, strings.Join(changed, ", ")))
	}
}

// noteInRun writes msg into run.json's notes; a no-op for a session with no
// run, and a failure is an observer warning.
func (s *Session) noteInRun(ctx context.Context, msg string) {
	if s.run == nil {
		return
	}
	if err := s.run.Note(ctx, msg); err != nil {
		s.observerWarning(err.Error())
	}
}

// tellRun is observerFailure for the observer's collectors, which work on their own.
func (s *Session) tellRun(msg string) {
	s.observerFailure(logging.IntoContext(context.Background(), s.cfg.Logger), msg)
}

// observerFailure reports something the observer could not collect, as a
// warning and as a note in run.json.
func (s *Session) observerFailure(ctx context.Context, msg string) {
	s.observerWarning("observer: " + msg)
	s.noteInRun(ctx, msg)
}

// observerWarning reports an observer problem on the event stream: a
// warning, since observation never stops the scenario.
func (s *Session) observerWarning(msg string) {
	s.Emit(slog.LevelWarn, msg)
}
