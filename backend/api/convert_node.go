package api

import (
	"fmt"

	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"google.golang.org/protobuf/types/known/durationpb"
)

// hardwareKindToProto, hardwareModeToProto, the vm launch trait maps and
// firmwareToProto map closed node enums to the wire; each inverse is derived.
var hardwareKindToProto = map[schema.HardwareKind]heraclesv1.HardwareKind{
	schema.HardwareKindEthernet: heraclesv1.HardwareKind_HARDWARE_KIND_ETHERNET,
}

var protoToHardwareKind = invert(hardwareKindToProto)

var hardwareModeToProto = map[schema.HardwareMode]heraclesv1.HardwareMode{
	schema.HardwareModeMacvlan:     heraclesv1.HardwareMode_HARDWARE_MODE_MACVLAN,
	schema.HardwareModePassthrough: heraclesv1.HardwareMode_HARDWARE_MODE_PASSTHROUGH,
}

var protoToHardwareMode = invert(hardwareModeToProto)

var vmBootToProto = map[schema.VMBoot]heraclesv1.VmBoot{
	schema.VMBootDisk:   heraclesv1.VmBoot_VM_BOOT_DISK,
	schema.VMBootKernel: heraclesv1.VmBoot_VM_BOOT_KERNEL,
}

var protoToVMBoot = invert(vmBootToProto)

var vmDiskBusToProto = map[schema.VMDiskBus]heraclesv1.VmDiskBus{
	schema.VMDiskBusVirtio: heraclesv1.VmDiskBus_VM_DISK_BUS_VIRTIO,
	schema.VMDiskBusSATA:   heraclesv1.VmDiskBus_VM_DISK_BUS_SATA,
}

var protoToVMDiskBus = invert(vmDiskBusToProto)

var vmDisplayToProto = map[schema.VMDisplay]heraclesv1.VmDisplay{
	schema.VMDisplaySerial:    heraclesv1.VmDisplay_VM_DISPLAY_SERIAL,
	schema.VMDisplayGraphical: heraclesv1.VmDisplay_VM_DISPLAY_GRAPHICAL,
}

var protoToVMDisplay = invert(vmDisplayToProto)

var vmAccelToProto = map[schema.VMAccel]heraclesv1.VmAccel{
	schema.VMAccelKVM:      heraclesv1.VmAccel_VM_ACCEL_KVM,
	schema.VMAccelEmulated: heraclesv1.VmAccel_VM_ACCEL_EMULATED,
}

var protoToVMAccel = invert(vmAccelToProto)

var vmArchToProto = map[schema.VMArch]heraclesv1.VmArch{
	schema.VMArchAMD64: heraclesv1.VmArch_VM_ARCH_X86_64,
	schema.VMArchI386:  heraclesv1.VmArch_VM_ARCH_I386,
}

var protoToVMArch = invert(vmArchToProto)

var firmwareToProto = map[schema.Firmware]heraclesv1.Firmware{
	schema.FirmwareUEFI: heraclesv1.Firmware_FIRMWARE_UEFI,
	schema.FirmwareBIOS: heraclesv1.Firmware_FIRMWARE_BIOS,
}

var protoToFirmware = invert(firmwareToProto)

