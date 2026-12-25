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
// per sc.Signals entry, its front listening on socketPath with at most
// maxConns connections. GuestMounts mounts socketPath's directory, so that
// directory must hold only this socket.
func Build(sc *schema.Scenario, socketPath string, maxConns int) *Manager {
	ids := make([]string, len(sc.Signals))
	for i, s := range sc.Signals {
		ids[i] = s.ID
	}
	return &Manager{front: newFront(ids, socketPath, maxConns), busDir: filepath.Dir(socketPath)}
}

// Read returns signal id's current value and the number of writes that
// produced it, read together; ok is false for an unknown id.
func (m *Manager) Read(id string) (value float64, seq uint64, ok bool) {
	s, ok := m.front.read(id)
	return s.value, s.seq, ok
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
