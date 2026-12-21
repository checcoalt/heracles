package netlink

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"

	nl "github.com/vishvananda/netlink"
)

// TestTempNameIsValidAndDistinct checks generated names are kernel-valid and
// do not repeat across calls.
func TestTempNameIsValidAndDistinct(t *testing.T) {
	seen := make(map[string]bool)
	for range 100 {
		n := tempName()
		if err := validateIface("temp", n); err != nil {
			t.Fatalf("tempName() = %q: %v", n, err)
		}
		if seen[n] {
			t.Fatalf("tempName() repeated %q", n)
		}
		seen[n] = true
	}
}

// TestIsLinkNotFound checks only netlink's "no such link" is recognised,
// also when wrapped.
func TestIsLinkNotFound(t *testing.T) {
	cases := map[string]struct {
		err  error
		want bool
	}{
		"link not found": {nl.LinkNotFoundError{}, true},
		"wrapped":        {errors.Join(errors.New("find"), nl.LinkNotFoundError{}), true},
		"other error":    {errors.New("other"), false},
		"nil":            {nil, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := isLinkNotFound(tc.err); got != tc.want {
				t.Fatalf("isLinkNotFound(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// TestNeedsUpForGateway checks a link is raised only when it is down and has
// a gateway to route through.
func TestNeedsUpForGateway(t *testing.T) {
	cases := []struct {
		name  string
		flags net.Flags
		gw    string
		want  bool
	}{
		{"down with gateway", 0, "10.30.2.1", true},
		{"down broadcast with gateway", net.FlagBroadcast | net.FlagMulticast, "10.30.2.1", true},
		{"up with gateway", net.FlagUp | net.FlagBroadcast, "10.30.2.1", false},
		{"down without gateway", 0, "", false},
		{"up without gateway", net.FlagUp, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := needsUpForGateway(tc.flags, tc.gw); got != tc.want {
				t.Fatalf("needsUpForGateway(%v, %q) = %v, want %v", tc.flags, tc.gw, got, tc.want)
			}
		})
	}
}

// TestGatewayRoutes checks the default route alone without destinations, one
// route per destination otherwise, and a refused non-CIDR destination.
func TestGatewayRoutes(t *testing.T) {
	gw := net.ParseIP("10.10.22.1")

	def, err := gatewayRoutes(7, gw, nil)
	if err != nil {
		t.Fatalf("gatewayRoutes(default) = %v", err)
	}
	if len(def) != 1 || def[0].Dst != nil || !def[0].Gw.Equal(gw) || def[0].LinkIndex != 7 {
		t.Fatalf("default = %+v, want one route with no destination via %s on link 7", def, gw)
	}

	scoped, err := gatewayRoutes(7, gw, []string{"10.10.10.0/24", "192.168.0.0/16"})
	if err != nil {
		t.Fatalf("gatewayRoutes(scoped) = %v", err)
	}
	var dsts []string
	for _, r := range scoped {
		if r.Dst == nil || !r.Gw.Equal(gw) || r.LinkIndex != 7 {
			t.Fatalf("scoped route %+v is not a destination via %s on link 7", r, gw)
		}
		dsts = append(dsts, r.Dst.String())
	}
	if want := []string{"10.10.10.0/24", "192.168.0.0/16"}; !slices.Equal(dsts, want) {
		t.Fatalf("scoped destinations = %v, want %v", dsts, want)
	}

	if _, err := gatewayRoutes(7, gw, []string{"10.10.10.0"}); err == nil {
		t.Fatal("gatewayRoutes accepted a destination that is not a CIDR")
	}
}

// linkAt returns a link of kind bridge or veth named name at index, enslaved
// to master.
func linkAt(bridge bool, name string, index, master int) nl.Link {
	la := nl.NewLinkAttrs()
	la.Name, la.Index, la.MasterIndex = name, index, master
	if bridge {
		return &nl.Bridge{LinkAttrs: la}
	}
	return &nl.Veth{LinkAttrs: la}
}

// addrOn returns the address cidr on the link at index.
func addrOn(t *testing.T, index int, cidr string) nl.Addr {
	t.Helper()
	a, err := nl.ParseAddr(cidr)
	if err != nil {
		t.Fatal(err)
	}
	a.LinkIndex = index
	return *a
}

// TestBridgeOwning checks the one bridge holding an address in the subnet is
// found, and that none or several are refused.
func TestBridgeOwning(t *testing.T) {
	_, subnet, _ := net.ParseCIDR("172.20.0.0/16")
	links := []nl.Link{
		linkAt(true, "docker0", 1, 0), linkAt(true, "br-scn", 2, 0),
		linkAt(true, "virbr0", 3, 0), linkAt(false, "veth0", 9, 2),
	}
	cases := map[string]struct {
		addrs   []nl.Addr
		want    string
		wantErr string
	}{
		"one owner among bridges and a veth": {
			addrs: []nl.Addr{addrOn(t, 1, "172.17.0.1/16"), addrOn(t, 2, "172.20.0.1/16"), addrOn(t, 9, "172.20.0.9/16")},
			want:  "br-scn",
		},
		"only a veth in the subnet": {addrs: []nl.Addr{addrOn(t, 9, "172.20.0.9/16")}, wantErr: "no host bridge"},
		"no address at all":         {wantErr: "no host bridge"},
		"two owners": {
			addrs:   []nl.Addr{addrOn(t, 2, "172.20.0.1/16"), addrOn(t, 3, "172.20.5.1/24")},
			wantErr: "both hold",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := bridgeOwning(links, tc.addrs, subnet)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("bridgeOwning() error = %v, want one containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || got.Attrs().Name != tc.want {
				t.Fatalf("bridgeOwning() = %v, %v; want %s", got, err, tc.want)
			}
		})
	}
}

// TestPortsOf checks only the links enslaved to the given master are returned,
// in order.
func TestPortsOf(t *testing.T) {
	links := []nl.Link{linkAt(true, "br0", 2, 0), linkAt(false, "veth1", 5, 2), linkAt(false, "veth2", 6, 3), linkAt(false, "veth3", 7, 2)}
	var names []string
	for _, l := range portsOf(links, 2) {
		names = append(names, l.Attrs().Name)
	}
	if want := []string{"veth1", "veth3"}; !slices.Equal(names, want) {
		t.Fatalf("portsOf() = %v, want %v", names, want)
	}
	if got := portsOf(links, 42); len(got) != 0 {
		t.Fatalf("portsOf(no ports) = %v, want none", got)
	}
}

// TestIndexHolding checks the interface holding the address is found by its
// index, and a missing address is an error.
func TestIndexHolding(t *testing.T) {
	addrs := []nl.Addr{addrOn(t, 1, "127.0.0.1/8"), addrOn(t, 4, "172.20.0.5/16")}
	got, err := indexHolding(addrs, netip.MustParseAddr("172.20.0.5"))
	if err != nil || got != 4 {
		t.Fatalf("indexHolding() = %d, %v; want 4", got, err)
	}
	if _, err := indexHolding(addrs, netip.MustParseAddr("172.20.0.6")); err == nil {
		t.Fatal("indexHolding() found an address nobody holds")
	}
}

// TestToLinkStatistics checks every reported counter is copied and nothing
// else.
func TestToLinkStatistics(t *testing.T) {
	got := toLinkStatistics(&nl.LinkStatistics{TxPackets: 1, RxPackets: 2, TxDropped: 3, RxDropped: 4, TxBytes: 99})
	want := LinkStatistics{TxPackets: 1, RxPackets: 2, TxDropped: 3, RxDropped: 4}
	if got != want {
		t.Fatalf("toLinkStatistics() = %+v, want %+v", got, want)
	}
}

// TestConsistentDump checks an interrupted dump is re-run until it is
// consistent, its partial result is never returned, other errors are not
// retried, and the retries are bounded.
func TestConsistentDump(t *testing.T) {
	ctx := context.Background()

	// Interrupted twice, then consistent: the third result wins
	calls := 0
	got, err := consistentDump(ctx, "links", func() ([]int, error) {
		calls++
		if calls < 3 {
			return []int{1}, nl.ErrDumpInterrupted
		}
		return []int{1, 2}, nil
	})
	if err != nil || calls != 3 || !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("consistentDump() = %v, %v after %d calls; want [1 2], nil after 3", got, err, calls)
	}

	// Another error is returned at once
	calls = 0
	boom := errors.New("boom")
	if _, err := consistentDump(ctx, "links", func() ([]int, error) { calls++; return nil, boom }); !errors.Is(err, boom) || calls != 1 {
		t.Fatalf("consistentDump(error) = %v after %d calls; want boom after 1", err, calls)
	}

	// Always interrupted: bounded, no partial result, still ErrDumpInterrupted
	calls = 0
	got, err = consistentDump(ctx, "links", func() ([]int, error) { calls++; return []int{1}, nl.ErrDumpInterrupted })
	if !errors.Is(err, nl.ErrDumpInterrupted) || got != nil || calls != dumpAttempts {
		t.Fatalf("consistentDump(always interrupted) = %v, %v after %d calls; want nil, ErrDumpInterrupted after %d", got, err, calls, dumpAttempts)
	}
}
