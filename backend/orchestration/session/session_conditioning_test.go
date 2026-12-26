package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/adapters/netlink"
	"heracles/backend/domain/capture"
	"heracles/backend/domain/deployment"
	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// openerLog records the captures opened, as "iface|tap", and
// hands out sources that block until closed.
type openerLog struct {
	mu     sync.Mutex
	opened []string
	srcs   []*blockingSource
}

// Open records the capture and returns a blocking source.
func (o *openerLog) Open(_ context.Context, _, iface, tap string) (capture.Source, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.opened = append(o.opened, iface+"|"+tap)
	src := &blockingSource{closed: make(chan struct{})}
	o.srcs = append(o.srcs, src)
	return src, nil
}

// sources returns the sources opened so far.
func (o *openerLog) sources() []*blockingSource {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]*blockingSource(nil), o.srcs...)
}

// snapshot returns the captures opened so far.
func (o *openerLog) snapshot() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.opened...)
}

// blockingSource yields nothing and fails once closed.
type blockingSource struct {
	closed chan struct{}
	once   sync.Once
}

// ReadPacket blocks until Close.
func (b *blockingSource) ReadPacket() (capture.Packet, error) {
	<-b.closed
	return capture.Packet{}, os.ErrClosed
}

// Stop unblocks ReadPacket.
func (b *blockingSource) Stop() { _ = b.Close() }

// Close unblocks ReadPacket.
func (b *blockingSource) Close() error {
	b.once.Do(func() { close(b.closed) })
	return nil
}

// Dropped reports no loss.
func (b *blockingSource) Dropped() uint64 { return 0 }

// conditioningSession is a running session over one clean wired link from
// rtu:eth1 to scada:eth1, observed into a run.
func conditioningSession(t *testing.T, dep deployment.Deployer) (*Session, *recordingLinker, *openerLog, *observer.Run) {
	t.Helper()
	lnk := &recordingLinker{}
	nodes := []schema.Node{
		{Name: "rtu", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}},
		{Name: "scada", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}},
	}
	links := []schema.Link{{A: schema.Endpoint{Node: "rtu", Iface: "eth1"}, B: schema.Endpoint{Node: "scada", Iface: "eth1"}}}
	run, err := observer.Open(t.Context(), t.TempDir(), "demo", nil, time.Now(), 1<<20)
	if err != nil {
		t.Fatalf("observer.Open: %v", err)
	}
	opener := &openerLog{}
	s := capturedSession(t, &schema.Scenario{Topology: schema.Topology{Nodes: nodes, Links: links}}, dep, lnk, run, opener)
	return s, lnk, opener, run
}

// TestConditionLinkAppliesAndRecords checks a change reaches the end it concerns, in a
// running and in a paused scenario, is recorded in the run and shows in the status, and
// leaves the link's captures alone.
func TestConditionLinkAppliesAndRecords(t *testing.T) {
	for _, phase := range []Phase{PhaseRunning, PhasePaused} {
		t.Run(phase.String(), func(t *testing.T) {
			s, lnk, opener, run := conditioningSession(t, &recordingDeployer{})
			s.setPhase(phase)
			netns, err := s.mgr.RunningNamespaces(t.Context(), []string{"rtu", "scada"})
			if err != nil {
				t.Fatalf("RunningNamespaces: %v", err)
			}
			out := schema.Conditioning{Delay: 300 * time.Millisecond, RateBitsPerSec: 256_000}
			if err := s.ConditionLink(context.Background(), "rtu", "eth1", &out, nil); err != nil {
				t.Fatalf("ConditionLink: %v", err)
			}

			// The kernel was asked for rtu's egress alone: scada's stays clean
			lnk.mu.Lock()
			calls := append([]conditionCall(nil), lnk.conditioned...)
			lnk.mu.Unlock()
			if len(calls) != 1 || calls[0] != (conditionCall{nsPath: netns["rtu"], iface: "eth1", c: out}) {
				t.Fatalf("SetConditioning calls = %+v, want rtu's egress", calls)
			}

			// The run records the change, and the status shows the values in force
			info, err := observer.ReadRun(t.Context(), filepath.Dir(filepath.Dir(run.Dir)), run.ID)
			if err != nil {
				t.Fatalf("ReadRun: %v", err)
			}
			if len(info.ConditioningChanges) != 1 || info.ConditioningChanges[0].Outbound.Delay != out.Delay || info.ConditioningChanges[0].Node != "rtu" {
				t.Fatalf("recorded changes = %+v", info.ConditioningChanges)
			}
			if st := statusOf(t, s); len(st.Links) != 1 || st.Links[0].Current.AToB != out || !st.Links[0].Deployed.AToB.IsZero() {
				t.Fatalf("links = %+v, want the link clean as deployed and with its values now", st.Links)
			}

			// The two captures of the link are the ones opened when it was wired
			if got := opener.snapshot(); len(got) != 2 || got[0] != "eth1|"+netlink.TapName("eth1") {
				t.Fatalf("captures opened = %v, want one per end", got)
			}
			for _, src := range opener.sources() {
				select {
				case <-src.closed:
					t.Fatal("the change closed a capture")
				default:
				}
			}
		})
	}
}

