package scenario

import (
	"errors"
	"fmt"
	"math"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"heracles/backend/adapters/netlink"
	"heracles/backend/schema"
)

// routingTokenPattern is a secret written as one token of a frr.conf line:
// printable ASCII without spaces.
var routingTokenPattern = regexp.MustCompile(`^[!-~]+$`)

// isisNETPattern is an IS-IS network entity title: a one-byte AFI, up to
// twelve more bytes of area, a six-byte system id and the 00 selector, in
// FRR's dotted form (e.g. 49.0001.0000.0000.0001.00).
var isisNETPattern = regexp.MustCompile(`^[0-9A-Fa-f]{2}(\.[0-9A-Fa-f]{4}){0,6}(\.[0-9A-Fa-f]{4}){3}\.00$`)

// Limits of the routing values, fixed by the protocols themselves unless
// noted.
const (
	// ospfMD5KeyMax is OSPF's MD5 key length (RFC 2328 appendix D).
	ospfMD5KeyMax = 16
	// ripKeyMax is RIPv2's password length, clear text or MD5 (RFC 2453, 2082).
	ripKeyMax = 16
	// isisKeyMax is the longest IS-IS password one TLV carries.
	isisKeyMax = 254
	// bgpPasswordMax is the TCP-MD5 key length Linux accepts (TCP_MD5SIG_MAXKEYLEN).
	bgpPasswordMax = 80
	// ospfKeyIDMax is the largest OSPF key id (one octet).
	ospfKeyIDMax = 255
	// ospfCostMax is the largest OSPF interface cost (16 bits).
	ospfCostMax = 65535
	// isisMetricMax is the largest wide IS-IS interface metric (24 bits).
	isisMetricMax = 16777215
	// vrrpVRIDMax is the largest VRRP virtual router id (one octet).
	vrrpVRIDMax = 255
	// vrrpPriorityMax is the largest priority a backup-capable router may
	// take: 255 belongs to the router owning the address, which FRR detects.
	vrrpPriorityMax = 254
)

// vrrpMacvlanPrefix is the name prefix of the macvlans VRRP creates on a
// network node (see schema.VRRPInstance); a link interface may not take it.
const vrrpMacvlanPrefix = "vrrp4-"

// validate turns an authored routing block into a RoutingConfig, or nil when
// none is authored. At least one protocol must be set: an empty block would
// make the node a router running FRR for nothing.
func (rr *rawRouting) validate() (*schema.RoutingConfig, error) {
	if rr == nil {
		return nil, nil
	}
	running := rr.running()
	if len(running) == 0 && len(rr.VRRP) == 0 {
		return nil, errors.New("set at least one protocol (ospf, bgp, rip, isis) or vrrp instance")
	}
	if rr.RouterID != "" {
		if err := checkIPv4(rr.RouterID); err != nil {
			return nil, fmt.Errorf("router_id: %w", err)
		}
	}
	cfg := &schema.RoutingConfig{RouterID: rr.RouterID}
	var err error
	if cfg.OSPF, err = rr.OSPF.validate(running); err != nil {
		return nil, fmt.Errorf("ospf: %w", err)
	}
	if cfg.BGP, err = rr.BGP.validate(running); err != nil {
		return nil, fmt.Errorf("bgp: %w", err)
	}
	if cfg.RIP, err = rr.RIP.validate(running); err != nil {
		return nil, fmt.Errorf("rip: %w", err)
	}
	if cfg.ISIS, err = rr.ISIS.validate(running); err != nil {
		return nil, fmt.Errorf("isis: %w", err)
	}
	if cfg.VRRP, err = validateVRRP(rr.VRRP); err != nil {
		return nil, fmt.Errorf("vrrp: %w", err)
	}
	return cfg, nil
}

// running lists the protocols the block configures, as route sources: what
// each protocol may redistribute depends on what else runs beside it.
func (rr *rawRouting) running() []schema.RouteSource {
	var running []schema.RouteSource
	for _, p := range []struct {
		on     bool
		source schema.RouteSource
	}{
		{rr.OSPF != nil, schema.RouteSourceOSPF},
		{rr.BGP != nil, schema.RouteSourceBGP},
		{rr.RIP != nil, schema.RouteSourceRIP},
		{rr.ISIS != nil, schema.RouteSourceISIS},
	} {
		if p.on {
			running = append(running, p.source)
		}
	}
	return running
}

