package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"heracles/backend/domain/deployment"
	"heracles/backend/domain/deployment/qmp"
	"heracles/backend/schema"
)

const (
	// vmMonitorWait bounds how long a QMP operation retries a vm whose
	// monitor socket is not up yet: QEMU creates it a few seconds after
	// the container starts.
	vmMonitorWait = 30 * time.Second
	// vmMonitorFirstRetry and vmMonitorMaxRetry are the first and the
	// longest pause between two attempts; each pause doubles the last.
	vmMonitorFirstRetry = 50 * time.Millisecond
	vmMonitorMaxRetry   = time.Second
	// qmpGreetingWait bounds the wait for QEMU's greeting on a bridge that
	// connected: QEMU serves one monitor client at a time, and queues the
	// others without a word.
	qmpGreetingWait = 10 * time.Second
	// qmpCallBound bounds one QMP call, its waits included: a savevm or
	// loadvm of a large guest takes minutes. It matches the SDK's
	// lifecycle timeout.
	qmpCallBound = 10 * time.Minute
)

// Logs streams node's container log, following it when follow is set,
// starting tail lines from its end.
func (s *Session) Logs(ctx context.Context, node string, follow bool, tail int) (io.ReadCloser, error) {
	id, err := s.containerID(node)
	if err != nil {
		return nil, err
	}
	rc, err := s.cfg.Deployer.Logs(ctx, id, follow, tail)
	if err != nil {
		return nil, s.nodeErr(node, err)
	}
	return rc, nil
}

// Shell opens an interactive session into node's container: a bridge onto
// the guest's serial console for a vm node that serves it, a shell for any
// other.
func (s *Session) Shell(ctx context.Context, node string) (ShellSession, error) {
	id, err := s.containerID(node)
	if err != nil {
		return nil, err
	}
	if s.isVM(node) {
		served, err := deployment.ConsoleServed(ctx, s.cfg.Deployer, id)
		if err != nil {
			return nil, s.nodeErr(node, err)
		}
		if served {
			return s.openBridge(ctx, node, id, deployment.ConsoleBridge)
		}
	}
	shell, err := deployment.FindShell(ctx, s.cfg.Deployer, id)
	if err != nil {
		return nil, s.nodeErr(node, err)
	}
	sess, err := s.cfg.Deployer.OpenShell(ctx, id, []string{shell})
	if err != nil {
		return nil, s.nodeErr(node, err)
	}
	return sess, nil
}

// Display opens an interactive bridge onto node's guest framebuffer (QEMU's
// VNC server); ErrNotAVMNode answers a node that is not a vm.
func (s *Session) Display(ctx context.Context, node string) (ShellSession, error) {
	id, err := s.vmContainerID(node)
	if err != nil {
		return nil, err
	}
	return s.openBridge(ctx, node, id, deployment.DisplayBridge)
}

// isVM reports whether node is a vm.
func (s *Session) isVM(node string) bool {
	n, _ := schema.FindNode(s.cfg.Scenario.Nodes, node)
	return n.Runtime == schema.RuntimeVM
}

// vmContainerID returns the container of a vm node; ErrNotAVMNode answers any
// other.
func (s *Session) vmContainerID(node string) (string, error) {
	id, err := s.containerID(node)
	if err == nil && !s.isVM(node) {
		err = s.nodeErr(node, ErrNotAVMNode)
	}
	return id, err
}

// openBridge opens bridge in node's container id, without a TTY, so its
// process exits when the session closes.
func (s *Session) openBridge(ctx context.Context, node, id string, bridge deployment.Bridge) (ShellSession, error) {
	sess, err := s.cfg.Deployer.OpenBridge(ctx, id, bridge.User, bridge.Argv)
	if err != nil {
		return nil, s.nodeErr(node, err)
	}
	return sess, nil
}

// Snapshot asks node's vm guest, through QMP, to save a checkpoint named
// name (savevm). It covers only that guest, and only what QEMU can save of
// its disks and devices.
func (s *Session) Snapshot(ctx context.Context, node, name string) error {
	return s.withQMP(ctx, node, func(ctx context.Context, c *qmp.Client) error { return c.Snapshot(ctx, name) })
}

// RestoreSnapshot loads into node's vm guest the checkpoint named name that
// Snapshot saved (loadvm).
func (s *Session) RestoreSnapshot(ctx context.Context, node, name string) error {
	return s.withQMP(ctx, node, func(ctx context.Context, c *qmp.Client) error { return c.Restore(ctx, name) })
}

// SnapshotInfo aliases qmp.SnapshotInfo: one snapshot of a vm guest.
type SnapshotInfo = qmp.SnapshotInfo

