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

// startSampling starts recording the twin's signal values into the observer run; a
// no-op for a session with no run or a scenario with no signals.
func (s *Session) startSampling() {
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

// recapture starts the captures of links after they were wired or their conditioning
// changed, which moves an endpoint's transmissions onto its tap or back;
// netnsByNode holds the namespaces of the links' nodes now. The stream of an endpoint
// already captured continues. Captures that wait for a resume stay stopped.
func (s *Session) recapture(ctx context.Context, links []schema.Link, netnsByNode map[string]string) {
	if s.captures != nil && !s.uncaptured {
		s.captures.Start(ctx, capture.Targets(links, netnsByNode))
	}
}

// followLog follows node's log from containerID into the observer run; a
// no-op for a session with no run or a node with no container.
func (s *Session) followLog(node, containerID string) {
	if s.logs != nil && containerID != "" {
		s.logs.Follow(node, containerID)
	}
}

// collectEvidence copies the final state of every node's files into the run, within the
// evidence timeout, so a wedged copy cannot hold the teardown that removes the
// containers.
func (s *Session) collectEvidence(ctx context.Context, mgr *deployment.Manager) {
	ctx, cancel := context.WithTimeout(ctx, s.cfg.EvidenceTimeout)
	defer cancel()
	for _, n := range s.cfg.Scenario.Nodes {
		s.collectNode(ctx, mgr, n, observer.FilesDir(n.Name))
	}
}

// keepNode copies into the run the last lines and the files of the stopped container
// that a reset of node is about to remove, within the evidence timeout.
func (s *Session) keepNode(ctx context.Context, mgr *deployment.Manager, node schema.Node) {
	if s.run == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, s.cfg.EvidenceTimeout)
	defer cancel()
	if s.logs != nil && !s.logs.Drain(ctx, node.Name) {
		s.observerFailure(ctx, fmt.Sprintf("log of %s cut at its reset: its container did not end it within %s", node.Name, s.cfg.EvidenceTimeout))
	}
	s.collectNode(ctx, mgr, node, s.run.ResetDir(node.Name))
}

// collectNode copies, out of n's container and into the run's directory dir, the files
// copied into it, as they are now, and an actor's workspace. A path that cannot be
// copied is a warning and a note in run.json, never an error.
func (s *Session) collectNode(ctx context.Context, mgr *deployment.Manager, n schema.Node, dir string) {
	id, ok := mgr.ContainerID(n.Name)
	if s.run == nil || !ok {
		return
	}
	for _, p := range observedPaths(n, s.cfg.ActorWorkspace) {
		if err := s.collectPath(ctx, dir, id, p); err != nil {
			s.observerFailure(ctx, fmt.Sprintf("%s:%s not copied: %v", n.Name, p, err))
		}
	}
}

// collectPath copies one path out of container id into the run's directory dir.
func (s *Session) collectPath(ctx context.Context, dir, id, p string) error {
	rc, err := s.cfg.Deployer.CopyFrom(ctx, id, p)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	return s.run.CollectFiles(ctx, dir, p, rc)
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

// tellRun is observerFailure for the observer's collectors, which work on their own.
func (s *Session) tellRun(msg string) {
	s.observerFailure(logging.IntoContext(context.Background(), s.cfg.Logger), msg)
}

// observerFailure reports something the observer could not collect, as a
// warning and as a note in run.json.
func (s *Session) observerFailure(ctx context.Context, msg string) {
	s.observerWarning("observer: " + msg)
	if s.run != nil {
		s.warnObserver(s.run.Note(ctx, msg))
	}
}

// warnInRun reports a fault of the scenario that makes its records differ from what the
// scenario declares, as a warning and, with its time, as a note in run.json.
func (s *Session) warnInRun(ctx context.Context, msg string) {
	s.Emit(slog.LevelWarn, msg)
	if s.run != nil {
		s.warnObserver(s.run.Note(ctx, time.Now().UTC().Format(time.RFC3339Nano)+" "+msg))
	}
}

// warnObserver reports err, a write into the run that failed, if it did.
func (s *Session) warnObserver(err error) {
	if err != nil {
		s.observerWarning(err.Error())
	}
}

// observerWarning reports an observer problem on the event stream: a
// warning, since observation never stops the scenario.
func (s *Session) observerWarning(msg string) {
	s.Emit(slog.LevelWarn, msg)
}
