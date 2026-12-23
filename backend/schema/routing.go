package schema

import "slices"

// RoutingConfig is a network node's dynamic routing: the FRR protocols it runs
// beside its static Routes, and the VRRP virtual gateways it takes part in.
type RoutingConfig struct {
	// RouterID is the dotted-quad identifier every protocol announces; empty
	// lets FRR pick one.
	RouterID string
	OSPF     *OSPFConfig
	OSPF6    *OSPF6Config
	BGP      *BGPConfig
	RIP      *RIPConfig
	RIPng    *RIPngConfig
	ISIS     *ISISConfig
	VRRP     []VRRPInstance
}

// VRRPInstance is one virtual router the node takes part in on one interface.
type VRRPInstance struct {
	Iface string
	// VRID identifies the virtual router on the LAN, unique on the node.
	VRID int
	// VirtualIPs are the shared addresses, each with its subnet's prefix
	// length (e.g. 10.0.7.254/24).
	VirtualIPs []string
	// Priority wins the master election (1-254); zero leaves FRR's 100.
	Priority int
	// Preempt lets this router take the master role back from a
	// lower-priority one.
	Preempt bool
	// Version is the VRRP version, 2 (IPv4 only) or 3; zero means
	// VRRPDefaultVersion.
	Version int
}

// VRRPDefaultVersion is the VRRP version an instance with no Version runs.
const VRRPDefaultVersion = 3

// RouteSource names where a protocol imports routes from when it
// redistributes.
type RouteSource string

// The route sources a protocol may redistribute.
const (
	RouteSourceConnected RouteSource = "connected"
	RouteSourceStatic    RouteSource = "static"
	RouteSourceOSPF      RouteSource = "ospf"
	RouteSourceOSPF6     RouteSource = "ospf6"
	RouteSourceBGP       RouteSource = "bgp"
	RouteSourceRIP       RouteSource = "rip"
	RouteSourceRIPng     RouteSource = "ripng"
	RouteSourceISIS      RouteSource = "isis"
)

// allRouteSources lists every RouteSource value.
var allRouteSources = []RouteSource{RouteSourceConnected, RouteSourceStatic, RouteSourceOSPF, RouteSourceOSPF6, RouteSourceBGP, RouteSourceRIP, RouteSourceRIPng, RouteSourceISIS}

// Valid reports whether s is one of the known route sources.
func (s RouteSource) Valid() bool {
	return slices.Contains(allRouteSources, s)
}

// Families reports which address families s carries: OSPFv2 and RIP are
// IPv4-only, OSPFv3 and RIPng IPv6-only, everything else both.
func (s RouteSource) Families() (v4, v6 bool) {
	switch s {
	case RouteSourceOSPF, RouteSourceRIP:
		return true, false
	case RouteSourceOSPF6, RouteSourceRIPng:
		return false, true
	default:
		return true, true
	}
}

// Carries reports whether s carries the IPv6 family when v6 is true, the
// IPv4 family otherwise.
func (s RouteSource) Carries(v6 bool) bool {
	v4, carries6 := s.Families()
	if v6 {
		return carries6
	}
	return v4
}

// InterfaceNetworkType is how a link-state protocol (OSPF, OSPFv3, IS-IS)
// treats one interface's segment.
type InterfaceNetworkType string

// The interface network types; empty means FRR's default, broadcast.
const (
	NetworkBroadcast    InterfaceNetworkType = "broadcast"
	NetworkPointToPoint InterfaceNetworkType = "point-to-point"
)

// allInterfaceNetworkTypes lists every InterfaceNetworkType value.
var allInterfaceNetworkTypes = []InterfaceNetworkType{NetworkBroadcast, NetworkPointToPoint}

// Valid reports whether t is one of the known network types.
func (t InterfaceNetworkType) Valid() bool {
	return slices.Contains(allInterfaceNetworkTypes, t)
}

// OSPFConfig is OSPFv2 on a node: the interfaces it runs on, an optional MD5
// key shared by all of them, and the routes it redistributes.
type OSPFConfig struct {
	Interfaces   []OSPFInterface
	Auth         *OSPFAuth
	Redistribute []RouteSource
}

// OSPFInterface enables OSPF (v2 or v3) on one interface.
type OSPFInterface struct {
	Iface string
	// Area is the OSPF area, as an integer or in dotted-quad form.
	Area string
	// Cost is the interface metric; zero leaves FRR's default.
	Cost int
	// Passive advertises the interface's subnet without forming adjacencies.
	Passive bool
	// Network is the segment type; empty means broadcast.
	Network InterfaceNetworkType
}

// OSPFAuth is OSPFv2's MD5 message-digest key, applied to every OSPF interface
// of the node.
type OSPFAuth struct {
	KeyID int
	Key   string `secret:"value"`
}

// OSPF6Config is OSPFv3 (IPv6) on a node, with the same model as OSPFConfig.
type OSPF6Config struct {
	Interfaces   []OSPFInterface
	Auth         *OSPF6Auth
	Redistribute []RouteSource
}

