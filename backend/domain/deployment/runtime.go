package deployment

import (
	"context"
	"fmt"
	"path"
	"slices"

	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
	"heracles/backend/schema/render"
)

// staged is what a runtime's stage function materialized on the host for one
// node: binds, devices, and the command that consumes them. GroupDevices are
// the devices the container's unprivileged process opens, whose owning group
// it joins. A nil Cmd or Entrypoint keeps the spec's own.
type staged struct {
	Binds        []string
	Devices      []string
	GroupDevices []string
	Cmd          []string
	Entrypoint   []string
}

// stageFunc materializes one node's runtime-specific host artifacts before
// its container starts.
type stageFunc func(ctx context.Context, m *Manager, node schema.Node, nodes []schema.Node, links []schema.Link, buses []schema.Bus, layout Layout) (staged, error)

// runtimeProfile is how a runtime deploys: the framework image it runs
// (empty for the node's own image, see imagePlan), its fixed capabilities,
// devices and sysctls, and its stage function.
type runtimeProfile struct {
	framework FrameworkImageKey
	caps      []string
	devices   []string
	sysctls   map[string]string
	stage     stageFunc
}

// openplcCaps are the capabilities the OpenPLC runtime needs for its
// real-time scheduling.
var openplcCaps = []string{"SYS_NICE", "SYS_RESOURCE"}

// dnsCaps let dnsmasq drop from root to its own user after binding port 53.
var dnsCaps = []string{"SETUID", "SETGID"}

// runtimeProfiles holds one profile per schema.Runtime. A proxy needs no
// capability (Docker lets any process bind a low port), and a hardware node
// none either: its attachment is done from the host.
var runtimeProfiles = map[schema.Runtime]runtimeProfile{
	schema.RuntimeImage:   {sysctls: endpointSysctls},
	schema.RuntimeNetwork: {caps: networkCaps, sysctls: networkSysctls, stage: stageNetworkScript},
	schema.RuntimeProxy:   {sysctls: endpointSysctls, stage: stageProxyScript},
	schema.RuntimeDNS:     {caps: dnsCaps, sysctls: endpointSysctls, stage: stageDNSScript},
	schema.RuntimeVM: {
		framework: FrameworkQemu,
		caps:      vmCaps,
		devices:   vmDevices,
		sysctls:   endpointSysctls,
		stage:     stageVM,
	},
	schema.RuntimeOpenPLC: {
		framework: FrameworkOpenPLC,
		caps:      openplcCaps,
		sysctls:   endpointSysctls,
		stage:     stageOpenPLC,
	},
	schema.RuntimeHardware:   {framework: FrameworkHardware, sysctls: endpointSysctls},
	schema.RuntimePlant:      {sysctls: endpointSysctls, stage: stageRunner},
	schema.RuntimeController: {sysctls: endpointSysctls, stage: stageRunner},
}

// stageOpenPLC writes an openplc node's bridge spec and mounts it with its
// protocol files. A node with no io map gets nothing, and its bridge stays
// idle; a node with no step syncs at OpenPLCStep. The image's own command
// starts the runtime.
func stageOpenPLC(ctx context.Context, m *Manager, node schema.Node, _ []schema.Node, _ []schema.Link, buses []schema.Bus, layout Layout) (staged, error) {
	if !node.RunsNodeRunner() {
		return staged{}, nil
	}
	if node.OpenPLC.Step == 0 {
		o := *node.OpenPLC
		o.Step = m.cfg.OpenPLCStep
		node.OpenPLC = &o
	}
	specBind, err := m.stageRunnerSpec(ctx, node, buses, layout)
	if err != nil {
		return staged{}, err
	}
	protocolBinds, err := protocolBinds(node, layout)
	if err != nil {
		return staged{}, err
	}
	return staged{Binds: append([]string{specBind}, protocolBinds...)}, nil
}

// stageNetworkScript writes a network node's script, generated from its
// NetworkDevice or read from its Script, and runs it; a node with neither
// runs its own Cmd.
func stageNetworkScript(ctx context.Context, m *Manager, node schema.Node, _ []schema.Node, _ []schema.Link, _ []schema.Bus, layout Layout) (staged, error) {
	var content string
	switch {
	case node.NetworkDevice != nil:
		content = render.NetworkScript(node.NetworkDevice)
	case node.Script != "":
		var err error
		content, err = readScript(layout.SrcDir, node.Script, "network")
		if err != nil {
			return staged{}, err
		}
	default:
		return staged{}, nil
	}
	hostPath, err := m.writeArtifact(ctx, layout.SpecDir, node.Name+".sh", []byte(content), scriptFilePerm)
	if err != nil {
		return staged{}, err
	}
	return staged{
		Binds: []string{hostPath + ":" + networkScriptMount},
		Cmd:   []string{"/bin/sh", networkScriptMount},
	}, nil
}

