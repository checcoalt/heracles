package api

import (
	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"google.golang.org/protobuf/types/known/durationpb"
)

// toProtoNetworkDevice converts a network node's device configuration to its wire form; nil stays nil.
func toProtoNetworkDevice(c *schema.NetworkDeviceConfig) *heraclesv1.NetworkDeviceConfig {
	if c == nil {
		return nil
	}
	vlans := make([]*heraclesv1.VlanRule, len(c.Vlans))
	for i, v := range c.Vlans {
		ids := make([]int32, len(v.VlanIDs))
		for j, id := range v.VlanIDs {
			ids[j] = int32(id) // #nosec G115 -- vlan ids are validated in [1, 4094]
		}
		// nil, not make([], 0): an untouched Addresses must stay nil through
		// the round trip (see TestNodeRoundTripIsLossless), the same way an
		// untouched VlanIDs already relies on never being empty in practice.
		var addresses []*heraclesv1.VlanAddress
		if len(v.Addresses) > 0 {
			addresses = make([]*heraclesv1.VlanAddress, len(v.Addresses))
			for j, a := range v.Addresses {
				addresses[j] = &heraclesv1.VlanAddress{VlanId: int32(a.VlanID), Address: a.Address} // #nosec G115 -- vlan ids are validated in [1, 4094]
			}
		}
		vlans[i] = &heraclesv1.VlanRule{Iface: v.Iface, Mode: string(v.Mode), VlanIds: ids, Addresses: addresses}
	}
	mirrors := make([]*heraclesv1.MirrorRule, len(c.Mirrors))
	for i, m := range c.Mirrors {
		mirrors[i] = &heraclesv1.MirrorRule{From: m.From, To: m.To, Direction: string(m.Direction)}
	}
	routes := make([]*heraclesv1.RouteRule, len(c.Routes))
	for i, r := range c.Routes {
		routes[i] = &heraclesv1.RouteRule{Destination: r.Destination, Via: r.Via}
	}
	dnat := make([]*heraclesv1.DnatRule, len(c.Dnat))
	for i, d := range c.Dnat {
		// #nosec G115 -- ports are validated in [1, 65535]
		dnat[i] = &heraclesv1.DnatRule{Port: int32(d.Port), DestIp: d.DestIP, DestPort: int32(d.DestPort)}
	}
	forwardAllow := make([]*heraclesv1.ForwardAllowRule, len(c.ForwardAllow))
	for i, f := range c.ForwardAllow {
		// #nosec G115 -- dst_port is validated in [1, 65535]
		forwardAllow[i] = &heraclesv1.ForwardAllowRule{
			InIface:  f.InIface,
			OutIface: f.OutIface,
			Protocol: string(f.Protocol),
			SrcIp:    f.SrcIP,
			DstIp:    f.DstIP,
			DstPort:  int32(f.DstPort),
			SrcMac:   f.SrcMAC,
		}
	}
	rateLimit := make([]*heraclesv1.RateLimitRule, len(c.RateLimit))
	for i, r := range c.RateLimit {
		rateLimit[i] = &heraclesv1.RateLimitRule{Iface: r.Iface, Rate: r.Rate}
	}
	var vpn *heraclesv1.VpnConfig
	if c.VPN != nil {
		peers := make([]*heraclesv1.WireguardPeer, len(c.VPN.Peers))
		for i, p := range c.VPN.Peers {
			peers[i] = &heraclesv1.WireguardPeer{
				PublicKey:  p.PublicKey,
				AllowedIps: p.AllowedIPs,
				Endpoint:   p.Endpoint,
				// PersistentKeepalive has no range check anywhere in the
				// domain layer (unlike VlanIDs/Dnat.Port/Vpn.ListenPort in
				// this same file), so it is clamped rather than cast.
				PersistentKeepalive: clampInt32(p.PersistentKeepalive),
			}
		}
		vpn = &heraclesv1.VpnConfig{
			ListenPort: int32(c.VPN.ListenPort), // #nosec G115 -- listen_port is validated in [1, 65535]
			Address:    c.VPN.Address,
			PrivateKey: c.VPN.PrivateKey,
			Peers:      peers,
		}
	}
	return &heraclesv1.NetworkDeviceConfig{
		Vlans:        vlans,
		Stp:          c.STP,
		Mirrors:      mirrors,
		Router:       c.Router,
		Routes:       routes,
		Nat:          c.NAT,
		Dnat:         dnat,
		ForwardAllow: forwardAllow,
		RateLimit:    rateLimit,
		Firewall:     c.Firewall,
		LogDrops:     c.LogDrops,
		Vpn:          vpn,
		Routing:      toProtoRouting(c.Routing),
		CustomLines:  c.CustomLines,
	}
}

