// Package docker drives the host Docker daemon through its Go SDK: images,
// node containers, scenario networks, exec sessions and host inventory. It
// holds no domain logic.
package docker

import (
	"fmt"
	"net/netip"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
)

// Ownership markers stamped on every Heracles container, network and image,
// so a stale one can be recognised and swept after the process that made it
// is gone.
const (
	// HomeLabel carries the home id of the Heracles instance that created a
	// container or a scenario network, so instances sharing a daemon sweep
	// and name only their own.
	HomeLabel = "heracles.home"
	// ScenarioLabel carries the id of the scenario a container or a
	// scenario network belongs to.
	ScenarioLabel = "heracles.scenario"
	// NetworkLabel marks a scenario's Docker network, so a crashed run's
	// orphaned network can be recognised and swept once its containers are gone.
	NetworkLabel = "heracles.network"
	// NodeLabel carries the container's scenario-unique node name.
	NodeLabel = "heracles.node"
	// ImageLabel marks every image Heracles builds, so its superseded builds,
	// untagged once rebuilt, are still recognised as Heracles'.
	ImageLabel = "heracles.image"
	// NamePrefix starts every container and network name:
	// "heracles-<home>-<scenario>-<node>".
	NamePrefix = "heracles"
)

// namePattern is Docker's allowed container-name shape.
var namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// userPattern matches Docker's User syntax: "uid", "uid:gid", "name", "name:group".
var userPattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]+(:[a-zA-Z0-9_.-]+)?$`)

// ContainerSpec describes one container to deploy: validated data with no live
// handles and no defaults, every field supplied by the caller.
type ContainerSpec struct {
	// Name is the container's unique name on the host.
	Name string
	// Hostname is the hostname inside the container; empty keeps the daemon's.
	Hostname string
	// Labels are attached to the container; they carry the ownership markers.
	Labels map[string]string
	// Image is the image reference to run, e.g. "python:3.12-slim".
	Image string
	// Entrypoint overrides the image entrypoint; empty keeps the image default.
	Entrypoint []string
	// Cmd overrides the image command; empty keeps the image default.
	Cmd []string
	// Init runs the command under Docker's own init as PID 1: it forwards the
	// stop signal and reaps orphans. PID 1 ignores a signal it does not handle,
	// so a plain command there would sit out the whole stop grace.
	Init bool
	// Env passes environment variables as "KEY=value" entries.
	Env []string
	// Binds mounts host paths as "hostPath:containerPath[:ro]" entries, read-write
	// without ":ro". The daemon refuses to create, and to start again, a container
	// whose host path does not exist.
	Binds []string
	// Files are copied into the container after create and before start,
	// owned by the container's user.
	Files []ContainerFile
	// Devices expose host device nodes as "hostPath:containerPath" entries
	// (e.g. "/dev/ttyACM0:/dev/heracles-hil"), with rwm permissions.
	Devices []string
	// CapAdd are Linux capabilities granted to the container.
	CapAdd []string
	// Sysctls are namespaced kernel parameters set at create; the daemon
	// rejects non-namespaced keys.
	Sysctls map[string]string
	// PublishedPorts publish container ports on the host as
	// "hostPort:containerPort[/proto]" entries.
	PublishedPorts []string
	// PublishAddress is the host address every published port binds to.
	PublishAddress netip.Addr
	// NanoCPUs is the CPU quota in units of 10^-9 CPUs; 0 means unconstrained.
	NanoCPUs int64
	// MemoryBytes is the memory limit in bytes; 0 means unconstrained.
	MemoryBytes int64
	// CpusetCpus pins the container to host cores ("0-2", "0,2,4"); empty means any.
	CpusetCpus string
	// User runs the process as uid[:gid] or name[:group]; empty keeps the image's.
	User string
	// GroupAdd are supplementary groups (numeric gids or group names) the
	// container's process joins on top of its user's own, e.g. the group that
	// owns a mapped device so an unprivileged user can open it.
	GroupAdd []string
	// ReadonlyRootfs mounts the root filesystem read-only.
	ReadonlyRootfs bool
	// SecurityOpt sets Docker security options ("no-new-privileges:true").
	SecurityOpt []string
	// PidsLimit caps the process count; 0 sends nothing (daemon default).
	PidsLimit int64
	// CapDrop are Linux capabilities removed before CapAdd is applied.
	CapDrop []string
	// UsernsMode sets the user-namespace mode; empty keeps the daemon's.
	UsernsMode string
	// NetworkName attaches the container to this network; empty means the
	// daemon's default bridge.
	NetworkName string
	// DNS replaces the upstreams the daemon's embedded resolver forwards
	// external lookups to; empty keeps the host's.
	DNS []netip.Addr
	// ExtraHosts adds "hostname:IP" entries to /etc/hosts.
	ExtraHosts []string
}

// Validate reports the first malformed field (name, hostname, image, user,
// binds, files, devices, capabilities, limits, security options, ports), or nil.
func (s ContainerSpec) Validate() error {
	for _, check := range []func() error{s.validateIdentity, s.validateMounts, s.validateLimits, s.validatePorts} {
		if err := check(); err != nil {
			return err
		}
	}
	return nil
}

// validateIdentity checks the name, hostname, image and user.
func (s ContainerSpec) validateIdentity() error {
	if !namePattern.MatchString(s.Name) {
		return fmt.Errorf("container name %q is empty or has invalid characters", s.Name)
	}
	if s.Hostname != "" && !namePattern.MatchString(s.Hostname) {
		return fmt.Errorf("container %q: hostname %q has invalid characters", s.Name, s.Hostname)
	}
	if s.Image == "" {
		return fmt.Errorf("container %q: image is required", s.Name)
	}
	if s.User != "" && !userPattern.MatchString(s.User) {
		return fmt.Errorf("container %q: user %q must be \"uid[:gid]\" or \"name[:group]\"", s.Name, s.User)
	}
	return nil
}

// validateMounts checks binds, copied files and devices.
func (s ContainerSpec) validateMounts() error {
	for _, b := range s.Binds {
		if err := s.checkPathPair("bind", b); err != nil {
			return err
		}
		if m := bindMount(b); strings.Contains(m.Target, ":") {
			return fmt.Errorf("container %q: bind %q must be \"hostPath:containerPath[:ro]\"", s.Name, b)
		}
	}
	for _, f := range s.Files {
		if !path.IsAbs(f.Path) || path.Clean(f.Path) != f.Path || f.Path == "/" || strings.ContainsRune(f.Path, 0) {
			return fmt.Errorf("container %q: file path %q must be a clean absolute file path", s.Name, f.Path)
		}
	}
	for _, dev := range s.Devices {
		if err := s.checkPathPair("device", dev); err != nil {
			return err
		}
		// A permissions segment would end up inside the container path
		if strings.Count(dev, ":") != 1 {
			return fmt.Errorf("container %q: device %q must have exactly two sides", s.Name, dev)
		}
	}
	return nil
}

// checkPathPair checks one "hostPath:containerPath" entry with both sides absolute.
func (s ContainerSpec) checkPathPair(kind, entry string) error {
	host, inContainer, ok := strings.Cut(entry, ":")
	if !ok || host == "" || inContainer == "" {
		return fmt.Errorf("container %q: %s %q must be \"hostPath:containerPath\"", s.Name, kind, entry)
	}
	if !strings.HasPrefix(host, "/") || !strings.HasPrefix(inContainer, "/") {
		return fmt.Errorf("container %q: %s %q must use absolute paths on both sides", s.Name, kind, entry)
	}
	return nil
}

// validateLimits checks capabilities, supplementary groups, security options
// and resource limits.
func (s ContainerSpec) validateLimits() error {
	for kind, list := range map[string][]string{"capability": s.CapAdd, "dropped capability": s.CapDrop, "security option": s.SecurityOpt, "supplementary group": s.GroupAdd} {
		if err := s.requireNonEmpty(kind, list); err != nil {
			return err
		}
	}
	for kind, v := range map[string]int64{"pids limit": s.PidsLimit, "nano CPUs": s.NanoCPUs, "memory bytes": s.MemoryBytes} {
		if v < 0 {
			return fmt.Errorf("container %q: %s must be non-negative, got %d", s.Name, kind, v)
		}
	}
	return nil
}

// requireNonEmpty refuses an empty entry in list.
func (s ContainerSpec) requireNonEmpty(kind string, list []string) error {
	for _, v := range list {
		if v == "" {
			return fmt.Errorf("container %q: a %s must not be empty", s.Name, kind)
		}
	}
	return nil
}

// validatePorts checks published ports and their bind address.
func (s ContainerSpec) validatePorts() error {
	if len(s.PublishedPorts) > 0 && !s.PublishAddress.IsValid() {
		return fmt.Errorf("container %q: published ports need a publish address", s.Name)
	}
	for _, p := range s.PublishedPorts {
		hostPort, containerPart, ok := strings.Cut(p, ":")
		if !ok {
			return fmt.Errorf("container %q: published port %q must be \"hostPort:containerPort[/proto]\"", s.Name, p)
		}
		containerPort, proto, _ := strings.Cut(containerPart, "/")
		if proto != "" && proto != "tcp" && proto != "udp" {
			return fmt.Errorf("container %q: published port %q: proto must be \"tcp\" or \"udp\"", s.Name, p)
		}
		if !isValidPort(hostPort) || !isValidPort(containerPort) {
			return fmt.Errorf("container %q: published port %q: ports must be between 1 and 65535", s.Name, p)
		}
	}
	return nil
}

// isValidPort reports whether port is a decimal number in 1..65535.
func isValidPort(port string) bool {
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0
}

// bindMount returns the mount of one "hostPath:containerPath[:ro]" bind. Docker's
// own bind syntax would make an empty folder of a host path that does not exist.
func bindMount(bind string) mount.Mount {
	source, rest, _ := strings.Cut(bind, ":")
	target, readOnly := strings.CutSuffix(rest, ":ro")
	return mount.Mount{Type: mount.TypeBind, Source: source, Target: target, ReadOnly: readOnly}
}

// toCreateConfig maps a validated spec onto the SDK's container and host configs.
func toCreateConfig(spec ContainerSpec) (*container.Config, *container.HostConfig) {
	cfg := &container.Config{
		Hostname: spec.Hostname,
		Labels:   spec.Labels,
		Image:    spec.Image,
		Env:      spec.Env,
		User:     spec.User,
	}
	if len(spec.Entrypoint) > 0 {
		cfg.Entrypoint = spec.Entrypoint
	}
	if len(spec.Cmd) > 0 {
		cfg.Cmd = spec.Cmd
	}

	host := &container.HostConfig{
		CapAdd:         spec.CapAdd,
		CapDrop:        spec.CapDrop,
		GroupAdd:       spec.GroupAdd,
		Sysctls:        spec.Sysctls,
		ReadonlyRootfs: spec.ReadonlyRootfs,
		SecurityOpt:    spec.SecurityOpt,
		UsernsMode:     container.UsernsMode(spec.UsernsMode),
		NetworkMode:    container.NetworkMode(spec.NetworkName),
		DNS:            spec.DNS,
		ExtraHosts:     spec.ExtraHosts,
		Resources: container.Resources{
			NanoCPUs:   spec.NanoCPUs,
			Memory:     spec.MemoryBytes,
			CpusetCpus: spec.CpusetCpus,
		},
	}
	for _, b := range spec.Binds {
		host.Mounts = append(host.Mounts, bindMount(b))
	}
	if spec.Init {
		host.Init = &spec.Init
	}
	if spec.PidsLimit != 0 {
		host.PidsLimit = &spec.PidsLimit
	}
	for _, dev := range spec.Devices {
		onHost, inContainer, _ := strings.Cut(dev, ":")
		host.Devices = append(host.Devices, container.DeviceMapping{
			PathOnHost:        onHost,
			PathInContainer:   inContainer,
			CgroupPermissions: "rwm",
		})
	}

	if len(spec.PublishedPorts) > 0 {
		cfg.ExposedPorts = make(network.PortSet, len(spec.PublishedPorts))
		host.PortBindings = make(network.PortMap, len(spec.PublishedPorts))
		for _, p := range spec.PublishedPorts {
			hostPort, containerPart, _ := strings.Cut(p, ":")
			// Validate already accepted the port
			port, _ := network.ParsePort(containerPart)
			cfg.ExposedPorts[port] = struct{}{}
			host.PortBindings[port] = append(host.PortBindings[port], network.PortBinding{HostIP: spec.PublishAddress, HostPort: hostPort})
		}
	}
	return cfg, host
}
