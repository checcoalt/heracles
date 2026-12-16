package render

import "heracles/backend/schema"

// fullRoutingDevice is a router authoring every protocol, static routes and
// a dual-stack VRRP instance.
func fullRoutingDevice() *schema.NetworkDeviceConfig {
	return &schema.NetworkDeviceConfig{
		Routes: []schema.RouteRule{{Destination: "10.9.0.0/24", Via: "10.0.1.2"}, {Destination: "fd09::/64", Via: "fd00:1::2"}},
		Routing: &schema.RoutingConfig{
			RouterID: "1.1.1.1",
			OSPF: &schema.OSPFConfig{
				Interfaces: []schema.OSPFInterface{
					{Iface: "eth1", Area: "0", Cost: 10, Network: schema.NetworkPointToPoint},
					{Iface: "eth2", Area: "0.0.0.1", Passive: true},
				},
				Auth:         &schema.OSPFAuth{KeyID: 1, Key: "ospfkey"},
				Redistribute: []schema.RouteSource{schema.RouteSourceConnected, schema.RouteSourceStatic},
			},
			OSPF6: &schema.OSPF6Config{
				Interfaces:   []schema.OSPFInterface{{Iface: "eth1", Area: "0", Cost: 5, Passive: true, Network: schema.NetworkPointToPoint}},
				Auth:         &schema.OSPF6Auth{KeyID: 2, Algorithm: schema.OSPF6HMACSHA256, Key: "ospf6key"},
				Redistribute: []schema.RouteSource{schema.RouteSourceStatic},
			},
			RIP: &schema.RIPConfig{
				Interfaces:   []schema.RIPInterface{{Iface: "eth3"}, {Iface: "eth4", Passive: true}},
				Auth:         &schema.PasswordAuth{Mode: schema.PasswordMD5, Key: "ripkey"},
				Redistribute: []schema.RouteSource{schema.RouteSourceOSPF},
			},
			RIPng: &schema.RIPngConfig{
				Interfaces:   []schema.RIPngInterface{{Iface: "eth3"}},
				Redistribute: []schema.RouteSource{schema.RouteSourceOSPF6},
			},
			ISIS: &schema.ISISConfig{
				NET:          "49.0001.0000.0000.0001.00",
				Level:        schema.ISISLevel2,
				Interfaces:   []schema.ISISInterface{{Iface: "eth5", Metric: 20, Passive: true, Network: schema.NetworkPointToPoint}},
				Redistribute: []schema.RouteSource{schema.RouteSourceRIP},
			},
			BGP: &schema.BGPConfig{
				ASN: 65001,
				Neighbors: []schema.BGPNeighbor{
					{Address: "10.0.6.2", RemoteASN: 65002, Password: "bgpkey", PrefixesIn: []string{"10.20.0.0/16"}, PrefixesOut: []string{"10.10.0.0/16", "10.11.0.0/16"}},
					{Address: "fd00:6::2", RemoteASN: 65003},
				},
				Networks:     []string{"10.10.0.0/16", "fd10::/48"},
				Redistribute: []schema.RouteSource{schema.RouteSourceConnected},
			},
			VRRP: []schema.VRRPInstance{{Iface: "eth7", VRID: 10, VirtualIPs: []string{"10.0.7.254/24", "fd00:7::fe/64"}, Priority: 200, Preempt: true, Version: 3}},
		},
	}
}
