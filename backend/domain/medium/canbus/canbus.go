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

// Manager builds a scenario's CAN buses and tears them down. Every member
// interface and every relay is on the ledger, tagged with its part, in
// acquisition order, so a relay is released before its own members.
type Manager struct {
	host           Medium
	buses          []schema.Bus
	defaultBitrate int
	txQueueFrames  int
	restart        time.Duration
	rec            Recorder
	// wired holds, by bus index, the members the bus was last wired between and the
	// namespace of each, those it could not reach included.
	wired  map[int]map[string]string
	ledger medium.Ledger
}

// part is a ledger tag: the interface of a bus's member, or the bus's relay, whose
// member is empty.
type part struct {
	bus    int
	member string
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

// NewManager returns a Manager wiring buses through host once Attach runs. A
// bus authored without a bitrate runs at defaultBitrate, every member
// queues at most txQueueFrames frames, and a bus-off member's controller
// restarts after restart (all from [can]); rec, when not nil, is told every
// frame and controller event.
func NewManager(host Medium, buses []schema.Bus, defaultBitrate, txQueueFrames int, restart time.Duration, rec Recorder) *Manager {
	return &Manager{host: host, buses: buses, defaultBitrate: defaultBitrate, txQueueFrames: txQueueFrames, restart: restart, rec: rec, wired: map[int]map[string]string{}}
}

// tap returns the relay tap reporting bus's frames to the recorder by
// sender name, or nil when there is no recorder. members are the wired
// members, in the order of the relay's sockets.
func (m *Manager) tap(bus schema.Bus, members []string) socketcan.Tap {
	if m.rec == nil {
		return nil
	}
	return func(at time.Time, from int, frame [socketcan.FrameSize]byte) {
		m.rec.CANFrame(bus.Name, members[from], at, frame)
	}
}

// Attach wires every bus that gained a member, one in netnsByNode, the namespaces of
// the nodes that run, and reports it. A relay cannot swap one member's socket, so the
// bus is taken down and wired again whole, its members off it for a moment. A member
// that cannot be reached does not keep the others off their bus; it is tried again when
// the bus is next wired.
func (m *Manager) Attach(ctx context.Context, netnsByNode map[string]string, report func(string)) (_ []schema.Link, faults []medium.Fault) {
	for i, bus := range m.buses {
		// One missing from netnsByNode stays on the bus until its DetachNode
		members := maps.Clone(m.wired[i])
		for _, node := range bus.Members {
			if netns, running := netnsByNode[node]; running {
				if members == nil {
					members = map[string]string{}
				}
				members[node] = netns
			}
		}
		faults = append(faults, m.rewire(ctx, i, members, report)...)
	}
	return nil, faults
}

// DetachNode takes node, which does not run, off its buses: each goes on between its
// other members. The buses node is not on are left alone.
func (m *Manager) DetachNode(ctx context.Context, node string, _ map[string]string) (faults []medium.Fault) {
	for i := range m.buses {
		members := maps.Clone(m.wired[i])
		delete(members, node)
		faults = append(faults, m.rewire(ctx, i, members, func(string) {})...)
	}
	return faults
}

// rewire takes down bus index and wires it again between members, given with their
// namespaces: a vcan interface and a socket for each, then a relay over the sockets. It
// does nothing for a bus wired between them already, and leaves one with no member down.
func (m *Manager) rewire(ctx context.Context, index int, members map[string]string, report func(string)) (faults []medium.Fault) {
	if maps.Equal(members, m.wired[index]) {
		return nil
	}
	bus := m.buses[index]
	fault := func(node string, err error) {
		if err != nil {
			faults = append(faults, medium.Fault{Nodes: []string{node}, Err: fmt.Errorf("bus %d: node %q: %w", index, node, err)})
		}
	}

	// The relay first: it holds the members' sockets
	if err := m.release(ctx, part{bus: index}); err != nil {
		faults = append(faults, medium.Fault{Nodes: bus.Members, Err: fmt.Errorf("bus %d: %w", index, err)})
	}
	for _, node := range slices.Backward(bus.Members) {
		fault(node, m.release(ctx, part{index, node}))
	}
	m.wired[index] = members

	var reached []string
	var conns []socketcan.Conn
	for _, node := range bus.Members {
		netns, ok := members[node]
		if !ok {
			continue
		}
		conn, err := m.attachMember(ctx, part{index, node}, netns)
		if err != nil {
			fault(node, err)
			continue
		}
		reached, conns = append(reached, node), append(conns, conn)
	}
	if len(conns) == 0 {
		return faults
	}
	// The relay owns the sockets from here: Stop closes them
	relay := socketcan.NewRelay(ctx, conns, m.bitrate(bus), m.txQueueFrames, m.restart, m.tap(bus, reached))
	m.ledger.Add(medium.Resource{Tag: part{bus: index}, Release: func(context.Context) error { return relay.Stop() }})
	report(fmt.Sprintf("CAN bus %s wired: %s", bus.Name, strings.Join(reached, ", ")))
	return faults
}

// attachMember creates p's interface in the namespace at netnsPath, records its removal on
// the ledger, and opens a socket on it. When that fails the interface is removed; a
// failure to is joined to the error.
func (m *Manager) attachMember(ctx context.Context, p part, netnsPath string) (socketcan.Conn, error) {
	iface := schema.CANIface(p.bus)
	if err := m.host.CreateInterface(ctx, netnsPath, iface); err != nil {
		return nil, err
	}
	m.ledger.Add(medium.Resource{Tag: p, Release: func(ctx context.Context) error { return m.host.RemoveInterface(ctx, netnsPath, iface) }})
	conn, err := m.host.OpenSocket(ctx, netnsPath, iface)
	if err != nil {
		return nil, errors.Join(err, m.release(ctx, p))
	}
	return conn, nil
}

// release releases p, if the ledger holds it.
func (m *Manager) release(ctx context.Context, p part) error {
	return m.ledger.ReleaseMatching(ctx, func(tag any) bool { return tag == p })
}

// bitrate is the bit rate bus runs at: its authored one, or the configured
// default when the scenario authors none.
func (m *Manager) bitrate(bus schema.Bus) int {
	if bus.CAN != nil {
		return bus.CAN.Bitrate
	}
	return m.defaultBitrate
}

// Teardown stops every relay and removes every interface, in reverse
// acquisition order, best-effort, returning the first error.
func (m *Manager) Teardown(ctx context.Context) error {
	return m.ledger.ReleaseAll(ctx)
}
