package scenario

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// The raw types mirror scenario.yaml field by field as the YAML decoder sees
// it; validation turns them into the schema types. This file also holds the
// decode entry points and node-type resolution.

// rawScenario mirrors the on-disk YAML shape before validation.
type rawScenario struct {
	ID          string      `yaml:"id,omitempty"`
	Name        string      `yaml:"name,omitempty"`
	Description string      `yaml:"description,omitempty"`
	Icon        string      `yaml:"icon,omitempty"`
	Signals     []rawSignal `yaml:"signals,omitempty"`
	Nodes       []rawNode   `yaml:"nodes,omitempty"`
	Links       []rawLink   `yaml:"links,omitempty"`
	Buses       []rawBus    `yaml:"buses,omitempty"`
	// Layout maps a node's name to its canvas-only screen position; see
	// Scenario.Layout.
	Layout map[string]rawNodeLayout `yaml:"layout,omitempty"`
	// BusLayout maps a bus's name to its canvas-only screen position; see
	// Scenario.BusLayout.
	BusLayout map[string]rawBusLayout `yaml:"bus_layout,omitempty"`
	// Annotations is the canvas drawing layer; see Scenario.Annotations.
	Annotations []rawAnnotation `yaml:"annotations,omitempty"`
}

// rawAnnotation mirrors one canvas drawing-layer shape on disk; see
// scenario.Annotation for why every kind's fields sit on one flat struct.
type rawAnnotation struct {
	ID           string   `yaml:"id,omitempty"`
	Kind         string   `yaml:"kind,omitempty"`
	X            float64  `yaml:"x,omitempty"`
	Y            float64  `yaml:"y,omitempty"`
	W            float64  `yaml:"w,omitempty"`
	H            float64  `yaml:"h,omitempty"`
	X1           float64  `yaml:"x1,omitempty"`
	Y1           float64  `yaml:"y1,omitempty"`
	X2           float64  `yaml:"x2,omitempty"`
	Y2           float64  `yaml:"y2,omitempty"`
	Color        string   `yaml:"color,omitempty"`
	Label        string   `yaml:"label,omitempty"`
	Sublabel     string   `yaml:"sublabel,omitempty"`
	Text         string   `yaml:"text,omitempty"`
	Path         string   `yaml:"path,omitempty"`
	AspectRatio  float64  `yaml:"aspect_ratio,omitempty"`
	Dashed       bool     `yaml:"dashed,omitempty"`
	DoubleHeaded bool     `yaml:"double_headed,omitempty"`
	Protocol     string   `yaml:"protocol,omitempty"`
	BendX        *float64 `yaml:"bend_x,omitempty"`
	BendY        *float64 `yaml:"bend_y,omitempty"`
	Geometry     string   `yaml:"geometry,omitempty"`
	Filled       bool     `yaml:"filled,omitempty"`
	// The fields below came after the first format: each is omitted when
	// unset, so a descriptor that uses none is written as before.
	StartAnchor *rawAnnotationAnchor `yaml:"start_anchor,omitempty"`
	EndAnchor   *rawAnnotationAnchor `yaml:"end_anchor,omitempty"`
	Locked      bool                 `yaml:"locked,omitempty"`
	Alt         string               `yaml:"alt,omitempty"`
}

// rawAnnotationAnchor is an arrow end's on-disk attachment to a node side.
type rawAnnotationAnchor struct {
	Node string `yaml:"node"`
	Side string `yaml:"side"`
}

// rawBusLayout is a bus trunk's on-disk canvas screen position.
type rawBusLayout struct {
	X float64 `yaml:"x,omitempty"`
	Y float64 `yaml:"y,omitempty"`
}

// rawNodeLayout is a node's on-disk canvas screen position.
type rawNodeLayout struct {
	X          float64              `yaml:"x,omitempty"`
	Y          float64              `yaml:"y,omitempty"`
	Interfaces []rawInterfaceLayout `yaml:"interfaces,omitempty"`
}

// rawInterfaceLayout is where the canvas draws one declared interface.
type rawInterfaceLayout struct {
	Name      string `yaml:"name,omitempty"`
	Placement string `yaml:"placement,omitempty"`
	Bus       string `yaml:"bus,omitempty"`
}

