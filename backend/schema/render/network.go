package render

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"heracles/backend/schema"
)

// NetworkScript renders the /bin/sh entrypoint of a network node from c: one
// section per configured behavior, in dependency order, then a sleep that
// keeps the container alive.
func NetworkScript(c *schema.NetworkDeviceConfig) string {
	sections := []string{"set -e"}
	for _, block := range [][]string{
		bridgeBlock(c),
		mirrorBlock(c),
		natBlock(c),
		vlanSubInterfaceBlock(c),
		vrrpInterfaceBlock(c),
		frrBlock(c),
		firewallBlock(c),
		rateLimitBlock(c),
		vpnBlock(c),
		c.CustomLines,
	} {
		if len(block) > 0 {
			sections = append(sections, strings.Join(block, "\n"))
		}
	}
	sections = append(sections, "exec sleep infinity")
	return strings.Join(sections, "\n\n") + "\n"
}

// bridgeBlock makes a bridging node a switch: it creates br0 and enslaves
// every data interface into it as the interface appears. Nil when c routes.
func bridgeBlock(c *schema.NetworkDeviceConfig) []string {
	if !c.Bridges() {
		return nil
	}
	return append(bridgeSetup(c), bridgePortLoop(c)...)
}

// bridgeSetup creates br0 with STP and VLAN filtering as c asks.
func bridgeSetup(c *schema.NetworkDeviceConfig) []string {
	lines := []string{"ip link add br0 type bridge", "ip link set br0 up"}
	if c.STP {
		lines = append(lines, "ip link set br0 type bridge stp_state 1")
	}
	if len(c.Vlans) > 0 {
		lines = append(lines, "ip link set br0 type bridge vlan_filtering 1")
	}
	return lines
}

// bridgePortLoop renders the background loop that enslaves each data
// interface into br0 and tags its VLANs, once per interface instance: seen
// holds the "name:instance" pairs already done (ifaceInstance), so an
// operator's later change to a port stays and a recreated one is configured
// again.
func bridgePortLoop(c *schema.NetworkDeviceConfig) []string {
	// Skip eth0, Docker's management interface, and interfaces already done.
	loop := []string{
		"(seen=; while :; do",
		"  for n in $(ls /sys/class/net); do",
		`    case "$n" in lo|eth0|br0) continue ;; esac`,
		`    i=$(` + ifaceInstance(`"$n"`) + `) || continue`,
		`    case " $seen " in *" $n:$i "*) continue ;; esac`,
	}
	// Every step is chained so a failure leaves the port unrecorded, to be
	// retried on the next tick, instead of ending the loop under `set -e`.
	enslave := `ip link set "$n" master br0 && ip link set "$n" up`
	record := `seen="$seen $n:$i"`
	if len(c.Vlans) == 0 {
		loop = append(loop, fmt.Sprintf(`    %s && %s || true`, enslave, record))
	} else {
		loop = append(loop, fmt.Sprintf(`    %s && case "$n" in`, enslave))
		for _, v := range c.Vlans {
			loop = append(loop, fmt.Sprintf("      %s) %s ;;", shQuote(v.Iface), strings.Join(vlanPortCommands(v), " && ")))
		}
		loop = append(loop, fmt.Sprintf("    esac && %s || true", record))
	}
	return append(loop, "  done", "  sleep 1", "done) &")
}

// vlanPortCommands renders the commands tagging port "$n" per v: an access
// port gets its VLAN as untagged PVID and leaves the default vid 1, a trunk
// port gets every VLAN tagged.
func vlanPortCommands(v schema.VlanRule) []string {
	if v.Mode == schema.VlanModeAccess && len(v.VlanIDs) > 0 {
		id := v.VlanIDs[0]
		cmds := []string{fmt.Sprintf(`bridge vlan add dev "$n" vid %d pvid untagged 2>/dev/null`, id)}
		if id != 1 {
			cmds = append(cmds, `bridge vlan del dev "$n" vid 1 2>/dev/null`)
		}
		return cmds
	}
	cmds := make([]string, len(v.VlanIDs))
	for i, id := range v.VlanIDs {
		cmds[i] = fmt.Sprintf(`bridge vlan add dev "$n" vid %d 2>/dev/null`, id)
	}
	return cmds
}

// natBlock renders the NAT rules: masquerade out NAT and, per DnatRule, a
// port forward for traffic addressed to the node plus the masquerade that
// brings hairpinned replies back through it.
func natBlock(c *schema.NetworkDeviceConfig) []string {
	var lines []string
	if c.NAT != "" {
		lines = append(lines, fmt.Sprintf("iptables -t nat -A POSTROUTING -o %s -j MASQUERADE", shQuote(c.NAT)))
	}
	for _, d := range c.Dnat {
		lines = append(lines,
			fmt.Sprintf("iptables -t nat -A PREROUTING -m addrtype --dst-type LOCAL -p tcp --dport %d -j DNAT --to-destination %s:%d",
				d.Port, shQuote(d.DestIP), d.DestPort),
			fmt.Sprintf("iptables -t nat -A POSTROUTING -p tcp --dport %d -d %s -j MASQUERADE",
				d.DestPort, shQuote(d.DestIP)),
		)
	}
	return lines
}