// validate checks OSPF's interfaces, key and redistribution.
func (ro *rawOSPF) validate(running []schema.RouteSource) (*schema.OSPFConfig, error) {
	if ro == nil {
		return nil, nil
	}
	interfaces, err := validateOSPFInterfaces(ro.Interfaces)
	if err != nil {
		return nil, err
	}
	var auth *schema.OSPFAuth
	if ro.Auth != nil {
		if ro.Auth.KeyID < 1 || ro.Auth.KeyID > ospfKeyIDMax {
			return nil, fmt.Errorf("auth: key_id %d must be in [1, %d]", ro.Auth.KeyID, ospfKeyIDMax)
		}
		if err := validateRoutingSecret("auth: key", ro.Auth.Key, ospfMD5KeyMax); err != nil {
			return nil, err
		}
		auth = &schema.OSPFAuth{KeyID: int(ro.Auth.KeyID), Key: ro.Auth.Key}
	}
	redistribute, err := validateRedistribute(ro.Redistribute, schema.RouteSourceOSPF, running)
	if err != nil {
		return nil, err
	}
	return &schema.OSPFConfig{Interfaces: interfaces, Auth: auth, Redistribute: redistribute}, nil
}

// validateOSPFInterfaces checks the interfaces OSPF runs on.
func validateOSPFInterfaces(raw []rawOSPFInterface) ([]schema.OSPFInterface, error) {
	names := make([]string, len(raw))
	for i, ri := range raw {
		names[i] = ri.Iface
	}
	if err := validateRoutingIfaces(names); err != nil {
		return nil, err
	}
	interfaces := make([]schema.OSPFInterface, len(raw))
	for i, ri := range raw {
		if !isOSPFArea(ri.Area) {
			return nil, fmt.Errorf("interface %q: area %q must be an integer in [0, 4294967295] or a dotted quad", ri.Iface, ri.Area)
		}
		if ri.Cost < 0 || ri.Cost > ospfCostMax {
			return nil, fmt.Errorf("interface %q: cost %d must be in [1, %d] (or unset)", ri.Iface, ri.Cost, ospfCostMax)
		}
		network, err := validateNetworkType(ri.Iface, ri.Network)
		if err != nil {
			return nil, err
		}
		interfaces[i] = schema.OSPFInterface{Iface: ri.Iface, Area: ri.Area, Cost: int(ri.Cost), Passive: ri.Passive, Network: network}
	}
	return interfaces, nil
}

// validate checks RIPv2's interfaces, password and redistribution.
func (rr *rawRIP) validate(running []schema.RouteSource) (*schema.RIPConfig, error) {
	if rr == nil {
		return nil, nil
	}
	names := make([]string, len(rr.Interfaces))
	interfaces := make([]schema.RIPInterface, len(rr.Interfaces))
	for i, ri := range rr.Interfaces {
		names[i] = ri.Iface
		interfaces[i] = ri
	}
	if err := validateRoutingIfaces(names); err != nil {
		return nil, err
	}
	auth, err := rr.Auth.validate(ripKeyMax)
	if err != nil {
		return nil, err
	}
	redistribute, err := validateRedistribute(rr.Redistribute, schema.RouteSourceRIP, running)
	if err != nil {
		return nil, err
	}
	return &schema.RIPConfig{Interfaces: interfaces, Auth: auth, Redistribute: redistribute}, nil
}

