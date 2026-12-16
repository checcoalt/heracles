package scenario

import (
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"
	"heracles/backend/schema/render"
)

// vrrpRouting is a routing block with VRRP alone: a dual-stack instance with
// every field set, and an IPv4 VRRPv2 instance on a VLAN sub-interface with
// the defaults.
const vrrpRouting = `
      vlans:
        - {iface: eth2, mode: trunk, vlan_ids: [20], addresses: [{vlan_id: 20, address: 10.0.20.1/24}]}
      routing:
        vrrp:
          - iface: eth7
            vrid: 10
            virtual_ips: [10.0.7.254/24, "fd00:7::fe/64"]
            priority: 200
            preempt: false
            version: 3
          - {iface: eth2.20, vrid: 20, virtual_ips: [10.0.20.254/24], version: 2}
`

// TestParseVRRP checks VRRP alone is a valid routing block, preempt defaults
// to on, and the instances survive the encode/validate round trip unchanged.
func TestParseVRRP(t *testing.T) {
	nd, err := parseDevice(t, vrrpRouting)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := []schema.VRRPInstance{
		{Iface: "eth7", VRID: 10, VirtualIPs: []string{"10.0.7.254/24", "fd00:7::fe/64"}, Priority: 200, Preempt: false, Version: 3},
		{Iface: "eth2.20", VRID: 20, VirtualIPs: []string{"10.0.20.254/24"}, Preempt: true, Version: 2},
	}
	if !reflect.DeepEqual(nd.Routing.VRRP, want) {
		t.Fatalf("VRRP = %+v, want %+v", nd.Routing.VRRP, want)
	}
	if !nd.RunsFRR() {
		t.Error("RunsFRR() = false, want true: vrrpd is an FRR daemon")
	}
	again, err := networkDeviceToRaw(nd).validate()
	if err != nil {
		t.Fatalf("re-validate encoded config: %v", err)
	}
	if !reflect.DeepEqual(again, nd) {
		t.Errorf("round trip changed the config:\n got %+v\nwant %+v", again.Routing, nd.Routing)
	}
	if raw := networkDeviceToRaw(nd).Routing.VRRP; raw[0].Preempt == nil || *raw[0].Preempt || raw[1].Preempt != nil {
		t.Errorf("encoded preempt = %v, %v; want false written, the default left out", raw[0].Preempt, raw[1].Preempt)
	}
}

