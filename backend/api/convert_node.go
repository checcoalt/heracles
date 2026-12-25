package api

import (
	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"google.golang.org/protobuf/types/known/durationpb"
)

// toProtoNode converts a domain node to its wire form.
func toProtoNode(n schema.Node) *heraclesv1.Node {
	return &heraclesv1.Node{
		Id:             n.ID,
		Name:           n.Name,
		Type:           n.Type,
		Configured:     n.Configured,
		Runtime:        string(n.Runtime),
		Image:          toProtoImageSource(n.Image),
		Cmd:            n.Cmd,
		Script:         n.Script,
		NetworkDevice:  toProtoNetworkDevice(n.NetworkDevice),
		Env:            n.Env,
		Binds:          n.Binds,
		SeedFiles:      mapSlice(n.SeedFiles, toProtoSeedFile),
		PublishedPorts: schema.PublishedPortRules(n.PublishedPorts),
		Plant:          toProtoPlant(n.Plant),
		Controller:     toProtoController(n.Controller),
		Vm:             toProtoVMSource(n.VM),
		Openplc:        toProtoOpenPLCSource(n.OpenPLC),
		Hardware:       toProtoHardwareSpec(n.Hardware),
		Protocols:      mapSlice(n.Protocols, toProtoProtocolBinding),
		Interfaces:     mapSlice(n.Interfaces, toProtoInterface),
		Gateway:        n.Gateway,
		Ui:             toProtoNodeUI(n.UI),
		Category:       n.Category,
		Resources:      toProtoResources(n.Resources),
		Url:            n.URL,
		Security:       toProtoContainerSecurity(n.Security),
		Egress:         toProtoEgress(n.Egress),
		Resolver:       n.Resolver,
		Actor:          n.Actor,
		ModelProviders: mapSlice(n.ModelProviders, toProtoModelProvider),
		Proxy:          toProtoProxy(n.Proxy),
		Dns:            toProtoDNS(n.DNS),
	}
}

// fromProtoNode converts a wire node to its domain form, failing on a malformed
// published port. Every other rule, enum values included, is scenario
// validation's.
func fromProtoNode(n *heraclesv1.Node) (schema.Node, error) {
	ports, err := schema.ParsePublishedPorts(n.GetPublishedPorts())
	if err != nil {
		return schema.Node{}, err
	}
	return schema.Node{
		ID:             n.GetId(),
		Name:           n.GetName(),
		Type:           n.GetType(),
		Configured:     n.GetConfigured(),
		Runtime:        schema.Runtime(n.GetRuntime()),
		Image:          fromProtoImageSource(n.GetImage()),
		Cmd:            n.GetCmd(),
		Script:         n.GetScript(),
		NetworkDevice:  fromProtoNetworkDevice(n.GetNetworkDevice()),
		Env:            n.GetEnv(),
		Binds:          n.GetBinds(),
		SeedFiles:      mapSlice(n.GetSeedFiles(), fromProtoSeedFile),
		PublishedPorts: ports,
		Plant:          fromProtoPlant(n.GetPlant()),
		Controller:     fromProtoController(n.GetController()),
		VM:             fromProtoVMSource(n.GetVm()),
		OpenPLC:        fromProtoOpenPLCSource(n.GetOpenplc()),
		Hardware:       fromProtoHardwareSpec(n.GetHardware()),
		Protocols:      mapSlice(n.GetProtocols(), fromProtoProtocolBinding),
		Interfaces:     mapSlice(n.GetInterfaces(), fromProtoInterface),
		Gateway:        n.GetGateway(),
		UI:             fromProtoNodeUI(n.GetUi()),
		Category:       n.GetCategory(),
		Resources:      fromProtoResources(n.GetResources()),
		URL:            n.GetUrl(),
		Security:       fromProtoContainerSecurity(n.GetSecurity()),
		Egress:         fromProtoEgress(n.GetEgress()),
		Resolver:       n.GetResolver(),
		Actor:          n.GetActor(),
		ModelProviders: mapSlice(n.GetModelProviders(), fromProtoModelProvider),
		Proxy:          fromProtoProxy(n.GetProxy()),
		DNS:            fromProtoDNS(n.GetDns()),
	}, nil
}

// mapSlice converts every element of in, giving nil for none: a repeated field
// has no presence on the wire.
func mapSlice[T, U any](in []T, convert func(T) U) []U {
	if len(in) == 0 {
		return nil
	}
	out := make([]U, len(in))
	for i, v := range in {
		out[i] = convert(v)
	}
	return out
}