// TestConditionLinkRecordsBothDirections checks a change of one direction, made from
// either end, records what the other one is subjected to as well.
func TestConditionLinkRecordsBothDirections(t *testing.T) {
	s, _, _, run := conditioningSession(t, &recordingDeployer{})
	delay, loss := schema.Conditioning{Delay: time.Millisecond}, schema.Conditioning{LossPercent: 5}
	if err := errors.Join(s.ConditionLink(t.Context(), "rtu", "eth1", &delay, nil), s.ConditionLink(t.Context(), "scada", "eth1", &loss, nil)); err != nil {
		t.Fatalf("ConditionLink: %v", err)
	}
	info, err := observer.ReadRun(t.Context(), filepath.Dir(filepath.Dir(run.Dir)), run.ID)
	if err != nil || len(info.ConditioningChanges) != 2 {
		t.Fatalf("recorded changes = %+v, %v; want two", info.ConditioningChanges, err)
	}
	if c := info.ConditioningChanges[1]; c.Outbound != observer.LinkConditioning(loss) || c.Inbound != observer.LinkConditioning(delay) {
		t.Fatalf("change from scada = %+v, want its loss outbound and rtu's delay inbound", c)
	}
}

// TestConditionLinkSurvivesANodeStart checks the values in force come back with the
// cable when a node of the link is started again, reset, or ends and is started.
func TestConditionLinkSurvivesANodeStart(t *testing.T) {
	out := schema.Conditioning{LossPercent: 5}
	cases := map[string]func(*Session) error{
		"stop and start": func(s *Session) error {
			return errors.Join(s.StopNode(t.Context(), "scada"), s.RestartNode(t.Context(), "scada"))
		},
		"reset": func(s *Session) error { return s.ResetNode(t.Context(), "scada") },
		"exit and start": func(s *Session) error {
			s.containerStopped(t.Context(), "scada", s.exitGen["scada"], 1, nil)
			return s.RestartNode(t.Context(), "scada")
		},
	}
	for name, start := range cases {
		t.Run(name, func(t *testing.T) {
			s, lnk, _, _ := conditioningSession(t, &recordingDeployer{})
			if err := s.ConditionLink(t.Context(), "rtu", "eth1", &out, nil); err != nil {
				t.Fatalf("ConditionLink: %v", err)
			}
			before, _ := lnk.snapshot()
			if err := start(s); err != nil {
				t.Fatalf("start: %v", err)
			}
			created, _ := lnk.snapshot()
			if len(created) != len(before)+1 || created[len(created)-1].A.Egress != out {
				t.Fatalf("cables = %+v, want a new one with %+v from rtu", created, out)
			}
			if st := statusOf(t, s); len(st.Links) != 1 || st.Links[0].Current.AToB != out {
				t.Fatalf("links = %+v, want the link with its values", st.Links)
			}
		})
	}
}