// validate checks IS-IS's NET, level, interfaces, password and redistribution.
func (ri *rawISIS) validate(running []schema.RouteSource) (*schema.ISISConfig, error) {
	if ri == nil {
		return nil, nil
	}
	if !isisNETPattern.MatchString(ri.NET) {
		return nil, fmt.Errorf("net %q must be a network entity title such as 49.0001.0000.0000.0001.00 (AFI, area, six-byte system id, selector 00)", ri.NET)
	}
	level := schema.ISISLevel(ri.Level)
	switch level {
	case "", schema.ISISLevel1, schema.ISISLevel2, schema.ISISLevel12:
	default:
		return nil, fmt.Errorf("level must be %q, %q or %q, got %q", schema.ISISLevel1, schema.ISISLevel2, schema.ISISLevel12, ri.Level)
	}
	names := make([]string, len(ri.Interfaces))
	for i, ifc := range ri.Interfaces {
		names[i] = ifc.Iface
	}
	if err := validateRoutingIfaces(names); err != nil {
		return nil, err
	}
	interfaces := make([]schema.ISISInterface, len(ri.Interfaces))
	for i, ifc := range ri.Interfaces {
		if ifc.Metric < 0 || ifc.Metric > isisMetricMax {
			return nil, fmt.Errorf("interface %q: metric %d must be in [1, %d] (or unset)", ifc.Iface, ifc.Metric, isisMetricMax)
		}
		network, err := validateNetworkType(ifc.Iface, ifc.Network)
		if err != nil {
			return nil, err
		}
		interfaces[i] = schema.ISISInterface{Iface: ifc.Iface, Metric: int(ifc.Metric), Passive: ifc.Passive, Network: network}
	}
	auth, err := ri.Auth.validate(isisKeyMax)
	if err != nil {
		return nil, err
	}
	redistribute, err := validateRedistribute(ri.Redistribute, schema.RouteSourceISIS, running)
	if err != nil {
		return nil, err
	}
	return &schema.ISISConfig{NET: ri.NET, Level: level, Interfaces: interfaces, Auth: auth, Redistribute: redistribute}, nil
}

// validateVRRP checks the node's VRRP instances. A VRID is unique on the
// node, not only per interface: the macvlan names derive from it alone.
func validateVRRP(raw []rawVRRP) ([]schema.VRRPInstance, error) {
	instances := make([]schema.VRRPInstance, len(raw))
	for i, rv := range raw {
		if rv.VRID < 1 || rv.VRID > vrrpVRIDMax {
			return nil, fmt.Errorf("vrid %d must be in [1, %d]", rv.VRID, vrrpVRIDMax)
		}
		if slices.ContainsFunc(raw[:i], func(o rawVRRP) bool { return o.VRID == rv.VRID }) {
			return nil, fmt.Errorf("vrid %d is used twice on this node", rv.VRID)
		}
		if err := validateRoutingIface(rv.Iface); err != nil {
			return nil, fmt.Errorf("vrid %d: %w", rv.VRID, err)
		}
		if rv.Priority < 0 || rv.Priority > vrrpPriorityMax {
			return nil, fmt.Errorf("vrid %d: priority %d must be in [1, %d] (or unset); 255 is reserved to the address owner", rv.VRID, rv.Priority, vrrpPriorityMax)
		}
		if rv.Version != 0 && rv.Version != 2 && rv.Version != 3 {
			return nil, fmt.Errorf("vrid %d: version %d must be 2 or 3", rv.VRID, rv.Version)
		}
		if err := validateVirtualIPs(rv.VirtualIPs); err != nil {
			return nil, fmt.Errorf("vrid %d: %w", rv.VRID, err)
		}
		instances[i] = schema.VRRPInstance{
			Iface:      rv.Iface,
			VRID:       int(rv.VRID),
			VirtualIPs: slices.Clone(rv.VirtualIPs),
			Priority:   int(rv.Priority),
			Preempt:    rv.Preempt == nil || *rv.Preempt,
			Version:    int(rv.Version),
		}
	}
	return nilIfEmpty(instances), nil
}

// validateVirtualIPs checks a VRRP instance's shared addresses: at least one,
// each a unique host address with prefix.
func validateVirtualIPs(raw []string) error {
	if len(raw) == 0 {
		return errors.New("set at least one virtual_ips address")
	}
	seen := make(map[netip.Addr]bool, len(raw))
	for _, a := range raw {
		prefix, err := parseIPv4Prefix(a)
		if err != nil {
			return fmt.Errorf("virtual_ips: %w", err)
		}
		if prefix == prefix.Masked() {
			return fmt.Errorf("virtual_ips: %q is its subnet's network address; want a host address", a)
		}
		if seen[prefix.Addr()] {
			return fmt.Errorf("virtual_ips: %q is listed twice", a)
		}
		seen[prefix.Addr()] = true
	}
	return nil
}

