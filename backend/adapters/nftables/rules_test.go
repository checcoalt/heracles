package nftables

import (
	"net"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/nftables/binaryutil"
	"github.com/google/nftables/expr"
	"github.com/google/nftables/userdata"
	"golang.org/x/sys/unix"

	"heracles/backend/schema"
)

// Shared fixtures: a node address, the scenario subnet and bridge.
var (
	nodeIP = netip.MustParseAddr("172.20.0.5")
	subnet = netip.MustParsePrefix("172.20.0.0/16")
)

const bridgeName = "br-0123456789ab"

// srcIs spells an exact compare of the IPv4 source address.
func srcIs(ip netip.Addr) []expr.Any {
	return []expr.Any{
		&expr.Payload{DestRegister: 1, Base: expr.PayloadBaseNetworkHeader, Offset: 12, Len: 4},
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: ip.AsSlice()},
	}
}

// dstIs spells an exact compare of the IPv4 destination address.
func dstIs(ip netip.Addr) []expr.Any {
	return []expr.Any{
		&expr.Payload{DestRegister: 1, Base: expr.PayloadBaseNetworkHeader, Offset: 16, Len: 4},
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: ip.AsSlice()},
	}
}

// iif spells an input-interface match, the name padded to IFNAMSIZ.
func iif(name string) []expr.Any {
	padded := make([]byte, unix.IFNAMSIZ)
	copy(padded, name)
	return []expr.Any{
		&expr.Meta{Key: expr.MetaKeyIIFNAME, Register: 1},
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: padded},
	}
}

// inPrefix spells a masked compare of the address at offset.
func inPrefix(offset uint32, p netip.Prefix) []expr.Any {
	return []expr.Any{
		&expr.Payload{DestRegister: 1, Base: expr.PayloadBaseNetworkHeader, Offset: offset, Len: 4},
		&expr.Bitwise{SourceRegister: 1, DestRegister: 1, Len: 4, Mask: net.CIDRMask(p.Bits(), 32), Xor: []byte{0, 0, 0, 0}},
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: p.Masked().Addr().AsSlice()},
	}
}

// verdict spells a final verdict.
func verdict(k expr.VerdictKind) []expr.Any { return []expr.Any{&expr.Verdict{Kind: k}} }

// tcpTo spells the protocol, destination and port part of a TCP accept.
func tcpTo(dst []expr.Any, port uint16) []expr.Any {
	return slices.Concat(
		[]expr.Any{
			&expr.Meta{Key: expr.MetaKeyL4PROTO, Register: 1},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{unix.IPPROTO_TCP}},
		},
		dst,
		[]expr.Any{
			&expr.Payload{DestRegister: 1, Base: expr.PayloadBaseTransportHeader, Offset: 2, Len: 2},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: binaryutil.BigEndian.PutUint16(port)},
		},
	)
}

// ctState spells a conntrack state match on bits.
func ctState(bits uint32) []expr.Any {
	return []expr.Any{
		&expr.Ct{Register: 1, Key: expr.CtKeySTATE},
		&expr.Bitwise{
			SourceRegister: 1, DestRegister: 1, Len: 4,
			Mask: binaryutil.NativeEndian.PutUint32(bits),
			Xor:  binaryutil.NativeEndian.PutUint32(0),
		},
		&expr.Cmp{Op: expr.CmpOpNeq, Register: 1, Data: []byte{0, 0, 0, 0}},
	}
}

