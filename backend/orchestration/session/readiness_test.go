package session

import (
	"context"
	"testing"
	"time"

	"heracles/backend/orchestration/events"
	"heracles/backend/schema"
)

func vmSession(t *testing.T, dep *recordingDeployer, timeout, interval time.Duration) *Session {
	t.Helper()
	nodes, links := vmNodeAndLink("workstation")
	nodes = append(nodes, schema.Node{Name: "plc", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}})
	sc := &schema.Scenario{ID: "demo", Topology: schema.Topology{Nodes: nodes, Links: links}}
	return New(Config{
		ID:             "demo",
		Scenario:       sc,
		Dir:            t.TempDir(),
		SrcDir:         t.TempDir(),
		Deployer:       dep,
		Linker:         &recordingLinker{},
		WifiMgr:        noWifi(),
		HardwareMgr:    noHardware(),
		Bus:            events.NewEventBus(16),
		Deployment:     testDeployment(),
		VMDir:          "vm",
		ReadyTimeout:   timeout,
		ReadyInterval:  interval,
		SignalMaxConns: 64,
	})
}

func TestSessionWaitsForVMGuestBeforeRunning(t *testing.T) {
	dep := &recordingDeployer{execReadyAfter: 3}
	s := vmSession(t, dep, time.Second, time.Millisecond)
	evs, _ := s.Events()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()

	waitPhase(t, s)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run() = %v", err)
	}
	if dep.execCalls != 3 {
		t.Fatalf("probed %d times, want 3 (two not-ready then ready)", dep.execCalls)
	}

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
	go func() { done <- s.Run(ctx) }()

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
	go func() { done <- s.Run(ctx) }()

	if err := <-done; err == nil {
		t.Fatal("run() = nil, want a permanent-failure error")
	}
	if dep.execCalls != 1 {
		t.Fatalf("probed %d times, want 1 (a permanent failure is not retried)", dep.execCalls)
	}
}

func TestSessionNoVMNodesSkipsWait(t *testing.T) {
	dep := &recordingDeployer{}
	sc := &schema.Scenario{ID: "demo", Topology: schema.Topology{Nodes: []schema.Node{{Name: "n", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}}}}}
	s := New(Config{
		ID:             "demo",
		Scenario:       sc,
		Dir:            t.TempDir(),
		SrcDir:         t.TempDir(),
		Deployer:       dep,
		Linker:         &recordingLinker{},
		WifiMgr:        noWifi(),
		HardwareMgr:    noHardware(),
		Bus:            events.NewEventBus(16),
		Deployment:     testDeployment(),
		VMDir:          "vm",
		ReadyTimeout:   time.Second,
		ReadyInterval:  time.Millisecond,
		SignalMaxConns: 64,
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()

	waitPhase(t, s)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run() = %v", err)
	}
	if dep.execCalls != 0 {
		t.Fatalf("probed %d times, want 0 for a vm-free scenario", dep.execCalls)
	}
}
