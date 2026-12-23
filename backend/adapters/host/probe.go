// Package host reads host facts for diagnostics, hardware lending and the
// usage panel: capabilities, directory writability and free space, PATH
// executables, loadable modules, interfaces, radios, devices, KVM, CPU
// virtualization, clock synchronization, default routes, CPU and memory. It
// holds no domain logic.
package host

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"heracles/backend/logging"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// dirPerm is the permission applied when ensuring a probed directory exists.
const dirPerm = 0o750

// paths names the kernel interfaces a Probe reads.
type paths struct {
	// procStatus holds the process's capability masks.
	procStatus string
	// kernelRelease holds the running kernel's release string.
	kernelRelease string
	// modulesRoot holds one module tree per kernel release.
	modulesRoot string
	// sysModule lists the modules the running kernel has loaded.
	sysModule string
	// cpuinfo holds the CPU feature flags.
	cpuinfo string
	// netDir lists the network interfaces.
	netDir string
	// radioDir lists the 802.11 radios (wiphys).
	radioDir string
	// procStat holds the per-core CPU tick counters.
	procStat string
	// procMeminfo holds the memory totals.
	procMeminfo string
}

// kernelPaths returns the real kernel interfaces of a Linux host.
func kernelPaths() paths {
	return paths{
		procStatus:    "/proc/self/status",
		kernelRelease: "/proc/sys/kernel/osrelease",
		modulesRoot:   "/lib/modules",
		sysModule:     "/sys/module",
		cpuinfo:       "/proc/cpuinfo",
		netDir:        "/sys/class/net",
		radioDir:      "/sys/class/ieee80211",
		procStat:      "/proc/stat",
		procMeminfo:   "/proc/meminfo",
	}
}

// Probe reads host facts. Build it with New; it holds no state beyond where
// it reads from.
type Probe struct {
	// paths names the kernel interfaces read.
	paths paths
	// addrs lists every interface with its addresses.
	addrs func() ([]interfaceAddrs, error)
	// defaultRoutes lists the default routes of an address family.
	defaultRoutes func(family int) ([]netlink.Route, error)
	// linkName names the interface of an index.
	linkName func(index int) (string, error)
}

// New returns a Probe over the real host.
func New() *Probe {
	return &Probe{paths: kernelPaths(), addrs: listInterfaceAddrs, defaultRoutes: listDefaultRoutes, linkName: interfaceName}
}

// parseFile opens path and returns what parse reads from it; an open error
// wraps the underlying one, so fs.ErrNotExist stays visible.
func parseFile[T any](path string, parse func(io.Reader) (T, error)) (T, error) {
	// #nosec G304 -- path is a kernel interface named by kernelPaths, or built
	// from one and a validated name.
	f, err := os.Open(path)
	if err != nil {
		var zero T
		return zero, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	return parse(f)
}

// validEntryName reports whether name is a single path component, so joining
// it to a directory cannot leave that directory or name the directory itself.
func validEntryName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsRune(name, '/')
}

// capMasks is a process's effective and permitted capability masks.
type capMasks struct {
	// effective is the CapEff mask.
	effective uint64
	// permitted is the CapPrm mask.
	permitted uint64
}

// Capabilities returns the process's CapEff and CapPrm masks from
// /proc/self/status; an unreadable or malformed file is an error.
func (p *Probe) Capabilities(ctx context.Context) (effective, permitted uint64, err error) {
	masks, err := parseFile(p.paths.procStatus, parseCapabilities)
	if err != nil {
		return 0, 0, err
	}
	logging.Trace(ctx, nil, "read process capabilities",
		"effective", fmt.Sprintf("%016x", masks.effective), "permitted", fmt.Sprintf("%016x", masks.permitted))
	return masks.effective, masks.permitted, nil
}

// parseCapabilities returns the CapEff and CapPrm masks of a status stream; a
// missing or non-hex mask is an error.
func parseCapabilities(r io.Reader) (capMasks, error) {
	var masks capMasks
	var haveEff, havePrm bool
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		key, val, ok := strings.Cut(scanner.Text(), ":")
		if !ok || (key != "CapEff" && key != "CapPrm") {
			continue
		}
		mask, err := strconv.ParseUint(strings.TrimSpace(val), 16, 64)
		if err != nil {
			return capMasks{}, fmt.Errorf("parse %s %q: %w", key, val, err)
		}
		if key == "CapEff" {
			masks.effective, haveEff = mask, true
		} else {
			masks.permitted, havePrm = mask, true
		}
	}
	if err := scanner.Err(); err != nil {
		return capMasks{}, fmt.Errorf("read capability status: %w", err)
	}
	if !haveEff || !havePrm {
		return capMasks{}, errors.New("CapEff or CapPrm not found in capability status")
	}
	return masks, nil
}

