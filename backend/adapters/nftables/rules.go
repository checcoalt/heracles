package nftables

import (
	"bytes"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/google/nftables/binaryutil"
	"github.com/google/nftables/expr"
	"github.com/google/nftables/userdata"
	"golang.org/x/sys/unix"
)

// EgressMode is what a node may originate connections to beyond its scenario.
type EgressMode string

// The egress modes, spelled as domain/scenario spells them.
const (
	EgressNone      EgressMode = "none"
	EgressInternet  EgressMode = "internet"
	EgressAllowlist EgressMode = "allowlist"
)

// Destination is one allowlist target: an IPv4 address or network and a TCP port.
type Destination struct {
	Prefix netip.Prefix
	Port   uint16
}

// ParseDestination parses "IPv4:port" or "IPv4-CIDR:port"; a CIDR's host bits
// are dropped, so "10.0.5.7/24:22" names all of 10.0.5.0/24.
func ParseDestination(entry string) (Destination, error) {
	host, portStr, ok := strings.Cut(entry, ":")
	if !ok || host == "" {
		return Destination{}, fmt.Errorf("allow entry %q must be \"IPv4:port\" or \"IPv4-CIDR:port\"", entry)
	}
	port, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil || port == 0 {
		return Destination{}, fmt.Errorf("allow entry %q: port must be 1-65535", entry)
	}
	var prefix netip.Prefix
	if strings.Contains(host, "/") {
		prefix, err = netip.ParsePrefix(host)
	} else {
		var addr netip.Addr
		addr, err = netip.ParseAddr(host)
		prefix = netip.PrefixFrom(addr, 32)
	}
	if err != nil || !prefix.Addr().Is4() {
		return Destination{}, fmt.Errorf("allow entry %q: %q is not an IPv4 address or CIDR", entry, host)
	}
	return Destination{Prefix: prefix.Masked(), Port: uint16(port)}, nil
}

// valid reports whether d is an IPv4 prefix with a non-zero port.
func (d Destination) valid() bool {
	return d.Prefix.IsValid() && d.Prefix.Addr().Is4() && d.Port != 0
}

// NodeEgress is one node's resolved egress grant: its IPv4 address on the
// scenario network, the host-side veth its management interface hangs off, its
// mode, and, for an allowlist node, the destinations it may reach through the
// host (Allow) and on the host itself (HostAccess).
//
// Veth anchors the grant against source spoofing: the bridge chain drops a
// frame carrying IP that enters the bridge on any other port. It is required
// for a granted node and ignored for mode "none".
type NodeEgress struct {
	IP         netip.Addr
	Veth       string
	Mode       EgressMode
	Allow      []Destination
	HostAccess []Destination
}

// validate reports the first field of n that cannot be turned into rules.
func (n NodeEgress) validate() error {
	if !n.IP.Is4() {
		return fmt.Errorf("node address %q is not IPv4", n.IP)
	}
	if !slices.Contains([]EgressMode{EgressNone, EgressInternet, EgressAllowlist}, n.Mode) {
		return fmt.Errorf("node %s: unknown egress mode %q", n.IP, n.Mode)
	}
	if n.Mode != EgressAllowlist && (len(n.Allow) > 0 || len(n.HostAccess) > 0) {
		return fmt.Errorf("node %s: allow entries need mode %q, not %q", n.IP, EgressAllowlist, n.Mode)
	}
	if n.Mode != EgressNone && n.Veth == "" {
		return fmt.Errorf("node %s: mode %q needs its host veth to anchor the accept against source spoofing", n.IP, n.Mode)
	}
	for _, d := range slices.Concat(n.Allow, n.HostAccess) {
		if !d.valid() {
			return fmt.Errorf("node %s: invalid destination %v:%d", n.IP, d.Prefix, d.Port)
		}
	}
	return nil
}

// ScenarioNetwork is the scenario's management network: its IPv4 subnet and
// the host bridge carrying it (empty when unknown, which skips the IPv6 rule).
type ScenarioNetwork struct {
	Subnet netip.Prefix
	Bridge string
}

// scenarioRules is one scenario's rule set, one list per base chain, each in
// evaluation order.
type scenarioRules struct {
	Forward [][]expr.Any
	Input   [][]expr.Any
	Input6  [][]expr.Any
	Bridge  [][]expr.Any
}

// forChain returns the rules that go into bc.
func (r scenarioRules) forChain(bc baseChain) [][]expr.Any {
	switch bc {
	case forwardChain:
		return r.Forward
	case inputChain:
		return r.Input
	case input6Chain:
		return r.Input6
	default:
		return r.Bridge
	}
}

// addGrant appends the accepts of one validated node grant and its anti-spoof
// drop; a node of mode "none" adds nothing.
func (r *scenarioRules) addGrant(bridge string, node NodeEgress) {
	if node.Mode == EgressNone {
		return
	}
	if node.Mode == EgressInternet {
		r.Forward = append(r.Forward, acceptSourceExprs(bridge, node.IP))
	}
	for _, d := range node.Allow {
		r.Forward = append(r.Forward, acceptTCPExprs(bridge, node.IP, d))
	}
	for _, d := range node.HostAccess {
		r.Input = append(r.Input, acceptTCPExprs(bridge, node.IP, d))
	}
	r.Bridge = append(r.Bridge, dropSpoofedExprs(node.Veth, node.IP))
}

