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
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"heracles/backend/adapters/internal/capset"
	"heracles/backend/adapters/internal/nsthread"
	"heracles/backend/logging"
	"heracles/backend/schema"

	nl "github.com/vishvananda/netlink"
	nlraw "github.com/vishvananda/netlink/nl"
	"golang.org/x/sys/unix"
)

// HwsimModule is the kernel module that provides the simulated radios.
const HwsimModule = "mac80211_hwsim"

const (
	// stopTimeout is the SIGTERM grace period before a daemon is killed.
	stopTimeout = 3 * time.Second
	// startGrace is how long a fresh daemon must survive to count as started.
	startGrace = 500 * time.Millisecond
	// logTailBytes bounds the daemon log quoted when it dies at start.
	logTailBytes = 2048
	// movePoll is how often a moved radio is looked for.
	movePoll = 50 * time.Millisecond
)

// Client drives host 802.11 radios and the hostapd/wpa_supplicant daemons
// that run on them. Every method traces through the logger ctx carries.
type Client struct {
	// workDir holds each daemon's config, secrets and log, one directory per
	// daemon, removed when it stops.
	workDir string
	// moveTimeout bounds the wait for a moved radio's interface to appear in
	// its new namespace, and for a radio to return to the host's.
	moveTimeout time.Duration
	stopTimeout time.Duration
	startGrace  time.Duration
}

// NewClient returns a Client of HwsimModule's radios, whose daemons work under
// workDir and which waits up to moveTimeout for a radio to change namespace.
func NewClient(workDir string, moveTimeout time.Duration) *Client {
	return &Client{workDir: workDir, moveTimeout: moveTimeout, stopTimeout: stopTimeout, startGrace: startGrace}
}

// Load loads the hwsim module with n radios; it fails if the module is
// already resident or modprobe fails. A modprobe that fails or that ctx cuts short may
// have loaded it, so it is then removed, whatever became of ctx.
func (c *Client) Load(ctx context.Context, n int) error {
	err := checkModuleNotLoaded(os.DirFS("/sys/module"))
	if err == nil {
		err = runHost(ctx, []uintptr{unix.CAP_SYS_MODULE}, "modprobe", HwsimModule, "radios="+strconv.Itoa(n))
		if err != nil {
			left := c.Unload(context.WithoutCancel(ctx))
			if left != nil && errors.Is(checkModuleNotLoaded(os.DirFS("/sys/module")), errModuleResident) {
				err = fmt.Errorf("%s; it may be left loaded: %w", err.Error(), left)
			}
		}
	}
	logging.Trace(ctx, nil, "load radio module", "module", HwsimModule, "radios", n, "failed", err != nil)
	return err
}

// Unload removes the hwsim module, destroying every simulated radio.
func (c *Client) Unload(ctx context.Context) error {
	err := runHost(ctx, []uintptr{unix.CAP_SYS_MODULE}, "modprobe", "-r", HwsimModule)
	logging.Trace(ctx, nil, "unload radio module", "module", HwsimModule, "failed", err != nil)
	return err
}

// DiscoverRadios lists the 802.11 radios in the caller's namespace.
func (c *Client) DiscoverRadios(ctx context.Context) ([]Radio, error) {
	radios, err := discoverRadios(os.DirFS("/sys/class/ieee80211"))
	logging.Trace(ctx, nil, "discover radios", "count", len(radios), "failed", err != nil)
	return radios, err
}

// FindRadios returns, by MAC, the radios in the caller's namespace once those with macs
// are all there. The kernel returns a radio some time after the namespace it was in
// dies, so those missing are waited for, up to moveTimeout; past it the others are
// returned with an error naming them.
func (c *Client) FindRadios(ctx context.Context, macs []string) (map[string]Radio, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, c.moveTimeout, errors.New("not in the host's namespace"))
	defer cancel()
	return findRadios(ctx, macs, movePoll, func() ([]Radio, error) { return c.DiscoverRadios(ctx) })
}

// findRadios calls discover every poll until it lists every radio of macs, or ctx
// ends, and returns the radios it last listed.
func findRadios(ctx context.Context, macs []string, poll time.Duration, discover func() ([]Radio, error)) (map[string]Radio, error) {
	for {
		radios, err := discover()
		if err != nil {
			return nil, err
		}
		found := make(map[string]Radio, len(radios))
		for _, r := range radios {
			found[r.MAC] = r
		}
		missing := slices.DeleteFunc(slices.Clone(macs), func(mac string) bool { return found[mac].MAC != "" })
		if len(missing) == 0 {
			return found, nil
		}
		select {
		case <-ctx.Done():
			return found, fmt.Errorf("find radios %s: %w", strings.Join(missing, ", "), context.Cause(ctx))
		case <-time.After(poll):
		}
	}
}

