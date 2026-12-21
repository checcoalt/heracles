package netlink

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"

	"heracles/backend/logging"

	nl "github.com/vishvananda/netlink"
)

// dumpAttempts bounds how often consistentDump re-runs an interrupted dump.
const dumpAttempts = 5

// consistentDump runs dump, the netlink dump named what, until the kernel
// reports it consistent, at most dumpAttempts times. An interrupted dump (the
// table changed meanwhile, as when other scenarios create links) may miss
// entries, so its partial result is never returned.
func consistentDump[T any](ctx context.Context, what string, dump func() ([]T, error)) ([]T, error) {
	for attempt := 1; ; attempt++ {
		res, err := dump()
		if !errors.Is(err, nl.ErrDumpInterrupted) {
			return res, err
		}
		if attempt == dumpAttempts {
			return nil, fmt.Errorf("dump %s interrupted %d times: %w", what, attempt, err)
		}
		logging.Trace(ctx, nil, "netlink dump interrupted, retrying", "dump", what, "attempt", attempt)
	}
}

// tempName returns a random, kernel-valid interface name for an interface
// that has not reached its final name yet.
func tempName() string {
	var b [4]byte
	// crypto/rand.Read never returns an error: it aborts the process instead
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("cve%08x", binary.BigEndian.Uint32(b[:]))
}

// isLinkNotFound reports whether err is netlink's "no such link".
func isLinkNotFound(err error) bool {
	var notFound nl.LinkNotFoundError
	return errors.As(err, &notFound)
}

// needsUpForGateway reports whether a link with flags must be brought up
// before routes via gw can be installed on it: only when there is a gateway
// and the link is administratively down.
func needsUpForGateway(flags net.Flags, gw string) bool {
	return gw != "" && flags&net.FlagUp == 0
}

// gatewayRoutes returns the routes sending dsts (CIDRs) via gw on the link at
// index: the default route alone when dsts is empty.
func gatewayRoutes(index int, gw net.IP, dsts []string) ([]nl.Route, error) {
	if len(dsts) == 0 {
		return []nl.Route{{LinkIndex: index, Gw: gw}}, nil
	}
	routes := make([]nl.Route, 0, len(dsts))
	for _, d := range dsts {
		_, dst, err := net.ParseCIDR(d)
		if err != nil {
			return nil, fmt.Errorf("route %q: %w", d, err)
		}
		routes = append(routes, nl.Route{LinkIndex: index, Dst: dst, Gw: gw})
	}
	return routes, nil
}

// bridgeOwning returns the one bridge among links that holds one of addrs
// inside subnet. None, or more than one, is an error.
func bridgeOwning(links []nl.Link, addrs []nl.Addr, subnet *net.IPNet) (nl.Link, error) {
	// Index the links holding an address in the subnet
	holders := map[int]bool{}
	for _, a := range addrs {
		if a.IPNet != nil && subnet.Contains(a.IP) {
			holders[a.LinkIndex] = true
		}
	}

	// Keep the bridges among them
	var owners []nl.Link
	for _, link := range links {
		if _, ok := link.(*nl.Bridge); ok && holders[link.Attrs().Index] {
			owners = append(owners, link)
		}
	}
	switch len(owners) {
	case 0:
		return nil, fmt.Errorf("no host bridge holds an address in %s", subnet)
	case 1:
		return owners[0], nil
	default:
		return nil, fmt.Errorf("bridges %q and %q both hold an address in %s", owners[0].Attrs().Name, owners[1].Attrs().Name, subnet)
	}
}

// portsOf returns the links among links enslaved to the interface at master.
func portsOf(links []nl.Link, master int) []nl.Link {
	var ports []nl.Link
	for _, link := range links {
		if link.Attrs().MasterIndex == master {
			ports = append(ports, link)
		}
	}
	return ports
}

// indexHolding returns the index of the interface that holds ip among addrs.
func indexHolding(addrs []nl.Addr, ip netip.Addr) (int, error) {
	want := net.IP(ip.AsSlice())
	for _, a := range addrs {
		if a.IP.Equal(want) {
			return a.LinkIndex, nil
		}
	}
	return 0, fmt.Errorf("no interface in the namespace holds %s", ip)
}

// toLinkStatistics copies the kernel counters this adapter reports.
func toLinkStatistics(s *nl.LinkStatistics) LinkStatistics {
	return LinkStatistics{TxPackets: s.TxPackets, RxPackets: s.RxPackets, TxDropped: s.TxDropped, RxDropped: s.RxDropped}
}
