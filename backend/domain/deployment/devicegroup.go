package deployment

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/domain/medium"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// deviceProbeMount is where a probe container sees its device.
const deviceProbeMount = "/dev/heracles-probe"

// deviceProbeLogLines bounds how much of a probe's output is read; it prints
// one line.
const deviceProbeLogLines = 8

// errDeviceRootGroup reports a device owned by group 0, which a node must
// never join.
var errDeviceRootGroup = errors.New("is owned by group 0 (root); give it a dedicated group on the host (for example uucp or dialout)")

// hilDevice returns the host path of the device a hardware-in-the-loop plant
// names, or "" for a node that names none. A device missing from the inventory is
// an error; HostProblems reports it first.
func (m *Manager) hilDevice(node schema.Node) (string, error) {
	if node.Plant == nil || node.Plant.Device == "" {
		return "", nil
	}
	devPath, ok := m.cfg.Hardware.Devices[node.Plant.Device]
	if !ok {
		return "", fmt.Errorf("node %q: device %q is not in this host's [hardware.devices] inventory", node.Name, node.Plant.Device)
	}
	return devPath, nil
}

// DeviceClaims returns the host devices the hardware-in-the-loop plants of nodes
// take, through inventory, which maps their logical names to this host's paths; a
// name it lacks takes none. Two names of one path are one device.
func DeviceClaims(nodes []schema.Node, inventory map[string]string) []medium.Claim {
	var out []medium.Claim
	for _, n := range nodes {
		if n.Plant == nil {
			continue
		}
		if path, ok := inventory[n.Plant.Device]; ok {
			out = append(out, medium.Claim{Node: n.Name, Resource: "device " + path, Exclusive: true})
		}
	}
	return out
}

// DeviceProbe asks the Docker daemon about a device of its host, through a
// one-shot container that maps it as a node's would: the daemon opens a node's
// devices, and its /dev may differ from the control plane's.
type DeviceProbe struct {
	Dep Deployer
	// Name starts the container's name, and Labels tie it to its owner so a
	// leftover is swept.
	Name   string
	Labels map[string]string
	// PidsLimit is the container's process limit, and CleanupTimeout bounds its
	// removal.
	PidsLimit      int64
	CleanupTimeout time.Duration
}

// NewDeviceProbe returns the probe of the instance home (HomeID), for a device
// no scenario asks for.
func NewDeviceProbe(dep Deployer, home string, pidsLimit int64, cleanupTimeout time.Duration) DeviceProbe {
	return DeviceProbe{
		Dep: dep, Name: docker.NamePrefix + "-" + home + "-device-probe", Labels: map[string]string{docker.HomeLabel: home},
		PidsLimit: pidsLimit, CleanupTimeout: cleanupTimeout,
	}
}

// Present returns why a container of image could not be given the device
// hostPath, nil when it is there. The device is not opened: that it is there
// does not say it works.
func (p DeviceProbe) Present(ctx context.Context, image, hostPath string) error {
	_, err := p.stat(ctx, image, hostPath)
	return err
}

// Group returns the gid that owns the device hostPath, so a node can open it
// through its group; a device owned by group 0 is an error.
func (p DeviceProbe) Group(ctx context.Context, image, hostPath string) (string, error) {
	out, err := p.stat(ctx, image, hostPath)
	if err != nil {
		return "", err
	}
	return parseDeviceGID(hostPath, out)
}

// stat prints the owning gid of hostPath from a one-shot container of image
// that maps it, with no network and no capability. It never opens the device,
// which could reset the board behind a serial line. A command that fails is an
// error quoting its output.
func (p DeviceProbe) stat(ctx context.Context, image, hostPath string) (string, error) {
	id, err := p.Dep.Deploy(ctx, docker.ContainerSpec{
		// A fresh name, so concurrent or leftover probes never clash
		Name:           p.Name + "-" + strings.ToLower(rand.Text()),
		Labels:         p.Labels,
		Image:          image,
		Entrypoint:     []string{"stat", "-L", "-c", "%g", deviceProbeMount},
		Devices:        []string{hostPath + ":" + deviceProbeMount},
		NetworkName:    "none",
		CapDrop:        []string{"ALL"},
		SecurityOpt:    []string{noNewPrivileges},
		ReadonlyRootfs: true,
		PidsLimit:      p.PidsLimit,
	})
	if err != nil {
		return "", fmt.Errorf("probe device %s: %w", hostPath, err)
	}
	defer removeOneShot(ctx, p.Dep, id, p.CleanupTimeout)

	code, err := p.Dep.Wait(ctx, id)
	if err != nil {
		return "", fmt.Errorf("probe device %s: %w", hostPath, err)
	}
	out, err := readLogs(ctx, p.Dep, id, deviceProbeLogLines)
	if err != nil {
		return "", fmt.Errorf("probe device %s: %w", hostPath, err)
	}
	if code != 0 {
		return "", fmt.Errorf("probe device %s: stat exited with code %d: %s", hostPath, code, out)
	}
	return out, nil
}

// deviceGroup is DeviceProbe.Group for one of the scenario's nodes.
func (m *Manager) deviceGroup(ctx context.Context, image, hostPath string) (string, error) {
	p := DeviceProbe{Dep: m.dep, Name: m.containerName("device-probe"), Labels: m.ownerLabels(), PidsLimit: m.cfg.DefaultPidsLimit, CleanupTimeout: m.cfg.CleanupTimeout}
	return p.Group(ctx, image, hostPath)
}

// removeOneShot removes a finished one-shot container within timeout, past
// ctx's cancellation; a failure leaves it to the next sweep and is logged.
func removeOneShot(ctx context.Context, dep Deployer, id string, timeout time.Duration) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	if err := dep.Remove(ctx, id); err != nil {
		logging.FromContext(ctx, nil).Warn("one-shot container not removed", "container", id, "err", err)
	}
}

// parseDeviceGID validates a probe's output as a decimal gid other than 0.
func parseDeviceGID(hostPath, out string) (string, error) {
	gid, err := strconv.ParseUint(out, 10, 32)
	if err != nil {
		return "", fmt.Errorf("probe device %s: unexpected output %q", hostPath, out)
	}
	if gid == 0 {
		return "", fmt.Errorf("device %s %w", hostPath, errDeviceRootGroup)
	}
	return strconv.FormatUint(gid, 10), nil
}
