package deployment

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"strconv"
	"strings"
	"sync"

	"heracles/backend/adapters/docker"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// deviceProbeMount is where a device-group probe container sees its device.
const deviceProbeMount = "/dev/heracles-probe"

// deviceProbeLogLines bounds how much of a probe's output is read; it prints
// one line.
const deviceProbeLogLines = 8

// errDeviceRootGroup reports a device owned by group 0, which a node must
// never join.
var errDeviceRootGroup = errors.New("is owned by group 0 (root); give it a dedicated group on the host (for example uucp or dialout)")

// DeviceClaims records, host-wide, which scenario holds each
// hardware-in-the-loop device, so two scenarios never share one. Build it
// with NewDeviceClaims.
type DeviceClaims struct {
	mu   sync.Mutex
	held map[string]string // device logical name -> scenario id
}

// NewDeviceClaims returns an empty record.
func NewDeviceClaims() *DeviceClaims {
	return &DeviceClaims{held: map[string]string{}}
}

// claim records device as held by scenario; a device another scenario holds
// is an error.
func (c *DeviceClaims) claim(scenario, device string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if holder, ok := c.held[device]; ok && holder != scenario {
		return fmt.Errorf("device %q is held by scenario %q", device, holder)
	}
	c.held[device] = scenario
	return nil
}

// release forgets every device scenario holds.
func (c *DeviceClaims) release(scenario string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	maps.DeleteFunc(c.held, func(_, holder string) bool { return holder == scenario })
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
	m.mu.Lock()
	defer m.mu.Unlock()
	if claimant, claimed := m.claimedDevices[device]; claimed && claimant != node.Name {
		return "", fmt.Errorf("node %q: device %q is already claimed by node %q in this scenario", node.Name, device, claimant)
	}
	if m.cfg.DeviceClaims != nil {
		if err := m.cfg.DeviceClaims.claim(m.scenarioID, device); err != nil {
			return "", fmt.Errorf("node %q: %w", node.Name, err)
		}
	}
	if m.claimedDevices == nil {
		m.claimedDevices = make(map[string]string)
	}
	m.claimedDevices[device] = node.Name
	return devPath, nil
}

// deviceGroup returns the gid that owns hostPath as the Docker daemon sees
// it, so a node can open the device through its group. The gid is read by a
// one-shot container of image that maps the device and stats it without
// opening it, with no network, no capability and the scenario label; the
// control plane's own /dev may differ from the daemon's.
func (m *Manager) deviceGroup(ctx context.Context, image, hostPath string) (string, error) {
	name, err := probeContainerName(m.containerName("device-probe"))
	if err != nil {
		return "", err
	}
	id, err := m.dep.Deploy(ctx, docker.ContainerSpec{
		Name:           name,
		Labels:         m.ownerLabels(),
		Image:          image,
		Entrypoint:     []string{"stat", "-L", "-c", "%g", deviceProbeMount},
		Devices:        []string{hostPath + ":" + deviceProbeMount},
		NetworkName:    "none",
		CapDrop:        []string{"ALL"},
		SecurityOpt:    []string{noNewPrivileges},
		ReadonlyRootfs: true,
		PidsLimit:      m.cfg.DefaultPidsLimit,
	})
	if err != nil {
		return "", fmt.Errorf("probe the group of device %s: %w", hostPath, err)
	}
	defer removeOneShot(ctx, m.dep, id)

	code, err := m.dep.Wait(ctx, id)
	if err != nil {
		return "", fmt.Errorf("probe the group of device %s: %w", hostPath, err)
	}
	out, err := m.probeOutput(ctx, id)
	if err != nil {
		return "", fmt.Errorf("probe the group of device %s: %w", hostPath, err)
	}
	if code != 0 {
		return "", fmt.Errorf("probe the group of device %s: stat exited with code %d: %s", hostPath, code, out)
	}
	return parseDeviceGID(hostPath, out)
}

// removeOneShot removes a finished one-shot container, past ctx's
// cancellation; a failure leaves it to the next sweep and is logged.
func removeOneShot(ctx context.Context, dep Deployer, id string) {
	if err := dep.Remove(context.WithoutCancel(ctx), id); err != nil {
		logging.FromContext(ctx, nil).Warn("one-shot container not removed", "container", id, "err", err)
	}
}

// probeOutput is a finished probe's trimmed output.
func (m *Manager) probeOutput(ctx context.Context, id string) (string, error) {
	rc, err := m.dep.Logs(ctx, id, false, deviceProbeLogLines)
	if err != nil {
		return "", err
	}
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(rc)
	if err != nil {
		return "", fmt.Errorf("read the probe output: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}

// parseDeviceGID validates a probe's output as a decimal gid other than 0.
func parseDeviceGID(hostPath, out string) (string, error) {
	gid, err := strconv.ParseUint(out, 10, 32)
	if err != nil {
		return "", fmt.Errorf("probe the group of device %s: unexpected output %q", hostPath, out)
	}
	if gid == 0 {
		return "", fmt.Errorf("device %s %w", hostPath, errDeviceRootGroup)
	}
	return strconv.FormatUint(gid, 10), nil
}

// probeContainerName is base with a fresh random suffix, so concurrent or
// orphaned probes never collide.
func probeContainerName(base string) (string, error) {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("name the device probe container: %w", err)
	}
	return base + "-" + hex.EncodeToString(buf), nil
}
