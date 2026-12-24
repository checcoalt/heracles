package scenario

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// The raw types mirror scenario.yaml field by field as the YAML decoder sees
// it; validation turns them into the schema types. This file also holds the
// decode entry points.

// rawScenario mirrors the on-disk YAML shape before validation.
type rawScenario struct {
	ID          string       `yaml:"id,omitempty"`
	Name        string       `yaml:"name,omitempty"`
	Description string       `yaml:"description,omitempty"`
	Icon        string       `yaml:"icon,omitempty"`
	Signals     []rawSignal  `yaml:"signals,omitempty"`
	Nodes       []placedNode `yaml:"nodes,omitempty"`
	Links       []rawLink    `yaml:"links,omitempty"`
	Buses       []rawBus     `yaml:"buses,omitempty"`
	// Layout maps a node's name to its canvas-only screen position; see
	// Scenario.Layout.
	Layout map[string]rawNodeLayout `yaml:"layout,omitempty"`
	// BusLayout maps a bus's name to its canvas-only screen position; see
	// Scenario.BusLayout.
	BusLayout map[string]rawBusLayout `yaml:"bus_layout,omitempty"`
	// Annotations is the canvas drawing layer; see Scenario.Annotations.
	Annotations []rawAnnotation `yaml:"annotations,omitempty"`
}

// These are written on disk exactly as the schema holds them.
type (
	rawBusLayout          = schema.BusLayout
	rawRouteRule          = schema.RouteRule
	rawDnatRule           = schema.DnatRule
	rawRateLimitRule      = schema.RateLimitRule
	rawWireguardPeer      = schema.WireguardPeer
	rawRIPInterface       = schema.RIPInterface
	rawRIPngInterface     = schema.RIPngInterface
	rawVlanRule           = schema.VlanRule
	rawMirrorRule         = schema.MirrorRule
	rawForwardAllowRule   = schema.ForwardAllowRule
	rawModelProvider      = schema.ModelProvider
	rawAnnotation         = schema.Annotation
	rawNodeLayout         = schema.NodeLayout
	rawResources          = schema.Resources
	rawContainerSecurity  = schema.ContainerSecurity
	rawEgress             = schema.Egress
	rawProxy              = schema.ProxyConfig
	rawDNS                = schema.DNSConfig
	rawVpnConfig          = schema.VpnConfig
	rawHardwareSpec       = schema.HardwareSpec
	rawUI                 = schema.NodeUI
	rawImageBuild         = schema.ImageBuild
	rawImagePackages      = schema.ImagePackages
	rawSeedFile           = schema.SeedFile
	rawProtocolBinding    = schema.ProtocolBinding
	rawCANBus             = schema.CANBus
	rawRadioSecurity      = schema.RadioSecurity
	rawEnterpriseSecurity = schema.EnterpriseSecurity
	rawEndpoint           = schema.Endpoint
	rawSignal             = schema.Signal
)

// rawNode mirrors one node as scenario.yaml writes it, and a node type file,
// which is a node without the parts each placed node has of its own.
type rawNode struct {
	ID             string                `yaml:"id,omitempty"`
	Name           string                `yaml:"name,omitempty"`
	Type           string                `yaml:"type,omitempty"`
	Runtime        string                `yaml:"runtime,omitempty"`
	Image          *rawImage             `yaml:"image,omitempty"`
	Cmd            []string              `yaml:"cmd,omitempty"`
	Script         string                `yaml:"script,omitempty"`
	NetworkDevice  *rawNetworkDevice     `yaml:"network_device,omitempty"`
	Env            []string              `yaml:"env,omitempty"`
	Binds          []string              `yaml:"binds,omitempty"`
	SeedFiles      []rawSeedFile         `yaml:"seed_files,omitempty"`
	PublishedPorts []string              `yaml:"published_ports,omitempty"`
	Plant          *rawPlant             `yaml:"plant,omitempty"`
	Controller     *rawController        `yaml:"controller,omitempty"`
	VM             *rawVM                `yaml:"vm,omitempty"`
	OpenPLC        *rawOpenPLC           `yaml:"openplc,omitempty"`
	Hardware       *rawHardwareSpec      `yaml:"hardware,omitempty"`
	Protocols      []rawProtocolBinding  `yaml:"protocols,omitempty"`
	UI             *rawUI                `yaml:"ui,omitempty"`
	URL            string                `yaml:"url,omitempty"`
	Interfaces     []rawInterface        `yaml:"interfaces,omitempty"`
	Gateway        string                `yaml:"gateway,omitempty"`
	Category       string                `yaml:"category,omitempty"`
	Resources      *rawResources         `yaml:"resources,omitempty"`
	Security       *rawContainerSecurity `yaml:"security,omitempty"`
	Egress         *rawEgress            `yaml:"egress,omitempty"`
	Resolver       string                `yaml:"resolver,omitempty"`
	Actor          bool                  `yaml:"actor,omitempty"`
	ModelProviders []rawModelProvider    `yaml:"model_providers,omitempty"`
	Proxy          *rawProxy             `yaml:"proxy,omitempty"`
	DNS            *rawDNS               `yaml:"dns,omitempty"`
}

