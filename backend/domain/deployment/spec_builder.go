package deployment

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"heracles/backend/adapters/docker"
	"heracles/backend/domain/medium"
	"heracles/backend/schema"
)

// Where the staged files appear inside a node's container.
const (
	// specMount is a runner or vm node's compiled spec.
	specMount = "/heracles/spec.json"
	// networkScriptMount is a network node's script.
	networkScriptMount = "/heracles/script.sh"
	// proxyScriptMount is a proxy node's socat script.
	proxyScriptMount = "/heracles/proxy.sh"
	// dnsScriptMount is a dns node's dnsmasq script.
	dnsScriptMount = "/heracles/dns.sh"
	// hilDeviceMount is a hardware-in-the-loop plant's serial line.
	hilDeviceMount = "/dev/heracles-hil"
	// fmuMount is a plant's FMU model.
	fmuMount = "/heracles/plant.fmu"
)

// gooseInterpreter is the node-runner image's interpreter copy that carries
// the cap_net_raw file capability, run by nodes granted NET_RAW.
const gooseInterpreter = "/app/.venv/bin/python-goose"

// gooseIcdModelMount is where the model config of the goose_icd binding at
// index is mounted.
func gooseIcdModelMount(index int) string {
	return fmt.Sprintf("/heracles/goose_icd-%d.cfg", index)
}

const (
	// specDirPerm is the mode of the spec directory.
	specDirPerm os.FileMode = 0o755
	// specFilePerm is the mode of a staged data file.
	specFilePerm os.FileMode = 0o644
	// scriptFilePerm is the mode of a staged script.
	scriptFilePerm os.FileMode = 0o755
)

// specFor compiles node into its container spec, staging the files it
// mounts. ctx bounds the probe of a staged device's group.
func (m *Manager) specFor(ctx context.Context, node schema.Node, nodes []schema.Node, links []schema.Link, buses []schema.Bus, layout Layout) (docker.ContainerSpec, error) {
	p, ok := runtimeProfiles[node.Runtime]
	if !ok {
		return docker.ContainerSpec{}, fmt.Errorf("node %q: unknown runtime %q", node.Name, node.Runtime)
	}
	spec, err := m.baseSpec(node, p, layout)
	if err != nil {
		return docker.ContainerSpec{}, err
	}
	if err := m.applyStage(ctx, &spec, p, node, nodes, links, buses, layout); err != nil {
		return docker.ContainerSpec{}, err
	}
	if err := m.applyNodeSettings(ctx, &spec, node, nodes, layout); err != nil {
		return docker.ContainerSpec{}, fmt.Errorf("node %q: %w", node.Name, err)
	}
	applySecurity(&spec, node.Security, m.cfg.DefaultPidsLimit)
	// An image that runs its own command may bring its own init. The runner stops
	// on SIGTERM, and behind an init it would lose the NET_RAW of a GOOSE node
	spec.Init = len(spec.Cmd) > 0 && !node.RunsNodeRunner()
	return spec, nil
}

// baseSpec is node's spec before staging: identity, image, the node's own
// command and environment, the mediums' mounts and the profile's fixed grants.
func (m *Manager) baseSpec(node schema.Node, p runtimeProfile, layout Layout) (docker.ContainerSpec, error) {
	ref, err := m.imageFor(node, p)
	if err != nil {
		return docker.ContainerSpec{}, err
	}
	spec := docker.ContainerSpec{
		Name:        m.containerName(node.Name),
		Hostname:    node.Name,
		Labels:      m.labelsFor(node.Name),
		Image:       ref,
		Cmd:         node.Cmd,
		Env:         node.Env,
		Binds:       mountBinds(layout.Mounts[node.Name]),
		CapAdd:      append([]string(nil), p.caps...),
		Devices:     append([]string(nil), p.devices...),
		Sysctls:     p.sysctls,
		NetworkName: m.networkName(),
	}
	if img := m.cfg.Framework[p.framework]; p.framework != "" && len(img.Cmd) > 0 {
		spec.Cmd = img.Cmd
	}
	return spec, nil
}

