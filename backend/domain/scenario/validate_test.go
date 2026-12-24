package scenario

import (
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestRawResourcesValidate checks a nil receiver, negative fields, an invalid
// cpuset, and all-zero limits mapping to no block.
func TestRawResourcesValidate(t *testing.T) {
	if got, err := validateResources((*rawResources)(nil)); err != nil || got != nil {
		t.Fatalf("validate() of a nil receiver = %+v, %v, want nil, nil", got, err)
	}
	if _, err := validateResources(&rawResources{CPU: -1}); err == nil {
		t.Fatal("expected an error for a negative cpu")
	}
	if _, err := validateResources(&rawResources{MemoryMiB: -1}); err == nil {
		t.Fatal("expected an error for a negative memory_mib")
	}
	if got, err := validateResources(&rawResources{}); err != nil || got != nil {
		t.Fatalf("validate() of an all-zero block = %+v, %v, want nil, nil", got, err)
	}
	want := &schema.Resources{CPU: 2, MemoryMiB: 512}
	got, err := validateResources(&rawResources{CPU: 2, MemoryMiB: 512})
	if err != nil || *got != *want {
		t.Fatalf("validate() = %+v, %v, want %+v, nil", got, err, want)
	}
}

// TestRawResourcesValidateCPUSet checks valid cpuset lists are accepted and
// kept, invalid ones rejected, and a cpuset-only block is non-nil.
func TestRawResourcesValidateCPUSet(t *testing.T) {
	for _, valid := range []string{"0", "0-2", "0,2,4", "0-1,4"} {
		got, err := validateResources(&rawResources{CPUSet: valid})
		if err != nil {
			t.Fatalf("validate() of cpuset %q returned error: %v", valid, err)
		}
		if got == nil || got.CPUSet != valid {
			t.Fatalf("validate() of cpuset %q = %+v, want CPUSet %q", valid, got, valid)
		}
	}
	for _, invalid := range []string{"a-2", "0-", "0,,2", "-1", "0 -2"} {
		if _, err := validateResources(&rawResources{CPUSet: invalid}); err == nil {
			t.Fatalf("expected an error for invalid cpuset %q", invalid)
		}
	}
}

// TestRawEgressValidateNil checks a nil receiver (no egress block authored)
// validates to a nil domain value with no error -- the deployer reads this
// as the secure default, mode "none".
func TestRawEgressValidateNil(t *testing.T) {
	if got, err := validateEgress((*rawEgress)(nil)); err != nil || got != nil {
		t.Fatalf("validate() of a nil receiver = %+v, %v, want nil, nil", got, err)
	}
}

// TestRawEgressValidateEmptyDefaultsToNone checks an authored block with no
// mode set defaults to "none" rather than being rejected -- an empty
// egress: {} block should not be an error just because it is authored.
func TestRawEgressValidateEmptyDefaultsToNone(t *testing.T) {
	got, err := validateEgress(&rawEgress{})
	if err != nil {
		t.Fatalf("validate(): %v", err)
	}
	if got == nil || got.Mode != "none" {
		t.Fatalf("validate() = %+v, want Mode %q", got, "none")
	}
}

// TestRawEgressValidateModes checks every accepted mode round-trips, and an
// unknown mode is rejected.
func TestRawEgressValidateModes(t *testing.T) {
	for _, mode := range []schema.EgressMode{"none", "internet"} {
		got, err := validateEgress(&rawEgress{Mode: mode})
		if err != nil {
			t.Fatalf("validate() of mode %q: %v", mode, err)
		}
		if got == nil || got.Mode != mode {
			t.Fatalf("validate() of mode %q = %+v", mode, got)
		}
	}
	if _, err := validateEgress(&rawEgress{Mode: "everything"}); err == nil {
		t.Fatal("expected an error for an unknown egress mode")
	}
}

// TestRawEgressValidateAllowlist checks mode "allowlist" requires at least
// one Allow entry, accepts a well-formed "host:port" entry, and rejects a
// malformed one.
func TestRawEgressValidateAllowlist(t *testing.T) {
	if _, err := validateEgress(&rawEgress{Mode: "allowlist"}); err == nil {
		t.Fatal("expected an error for mode \"allowlist\" with no allow entries")
	}
	valid := []string{"api.example.com:443", "10.0.5.0/24:8883", "10.0.5.7/24:22", "93.184.216.34:80"}
	got, err := validateEgress(&rawEgress{Mode: "allowlist", Allow: valid})
	if err != nil {
		t.Fatalf("validate(): %v", err)
	}
	if got == nil || len(got.Allow) != len(valid) {
		t.Fatalf("validate() = %+v, want %d allow entries", got, len(valid))
	}
	for _, invalid := range []string{
		"no-port", "host:", "host:notaport", "host:99999",
		"fd00::/8:443", "10.0.0.0/33:443", "-bad.example:443", "a b:443",
	} {
		if _, err := validateEgress(&rawEgress{Mode: "allowlist", Allow: []string{invalid}}); err == nil {
			t.Fatalf("expected an error for allow entry %q", invalid)
		}
	}
}

// TestRawEgressValidateAllowOutsideAllowlistMode checks allow entries are
// rejected under a mode other than allowlist.
func TestRawEgressValidateAllowOutsideAllowlistMode(t *testing.T) {
	if _, err := validateEgress(&rawEgress{Mode: "internet", Allow: []string{"api.example.com:443"}}); err == nil {
		t.Fatal("expected an error for allow entries with mode \"internet\"")
	}
}

// TestRawNetworkDeviceValidateNil checks a nil receiver
// domain value with no error, the same no-block-authored convention every
// other optional raw type follows.
func TestRawNetworkDeviceValidateNil(t *testing.T) {
	got, err := (*rawNetworkDevice)(nil).validate()
	if err != nil || got != nil {
		t.Fatalf("validate() of a nil receiver = %+v, %v, want nil, nil", got, err)
	}
}

// TestRawNetworkDeviceValidateRejects checks each network_device field rule
// rejects its invalid input (vlans, mirrors, routes, forward_allow,
// rate_limit, dnat and vpn).
func TestRawNetworkDeviceValidateRejects(t *testing.T) {
	cases := map[string]*rawNetworkDevice{
		"bad vlan mode": {
			Vlans: []rawVlanRule{{Iface: "eth1", Mode: "bogus", VlanIDs: []int{1}}},
		},
		"access vlan with two ids": {
			Vlans: []rawVlanRule{{Iface: "eth1", Mode: "access", VlanIDs: []int{1, 2}}},
		},
		"trunk vlan with no ids": {
			Vlans: []rawVlanRule{{Iface: "eth1", Mode: "trunk", VlanIDs: nil}},
		},
		"vlan id out of range": {
			Vlans: []rawVlanRule{{Iface: "eth1", Mode: "access", VlanIDs: []int{4095}}},
		},
		"vlan empty iface": {
			Vlans: []rawVlanRule{{Iface: "", Mode: "access", VlanIDs: []int{1}}},
		},
		"mirror missing to": {
			Mirrors: []rawMirrorRule{{From: "eth1", To: ""}},
		},
		"mirror from equals to": {
			Mirrors: []rawMirrorRule{{From: "eth1", To: "eth1"}},
		},
		"mirror destination is also a source": {
			Mirrors: []rawMirrorRule{{From: "eth1", To: "eth2"}, {From: "eth2", To: "eth3"}},
		},
		"mirror bad direction": {
			Mirrors: []rawMirrorRule{{From: "eth1", To: "eth2", Direction: "sideways"}},
		},
		"route missing via": {
			Routes: []rawRouteRule{{Destination: "10.0.0.0/24", Via: ""}},
		},
		"route destination has host bits set": {
			Routes: []rawRouteRule{{Destination: "10.30.0.1/24", Via: "10.0.1.1"}},
		},
		"route ipv6": {
			Routes: []rawRouteRule{{Destination: "fd00::/64", Via: "fd00::1"}},
		},
		"route destination with zero-padded length": {
			Routes: []rawRouteRule{{Destination: "10.30.0.0/024", Via: "10.0.1.1"}},
		},
		"vlan address ipv6": {
			Router: true, Vlans: []rawVlanRule{{Iface: "eth1", Mode: "trunk", VlanIDs: []int{10}, Addresses: []schema.VlanAddress{{VlanID: 10, Address: "fd00::1/64"}}}},
		},
		"route destination not a valid cidr": {
			Routes: []rawRouteRule{{Destination: "not-a-cidr", Via: "10.0.1.1"}},
		},
		"dnat port out of range": {
			Dnat: []rawDnatRule{{Port: 70000, DestIP: "10.0.1.5", DestPort: 80}},
		},
		"vlan iface with a space": {
			Vlans: []rawVlanRule{{Iface: "eth 1", Mode: "access", VlanIDs: []int{1}}},
		},
		"mirror iface too long": {
			Mirrors: []rawMirrorRule{{From: "eth1", To: "an-interface-name-too-long"}},
		},
		"nat iface with a quote": {
			NAT: "eth0'",
		},
		"forward_allow iface with a slash": {
			Router: true, ForwardAllow: []rawForwardAllowRule{{InIface: "eth1/x", OutIface: "eth0"}},
		},
		"rate_limit iface with a space": {
			RateLimit: []rawRateLimitRule{{Iface: "eth 1", Rate: "1mbit"}},
		},
		"dnat dest_ip not an address": {
			Dnat: []rawDnatRule{{Port: 8080, DestIP: "web.local", DestPort: 80}},
		},
		"dnat missing dest_ip": {
			Dnat: []rawDnatRule{{Port: 8080, DestIP: "", DestPort: 80}},
		},
		"dnat dest_ip ipv6": {
			Dnat: []rawDnatRule{{Port: 8080, DestIP: "fd00:1::5", DestPort: 80}},
		},
		"forward_allow missing out_iface": {
			Router: true, ForwardAllow: []rawForwardAllowRule{{InIface: "eth1", OutIface: ""}},
		},
		"forward_allow bad protocol": {
			Router: true, ForwardAllow: []rawForwardAllowRule{{InIface: "eth1", OutIface: "eth0", Protocol: "sctp"}},
		},
		"forward_allow dst_port without protocol": {
			Router: true, ForwardAllow: []rawForwardAllowRule{{InIface: "eth1", OutIface: "eth0", DstPort: 502}},
		},
		"forward_allow dst_port out of range": {
			Router: true, ForwardAllow: []rawForwardAllowRule{{InIface: "eth1", OutIface: "eth0", Protocol: "tcp", DstPort: 70000}},
		},
		"forward_allow src_ip not an ip or cidr": {
			Router: true, ForwardAllow: []rawForwardAllowRule{{InIface: "eth1", OutIface: "eth0", SrcIP: "not-an-ip"}},
		},
		"forward_allow dst_ip not an ip or cidr": {
			Router: true, ForwardAllow: []rawForwardAllowRule{{InIface: "eth1", OutIface: "eth0", DstIP: "not-an-ip"}},
		},
		"forward_allow dst_ip ipv6": {
			Router: true, ForwardAllow: []rawForwardAllowRule{{InIface: "eth1", OutIface: "eth0", DstIP: "fd00:2::5"}},
		},
		"forward_allow src_mac malformed": {
			Router: true, ForwardAllow: []rawForwardAllowRule{{InIface: "eth1", OutIface: "eth0", SrcMAC: "not-a-mac"}},
		},
		"rate_limit missing rate": {
			RateLimit: []rawRateLimitRule{{Iface: "eth1", Rate: ""}},
		},
		"rate_limit not a tc bandwidth value": {
			RateLimit: []rawRateLimitRule{{Iface: "eth1", Rate: "100/s"}},
		},
		"vpn port out of range": {
			VPN: &rawVpnConfig{ListenPort: 0, Address: "10.9.0.1/24", PrivateKey: "k"},
		},
		"vpn missing private_key": {
			VPN: &rawVpnConfig{ListenPort: 51820, Address: "10.9.0.1/24", PrivateKey: ""},
		},
		"vpn private_key breaks the heredoc": {
			VPN: &rawVpnConfig{ListenPort: 51820, Address: "10.9.0.1/24", PrivateKey: "k\nEOF\ntouch /pwned"},
		},
		"vpn peer endpoint breaks the heredoc": {
			VPN: &rawVpnConfig{
				ListenPort: 51820, Address: "10.9.0.1/24", PrivateKey: "k",
				Peers: []rawWireguardPeer{{PublicKey: "p", AllowedIPs: "10.0.0.0/24", Endpoint: "1.2.3.4:51820\nEOF"}},
			},
		},
		"vpn address ipv6": {
			VPN: &rawVpnConfig{ListenPort: 51820, Address: "fd00::1/64", PrivateKey: "k"},
		},
		"vpn peer allowed_ips ipv6": {
			VPN: &rawVpnConfig{
				ListenPort: 51820, Address: "10.9.0.1/24", PrivateKey: "k",
				Peers: []rawWireguardPeer{{PublicKey: "p", AllowedIPs: "10.0.0.0/24, fd00::/64"}},
			},
		},
		"vpn peer endpoint not an address": {
			VPN: &rawVpnConfig{
				ListenPort: 51820, Address: "10.9.0.1/24", PrivateKey: "k",
				Peers: []rawWireguardPeer{{PublicKey: "p", AllowedIPs: "10.0.0.0/24", Endpoint: "10.0.0.300:51820"}},
			},
		},
		"vpn two addresses": {
			VPN: &rawVpnConfig{ListenPort: 51820, Address: "10.9.0.1/24, 10.8.0.1/24", PrivateKey: "k"},
		},
		"vpn peer endpoint ipv6": {
			VPN: &rawVpnConfig{
				ListenPort: 51820, Address: "10.9.0.1/24", PrivateKey: "k",
				Peers: []rawWireguardPeer{{PublicKey: "p", AllowedIPs: "10.0.0.0/24", Endpoint: "[fd00::2]:51820"}},
			},
		},
		"vpn peer missing allowed_ips": {
			VPN: &rawVpnConfig{
				ListenPort: 51820, Address: "10.9.0.1/24", PrivateKey: "k",
				Peers: []rawWireguardPeer{{PublicKey: "p", AllowedIPs: ""}},
			},
		},
	}
	for name, rd := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := rd.validate(); err == nil {
				t.Fatalf("validate() of %+v: expected an error", rd)
			}
		})
	}
}