// buildScenarioRules turns a scenario's network and node grants into the
// rules of the forward chain, of the IPv4 and IPv6 input chains, and of the
// bridge chain that pins each granted address to its owner's veth. It fails on
// a non-IPv4 subnet, an invalid grant, or a node outside the subnet.
func buildScenarioRules(network ScenarioNetwork, nodes []NodeEgress) (scenarioRules, error) {
	subnet := network.Subnet.Masked()
	if !subnet.IsValid() || !subnet.Addr().Is4() {
		return scenarioRules{}, fmt.Errorf("scenario subnet %v is not IPv4", network.Subnet)
	}
	var grants scenarioRules
	for _, node := range nodes {
		if err := node.validate(); err != nil {
			return scenarioRules{}, err
		}
		// A grant outside the subnet would open traffic the boundary never covers
		if !subnet.Contains(node.IP) {
			return scenarioRules{}, fmt.Errorf("node address %s is outside the scenario subnet %v", node.IP, subnet)
		}
		grants.addGrant(network.Bridge, node)
	}

	// Accept replies first and drop leftovers last: the chains run top-down
	rules := scenarioRules{
		Forward: slices.Concat(
			[][]expr.Any{
				acceptEstablishedExprs(sourceOffset, subnet),
				acceptEstablishedExprs(destinationOffset, subnet),
				dropIntraSubnetExprs(subnet),
			},
			grants.Forward,
			[][]expr.Any{dropSubnetExprs(subnet)},
		),
		Input: slices.Concat(
			[][]expr.Any{acceptEstablishedExprs(sourceOffset, subnet)},
			grants.Input,
			[][]expr.Any{dropSubnetExprs(subnet)},
		),
		Bridge: grants.Bridge,
	}
	if network.Bridge != "" {
		rules.Input6 = [][]expr.Any{dropNewOnInterfaceExprs(network.Bridge)}
	}
	return rules, nil
}

// tagPrefix starts every Heracles rule comment.
const tagPrefix = "heracles:"

// ruleTag is the comment that marks a rule as scenarioID's; it errors when the
// id is empty or the NUL-terminated comment would not fit nftables' one-byte
// length.
func ruleTag(scenarioID string) ([]byte, error) {
	comment := tagPrefix + scenarioID
	if scenarioID == "" || len(comment) >= 255 {
		return nil, fmt.Errorf("scenario id %q cannot tag a rule", scenarioID)
	}
	return userdata.AppendString(nil, userdata.TypeComment, comment), nil
}

// taggedWith reports whether a rule's userdata carries scenarioID's comment.
func taggedWith(udata []byte, scenarioID string) bool {
	comment, ok := ruleComment(udata)
	return ok && comment == tagPrefix+scenarioID
}

// heraclesTagged reports whether a rule's userdata carries a Heracles
// comment, of any scenario.
func heraclesTagged(udata []byte) bool {
	comment, ok := ruleComment(udata)
	return ok && strings.HasPrefix(comment, tagPrefix)
}

// ruleComment returns the comment a rule's userdata carries; ok is false
// without one. It walks the TLVs itself, since userdata.Get panics on
// malformed userdata another tool may have written.
func ruleComment(udata []byte) (comment string, ok bool) {
	for len(udata) >= 2 {
		typ, n := userdata.Type(udata[0]), int(udata[1])
		if len(udata) < 2+n {
			return "", false
		}
		if typ == userdata.TypeComment {
			raw, _ := bytes.CutSuffix(udata[2:2+n], []byte{0})
			return string(raw), true
		}
		udata = udata[2+n:]
	}
	return "", false
}

// acceptEstablishedExprs accepts packets of an already-permitted connection
// whose address at offset is in subnet; scoped, so it never accepts traffic of
// other networks.
func acceptEstablishedExprs(offset uint32, subnet netip.Prefix) []expr.Any {
	return slices.Concat(
		addressInExprs(offset, subnet),
		ctStateExprs(expr.CtStateBitESTABLISHED|expr.CtStateBitRELATED),
		verdictExprs(expr.VerdictAccept),
	)
}

// acceptSourceExprs accepts every connection from ip arriving on the scenario
// bridge (mode "internet"); an empty bridge omits the interface match.
func acceptSourceExprs(bridge string, ip netip.Addr) []expr.Any {
	return slices.Concat(
		bridgeExprs(bridge),
		addressInExprs(sourceOffset, netip.PrefixFrom(ip, 32)),
		verdictExprs(expr.VerdictAccept),
	)
}

