package canbus

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/adapters/socketcan"
	"heracles/backend/schema"
)

// testBitrate, testQueueFrames and testRestart are the [can] defaults every
// test Manager is built with.
const (
	testBitrate     = 500_000
	testQueueFrames = 16
	testRestart     = 100 * time.Millisecond
)

// errRemove is the error fakeMedium.RemoveInterface returns when told to fail.
var errRemove = errors.New("remove failed")

// fakeConn is an in-memory Conn: ReadFrame returns the frames sent on in,
// then blocks until Close.
type fakeConn struct {
	in   chan [socketcan.FrameSize]byte
	done chan struct{}
}

// newFakeConn returns an open fakeConn with nothing to read.
func newFakeConn() *fakeConn {
	return &fakeConn{in: make(chan [socketcan.FrameSize]byte, 1), done: make(chan struct{})}
}

// ReadFrame returns the next frame on in, or fails once the conn is closed.
func (f *fakeConn) ReadFrame() ([socketcan.FrameSize]byte, error) {
	select {
	case frame := <-f.in:
		return frame, nil
	case <-f.done:
		return [socketcan.FrameSize]byte{}, errors.New("closed")
	}
}

// WriteFrame accepts every frame.
func (f *fakeConn) WriteFrame([socketcan.FrameSize]byte) error { return nil }

// Close unblocks ReadFrame; closing twice is harmless.
func (f *fakeConn) Close() error {
	select {
	case <-f.done:
	default:
		close(f.done)
	}
	return nil
}

// closed reports whether Close ran.
func (f *fakeConn) closed() bool {
	select {
	case <-f.done:
		return true
	default:
		return false
	}
}

// call is one Medium invocation, in the order it happened.
type call struct {
	op        string
	netnsPath string
	iface     string
}

// fakeMedium records every call and fails the (netnsPath, iface) pairs its
// error maps name.
type fakeMedium struct {
	mu         sync.Mutex
	calls      []call
	createErrs map[string]bool
	openErrs   map[string]bool
	removeErrs map[string]bool
	opened     []*fakeConn
}

// newFakeMedium returns a fakeMedium that fails nothing.
func newFakeMedium() *fakeMedium {
	return &fakeMedium{createErrs: map[string]bool{}, openErrs: map[string]bool{}, removeErrs: map[string]bool{}}
}

// key indexes the error maps.
func key(netnsPath, iface string) string { return netnsPath + "|" + iface }

// CreateInterface records the call and fails it when createErrs says so.
func (f *fakeMedium) CreateInterface(_ context.Context, netnsPath, iface string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call{"create", netnsPath, iface})
	if f.createErrs[key(netnsPath, iface)] {
		return errors.New("create failed")
	}
	return nil
}

// RemoveInterface records the call and fails it when removeErrs says so.
func (f *fakeMedium) RemoveInterface(_ context.Context, netnsPath, iface string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call{"remove", netnsPath, iface})
	if f.removeErrs[key(netnsPath, iface)] {
		return errRemove
	}
	return nil
}

// OpenSocket records the call and returns a tracked fakeConn, or fails it
// when openErrs says so.
func (f *fakeMedium) OpenSocket(_ context.Context, netnsPath, iface string) (socketcan.Conn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call{"open", netnsPath, iface})
	if f.openErrs[key(netnsPath, iface)] {
		return nil, errors.New("open failed")
	}
	c := newFakeConn()
	f.opened = append(f.opened, c)
	return c, nil
}

// opsFor returns the recorded calls of one operation, in order.
func (f *fakeMedium) opsFor(op string) []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []call
	for _, c := range f.calls {
		if c.op == op {
			out = append(out, c)
		}
	}
	return out
}

// conn returns the i-th socket opened.
func (f *fakeMedium) conn(i int) *fakeConn {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opened[i]
}

// frameRecorder forwards each (bus, sender) it is told on got.
type frameRecorder struct {
	got chan [2]string
}

// newFrameRecorder returns a recorder with room for a few frames.
func newFrameRecorder() *frameRecorder {
	return &frameRecorder{got: make(chan [2]string, 8)}
}