// stageProxyScript writes a proxy node's socat script, aimed at the address
// this deploy pinned for its upstream, as the container's entrypoint, so
// the image's own entrypoint never receives it as arguments.
func stageProxyScript(ctx context.Context, m *Manager, node schema.Node, _ []schema.Node, _ []schema.Link, _ []schema.Bus, layout Layout) (staged, error) {
	upstreamIP, err := m.addressFor(node.Proxy.Upstream)
	if err != nil {
		return staged{}, err
	}
	hostPath, err := m.writeArtifact(ctx, layout.SpecDir, node.Name+".proxy.sh", []byte(render.ProxyScript(node.Proxy, upstreamIP)), scriptFilePerm)
	if err != nil {
		return staged{}, err
	}
	return staged{
		Binds:      []string{hostPath + ":" + proxyScriptMount},
		Entrypoint: []string{"/bin/sh", proxyScriptMount},
	}, nil
}

// stageDNSScript writes a dns node's dnsmasq script, each record resolved to
// the address its target designates, as the container's entrypoint.
func stageDNSScript(ctx context.Context, m *Manager, node schema.Node, nodes []schema.Node, _ []schema.Link, _ []schema.Bus, layout Layout) (staged, error) {
	addresses := make(map[string]string, len(node.DNS.Records))
	for name, target := range node.DNS.Records {
		addr, _, err := scenario.TargetAddress(target, nodes)
		if err != nil {
			return staged{}, fmt.Errorf("dns record %q: %w", name, err)
		}
		addresses[name] = addr
	}
	hostPath, err := m.writeArtifact(ctx, layout.SpecDir, node.Name+".dns.sh", []byte(render.DNSScript(addresses)), scriptFilePerm)
	if err != nil {
		return staged{}, err
	}
	return staged{
		Binds:      []string{hostPath + ":" + dnsScriptMount},
		Entrypoint: []string{"/bin/sh", dnsScriptMount},
	}, nil
}

// stageVM writes a vm node's launcher spec and mounts it, its disk, its
// optional USB image and its optional initrd read-only; QEMU keeps the
// guest's writes to both images in an ephemeral overlay.
func stageVM(ctx context.Context, m *Manager, node schema.Node, nodes []schema.Node, links []schema.Link, _ []schema.Bus, layout Layout) (staged, error) {
	data, err := compileVMSpec(node, nodes, links)
	if err != nil {
		return staged{}, fmt.Errorf("compile vm spec: %w", err)
	}
	hostPath, err := m.writeArtifact(ctx, layout.SpecDir, node.Name+".json", data, specFilePerm)
	if err != nil {
		return staged{}, err
	}
	diskHost, err := diskHostPath(node.VM.Disk, layout)
	if err != nil {
		return staged{}, err
	}
	binds := []string{
		hostPath + ":" + specMount + ":ro",
		diskHost + ":" + path.Join(vmDiskDir, path.Base(node.VM.Disk)) + ":ro",
	}
	if node.VM.USBImage != "" {
		usbHost, err := diskHostPath(node.VM.USBImage, layout)
		if err != nil {
			return staged{}, err
		}
		binds = append(binds, usbHost+":"+path.Join(vmUSBDir, path.Base(node.VM.USBImage))+":ro")
	}
	if node.VM.Initrd != "" {
		initrdHost, err := diskHostPath(node.VM.Initrd, layout)
		if err != nil {
			return staged{}, err
		}
		binds = append(binds, initrdHost+":"+path.Join(vmInitrdDir, path.Base(node.VM.Initrd))+":ro")
	}
	st := staged{Binds: binds, Cmd: []string{specMount}}
	// An emulated guest runs on a host without the device
	if node.VM.WithDefaults().Accel == schema.VMAccelKVM {
		st.Devices = []string{KVMDevice + ":" + KVMDevice}
	}
	return st, nil
}