// mapValues converts every value of in, giving nil for none.
func mapValues[K comparable, T, U any](in map[K]T, convert func(T) U) map[K]U {
	if len(in) == 0 {
		return nil
	}
	out := make(map[K]U, len(in))
	for k, v := range in {
		out[k] = convert(v)
	}
	return out
}

// toWire is a value of a closed set as the wire has it, the string
// scenario.yaml writes.
func toWire[T ~string](v T) string {
	return string(v)
}

// fromWire is the inverse of toWire; validation checks the value.
func fromWire[T ~string](v string) T {
	return T(v)
}

// toProtoResources converts a node's resource limits to their wire form; nil
// stays nil.
func toProtoResources(r *schema.Resources) *heraclesv1.Resources {
	if r == nil {
		return nil
	}
	return &heraclesv1.Resources{Cpu: r.CPU, MemoryMib: int32(r.MemoryMiB), Cpuset: r.CPUSet} // #nosec G115 -- validated to int32
}

// fromProtoResources is the inverse of toProtoResources.
func fromProtoResources(r *heraclesv1.Resources) *schema.Resources {
	if r == nil {
		return nil
	}
	return &schema.Resources{CPU: r.GetCpu(), MemoryMiB: int(r.GetMemoryMib()), CPUSet: r.GetCpuset()}
}

// toProtoContainerSecurity converts a node's container hardening to its wire form; nil stays nil.
func toProtoContainerSecurity(s *schema.ContainerSecurity) *heraclesv1.ContainerSecurity {
	if s == nil {
		return nil
	}
	return &heraclesv1.ContainerSecurity{
		User:               s.User,
		ReadonlyRootfs:     s.ReadonlyRootfs,
		SecurityOpt:        s.SecurityOpt,
		PidsLimit:          s.PidsLimit,
		CapAdd:             mapSlice(s.CapAdd, toWire),
		UsernsMode:         s.UsernsMode,
		AllowNewPrivileges: s.AllowNewPrivileges,
	}
}

// fromProtoContainerSecurity is the inverse of toProtoContainerSecurity.
func fromProtoContainerSecurity(s *heraclesv1.ContainerSecurity) *schema.ContainerSecurity {
	if s == nil {
		return nil
	}
	return &schema.ContainerSecurity{
		User:               s.GetUser(),
		ReadonlyRootfs:     s.GetReadonlyRootfs(),
		SecurityOpt:        s.GetSecurityOpt(),
		PidsLimit:          s.PidsLimit,
		CapAdd:             mapSlice(s.GetCapAdd(), fromWire[schema.Capability]),
		UsernsMode:         s.GetUsernsMode(),
		AllowNewPrivileges: s.AllowNewPrivileges,
	}
}

// toProtoProxy and fromProtoProxy map a proxy block; nil stays nil, so a
// non-proxy node carries none. A port always fits: scenario validation keeps
// it within 1-65535.
func toProtoProxy(p *schema.ProxyConfig) *heraclesv1.ProxyConfig {
	if p == nil {
		return nil
	}
	ports := mapSlice(p.Ports, func(port int) uint32 {
		// #nosec G115 -- validated to 1-65535
		return uint32(port)
	})
	return &heraclesv1.ProxyConfig{Upstream: p.Upstream, Ports: ports}
}

// fromProtoProxy is the inverse of toProtoProxy.
func fromProtoProxy(p *heraclesv1.ProxyConfig) *schema.ProxyConfig {
	if p == nil {
		return nil
	}
	ports := mapSlice(p.GetPorts(), func(port uint32) int {
		return int(port)
	})
	return &schema.ProxyConfig{Upstream: p.GetUpstream(), Ports: ports}
}

// toProtoModelProvider converts one provider of an actor's chain to its wire
// form.
func toProtoModelProvider(p schema.ModelProvider) *heraclesv1.ModelProvider {
	return &heraclesv1.ModelProvider{Name: p.Name, BaseUrl: p.BaseURL, Model: p.Model, ApiKey: p.APIKey, ExportKey: p.ExportKey, AllowInsecureHttp: p.AllowInsecureHTTP}
}

// fromProtoModelProvider is the inverse of toProtoModelProvider.
func fromProtoModelProvider(p *heraclesv1.ModelProvider) schema.ModelProvider {
	return schema.ModelProvider{Name: p.GetName(), BaseURL: p.GetBaseUrl(), Model: p.GetModel(), APIKey: p.GetApiKey(), ExportKey: p.GetExportKey(), AllowInsecureHTTP: p.GetAllowInsecureHttp()}
}