// validate checks a RIP or IS-IS password block; nil means no authentication.
func (ra *rawPasswordAuth) validate(maxLen int) (*schema.PasswordAuth, error) {
	if ra == nil {
		return nil, nil
	}
	mode := schema.PasswordAuthMode(ra.Mode)
	if mode != schema.PasswordMD5 && mode != schema.PasswordText {
		return nil, fmt.Errorf("auth: mode must be %q or %q, got %q", schema.PasswordMD5, schema.PasswordText, ra.Mode)
	}
	if err := validateRoutingSecret("auth: key", ra.Key, maxLen); err != nil {
		return nil, err
	}
	return &schema.PasswordAuth{Mode: mode, Key: ra.Key}, nil
}

// validate checks BGP's AS, neighbors, originated networks and redistribution.
func (rb *rawBGP) validate(running []schema.RouteSource) (*schema.BGPConfig, error) {
	if rb == nil {
		return nil, nil
	}
	asn, ok := asNumber(rb.ASN)
	if !ok {
		return nil, fmt.Errorf("asn %d must be in [1, 4294967295]", rb.ASN)
	}
	if len(rb.Neighbors) == 0 {
		return nil, errors.New("set at least one neighbor")
	}
	seen := make(map[string]bool, len(rb.Neighbors))
	neighbors := make([]schema.BGPNeighbor, len(rb.Neighbors))
	for i, rn := range rb.Neighbors {
		n, err := rn.validate()
		if err != nil {
			return nil, err
		}
		if seen[n.Address] {
			return nil, fmt.Errorf("neighbor %s is listed twice", n.Address)
		}
		seen[n.Address] = true
		neighbors[i] = n
	}
	networks, err := validateNetworkPrefixes("networks", rb.Networks)
	if err != nil {
		return nil, err
	}
	redistribute, err := validateRedistribute(rb.Redistribute, schema.RouteSourceBGP, running)
	if err != nil {
		return nil, err
	}
	return &schema.BGPConfig{ASN: asn, Neighbors: neighbors, Networks: networks, Redistribute: redistribute}, nil
}

// validate checks one BGP neighbor and its prefix filters.
func (rn rawBGPNeighbor) validate() (schema.BGPNeighbor, error) {
	if err := checkIPv4(rn.Address); err != nil {
		return schema.BGPNeighbor{}, fmt.Errorf("neighbor address: %w", err)
	}
	addr := rn.Address
	remoteASN, ok := asNumber(rn.RemoteASN)
	if !ok {
		return schema.BGPNeighbor{}, fmt.Errorf("neighbor %s: remote_asn %d must be in [1, 4294967295]", addr, rn.RemoteASN)
	}
	if rn.Password != "" {
		if err := validateRoutingSecret("neighbor "+addr+": password", rn.Password, bgpPasswordMax); err != nil {
			return schema.BGPNeighbor{}, err
		}
	}
	in, err := validateNetworkPrefixes("neighbor "+addr+": prefixes_in", rn.PrefixesIn)
	if err != nil {
		return schema.BGPNeighbor{}, err
	}
	out, err := validateNetworkPrefixes("neighbor "+addr+": prefixes_out", rn.PrefixesOut)
	if err != nil {
		return schema.BGPNeighbor{}, err
	}
	if rn.MaxPrefix < 0 || rn.MaxPrefix > math.MaxUint32 {
		return schema.BGPNeighbor{}, fmt.Errorf("neighbor %s: max_prefix %d must be in [1, 4294967295] (or unset)", addr, rn.MaxPrefix)
	}
	return schema.BGPNeighbor{
		Address:     addr,
		RemoteASN:   remoteASN,
		Password:    rn.Password,
		PrefixesIn:  in,
		PrefixesOut: out,
		MaxPrefix:   uint32(rn.MaxPrefix),
	}, nil
}

