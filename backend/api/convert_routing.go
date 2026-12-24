package api

import (
	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"
)

// toProtoRouting converts a node's dynamic routing block to its wire form;
// nil stays nil (no routing).
func toProtoRouting(r *schema.RoutingConfig) *heraclesv1.RoutingConfig {
	if r == nil {
		return nil
	}
	out := &heraclesv1.RoutingConfig{RouterId: r.RouterID}
	if r.OSPF != nil {
		out.Ospf = &heraclesv1.OspfConfig{Interfaces: ospfInterfacesToProto(r.OSPF.Interfaces), Redistribute: sourcesToProto(r.OSPF.Redistribute)}
		if r.OSPF.Auth != nil {
			out.Ospf.Auth = &heraclesv1.OspfAuth{
				KeyId: uint32(r.OSPF.Auth.KeyID), // #nosec G115 -- key_id is validated in [1, 255]
				Key:   r.OSPF.Auth.Key,
			}
		}
	}
	if r.OSPF6 != nil {
		out.Ospf6 = &heraclesv1.Ospf6Config{Interfaces: ospfInterfacesToProto(r.OSPF6.Interfaces), Redistribute: sourcesToProto(r.OSPF6.Redistribute)}
		if a := r.OSPF6.Auth; a != nil {
			out.Ospf6.Auth = &heraclesv1.Ospf6Auth{
				KeyId:     uint32(a.KeyID), // #nosec G115 -- key_id is validated in [1, 65535]
				Algorithm: string(a.Algorithm),
				Key:       a.Key,
			}
		}
	}
	if r.RIP != nil {
		interfaces := mapSlice(r.RIP.Interfaces, func(ifc schema.RIPInterface) *heraclesv1.RipInterface {
			return &heraclesv1.RipInterface{Iface: ifc.Iface, Passive: ifc.Passive}
		})
		out.Rip = &heraclesv1.RipConfig{Interfaces: interfaces, Auth: passwordAuthToProto(r.RIP.Auth), Redistribute: sourcesToProto(r.RIP.Redistribute)}
	}
	if r.RIPng != nil {
		interfaces := mapSlice(r.RIPng.Interfaces, func(ifc schema.RIPngInterface) *heraclesv1.RipngInterface {
			return &heraclesv1.RipngInterface{Iface: ifc.Iface}
		})
		out.Ripng = &heraclesv1.RipngConfig{Interfaces: interfaces, Redistribute: sourcesToProto(r.RIPng.Redistribute)}
	}
	if r.ISIS != nil {
		interfaces := mapSlice(r.ISIS.Interfaces, func(ifc schema.ISISInterface) *heraclesv1.IsisInterface {
			return &heraclesv1.IsisInterface{
				Iface:   ifc.Iface,
				Metric:  uint32(ifc.Metric), // #nosec G115 -- metric is validated in [0, 16777215]
				Passive: ifc.Passive,
				Network: string(ifc.Network),
			}
		})
		out.Isis = &heraclesv1.IsisConfig{
			Net:          r.ISIS.NET,
			Level:        string(r.ISIS.Level),
			Interfaces:   interfaces,
			Auth:         passwordAuthToProto(r.ISIS.Auth),
			Redistribute: sourcesToProto(r.ISIS.Redistribute),
		}
	}
	if r.BGP != nil {
		neighbors := mapSlice(r.BGP.Neighbors, func(n schema.BGPNeighbor) *heraclesv1.BgpNeighbor {
			return &heraclesv1.BgpNeighbor{
				Address:     n.Address,
				RemoteAsn:   n.RemoteASN,
				Password:    n.Password,
				PrefixesIn:  n.PrefixesIn,
				PrefixesOut: n.PrefixesOut,
				MaxPrefix:   n.MaxPrefix,
			}
		})
		out.Bgp = &heraclesv1.BgpConfig{
			Asn:          r.BGP.ASN,
			Neighbors:    neighbors,
			Networks:     r.BGP.Networks,
			Redistribute: sourcesToProto(r.BGP.Redistribute),
		}
	}
	for _, v := range r.VRRP {
		out.Vrrp = append(out.Vrrp, &heraclesv1.VrrpInstance{
			Iface:      v.Iface,
			Vrid:       uint32(v.VRID), // #nosec G115 -- vrid is validated in [1, 255]
			VirtualIps: v.VirtualIPs,
			Priority:   uint32(v.Priority), // #nosec G115 -- priority is validated in [0, 254]
			Preempt:    &v.Preempt,
			Version:    uint32(v.Version), // #nosec G115 -- version is validated as 0, 2 or 3
		})
	}
	return out
}

