package deployment

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// vmNode is a sample vm node with the given disk and readiness port.
func vmNode(name string) schema.Node {
	return schema.Node{
		Name:    name,
		Runtime: schema.RuntimeVM,
		VM: &schema.VMSource{
			Disk:      "win10.qcow2",
			CPU:       2,
			MemoryMiB: 4096,
			Firmware:  schema.FirmwareUEFI,
			NIC:       "e1000",
			Ready:     schema.VMReady{Port: 3389},
			DiskBus:   schema.VMDiskBusSATA,
			Display:   schema.VMDisplayGraphical,
		},
	}
}

// wire is one vm interface linked to a peer's eth1, each side addressed (an
// empty address leaves that interface without one).
type wire struct{ iface, addr, peer, peerAddr string }

// vmTopology returns vm's node with one interface per wire, the peer nodes
// with their eth1, and the links joining them.
func vmTopology(vm string, wires ...wire) (schema.Node, []schema.Node, []schema.Link) {
	node := vmNode(vm)
	nodes := []schema.Node{node}
	var links []schema.Link
	for _, w := range wires {
		node.Interfaces = append(node.Interfaces, schema.Interface{Name: w.iface, Address: w.addr})
		nodes = append(nodes, schema.Node{Name: w.peer, Interfaces: []schema.Interface{{Name: "eth1", Address: w.peerAddr}}})
		links = append(links, schema.Link{A: schema.Endpoint{Node: vm, Iface: w.iface}, B: schema.Endpoint{Node: w.peer, Iface: "eth1"}})
	}
	nodes[0] = node
	return node, nodes, links
}

// TestCompileVMSpec checks a vm node and its links compile into the launcher's
// JSON spec, with the disk mounted under /vm and one interface per link.
func TestCompileVMSpec(t *testing.T) {
	node, nodes, links := vmTopology("workstation", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})

	data, err := compileVMSpec(node, nodes, links)
	if err != nil {
		t.Fatalf("compileVMSpec: %v", err)
	}
	var spec vmSpec
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if spec.Name != "workstation" || spec.DiskBus != "sata" || spec.Display != "graphical" || spec.Firmware != "uefi" {
		t.Fatalf("spec header wrong: %+v", spec)
	}
	if spec.Disk != "/vm/win10.qcow2" {
		t.Fatalf("disk = %q, want the mounted path", spec.Disk)
	}
	if spec.CPU != 2 || spec.MemoryMiB != 4096 || spec.NIC != "e1000" || spec.Ready.Port != 3389 {
		t.Fatalf("spec spec wrong: %+v", spec)
	}
	if len(spec.Interfaces) != 1 {
		t.Fatalf("got %d interfaces, want 1", len(spec.Interfaces))
	}
	iface := spec.Interfaces[0]
	if iface.Iface != "eth1" || iface.Address != "10.10.0.5/24" {
		t.Fatalf("interface addressing wrong: %+v", iface)
	}
	if iface.HostAddress != "10.10.0.254/24" {
		t.Fatalf("host_address = %q, want the top free host", iface.HostAddress)
	}
	if iface.MAC != schema.DerivedMAC("workstation", "eth1") {
		t.Fatalf("mac = %q, want the interface's derived MAC", iface.MAC)
	}
}

// TestCompileVMSpecPeerEndpoint checks a vm on the B side of a link is found and
// its peer's address excluded from the dnsmasq host address.
func TestCompileVMSpecPeerEndpoint(t *testing.T) {
	node, nodes, links := vmTopology("vm", wire{"eth1", "10.0.0.5/24", "peer", "10.0.0.254/24"})
	// The vm is endpoint B; the peer (A) holds .254, so the host address avoids it.
	links[0].A, links[0].B = links[0].B, links[0].A
	data, err := compileVMSpec(node, nodes, links)
	if err != nil {
		t.Fatalf("compileVMSpec: %v", err)
	}
	var spec vmSpec
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if spec.Interfaces[0].HostAddress != "10.0.0.253/24" {
		t.Fatalf("host_address = %q, want .253 (peer holds .254)", spec.Interfaces[0].HostAddress)
	}
}

