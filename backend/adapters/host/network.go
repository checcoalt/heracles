package host

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"heracles/backend/logging"
)

// Route flags shared by /proc/net/route and /proc/net/ipv6_route.
const (
	// rtfUp marks a usable route.
	rtfUp = 0x0001
	// rtfReject marks an unreachable route, such as the kernel's IPv6 default on lo.
	rtfReject = 0x0200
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

// DefaultRouteInterfaces returns every interface carrying an up IPv4 or IPv6
// default route, in table order without duplicates; none is an empty list. A
// host without IPv6 has no IPv6 table, which is not an error.
func (p *Probe) DefaultRouteInterfaces(ctx context.Context) ([]string, error) {
	v4, err := parseFile(p.paths.procRoute, parseIPv4DefaultRoutes)
	if err != nil {
		return nil, err
	}
	v6, err := parseFile(p.paths.procIPv6Route, parseIPv6DefaultRoutes)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	// Merge the IPv6 uplinks after the IPv4 ones, once each
	ifaces := v4
	for _, name := range v6 {
		if !slices.Contains(ifaces, name) {
			ifaces = append(ifaces, name)
		}
	}
	logging.Trace(ctx, nil, "read default route interfaces", "ifaces", ifaces)
	return ifaces, nil
}

// parseIPv4DefaultRoutes returns the interfaces of the up default routes
// (0.0.0.0/0) in a /proc/net/route stream, without duplicates.
func parseIPv4DefaultRoutes(r io.Reader) ([]string, error) {
	const ifaceCol, destCol, flagsCol, maskCol = 0, 1, 3, 7
	return scanDefaultRoutes(r, func(fields []string) (string, bool) {
		if len(fields) <= maskCol || fields[destCol] != "00000000" || fields[maskCol] != "00000000" {
			return "", false
		}
		return fields[ifaceCol], routeUsable(fields[flagsCol])
	})
}

// parseIPv6DefaultRoutes returns the interfaces of the up, non-reject default
// routes (::/0) in a /proc/net/ipv6_route stream, without duplicates.
func parseIPv6DefaultRoutes(r io.Reader) ([]string, error) {
	const destCol, prefixCol, flagsCol, ifaceCol = 0, 1, 8, 9
	return scanDefaultRoutes(r, func(fields []string) (string, bool) {
		if len(fields) <= ifaceCol || fields[destCol] != strings.Repeat("0", 32) || fields[prefixCol] != "00" {
			return "", false
		}
		return fields[ifaceCol], routeUsable(fields[flagsCol])
	})
}

// scanDefaultRoutes collects, without duplicates, the interface match returns
// for each line of a routing table it accepts.
func scanDefaultRoutes(r io.Reader, match func(fields []string) (string, bool)) ([]string, error) {
	var ifaces []string
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		iface, ok := match(strings.Fields(scanner.Text()))
		if ok && !slices.Contains(ifaces, iface) {
			ifaces = append(ifaces, iface)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read routing table: %w", err)
	}
	return ifaces, nil
}

// routeUsable reports whether a hex flags column marks a route up and not
// rejecting; an unparsable column is not usable.
func routeUsable(flags string) bool {
	v, err := strconv.ParseUint(flags, 16, 32)
	return err == nil && v&rtfUp != 0 && v&rtfReject == 0
}
