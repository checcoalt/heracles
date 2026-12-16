package host

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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

// routeHeader is /proc/net/route's header line.
const routeHeader = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"

// TestParseIPv4DefaultRoutes keeps every up 0.0.0.0/0 route, once each, and
// skips the header, other prefixes, down routes and truncated rows.
func TestParseIPv4DefaultRoutes(t *testing.T) {
	cases := []struct {
		name  string
		table string
		want  []string
	}{
		{"default after a specific route", routeHeader + "eth1\t0000050A\t00000000\t0001\t0\t0\t261\t0000FFFF\t0\t0\t0\n" + "eth0\t00000000\t0100A8C0\t0003\t0\t0\t45\t00000000\t0\t0\t0\n", []string{"eth0"}},
		{"every uplink kept once", routeHeader + "eth0\t00000000\t0100A8C0\t0003\t0\t0\t45\t00000000\t0\t0\t0\n" + "wlan0\t00000000\t0100A8C0\t0003\t0\t0\t600\t00000000\t0\t0\t0\n" + "eth0\t00000000\t0200A8C0\t0003\t0\t0\t90\t00000000\t0\t0\t0\n", []string{"eth0", "wlan0"}},
		{"0.0.0.0/1 is not a default route", routeHeader + "tun0\t00000000\t00000000\t0001\t0\t0\t0\t00000080\t0\t0\t0\n", nil},
		{"down route skipped", routeHeader + "eth0\t00000000\t0100A8C0\t0002\t0\t0\t45\t00000000\t0\t0\t0\n", nil},
		{"reject route skipped", routeHeader + "eth0\t00000000\t00000000\t0201\t0\t0\t45\t00000000\t0\t0\t0\n", nil},
		{"unparsable flags skipped", routeHeader + "eth0\t00000000\t00000000\tzz\t0\t0\t45\t00000000\t0\t0\t0\n", nil},
		{"no default route", routeHeader + "eth0\t0000050A\t00000000\t0001\t0\t0\t261\t0000FFFF\t0\t0\t0\n", nil},
		{"truncated row skipped", routeHeader + "eth0\t00000000\t00000000\t0001\n", nil},
		{"empty table", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseIPv4DefaultRoutes(strings.NewReader(tc.table))
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("parseIPv4DefaultRoutes() = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

// TestParseIPv6DefaultRoutes keeps an up ::/0 route and skips the kernel's
// reject default on lo and non-default routes.
func TestParseIPv6DefaultRoutes(t *testing.T) {
	zero := strings.Repeat("0", 32)
	table := zero + " 00 " + zero + " 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003 eth1\n" +
		zero + " 00 " + zero + " 00 " + zero + " ffffffff 00000001 00000000 00200200 lo\n" +
		"20010db8000000000000000000000000 40 " + zero + " 00 " + zero + " 00000100 00000001 00000000 00000001 eth2\n" +
		zero + " 01 " + zero + " 00 " + zero + " 00000100 00000001 00000000 00000001 eth3\n"
	got, err := parseIPv6DefaultRoutes(strings.NewReader(table))
	if err != nil || !slices.Equal(got, []string{"eth1"}) {
		t.Fatalf("parseIPv6DefaultRoutes() = %v, %v; want [eth1]", got, err)
	}
}

// TestParseDefaultRoutesReadError reports a scan failure, including an
// over-long line.
func TestParseDefaultRoutesReadError(t *testing.T) {
	want := errors.New("interrupted")
	if _, err := parseIPv4DefaultRoutes(errReader{err: want}); !errors.Is(err, want) {
		t.Fatalf("parseIPv4DefaultRoutes(errReader) = %v; want %v", err, want)
	}
	if _, err := parseIPv6DefaultRoutes(strings.NewReader(strings.Repeat("x", 70*1024))); err == nil {
		t.Fatal("parseIPv6DefaultRoutes(over-long line) = nil error, want an error")
	}
}

// TestDefaultRouteInterfaces merges both tables without duplicates, treats a
// missing IPv6 table as none, and reports a missing IPv4 table or an
// unreadable IPv6 one.
func TestDefaultRouteInterfaces(t *testing.T) {
	zero := strings.Repeat("0", 32)
	v4 := routeHeader + "eth0\t00000000\t0100A8C0\t0003\t0\t0\t45\t00000000\t0\t0\t0\n"
	v6 := zero + " 00 " + zero + " 00 " + zero + " 00000400 00000001 00000000 00000003 eth0\n" +
		zero + " 00 " + zero + " 00 " + zero + " 00000400 00000001 00000000 00000003 wlan0\n"
	cases := []struct {
		name    string
		v4, v6  func(t *testing.T) string
		want    []string
		wantErr bool
	}{
		{
			name: "both tables merged without duplicates",
			v4:   func(t *testing.T) string { return writeFixture(t, "route", v4) },
			v6:   func(t *testing.T) string { return writeFixture(t, "ipv6_route", v6) },
			want: []string{"eth0", "wlan0"},
		},
		{
			name: "missing IPv6 table is none",
			v4:   func(t *testing.T) string { return writeFixture(t, "route", v4) },
			v6:   func(t *testing.T) string { return filepath.Join(t.TempDir(), "absent") },
			want: []string{"eth0"},
		},
		{
			name:    "unreadable IPv6 table is an error",
			v4:      func(t *testing.T) string { return writeFixture(t, "route", v4) },
			v6:      func(t *testing.T) string { return t.TempDir() },
			wantErr: true,
		},
		{
			name:    "missing IPv4 table is an error",
			v4:      func(t *testing.T) string { return filepath.Join(t.TempDir(), "absent") },
			v6:      func(t *testing.T) string { return writeFixture(t, "ipv6_route", v6) },
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := New()
			p.paths.procRoute, p.paths.procIPv6Route = tc.v4(t), tc.v6(t)
			got, err := p.DefaultRouteInterfaces(t.Context())
			if (err != nil) != tc.wantErr || !slices.Equal(got, tc.want) {
				t.Fatalf("DefaultRouteInterfaces() = %v, %v; want %v, error %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

// TestDefaultRouteInterfacesRealHost reads the host's real tables: every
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