// TestCompileVMSpecUncabled checks the guest gets every addressed wired
// interface, cabled or not and in declaration order, a vm with no cable at all
// included, that an unaddressed uncabled one is left out, and that
// GuestBridges names each one's bridge by the same order.
func TestCompileVMSpecUncabled(t *testing.T) {
	node, _, links := vmTopology("vm", wire{"eth3", "10.0.3.5/24", "peer", "10.0.3.254/24"})
	node.Gateway = "10.0.1.1"
	node.Interfaces = append([]schema.Interface{{Name: "eth1", Address: "10.0.1.5/24"}, {Name: "eth2"}}, node.Interfaces...)
	peer := schema.Node{Name: "peer", Interfaces: []schema.Interface{{Name: links[0].B.Iface, Address: "10.0.3.254/24"}}}
	nodes := []schema.Node{node, peer}
	for name, links := range map[string][]schema.Link{"one cable": links, "no cable": nil} {
		t.Run(name, func(t *testing.T) {
			got := compiledVMSpec(t, node, nodes, links).Interfaces
			want := []vmInterface{
				{Iface: "eth1", Address: "10.0.1.5/24", MAC: schema.DerivedMAC("vm", "eth1"), HostAddress: "10.0.1.254/24", Gateway: "10.0.1.1"},
				{Iface: "eth3", Address: "10.0.3.5/24", MAC: schema.DerivedMAC("vm", "eth3"), HostAddress: "10.0.3.253/24"},
			}
			if !slices.Equal(got, want) {
				t.Fatalf("interfaces = %+v, want %+v", got, want)
			}
		})
	}
	want := map[string]map[string]string{"vm": {"eth1": "vmbr0", "eth3": "vmbr1"}}
	if got := GuestBridges(nodes); !reflect.DeepEqual(got, want) {
		t.Fatalf("GuestBridges = %v, want %v", got, want)
	}
}

// TestCompileVMSpecMultipleInterfaces checks a vm on several links gets one
// interface each.
func TestCompileVMSpecMultipleInterfaces(t *testing.T) {
	node, nodes, links := vmTopology("router",
		wire{"eth1", "10.10.0.5/24", "a", "10.10.0.1/24"},
		wire{"eth2", "10.20.0.5/24", "b", "10.20.0.1/24"},
	)
	data, err := compileVMSpec(node, nodes, links)
	if err != nil {
		t.Fatalf("compileVMSpec: %v", err)
	}
	var spec vmSpec
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(spec.Interfaces) != 2 || spec.Interfaces[1].Iface != "eth2" {
		t.Fatalf("interfaces wrong: %+v", spec.Interfaces)
	}
	if spec.Interfaces[0].MAC == spec.Interfaces[1].MAC {
		t.Fatal("the two interfaces share a MAC; each must be distinct")
	}
}