// rawNetworkDevice is the raw mirror of NetworkDeviceConfig.
type rawNetworkDevice struct {
	Vlans        []rawVlanRule         `yaml:"vlans,omitempty"`
	STP          bool                  `yaml:"stp,omitempty"`
	Mirrors      []rawMirrorRule       `yaml:"mirrors,omitempty"`
	Router       bool                  `yaml:"router,omitempty"`
	Routes       []rawRouteRule        `yaml:"routes,omitempty"`
	NAT          string                `yaml:"nat,omitempty"`
	Dnat         []rawDnatRule         `yaml:"dnat,omitempty"`
	ForwardAllow []rawForwardAllowRule `yaml:"forward_allow,omitempty"`
	RateLimit    []rawRateLimitRule    `yaml:"rate_limit,omitempty"`
	Firewall     bool                  `yaml:"firewall,omitempty"`
	LogDrops     bool                  `yaml:"log_drops,omitempty"`
	VPN          *rawVpnConfig         `yaml:"vpn,omitempty"`
	Routing      *rawRouting           `yaml:"routing,omitempty"`
	CustomLines  []string              `yaml:"custom_lines,omitempty"`
}

// rawRouting mirrors network_device.routing. Numeric fields are int64 so an
// out-of-range value reaches validation instead of failing the decode.
type rawRouting struct {
	RouterID string    `yaml:"router_id,omitempty"`
	OSPF     *rawOSPF  `yaml:"ospf,omitempty"`
	OSPF6    *rawOSPF6 `yaml:"ospf6,omitempty"`
	BGP      *rawBGP   `yaml:"bgp,omitempty"`
	RIP      *rawRIP   `yaml:"rip,omitempty"`
	RIPng    *rawRIPng `yaml:"ripng,omitempty"`
	ISIS     *rawISIS  `yaml:"isis,omitempty"`
	VRRP     []rawVRRP `yaml:"vrrp,omitempty"`
}

// rawVRRP mirrors one routing.vrrp instance. Preempt is a pointer because it
// defaults to true: absent and false must stay distinguishable.
type rawVRRP struct {
	Iface      string   `yaml:"iface,omitempty"`
	VRID       int64    `yaml:"vrid,omitempty"`
	VirtualIPs []string `yaml:"virtual_ips,omitempty"`
	Priority   int64    `yaml:"priority,omitempty"`
	Preempt    *bool    `yaml:"preempt,omitempty"`
	Version    int64    `yaml:"version,omitempty"`
}

// rawOSPF mirrors routing.ospf.
type rawOSPF struct {
	Interfaces   []rawOSPFInterface `yaml:"interfaces,omitempty"`
	Auth         *rawOSPFAuth       `yaml:"auth,omitempty"`
	Redistribute []string           `yaml:"redistribute,omitempty"`
}

// rawOSPFInterface mirrors one OSPF interface, shared by OSPFv2 and OSPFv3.
type rawOSPFInterface struct {
	Iface   string `yaml:"iface,omitempty"`
	Area    string `yaml:"area,omitempty"`
	Cost    int64  `yaml:"cost,omitempty"`
	Passive bool   `yaml:"passive,omitempty"`
	Network string `yaml:"network,omitempty"`
}

// rawOSPFAuth mirrors the OSPFv2 authentication block.
type rawOSPFAuth struct {
	KeyID int64  `yaml:"key_id,omitempty"`
	Key   string `yaml:"key,omitempty"`
}

// rawOSPF6 mirrors routing.ospf6.
type rawOSPF6 struct {
	Interfaces   []rawOSPFInterface `yaml:"interfaces,omitempty"`
	Auth         *rawOSPF6Auth      `yaml:"auth,omitempty"`
	Redistribute []string           `yaml:"redistribute,omitempty"`
}

// rawOSPF6Auth mirrors the OSPFv3 authentication block.
type rawOSPF6Auth struct {
	KeyID     int64  `yaml:"key_id,omitempty"`
	Algorithm string `yaml:"algorithm,omitempty"`
	Key       string `yaml:"key,omitempty"`
}

