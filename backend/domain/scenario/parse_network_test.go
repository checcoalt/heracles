package scenario

import (
	"strings"
	"testing"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// TestParseNetwork checks a network-runtime node accepts its own image and a
// cmd override, like an image/agent node, and mounts no bus.
func TestParseNetwork(t *testing.T) {
	const y = `
id: net
nodes:
  - name: sw1
    runtime: network
    image: {packages: {base: debian:12-slim, apt: [iproute2]}}
    cmd: ["/bin/sh", "-c", "bridge-setup"]
    env: ["NAT_IFACE=eth1"]
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(sc.Nodes) != 1 {
		t.Fatalf("got %d nodes, want 1", len(sc.Nodes))
	}
	sw := sc.Nodes[0]
	if sw.Runtime != schema.RuntimeNetwork || sw.Image == nil || sw.Image.Packages == nil {
		t.Fatalf("network node mapped wrong: %+v", sw)
	}
	if sw.Image.Packages.Base != "debian:12-slim" {
		t.Fatalf("image base = %q, want debian:12-slim", sw.Image.Packages.Base)
	}
	if len(sw.Cmd) != 3 || sw.Cmd[2] != "bridge-setup" {
		t.Fatalf("cmd = %v, want the parsed cmd override", sw.Cmd)
	}
	if len(sw.Env) != 1 || sw.Env[0] != "NAT_IFACE=eth1" {
		t.Fatalf("env = %v, want the parsed env", sw.Env)
	}
}

// TestParseNetworkScript checks a network-runtime node accepts a script path
// instead of cmd.
func TestParseNetworkScript(t *testing.T) {
	const y = `
id: net
nodes:
  - name: sw1
    runtime: network
    image: {packages: {base: debian:12-slim, apt: [iproute2]}}
    script: files/sw1.sh
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	sw := sc.Nodes[0]
	if sw.Script != "files/sw1.sh" {
		t.Fatalf("Script = %q, want files/sw1.sh", sw.Script)
	}
	if len(sw.Cmd) != 0 {
		t.Fatalf("Cmd = %v, want none alongside script", sw.Cmd)
	}
}

// TestParseNetworkScriptAndCmdRejected checks a network node cannot set both
// script and cmd — exactly one execution channel is allowed at a time.
func TestParseNetworkScriptAndCmdRejected(t *testing.T) {
	const y = `
id: net
nodes:
  - name: sw1
    runtime: network
    image: {packages: {base: debian:12-slim, apt: [iproute2]}}
    script: files/sw1.sh
    cmd: ["/bin/sh", "-c", "x"]
`
	if _, err := Parse([]byte(y)); err == nil {
		t.Fatal("expected an error setting both script and cmd on a network node")
	}
}

// TestParseScriptOnNonNetworkRejected checks script is forbidden outside
// runtime network, mirroring plant/controller/vm's own runtime-scoped blocks.
func TestParseScriptOnNonNetworkRejected(t *testing.T) {
	const y = `
id: img
nodes:
  - name: box
    runtime: image
    image: {ref: "alpine:3.20"}
    script: files/box.sh
`
	if _, err := Parse([]byte(y)); err == nil {
		t.Fatal("expected an error setting script on a non-network runtime")
	}
}

// TestParseNetworkDeviceAndCmdRejected checks a network node cannot combine
// network_device with cmd — NetworkDevice is a third execution channel,
// mutually exclusive with the other two the same way script and cmd are.
func TestParseNetworkDeviceAndCmdRejected(t *testing.T) {
	const y = `
id: net
nodes:
  - name: sw1
    runtime: network
    image: {packages: {base: debian:12-slim, apt: [iproute2]}}
    cmd: ["/bin/sh", "-c", "x"]
    network_device: {stp: true}
`
	if _, err := Parse([]byte(y)); err == nil {
		t.Fatal("expected an error setting both network_device and cmd on a network node")
	}
}

// TestParseNetworkDeviceOnNonNetworkRejected checks network_device is
// forbidden outside runtime network, mirroring script's own gating.
func TestParseNetworkDeviceOnNonNetworkRejected(t *testing.T) {
	const y = `
id: img
nodes:
  - name: box
    runtime: image
    image: {ref: "alpine:3.20"}
    network_device: {stp: true}
`
	if _, err := Parse([]byte(y)); err == nil {
		t.Fatal("expected an error setting network_device on a non-network runtime")
	}
}

// TestParseNetworkDeviceRoundTrips checks a fully populated network_device
// block survives Parse.
func TestParseNetworkDeviceRoundTrips(t *testing.T) {
	const y = `
id: net
nodes:
  - name: fw1
    runtime: network
    image: {packages: {apt: [iproute2, iptables]}}
    network_device:
      vlans:
        - {iface: eth1, mode: access, vlan_ids: [10]}
        - {iface: eth2, mode: trunk, vlan_ids: [20, 30]}
      stp: true
      mirrors:
        - {from: eth1, to: eth3, direction: egress}
      routes:
        - {destination: 10.0.0.0/24, via: 10.0.1.1}
      nat: eth0
      dnat:
        - {port: 8080, dest_ip: 10.0.1.5, dest_port: 80}
      forward_allow:
        - {in_iface: eth1, out_iface: eth0, protocol: tcp, dst_port: 502, src_ip: 10.0.1.0/24}
      rate_limit:
        - {iface: eth1, rate: "1mbit"}
      log_drops: true
      vpn:
        listen_port: 51820
        address: 10.9.0.1/24
        private_key: cHJpdmF0ZWtleQ== # gitleaks:allow -- base64 of "privatekey", a test fixture
        peers:
          - {public_key: cHVibGlja2V5, allowed_ips: 10.9.0.2/32, endpoint: "1.2.3.4:51820", persistent_keepalive: 25}
      custom_lines: ["echo custom"]
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	nd := sc.Nodes[0].NetworkDevice
	if nd == nil {
		t.Fatal("NetworkDevice = nil, want the parsed block")
	}
	if len(nd.Vlans) != 2 || nd.Vlans[0].Mode != "access" || nd.Vlans[1].VlanIDs[1] != 30 {
		t.Errorf("Vlans = %+v, want the two authored rules", nd.Vlans)
	}
	if !nd.STP || len(nd.Mirrors) != 1 || nd.Mirrors[0].To != "eth3" || nd.Mirrors[0].Direction != schema.MirrorEgress {
		t.Errorf("STP/Mirrors = %v/%+v, want stp=true and an egress mirror to eth3", nd.STP, nd.Mirrors)
	}
	if len(nd.Routes) != 1 || nd.NAT != "eth0" || len(nd.Dnat) != 1 || nd.Dnat[0].DestPort != 80 {
		t.Errorf("routing fields wrong: routes=%+v nat=%q dnat=%+v", nd.Routes, nd.NAT, nd.Dnat)
	}
	if len(nd.ForwardAllow) != 1 || len(nd.RateLimit) != 1 || !nd.LogDrops {
		t.Errorf("firewall fields wrong: %+v %+v logDrops=%v", nd.ForwardAllow, nd.RateLimit, nd.LogDrops)
	}
	if fa := nd.ForwardAllow[0]; fa.Protocol != "tcp" || fa.DstPort != 502 || fa.SrcIP != "10.0.1.0/24" {
		t.Errorf("ForwardAllow[0] narrowing fields wrong: %+v", fa)
	}
	if nd.VPN == nil || nd.VPN.ListenPort != 51820 || len(nd.VPN.Peers) != 1 || nd.VPN.Peers[0].PersistentKeepalive != 25 {
		t.Errorf("VPN = %+v, want the authored tunnel and one peer", nd.VPN)
	}
	if len(nd.CustomLines) != 1 || nd.CustomLines[0] != "echo custom" {
		t.Errorf("CustomLines = %v, want [\"echo custom\"]", nd.CustomLines)
	}
}

// TestParseVlanTrunkAddressesRoundTrips checks per-VLAN trunk addresses
// survive Parse and the domain-raw-domain round trip.
func TestParseVlanTrunkAddressesRoundTrips(t *testing.T) {
	const y = `
id: net
nodes:
  - name: r1
    runtime: network
    image: {packages: {base: debian:12-slim, apt: [iproute2]}}
    network_device:
      router: true
      vlans:
        - iface: eth1
          mode: trunk
          vlan_ids: [10, 20]
          addresses:
            - {vlan_id: 10, address: 10.0.10.1/24}
            - {vlan_id: 20, address: 10.0.20.1/24}
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	addrs := sc.Nodes[0].NetworkDevice.Vlans[0].Addresses
	if len(addrs) != 2 || addrs[0].VlanID != 10 || addrs[0].Address != "10.0.10.1/24" || addrs[1].VlanID != 20 {
		t.Fatalf("Addresses = %+v, want the two authored vlan/address pairs", addrs)
	}

	raw := rawScenario{ID: sc.ID, Nodes: toRawNodes(sc.Nodes)}
	out, err := yaml.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal exported yaml: %v", err)
	}
	back, err := Parse(out)
	if err != nil {
		t.Fatalf("re-Parse exported yaml: %v", err)
	}
	if got := back.Nodes[0].NetworkDevice.Vlans[0].Addresses; len(got) != 2 {
		t.Errorf("Addresses after round trip = %+v, want both preserved", got)
	}
}