// TestExprBuilders pins the exact expressions of every rule builder.
func TestExprBuilders(t *testing.T) {
	gw := netip.MustParseAddr("172.20.0.1")
	network := netip.MustParsePrefix("10.0.5.0/24")
	ethIP := []byte{0x08, 0x00}
	notVeth0 := []expr.Any{&expr.Meta{Key: expr.MetaKeyIIFNAME, Register: 1}, &expr.Cmp{Op: expr.CmpOpNeq, Register: 1, Data: ifname("veth0")}}
	cases := []struct {
		name string
		got  []expr.Any
		want []expr.Any
	}{
		{"established accept matches the source in the subnet",
			acceptEstablishedExprs(sourceOffset, subnet),
			slices.Concat(inPrefix(12, subnet), ctState(expr.CtStateBitESTABLISHED|expr.CtStateBitRELATED), verdict(expr.VerdictAccept))},
		{"established accept matches the destination in the subnet",
			acceptEstablishedExprs(destinationOffset, subnet),
			slices.Concat(inPrefix(16, subnet), ctState(expr.CtStateBitESTABLISHED|expr.CtStateBitRELATED), verdict(expr.VerdictAccept))},
		{"source accept anchors to the bridge",
			acceptSourceExprs(bridgeName, nodeIP),
			slices.Concat(iif(bridgeName), srcIs(nodeIP), verdict(expr.VerdictAccept))},
		{"source accept without a bridge omits the interface",
			acceptSourceExprs("", nodeIP),
			slices.Concat(srcIs(nodeIP), verdict(expr.VerdictAccept))},
		{"tcp accept to an address is an exact compare",
			acceptTCPExprs(bridgeName, nodeIP, Destination{Prefix: netip.PrefixFrom(gw, 32), Port: 8090}),
			slices.Concat(iif(bridgeName), srcIs(nodeIP), tcpTo(dstIs(gw), 8090), verdict(expr.VerdictAccept))},
		{"tcp accept to a network is a masked compare",
			acceptTCPExprs(bridgeName, nodeIP, Destination{Prefix: network, Port: 8883}),
			slices.Concat(iif(bridgeName), srcIs(nodeIP), tcpTo(inPrefix(16, network), 8883), verdict(expr.VerdictAccept))},
		{"tcp accept without a bridge omits the interface",
			acceptTCPExprs("", nodeIP, Destination{Prefix: netip.PrefixFrom(gw, 32), Port: 8090}),
			slices.Concat(srcIs(nodeIP), tcpTo(dstIs(gw), 8090), verdict(expr.VerdictAccept))},
		{"intra-subnet drop matches source and destination",
			dropIntraSubnetExprs(subnet),
			slices.Concat(inPrefix(12, subnet), inPrefix(16, subnet), verdict(expr.VerdictDrop))},
		{"subnet drop matches the source only",
			dropSubnetExprs(subnet),
			slices.Concat(inPrefix(12, subnet), verdict(expr.VerdictDrop))},
		{"spoof drop matches IPv4 frames from the address off the owner's veth",
			dropSpoofedExprs("veth0", nodeIP),
			slices.Concat([]expr.Any{&expr.Meta{Key: expr.MetaKeyPROTOCOL, Register: 1}, &expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: ethIP}},
				srcIs(nodeIP), notVeth0, verdict(expr.VerdictDrop))},
		{"new-connection drop matches the padded interface name",
			dropNewOnInterfaceExprs("br-x"),
			slices.Concat(iif("br-x"), ctState(expr.CtStateBitNEW), verdict(expr.VerdictDrop))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !reflect.DeepEqual(tc.got, tc.want) {
				t.Fatalf("got %#v, want %#v", tc.got, tc.want)
			}
		})
	}
}

// TestParseDestination covers addresses, networks and every rejection; the
// adapter never resolves a name itself.
func TestParseDestination(t *testing.T) {
	ok := map[string]Destination{
		"93.184.216.34:443":    {Prefix: netip.MustParsePrefix("93.184.216.34/32"), Port: 443},
		"93.184.216.34/32:443": {Prefix: netip.MustParsePrefix("93.184.216.34/32"), Port: 443},
		"10.0.5.7/24:8883":     {Prefix: netip.MustParsePrefix("10.0.5.0/24"), Port: 8883},
		"0.0.0.0/0:65535":      {Prefix: netip.MustParsePrefix("0.0.0.0/0"), Port: 65535},
	}
	for entry, want := range ok {
		t.Run(entry, func(t *testing.T) {
			if got, err := ParseDestination(entry); err != nil || got != want {
				t.Fatalf("ParseDestination(%q) = %v, %v; want %v", entry, got, err, want)
			}
		})
	}
	for _, entry := range []string{
		"no-port", "host:", ":22", "1.2.3.4:notaport", "1.2.3.4:0", "1.2.3.4:65536",
		"github.com:443", "::1:443", "fd00::/8:22", "10.0.0.0/33:443", "::ffff:10.0.0.1:22",
	} {
		t.Run("rejects "+entry, func(t *testing.T) {
			if _, err := ParseDestination(entry); err == nil {
				t.Fatalf("ParseDestination(%q): expected an error", entry)
			}
		})
	}
}