// rawPasswordAuth mirrors the password block RIP and IS-IS share.
type rawPasswordAuth struct {
	Mode string `yaml:"mode,omitempty"`
	Key  string `yaml:"key,omitempty"`
}

// rawRIP mirrors routing.rip.
type rawRIP struct {
	Interfaces   []rawRIPInterface `yaml:"interfaces,omitempty"`
	Auth         *rawPasswordAuth  `yaml:"auth,omitempty"`
	Redistribute []string          `yaml:"redistribute,omitempty"`
}

// rawRIPng mirrors routing.ripng.
type rawRIPng struct {
	Interfaces   []rawRIPngInterface `yaml:"interfaces,omitempty"`
	Redistribute []string            `yaml:"redistribute,omitempty"`
}

// rawISIS mirrors routing.isis.
type rawISIS struct {
	NET          string             `yaml:"net,omitempty"`
	Level        string             `yaml:"level,omitempty"`
	Interfaces   []rawISISInterface `yaml:"interfaces,omitempty"`
	Auth         *rawPasswordAuth   `yaml:"auth,omitempty"`
	Redistribute []string           `yaml:"redistribute,omitempty"`
}

// rawISISInterface mirrors one IS-IS interface.
type rawISISInterface struct {
	Iface   string `yaml:"iface,omitempty"`
	Metric  int64  `yaml:"metric,omitempty"`
	Passive bool   `yaml:"passive,omitempty"`
	Network string `yaml:"network,omitempty"`
}

// rawBGP mirrors routing.bgp.
type rawBGP struct {
	ASN          int64            `yaml:"asn,omitempty"`
	Neighbors    []rawBGPNeighbor `yaml:"neighbors,omitempty"`
	Networks     []string         `yaml:"networks,omitempty"`
	Redistribute []string         `yaml:"redistribute,omitempty"`
}

// rawBGPNeighbor mirrors one BGP neighbor.
type rawBGPNeighbor struct {
	Address     string   `yaml:"address,omitempty"`
	RemoteASN   int64    `yaml:"remote_asn,omitempty"`
	Password    string   `yaml:"password,omitempty"`
	PrefixesIn  []string `yaml:"prefixes_in,omitempty"`
	PrefixesOut []string `yaml:"prefixes_out,omitempty"`
	MaxPrefix   int64    `yaml:"max_prefix,omitempty"`
}

// rawImage is the on-disk image source. It accepts a bare string (a shorthand for
// a prebuilt ref) or a mapping with one of ref / build / packages.
type rawImage struct {
	Ref      string            `yaml:"ref,omitempty"`
	Build    *rawImageBuild    `yaml:"build,omitempty"`
	Packages *rawImagePackages `yaml:"packages,omitempty"`
}

// UnmarshalYAML accepts either a scalar (image: "alpine:3.20", the ref shorthand)
// or a mapping (image: { ref|build|packages }).
func (ri *rawImage) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		ri.Ref = value.Value
		return nil
	}
	type plain rawImage // a distinct type to avoid recursing into this method
	var p plain
	if err := decodeStrict(value, &p); err != nil {
		return err
	}
	*ri = rawImage(p)
	return nil
}