// capabilityToProto maps the Linux capabilities.
var capabilityToProto = map[schema.Capability]heraclesv1.Capability{
	schema.CapabilityChown:             heraclesv1.Capability_CAPABILITY_CHOWN,
	schema.CapabilityDacOverride:       heraclesv1.Capability_CAPABILITY_DAC_OVERRIDE,
	schema.CapabilityDacReadSearch:     heraclesv1.Capability_CAPABILITY_DAC_READ_SEARCH,
	schema.CapabilityFowner:            heraclesv1.Capability_CAPABILITY_FOWNER,
	schema.CapabilityFsetid:            heraclesv1.Capability_CAPABILITY_FSETID,
	schema.CapabilityKill:              heraclesv1.Capability_CAPABILITY_KILL,
	schema.CapabilitySetgid:            heraclesv1.Capability_CAPABILITY_SETGID,
	schema.CapabilitySetuid:            heraclesv1.Capability_CAPABILITY_SETUID,
	schema.CapabilitySetpcap:           heraclesv1.Capability_CAPABILITY_SETPCAP,
	schema.CapabilityLinuxImmutable:    heraclesv1.Capability_CAPABILITY_LINUX_IMMUTABLE,
	schema.CapabilityNetBindService:    heraclesv1.Capability_CAPABILITY_NET_BIND_SERVICE,
	schema.CapabilityNetBroadcast:      heraclesv1.Capability_CAPABILITY_NET_BROADCAST,
	schema.CapabilityNetAdmin:          heraclesv1.Capability_CAPABILITY_NET_ADMIN,
	schema.CapabilityNetRaw:            heraclesv1.Capability_CAPABILITY_NET_RAW,
	schema.CapabilityIpcLock:           heraclesv1.Capability_CAPABILITY_IPC_LOCK,
	schema.CapabilityIpcOwner:          heraclesv1.Capability_CAPABILITY_IPC_OWNER,
	schema.CapabilitySysModule:         heraclesv1.Capability_CAPABILITY_SYS_MODULE,
	schema.CapabilitySysRawio:          heraclesv1.Capability_CAPABILITY_SYS_RAWIO,
	schema.CapabilitySysChroot:         heraclesv1.Capability_CAPABILITY_SYS_CHROOT,
	schema.CapabilitySysPtrace:         heraclesv1.Capability_CAPABILITY_SYS_PTRACE,
	schema.CapabilitySysPacct:          heraclesv1.Capability_CAPABILITY_SYS_PACCT,
	schema.CapabilitySysAdmin:          heraclesv1.Capability_CAPABILITY_SYS_ADMIN,
	schema.CapabilitySysBoot:           heraclesv1.Capability_CAPABILITY_SYS_BOOT,
	schema.CapabilitySysNice:           heraclesv1.Capability_CAPABILITY_SYS_NICE,
	schema.CapabilitySysResource:       heraclesv1.Capability_CAPABILITY_SYS_RESOURCE,
	schema.CapabilitySysTime:           heraclesv1.Capability_CAPABILITY_SYS_TIME,
	schema.CapabilitySysTtyConfig:      heraclesv1.Capability_CAPABILITY_SYS_TTY_CONFIG,
	schema.CapabilityMknod:             heraclesv1.Capability_CAPABILITY_MKNOD,
	schema.CapabilityLease:             heraclesv1.Capability_CAPABILITY_LEASE,
	schema.CapabilityAuditWrite:        heraclesv1.Capability_CAPABILITY_AUDIT_WRITE,
	schema.CapabilityAuditControl:      heraclesv1.Capability_CAPABILITY_AUDIT_CONTROL,
	schema.CapabilitySetfcap:           heraclesv1.Capability_CAPABILITY_SETFCAP,
	schema.CapabilityMacOverride:       heraclesv1.Capability_CAPABILITY_MAC_OVERRIDE,
	schema.CapabilityMacAdmin:          heraclesv1.Capability_CAPABILITY_MAC_ADMIN,
	schema.CapabilitySyslog:            heraclesv1.Capability_CAPABILITY_SYSLOG,
	schema.CapabilityWakeAlarm:         heraclesv1.Capability_CAPABILITY_WAKE_ALARM,
	schema.CapabilityBlockSuspend:      heraclesv1.Capability_CAPABILITY_BLOCK_SUSPEND,
	schema.CapabilityAuditRead:         heraclesv1.Capability_CAPABILITY_AUDIT_READ,
	schema.CapabilityPerfmon:           heraclesv1.Capability_CAPABILITY_PERFMON,
	schema.CapabilityBpf:               heraclesv1.Capability_CAPABILITY_BPF,
	schema.CapabilityCheckpointRestore: heraclesv1.Capability_CAPABILITY_CHECKPOINT_RESTORE,
}

