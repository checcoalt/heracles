package schema

import (
	"cmp"
	"slices"
	"time"
)

// Runtime is what a node executes.
type Runtime string

const (
	// RuntimeImage runs an opaque image the author provides.
	RuntimeImage Runtime = "image"
	// RuntimePlant runs a physical process.
	RuntimePlant Runtime = "plant"
	// RuntimeController runs control logic.
	RuntimeController Runtime = "controller"
	// RuntimeNetwork runs a network element (switch/router/firewall).
	RuntimeNetwork Runtime = "network"
	// RuntimeVM runs a full guest operating system under QEMU.
	RuntimeVM Runtime = "vm"
	// RuntimeHardware attaches a real device or network segment physically wired to host.
	RuntimeHardware Runtime = "hardware"
	// RuntimeOpenPLC runs upstream OpenPLC runtime.
	RuntimeOpenPLC Runtime = "openplc"
	// RuntimeProxy exposes one real service from outside the simulation on
	// the node's own scenario address (see ProxyConfig).
	RuntimeProxy Runtime = "proxy"
	// RuntimeDNS serves the scenario's own names (see DNSConfig).
	RuntimeDNS Runtime = "dns"
	// RuntimeBus marks a node-type catalog entry that is a shared bus; no
	// node runs it.
	RuntimeBus Runtime = "bus"
)

// allRuntimes is every Runtime value, including the catalog-only RuntimeBus.
var allRuntimes = []Runtime{
	RuntimeImage, RuntimePlant, RuntimeController, RuntimeNetwork,
	RuntimeVM, RuntimeHardware, RuntimeOpenPLC, RuntimeProxy, RuntimeDNS, RuntimeBus,
}

// NodeRuntimes returns the runtimes a scenario node may declare: every
// Runtime value except RuntimeBus.
func NodeRuntimes() []Runtime {
	return slices.DeleteFunc(slices.Clone(allRuntimes), func(r Runtime) bool { return r == RuntimeBus })
}

// Valid reports whether r is one of the known runtimes.
func (r Runtime) Valid() bool { return slices.Contains(allRuntimes, r) }

// RunsInContainer reports whether a node of r runs its own software in its
// container: false for a vm (a guest), a hardware envelope and a bus.
func (r Runtime) RunsInContainer() bool {
	return r != RuntimeVM && r != RuntimeHardware && r != RuntimeBus
}

// RunsProtocols reports whether a node of r runs the runner's protocol
// stacks and field-bus client: plant, controller and openplc nodes.
func (r Runtime) RunsProtocols() bool {
	switch r {
	case RuntimePlant, RuntimeController, RuntimeOpenPLC:
		return true
	}
	return false
}

// HardwareKind is what a hardware node attaches.
type HardwareKind string

const (
	// HardwareKindEthernet attaches a wired port. A real radio is not a
	// hardware node but an interface's radio (Radio.Port).
	HardwareKindEthernet HardwareKind = "ethernet"
)

// allHardwareKinds lists every HardwareKind value.
var allHardwareKinds = []HardwareKind{HardwareKindEthernet}

// Valid reports whether k is one of the known hardware kinds.
func (k HardwareKind) Valid() bool {
	return slices.Contains(allHardwareKinds, k)
}

// HardwareMode is how a wired port is claimed from the host.
type HardwareMode string

const (
	// HardwareModeMacvlan moves a macvlan sub-interface into the node.
	HardwareModeMacvlan HardwareMode = "macvlan"
	// HardwareModePassthrough moves the whole interface into the node.
	HardwareModePassthrough HardwareMode = "passthrough"
)

// allHardwareModes lists every HardwareMode value.
var allHardwareModes = []HardwareMode{HardwareModeMacvlan, HardwareModePassthrough}

// Valid reports whether m is one of the known hardware modes.
func (m HardwareMode) Valid() bool {
	return slices.Contains(allHardwareModes, m)
}

// HardwareSpec is a hardware-attachment spec for RuntimeHardware: a host
// port, claimed by Mode.
type HardwareSpec struct {
	Kind HardwareKind `yaml:"kind,omitempty"`
	Port string       `yaml:"port,omitempty"`
	Mode HardwareMode `yaml:"mode,omitempty"`
}