// TestParseVlanAddressesRejectsAccessMode checks an address is refused on an
// access-mode rule: an access port carries one untagged VLAN with no
// addressing concept, unlike a trunk's per-VLAN sub-interfaces.
func TestParseVlanAddressesRejectsAccessMode(t *testing.T) {
	const y = `
id: net
nodes:
  - name: r1
    runtime: network
    image: {packages: {base: debian:12-slim, apt: [iproute2]}}
    network_device:
      router: true
      vlans:
        - iface: eth1
          mode: access
          vlan_ids: [10]
          addresses:
            - {vlan_id: 10, address: 10.0.10.1/24}
`
	if _, err := Parse([]byte(y)); err == nil || !strings.Contains(err.Error(), "trunk mode") {
		t.Fatalf("Parse error = %v, want a trunk-mode-only complaint", err)
	}
}

// TestParseVlanAddressesRejectsNonRouter checks a VLAN address is refused on
// a bridging switch, where it would do nothing.
func TestParseVlanAddressesRejectsNonRouter(t *testing.T) {
	const y = `
id: net
nodes:
  - name: sw1
    runtime: network
    image: {packages: {base: debian:12-slim, apt: [iproute2]}}
    network_device:
      vlans:
        - iface: eth1
          mode: trunk
          vlan_ids: [10]
          addresses:
            - {vlan_id: 10, address: 10.0.10.1/24}
`
	if _, err := Parse([]byte(y)); err == nil || !strings.Contains(err.Error(), "router") {
		t.Fatalf("Parse error = %v, want a router-required complaint", err)
	}
}