var protoToCapability = invert(capabilityToProto)

// toProtoCapabilities and fromProtoCapabilities are the list-level wrappers
// every capability-carrying field (CapAdd, RequiresCap) reuses.
func toProtoCapabilities(caps []schema.Capability) []heraclesv1.Capability {
	if caps == nil {
		return nil
	}
	out := mapSlice(caps, func(c schema.Capability) heraclesv1.Capability {
		return capabilityToProto[c]
	})
	return out
}

// fromProtoCapabilities is the inverse of toProtoCapabilities, failing on an
// unknown capability.
func fromProtoCapabilities(caps []heraclesv1.Capability) ([]schema.Capability, error) {
	if caps == nil {
		return nil, nil
	}
	out := make([]schema.Capability, len(caps))
	for i, c := range caps {
		known, ok := protoToCapability[c]
		if !ok {
			return nil, fmt.Errorf("unknown capability %v", c)
		}
		out[i] = known
	}
	return out, nil
}

// toProtoNode converts a domain node to its wire form.
func toProtoNode(n schema.Node) *heraclesv1.Node {
	return &heraclesv1.Node{
		Id:             n.ID,
		Name:           n.Name,
		Type:           n.Type,
		Configured:     n.Configured,
		Runtime:        runtimeToProto[n.Runtime],
		Image:          toProtoImageSource(n.Image),
		Cmd:            n.Cmd,
		Script:         n.Script,
		NetworkDevice:  toProtoNetworkDevice(n.NetworkDevice),
		Env:            n.Env,
		Binds:          n.Binds,
		SeedFiles:      seedFilesToProto(n.SeedFiles),
		PublishedPorts: n.PublishedPorts,
		Plant:          toProtoPlant(n.Plant),
		Controller:     toProtoController(n.Controller),
		Vm:             toProtoVMSource(n.VM),
		Openplc:        toProtoOpenPLCSource(n.OpenPLC),
		Hardware:       toProtoHardwareSpec(n.Hardware),
		Protocols:      toProtoProtocolBindings(n.Protocols),
		Interfaces:     toProtoInterfaces(n.Interfaces),
		Gateway:        n.Gateway,
		Ui:             toProtoNodeUI(n.UI),
		Category:       n.Category,
		Resources:      toProtoResources(n.Resources),
		Url:            n.URL,
		Security:       toProtoContainerSecurity(n.Security),
		Egress:         toProtoEgress(n.Egress),
		Resolver:       n.Resolver,
		Actor:          n.Actor,
		ModelProviders: toProtoModelProviders(n.ModelProviders),
		Proxy:          toProtoProxy(n.Proxy),
		Dns:            toProtoDNS(n.DNS),
	}
}

