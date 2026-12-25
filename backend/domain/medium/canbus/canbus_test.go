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

// discard is a report nobody reads.
func discard(string) {}

// TestAttachCreatesInterfaceAndOpensSocketPerMember creates one interface and
// one socket per member, numbered by bus, and reports each bus wired.
func TestAttachCreatesInterfaceAndOpensSocketPerMember(t *testing.T) {
	host := newFakeMedium()
	mgr := newTestManager(host, twoBuses(), nil)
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
			fail:    func(f *fakeMedium) { f.openErrs[key("/ns/b", "vcan0")] = true },
			wantErr: `bus 0: node "b": open failed`,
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
			mgr := newTestManager(host, twoBuses(), nil)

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
			mgr := newTestManager(host, twoBuses(), nil)

			err := faultErr(mgr.Attach(t.Context(), netnsABC, discard))
			if !errors.Is(err, errRemove) || !strings.Contains(err.Error(), "open failed") {
				t.Fatalf("Attach error = %v, want both the open and the remove failure", err)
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
	for i, c := range host.opened {
		if !c.closed() {
			t.Fatalf("socket %d left open after Teardown", i)
		}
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
	buses := []schema.Bus{{Name: "can0", Kind: schema.BusKindCAN, Members: []string{"a", "b"}}}
	mgr := newTestManager(host, buses, rec)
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

// TestDetachNodeTakesItOffItsBuses checks each bus of a node that ended is taken down,
// newest interface first, and wired again between the members that run, while the
// other buses are left alone.
func TestDetachNodeTakesItOffItsBuses(t *testing.T) {
	cases := []struct {
		name, node  string
		wantRemoved []call
		wantCreated []call
	}{
		{"node on one bus", "a", []call{{"remove", "/ns/b", "vcan0"}, {"remove", "/ns/a", "vcan0"}}, []call{{"create", "/ns/b", "vcan0"}}},
		{"node on two buses", "b",
			[]call{{"remove", "/ns/b", "vcan0"}, {"remove", "/ns/a", "vcan0"}, {"remove", "/ns/c", "vcan1"}, {"remove", "/ns/b", "vcan1"}},
			[]call{{"create", "/ns/a", "vcan0"}, {"create", "/ns/c", "vcan1"}}},
		{"node on no bus", "d", nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := newFakeMedium()
			mgr := newTestManager(host, twoBuses(), nil)
			if err := faultErr(mgr.Attach(t.Context(), netnsABC, discard)); err != nil {
				t.Fatalf("Attach: %v", err)
			}
			t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })
			if err := faultErr(nil, mgr.DetachNode(t.Context(), tc.node, without(tc.node))); err != nil {
				t.Fatalf("DetachNode: %v", err)
			}
			if got := host.opsFor("remove"); !reflect.DeepEqual(got, tc.wantRemoved) {
				t.Fatalf("removed = %+v, want %+v", got, tc.wantRemoved)
			}
			if got := host.opsFor("create")[4:]; len(got) != len(tc.wantCreated) || len(got) > 0 && !reflect.DeepEqual(got, tc.wantCreated) {
				t.Fatalf("created = %+v, want %+v", got, tc.wantCreated)
			}
		})
	}
}

