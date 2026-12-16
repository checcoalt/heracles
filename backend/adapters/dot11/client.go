// Package dot11 drives host 802.11 radios: it loads mac80211_hwsim, discovers
// radios, moves them into node namespaces, and renders, starts and stops the
// hostapd and wpa_supplicant daemons that run on them.
package dot11

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"heracles/backend/adapters/internal/nsthread"
	"heracles/backend/logging"

	nl "github.com/vishvananda/netlink"
	nlraw "github.com/vishvananda/netlink/nl"
	"golang.org/x/sys/unix"
)

// Options configures a Client.
type Options struct {
	// WorkDir holds each daemon's config, secrets and log, one directory per
	// node radio, removed when the daemon stops.
	WorkDir string
	// HwsimModule is the kernel module that provides simulated radios.
	HwsimModule string
	// StopTimeout is the SIGTERM grace period before a daemon is killed.
	StopTimeout time.Duration
	// StartGrace is how long a fresh daemon must survive to count as started.
	StartGrace time.Duration
	// LogTailBytes bounds the daemon log quoted when it dies at start.
	LogTailBytes int
}

// Client drives host 802.11 radios and the hostapd/wpa_supplicant daemons
// that run on them. Every method traces through the logger ctx carries.
type Client struct {
	workDir     string
	hwsimModule string
	daemons     *supervisor
}

// NewClient returns a Client configured by opts.
func NewClient(opts Options) *Client {
	return &Client{
		workDir:     opts.WorkDir,
		hwsimModule: opts.HwsimModule,
		daemons:     newSupervisor(opts.StopTimeout, opts.StartGrace, opts.LogTailBytes),
	}
}

// Load loads the hwsim module with n radios; it fails if the module is
// already resident or modprobe fails.
func (c *Client) Load(ctx context.Context, n int) error {
	err := checkModuleNotLoaded(os.DirFS("/sys/module"), c.hwsimModule)
	if err == nil {
		err = runHost(ctx, []uintptr{unix.CAP_SYS_MODULE}, "modprobe", c.hwsimModule, "radios="+strconv.Itoa(n))
	}
	logging.Trace(ctx, nil, "load radio module", "module", c.hwsimModule, "radios", n, "failed", err != nil)
	return err
}

// Unload removes the hwsim module, destroying every simulated radio.
func (c *Client) Unload(ctx context.Context) error {
	err := runHost(ctx, []uintptr{unix.CAP_SYS_MODULE}, "modprobe", "-r", c.hwsimModule)
	logging.Trace(ctx, nil, "unload radio module", "module", c.hwsimModule, "failed", err != nil)
	return err
}

// DiscoverRadios lists the 802.11 radios in the caller's namespace.
func (c *Client) DiscoverRadios(ctx context.Context) ([]Radio, error) {
	radios, err := discoverRadios(os.DirFS("/sys/class/ieee80211"))
	logging.Trace(ctx, nil, "discover radios", "count", len(radios), "failed", err != nil)
	return radios, err
}

// MovePhyToNetns moves wiphy phy into the namespace at netnsPath via iw,
// which addresses the namespace by the PID parsed from the path.
func (c *Client) MovePhyToNetns(ctx context.Context, phy, netnsPath string) error {
	pid, err := pidFromNetns(netnsPath)
	if err == nil {
		err = runHost(ctx, []uintptr{unix.CAP_NET_ADMIN}, "iw", "phy", phy, "set", "netns", strconv.Itoa(pid))
	}
	logging.Trace(ctx, nil, "move radio", "phy", phy, "netns", netnsPath, "failed", err != nil)
	return err
}

// RadioIface returns the name radio's interface carries inside the namespace
// at netnsPath, found by wiphy index because the move may have renamed it.
// It polls every poll for up to wait until the moved radio shows there; ctx
// cancels the wait.
func (c *Client) RadioIface(ctx context.Context, netnsPath string, radio Radio, wait, poll time.Duration) (string, error) {
	name, err := waitRadioIface(ctx, netnsPath, radio, wait, poll)
	logging.Trace(ctx, nil, "find radio interface", "phy", radio.Phy, "wiphy", radio.Index, "iface", name, "netns", netnsPath, "failed", err != nil)
	return name, err
}

// waitRadioIface polls radioIfaceIn until the radio's interface shows, the
// wait runs out, or ctx is done.
func waitRadioIface(ctx context.Context, netnsPath string, radio Radio, wait, poll time.Duration) (string, error) {
	deadline := time.Now().Add(wait)
	for {
		name, err := radioIfaceIn(ctx, netnsPath, radio)
		if err == nil || !errors.Is(err, errNoRadioIface) || time.Now().After(deadline) {
			return name, err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(poll):
		}
	}
}

