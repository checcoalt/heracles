package canbus

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/adapters/socketcan"
	"heracles/backend/domain/medium"
	"heracles/backend/schema"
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
	// openAtRemove counts the sockets open at each removal
	openAtRemove []int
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
	open := 0
	for _, c := range f.opened {
		if !c.closed() {
			open++
		}
	}
	f.openAtRemove = append(f.openAtRemove, open)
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

// on returns members, each by its interface iface.
func on(iface string, nodes ...string) []schema.Endpoint {
	out := make([]schema.Endpoint, len(nodes))
	for i, n := range nodes {
		out[i] = schema.Endpoint{Node: n, Iface: iface}
	}
	return out
}

// twoBuses is bus 0 joining a and b, and bus 1 joining b and c.
func twoBuses() []schema.Bus {
	return []schema.Bus{
		{Name: "can0", Members: on("vcan0", "a", "b")},
		{Name: "can1", Members: on("vcan1", "b", "c")},
	}
}

// netnsABC maps nodes a, b, c and d to their namespaces.
var netnsABC = map[string]string{"a": "/ns/a", "b": "/ns/b", "c": "/ns/c", "d": "/ns/d"}

// discard is a report nobody reads.
func discard(string) {}

// TestAttachCreatesInterfaceAndOpensSocketPerMember creates one interface and
// one socket per member, under the name the member gives, and reports each bus wired.
func TestAttachCreatesInterfaceAndOpensSocketPerMember(t *testing.T) {
	host := newFakeMedium()
	mgr := NewManager(host, nil, twoBuses(), nil)
	var reported []string
	if err := faultErr(mgr.Attach(t.Context(), netnsABC, func(msg string) { reported = append(reported, msg) })); err != nil {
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
}

// TestFreeInterfaceIsMadeWithoutABus makes a CAN interface no bus joins, with no socket on
// it, beside a member's of the same node, once, and again after its node's detach; it
// passes by the wired interfaces.
func TestFreeInterfaceIsMadeWithoutABus(t *testing.T) {
	host := newFakeMedium()
	nodes := []schema.Node{{Name: "a", Interfaces: []schema.Interface{{Name: "eth1"}, {Name: "vcan0", CAN: true}, {Name: "spare", CAN: true}}}}
	mgr := NewManager(host, nodes, []schema.Bus{{Name: "can0", Members: on("vcan0", "a", "b")}}, nil)
	var reported []string
	attach := func() {
		t.Helper()
		if err := faultErr(mgr.Attach(t.Context(), map[string]string{"a": "/ns/a"}, func(msg string) { reported = append(reported, msg) })); err != nil {
			t.Fatalf("Attach: %v", err)
		}
	}
	attach()
	attach()
	up := []call{{"create", "/ns/a", "vcan0"}, {"open", "/ns/a", "vcan0"}, {"create", "/ns/a", "spare"}}
	if !slices.Equal(host.calls, up) || !slices.Equal(reported, []string{"CAN bus can0 wired: a", "interface a:spare created, no bus"}) {
		t.Fatalf("calls = %+v, reported %q; want %+v", host.calls, reported, up)
	}
	if err := faultErr(mgr.DetachNode(t.Context(), "a", nil)); err != nil {
		t.Fatalf("DetachNode: %v", err)
	}
	host.createErrs[key("/ns/a", "spare")] = true
	if faults := mgr.Attach(t.Context(), map[string]string{"a": "/ns/a"}, discard); len(faults) != 1 || faults[0].Err.Error() != "interface a:spare: create failed" {
		t.Fatalf("Attach = %+v, want the spare interface's fault", faults)
	}
	delete(host.createErrs, key("/ns/a", "spare"))
	attach()
	if err := mgr.Teardown(t.Context()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	if got, want := host.opsFor("remove"), []call{{"remove", "/ns/a", "spare"}, {"remove", "/ns/a", "vcan0"}, {"remove", "/ns/a", "spare"}, {"remove", "/ns/a", "vcan0"}}; !slices.Equal(got, want) {
		t.Fatalf("removed = %+v, want %+v", got, want)
	}
}

// TestTeardownAfterAFailedAttach leaves no interface, socket or relay behind
// when a member cannot be wired, whatever step fails.
func TestTeardownAfterAFailedAttach(t *testing.T) {
	cases := []struct {
		name        string
		fail        func(*fakeMedium)
		wantErr     string
		wantRemoved []call
		wantOpened  int
	}{
		{
			name:    "interface creation fails",
			fail:    func(f *fakeMedium) { f.createErrs[key("/ns/c", "vcan1")] = true },
			wantErr: `interface c:vcan1: create failed`,
			wantRemoved: []call{
				{"remove", "/ns/b", "vcan1"},
				{"remove", "/ns/b", "vcan0"},
				{"remove", "/ns/a", "vcan0"},
			},
			wantOpened: 3,
		},
		{
			name:    "socket open fails",
			fail:    func(f *fakeMedium) { f.openErrs[key("/ns/b", "vcan0")] = true },
			wantErr: `interface b:vcan0: open failed`,
			wantRemoved: []call{
				{"remove", "/ns/b", "vcan0"},
				{"remove", "/ns/c", "vcan1"},
				{"remove", "/ns/b", "vcan1"},
				{"remove", "/ns/a", "vcan0"},
			},
			wantOpened: 3,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := newFakeMedium()
			tc.fail(host)
			mgr := NewManager(host, nil, twoBuses(), nil)

			err := faultErr(mgr.Attach(t.Context(), netnsABC, discard))
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("Attach error = %v, want %q", err, tc.wantErr)
			}
			if err := mgr.Teardown(t.Context()); err != nil {
				t.Fatalf("Teardown: %v", err)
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
		{name: "failing member rollback", remove: key("/ns/c", "vcan1")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := newFakeMedium()
			host.openErrs[key("/ns/c", "vcan1")] = true
			host.removeErrs[tc.remove] = true
			mgr := NewManager(host, nil, twoBuses(), nil)

			err := faultErr(mgr.Attach(t.Context(), netnsABC, discard))
			if !errors.Is(err, errRemove) || !strings.Contains(err.Error(), "open failed") {
				t.Fatalf("Attach error = %v, want both the open and the remove failure", err)
			}
		})
	}
}

// TestTeardownReleasesInReverseOnce stops the relays before the first interface goes,
// removes interfaces in reverse acquisition order, and does nothing the
// second time.
func TestTeardownReleasesInReverseOnce(t *testing.T) {
	host := newFakeMedium()
	mgr := NewManager(host, nil, twoBuses(), nil)
	if err := faultErr(mgr.Attach(t.Context(), netnsABC, discard)); err != nil {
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
	if slices.Max(host.openAtRemove) != 0 {
		t.Fatalf("sockets open at each removal = %v, want every bus stopped first", host.openAtRemove)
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
	mgr := NewManager(host, nil, twoBuses(), nil)
	if err := faultErr(mgr.Attach(t.Context(), netnsABC, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}

	if err := mgr.Teardown(t.Context()); !errors.Is(err, errRemove) {
		t.Fatalf("Teardown error = %v, want %v", err, errRemove)
	}
	if got := host.opsFor("remove"); len(got) != 4 {
		t.Fatalf("removed = %+v, want all 4 interfaces attempted", got)
	}
}

// TestAttachedBusCarriesFrames carries a member's frame to the recorder as
// soon as the bus is attached.
func TestAttachedBusCarriesFrames(t *testing.T) {
	host := newFakeMedium()
	rec := newFrameRecorder()
	buses := []schema.Bus{{Name: "can0", Members: on("vcan0", "a", "b")}}
	mgr := NewManager(host, nil, buses, rec)
	if err := faultErr(mgr.Attach(t.Context(), netnsABC, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })

	host.conn(0).in <- [socketcan.FrameSize]byte{}
	expectFrame(t, rec, "a")
}

// without returns netnsABC without nodes.
func without(nodes ...string) map[string]string {
	out := maps.Clone(netnsABC)
	for _, n := range nodes {
		delete(out, n)
	}
	return out
}

// TestDetachNodeTakesItOffItsBuses checks a node that ended is off each of its buses, its
// sockets closed and its interfaces gone, and that nothing of the other members is touched.
func TestDetachNodeTakesItOffItsBuses(t *testing.T) {
	cases := []struct {
		name, node  string
		wantRemoved []call
		wantClosed  []int // of the sockets of a and b on vcan0, b and c on vcan1
	}{
		{"node on one bus", "a", []call{{"remove", "/ns/a", "vcan0"}}, []int{0}},
		{"node on two buses", "b", []call{{"remove", "/ns/b", "vcan1"}, {"remove", "/ns/b", "vcan0"}}, []int{1, 2}},
		{"node on no bus", "d", nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := newFakeMedium()
			mgr := NewManager(host, nil, twoBuses(), nil)
			if err := faultErr(mgr.Attach(t.Context(), netnsABC, discard)); err != nil {
				t.Fatalf("Attach: %v", err)
			}
			t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })
			attached := len(host.calls)
			for range 2 {
				if err := faultErr(mgr.DetachNode(t.Context(), tc.node, without(tc.node))); err != nil {
					t.Fatalf("DetachNode: %v", err)
				}
			}
			if got := host.calls[attached:]; !slices.Equal(got, tc.wantRemoved) {
				t.Fatalf("calls = %+v, want %+v", got, tc.wantRemoved)
			}
			for i, c := range host.opened {
				if c.closed() != slices.Contains(tc.wantClosed, i) {
					t.Fatalf("socket %d closed = %v, want closed %v alone", i, c.closed(), tc.wantClosed)
				}
			}
		})
	}
}

// TestDetachFailureIsRetried returns a failed removal as the fault of the node that ended, and
// tries it again before the node is back on the bus, which it stays off until that works.
func TestDetachFailureIsRetried(t *testing.T) {
	host := newFakeMedium()
	host.removeErrs[key("/ns/a", "vcan0")] = true
	mgr := NewManager(host, nil, twoBuses(), nil)
	if err := faultErr(mgr.Attach(t.Context(), netnsABC, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })
	attached := len(host.calls)
	back := map[string]string{"a": "/ns/a2", "b": "/ns/b"}
	for what, faults := range map[string][]medium.Fault{
		"DetachNode": mgr.DetachNode(t.Context(), "a", without("a")),
		"Attach":     mgr.Attach(t.Context(), back, discard),
	} {
		if len(faults) != 1 || !errors.Is(faults[0].Err, errRemove) || !reflect.DeepEqual(faults[0].Nodes, []string{"a"}) {
			t.Fatalf("%s = %+v, want a's fault, %v", what, faults, errRemove)
		}
	}
	delete(host.removeErrs, key("/ns/a", "vcan0"))
	if err := faultErr(mgr.Attach(t.Context(), back, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	remove := call{"remove", "/ns/a", "vcan0"}
	if got, want := host.calls[attached:], []call{remove, remove, remove, {"create", "/ns/a2", "vcan0"}, {"open", "/ns/a2", "vcan0"}}; !slices.Equal(got, want) {
		t.Fatalf("calls = %+v, want %+v", got, want)
	}
}

// TestAttachKeepsAMemberNobodyDetached checks a member whose namespace is not given, as
// when it cannot be read, stays on a bus that another joins.
func TestAttachKeepsAMemberNobodyDetached(t *testing.T) {
	host := newFakeMedium()
	mgr := NewManager(host, nil, twoBuses(), nil)
	t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })
	if err := faultErr(mgr.Attach(t.Context(), map[string]string{"b": "/ns/b", "c": "/ns/c"}, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	attached := len(host.calls)
	if err := faultErr(mgr.Attach(t.Context(), map[string]string{"a": "/ns/a"}, discard)); err != nil {
		t.Fatalf("second Attach: %v", err)
	}
	if got, want := host.calls[attached:], []call{{"create", "/ns/a", "vcan0"}, {"open", "/ns/a", "vcan0"}}; !slices.Equal(got, want) {
		t.Fatalf("calls = %+v, want a alone to join", got)
	}
	if host.conn(0).closed() {
		t.Fatal("b lost its socket")
	}
}

// TestNodeBackOnItsBus puts a member on its bus again, detached and back at the same path or
// in a new namespace with no detach, and it carries frames there; the other keeps its socket, and one more
// Attach does nothing.
func TestNodeBackOnItsBus(t *testing.T) {
	for back, detached := range map[string]bool{"/ns/a": true, "/ns/a2": false} {
		host := newFakeMedium()
		rec := newFrameRecorder()
		buses := []schema.Bus{{Name: "can0", Members: on("vcan0", "a", "b")}}
		mgr := NewManager(host, nil, buses, rec)
		t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })
		if err := faultErr(mgr.Attach(t.Context(), netnsABC, discard)); err != nil {
			t.Fatalf("Attach: %v", err)
		}
		if detached {
			if err := faultErr(mgr.DetachNode(t.Context(), "a", without("a"))); err != nil {
				t.Fatalf("DetachNode: %v", err)
			}
		}
		var reported []string
		for range 2 {
			if err := faultErr(mgr.Attach(t.Context(), map[string]string{"a": back, "b": "/ns/b"}, func(msg string) { reported = append(reported, msg) })); err != nil {
				t.Fatalf("Attach: %v", err)
			}
		}
		if want := []string{"CAN bus can0 wired: a"}; !slices.Equal(reported, want) {
			t.Fatalf("reported %q, want %q", reported, want)
		}
		want := []call{{"remove", "/ns/a", "vcan0"}, {"create", back, "vcan0"}, {"open", back, "vcan0"}}
		if got := host.calls[4:]; !slices.Equal(got, want) {
			t.Fatalf("calls = %+v, want %+v", got, want)
		}
		host.conn(2).in <- [socketcan.FrameSize]byte{}
		expectFrame(t, rec, "a")
		host.conn(1).in <- [socketcan.FrameSize]byte{}
		expectFrame(t, rec, "b")
	}
}

// TestAttachWithAMemberDown wires a bus between its running members, naming
// each sender right though the first member is missing, and takes in the
// missing ones once they run.
func TestAttachWithAMemberDown(t *testing.T) {
	host := newFakeMedium()
	rec := newFrameRecorder()
	buses := []schema.Bus{
		{Name: "can0", Members: on("vcan0", "a", "b", "c")},
		{Name: "can1", Members: on("vcan1", "a", "d")},
	}
	mgr := NewManager(host, nil, buses, rec)
	t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })

	if err := faultErr(mgr.Attach(t.Context(), map[string]string{"b": "/ns/b", "c": "/ns/c"}, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if got, want := host.opsFor("create"), []call{{"create", "/ns/b", "vcan0"}, {"create", "/ns/c", "vcan0"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("wired = %+v, want %+v", got, want)
	}
	host.conn(0).in <- [socketcan.FrameSize]byte{}
	expectFrame(t, rec, "b")

	if err := faultErr(mgr.Attach(t.Context(), netnsABC, discard)); err != nil {
		t.Fatalf("Attach with every member: %v", err)
	}
	if got, want := host.opsFor("create")[2:], []call{{"create", "/ns/a", "vcan0"}, {"create", "/ns/a", "vcan1"}, {"create", "/ns/d", "vcan1"}}; !slices.Equal(got, want) {
		t.Fatalf("wired = %+v, want %+v", got, want)
	}
}

// TestFailedMemberLeavesTheOthersOnTheBus names the member that cannot be reached, wires
// the bus between the others, which it carries frames for, and tries that member alone
// again at the next Attach.
func TestFailedMemberLeavesTheOthersOnTheBus(t *testing.T) {
	host := newFakeMedium()
	host.createErrs[key("/ns/b", "vcan0")] = true
	rec := newFrameRecorder()
	buses := []schema.Bus{{Name: "can0", Members: on("vcan0", "a", "b", "c")}}
	mgr := NewManager(host, nil, buses, rec)
	t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })
	faults := mgr.Attach(t.Context(), netnsABC, discard)
	if len(faults) != 1 || faults[0].Err.Error() != `interface b:vcan0: create failed` || !reflect.DeepEqual(faults[0].Nodes, []string{"b"}) {
		t.Fatalf("Attach = %+v, want b's fault", faults)
	}
	host.conn(1).in <- [socketcan.FrameSize]byte{}
	expectFrame(t, rec, "c")
	host.createErrs = nil
	before := len(host.calls)
	again := mgr.Attach(t.Context(), netnsABC, discard)
	if want := []call{{"create", "/ns/b", "vcan0"}, {"open", "/ns/b", "vcan0"}}; len(again) != 0 || !slices.Equal(host.calls[before:], want) {
		t.Fatalf("second Attach = %+v, calls %+v; want b alone tried again", again, host.calls[before:])
	}
}

// TestBitrateAuthoredOrDefault runs a bus at its authored bitrate, or at the
// default when it authors none.
func TestBitrateAuthoredOrDefault(t *testing.T) {
	cases := []struct {
		name string
		bus  schema.Bus
		want int
	}{
		{"authored", schema.Bus{Bitrate: 125_000}, 125_000},
		{"default", schema.Bus{}, schema.DefaultCANBitrate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := bitrate(tc.bus); got != tc.want {
				t.Fatalf("bitrate = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestTapReportsSenderByName reports a frame under its bus's name and its
// sender's node name, and builds no tap without a recorder.
func TestTapReportsSenderByName(t *testing.T) {
	rec := newFrameRecorder()
	bus := schema.Bus{Name: "can0", Members: on("vcan0", "ecu1", "ecu2")}
	NewManager(newFakeMedium(), nil, nil, rec).tap(bus)(time.Now(), 1, [socketcan.FrameSize]byte{})
	expectFrame(t, rec, "ecu2")

	if NewManager(newFakeMedium(), nil, nil, nil).tap(bus) != nil {
		t.Fatal("a manager without a recorder built a tap")
	}
}

// faultErr returns the errors of faults, joined, as the caller of a medium reads them.
func faultErr(faults []medium.Fault) error {
	var errs []error
	for _, f := range faults {
		errs = append(errs, f.Err)
	}
	return errors.Join(errs...)
}