// CANFrame records the bus and sender.
func (r *frameRecorder) CANFrame(bus, sender string, _ time.Time, _ [socketcan.FrameSize]byte) {
	r.got <- [2]string{bus, sender}
}

// expectFrame waits for the recorder to see a frame from sender on can0.
func expectFrame(t *testing.T, rec *frameRecorder, sender string) {
	t.Helper()
	select {
	case got := <-rec.got:
		if got != [2]string{"can0", sender} {
			t.Fatalf("recorded %v, want [can0 %s]", got, sender)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("no frame recorded from %s", sender)
	}
}

// expectNoFrame fails if the recorder sees a frame within a short window.
func expectNoFrame(t *testing.T, rec *frameRecorder) {
	t.Helper()
	select {
	case got := <-rec.got:
		t.Fatalf("recorded %v before the relay was started", got)
	case <-time.After(20 * time.Millisecond):
	}
}

// twoBuses is bus 0 joining a and b, and bus 1 joining b and c.
func twoBuses() []schema.Bus {
	return []schema.Bus{
		{Name: "can0", Kind: schema.BusKindCAN, Members: []string{"a", "b"}},
		{Name: "can1", Kind: schema.BusKindCAN, Members: []string{"b", "c"}},
	}
}

// netnsABC maps nodes a, b, c and d to their namespaces.
var netnsABC = map[string]string{"a": "/ns/a", "b": "/ns/b", "c": "/ns/c", "d": "/ns/d"}

// newTestManager returns a Manager over host and buses with the test defaults.
func newTestManager(host Medium, buses []schema.Bus, rec Recorder) *Manager {
	return NewManager(host, buses, testBitrate, testQueueFrames, testRestart, rec)
}

// TestAttachCreatesInterfaceAndOpensSocketPerMember creates one interface and
// one socket per member, numbered by bus, builds one relay per bus and
// reports each bus wired.
func TestAttachCreatesInterfaceAndOpensSocketPerMember(t *testing.T) {
	host := newFakeMedium()
	mgr := newTestManager(host, twoBuses(), nil)
	var reported []string
	if err := mgr.Attach(t.Context(), netnsABC, func(msg string) { reported = append(reported, msg) }); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if want := []string{"CAN bus can0 wired: a, b", "CAN bus can1 wired: b, c"}; !slices.Equal(reported, want) {
		t.Fatalf("reported %q, want %q", reported, want)
	}
	t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })

	want := []call{
		{"create", "/ns/a", "vcan0"},
		{"open", "/ns/a", "vcan0"},
		{"create", "/ns/b", "vcan0"},
		{"open", "/ns/b", "vcan0"},
		{"create", "/ns/b", "vcan1"},
		{"open", "/ns/b", "vcan1"},
		{"create", "/ns/c", "vcan1"},
		{"open", "/ns/c", "vcan1"},
	}
	if !reflect.DeepEqual(host.calls, want) {
		t.Fatalf("calls = %+v, want %+v", host.calls, want)
	}
	if len(mgr.relays) != 2 {
		t.Fatalf("relays = %d, want 2", len(mgr.relays))
	}
}