// TestConditionLinkRefuses checks an unknown endpoint, refused values and a phase that
// does not allow it are reported with their sentinels, the direction named, and nothing
// is recorded.
func TestConditionLinkRefuses(t *testing.T) {
	s, _, _, run := conditioningSession(t, &recordingDeployer{})
	bad, clean := schema.Conditioning{LossPercent: 101}, schema.Conditioning{}
	cases := map[string]struct {
		phase       Phase
		iface       string
		out, in     schema.Conditioning
		want        error
		wantMessage string
	}{
		"unknown endpoint": {PhaseRunning, "eth9", clean, clean, ErrLinkNotFound, "rtu:eth9"},
		"outbound":         {PhaseRunning, "eth1", bad, clean, ErrInvalidConditioning, "outbound: loss"},
		"inbound":          {PhaseRunning, "eth1", clean, bad, ErrInvalidConditioning, "inbound: loss"},
		"starting":         {PhaseStarting, "eth1", clean, clean, ErrWrongPhase, "it is starting"},
		"stopping":         {PhaseStopping, "eth1", clean, clean, ErrWrongPhase, "it is stopping"},
	}
	for name, tc := range cases {
		s.setPhase(tc.phase)
		err := s.ConditionLink(t.Context(), "rtu", tc.iface, &tc.out, &tc.in)
		if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.wantMessage) {
			t.Errorf("%s: err = %v, want %v with %q", name, err, tc.want, tc.wantMessage)
		}
	}
	if info, err := observer.ReadRun(t.Context(), filepath.Dir(filepath.Dir(run.Dir)), run.ID); err != nil || len(info.ConditioningChanges) != 0 {
		t.Errorf("recorded changes = %+v (%v), want none", info.ConditioningChanges, err)
	}
}

// TestConditionLinkWaitsForANodeOperation checks a conditioning change waits
// for a node operation in flight, which is rewiring the same links.
func TestConditionLinkWaitsForANodeOperation(t *testing.T) {
	dep := &blockingRestartDeployer{recordingDeployer: &recordingDeployer{}, entered: make(chan struct{})}
	s, _, _, _ := conditioningSession(t, dep)
	runCtx, cancelRestart := context.WithCancel(context.Background())
	s.watchCtx = runCtx
	restarted := make(chan error, 1)
	go func() { restarted <- s.RestartNode(context.Background(), "rtu") }()
	<-dep.entered

	conditioned := make(chan error, 1)
	go func() {
		conditioned <- s.ConditionLink(context.Background(), "rtu", "eth1", &schema.Conditioning{Delay: time.Millisecond}, nil)
	}()
	select {
	case err := <-conditioned:
		t.Fatalf("ConditionLink() = %v during a node operation, want it to wait", err)
	case <-time.After(50 * time.Millisecond):
	}
	cancelRestart()
	if err := <-restarted; !errors.Is(err, context.Canceled) {
		t.Fatalf("RestartNode() = %v, want it cancelled", err)
	}
	// The start that was cut short left the node stopped
	if err := <-conditioned; !errors.Is(err, ErrLinkNotWired) {
		t.Fatalf("ConditionLink() after the operation = %v, want ErrLinkNotWired", err)
	}
}

// TestStopNodeClosesItsCaptures checks stopping a node closes the captures
// of its link, so the observer holds no socket in a namespace about to go.
func TestStopNodeClosesItsCaptures(t *testing.T) {
	s, _, opener, _ := conditioningSession(t, &recordingDeployer{})
	if len(opener.sources()) != 2 {
		t.Fatalf("captures opened = %v, want one per endpoint", opener.snapshot())
	}
	if err := s.StopNode(context.Background(), "rtu"); err != nil {
		t.Fatalf("StopNode: %v", err)
	}
	for _, src := range opener.sources() {
		select {
		case <-src.closed:
		default:
			t.Fatal("a capture of the stopped node's link is still open")
		}
	}
}