// Node is a validated node definition.
type Node struct {
	// ID is the node's identity within its topology, unique there and never
	// changed once written, so a rename keeps it: a concurrent edit of the
	// renamed node still finds it. Links, buses, layout, annotations and
	// signal bindings reference Name, not ID. Empty in a node type's body.
	ID   string
	Name string
	// Type names the node type of the scenario the node takes its defaults
	// from. Empty for a node that configures everything itself.
	Type string
	// Configured are the scenario.yaml keys the node sets itself, sorted, an empty
	// value included; every other field holds its type's default. Unused on a
	// node type's node, and on a node without a type.
	Configured []string
	Runtime    Runtime
	Image      *ImageSource
	Cmd        []string
	// Script is a network node's own start script, instead of NetworkDevice.
	Script         string
	NetworkDevice  *NetworkDeviceConfig
	Env            []string `secret:"env"`
	Binds          []Bind
	PublishedPorts []PublishedPort
	Plant          *Plant
	Controller     *Controller
	VM             *VMSource
	OpenPLC        *OpenPLCSource
	Hardware       *HardwareSpec
	Protocols      []ProtocolBinding
	// UI is the node type's: how an editor shows its nodes.
	UI *NodeUI
	// URL is an editor-only link shown on the node.
	URL string
	// Interfaces are the node's network interfaces, wired and wireless; each
	// owns its address and MAC.
	Interfaces []Interface
	// Gateway is the node's router into the scenario: an IP inside the subnet
	// of one of its interfaces. It is the default route, except on a node
	// granted egress and on a proxy (GatewayRoutes). Empty keeps the management network's.
	Gateway   string
	Category  string
	Resources *Resources
	Security  *ContainerSecurity
	Egress    *Egress
	// Actor marks an image node as an AI actor of the experiment: the deploy
	// wires it to the observer's model proxy, its only egress.
	Actor bool
	// ModelProviders is an actor's provider chain, in order of preference:
	// the model proxy moves to the next one after repeated upstream errors.
	ModelProviders []ModelProvider
	Proxy          *ProxyConfig
	DNS            *DNSConfig
	// Resolver is the DNS server the node's /etc/resolv.conf names: an IPv4
	// address, or a dns node as "node" or "node.iface". Empty leaves Docker's
	// embedded resolver.
	Resolver string
}

// Capability is a Linux capability name, spelled the way Docker's
// --cap-add accepts it (no "CAP_" prefix).
type Capability string

// The full set of Linux capabilities (see linux/capability.h).
const (
	CapabilityChown             Capability = "CHOWN"
	CapabilityDacOverride       Capability = "DAC_OVERRIDE"
	CapabilityDacReadSearch     Capability = "DAC_READ_SEARCH"
	CapabilityFowner            Capability = "FOWNER"
	CapabilityFsetid            Capability = "FSETID"
	CapabilityKill              Capability = "KILL"
	CapabilitySetgid            Capability = "SETGID"
	CapabilitySetuid            Capability = "SETUID"
	CapabilitySetpcap           Capability = "SETPCAP"
	CapabilityLinuxImmutable    Capability = "LINUX_IMMUTABLE"
	CapabilityNetBindService    Capability = "NET_BIND_SERVICE"
	CapabilityNetBroadcast      Capability = "NET_BROADCAST"
	CapabilityNetAdmin          Capability = "NET_ADMIN"
	CapabilityNetRaw            Capability = "NET_RAW"
	CapabilityIpcLock           Capability = "IPC_LOCK"
	CapabilityIpcOwner          Capability = "IPC_OWNER"
	CapabilitySysModule         Capability = "SYS_MODULE"
	CapabilitySysRawio          Capability = "SYS_RAWIO"
	CapabilitySysChroot         Capability = "SYS_CHROOT"
	CapabilitySysPtrace         Capability = "SYS_PTRACE"
	CapabilitySysPacct          Capability = "SYS_PACCT"
	CapabilitySysAdmin          Capability = "SYS_ADMIN"
	CapabilitySysBoot           Capability = "SYS_BOOT"
	CapabilitySysNice           Capability = "SYS_NICE"
	CapabilitySysResource       Capability = "SYS_RESOURCE"
	CapabilitySysTime           Capability = "SYS_TIME"
	CapabilitySysTtyConfig      Capability = "SYS_TTY_CONFIG"
	CapabilityMknod             Capability = "MKNOD"
	CapabilityLease             Capability = "LEASE"
	CapabilityAuditWrite        Capability = "AUDIT_WRITE"
	CapabilityAuditControl      Capability = "AUDIT_CONTROL"
	CapabilitySetfcap           Capability = "SETFCAP"
	CapabilityMacOverride       Capability = "MAC_OVERRIDE"
	CapabilityMacAdmin          Capability = "MAC_ADMIN"
	CapabilitySyslog            Capability = "SYSLOG"
	CapabilityWakeAlarm         Capability = "WAKE_ALARM"
	CapabilityBlockSuspend      Capability = "BLOCK_SUSPEND"
	CapabilityAuditRead         Capability = "AUDIT_READ"
	CapabilityPerfmon           Capability = "PERFMON"
	CapabilityBpf               Capability = "BPF"
	CapabilityCheckpointRestore Capability = "CHECKPOINT_RESTORE"
)

