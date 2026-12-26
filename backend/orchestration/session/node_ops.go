package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"heracles/backend/domain/deployment"
	"heracles/backend/domain/medium"
	"heracles/backend/logging"
	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// opContext bounds an operation by ctx and by the session's run, so a
// teardown cancels the operation it would otherwise wait for; it carries the
// session's logger.
func (s *Session) opContext(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(logging.IntoContext(ctx, s.cfg.Logger))
	s.mu.Lock()
	run := s.watchCtx
	s.mu.Unlock()
	if run == nil {
		return ctx, cancel
	}
	stop := context.AfterFunc(run, cancel)
	return ctx, func() { stop(); cancel() }
}

// changeContext is opContext for an operation that changes the running scenario, which
// the client that asked for it does not wait for: once begun, only the session's
// teardown cancels it, so no node is left half wired.
func (s *Session) changeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return s.opContext(context.WithoutCancel(ctx))
}

// takeTurn takes the operation lock for the client's ctx and returns its release. It
// refuses a client that left while waiting for the lock.
func (s *Session) takeTurn(ctx context.Context) (func(), error) {
	s.ops.Lock()
	if err := ctx.Err(); err != nil {
		s.ops.Unlock()
		return nil, fmt.Errorf("scenario %q: %w", s.cfg.ID, err)
	}
	return s.ops.Unlock, nil
}