// fromProtoNode converts a wire node to its domain form, failing on an enum value or block this build does not know.
func fromProtoNode(n *heraclesv1.Node) (schema.Node, error) {
	runtime, ok := protoToRuntime[n.GetRuntime()]
	if !ok {
		return schema.Node{}, fmt.Errorf("node %q: unknown runtime %v", n.GetName(), n.GetRuntime())
	}
	vm, err := fromProtoVMSource(n.GetVm())
	if err != nil {
		return schema.Node{}, fmt.Errorf("node %q: %w", n.GetName(), err)
	}
	hw, err := fromProtoHardwareSpec(n.GetHardware())
	if err != nil {
		return schema.Node{}, fmt.Errorf("node %q: %w", n.GetName(), err)
	}
	interfaces, err := fromProtoInterfaces(n.GetInterfaces())
	if err != nil {
		return schema.Node{}, fmt.Errorf("node %q: %w", n.GetName(), err)
	}
	security, err := fromProtoContainerSecurity(n.GetSecurity())
	if err != nil {
		return schema.Node{}, fmt.Errorf("node %q: %w", n.GetName(), err)
	}
	egress, err := fromProtoEgress(n.GetEgress())
	if err != nil {
		return schema.Node{}, fmt.Errorf("node %q: %w", n.GetName(), err)
	}
	return schema.Node{
		ID:             n.GetId(),
		Name:           n.GetName(),
		Type:           n.GetType(),
		Configured:     n.GetConfigured(),
		Runtime:        runtime,
		Image:          fromProtoImageSource(n.GetImage()),
		Cmd:            unsetIfEmpty(n.GetCmd()),
		Script:         n.GetScript(),
		NetworkDevice:  fromProtoNetworkDevice(n.GetNetworkDevice()),
		Env:            unsetIfEmpty(n.GetEnv()),
		Binds:          unsetIfEmpty(n.GetBinds()),
		SeedFiles:      seedFilesFromProto(n.GetSeedFiles()),
		PublishedPorts: unsetIfEmpty(n.GetPublishedPorts()),
		Plant:          fromProtoPlant(n.GetPlant()),
		Controller:     fromProtoController(n.GetController()),
		VM:             vm,
		OpenPLC:        fromProtoOpenPLCSource(n.GetOpenplc()),
		Hardware:       hw,
		Protocols:      fromProtoProtocolBindings(n.GetProtocols()),
		Interfaces:     interfaces,
		Gateway:        n.GetGateway(),
		UI:             fromProtoNodeUI(n.GetUi()),
		Category:       n.GetCategory(),
		Resources:      fromProtoResources(n.GetResources()),
		URL:            n.GetUrl(),
		Security:       security,
		Egress:         egress,
		Resolver:       n.GetResolver(),
		Actor:          n.GetActor(),
		ModelProviders: fromProtoModelProviders(n.GetModelProviders()),
		Proxy:          fromProtoProxy(n.GetProxy()),
		DNS:            fromProtoDNS(n.GetDns()),
	}, nil
}

// mapSlice converts every element of in, giving an empty list for none.
func mapSlice[T, U any](in []T, convert func(T) U) []U {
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

// unsetIfEmpty maps an empty repeated field to nil: a repeated field has no
// presence on the wire. Whether the node sets it itself is in Configured.
func unsetIfEmpty[T any](values []T) []T {
	if len(values) == 0 {
		return nil
	}
	return values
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
		CapAdd:             toProtoCapabilities(s.CapAdd),
		UsernsMode:         s.UsernsMode,
		AllowNewPrivileges: s.AllowNewPrivileges,
	}
}

// fromProtoContainerSecurity is the inverse of toProtoContainerSecurity,
// failing on an unknown capability.
func fromProtoContainerSecurity(s *heraclesv1.ContainerSecurity) (*schema.ContainerSecurity, error) {
	if s == nil {
		return nil, nil
	}
	capAdd, err := fromProtoCapabilities(s.GetCapAdd())
	if err != nil {
		return nil, err
	}
	return &schema.ContainerSecurity{
		User:               s.GetUser(),
		ReadonlyRootfs:     s.GetReadonlyRootfs(),
		SecurityOpt:        s.GetSecurityOpt(),
		PidsLimit:          s.PidsLimit,
		CapAdd:             capAdd,
		UsernsMode:         s.GetUsernsMode(),
		AllowNewPrivileges: s.AllowNewPrivileges,
	}, nil
}

// protoEgressMode and domainEgressMode map the two closed egress-mode enums,
// with the inverse derived rather than written twice, the same way the
// runtime and hardware-kind tables are.

var protoEgressMode = map[schema.EgressMode]heraclesv1.EgressMode{
	schema.EgressNone:      heraclesv1.EgressMode_EGRESS_MODE_NONE,
	schema.EgressInternet:  heraclesv1.EgressMode_EGRESS_MODE_INTERNET,
	schema.EgressAllowlist: heraclesv1.EgressMode_EGRESS_MODE_ALLOWLIST,
}

