package scenario

import (
	"slices"
	"time"

	"heracles/backend/schema"
)

// Domain-to-raw conversions, the reverse of validation: every value converted
// here decodes back unchanged, so a descriptor can be rewritten.

// nodeToRaw converts a validated node back to its on-disk shape.
func nodeToRaw(n schema.Node) rawNode {
	return rawNode{
		ID:             n.ID,
		Name:           n.Name,
		Type:           n.Type,
		Runtime:        string(n.Runtime),
		Image:          imageSourceToRaw(n.Image),
		Cmd:            n.Cmd,
		Script:         n.Script,
		NetworkDevice:  networkDeviceToRaw(n.NetworkDevice),
		Env:            n.Env,
		Binds:          n.Binds,
		SeedFiles:      n.SeedFiles,
		PublishedPorts: n.PublishedPorts,
		Plant:          plantToRaw(n.Plant),
		Controller:     controllerToRaw(n.Controller),
		VM:             vmSourceToRaw(n.VM),
		OpenPLC:        openPLCToRaw(n.OpenPLC),
		Hardware:       n.Hardware,
		Protocols:      n.Protocols,
		UI:             n.UI,
		URL:            n.URL,
		Interfaces:     toRawInterfaces(n.Interfaces),
		Gateway:        n.Gateway,
		Category:       n.Category,
		Resources:      n.Resources,
		Security:       n.Security,
		Egress:         n.Egress,
		Resolver:       n.Resolver,
		Actor:          n.Actor,
		ModelProviders: n.ModelProviders,
		Proxy:          n.Proxy,
		DNS:            n.DNS,
	}
}

// openPLCToRaw converts an OpenPLC source back to its on-disk shape; nil
// stays nil. A legacy io map is written back as it was read: it renames the
// program's variables to the scenario's signal names, which the program
// itself cannot hold.
func openPLCToRaw(o *schema.OpenPLCSource) *rawOpenPLC {
	if o == nil {
		return nil
	}
	return &rawOpenPLC{
		Program: o.Program,
		IO:      o.IO,
		Inputs:  o.Inputs,
		Outputs: o.Outputs,
		Step:    durationToRaw(o.Step),
	}
}

// networkDeviceToRaw converts a network device config back to its on-disk
// shape, writing empty lists as nil; nil stays nil.
func networkDeviceToRaw(c *schema.NetworkDeviceConfig) *rawNetworkDevice {
	if c == nil {
		return nil
	}
	return &rawNetworkDevice{
		Vlans:        nilIfEmpty(c.Vlans),
		STP:          c.STP,
		Mirrors:      nilIfEmpty(c.Mirrors),
		Router:       c.Router,
		Routes:       nilIfEmpty(c.Routes),
		NAT:          c.NAT,
		Dnat:         nilIfEmpty(c.Dnat),
		ForwardAllow: nilIfEmpty(c.ForwardAllow),
		RateLimit:    nilIfEmpty(c.RateLimit),
		Firewall:     c.Firewall,
		LogDrops:     c.LogDrops,
		VPN:          c.VPN,
		Routing:      routingToRaw(c.Routing),
		CustomLines:  c.CustomLines,
	}
}

