package render

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"heracles/backend/schema"
)

const (
	// frrLogFile is FRR's log file, followed onto the script's stdout so it
	// reaches the node's log.
	frrLogFile = "/var/log/frr/frr.log"
	// connectedRouteMap filters eth0, Docker's management subnet, out of
	// every `redistribute connected`.
	connectedRouteMap = "HERACLES-CONNECTED"
	// isisArea is the area tag of the node's single IS-IS instance.
	isisArea = "HERACLES"
)

// frrBlock configures and starts FRR when c runs it: it enables the daemons
// Routing needs, writes frr.conf through a quoted heredoc, starts FRR and
// follows its log. Nil when c runs no FRR.
func frrBlock(c *schema.NetworkDeviceConfig) []string {
	if !c.RunsFRR() {
		return nil
	}
	// Fail the script on an image without FRR.
	lines := []string{
		`[ -x /usr/lib/frr/frrinit.sh ] || { echo "heracles: routing needs FRR: build this node on the framework FRR image (image.packages without a base)" >&2; exit 1; }`,
	}
	for _, d := range frrDaemons(c.Routing) {
		lines = append(lines, fmt.Sprintf("sed -i 's/^%s=no$/%s=yes/' /etc/frr/daemons", d, d))
	}
	lines = append(lines, managementDefaultRemoval(c.Routes)...)
	lines = append(lines, "cat > /etc/frr/frr.conf <<'EOF'")
	lines = append(lines, frrConf(c)...)
	return append(lines,
		"EOF",
		"/usr/lib/frr/frrinit.sh start",
		fmt.Sprintf("(tail -F %s 2>/dev/null) &", frrLogFile),
	)
}

// frrConf renders frr.conf: the header, the static routes, then the shared
// filters and per-protocol sections of c.Routing.
func frrConf(c *schema.NetworkDeviceConfig) []string {
	lines := []string{"frr defaults traditional", "log file " + frrLogFile + " informational", "!"}
	for _, r := range c.Routes {
		lines = append(lines, staticRouteLine(r))
	}
	if len(c.Routes) > 0 {
		lines = append(lines, "!")
	}
	if c.Routing != nil {
		lines = append(lines, routingConf(c.Routing)...)
	}
	return lines
}

// frrDaemons returns the FRR daemons r needs on top of zebra and staticd,
// which always run; none for a nil r.
func frrDaemons(r *schema.RoutingConfig) []string {
	if r == nil {
		return nil
	}
	var daemons []string
	for _, d := range []struct {
		on   bool
		name string
	}{
		{r.OSPF != nil, "ospfd"},
		{r.OSPF6 != nil, "ospf6d"},
		{r.BGP != nil, "bgpd"},
		{r.RIP != nil, "ripd"},
		{r.RIPng != nil, "ripngd"},
		{r.ISIS != nil, "isisd"},
		{len(r.VRRP) > 0, "vrrpd"},
	} {
		if d.on {
			daemons = append(daemons, d.name)
		}
	}
	return daemons
}

// managementDefaultRemoval drops Docker's default route via eth0 in each
// family routes author a default route for, so staticd can install it.
func managementDefaultRemoval(routes []schema.RouteRule) []string {
	var lines []string
	for _, fam := range ipFamilies {
		if slices.ContainsFunc(routes, func(r schema.RouteRule) bool {
			return isDefaultRoute(r.Destination) && isIPv6(r.Destination) == fam.v6
		}) {
			lines = append(lines, fam.iproute+" route del default dev eth0 2>/dev/null || true")
		}
	}
	return lines
}

// staticRouteLine renders r as FRR's static route command for its family.
func staticRouteLine(r schema.RouteRule) string {
	return fmt.Sprintf("%s route %s %s", familyOf(r.Destination).frr, r.Destination, r.Via)
}

// routingConf renders r's part of frr.conf: the shared route-map and prefix
// lists, then each protocol's sections and the VRRP instances.
func routingConf(r *schema.RoutingConfig) []string {
	var lines []string
	if redistributesConnected(r) {
		lines = append(lines,
			"route-map "+connectedRouteMap+" deny 10",
			" match interface eth0",
			"route-map "+connectedRouteMap+" permit 20",
			"!",
		)
	}
	if r.BGP != nil {
		lines = append(lines, bgpPrefixLists(r.BGP)...)
	}
	if r.OSPF != nil {
		lines = append(lines, ospfConf(r.OSPF, r.RouterID)...)
	}
	if r.OSPF6 != nil {
		lines = append(lines, ospf6Conf(r.OSPF6, r.RouterID)...)
	}
	if r.RIP != nil {
		lines = append(lines, ripConf(r.RIP)...)
	}
	if r.RIPng != nil {
		lines = append(lines, ripngConf(r.RIPng)...)
	}
	if r.ISIS != nil {
		lines = append(lines, isisConf(r.ISIS)...)
	}
	if r.BGP != nil {
		lines = append(lines, bgpConf(r.BGP, r.RouterID)...)
	}
	for _, v := range r.VRRP {
		lines = append(lines, vrrpConf(v)...)
	}
	return lines
}

