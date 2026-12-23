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
	"strconv"
	"strings"
	"sync"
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
// interface and every relay is on the ledger, tagged with its bus index, in
// acquisition order, so a relay is released before its own members.
// relays holds the built relays by bus index for Run to start.
type Manager struct {
	host           Medium
	buses          []schema.Bus
	defaultBitrate int
	txQueueFrames  int
	restart        time.Duration
	rec            Recorder
	ledger         medium.Ledger

	mu     sync.Mutex
	relays map[int]*socketcan.Relay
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
	return &Manager{host: host, buses: buses, defaultBitrate: defaultBitrate, txQueueFrames: txQueueFrames, restart: restart, rec: rec, relays: map[int]*socketcan.Relay{}}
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

// Attach wires every bus with each member's namespace from netnsByNode and
// reports it; the relays start forwarding only when Run starts them. On any
// failure everything already wired is torn down, and a teardown failure is
// joined to the returned error.
func (m *Manager) Attach(ctx context.Context, netnsByNode map[string]string, report func(string)) error {
	for i, bus := range m.buses {
		if _, err := m.attachOne(ctx, i, bus, bus.Members, netnsByNode); err != nil {
			return errors.Join(fmt.Errorf("bus %d: %w", i, err), m.Teardown(ctx))
		}
		if report != nil {
			report(fmt.Sprintf("CAN bus %s wired: %s", bus.Name, strings.Join(bus.Members, ", ")))
		}
	}
	return nil
}

// attachOne wires bus index between members: a vcan interface and a socket
// for each, then a relay over the sockets, built but not started. On failure it
// closes the sockets it opened and releases what it put on the ledger, so a
// bus is never left half-wired; a release failure is joined to the error.
func (m *Manager) attachOne(ctx context.Context, index int, bus schema.Bus, members []string, netnsByNode map[string]string) (*socketcan.Relay, error) {
	iface := busIface(index)
	conns := make([]socketcan.Conn, 0, len(members))
	for _, node := range members {
		conn, err := m.attachMember(ctx, index, iface, node, netnsByNode)
		if err != nil {
			for _, c := range conns {
				_ = c.Close()
			}
			return nil, errors.Join(err, m.releaseBus(ctx, index))
		}
		conns = append(conns, conn)
	}

	// The relay owns the sockets from here: Stop closes them.
	relay := socketcan.NewRelay(ctx, conns, m.bitrate(bus), m.txQueueFrames, m.restart, m.tap(bus, members))
	m.mu.Lock()
	m.relays[index] = relay
	m.mu.Unlock()
	m.ledger.Add(medium.Resource{Tag: index, Release: func(context.Context) error { return relay.Stop() }})
	return relay, nil
}

// attachMember creates iface in node's namespace, records its removal on the
// ledger under bus index, and opens a socket on it. It fails when node has no
// namespace in netnsByNode or the Medium fails.
func (m *Manager) attachMember(ctx context.Context, index int, iface, node string, netnsByNode map[string]string) (socketcan.Conn, error) {
	netnsPath, ok := netnsByNode[node]
	if !ok {
		return nil, fmt.Errorf("no network namespace for node %q", node)
	}
	if err := m.host.CreateInterface(ctx, netnsPath, iface); err != nil {
		return nil, fmt.Errorf("node %q: %w", node, err)
	}
	m.ledger.Add(medium.Resource{Tag: index, Release: func(ctx context.Context) error { return m.host.RemoveInterface(ctx, netnsPath, iface) }})
	conn, err := m.host.OpenSocket(ctx, netnsPath, iface)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", node, err)
	}
	return conn, nil
}

// releaseBus releases every ledger resource of bus index and forgets its
// relay.
func (m *Manager) releaseBus(ctx context.Context, index int) error {
	m.mu.Lock()
	delete(m.relays, index)
	m.mu.Unlock()
	return m.ledger.ReleaseMatching(ctx, func(tag any) bool {
		v, ok := tag.(int)
		return ok && v == index
	})
}

// RemoveNodeBuses tears down every bus node belongs to, whole: a relay
// cannot swap one member's socket, so every member's interface goes too. It
// returns those buses' indices for AttachBuses and the deduplicated members
// whose namespaces the caller must resolve again.
func (m *Manager) RemoveNodeBuses(ctx context.Context, node string) (busIdx []int, members []string, err error) {
	seen := make(map[string]struct{})
	for i, bus := range m.buses {
		if !slices.Contains(bus.Members, node) {
			continue
		}
		busIdx = append(busIdx, i)
		for _, member := range bus.Members {
			if _, ok := seen[member]; ok {
				continue
			}
			seen[member] = struct{}{}
			members = append(members, member)
		}
	}
	for _, i := range busIdx {
		if releaseErr := m.releaseBus(ctx, i); releaseErr != nil && err == nil {
			err = releaseErr
		}
	}
	return busIdx, members, err
}

// AttachBuses rebuilds the buses busIdx (as returned by RemoveNodeBuses)
// between the members that are running, those in netnsByNode, and starts each
// relay at once, since no later Run will. A bus with no running member stays
// down; a member left out joins again when its own restart rebuilds the bus.
// Every bus is tried and the errors are joined.
func (m *Manager) AttachBuses(ctx context.Context, busIdx []int, netnsByNode map[string]string) error {
	var errs []error
	for _, i := range busIdx {
		running := slices.DeleteFunc(slices.Clone(m.buses[i].Members), func(node string) bool {
			_, ok := netnsByNode[node]
			return !ok
		})
		if len(running) == 0 {
			continue
		}
		relay, err := m.attachOne(ctx, i, m.buses[i], running, netnsByNode)
		if err != nil {
			errs = append(errs, fmt.Errorf("bus %d: %w", i, err))
			continue
		}
		relay.Start()
	}
	return errors.Join(errs...)
}

// Run starts every relay Attach built and blocks until ctx is cancelled,
// returning nil. A relay logs a member's read failure without reporting it,
// so Run ends only with ctx.
func (m *Manager) Run(ctx context.Context) error {
	m.mu.Lock()
	relays := slices.Collect(maps.Values(m.relays))
	m.mu.Unlock()
	for _, r := range relays {
		r.Start()
	}
	<-ctx.Done()
	return nil
}

// bitrate is the bit rate bus runs at: its authored one, or the configured
// default when the scenario authors none.
func (m *Manager) bitrate(bus schema.Bus) int {
	if bus.CAN != nil {
		return bus.CAN.Bitrate
	}
	return m.defaultBitrate
}

// busIface names bus index's interface; it is local to each member's
// namespace, so the numbering never collides across nodes.
func busIface(index int) string {
	return "vcan" + strconv.Itoa(index)
}

// Teardown stops every relay and removes every interface, in reverse
// acquisition order, best-effort, returning the first error.
func (m *Manager) Teardown(ctx context.Context) error {
	err := m.ledger.ReleaseAll(ctx)
	m.mu.Lock()
	clear(m.relays)
	m.mu.Unlock()
	return err
}