// fromProtoRouting converts a wire routing block back to the domain form.
// Empty wire lists become nil, the same nil-for-empty validation produces, so
// a round trip compares equal.
func fromProtoRouting(r *heraclesv1.RoutingConfig) *schema.RoutingConfig {
	if r == nil {
		return nil
	}
	out := &schema.RoutingConfig{RouterID: r.GetRouterId()}
	if o := r.GetOspf(); o != nil {
		out.OSPF = &schema.OSPFConfig{Interfaces: ospfInterfacesFromProto(o.GetInterfaces()), Redistribute: sourcesFromProto(o.GetRedistribute())}
		if a := o.GetAuth(); a != nil {
			out.OSPF.Auth = &schema.OSPFAuth{KeyID: int(a.GetKeyId()), Key: a.GetKey()}
		}
	}
	if o := r.GetOspf6(); o != nil {
		out.OSPF6 = &schema.OSPF6Config{Interfaces: ospfInterfacesFromProto(o.GetInterfaces()), Redistribute: sourcesFromProto(o.GetRedistribute())}
		if a := o.GetAuth(); a != nil {
			out.OSPF6.Auth = &schema.OSPF6Auth{KeyID: int(a.GetKeyId()), Algorithm: schema.OSPF6Algorithm(a.GetAlgorithm()), Key: a.GetKey()}
		}
	}
	if rp := r.GetRip(); rp != nil {
		interfaces := unsetIfEmpty(mapSlice(rp.GetInterfaces(), func(ifc *heraclesv1.RipInterface) schema.RIPInterface {
			return schema.RIPInterface{Iface: ifc.GetIface(), Passive: ifc.GetPassive()}
		}))
		out.RIP = &schema.RIPConfig{Interfaces: interfaces, Auth: passwordAuthFromProto(rp.GetAuth()), Redistribute: sourcesFromProto(rp.GetRedistribute())}
	}
	if rp := r.GetRipng(); rp != nil {
		interfaces := unsetIfEmpty(mapSlice(rp.GetInterfaces(), func(ifc *heraclesv1.RipngInterface) schema.RIPngInterface {
			return schema.RIPngInterface{Iface: ifc.GetIface()}
		}))
		out.RIPng = &schema.RIPngConfig{Interfaces: interfaces, Redistribute: sourcesFromProto(rp.GetRedistribute())}
	}
	if is := r.GetIsis(); is != nil {
		interfaces := unsetIfEmpty(mapSlice(is.GetInterfaces(), func(ifc *heraclesv1.IsisInterface) schema.ISISInterface {
			return schema.ISISInterface{
				Iface:   ifc.GetIface(),
				Metric:  int(ifc.GetMetric()),
				Passive: ifc.GetPassive(),
				Network: schema.InterfaceNetworkType(ifc.GetNetwork()),
			}
		}))
		out.ISIS = &schema.ISISConfig{
			NET:          is.GetNet(),
			Level:        schema.ISISLevel(is.GetLevel()),
			Interfaces:   interfaces,
			Auth:         passwordAuthFromProto(is.GetAuth()),
			Redistribute: sourcesFromProto(is.GetRedistribute()),
		}
	}
	if b := r.GetBgp(); b != nil {
		neighbors := unsetIfEmpty(mapSlice(b.GetNeighbors(), func(n *heraclesv1.BgpNeighbor) schema.BGPNeighbor {
			return schema.BGPNeighbor{
				Address:     n.GetAddress(),
				RemoteASN:   n.GetRemoteAsn(),
				Password:    n.GetPassword(),
				PrefixesIn:  unsetIfEmpty(n.GetPrefixesIn()),
				PrefixesOut: unsetIfEmpty(n.GetPrefixesOut()),
				MaxPrefix:   n.GetMaxPrefix(),
			}
		}))
		out.BGP = &schema.BGPConfig{
			ASN:          b.GetAsn(),
			Neighbors:    neighbors,
			Networks:     unsetIfEmpty(b.GetNetworks()),
			Redistribute: sourcesFromProto(b.GetRedistribute()),
		}
	}
	for _, v := range r.GetVrrp() {
		out.VRRP = append(out.VRRP, schema.VRRPInstance{
			Iface:      v.GetIface(),
			VRID:       int(v.GetVrid()),
			VirtualIPs: unsetIfEmpty(v.GetVirtualIps()),
			Priority:   int(v.GetPriority()),
			Preempt:    v.Preempt == nil || v.GetPreempt(),
			Version:    int(v.GetVersion()),
		})
	}
	return out
}