// redistributesConnected reports whether any protocol of r redistributes
// the node's connected subnets.
func redistributesConnected(r *schema.RoutingConfig) bool {
	var lists [][]schema.RouteSource
	if r.OSPF != nil {
		lists = append(lists, r.OSPF.Redistribute)
	}
	if r.OSPF6 != nil {
		lists = append(lists, r.OSPF6.Redistribute)
	}
	if r.BGP != nil {
		lists = append(lists, r.BGP.Redistribute)
	}
	if r.RIP != nil {
		lists = append(lists, r.RIP.Redistribute)
	}
	if r.RIPng != nil {
		lists = append(lists, r.RIPng.Redistribute)
	}
	if r.ISIS != nil {
		lists = append(lists, r.ISIS.Redistribute)
	}
	return slices.ContainsFunc(lists, func(sources []schema.RouteSource) bool {
		return slices.Contains(sources, schema.RouteSourceConnected)
	})
}

// redistributeLine renders one redistribution; connected routes always go
// through connectedRouteMap.
func redistributeLine(indent string, s schema.RouteSource) string {
	if s == schema.RouteSourceConnected {
		return fmt.Sprintf("%sredistribute connected route-map %s", indent, connectedRouteMap)
	}
	return fmt.Sprintf("%sredistribute %s", indent, s)
}

// redistributeLines renders a whole redistribution list under a router.
func redistributeLines(sources []schema.RouteSource) []string {
	lines := make([]string, len(sources))
	for i, s := range sources {
		lines[i] = redistributeLine(" ", s)
	}
	return lines
}

// ospfConf renders OSPFv2's interface sections and its router section.
func ospfConf(o *schema.OSPFConfig, routerID string) []string {
	var lines []string
	for _, ifc := range o.Interfaces {
		lines = append(lines, "interface "+ifc.Iface, " ip ospf area "+ifc.Area)
		if ifc.Network == schema.NetworkPointToPoint {
			lines = append(lines, " ip ospf network point-to-point")
		}
		if ifc.Cost > 0 {
			lines = append(lines, " ip ospf cost "+strconv.Itoa(ifc.Cost))
		}
		if ifc.Passive {
			lines = append(lines, " ip ospf passive")
		}
		if o.Auth != nil {
			lines = append(lines,
				" ip ospf authentication message-digest",
				fmt.Sprintf(" ip ospf message-digest-key %d md5 %s", o.Auth.KeyID, o.Auth.Key),
			)
		}
		lines = append(lines, "!")
	}
	lines = append(lines, "router ospf")
	if routerID != "" {
		lines = append(lines, " ospf router-id "+routerID)
	}
	lines = append(lines, " log-adjacency-changes")
	lines = append(lines, redistributeLines(o.Redistribute)...)
	return append(lines, "!")
}

// ospf6Conf renders OSPFv3's interface sections and its router section.
func ospf6Conf(o *schema.OSPF6Config, routerID string) []string {
	var lines []string
	for _, ifc := range o.Interfaces {
		lines = append(lines, "interface "+ifc.Iface, " ipv6 ospf6 area "+ifc.Area)
		if ifc.Network == schema.NetworkPointToPoint {
			lines = append(lines, " ipv6 ospf6 network point-to-point")
		}
		if ifc.Cost > 0 {
			lines = append(lines, " ipv6 ospf6 cost "+strconv.Itoa(ifc.Cost))
		}
		if ifc.Passive {
			lines = append(lines, " ipv6 ospf6 passive")
		}
		if o.Auth != nil {
			lines = append(lines, fmt.Sprintf(" ipv6 ospf6 authentication key-id %d hash-algo %s key %s", o.Auth.KeyID, o.Auth.Algorithm, o.Auth.Key))
		}
		lines = append(lines, "!")
	}
	lines = append(lines, "router ospf6")
	if routerID != "" {
		lines = append(lines, " ospf6 router-id "+routerID)
	}
	lines = append(lines, " log-adjacency-changes")
	lines = append(lines, redistributeLines(o.Redistribute)...)
	return append(lines, "!")
}