// OSPF6Algorithm is the HMAC variant of an OSPFv3 authentication trailer.
type OSPF6Algorithm string

// The OSPFv3 authentication algorithms.
const (
	OSPF6HMACSHA1   OSPF6Algorithm = "hmac-sha-1"
	OSPF6HMACSHA256 OSPF6Algorithm = "hmac-sha-256"
	OSPF6HMACSHA384 OSPF6Algorithm = "hmac-sha-384"
	OSPF6HMACSHA512 OSPF6Algorithm = "hmac-sha-512"
)

// allOSPF6Algorithms lists every OSPF6Algorithm value.
var allOSPF6Algorithms = []OSPF6Algorithm{OSPF6HMACSHA1, OSPF6HMACSHA256, OSPF6HMACSHA384, OSPF6HMACSHA512}

// Valid reports whether a is one of the known algorithms.
func (a OSPF6Algorithm) Valid() bool {
	return slices.Contains(allOSPF6Algorithms, a)
}

// OSPF6Auth is OSPFv3's authentication trailer (RFC 7166), applied to every
// OSPFv3 interface of the node.
type OSPF6Auth struct {
	KeyID     int
	Algorithm OSPF6Algorithm
	Key       string `secret:"value"`
}

// PasswordAuthMode is how RIP or IS-IS carries its password.
type PasswordAuthMode string

// The password authentication modes.
const (
	PasswordMD5  PasswordAuthMode = "md5"
	PasswordText PasswordAuthMode = "text"
)

// allPasswordAuthModes lists every PasswordAuthMode value.
var allPasswordAuthModes = []PasswordAuthMode{PasswordMD5, PasswordText}

// Valid reports whether m is one of the known modes.
func (m PasswordAuthMode) Valid() bool {
	return slices.Contains(allPasswordAuthModes, m)
}

// PasswordAuth is a RIP or IS-IS password shared by the node's interfaces of
// that protocol.
type PasswordAuth struct {
	Mode PasswordAuthMode
	Key  string `secret:"value"`
}

// RIPConfig is RIPv2 on a node.
type RIPConfig struct {
	Interfaces   []RIPInterface
	Auth         *PasswordAuth
	Redistribute []RouteSource
}

// RIPInterface enables RIP on one interface; a passive one is advertised but
// sends no updates.
type RIPInterface struct {
	Iface   string `yaml:"iface,omitempty"`
	Passive bool   `yaml:"passive,omitempty"`
}

// RIPngConfig is RIPng (IPv6) on a node; RIPng has no authentication.
type RIPngConfig struct {
	Interfaces   []RIPngInterface
	Redistribute []RouteSource
}

// RIPngInterface enables RIPng on one interface.
type RIPngInterface struct {
	Iface string `yaml:"iface,omitempty"`
}

// ISISLevel is the IS-IS routing level a node takes part in.
type ISISLevel string

// The IS-IS levels; empty means level-1-2, FRR's default.
const (
	ISISLevel1  ISISLevel = "level-1"
	ISISLevel2  ISISLevel = "level-2"
	ISISLevel12 ISISLevel = "level-1-2"
)

// allISISLevels lists every ISISLevel value.
var allISISLevels = []ISISLevel{ISISLevel1, ISISLevel2, ISISLevel12}

// Valid reports whether l is one of the known levels.
func (l ISISLevel) Valid() bool {
	return slices.Contains(allISISLevels, l)
}

// ISISConfig is IS-IS on a node, routing both IPv4 and IPv6 on its interfaces.
type ISISConfig struct {
	// NET is the node's network entity title (area plus system id).
	NET   string
	Level ISISLevel
	// Interfaces carry IS-IS over layer 2 (ISO frames, not IP).
	Interfaces []ISISInterface
	// Auth, when set, is the password of every circuit, of the area and of
	// the domain.
	Auth         *PasswordAuth
	Redistribute []RouteSource
}

// ISISInterface enables IS-IS on one interface.
type ISISInterface struct {
	Iface string
	// Metric is the wide interface metric; zero leaves FRR's default.
	Metric  int
	Passive bool
	// Network is the circuit type; empty means broadcast.
	Network InterfaceNetworkType
}

// BGPConfig is a node's BGP speaker: its own AS, its neighbors, the prefixes it
// originates, and the routes it redistributes.
type BGPConfig struct {
	ASN          uint32
	Neighbors    []BGPNeighbor
	Networks     []string
	Redistribute []RouteSource
}

// BGPNeighbor is one BGP session, active only in its own address's family.
type BGPNeighbor struct {
	Address   string
	RemoteASN uint32
	// Password is the session's TCP-MD5 secret; empty means none.
	Password string `secret:"value"`
	// PrefixesIn, when non-empty, are the only prefixes accepted from the
	// neighbor, matched exactly.
	PrefixesIn []string
	// PrefixesOut, when non-empty, are the only prefixes announced to it.
	PrefixesOut []string
	// MaxPrefix tears the session down once the neighbor announces more
	// prefixes than this; zero means no limit.
	MaxPrefix uint32
}
