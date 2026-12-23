package deployment

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"path"
	"path/filepath"
	"strings"

	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// vmDiskDir is where a vm node's disk image is mounted.
const vmDiskDir = "/vm"

// vmUSBDir is where a vm node's USB image is mounted, apart from its disk.
const vmUSBDir = "/vm/usb"

// vmInitrdDir is where a kernel boot's initrd is mounted, apart from the
// kernel, so the two may share a base name.
const vmInitrdDir = "/vm/initrd"

// VMFilesPrefix marks a vm disk, USB image or initrd kept under the
// scenario's src/files/ rather than in the shared vm library.
const VMFilesPrefix = "files/"

// diskHostPath resolves a vm disk, USB image or initrd name to its host path, under the
// scenario's source for a files/ name and under the vm library otherwise,
// rejecting a symlink that leads out of that root.
func diskHostPath(disk string, layout Layout) (string, error) {
	root := layout.VMDir
	if strings.HasPrefix(disk, VMFilesPrefix) {
		root = layout.SrcDir
	}
	path := filepath.Join(root, disk)
	if err := requireContainedAfterSymlinks(filepath.Clean(root), filepath.Clean(path), "vm disk "+disk); err != nil {
		return "", err
	}
	return path, nil
}

// KVMDevice is the KVM device every vm container maps; the diagnostics
// check the host for it.
const KVMDevice = "/dev/kvm"

// TunDevice is the tun device every vm container maps, for QEMU's tap.
const TunDevice = "/dev/net/tun"

// vmDevices and vmCaps are what QEMU in a container needs: KVM and tun, a
// bridge (NET_ADMIN), dnsmasq's DHCP socket (NET_RAW, NET_BIND_SERVICE), and
// dropping to an unprivileged user (SETUID, SETGID, CHOWN).
var (
	vmDevices = []string{KVMDevice + ":" + KVMDevice, TunDevice + ":" + TunDevice}
	vmCaps    = []string{"NET_ADMIN", "NET_RAW", "NET_BIND_SERVICE", "SETUID", "SETGID", "CHOWN"}
)

// networkCaps let a network node bridge, route and filter.
var networkCaps = []string{"NET_ADMIN", "NET_RAW"}

// networkSysctls turn forwarding on in a network node's namespace, and set
// the ARP and reverse-path knobs a VRRP virtual address needs to resolve to
// its virtual MAC.
var networkSysctls = map[string]string{
	"net.ipv4.ip_forward":              "1",
	"net.ipv6.conf.all.forwarding":     "1",
	"net.ipv4.conf.all.arp_ignore":     "1",
	"net.ipv4.conf.all.arp_filter":     "0",
	"net.ipv4.conf.default.arp_filter": "0",
	"net.ipv4.conf.all.rp_filter":      "2",
	"net.ipv4.conf.default.rp_filter":  "2",
}

// endpointSysctls pin forwarding off in every other node's namespace, so a
// node with two links never routes between them.
var endpointSysctls = map[string]string{
	"net.ipv4.ip_forward":              "0",
	"net.ipv6.conf.all.forwarding":     "0",
	"net.ipv6.conf.default.forwarding": "0",
}

// vmReadyArgv is qemu-runner's readiness probe, run inside a vm container.
var vmReadyArgv = []string{"python", "-m", "qemu_runner.ready", specMount}

// The readiness probe's exit codes; any other is a permanent error.
const (
	readyExit    = 0
	notReadyExit = 1
)

// consoleProbeArgv prints the guest console's socket path once it is
// served. It succeeds only in a qemu-runner container, which is how a vm
// node's container is told apart.
var consoleProbeArgv = []string{"python", "-m", "qemu_runner.console"}

// vmSpec is the JSON spec qemu-runner reads (its spec.py): the disk's mount
// path, the machine with its launch traits all explicit, and the guest's
// interfaces with their DHCP reservations.
type vmSpec struct {
	Name       string        `json:"name"`
	Disk       string        `json:"disk"`
	CPU        int           `json:"cpu"`
	MemoryMiB  int           `json:"memory_mib"`
	Firmware   string        `json:"firmware"`
	NIC        string        `json:"nic"`
	Boot       string        `json:"boot"`
	DiskBus    string        `json:"disk_bus"`
	Display    string        `json:"display"`
	Accel      string        `json:"accel"`
	Arch       string        `json:"arch"`
	CPUModel   string        `json:"cpu_model"`
	Ready      vmReady       `json:"ready"`
	Interfaces []vmInterface `json:"interfaces"`
	// KernelArgs is a kernel boot's command line; empty passes none.
	KernelArgs string `json:"kernel_args,omitempty"`
	// Initrd is the mount path of a kernel boot's initrd; empty passes none.
	Initrd string `json:"initrd,omitempty"`
	// USBImage is the USB image's mount path; empty attaches none.
	USBImage string `json:"usb_image,omitempty"`
	// DNS is the resolver handed to the guest by DHCP; empty for none.
	DNS string `json:"dns,omitempty"`
}