// stageRunner writes a plant or controller node's runner spec and mounts it
// with its protocol files, its FMU, and its hardware-in-the-loop device.
func stageRunner(ctx context.Context, m *Manager, node schema.Node, _ []schema.Node, _ []schema.Link, buses []schema.Bus, layout Layout) (staged, error) {
	specBind, err := m.stageRunnerSpec(ctx, node, buses, layout)
	if err != nil {
		return staged{}, err
	}
	st := staged{Binds: []string{specBind}, Cmd: []string{specMount}}
	// A node granted NET_RAW (GOOSE) execs the image's capability-carrying interpreter
	if node.Security != nil && slices.Contains(node.Security.CapAdd, schema.CapabilityNetRaw) {
		st.Entrypoint = []string{gooseInterpreter, "-m", "runner"}
	}
	// A hardware-in-the-loop plant gets its one serial line, opened through the line's group
	devicePath, err := m.hilDevice(node)
	if err != nil {
		return staged{}, err
	}
	if devicePath != "" {
		st.Devices = append(st.Devices, devicePath+":"+hilDeviceMount)
		st.GroupDevices = append(st.GroupDevices, devicePath)
	}
	if node.Plant != nil && node.Plant.FMU != "" {
		fmuHostPath, err := resolveSrcPath(layout.SrcDir, node.Plant.FMU, "plant fmu")
		if err != nil {
			return staged{}, err
		}
		st.Binds = append(st.Binds, fmuHostPath+":"+fmuMount+":ro")
	}
	protocolBinds, err := protocolBinds(node, layout)
	if err != nil {
		return staged{}, err
	}
	st.Binds = append(st.Binds, protocolBinds...)
	return st, nil
}

// stageRunnerSpec writes node's runner spec under the spec directory and
// returns the bind that mounts it read-only at specMount.
func (m *Manager) stageRunnerSpec(ctx context.Context, node schema.Node, buses []schema.Bus, layout Layout) (string, error) {
	data, err := compileSpec(node, buses, layout.SrcDir, m.cfg)
	if err != nil {
		return "", fmt.Errorf("compile spec: %w", err)
	}
	hostPath, err := m.writeArtifact(ctx, layout.SpecDir, node.Name+".json", data, specFilePerm)
	if err != nil {
		return "", err
	}
	return hostPath + ":" + specMount + ":ro", nil
}

// protocolBinds are the read-only binds node's protocol bindings read: each
// goose_icd model config and the OPC UA PKI.
func protocolBinds(node schema.Node, layout Layout) ([]string, error) {
	binds, err := gooseIcdModelBinds(node, layout.SrcDir)
	if err != nil {
		return nil, err
	}
	pkiBinds, err := opcuaPKIBinds(node, layout)
	if err != nil {
		return nil, err
	}
	return append(binds, pkiBinds...), nil
}

// gooseIcdModelDesc names a GOOSE model in errors.
const gooseIcdModelDesc = "goose_icd model config"

// gooseIcdModel returns the scenario file of b's GOOSE model, empty for a binding
// of another protocol or without one.
func gooseIcdModel(b schema.ProtocolBinding) string {
	if b.Protocol != scenario.GooseIcdProtocol {
		return ""
	}
	return b.Config[scenario.GooseIcdConfigModel]
}

// gooseIcdModelBinds returns the read-only bind of each goose_icd binding's
// model config at the path compileBindings gave the runner. The file must be
// world-readable: the runner opens it unprivileged.
func gooseIcdModelBinds(node schema.Node, srcDir string) ([]string, error) {
	var binds []string
	for i, binding := range node.Protocols {
		model := gooseIcdModel(binding)
		if model == "" {
			continue
		}
		modelHostPath, err := resolveSrcPath(srcDir, model, gooseIcdModelDesc)
		if err != nil {
			return nil, err
		}
		binds = append(binds, modelHostPath+":"+gooseIcdModelMount(i)+":ro")
	}
	return binds, nil
}

// imageFor resolves the image node runs under profile p: the framework image
// p names, or the node's own (imagePlan).
func (m *Manager) imageFor(node schema.Node, p runtimeProfile) (string, error) {
	if p.framework == "" {
		ref, _, err := m.imagePlan(node)
		return ref, err
	}
	img, ok := m.cfg.Framework[p.framework]
	if !ok || img.Ref == "" {
		return "", fmt.Errorf("node %q: no framework image configured for runtime %q", node.Name, node.Runtime)
	}
	return img.Ref, nil
}