// radioIfaceIn performs one nl80211 GET_INTERFACE dump from a thread inside
// netnsPath, which lists only that namespace's interfaces, and picks the
// radio's interface from it.
func radioIfaceIn(ctx context.Context, netnsPath string, radio Radio) (string, error) {
	var names []string
	err := nsthread.In(ctx, netnsPath, func() error {
		family, err := nl.GenlFamilyGet("nl80211")
		if err != nil {
			return fmt.Errorf("resolve the nl80211 family: %w", err)
		}
		req := nlraw.NewNetlinkRequest(int(family.ID), unix.NLM_F_DUMP)
		req.AddData(&nlraw.Genlmsg{Command: nl80211CmdGetInterface})
		msgs, err := req.Execute(unix.NETLINK_GENERIC, 0)
		if err != nil {
			return fmt.Errorf("dump nl80211 interfaces: %w", err)
		}
		names, err = wiphyIfaceNames(msgs, radio.Index)
		return err
	})
	if err != nil {
		return "", err
	}
	return radioIface(names, radio.Phy)
}

// StartAP writes the MAC ACL and hostapd.conf, then runs hostapd on iface in
// netnsPath.
func (c *Client) StartAP(ctx context.Context, node, netnsPath, iface string, cfg HostapdConfig) error {
	err := c.runDaemon(ctx, node, iface, netnsPath, "hostapd.conf", func(dir string) ([]string, error) {
		if err := cfg.validate(iface); err != nil {
			return nil, err
		}
		files, err := writeMACACL(dir, cfg)
		if err != nil {
			return nil, err
		}
		conf, err := renderHostapdConf(iface, cfg, files)
		if err != nil {
			return nil, err
		}
		path, err := writeWorkFile(dir, "hostapd.conf", conf)
		return []string{"hostapd", path}, err
	})
	logging.Trace(ctx, nil, "start access point", "node", node, "iface", iface, "netns", netnsPath, "failed", err != nil)
	return err
}

// StartStation writes any EAP trust and credential files and the station
// config, then runs wpa_supplicant on iface in netnsPath.
func (c *Client) StartStation(ctx context.Context, node, netnsPath, iface string, cfg StationConfig) error {
	err := c.runDaemon(ctx, node, iface, netnsPath, "wpa_supplicant.conf", func(dir string) ([]string, error) {
		if err := cfg.Security.validate(); err != nil {
			return nil, err
		}
		files, err := writeEAPFiles(dir, cfg.Security)
		if err != nil {
			return nil, err
		}
		conf, err := renderWpaSupplicantConf(cfg, files)
		if err != nil {
			return nil, err
		}
		path, err := writeWorkFile(dir, "wpa_supplicant.conf", conf)
		return wpaSupplicantArgs(iface, path), err
	})
	logging.Trace(ctx, nil, "start station", "node", node, "iface", iface, "netns", netnsPath, "failed", err != nil)
	return err
}

// JoinMesh writes a mode=5 config and runs wpa_supplicant on iface in
// netnsPath; wpa_supplicant switches the interface to mesh point itself.
func (c *Client) JoinMesh(ctx context.Context, node, netnsPath, iface string, cfg MeshConfig) error {
	err := c.runDaemon(ctx, node, iface, netnsPath, "wpa_supplicant-mesh.conf", func(dir string) ([]string, error) {
		conf, err := renderWpaSupplicantMeshConf(cfg)
		if err != nil {
			return nil, err
		}
		path, err := writeWorkFile(dir, "wpa_supplicant-mesh.conf", conf)
		return wpaSupplicantArgs(iface, path), err
	})
	logging.Trace(ctx, nil, "join mesh", "node", node, "iface", iface, "netns", netnsPath, "failed", err != nil)
	return err
}

// runDaemon reserves (node, iface), lets prepare write the daemon's files
// under its work dir and return its argv, then starts it in netnsPath. Any
// failure releases the reservation and removes the work dir.
func (c *Client) runDaemon(ctx context.Context, node, iface, netnsPath, confName string, prepare func(dir string) ([]string, error)) error {
	if err := validateWorkPath(node, iface); err != nil {
		return err
	}
	key := daemonKey(node, iface)
	if err := c.daemons.reserve(key); err != nil {
		return err
	}
	dir := filepath.Join(c.workDir, node, iface)
	err := c.startPrepared(ctx, key, dir, netnsPath, confName, prepare)
	if err != nil {
		c.daemons.release(key)
		_ = removeWorkDir(dir)
	}
	return err
}

