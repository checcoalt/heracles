package session

import (
	"context"
	"errors"
	"fmt"

	"heracles/backend/domain/medium"
	"heracles/backend/domain/medium/canbus"
	"heracles/backend/domain/medium/ethernet"
	"heracles/backend/domain/medium/hardware"
	"heracles/backend/domain/medium/signalloop"
	"heracles/backend/domain/medium/wifi"
	"heracles/backend/orchestration/events"
	"heracles/backend/schema"
)

// Media are driven by type assertion, so a signature drift would silently
// skip a role: pin every Manager's roles at compile time.
var (
	_ medium.Runner       = (*signalloop.Manager)(nil)
	_ medium.GuestMounter = (*signalloop.Manager)(nil)
	_ medium.Runner       = (*canbus.Manager)(nil)
	_ medium.Attacher     = (*canbus.Manager)(nil)
	_ medium.Teardowner   = (*canbus.Manager)(nil)
	_ medium.Attacher     = (*ethernet.Manager)(nil)
	_ medium.Teardowner   = (*ethernet.Manager)(nil)
	_ medium.Attacher     = (*hardware.Manager)(nil)
	_ medium.Teardowner   = (*hardware.Manager)(nil)
	_ medium.Attacher     = (*wifi.Manager)(nil)
	_ medium.Teardowner   = (*wifi.Manager)(nil)
)

// mediumEntry is one medium the session drives through the roles its
// Manager implements (medium.Runner, Attacher, Teardowner, GuestMounter).
type mediumEntry struct {
	// Name names the medium in events and errors.
	Name string
	// LeftBehind names what a failed teardown may leave on the host.
	LeftBehind string
	// AttachMsg is the event announcing the attach; empty announces none.
	AttachMsg string
	Manager   any
}

// runners are the media goroutines that run for the session's whole life;
// each reports once, when its Run returns. A runner stopping ends the
// scenario.
type runners struct {
	results chan runnerResult
	pending int
}

// runnerResult is the outcome of one runner's Run.
type runnerResult struct {
	name string
	err  error
}

// newRunners returns runners that can hold up to capacity results without
// blocking any runner.
func newRunners(capacity int) *runners {
	return &runners{results: make(chan runnerResult, capacity)}
}

// start runs, under ctx, every medium of media that is a medium.Runner,
// announcing each through emit.
func (r *runners) start(ctx context.Context, media []mediumEntry, emit func(events.EventKind, string)) {
	for _, m := range media {
		runner, ok := m.Manager.(medium.Runner)
		if !ok {
			continue
		}
		emit(events.EventInfo, "starting "+m.Name)
		r.pending++
		go func() { r.results <- runnerResult{name: m.Name, err: runner.Run(ctx)} }()
	}
}

// stopped collects, without waiting, the failures of the runners that have
// already stopped, joined.
func (r *runners) stopped() error {
	var errs []error
	for {
		select {
		case res := <-r.results:
			r.pending--
			if res.err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", res.name, res.err))
			}
		default:
			return errors.Join(errs...)
		}
	}
}

// next blocks until ctx ends or a runner stops. It returns the runner's
// failure, nil when ctx ended first or the runner returned nil.
func (r *runners) next(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return nil
	case res := <-r.results:
		r.pending--
		if res.err == nil || ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("%s stopped: %w", res.name, res.err)
	}
}

// wait blocks until every runner has stopped and returns their failures,
// joined.
func (r *runners) wait() error {
	var errs []error
	for ; r.pending > 0; r.pending-- {
		if res := <-r.results; res.err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", res.name, res.err))
		}
	}
	return errors.Join(errs...)
}

// attachAll attaches every medium.Attacher of media, in order, to the nodes'
// namespaces in netnsByNode, announcing each medium and the resources it
// wires through emit, at info; it stops at the first failure.
func attachAll(ctx context.Context, media []mediumEntry, netnsByNode map[string]string, emit func(events.EventKind, string)) error {
	for _, m := range media {
		att, ok := m.Manager.(medium.Attacher)
		if !ok {
			continue
		}
		if m.AttachMsg != "" {
			emit(events.EventInfo, m.AttachMsg)
		}
		report := func(msg string) { emit(events.EventInfo, msg) }
		if err := att.Attach(ctx, netnsByNode, report); err != nil {
			return fmt.Errorf("attach %s: %w", m.Name, err)
		}
	}
	return nil
}

// teardownMedia tears down every medium.Teardowner of media, best-effort:
// each failure is a warning through emit and joins the returned error. verb
// names the step.
func teardownMedia(ctx context.Context, media []mediumEntry, verb string, emit func(events.EventKind, string)) error {
	var errs []error
	for _, m := range media {
		t, ok := m.Manager.(medium.Teardowner)
		if !ok {
			continue
		}
		if err := t.Teardown(ctx); err != nil {
			emit(events.EventWarning, fmt.Sprintf("%s %s: %v (%s may be left on the host)", verb, m.Name, err, m.LeftBehind))
			errs = append(errs, fmt.Errorf("%s %s: %w", verb, m.Name, err))
		}
	}
	return errors.Join(errs...)
}

// nodeMounts gathers, by node name, the bind mounts every
// medium.GuestMounter of the session's media declares for nodes.
func (s *Session) nodeMounts(nodes []schema.Node) map[string][]medium.Mount {
	mounts := make(map[string][]medium.Mount, len(nodes))
	for _, m := range s.media {
		gm, ok := m.Manager.(medium.GuestMounter)
		if !ok {
			continue
		}
		for _, node := range nodes {
			mounts[node.Name] = append(mounts[node.Name], gm.GuestMounts(node)...)
		}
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