// TestDetachFailureIsRetried returns a failed removal as the fault of the node that ended,
// leaves the others on the bus, and tries it again when the bus is next wired.
func TestDetachFailureIsRetried(t *testing.T) {
	host := newFakeMedium()
	host.removeErrs[key("/ns/a", "vcan0")] = true
	mgr := newTestManager(host, twoBuses(), nil)
	if err := faultErr(mgr.Attach(t.Context(), netnsABC, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })
	faults := mgr.DetachNode(t.Context(), "a", without("a"))
	if len(faults) != 1 || !errors.Is(faults[0].Err, errRemove) || !reflect.DeepEqual(faults[0].Nodes, []string{"a"}) {
		t.Fatalf("DetachNode = %+v, want a's fault, %v", faults, errRemove)
	}
	if got, want := host.opsFor("create")[4:], []call{{"create", "/ns/b", "vcan0"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("created after the detach = %+v, want %+v", got, want)
	}
	delete(host.removeErrs, key("/ns/a", "vcan0"))
	if err := faultErr(mgr.Attach(t.Context(), map[string]string{"a": "/ns/a2", "b": "/ns/b"}, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if got, want := host.opsFor("remove")[2:], []call{{"remove", "/ns/b", "vcan0"}, {"remove", "/ns/a", "vcan0"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("removed by the second try = %+v, want %+v", got, want)
	}
}

// TestAttachKeepsAMemberNobodyDetached checks a member whose namespace is not given, as
// when it cannot be read, stays on a bus that another joins, and that a DetachNode
// leaves the buses of other nodes alone.
func TestAttachKeepsAMemberNobodyDetached(t *testing.T) {
	host := newFakeMedium()
	mgr := newTestManager(host, twoBuses(), nil)
	t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })
	if err := faultErr(mgr.Attach(t.Context(), map[string]string{"b": "/ns/b", "c": "/ns/c"}, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if err := faultErr(mgr.Attach(t.Context(), map[string]string{"a": "/ns/a"}, discard)); err != nil {
		t.Fatalf("second Attach: %v", err)
	}
	if got, want := host.opsFor("create")[3:], []call{{"create", "/ns/a", "vcan0"}, {"create", "/ns/b", "vcan0"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("wired = %+v, want a and b on the first bus alone", got)
	}
	before := len(host.calls)
	if err := faultErr(nil, mgr.DetachNode(t.Context(), "d", nil)); err != nil || len(host.calls) != before {
		t.Fatalf("DetachNode(d) = %v with calls %+v, want nothing touched", err, host.calls[before:])
	}
}

// TestNodeBackOnItsBus wires a bus again, every member included, through the namespace
// of the one that came back, and it carries frames; one more Attach does nothing.
func TestNodeBackOnItsBus(t *testing.T) {
	host := newFakeMedium()
	rec := newFrameRecorder()
	buses := []schema.Bus{{Name: "can0", Kind: schema.BusKindCAN, Members: []string{"a", "b"}}}
	mgr := newTestManager(host, buses, rec)
	if err := faultErr(mgr.Attach(t.Context(), netnsABC, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })
	if err := faultErr(nil, mgr.DetachNode(t.Context(), "a", without("a"))); err != nil {
		t.Fatalf("DetachNode: %v", err)
	}
	for range 2 {
		if err := faultErr(mgr.Attach(t.Context(), map[string]string{"a": "/ns/a2", "b": "/ns/b"}, discard)); err != nil {
			t.Fatalf("Attach: %v", err)
		}
	}
	want := []call{{"create", "/ns/b", "vcan0"}, {"create", "/ns/a2", "vcan0"}, {"create", "/ns/b", "vcan0"}}
	if got := host.opsFor("create")[2:]; !reflect.DeepEqual(got, want) {
		t.Fatalf("rewired = %+v, want %+v", got, want)
	}
	host.conn(4).in <- [socketcan.FrameSize]byte{}
	expectFrame(t, rec, "b")
}

// TestAttachWithAMemberDown wires a bus between its running members,
// naming each sender right though the first member is missing, leaves down a
// bus with none, and takes the missing member back once it runs again.
func TestAttachWithAMemberDown(t *testing.T) {
	host := newFakeMedium()
	rec := newFrameRecorder()
	buses := []schema.Bus{
		{Name: "can0", Kind: schema.BusKindCAN, Members: []string{"a", "b", "c"}},
		{Name: "can1", Kind: schema.BusKindCAN, Members: []string{"a", "d"}},
	}
	mgr := newTestManager(host, buses, rec)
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
	if got := len(host.opsFor("create")) - 2; got != 5 {
		t.Fatalf("wired %d interfaces, want the five of both buses", got)
	}
}

// TestFailedMemberLeavesTheOthersOnTheBus names the member that cannot be reached, wires
// the bus between the others, which it carries frames for, and does not try again until
// the bus changes.
func TestFailedMemberLeavesTheOthersOnTheBus(t *testing.T) {
	host := newFakeMedium()
	host.createErrs[key("/ns/b", "vcan0")] = true
	rec := newFrameRecorder()
	buses := []schema.Bus{{Name: "can0", Kind: schema.BusKindCAN, Members: []string{"a", "b", "c"}}}
	mgr := newTestManager(host, buses, rec)
	t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })
	_, faults := mgr.Attach(t.Context(), netnsABC, discard)
	if len(faults) != 1 || faults[0].Err.Error() != `bus 0: node "b": create failed` || !reflect.DeepEqual(faults[0].Nodes, []string{"b"}) {
		t.Fatalf("Attach = %+v, want b's fault", faults)
	}
	host.conn(1).in <- [socketcan.FrameSize]byte{}
	expectFrame(t, rec, "c")
	before := len(host.calls)
	if _, again := mgr.Attach(t.Context(), netnsABC, discard); len(again) != 0 || len(host.calls) != before {
		t.Fatalf("second Attach = %+v, calls %+v; want the bus left alone", again, host.calls[before:])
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

// faultErr returns the errors of faults, joined, as the caller of a medium reads them.
func faultErr(_ []schema.Link, faults []medium.Fault) error {
	var errs []error
	for _, f := range faults {
		errs = append(errs, f.Err)
	}
	return errors.Join(errs...)
}