// TestNodeEgressValidate checks every invariant of a node grant.
func TestNodeEgressValidate(t *testing.T) {
	dst := Destination{Prefix: netip.MustParsePrefix("1.2.3.4/32"), Port: 22}
	cases := []struct {
		name  string
		node  NodeEgress
		valid bool
	}{
		{"none without veth is valid", NodeEgress{IP: nodeIP, Mode: schema.EgressNone}, true},
		{"internet with veth is valid", NodeEgress{IP: nodeIP, Veth: "veth0", Mode: schema.EgressInternet}, true},
		{"allowlist with destinations is valid", NodeEgress{IP: nodeIP, Veth: "veth0", Mode: schema.EgressAllowlist, Allow: []Destination{dst}, HostAccess: []Destination{dst}}, true},
		{"allowlist without destinations is valid", NodeEgress{IP: nodeIP, Veth: "veth0", Mode: schema.EgressAllowlist}, true},
		{"ipv6 address", NodeEgress{IP: netip.MustParseAddr("fd00::1"), Mode: schema.EgressNone}, false},
		{"zero address", NodeEgress{Mode: schema.EgressNone}, false},
		{"internet without veth", NodeEgress{IP: nodeIP, Mode: schema.EgressInternet}, false},
		{"allowlist without veth", NodeEgress{IP: nodeIP, Mode: schema.EgressAllowlist, Allow: []Destination{dst}}, false},
		{"empty mode", NodeEgress{IP: nodeIP}, false},
		{"unknown mode", NodeEgress{IP: nodeIP, Mode: "open"}, false},
		{"allow entries on mode none", NodeEgress{IP: nodeIP, Mode: schema.EgressNone, Allow: []Destination{dst}}, false},
		{"host access on mode internet", NodeEgress{IP: nodeIP, Veth: "veth0", Mode: schema.EgressInternet, HostAccess: []Destination{dst}}, false},
		{"zero port", NodeEgress{IP: nodeIP, Veth: "veth0", Mode: schema.EgressAllowlist, Allow: []Destination{{Prefix: dst.Prefix}}}, false},
		{"ipv6 destination", NodeEgress{IP: nodeIP, Veth: "veth0", Mode: schema.EgressAllowlist, HostAccess: []Destination{{Prefix: netip.MustParsePrefix("fd00::/8"), Port: 1}}}, false},
		{"destination without prefix", NodeEgress{IP: nodeIP, Veth: "veth0", Mode: schema.EgressAllowlist, Allow: []Destination{{Port: 1}}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.node.validate(); (err == nil) != tc.valid {
				t.Fatalf("validate(%+v) = %v, want valid=%v", tc.node, err, tc.valid)
			}
		})
	}
}

