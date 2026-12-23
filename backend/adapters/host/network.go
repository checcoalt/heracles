package host

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"

	"heracles/backend/logging"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// InterfaceExists reports whether the host has a network interface by this
// name under /sys/class/net. A name that is not a single path component is
// an error.
func (p *Probe) InterfaceExists(ctx context.Context, name string) (bool, error) {
	return sysfsEntryExists(ctx, p.paths.netDir, name, "interface")
}

// RadioExists reports whether the host has an 802.11 radio (a wiphy, "phy0")
// by this name under /sys/class/ieee80211. A name that is not a single path
// component is an error.
func (p *Probe) RadioExists(ctx context.Context, name string) (bool, error) {
	return sysfsEntryExists(ctx, p.paths.radioDir, name, "radio")
}

// sysfsEntryExists reports whether dir holds an entry called name, refusing a
// name that would resolve outside dir or to dir itself.
func sysfsEntryExists(ctx context.Context, dir, name, kind string) (bool, error) {
	if !validEntryName(name) {
		return false, fmt.Errorf("invalid %s name %q", kind, name)
	}
	path := filepath.Join(dir, name)
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			logging.Trace(ctx, nil, "sysfs entry absent", "kind", kind, "name", name)
			return false, nil
		}
		return false, fmt.Errorf("stat %s: %w", path, err)
	}
	logging.Trace(ctx, nil, "sysfs entry present", "kind", kind, "name", name)
	return true, nil
}

// DeviceExists reports whether path exists and is a character device;
// anything else at that path is reported absent.
func (p *Probe) DeviceExists(ctx context.Context, path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			logging.Trace(ctx, nil, "device absent", "path", path)
			return false, nil
		}
		return false, fmt.Errorf("stat %s: %w", path, err)
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		logging.Trace(ctx, nil, "path is not a character device", "path", path, "mode", info.Mode().String())
		return false, nil
	}
	logging.Trace(ctx, nil, "device present", "path", path)
	return true, nil
}

// interfaceAddrs is one interface with the addresses it holds.
type interfaceAddrs struct {
	// name is the interface name.
	name string
	// addrs are the interface's addresses.
	addrs []net.Addr
}

// listInterfaceAddrs lists every host interface with its addresses; an
// interface whose addresses cannot be read is an error.
func listInterfaceAddrs() ([]interfaceAddrs, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list interfaces: %w", err)
	}
	out := make([]interfaceAddrs, 0, len(ifaces))
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			return nil, fmt.Errorf("read addresses of %s: %w", iface.Name, err)
		}
		out = append(out, interfaceAddrs{name: iface.Name, addrs: addrs})
	}
	return out, nil
}

// InterfaceForAddress returns the interface holding ip, or "" when none does
// or ip is malformed, unspecified or loopback. It errors when the interfaces
// or any interface's addresses cannot be read, so a guard never mistakes an
// unreadable host for a clear one.
func (p *Probe) InterfaceForAddress(ctx context.Context, ip string) (string, error) {
	addr := net.ParseIP(ip)
	if addr == nil || addr.IsUnspecified() || addr.IsLoopback() {
		logging.Trace(ctx, nil, "address names no protectable interface", "ip", ip)
		return "", nil
	}
	ifaces, err := p.addrs()
	if err != nil {
		return "", err
	}
	// Return the first interface holding ip
	for _, iface := range ifaces {
		for _, a := range iface.addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(addr) {
				logging.Trace(ctx, nil, "resolved address to interface", "ip", ip, "iface", iface.name)
				return iface.name, nil
			}
		}
	}
	logging.Trace(ctx, nil, "address is on no interface", "ip", ip)
	return "", nil
}

// routeDumpAttempts bounds how often listDefaultRoutes re-reads a routing
// table that changed while it was read.
const routeDumpAttempts = 5

// listDefaultRoutes lists the unicast default routes of family in the main
// table; a table that keeps changing while it is read is an error, since a
// partial list may miss an uplink.
func listDefaultRoutes(family int) ([]netlink.Route, error) {
	filter := &netlink.Route{Type: unix.RTN_UNICAST}
	var routes []netlink.Route
	var err error
	for range routeDumpAttempts {
		routes, err = netlink.RouteListFiltered(family, filter, netlink.RT_FILTER_TYPE|netlink.RT_FILTER_DST)
		if !errors.Is(err, netlink.ErrDumpInterrupted) {
			return routes, err
		}
	}
	return nil, err
}

// interfaceName returns the name of the interface of index.
func interfaceName(index int) (string, error) {
	iface, err := net.InterfaceByIndex(index)
	if err != nil {
		return "", fmt.Errorf("find interface %d: %w", index, err)
	}
	return iface.Name, nil
}

// DefaultRouteInterfaces returns every interface carrying an IPv4 or IPv6
// default route, every next hop of a multipath one included, without
// duplicates; none is an empty list.
func (p *Probe) DefaultRouteInterfaces(ctx context.Context) ([]string, error) {
	var ifaces []string
	for _, family := range []int{netlink.FAMILY_V4, netlink.FAMILY_V6} {
		routes, err := p.defaultRoutes(family)
		if err != nil {
			return nil, fmt.Errorf("read default routes: %w", err)
		}
		for _, route := range routes {
			// A multipath route names its interfaces in its next hops alone
			links := []int{route.LinkIndex}
			if len(route.MultiPath) > 0 {
				links = links[:0]
				for _, hop := range route.MultiPath {
					links = append(links, hop.LinkIndex)
				}
			}
			for _, link := range links {
				name, err := p.linkName(link)
				if err != nil {
					return nil, err
				}
				if !slices.Contains(ifaces, name) {
					ifaces = append(ifaces, name)
				}
			}
		}
	}
	logging.Trace(ctx, nil, "read default route interfaces", "ifaces", ifaces)
	return ifaces, nil
}