// ripConf renders RIPv2's interface authentication and its router section.
func ripConf(r *schema.RIPConfig) []string {
	var lines []string
	if r.Auth != nil {
		for _, ifc := range r.Interfaces {
			lines = append(lines,
				"interface "+ifc.Iface,
				" ip rip authentication mode "+string(r.Auth.Mode),
				" ip rip authentication string "+r.Auth.Key,
				"!",
			)
		}
	}
	lines = append(lines, "router rip", " version 2")
	for _, ifc := range r.Interfaces {
		lines = append(lines, " network "+ifc.Iface)
	}
	for _, ifc := range r.Interfaces {
		if ifc.Passive {
			lines = append(lines, " passive-interface "+ifc.Iface)
		}
	}
	lines = append(lines, redistributeLines(r.Redistribute)...)
	return append(lines, "!")
}

// ripngConf renders RIPng's router section.
func ripngConf(r *schema.RIPngConfig) []string {
	lines := []string{"router ripng"}
	for _, ifc := range r.Interfaces {
		lines = append(lines, " network "+ifc.Iface)
	}
	lines = append(lines, redistributeLines(r.Redistribute)...)
	return append(lines, "!")
}

// isisConf renders IS-IS's interface sections and its router section. Every
// interface runs both families, and wide metrics are always on.
func isisConf(i *schema.ISISConfig) []string {
	var lines []string
	for _, ifc := range i.Interfaces {
		lines = append(lines,
			"interface "+ifc.Iface,
			" ip router isis "+isisArea,
			" ipv6 router isis "+isisArea,
		)
		if ifc.Network == schema.NetworkPointToPoint {
			lines = append(lines, " isis network point-to-point")
		}
		if ifc.Metric > 0 {
			lines = append(lines, " isis metric "+strconv.Itoa(ifc.Metric))
		}
		if ifc.Passive {
			lines = append(lines, " isis passive")
		}
		if i.Auth != nil {
			lines = append(lines, fmt.Sprintf(" isis password %s %s", isisPasswordMode(i.Auth.Mode), i.Auth.Key))
		}
		lines = append(lines, "!")
	}
	lines = append(lines,
		"router isis "+isisArea,
		" net "+i.NET,
		" is-type "+isisType(i.Level),
		" metric-style wide",
		" log-adjacency-changes",
	)
	if i.Auth != nil {
		mode := isisPasswordMode(i.Auth.Mode)
		lines = append(lines,
			fmt.Sprintf(" area-password %s %s", mode, i.Auth.Key),
			fmt.Sprintf(" domain-password %s %s", mode, i.Auth.Key),
		)
	}
	// Each redistributed source enters every family it carries.
	for _, s := range i.Redistribute {
		for _, fam := range ipFamilies {
			if !s.Carries(fam.v6) {
				continue
			}
			line := fmt.Sprintf(" redistribute %s %s %s", fam.afi, s, isisRedistributeLevel(i.Level))
			if s == schema.RouteSourceConnected {
				line += " route-map " + connectedRouteMap
			}
			lines = append(lines, line)
		}
	}
	return append(lines, "!")
}

// isisPasswordMode is FRR's keyword for a password mode.
func isisPasswordMode(m schema.PasswordAuthMode) string {
	if m == schema.PasswordText {
		return "clear"
	}
	return "md5"
}

// isisType is FRR's is-type keyword for a level; level-1-2 when unset.
func isisType(l schema.ISISLevel) string {
	switch l {
	case schema.ISISLevel1:
		return "level-1"
	case schema.ISISLevel2:
		return "level-2-only"
	default:
		return "level-1-2"
	}
}

// isisRedistributeLevel is the level redistributed routes enter: level-1 for
// a level-1 router, level-2 otherwise.
func isisRedistributeLevel(l schema.ISISLevel) string {
	if l == schema.ISISLevel1 {
		return "level-1"
	}
	return "level-2"
}

// vrrpConf renders the instance on its parent interface; the version line
// comes first because it creates the virtual router.
func vrrpConf(v schema.VRRPInstance) []string {
	version := v.Version
	if version == 0 {
		version = schema.VRRPDefaultVersion
	}
	prefix := fmt.Sprintf(" vrrp %d", v.VRID)
	lines := []string{"interface " + v.Iface, fmt.Sprintf("%s version %d", prefix, version)}
	if v.Priority > 0 {
		lines = append(lines, fmt.Sprintf("%s priority %d", prefix, v.Priority))
	}
	if !v.Preempt {
		lines = append(lines, " no"+prefix+" preempt")
	}
	for _, vip := range v.VirtualIPs {
		addr, _, _ := strings.Cut(vip, "/")
		lines = append(lines, fmt.Sprintf("%s %s %s", prefix, familyOf(vip).frr, addr))
	}
	return append(lines, "!")
}