// TestRawNetworkDeviceValidateMirrorsAccepts checks each direction is kept as
// authored, an omitted one staying empty (which the script renders as both),
// and that two mirrors may share a source.
func TestRawNetworkDeviceValidateMirrorsAccepts(t *testing.T) {
	rd := &rawNetworkDevice{Mirrors: []rawMirrorRule{
		{From: "eth1", To: "eth4"},
		{From: "eth1", To: "eth5", Direction: "ingress"},
		{From: "eth2", To: "eth4", Direction: "egress"},
		{From: "eth3", To: "eth4", Direction: "both"},
	}}
	got, err := rd.validate()
	if err != nil {
		t.Fatalf("validate(): %v", err)
	}
	want := []schema.MirrorDirection{"", schema.MirrorIngress, schema.MirrorEgress, schema.MirrorBoth}
	for i, m := range got.Mirrors {
		if m.Direction != want[i] {
			t.Errorf("Mirrors[%d].Direction = %q, want %q", i, m.Direction, want[i])
		}
	}
}

// TestRawNetworkDeviceValidateForwardRulesNeedRouting checks forward_allow
// and log_drops are refused on a bridging node and accepted once it routes.
func TestRawNetworkDeviceValidateForwardRulesNeedRouting(t *testing.T) {
	allow := []rawForwardAllowRule{{InIface: "eth1", OutIface: "eth2"}}
	cases := []struct {
		name string
		rd   rawNetworkDevice
		ok   bool
	}{
		{"forward_allow on a switch", rawNetworkDevice{ForwardAllow: allow}, false},
		{"log_drops on a switch", rawNetworkDevice{LogDrops: true}, false},
		{"forward_allow on a router", rawNetworkDevice{Router: true, ForwardAllow: allow}, true},
		{"log_drops on a firewall", rawNetworkDevice{Firewall: true, LogDrops: true}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.rd.validate(); (err == nil) != tc.ok {
				t.Fatalf("validate() err = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

// TestRawNetworkDeviceValidateRoutesAccepts checks a well-formed route --
// destination given as a proper network address, not a host address -- is
// accepted and round-trips into RouteRule unchanged.
func TestRawNetworkDeviceValidateRoutesAccepts(t *testing.T) {
	rd := &rawNetworkDevice{Routes: []rawRouteRule{{Destination: "10.30.0.0/24", Via: "10.0.1.1"}}}
	got, err := rd.validate()
	if err != nil {
		t.Fatalf("validate(): %v", err)
	}
	want := []schema.RouteRule{{Destination: "10.30.0.0/24", Via: "10.0.1.1"}}
	if len(got.Routes) != 1 || got.Routes[0] != want[0] {
		t.Fatalf("validate().Routes = %+v, want %+v", got.Routes, want)
	}
}

// TestValidateRouteVia checks a route's via is a bare IPv4 address: it is
// written verbatim into the node's frr.conf,
// so anything else -- a name, a CIDR, a line break -- must stop at validation.
func TestValidateRouteVia(t *testing.T) {
	cases := []struct {
		name, dest, via string
		ok              bool
	}{
		{"ipv4", "10.30.0.0/24", "10.0.1.1", true},
		{"hostname", "10.30.0.0/24", "gateway", false},
		{"cidr", "10.30.0.0/24", "10.0.1.1/24", false},
		{"line break", "10.30.0.0/24", "10.0.1.1\nEOF", false},
		{"ipv6 gateway", "10.30.0.0/24", "fd00:1::1", false},
		{"ipv4 gateway in ipv6 form", "10.30.0.0/24", "::ffff:10.0.1.1", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rd := &rawNetworkDevice{Routes: []rawRouteRule{{Destination: tc.dest, Via: tc.via}}}
			_, err := rd.validate()
			if (err == nil) != tc.ok {
				t.Fatalf("validate() err = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

// TestRawNetworkDeviceValidateForwardAllowAccepts checks a well-formed
// narrowed forward_allow rule -- every optional field set -- is accepted and
// round-trips into ForwardAllowRule unchanged.
func TestRawNetworkDeviceValidateForwardAllowAccepts(t *testing.T) {
	rd := &rawNetworkDevice{Router: true, ForwardAllow: []rawForwardAllowRule{{
		InIface:  "eth1",
		OutIface: "eth0",
		Protocol: "tcp",
		SrcIP:    "10.0.1.0/24",
		DstIP:    "10.0.2.5",
		DstPort:  502,
		SrcMAC:   "aa:bb:cc:dd:ee:ff",
	}}}
	got, err := rd.validate()
	if err != nil {
		t.Fatalf("validate(): %v", err)
	}
	want := schema.ForwardAllowRule{
		InIface:  "eth1",
		OutIface: "eth0",
		Protocol: "tcp",
		SrcIP:    "10.0.1.0/24",
		DstIP:    "10.0.2.5",
		DstPort:  502,
		SrcMAC:   "aa:bb:cc:dd:ee:ff",
	}
	if len(got.ForwardAllow) != 1 || got.ForwardAllow[0] != want {
		t.Fatalf("validate().ForwardAllow = %+v, want [%+v]", got.ForwardAllow, want)
	}
}

// TestValidateResolver checks a resolver must be a well-formed target, and is
// refused on runtimes with nothing to resolve names: a vm takes one, for its
// guest's DHCP.
func TestValidateResolver(t *testing.T) {
	if err := validateResolver(schema.RuntimeImage, ""); err != nil {
		t.Fatalf("empty resolver: %v", err)
	}
	for _, runtime := range []schema.Runtime{schema.RuntimeImage, schema.RuntimeNetwork, schema.RuntimePlant, schema.RuntimeOpenPLC, schema.RuntimeProxy, schema.RuntimeVM} {
		for _, ok := range []string{"1.1.1.1", "dns-1", "dns-1.eth0"} {
			if err := validateResolver(runtime, ok); err != nil {
				t.Errorf("runtime %q, resolver %q: %v", runtime, ok, err)
			}
		}
	}
	for _, bad := range []string{"2606:4700::1111", "dns,1", "dns 1"} {
		if err := validateResolver(schema.RuntimeImage, bad); err == nil {
			t.Errorf("resolver %q: expected an error", bad)
		}
	}
	for _, runtime := range []schema.Runtime{schema.RuntimeHardware, schema.RuntimeBus} {
		if err := validateResolver(runtime, "1.1.1.1"); err == nil {
			t.Errorf("runtime %q: expected an error", runtime)
		}
	}
}

// TestRawProxyValidate checks a proxy block needs a hostname or IPv4
// upstream and at least one distinct port in range.
func TestRawProxyValidate(t *testing.T) {
	for _, ok := range []rawProxy{
		{Upstream: "github.com", Ports: []int{443}},
		{Upstream: "huggingface.co", Ports: []int{443, 22}},
		{Upstream: "140.82.121.4", Ports: []int{1, 65535}},
	} {
		got, err := validateProxy(ok)
		if err != nil {
			t.Errorf("validate(%+v) = %v", ok, err)
			continue
		}
		if got.Upstream != ok.Upstream || !reflect.DeepEqual(got.Ports, ok.Ports) {
			t.Errorf("validate(%+v) = %+v, want the authored values", ok, got)
		}
	}
	for name, bad := range map[string]rawProxy{
		"no upstream":     {Ports: []int{443}},
		"ipv6":            {Upstream: "2606:4700::1111", Ports: []int{443}},
		"cidr":            {Upstream: "10.0.0.0/8", Ports: []int{443}},
		"bad address":     {Upstream: "10.0.0.300", Ports: []int{443}},
		"with port":       {Upstream: "github.com:443", Ports: []int{443}},
		"bad label":       {Upstream: "-github.com", Ports: []int{443}},
		"too long":        {Upstream: strings.Repeat("a.", 127) + "com", Ports: []int{443}},
		"no ports":        {Upstream: "github.com"},
		"port zero":       {Upstream: "github.com", Ports: []int{0}},
		"port too large":  {Upstream: "github.com", Ports: []int{65536}},
		"duplicate ports": {Upstream: "github.com", Ports: []int{443, 443}},
	} {
		if _, err := validateProxy(bad); err == nil {
			t.Errorf("%s: validate(%+v): expected an error", name, bad)
		}
	}
}

// TestRawDNSValidate checks a zone's names must be distinct hostnames
// (case-insensitively) and its targets well-formed, and that an empty zone
// is valid.
func TestRawDNSValidate(t *testing.T) {
	got, err := validateDNS(rawDNS{Records: map[string]string{"github.com": "proxy-github", "scada.plant.local": "10.0.3.2"}})
	if err != nil || len(got.Records) != 2 {
		t.Fatalf("validate() = %+v, %v, want both records", got, err)
	}
	if got, err := validateDNS(rawDNS{}); err != nil || got.Records != nil {
		t.Fatalf("empty zone = %+v, %v, want a valid, empty zone", got, err)
	}
	for name, bad := range map[string]rawDNS{
		"bad name":       {Records: map[string]string{"-bad.example": "1.1.1.1"}},
		"name with port": {Records: map[string]string{"github.com:443": "1.1.1.1"}},
		"same name":      {Records: map[string]string{"GitHub.com": "1.1.1.1", "github.com": "1.1.1.2"}},
		"empty target":   {Records: map[string]string{"github.com": ""}},
		"comma target":   {Records: map[string]string{"github.com": "a,b"}},
	} {
		if _, err := validateDNS(bad); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// TestNetworkDeviceToRawKeepsMirrorDirection checks a mirror's direction
// survives encoding back to the on-disk form, and that an omitted one stays
// omitted rather than being written out as a default.
func TestNetworkDeviceToRawKeepsMirrorDirection(t *testing.T) {
	c := &schema.NetworkDeviceConfig{Mirrors: []schema.MirrorRule{
		{From: "eth1", To: "eth3", Direction: schema.MirrorEgress},
		{From: "eth2", To: "eth3"},
	}}
	raw := networkDeviceToRaw(c)
	want := []rawMirrorRule{
		{From: "eth1", To: "eth3", Direction: "egress"},
		{From: "eth2", To: "eth3"},
	}
	if !reflect.DeepEqual(raw.Mirrors, want) {
		t.Fatalf("networkDeviceToRaw mirrors = %+v, want %+v", raw.Mirrors, want)
	}
	back, err := raw.validate()
	if err != nil {
		t.Fatalf("validate(): %v", err)
	}
	if !reflect.DeepEqual(back.Mirrors, c.Mirrors) {
		t.Fatalf("round trip mirrors = %+v, want %+v", back.Mirrors, c.Mirrors)
	}
}

// TestRawEndpointValidate checks an endpoint must name a declared interface
// of a known node, and that a monitor radio terminates no link.
func TestRawEndpointValidate(t *testing.T) {
	monitor := &schema.Radio{Role: schema.RadioRoleMonitor}
	byName := map[string]schema.Node{"a": {Name: "a", Runtime: schema.RuntimeImage, Interfaces: []schema.Interface{{Name: "eth1"}, {Name: "mon0", Radio: monitor}}}}
	ep, iface, err := validateEndpoint(rawEndpoint{Node: "a", Iface: "eth1"}, byName)
	if err != nil || ep != (schema.Endpoint{Node: "a", Iface: "eth1"}) || iface.Name != "eth1" {
		t.Fatalf("eth1 = %+v, %+v, %v", ep, iface, err)
	}
	for _, tc := range []struct {
		ep   rawEndpoint
		want string
	}{
		{rawEndpoint{Iface: "eth1"}, "node is required"},
		{rawEndpoint{Node: "ghost", Iface: "eth1"}, "unknown node"},
		{rawEndpoint{Node: "a"}, "iface is required"},
		{rawEndpoint{Node: "a", Iface: "eth9"}, "declares no interface"},
		{rawEndpoint{Node: "a", Iface: "mon0"}, "role monitor"},
	} {
		if _, _, err := validateEndpoint(tc.ep, byName); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: err = %v, want %q", tc.ep, err, tc.want)
		}
	}
}

// TestValidateBusesRefusesDuplicateName checks two buses may not share a
// name, which canopen bindings and the canvas layout key on.
func TestValidateBusesRefusesDuplicateName(t *testing.T) {
	nodes := nodeSet("a", "b", "c")
	can := func(name string, members ...string) rawBus {
		return rawBus{Name: name, Kind: "can", Members: members}
	}
	if _, err := validateBuses([]rawBus{can("can0", "a", "b"), can("can1", "b", "c")}, nodes); err != nil {
		t.Fatalf("two distinct CAN buses sharing a node refused: %v", err)
	}
	_, err := validateBuses([]rawBus{can("can0", "a", "b"), can("can0", "c", "b")}, nodes)
	if err == nil || !strings.Contains(err.Error(), "duplicate bus name") {
		t.Fatalf("err = %v, want the duplicate name refusal", err)
	}
}

// TestRawContainerSecurityValidate checks a valid block converts and each
// malformed field is refused.
func TestRawContainerSecurityValidate(t *testing.T) {
	limit, negative, allow := int64(0), int64(-1), true
	ok := &rawContainerSecurity{User: "1000:1000", PidsLimit: &limit, SecurityOpt: []string{"apparmor=unconfined"}, CapAdd: []schema.Capability{schema.CapabilityNetRaw}, AllowNewPrivileges: &allow}
	got, err := validateSecurity(ok)
	if err != nil || got.User != "1000:1000" || *got.PidsLimit != 0 || !*got.AllowNewPrivileges {
		t.Fatalf("valid block = %+v, %v", got, err)
	}
	if got, err := validateSecurity((*rawContainerSecurity)(nil)); got != nil || err != nil {
		t.Fatalf("nil block = %+v, %v", got, err)
	}
	for name, rc := range map[string]*rawContainerSecurity{
		"bad user":      {User: "root;x"},
		"negative pids": {PidsLimit: &negative},
		"empty option":  {SecurityOpt: []string{""}},
		"nnp option":    {SecurityOpt: []string{"no-new-privileges:false"}},
		"unknown cap":   {CapAdd: []schema.Capability{"NOT_A_CAP"}},
	} {
		if _, err := validateSecurity(rc); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestValidateBindRefusesEscapingHostPath checks a relative host path may
// not leave src/.
func TestValidateBindRefusesEscapingHostPath(t *testing.T) {
	if err := validateBind("files/conf.ini:/etc/app.ini"); err != nil {
		t.Fatalf("relative bind refused: %v", err)
	}
	if err := validateBind("../../etc/shadow:/etc/shadow"); err == nil {
		t.Fatal("escaping relative bind accepted")
	}
}

// TestVPNAccepts checks the forms wg-quick takes that a scenario may author:
// several allowed networks and bare addresses, a name or an address as
// endpoint.
func TestVPNAccepts(t *testing.T) {
	for _, p := range []rawWireguardPeer{
		{PublicKey: "p", AllowedIPs: "0.0.0.0/0"},
		{PublicKey: "p", AllowedIPs: "10.9.0.2, 10.1.0.0/24,10.2.0.0/24", Endpoint: "10.0.0.2:51820"},
		{PublicKey: "p", AllowedIPs: "10.9.0.2/32", Endpoint: "vpn.example.org:51820"},
	} {
		if _, err := validateVPN(&rawVpnConfig{ListenPort: 51820, Address: "10.9.0.1/24", PrivateKey: "k", Peers: []rawWireguardPeer{p}}); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
}