// TestAttachFailureRollsBack leaves no interface, socket or relay behind
// when a member cannot be wired, whatever step fails.
func TestAttachFailureRollsBack(t *testing.T) {
	cases := []struct {
		name        string
		netns       map[string]string
		fail        func(*fakeMedium)
		wantErr     string
		wantRemoved []call
		wantOpened  int
	}{
		{
			name:    "member without a namespace",
			netns:   map[string]string{"a": "/ns/a", "b": "/ns/b"},
			wantErr: `bus 1: no network namespace for node "c"`,
			wantRemoved: []call{
				{"remove", "/ns/b", "vcan1"},
				{"remove", "/ns/b", "vcan0"},
				{"remove", "/ns/a", "vcan0"},
			},
			wantOpened: 3,
		},
		{
			name:    "interface creation fails",
			netns:   netnsABC,
			fail:    func(f *fakeMedium) { f.createErrs[key("/ns/c", "vcan1")] = true },
			wantErr: `bus 1: node "c": create failed`,
			wantRemoved: []call{
				{"remove", "/ns/b", "vcan1"},
				{"remove", "/ns/b", "vcan0"},
				{"remove", "/ns/a", "vcan0"},
			},
			wantOpened: 3,
		},
		{
			name:    "socket open fails",
			netns:   netnsABC,
			fail:    func(f *fakeMedium) { f.openErrs[key("/ns/b", "vcan0")] = true },
			wantErr: `bus 0: node "b": open failed`,
			wantRemoved: []call{
				{"remove", "/ns/b", "vcan0"},
				{"remove", "/ns/a", "vcan0"},
			},
			wantOpened: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := newFakeMedium()
			if tc.fail != nil {
				tc.fail(host)
			}
			mgr := newTestManager(host, twoBuses(), nil)

			err := mgr.Attach(t.Context(), tc.netns, nil)
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("Attach error = %v, want %q", err, tc.wantErr)
			}
			if got := host.opsFor("remove"); !reflect.DeepEqual(got, tc.wantRemoved) {
				t.Fatalf("removed = %+v, want %+v", got, tc.wantRemoved)
			}
			if len(host.opened) != tc.wantOpened {
				t.Fatalf("opened %d sockets, want %d", len(host.opened), tc.wantOpened)
			}
			for i, c := range host.opened {
				if !c.closed() {
					t.Fatalf("socket %d left open", i)
				}
			}
			if len(mgr.relays) != 0 {
				t.Fatalf("relays after a failed Attach = %d, want 0", len(mgr.relays))
			}
		})
	}
}

// TestAttachReportsRollbackFailure returns the rollback's own error with the
// attach error, so an interface left on the host is not silent.
func TestAttachReportsRollbackFailure(t *testing.T) {
	cases := []struct {
		name   string
		remove string
	}{
		{name: "failing bus rollback", remove: key("/ns/b", "vcan1")},
		{name: "earlier bus teardown", remove: key("/ns/a", "vcan0")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := newFakeMedium()
			host.createErrs[key("/ns/c", "vcan1")] = true
			host.removeErrs[tc.remove] = true
			mgr := newTestManager(host, twoBuses(), nil)

			err := mgr.Attach(t.Context(), netnsABC, nil)
			if !errors.Is(err, errRemove) || !strings.Contains(err.Error(), "create failed") {
				t.Fatalf("Attach error = %v, want both the create and the remove failure", err)
			}
		})
	}
}

// TestTeardownReleasesInReverseOnce stops relays before their members,
// removes interfaces in reverse acquisition order, and does nothing the
// second time.
func TestTeardownReleasesInReverseOnce(t *testing.T) {
	host := newFakeMedium()
	mgr := newTestManager(host, twoBuses(), nil)
	if err := mgr.Attach(t.Context(), netnsABC, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}

	if err := mgr.Teardown(t.Context()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	want := []call{
		{"remove", "/ns/c", "vcan1"},
		{"remove", "/ns/b", "vcan1"},
		{"remove", "/ns/b", "vcan0"},
		{"remove", "/ns/a", "vcan0"},
	}
	if got := host.opsFor("remove"); !reflect.DeepEqual(got, want) {
		t.Fatalf("removed = %+v, want %+v", got, want)
	}
	for i, c := range host.opened {
		if !c.closed() {
			t.Fatalf("socket %d left open after Teardown", i)
		}
	}
	if len(mgr.relays) != 0 {
		t.Fatalf("relays after Teardown = %d, want 0", len(mgr.relays))
	}

	if err := mgr.Teardown(t.Context()); err != nil {
		t.Fatalf("second Teardown: %v", err)
	}
	if got := host.opsFor("remove"); len(got) != len(want) {
		t.Fatalf("second Teardown removed %d more interfaces, want 0", len(got)-len(want))
	}
}

// TestTeardownReturnsReleaseError reports a failed removal but still
// releases every other resource.
func TestTeardownReturnsReleaseError(t *testing.T) {
	host := newFakeMedium()
	host.removeErrs[key("/ns/b", "vcan1")] = true
	mgr := newTestManager(host, twoBuses(), nil)
	if err := mgr.Attach(t.Context(), netnsABC, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}

	if err := mgr.Teardown(t.Context()); !errors.Is(err, errRemove) {
		t.Fatalf("Teardown error = %v, want %v", err, errRemove)
	}
	if got := host.opsFor("remove"); len(got) != 4 {
		t.Fatalf("removed = %+v, want all 4 interfaces attempted", got)
	}
}

// TestRunStartsRelaysAndBlocksUntilCancelled carries no frame before Run,
// carries a member's frame to the recorder while Run is active, and returns
// nil once ctx is cancelled.
func TestRunStartsRelaysAndBlocksUntilCancelled(t *testing.T) {
	host := newFakeMedium()
	rec := newFrameRecorder()
	buses := []schema.Bus{{Name: "can0", Kind: schema.BusKindCAN, Members: []string{"a", "b"}}}
	mgr := newTestManager(host, buses, rec)
	if err := mgr.Attach(t.Context(), netnsABC, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })

	host.conn(0).in <- [socketcan.FrameSize]byte{}
	expectNoFrame(t, rec)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- mgr.Run(ctx) }()
	expectFrame(t, rec, "a")

	select {
	case err := <-done:
		t.Fatalf("Run returned %v before ctx was cancelled", err)
	default:
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v, want nil after cancel", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after ctx was cancelled")
	}
}