// applyStage runs the profile's stage function and adds what it staged to
// spec, joining the owning group of each device the node opens itself.
func (m *Manager) applyStage(ctx context.Context, spec *docker.ContainerSpec, p runtimeProfile, node schema.Node, nodes []schema.Node, links []schema.Link, buses []schema.Bus, layout Layout) error {
	if p.stage == nil {
		return nil
	}
	st, err := p.stage(ctx, m, node, nodes, links, buses, layout)
	if err != nil {
		return err
	}
	spec.Binds = append(spec.Binds, st.Binds...)
	spec.Devices = append(spec.Devices, st.Devices...)
	for _, dev := range st.GroupDevices {
		gid, err := m.deviceGroup(ctx, spec.Image, dev)
		if err != nil {
			return fmt.Errorf("node %q: %w", node.Name, err)
		}
		spec.GroupAdd = append(spec.GroupAdd, gid)
	}
	if st.Cmd != nil {
		spec.Cmd = st.Cmd
	}
	if st.Entrypoint != nil {
		spec.Entrypoint = st.Entrypoint
	}
	return nil
}

// applyNodeSettings adds node's binds, host access, actor wiring and name
// resolution to spec.
func (m *Manager) applyNodeSettings(ctx context.Context, spec *docker.ContainerSpec, node schema.Node, nodes []schema.Node, layout Layout) error {
	if err := m.applyBinds(ctx, spec, node, layout.SrcDir, layout.SpecDir); err != nil {
		return err
	}
	m.applyHostAccess(spec, node)
	var err error
	if node.Actor {
		if spec.Env, err = m.actorEnv(node, spec.Env); err != nil {
			return err
		}
	}
	if spec.DNS, spec.ExtraHosts, err = m.nameResolution(node); err != nil {
		return err
	}
	resolverBind, err := m.resolverBind(ctx, node, nodes, layout.SpecDir)
	if err != nil {
		return err
	}
	if resolverBind != "" {
		spec.Binds = append(spec.Binds, resolverBind)
	}
	return nil
}

// mountBinds renders the mediums' mounts as host:container binds.
func mountBinds(mounts []medium.Mount) []string {
	if len(mounts) == 0 {
		return nil
	}
	binds := make([]string, len(mounts))
	for i, mnt := range mounts {
		binds[i] = mnt.HostPath + ":" + mnt.ContainerPath
	}
	return binds
}

// applyHostAccess adds node's published ports and resource limits to spec.
func (m *Manager) applyHostAccess(spec *docker.ContainerSpec, node schema.Node) {
	spec.PublishedPorts = append(spec.PublishedPorts, schema.PublishedPortRules(node.PublishedPorts)...)
	spec.PublishAddress = m.cfg.PublishAddress
	if r := node.Resources; r != nil {
		if r.CPU > 0 {
			spec.NanoCPUs = int64(r.CPU * 1e9)
		}
		if r.MemoryMiB > 0 {
			spec.MemoryBytes = int64(r.MemoryMiB) * 1024 * 1024
		}
		spec.CpusetCpus = r.CPUSet
	}
}

// writeArtifact writes data to filename under specDir with perm, creating
// specDir if needed, and hands the file to the recorder.
func (m *Manager) writeArtifact(ctx context.Context, specDir, filename string, data []byte, perm os.FileMode) (string, error) {
	// #nosec G703 -- specDir is the framework's per-scenario spec directory, never authored.
	if err := os.MkdirAll(specDir, specDirPerm); err != nil {
		return "", fmt.Errorf("prepare spec dir: %w", err)
	}
	hostPath := filepath.Join(specDir, filename)
	// #nosec G703 -- filename is a node name with a fixed suffix or an escaped relative path, with no separator.
	if err := os.WriteFile(hostPath, data, perm); err != nil {
		return "", fmt.Errorf("write %s: %w", filename, err)
	}
	if m.cfg.Recorder != nil {
		m.cfg.Recorder.SpecFile(ctx, filename, data)
	}
	return hostPath, nil
}
