package deployment

import (
	"encoding/binary"
	"encoding/json"
	"errors"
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

// KVMDevice is the KVM device a vm container maps unless it is emulated; the diagnostics
// check the host for it.
const KVMDevice = "/dev/kvm"

// TunDevice is the tun device every vm container maps, for QEMU's tap.
const TunDevice = "/dev/net/tun"

// vmDevices and vmCaps are what QEMU in a container needs, KVM aside: tun, a
// bridge (NET_ADMIN), dnsmasq's DHCP socket (NET_RAW, NET_BIND_SERVICE), and
// dropping to an unprivileged user (SETUID, SETGID, CHOWN).
var (
	vmDevices = []string{TunDevice + ":" + TunDevice}
	vmCaps    = []string{"NET_ADMIN", "NET_RAW", "NET_BIND_SERVICE", "SETUID", "SETGID", "CHOWN"}
)

// networkCaps let a network node bridge, route and filter.
var networkCaps = []string{"NET_ADMIN", "NET_RAW"}

// networkSysctls turn forwarding on in a network node's namespace, and set
// the ARP and reverse-path knobs a VRRP virtual address needs to resolve to
// its virtual MAC.
var networkSysctls = map[string]string{
	"net.ipv4.ip_forward":                "1",
	"net.ipv4.conf.all.arp_ignore":       "1",
	"net.ipv4.conf.all.arp_filter":       "0",
	"net.ipv4.conf.default.arp_filter":   "0",
	"net.ipv4.conf.all.rp_filter":        "2",
	"net.ipv4.conf.default.rp_filter":    "2",
	"net.ipv6.conf.all.disable_ipv6":     "1",
	"net.ipv6.conf.default.disable_ipv6": "1",
}

// endpointSysctls pin forwarding off in every other node's namespace, so a
// node with two links never routes between them.
//
// Both sets switch IPv6 off: scenario networks are IPv4 only, and traffic the
// scenario does not describe would pass its firewalls unseen. The default
// covers the interfaces moved in after the container starts.
var endpointSysctls = map[string]string{
	"net.ipv4.ip_forward":                "0",
	"net.ipv6.conf.all.disable_ipv6":     "1",
	"net.ipv6.conf.default.disable_ipv6": "1",
}

// vmReadyArgv is qemu-runner's readiness probe, run inside a vm container.
var vmReadyArgv = []string{"python", "-m", "qemu_runner.ready", specMount}

// The readiness probe's exit codes; any other is a permanent error.
const (
	readyExit    = 0
	notReadyExit = 1
)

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
	interfaces, dns, err := vmInterfaces(node, nodes, links)
	if err != nil {
		return nil, fmt.Errorf("vm node %q: %w", node.Name, err)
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
// with an address for dnsmasq that no node of the scenario has, and the address
// of the node's resolver, if any. A linked interface without an address, no
// addressed interface at all, a subnet with no free address, a gateway on none
// of the subnets or an unknown resolver is an error, which HostProblems reports.
func vmInterfaces(node schema.Node, nodes []schema.Node, links []schema.Link) (out []vmInterface, dns string, err error) {
	if node.Resolver != "" {
		if dns, _, err = scenario.TargetAddress(node.Resolver, nodes); err != nil {
			return nil, "", fmt.Errorf("resolver: %w", err)
		}
	}
	for _, l := range links {
		for _, e := range []schema.Endpoint{l.A, l.B} {
			if e.Node != node.Name {
				continue
			}
			if iface, _ := node.Interface(e.Iface); iface.Address == "" {
				return nil, "", fmt.Errorf("interface %q is linked and needs an address, which its guest gets by DHCP", e.Iface)
			}
		}
	}
	// dnsmasq answers on the guest's network, so any node's address may be there
	taken := []string{node.Gateway, dns}
	for _, n := range nodes {
		for _, i := range n.Interfaces {
			ip, _, _ := strings.Cut(i.Address, "/")
			taken = append(taken, ip)
		}
	}
	gatewaySet := false
	for _, iface := range guestInterfaces(node) {
		host, err := hostAddress(iface.Address, taken)
		if err != nil {
			return nil, "", fmt.Errorf("interface %q: %w", iface.Name, err)
		}
		vi := vmInterface{
			Iface:       iface.Name,
			Address:     iface.Address,
			MAC:         node.EffectiveMAC(iface),
			HostAddress: host,
		}
		if !gatewaySet && schema.InSubnet(iface.Address, node.Gateway) {
			vi.Gateway, gatewaySet = node.Gateway, true
		}
		out = append(out, vi)
	}
	if len(out) == 0 {
		return nil, "", errors.New("it has no wired interface with an address, so its guest would have no network")
	}
	if node.Gateway != "" && !gatewaySet {
		return nil, "", fmt.Errorf("gateway %s is on no wired interface's subnet, so the guest could never be handed it", node.Gateway)
	}
	return out, dns, nil
}

// hostAddress picks the highest free address of the guest's IPv4 subnet for
// dnsmasq, avoiding the guest and every address in avoid; an entry that is no
// IPv4 address excludes nothing.
func hostAddress(guest string, avoid []string) (string, error) {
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
	taken := map[uint32]bool{binary.BigEndian.Uint32(g): true}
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

// uint32ToIP renders a uint32 as a dotted-quad IPv4 address.
func uint32ToIP(v uint32) net.IP {
	out := make(net.IP, net.IPv4len)
	binary.BigEndian.PutUint32(out, v)
	return out
}
