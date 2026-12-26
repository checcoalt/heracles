package schema

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"
)

// Link is a network cable joining two nodes.
type Link struct {
	A Endpoint
	B Endpoint
	// AToB conditions the frames A sends to B, BToA those B sends to A; the
	// zero value leaves a direction clean. Only a wired link carries them.
	AToB Conditioning
	BToA Conditioning
	// Wireless marks a link between two radios. Validation derives it from
	// the endpoints' interfaces; it is never authored.
	Wireless bool
}

// Conditioned reports whether either direction of l imposes anything.
func (l Link) Conditioned() bool {
	return !l.AToB.IsZero() || !l.BToA.IsZero()
}

// TapPrefix starts the name of the interfaces the captures of a run read what a node
// sends from (netlink.TapName). They live beside the node's own, whose names must not
// start with it, and are no part of its network.
const TapPrefix = "htx-"

// Kind reports which medium owns l: wifi when it joins two radios, ethernet
// otherwise.
func (l Link) Kind() LinkKind {
	if l.Wireless {
		return LinkKindWifi
	}
	return LinkKindEthernet
}

// MaxConditioningDuration is the longest delay or jitter a direction may
// impose: the most netem's fields hold, which count 64 ns ticks.
const MaxConditioningDuration = time.Duration(math.MaxUint32) * 64 * time.Nanosecond

// Conditioning is what one direction of a wired link imposes on its frames.
// Every field at its zero value means "none".
type Conditioning struct {
	// Delay is the fixed latency added to every frame.
	Delay time.Duration
	// Jitter is the random variation around Delay; it requires Delay.
	Jitter time.Duration
	// LossPercent is the probability, from 0 to 100, that a frame is dropped.
	LossPercent float64
	// CorruptPercent is the probability, from 0 to 100, that a frame has a
	// bit flipped.
	CorruptPercent float64
	// RateBitsPerSec caps the direction's bandwidth; 0 means line rate.
	RateBitsPerSec uint64
}

// IsZero reports whether c imposes nothing.
func (c Conditioning) IsZero() bool {
	return c == Conditioning{}
}

// Validate returns the first reason a direction cannot impose c, or nil.
func (c Conditioning) Validate() error {
	if c.Delay < 0 || c.Delay > MaxConditioningDuration {
		return fmt.Errorf("delay %s must be between 0 and %s", c.Delay, MaxConditioningDuration)
	}
	if c.Jitter < 0 || c.Jitter > MaxConditioningDuration {
		return fmt.Errorf("jitter %s must be between 0 and %s", c.Jitter, MaxConditioningDuration)
	}
	if c.Jitter > 0 && c.Delay == 0 {
		return errors.New("jitter needs a delay")
	}

	// Probabilities are percentages; the negated form also rejects NaN
	if !(c.LossPercent >= 0 && c.LossPercent <= 100) {
		return fmt.Errorf("loss %v must be a percentage between 0 and 100", c.LossPercent)
	}
	if !(c.CorruptPercent >= 0 && c.CorruptPercent <= 100) {
		return fmt.Errorf("corrupt %v must be a percentage between 0 and 100", c.CorruptPercent)
	}

	// The kernel caps in bytes per second: a lower rate would mean no cap
	if c.RateBitsPerSec > 0 && c.RateBitsPerSec < 8 {
		return fmt.Errorf("rate %d must be at least 8 bit/s", c.RateBitsPerSec)
	}
	return nil
}

// LinkKind identifies which domain medium package owns a link.
type LinkKind string

const (
	// LinkKindEthernet is a plain wired cable.
	LinkKindEthernet LinkKind = "ethernet"
	// LinkKindWifi is a wireless association.
	LinkKindWifi LinkKind = "wifi"
)

// Endpoint is one side of a link: an interface the node declares, named by
// node and interface. Address, MAC and radio belong to the Interface.
type Endpoint struct {
	Node  string `yaml:"node,omitempty"`
	Iface string `yaml:"iface,omitempty"`
}

// BusKind identifies the shared medium a Bus carries.
type BusKind string

const (
	// BusKindCAN is a CAN bus.
	BusKindCAN BusKind = "can"
)

// allBusKinds lists every BusKind value.
var allBusKinds = []BusKind{BusKindCAN}

// Valid reports whether k is one of the known bus kinds.
func (k BusKind) Valid() bool {
	return slices.Contains(allBusKinds, k)
}

