package ethernet

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/netlink"
	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// fakeLinker records the links it creates and removes and the conditioning
// it sets, and fails the calls whose 1-based number is listed. A failed
// remove is still recorded, since the real client attempts every removal. It
// refuses a name already present in a namespace, as the kernel does.
type fakeLinker struct {
	created, removed []netlink.LinkSpec
	// present holds what exists now: a cable's end or an unplugged interface.
	present map[netlink.IfaceRef]string
	// unplugged records every unplugged interface created; failUnplugged
	// makes the one of that name fail.
	unplugged     []netlink.Endpoint
	failUnplugged string
	// conditioned records each SetConditioning as the endpoint it set.
	conditioned []netlink.Endpoint

	failCreate, failRemove, failCondition map[int]bool
	createNum, removeNum, conditionNum    int
}

// Create records spec, unless this create is listed to fail.
func (f *fakeLinker) Create(_ context.Context, spec netlink.LinkSpec) error {
	f.createNum++
	if f.failCreate[f.createNum] {
		return errors.New("create failed")
	}
	for _, e := range []netlink.Endpoint{spec.A, spec.B} {
		if err := f.add(e.IfaceRef, "cable"); err != nil {
			return err
		}
	}
	f.created = append(f.created, spec)
	return nil
}

// add makes ref present as kind, refusing a name already taken.
func (f *fakeLinker) add(ref netlink.IfaceRef, kind string) error {
	if held, ok := f.present[ref]; ok {
		return fmt.Errorf("%s is taken by a %s", ref.Iface, held)
	}
	if f.present == nil {
		f.present = map[netlink.IfaceRef]string{}
	}
	f.present[ref] = kind
	return nil
}

// CreateUnplugged records e, unless its name is listed to fail.
func (f *fakeLinker) CreateUnplugged(_ context.Context, e netlink.Endpoint) error {
	if f.failUnplugged == e.Iface {
		return errors.New("create unplugged failed")
	}
	if err := f.add(e.IfaceRef, "unplugged"); err != nil {
		return err
	}
	f.unplugged = append(f.unplugged, e)
	return nil
}

// RemoveInNetns forgets the unplugged interface ref.
func (f *fakeLinker) RemoveInNetns(_ context.Context, ref netlink.IfaceRef) error {
	delete(f.present, ref)
	return nil
}

// Remove records spec, then fails if this remove is listed to.
func (f *fakeLinker) Remove(_ context.Context, spec netlink.LinkSpec) error {
	f.removeNum++
	f.removed = append(f.removed, spec)
	if f.failRemove[f.removeNum] {
		return errors.New("remove failed")
	}
	delete(f.present, spec.A.IfaceRef)
	delete(f.present, spec.B.IfaceRef)
	return nil
}

// Statistics returns zero counters.
func (f *fakeLinker) Statistics(context.Context, netlink.IfaceRef) (netlink.LinkStatistics, error) {
	return netlink.LinkStatistics{}, nil
}

// SetConditioning records the change, unless it is listed to fail.
func (f *fakeLinker) SetConditioning(_ context.Context, ref netlink.IfaceRef, c netlink.Conditioning) error {
	f.conditionNum++
	if f.failCondition[f.conditionNum] {
		return errors.New("condition failed")
	}
	f.conditioned = append(f.conditioned, netlink.Endpoint{AddressSpec: netlink.AddressSpec{IfaceRef: ref}, Egress: c})
	return nil
}

// twoLinks returns a-b and b-c.
func twoLinks() []schema.Link {
	return []schema.Link{
		{A: schema.Endpoint{Node: "a", Iface: "eth1"}, B: schema.Endpoint{Node: "b", Iface: "eth1"}},
		{A: schema.Endpoint{Node: "b", Iface: "eth2"}, B: schema.Endpoint{Node: "c", Iface: "eth1"}},
	}
}

// threeLinks returns twoLinks plus c-d, which does not touch b.
func threeLinks() []schema.Link {
	return append(twoLinks(), schema.Link{A: schema.Endpoint{Node: "c", Iface: "eth2"}, B: schema.Endpoint{Node: "d", Iface: "eth1"}})
}

// twoNodes declares the interfaces of twoLinks: a.eth1 and b.eth1 addressed,
// a with a gateway inside its subnet, b's eth2 with an authored MAC.
func twoNodes() []schema.Node {
	return []schema.Node{
		{Name: "a", Gateway: "10.0.0.2", Interfaces: []schema.Interface{{Name: "eth1", Address: "10.0.0.1/24"}}},
		{Name: "b", Interfaces: []schema.Interface{{Name: "eth1", Address: "10.0.0.2/24"}, {Name: "eth2", MAC: "02:00:00:00:00:0b"}}},
		{Name: "c", Interfaces: []schema.Interface{{Name: "eth1"}}},
	}
}