var domainEgressMode = invert(protoEgressMode)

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

// toProtoModelProviders maps an actor's provider chain; nil stays nil.
func toProtoModelProviders(providers []schema.ModelProvider) []*heraclesv1.ModelProvider {
	if providers == nil {
		return nil
	}
	out := mapSlice(providers, func(p schema.ModelProvider) *heraclesv1.ModelProvider {
		return &heraclesv1.ModelProvider{Name: p.Name, BaseUrl: p.BaseURL, Model: p.Model, ApiKey: p.APIKey, ExportKey: p.ExportKey, AllowInsecureHttp: p.AllowInsecureHTTP}
	})
	return out
}

// fromProtoModelProviders is the inverse of toProtoModelProviders.
func fromProtoModelProviders(providers []*heraclesv1.ModelProvider) []schema.ModelProvider {
	if len(providers) == 0 {
		return nil
	}
	out := mapSlice(providers, func(p *heraclesv1.ModelProvider) schema.ModelProvider {
		return schema.ModelProvider{Name: p.GetName(), BaseURL: p.GetBaseUrl(), Model: p.GetModel(), APIKey: p.GetApiKey(), ExportKey: p.GetExportKey(), AllowInsecureHTTP: p.GetAllowInsecureHttp()}
	})
	return out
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
	return &heraclesv1.Egress{Mode: protoEgressMode[e.Mode], Allow: e.Allow}
}

// fromProtoEgress is the inverse of toProtoEgress, failing on an unknown mode.
// An UNSPECIFIED one stays empty, which validation reads as none.
func fromProtoEgress(e *heraclesv1.Egress) (*schema.Egress, error) {
	if e == nil {
		return nil, nil
	}
	mode, err := optionalEnum(domainEgressMode, e.GetMode(), "egress mode")
	if err != nil {
		return nil, err
	}
	return &schema.Egress{Mode: mode, Allow: e.GetAllow()}, nil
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
	roles := mapSlice(t.Roles, func(r schema.ProtocolRole) *heraclesv1.ProtocolRole {
		return &heraclesv1.ProtocolRole{Id: r.ID, Label: r.Label, Description: r.Description}
	})
	return &heraclesv1.ProtocolType{
		Id:      t.ID,
		Ui:      &heraclesv1.NodeUI{Icon: t.UI.Icon, Label: t.UI.Label, Description: t.UI.Description},
		Runtime: &heraclesv1.ProtocolRuntime{Module: t.Runtime.Module, ClassName: t.Runtime.Class},
		Roles:   roles,
		Config:  toProtoFieldSpecs(t.Config),
		Signals: toProtoSignalSchema(t.Signals),
	}
}

// toProtoFieldSpecs converts a protocol descriptor's fields to their wire form.
func toProtoFieldSpecs(fields []schema.FieldSpec) []*heraclesv1.FieldSpec {
	out := make([]*heraclesv1.FieldSpec, len(fields))
	for i, f := range fields {
		options := mapSlice(f.Options, func(o schema.FieldOption) *heraclesv1.FieldOption {
			return &heraclesv1.FieldOption{Value: o.Value, Label: o.Label}
		})
		out[i] = &heraclesv1.FieldSpec{
			Key:      f.Key,
			Label:    f.Label,
			Kind:     string(f.Kind),
			Unit:     f.Unit,
			Default:  f.Default,
			Required: f.Required,
			Roles:    f.Roles,
			Min:      f.Min,
			Max:      f.Max,
			Step:     f.Step,
			Options:  options,
			Pattern:  f.Pattern,
			Secret:   f.Secret,
		}
	}
	return out
}