// TestCompileVMSpecErrors checks each way a vm's interfaces fail the spec.
func TestCompileVMSpecErrors(t *testing.T) {
	cases := []struct {
		name  string
		wires []wire
	}{
		{"no addressed interface", nil},
		{"unaddressed interface", []wire{{"eth1", "", "peer", ""}}},
		{"subnet too small for a dnsmasq host", []wire{{"eth1", "10.0.0.1/30", "peer", "10.0.0.2/30"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			node, nodes, links := vmTopology("vm", tc.wires...)
			if _, err := compileVMSpec(node, nodes, links); err == nil {
				t.Fatalf("expected an error for %s", tc.name)
			}
		})
	}
}

// TestDiskHostPathRejectsSymlinkEscape checks a disk name that lexically
// stays under its root, but is itself (or sits under) a symlink resolving
// outside that root, is rejected rather than silently followed.
func TestDiskHostPathRejectsSymlinkEscape(t *testing.T) {
	dir := t.TempDir()
	vmDir := filepath.Join(dir, "vm")
	outside := filepath.Join(dir, "outside")
	if err := os.MkdirAll(vmDir, 0o755); err != nil {
		t.Fatalf("mkdir vm dir: %v", err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatalf("mkdir outside: %v", err)
	}
	target := filepath.Join(outside, "secret.qcow2")
	if err := os.WriteFile(target, []byte("data"), 0o600); err != nil {
		t.Fatalf("write target: %v", err)
	}
	link := filepath.Join(vmDir, "win10.qcow2")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks not supported in this environment: %v", err)
	}
	if _, err := diskHostPath("win10.qcow2", Layout{VMDir: vmDir}); err == nil {
		t.Fatal("diskHostPath followed a symlink out of the vm library instead of rejecting it")
	}
}

// TestCompileVMSpecRejectsNilVMBlock checks a runtime: vm node with no vm
// block returns a clean error instead of panicking on the nil dereference --
// compileVMSpec relies on an invariant enforced elsewhere (scenario
// validation), so it must not trust it blindly.
func TestCompileVMSpecRejectsNilVMBlock(t *testing.T) {
	node := schema.Node{Name: "vm", Runtime: schema.RuntimeVM}
	if _, err := compileVMSpec(node, nil, nil); err == nil {
		t.Fatal("expected an error for a nil VM block")
	}
}

// TestCompileVMSpecAuthoredMAC checks an interface's authored MAC reaches
// the guest's NIC: a migrated vm keeps the MAC its OS and reservation saw.
func TestCompileVMSpecAuthoredMAC(t *testing.T) {
	node, nodes, links := vmTopology("vm", wire{"eth1", "10.0.0.5/24", "peer", "10.0.0.1/24"})
	node.Interfaces[0].MAC = "52:54:00:12:34:56"
	data, err := compileVMSpec(node, nodes, links)
	if err != nil {
		t.Fatalf("compileVMSpec: %v", err)
	}
	var spec vmSpec
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if spec.Interfaces[0].MAC != "52:54:00:12:34:56" {
		t.Fatalf("mac = %q, want the authored one", spec.Interfaces[0].MAC)
	}
}

// TestCompileVMSpecHostAddressAvoidsEveryNode checks the bridge steps over the
// address of a node it reaches only through a switch.
func TestCompileVMSpecHostAddressAvoidsEveryNode(t *testing.T) {
	node, nodes, links := vmTopology("vm", wire{"eth1", "10.0.0.5/24", "sw1", ""})
	nodes = append(nodes, schema.Node{Name: "plc", Interfaces: []schema.Interface{{Name: "eth1", Address: "10.0.0.254/24"}}})
	if got := compiledVMSpec(t, node, nodes, links).Interfaces[0].HostAddress; got != "10.0.0.253/24" {
		t.Fatalf("host_address = %q, want .253 (plc holds .254)", got)
	}
}

// TestHostAddress checks dnsmasq gets the highest free address of the
// guest's IPv4 subnet, and that a subnet it cannot use is refused.
func TestHostAddress(t *testing.T) {
	cases := []struct {
		name, guest string
		avoid       []string
		want        string
	}{
		{"top host of the subnet", "10.10.0.5/24", []string{"10.10.0.1"}, "10.10.0.254/24"},
		{"steps over avoided addresses", "10.10.0.5/24", []string{"10.10.0.254", "10.10.0.253"}, "10.10.0.252/24"},
		{"steps over the guest", "10.10.0.254/24", nil, "10.10.0.253/24"},
		{"unusable entries exclude nothing", "10.10.0.5/24", []string{"", "garbage", "2001:db8::2"}, "10.10.0.254/24"},
		{"malformed guest", "not-a-cidr", nil, ""},
		{"IPv6 guest", "2001:db8::1/64", nil, ""},
		{"subnet too small", "10.0.0.1/31", nil, ""},
		{"no free address", "10.0.0.1/30", []string{"10.0.0.2"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := hostAddress(tc.guest, tc.avoid)
			if tc.want == "" {
				if err == nil {
					t.Fatalf("hostAddress = %q, want an error", got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("hostAddress = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

// compiledVMSpec compiles node and decodes the result, failing the test on
// any error.
func compiledVMSpec(t *testing.T, node schema.Node, nodes []schema.Node, links []schema.Link) vmSpec {
	t.Helper()
	data, err := compileVMSpec(node, nodes, links)
	if err != nil {
		t.Fatalf("compileVMSpec: %v", err)
	}
	var spec vmSpec
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return spec
}

// TestCompileVMSpecGatewayAndResolver checks a vm's gateway rides on the one
// interface whose subnet holds it and its resolver, a dns node, is resolved
// to that node's address for the guest's DHCP -- the engineering
// workstation's case: gateway 10.32.0.1 on eth1, a site resolver on another
// subnet.
func TestCompileVMSpecGatewayAndResolver(t *testing.T) {
	node, nodes, links := vmTopology("eng-workstation",
		wire{"eth1", "10.32.0.30/24", "eng-switch", "10.32.0.2/24"},
		wire{"eth2", "10.40.0.30/24", "lab", "10.40.0.1/24"},
	)
	node.Gateway = "10.32.0.1"
	node.Resolver = "site-dns"
	nodes[0] = node
	nodes = append(nodes, schema.Node{Name: "site-dns", Runtime: schema.RuntimeDNS, Interfaces: []schema.Interface{{Name: "eth1", Address: "10.31.0.53/24"}}})

	spec := compiledVMSpec(t, node, nodes, links)
	if spec.DNS != "10.31.0.53" {
		t.Fatalf("dns = %q, want the resolver node's address", spec.DNS)
	}
	if spec.Interfaces[0].Gateway != "10.32.0.1" || spec.Interfaces[1].Gateway != "" {
		t.Fatalf("gateways = %q/%q, want it on eth1 only", spec.Interfaces[0].Gateway, spec.Interfaces[1].Gateway)
	}
}

// TestCompileVMSpecWithoutGatewayOrResolver checks a vm declaring neither
// hands the guest neither: the fields are omitted from the spec.
func TestCompileVMSpecWithoutGatewayOrResolver(t *testing.T) {
	node, nodes, links := vmTopology("workstation", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})
	data, err := compileVMSpec(node, nodes, links)
	if err != nil {
		t.Fatalf("compileVMSpec: %v", err)
	}
	if strings.Contains(string(data), `"gateway"`) || strings.Contains(string(data), `"dns"`) {
		t.Fatalf("spec = %s, want no gateway and no dns", data)
	}
}

// TestCompileVMSpecHostAddressAvoidsGatewayAndResolver checks the bridge
// address dnsmasq takes on the guest's segment is never the gateway's or the
// resolver's: the bridge would answer the guest's ARP for them.
func TestCompileVMSpecHostAddressAvoidsGatewayAndResolver(t *testing.T) {
	node, nodes, links := vmTopology("vm", wire{"eth1", "10.0.0.5/24", "peer", "10.0.0.1/24"})
	node.Gateway = "10.0.0.254"
	node.Resolver = "10.0.0.253"
	nodes[0] = node
	spec := compiledVMSpec(t, node, nodes, links)
	if got := spec.Interfaces[0].HostAddress; got != "10.0.0.252/24" {
		t.Fatalf("host_address = %q, want .252 (gateway .254, resolver .253)", got)
	}
}

// TestCompileVMSpecGatewayAndResolverErrors checks a gateway on no addressed
// interface's subnet, and a resolver that does not resolve, fail the spec
// instead of booting a guest that silently lacks them.
func TestCompileVMSpecGatewayAndResolverErrors(t *testing.T) {
	node, nodes, links := vmTopology("vm", wire{"eth1", "10.0.0.5/24", "peer", "10.0.0.1/24"})
	node.Gateway = "10.9.0.1"
	if _, err := compileVMSpec(node, nodes, links); err == nil || !strings.Contains(err.Error(), "gateway 10.9.0.1") {
		t.Fatalf("compileVMSpec(off-subnet gateway) = %v", err)
	}
	node.Gateway = ""
	node.Resolver = "ghost"
	if _, err := compileVMSpec(node, nodes, links); err == nil || !strings.Contains(err.Error(), "resolver") {
		t.Fatalf("compileVMSpec(unknown resolver) = %v", err)
	}
}

// TestCompileVMSpecLaunchTraits checks the spec carries every launch trait
// explicitly, defaults included, with the CPU model resolved, and the kernel
// command line and the initrd's mount path only when set.
func TestCompileVMSpecLaunchTraits(t *testing.T) {
	cases := map[string]struct {
		vm   schema.VMSource
		want map[string]any
	}{
		"empty traits become the defaults": {schema.VMSource{}, map[string]any{
			"boot": "disk", "disk_bus": "virtio", "display": "serial",
			"accel": "kvm", "arch": "x86_64", "cpu_model": "host",
		}},
		"emulated i386 kernel boot": {schema.VMSource{
			Boot: schema.VMBootKernel, Accel: schema.VMAccelEmulated, Arch: schema.VMArchI386, KernelArgs: "--console=/dev/com1",
		}, map[string]any{
			"boot": "kernel", "disk_bus": "virtio", "display": "serial", "accel": "emulated",
			"arch": "i386", "cpu_model": "qemu32,+nx,+pae", "kernel_args": "--console=/dev/com1",
		}},
		"kernel boot with an initrd from the scenario's files": {schema.VMSource{
			Boot: schema.VMBootKernel, Initrd: "files/boot/initramfs.cpio.gz",
		}, map[string]any{"boot": "kernel", "initrd": "/vm/initrd/initramfs.cpio.gz"}},
		"explicit cpu model": {schema.VMSource{CPUModel: "Skylake-Client,-hle", Display: schema.VMDisplayGraphical}, map[string]any{
			"boot": "disk", "disk_bus": "virtio", "display": "graphical",
			"accel": "kvm", "arch": "x86_64", "cpu_model": "Skylake-Client,-hle",
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			node, nodes, links := vmTopology("box", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})
			vm := tc.vm
			vm.Disk, vm.CPU, vm.MemoryMiB, vm.Firmware, vm.NIC = "d.qcow2", 1, 256, schema.FirmwareBIOS, schema.VMNICE1000
			node.VM = &vm
			data, err := compileVMSpec(node, nodes, links)
			if err != nil {
				t.Fatalf("compileVMSpec: %v", err)
			}
			var got map[string]any
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if _, ok := got["kind"]; ok {
				t.Error("spec still carries the legacy kind")
			}
			if _, ok := tc.want["kernel_args"]; !ok {
				if _, present := got["kernel_args"]; present {
					t.Errorf("kernel_args = %v, want it absent", got["kernel_args"])
				}
			}
			if _, ok := tc.want["initrd"]; !ok {
				if _, present := got["initrd"]; present {
					t.Errorf("initrd = %v, want it absent", got["initrd"])
				}
			}
			for key, want := range tc.want {
				if got[key] != want {
					t.Errorf("%s = %v, want %v", key, got[key], want)
				}
			}
		})
	}
}