// netnsFor gives each node a distinct namespace path.
func netnsFor(nodes ...string) map[string]string {
	m := make(map[string]string, len(nodes))
	for i, n := range nodes {
		m[n] = "/proc/" + string(rune('1'+i)) + "/ns/net"
	}
	return m
}

// conditionedLink is a wired link from a to b with each direction
// conditioned differently.
func conditionedLink() schema.Link {
	return schema.Link{
		A:    schema.Endpoint{Node: "a", Iface: "eth1"},
		B:    schema.Endpoint{Node: "b", Iface: "eth1"},
		AToB: schema.Conditioning{Delay: 10 * time.Millisecond, LossPercent: 1},
		BToA: schema.Conditioning{RateBitsPerSec: 64_000},
	}
}

// radioLink is a wireless association, owned by the wifi medium.
func radioLink() schema.Link {
	return schema.Link{A: schema.Endpoint{Node: "ap", Iface: "wlan0"}, B: schema.Endpoint{Node: "sta", Iface: "wlan0"}, Wireless: true}
}

// attached returns a Manager over links whose Attach succeeded through f.
func attached(t *testing.T, f *fakeLinker, links []schema.Link, ns map[string]string) *Manager {
	t.Helper()
	m := NewManager(f, links, nil, nil)
	if err := m.Attach(t.Context(), ns, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	return m
}

// TestAttachCreatesAllLinks checks every wired link becomes a created veth
// pair with its namespaces, addresses, gateway and MACs, reported in order.
func TestAttachCreatesAllLinks(t *testing.T) {
	f := &fakeLinker{}
	m := NewManager(f, twoLinks(), twoNodes(), nil)
	ns := netnsFor("a", "b", "c")
	var reported []string
	if err := m.Attach(t.Context(), ns, func(msg string) { reported = append(reported, msg) }); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if len(f.created) != 2 {
		t.Fatalf("created %d links, want 2", len(f.created))
	}
	if want := []string{"link a:eth1 - b:eth1 created", "link b:eth2 - c:eth1 created"}; !slices.Equal(reported, want) {
		t.Fatalf("reported %q, want %q", reported, want)
	}

	first := f.created[0]
	if first.A.Netns != ns["a"] || first.A.Iface != "eth1" || first.B.Netns != ns["b"] {
		t.Errorf("first link endpoints = %+v", first)
	}
	if first.A.Address != "10.0.0.1/24" || first.B.Address != "10.0.0.2/24" {
		t.Errorf("addresses = %q, %q", first.A.Address, first.B.Address)
	}
	// The node's gateway rides on the interface whose subnet holds it
	if first.A.Gateway != "10.0.0.2" || first.B.Gateway != "" {
		t.Errorf("gateways = %q, %q, want a's on a.eth1 only", first.A.Gateway, first.B.Gateway)
	}
	// Each veth takes its interface's MAC: derived, or authored
	if first.A.MAC != schema.DerivedMAC("a", "eth1") || f.created[1].A.MAC != "02:00:00:00:00:0b" {
		t.Errorf("MACs = %q, %q, want the derived and the authored one", first.A.MAC, f.created[1].A.MAC)
	}
	// An interface without an address gets none
	if c := f.created[1].B; c.Address != "" || c.Gateway != "" {
		t.Errorf("c.eth1 = %+v, want no address", c.AddressSpec)
	}
}

// TestAttachScopesGatewayOfEgressNode checks a node with both a gateway and
// internet egress routes only the scenario's other subnets through the
// gateway, while a confined peer sends its default route there.
func TestAttachScopesGatewayOfEgressNode(t *testing.T) {
	f := &fakeLinker{}
	nodes := []schema.Node{
		{Name: "c2", Gateway: "10.10.22.1", Egress: &schema.Egress{Mode: schema.EgressInternet},
			Interfaces: []schema.Interface{{Name: "eth1", Address: "10.10.22.30/24"}}},
		{Name: "ext-router", Interfaces: []schema.Interface{{Name: "eth1", Address: "10.10.22.1/24"}, {Name: "eth2", Address: "10.10.10.1/24"}}},
		{Name: "hmi", Gateway: "10.10.10.1", Interfaces: []schema.Interface{{Name: "eth1", Address: "10.10.10.5/24"}}},
	}
	links := []schema.Link{
		{A: schema.Endpoint{Node: "c2", Iface: "eth1"}, B: schema.Endpoint{Node: "ext-router", Iface: "eth1"}},
		{A: schema.Endpoint{Node: "hmi", Iface: "eth1"}, B: schema.Endpoint{Node: "ext-router", Iface: "eth2"}},
	}
	m := NewManager(f, links, nodes, nil)
	if err := m.Attach(t.Context(), netnsFor("c2", "ext-router", "hmi"), nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}

	c2 := f.created[0].A
	if c2.Gateway != "10.10.22.1" || len(c2.Routes) != 1 || c2.Routes[0] != "10.10.10.0/24" {
		t.Errorf("c2 gateway %q routes %v, want 10.10.22.1 carrying only 10.10.10.0/24", c2.Gateway, c2.Routes)
	}
	hmi := f.created[1].A
	if hmi.Gateway != "10.10.10.1" || hmi.Routes != nil {
		t.Errorf("hmi gateway %q routes %v, want 10.10.10.1 as its default route", hmi.Gateway, hmi.Routes)
	}
}

// TestAttachLeavesVMAddressToGuest checks a vm node's veth gets neither
// address nor MAC, while its peer's veth does.
func TestAttachLeavesVMAddressToGuest(t *testing.T) {
	f := &fakeLinker{}
	links := []schema.Link{{A: schema.Endpoint{Node: "workstation", Iface: "eth1"}, B: schema.Endpoint{Node: "plc", Iface: "eth1"}}}
	nodes := []schema.Node{
		{Name: "workstation", Interfaces: []schema.Interface{{Name: "eth1", Address: "10.0.0.5/24"}}},
		{Name: "plc", Interfaces: []schema.Interface{{Name: "eth1", Address: "10.0.0.1/24"}}},
	}
	m := NewManager(f, links, nodes, map[string]map[string]string{"workstation": {"eth1": "vmbr0"}})
	if err := m.Attach(t.Context(), netnsFor("workstation", "plc"), nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	created := f.created[0]
	if created.A.Address != "" || created.A.MAC != "" {
		t.Errorf("vm endpoint address, mac = %q, %q, want empty", created.A.Address, created.A.MAC)
	}
	if created.A.Bridge != "vmbr0" || created.B.Bridge != "" {
		t.Errorf("bridges = %q, %q, want the vm end's alone", created.A.Bridge, created.B.Bridge)
	}
	if created.B.Address != "10.0.0.1/24" {
		t.Errorf("peer address = %q, want 10.0.0.1/24", created.B.Address)
	}
}

// TestAttachSkipsRadioLinks checks a wireless link never becomes a veth pair.
func TestAttachSkipsRadioLinks(t *testing.T) {
	f := &fakeLinker{}
	attached(t, f, []schema.Link{radioLink()}, netnsFor("ap", "sta"))
	if len(f.created) != 0 {
		t.Fatalf("created = %+v, want nothing for a radio link", f.created)
	}
}

// TestAttachConditionsEachDirection checks each endpoint's egress is the
// direction leaving it, and a clean direction stays zero.
func TestAttachConditionsEachDirection(t *testing.T) {
	f := &fakeLinker{}
	clean := schema.Link{A: schema.Endpoint{Node: "b", Iface: "eth2"}, B: schema.Endpoint{Node: "c", Iface: "eth1"}}
	attached(t, f, []schema.Link{conditionedLink(), clean}, netnsFor("a", "b", "c"))

	if got, want := f.created[0].A.Egress, (netlink.Conditioning{Delay: 10 * time.Millisecond, LossPercent: 1}); got != want {
		t.Errorf("A egress = %+v, want %+v", got, want)
	}
	if got, want := f.created[0].B.Egress, (netlink.Conditioning{RateBitsPerSec: 64_000}); got != want {
		t.Errorf("B egress = %+v, want %+v", got, want)
	}
	if !f.created[1].A.Egress.IsZero() || !f.created[1].B.Egress.IsZero() {
		t.Errorf("clean link egress = %+v / %+v, want zero", f.created[1].A.Egress, f.created[1].B.Egress)
	}
}

// TestAttachFailureRollsBack checks a failing link leaves no link of that
// call behind, and the error names the failing link.
func TestAttachFailureRollsBack(t *testing.T) {
	longName := []schema.Link{{A: schema.Endpoint{Node: "a", Iface: "this-interface-name-is-far-too-long"}, B: schema.Endpoint{Node: "b", Iface: "eth1"}}}
	unknownA := []schema.Link{{A: schema.Endpoint{Node: "ghost", Iface: "eth1"}, B: schema.Endpoint{Node: "b", Iface: "eth1"}}}
	cases := []struct {
		name        string
		links       []schema.Link
		ns          map[string]string
		failCreate  int
		wantCreated int
		wantErr     string
	}{
		{"unknown A node creates nothing", unknownA, netnsFor("b"), 0, 0, `link 0: no network namespace for node "ghost"`},
		{"unknown B node undoes the first link", twoLinks(), netnsFor("a", "b"), 0, 1, `link 1: no network namespace for node "c"`},
		{"invalid interface name creates nothing", longName, netnsFor("a", "b"), 0, 0, "link 0:"},
		{"create failure undoes the first link", twoLinks(), netnsFor("a", "b", "c"), 2, 1, "link 1: create failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeLinker{failCreate: map[int]bool{tc.failCreate: true}}
			m := NewManager(f, tc.links, nil, nil)
			err := m.Attach(t.Context(), tc.ns, nil)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Attach = %v, want an error containing %q", err, tc.wantErr)
			}
			if len(f.created) != tc.wantCreated || len(f.removed) != tc.wantCreated {
				t.Fatalf("created %d, removed %d, want %d each", len(f.created), len(f.removed), tc.wantCreated)
			}
			// Nothing is left to tear down
			if err := m.Teardown(t.Context()); err != nil || len(f.removed) != tc.wantCreated {
				t.Fatalf("Teardown after rollback: err %v, removed %d", err, len(f.removed))
			}
		})
	}
}

