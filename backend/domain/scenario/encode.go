package scenario

import (
	"time"

	"heracles/backend/schema"
)

// Domain-to-raw conversions, the reverse of validation: every value converted
// here decodes back unchanged, so a descriptor can be rewritten.

// toRawSignals converts validated signals back to their on-disk shape.
func toRawSignals(signals []schema.Signal) []rawSignal {
	out := make([]rawSignal, len(signals))
	for i, s := range signals {
		out[i] = signalToRaw(s)
	}
	return out
}

// signalToRaw converts one validated signal back to its on-disk shape.
func signalToRaw(s schema.Signal) rawSignal {
	return rawSignal{ID: s.ID}
}

// nodeToRaw converts a validated node back to its on-disk shape.
func nodeToRaw(n schema.Node) rawNode {
	return rawNode{
		ID:             n.ID,
		Name:           n.Name,
		Type:           n.Type,
		Runtime:        string(n.Runtime),
		Image:          imageSourceToRaw(n.Image),
		Cmd:            listOf(n.Cmd),
		Script:         n.Script,
		NetworkDevice:  networkDeviceToRaw(n.NetworkDevice),
		Env:            n.Env,
		Binds:          listOf(n.Binds),
		SeedFiles:      listOf(seedFilesToRaw(n.SeedFiles)),
		PublishedPorts: listOf(n.PublishedPorts),
		Plant:          plantToRaw(n.Plant),
		Controller:     controllerToRaw(n.Controller),
		VM:             vmSourceToRaw(n.VM),
		OpenPLC:        openPLCToRaw(n.OpenPLC),
		Hardware:       hardwareSpecToRaw(n.Hardware),
		Protocols:      listOf(toRawProtocolBindings(n.Protocols)),
		UI:             nodeUIToRaw(n.UI),
		URL:            stringOf(n.URL),
		Interfaces:     listOf(toRawInterfaces(n.Interfaces)),
		Gateway:        n.Gateway,
		Category:       n.Category,
		Resources:      resourcesToRaw(n.Resources),
		Security:       containerSecurityToRaw(n.Security),
		Egress:         egressToRaw(n.Egress),
		Resolver:       n.Resolver,
		Actor:          n.Actor,
		ModelProviders: listOf(modelProvidersToRaw(n.ModelProviders)),
		Proxy:          proxyToRaw(n.Proxy),
		DNS:            dnsToRaw(n.DNS),
	}
}

// modelProvidersToRaw renders an actor's provider chain back to its on-disk
// shape; nil stays nil.
func modelProvidersToRaw(providers []schema.ModelProvider) []rawModelProvider {
	if providers == nil {
		return nil
	}
	out := make([]rawModelProvider, len(providers))
	for i, p := range providers {
		out[i] = rawModelProvider(p)
	}
	return out
}

// dnsToRaw renders a dns block back to its on-disk shape.
func dnsToRaw(d *schema.DNSConfig) *rawDNS {
	if d == nil {
		return nil
	}
	return &rawDNS{Records: d.Records}
}

// proxyToRaw renders a proxy block back to its on-disk shape.
func proxyToRaw(p *schema.ProxyConfig) *rawProxy {
	if p == nil {
		return nil
	}
	return &rawProxy{Upstream: p.Upstream, Ports: p.Ports}
}