// allCapabilities lists every Capability constant.
var allCapabilities = []Capability{
	CapabilityChown, CapabilityDacOverride, CapabilityDacReadSearch, CapabilityFowner,
	CapabilityFsetid, CapabilityKill, CapabilitySetgid, CapabilitySetuid, CapabilitySetpcap,
	CapabilityLinuxImmutable, CapabilityNetBindService, CapabilityNetBroadcast,
	CapabilityNetAdmin, CapabilityNetRaw, CapabilityIpcLock, CapabilityIpcOwner,
	CapabilitySysModule, CapabilitySysRawio, CapabilitySysChroot, CapabilitySysPtrace,
	CapabilitySysPacct, CapabilitySysAdmin, CapabilitySysBoot, CapabilitySysNice,
	CapabilitySysResource, CapabilitySysTime, CapabilitySysTtyConfig, CapabilityMknod,
	CapabilityLease, CapabilityAuditWrite, CapabilityAuditControl, CapabilitySetfcap,
	CapabilityMacOverride, CapabilityMacAdmin, CapabilitySyslog, CapabilityWakeAlarm,
	CapabilityBlockSuspend, CapabilityAuditRead, CapabilityPerfmon, CapabilityBpf,
	CapabilityCheckpointRestore,
}

// Valid reports whether c is one of the known Linux capabilities.
func (c Capability) Valid() bool { return slices.Contains(allCapabilities, c) }

// ContainerSecurity tunes one node's container isolation posture. Every node
// already drops every capability, so CapAdd is the only capability field.
type ContainerSecurity struct {
	User           string `yaml:"user,omitempty"`
	ReadonlyRootfs bool   `yaml:"readonly_rootfs,omitempty"`
	// SecurityOpt lists Docker security options added to the deployer's
	// defaults; it never carries no-new-privileges, which AllowNewPrivileges
	// alone decides.
	SecurityOpt []string `yaml:"security_opt,omitempty"`
	// PidsLimit caps the container's processes; nil applies the deployer's
	// default and 0 means no limit.
	PidsLimit *int64 `yaml:"pids_limit,omitempty"`
	// CapAdd grants capabilities on top of those the node's runtime grants.
	CapAdd     []Capability `yaml:"cap_add,omitempty"`
	UsernsMode string       `yaml:"userns_mode,omitempty"`
	// AllowNewPrivileges, when true, drops the default "no-new-privileges"
	// security option; it is that option's only switch.
	AllowNewPrivileges *bool `yaml:"allow_new_privileges,omitempty"`
}

// Egress authorizes a node to originate new connections outside the simulation.
type Egress struct {
	Mode  EgressMode `yaml:"mode,omitempty"`
	Allow []string   `yaml:"allow,omitempty"`
}

// EgressMode selects a node's egress posture.
type EgressMode string

const (
	// EgressNone rejects all outbound connections.
	EgressNone EgressMode = "none"
	// EgressInternet allows outbound connections to the internet.
	EgressInternet EgressMode = "internet"
	// EgressAllowlist restricts outbound connections to an explicit allowlist.
	EgressAllowlist EgressMode = "allowlist"
)