// TestBuildScenarioRules pins the exact rule lists, in evaluation order, for
// every egress mode, and forChain hands each chain its own list.
func TestBuildScenarioRules(t *testing.T) {
	web := Destination{Prefix: netip.MustParsePrefix("93.184.216.34/32"), Port: 443}
	proxy := Destination{Prefix: netip.MustParsePrefix("172.20.0.1/32"), Port: 8090}
	internet := netip.MustParseAddr("172.20.0.3")
	allow := netip.MustParseAddr("172.20.0.4")
	nodes := []NodeEgress{
		{IP: netip.MustParseAddr("172.20.0.2"), Mode: schema.EgressNone},
		{IP: internet, Veth: "veth-i", Mode: schema.EgressInternet},
		{IP: allow, Veth: "veth-a", Mode: schema.EgressAllowlist, Allow: []Destination{web}, HostAccess: []Destination{proxy}},
	}
	got, err := buildScenarioRules(ScenarioNetwork{Subnet: netip.MustParsePrefix("172.20.9.9/16"), Bridge: bridgeName}, nodes)
	if err != nil {
		t.Fatalf("buildScenarioRules: %v", err)
	}
	want := scenarioRules{
		Forward: [][]expr.Any{
			acceptEstablishedExprs(12, subnet),
			acceptEstablishedExprs(16, subnet),
			dropIntraSubnetExprs(subnet),
			acceptSourceExprs(bridgeName, internet),
			acceptTCPExprs(bridgeName, allow, web),
			dropSubnetExprs(subnet),
		},
		Input: [][]expr.Any{
			acceptEstablishedExprs(12, subnet),
			acceptTCPExprs(bridgeName, allow, proxy),
			dropSubnetExprs(subnet),
		},
		Input6: [][]expr.Any{dropNewOnInterfaceExprs(bridgeName)},
		Bridge: [][]expr.Any{
			dropSpoofedExprs("veth-i", internet),
			dropSpoofedExprs("veth-a", allow),
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("buildScenarioRules = %#v, want %#v", got, want)
	}
	for bc, list := range map[baseChain][][]expr.Any{forwardChain: want.Forward, inputChain: want.Input, input6Chain: want.Input6, bridgeChain: want.Bridge} {
		if !reflect.DeepEqual(got.forChain(bc), list) {
			t.Errorf("forChain(%v %s) returned another chain's rules", bc.family, bc.name)
		}
	}
}

// TestBuildScenarioRulesBoundaryOnly checks a scenario without nodes or bridge
// gets only the subnet-wide boundary and no IPv6 or bridge rule.
func TestBuildScenarioRulesBoundaryOnly(t *testing.T) {
	got, err := buildScenarioRules(ScenarioNetwork{Subnet: subnet}, nil)
	if err != nil {
		t.Fatalf("buildScenarioRules: %v", err)
	}
	want := scenarioRules{
		Forward: [][]expr.Any{acceptEstablishedExprs(12, subnet), acceptEstablishedExprs(16, subnet), dropIntraSubnetExprs(subnet), dropSubnetExprs(subnet)},
		Input:   [][]expr.Any{acceptEstablishedExprs(12, subnet), dropSubnetExprs(subnet)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("buildScenarioRules = %#v, want %#v", got, want)
	}
}

// TestBuildScenarioRulesRejects refuses a non-IPv4 subnet and an invalid node.
func TestBuildScenarioRulesRejects(t *testing.T) {
	cases := []struct {
		name    string
		network ScenarioNetwork
		nodes   []NodeEgress
	}{
		{"ipv6 subnet", ScenarioNetwork{Subnet: netip.MustParsePrefix("fd00::/64")}, nil},
		{"missing subnet", ScenarioNetwork{}, nil},
		{"invalid node", ScenarioNetwork{Subnet: subnet}, []NodeEgress{{IP: nodeIP, Mode: "open"}}},
		{"node outside the subnet", ScenarioNetwork{Subnet: subnet}, []NodeEgress{{IP: netip.MustParseAddr("192.0.2.9"), Veth: "veth0", Mode: schema.EgressInternet}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := buildScenarioRules(tc.network, tc.nodes); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

// TestRuleTag round-trips the scenario comment and refuses ids it cannot carry.
func TestRuleTag(t *testing.T) {
	tag, err := ruleTag("s1")
	if err != nil {
		t.Fatalf("ruleTag: %v", err)
	}
	if comment, _ := userdata.GetString(tag, userdata.TypeComment); comment != "heracles:s1" {
		t.Fatalf("comment = %q, want heracles:s1", comment)
	}
	if _, err := ruleTag(strings.Repeat("x", 245)); err != nil {
		t.Errorf("ruleTag at the 255-byte limit: %v", err)
	}
	for _, id := range []string{"", strings.Repeat("x", 246)} {
		if _, err := ruleTag(id); err == nil {
			t.Errorf("ruleTag(len %d): expected an error", len(id))
		}
	}
}

// TestTaggedWith matches only its own scenario's comment and never panics on
// userdata another tool wrote.
func TestTaggedWith(t *testing.T) {
	tag, err := ruleTag("s1")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		udata []byte
		want  bool
	}{
		{"own comment", tag, true},
		{"comment after another TLV", append(userdata.AppendString(nil, userdata.TypeEbtablesPolicy, "p"), tag...), true},
		{"no userdata", nil, false},
		{"bare bytes", []byte("s1"), false},
		{"length past the end", []byte{0, 9, 'x'}, false},
		{"empty TLV", []byte{1, 0}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := taggedWith(tc.udata, "s1"); got != tc.want {
				t.Fatalf("taggedWith = %v, want %v", got, tc.want)
			}
		})
	}
	if taggedWith(tag, "s2") {
		t.Error("taggedWith matched another scenario's comment")
	}
}