// ListSnapshots lists node's vm guest snapshots, newest first, as QEMU
// reports them (query-block).
func (s *Session) ListSnapshots(ctx context.Context, node string) ([]SnapshotInfo, error) {
	var out []SnapshotInfo
	err := s.withQMP(ctx, node, func(ctx context.Context, c *qmp.Client) error {
		var err error
		out, err = c.Snapshots(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// withQMP opens a QMP client onto node's vm guest and runs command with it;
// ErrNotAVMNode answers a node that is not a vm, and ErrVMNotReady one
// whose monitor stays down past s.vmMonitorTimeout. Calls on one node take
// turns, since QEMU serves one monitor client at a time, and each is
// bounded by s.qmpCallLimit. The client has no deadline of its own, so the
// exec stream is closed when ctx ends, or the scenario stops, which
// unblocks it.
func (s *Session) withQMP(ctx context.Context, node string, command func(context.Context, *qmp.Client) error) error {
	ctx, cancel := s.opContext(ctx)
	defer cancel()
	limit := fmt.Errorf("%w: the vm's monitor did not answer within %v", context.DeadlineExceeded, s.qmpCallLimit)
	ctx, cancelLimit := context.WithTimeoutCause(ctx, s.qmpCallLimit, limit)
	defer cancelLimit()
	id, err := s.vmContainerID(node)
	if err != nil {
		return err
	}
	release, err := s.qmpTurn(ctx, node)
	if err != nil {
		return s.nodeErr(node, err)
	}
	defer release()
	if err := s.retryQMP(ctx, id, deployment.QMPBridge, command); err != nil {
		return s.nodeErr(node, err)
	}
	return nil
}

// qmpTurn waits, within ctx, until no other QMP call runs on node, and
// returns the function that ends this call's turn.
func (s *Session) qmpTurn(ctx context.Context, node string) (func(), error) {
	s.qmpMu.Lock()
	if s.qmpTurns == nil {
		s.qmpTurns = make(map[string]chan struct{})
	}
	turn, ok := s.qmpTurns[node]
	if !ok {
		turn = make(chan struct{}, 1)
		s.qmpTurns[node] = turn
	}
	s.qmpMu.Unlock()
	select {
	case turn <- struct{}{}:
		return func() { <-turn }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for another call on the vm's monitor: %w", context.Cause(ctx))
	}
}

// retryQMP runs one QMP exchange after another while the bridge reports a
// monitor still starting (monitorStarting), with a doubling pause, until
// s.vmMonitorTimeout or ctx ends. Any other failure returns at once.
func (s *Session) retryQMP(ctx context.Context, id string, bridge deployment.Bridge, command func(context.Context, *qmp.Client) error) error {
	deadline := time.Now().Add(s.vmMonitorTimeout)
	pause := vmMonitorFirstRetry
	for {
		err := s.runQMP(ctx, id, bridge, command)
		if !monitorStarting(err) || ctx.Err() != nil {
			return withContextCause(ctx, err)
		}
		if time.Now().Add(pause).After(deadline) {
			return fmt.Errorf("%w: %w", ErrVMNotReady, err)
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return withContextCause(ctx, err)
		case <-timer.C:
		}
		pause = min(2*pause, vmMonitorMaxRetry)
	}
}

// monitorStarting reports whether err is socat's complaint that QEMU's QMP
// socket does not exist yet or is not listening yet, the two refusals of a
// vm still starting. Any other line (a permission refusal, an empty stream)
// is permanent.
func monitorStarting(err error) bool {
	var greetErr *qmp.GreetingError
	if !errors.As(err, &greetErr) {
		return false
	}
	return strings.Contains(greetErr.Line, "No such file or directory") ||
		strings.Contains(greetErr.Line, "Connection refused")
}

// runQMP opens one exec stream running bridge in container id, negotiates
// QMP over it and runs command, closing the stream on return or as soon as
// ctx ends.
func (s *Session) runQMP(ctx context.Context, id string, bridge deployment.Bridge, command func(context.Context, *qmp.Client) error) error {
	stream, err := s.cfg.Deployer.OpenBridge(ctx, id, bridge.User, bridge.Argv)
	if err != nil {
		return err
	}
	defer func() { _ = stream.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = stream.Close() })
	defer stop()

	// A bridge that connected but hears no greeting waits behind another client
	client := qmp.New(stream)
	held := time.AfterFunc(s.qmpGreetingTimeout, func() { _ = stream.Close() })
	err = client.Negotiate(ctx)
	if !held.Stop() && ctx.Err() == nil {
		return fmt.Errorf("%w: no greeting within %v", ErrVMMonitorBusy, s.qmpGreetingTimeout)
	}
	if err != nil {
		return err
	}
	return command(ctx, client)
}

// withContextCause names ctx's cause as the cause of err when ctx has ended,
// since the stream it closed is what made err; nil stays nil.
func withContextCause(ctx context.Context, err error) error {
	if ctx.Err() != nil && err != nil {
		return fmt.Errorf("%w (%w)", context.Cause(ctx), err)
	}
	return err
}