// hardwareSpecToRaw renders a hardware attachment back to its on-disk shape.
func hardwareSpecToRaw(h *schema.HardwareSpec) *rawHardwareSpec {
	if h == nil {
		return nil
	}
	return &rawHardwareSpec{Kind: string(h.Kind), Port: h.Port, Mode: string(h.Mode)}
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

// nodeUIToRaw converts a node's UI hints back to their on-disk shape; nil stays nil.
func nodeUIToRaw(u *schema.NodeUI) *rawUI {
	if u == nil {
		return nil
	}
	return &rawUI{Icon: u.Icon, Label: u.Label, Description: u.Description}
}

// resourcesToRaw converts resource limits back to their on-disk shape; nil stays nil.
func resourcesToRaw(r *schema.Resources) *rawResources {
	if r == nil {
		return nil
	}
	return &rawResources{CPU: r.CPU, MemoryMiB: r.MemoryMiB, CPUSet: r.CPUSet}
}

// containerSecurityToRaw converts container security options back to their
// on-disk shape; nil stays nil.
func containerSecurityToRaw(s *schema.ContainerSecurity) *rawContainerSecurity {
	if s == nil {
		return nil
	}
	return &rawContainerSecurity{
		User:               s.User,
		ReadonlyRootfs:     s.ReadonlyRootfs,
		SecurityOpt:        s.SecurityOpt,
		PidsLimit:          s.PidsLimit,
		CapAdd:             s.CapAdd,
		UsernsMode:         s.UsernsMode,
		AllowNewPrivileges: s.AllowNewPrivileges,
	}
}

// egressToRaw converts an egress policy back to its on-disk shape; nil stays nil.
func egressToRaw(e *schema.Egress) *rawEgress {
	if e == nil {
		return nil
	}
	return &rawEgress{Mode: string(e.Mode), Allow: e.Allow}
}

// networkDeviceToRaw converts a network device config back to its on-disk
// shape, writing empty lists as nil; nil stays nil.
func networkDeviceToRaw(c *schema.NetworkDeviceConfig) *rawNetworkDevice {
	if c == nil {
		return nil
	}
	vlans := make([]rawVlanRule, len(c.Vlans))
	for i, v := range c.Vlans {
		addresses := make([]rawVlanAddress, len(v.Addresses))
		for j, a := range v.Addresses {
			addresses[j] = rawVlanAddress(a)
		}
		vlans[i] = rawVlanRule{Iface: v.Iface, Mode: string(v.Mode), VlanIDs: v.VlanIDs, Addresses: nilIfEmpty(addresses)}
	}
	mirrors := make([]rawMirrorRule, len(c.Mirrors))
	for i, m := range c.Mirrors {
		mirrors[i] = rawMirrorRule{From: m.From, To: m.To, Direction: string(m.Direction)}
	}
	routes := make([]rawRouteRule, len(c.Routes))
	for i, r := range c.Routes {
		routes[i] = rawRouteRule(r)
	}
	dnat := make([]rawDnatRule, len(c.Dnat))
	for i, d := range c.Dnat {
		dnat[i] = rawDnatRule(d)
	}
	forwardAllow := make([]rawForwardAllowRule, len(c.ForwardAllow))
	for i, f := range c.ForwardAllow {
		forwardAllow[i] = rawForwardAllowRule{
			InIface: f.InIface, OutIface: f.OutIface, Protocol: string(f.Protocol),
			SrcIP: f.SrcIP, DstIP: f.DstIP, DstPort: f.DstPort, SrcMAC: f.SrcMAC,
		}
	}
	rateLimit := make([]rawRateLimitRule, len(c.RateLimit))
	for i, r := range c.RateLimit {
		rateLimit[i] = rawRateLimitRule(r)
	}
	var vpn *rawVpnConfig
	if c.VPN != nil {
		peers := make([]rawWireguardPeer, len(c.VPN.Peers))
		for i, p := range c.VPN.Peers {
			peers[i] = rawWireguardPeer(p)
		}
		vpn = &rawVpnConfig{
			ListenPort: c.VPN.ListenPort,
			Address:    c.VPN.Address,
			PrivateKey: c.VPN.PrivateKey,
			Peers:      nilIfEmpty(peers),
		}
	}
	return &rawNetworkDevice{
		// Empty lists are written as nil so an untouched type field still compares
		// equal to the type's and is not frozen as an override.
		Vlans:        nilIfEmpty(vlans),
		STP:          c.STP,
		Mirrors:      nilIfEmpty(mirrors),
		Router:       c.Router,
		Routes:       nilIfEmpty(routes),
		NAT:          c.NAT,
		Dnat:         nilIfEmpty(dnat),
		ForwardAllow: nilIfEmpty(forwardAllow),
		RateLimit:    nilIfEmpty(rateLimit),
		Firewall:     c.Firewall,
		LogDrops:     c.LogDrops,
		VPN:          vpn,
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
		interfaces := make([]rawRIPInterface, len(r.RIP.Interfaces))
		for i, ifc := range r.RIP.Interfaces {
			interfaces[i] = rawRIPInterface(ifc)
		}
		raw.RIP = &rawRIP{Interfaces: nilIfEmpty(interfaces), Auth: passwordAuthToRaw(r.RIP.Auth), Redistribute: sourcesToRaw(r.RIP.Redistribute)}
	}
	if r.RIPng != nil {
		interfaces := make([]rawRIPngInterface, len(r.RIPng.Interfaces))
		for i, ifc := range r.RIPng.Interfaces {
			interfaces[i] = rawRIPngInterface(ifc)
		}
		raw.RIPng = &rawRIPng{Interfaces: nilIfEmpty(interfaces), Redistribute: sourcesToRaw(r.RIPng.Redistribute)}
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
		ifaces := make([]rawInterfaceLayout, len(l.Interfaces))
		for i, il := range l.Interfaces {
			ifaces[i] = rawInterfaceLayout(il)
		}
		out[name] = rawNodeLayout{X: l.X, Y: l.Y, Interfaces: ifaces}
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
			out[name] = rawBusLayout(l)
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
	out := make([]rawAnnotation, len(annotations))
	for i, a := range annotations {
		out[i] = rawAnnotation{
			ID:           a.ID,
			Kind:         string(a.Kind),
			X:            a.X,
			Y:            a.Y,
			W:            a.W,
			H:            a.H,
			X1:           a.X1,
			Y1:           a.Y1,
			X2:           a.X2,
			Y2:           a.Y2,
			Color:        a.Color,
			Label:        a.Label,
			Sublabel:     a.Sublabel,
			Text:         a.Text,
			Path:         a.Path,
			AspectRatio:  a.AspectRatio,
			Dashed:       a.Dashed,
			DoubleHeaded: a.DoubleHeaded,
			Protocol:     a.Protocol,
			BendX:        a.BendX,
			BendY:        a.BendY,
			Geometry:     string(a.Geometry),
			Filled:       a.Filled,
			StartAnchor:  anchorToRaw(a.StartAnchor, names),
			EndAnchor:    anchorToRaw(a.EndAnchor, names),
			Locked:       a.Locked,
			Alt:          a.Alt,
		}
	}
	return out
}

// anchorToRaw converts an arrow end's anchor back to its on-disk shape; nil
// when the end is free or its node is not among names.
func anchorToRaw(a *schema.AnnotationAnchor, names map[string]bool) *rawAnnotationAnchor {
	if a == nil || !names[a.Node] {
		return nil
	}
	return &rawAnnotationAnchor{Node: a.Node, Side: string(a.Side)}
}

// imageSourceToRaw converts an image source back to its on-disk shape; nil stays nil.
func imageSourceToRaw(s *schema.ImageSource) *rawImage {
	if s == nil {
		return nil
	}
	return &rawImage{
		Ref:      s.Ref,
		Build:    imageBuildToRaw(s.Build),
		Packages: imagePackagesToRaw(s.Packages),
	}
}

// imageBuildToRaw converts an image build back to its on-disk shape; nil stays nil.
func imageBuildToRaw(b *schema.ImageBuild) *rawImageBuild {
	if b == nil {
		return nil
	}
	return &rawImageBuild{Dockerfile: b.Dockerfile}
}

// imagePackagesToRaw converts an image's package list back to its on-disk
// shape; nil stays nil.
func imagePackagesToRaw(p *schema.ImagePackages) *rawImagePackages {
	if p == nil {
		return nil
	}
	return &rawImagePackages{Base: p.Base, Apt: p.Apt, Pip: p.Pip}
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

// toRawProtocolBindings converts protocol bindings back to their on-disk shape.
func toRawProtocolBindings(bindings []schema.ProtocolBinding) []rawProtocolBinding {
	if bindings == nil {
		return nil
	}
	out := make([]rawProtocolBinding, len(bindings))
	for i, b := range bindings {
		out[i] = rawProtocolBinding(b)
	}
	return out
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
		Endpoints:   []rawEndpoint{rawEndpoint(l.A), rawEndpoint(l.B)},
		RouteOffset: l.RouteOffset,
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
	return &rawRadioSecurity{Mode: string(s.Mode), Passphrase: s.Passphrase, Pmf: s.Pmf, Enterprise: enterpriseSecurityToRaw(s.Enterprise)}
}

// enterpriseSecurityToRaw writes an 802.1X/RADIUS block back to its on-disk shape.
func enterpriseSecurityToRaw(e *schema.EnterpriseSecurity) *rawEnterpriseSecurity {
	if e == nil {
		return nil
	}
	return &rawEnterpriseSecurity{
		RadiusServerAddr:   e.RadiusServerAddr,
		RadiusSharedSecret: e.RadiusSharedSecret,
		EAPMethod:          string(e.EAPMethod),
		Identity:           e.Identity,
		Password:           e.Password,
		ClientCert:         e.ClientCert,
		ClientKey:          e.ClientKey,
		CACert:             e.CACert,
	}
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
		CAN:     canBusToRaw(b.CAN),
	}
}

// canBusToRaw converts a bus's CAN line settings back to their on-disk shape.
func canBusToRaw(c *schema.CANBus) *rawCANBus {
	if c == nil {
		return nil
	}
	return &rawCANBus{Bitrate: c.Bitrate}
}

// seedFilesToRaw converts seeds to their on-disk form; nil stays nil.
func seedFilesToRaw(seeds []schema.SeedFile) []rawSeedFile {
	if seeds == nil {
		return nil
	}
	raw := make([]rawSeedFile, len(seeds))
	for i, s := range seeds {
		raw[i] = rawSeedFile(s)
	}
	return raw
}
