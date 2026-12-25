package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"heracles/backend/domain/deployment"
	"heracles/backend/domain/deployment/qmp"
	"heracles/backend/schema"
)

// vmMonitorRetry is the pause between two attempts on a vm's monitor that is not
// up yet.
const vmMonitorRetry = 250 * time.Millisecond

// Logs streams node's container log, following it when follow is set,
// starting tail lines from its end.
func (s *Session) Logs(ctx context.Context, node string, follow bool, tail int) (io.ReadCloser, error) {
	id, err := s.containerID(node)
	if err != nil {
		return nil, err
	}
	rc, err := s.cfg.Deployer.Logs(ctx, id, follow, tail)
	if err != nil {
		return nil, s.containerErr(node, err)
	}
	return rc, nil
}

// Shell opens an interactive session into node: the guest's serial console for a
// vm, ErrVMNotReady until it is served, and a shell in the container for any other
// node.
func (s *Session) Shell(ctx context.Context, node string) (ShellSession, error) {
	id, err := s.containerID(node)
	if err != nil {
		return nil, err
	}
	if n, _ := schema.FindNode(s.cfg.Scenario.Nodes, node); n.Runtime == schema.RuntimeVM {
		bridge, err := s.openGuest(ctx, node, id, deployment.ConsoleBridge)
		if err != nil {
			return nil, err
		}
		return console{bridge}, nil
	}
	sess, err := s.cfg.Deployer.OpenShell(ctx, id, deployment.ShellCommand)
	if err != nil {
		return nil, s.containerErr(node, err)
	}
	return sess, nil
}

// console is a bridge onto a guest's serial console, as a ShellSession.
type console struct{ io.ReadWriteCloser }

// Resize does nothing: a serial line has no size.
func (console) Resize(context.Context, uint, uint) error { return nil }

// Display opens a bridge onto node's guest framebuffer (QEMU's VNC server);
// ErrNotAVMNode answers a node that is not a vm, ErrNoDisplay a vm with a serial
// console alone, and ErrVMNotReady one that does not serve it yet.
func (s *Session) Display(ctx context.Context, node string) (io.ReadWriteCloser, error) {
	vm, id, err := s.vmContainer(node)
	if err != nil {
		return nil, err
	}
	if vm.WithDefaults().Display != schema.VMDisplayGraphical {
		return nil, s.nodeErr(node, ErrNoDisplay)
	}
	return s.openGuest(ctx, node, id, deployment.DisplayBridge)
}

// vmContainer returns the guest and the container of a vm node; ErrNotAVMNode
// answers any other.
func (s *Session) vmContainer(node string) (schema.VMSource, string, error) {
	id, err := s.containerID(node)
	if err != nil {
		return schema.VMSource{}, "", err
	}
	n, _ := schema.FindNode(s.cfg.Scenario.Nodes, node)
	if n.Runtime != schema.RuntimeVM {
		return schema.VMSource{}, "", s.nodeErr(node, ErrNotAVMNode)
	}
	return *n.VM, id, nil
}

// openGuest opens bridge in node's container id once the guest serves its socket;
// until then it is ErrVMNotReady.
func (s *Session) openGuest(ctx context.Context, node, id string, bridge deployment.Bridge) (io.ReadWriteCloser, error) {
	served, err := bridge.Reachable(ctx, s.cfg.Deployer, id)
	if err != nil {
		return nil, s.containerErr(node, err)
	}
	if !served {
		return nil, s.nodeErr(node, ErrVMNotReady)
	}
	sess, err := bridge.Open(ctx, s.cfg.Deployer, id)
	if err != nil {
		return nil, s.containerErr(node, err)
	}
	return sess, nil
}

// SnapshotInfo aliases qmp.SnapshotInfo: one snapshot of a vm guest.
type SnapshotInfo = qmp.SnapshotInfo

// Snapshot asks node's vm guest, through QMP, to save a checkpoint named
// name (savevm); ErrInvalidSnapshotName refuses a name QEMU would misread. It
// covers only that guest, and only what QEMU can save of its disks and devices.
func (s *Session) Snapshot(ctx context.Context, node, name string) error {
	if err := qmp.CheckName(name); err != nil {
		return s.nodeErr(node, err)
	}
	return s.withQMP(ctx, s.changeContext, node, func(ctx context.Context, c *qmp.Client) error { return c.Snapshot(ctx, name) })
}