// vlanSubInterfaceBlock creates, on a routing node, one addressed 802.1Q
// sub-interface (e.g. eth1.10) per trunk VlanAddress, as soon as its trunk
// interface exists and again whenever the kernel deletes it with its parent.
func vlanSubInterfaceBlock(c *schema.NetworkDeviceConfig) []string {
	if c.Bridges() {
		return nil
	}
	var body []string
	for _, v := range c.Vlans {
		if v.Mode != schema.VlanModeTrunk {
			continue
		}
		parent := shQuote(v.Iface)
		for _, a := range v.Addresses {
			name := fmt.Sprintf("%s.%d", v.Iface, a.VlanID)
			body = append(body, createWhenParentExists(name, v.Iface, []string{
				fmt.Sprintf("ip link set %s up", parent),
				fmt.Sprintf("ip link add link %s name %s type vlan id %d", parent, shQuote(name), a.VlanID),
				fmt.Sprintf("ip addr add %s dev %s", shQuote(a.Address), shQuote(name)),
				fmt.Sprintf("ip link set %s up", shQuote(name)),
			})...)
		}
	}
	return pollLoop(body)
}

// vrrpInterfaceBlock creates the macvlans vrrpd answers on, one per VRRP
// instance and family, each with a random IPv6 link-local address.
func vrrpInterfaceBlock(c *schema.NetworkDeviceConfig) []string {
	if c.Routing == nil {
		return nil
	}
	var body []string
	for _, v := range c.Routing.VRRP {
		for _, m := range vrrpMacvlans(v) {
			name := shQuote(m.name)
			steps := []string{
				fmt.Sprintf("ip link add link %s name %s type macvlan mode bridge", shQuote(m.parent), name),
				fmt.Sprintf("ip link set dev %s addrgenmode random", name),
				fmt.Sprintf("ip link set dev %s address %s", name, m.mac),
			}
			for _, a := range m.addrs {
				steps = append(steps, fmt.Sprintf("ip addr add %s dev %s", shQuote(a), name))
			}
			steps = append(steps, fmt.Sprintf("ip link set dev %s up", name))
			body = append(body, createWhenParentExists(m.name, m.parent, steps)...)
		}
	}
	return pollLoop(body)
}

// firewallBlock renders the FORWARD chain of both families: default DROP,
// return traffic of accepted connections, each ForwardAllow rule, then the
// drop log. Nil unless c sets Firewall, ForwardAllow or LogDrops.
func firewallBlock(c *schema.NetworkDeviceConfig) []string {
	if !c.Firewall && len(c.ForwardAllow) == 0 && !c.LogDrops {
		return nil
	}
	var lines []string
	for _, fam := range ipFamilies {
		lines = append(lines,
			fam.iptables+" -P FORWARD DROP",
			fam.iptables+" -A FORWARD -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT",
		)
	}
	for _, f := range c.ForwardAllow {
		// A rule naming an address is of that address's family, one naming none of both.
		addr := cmp.Or(f.SrcIP, f.DstIP)
		for _, fam := range ipFamilies {
			if addr == "" || isIPv6(addr) == fam.v6 {
				lines = append(lines, forwardAllowLine(fam, f))
			}
		}
	}
	if c.LogDrops {
		for _, fam := range ipFamilies {
			lines = append(lines, fam.iptables+` -A FORWARD -j LOG --log-prefix "heracles-fw-drop: "`)
		}
	}
	return lines
}

// forwardAllowLine renders f as one ACCEPT rule of fam. The flag order is
// fixed so the frontend's script import can parse it back.
func forwardAllowLine(fam ipFamily, f schema.ForwardAllowRule) string {
	parts := []string{fam.iptables, "-A", "FORWARD", "-i", shQuote(f.InIface), "-o", shQuote(f.OutIface)}
	if f.Protocol == schema.ForwardProtocolICMP {
		parts = append(parts, "-p", shQuote(fam.icmp))
	} else if f.Protocol != "" {
		parts = append(parts, "-p", shQuote(string(f.Protocol)))
	}
	if f.SrcIP != "" {
		parts = append(parts, "-s", shQuote(f.SrcIP))
	}
	if f.DstIP != "" {
		parts = append(parts, "-d", shQuote(f.DstIP))
	}
	if f.DstPort != 0 {
		parts = append(parts, "--dport", strconv.Itoa(f.DstPort))
	}
	if f.SrcMAC != "" {
		parts = append(parts, "-m", "mac", "--mac-source", shQuote(f.SrcMAC))
	}
	return strings.Join(append(parts, "-j", "ACCEPT"), " ")
}

// vpnBlock writes wg0's WireGuard configuration through a quoted heredoc and
// brings the tunnel up. Nil without a VPN.
func vpnBlock(c *schema.NetworkDeviceConfig) []string {
	if c.VPN == nil {
		return nil
	}
	v := c.VPN
	lines := []string{
		"mkdir -p /etc/wireguard",
		"cat > /etc/wireguard/wg0.conf <<'EOF'",
		"[Interface]",
		"PrivateKey = " + v.PrivateKey,
		"Address = " + v.Address,
		fmt.Sprintf("ListenPort = %d", v.ListenPort),
	}
	for _, p := range v.Peers {
		lines = append(lines, "", "[Peer]", "PublicKey = "+p.PublicKey, "AllowedIPs = "+p.AllowedIPs)
		if p.Endpoint != "" {
			lines = append(lines, "Endpoint = "+p.Endpoint)
		}
		if p.PersistentKeepalive != 0 {
			lines = append(lines, fmt.Sprintf("PersistentKeepalive = %d", p.PersistentKeepalive))
		}
	}
	return append(lines, "EOF", "wg-quick up wg0")
}