// validateRoutingIface checks an interface a protocol runs on, refusing eth0
// (the management network) and wg0 (no multicast for neighbor discovery).
func validateRoutingIface(iface string) error {
	if err := netlink.ValidateIfaceName(iface); err != nil {
		return err
	}
	switch iface {
	case "eth0":
		return errors.New("interface eth0 is Docker's management interface; a routing protocol there would peer outside the scenario's topology")
	case "wg0":
		return errors.New("interface wg0 carries no multicast, so this protocol cannot form an adjacency over the WireGuard tunnel")
	}
	return nil
}

// validateRoutingIfaces checks one protocol's interface list: at least one,
// each a valid routing interface, none listed twice.
func validateRoutingIfaces(names []string) error {
	if len(names) == 0 {
		return errors.New("set at least one interface")
	}
	for i, name := range names {
		if err := validateRoutingIface(name); err != nil {
			return err
		}
		if slices.Contains(names[:i], name) {
			return fmt.Errorf("interface %q is listed twice", name)
		}
	}
	return nil
}

// validateNetworkType checks a link-state interface's network type.
func validateNetworkType(iface, raw string) (schema.InterfaceNetworkType, error) {
	network := schema.InterfaceNetworkType(raw)
	switch network {
	case "", schema.NetworkBroadcast, schema.NetworkPointToPoint:
		return network, nil
	}
	return "", fmt.Errorf("interface %q: network must be %q or %q, got %q", iface, schema.NetworkBroadcast, schema.NetworkPointToPoint, raw)
}

// validateRoutingSecret checks a key written as one token of a frr.conf line.
func validateRoutingSecret(what, secret string, maxLen int) error {
	if !routingTokenPattern.MatchString(secret) {
		return fmt.Errorf("%s must be non-empty printable ASCII without spaces", what)
	}
	if len(secret) > maxLen {
		return fmt.Errorf("%s is %d characters; at most %d", what, len(secret), maxLen)
	}
	return nil
}

// validateRedistribute checks protocol's redistribution list: connected and
// static always, another protocol only if the node runs it; no duplicates,
// authored order kept.
func validateRedistribute(raw []string, protocol schema.RouteSource, running []schema.RouteSource) ([]schema.RouteSource, error) {
	allowed := redistributable(protocol, running)
	sources := make([]schema.RouteSource, len(raw))
	for i, s := range raw {
		src := schema.RouteSource(s)
		if !slices.Contains(allowed, src) {
			names := make([]string, len(allowed))
			for j, a := range allowed {
				names[j] = string(a)
			}
			return nil, fmt.Errorf("redistribute %q: must be one of %s (another protocol only once the node runs it)", s, strings.Join(names, ", "))
		}
		if slices.Contains(sources[:i], src) {
			return nil, fmt.Errorf("redistribute %q is listed twice", s)
		}
		sources[i] = src
	}
	return nilIfEmpty(sources), nil
}

// redistributable lists the sources protocol may import, given the protocols
// the node runs.
func redistributable(protocol schema.RouteSource, running []schema.RouteSource) []schema.RouteSource {
	allowed := []schema.RouteSource{schema.RouteSourceConnected, schema.RouteSourceStatic}
	for _, other := range running {
		if other != protocol {
			allowed = append(allowed, other)
		}
	}
	return allowed
}

// validateNetworkPrefixes checks a list of prefixes: each an IPv4 network,
// none repeated.
func validateNetworkPrefixes(what string, raw []string) ([]string, error) {
	seen := make(map[string]bool, len(raw))
	for _, p := range raw {
		if err := checkIPv4Network(p); err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		if seen[p] {
			return nil, fmt.Errorf("%s: %q is listed twice", what, p)
		}
		seen[p] = true
	}
	return nilIfEmpty(slices.Clone(raw)), nil
}

// isOSPFArea reports whether s is an OSPF area: a 32-bit integer or a dotted quad.
func isOSPFArea(s string) bool {
	if _, err := strconv.ParseUint(s, 10, 32); err == nil {
		return true
	}
	return checkIPv4(s) == nil
}

// asNumber returns n as a 4-byte AS number, and whether it is one.
func asNumber(n int64) (uint32, bool) {
	if n < 1 || n > math.MaxUint32 {
		return 0, false
	}
	return uint32(n), true
}
