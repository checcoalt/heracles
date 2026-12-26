// Package canbus is the CAN medium: each authored bus becomes one vcan
// interface per member, inside that member's namespace, joined by a relay
// that carries every frame to the other members at the bus's bitrate with
// identifier arbitration and frame-level fault confinement. Kernel access
// goes through the Medium port (adapters/socketcan in production).
package canbus

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"heracles/backend/adapters/socketcan"
	"heracles/backend/domain/medium"
	"heracles/backend/schema"
)

// Medium creates vcan interfaces and opens raw CAN sockets inside node
// namespaces; adapters/socketcan.Client satisfies it.
type Medium interface {
	// CreateInterface creates a vcan interface named iface inside the network
	// namespace at netnsPath and brings it up.
	CreateInterface(ctx context.Context, netnsPath, iface string) error
	// RemoveInterface deletes the vcan interface named iface inside the
	// network namespace at netnsPath.
	RemoveInterface(ctx context.Context, netnsPath, iface string) error
	// OpenSocket opens a raw CAN connection bound to iface inside the network
	// namespace at netnsPath.
	OpenSocket(ctx context.Context, netnsPath, iface string) (socketcan.Conn, error)
}

// Manager builds a scenario's CAN buses and tears them down. A bus runs from the first
// Attach to Teardown; its members come and go one at a time.
type Manager struct {
	host          Medium
	buses         []schema.Bus
	txQueueFrames int
	rec           Recorder
	// relays holds each bus's relay by bus index; nil until the first Attach.
	relays []*socketcan.Relay
	// wired holds the namespace of every member on its bus.
	wired map[part]string
	// ledger holds what each member acquired, tagged with its part.
	ledger medium.Ledger
}

// part is one member of one bus, both by index.
type part struct{ bus, member int }

// FrameSize is the size of the raw struct can_frame a Recorder receives,
// re-exported so callers above the domain need not reach the adapter.
const FrameSize = socketcan.FrameSize

// Recorder receives every frame a CAN bus carries, for the experiment
// observer: the bus, the member that sent it, when its transmission ended,
// and the raw struct can_frame the sender wrote. It also receives every
// controller error and state change as a SocketCAN error frame
// (CAN_ERR_FLAG set) under the member it concerns. It is called from the
// bus's delivery loop, so it must not block.
type Recorder interface {
	CANFrame(bus, sender string, at time.Time, frame [FrameSize]byte)
}

const (
	// txQueueFrames is how many frames each member may have waiting to transmit; a
	// frame past a full queue is dropped.
	txQueueFrames = 64
	// restart is how long a bus-off controller waits before it restarts, like
	// SocketCAN's restart-ms.
	restart = 100 * time.Millisecond
)

// NewManager returns a Manager wiring buses through host once Attach runs; rec, when
// not nil, is told every frame and controller event.
func NewManager(host Medium, buses []schema.Bus, rec Recorder) *Manager {
	return &Manager{host: host, buses: buses, txQueueFrames: txQueueFrames, rec: rec, wired: map[part]string{}}
}

// tap returns the relay tap reporting bus's frames to the recorder by
// sender name, or nil when there is no recorder.
func (m *Manager) tap(bus schema.Bus) socketcan.Tap {
	if m.rec == nil {
		return nil
	}
	return func(at time.Time, from int, frame [socketcan.FrameSize]byte) {
		m.rec.CANFrame(bus.Name, bus.Members[from], at, frame)
	}
}

// Attach puts on its buses every member in netnsByNode, the namespaces of the nodes that
// run, that is not on them yet, and reports those that joined each bus. A member missing
// from netnsByNode stays on its buses until its DetachNode. One that cannot be reached
// is a fault of its own, and is tried again by the next Attach.
func (m *Manager) Attach(ctx context.Context, netnsByNode map[string]string, report func(string)) (faults []medium.Fault) {
	if m.relays == nil {
		for _, bus := range m.buses {
			m.relays = append(m.relays, socketcan.NewRelay(ctx, len(bus.Members), bitrate(bus), m.txQueueFrames, restart, m.tap(bus)))
		}
	}
	for i, bus := range m.buses {
		var joined []string
		for j, node := range bus.Members {
			netns, running := netnsByNode[node]
			if !running || m.wired[part{i, j}] == netns {
				continue
			}
			if err := m.attach(ctx, part{i, j}, netns); err != nil {
				faults = append(faults, m.fault(part{i, j}, err))
				continue
			}
			joined = append(joined, node)
		}
		if len(joined) > 0 {
			report(fmt.Sprintf("CAN bus %s wired: %s", bus.Name, strings.Join(joined, ", ")))
		}
	}
	return faults
}

// DetachNode takes node, which does not run, off its buses: each goes on between its
// other members.
func (m *Manager) DetachNode(ctx context.Context, node string, _ map[string]string) (faults []medium.Fault) {
	for i, bus := range m.buses {
		// -1 for a node not on the bus, which holds nothing
		p := part{i, slices.Index(bus.Members, node)}
		if err := m.detach(ctx, p); err != nil {
			faults = append(faults, m.fault(p, err))
		}
	}
	return faults
}

// fault is err as the fault of p's node.
func (m *Manager) fault(p part, err error) medium.Fault {
	node := m.buses[p.bus].Members[p.member]
	return medium.Fault{Nodes: []string{node}, Err: fmt.Errorf("bus %d: node %q: %w", p.bus, node, err)}
}

// attach creates p's interface in the namespace at netnsPath and puts a socket on it on the
// bus. When a step fails what was made is undone; a failure to is joined to the error.
func (m *Manager) attach(ctx context.Context, p part, netnsPath string) error {
	// What it holds in the namespace it had before, or an earlier detach left
	if err := m.detach(ctx, p); err != nil {
		return err
	}
	relay, iface := m.relays[p.bus], schema.CANIface(p.bus)
	if err := m.host.CreateInterface(ctx, netnsPath, iface); err != nil {
		return err
	}
	m.ledger.Add(medium.Resource{Tag: p, Release: func(ctx context.Context) error {
		return errors.Join(relay.Leave(p.member), m.host.RemoveInterface(ctx, netnsPath, iface))
	}})
	conn, err := m.host.OpenSocket(ctx, netnsPath, iface)
	if err != nil {
		return errors.Join(err, m.detach(ctx, p))
	}
	relay.Join(p.member, conn)
	m.wired[p] = netnsPath
	return nil
}

// detach takes p off its bus and removes its interface. It does nothing for a member that
// holds nothing; what fails stays on the ledger.
func (m *Manager) detach(ctx context.Context, p part) error {
	delete(m.wired, p)
	return m.ledger.ReleaseMatching(ctx, func(tag any) bool { return tag == p })
}

// bitrate is the bit rate bus runs at: its authored one, or schema.DefaultCANBitrate.
func bitrate(bus schema.Bus) int {
	if bus.CAN != nil {
		return bus.CAN.Bitrate
	}
	return schema.DefaultCANBitrate
}

// Teardown stops every relay, so that no bus carries on while its members leave it one by
// one, then removes every interface, newest first. It is best-effort and returns the relays'
// errors joined with the first of the interfaces'; a second call does nothing.
func (m *Manager) Teardown(ctx context.Context) error {
	var errs []error
	for _, relay := range m.relays {
		errs = append(errs, relay.Stop())
	}
	m.relays = nil
	clear(m.wired)
	return errors.Join(append(errs, m.ledger.ReleaseAll(ctx))...)
}
