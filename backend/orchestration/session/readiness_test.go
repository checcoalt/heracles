package session

import (
	"context"
	"testing"
	"time"

	"heracles/backend/schema"
)

func vmSession(t *testing.T, dep *recordingDeployer, timeout, interval time.Duration) *Session {
	t.Helper()
	nodes, links := vmNodeAndLink("workstation")
	nodes = append(nodes, schema.Node{Name: "plc", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}})
	sc := &schema.Scenario{Topology: schema.Topology{Nodes: nodes, Links: links}}
	c := testSessionConfig(sc, t.TempDir(), dep, &recordingLinker{})
	c.ReadyTimeout, c.ReadyInterval = timeout, interval
	return New(c)
}

func TestSessionWaitsForVMGuestBeforeRunning(t *testing.T) {
	dep := &recordingDeployer{execReadyAfter: 3}
	s := vmSession(t, dep, time.Second, time.Millisecond)
	evs, end := follow(t, s)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runToEnd(ctx, s) }()

	waitPhase(t, s)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run() = %v", err)
	}
	if dep.execCalls != 3 {
		t.Fatalf("probed %d times, want 3 (two not-ready then ready)", dep.execCalls)
	}

	end()
	var sawWaiting, sawReady bool
	for e := range evs {
		if e.Message == `waiting for guest "workstation"` {
			sawWaiting = true
		}
		if e.Message == `guest "workstation" ready` {
			sawReady = true
		}
	}
	if !sawWaiting || !sawReady {
		t.Errorf("event stream missing guest wait transitions: waiting=%v ready=%v", sawWaiting, sawReady)
	}
}

func TestSessionVMGuestTimeoutFailsDeploy(t *testing.T) {
	dep := &recordingDeployer{execReadyAfter: 1 << 30} // never ready
	s := vmSession(t, dep, 25*time.Millisecond, 5*time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runToEnd(ctx, s) }()

	if err := <-done; err == nil {
		t.Fatal("run() = nil, want a guest-readiness timeout error")
	}
	if s.Phase().String() != "failed" {
		t.Errorf("phase = %q, want failed", s.Phase())
	}
}

func TestSessionVMGuestPermanentFailureFailsDeployImmediately(t *testing.T) {
	dep := &recordingDeployer{execFatal: true}
	s := vmSession(t, dep, time.Second, time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runToEnd(ctx, s) }()

	if err := <-done; err == nil {
		t.Fatal("run() = nil, want a permanent-failure error")
	}
	if dep.execCalls != 1 {
		t.Fatalf("probed %d times, want 1 (a permanent failure is not retried)", dep.execCalls)
	}
}

func TestSessionNoVMNodesSkipsWait(t *testing.T) {
	dep := &recordingDeployer{}
	sc := &schema.Scenario{Topology: schema.Topology{Nodes: []schema.Node{{Name: "n", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}}}}}
	s := newTestSession(sc, t.TempDir(), dep, &recordingLinker{})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runToEnd(ctx, s) }()

	waitPhase(t, s)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run() = %v", err)
	}
	if dep.execCalls != 0 {
		t.Fatalf("probed %d times, want 0 for a vm-free scenario", dep.execCalls)
	}
}
