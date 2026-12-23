package host

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/vishvananda/netlink"
)

// TestSysfsEntryExists reports presence, absence, a refused name and a stat
// failure, for both the interface and the radio lookups.
func TestSysfsEntryExists(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "eth0"), 0o750); err != nil {
		t.Fatal(err)
	}
	notDir := writeFixture(t, "not-a-dir", "x")
	cases := []struct {
		name    string
		dir     string
		entry   string
		want    bool
		wantErr bool
	}{
		{name: "present entry", dir: dir, entry: "eth0", want: true},
		{name: "absent entry", dir: dir, entry: "missing"},
		{name: "traversing name is an error", dir: dir, entry: "../eth0", wantErr: true},
		{name: "stat failure under a non-directory is an error", dir: notDir, entry: "anything", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := New()
			p.paths.netDir, p.paths.radioDir = tc.dir, tc.dir
			for lookup, fn := range map[string]func(context.Context, string) (bool, error){"InterfaceExists": p.InterfaceExists, "RadioExists": p.RadioExists} {
				if got, err := fn(t.Context(), tc.entry); (err != nil) != tc.wantErr || got != tc.want {
					t.Errorf("%s(%q) = %v, %v; want %v, error %v", lookup, tc.entry, got, err, tc.want, tc.wantErr)
				}
			}
		})
	}
}

// TestInterfaceExistsRealHost checks the real /sys/class/net: an impossible
// name is absent and the kernel's first listed interface is present.
func TestInterfaceExistsRealHost(t *testing.T) {
	p := New()
	if ok, err := p.InterfaceExists(t.Context(), "heracles-no-such-iface"); err != nil || ok {
		t.Fatalf("InterfaceExists(missing) = %v, %v; want false, nil", ok, err)
	}
	entries, err := os.ReadDir(p.paths.netDir)
	if err != nil || len(entries) == 0 {
		t.Skipf("no interfaces listed under %s", p.paths.netDir)
	}
	if ok, err := p.InterfaceExists(t.Context(), entries[0].Name()); err != nil || !ok {
		t.Fatalf("InterfaceExists(%q) = %v, %v; want true", entries[0].Name(), ok, err)
	}
}

// TestDeviceExists tells a character device from a regular file and a
// missing path, and reports a stat failure.
func TestDeviceExists(t *testing.T) {
	cases := []struct {
		name    string
		path    func(t *testing.T) string
		want    bool
		wantErr bool
	}{
		{name: "character device is present", path: func(*testing.T) string { return "/dev/null" }, want: true},
		{name: "regular file is absent", path: func(t *testing.T) string { return writeFixture(t, "ttyFAKE", "x") }},
		{name: "missing path is absent", path: func(t *testing.T) string { return filepath.Join(t.TempDir(), "absent") }},
		{
			name:    "path under a regular file is an error",
			path:    func(t *testing.T) string { return filepath.Join(writeFixture(t, "f", "x"), "child") },
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := tc.path(t)
			if got, err := New().DeviceExists(t.Context(), path); (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("DeviceExists(%q) = %v, %v; want %v, error %v", path, got, err, tc.want, tc.wantErr)
			}
		})
	}
}

// fakeAddrs returns an address lister serving ifaces, or err.
func fakeAddrs(ifaces []interfaceAddrs, err error) func() ([]interfaceAddrs, error) {
	return func() ([]interfaceAddrs, error) { return ifaces, err }
}