// RestoreSnapshot loads into node's vm guest the checkpoint named name that
// Snapshot saved (loadvm); ErrSnapshotNotFound answers a name the guest does not
// hold, and leaves it alone. A loadvm that fails, or gives no answer within the
// limit, may leave the guest stopped, its state half loaded, so the node is then
// stopped as a whole.
func (s *Session) RestoreSnapshot(ctx context.Context, node, name string) error {
	return s.withQMP(ctx, s.changeContext, node, func(ctx context.Context, c *qmp.Client) error {
		err := c.Restore(ctx, name)
		if !errors.Is(err, qmp.ErrRestoreFailed) {
			return err
		}
		// The limit that ended the restore must not end the stop
		ctx, cancel := s.changeContext(ctx)
		defer cancel()
		return s.stopHalfRestored(ctx, node, err)
	})
}

// stopHalfRestored stops node, whose restore failed with cause, and returns cause
// with what to do next. It also stops a node linked to host hardware, which StopNode
// refuses because only a new deploy can start it again.
func (s *Session) stopHalfRestored(ctx context.Context, node string, cause error) error {
	target, _ := schema.FindNode(s.cfg.Scenario.Nodes, node)
	links := nodeLinks(s.cfg.Scenario.Links, node)
	if err := s.haltNode(ctx, s.deployed(), target, links); err != nil {
		return errors.Join(cause, err)
	}
	next := "start it again"
	if _, _, _, err := s.rebuildable(node); errors.Is(err, ErrHardwareNode) {
		next = "deploy the scenario again"
	}
	return fmt.Errorf("%w; the node is stopped; %s", cause, next)
}

// ListSnapshots lists node's vm guest snapshots, newest first, as QEMU
// reports them (query-block).
func (s *Session) ListSnapshots(ctx context.Context, node string) ([]SnapshotInfo, error) {
	var out []SnapshotInfo
	err := s.withQMP(ctx, s.opContext, node, func(ctx context.Context, c *qmp.Client) error {
		var err error
		out, err = c.Snapshots(ctx)
		return err
	})
	return out, err
}

// withQMP opens a QMP client onto node's vm guest and runs command with it, one at a
// time with the changes to the running scenario, since QEMU serves one monitor client
// and must not be paused or restarted meanwhile. bound says how long the client's ctx
// counts: changeContext for a savevm or a loadvm, which QEMU cannot interrupt,
// opContext for a read. The whole call is bounded by the session's VMSnapshotTimeout.
func (s *Session) withQMP(ctx context.Context, bound func(context.Context) (context.Context, context.CancelFunc), node string, command func(context.Context, *qmp.Client) error) error {
	end, err := s.beginChange(ctx)
	if err != nil {
		return err
	}
	defer end()
	ctx, cancel := bound(ctx)
	defer cancel()
	limit := fmt.Errorf("%w: the vm's monitor did not answer within %v", context.DeadlineExceeded, s.cfg.VMSnapshotTimeout)
	ctx, cancelLimit := context.WithTimeoutCause(ctx, s.cfg.VMSnapshotTimeout, limit)
	defer cancelLimit()
	_, id, err := s.vmContainer(node)
	if err != nil {
		return err
	}
	if err := s.awaitQMP(ctx, id, command); err != nil {
		return s.containerErr(node, err)
	}
	return nil
}

// awaitQMP runs command over the first QMP session QEMU greets. A monitor that is
// not up yet, or that connects and stays silent, as behind another client, is
// tried again until the session's VMMonitorTimeout, then ErrVMNotReady.
func (s *Session) awaitQMP(ctx context.Context, id string, command func(context.Context, *qmp.Client) error) error {
	greeting, cancel := context.WithTimeout(ctx, s.cfg.VMMonitorTimeout)
	defer cancel()
	for {
		err := s.runQMP(ctx, greeting, id, command)
		if ctx.Err() != nil && err != nil {
			// The end of ctx closed the stream, which is what err reports
			return fmt.Errorf("%w (%w)", context.Cause(ctx), err)
		}
		if !errors.Is(err, qmp.ErrNoGreeting) {
			return err
		}
		select {
		case <-greeting.Done():
			return fmt.Errorf("%w: %w", ErrVMNotReady, err)
		case <-time.After(vmMonitorRetry):
		}
	}
}

// runQMP opens one exec stream onto the monitor in container id, negotiates QMP
// over it, within greeting, and runs command. A stream has no deadline of its own,
// so it is closed on return and as soon as the context that bounds it ends.
func (s *Session) runQMP(ctx, greeting context.Context, id string, command func(context.Context, *qmp.Client) error) error {
	stream, err := deployment.QMPBridge.Open(ctx, s.cfg.Deployer, id)
	if err != nil {
		return err
	}
	hangup := func() { _ = stream.Close() }
	defer hangup()
	defer context.AfterFunc(ctx, hangup)()
	greeted := context.AfterFunc(greeting, hangup)
	client := qmp.New(stream)
	if err := client.Negotiate(greeting); err != nil {
		return err
	}
	if !greeted() {
		return qmp.ErrNoGreeting
	}
	return command(ctx, client)
}
