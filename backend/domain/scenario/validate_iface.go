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
// and with unique names, the bridges of its radios, and its gateway, inside one
// interface's subnet.
func (rn rawNode) validateInterfaces(node *schema.Node) error {
	names := map[string]bool{}
	for i, ri := range rn.Interfaces {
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
	if err := validateBridges(node); err != nil {
		return err
	}
	if rn.Gateway == "" {
		return nil
	}
	if err := checkIPv4(rn.Gateway); err != nil {
		return fmt.Errorf("gateway: %w", err)
	}
	if !slices.ContainsFunc(node.Interfaces, func(i schema.Interface) bool { return schema.InSubnet(i.Address, rn.Gateway) }) {
		return fmt.Errorf("gateway %q is outside the subnet of every interface of node %q", rn.Gateway, rn.Name)
	}
	node.Gateway = rn.Gateway
	return nil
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
	if runtime == schema.RuntimeNetwork && strings.HasPrefix(ri.Name, vrrpMacvlanPrefix) {
		return schema.Interface{}, fmt.Errorf("interface %q: names starting with %s are reserved for the VRRP interfaces of a network node", ri.Name, vrrpMacvlanPrefix)
	}
	// The qemu-runner names interface i's bridge vmbr<i> and its tap vmtap<i>
	if runtime == schema.RuntimeVM && vmLauncherLink.MatchString(ri.Name) {
		return schema.Interface{}, fmt.Errorf("interface %q: names vmbr<N> and vmtap<N> are reserved for the vm launcher's bridges and taps", ri.Name)
	}
	// The netlink adapter names a conditioned link's tap with this prefix,
	// inside the same node's namespace.
	if strings.HasPrefix(ri.Name, schema.TapPrefix) {
		return schema.Interface{}, fmt.Errorf("interface %q: names starting with %s are reserved for the taps of captured links", ri.Name, schema.TapPrefix)
	}
	if ri.Address != "" {
		if _, err := parseIPv4Prefix(ri.Address); err != nil {
			return schema.Interface{}, fmt.Errorf("interface %q: address: %w", ri.Name, err)
		}
	}
	if ri.MAC != "" {
		if err := validateUnicastMAC(ri.MAC); err != nil {
			return schema.Interface{}, fmt.Errorf("interface %q: %w", ri.Name, err)
		}
	}
	if ri.CAN && (ri.Address != "" || ri.MAC != "" || ri.Radio != nil) {
		return schema.Interface{}, fmt.Errorf("interface %q: a CAN interface has no address, mac or radio", ri.Name)
	}
	// A vcan lands in the container's namespace, which a guest cannot see and
	// a hardware envelope runs nothing in
	if ri.CAN && !runtime.RunsInContainer() {
		return schema.Interface{}, fmt.Errorf("interface %q: a %s node cannot use a CAN interface", ri.Name, runtime)
	}
	iface := schema.Interface{Name: ri.Name, Address: ri.Address, MAC: ri.MAC, CAN: ri.CAN}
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