// TestAttachRollbackFailureKeepsTheLinkForTeardown checks a link the
// rollback cannot remove is reported with the error and removed again by
// Teardown.
func TestAttachRollbackFailureKeepsTheLinkForTeardown(t *testing.T) {
	f := &fakeLinker{failCreate: map[int]bool{2: true}, failRemove: map[int]bool{1: true}}
	m := NewManager(f, twoLinks(), nil, nil)
	err := m.Attach(t.Context(), netnsFor("a", "b", "c"), nil)
	if err == nil || !strings.Contains(err.Error(), "create failed") || !strings.Contains(err.Error(), "remove failed") {
		t.Fatalf("Attach = %v, want both the create and the rollback error", err)
	}
	if err := m.Teardown(t.Context()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	if len(f.removed) != 2 || f.removed[1].A.Iface != "eth1" {
		t.Fatalf("removed = %+v, want a.eth1 tried twice", f.removed)
	}
}

// TestTeardownRemovesInReverse checks Teardown removes the links newest
// first, and a second Teardown removes nothing.
func TestTeardownRemovesInReverse(t *testing.T) {
	f := &fakeLinker{}
	m := attached(t, f, twoLinks(), netnsFor("a", "b", "c"))
	if err := m.Teardown(t.Context()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	if len(f.removed) != 2 || f.removed[0].A.Iface != "eth2" {
		t.Fatalf("removed = %+v, want b.eth2's link first", f.removed)
	}
	if err := m.Teardown(t.Context()); err != nil || len(f.removed) != 2 {
		t.Fatalf("second Teardown: err %v, removed %d, want a no-op", err, len(f.removed))
	}
}

// TestRemovalIsBestEffort checks a failed removal is returned while every
// other matching link is still removed.
func TestRemovalIsBestEffort(t *testing.T) {
	cases := []struct {
		name   string
		remove func(context.Context, *Manager) error
	}{
		{"teardown", func(ctx context.Context, m *Manager) error { return m.Teardown(ctx) }},
		{"detach", func(ctx context.Context, m *Manager) error { return m.DetachNode(ctx, "b", nil) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeLinker{failRemove: map[int]bool{1: true}}
			m := attached(t, f, twoLinks(), netnsFor("a", "b", "c"))
			if err := tc.remove(t.Context(), m); err == nil || err.Error() != "remove failed" {
				t.Fatalf("err = %v, want the first remove error", err)
			}
			if len(f.removed) != 2 {
				t.Fatalf("removed %d links, want both attempted", len(f.removed))
			}
		})
	}
}

// TestDetachNodeRemovesOnlyItsLinks checks only the links touching the
// node go, and Teardown later removes the rest.
func TestDetachNodeRemovesOnlyItsLinks(t *testing.T) {
	f := &fakeLinker{}
	ns := netnsFor("a", "b", "c", "d")
	m := attached(t, f, threeLinks(), ns)

	if err := m.DetachNode(t.Context(), "ghost", nil); err != nil || len(f.removed) != 0 {
		t.Fatalf("DetachNode(ghost): err %v, removed %d, want a no-op", err, len(f.removed))
	}
	if err := m.DetachNode(t.Context(), "b", nil); err != nil {
		t.Fatalf("DetachNode(b): %v", err)
	}
	if len(f.removed) != 2 || f.removed[0].A.Iface != "eth2" || f.removed[1].A.Iface != "eth1" {
		t.Fatalf("removed = %+v, want b's two links, newest first", f.removed)
	}
	if err := m.Teardown(t.Context()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	if len(f.removed) != 3 || f.removed[2].B.Netns != ns["d"] {
		t.Fatalf("Teardown removed %+v, want the c-d link", f.removed[2:])
	}
}

// TestAttachNodeWiresOnlyMatchingLinks checks AttachNode wires the links
// touching the node and no other.
func TestAttachNodeWiresOnlyMatchingLinks(t *testing.T) {
	f := &fakeLinker{}
	m := NewManager(f, threeLinks(), nil, nil)
	if err := m.AttachNode(t.Context(), "b", netnsFor("a", "b", "c", "d"), nil); err != nil {
		t.Fatalf("AttachNode: %v", err)
	}
	if len(f.created) != 2 || f.created[0].B.Iface != "eth1" || f.created[1].A.Iface != "eth2" {
		t.Fatalf("created = %+v, want a-b and b-c", f.created)
	}
}

// TestAttachNodeFailureKeepsTheRestOfTheTopology checks a failed rewire
// removes only the links it created; other nodes' links stay wired.
func TestAttachNodeFailureKeepsTheRestOfTheTopology(t *testing.T) {
	f := &fakeLinker{}
	ns := netnsFor("a", "b", "c", "d")
	m := attached(t, f, threeLinks(), ns)
	if err := m.DetachNode(t.Context(), "b", nil); err != nil {
		t.Fatalf("DetachNode: %v", err)
	}
	removedBefore := len(f.removed)
	f.failCreate = map[int]bool{f.createNum + 2: true}
	if err := m.AttachNode(t.Context(), "b", ns, nil); err == nil {
		t.Fatal("AttachNode: nil error")
	}
	if got := len(f.removed) - removedBefore; got != 1 {
		t.Fatalf("a failed rewire removed %d links, want only the 1 it created", got)
	}
	if err := m.Teardown(t.Context()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	last := f.removed[len(f.removed)-1]
	if got := len(f.removed) - removedBefore; got != 2 || last.A.Iface != "eth2" || last.B.Netns != ns["d"] {
		t.Fatalf("the c-d link was not left wired until Teardown: removed %+v", f.removed[removedBefore:])
	}
}

// TestConditionOrientsDirections checks outbound and inbound are taken from
// the named endpoint, whichever end it is, and the link keeps the values.
func TestConditionOrientsDirections(t *testing.T) {
	out := schema.Conditioning{Delay: 300 * time.Millisecond}
	in := schema.Conditioning{LossPercent: 50}
	cases := []struct {
		name         string
		node         string
		wantA, wantB schema.Conditioning
	}{
		{"endpoint a sends outbound as a to b", "a", out, in},
		{"endpoint b sends outbound as b to a", "b", in, out},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeLinker{}
			ns := netnsFor("a", "b")
			m := attached(t, f, []schema.Link{conditionedLink()}, netnsFor("a", "b"))
			got, err := m.Condition(t.Context(), tc.node, "eth1", out, in, ns)
			if err != nil {
				t.Fatalf("Condition: %v", err)
			}
			if got.AToB != tc.wantA || got.BToA != tc.wantB {
				t.Fatalf("link = %+v / %+v, want %+v / %+v", got.AToB, got.BToA, tc.wantA, tc.wantB)
			}
			if m.Links()[0] != got {
				t.Fatalf("Links()[0] = %+v, want the returned link", m.Links()[0])
			}

			// Both ends were set, A first, each with its own egress
			wantRefs := []IfaceRef{{Netns: ns["a"], Iface: "eth1"}, {Netns: ns["b"], Iface: "eth1"}}
			wantEgress := []netlink.Conditioning{egress(tc.wantA), egress(tc.wantB)}
			if len(f.conditioned) != 2 {
				t.Fatalf("conditioned = %+v, want 2 calls", f.conditioned)
			}
			for i, c := range f.conditioned {
				if c.IfaceRef != wantRefs[i] || c.Egress != wantEgress[i] {
					t.Fatalf("conditioned[%d] = %+v, want %+v with %+v", i, c, wantRefs[i], wantEgress[i])
				}
			}
		})
	}
}

// TestConditionLiftsToZero checks zero values lift both directions.
func TestConditionLiftsToZero(t *testing.T) {
	f := &fakeLinker{}
	m := attached(t, f, []schema.Link{conditionedLink()}, netnsFor("a", "b"))
	got, err := m.Condition(t.Context(), "a", "eth1", schema.Conditioning{}, schema.Conditioning{}, netnsFor("a", "b"))
	if err != nil {
		t.Fatalf("Condition: %v", err)
	}
	if got.Conditioned() {
		t.Fatalf("link = %+v, want clean", got)
	}
	if len(f.conditioned) != 2 || !f.conditioned[0].Egress.IsZero() || !f.conditioned[1].Egress.IsZero() {
		t.Fatalf("conditioned = %+v, want two zero values", f.conditioned)
	}
}

// TestConditionRejects checks the failures that leave the link as it was,
// and the undo of A when B fails.
func TestConditionRejects(t *testing.T) {
	ok := schema.Conditioning{Delay: time.Millisecond}
	cases := []struct {
		name        string
		node, iface string
		out         schema.Conditioning
		netns       map[string]string
		failAt      int
		wantSet     int
		wantNoLink  bool
		wantInvalid bool
	}{
		{"unknown endpoint", "a", "eth9", ok, netnsFor("a", "b"), 0, 0, true, false},
		{"radio endpoint", "ap", "wlan0", ok, netnsFor("ap", "sta"), 0, 0, true, false},
		{"jitter without delay is invalid", "a", "eth1", schema.Conditioning{Jitter: time.Millisecond}, netnsFor("a", "b"), 0, 0, false, true},
		{"node without namespace", "a", "eth1", ok, netnsFor("a"), 0, 0, false, false},
		{"a fails in the kernel", "a", "eth1", ok, netnsFor("a", "b"), 1, 0, false, false},
		{"b fails and a is undone", "a", "eth1", ok, netnsFor("a", "b"), 2, 2, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeLinker{failCondition: map[int]bool{tc.failAt: true}}
			m := attached(t, f, []schema.Link{conditionedLink(), radioLink()}, netnsFor("a", "b"))
			_, err := m.Condition(t.Context(), tc.node, tc.iface, tc.out, schema.Conditioning{}, tc.netns)
			if err == nil {
				t.Fatal("Condition: nil error")
			}
			if tc.wantNoLink != errors.Is(err, ErrNoWiredLink) || tc.wantInvalid != errors.Is(err, ErrInvalidConditioning) {
				t.Fatalf("err = %v, want ErrNoWiredLink %v, ErrInvalidConditioning %v", err, tc.wantNoLink, tc.wantInvalid)
			}
			if got := m.Links()[0]; got != conditionedLink() {
				t.Fatalf("link = %+v, want it unchanged", got)
			}
			if len(f.conditioned) != tc.wantSet {
				t.Fatalf("conditioned = %+v, want %d calls", f.conditioned, tc.wantSet)
			}
			// The undo restores A to the old a to b direction
			if tc.wantSet == 2 && f.conditioned[1].Egress != egress(conditionedLink().AToB) {
				t.Fatalf("undo = %+v, want the old a to b values", f.conditioned[1])
			}
		})
	}
}

// TestConditionUndoFailureIsReported checks a failed undo of A is returned
// together with the B error.
func TestConditionUndoFailureIsReported(t *testing.T) {
	f := &fakeLinker{failCondition: map[int]bool{2: true, 3: true}}
	m := attached(t, f, []schema.Link{conditionedLink()}, netnsFor("a", "b"))
	_, err := m.Condition(t.Context(), "a", "eth1", schema.Conditioning{Delay: time.Millisecond}, schema.Conditioning{}, netnsFor("a", "b"))
	if err == nil || strings.Count(err.Error(), "condition failed") != 2 || !strings.Contains(err.Error(), "undo eth1") {
		t.Fatalf("err = %v, want the B error and the undo error of eth1", err)
	}
	if m.Links()[0] != conditionedLink() {
		t.Fatalf("link = %+v, want it unchanged", m.Links()[0])
	}
}

// TestAttachNodeKeepsRuntimeConditioning checks a rewired node gets the
// conditioning its link has now, not the one it was deployed with.
func TestAttachNodeKeepsRuntimeConditioning(t *testing.T) {
	f := &fakeLinker{}
	m := attached(t, f, []schema.Link{conditionedLink()}, netnsFor("a", "b"))
	now := schema.Conditioning{CorruptPercent: 5}
	if _, err := m.Condition(t.Context(), "b", "eth1", now, schema.Conditioning{}, netnsFor("a", "b")); err != nil {
		t.Fatalf("Condition: %v", err)
	}
	if err := m.AttachNode(t.Context(), "b", netnsFor("a", "b"), nil); err != nil {
		t.Fatalf("AttachNode: %v", err)
	}
	if got := f.created[1].B.Egress; got.CorruptPercent != 5 || !f.created[1].A.Egress.IsZero() {
		t.Fatalf("rewired egress = %+v / %+v, want the runtime values", f.created[1].A.Egress, got)
	}
}

// TestNewManagerCopiesLinks checks the Manager owns its links: changing the
// caller's slice changes nothing, and Links returns a copy.
func TestNewManagerCopiesLinks(t *testing.T) {
	links := []schema.Link{conditionedLink()}
	m := NewManager(&fakeLinker{}, links, nil, nil)
	links[0].AToB = schema.Conditioning{}
	got := m.Links()
	got[0].BToA = schema.Conditioning{}
	if m.Links()[0] != conditionedLink() {
		t.Fatalf("Links() = %+v, want the original link", m.Links()[0])
	}
}

// TestLinkAt checks a wired link is found from either endpoint, and a radio
// or unknown endpoint is not.
func TestLinkAt(t *testing.T) {
	m := NewManager(&fakeLinker{}, []schema.Link{conditionedLink(), radioLink()}, nil, nil)
	for _, node := range []string{"a", "b"} {
		if l, ok := m.LinkAt(node, "eth1"); !ok || l != conditionedLink() {
			t.Errorf("LinkAt(%s, eth1) = %+v, %v, want the wired link", node, l, ok)
		}
	}
	if _, ok := m.LinkAt("ap", "wlan0"); ok {
		t.Error("LinkAt found a radio link")
	}
	if _, ok := m.LinkAt("a", "eth9"); ok {
		t.Error("LinkAt found an unknown endpoint")
	}
}

// TestNodeLinks checks NodeLinks returns every link touching the node,
// radio ones included, and none for an unknown node.
func TestNodeLinks(t *testing.T) {
	m := NewManager(&fakeLinker{}, append(threeLinks(), radioLink()), nil, nil)
	if got := m.NodeLinks("b"); len(got) != 2 || got[0].A.Node != "a" || got[1].B.Node != "c" {
		t.Errorf("NodeLinks(b) = %+v, want a-b and b-c", got)
	}
	if got := m.NodeLinks("sta"); len(got) != 1 || !got[0].Wireless {
		t.Errorf("NodeLinks(sta) = %+v, want the radio link", got)
	}
	if got := m.NodeLinks("ghost"); got != nil {
		t.Errorf("NodeLinks(ghost) = %+v, want nil", got)
	}
}

// TestInSubnet checks the gateway match on the interface's subnet.
func TestInSubnet(t *testing.T) {
	cases := []struct {
		name, address, ip string
		want              bool
	}{
		{"inside the subnet", "10.0.0.1/24", "10.0.0.254", true},
		{"outside the subnet", "10.0.0.1/24", "10.0.1.1", false},
		{"no address", "", "10.0.0.1", false},
		{"no gateway", "10.0.0.1/24", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := inSubnet(tc.address, tc.ip); got != tc.want {
				t.Fatalf("inSubnet(%q, %q) = %v, want %v", tc.address, tc.ip, got, tc.want)
			}
		})
	}
}