// vmReady is the readiness probe: a TCP port, or 0 for the DHCP lease.
type vmReady struct {
	Port int `json:"port"`
}

// vmInterface is one guest interface: its address and MAC, the address the
// launcher's dnsmasq binds, and the gateway when it lies in this subnet.
type vmInterface struct {
	Iface       string `json:"iface"`
	Address     string `json:"address"`
	MAC         string `json:"mac"`
	HostAddress string `json:"host_address"`
	Gateway     string `json:"gateway,omitempty"`
}

// compileVMSpec compiles a validated vm node into qemu-runner's JSON spec,
// with its addressed wired interfaces, cabled or not, and its gateway and
// resolver for the guest's DHCP.
func compileVMSpec(node schema.Node, nodes []schema.Node, links []schema.Link) ([]byte, error) {
	if node.VM == nil {
		return nil, fmt.Errorf("node %q: runtime vm requires a vm block", node.Name)
	}
	var dns string
	if node.Resolver != "" {
		addr, _, err := scenario.TargetAddress(node.Resolver, nodes)
		if err != nil {
			return nil, fmt.Errorf("node %q: resolver: %w", node.Name, err)
		}
		dns = addr
	}
	interfaces, err := vmInterfaces(node, nodes, links, dns)
	if err != nil {
		return nil, err
	}
	// The runner reads every trait explicitly, so defaults are resolved here
	vm := node.VM.WithDefaults()
	spec := vmSpec{
		Name:       node.Name,
		Disk:       path.Join(vmDiskDir, path.Base(vm.Disk)),
		CPU:        vm.CPU,
		MemoryMiB:  vm.MemoryMiB,
		Firmware:   string(vm.Firmware),
		NIC:        string(vm.NIC),
		Boot:       string(vm.Boot),
		DiskBus:    string(vm.DiskBus),
		Display:    string(vm.Display),
		Accel:      string(vm.Accel),
		Arch:       string(vm.Arch),
		CPUModel:   vm.EffectiveCPUModel(),
		Ready:      vmReady{Port: vm.Ready.Port},
		Interfaces: interfaces,
		KernelArgs: vm.KernelArgs,
		DNS:        dns,
	}
	if vm.USBImage != "" {
		spec.USBImage = path.Join(vmUSBDir, path.Base(vm.USBImage))
	}
	if vm.Initrd != "" {
		spec.Initrd = path.Join(vmInitrdDir, path.Base(vm.Initrd))
	}
	return json.Marshal(spec)
}

// GuestBridges returns, for each vm node of nodes, the bridge its launcher
// joins each guest interface to inside the container, by interface name.
func GuestBridges(nodes []schema.Node) map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, n := range nodes {
		if n.Runtime != schema.RuntimeVM {
			continue
		}
		out[n.Name] = map[string]string{}
		for i, iface := range guestInterfaces(n) {
			// The name qemu_runner/launch.py gives the bridge of interface i
			out[n.Name][iface.Name] = fmt.Sprintf("vmbr%d", i)
		}
	}
	return out
}

// guestInterfaces returns the interfaces of a vm node its guest gets, in
// declaration order: the wired ones with an address, which DHCP hands over.
func guestInterfaces(node schema.Node) []schema.Interface {
	var out []schema.Interface
	for _, i := range node.Interfaces {
		if !i.Wireless() && i.Address != "" {
			out = append(out, i)
		}
	}
	return out
}

// vmInterfaces returns the guest interfaces of a vm node, cabled or not, each
// with a free address for dnsmasq. A linked interface without an address, no
// addressed interface at all, or a gateway on none of their subnets is an
// error.
func vmInterfaces(node schema.Node, nodes []schema.Node, links []schema.Link, dns string) ([]vmInterface, error) {
	peers, err := linkedPeers(node, nodes, links)
	if err != nil {
		return nil, err
	}
	var out []vmInterface
	gatewaySet := false
	for _, iface := range guestInterfaces(node) {
		host, err := hostAddress(iface.Address, peers[iface.Name].Address, node.Gateway, dns)
		if err != nil {
			return nil, fmt.Errorf("interface %q: %w", iface.Name, err)
		}
		vi := vmInterface{
			Iface:       iface.Name,
			Address:     iface.Address,
			MAC:         node.EffectiveMAC(iface),
			HostAddress: host,
		}
		if node.Gateway != "" && !gatewaySet && inSubnet(iface.Address, node.Gateway) {
			vi.Gateway, gatewaySet = node.Gateway, true
		}
		out = append(out, vi)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("vm node %q has no wired interface with an address, so its guest would have no network", node.Name)
	}
	if node.Gateway != "" && !gatewaySet {
		return nil, fmt.Errorf("vm node %q: gateway %s is on no addressed interface's subnet, so the guest could never be handed it", node.Name, node.Gateway)
	}
	return out, nil
}

