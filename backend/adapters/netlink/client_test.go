package netlink

import (
	"context"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// missingNetns is a namespace path that does not exist.
const missingNetns = "/nonexistent/heracles/ns/net"

// TestClientRefusesBeforeTouchingTheKernel checks every operation validates
// its input, and refuses conditioning without a netem queue, before any
// kernel call; the error names the operation.
func TestClientRefusesBeforeTouchingTheKernel(t *testing.T) {
	ctx := context.Background()
	c := New(0)
	ref := IfaceRef{Netns: hostNetnsPath, Iface: "lo"}
	conditionedLink := validSpec()
	conditionedLink.A.Egress = Conditioning{Delay: time.Millisecond}
	cases := map[string]struct {
		call func() error
		want string
	}{
		"create invalid spec": {func() error { return c.Create(ctx, LinkSpec{}) }, "create link"},
		"create conditioned without a queue": {
			func() error { return c.Create(ctx, conditionedLink) }, errNoNetemLimit.Error(),
		},
		"condition invalid ref": {
			func() error { return c.SetConditioning(ctx, IfaceRef{Iface: "lo"}, Conditioning{}) }, "set conditioning",
		},
		"condition invalid value": {
			func() error { return c.SetConditioning(ctx, ref, Conditioning{LossPercent: 101}) }, "loss",
		},
		"condition without a queue": {
			func() error { return c.SetConditioning(ctx, ref, Conditioning{LossPercent: 1}) }, errNoNetemLimit.Error(),
		},
		"assign invalid spec": {
			func() error { return c.AssignAddress(ctx, AddressSpec{IfaceRef: ref, Address: "10.0.0.1"}) }, "assign address",
		},
		"unplugged invalid spec": {
			func() error { return c.CreateUnplugged(ctx, Endpoint{}) }, "create unplugged interface",
		},
		"unplugged conditioned": {
			func() error { return c.CreateUnplugged(ctx, conditionedLink.A) }, "nothing to condition",
		},
		"rename invalid ref": {
			func() error { return c.RenameIn(ctx, IfaceRef{Iface: "lo"}, "lo", 0, 0) }, "rename",
		},
		"rename to invalid name": {
			func() error { return c.RenameIn(ctx, ref, "bad name", 0, 0) }, "rename",
		},
		"macvlan invalid spec":   {func() error { return c.Macvlan(ctx, MacvlanSpec{}) }, "create macvlan"},
		"move in invalid spec":   {func() error { return c.MoveToNetns(ctx, MoveSpec{}) }, "into netns"},
		"move out invalid spec":  {func() error { return c.MoveToHost(ctx, MoveSpec{}) }, "to the host"},
		"bridge invalid spec":    {func() error { return c.Bridge(ctx, BridgeSpec{}) }, "create bridge"},
		"remove invalid ref":     {func() error { return c.RemoveInNetns(ctx, IfaceRef{}) }, "remove"},
		"isolate invalid subnet": {func() error { return c.IsolateBridgePorts(ctx, "10.0.0.0") }, "parse subnet"},
		"statistics invalid ref": {
			func() error { _, err := c.Statistics(ctx, IfaceRef{Iface: "lo"}); return err }, "read statistics",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := tc.call()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestClientMissingNamespace checks a namespace that does not exist fails the
// operations that need it and counts as already removed for those that undo.
func TestClientMissingNamespace(t *testing.T) {
	ctx := context.Background()
	c := New(1000)
	gone := IfaceRef{Netns: missingNetns, Iface: "eth1"}

	link := validSpec()
	link.A.Netns = missingNetns
	if err := c.Create(ctx, link); err == nil || !strings.Contains(err.Error(), "open netns") {
		t.Fatalf("Create() = %v, want an open netns error", err)
	}
	if err := c.CreateUnplugged(ctx, Endpoint{AddressSpec: AddressSpec{IfaceRef: gone}}); err == nil || !strings.Contains(err.Error(), "open netns") {
		t.Fatalf("CreateUnplugged() = %v, want an open netns error", err)
	}
	if _, err := c.Statistics(ctx, gone); err == nil {
		t.Fatal("Statistics() in a missing namespace succeeded")
	}
	if _, err := c.HostVeth(ctx, missingNetns, netip.MustParseAddr("10.0.0.1")); err == nil {
		t.Fatal("HostVeth() in a missing namespace succeeded")
	}
	if err := c.Remove(ctx, LinkSpec{A: endpoint(missingNetns), B: endpoint(missingNetns + "2")}); err != nil {
		t.Fatalf("Remove() = %v, want nil for a namespace already gone", err)
	}
	if err := c.RemoveInNetns(ctx, gone); err != nil {
		t.Fatalf("RemoveInNetns() = %v, want nil for a namespace already gone", err)
	}
}