// toProtoSignalSchema converts a protocol's signal schema to its wire form.
func toProtoSignalSchema(s schema.SignalSchema) *heraclesv1.ProtocolSignalSchema {
	return &heraclesv1.ProtocolSignalSchema{
		Label:   s.Label,
		Address: &heraclesv1.AddressSchema{Template: s.Address.Template, Pattern: s.Address.Pattern},
		Fields:  toProtoFieldSpecs(s.Fields),
	}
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
		Script:  c.Script,
		Inputs:  c.Inputs,
		Outputs: c.Outputs,
		Step:    durationpb.New(c.Step),
	}
}

// fromProtoController is the inverse of toProtoController.
func fromProtoController(c *heraclesv1.Controller) *schema.Controller {
	if c == nil {
		return nil
	}
	return &schema.Controller{
		Script:  c.GetScript(),
		Inputs:  c.GetInputs(),
		Outputs: c.GetOutputs(),
		Step:    c.GetStep().AsDuration(),
	}
}

// toProtoVMSource converts a vm node's disk and machine spec to its wire form; nil stays nil.
func toProtoVMSource(v *schema.VMSource) *heraclesv1.VmSource {
	if v == nil {
		return nil
	}
	// An empty trait has no map entry, so it goes out as UNSPECIFIED
	return &heraclesv1.VmSource{
		Disk:       v.Disk,
		Cpu:        int32(v.CPU),       // #nosec G115 -- validated to int32
		MemoryMib:  int32(v.MemoryMiB), // #nosec G115 -- validated to int32
		Firmware:   firmwareToProto[v.Firmware],
		Nic:        string(v.NIC),
		ReadyPort:  int32(v.Ready.Port), // #nosec G115 -- validated in [0, 65535]
		UsbImage:   v.USBImage,
		Boot:       vmBootToProto[v.Boot],
		KernelArgs: v.KernelArgs,
		Initrd:     v.Initrd,
		DiskBus:    vmDiskBusToProto[v.DiskBus],
		Display:    vmDisplayToProto[v.Display],
		Accel:      vmAccelToProto[v.Accel],
		CpuModel:   v.CPUModel,
		Arch:       vmArchToProto[v.Arch],
	}
}

// fromProtoVMSource is the inverse of toProtoVMSource, failing on an unknown
// firmware or launch trait. An UNSPECIFIED trait stays empty, which
// validation reads as its default.
func fromProtoVMSource(v *heraclesv1.VmSource) (*schema.VMSource, error) {
	if v == nil {
		return nil, nil
	}
	firmware, ok := protoToFirmware[v.GetFirmware()]
	if !ok {
		return nil, fmt.Errorf("unknown firmware %v", v.GetFirmware())
	}
	vm := &schema.VMSource{
		Disk:       v.GetDisk(),
		CPU:        int(v.GetCpu()),
		MemoryMiB:  int(v.GetMemoryMib()),
		Firmware:   firmware,
		NIC:        schema.VMNIC(v.GetNic()),
		Ready:      schema.VMReady{Port: int(v.GetReadyPort())},
		USBImage:   v.GetUsbImage(),
		KernelArgs: v.GetKernelArgs(),
		Initrd:     v.GetInitrd(),
		CPUModel:   v.GetCpuModel(),
	}
	var err error
	if vm.Boot, err = optionalEnum(protoToVMBoot, v.GetBoot(), "vm boot"); err != nil {
		return nil, err
	}
	if vm.DiskBus, err = optionalEnum(protoToVMDiskBus, v.GetDiskBus(), "vm disk bus"); err != nil {
		return nil, err
	}
	if vm.Display, err = optionalEnum(protoToVMDisplay, v.GetDisplay(), "vm display"); err != nil {
		return nil, err
	}
	if vm.Accel, err = optionalEnum(protoToVMAccel, v.GetAccel(), "vm accel"); err != nil {
		return nil, err
	}
	if vm.Arch, err = optionalEnum(protoToVMArch, v.GetArch(), "vm arch"); err != nil {
		return nil, err
	}
	return vm, nil
}