// TestConditioningBoundMatchesTheAdapter pins the scenario's longest delay to
// what the netlink adapter can program, so a valid scenario never fails there.
func TestConditioningBoundMatchesTheAdapter(t *testing.T) {
	if schema.MaxConditioningDuration != netlink.MaxDuration {
		t.Fatalf("schema bound %s != adapter bound %s", schema.MaxConditioningDuration, netlink.MaxDuration)
	}
}

// TestScenarioReservesTapNames checks the scenario refuses a link interface
// in the adapter's tap range, so a tap never collides with an authored one.
func TestScenarioReservesTapNames(t *testing.T) {
	y := `
id: s
nodes:
  - {name: h1, image: img}
  - {name: h2, image: img}
links:
  - endpoints:
      - {node: h1, iface: eth1}
      - {node: h2, iface: ` + netlink.TapPrefix + `1}
`
	if _, err := scenario.Parse([]byte(y)); err == nil {
		t.Fatalf("scenario.Parse accepted interface %q, inside the adapter's tap range", netlink.TapPrefix+"1")
	}
}

// interfaces renders what exists in the namespaces ns, by "node:iface".
func (f *fakeLinker) interfaces(ns map[string]string) map[string]string {
	out := map[string]string{}
	for ref, kind := range f.present {
		for node, path := range ns {
			if path == ref.Netns {
				out[node+":"+ref.Iface] = kind
			}
		}
	}
	return out
}