// decodeStrict decodes a mapping node into out, rejecting any key the target
// has no field for (yaml.Node.Decode ignores KnownFields).
func decodeStrict(value *yaml.Node, out any) error {
	data, err := yaml.Marshal(value)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// rawPlant is the on-disk plant spec.
type rawPlant struct {
	Script    string   `yaml:"script,omitempty"`
	FMU       string   `yaml:"fmu,omitempty"`
	Device    string   `yaml:"device,omitempty"`
	Sensors   []string `yaml:"sensors,omitempty"`
	Actuators []string `yaml:"actuators,omitempty"`
	Step      string   `yaml:"step,omitempty"`
}

// rawController is the on-disk controller spec.
type rawController struct {
	Script  string   `yaml:"script,omitempty"`
	Inputs  []string `yaml:"inputs,omitempty"`
	Outputs []string `yaml:"outputs,omitempty"`
	Step    string   `yaml:"step,omitempty"`
}

// rawVM is the on-disk vm source.
type rawVM struct {
	Disk       string     `yaml:"disk,omitempty"`
	CPU        int        `yaml:"cpu,omitempty"`
	MemoryMiB  int        `yaml:"memory_mib,omitempty"`
	Firmware   string     `yaml:"firmware,omitempty"`
	NIC        string     `yaml:"nic,omitempty"`
	Ready      rawVMReady `yaml:"ready,omitempty"`
	USBImage   string     `yaml:"usb_image,omitempty"`
	Boot       string     `yaml:"boot,omitempty"`
	KernelArgs string     `yaml:"kernel_args,omitempty"`
	Initrd     string     `yaml:"initrd,omitempty"`
	DiskBus    string     `yaml:"disk_bus,omitempty"`
	Display    string     `yaml:"display,omitempty"`
	Accel      string     `yaml:"accel,omitempty"`
	CPUModel   string     `yaml:"cpu_model,omitempty"`
	Arch       string     `yaml:"arch,omitempty"`
}

// rawVMReady is the vm readiness probe.
type rawVMReady struct {
	Port int `yaml:"port,omitempty"`
}

// rawOpenPLC is the on-disk OpenPLC program source and io map.
type rawOpenPLC struct {
	Program string            `yaml:"program,omitempty"`
	IO      map[string]string `yaml:"io,omitempty"`
	Inputs  []string          `yaml:"inputs,omitempty"`
	Outputs []string          `yaml:"outputs,omitempty"`
	Step    string            `yaml:"step,omitempty"`
}

// rawLink is one on-disk link with its two endpoints and conditioning.
type rawLink struct {
	Endpoints    []rawEndpoint        `yaml:"endpoints,omitempty"`
	Conditioning *rawLinkConditioning `yaml:"conditioning,omitempty"`
}

// rawLinkConditioning is a wired link's on-disk conditioning, one block per
// direction; an absent block is a clean direction.
type rawLinkConditioning struct {
	AToB *rawConditioning `yaml:"a_to_b,omitempty"`
	BToA *rawConditioning `yaml:"b_to_a,omitempty"`
}

// rawConditioning is one direction's on-disk conditioning: durations as Go
// duration strings, loss and corrupt as percentages, rate in bits per second.
type rawConditioning struct {
	Delay   string  `yaml:"delay,omitempty"`
	Jitter  string  `yaml:"jitter,omitempty"`
	Loss    float64 `yaml:"loss,omitempty"`
	Corrupt float64 `yaml:"corrupt,omitempty"`
	Rate    uint64  `yaml:"rate,omitempty"`
}

// rawBus is one on-disk shared medium (a CAN bus).
type rawBus struct {
	Name    string     `yaml:"name,omitempty"`
	Kind    string     `yaml:"kind,omitempty"`
	Members []string   `yaml:"members,omitempty"`
	CAN     *rawCANBus `yaml:"can,omitempty"`
}

// rawInterface is one on-disk network interface of a node; a radio block makes
// it wireless.
type rawInterface struct {
	Name    string    `yaml:"name,omitempty"`
	Address string    `yaml:"address,omitempty"`
	MAC     string    `yaml:"mac,omitempty"`
	Radio   *rawRadio `yaml:"radio,omitempty"`
}

// rawRadio is the on-disk 802.11 configuration of a wireless interface.
type rawRadio struct {
	Port         string            `yaml:"port,omitempty"`
	Role         string            `yaml:"role,omitempty"`
	SSID         string            `yaml:"ssid,omitempty"`
	FrequencyMHz float64           `yaml:"frequency_mhz,omitempty"`
	Security     *rawRadioSecurity `yaml:"security,omitempty"`
	Bridge       string            `yaml:"bridge,omitempty"`
	HiddenSSID   bool              `yaml:"hidden_ssid,omitempty"`
	MACAllowlist []string          `yaml:"mac_allowlist,omitempty"`
	MACDenylist  []string          `yaml:"mac_denylist,omitempty"`
}

// Parse decodes and validates a descriptor whose nodes name no type; unknown
// fields are refused.
func Parse(data []byte) (*schema.Scenario, error) {
	d, err := DecodeDescriptor(data, nil)
	if err != nil {
		return nil, err
	}
	return d.Scenario()
}

// decodeScenario decodes a descriptor into its raw shape, rejecting unknown
// fields.
func decodeScenario(data []byte) (rawScenario, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	var raw rawScenario
	if err := dec.Decode(&raw); err != nil {
		return rawScenario{}, fmt.Errorf("parse scenario: %w", err)
	}
	return raw, readConfigured(data, raw.Nodes)
}

// decodeNodeType decodes a node type file (a reusable node definition, without a
// name or links) into a raw node, rejecting unknown fields.
func decodeNodeType(data []byte) (rawNode, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	var rn rawNode
	if err := dec.Decode(&rn); err != nil {
		return rawNode{}, fmt.Errorf("parse node type: %w", err)
	}
	return rn, nil
}