// linkedPeers returns, by the name of each linked interface of a vm node, the
// interface at the other end of its link. A linked interface needs an address
// of its own: the guest takes it by DHCP.
func linkedPeers(node schema.Node, nodes []schema.Node, links []schema.Link) (map[string]schema.Interface, error) {
	byName := make(map[string]schema.Node, len(nodes))
	for _, n := range nodes {
		byName[n.Name] = n
	}
	peers := map[string]schema.Interface{}
	for _, l := range links {
		local, peer, ok := endpointFor(node.Name, l)
		if !ok {
			continue
		}
		if iface, _ := node.Interface(local.Iface); iface.Address == "" {
			return nil, fmt.Errorf("vm interface %q needs an address (realised by DHCP)", local.Iface)
		}
		peers[local.Iface], _ = byName[peer.Node].Interface(peer.Iface)
	}
	return peers, nil
}

// inSubnet reports whether the bare IPv4 address ip lies in the subnet of
// the CIDR address.
func inSubnet(address, ip string) bool {
	_, subnet, err := net.ParseCIDR(address)
	return err == nil && subnet.Contains(net.ParseIP(ip))
}

// endpointFor returns the node's own endpoint and its peer on a link, and false
// when the link does not touch the node.
func endpointFor(name string, l schema.Link) (local, peer schema.Endpoint, ok bool) {
	switch name {
	case l.A.Node:
		return l.A, l.B, true
	case l.B.Node:
		return l.B, l.A, true
	default:
		return schema.Endpoint{}, schema.Endpoint{}, false
	}
}

// hostAddress picks the highest free address of the guest's IPv4 subnet for
// dnsmasq, avoiding the guest, its peer and every address in avoid.
func hostAddress(guest, peer string, avoid ...string) (string, error) {
	guestIP, subnet, err := net.ParseCIDR(guest)
	if err != nil {
		return "", fmt.Errorf("invalid guest address %q: %w", guest, err)
	}
	base := subnet.IP.To4()
	g := guestIP.To4()
	if base == nil || g == nil {
		return "", fmt.Errorf("only IPv4 vm interfaces are supported, got %q", guest)
	}
	ones, bits := subnet.Mask.Size()
	network := binary.BigEndian.Uint32(base)
	hostCount := uint32(1) << uint(bits-ones)
	if hostCount < 4 {
		return "", fmt.Errorf("subnet %s is too small for a vm dnsmasq address", subnet)
	}
	guestHost := binary.BigEndian.Uint32(g)
	taken := map[uint32]bool{guestHost: true}
	if peerHost, ok := parseHost(peer); ok {
		taken[peerHost] = true
	}
	for _, a := range avoid {
		if ip := net.ParseIP(a).To4(); ip != nil {
			taken[binary.BigEndian.Uint32(ip)] = true
		}
	}
	// Scan the usable hosts from the highest down
	for candidate := network + hostCount - 2; candidate > network; candidate-- {
		if taken[candidate] {
			continue
		}
		return fmt.Sprintf("%s/%d", uint32ToIP(candidate), ones), nil
	}
	return "", fmt.Errorf("subnet %s has no free address for a vm dnsmasq host", subnet)
}

// parseHost returns a CIDR address's IPv4 host as a uint32, and false when
// it is empty or not IPv4.
func parseHost(cidr string) (uint32, bool) {
	if cidr == "" {
		return 0, false
	}
	ip, _, err := net.ParseCIDR(cidr)
	if err != nil {
		return 0, false
	}
	v4 := ip.To4()
	if v4 == nil {
		return 0, false
	}
	return binary.BigEndian.Uint32(v4), true
}

// uint32ToIP renders a uint32 as a dotted-quad IPv4 address.
func uint32ToIP(v uint32) net.IP {
	out := make(net.IP, net.IPv4len)
	binary.BigEndian.PutUint32(out, v)
	return out
}