// EnsureWritable creates path if missing (a side effect) and confirms it is
// writable with a create-and-remove probe file; it errors if either step fails.
func (p *Probe) EnsureWritable(ctx context.Context, path string) error {
	// Create the directory if missing
	if err := os.MkdirAll(path, dirPerm); err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}

	// Prove write access with a probe file, then remove it
	probe, err := os.CreateTemp(path, ".heracles-write-probe-*")
	if err != nil {
		return fmt.Errorf("write to %s: %w", path, err)
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	logging.Trace(ctx, nil, "confirmed directory writable", "path", path)
	return nil
}

// DiskUsage reports the size of the filesystem holding path and the bytes an
// unprivileged writer can still use on it (statfs's total and available
// blocks times the block size).
func (p *Probe) DiskUsage(ctx context.Context, path string) (total, free uint64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, fmt.Errorf("statfs %s: %w", path, err)
	}
	// #nosec G115 -- Bsize is a positive block size on every Linux filesystem.
	blockSize := uint64(st.Bsize)
	total, free = st.Blocks*blockSize, st.Bavail*blockSize
	logging.Trace(ctx, nil, "read disk usage", "path", path, "total_bytes", total, "free_bytes", free)
	return total, free, nil
}

// LookPath resolves an executable in PATH; any lookup error is reported as
// not found.
func (p *Probe) LookPath(ctx context.Context, name string) (string, bool) {
	path, err := exec.LookPath(name)
	if err != nil {
		logging.Trace(ctx, nil, "executable not found on PATH", "name", name)
		return "", false
	}
	logging.Trace(ctx, nil, "resolved executable on PATH", "name", name, "path", path)
	return path, true
}

// ModuleAvailable reports whether the running kernel has the named module or
// can load it: loaded under /sys/module, or listed in modules.dep or
// modules.builtin under /lib/modules/<release>. A name that is not a single
// path component, or a kernel with no module tree, is an error.
func (p *Probe) ModuleAvailable(ctx context.Context, name string) (bool, error) {
	if !validEntryName(name) {
		return false, fmt.Errorf("invalid module name %q", name)
	}

	// A loaded module answers without the index; sysfs spells '-' as '_'
	if _, err := os.Stat(filepath.Join(p.paths.sysModule, strings.ReplaceAll(name, "-", "_"))); err == nil {
		logging.Trace(ctx, nil, "module loaded", "module", name)
		return true, nil
	}

	// Locate the running release's module tree
	dir, err := p.moduleTree()
	if err != nil {
		return false, err
	}

	// Look the module up in the loadable index, then the builtin one
	for _, index := range []string{"modules.dep", "modules.builtin"} {
		listed, err := moduleIndexLists(filepath.Join(dir, index), name)
		if err != nil {
			return false, err
		}
		if listed {
			logging.Trace(ctx, nil, "module available", "module", name, "index", index)
			return true, nil
		}
	}
	logging.Trace(ctx, nil, "module not available", "module", name, "dir", dir)
	return false, nil
}

// moduleTree returns the module directory of the running kernel's release; an
// unreadable release or a missing directory is an error.
func (p *Probe) moduleTree() (string, error) {
	// #nosec G304 -- kernelRelease is a kernel interface named by kernelPaths.
	release, err := os.ReadFile(p.paths.kernelRelease)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", p.paths.kernelRelease, err)
	}
	dir := filepath.Join(p.paths.modulesRoot, strings.TrimSpace(string(release)))
	// #nosec G703 -- dir is the module root and the kernel's own release string.
	if _, err := os.Stat(dir); err != nil {
		return "", fmt.Errorf("no module index for this kernel: %w", err)
	}
	return dir, nil
}

// moduleIndexLists reports whether the kmod index file at path lists name; a
// missing index is an empty one.
func moduleIndexLists(path, name string) (bool, error) {
	listed, err := parseFile(path, func(r io.Reader) (bool, error) { return parseModuleIndex(r, name) })
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return listed, err
}

// parseModuleIndex reports whether a kmod index (modules.dep's
// "path.ko[.zst]: deps" lines or modules.builtin's "path.ko" lines) lists
// name, treating '-' and '_' as equal as kmod does.
func parseModuleIndex(r io.Reader, name string) (bool, error) {
	want := strings.ReplaceAll(name, "-", "_")
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		path, _, _ := strings.Cut(scanner.Text(), ":")
		base, _, ok := strings.Cut(filepath.Base(strings.TrimSpace(path)), ".ko")
		if ok && strings.ReplaceAll(base, "-", "_") == want {
			return true, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return false, fmt.Errorf("read module index: %w", err)
	}
	return false, nil
}