// begin starts an operation that changes the scenario, which must be in phase want: it
// takes the operation lock and returns the context to work with (changeContext), the
// deployment manager and what ends the operation.
func (s *Session) begin(ctx context.Context, want Phase) (context.Context, *deployment.Manager, func(), error) {
	release, err := s.takeTurn(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	s.mu.Lock()
	ph, mgr := s.ph, s.mgr
	s.mu.Unlock()
	if ph != want {
		release()
		return nil, nil, nil, fmt.Errorf("scenario %q: it is %s, not %s: %w", s.cfg.ID, ph, want, ErrWrongPhase)
	}
	ctx, cancel := s.changeContext(ctx)
	return ctx, mgr, func() { cancel(); release() }, nil
}

// containerID returns node's container id: ErrNotRunning before the deploy,
// ErrNodeNotFound for a node the scenario lacks, and ErrNodeNotRunning for one
// without a container.
func (s *Session) containerID(node string) (string, error) {
	mgr := s.deployed()
	if mgr == nil {
		return "", fmt.Errorf("scenario %q: %w", s.cfg.ID, ErrNotRunning)
	}
	if _, ok := schema.FindNode(s.cfg.Scenario.Nodes, node); !ok {
		return "", s.nodeErr(node, ErrNodeNotFound)
	}
	id, ok := mgr.ContainerID(node)
	if !ok {
		return "", s.nodeErr(node, ErrNodeNotRunning)
	}
	return id, nil
}

// containerErr is nodeErr for err, what the Deployer answered about node's
// container: one that is stopped, frozen or gone, so that the daemon has nothing to
// run a command in or to read from, is ErrNodeNotRunning.
func (s *Session) containerErr(node string, err error) error {
	if deployment.ContainerGone(err) || deployment.DaemonRefused(err) {
		// Not wrapped: the refusal is the node's state, not Docker's failure
		err = fmt.Errorf("%w (%v)", ErrNodeNotRunning, err) //nolint:errorlint // see above
	}
	return s.nodeErr(node, err)
}

// nodeErr wraps err with the scenario and node it concerns.
func (s *Session) nodeErr(node string, err error) error {
	return fmt.Errorf("scenario %q node %q: %w", s.cfg.ID, node, err)
}

// StopNode stops node's container and takes the node off every medium; its neighbours
// keep their interfaces, without a cable.
func (s *Session) StopNode(ctx context.Context, node string) error {
	return s.onNode(ctx, node, observer.ActionStop, s.stopNode)
}

// RestartNode starts node's container again, stopping it first if it runs, with the
// files it wrote, and puts the node back on its media; it waits for a vm's guest, whose
// disk starts again from its image. An OpenPLC runtime starts its last program by
// itself.
func (s *Session) RestartNode(ctx context.Context, node string) error {
	return s.onNode(ctx, node, observer.ActionStart, func(ctx context.Context, mgr *deployment.Manager, target schema.Node) error {
		id, ok := mgr.ContainerID(node)
		if !ok {
			return ErrNoContainer
		}
		if err := s.stopNode(ctx, mgr, target); err != nil {
			return err
		}
		lost, err := mgr.Restart(ctx, node, id, s.cfg.Scenario.Nodes)
		s.followLog(node, id)
		if err := errors.Join(err, s.faultsOf(ctx, node, lost)); err != nil {
			return err
		}
		return s.nodeStarted(ctx, mgr, target, id)
	})
}

// ResetNode starts node again from its image, in a new container made as the deploy made
// the first: with its copied files as the scenario has them, and without what the node
// wrote; the run keeps the observed files of the old one. It then waits for a vm's
// guest, or loads and starts an OpenPLC node's program.
func (s *Session) ResetNode(ctx context.Context, node string) error {
	return s.onNode(ctx, node, observer.ActionReset, func(ctx context.Context, mgr *deployment.Manager, target schema.Node) error {
		if err := s.stopNode(ctx, mgr, target); err != nil {
			return err
		}
		s.keepNode(ctx, mgr, target)
		// The new container reads its files from the snapshot again
		s.noteSourceChanges(ctx, "resetting "+node)
		sc, nodes := s.cfg.Scenario, []schema.Node{target}
		id, lost, err := mgr.Reset(ctx, target, sc.Nodes, sc.Links, sc.Buses, s.layout(nodes))
		s.followLog(node, id)
		if err := errors.Join(err, s.faultsOf(ctx, node, lost)); err != nil {
			return err
		}
		if err := s.nodeStarted(ctx, mgr, target, id); err != nil {
			return err
		}
		return mgr.ProvisionOpenPLCNodes(ctx, nodes, s.cfg.SrcDir, s.cfg.ReadyTimeout, s.cfg.ReadyInterval, s.progress)
	})
}

// onNode runs do, the operator's action on node, on the running scenario, records it in
// the run and tells how it ended. It refuses an unknown node and one that holds host
// hardware.
func (s *Session) onNode(ctx context.Context, node, action string, do func(context.Context, *deployment.Manager, schema.Node) error) error {
	ctx, mgr, end, err := s.begin(ctx, PhaseRunning)
	if err != nil {
		return err
	}
	defer end()
	target, ok := schema.FindNode(s.cfg.Scenario.Nodes, node)
	if !ok {
		return s.nodeErr(node, ErrNodeNotFound)
	}
	if target.HoldsHostHardware() {
		return s.nodeErr(node, ErrHardwareNode)
	}

	what := fmt.Sprintf("%s node %q", action, node)
	s.progress(what)
	if s.run != nil {
		s.warnObserver(s.run.StartNodeAction(ctx, node, action, time.Now()))
	}
	err = DockerError(do(ctx, mgr, target))
	if s.run != nil {
		s.warnObserver(s.run.EndNodeAction(ctx, time.Now(), err))
	}
	if err != nil {
		return s.tellFailure(ctx, what, err)
	}
	s.progress(what + ": done")
	return nil
}

// tellFailure tells that the operation what failed because of err, unless the scenario's stop
// cut it short, and returns err with its scenario.
func (s *Session) tellFailure(ctx context.Context, what string, err error) error {
	if ctx.Err() == nil {
		s.Emit(slog.LevelError, fmt.Sprintf("%s: %v", what, err))
	}
	return fmt.Errorf("scenario %q: %s: %w", s.cfg.ID, what, err)
}

// stopNode stops target's container, then takes the node off every medium. A container
// that runs on stays as it is, wired and watched; one that is down is stopped, whatever
// Docker answered.
func (s *Session) stopNode(ctx context.Context, mgr *deployment.Manager, target schema.Node) error {
	node := target.Name
	s.quietExit(node)
	if err := mgr.Stop(ctx, node); err != nil {
		running, lookupErr := mgr.RunningNamespaces(ctx, []string{node})
		if id, ok := mgr.ContainerID(node); ok && (lookupErr != nil || running[node] != "") {
			s.watchExit(node, id)
			return err
		}
	}
	return s.detachNode(ctx, mgr, node)
}

// nodeStarted watches target's container id, just started, puts the node on its media and
// waits for a vm's guest.
func (s *Session) nodeStarted(ctx context.Context, mgr *deployment.Manager, target schema.Node, id string) error {
	s.watchExit(target.Name, id)
	if err := s.faultsOf(ctx, target.Name, s.attachNodes(ctx, mgr)); err != nil {
		return err
	}
	return mgr.WaitVMsReady(ctx, []schema.Node{target}, s.cfg.ReadyTimeout, s.cfg.ReadyInterval, s.progress)
}

// attachNodes puts the nodes that run on every medium they are not on yet, and captures
// the traffic of each cable it plugs in. A node that does not run stays off, its
// neighbours' interfaces without a cable. Every medium and every node is tried.
func (s *Session) attachNodes(ctx context.Context, mgr *deployment.Manager) []medium.Fault {
	netnsByNode, faults := s.runningNodes(ctx, mgr)
	for _, m := range s.media {
		cabled, missed := m.Attach(ctx, netnsByNode, s.progress)
		s.recapture(ctx, cabled, netnsByNode)
		faults = append(faults, named("attach "+m.Name, missed)...)
	}
	return faults
}

// detachNode takes node, whose container does not run, off every medium: its cables are
// pulled out of its neighbours, which keep their interfaces, its radios go silent and
// its buses go on between the other members. It is best-effort and returns what kept
// node on a medium.
func (s *Session) detachNode(ctx context.Context, mgr *deployment.Manager, node string) error {
	if s.captures != nil {
		s.captures.StopLinks(s.ethernetMgr.NodeLinks(node))
	}
	netnsByNode, faults := s.runningNodes(ctx, mgr)
	delete(netnsByNode, node)
	for _, m := range s.media {
		faults = append(faults, named("detach "+m.Name, m.DetachNode(ctx, node, netnsByNode))...)
	}
	return s.faultsOf(ctx, node, faults)
}

// named returns faults with what before their errors.
func named(what string, faults []medium.Fault) []medium.Fault {
	for i := range faults {
		faults[i].Err = fmt.Errorf("%s: %w", what, faults[i].Err)
	}
	return faults
}

// faultsOf returns the errors of the faults that concern node, joined; those of the
// other nodes are warnings, noted in the run, since an operation on node is not about
// them.
func (s *Session) faultsOf(ctx context.Context, node string, faults []medium.Fault) error {
	var own []error
	for _, f := range faults {
		if slices.Contains(f.Nodes, node) {
			own = append(own, f.Err)
		} else if ctx.Err() == nil {
			s.warnInRun(ctx, f.Err.Error())
		}
	}
	return errors.Join(own...)
}

// runningNodes returns the network namespace of every node that runs, and a fault for each
// whose state could not be read: its own and of the nodes cabled to it, which cannot get
// their cable.
func (s *Session) runningNodes(ctx context.Context, mgr *deployment.Manager) (map[string]string, []medium.Fault) {
	netnsByNode := make(map[string]string)
	var faults []medium.Fault
	for _, n := range s.cfg.Scenario.Nodes {
		running, err := mgr.RunningNamespaces(ctx, []string{n.Name})
		if err != nil {
			fault := medium.Fault{Nodes: []string{n.Name}, Err: err}
			for _, l := range s.ethernetMgr.NodeLinks(n.Name) {
				if l.Kind() == schema.LinkKindEthernet {
					fault.Nodes = append(fault.Nodes, l.A.Node, l.B.Node)
				}
			}
			faults = append(faults, fault)
		}
		maps.Copy(netnsByNode, running)
	}
	return netnsByNode, faults
}

// Pause freezes every node of a running scenario in place, all at once. The containers
// keep their namespaces, so links, radios, CAN interfaces, lent ports and captures stay
// as they are; their exit watches and log streams stay open. When a node cannot be
// frozen the others are thawed and the scenario runs on; it is paused only when a node
// stays frozen. The run records the interval, and why a pause was undone.
func (s *Session) Pause(ctx context.Context) error {
	return s.pause(ctx, "")
}

// pause is Pause for reason, empty for a pause that was asked for. The reason is in the
// status and in the run; a pause that has one, for space, also ends the captures.
func (s *Session) pause(ctx context.Context, reason string) error {
	ctx, mgr, end, err := s.begin(ctx, PhaseRunning)
	if err != nil {
		return err
	}
	defer end()
	s.mu.Lock()
	s.pauseReason = reason
	s.mu.Unlock()
	s.progress("freezing the nodes")
	if s.run != nil {
		s.warnObserver(s.run.StartPause(ctx, time.Now(), reason))
	}
	frozen, err := mgr.PauseAll(ctx)
	if err == nil {
		if reason != "" {
			s.stopCaptures(ctx)
		}
		s.transition(PhasePaused, slog.LevelInfo, "paused")
		return nil
	}
	err = DockerError(err)
	if ctx.Err() != nil {
		return s.tellFailure(ctx, "pause", err)
	}
	// With no node frozen, what a thaw says is the failure of the pause again
	if thawErr := mgr.ResumeAll(ctx); thawErr != nil && frozen {
		s.setPhase(PhasePaused)
		return s.tellFailure(ctx, "pause", errors.Join(err, fmt.Errorf("the scenario stays paused: %w", thawErr)))
	}
	if s.run != nil {
		s.warnObserver(s.run.EndPause(ctx, time.Now(), err))
	}
	return s.tellFailure(ctx, "pause", err)
}

// Resume thaws every node of a paused scenario, all at once. When one cannot be thawed
// the scenario stays paused, and can be resumed again. A recorded scenario whose disk has
// no space for the run stays paused too (ErrNoSpace).
func (s *Session) Resume(ctx context.Context) error {
	ctx, mgr, end, err := s.begin(ctx, PhasePaused)
	if err != nil {
		return err
	}
	defer end()
	if err := s.checkSpace(ctx); err != nil {
		return err
	}
	s.progress("thawing the nodes")
	s.resumeCaptures(ctx, mgr)
	if err := mgr.ResumeAll(ctx); err != nil {
		return s.tellFailure(ctx, "resume", DockerError(fmt.Errorf("the scenario stays paused: %w", err)))
	}
	if s.run != nil {
		s.warnObserver(s.run.EndPause(ctx, time.Now(), nil))
	}
	s.transition(PhaseRunning, slog.LevelInfo, "running")
	return nil
}