// TestRemoveNodeBusesSelectsTheNodesBuses returns every bus the node is on
// and their members once each, releasing only those buses.
func TestRemoveNodeBusesSelectsTheNodesBuses(t *testing.T) {
	cases := []struct {
		name        string
		node        string
		wantBuses   []int
		wantMembers []string
		wantRemoved []call
	}{
		{
			name:        "node on one bus",
			node:        "a",
			wantBuses:   []int{0},
			wantMembers: []string{"a", "b"},
			wantRemoved: []call{{"remove", "/ns/b", "vcan0"}, {"remove", "/ns/a", "vcan0"}},
		},
		{
			name:        "node on two buses",
			node:        "b",
			wantBuses:   []int{0, 1},
			wantMembers: []string{"a", "b", "c"},
			wantRemoved: []call{
				{"remove", "/ns/b", "vcan0"},
				{"remove", "/ns/a", "vcan0"},
				{"remove", "/ns/c", "vcan1"},
				{"remove", "/ns/b", "vcan1"},
			},
		},
		{
			name: "node on no bus",
			node: "ghost",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := newFakeMedium()
			mgr := newTestManager(host, twoBuses(), nil)
			if err := mgr.Attach(t.Context(), netnsABC, nil); err != nil {
				t.Fatalf("Attach: %v", err)
			}
			t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })

			busIdx, members, err := mgr.RemoveNodeBuses(t.Context(), tc.node)
			if err != nil {
				t.Fatalf("RemoveNodeBuses: %v", err)
			}
			if !reflect.DeepEqual(busIdx, tc.wantBuses) || !reflect.DeepEqual(members, tc.wantMembers) {
				t.Fatalf("busIdx, members = %v, %v, want %v, %v", busIdx, members, tc.wantBuses, tc.wantMembers)
			}
			if got := host.opsFor("remove"); !reflect.DeepEqual(got, tc.wantRemoved) {
				t.Fatalf("removed = %+v, want %+v", got, tc.wantRemoved)
			}
			if len(mgr.relays) != 2-len(tc.wantBuses) {
				t.Fatalf("relays left = %d, want %d", len(mgr.relays), 2-len(tc.wantBuses))
			}
		})
	}
}