// optionalEnum maps a wire enum through m, leaving its zero (UNSPECIFIED)
// value as the empty domain value; any other value missing from m is an
// error naming what.
func optionalEnum[W ~int32, D ~string](m map[W]D, wire W, what string) (D, error) {
	if wire == 0 {
		return "", nil
	}
	value, ok := m[wire]
	if !ok {
		return "", fmt.Errorf("unknown %s %v", what, wire)
	}
	return value, nil
}

// toProtoHardwareSpec translates a hardware attachment outward. An empty mode
// maps to HARDWARE_MODE_UNSPECIFIED, which validation reads as macvlan.
func toProtoHardwareSpec(h *schema.HardwareSpec) *heraclesv1.HardwareSpec {
	if h == nil {
		return nil
	}
	return &heraclesv1.HardwareSpec{
		Kind: hardwareKindToProto[h.Kind],
		Port: h.Port,
		Mode: hardwareModeToProto[h.Mode],
	}
}

// fromProtoHardwareSpec decodes a hardware attachment inward. Kind is
// required -- a HardwareSpec block with no recognised kind at all is a
// malformed request. HARDWARE_MODE_UNSPECIFIED stays empty (validation's
// macvlan default), so only a numeric value that is neither UNSPECIFIED nor a
// known mode is rejected.
func fromProtoHardwareSpec(h *heraclesv1.HardwareSpec) (*schema.HardwareSpec, error) {
	if h == nil {
		return nil, nil
	}
	kind, ok := protoToHardwareKind[h.GetKind()]
	if !ok {
		return nil, fmt.Errorf("unknown hardware kind %v", h.GetKind())
	}
	mode, err := optionalEnum(protoToHardwareMode, h.GetMode(), "hardware mode")
	if err != nil {
		return nil, err
	}
	return &schema.HardwareSpec{Kind: kind, Port: h.GetPort(), Mode: mode}, nil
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

// toProtoProtocolBindings converts a node's protocol bindings to their wire form.
func toProtoProtocolBindings(bindings []schema.ProtocolBinding) []*heraclesv1.ProtocolBinding {
	if bindings == nil {
		return nil
	}
	out := mapSlice(bindings, func(b schema.ProtocolBinding) *heraclesv1.ProtocolBinding {
		return &heraclesv1.ProtocolBinding{
			Protocol: b.Protocol,
			Role:     b.Role,
			Config:   b.Config,
			Signals:  b.Signals,
		}
	})
	return out
}

// fromProtoProtocolBindings is the inverse of toProtoProtocolBindings.
func fromProtoProtocolBindings(bindings []*heraclesv1.ProtocolBinding) []schema.ProtocolBinding {
	if len(bindings) == 0 {
		return nil
	}
	out := mapSlice(bindings, func(b *heraclesv1.ProtocolBinding) schema.ProtocolBinding {
		return schema.ProtocolBinding{
			Protocol: b.GetProtocol(),
			Role:     b.GetRole(),
			Config:   b.GetConfig(),
			Signals:  b.GetSignals(),
		}
	})
	return out
}

// seedFilesToProto converts a node's seed files to their wire shape.
func seedFilesToProto(seeds []schema.SeedFile) []*heraclesv1.SeedFile {
	if seeds == nil {
		return nil
	}
	out := mapSlice(seeds, func(s schema.SeedFile) *heraclesv1.SeedFile {
		return &heraclesv1.SeedFile{Src: s.Src, Dst: s.Dst}
	})
	return out
}

// seedFilesFromProto converts wire seed files to their domain shape.
func seedFilesFromProto(seeds []*heraclesv1.SeedFile) []schema.SeedFile {
	if len(seeds) == 0 {
		return nil
	}
	out := mapSlice(seeds, func(s *heraclesv1.SeedFile) schema.SeedFile {
		return schema.SeedFile{Src: s.GetSrc(), Dst: s.GetDst()}
	})
	return out
}
