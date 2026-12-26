package render

import (
	"slices"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestNetworkScriptOrder checks the sections appear in dependency order, the
// custom lines stay contiguous, and the script starts with set -e and ends
// by sleeping.
func TestNetworkScriptOrder(t *testing.T) {
	c := &schema.NetworkDeviceConfig{
		Mode:    schema.NetworkModeFirewall,
		Mirrors: []schema.MirrorRule{{From: "eth1", To: "eth2"}},
		NAT:     "eth0",
		Vlans: []schema.VlanRule{{Iface: "eth3", Mode: schema.VlanModeTrunk, VlanIDs: []int{10},
			Addresses: []schema.VlanAddress{{VlanID: 10, Address: "10.0.10.1/24"}}}},
		Routes:      []schema.RouteRule{{Destination: "10.9.0.0/24", Via: "10.0.10.2"}},
		RateLimit:   []schema.RateLimitRule{{Iface: "eth1", Rate: "1mbit"}},
		VPN:         &schema.VpnConfig{ListenPort: 51820, Address: "10.99.0.1/24", PrivateKey: "k"},
		CustomLines: []string{"echo custom-a", "echo custom-b"},
	}
	got := NetworkScript(c)
	order := []string{"mirred", "MASQUERADE", "type vlan", "frrinit.sh start", "FORWARD DROP", "police rate", "wg-quick up", "echo custom-a\necho custom-b", "exec sleep infinity"}
	last := -1
	for _, marker := range order {
		i := strings.Index(got, marker)
		if i <= last {
			t.Fatalf("%q at %d, want after %d\n%s", marker, i, last, got)
		}
		last = i
	}
	if !strings.HasPrefix(got, "set -e\n\n") || !strings.HasSuffix(got, "\n\nexec sleep infinity\n") {
		t.Fatalf("script lacks its set -e header or sleep footer\n%s", got)
	}
}

// TestNetworkScriptOfAPlainSwitch checks a switch that sets nothing renders
// exactly the header, the bridge and the footer.
func TestNetworkScriptOfAPlainSwitch(t *testing.T) {
	c := &schema.NetworkDeviceConfig{Mode: schema.NetworkModeSwitch}
	want := "set -e\n\n" + strings.Join(bridgeBlock(c), "\n") + "\n\nexec sleep infinity\n"
	if got := NetworkScript(c); got != want {
		t.Fatalf("NetworkScript() =\n%s\nwant\n%s", got, want)
	}
}

// TestNetworkScriptModes checks what each mode renders, whatever else is set: a
// bridge only on a switch, a FORWARD policy only on a firewall, FRR only for
// routes or routing, and mirroring in every mode.
func TestNetworkScriptModes(t *testing.T) {
	route := []schema.RouteRule{{Destination: "10.0.0.0/24", Via: "10.0.1.1"}}
	cases := []struct {
		name                  string
		c                     schema.NetworkDeviceConfig
		bridge, frr, firewall bool
	}{
		{"switch", schema.NetworkDeviceConfig{Mode: schema.NetworkModeSwitch}, true, false, false},
		{"router", schema.NetworkDeviceConfig{Mode: schema.NetworkModeRouter}, false, false, false},
		{"firewall", schema.NetworkDeviceConfig{Mode: schema.NetworkModeFirewall}, false, false, true},
		{"router with a static route", schema.NetworkDeviceConfig{Mode: schema.NetworkModeRouter, Routes: route}, false, true, false},
		{"router with dynamic routing", schema.NetworkDeviceConfig{Mode: schema.NetworkModeRouter, Routing: &schema.RoutingConfig{}}, false, true, false},
		{"firewall with a static route", schema.NetworkDeviceConfig{Mode: schema.NetworkModeFirewall, Routes: route}, false, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.c.Mirrors = []schema.MirrorRule{{From: "eth1", To: "eth2"}}
			got := NetworkScript(&tc.c)
			checks := []struct {
				what   string
				marker string
				want   bool
			}{
				{"bridge", "ip link add br0 type bridge", tc.bridge},
				{"FRR", "frrinit.sh start", tc.frr},
				{"FORWARD policy", "-P FORWARD DROP", tc.firewall},
				{"mirror", "action mirred egress mirror dev 'eth2'", true},
			}
			for _, ck := range checks {
				if has := strings.Contains(got, ck.marker); has != ck.want {
					t.Errorf("%s rendered = %v, want %v\n%s", ck.what, has, ck.want, got)
				}
			}
		})
	}
}