// routingToRaw converts a validated routing block back to its on-disk shape,
// with the same nil-for-empty lists validate produces.
func routingToRaw(r *schema.RoutingConfig) *rawRouting {
	if r == nil {
		return nil
	}
	raw := &rawRouting{RouterID: r.RouterID}
	if r.OSPF != nil {
		raw.OSPF = &rawOSPF{Interfaces: ospfInterfacesToRaw(r.OSPF.Interfaces), Redistribute: sourcesToRaw(r.OSPF.Redistribute)}
		if r.OSPF.Auth != nil {
			raw.OSPF.Auth = &rawOSPFAuth{KeyID: int64(r.OSPF.Auth.KeyID), Key: r.OSPF.Auth.Key}
		}
	}
	if r.OSPF6 != nil {
		raw.OSPF6 = &rawOSPF6{Interfaces: ospfInterfacesToRaw(r.OSPF6.Interfaces), Redistribute: sourcesToRaw(r.OSPF6.Redistribute)}
		if a := r.OSPF6.Auth; a != nil {
			raw.OSPF6.Auth = &rawOSPF6Auth{KeyID: int64(a.KeyID), Algorithm: string(a.Algorithm), Key: a.Key}
		}
	}
	if r.RIP != nil {
		raw.RIP = &rawRIP{Interfaces: nilIfEmpty(r.RIP.Interfaces), Auth: passwordAuthToRaw(r.RIP.Auth), Redistribute: sourcesToRaw(r.RIP.Redistribute)}
	}
	if r.RIPng != nil {
		raw.RIPng = &rawRIPng{Interfaces: nilIfEmpty(r.RIPng.Interfaces), Redistribute: sourcesToRaw(r.RIPng.Redistribute)}
	}
	if r.ISIS != nil {
		interfaces := make([]rawISISInterface, len(r.ISIS.Interfaces))
		for i, ifc := range r.ISIS.Interfaces {
			interfaces[i] = rawISISInterface{Iface: ifc.Iface, Metric: int64(ifc.Metric), Passive: ifc.Passive, Network: string(ifc.Network)}
		}
		raw.ISIS = &rawISIS{
			NET:          r.ISIS.NET,
			Level:        string(r.ISIS.Level),
			Interfaces:   nilIfEmpty(interfaces),
			Auth:         passwordAuthToRaw(r.ISIS.Auth),
			Redistribute: sourcesToRaw(r.ISIS.Redistribute),
		}
	}
	if r.BGP != nil {
		neighbors := make([]rawBGPNeighbor, len(r.BGP.Neighbors))
		for i, n := range r.BGP.Neighbors {
			neighbors[i] = rawBGPNeighbor{
				Address:     n.Address,
				RemoteASN:   int64(n.RemoteASN),
				Password:    n.Password,
				PrefixesIn:  n.PrefixesIn,
				PrefixesOut: n.PrefixesOut,
				MaxPrefix:   int64(n.MaxPrefix),
			}
		}
		raw.BGP = &rawBGP{
			ASN:          int64(r.BGP.ASN),
			Neighbors:    nilIfEmpty(neighbors),
			Networks:     r.BGP.Networks,
			Redistribute: sourcesToRaw(r.BGP.Redistribute),
		}
	}
	for _, v := range r.VRRP {
		rv := rawVRRP{Iface: v.Iface, VRID: int64(v.VRID), VirtualIPs: v.VirtualIPs, Priority: int64(v.Priority), Version: int64(v.Version)}
		// Preempt is on by default, so only its opt-out is written.
		if !v.Preempt {
			rv.Preempt = new(bool)
		}
		raw.VRRP = append(raw.VRRP, rv)
	}
	return raw
}

// ospfInterfacesToRaw converts the interface list OSPFv2 and OSPFv3 share.
func ospfInterfacesToRaw(interfaces []schema.OSPFInterface) []rawOSPFInterface {
	raw := make([]rawOSPFInterface, len(interfaces))
	for i, ifc := range interfaces {
		raw[i] = rawOSPFInterface{Iface: ifc.Iface, Area: ifc.Area, Cost: int64(ifc.Cost), Passive: ifc.Passive, Network: string(ifc.Network)}
	}
	return nilIfEmpty(raw)
}

// passwordAuthToRaw converts a RIP or IS-IS password back; nil stays nil.
func passwordAuthToRaw(a *schema.PasswordAuth) *rawPasswordAuth {
	if a == nil {
		return nil
	}
	return &rawPasswordAuth{Mode: string(a.Mode), Key: a.Key}
}