// MaxCANBitrate is the highest bitrate classic CAN (ISO 11898-1) runs at,
// in bits per second.
const MaxCANBitrate = 1_000_000

// DefaultCANBitrate is the bitrate, in bits per second, of a CAN bus that
// authors none.
const DefaultCANBitrate = 500_000

// CANBus authors a BusKindCAN bus's line settings.
type CANBus struct {
	// Bitrate is the bus's bit rate in bits per second, at most
	// MaxCANBitrate.
	Bitrate int `yaml:"bitrate,omitempty"`
}

// CANIface names the interface of the CAN bus at index in its members. It is
// local to each member's namespace, so it never collides across nodes.
func CANIface(index int) string {
	return "vcan" + strconv.Itoa(index)
}

// Bus is a validated shared medium joining N nodes.
type Bus struct {
	Name    string
	Kind    BusKind
	Members []string
	// CAN is a BusKindCAN bus's line settings; nil applies
	// DefaultCANBitrate.
	CAN *CANBus
}

// VlanMode is how a bridge port carries its VLANs.
type VlanMode string

const (
	// VlanModeAccess carries exactly one VLAN, untagged.
	VlanModeAccess VlanMode = "access"
	// VlanModeTrunk carries one or more VLANs, tagged.
	VlanModeTrunk VlanMode = "trunk"
)

// VlanRule is one VLAN assignment on a bridge port.
type VlanRule struct {
	Iface   string   `yaml:"iface,omitempty"`
	Mode    VlanMode `yaml:"mode,omitempty"`
	VlanIDs []int    `yaml:"vlan_ids,omitempty"`
	// Addresses gives VLANs of a trunk on a router their own routed 802.1Q
	// sub-interface (router-on-a-stick); every VlanID must be in VlanIDs.
	Addresses []VlanAddress `yaml:"addresses,omitempty"`
}

// VlanAddress is one VLAN ID's routed sub-interface address within a
// VlanRule's Addresses.
type VlanAddress struct {
	VlanID  int    `yaml:"vlan_id,omitempty"`
	Address string `yaml:"address,omitempty"`
}

// RouteRule is a static route.
type RouteRule struct {
	Destination string `yaml:"destination,omitempty"`
	Via         string `yaml:"via,omitempty"`
}

// DnatRule forwards TCP traffic addressed to the node on Port to
// DestIP:DestPort, masquerading it so hairpinned replies come back through
// the node.
type DnatRule struct {
	Port     int    `yaml:"port,omitempty"`
	DestIP   string `yaml:"dest_ip,omitempty"`
	DestPort int    `yaml:"dest_port,omitempty"`
}

// ForwardProtocol is the IP protocol a ForwardAllowRule matches.
type ForwardProtocol string

const (
	// ForwardProtocolTCP matches TCP.
	ForwardProtocolTCP ForwardProtocol = "tcp"
	// ForwardProtocolUDP matches UDP.
	ForwardProtocolUDP ForwardProtocol = "udp"
	// ForwardProtocolICMP matches ICMP.
	ForwardProtocolICMP ForwardProtocol = "icmp"
)

// allForwardProtocols lists every ForwardProtocol value.
var allForwardProtocols = []ForwardProtocol{ForwardProtocolTCP, ForwardProtocolUDP, ForwardProtocolICMP}

// Valid reports whether p is one of the known protocols.
func (p ForwardProtocol) Valid() bool {
	return slices.Contains(allForwardProtocols, p)
}

// HasPorts reports whether p carries port numbers.
func (p ForwardProtocol) HasPorts() bool {
	return p == ForwardProtocolTCP || p == ForwardProtocolUDP
}

// ForwardAllowRule is an explicit FORWARD-chain allow between two interfaces;
// every narrowing field is optional and matches everything when unset.
type ForwardAllowRule struct {
	InIface  string `yaml:"in_iface,omitempty"`
	OutIface string `yaml:"out_iface,omitempty"`
	// Protocol is empty to match every protocol.
	Protocol ForwardProtocol `yaml:"protocol,omitempty"`
	// SrcIP and DstIP each accept a single address or a CIDR block.
	SrcIP string `yaml:"src_ip,omitempty"`
	DstIP string `yaml:"dst_ip,omitempty"`
	// DstPort requires a Protocol with ports.
	DstPort int    `yaml:"dst_port,omitempty"`
	SrcMAC  string `yaml:"src_mac,omitempty"`
}

