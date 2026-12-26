package session

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"heracles/backend/schema"
)

// blockingRestartDeployer is a recordingDeployer whose Restart hangs until
// its context ends, like a wedged daemon call; entered closes on the first.
type blockingRestartDeployer struct {
	*recordingDeployer
	once    sync.Once
	entered chan struct{}
}

// Restart signals entered and waits for ctx to end.
func (d *blockingRestartDeployer) Restart(ctx context.Context, _ string) error {
	d.once.Do(func() { close(d.entered) })
	<-ctx.Done()
	return context.Cause(ctx)
}

// TestTeardownCancelsANodeOperation checks stopping the scenario cancels a
// node operation hung in the daemon instead of waiting for it forever.
func TestTeardownCancelsANodeOperation(t *testing.T) {
	sc := &schema.Scenario{Topology: schema.Topology{Nodes: []schema.Node{{Name: "n", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}}}}}
	s := newTestSession(sc, t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	dep := &blockingRestartDeployer{recordingDeployer: &recordingDeployer{}, entered: make(chan struct{})}
	s.cfg.Deployer = dep

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runToEnd(ctx, s) }()
	waitPhase(t, s)

	// A restart hangs in the daemon while the scenario is stopped
	restarted := make(chan error, 1)
	go func() { restarted <- s.RestartNode(context.Background(), "n") }()
	<-dep.entered
	cancel()

	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("Run() = %v, want a clean stop", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("teardown waited for the hung node operation")
	}
	if err := <-restarted; !errors.Is(err, context.Canceled) {
		t.Fatalf("RestartNode() = %v, want it cancelled", err)
	}
}

// hangingCopyDeployer is a recordingDeployer whose CopyFrom hangs until its
// context ends.
type hangingCopyDeployer struct {
	*recordingDeployer
}

// CopyFrom waits for ctx to end and returns its error.
func (d hangingCopyDeployer) CopyFrom(ctx context.Context, _, _ string) (io.ReadCloser, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// TestCollectEvidenceIsBounded checks a wedged copy out of a container gives
// up at the evidence timeout, so the teardown that follows still runs.
func TestCollectEvidenceIsBounded(t *testing.T) {
	s, mgr := deployedSession(t, &recordingDeployer{}, &recordingLinker{})
	s.run = openTestRun(t, t.TempDir())
	s.cfg.Scenario.Nodes[0].Binds = []schema.Bind{{Source: "seed.txt", Path: "/data/seed.txt", Mode: schema.BindCopy}}
	s.cfg.Deployer = hangingCopyDeployer{&recordingDeployer{}}
	s.cfg.EvidenceTimeout = 10 * time.Millisecond

	done := make(chan struct{})
	go func() {
		s.collectEvidence(t.Context(), mgr)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("collectEvidence did not give up at the evidence timeout")
	}
}