// startPrepared creates the work dir, lets prepare write the daemon's files,
// and starts the daemon in netnsPath under the supervisor.
func (c *Client) startPrepared(ctx context.Context, key, dir, netnsPath, confName string, prepare func(dir string) ([]string, error)) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("prepare work dir: %w", err)
	}
	argv, err := prepare(dir)
	if err != nil {
		return err
	}
	//nolint:noctx // long-lived daemon tracked by StopDaemon; a CommandContext would kill it when the starting call ends
	cmd := exec.Command(argv[0], argv[1:]...) // #nosec G204 -- fixed binary name, framework-built arguments
	cmd.Env = []string{}
	cmd.SysProcAttr = daemonAttr([]uintptr{unix.CAP_NET_ADMIN, unix.CAP_NET_RAW})
	return c.daemons.start(key, dir, filepath.Join(dir, confName+".log"), cmd, func(cmd *exec.Cmd) error {
		return startInNetns(ctx, netnsPath, cmd)
	})
}

// StopDaemon stops (node, iface)'s daemon with SIGTERM, kills it after the
// stop timeout, and returns once it is reaped and its work dir removed. An
// untracked daemon is a no-op.
func (c *Client) StopDaemon(ctx context.Context, node, iface string) error {
	stopped, escalated, err := c.daemons.stop(daemonKey(node, iface))
	if escalated {
		logging.FromContext(ctx, nil).DebugContext(ctx, "wifi daemon ignored SIGTERM and was killed", "node", node, "iface", iface)
	}
	logging.Trace(ctx, nil, "stop wifi daemon", "node", node, "iface", iface, "stopped", stopped, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("stop daemon for node %s radio %s: %w", node, iface, err)
	}
	return nil
}

// SetMonitor sets iface inside netnsPath to monitor mode tuned to freqMHz;
// it starts no daemon.
func (c *Client) SetMonitor(ctx context.Context, netnsPath, iface string, freqMHz float64) error {
	_, err := channelFor(freqMHz)
	if err == nil {
		err = inRadioNetns(ctx, netnsPath, iface, func(ops radioOps) error {
			return tuneMonitor(ops, iface, freqMHz)
		})
	}
	logging.Trace(ctx, nil, "set monitor mode", "iface", iface, "freq_mhz", freqMHz, "netns", netnsPath, "failed", err != nil)
	return err
}

// SetMeshPoint makes iface inside netnsPath a mesh point and leaves it down,
// before anything raises it.
func (c *Client) SetMeshPoint(ctx context.Context, netnsPath, iface string) error {
	err := inRadioNetns(ctx, netnsPath, iface, func(ops radioOps) error {
		return typeMeshPoint(ops, iface)
	})
	logging.Trace(ctx, nil, "set mesh point mode", "iface", iface, "netns", netnsPath, "failed", err != nil)
	return err
}

// inRadioNetns runs fn, from a thread inside netnsPath, with the radioOps of
// iface: iw runs there as a child with CAP_NET_ADMIN raised, and the link
// state changes through a netlink handle opened on that thread.
func inRadioNetns(ctx context.Context, netnsPath, iface string, fn func(radioOps) error) error {
	return nsthread.In(ctx, netnsPath, func() error {
		h, err := nl.NewHandle()
		if err != nil {
			return fmt.Errorf("open netlink in %s: %w", netnsPath, err)
		}
		defer h.Close()
		return fn(radioOps{
			iw: func(args ...string) error { return runHost(ctx, []uintptr{unix.CAP_NET_ADMIN}, "iw", args...) },
			setUp: func(up bool) error {
				link, err := h.LinkByName(iface)
				if err != nil {
					return err
				}
				if up {
					return h.LinkSetUp(link)
				}
				return h.LinkSetDown(link)
			},
		})
	})
}

// runHost runs a host binary to completion with those of caps this process
// holds raised into its ambient set, folding a failure and its output into
// one error.
func runHost(ctx context.Context, caps []uintptr, name string, args ...string) error {
	permitted, err := permittedCaps()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, name, args...) // #nosec G204 -- fixed binary name, framework-built arguments
	cmd.SysProcAttr = &syscall.SysProcAttr{AmbientCaps: ambientWithin(permitted, caps)}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, out)
	}
	return nil
}

// startInNetns starts cmd from a thread inside netnsPath, since namespace
// membership is fixed at fork. A process started on a thread that could not
// be restored is killed.
func startInNetns(ctx context.Context, netnsPath string, cmd *exec.Cmd) error {
	err := nsthread.In(ctx, netnsPath, cmd.Start)
	if err != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	return err
}