// PlaceRadio moves radio into the namespace at netnsPath and names its
// interface iface there. The kernel renames a moved interface whose name is
// taken, so it is found by its wiphy; ctx cancels the wait for it.
func (c *Client) PlaceRadio(ctx context.Context, radio Radio, netnsPath, iface string) error {
	err := c.placeRadio(ctx, radio, netnsPath, iface)
	logging.Trace(ctx, nil, "place radio", "phy", radio.Phy, "wiphy", radio.Index, "netns", netnsPath, "iface", iface, "failed", err != nil)
	return err
}

// placeRadio moves the radio through iw, which addresses the namespace by the
// PID parsed from the path, then finds and renames its interface.
func (c *Client) placeRadio(ctx context.Context, radio Radio, netnsPath, iface string) error {
	pid, err := pidFromNetns(netnsPath)
	if err != nil {
		return err
	}
	if err := runHost(ctx, []uintptr{unix.CAP_NET_ADMIN}, "iw", "phy", radio.Phy, "set", "netns", strconv.Itoa(pid)); err != nil {
		return fmt.Errorf("move radio %q: %w", radio.Phy, err)
	}
	current, err := waitRadioIface(ctx, netnsPath, radio, c.moveTimeout, movePoll)
	if err != nil {
		return fmt.Errorf("find radio %q after its move: %w", radio.Phy, err)
	}
	if err := renameIn(ctx, netnsPath, current, iface); err != nil {
		return fmt.Errorf("rename radio %q from %q to %q: %w", radio.Phy, current, iface, err)
	}
	return nil
}

