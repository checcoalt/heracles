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
		ids := mapSlice(v.VlanIDs, func(id int) int32 {
			// #nosec G115 -- vlan ids are validated in [1, 4094]
			return int32(id)
		})
		// nil, not make([], 0): an untouched Addresses must stay nil through
		// the round trip (see TestNodeRoundTripIsLossless), the same way an
		// untouched VlanIDs already relies on never being empty in practice.
		var addresses []*heraclesv1.VlanAddress
		if len(v.Addresses) > 0 {
			addresses = mapSlice(v.Addresses, func(a schema.VlanAddress) *heraclesv1.VlanAddress {
				// #nosec G115 -- vlan ids are validated in [1, 4094]
				return &heraclesv1.VlanAddress{VlanId: int32(a.VlanID), Address: a.Address}
			})
		}
		vlans[i] = &heraclesv1.VlanRule{Iface: v.Iface, Mode: string(v.Mode), VlanIds: ids, Addresses: addresses}
	}
	mirrors := mapSlice(c.Mirrors, func(m schema.MirrorRule) *heraclesv1.MirrorRule {
		return &heraclesv1.MirrorRule{From: m.From, To: m.To, Direction: string(m.Direction)}
	})
	routes := mapSlice(c.Routes, func(r schema.RouteRule) *heraclesv1.RouteRule {
		return &heraclesv1.RouteRule{Destination: r.Destination, Via: r.Via}
	})
	dnat := mapSlice(c.Dnat, func(d schema.DnatRule) *heraclesv1.DnatRule {
		// #nosec G115 -- ports are validated in [1, 65535]
		return &heraclesv1.DnatRule{Port: int32(d.Port), DestIp: d.DestIP, DestPort: int32(d.DestPort)}
	})
	forwardAllow := mapSlice(c.ForwardAllow, func(f schema.ForwardAllowRule) *heraclesv1.ForwardAllowRule {
		// #nosec G115 -- dst_port is validated in [1, 65535]
		return &heraclesv1.ForwardAllowRule{
			InIface:  f.InIface,
			OutIface: f.OutIface,
			Protocol: string(f.Protocol),
			SrcIp:    f.SrcIP,
			DstIp:    f.DstIP,
			DstPort:  int32(f.DstPort),
			SrcMac:   f.SrcMAC,
		}
	})
	rateLimit := mapSlice(c.RateLimit, func(r schema.RateLimitRule) *heraclesv1.RateLimitRule {
		return &heraclesv1.RateLimitRule{Iface: r.Iface, Rate: r.Rate}
	})
	var vpn *heraclesv1.VpnConfig
	if c.VPN != nil {
		peers := mapSlice(c.VPN.Peers, func(p schema.WireguardPeer) *heraclesv1.WireguardPeer {
			return &heraclesv1.WireguardPeer{
				PublicKey:  p.PublicKey,
				AllowedIps: p.AllowedIPs,
				Endpoint:   p.Endpoint,
				// PersistentKeepalive has no range check anywhere in the
				// domain layer (unlike VlanIDs/Dnat.Port/Vpn.ListenPort in
				// this same file), so it is clamped rather than cast.
				PersistentKeepalive: clampInt32(p.PersistentKeepalive),
			}
		})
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
		ids := mapSlice(v.GetVlanIds(), func(id int32) int {
			return int(id)
		})
		var addresses []schema.VlanAddress
		if len(v.GetAddresses()) > 0 {
			addresses = mapSlice(v.GetAddresses(), func(a *heraclesv1.VlanAddress) schema.VlanAddress {
				return schema.VlanAddress{VlanID: int(a.GetVlanId()), Address: a.GetAddress()}
			})
		}
		vlans[i] = schema.VlanRule{Iface: v.GetIface(), Mode: schema.VlanMode(v.GetMode()), VlanIDs: ids, Addresses: addresses}
	}
	mirrors := mapSlice(c.GetMirrors(), func(m *heraclesv1.MirrorRule) schema.MirrorRule {
		return schema.MirrorRule{From: m.GetFrom(), To: m.GetTo(), Direction: schema.MirrorDirection(m.GetDirection())}
	})
	routes := mapSlice(c.GetRoutes(), func(r *heraclesv1.RouteRule) schema.RouteRule {
		return schema.RouteRule{Destination: r.GetDestination(), Via: r.GetVia()}
	})
	dnat := mapSlice(c.GetDnat(), func(d *heraclesv1.DnatRule) schema.DnatRule {
		return schema.DnatRule{Port: int(d.GetPort()), DestIP: d.GetDestIp(), DestPort: int(d.GetDestPort())}
	})
	forwardAllow := mapSlice(c.GetForwardAllow(), func(f *heraclesv1.ForwardAllowRule) schema.ForwardAllowRule {
		return schema.ForwardAllowRule{
			InIface:  f.GetInIface(),
			OutIface: f.GetOutIface(),
			Protocol: schema.ForwardProtocol(f.GetProtocol()),
			SrcIP:    f.GetSrcIp(),
			DstIP:    f.GetDstIp(),
			DstPort:  int(f.GetDstPort()),
			SrcMAC:   f.GetSrcMac(),
		}
	})
	rateLimit := mapSlice(c.GetRateLimit(), func(r *heraclesv1.RateLimitRule) schema.RateLimitRule {
		return schema.RateLimitRule{Iface: r.GetIface(), Rate: r.GetRate()}
	})
	var vpn *schema.VpnConfig
	if c.GetVpn() != nil {
		peers := mapSlice(c.GetVpn().GetPeers(), func(p *heraclesv1.WireguardPeer) schema.WireguardPeer {
			return schema.WireguardPeer{
				PublicKey:           p.GetPublicKey(),
				AllowedIPs:          p.GetAllowedIps(),
				Endpoint:            p.GetEndpoint(),
				PersistentKeepalive: int(p.GetPersistentKeepalive()),
			}
		})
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
