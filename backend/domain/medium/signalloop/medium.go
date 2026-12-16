// Package signalloop is Medium A: it holds the scenario's analog signal
// values inside the backend and serves them to the nodes over a Unix socket,
// the only way a node reads or writes them.
package signalloop

import (
	"context"
	"path/filepath"

	"heracles/backend/domain/medium"
	"heracles/backend/schema"
)

// busGuestMount is where the socket's directory appears inside a node.
const busGuestMount = "/bus"

// Manager is a scenario's Medium A: it owns the signal values and runs the
// front that serves them. It is a medium.Runner and a medium.GuestMounter.
type Manager struct {
	signals *registry
	front   *front
	busDir  string
}

// NewManager returns a medium with no signals whose front listens on
// socketPath with at most maxConns connections. GuestMounts mounts
// socketPath's directory, so that directory must hold only this socket.
func NewManager(socketPath string, maxConns int) *Manager {
	signals := newRegistry()
	return &Manager{
		signals: signals,
		front:   newFront(signals, socketPath, maxConns),
		busDir:  filepath.Dir(socketPath),
	}
}

// Build returns the medium of a validated scenario: one zero-valued signal
// per sc.Signals entry, its front listening on socketPath with at most
// maxConns connections.
func Build(sc *schema.Scenario, socketPath string, maxConns int) *Manager {
	m := NewManager(socketPath, maxConns)
	for _, s := range sc.Signals {
		m.signals.add(s.ID)
	}
	return m
}

// Read returns signal id's current value and the number of writes that
// produced it, read together; ok is false for an unknown id.
func (m *Manager) Read(id string) (value float64, seq uint64, ok bool) {
	s, ok := m.signals.lookup(id)
	if !ok {
		return 0, 0, false
	}
	value, seq = s.snapshot()
	return value, seq, true
}

// Run serves the front until ctx ends, and returns once it has stopped: nil
// on cancellation, an error when the socket cannot be bound or accepting
// fails.
func (m *Manager) Run(ctx context.Context) error {
	return m.front.serve(ctx)
}

// GuestMounts returns the socket directory mount, at /bus, for a node that
// runs the node-runner (plant, controller, openplc), and nothing for any
// other: GET_ALL answers with the process ground truth.
func (m *Manager) GuestMounts(node schema.Node) []medium.Mount {
	switch node.Runtime {
	case schema.RuntimePlant, schema.RuntimeController, schema.RuntimeOpenPLC:
		return []medium.Mount{{HostPath: m.busDir, ContainerPath: busGuestMount}}
	}
	return nil
}