// want checks the interfaces existing in ns are exactly those of want.
func (f *fakeLinker) want(t *testing.T, step string, ns, want map[string]string) {
	t.Helper()
	if got := f.interfaces(ns); !maps.Equal(got, want) {
		t.Fatalf("%s: interfaces = %v, want %v", step, got, want)
	}
}

// spareNodes is twoNodes with an interface no link plugs into on a, addressed
// and on its gateway's subnet, and a radio, which is not the medium's.
func spareNodes() []schema.Node {
	nodes := twoNodes()
	nodes[0].Gateway = "10.0.9.254"
	nodes[0].Interfaces = append(nodes[0].Interfaces,
		schema.Interface{Name: "eth9", Address: "10.0.9.1/24"},
		schema.Interface{Name: "wlan0", Address: "10.0.8.1/24", Radio: &schema.Radio{}})
	return nodes
}

// TestAttachCreatesUncabledInterfaces checks a declared wired interface with
// no link exists unplugged, addressed like any other and reported, and
// Teardown removes it.
func TestAttachCreatesUncabledInterfaces(t *testing.T) {
	f, ns := &fakeLinker{}, netnsFor("a", "b", "c")
	m := NewManager(f, twoLinks(), spareNodes(), nil)
	var reported []string
	if err := m.Attach(t.Context(), ns, func(msg string) { reported = append(reported, msg) }); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	f.want(t, "attach", ns, map[string]string{"a:eth1": "cable", "b:eth1": "cable", "b:eth2": "cable", "c:eth1": "cable", "a:eth9": "unplugged"})
	got := f.unplugged[0]
	if got.Address != "10.0.9.1/24" || got.MAC != schema.DerivedMAC("a", "eth9") || got.Gateway != "10.0.9.254" {
		t.Errorf("a.eth9 = %+v, want its address, MAC and gateway", got)
	}
	if last := reported[len(reported)-1]; last != "interface a:eth9 created, no cable" {
		t.Errorf("last report = %q", last)
	}
	if err := m.Teardown(t.Context()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	f.want(t, "teardown", ns, map[string]string{})
}

// TestAttachUncabledFailureRollsBack checks an unplugged interface that
// cannot be created undoes the links and interfaces of the same call.
func TestAttachUncabledFailureRollsBack(t *testing.T) {
	nodes := append(spareNodes(), schema.Node{Name: "d", Interfaces: []schema.Interface{{Name: "bad0"}}})
	f, ns := &fakeLinker{failUnplugged: "bad0"}, netnsFor("a", "b", "c", "d")
	err := NewManager(f, twoLinks(), nodes, nil).Attach(t.Context(), ns, nil)
	if err == nil || !strings.Contains(err.Error(), "interface d:bad0") {
		t.Fatalf("Attach = %v, want d:bad0's failure", err)
	}
	if len(f.unplugged) != 1 || len(f.created) != 2 {
		t.Fatalf("created %d links and %d unplugged, want 2 and 1 before the failure", len(f.created), len(f.unplugged))
	}
	f.want(t, "rollback", ns, map[string]string{})
}

// TestDetachAndReattachKeepsNeighbourInterfaces checks a node going away
// leaves its neighbours' interfaces unplugged, a second node restarted
// meanwhile wires only the links whose two ends run, and the cables come back
// with the node, taking the unplugged interfaces' names.
func TestDetachAndReattachKeepsNeighbourInterfaces(t *testing.T) {
	f, ns := &fakeLinker{}, netnsFor("a", "b", "c")
	m := NewManager(f, twoLinks(), twoNodes(), nil)
	ctx := t.Context()
	if err := m.Attach(ctx, ns, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	without := func(node string) map[string]string {
		out := maps.Clone(ns)
		delete(out, node)
		return out
	}

	if err := m.DetachNode(ctx, "c", without("c")); err != nil {
		t.Fatalf("DetachNode(c): %v", err)
	}
	f.want(t, "c down", ns, map[string]string{"a:eth1": "cable", "b:eth1": "cable", "b:eth2": "unplugged"})
	if _, err := m.Condition(ctx, "b", "eth2", schema.Conditioning{LossPercent: 1}, schema.Conditioning{}, without("c")); !errors.Is(err, ErrNotWired) {
		t.Errorf("Condition on the unplugged end = %v, want ErrNotWired", err)
	}

	// b restarts while c is down: its namespace is a new, empty one
	delete(ns, "b")
	for ref := range f.present {
		if ref.Netns == "/proc/2/ns/net" {
			delete(f.present, ref)
		}
	}
	ns["b"] = "/proc/9/ns/net"
	if err := m.AttachNode(ctx, "b", without("c"), nil); err != nil {
		t.Fatalf("AttachNode(b): %v", err)
	}
	f.want(t, "b back", ns, map[string]string{"a:eth1": "cable", "b:eth1": "cable", "b:eth2": "unplugged"})

	if err := m.AttachNode(ctx, "c", ns, nil); err != nil {
		t.Fatalf("AttachNode(c): %v", err)
	}
	f.want(t, "c back", ns, map[string]string{"a:eth1": "cable", "b:eth1": "cable", "b:eth2": "cable", "c:eth1": "cable"})

	if err := m.Teardown(ctx); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	f.want(t, "teardown", ns, map[string]string{})
}

// TestAttachNodeFailureLeavesInterfacesUnplugged checks a link that cannot be
// wired leaves both its ends unplugged rather than absent.
func TestAttachNodeFailureLeavesInterfacesUnplugged(t *testing.T) {
	f, ns := &fakeLinker{}, netnsFor("a", "b", "c")
	m := NewManager(f, twoLinks(), twoNodes(), nil)
	if err := m.Attach(t.Context(), ns, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	f.failCreate = map[int]bool{f.createNum + 1: true}
	if err := m.AttachNode(t.Context(), "a", ns, nil); err == nil {
		t.Fatal("AttachNode: nil error")
	}
	f.want(t, "failed rewire", ns, map[string]string{"a:eth1": "unplugged", "b:eth1": "unplugged", "b:eth2": "cable", "c:eth1": "cable"})
}