// RateLimitRule caps Iface's ingress bandwidth at Rate, tc's rate syntax
// (e.g. "1mbit"); every packet over the cap is dropped.
type RateLimitRule struct {
	Iface string `yaml:"iface,omitempty"`
	Rate  string `yaml:"rate,omitempty"`
}

// MirrorDirection is which of a mirrored port's traffic is copied.
type MirrorDirection string

// The mirror directions a rule may select.
const (
	// MirrorIngress copies the packets received on the port.
	MirrorIngress MirrorDirection = "ingress"
	// MirrorEgress copies the packets sent out of the port.
	MirrorEgress MirrorDirection = "egress"
	// MirrorBoth copies both, what a SPAN port sees on a real switch.
	MirrorBoth MirrorDirection = "both"
)

// allMirrorDirections lists every MirrorDirection value.
var allMirrorDirections = []MirrorDirection{MirrorIngress, MirrorEgress, MirrorBoth}

// Valid reports whether d is one of the known mirror directions.
func (d MirrorDirection) Valid() bool {
	return slices.Contains(allMirrorDirections, d)
}

// MirrorRule copies the traffic of From selected by Direction out To. An
// empty Direction means MirrorBoth.
type MirrorRule struct {
	From      string          `yaml:"from,omitempty"`
	To        string          `yaml:"to,omitempty"`
	Direction MirrorDirection `yaml:"direction,omitempty"`
}

// WireguardPeer is one WireGuard peer. AllowedIPs holds IPv4 addresses and
// prefixes, separated by commas, never a /0.
type WireguardPeer struct {
	PublicKey           string `yaml:"public_key,omitempty"`
	AllowedIPs          string `yaml:"allowed_ips,omitempty"`
	Endpoint            string `yaml:"endpoint,omitempty"`
	PersistentKeepalive int    `yaml:"persistent_keepalive,omitempty"`
}

// VpnConfig is a WireGuard tunnel terminating on wg0.
type VpnConfig struct {
	ListenPort int             `yaml:"listen_port,omitempty"`
	Address    string          `yaml:"address,omitempty"`
	PrivateKey string          `yaml:"private_key,omitempty" secret:"value"`
	Peers      []WireguardPeer `yaml:"peers,omitempty"`
}

// NetworkMode is what a network device does with the traffic between its links.
type NetworkMode string

const (
	// NetworkModeSwitch joins the links into one layer-2 segment.
	NetworkModeSwitch NetworkMode = "switch"
	// NetworkModeRouter routes between the links and forwards everything.
	NetworkModeRouter NetworkMode = "router"
	// NetworkModeFirewall routes between the links and forwards only what
	// ForwardAllow lets through.
	NetworkModeFirewall NetworkMode = "firewall"
)

// allNetworkModes lists every NetworkMode value.
var allNetworkModes = []NetworkMode{NetworkModeSwitch, NetworkModeRouter, NetworkModeFirewall}

// Valid reports whether m is one of the known modes.
func (m NetworkMode) Valid() bool {
	return slices.Contains(allNetworkModes, m)
}

// NetworkDeviceConfig is the structured description of a RuntimeNetwork
// node's behavior.
type NetworkDeviceConfig struct {
	// Mode is the node type's, and says which of the other fields may be set:
	// a switch has no VLAN address, Routes, NAT, Dnat, VPN or Routing, and only
	// a firewall has ForwardAllow and LogDrops.
	Mode         NetworkMode
	Vlans        []VlanRule
	STP          bool
	Mirrors      []MirrorRule
	Routes       []RouteRule
	NAT          string
	Dnat         []DnatRule
	ForwardAllow []ForwardAllowRule
	RateLimit    []RateLimitRule
	LogDrops     bool
	VPN          *VpnConfig
	// Routing is the node's dynamic routing and VRRP, run by FRR.
	Routing *RoutingConfig
	// CustomLines are shell lines run at the end of the node's script, before
	// its links are wired; one that fails stops the node.
	CustomLines []string
}

// RunsFRR reports whether c needs the FRR routing suite: for a static route
// or any dynamic routing.
func (c *NetworkDeviceConfig) RunsFRR() bool {
	return len(c.Routes) > 0 || c.Routing != nil
}