// TestParseVlanAddressesRejectsUnlistedVlanID checks an address for a VLAN ID
// not in the rule's own vlan_ids is refused, rather than silently creating a
// sub-interface for a VLAN the trunk was never told to carry.
func TestParseVlanAddressesRejectsUnlistedVlanID(t *testing.T) {
	const y = `
id: net
nodes:
  - name: r1
    runtime: network
    image: {packages: {base: debian:12-slim, apt: [iproute2]}}
    network_device:
      router: true
      vlans:
        - iface: eth1
          mode: trunk
          vlan_ids: [10]
          addresses:
            - {vlan_id: 20, address: 10.0.20.1/24}
`
	if _, err := Parse([]byte(y)); err == nil || !strings.Contains(err.Error(), "not in vlan_ids") {
		t.Fatalf("Parse error = %v, want a not-in-vlan_ids complaint", err)
	}
}

// TestParseVlanAddressesRejectsDuplicateVlanID checks two addresses for the
// same VLAN ID are refused -- a sub-interface can only have one address.
func TestParseVlanAddressesRejectsDuplicateVlanID(t *testing.T) {
	const y = `
id: net
nodes:
  - name: r1
    runtime: network
    image: {packages: {base: debian:12-slim, apt: [iproute2]}}
    network_device:
      router: true
      vlans:
        - iface: eth1
          mode: trunk
          vlan_ids: [10]
          addresses:
            - {vlan_id: 10, address: 10.0.10.1/24}
            - {vlan_id: 10, address: 10.0.10.2/24}
`
	if _, err := Parse([]byte(y)); err == nil || !strings.Contains(err.Error(), "more than one address") {
		t.Fatalf("Parse error = %v, want a duplicate-address complaint", err)
	}
}