// TestInterfaceForAddress resolves an address to its interface, reports none
// for unprotectable or unassigned addresses, and fails closed when the
// interfaces cannot be read.
func TestInterfaceForAddress(t *testing.T) {
	lan := &net.IPNet{IP: net.ParseIP("192.0.2.10"), Mask: net.CIDRMask(24, 32)}
	host := fakeAddrs([]interfaceAddrs{{name: "lo"}, {name: "mgmt0", addrs: []net.Addr{lan}}}, nil)
	unreadable := errors.New("addrs unreadable")
	cases := []struct {
		name    string
		addrs   func() ([]interfaceAddrs, error)
		ip      string
		want    string
		wantErr error
	}{
		{name: "held address names its interface", addrs: host, ip: "192.0.2.10", want: "mgmt0"},
		{name: "unassigned address names none", addrs: host, ip: "203.0.113.1"},
		{name: "unspecified address names none", addrs: host, ip: "0.0.0.0"},
		{name: "IPv4 loopback names none", addrs: host, ip: "127.0.0.1"},
		{name: "IPv6 loopback names none", addrs: host, ip: "::1"},
		{name: "malformed address names none", addrs: host, ip: "not-an-ip"},
		{name: "unreadable interfaces fail closed", addrs: fakeAddrs(nil, unreadable), ip: "192.0.2.10", wantErr: unreadable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := New()
			p.addrs = tc.addrs
			got, err := p.InterfaceForAddress(t.Context(), tc.ip)
			if !errors.Is(err, tc.wantErr) || got != tc.want {
				t.Fatalf("InterfaceForAddress(%q) = %q, %v; want %q, %v", tc.ip, got, err, tc.want, tc.wantErr)
			}
		})
	}
}

// TestListInterfaceAddrsRealHost lists the real interfaces, one of which holds
// the loopback address.
func TestListInterfaceAddrsRealHost(t *testing.T) {
	ifaces, err := listInterfaceAddrs()
	if err != nil {
		t.Fatalf("listInterfaceAddrs(): %v", err)
	}
	loopback := net.ParseIP("127.0.0.1")
	for _, iface := range ifaces {
		for _, a := range iface.addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(loopback) {
				return
			}
		}
	}
	t.Fatalf("listInterfaceAddrs() = %+v; want an interface holding 127.0.0.1", ifaces)
}

// TestDefaultRouteInterfaces checks the uplinks of both families are merged
// without duplicates, every next hop of a multipath route is one, and a table
// or an interface that cannot be read is an error.
func TestDefaultRouteInterfaces(t *testing.T) {
	names := map[int]string{1: "eth0", 2: "wlan0", 3: "eth1"}
	broken := errors.New("unreadable")
	cases := []struct {
		name    string
		v4, v6  []netlink.Route
		v6Err   error
		want    []string
		wantErr bool
	}{
		{name: "both families once each", v4: []netlink.Route{{LinkIndex: 1}, {LinkIndex: 1}}, v6: []netlink.Route{{LinkIndex: 1}, {LinkIndex: 2}}, want: []string{"eth0", "wlan0"}},
		{name: "every next hop", v4: []netlink.Route{{MultiPath: []*netlink.NexthopInfo{{LinkIndex: 1}, {LinkIndex: 3}}}}, want: []string{"eth0", "eth1"}},
		{name: "no default route"},
		{name: "unreadable table", v4: []netlink.Route{{LinkIndex: 1}}, v6Err: broken, wantErr: true},
		{name: "unknown interface", v4: []netlink.Route{{LinkIndex: 9}}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := New()
			p.defaultRoutes = func(family int) ([]netlink.Route, error) {
				if family == netlink.FAMILY_V4 {
					return tc.v4, nil
				}
				return tc.v6, tc.v6Err
			}
			p.linkName = func(index int) (string, error) {
				if name, ok := names[index]; ok {
					return name, nil
				}
				return "", broken
			}
			got, err := p.DefaultRouteInterfaces(t.Context())
			if (err != nil) != tc.wantErr || !slices.Equal(got, tc.want) {
				t.Fatalf("DefaultRouteInterfaces() = %v, %v; want %v, error %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

// TestDefaultRouteInterfacesRealHost reads the host's real routes: every
// interface returned must exist under /sys/class/net.
func TestDefaultRouteInterfacesRealHost(t *testing.T) {
	p := New()
	ifaces, err := p.DefaultRouteInterfaces(t.Context())
	if err != nil {
		t.Fatalf("DefaultRouteInterfaces() = %v", err)
	}
	for _, name := range ifaces {
		if ok, err := p.InterfaceExists(t.Context(), name); err != nil || !ok {
			t.Errorf("default route interface %q: InterfaceExists = %v, %v; want true", name, ok, err)
		}
	}
}