// TestRemoveNodeBusesKeepsOtherBusesForTeardown leaves an unrelated bus on
// the ledger, so a later Teardown still removes it.
func TestRemoveNodeBusesKeepsOtherBusesForTeardown(t *testing.T) {
	host := newFakeMedium()
	buses := []schema.Bus{
		{Kind: schema.BusKindCAN, Members: []string{"a", "b"}},
		{Kind: schema.BusKindCAN, Members: []string{"c", "d"}},
	}
	mgr := newTestManager(host, buses, nil)
	if err := mgr.Attach(t.Context(), netnsABC, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if _, _, err := mgr.RemoveNodeBuses(t.Context(), "a"); err != nil {
		t.Fatalf("RemoveNodeBuses: %v", err)
	}
	if err := mgr.Teardown(t.Context()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	want := []call{{"remove", "/ns/d", "vcan1"}, {"remove", "/ns/c", "vcan1"}}
	if got := host.opsFor("remove")[2:]; !reflect.DeepEqual(got, want) {
		t.Fatalf("removed by Teardown = %+v, want %+v", got, want)
	}
}

// TestRemoveNodeBusesFailureKeepsItForTeardown returns a failed removal and
// leaves that interface on the ledger for Teardown to retry.
func TestRemoveNodeBusesFailureKeepsItForTeardown(t *testing.T) {
	host := newFakeMedium()
	host.removeErrs[key("/ns/a", "vcan0")] = true
	mgr := newTestManager(host, twoBuses(), nil)
	if err := mgr.Attach(t.Context(), netnsABC, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}

	busIdx, _, err := mgr.RemoveNodeBuses(t.Context(), "a")
	if !errors.Is(err, errRemove) || !reflect.DeepEqual(busIdx, []int{0}) {
		t.Fatalf("RemoveNodeBuses = %v, %v, want [0] and %v", busIdx, err, errRemove)
	}

	delete(host.removeErrs, key("/ns/a", "vcan0"))
	if err := mgr.Teardown(t.Context()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	want := []call{{"remove", "/ns/c", "vcan1"}, {"remove", "/ns/b", "vcan1"}, {"remove", "/ns/a", "vcan0"}}
	if got := host.opsFor("remove")[2:]; !reflect.DeepEqual(got, want) {
		t.Fatalf("removed by Teardown = %+v, want %+v", got, want)
	}
}

// TestAttachBusesRewiresAndStartsBuses rebuilds a removed bus, every member
// included, through the fresh namespaces, and starts its relay without Run.
func TestAttachBusesRewiresAndStartsBuses(t *testing.T) {
	host := newFakeMedium()
	rec := newFrameRecorder()
	buses := []schema.Bus{{Name: "can0", Kind: schema.BusKindCAN, Members: []string{"a", "b"}}}
	mgr := newTestManager(host, buses, rec)
	if err := mgr.Attach(t.Context(), netnsABC, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })
	busIdx, _, err := mgr.RemoveNodeBuses(t.Context(), "a")
	if err != nil {
		t.Fatalf("RemoveNodeBuses: %v", err)
	}

	if err := mgr.AttachBuses(t.Context(), busIdx, map[string]string{"a": "/ns/a2", "b": "/ns/b"}); err != nil {
		t.Fatalf("AttachBuses: %v", err)
	}
	want := []call{{"create", "/ns/a2", "vcan0"}, {"create", "/ns/b", "vcan0"}}
	if got := host.opsFor("create")[2:]; !reflect.DeepEqual(got, want) {
		t.Fatalf("rewired = %+v, want %+v", got, want)
	}
	host.conn(3).in <- [socketcan.FrameSize]byte{}
	expectFrame(t, rec, "b")
}

// TestAttachBusesWithAMemberDown rebuilds a bus between its running members,
// naming each sender right though the first member is missing, leaves down a
// bus with none, and takes the missing member back once it runs again.
func TestAttachBusesWithAMemberDown(t *testing.T) {
	host := newFakeMedium()
	rec := newFrameRecorder()
	buses := []schema.Bus{
		{Name: "can0", Kind: schema.BusKindCAN, Members: []string{"a", "b", "c"}},
		{Name: "can1", Kind: schema.BusKindCAN, Members: []string{"a", "d"}},
	}
	mgr := newTestManager(host, buses, rec)
	t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })

	if err := mgr.AttachBuses(t.Context(), []int{0, 1}, map[string]string{"b": "/ns/b", "c": "/ns/c"}); err != nil {
		t.Fatalf("AttachBuses: %v", err)
	}
	if got, want := host.opsFor("create"), []call{{"create", "/ns/b", "vcan0"}, {"create", "/ns/c", "vcan0"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("wired = %+v, want %+v", got, want)
	}
	host.conn(0).in <- [socketcan.FrameSize]byte{}
	expectFrame(t, rec, "b")

	busIdx, _, err := mgr.RemoveNodeBuses(t.Context(), "a")
	if err != nil {
		t.Fatalf("RemoveNodeBuses: %v", err)
	}
	if err := mgr.AttachBuses(t.Context(), busIdx, map[string]string{"a": "/ns/a", "b": "/ns/b", "c": "/ns/c", "d": "/ns/d"}); err != nil {
		t.Fatalf("AttachBuses with every member: %v", err)
	}
	if got := len(host.opsFor("create")) - 2; got != 5 {
		t.Fatalf("wired %d interfaces, want the five of both buses", got)
	}
}

// TestAttachBusesFailureReleasesThePartialBus leaves no interface or relay
// of a bus whose rebuild fails, and nothing for Teardown to release twice.
func TestAttachBusesFailureReleasesThePartialBus(t *testing.T) {
	host := newFakeMedium()
	buses := []schema.Bus{{Kind: schema.BusKindCAN, Members: []string{"a", "b"}}}
	mgr := newTestManager(host, buses, nil)
	if err := mgr.Attach(t.Context(), netnsABC, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	busIdx, _, err := mgr.RemoveNodeBuses(t.Context(), "a")
	if err != nil {
		t.Fatalf("RemoveNodeBuses: %v", err)
	}
	host.createErrs[key("/ns/b", "vcan0")] = true
	before := len(host.opsFor("remove"))

	err = mgr.AttachBuses(t.Context(), busIdx, map[string]string{"a": "/ns/a2", "b": "/ns/b"})
	if err == nil || err.Error() != `bus 0: node "b": create failed` {
		t.Fatalf("AttachBuses error = %v", err)
	}
	if got := host.opsFor("remove")[before:]; !reflect.DeepEqual(got, []call{{"remove", "/ns/a2", "vcan0"}}) {
		t.Fatalf("removed after a failed rebuild = %+v", got)
	}
	if len(mgr.relays) != 0 {
		t.Fatalf("relays after a failed rebuild = %d, want 0", len(mgr.relays))
	}
	if err := mgr.Teardown(t.Context()); err != nil || len(host.opsFor("remove")) != before+1 {
		t.Fatalf("Teardown after a failed rebuild released again: %v", err)
	}
}

// TestBitrateAuthoredOrDefault runs a bus at its authored bitrate, or at the
// configured default when it authors none.
func TestBitrateAuthoredOrDefault(t *testing.T) {
	cases := []struct {
		name string
		bus  schema.Bus
		want int
	}{
		{"authored", schema.Bus{Kind: schema.BusKindCAN, CAN: &schema.CANBus{Bitrate: 125_000}}, 125_000},
		{"default", schema.Bus{Kind: schema.BusKindCAN}, testBitrate},
	}
	m := newTestManager(newFakeMedium(), nil, nil)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := m.bitrate(tc.bus); got != tc.want {
				t.Fatalf("bitrate = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestTapReportsSenderByName reports a frame under its bus's name and its
// sender's node name, and builds no tap without a recorder.
func TestTapReportsSenderByName(t *testing.T) {
	rec := newFrameRecorder()
	bus := schema.Bus{Name: "can0", Kind: schema.BusKindCAN, Members: []string{"ecu1", "ecu2"}}
	newTestManager(newFakeMedium(), nil, rec).tap(bus, bus.Members)(time.Now(), 1, [socketcan.FrameSize]byte{})
	expectFrame(t, rec, "ecu2")

	if newTestManager(newFakeMedium(), nil, nil).tap(bus, bus.Members) != nil {
		t.Fatal("a manager without a recorder built a tap")
	}
}
