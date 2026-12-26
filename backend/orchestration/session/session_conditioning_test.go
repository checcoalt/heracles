package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"heracles/backend/adapters/netlink"
	"heracles/backend/domain/capture"
	"heracles/backend/domain/deployment"
	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// openerLog records the captures opened, as "iface" or "iface|in", and
// hands out sources that block until closed.
type openerLog struct {
	mu     sync.Mutex
	opened []string
	srcs   []*blockingSource
}

// Open records the capture and returns a blocking source.
func (o *openerLog) Open(_ context.Context, _, iface string, inbound bool) (capture.Source, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if inbound {
		iface += "|in"
	}
	o.opened = append(o.opened, iface)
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
	s, _ := runningSession(t, &schema.Scenario{Topology: schema.Topology{Nodes: nodes, Links: links}}, dep, lnk)
	s.run = run
	s.captures = observer.NewCaptures(run, opener, s.observerWarning)
	t.Cleanup(s.captures.Stop)
	return s, lnk, opener, run
}

// TestConditionLinkAppliesRecordsAndRecaptures checks a change reaches both
// ends of the link, is recorded in the run, and moves
// the conditioned endpoint's capture onto its reception plus its tap.
func TestConditionLinkAppliesRecordsAndRecaptures(t *testing.T) {
	s, lnk, opener, run := conditioningSession(t, &recordingDeployer{})
	out := schema.Conditioning{Delay: 300 * time.Millisecond, RateBitsPerSec: 256_000}
	if err := s.ConditionLink(context.Background(), "rtu", "eth1", out, schema.Conditioning{}); err != nil {
		t.Fatalf("ConditionLink: %v", err)
	}

	// The kernel was asked for rtu's egress, and to leave scada's clean
	lnk.mu.Lock()
	calls := append([]conditionCall(nil), lnk.conditioned...)
	lnk.mu.Unlock()
	want := netlink.Conditioning{Delay: out.Delay, RateBitsPerSec: out.RateBitsPerSec}
	if len(calls) != 2 || calls[0].iface != "eth1" || calls[0].c != want || !calls[1].c.IsZero() {
		t.Fatalf("SetConditioning calls = %+v, want rtu's egress then scada's clean", calls)
	}

	// The run records the change
	info, err := observer.ReadRun(t.Context(), filepath.Dir(filepath.Dir(run.Dir)), run.ID)
	if err != nil {
		t.Fatalf("ReadRun: %v", err)
	}
	if len(info.ConditioningChanges) != 1 || info.ConditioningChanges[0].Outbound.Delay != out.Delay || info.ConditioningChanges[0].Node != "rtu" {
		t.Fatalf("recorded changes = %+v", info.ConditioningChanges)
	}

	// rtu is captured as reception plus tap, scada as a whole
	got := opener.snapshot()
	wantOpened := map[string]bool{"eth1|in": true, netlink.TapName("eth1"): true, "eth1": true}
	if len(got) != 3 {
		t.Fatalf("opened = %v, want %v", got, wantOpened)
	}
	for _, o := range got {
		if !wantOpened[o] {
			t.Fatalf("opened = %v, want %v", got, wantOpened)
		}
	}
}

// TestConditionLinkRefuses checks an unknown endpoint, refused values and a
// session without a deployment are reported with their sentinels, and
// nothing is recorded.
func TestConditionLinkRefuses(t *testing.T) {
	s, _, _, run := conditioningSession(t, &recordingDeployer{})
	ctx := context.Background()
	if err := s.ConditionLink(ctx, "rtu", "eth9", schema.Conditioning{}, schema.Conditioning{}); !errors.Is(err, ErrLinkNotFound) {
		t.Errorf("unknown endpoint: err = %v, want ErrLinkNotFound", err)
	}
	bad := schema.Conditioning{LossPercent: 101}
	if err := s.ConditionLink(ctx, "rtu", "eth1", bad, schema.Conditioning{}); !errors.Is(err, ErrInvalidConditioning) {
		t.Errorf("101%% loss: err = %v, want ErrInvalidConditioning", err)
	}
	if info, err := observer.ReadRun(t.Context(), filepath.Dir(filepath.Dir(run.Dir)), run.ID); err != nil || len(info.ConditioningChanges) != 0 {
		t.Errorf("recorded changes = %+v (%v), want none", info.ConditioningChanges, err)
	}

	idle := newTestSession(linkedScenario(), t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	if err := idle.ConditionLink(ctx, "rtu", "eth1", schema.Conditioning{}, schema.Conditioning{}); !errors.Is(err, ErrNotRunning) {
		t.Errorf("no deployment: err = %v, want ErrNotRunning", err)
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
		conditioned <- s.ConditionLink(context.Background(), "rtu", "eth1", schema.Conditioning{Delay: time.Millisecond}, schema.Conditioning{})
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
	netns, err := s.mgr.RunningNamespaces(t.Context(), []string{"rtu", "scada"})
	if err != nil {
		t.Fatalf("Namespaces: %v", err)
	}
	s.recapture(t.Context(), s.ethernetMgr.NodeLinks("rtu"), netns)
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
