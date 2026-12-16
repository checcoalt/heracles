package scenario

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"heracles/backend/adapters/netlink"
	"heracles/backend/schema"
)

// rateLimitRatePattern matches tc's rate syntax: a number and a unit suffix,
// case-insensitive. schema/render parses the same units for the burst.
var rateLimitRatePattern = regexp.MustCompile(`(?i)^[0-9]+(\.[0-9]+)?(bit|kbit|mbit|gbit|bps|kbps|mbps|gbps)$`)

// nilIfEmpty collapses a zero-length slice to nil, so an unauthored list
// stays nil and onlyOverrides never sees it as changed.
func nilIfEmpty[T any](s []T) []T {
	if len(s) == 0 {
		return nil
	}
	return s
}

// validate converts rd into a NetworkDeviceConfig: each rule group is
// checked on its own, then the rules that depend on whether the device
// bridges or routes are checked on the result.
func (rd *rawNetworkDevice) validate() (*schema.NetworkDeviceConfig, error) {
	if rd == nil {
		return nil, nil
	}
	cfg := &schema.NetworkDeviceConfig{
		STP:         rd.STP,
		Router:      rd.Router,
		NAT:         rd.NAT,
		Firewall:    rd.Firewall,
		LogDrops:    rd.LogDrops,
		CustomLines: rd.CustomLines,
	}
	var err error
	if rd.NAT != "" {
		if err = netlink.ValidateIfaceName(rd.NAT); err != nil {
			return nil, fmt.Errorf("network_device nat: %w", err)
		}
	}
	if cfg.Vlans, err = validateVlans(rd.Vlans); err != nil {
		return nil, err
	}
	if cfg.Mirrors, err = validateMirrors(rd.Mirrors); err != nil {
		return nil, err
	}
	if cfg.Routes, err = validateRoutes(rd.Routes); err != nil {
		return nil, err
	}
	if cfg.Dnat, err = validateDnat(rd.Dnat); err != nil {
		return nil, err
	}
	if cfg.ForwardAllow, err = validateForwardAllow(rd.ForwardAllow); err != nil {
		return nil, err
	}
	if cfg.RateLimit, err = validateRateLimit(rd.RateLimit); err != nil {
		return nil, err
	}
	if cfg.VPN, err = rd.VPN.validate(); err != nil {
		return nil, err
	}
	if cfg.Routing, err = rd.Routing.validate(); err != nil {
		return nil, fmt.Errorf("network_device routing: %w", err)
	}
	if err := checkBridgeRules(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// checkBridgeRules refuses, on a bridging device, the fields only a routing
// device uses: FORWARD rules and VLAN sub-interface addresses.
func checkBridgeRules(cfg *schema.NetworkDeviceConfig) error {
	if !cfg.Bridges() {
		return nil
	}
	if len(cfg.ForwardAllow) > 0 || cfg.LogDrops {
		return errors.New("network_device: forward_allow and log_drops filter routed traffic; set router or firewall")
	}
	for _, v := range cfg.Vlans {
		if len(v.Addresses) > 0 {
			return fmt.Errorf("network_device vlan %q: addresses require a routing device (router, firewall, routes, routing, nat or dnat); a switch's VLANs carry no address", v.Iface)
		}
	}
	return nil
}

// validateVlans checks each VLAN rule: an interface, a mode with its id
// count, ids in range, and trunk addresses on ids of the rule.
func validateVlans(raw []rawVlanRule) ([]schema.VlanRule, error) {
	vlans := make([]schema.VlanRule, len(raw))
	for i, v := range raw {
		if err := netlink.ValidateIfaceName(v.Iface); err != nil {
			return nil, fmt.Errorf("network_device vlan: %w", err)
		}
		// The mode fixes how many ids the port carries
		mode := schema.VlanMode(v.Mode)
		switch mode {
		case schema.VlanModeAccess:
			if len(v.VlanIDs) != 1 {
				return nil, fmt.Errorf("network_device vlan %q: access mode must carry exactly one vlan id, got %d", v.Iface, len(v.VlanIDs))
			}
			if len(v.Addresses) > 0 {
				return nil, fmt.Errorf("network_device vlan %q: addresses only apply to trunk mode", v.Iface)
			}
		case schema.VlanModeTrunk:
			if len(v.VlanIDs) == 0 {
				return nil, fmt.Errorf("network_device vlan %q: trunk mode must carry at least one vlan id", v.Iface)
			}
		default:
			return nil, fmt.Errorf("network_device vlan %q: mode must be \"access\" or \"trunk\", got %q", v.Iface, v.Mode)
		}
		for _, id := range v.VlanIDs {
			if id < 1 || id > 4094 {
				return nil, fmt.Errorf("network_device vlan %q: vlan id %d out of range [1, 4094]", v.Iface, id)
			}
		}
		// Each address names one of the rule's ids, once, with a CIDR
		addresses := make([]schema.VlanAddress, len(v.Addresses))
		seen := make(map[int]bool, len(v.Addresses))
		for j, a := range v.Addresses {
			if !slices.Contains(v.VlanIDs, a.VlanID) {
				return nil, fmt.Errorf("network_device vlan %q: address vlan id %d is not in vlan_ids", v.Iface, a.VlanID)
			}
			if seen[a.VlanID] {
				return nil, fmt.Errorf("network_device vlan %q: vlan id %d has more than one address", v.Iface, a.VlanID)
			}
			seen[a.VlanID] = true
			if _, _, err := net.ParseCIDR(a.Address); err != nil {
				return nil, fmt.Errorf("network_device vlan %q: address %q for vlan %d: %w", v.Iface, a.Address, a.VlanID, err)
			}
			addresses[j] = schema.VlanAddress{VlanID: a.VlanID, Address: a.Address}
		}
		vlans[i] = schema.VlanRule{Iface: v.Iface, Mode: mode, VlanIDs: v.VlanIDs, Addresses: nilIfEmpty(addresses)}
	}
	return nilIfEmpty(vlans), nil
}

// validateMirrors checks each mirror rule: two distinct interfaces, no
// destination that is also a source, and a known direction.
func validateMirrors(raw []rawMirrorRule) ([]schema.MirrorRule, error) {
	sources := make(map[string]bool, len(raw))
	for _, m := range raw {
		sources[m.From] = true
	}
	mirrors := make([]schema.MirrorRule, len(raw))
	for i, m := range raw {
		if m.From == "" || m.To == "" {
			return nil, errors.New("network_device mirror: from and to must both be set")
		}
		for _, iface := range []string{m.From, m.To} {
			if err := netlink.ValidateIfaceName(iface); err != nil {
				return nil, fmt.Errorf("network_device mirror: %w", err)
			}
		}
		if m.From == m.To {
			return nil, fmt.Errorf("network_device mirror %q: from and to must differ", m.From)
		}
		// A destination that is also mirrored would bounce copies forever
		if sources[m.To] {
			return nil, fmt.Errorf("network_device mirror %q -> %q: a mirror destination cannot also be a mirror source", m.From, m.To)
		}
		direction := schema.MirrorDirection(m.Direction)
		if direction != "" && !direction.Valid() {
			return nil, fmt.Errorf("network_device mirror %q: direction %q must be ingress, egress or both", m.From, m.Direction)
		}
		mirrors[i] = schema.MirrorRule{From: m.From, To: m.To, Direction: direction}
	}
	return nilIfEmpty(mirrors), nil
}

// validateRoutes checks each static route: a network-address destination
// and a bare gateway of the same family.
func validateRoutes(raw []rawRouteRule) ([]schema.RouteRule, error) {
	routes := make([]schema.RouteRule, len(raw))
	for i, r := range raw {
		if r.Destination == "" || r.Via == "" {
			return nil, errors.New("network_device route: destination and via must both be set")
		}
		ip, ipNet, err := net.ParseCIDR(r.Destination)
		if err != nil {
			return nil, fmt.Errorf("network_device route: destination %q: %w", r.Destination, err)
		}
		if !ip.Equal(ipNet.IP) {
			return nil, fmt.Errorf("network_device route: destination %q has host bits set; want the network address %s", r.Destination, ipNet)
		}
		// The destination lands verbatim in frr.conf and iptables: one spelling only.
		if ipNet.String() != r.Destination {
			return nil, fmt.Errorf("network_device route: destination %q is not in canonical form; write %s", r.Destination, ipNet)
		}
		// via lands verbatim in frr.conf: a bare address of the destination's family
		gw := net.ParseIP(r.Via)
		if gw == nil {
			return nil, fmt.Errorf("network_device route: via %q: want a bare IP address", r.Via)
		}
		if (gw.To4() == nil) != (ip.To4() == nil) {
			return nil, fmt.Errorf("network_device route: via %q and destination %q are of different IP families", r.Via, r.Destination)
		}
		routes[i] = schema.RouteRule(r)
	}
	return nilIfEmpty(routes), nil
}

// validateDnat checks each port forward: two valid ports and a bare IPv4
// destination address.
func validateDnat(raw []rawDnatRule) ([]schema.DnatRule, error) {
	dnat := make([]schema.DnatRule, len(raw))
	for i, d := range raw {
		if !validPort(d.Port) || !validPort(d.DestPort) {
			return nil, fmt.Errorf("network_device dnat: port %d/%d must be in [1, 65535]", d.Port, d.DestPort)
		}
		// DNAT renders under iptables only: NAT66 has no place in an OT scenario
		if net.ParseIP(d.DestIP) == nil || strings.Contains(d.DestIP, ":") {
			return nil, fmt.Errorf("network_device dnat: dest_ip %q must be a bare IPv4 address", d.DestIP)
		}
		dnat[i] = schema.DnatRule(d)
	}
	return nilIfEmpty(dnat), nil
}

// validateForwardAllow checks each FORWARD allow rule: two interfaces and
// well-formed optional narrowing fields, its addresses of one family.
func validateForwardAllow(raw []rawForwardAllowRule) ([]schema.ForwardAllowRule, error) {
	rules := make([]schema.ForwardAllowRule, len(raw))
	for i, f := range raw {
		if f.InIface == "" || f.OutIface == "" {
			return nil, errors.New("network_device forward_allow: in_iface and out_iface must both be set")
		}
		for _, iface := range []string{f.InIface, f.OutIface} {
			if err := netlink.ValidateIfaceName(iface); err != nil {
				return nil, fmt.Errorf("network_device forward_allow: %w", err)
			}
		}
		// A port needs a protocol that has ports
		protocol := schema.ForwardProtocol(f.Protocol)
		if protocol != "" && !protocol.Valid() {
			return nil, fmt.Errorf("network_device forward_allow: protocol must be \"tcp\", \"udp\", or \"icmp\", got %q", f.Protocol)
		}
		if f.DstPort != 0 {
			if !protocol.HasPorts() {
				return nil, errors.New("network_device forward_allow: dst_port requires protocol \"tcp\" or \"udp\"")
			}
			if !validPort(f.DstPort) {
				return nil, fmt.Errorf("network_device forward_allow: dst_port %d must be in [1, 65535]", f.DstPort)
			}
		}
		// Addresses and MAC in the forms iptables accepts
		if f.SrcIP != "" && !isValidIPOrCIDR(f.SrcIP) {
			return nil, fmt.Errorf("network_device forward_allow: src_ip %q must be an IP address or CIDR", f.SrcIP)
		}
		if f.DstIP != "" && !isValidIPOrCIDR(f.DstIP) {
			return nil, fmt.Errorf("network_device forward_allow: dst_ip %q must be an IP address or CIDR", f.DstIP)
		}
		// The rule renders under iptables or ip6tables, so both addresses share one family
		if f.SrcIP != "" && f.DstIP != "" && strings.Contains(f.SrcIP, ":") != strings.Contains(f.DstIP, ":") {
			return nil, fmt.Errorf("network_device forward_allow: src_ip %q and dst_ip %q are of different IP families", f.SrcIP, f.DstIP)
		}
		if f.SrcMAC != "" && !mac48Pattern.MatchString(f.SrcMAC) {
			return nil, fmt.Errorf("network_device forward_allow: src_mac %q must be a MAC address (e.g. \"aa:bb:cc:dd:ee:ff\")", f.SrcMAC)
		}
		rules[i] = schema.ForwardAllowRule{
			InIface: f.InIface, OutIface: f.OutIface, Protocol: protocol,
			SrcIP: f.SrcIP, DstIP: f.DstIP, DstPort: f.DstPort, SrcMAC: f.SrcMAC,
		}
	}
	return nilIfEmpty(rules), nil
}

// validateRateLimit checks each rate limit: an interface and a tc rate.
func validateRateLimit(raw []rawRateLimitRule) ([]schema.RateLimitRule, error) {
	limits := make([]schema.RateLimitRule, len(raw))
	for i, r := range raw {
		if r.Iface == "" || r.Rate == "" {
			return nil, errors.New("network_device rate_limit: iface and rate must both be set")
		}
		if err := netlink.ValidateIfaceName(r.Iface); err != nil {
			return nil, fmt.Errorf("network_device rate_limit: %w", err)
		}
		if !rateLimitRatePattern.MatchString(r.Rate) {
			return nil, fmt.Errorf("network_device rate_limit: rate %q must be a tc bandwidth value (e.g. \"1mbit\", \"500kbit\")", r.Rate)
		}
		limits[i] = schema.RateLimitRule(r)
	}
	return nilIfEmpty(limits), nil
}

// validate checks a WireGuard tunnel: a listen port, an address and key,
// and peers, every value fitting one line of wg0.conf. A nil rv is no VPN.
func (rv *rawVpnConfig) validate() (*schema.VpnConfig, error) {
	if rv == nil {
		return nil, nil
	}
	if !validPort(rv.ListenPort) {
		return nil, fmt.Errorf("network_device vpn: listen_port %d must be in [1, 65535]", rv.ListenPort)
	}
	if rv.Address == "" || rv.PrivateKey == "" {
		return nil, errors.New("network_device vpn: address and private_key must both be set")
	}
	if err := validateWireguardLines("network_device vpn", rv.Address, rv.PrivateKey); err != nil {
		return nil, err
	}
	peers := make([]schema.WireguardPeer, len(rv.Peers))
	for i, p := range rv.Peers {
		if p.PublicKey == "" || p.AllowedIPs == "" {
			return nil, errors.New("network_device vpn peer: public_key and allowed_ips must both be set")
		}
		if err := validateWireguardLines("network_device vpn peer", p.PublicKey, p.AllowedIPs, p.Endpoint); err != nil {
			return nil, err
		}
		peers[i] = schema.WireguardPeer(p)
	}
	return &schema.VpnConfig{ListenPort: rv.ListenPort, Address: rv.Address, PrivateKey: rv.PrivateKey, Peers: nilIfEmpty(peers)}, nil
}

// validPort reports whether p is a TCP/UDP port number.
func validPort(p int) bool {
	return p >= 1 && p <= 65535
}

// isValidIPOrCIDR reports whether s is a bare IP address or a CIDR block --
// the two forms iptables' -s/-d flags themselves accept.
func isValidIPOrCIDR(s string) bool {
	if net.ParseIP(s) != nil {
		return true
	}
	_, _, err := net.ParseCIDR(s)
	return err == nil
}

// nodeBridges reports whether the node named name bridges its links into one
// layer-2 segment instead of routing between them: a switching network node,
// or a hardware node, whose links join the real port (or radio) in its bridge.
func nodeBridges(byName map[string]schema.Node, name string) bool {
	node := byName[name]
	if node.Runtime == schema.RuntimeHardware {
		return true
	}
	return node.Runtime == schema.RuntimeNetwork && node.NetworkDevice != nil && node.NetworkDevice.Bridges()
}

// validate checks a link's two endpoints (distinct nodes, both wired or both
// radios, compatible addresses or radios) and its conditioning, and returns
// it, marked wireless when it joins two radios.
func (rl rawLink) validate(byName map[string]schema.Node) (schema.Link, error) {
	if len(rl.Endpoints) != 2 {
		return schema.Link{}, fmt.Errorf("a link needs exactly 2 endpoints, got %d", len(rl.Endpoints))
	}
	a, ifaceA, err := rl.Endpoints[0].validate(byName)
	if err != nil {
		return schema.Link{}, fmt.Errorf("endpoint a: %w", err)
	}
	b, ifaceB, err := rl.Endpoints[1].validate(byName)
	if err != nil {
		return schema.Link{}, fmt.Errorf("endpoint b: %w", err)
	}
	if a.Node == b.Node {
		return schema.Link{}, fmt.Errorf("a link must join two different nodes, both are %q", a.Node)
	}
	// Both endpoints must agree on wired or wireless.
	if ifaceA.Wireless() != ifaceB.Wireless() {
		return schema.Link{}, errors.New("a link's two endpoints must both be wired or both be radios")
	}
	switch {
	case ifaceA.Address == "" && ifaceB.Address == "":
		// Neither interface is addressed -- nothing to reconcile.
	case ifaceA.Address == "" || ifaceB.Address == "":
		addrless := a
		if ifaceB.Address == "" {
			addrless = b
		}
		// Only a bridge port, which carries no address, may sit opposite an
		// addressed peer.
		if !nodeBridges(byName, addrless.Node) {
			return schema.Link{}, errors.New("a link must join two addressed interfaces or two unaddressed ones")
		}
	default:
		if err := sameSubnet(ifaceA.Address, ifaceB.Address); err != nil {
			return schema.Link{}, err
		}
	}
	wireless := ifaceA.Wireless()
	if wireless {
		if err := checkRadioPair(a, b, *ifaceA.Radio, *ifaceB.Radio); err != nil {
			return schema.Link{}, err
		}
	}
	// Conditioning is netem on a veth: a wireless link has no veth to carry it
	aToB, bToA, err := rl.Conditioning.validate()
	if err != nil {
		return schema.Link{}, err
	}
	link := schema.Link{A: a, B: b, RouteOffset: rl.RouteOffset, AToB: aToB, BToA: bToA, Wireless: wireless}
	if wireless && link.Conditioned() {
		return schema.Link{}, errors.New("conditioning applies to wired links only")
	}
	return link, nil
}

// checkRadioPair checks the two radios a wireless link joins: both simulated
// (a real radio reaches its clients over the air, which the simulated medium
// does not carry), one ap and one station or two mesh radios, on the same
// network and channel.
func checkRadioPair(a, b schema.Endpoint, radioA, radioB schema.Radio) error {
	for _, end := range []struct {
		ep    schema.Endpoint
		radio schema.Radio
	}{{a, radioA}, {b, radioB}} {
		if end.radio.Port != "" {
			return fmt.Errorf("node %q radio %q is a real radio: it reaches its clients over the air, not through a scenario link", end.ep.Node, end.ep.Iface)
		}
	}
	bothMesh := radioA.Role == schema.RadioRoleMesh && radioB.Role == schema.RadioRoleMesh
	if radioA.Role == radioB.Role && !bothMesh {
		return fmt.Errorf("a wireless link must join exactly one ap radio and one station radio, both are %q", radioA.Role)
	}
	if !bothMesh && (radioA.Role == schema.RadioRoleMesh || radioB.Role == schema.RadioRoleMesh) {
		return fmt.Errorf("a mesh radio may only link to another mesh radio, got %q and %q", radioA.Role, radioB.Role)
	}
	// The two ends describe the same network on the same channel.
	if radioA.SSID != radioB.SSID {
		return fmt.Errorf("wireless link endpoints disagree on ssid: %q vs %q", radioA.SSID, radioB.SSID)
	}
	if radioA.FrequencyMHz != radioB.FrequencyMHz {
		return fmt.Errorf("wireless link endpoints disagree on frequency_mhz: %g vs %g", radioA.FrequencyMHz, radioB.FrequencyMHz)
	}
	if !sameScheme(radioA.Security, radioB.Security) {
		return fmt.Errorf("wireless link endpoints disagree on security mode: %s (pmf %t) vs %s (pmf %t)", radioA.Security.Mode, radioA.Security.Pmf, radioB.Security.Mode, radioB.Security.Pmf)
	}
	return nil
}

// validate checks both directions of a link's conditioning; a nil block is
// a clean link.
func (rc *rawLinkConditioning) validate() (aToB, bToA schema.Conditioning, err error) {
	if rc == nil {
		return schema.Conditioning{}, schema.Conditioning{}, nil
	}
	if aToB, err = rc.AToB.validate(); err != nil {
		return schema.Conditioning{}, schema.Conditioning{}, fmt.Errorf("conditioning a_to_b: %w", err)
	}
	if bToA, err = rc.BToA.validate(); err != nil {
		return schema.Conditioning{}, schema.Conditioning{}, fmt.Errorf("conditioning b_to_a: %w", err)
	}
	return aToB, bToA, nil
}

// validate checks one direction's conditioning and converts it; a nil block
// is a clean direction.
func (rc *rawConditioning) validate() (schema.Conditioning, error) {
	if rc == nil {
		return schema.Conditioning{}, nil
	}

	// Durations, each within what netem can hold
	delay, err := parseConditioningDuration("delay", rc.Delay)
	if err != nil {
		return schema.Conditioning{}, err
	}
	jitter, err := parseConditioningDuration("jitter", rc.Jitter)
	if err != nil {
		return schema.Conditioning{}, err
	}
	// Jitter varies the delay, so it needs one
	if jitter > 0 && delay == 0 {
		return schema.Conditioning{}, errors.New("jitter needs a delay")
	}

	// Probabilities are percentages; the negated form also rejects NaN
	if !(rc.Loss >= 0 && rc.Loss <= 100) {
		return schema.Conditioning{}, fmt.Errorf("loss %v must be a percentage between 0 and 100", rc.Loss)
	}
	if !(rc.Corrupt >= 0 && rc.Corrupt <= 100) {
		return schema.Conditioning{}, fmt.Errorf("corrupt %v must be a percentage between 0 and 100", rc.Corrupt)
	}

	// The kernel caps in bytes per second: a lower rate would mean no cap
	if rc.Rate > 0 && rc.Rate < 8 {
		return schema.Conditioning{}, fmt.Errorf("rate %d must be at least 8 bit/s", rc.Rate)
	}

	return schema.Conditioning{Delay: delay, Jitter: jitter, LossPercent: rc.Loss, CorruptPercent: rc.Corrupt, RateBitsPerSec: rc.Rate}, nil
}

// parseConditioningDuration parses an optional delay or jitter: empty is
// zero, otherwise a duration between 0 and schema.MaxConditioningDuration.
// field names the value for errors.
func parseConditioningDuration(field, s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: %w", field, s, err)
	}
	if d < 0 || d > schema.MaxConditioningDuration {
		return 0, fmt.Errorf("%s %s must be between 0 and %s", field, d, schema.MaxConditioningDuration)
	}
	return d, nil
}

// validate checks a bus's name, kind, members (declared, unique, of a runtime
// the kind supports) and line settings, and returns it.
func (rb rawBus) validate(byName map[string]schema.Node) (schema.Bus, error) {
	if rb.Name == "" {
		return schema.Bus{}, errors.New("a bus needs a name")
	}
	kind := schema.BusKind(rb.Kind)
	if !kind.Valid() {
		return schema.Bus{}, fmt.Errorf("unknown bus kind %q", rb.Kind)
	}
	seen := make(map[string]bool, len(rb.Members))
	for _, member := range rb.Members {
		node, ok := byName[member]
		if !ok {
			return schema.Bus{}, fmt.Errorf("bus member %q is not a declared node", member)
		}
		if seen[member] {
			return schema.Bus{}, fmt.Errorf("duplicate bus member %q", member)
		}
		seen[member] = true
		// A CAN member's vcan lands in its container's namespace, which a vm
		// guest kernel cannot see and a hardware envelope runs nothing in.
		if !node.Runtime.RunsInContainer() {
			return schema.Bus{}, fmt.Errorf("bus member %q has runtime %q, which cannot use the vcan interface a CAN bus attaches to its container", member, node.Runtime)
		}
	}
	can, err := rb.CAN.validate()
	if err != nil {
		return schema.Bus{}, err
	}
	return schema.Bus{Name: rb.Name, Kind: kind, Members: rb.Members, CAN: can}, nil
}

// validate checks a CAN bus's line settings; the block is optional (the
// host default bitrate applies).
func (rc *rawCANBus) validate() (*schema.CANBus, error) {
	if rc == nil {
		return nil, nil
	}
	if rc.Bitrate <= 0 || rc.Bitrate > schema.MaxCANBitrate {
		return nil, fmt.Errorf("can bitrate must be between 1 and %d bit/s, got %d", schema.MaxCANBitrate, rc.Bitrate)
	}
	return &schema.CANBus{Bitrate: rc.Bitrate}, nil
}

// sameSubnet checks that two validated CIDR endpoint addresses are distinct
// hosts on the same network and prefix length.
func sameSubnet(a, b string) error {
	ipA, netA, _ := net.ParseCIDR(a)
	ipB, netB, _ := net.ParseCIDR(b)
	if ipA.Equal(ipB) {
		return fmt.Errorf("both endpoints use address %s; a link's two ends need distinct addresses", ipA)
	}
	if netA.String() != netB.String() {
		return fmt.Errorf("endpoints are on different subnets (%s and %s); a cable's two ends must share one subnet", a, b)
	}
	return nil
}

// validate checks an endpoint names a node and an interface that node
// declares, and returns it with that interface. A monitor radio associates
// with nothing, so it terminates no link.
func (re rawEndpoint) validate(byName map[string]schema.Node) (schema.Endpoint, schema.Interface, error) {
	if re.Node == "" {
		return schema.Endpoint{}, schema.Interface{}, errors.New("node is required")
	}
	node, ok := byName[re.Node]
	if !ok {
		return schema.Endpoint{}, schema.Interface{}, fmt.Errorf("unknown node %q", re.Node)
	}
	if re.Iface == "" {
		return schema.Endpoint{}, schema.Interface{}, errors.New("iface is required")
	}
	iface, ok := node.Interface(re.Iface)
	if !ok {
		return schema.Endpoint{}, schema.Interface{}, fmt.Errorf("node %q declares no interface named %q", re.Node, re.Iface)
	}
	if iface.Wireless() && iface.Radio.Role == schema.RadioRoleMonitor {
		return schema.Endpoint{}, schema.Interface{}, fmt.Errorf("node %q radio %q has role monitor and cannot terminate a link", re.Node, re.Iface)
	}
	return schema.Endpoint(re), iface, nil
}

// validateWireguardLines checks each value fits on one line of wg0.conf: the
// file is written through a heredoc, so a line break would end it early and
// run the rest as shell. An error never quotes a value, which may be a key.
func validateWireguardLines(field string, values ...string) error {
	if slices.ContainsFunc(values, func(v string) bool { return strings.ContainsFunc(v, unicode.IsControl) }) {
		return fmt.Errorf("%s: a value contains a line break or control character", field)
	}
	return nil
}