// TestNetworkScriptQuotesAuthoredValues checks every authored value that
// reaches a command line appears only single-quoted.
func TestNetworkScriptQuotesAuthoredValues(t *testing.T) {
	const hostile = "eth0; rm -rf / #"
	cases := []struct {
		name string
		c    schema.NetworkDeviceConfig
	}{
		{"vlan port", schema.NetworkDeviceConfig{Mode: schema.NetworkModeSwitch, Vlans: []schema.VlanRule{{Iface: hostile, Mode: schema.VlanModeTrunk, VlanIDs: []int{10}}}}},
		{"vlan sub-interface", schema.NetworkDeviceConfig{Mode: schema.NetworkModeRouter, Vlans: []schema.VlanRule{{Iface: hostile, Mode: schema.VlanModeTrunk, VlanIDs: []int{10},
			Addresses: []schema.VlanAddress{{VlanID: 10, Address: hostile}}}}}},
		{"mirror", schema.NetworkDeviceConfig{Mirrors: []schema.MirrorRule{{From: hostile, To: hostile}}}},
		{"nat", schema.NetworkDeviceConfig{NAT: hostile}},
		{"dnat", schema.NetworkDeviceConfig{Dnat: []schema.DnatRule{{Port: 80, DestIP: hostile, DestPort: 80}}}},
		{"forward allow", schema.NetworkDeviceConfig{Mode: schema.NetworkModeFirewall, ForwardAllow: []schema.ForwardAllowRule{{
			InIface: hostile, OutIface: hostile, SrcIP: hostile, SrcMAC: hostile, Protocol: schema.ForwardProtocol(hostile)}}}},
		{"rate limit", schema.NetworkDeviceConfig{RateLimit: []schema.RateLimitRule{{Iface: hostile, Rate: hostile}}}},
		{"vrrp macvlan", schema.NetworkDeviceConfig{Routing: &schema.RoutingConfig{VRRP: []schema.VRRPInstance{{Iface: hostile, VRID: 1, VirtualIPs: []string{"10.0.0.1/24"}}}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := mainScript(NetworkScript(&tc.c))
			if !strings.Contains(got, hostile) {
				t.Fatalf("the authored value is missing\n%s", got)
			}
			for rest := got; ; {
				i := strings.Index(rest, hostile)
				if i < 0 {
					break
				}
				if i == 0 || rest[i-1] != '\'' {
					t.Fatalf("an authored value appears unquoted\n%s", got)
				}
				rest = rest[i+len(hostile):]
			}
		})
	}
}

// mainScript drops the quoted heredocs from script, whose contents the shell
// never parses.
func mainScript(script string) string {
	var out []string
	inHeredoc := false
	for line := range strings.SplitSeq(script, "\n") {
		switch {
		case strings.HasSuffix(line, "<<'EOF'"):
			inHeredoc = true
		case line == "EOF":
			inHeredoc = false
		case !inHeredoc:
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// TestNetworkScriptNATAndVPNMasqueradeOnce checks a node with NAT and a VPN
// is masqueraded once, by the NAT rule alone.
func TestNetworkScriptNATAndVPNMasqueradeOnce(t *testing.T) {
	got := NetworkScript(&schema.NetworkDeviceConfig{
		NAT: "eth0",
		VPN: &schema.VpnConfig{ListenPort: 51820, Address: "10.9.0.1/24", PrivateKey: "privkey"},
	})
	if n := strings.Count(got, "MASQUERADE"); n != 1 {
		t.Fatalf("NetworkScript() has %d MASQUERADE rules, want 1\n%s", n, got)
	}
}

// bridgeLoopHead is the start of every bridge port loop: skip the
// management interfaces, the captures' taps and the ports already configured.
var bridgeLoopHead = []string{
	"(seen=; while :; do",
	"  for n in $(ls /sys/class/net); do",
	`    case "$n" in lo|eth0|br0|htx-*) continue ;; esac`,
	`    i=$(stat -L -c %i /sys/class/net/"$n" 2>/dev/null) || continue`,
	`    case " $seen " in *" $n:$i "*) continue ;; esac`,
}

// TestBridgeBlock checks a switch creates br0 and enslaves each port once
// per instance, tagging VLANs when it has some, and a router renders none.
func TestBridgeBlock(t *testing.T) {
	loopTail := []string{"  done", pollPause, "done) &"}
	cases := []struct {
		name string
		c    schema.NetworkDeviceConfig
		want []string
	}{
		{"router renders nothing", schema.NetworkDeviceConfig{Mode: schema.NetworkModeRouter}, nil},
		{"plain switch", schema.NetworkDeviceConfig{Mode: schema.NetworkModeSwitch}, slices.Concat(
			[]string{"ip link add br0 type bridge", "ip link set br0 up"},
			bridgeLoopHead,
			[]string{`    ip link set "$n" master br0 && ip link set "$n" up && seen="$seen $n:$i" || true`},
			loopTail,
		)},
		{"stp and vlans", schema.NetworkDeviceConfig{Mode: schema.NetworkModeSwitch, STP: true, Vlans: []schema.VlanRule{
			{Iface: "eth1", Mode: schema.VlanModeAccess, VlanIDs: []int{10}},
			{Iface: "eth2", Mode: schema.VlanModeTrunk, VlanIDs: []int{20, 30}},
		}}, slices.Concat(
			[]string{
				"ip link add br0 type bridge", "ip link set br0 up",
				"ip link set br0 type bridge stp_state 1", "ip link set br0 type bridge vlan_filtering 1",
			},
			bridgeLoopHead,
			[]string{
				`    ip link set "$n" master br0 && ip link set "$n" up && case "$n" in`,
				`      'eth1') bridge vlan add dev "$n" vid 10 pvid untagged 2>/dev/null && bridge vlan del dev "$n" vid 1 2>/dev/null ;;`,
				`      'eth2') bridge vlan add dev "$n" vid 20 2>/dev/null && bridge vlan add dev "$n" vid 30 2>/dev/null ;;`,
				`    esac && seen="$seen $n:$i" || true`,
			},
			loopTail,
		)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := bridgeBlock(&tc.c); !slices.Equal(got, tc.want) {
				t.Fatalf("bridgeBlock() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

// TestVlanPortCommands checks an access port gets its VLAN untagged and
// leaves vid 1 unless that is its VLAN, and a trunk port gets every VLAN.
func TestVlanPortCommands(t *testing.T) {
	cases := []struct {
		name string
		v    schema.VlanRule
		want []string
	}{
		{"access leaves vid 1", schema.VlanRule{Mode: schema.VlanModeAccess, VlanIDs: []int{10}}, []string{
			`bridge vlan add dev "$n" vid 10 pvid untagged 2>/dev/null`,
			`bridge vlan del dev "$n" vid 1 2>/dev/null`,
		}},
		{"access on vid 1 keeps it", schema.VlanRule{Mode: schema.VlanModeAccess, VlanIDs: []int{1}}, []string{
			`bridge vlan add dev "$n" vid 1 pvid untagged 2>/dev/null`,
		}},
		{"trunk tags every vlan", schema.VlanRule{Mode: schema.VlanModeTrunk, VlanIDs: []int{20, 30}}, []string{
			`bridge vlan add dev "$n" vid 20 2>/dev/null`,
			`bridge vlan add dev "$n" vid 30 2>/dev/null`,
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := vlanPortCommands(tc.v); !slices.Equal(got, tc.want) {
				t.Fatalf("vlanPortCommands() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestNatBlock checks the masquerade out of NAT and, per port forward, a
// DNAT for traffic addressed to the node and a hairpin masquerade scoped to
// that forward's own destination.
func TestNatBlock(t *testing.T) {
	cases := []struct {
		name string
		c    schema.NetworkDeviceConfig
		want []string
	}{
		{"nothing without nat or dnat", schema.NetworkDeviceConfig{Mode: schema.NetworkModeRouter}, nil},
		{"nat alone", schema.NetworkDeviceConfig{NAT: "eth0"}, []string{
			"iptables -t nat -A POSTROUTING -o 'eth0' -j MASQUERADE",
		}},
		{"two forwards", schema.NetworkDeviceConfig{Dnat: []schema.DnatRule{
			{Port: 8080, DestIP: "10.0.1.5", DestPort: 80},
			{Port: 9090, DestIP: "10.0.1.6", DestPort: 443},
		}}, []string{
			"iptables -t nat -A PREROUTING -m addrtype --dst-type LOCAL -p tcp --dport 8080 -j DNAT --to-destination '10.0.1.5':80",
			"iptables -t nat -A POSTROUTING -p tcp --dport 80 -d '10.0.1.5' -j MASQUERADE",
			"iptables -t nat -A PREROUTING -m addrtype --dst-type LOCAL -p tcp --dport 9090 -j DNAT --to-destination '10.0.1.6':443",
			"iptables -t nat -A POSTROUTING -p tcp --dport 443 -d '10.0.1.6' -j MASQUERADE",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := natBlock(&tc.c); !slices.Equal(got, tc.want) {
				t.Fatalf("natBlock() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestVlanSubInterfaceBlock checks one addressed 802.1Q sub-interface is
// created per trunk address, and none for a rule without addresses.
func TestVlanSubInterfaceBlock(t *testing.T) {
	trunk := schema.VlanRule{Iface: "eth1", Mode: schema.VlanModeTrunk, VlanIDs: []int{10},
		Addresses: []schema.VlanAddress{{VlanID: 10, Address: "10.0.10.1/24"}}}
	unaddressed := schema.VlanRule{Iface: "eth1", Mode: schema.VlanModeTrunk, VlanIDs: []int{10}}
	cases := []struct {
		name string
		c    schema.NetworkDeviceConfig
		want string
	}{
		{"trunk without addresses", schema.NetworkDeviceConfig{Mode: schema.NetworkModeSwitch, Vlans: []schema.VlanRule{unaddressed}}, ""},
		{"router trunk", schema.NetworkDeviceConfig{Mode: schema.NetworkModeRouter, Vlans: []schema.VlanRule{trunk}},
			"(while :; do\n" +
				"  if [ ! -e /sys/class/net/'eth1.10' ] && [ -e /sys/class/net/'eth1' ]; then\n" +
				"    ip link set 'eth1' up &&\n" +
				"    ip link add link 'eth1' name 'eth1.10' type vlan id 10 &&\n" +
				"    ip addr add '10.0.10.1/24' dev 'eth1.10' &&\n" +
				"    ip link set 'eth1.10' up ||\n" +
				"    ip link del 'eth1.10' 2>/dev/null || true\n" +
				"  fi\n" +
				pollPause + "\n" +
				"done) &"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := strings.Join(vlanSubInterfaceBlock(&tc.c), "\n"); got != tc.want {
				t.Fatalf("vlanSubInterfaceBlock() =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

// TestVRRPInterfaceBlock checks a VRRP instance gets a guarded macvlan with its
// virtual MAC and addresses, and nothing renders without VRRP.
func TestVRRPInterfaceBlock(t *testing.T) {
	for _, c := range []*schema.NetworkDeviceConfig{{}, {Routing: &schema.RoutingConfig{}}} {
		if got := vrrpInterfaceBlock(c); got != nil {
			t.Fatalf("vrrpInterfaceBlock() without VRRP = %q, want nil", got)
		}
	}
	c := &schema.NetworkDeviceConfig{Routing: &schema.RoutingConfig{VRRP: []schema.VRRPInstance{
		{Iface: "eth1", VRID: 16, VirtualIPs: []string{"10.0.0.254/24"}},
	}}}
	want := "(while :; do\n" +
		"  if [ ! -e /sys/class/net/'vrrp4-16' ] && [ -e /sys/class/net/'eth1' ]; then\n" +
		"    ip link add link 'eth1' name 'vrrp4-16' type macvlan mode bridge &&\n" +
		"    ip link set dev 'vrrp4-16' address 00:00:5e:00:01:10 &&\n" +
		"    ip addr add '10.0.0.254/24' dev 'vrrp4-16' &&\n" +
		"    ip link set dev 'vrrp4-16' up ||\n" +
		"    ip link del 'vrrp4-16' 2>/dev/null || true\n" +
		"  fi\n" +
		pollPause + "\n" +
		"done) &"
	if got := strings.Join(vrrpInterfaceBlock(c), "\n"); got != want {
		t.Fatalf("vrrpInterfaceBlock() =\n%s\nwant\n%s", got, want)
	}
}

// TestFirewallBlock checks the FORWARD chain: default DROP and return traffic,
// the allow rules, then the drop log.
func TestFirewallBlock(t *testing.T) {
	base := []string{
		"iptables -P FORWARD DROP",
		"iptables -A FORWARD -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT",
	}
	cases := []struct {
		name string
		c    schema.NetworkDeviceConfig
		want []string
	}{
		{"router without filtering", schema.NetworkDeviceConfig{Mode: schema.NetworkModeRouter}, nil},
		{"firewall alone", schema.NetworkDeviceConfig{Mode: schema.NetworkModeFirewall}, base},
		{"allow rules, then the log", schema.NetworkDeviceConfig{Mode: schema.NetworkModeFirewall, LogDrops: true, ForwardAllow: []schema.ForwardAllowRule{
			{InIface: "eth1", OutIface: "eth2"},
			{InIface: "eth1", OutIface: "eth2", SrcIP: "10.0.1.0/24"},
		}}, slices.Concat(base, []string{
			"iptables -A FORWARD -i 'eth1' -o 'eth2' -j ACCEPT",
			"iptables -A FORWARD -i 'eth1' -o 'eth2' -s '10.0.1.0/24' -j ACCEPT",
			`iptables -A FORWARD -j LOG --log-prefix "heracles-fw-drop: "`,
		})},
		{"log drops alone", schema.NetworkDeviceConfig{Mode: schema.NetworkModeFirewall, LogDrops: true}, slices.Concat(base, []string{
			`iptables -A FORWARD -j LOG --log-prefix "heracles-fw-drop: "`,
		})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := firewallBlock(&tc.c); !slices.Equal(got, tc.want) {
				t.Fatalf("firewallBlock() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

// TestForwardAllowLine checks the optional fields render in the fixed order
// the frontend's script import parses.
func TestForwardAllowLine(t *testing.T) {
	cases := []struct {
		name string
		f    schema.ForwardAllowRule
		want string
	}{
		{"interfaces only", schema.ForwardAllowRule{InIface: "eth1", OutIface: "eth0"},
			"iptables -A FORWARD -i 'eth1' -o 'eth0' -j ACCEPT"},
		{"every field", schema.ForwardAllowRule{
			InIface: "eth1", OutIface: "eth0", Protocol: schema.ForwardProtocolTCP,
			SrcIP: "10.0.1.0/24", DstIP: "10.0.2.5", DstPort: 502, SrcMAC: "aa:bb:cc:dd:ee:ff",
		}, "iptables -A FORWARD -i 'eth1' -o 'eth0' -p 'tcp' -s '10.0.1.0/24' -d '10.0.2.5' --dport 502 -m mac --mac-source 'aa:bb:cc:dd:ee:ff' -j ACCEPT"},
		{"icmp", schema.ForwardAllowRule{InIface: "eth1", OutIface: "eth2", Protocol: schema.ForwardProtocolICMP},
			"iptables -A FORWARD -i 'eth1' -o 'eth2' -p 'icmp' -j ACCEPT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := forwardAllowLine(tc.f); got != tc.want {
				t.Fatalf("forwardAllowLine() =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

// TestVpnBlock checks wg0.conf is written through a quoted heredoc, with a
// peer's optional lines only when set, then the tunnel brought up.
func TestVpnBlock(t *testing.T) {
	if got := vpnBlock(&schema.NetworkDeviceConfig{}); got != nil {
		t.Fatalf("vpnBlock() without a VPN = %q, want nil", got)
	}
	c := &schema.NetworkDeviceConfig{VPN: &schema.VpnConfig{
		ListenPort: 51820, Address: "10.9.0.1/24", PrivateKey: "privkey",
		Peers: []schema.WireguardPeer{
			{PublicKey: "pub1", AllowedIPs: "10.9.0.2/32", Endpoint: "192.0.2.4:51820", PersistentKeepalive: 25},
			{PublicKey: "pub2", AllowedIPs: "10.9.0.3/32"},
		},
	}}
	want := []string{
		"mkdir -p /etc/wireguard",
		"cat > /etc/wireguard/wg0.conf <<'EOF'",
		"[Interface]", "PrivateKey = privkey", "Address = 10.9.0.1/24", "ListenPort = 51820",
		"", "[Peer]", "PublicKey = pub1", "AllowedIPs = 10.9.0.2/32", "Endpoint = 192.0.2.4:51820", "PersistentKeepalive = 25",
		"", "[Peer]", "PublicKey = pub2", "AllowedIPs = 10.9.0.3/32",
		"EOF",
		"wg-quick up wg0",
	}
	if got := vpnBlock(c); !slices.Equal(got, want) {
		t.Fatalf("vpnBlock() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
