package scenario

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"

	"heracles/backend/adapters/netlink"
	"heracles/backend/schema"
)

// validateInterfaces checks the node's network interfaces, each on its own
// and with unique names, and its default gateway: inside one interface's
// subnet, and never on a proxy, which reaches its upstream through its
// management interface.
func (rn rawNode) validateInterfaces(node *schema.Node) error {
	names := map[string]bool{}
	for i, ri := range items(rn.Interfaces) {
		iface, err := ri.validate(node.Runtime)
		if err != nil {
			return fmt.Errorf("interface %d: %w", i, err)
		}
		if names[iface.Name] {
			return fmt.Errorf("interface %d: duplicate interface name %q on node %q", i, iface.Name, rn.Name)
		}
		names[iface.Name] = true
		node.Interfaces = append(node.Interfaces, iface)
	}
	if rn.Gateway == "" {
		return nil
	}
	if node.Runtime == schema.RuntimeProxy {
		return fmt.Errorf("node %q: a proxy reaches its upstream through its management interface, so it takes no gateway", rn.Name)
	}
	gw := net.ParseIP(rn.Gateway)
	if gw == nil {
		return fmt.Errorf("invalid gateway %q: want a bare IP address", rn.Gateway)
	}
	if !slices.ContainsFunc(node.Interfaces, func(i schema.Interface) bool { return subnetContains(i.Address, gw) }) {
		return fmt.Errorf("gateway %q is outside the subnet of every interface of node %q", rn.Gateway, rn.Name)
	}
	node.Gateway = rn.Gateway
	return nil
}

// subnetContains reports whether the validated CIDR address holds ip; false
// for an interface without an address.
func subnetContains(address string, ip net.IP) bool {
	if address == "" {
		return false
	}
	_, subnet, err := net.ParseCIDR(address)
	return err == nil && subnet.Contains(ip)
}

// vmLauncherLink matches the names the qemu-runner gives its own bridges and
// taps inside a vm node's container.
var vmLauncherLink = regexp.MustCompile(`^(vmbr|vmtap)[0-9]+$`)

// validate checks one interface of a node of the given runtime and returns it.
func (ri rawInterface) validate(runtime schema.Runtime) (schema.Interface, error) {
	if ri.Name == "" {
		return schema.Interface{}, errors.New("name is required")
	}
	if err := netlink.ValidateIfaceName(ri.Name); err != nil {
		return schema.Interface{}, fmt.Errorf("name: %w", err)
	}
	// A network node's VRRP macvlans take these names (see
	// schema.VRRPInstance); an interface named alike would collide.
	if runtime == schema.RuntimeNetwork && slices.ContainsFunc(vrrpMacvlanPrefixes, func(p string) bool { return strings.HasPrefix(ri.Name, p) }) {
		return schema.Interface{}, fmt.Errorf("interface %q: names starting with %s are reserved for the VRRP interfaces of a network node", ri.Name, strings.Join(vrrpMacvlanPrefixes, " or "))
	}
	// The qemu-runner names interface i's bridge vmbr<i> and its tap vmtap<i>
	if runtime == schema.RuntimeVM && vmLauncherLink.MatchString(ri.Name) {
		return schema.Interface{}, fmt.Errorf("interface %q: names vmbr<N> and vmtap<N> are reserved for the vm launcher's bridges and taps", ri.Name)
	}
	// The netlink adapter names a conditioned link's tap with this prefix,
	// inside the same node's namespace.
	if strings.HasPrefix(ri.Name, netlink.TapPrefix) {
		return schema.Interface{}, fmt.Errorf("interface %q: names starting with %s are reserved for the taps of conditioned links", ri.Name, netlink.TapPrefix)
	}
	if ri.Address != "" {
		if _, _, err := net.ParseCIDR(ri.Address); err != nil {
			return schema.Interface{}, fmt.Errorf("interface %q: invalid address %q: %w", ri.Name, ri.Address, err)
		}
	}
	if ri.MAC != "" {
		if err := validateUnicastMAC(ri.MAC); err != nil {
			return schema.Interface{}, fmt.Errorf("interface %q: %w", ri.Name, err)
		}
	}
	iface := schema.Interface{Name: ri.Name, Address: ri.Address, MAC: ri.MAC}
	if ri.Radio == nil {
		return iface, nil
	}
	if runtime == schema.RuntimeVM {
		return schema.Interface{}, fmt.Errorf("interface %q: a vm guest cannot reach the simulated wifi medium, so it has no radio", ri.Name)
	}
	radio, err := ri.Radio.validate()
	if err != nil {
		return schema.Interface{}, fmt.Errorf("interface %q radio: %w", ri.Name, err)
	}
	iface.Radio = &radio
	return iface, nil
}

// mac48Pattern is a MAC-48 in colon-hex notation, the one form iptables'
// --mac-source and hostapd's MAC list files read.
var mac48Pattern = regexp.MustCompile(`^([0-9a-fA-F]{2}:){5}[0-9a-fA-F]{2}$`)

// validateUnicastMAC checks mac is a MAC-48 an interface can carry: colon-hex,
// and not a multicast address.
func validateUnicastMAC(mac string) error {
	if !mac48Pattern.MatchString(mac) {
		return fmt.Errorf("invalid mac %q: want a MAC-48 in colon-hex notation (aa:bb:cc:dd:ee:ff)", mac)
	}
	if hw, _ := net.ParseMAC(mac); hw[0]&1 == 1 {
		return fmt.Errorf("mac %q is a multicast address; an interface needs a unicast one", mac)
	}
	return nil
}