// allEgressModes lists every EgressMode value.
var allEgressModes = []EgressMode{EgressNone, EgressInternet, EgressAllowlist}

// Valid reports whether m is one of the valid egress modes.
func (m EgressMode) Valid() bool {
	return slices.Contains(allEgressModes, m)
}

// Resources defines a node's hardware resource constraints.
type Resources struct {
	CPU       float64 `yaml:"cpu,omitempty"`
	MemoryMiB int     `yaml:"memory_mib,omitempty"`
	CPUSet    string  `yaml:"cpuset,omitempty"`
}

// NodeUI is presentational metadata for a graphical editor.
type NodeUI struct {
	Icon        string `yaml:"icon,omitempty"`
	Label       string `yaml:"label,omitempty"`
	Description string `yaml:"description,omitempty"`
}

// VMSource is a validated virtual-machine spec for RuntimeVM.
type VMSource struct {
	Disk      string
	CPU       int
	MemoryMiB int
	Firmware  Firmware
	NIC       VMNIC
	Ready     VMReady
	// USBImage is an optional USB mass-storage image, resolved like Disk;
	// empty attaches none.
	USBImage string
	// Boot, DiskBus, Display, Accel and Arch are the launch traits; an
	// empty one means its default (see WithDefaults).
	Boot    VMBoot
	DiskBus VMDiskBus
	Display VMDisplay
	Accel   VMAccel
	Arch    VMArch
	// KernelArgs is the kernel command line of a kernel boot; empty passes none.
	KernelArgs string
	// Initrd is the optional initial ramdisk of a kernel boot, a file
	// resolved like Disk; empty passes none.
	Initrd string
	// CPUModel is QEMU's -cpu value; empty means DefaultCPUModel.
	CPUModel string
}

// WithDefaults returns v with every empty launch trait set to its default.
func (v VMSource) WithDefaults() VMSource {
	v.Boot = cmp.Or(v.Boot, DefaultVMBoot)
	v.DiskBus = cmp.Or(v.DiskBus, DefaultVMDiskBus)
	v.Display = cmp.Or(v.Display, DefaultVMDisplay)
	v.Accel = cmp.Or(v.Accel, DefaultVMAccel)
	v.Arch = cmp.Or(v.Arch, DefaultVMArch)
	return v
}

// EffectiveCPUModel returns CPUModel, or the default of v's acceleration and
// architecture when it is empty.
func (v VMSource) EffectiveCPUModel() string {
	if v.CPUModel != "" {
		return v.CPUModel
	}
	return DefaultCPUModel(cmp.Or(v.Accel, DefaultVMAccel), cmp.Or(v.Arch, DefaultVMArch))
}

// DefaultCPUModel is the -cpu value of a VM that names none: the host's CPU
// under KVM, and under emulation a generic model of the architecture (the
// 32-bit one with NX and PAE, as the Zephyr qemu_x86 board expects).
func DefaultCPUModel(accel VMAccel, arch VMArch) string {
	switch {
	case accel == VMAccelKVM:
		return "host"
	case arch == VMArchI386:
		return "qemu32,+nx,+pae"
	default:
		return "qemu64"
	}
}

// VMNIC is the emulated network-card model of a VM.
type VMNIC string

const (
	// VMNICE1000 is an Intel e1000, whose driver Windows ships built in.
	VMNICE1000 VMNIC = "e1000"
	// VMNICVirtio is a paravirtualized virtio card.
	VMNICVirtio VMNIC = "virtio"
)

// DefaultVMNIC is the card of a VM whose spec names none.
const DefaultVMNIC = VMNICE1000

// allVMNICs lists every VMNIC value.
var allVMNICs = []VMNIC{VMNICE1000, VMNICVirtio}

// Valid reports whether n is one of the known card models.
func (n VMNIC) Valid() bool {
	return slices.Contains(allVMNICs, n)
}

// VMBoot selects what a VM starts from.
type VMBoot string

