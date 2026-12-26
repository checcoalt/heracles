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
	// Attach wires the nodes in netnsByNode, those running, each to its network
	// namespace, and reports each resource it wires to report. After a failure the
	// caller calls Teardown.
	Attach(ctx context.Context, netnsByNode map[string]string, report func(string)) error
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
	// AttachMsg is the event announcing the attach; empty announces none.
	AttachMsg string
	wirer
}

// attachAll attaches every medium of media, in order, to the nodes' namespaces in
// netnsByNode, announcing each medium and the resources it wires through emit, at
// info; it stops at the first failure.
func attachAll(ctx context.Context, media []mediumEntry, netnsByNode map[string]string, emit func(slog.Level, string)) error {
	report := func(msg string) { emit(slog.LevelInfo, msg) }
	for _, m := range media {
		if m.AttachMsg != "" {
			report(m.AttachMsg)
		}
		if err := m.Attach(ctx, netnsByNode, report); err != nil {
			return fmt.Errorf("attach %s: %w", m.Name, err)
		}
	}
	return nil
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

// background is work the session needs for its whole life: the signal bus, and the
// watch of the run's disk.
type background struct {
	// ended closes when the work's run returns, with err set before.
	ended chan struct{}
	err   error
}

// runBackground starts run under ctx in the background.
func runBackground(ctx context.Context, run func(context.Context) error) *background {
	b := &background{ended: make(chan struct{})}
	go func() {
		defer close(b.ended)
		b.err = run(ctx)
	}()
	return b
}

// failed returns why the work ended, nil while it runs.
func (b *background) failed() error {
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