// toProtoDNS and fromProtoDNS map a dns block; nil stays nil, so a non-dns
// node carries none, while an empty zone stays a present, empty block.
func toProtoDNS(d *schema.DNSConfig) *heraclesv1.DnsConfig {
	if d == nil {
		return nil
	}
	return &heraclesv1.DnsConfig{Records: d.Records}
}

// fromProtoDNS is the inverse of toProtoDNS.
func fromProtoDNS(d *heraclesv1.DnsConfig) *schema.DNSConfig {
	if d == nil {
		return nil
	}
	if len(d.GetRecords()) == 0 {
		return &schema.DNSConfig{}
	}
	return &schema.DNSConfig{Records: d.GetRecords()}
}

// toProtoEgress maps a node's egress authorization; nil stays nil.
func toProtoEgress(e *schema.Egress) *heraclesv1.Egress {
	if e == nil {
		return nil
	}
	return &heraclesv1.Egress{Mode: string(e.Mode), Allow: e.Allow}
}

// fromProtoEgress is the inverse of toProtoEgress.
func fromProtoEgress(e *heraclesv1.Egress) *schema.Egress {
	if e == nil {
		return nil
	}
	return &schema.Egress{Mode: schema.EgressMode(e.GetMode()), Allow: e.GetAllow()}
}

// toProtoNodeUI converts a node's display hints to their wire form; nil stays nil.
func toProtoNodeUI(u *schema.NodeUI) *heraclesv1.NodeUI {
	if u == nil {
		return nil
	}
	return &heraclesv1.NodeUI{Icon: u.Icon, Label: u.Label, Description: u.Description}
}

// fromProtoNodeUI is the inverse of toProtoNodeUI.
func fromProtoNodeUI(u *heraclesv1.NodeUI) *schema.NodeUI {
	if u == nil {
		return nil
	}
	return &schema.NodeUI{Icon: u.GetIcon(), Label: u.GetLabel(), Description: u.GetDescription()}
}

// toProtoProtocolType converts a protocol descriptor to its wire form.
func toProtoProtocolType(t schema.ProtocolType) *heraclesv1.ProtocolType {
	return &heraclesv1.ProtocolType{
		Id:    t.ID,
		Label: t.Label,
		Roles: mapSlice(t.Roles, func(r schema.ProtocolRole) *heraclesv1.ProtocolRole {
			return &heraclesv1.ProtocolRole{Id: r.ID, Label: r.Label}
		}),
		Config:        mapSlice(t.Config, toProtoFieldSpec),
		AddressFormat: t.AddressFormat,
	}
}

// toProtoFieldSpec converts a setting of a protocol descriptor to its wire
// form.
func toProtoFieldSpec(f schema.FieldSpec) *heraclesv1.FieldSpec {
	out := &heraclesv1.FieldSpec{
		Key:      f.Key,
		Label:    f.Label,
		Kind:     string(f.Kind),
		Unit:     f.Unit,
		Default:  f.Default,
		Required: f.Required,
		Roles:    f.Roles,
		Min:      f.Min,
		Max:      f.Max,
		Options: mapSlice(f.Options, func(o schema.FieldOption) *heraclesv1.FieldOption {
			return &heraclesv1.FieldOption{Value: o.Value, Label: o.Label}
		}),
		Secret: f.Secret,
	}
	if f.Pattern != nil {
		out.Pattern = f.Pattern.String()
	}
	return out
}

// toProtoImageSource converts an image node's source to its wire form; nil stays nil.
func toProtoImageSource(s *schema.ImageSource) *heraclesv1.ImageSource {
	if s == nil {
		return nil
	}
	out := &heraclesv1.ImageSource{}
	switch {
	case s.Ref != "":
		out.Source = &heraclesv1.ImageSource_Ref{Ref: s.Ref}
	case s.Build != nil:
		out.Source = &heraclesv1.ImageSource_Build{Build: toProtoImageBuild(s.Build)}
	case s.Packages != nil:
		out.Source = &heraclesv1.ImageSource_Packages{Packages: toProtoImagePackages(s.Packages)}
	}
	return out
}