// sourcesToRaw converts a redistribution list back to its on-disk strings.
func sourcesToRaw(sources []schema.RouteSource) []string {
	raw := make([]string, len(sources))
	for i, s := range sources {
		raw[i] = string(s)
	}
	return nilIfEmpty(raw)
}

// toRawLayout converts a validated layout map back to its on-disk shape.
func toRawLayout(layout map[string]schema.NodeLayout, nodes []schema.Node) map[string]rawNodeLayout {
	if len(layout) == 0 {
		return nil
	}
	names := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		names[n.Name] = true
	}
	out := make(map[string]rawNodeLayout, len(layout))
	for name, l := range layout {
		if !names[name] {
			continue
		}
		out[name] = l
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// toRawBusLayout converts the buses' canvas positions back to their on-disk
// shape, dropping the entries of buses absent from buses; nil when none is
// left.
func toRawBusLayout(layout map[string]schema.BusLayout, buses []schema.Bus) map[string]rawBusLayout {
	names := make(map[string]bool, len(buses))
	for _, b := range buses {
		names[b.Name] = true
	}
	out := make(map[string]rawBusLayout, len(layout))
	for name, l := range layout {
		if names[name] {
			out[name] = l
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// toRawAnnotations converts the canvas drawing layer back to its on-disk
// shape, dropping the arrow anchors on nodes absent from nodes: such an end
// becomes a free point at its last drawn position.
func toRawAnnotations(annotations []schema.Annotation, nodes []schema.Node) []rawAnnotation {
	if len(annotations) == 0 {
		return nil
	}
	names := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		names[n.Name] = true
	}
	out := slices.Clone(annotations)
	for i := range out {
		for _, anchor := range []**schema.AnnotationAnchor{&out[i].StartAnchor, &out[i].EndAnchor} {
			if *anchor != nil && !names[(*anchor).Node] {
				*anchor = nil
			}
		}
	}
	return out
}

// imageSourceToRaw converts an image source back to its on-disk shape; nil stays nil.
func imageSourceToRaw(s *schema.ImageSource) *rawImage {
	if s == nil {
		return nil
	}
	return &rawImage{
		Ref:      s.Ref,
		Build:    s.Build,
		Packages: s.Packages,
	}
}

// plantToRaw converts a plant spec back to its on-disk shape; nil stays nil.
// Only a device plant writes its sensors and actuators: a script or an FMU
// declares its own, so a legacy list read from the file is never written
// back.
func plantToRaw(p *schema.Plant) *rawPlant {
	if p == nil {
		return nil
	}
	raw := &rawPlant{
		Script: p.Script,
		FMU:    p.FMU,
		Device: p.Device,
		Step:   durationToRaw(p.Step),
	}
	if p.Device != "" {
		raw.Sensors, raw.Actuators = p.Sensors, p.Actuators
	}
	return raw
}

// controllerToRaw converts a controller spec back to its on-disk shape; nil
// stays nil. Its inputs and outputs are the script's INPUTS and OUTPUTS, so
// a legacy list read from the file is never written back.
func controllerToRaw(c *schema.Controller) *rawController {
	if c == nil {
		return nil
	}
	return &rawController{Script: c.Script, Step: durationToRaw(c.Step)}
}

// vmSourceToRaw converts a vm source back to its on-disk shape; nil stays nil.
func vmSourceToRaw(v *schema.VMSource) *rawVM {
	if v == nil {
		return nil
	}
	return &rawVM{
		Disk:       v.Disk,
		CPU:        v.CPU,
		MemoryMiB:  v.MemoryMiB,
		Firmware:   string(v.Firmware),
		NIC:        string(v.NIC),
		Ready:      rawVMReady{Port: v.Ready.Port},
		USBImage:   v.USBImage,
		Boot:       string(nonDefault(v.Boot, schema.DefaultVMBoot)),
		KernelArgs: v.KernelArgs,
		Initrd:     v.Initrd,
		DiskBus:    string(nonDefault(v.DiskBus, schema.DefaultVMDiskBus)),
		Display:    string(nonDefault(v.Display, schema.DefaultVMDisplay)),
		Accel:      string(nonDefault(v.Accel, schema.DefaultVMAccel)),
		CPUModel:   v.CPUModel,
		Arch:       string(nonDefault(v.Arch, schema.DefaultVMArch)),
	}
}

// nonDefault returns v, or the zero value when v is def, so a save leaves a
// defaulted trait out of the file.
func nonDefault[T comparable](v, def T) T {
	var zero T
	if v == def {
		return zero
	}
	return v
}

// toRawLinks converts validated links back to their on-disk shape.
func toRawLinks(links []schema.Link) []rawLink {
	out := make([]rawLink, len(links))
	for i, l := range links {
		out[i] = linkToRaw(l)
	}
	return out
}

// linkToRaw converts one validated link back to its on-disk shape.
func linkToRaw(l schema.Link) rawLink {
	raw := rawLink{
		Endpoints: []rawEndpoint{l.A, l.B},
	}
	// A clean link writes no conditioning block.
	if l.Conditioned() {
		raw.Conditioning = &rawLinkConditioning{AToB: conditioningToRaw(l.AToB), BToA: conditioningToRaw(l.BToA)}
	}
	return raw
}

// conditioningToRaw converts one direction to its on-disk shape, nil for a
// clean direction so it is omitted.
func conditioningToRaw(c schema.Conditioning) *rawConditioning {
	if c.IsZero() {
		return nil
	}
	return &rawConditioning{
		Delay:   durationToRaw(c.Delay),
		Jitter:  durationToRaw(c.Jitter),
		Loss:    c.LossPercent,
		Corrupt: c.CorruptPercent,
		Rate:    c.RateBitsPerSec,
	}
}

// durationToRaw renders d as a duration string, empty for zero so it is
// omitted.
func durationToRaw(d time.Duration) string {
	if d == 0 {
		return ""
	}
	return d.String()
}

// toRawInterfaces converts a node's validated interfaces back to their
// on-disk shape.
func toRawInterfaces(ifaces []schema.Interface) []rawInterface {
	if ifaces == nil {
		return nil
	}
	out := make([]rawInterface, len(ifaces))
	for i, iface := range ifaces {
		out[i] = rawInterface{Name: iface.Name, Address: iface.Address, MAC: iface.MAC}
		if iface.Radio != nil {
			radio := radioToRaw(*iface.Radio)
			out[i].Radio = &radio
		}
	}
	return out
}

// radioToRaw converts one validated radio back to its on-disk shape.
func radioToRaw(r schema.Radio) rawRadio {
	return rawRadio{
		Port:         r.Port,
		Role:         string(r.Role),
		SSID:         r.SSID,
		FrequencyMHz: r.FrequencyMHz,
		Security:     radioSecurityToRaw(r.Security),
		Bridge:       r.Bridge,
		HiddenSSID:   r.HiddenSSID,
		MACAllowlist: r.MACAllowlist,
		MACDenylist:  r.MACDenylist,
	}
}

// radioSecurityToRaw writes a radio's security back to its on-disk block.
func radioSecurityToRaw(s schema.RadioSecurity) *rawRadioSecurity {
	if s.Passphrase == "" && s.Enterprise == nil && (s.Mode == schema.SecurityOpen || s.Mode == "") {
		return nil
	}
	return &s
}

// toRawBuses converts validated buses back to their on-disk shape.
func toRawBuses(buses []schema.Bus) []rawBus {
	out := make([]rawBus, len(buses))
	for i, b := range buses {
		out[i] = busToRaw(b)
	}
	return out
}

// busToRaw converts one validated bus back to its on-disk shape.
func busToRaw(b schema.Bus) rawBus {
	return rawBus{
		Name:    b.Name,
		Kind:    string(b.Kind),
		Members: b.Members,
		CAN:     b.CAN,
	}
}