// acceptTCPExprs accepts TCP connections from ip, arriving on the scenario
// bridge, to destination d: an Allow entry in the forward chain, a HostAccess
// entry in the input chain. An empty bridge omits the interface match.
func acceptTCPExprs(bridge string, ip netip.Addr, d Destination) []expr.Any {
	return slices.Concat(
		bridgeExprs(bridge),
		addressInExprs(sourceOffset, netip.PrefixFrom(ip, 32)),
		[]expr.Any{
			&expr.Meta{Key: expr.MetaKeyL4PROTO, Register: 1},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{unix.IPPROTO_TCP}},
		},
		addressInExprs(destinationOffset, d.Prefix),
		[]expr.Any{
			&expr.Payload{DestRegister: 1, Base: expr.PayloadBaseTransportHeader, Offset: 2, Len: 2},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: binaryutil.BigEndian.PutUint16(d.Port)},
		},
		verdictExprs(expr.VerdictAccept),
	)
}

// dropIntraSubnetExprs drops routed packets whose source and destination are
// both in subnet.
func dropIntraSubnetExprs(subnet netip.Prefix) []expr.Any {
	return slices.Concat(
		addressInExprs(sourceOffset, subnet),
		addressInExprs(destinationOffset, subnet),
		verdictExprs(expr.VerdictDrop),
	)
}

// dropSubnetExprs drops packets sourced from subnet.
func dropSubnetExprs(subnet netip.Prefix) []expr.Any {
	return slices.Concat(addressInExprs(sourceOffset, subnet), verdictExprs(expr.VerdictDrop))
}

// dropSpoofedExprs drops, at the bridge, an IPv4 frame carrying ip as its
// source that enters on any port but veth.
func dropSpoofedExprs(veth string, ip netip.Addr) []expr.Any {
	return slices.Concat(
		[]expr.Any{
			&expr.Meta{Key: expr.MetaKeyPROTOCOL, Register: 1},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: binaryutil.BigEndian.PutUint16(unix.ETH_P_IP)},
		},
		addressInExprs(sourceOffset, netip.PrefixFrom(ip, 32)),
		[]expr.Any{
			&expr.Meta{Key: expr.MetaKeyIIFNAME, Register: 1},
			&expr.Cmp{Op: expr.CmpOpNeq, Register: 1, Data: ifname(veth)},
		},
		verdictExprs(expr.VerdictDrop),
	)
}

// dropNewOnInterfaceExprs drops new connections arriving on iface.
func dropNewOnInterfaceExprs(iface string) []expr.Any {
	return slices.Concat(iifnameExprs(iface), ctStateExprs(expr.CtStateBitNEW), verdictExprs(expr.VerdictDrop))
}

// ctStateExprs matches a packet whose conntrack state has any of bits.
func ctStateExprs(bits uint32) []expr.Any {
	return []expr.Any{
		&expr.Ct{Register: 1, Key: expr.CtKeySTATE},
		&expr.Bitwise{
			SourceRegister: 1,
			DestRegister:   1,
			Len:            4,
			Mask:           binaryutil.NativeEndian.PutUint32(bits),
			Xor:            binaryutil.NativeEndian.PutUint32(0),
		},
		&expr.Cmp{Op: expr.CmpOpNeq, Register: 1, Data: []byte{0, 0, 0, 0}},
	}
}

// bridgeExprs matches the scenario bridge as input interface, or nothing
// when the bridge is unknown.
func bridgeExprs(bridge string) []expr.Any {
	if bridge == "" {
		return nil
	}
	return iifnameExprs(bridge)
}

// iifnameExprs matches a packet whose input interface is iface.
func iifnameExprs(iface string) []expr.Any {
	return []expr.Any{
		&expr.Meta{Key: expr.MetaKeyIIFNAME, Register: 1},
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: ifname(iface)},
	}
}

// verdictExprs ends a rule with the verdict kind.
func verdictExprs(kind expr.VerdictKind) []expr.Any {
	return []expr.Any{&expr.Verdict{Kind: kind}}
}

// IPv4 header offsets of the source and destination addresses.
const (
	sourceOffset      = 12
	destinationOffset = 16
)

// addressInExprs matches the IPv4 address at offset against prefix: an exact
// compare for a /32, a masked compare otherwise.
func addressInExprs(offset uint32, prefix netip.Prefix) []expr.Any {
	load := &expr.Payload{DestRegister: 1, Base: expr.PayloadBaseNetworkHeader, Offset: offset, Len: 4}
	addr := prefix.Masked().Addr().AsSlice()
	if prefix.Bits() == 32 {
		return []expr.Any{load, &expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: addr}}
	}
	mask := net.CIDRMask(prefix.Bits(), 32)
	return []expr.Any{
		load,
		&expr.Bitwise{SourceRegister: 1, DestRegister: 1, Len: 4, Mask: mask, Xor: []byte{0, 0, 0, 0}},
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: addr},
	}
}

// ifname pads an interface name to the kernel's IFNAMSIZ for a meta compare.
func ifname(name string) []byte {
	b := make([]byte, unix.IFNAMSIZ)
	copy(b, name)
	return b
}
