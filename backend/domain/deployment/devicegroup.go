package deployment

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"
	"time"

	"heracles/backend/adapters/docker"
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

// DeviceClaims records, host-wide, which node of which scenario holds each
// hardware-in-the-loop device, so no two share one. The zero value is ready.
type DeviceClaims struct {
	mu   sync.Mutex
	held map[string]deviceHolder // by device logical name
}

// deviceHolder is the node holding a device.
type deviceHolder struct{ scenario, node string }

// claim records device as held by h; one held by another node is an error.
func (c *DeviceClaims) claim(h deviceHolder, device string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if holder, ok := c.held[device]; ok && holder != h {
		return fmt.Errorf("device %q is held by node %q of scenario %q", device, holder.node, holder.scenario)
	}
	if c.held == nil {
		c.held = map[string]deviceHolder{}
	}
	c.held[device] = h
	return nil
}

// holder returns the node holding device; ok is false when none does.
func (c *DeviceClaims) holder(device string) (h deviceHolder, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h, ok = c.held[device]
	return h, ok
}

// release forgets every device scenario holds.
func (c *DeviceClaims) release(scenario string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	maps.DeleteFunc(c.held, func(_ string, h deviceHolder) bool { return h.scenario == scenario })
}

// hilDevice claims the device a hardware-in-the-loop plant names and returns
// its host path, or "" for a node that names none. A device missing from the
// inventory, or held by another node or scenario, is an error.
func (m *Manager) hilDevice(node schema.Node) (string, error) {
	if node.Plant == nil || node.Plant.Device == "" {
		return "", nil
	}
	device := node.Plant.Device
	devPath, ok := m.cfg.Hardware.Devices[device]
	if !ok {
		return "", fmt.Errorf("node %q: device %q is not in this host's [hardware.devices] inventory", node.Name, device)
	}
	if err := m.cfg.DeviceClaims.claim(deviceHolder{m.scenarioID, node.Name}, device); err != nil {
		return "", fmt.Errorf("node %q: %w", node.Name, err)
	}
	return devPath, nil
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
