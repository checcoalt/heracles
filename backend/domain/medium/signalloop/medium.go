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
// front that serves them. Run serves them until its context ends.
type Manager struct {
	front  *front
	busDir string
}

// Build returns the medium of a validated scenario: one zero-valued signal
// per signal a node reads or writes, its front listening on socketPath with at most
// maxConns connections. GuestMounts mounts socketPath's directory, so that
// directory must hold only this socket.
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
	return &Manager{front: newFront(values, socketPath, maxConns), busDir: filepath.Dir(socketPath)}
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

// GuestMounts returns the socket directory mount, at /bus, for a node that
// runs the node-runner (plant, controller, openplc), and nothing for any
// other: GET answers with the process ground truth.
func (m *Manager) GuestMounts(node schema.Node) []medium.Mount {
	switch node.Runtime {
	case schema.RuntimePlant, schema.RuntimeController, schema.RuntimeOpenPLC:
		return []medium.Mount{{HostPath: m.busDir, ContainerPath: busGuestMount}}
	}
	return nil
}