// renameIn renames interface from to to inside netnsPath and leaves it down;
// one that already holds the name is left alone.
func renameIn(ctx context.Context, netnsPath, from, to string) error {
	if from == to {
		return nil
	}
	return nsthread.In(ctx, netnsPath, func() error {
		link, err := nl.LinkByName(from)
		if err != nil {
			return err
		}
		return errors.Join(nl.LinkSetDown(link), nl.LinkSetName(link, to))
	})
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

// Stop ends a daemon and removes its files; one already gone is no error. It
// can be called again after a failure.
type Stop func(ctx context.Context) error

// StartAP writes the MAC ACL and hostapd.conf of r, then runs hostapd on iface in
// netnsPath. node names the daemon in its work dir and in the logs.
func (c *Client) StartAP(ctx context.Context, node, netnsPath, iface string, r schema.Radio) (Stop, error) {
	stop, err := c.runDaemon(ctx, node, iface, netnsPath, "hostapd.conf", func(dir string) ([]string, error) {
		files, err := writeMACACL(dir, r)
		if err != nil {
			return nil, err
		}
		conf, err := renderHostapdConf(iface, r, files)
		if err != nil {
			return nil, err
		}
		path, err := writeWorkFile(dir, "hostapd.conf", conf)
		return []string{"hostapd", path}, err
	})
	logging.Trace(ctx, nil, "start access point", "node", node, "iface", iface, "netns", netnsPath, "failed", err != nil)
	if errors.Is(err, errExitedAtStart) && r.FrequencyMHz >= 5000 {
		err = fmt.Errorf("%w (a 5 GHz access point needs the host's Wi-Fi country, set with: iw reg set <country code>)", err)
	}
	return stop, err
}

// StartStation writes any EAP trust and credential files and the station config
// of r, then runs wpa_supplicant on iface in netnsPath.
func (c *Client) StartStation(ctx context.Context, node, netnsPath, iface string, r schema.Radio) (Stop, error) {
	stop, err := c.runDaemon(ctx, node, iface, netnsPath, "wpa_supplicant.conf", func(dir string) ([]string, error) {
		files, err := writeEAPFiles(dir, r.Security)
		if err != nil {
			return nil, err
		}
		path, err := writeWorkFile(dir, "wpa_supplicant.conf", renderWpaSupplicantConf(r, files))
		return wpaSupplicantArgs(iface, path), err
	})
	logging.Trace(ctx, nil, "start station", "node", node, "iface", iface, "netns", netnsPath, "failed", err != nil)
	return stop, err
}

// JoinMesh writes a mode=5 config of r and runs wpa_supplicant on iface in
// netnsPath, a mesh point already (SetMeshPoint).
func (c *Client) JoinMesh(ctx context.Context, node, netnsPath, iface string, r schema.Radio) (Stop, error) {
	stop, err := c.runDaemon(ctx, node, iface, netnsPath, "wpa_supplicant-mesh.conf", func(dir string) ([]string, error) {
		path, err := writeWorkFile(dir, "wpa_supplicant-mesh.conf", renderWpaSupplicantMeshConf(r))
		return wpaSupplicantArgs(iface, path), err
	})
	logging.Trace(ctx, nil, "join mesh", "node", node, "iface", iface, "netns", netnsPath, "failed", err != nil)
	return stop, err
}

// workDirPrefix starts the name of every daemon's work dir.
const workDirPrefix = "radio-"

// Reset removes the work dirs, secrets included, that a crashed previous run
// left; its daemons died with it. Call it before any daemon starts.
func (c *Client) Reset(ctx context.Context) error {
	stale, err := filepath.Glob(filepath.Join(c.workDir, workDirPrefix+"*"))
	for _, dir := range stale {
		err = errors.Join(err, os.RemoveAll(dir))
	}
	logging.Trace(ctx, nil, "remove stale daemon files", "count", len(stale), "failed", err != nil)
	return err
}

// runDaemon creates a work dir, lets prepare write the daemon's files there and
// return its argv, then starts it in netnsPath and returns how to stop it. A
// failure removes the work dir.
func (c *Client) runDaemon(ctx context.Context, node, iface, netnsPath, confName string, prepare func(dir string) ([]string, error)) (Stop, error) {
	if err := os.MkdirAll(c.workDir, 0o750); err != nil {
		return nil, fmt.Errorf("prepare work dir: %w", err)
	}
	dir, err := os.MkdirTemp(c.workDir, workDirPrefix+node+"-"+iface+"-")
	if err != nil {
		return nil, fmt.Errorf("prepare work dir: %w", err)
	}
	d, err := c.startPrepared(ctx, dir, netnsPath, confName, prepare)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return func(ctx context.Context) error {
		escalated, err := d.stop()
		if escalated {
			logging.FromContext(ctx, nil).DebugContext(ctx, "wifi daemon ignored SIGTERM and was killed", "node", node, "iface", iface)
		}
		logging.Trace(ctx, nil, "stop wifi daemon", "node", node, "iface", iface, "failed", err != nil)
		if err != nil {
			return fmt.Errorf("stop daemon for node %s radio %s: %w", node, iface, err)
		}
		return nil
	}, nil
}

// startPrepared lets prepare write the daemon's files into dir, then starts it
// in netnsPath.
func (c *Client) startPrepared(ctx context.Context, dir, netnsPath, confName string, prepare func(dir string) ([]string, error)) (*daemon, error) {
	argv, err := prepare(dir)
	if err != nil {
		return nil, err
	}
	//nolint:noctx // long-lived daemon ended by its Stop; a CommandContext would kill it when the starting call ends
	cmd := exec.Command(argv[0], argv[1:]...) // #nosec G204 -- fixed binary name, framework-built arguments
	cmd.Env = []string{}
	cmd.SysProcAttr = daemonAttr([]uintptr{unix.CAP_NET_ADMIN, unix.CAP_NET_RAW})
	return c.startDaemon(dir, filepath.Join(dir, confName+".log"), cmd, func(cmd *exec.Cmd) error {
		return startInNetns(ctx, netnsPath, cmd)
	})
}

// SetMonitor sets iface inside netnsPath to monitor mode tuned to freqMHz;
// it starts no daemon.
func (c *Client) SetMonitor(ctx context.Context, netnsPath, iface string, freqMHz float64) error {
	err := inRadioNetns(ctx, netnsPath, iface, func(ops radioOps) error {
		return tuneMonitor(ops, iface, freqMHz)
	})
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
// one error, which is ctx's when that ended the run.
func runHost(ctx context.Context, caps []uintptr, name string, args ...string) error {
	_, permitted, err := capset.Process()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, name, args...) // #nosec G204 -- fixed binary name, framework-built arguments
	cmd.SysProcAttr = &syscall.SysProcAttr{AmbientCaps: ambientWithin(permitted, caps)}
	out, err := cmd.CombinedOutput()
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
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