const (
	// VMBootDisk boots the disk image through the firmware.
	VMBootDisk VMBoot = "disk"
	// VMBootKernel loads the disk file as a kernel image (QEMU's -kernel),
	// on a q35 machine that never reboots.
	VMBootKernel VMBoot = "kernel"
)

// DefaultVMBoot is the boot of a VM whose spec names none.
const DefaultVMBoot = VMBootDisk

// allVMBoots lists every VMBoot value.
var allVMBoots = []VMBoot{VMBootDisk, VMBootKernel}

// Valid reports whether b is one of the known boots.
func (b VMBoot) Valid() bool {
	return slices.Contains(allVMBoots, b)
}

// VMDiskBus is the controller a booted disk sits on.
type VMDiskBus string

const (
	// VMDiskBusVirtio is a paravirtualized virtio block device.
	VMDiskBusVirtio VMDiskBus = "virtio"
	// VMDiskBusSATA is a disk on an ICH9 AHCI controller, for guests with
	// no virtio driver (Windows, pfSense's BIOS loader).
	VMDiskBusSATA VMDiskBus = "sata"
)

// DefaultVMDiskBus is the disk bus of a VM whose spec names none.
const DefaultVMDiskBus = VMDiskBusVirtio

// allVMDiskBuses lists every VMDiskBus value.
var allVMDiskBuses = []VMDiskBus{VMDiskBusVirtio, VMDiskBusSATA}

// Valid reports whether b is one of the known disk buses.
func (b VMDiskBus) Valid() bool {
	return slices.Contains(allVMDiskBuses, b)
}

// VMDisplay selects the guest's console. The serial console and VNC are
// always there; graphical adds what a GUI-only guest needs on VNC.
type VMDisplay string

const (
	// VMDisplaySerial is the serial console alone.
	VMDisplaySerial VMDisplay = "serial"
	// VMDisplayGraphical adds a VGA adapter and a USB tablet, an absolute
	// pointer, so a VNC click lands under the cursor.
	VMDisplayGraphical VMDisplay = "graphical"
)

// DefaultVMDisplay is the display of a VM whose spec names none.
const DefaultVMDisplay = VMDisplaySerial

// allVMDisplays lists every VMDisplay value.
var allVMDisplays = []VMDisplay{VMDisplaySerial, VMDisplayGraphical}

// Valid reports whether d is one of the known displays.
func (d VMDisplay) Valid() bool {
	return slices.Contains(allVMDisplays, d)
}

// VMAccel selects how the guest CPU runs.
type VMAccel string

const (
	// VMAccelKVM runs the guest on the host CPU through KVM.
	VMAccelKVM VMAccel = "kvm"
	// VMAccelEmulated runs the guest under QEMU's TCG emulator, for a
	// target that expects a specific CPU model.
	VMAccelEmulated VMAccel = "emulated"
)

// DefaultVMAccel is the acceleration of a VM whose spec names none.
const DefaultVMAccel = VMAccelKVM

// allVMAccels lists every VMAccel value.
var allVMAccels = []VMAccel{VMAccelKVM, VMAccelEmulated}

// Valid reports whether a is one of the known accelerations.
func (a VMAccel) Valid() bool {
	return slices.Contains(allVMAccels, a)
}

// VMArch is the guest architecture, which picks the QEMU system binary.
type VMArch string

const (
	// VMArchAMD64 is a 64-bit x86 guest (qemu-system-x86_64).
	VMArchAMD64 VMArch = "x86_64"
	// VMArchI386 is a 32-bit x86 guest (qemu-system-i386).
	VMArchI386 VMArch = "i386"
)

// DefaultVMArch is the architecture of a VM whose spec names none.
const DefaultVMArch = VMArchAMD64

// allVMArchs lists every VMArch value.
var allVMArchs = []VMArch{VMArchAMD64, VMArchI386}

// Valid reports whether a is one of the known architectures.
func (a VMArch) Valid() bool {
	return slices.Contains(allVMArchs, a)
}

// Firmware selects the guest firmware a VM boots with.
type Firmware string

const (
	// FirmwareUEFI boots with UEFI firmware.
	FirmwareUEFI Firmware = "uefi"
	// FirmwareBIOS boots with BIOS firmware.
	FirmwareBIOS Firmware = "bios"
)