// vrrpMacvlan is the macvlan carrying one family of a VRRP instance: on the
// parent interface, with the virtual MAC (RFC 5798 section 7.3) and that
// family's virtual addresses.
type vrrpMacvlan struct {
	parent, name, mac string
	addrs             []string
}

// vrrpMacvlans lists v's macvlans, one per family it has addresses of.
func vrrpMacvlans(v schema.VRRPInstance) []vrrpMacvlan {
	v4 := vrrpMacvlan{v.Iface, fmt.Sprintf("vrrp4-%d", v.VRID), fmt.Sprintf("00:00:5e:00:01:%02x", v.VRID), nil}
	v6 := vrrpMacvlan{v.Iface, fmt.Sprintf("vrrp6-%d", v.VRID), fmt.Sprintf("00:00:5e:00:02:%02x", v.VRID), nil}
	for _, vip := range v.VirtualIPs {
		if isIPv6(vip) {
			v6.addrs = append(v6.addrs, vip)
		} else {
			v4.addrs = append(v4.addrs, vip)
		}
	}
	var out []vrrpMacvlan
	for _, m := range []vrrpMacvlan{v4, v6} {
		if len(m.addrs) > 0 {
			out = append(out, m)
		}
	}
	return out
}

// prefixListName names neighbor i's inbound ("IN") or outbound ("OUT")
// prefix list, stable across deploys.
func prefixListName(i int, direction string) string {
	return fmt.Sprintf("HERACLES-N%d-%s", i+1, direction)
}

// bgpPrefixLists renders every neighbor's exact-match prefix lists, in the
// neighbor's own address family.
func bgpPrefixLists(b *schema.BGPConfig) []string {
	var lines []string
	for i, n := range b.Neighbors {
		keyword := familyOf(n.Address).frr + " prefix-list"
		for _, list := range []struct {
			direction string
			prefixes  []string
		}{{"IN", n.PrefixesIn}, {"OUT", n.PrefixesOut}} {
			for seq, p := range list.prefixes {
				lines = append(lines, fmt.Sprintf("%s %s seq %d permit %s", keyword, prefixListName(i, list.direction), (seq+1)*5, p))
			}
		}
	}
	if len(lines) > 0 {
		lines = append(lines, "!")
	}
	return lines
}

// bgpConf renders the BGP router section. Neighbors are activated only in
// their own family, and eBGP exchanges routes without an explicit policy.
func bgpConf(b *schema.BGPConfig, routerID string) []string {
	lines := []string{fmt.Sprintf("router bgp %d", b.ASN)}
	if routerID != "" {
		lines = append(lines, " bgp router-id "+routerID)
	}
	lines = append(lines,
		" bgp log-neighbor-changes",
		" no bgp ebgp-requires-policy",
		" no bgp default ipv4-unicast",
	)
	for _, n := range b.Neighbors {
		lines = append(lines, fmt.Sprintf(" neighbor %s remote-as %d", n.Address, n.RemoteASN))
		if n.Password != "" {
			lines = append(lines, fmt.Sprintf(" neighbor %s password %s", n.Address, n.Password))
		}
	}
	for _, fam := range ipFamilies {
		lines = append(lines, bgpAddressFamily(b, fam)...)
	}
	return append(lines, "!")
}

// bgpAddressFamily renders fam's address-family block, or nothing when no
// neighbor or originated network belongs to fam.
func bgpAddressFamily(b *schema.BGPConfig, fam ipFamily) []string {
	var body []string
	for _, network := range b.Networks {
		if isIPv6(network) == fam.v6 {
			body = append(body, "  network "+network)
		}
	}
	for i, n := range b.Neighbors {
		if isIPv6(n.Address) != fam.v6 {
			continue
		}
		body = append(body, fmt.Sprintf("  neighbor %s activate", n.Address))
		if len(n.PrefixesIn) > 0 {
			body = append(body, fmt.Sprintf("  neighbor %s prefix-list %s in", n.Address, prefixListName(i, "IN")))
		}
		if len(n.PrefixesOut) > 0 {
			body = append(body, fmt.Sprintf("  neighbor %s prefix-list %s out", n.Address, prefixListName(i, "OUT")))
		}
		if n.MaxPrefix > 0 {
			body = append(body, fmt.Sprintf("  neighbor %s maximum-prefix %d", n.Address, n.MaxPrefix))
		}
	}
	if len(body) == 0 {
		return nil
	}
	for _, s := range b.Redistribute {
		if s.Carries(fam.v6) {
			body = append(body, redistributeLine("  ", s))
		}
	}
	lines := append([]string{" address-family " + fam.afi + " unicast"}, body...)
	return append(lines, " exit-address-family")
}