// TestParseVlanAddressesRejectsBadCIDR checks a malformed address is refused
// at validation rather than surfacing as an opaque `ip addr add` failure
// inside the deployed container.
func TestParseVlanAddressesRejectsBadCIDR(t *testing.T) {
	const y = `
id: net
nodes:
  - name: r1
    runtime: network
    image: {packages: {base: debian:12-slim, apt: [iproute2]}}
    network_device:
      router: true
      vlans:
        - iface: eth1
          mode: trunk
          vlan_ids: [10]
          addresses:
            - {vlan_id: 10, address: not-an-address}
`
	if _, err := Parse([]byte(y)); err == nil {
		t.Fatal("Parse() = nil error, want a rejected malformed address")
	}
}

// TestParseNodeGateway checks a gateway parses onto its own node only and
// survives export.
func TestParseNodeGateway(t *testing.T) {
	const y = `
id: s
nodes:
    - {name: host, image: img, interfaces: [{name: eth1, address: 10.20.0.50/24}], gateway: 10.20.0.1}
    - {name: rtr, image: img, interfaces: [{name: eth2, address: 10.20.0.1/24}]}
links:
    - endpoints:
        - node: host
          iface: eth1
        - node: rtr
          iface: eth2
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := sc.Nodes[0].Gateway; got != "10.20.0.1" {
		t.Fatalf("host gateway = %q, want the authored gateway", got)
	}
	if got := sc.Nodes[1].Gateway; got != "" {
		t.Fatalf("rtr gateway = %q, want empty -- the router declares none", got)
	}

	raw := rawScenario{ID: sc.ID, Nodes: toRawNodes(sc.Nodes), Links: toRawLinks(sc.Links)}
	out, err := yaml.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal exported yaml: %v", err)
	}
	back, err := Parse(out)
	if err != nil {
		t.Fatalf("re-Parse exported yaml: %v", err)
	}
	if got := back.Nodes[0].Gateway; got != "10.20.0.1" {
		t.Fatalf("host gateway after round trip = %q, want it preserved", got)
	}
}

// TestParseLinkAddressOptionalOnBridgePort checks a bridging network node's
// endpoint may omit its address opposite an addressed peer.
func TestParseLinkAddressOptionalOnBridgePort(t *testing.T) {
	const y = `
id: s
nodes:
    - {name: host, image: img, interfaces: [{name: eth1, address: 10.0.0.10/24}]}
    - name: sw
      runtime: network
      image: {packages: {base: 'debian:12-slim', apt: [iproute2]}}
      network_device: {}
      interfaces:
        - name: eth1
links:
    - endpoints:
        - node: host
          iface: eth1
        - node: sw
          iface: eth1
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := sc.Nodes[0].Interfaces[0].Address; got != "10.0.0.10/24" {
		t.Errorf("host eth1 address = %q, want the authored host address", got)
	}
	if got := sc.Nodes[1].Interfaces[0].Address; got != "" {
		t.Errorf("sw eth1 address = %q, want empty -- a bridge port carries no address", got)
	}
}

// TestParseLinkAddressRequiredOnRoutingNode checks a routing network node
// must address its endpoint like any other node.
func TestParseLinkAddressRequiredOnRoutingNode(t *testing.T) {
	const y = `
id: s
nodes:
    - {name: host, image: img, interfaces: [{name: eth1, address: 10.0.0.10/24}]}
    - name: rtr
      runtime: network
      image: {packages: {base: 'debian:12-slim', apt: [iproute2, iptables]}}
      network_device: {nat: eth0}
      interfaces:
        - name: eth1
links:
    - endpoints:
        - node: host
          iface: eth1
        - node: rtr
          iface: eth1
`
	if _, err := Parse([]byte(y)); err == nil {
		t.Fatal("expected an error: a routing network node's port is not exempt from the address rule")
	}
}
