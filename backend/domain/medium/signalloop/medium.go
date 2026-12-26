// Package signalloop is Medium A: it holds the scenario's analog signal
// values inside the backend and serves them to the nodes over a Unix socket,
// the only way a node reads or writes them.
package signalloop

import (
	"context"

	"heracles/backend/schema"
)

// Manager is a scenario's Medium A: it owns the signal values and runs the
// front that serves them. Run serves them until its context ends.
type Manager struct {
	front *front
}

// Build returns the medium of a validated scenario: one zero-valued signal
// per signal a node reads or writes, its front listening on socketPath with at most
// maxConns connections. The nodes that run the runner mount socketPath's directory,
// so it must hold only this socket.
func Build(sc *schema.Scenario, socketPath string, maxConns int) *Manager {
	values := make(map[string]*Signal)
	for _, n := range sc.Nodes {
		for _, id := range n.ReadSignals() {
			values[id] = &Signal{}
		}
	}
	for _, n := range sc.Nodes {
		for _, id := range n.WrittenSignals() {
			values[id] = &Signal{Writer: n.Name}
		}
	}
	return &Manager{front: newFront(values, socketPath, maxConns)}
}

// Read returns every signal of the scenario by id. The values are of one instant: a
// node's outputs, which it writes whole, are never seen half written.
func (m *Manager) Read() map[string]Signal {
	return m.front.read()
}

// Run serves the front until ctx ends, and returns once it has stopped: nil
// on cancellation, an error when the socket cannot be bound or accepting
// fails.
func (m *Manager) Run(ctx context.Context) error {
	return m.front.serve(ctx)
}