// rawNode mirrors one node as scenario.yaml writes it. Overridable lists and
// url are pointers so an explicit empty value (clear) stays distinct from an
// absent key (inherit the type's).
type rawNode struct {
	ID             string                `yaml:"id,omitempty"`
	Name           string                `yaml:"name,omitempty"`
	Type           string                `yaml:"type,omitempty"`
	Runtime        string                `yaml:"runtime,omitempty"`
	Image          *rawImage             `yaml:"image,omitempty"`
	Cmd            *[]string             `yaml:"cmd,omitempty"`
	Script         string                `yaml:"script,omitempty"`
	NetworkDevice  *rawNetworkDevice     `yaml:"network_device,omitempty"`
	Env            []string              `yaml:"env,omitempty"`
	Binds          *[]string             `yaml:"binds,omitempty"`
	SeedFiles      *[]rawSeedFile        `yaml:"seed_files,omitempty"`
	PublishedPorts *[]string             `yaml:"published_ports,omitempty"`
	Plant          *rawPlant             `yaml:"plant,omitempty"`
	Controller     *rawController        `yaml:"controller,omitempty"`
	VM             *rawVM                `yaml:"vm,omitempty"`
	OpenPLC        *rawOpenPLC           `yaml:"openplc,omitempty"`
	Hardware       *rawHardwareSpec      `yaml:"hardware,omitempty"`
	Protocols      *[]rawProtocolBinding `yaml:"protocols,omitempty"`
	UI             *rawUI                `yaml:"ui,omitempty"`
	URL            *string               `yaml:"url,omitempty"`
	Interfaces     *[]rawInterface       `yaml:"interfaces,omitempty"`
	Gateway        string                `yaml:"gateway,omitempty"`
	Category       string                `yaml:"category,omitempty"`
	PackageCatalog *rawPackageCatalog    `yaml:"package_catalog,omitempty"`
	Resources      *rawResources         `yaml:"resources,omitempty"`
	Security       *rawContainerSecurity `yaml:"security,omitempty"`
	Egress         *rawEgress            `yaml:"egress,omitempty"`
	Resolver       string                `yaml:"resolver,omitempty"`
	Actor          bool                  `yaml:"actor,omitempty"`
	ModelProviders *[]rawModelProvider   `yaml:"model_providers,omitempty"`
	Proxy          *rawProxy             `yaml:"proxy,omitempty"`
	DNS            *rawDNS               `yaml:"dns,omitempty"`

	// resolved marks a node whose `type:` reference was merged in by
	// resolveTypes; it is never serialized.
	resolved bool `yaml:"-"`
}

// items returns the elements of an overridable list field, treating absent
// and empty alike.
func items[T any](list *[]T) []T {
	if list == nil {
		return nil
	}
	return *list
}

// listOf returns a pointer to items, or nil when items is nil, so a value
// converted back to its raw form keeps "absent" distinct from "empty".
func listOf[T any](values []T) *[]T {
	if values == nil {
		return nil
	}
	return &values
}