// TestValidateVRRPRejects checks each VRRP rule refuses its bad input.
func TestValidateVRRPRejects(t *testing.T) {
	instance := func(fields string) string {
		return "      routing:\n        vrrp:\n          - {" + fields + "}\n"
	}
	const ok = "iface: eth1, vrid: 10, virtual_ips: [10.0.1.254/24]"
	cases := []struct {
		name, device, want string
	}{
		{"vrid zero", instance("iface: eth1, vrid: 0, virtual_ips: [10.0.1.254/24]"), "vrid 0"},
		{"vrid too large", instance("iface: eth1, vrid: 256, virtual_ips: [10.0.1.254/24]"), "vrid 256"},
		{"vrid twice", "      routing:\n        vrrp:\n          - {" + ok + "}\n          - {iface: eth2, vrid: 10, virtual_ips: [10.0.2.254/24]}\n", "used twice"},
		{"on eth0", instance("iface: eth0, vrid: 10, virtual_ips: [10.0.1.254/24]"), "management interface"},
		{"on wg0", instance("iface: wg0, vrid: 10, virtual_ips: [10.0.1.254/24]"), "WireGuard"},
		{"bad iface", instance("iface: 'eth1 x', vrid: 10, virtual_ips: [10.0.1.254/24]"), "invalid characters"},
		{"owner priority", instance(ok + ", priority: 255"), "priority 255"},
		{"negative priority", instance(ok + ", priority: -1"), "priority -1"},
		{"bad version", instance(ok + ", version: 4"), "version 4"},
		{"no addresses", instance("iface: eth1, vrid: 10"), "at least one virtual_ips"},
		{"bare address", instance("iface: eth1, vrid: 10, virtual_ips: [10.0.1.254]"), "prefix length"},
		{"network address", instance("iface: eth1, vrid: 10, virtual_ips: [10.0.1.0/24]"), "network address"},
		{"address twice", instance("iface: eth1, vrid: 10, virtual_ips: [10.0.1.254/24, 10.0.1.254/25]"), "listed twice"},
		{"ipv6 under v2", instance("iface: eth1, vrid: 10, version: 2, virtual_ips: [\"fd00:1::fe/64\"]"), "version 2"},
		{"empty routing", "      routing: {router_id: 1.1.1.1}\n", "vrrp instance"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseDevice(t, tc.device)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse err = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestRenderParsedVRRP checks VRRP renders vrrpd, each instance on its parent
// interface, and one macvlan per family with the virtual MAC, created before
// FRR starts.
func TestRenderParsedVRRP(t *testing.T) {
	nd, err := parseDevice(t, vrrpRouting)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got := render.NetworkScript(nd)
	for _, want := range []string{
		"sed -i 's/^vrrpd=no$/vrrpd=yes/' /etc/frr/daemons",
		"interface eth7\n vrrp 10 version 3\n vrrp 10 priority 200\n no vrrp 10 preempt\n vrrp 10 ip 10.0.7.254\n vrrp 10 ipv6 fd00:7::fe\n!",
		"interface eth2.20\n vrrp 20 version 2\n vrrp 20 ip 10.0.20.254\n!",
		"  if [ ! -e /sys/class/net/'vrrp4-10' ] && [ -e /sys/class/net/'eth7' ]; then\n" +
			"    ip link add link 'eth7' name 'vrrp4-10' type macvlan mode bridge &&\n" +
			"    ip link set dev 'vrrp4-10' addrgenmode random &&\n" +
			"    ip link set dev 'vrrp4-10' address 00:00:5e:00:01:0a &&\n" +
			"    ip addr add '10.0.7.254/24' dev 'vrrp4-10' &&\n" +
			"    ip link set dev 'vrrp4-10' up ||\n" +
			"    ip link del 'vrrp4-10' 2>/dev/null || true\n  fi",
		"ip link set dev 'vrrp6-10' address 00:00:5e:00:02:0a &&\n    ip addr add 'fd00:7::fe/64' dev 'vrrp6-10'",
		"ip link add link 'eth2.20' name 'vrrp4-20' type macvlan mode bridge",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("NetworkScript() missing %q\ngot:\n%s", want, got)
		}
	}
	for _, banned := range []string{"vrrp6-20", "vrrp 20 priority", "no vrrp 20 preempt", "ospfd=yes"} {
		if strings.Contains(got, banned) {
			t.Errorf("NetworkScript() must not contain %q\ngot:\n%s", banned, got)
		}
	}
	sub, macvlan, frr := strings.Index(got, "type vlan id 20"), strings.Index(got, "type macvlan"), strings.Index(got, "frrinit.sh start")
	if sub < 0 || macvlan < sub || frr < macvlan {
		t.Errorf("want VLAN sub-interfaces, then VRRP macvlans, then FRR\ngot:\n%s", got)
	}
}

// TestRenderParsedNoVRRPNoMacvlans checks a router without VRRP gets no
// macvlan loop and no vrrpd.
func TestRenderParsedNoVRRPNoMacvlans(t *testing.T) {
	nd, err := parseDevice(t, "      routing:\n        rip: {interfaces: [{iface: eth1}]}\n")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := render.NetworkScript(nd); strings.Contains(got, "macvlan") || strings.Contains(got, "vrrpd") {
		t.Errorf("render.NetworkScript() renders VRRP without an instance:\n%s", got)
	}
}

// TestLinkRejectsVRRPInterfaceNames checks a network node may not name an
// interface like a VRRP macvlan, while any other node may.
func TestLinkRejectsVRRPInterfaceNames(t *testing.T) {
	scenarioWith := func(iface string) string {
		return `
id: s
nodes:
  - name: r1
    runtime: network
    image: {packages: {apt: [iproute2]}}
    network_device: {router: true}
    interfaces: [{name: ` + iface + `, address: 10.0.1.1/24}]
  - name: h1
    runtime: image
    image: {ref: alpine:3.20}
    interfaces: [{name: vrrp4-1, address: 10.0.1.2/24}]
links:
  - endpoints:
      - {node: r1, iface: ` + iface + `}
      - {node: h1, iface: vrrp4-1}
`
	}
	for _, iface := range []string{"vrrp4-10", "vrrp6-1"} {
		if _, err := Parse([]byte(scenarioWith(iface))); err == nil || !strings.Contains(err.Error(), "reserved for the VRRP") {
			t.Errorf("Parse with link iface %s: err = %v, want the reserved-name refusal", iface, err)
		}
	}
	if _, err := Parse([]byte(scenarioWith("eth1"))); err != nil {
		t.Errorf("Parse with a vrrp-like name on a non-network node: %v", err)
	}
}