// fromProtoImageSource is the inverse of toProtoImageSource.
func fromProtoImageSource(s *heraclesv1.ImageSource) *schema.ImageSource {
	if s == nil {
		return nil
	}
	out := &schema.ImageSource{}
	switch src := s.GetSource().(type) {
	case *heraclesv1.ImageSource_Ref:
		out.Ref = src.Ref
	case *heraclesv1.ImageSource_Build:
		out.Build = fromProtoImageBuild(src.Build)
	case *heraclesv1.ImageSource_Packages:
		out.Packages = fromProtoImagePackages(src.Packages)
	}
	return out
}

// toProtoImageBuild converts an image build block to its wire form; nil stays nil.
func toProtoImageBuild(b *schema.ImageBuild) *heraclesv1.ImageBuild {
	if b == nil {
		return nil
	}
	return &heraclesv1.ImageBuild{Dockerfile: b.Dockerfile}
}

// fromProtoImageBuild is the inverse of toProtoImageBuild.
func fromProtoImageBuild(b *heraclesv1.ImageBuild) *schema.ImageBuild {
	if b == nil {
		return nil
	}
	return &schema.ImageBuild{Dockerfile: b.GetDockerfile()}
}

// toProtoImagePackages converts an image packages block to its wire form; nil stays nil.
func toProtoImagePackages(p *schema.ImagePackages) *heraclesv1.ImagePackages {
	if p == nil {
		return nil
	}
	return &heraclesv1.ImagePackages{Base: p.Base, Apt: p.Apt, Pip: p.Pip}
}

// fromProtoImagePackages is the inverse of toProtoImagePackages.
func fromProtoImagePackages(p *heraclesv1.ImagePackages) *schema.ImagePackages {
	if p == nil {
		return nil
	}
	return &schema.ImagePackages{Base: p.GetBase(), Apt: p.GetApt(), Pip: p.GetPip()}
}

// toProtoPlant converts a plant node's spec to its wire form; nil stays nil.
func toProtoPlant(p *schema.Plant) *heraclesv1.Plant {
	if p == nil {
		return nil
	}
	out := &heraclesv1.Plant{
		Sensors:   p.Sensors,
		Actuators: p.Actuators,
		Step:      durationpb.New(p.Step),
	}
	switch {
	case p.Script != "":
		out.Source = &heraclesv1.Plant_Script{Script: p.Script}
	case p.FMU != "":
		out.Source = &heraclesv1.Plant_Fmu{Fmu: p.FMU}
	case p.Device != "":
		out.Source = &heraclesv1.Plant_Device{Device: p.Device}
	}
	return out
}

// fromProtoPlant is the inverse of toProtoPlant.
func fromProtoPlant(p *heraclesv1.Plant) *schema.Plant {
	if p == nil {
		return nil
	}
	out := &schema.Plant{
		Sensors:   p.GetSensors(),
		Actuators: p.GetActuators(),
		Step:      p.GetStep().AsDuration(),
	}
	switch src := p.GetSource().(type) {
	case *heraclesv1.Plant_Script:
		out.Script = src.Script
	case *heraclesv1.Plant_Fmu:
		out.FMU = src.Fmu
	case *heraclesv1.Plant_Device:
		out.Device = src.Device
	}
	return out
}

// toProtoController converts a controller node's spec to its wire form; nil stays nil.
func toProtoController(c *schema.Controller) *heraclesv1.Controller {
	if c == nil {
		return nil
	}
	return &heraclesv1.Controller{
		Script: c.Script,
		Step:   durationpb.New(c.Step),
	}
}

// fromProtoController is the inverse of toProtoController.
func fromProtoController(c *heraclesv1.Controller) *schema.Controller {
	if c == nil {
		return nil
	}
	return &schema.Controller{
		Script: c.GetScript(),
		Step:   c.GetStep().AsDuration(),
	}
}

// toProtoVMSource converts a vm node's disk and machine spec to its wire form; nil stays nil.
func toProtoVMSource(v *schema.VMSource) *heraclesv1.VmSource {
	if v == nil {
		return nil
	}
	return &heraclesv1.VmSource{
		Disk:       v.Disk,
		Cpu:        int32(v.CPU),       // #nosec G115 -- validated to int32
		MemoryMib:  int32(v.MemoryMiB), // #nosec G115 -- validated to int32
		Firmware:   string(v.Firmware),
		Nic:        string(v.NIC),
		ReadyPort:  int32(v.Ready.Port), // #nosec G115 -- validated in [0, 65535]
		UsbImage:   v.USBImage,
		Boot:       string(v.Boot),
		KernelArgs: v.KernelArgs,
		Initrd:     v.Initrd,
		DiskBus:    string(v.DiskBus),
		Display:    string(v.Display),
		Accel:      string(v.Accel),
		CpuModel:   v.CPUModel,
		Arch:       string(v.Arch),
	}
}

