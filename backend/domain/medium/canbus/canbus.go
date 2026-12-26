// Package canbus is the CAN medium: each CAN interface of a node becomes a vcan
// interface inside its namespace, and each bus a relay that carries every frame
// of a member to the others at the bus's bitrate with identifier arbitration
// and frame-level fault confinement. An interface no bus joins stays without
// one. Kernel access
// goes through the Medium port (adapters/socketcan in production).
package canbus

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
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

// Manager builds a scenario's CAN interfaces and buses and tears them down. A bus runs
// from the first Attach to Teardown; its members come and go one at a time.
type Manager struct {
	host  Medium
	buses []schema.Bus
	// free are the CAN interfaces no bus joins.
	free          []schema.Endpoint
	txQueueFrames int
	rec           Recorder
	// relays holds each bus's relay by bus index; nil until the first Attach.
	relays []*socketcan.Relay
	// wired holds the namespace each interface is up in, on its bus if it has one.
	wired map[schema.Endpoint]string
	// ledger holds what each interface acquired, tagged with its endpoint.
	ledger medium.Ledger
}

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

// NewManager returns a Manager making the CAN interfaces of nodes and wiring buses
// through host once Attach runs; rec, when not nil, is told every frame and controller
// event.
func NewManager(host Medium, nodes []schema.Node, buses []schema.Bus, rec Recorder) *Manager {
	m := &Manager{host: host, buses: buses, txQueueFrames: txQueueFrames, rec: rec, wired: map[schema.Endpoint]string{}}
	for _, n := range nodes {
		for _, i := range n.Interfaces {
			e := schema.Endpoint{Node: n.Name, Iface: i.Name}
			onBus := slices.ContainsFunc(buses, func(b schema.Bus) bool { return slices.Contains(b.Members, e) })
			if i.CAN && !onBus {
				m.free = append(m.free, e)
			}
		}
	}
	return m
}

// tap returns the relay tap reporting bus's frames to the recorder by
// sender name, or nil when there is no recorder.
func (m *Manager) tap(bus schema.Bus) socketcan.Tap {
	if m.rec == nil {
		return nil
	}
	return func(at time.Time, from int, frame [socketcan.FrameSize]byte) {
		m.rec.CANFrame(bus.Name, bus.Members[from].Node, at, frame)
	}
}

// Attach puts on its buses every member in netnsByNode, the namespaces of the nodes that
// run, that is not on them yet, and reports those that joined each bus; then it makes the
// other CAN interfaces of those nodes. A member missing from netnsByNode stays on its
// buses until its DetachNode. One that cannot be reached is a fault of its own, and is
// tried again by the next Attach.
func (m *Manager) Attach(ctx context.Context, netnsByNode map[string]string, report func(string)) (faults []medium.Fault) {
	if m.relays == nil {
		for _, bus := range m.buses {
			m.relays = append(m.relays, socketcan.NewRelay(ctx, len(bus.Members), bitrate(bus), m.txQueueFrames, restart, m.tap(bus)))
		}
	}
	for i, bus := range m.buses {
		var joined []string
		for j, e := range bus.Members {
			if !m.lacks(e, netnsByNode) {
				continue
			}
			if err := m.attach(ctx, e, netnsByNode[e.Node], m.relays[i], j); err != nil {
				faults = append(faults, fault(e, err))
				continue
			}
			joined = append(joined, e.Node)
		}
		if len(joined) > 0 {
			report(fmt.Sprintf("CAN bus %s wired: %s", bus.Name, strings.Join(joined, ", ")))
		}
	}
	for _, e := range m.free {
		if !m.lacks(e, netnsByNode) {
			continue
		}
		if err := m.attach(ctx, e, netnsByNode[e.Node], nil, 0); err != nil {
			faults = append(faults, fault(e, err))
			continue
		}
		report(fmt.Sprintf("interface %s:%s created, no bus", e.Node, e.Iface))
	}
	return faults
}

// lacks reports whether the node of e runs, in netnsByNode, without e in its namespace.
func (m *Manager) lacks(e schema.Endpoint, netnsByNode map[string]string) bool {
	netns, running := netnsByNode[e.Node]
	return running && m.wired[e] != netns
}

// DetachNode takes node, which does not run, off its buses, which go on between their
// other members, and removes its interfaces.
func (m *Manager) DetachNode(ctx context.Context, node string, _ map[string]string) []medium.Fault {
	if err := m.detach(ctx, func(e schema.Endpoint) bool { return e.Node == node }); err != nil {
		return []medium.Fault{{Nodes: []string{node}, Err: err}}
	}
	return nil
}

// fault is err as the fault of the node of e.
func fault(e schema.Endpoint, err error) medium.Fault {
	return medium.Fault{Nodes: []string{e.Node}, Err: fmt.Errorf("interface %s:%s: %w", e.Node, e.Iface, err)}
}

// attach creates e in the namespace at netnsPath and, unless relay is nil, puts a socket
// on it on that bus, as its given member. When a step fails what was made is undone; a
// failure to is joined to the error.
func (m *Manager) attach(ctx context.Context, e schema.Endpoint, netnsPath string, relay *socketcan.Relay, member int) error {
	own := func(held schema.Endpoint) bool { return held == e }
	// What it holds in the namespace it had before, or an earlier detach left
	if err := m.detach(ctx, own); err != nil {
		return err
	}
	if err := m.host.CreateInterface(ctx, netnsPath, e.Iface); err != nil {
		return err
	}
	m.ledger.Add(medium.Resource{Tag: e, Release: func(ctx context.Context) error {
		var left error
		if relay != nil {
			left = relay.Leave(member)
		}
		return errors.Join(left, m.host.RemoveInterface(ctx, netnsPath, e.Iface))
	}})
	if relay != nil {
		conn, err := m.host.OpenSocket(ctx, netnsPath, e.Iface)
		if err != nil {
			return errors.Join(err, m.detach(ctx, own))
		}
		relay.Join(member, conn)
	}
	m.wired[e] = netnsPath
	return nil
}

// detach takes the interfaces match accepts off their buses and removes them, returning
// the first error; what fails stays on the ledger.
func (m *Manager) detach(ctx context.Context, match func(schema.Endpoint) bool) error {
	maps.DeleteFunc(m.wired, func(e schema.Endpoint, _ string) bool { return match(e) })
	return m.ledger.ReleaseMatching(ctx, func(tag any) bool { return match(tag.(schema.Endpoint)) })
}

// bitrate is the bit rate bus runs at: its authored one, or schema.DefaultCANBitrate.
func bitrate(bus schema.Bus) int {
	return cmp.Or(bus.Bitrate, schema.DefaultCANBitrate)
}

// Teardown stops every relay, so that no bus carries on while its members leave it one by
// one, then removes every interface, newest first. It is best-effort and returns the relays'
// errors joined with the first of the interfaces'; a second call retries what failed.
func (m *Manager) Teardown(ctx context.Context) error {
	var errs []error
	for _, relay := range m.relays {
		errs = append(errs, relay.Stop())
	}
	m.relays = nil
	clear(m.wired)
	return errors.Join(append(errs, m.ledger.ReleaseAll(ctx))...)
}