// ospfInterfacesToProto converts the interface list OSPFv2 and OSPFv3 share.
func ospfInterfacesToProto(interfaces []schema.OSPFInterface) []*heraclesv1.OspfInterface {
	out := mapSlice(interfaces, func(ifc schema.OSPFInterface) *heraclesv1.OspfInterface {
		return &heraclesv1.OspfInterface{
			Iface:   ifc.Iface,
			Area:    ifc.Area,
			Cost:    uint32(ifc.Cost), // #nosec G115 -- cost is validated in [0, 65535]
			Passive: ifc.Passive,
			Network: string(ifc.Network),
		}
	})
	return out
}

// ospfInterfacesFromProto converts wire OSPF interfaces back; empty is nil.
func ospfInterfacesFromProto(interfaces []*heraclesv1.OspfInterface) []schema.OSPFInterface {
	out := unsetIfEmpty(mapSlice(interfaces, func(ifc *heraclesv1.OspfInterface) schema.OSPFInterface {
		return schema.OSPFInterface{
			Iface:   ifc.GetIface(),
			Area:    ifc.GetArea(),
			Cost:    int(ifc.GetCost()),
			Passive: ifc.GetPassive(),
			Network: schema.InterfaceNetworkType(ifc.GetNetwork()),
		}
	}))
	return out
}

// passwordAuthToProto converts a RIP or IS-IS password; nil stays nil.
func passwordAuthToProto(a *schema.PasswordAuth) *heraclesv1.PasswordAuth {
	if a == nil {
		return nil
	}
	return &heraclesv1.PasswordAuth{Mode: string(a.Mode), Key: a.Key}
}

// passwordAuthFromProto converts a wire password back; nil stays nil.
func passwordAuthFromProto(a *heraclesv1.PasswordAuth) *schema.PasswordAuth {
	if a == nil {
		return nil
	}
	return &schema.PasswordAuth{Mode: schema.PasswordAuthMode(a.GetMode()), Key: a.GetKey()}
}

// sourcesToProto converts a redistribution list to its wire strings.
func sourcesToProto(sources []schema.RouteSource) []string {
	if len(sources) == 0 {
		return nil
	}
	out := mapSlice(sources, func(s schema.RouteSource) string {
		return string(s)
	})
	return out
}

// sourcesFromProto converts wire redistribution strings back; empty is nil.
func sourcesFromProto(sources []string) []schema.RouteSource {
	if len(sources) == 0 {
		return nil
	}
	out := mapSlice(sources, func(s string) schema.RouteSource {
		return schema.RouteSource(s)
	})
	return out
}