// fromProtoVMSource is the inverse of toProtoVMSource.
func fromProtoVMSource(v *heraclesv1.VmSource) *schema.VMSource {
	if v == nil {
		return nil
	}
	return &schema.VMSource{
		Disk:       v.GetDisk(),
		CPU:        int(v.GetCpu()),
		MemoryMiB:  int(v.GetMemoryMib()),
		Firmware:   schema.Firmware(v.GetFirmware()),
		NIC:        schema.VMNIC(v.GetNic()),
		Ready:      schema.VMReady{Port: int(v.GetReadyPort())},
		USBImage:   v.GetUsbImage(),
		Boot:       schema.VMBoot(v.GetBoot()),
		KernelArgs: v.GetKernelArgs(),
		Initrd:     v.GetInitrd(),
		DiskBus:    schema.VMDiskBus(v.GetDiskBus()),
		Display:    schema.VMDisplay(v.GetDisplay()),
		Accel:      schema.VMAccel(v.GetAccel()),
		CPUModel:   v.GetCpuModel(),
		Arch:       schema.VMArch(v.GetArch()),
	}
}

// toProtoHardwareSpec converts a hardware attachment to its wire form; nil stays
// nil.
func toProtoHardwareSpec(h *schema.HardwareSpec) *heraclesv1.HardwareSpec {
	if h == nil {
		return nil
	}
	return &heraclesv1.HardwareSpec{
		Kind: string(h.Kind),
		Port: h.Port,
		Mode: string(h.Mode),
	}
}

// fromProtoHardwareSpec is the inverse of toProtoHardwareSpec.
func fromProtoHardwareSpec(h *heraclesv1.HardwareSpec) *schema.HardwareSpec {
	if h == nil {
		return nil
	}
	return &schema.HardwareSpec{Kind: schema.HardwareKind(h.GetKind()), Port: h.GetPort(), Mode: schema.HardwareMode(h.GetMode())}
}

// toProtoOpenPLCSource maps an openplc block onto the wire; a node with no io
// map has no step, which stays unset.
func toProtoOpenPLCSource(o *schema.OpenPLCSource) *heraclesv1.OpenPlcSource {
	if o == nil {
		return nil
	}
	msg := &heraclesv1.OpenPlcSource{Program: o.Program, Io: o.IO, Inputs: o.Inputs, Outputs: o.Outputs}
	if o.Step > 0 {
		msg.Step = durationpb.New(o.Step)
	}
	return msg
}

// fromProtoOpenPLCSource is the inverse of toProtoOpenPLCSource.
func fromProtoOpenPLCSource(o *heraclesv1.OpenPlcSource) *schema.OpenPLCSource {
	if o == nil {
		return nil
	}
	return &schema.OpenPLCSource{
		Program: o.GetProgram(),
		IO:      o.GetIo(),
		Inputs:  o.GetInputs(),
		Outputs: o.GetOutputs(),
		Step:    o.GetStep().AsDuration(),
	}
}

// toProtoProtocolBinding converts a node's protocol binding to its wire form.
func toProtoProtocolBinding(b schema.ProtocolBinding) *heraclesv1.ProtocolBinding {
	return &heraclesv1.ProtocolBinding{Protocol: b.Protocol, Role: b.Role, Config: b.Config, Signals: b.Signals}
}

// fromProtoProtocolBinding is the inverse of toProtoProtocolBinding.
func fromProtoProtocolBinding(b *heraclesv1.ProtocolBinding) schema.ProtocolBinding {
	return schema.ProtocolBinding{Protocol: b.GetProtocol(), Role: b.GetRole(), Config: b.GetConfig(), Signals: b.GetSignals()}
}

// toProtoSeedFile converts a node's seed file to its wire form.
func toProtoSeedFile(s schema.SeedFile) *heraclesv1.SeedFile {
	return &heraclesv1.SeedFile{Src: s.Src, Dst: s.Dst}
}

// fromProtoSeedFile is the inverse of toProtoSeedFile.
func fromProtoSeedFile(s *heraclesv1.SeedFile) schema.SeedFile {
	return schema.SeedFile{Src: s.GetSrc(), Dst: s.GetDst()}
}
