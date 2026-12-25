package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"heracles/backend/domain/medium"
	"heracles/backend/schema"
)

// wirer is a medium that reaches into the nodes: wifi, the links, the lent
// hardware and the CAN buses.
type wirer interface {
	// Attach wires the nodes in netnsByNode, those running, that are not wired yet,
	// each through its network namespace, and reports each resource it wires to
	// report. It returns the cables it plugged in, and what kept it from a node, after
	// trying the others.
	Attach(ctx context.Context, netnsByNode map[string]string, report func(string)) ([]schema.Link, []medium.Fault)
	// DetachNode releases what was wired to node, which does not run, leaving the
	// nodes in netnsByNode, those running, as they are with node off, and returns what
	// it could not do.
	DetachNode(ctx context.Context, node string, netnsByNode map[string]string) []medium.Fault
	// Teardown releases what was wired, best-effort, and returns the first error; it
	// does nothing when nothing was.
	Teardown(ctx context.Context) error
}

// mediumEntry is one medium the session wires the nodes to.
type mediumEntry struct {
	// Name names the medium in events and errors.
	Name string
	// LeftBehind names what a failed teardown may leave on the host.
	LeftBehind string
	wirer
}

// teardownMedia tears down every medium of media, best-effort: each failure is a
// warning through emit and joins the returned error.
func teardownMedia(ctx context.Context, media []mediumEntry, emit func(slog.Level, string)) error {
	var errs []error
	for _, m := range media {
		if err := m.Teardown(ctx); err != nil {
			emit(slog.LevelWarn, fmt.Sprintf("teardown %s: %v (%s may be left on the host)", m.Name, err, m.LeftBehind))
			errs = append(errs, fmt.Errorf("teardown %s: %w", m.Name, err))
		}
	}
	return errors.Join(errs...)
}

// signalBus runs the signal bus for the session's whole life.
type signalBus struct {
	// ended closes when the bus's run returns, with err set before.
	ended chan struct{}
	err   error
}

// runSignalBus starts run, the signal bus's, under ctx in the background.
func runSignalBus(ctx context.Context, run func(context.Context) error) *signalBus {
	b := &signalBus{ended: make(chan struct{})}
	go func() {
		defer close(b.ended)
		b.err = run(ctx)
	}()
	return b
}

// failed returns why the bus stopped, nil while it runs.
func (b *signalBus) failed() error {
	select {
	case <-b.ended:
		return b.err
	default:
		return nil
	}
}

// nodeMounts gathers, by node name, the bind mounts the signal bus declares.
func (s *Session) nodeMounts(nodes []schema.Node) map[string][]medium.Mount {
	mounts := make(map[string][]medium.Mount, len(nodes))
	for _, node := range nodes {
		mounts[node.Name] = s.sigMgr.GuestMounts(node)
	}
	return mounts
}

// canBuses returns the CAN buses of sc.
func canBuses(sc *schema.Scenario) []schema.Bus {
	var out []schema.Bus
	for _, b := range sc.Buses {
		if b.Kind == schema.BusKindCAN {
			out = append(out, b)
		}
	}
	return out
}