// fromProtoNetworkDevice is the inverse of toProtoNetworkDevice.
func fromProtoNetworkDevice(c *heraclesv1.NetworkDeviceConfig) *schema.NetworkDeviceConfig {
	if c == nil {
		return nil
	}
	vlans := make([]schema.VlanRule, len(c.GetVlans()))
	for i, v := range c.GetVlans() {
		ids := make([]int, len(v.GetVlanIds()))
		for j, id := range v.GetVlanIds() {
			ids[j] = int(id)
		}
		var addresses []schema.VlanAddress
		if len(v.GetAddresses()) > 0 {
			addresses = make([]schema.VlanAddress, len(v.GetAddresses()))
			for j, a := range v.GetAddresses() {
				addresses[j] = schema.VlanAddress{VlanID: int(a.GetVlanId()), Address: a.GetAddress()}
			}
		}
		vlans[i] = schema.VlanRule{Iface: v.GetIface(), Mode: schema.VlanMode(v.GetMode()), VlanIDs: ids, Addresses: addresses}
	}
	mirrors := make([]schema.MirrorRule, len(c.GetMirrors()))
	for i, m := range c.GetMirrors() {
		mirrors[i] = schema.MirrorRule{From: m.GetFrom(), To: m.GetTo(), Direction: schema.MirrorDirection(m.GetDirection())}
	}
	routes := make([]schema.RouteRule, len(c.GetRoutes()))
	for i, r := range c.GetRoutes() {
		routes[i] = schema.RouteRule{Destination: r.GetDestination(), Via: r.GetVia()}
	}
	dnat := make([]schema.DnatRule, len(c.GetDnat()))
	for i, d := range c.GetDnat() {
		dnat[i] = schema.DnatRule{Port: int(d.GetPort()), DestIP: d.GetDestIp(), DestPort: int(d.GetDestPort())}
	}
	forwardAllow := make([]schema.ForwardAllowRule, len(c.GetForwardAllow()))
	for i, f := range c.GetForwardAllow() {
		forwardAllow[i] = schema.ForwardAllowRule{
			InIface:  f.GetInIface(),
			OutIface: f.GetOutIface(),
			Protocol: schema.ForwardProtocol(f.GetProtocol()),
			SrcIP:    f.GetSrcIp(),
			DstIP:    f.GetDstIp(),
			DstPort:  int(f.GetDstPort()),
			SrcMAC:   f.GetSrcMac(),
		}
	}
	rateLimit := make([]schema.RateLimitRule, len(c.GetRateLimit()))
	for i, r := range c.GetRateLimit() {
		rateLimit[i] = schema.RateLimitRule{Iface: r.GetIface(), Rate: r.GetRate()}
	}
	var vpn *schema.VpnConfig
	if c.GetVpn() != nil {
		peers := make([]schema.WireguardPeer, len(c.GetVpn().GetPeers()))
		for i, p := range c.GetVpn().GetPeers() {
			peers[i] = schema.WireguardPeer{
				PublicKey:           p.GetPublicKey(),
				AllowedIPs:          p.GetAllowedIps(),
				Endpoint:            p.GetEndpoint(),
				PersistentKeepalive: int(p.GetPersistentKeepalive()),
			}
		}
		vpn = &schema.VpnConfig{
			ListenPort: int(c.GetVpn().GetListenPort()),
			Address:    c.GetVpn().GetAddress(),
			PrivateKey: c.GetVpn().GetPrivateKey(),
			Peers:      peers,
		}
	}
	return &schema.NetworkDeviceConfig{
		Vlans:        vlans,
		STP:          c.GetStp(),
		Mirrors:      mirrors,
		Router:       c.GetRouter(),
		Routes:       routes,
		NAT:          c.GetNat(),
		Dnat:         dnat,
		ForwardAllow: forwardAllow,
		RateLimit:    rateLimit,
		Firewall:     c.GetFirewall(),
		LogDrops:     c.GetLogDrops(),
		VPN:          vpn,
		Routing:      fromProtoRouting(c.GetRouting()),
		CustomLines:  c.GetCustomLines(),
	}
}

// toProtoLink converts a domain link to its wire form.
func toProtoLink(l schema.Link) *heraclesv1.Link {
	return &heraclesv1.Link{
		A:           toProtoEndpoint(l.A),
		B:           toProtoEndpoint(l.B),
		RouteOffset: l.RouteOffset,
		AToB:        toProtoConditioning(l.AToB),
		BToA:        toProtoConditioning(l.BToA),
	}
}

// fromProtoLink is the inverse of toProtoLink.
func fromProtoLink(l *heraclesv1.Link) schema.Link {
	return schema.Link{
		A:           fromProtoEndpoint(l.GetA()),
		B:           fromProtoEndpoint(l.GetB()),
		RouteOffset: l.GetRouteOffset(),
		AToB:        fromProtoConditioning(l.GetAToB()),
		BToA:        fromProtoConditioning(l.GetBToA()),
	}
}

// toProtoConditioning translates one direction of a link to the wire, nil
// for a clean direction so it is left unset.
func toProtoConditioning(c schema.Conditioning) *heraclesv1.LinkConditioning {
	if c.IsZero() {
		return nil
	}
	return &heraclesv1.LinkConditioning{
		Delay:          durationpb.New(c.Delay),
		Jitter:         durationpb.New(c.Jitter),
		LossPercent:    c.LossPercent,
		CorruptPercent: c.CorruptPercent,
		RateBitsPerSec: c.RateBitsPerSec,
	}
}

// fromProtoConditioning translates one direction from the wire; an unset
// message or duration is zero, a clean direction. Range checks are left to
// the scenario validation the topology goes through on save.
func fromProtoConditioning(c *heraclesv1.LinkConditioning) schema.Conditioning {
	return schema.Conditioning{
		Delay:          c.GetDelay().AsDuration(),
		Jitter:         c.GetJitter().AsDuration(),
		LossPercent:    c.GetLossPercent(),
		CorruptPercent: c.GetCorruptPercent(),
		RateBitsPerSec: c.GetRateBitsPerSec(),
	}
}

// toProtoEndpoint converts a link endpoint to its wire form.
func toProtoEndpoint(e schema.Endpoint) *heraclesv1.Endpoint {
	return &heraclesv1.Endpoint{Node: e.Node, Iface: e.Iface}
}

// fromProtoEndpoint is the inverse of toProtoEndpoint.
func fromProtoEndpoint(e *heraclesv1.Endpoint) schema.Endpoint {
	return schema.Endpoint{Node: e.GetNode(), Iface: e.GetIface()}
}