// stringOf returns a pointer to value, or nil when it is empty, so an unset
// string is written as an absent key (inherit) rather than an explicit "".
func stringOf(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// rawResources is the raw mirror of Resources.
type rawResources struct {
	CPU       float64 `yaml:"cpu,omitempty"`
	MemoryMiB int     `yaml:"memory_mib,omitempty"`
	CPUSet    string  `yaml:"cpuset,omitempty"`
}

// rawContainerSecurity is the raw mirror of ContainerSecurity; its pointer
// and slice fields are nil when absent, so an authored value overrides the
// secure default.
type rawContainerSecurity struct {
	User           string              `yaml:"user,omitempty"`
	ReadonlyRootfs bool                `yaml:"readonly_rootfs,omitempty"`
	SecurityOpt    []string            `yaml:"security_opt,omitempty"`
	PidsLimit      *int64              `yaml:"pids_limit,omitempty"`
	CapAdd         []schema.Capability `yaml:"cap_add,omitempty"`
	UsernsMode     string              `yaml:"userns_mode,omitempty"`
	// AllowNewPrivileges is a pointer so an authored false stays distinct from absent.
	AllowNewPrivileges *bool `yaml:"allow_new_privileges,omitempty"`
}

// rawEgress is the raw mirror of Egress.
type rawEgress struct {
	Mode  string   `yaml:"mode,omitempty"`
	Allow []string `yaml:"allow,omitempty"`
}

// rawProxy is the raw mirror of ProxyConfig.
type rawProxy struct {
	Upstream string `yaml:"upstream,omitempty"`
	Ports    []int  `yaml:"ports,omitempty"`
}

// rawModelProvider is the raw mirror of ModelProvider.
type rawModelProvider struct {
	Name      string `yaml:"name,omitempty"`
	BaseURL   string `yaml:"base_url,omitempty"`
	Model     string `yaml:"model,omitempty"`
	APIKey    string `yaml:"api_key,omitempty"`
	ExportKey bool   `yaml:"export_key,omitempty"`
	// AllowInsecureHTTP is ModelProvider.AllowInsecureHTTP.
	AllowInsecureHTTP bool `yaml:"allow_insecure_http,omitempty"`
}

// rawDNS is the raw mirror of DNSConfig.
type rawDNS struct {
	Records map[string]string `yaml:"records,omitempty"`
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

// rawRIPInterface mirrors one RIP interface.
type rawRIPInterface struct {
	Iface   string `yaml:"iface,omitempty"`
	Passive bool   `yaml:"passive,omitempty"`
}

// rawRIPng mirrors routing.ripng.
type rawRIPng struct {
	Interfaces   []rawRIPngInterface `yaml:"interfaces,omitempty"`
	Redistribute []string            `yaml:"redistribute,omitempty"`
}

// rawRIPngInterface mirrors one RIPng interface.
type rawRIPngInterface struct {
	Iface string `yaml:"iface,omitempty"`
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

// rawVlanRule mirrors one network_device.vlans entry.
type rawVlanRule struct {
	Iface     string           `yaml:"iface,omitempty"`
	Mode      string           `yaml:"mode,omitempty"`
	VlanIDs   []int            `yaml:"vlan_ids,omitempty"`
	Addresses []rawVlanAddress `yaml:"addresses,omitempty"`
}

// rawVlanAddress mirrors one per-VLAN interface address.
type rawVlanAddress struct {
	VlanID  int    `yaml:"vlan_id,omitempty"`
	Address string `yaml:"address,omitempty"`
}

// rawRouteRule mirrors one static route.
type rawRouteRule struct {
	Destination string `yaml:"destination,omitempty"`
	Via         string `yaml:"via,omitempty"`
}

// rawDnatRule mirrors one destination NAT rule.
type rawDnatRule struct {
	Port     int    `yaml:"port,omitempty"`
	DestIP   string `yaml:"dest_ip,omitempty"`
	DestPort int    `yaml:"dest_port,omitempty"`
}

// rawForwardAllowRule mirrors one forward_allow firewall rule.
type rawForwardAllowRule struct {
	InIface  string `yaml:"in_iface,omitempty"`
	OutIface string `yaml:"out_iface,omitempty"`
	Protocol string `yaml:"protocol,omitempty"`
	SrcIP    string `yaml:"src_ip,omitempty"`
	DstIP    string `yaml:"dst_ip,omitempty"`
	DstPort  int    `yaml:"dst_port,omitempty"`
	SrcMAC   string `yaml:"src_mac,omitempty"`
}

// rawRateLimitRule mirrors one interface rate limit.
type rawRateLimitRule struct {
	Iface string `yaml:"iface,omitempty"`
	Rate  string `yaml:"rate,omitempty"`
}

// rawMirrorRule mirrors one port mirror.
type rawMirrorRule struct {
	From      string `yaml:"from,omitempty"`
	To        string `yaml:"to,omitempty"`
	Direction string `yaml:"direction,omitempty"`
}

// rawWireguardPeer mirrors one WireGuard peer.
type rawWireguardPeer struct {
	PublicKey           string `yaml:"public_key,omitempty"`
	AllowedIPs          string `yaml:"allowed_ips,omitempty"`
	Endpoint            string `yaml:"endpoint,omitempty"`
	PersistentKeepalive int    `yaml:"persistent_keepalive,omitempty"`
}

// rawVpnConfig mirrors network_device.vpn, a WireGuard interface.
type rawVpnConfig struct {
	ListenPort int                `yaml:"listen_port,omitempty"`
	Address    string             `yaml:"address,omitempty"`
	PrivateKey string             `yaml:"private_key,omitempty"`
	Peers      []rawWireguardPeer `yaml:"peers,omitempty"`
}

// rawHardwareSpec is a node's on-disk hardware attachment; Port is a logical
// name the host's config.toml maps to real hardware.
type rawHardwareSpec struct {
	Kind string `yaml:"kind,omitempty"`
	Port string `yaml:"port,omitempty"`
	Mode string `yaml:"mode,omitempty"`
}

// rawUI is presentational metadata a node or node type may carry (icon,
// label, description); it never affects deployment.
type rawUI struct {
	Icon        string `yaml:"icon,omitempty"`
	Label       string `yaml:"label,omitempty"`
	Description string `yaml:"description,omitempty"`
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

// rawImageBuild is the on-disk Dockerfile build source.
type rawImageBuild struct {
	Dockerfile string `yaml:"dockerfile,omitempty"`
}

// rawImagePackages is the on-disk base-plus-packages image source.
type rawImagePackages struct {
	Base string   `yaml:"base,omitempty"`
	Apt  []string `yaml:"apt,omitempty"`
	Pip  []string `yaml:"pip,omitempty"`
}

// rawPackageCatalog is the on-disk suggested-package catalog of a buildable
// node type, packages nested per category; toCatalog flattens it.
type rawPackageCatalog struct {
	Version    int                  `yaml:"version,omitempty"`
	Categories []rawPackageCategory `yaml:"categories,omitempty"`
}

// rawPackageCategory is one catalog category with its apt and pip packages.
type rawPackageCategory struct {
	ID    string            `yaml:"id,omitempty"`
	Label string            `yaml:"label,omitempty"`
	Apt   []rawPackageEntry `yaml:"apt,omitempty"`
	Pip   []rawPackageEntry `yaml:"pip,omitempty"`
}

// rawPackageEntry is one catalog package: a bare name, or a mapping when it
// is selected by default or needs capabilities.
type rawPackageEntry struct {
	Name        string              `yaml:"name,omitempty"`
	Default     bool                `yaml:"default,omitempty"`
	RequiresCap []schema.Capability `yaml:"requires_cap,omitempty"`
}

// UnmarshalYAML accepts a bare package name or a strict mapping.
func (e *rawPackageEntry) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		return value.Decode(&e.Name)
	}
	type plain rawPackageEntry
	var p plain
	if err := decodeStrict(value, &p); err != nil {
		return err
	}
	*e = rawPackageEntry(p)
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

// rawSeedFile is one seed file as authored: src under the scenario's src/,
// dst an absolute path in the container.
type rawSeedFile struct {
	Src string `yaml:"src"`
	Dst string `yaml:"dst"`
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
	// Kind is the legacy guest OS, read only: validate maps it to the
	// launch traits and a save never writes it back.
	Kind string `yaml:"kind,omitempty"`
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

// rawProtocolBinding is one on-disk protocol binding.
type rawProtocolBinding struct {
	Protocol string            `yaml:"protocol,omitempty"`
	Role     string            `yaml:"role,omitempty"`
	Config   map[string]string `yaml:"config,omitempty"`
	Signals  map[string]string `yaml:"signals,omitempty"`
}

// rawLink is one on-disk link with its two endpoints and conditioning.
type rawLink struct {
	Endpoints    []rawEndpoint        `yaml:"endpoints,omitempty"`
	RouteOffset  float64              `yaml:"route_offset,omitempty"`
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

// rawCANBus is a CAN bus's on-disk line settings.
type rawCANBus struct {
	Bitrate int `yaml:"bitrate,omitempty"`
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

// rawRadioSecurity is a wireless link's on-disk authentication/encryption
// block. An omitted block is an open network.
type rawRadioSecurity struct {
	Mode       string                 `yaml:"mode,omitempty"`
	Passphrase string                 `yaml:"passphrase,omitempty"`
	Pmf        bool                   `yaml:"pmf,omitempty"`
	Enterprise *rawEnterpriseSecurity `yaml:"enterprise,omitempty"`
}

// rawEnterpriseSecurity is a wireless network's on-disk 802.1X/RADIUS block,
// valid only under wpa2-enterprise/wpa3-enterprise.
type rawEnterpriseSecurity struct {
	RadiusServerAddr   string `yaml:"radius_server_addr,omitempty"`
	RadiusSharedSecret string `yaml:"radius_shared_secret,omitempty"`
	EAPMethod          string `yaml:"eap_method,omitempty"`
	Identity           string `yaml:"identity,omitempty"`
	Password           string `yaml:"password,omitempty"`
	ClientCert         string `yaml:"client_cert,omitempty"`
	ClientKey          string `yaml:"client_key,omitempty"`
	CACert             string `yaml:"ca_cert,omitempty"`
}

// rawEndpoint is one on-disk link endpoint: an interface its node declares.
type rawEndpoint struct {
	Node  string `yaml:"node,omitempty"`
	Iface string `yaml:"iface,omitempty"`
}

// rawSignal is one on-disk signal.
type rawSignal struct {
	ID string `yaml:"id,omitempty"`
}

// Parse decodes and validates a descriptor's grammar without resolving
// types, so it neither follows nor requires a node's `type:` reference;
// unknown fields are refused. A store loads a scenario through
// Descriptor.Resolve, which requires a library type for every node.
func Parse(data []byte) (*schema.Scenario, error) {
	raw, err := decodeScenario(data)
	if err != nil {
		return nil, err
	}
	return raw.validate()
}

// decodeScenario decodes a descriptor into its raw shape, rejecting unknown
// fields, so type resolution can run before validation.
func decodeScenario(data []byte) (rawScenario, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	var raw rawScenario
	if err := dec.Decode(&raw); err != nil {
		return rawScenario{}, fmt.Errorf("parse scenario: %w", err)
	}
	return raw, nil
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

// typeLoader loads a node type by id, returning its raw node, whether it was
// found, and any read or parse error.
type typeLoader func(id string) (rawNode, bool, error)

// resolveTypes overlays every node on the library type it references, so
// validation sees self-contained nodes. Every node comes from a type, and
// never declares its own ui: it inherits its type's.
func (rs rawScenario) resolveTypes(load typeLoader) (rawScenario, error) {
	nodes := append([]rawNode{}, rs.Nodes...)
	for i, rn := range nodes {
		if rn.UI != nil {
			return rawScenario{}, fmt.Errorf("node %q: ui belongs to its node type, not to the scenario", rn.Name)
		}
		if rn.Type == "" {
			return rawScenario{}, fmt.Errorf("node %q has no type: every node comes from a library node type, built-in or custom", rn.Name)
		}
		base, found, err := load(rn.Type)
		if err != nil {
			return rawScenario{}, fmt.Errorf("node %q: %w", rn.Name, err)
		}
		if !found {
			return rawScenario{}, fmt.Errorf("node %q references unknown type %q", rn.Name, rn.Type)
		}
		if base.Type != "" {
			return rawScenario{}, fmt.Errorf("node type %q must not reference another type", rn.Type)
		}
		nodes[i] = mergeRawNode(base, rn)
	}
	rs.Nodes = nodes
	return rs, nil
}

// cachedLoader wraps load so each type id is loaded at most once.
func cachedLoader(load typeLoader) typeLoader {
	type result struct {
		node  rawNode
		found bool
		err   error
	}
	cache := map[string]result{}
	return func(id string) (rawNode, bool, error) {
		r, ok := cache[id]
		if !ok {
			r.node, r.found, r.err = load(id)
			cache[id] = r
		}
		return r.node, r.found, r.err
	}
}

// mergeRawNode overlays an instance node (over) on its type (base): every
// non-zero field of over wins, env merges by key, and the result keeps over's
// id, name and type reference and is marked resolved.
func mergeRawNode(base, over rawNode) rawNode {
	out := base
	outV, overV := reflect.ValueOf(&out).Elem(), reflect.ValueOf(over)
	for i := range overV.NumField() {
		field := overV.Type().Field(i)
		if !field.IsExported() || field.Name == "Env" {
			continue
		}
		if v := overV.Field(i); !v.IsZero() {
			outV.Field(i).Set(v)
		}
	}
	out.ID, out.Name, out.Type, out.resolved = over.ID, over.Name, over.Type, true
	out.Env = mergeEnv(base.Env, over.Env)
	return out
}

// envOverrides returns, in full's order, the entries of the merged env full
// that the instance added or changed relative to the type's base, or nil.
func envOverrides(full, base []string) []string {
	baseByKey := make(map[string]string, len(base))
	for _, entry := range base {
		baseByKey[envKey(entry)] = entry
	}
	var out []string
	for _, entry := range full {
		if baseEntry, ok := baseByKey[envKey(entry)]; !ok || baseEntry != entry {
			out = append(out, entry)
		}
	}
	return out
}

// mergeEnv merges two "KEY=value" environment lists: the base entries kept in
// order, each overridden by an over entry with the same key, and new over keys
// appended.
func mergeEnv(base, over []string) []string {
	if len(over) == 0 {
		return base
	}
	out := append([]string{}, base...)
	index := make(map[string]int, len(out))
	for i, entry := range out {
		index[envKey(entry)] = i
	}
	for _, entry := range over {
		if i, ok := index[envKey(entry)]; ok {
			out[i] = entry
		} else {
			index[envKey(entry)] = len(out)
			out = append(out, entry)
		}
	}
	return out
}

// envKey returns the KEY of a "KEY=value" entry (the whole entry when it has no
// '=').
func envKey(entry string) string {
	if i := strings.Index(entry, "="); i >= 0 {
		return entry[:i]
	}
	return entry
}