// allFirmwares lists every Firmware value.
var allFirmwares = []Firmware{FirmwareUEFI, FirmwareBIOS}

// Valid reports whether f is one of the known firmware kinds.
func (f Firmware) Valid() bool {
	return slices.Contains(allFirmwares, f)
}

// VMReady is a VM's readiness probe.
type VMReady struct {
	Port int
}

// OpenPLCSource is a validated openplc node spec. IO maps each signal name to
// the IEC 61131-3 located variable it lives at (%ID0, %QX0.1, ...); Inputs
// are pulled from the field bus into the PLC and Outputs pushed from it every
// Step (zero for the host's default).
type OpenPLCSource struct {
	Program string
	IO      map[string]string
	Inputs  []string
	Outputs []string
	Step    time.Duration
}

// ReadSignals returns the field-bus signals n reads: a plant's actuators, a
// controller's or an openplc node's inputs.
func (n Node) ReadSignals() []string {
	switch {
	case n.Plant != nil:
		return n.Plant.Actuators
	case n.Controller != nil:
		return n.Controller.Inputs
	case n.OpenPLC != nil:
		return n.OpenPLC.Inputs
	}
	return nil
}

// WrittenSignals returns the field-bus signals n writes: a plant's sensors, a
// controller's or an openplc node's outputs.
func (n Node) WrittenSignals() []string {
	switch {
	case n.Plant != nil:
		return n.Plant.Sensors
	case n.Controller != nil:
		return n.Controller.Outputs
	case n.OpenPLC != nil:
		return n.OpenPLC.Outputs
	}
	return nil
}

// RunsNodeRunner reports whether n runs the node-runner's loop: a plant, a
// controller, or an openplc node with an io map, whose bridge runs the loop
// inside the PLC runtime.
func (n Node) RunsNodeRunner() bool {
	switch n.Runtime {
	case RuntimePlant, RuntimeController:
		return true
	case RuntimeOpenPLC:
		return n.OpenPLC != nil && len(n.OpenPLC.IO) > 0
	}
	return false
}

// Plant is a validated physical-process spec. Only a device plant is written
// with its Sensors and Actuators: domain/nodesignals reads those of a script or
// an FMU before a deploy.
type Plant struct {
	Script    string
	FMU       string
	Device    string
	Sensors   []string
	Actuators []string
	Step      time.Duration
}

// Controller is a validated control-logic spec. domain/nodesignals reads its
// Inputs and Outputs from the script before a deploy.
type Controller struct {
	Script  string
	Inputs  []string
	Outputs []string
	Step    time.Duration
}

// ImageSource is where a node's container image comes from.
type ImageSource struct {
	Ref      string
	Build    *ImageBuild
	Packages *ImagePackages
}

// Display renders the source for a status snapshot: the reference, "build",
// "packages", or "" for none.
func (s *ImageSource) Display() string {
	switch {
	case s == nil:
		return ""
	case s.Ref != "":
		return s.Ref
	case s.Build != nil:
		return "build"
	case s.Packages != nil:
		return "packages"
	default:
		return ""
	}
}

// ImageBuild builds a node's image from a Dockerfile the author writes, with
// no build context: run-time files are mounted through Binds.
type ImageBuild struct {
	Dockerfile string `yaml:"dockerfile,omitempty"`
}

// ImagePackages layers extra packages on a base image.
type ImagePackages struct {
	Base string   `yaml:"base,omitempty"`
	Apt  []string `yaml:"apt,omitempty"`
	Pip  []string `yaml:"pip,omitempty"`
}

// ProtocolBinding ties a node to a protocol instance. The Config keys its
// protocol marks Secret hold credentials.
type ProtocolBinding struct {
	Protocol string            `yaml:"protocol,omitempty"`
	Role     string            `yaml:"role,omitempty"`
	Config   map[string]string `yaml:"config,omitempty" secret:"config"`
	Signals  map[string]string `yaml:"signals,omitempty"`
}

// FindNode returns the node of nodes named name.
func FindNode(nodes []Node, name string) (Node, bool) {
	i := slices.IndexFunc(nodes, func(n Node) bool { return n.Name == name })
	if i < 0 {
		return Node{}, false
	}
	return nodes[i], true
}
