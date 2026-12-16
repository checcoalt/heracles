package diagnostics

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"reflect"
	"strings"
	"testing"
	"unicode"

	"heracles/backend/domain/deployment"

	"golang.org/x/sys/unix"
)

// fakeDocker is a scripted DockerProbe.
type fakeDocker struct {
	pingErr    error
	version    string
	options    []string
	versionErr error
	// exists maps an image reference to whether it exists; existsErr forces
	// an error for every reference.
	exists    map[string]bool
	existsErr error
	// mounts, inContainer and mountsErr script SelfMounts.
	mounts      map[string]string
	inContainer bool
	mountsErr   error
}

// Ping returns pingErr.
func (f *fakeDocker) Ping(context.Context) error { return f.pingErr }

// ServerInfo returns the scripted version, options and error.
func (f *fakeDocker) ServerInfo(context.Context) (string, []string, error) {
	return f.version, f.options, f.versionErr
}

// ImageExists answers from exists, or fails with existsErr.
func (f *fakeDocker) ImageExists(_ context.Context, ref string) (bool, error) {
	if f.existsErr != nil {
		return false, f.existsErr
	}
	return f.exists[ref], nil
}

// SelfMounts returns the scripted mounts.
func (f *fakeDocker) SelfMounts(context.Context) (map[string]string, bool, error) {
	return f.mounts, f.inContainer, f.mountsErr
}

// fakeHost is a scripted HostProbe; each *Err field forces its probe to fail.
type fakeHost struct {
	effective     uint64
	permitted     uint64
	capsErr       error
	writableErr   map[string]error
	total         uint64
	free          uint64
	freeErr       error
	present       map[string]bool
	modules       map[string]bool
	moduleErr     error
	ifaces        map[string]bool
	ifaceErr      error
	radios        map[string]bool
	radioErr      error
	devices       map[string]bool
	deviceErr     error
	defaultRoutes []string
	routeErr      error
	addrIface     map[string]string
	addrErr       error
	kvmErr        error
	virt          bool
	virtErr       error
	synced        bool
	clockErr      error
}

// Capabilities returns the scripted masks.
func (f *fakeHost) Capabilities(context.Context) (effective, permitted uint64, err error) {
	return f.effective, f.permitted, f.capsErr
}

// EnsureWritable returns the error scripted for path.
func (f *fakeHost) EnsureWritable(_ context.Context, path string) error { return f.writableErr[path] }

// DiskUsage returns the scripted total and free space.
func (f *fakeHost) DiskUsage(context.Context, string) (total, free uint64, err error) {
	return f.total, f.free, f.freeErr
}

// LookPath resolves the names in present.
func (f *fakeHost) LookPath(_ context.Context, name string) (string, bool) {
	if f.present[name] {
		return "/usr/bin/" + name, true
	}
	return "", false
}

// ModuleAvailable answers from modules, or fails with moduleErr.
func (f *fakeHost) ModuleAvailable(_ context.Context, name string) (bool, error) {
	if f.moduleErr != nil {
		return false, f.moduleErr
	}
	return f.modules[name], nil
}

// InterfaceExists answers from ifaces, or fails with ifaceErr.
func (f *fakeHost) InterfaceExists(_ context.Context, name string) (bool, error) {
	if f.ifaceErr != nil {
		return false, f.ifaceErr
	}
	return f.ifaces[name], nil
}

// RadioExists answers from radios, or fails with radioErr.
func (f *fakeHost) RadioExists(_ context.Context, name string) (bool, error) {
	if f.radioErr != nil {
		return false, f.radioErr
	}
	return f.radios[name], nil
}

// DeviceExists answers from devices, or fails with deviceErr.
func (f *fakeHost) DeviceExists(_ context.Context, path string) (bool, error) {
	if f.deviceErr != nil {
		return false, f.deviceErr
	}
	return f.devices[path], nil
}

// OpenKVM returns kvmErr.
func (f *fakeHost) OpenKVM(context.Context, string) error { return f.kvmErr }

// VirtualizationExtensions returns the scripted CPU flag.
func (f *fakeHost) VirtualizationExtensions(context.Context) (bool, error) {
	return f.virt, f.virtErr
}

// ClockSynchronized returns the scripted clock state.
func (f *fakeHost) ClockSynchronized(context.Context) (bool, error) { return f.synced, f.clockErr }

// DefaultRouteInterfaces returns the scripted routes.
func (f *fakeHost) DefaultRouteInterfaces(context.Context) ([]string, error) {
	return f.defaultRoutes, f.routeErr
}

// InterfaceForAddress resolves ip through addrIface.
func (f *fakeHost) InterfaceForAddress(_ context.Context, ip string) (string, error) {
	return f.addrIface[ip], f.addrErr
}

// The images healthyConfig names.
const (
	runnerImage  = "heracles/node-runner:latest"
	qemuImage    = "heracles/qemu-runner:latest"
	frrImage     = "heracles/frr:latest"
	openplcImage = "heracles/openplc:latest"
)

// healthyConfig is a config every check can pass against.
func healthyConfig() Config {
	return Config{
		RunnerImage:      runnerImage,
		QEMUImage:        qemuImage,
		FRRImage:         frrImage,
		OpenPLCImage:     openplcImage,
		APIAddress:       "0.0.0.0:8080",
		ScenariosDir:     "/srv/scenarios",
		VMDir:            "/srv/vm",
		WirelessBinaries: []string{"iw", "hostapd"},
		HwsimModule:      "mac80211_hwsim",
		NetworkModules:   []string{"veth", "sch_netem"},
		CANModules:       []string{"vcan", "can_raw"},
		KVMModules:       []string{"kvm_intel", "kvm_amd"},
		MinFreeBytes:     20 << 30,
	}
}

// healthyDocker is a reachable daemon with every image built.
func healthyDocker() *fakeDocker {
	return &fakeDocker{
		version: "27.3.1",
		exists:  map[string]bool{runnerImage: true, qemuImage: true, frrImage: true, openplcImage: true},
	}
}

// grantedCaps is the mask the documented setcap grant gives the binary.
const grantedCaps uint64 = 1<<unix.CAP_NET_ADMIN | 1<<unix.CAP_NET_RAW | 1<<unix.CAP_SYS_PTRACE | 1<<unix.CAP_SYS_ADMIN

// healthyHost is a host on which every check passes, the opt-in module grant
// included.
func healthyHost() *fakeHost {
	return &fakeHost{
		effective: grantedCaps,
		permitted: grantedCaps | 1<<unix.CAP_SYS_MODULE,
		present:   map[string]bool{"iw": true, "hostapd": true},
		modules: map[string]bool{
			"mac80211_hwsim": true, "veth": true, "sch_netem": true,
			"vcan": true, "can_raw": true, "kvm_intel": true,
		},
		ifaces:        map[string]bool{"enp3s0": true},
		radios:        map[string]bool{},
		devices:       map[string]bool{deployment.KVMDevice: true, deployment.TunDevice: true, "/dev/ttyACM0": true},
		defaultRoutes: []string{"eth0"},
		virt:          true,
		synced:        true,
		total:         2 << 40,
		free:          1 << 40,
	}
}

// checkCase scripts one run of a single check and the Result it expects.
type checkCase struct {
	name   string
	cfg    func(*Config)
	docker func(*fakeDocker)
	host   func(*fakeHost)
	// wantStatus is the expected status; wantDetail the substrings the
	// detail must contain, notInDetail those it must not.
	wantStatus  Status
	wantDetail  []string
	notInDetail []string
	// wantHint is a substring the fix hint must contain; noHint requires an
	// empty one.
	wantHint string
	noHint   bool
}

// runCases runs check id once per case over healthy probes modified by the
// case, and asserts the Result.
func runCases(t *testing.T, id string, cases []checkCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, d, h := healthyConfig(), healthyDocker(), healthyHost()
			if tc.cfg != nil {
				tc.cfg(&cfg)
			}
			if tc.docker != nil {
				tc.docker(d)
			}
			if tc.host != nil {
				tc.host(h)
			}
			r, ok := New(cfg, d, h).RunOne(t.Context(), id)
			if !ok || r.ID != id {
				t.Fatalf("RunOne(%q) = %+v, %v; want the check", id, r, ok)
			}
			if r.Status != tc.wantStatus {
				t.Errorf("status = %q, want %q (detail %q)", r.Status, tc.wantStatus, r.Detail)
			}
			for _, want := range tc.wantDetail {
				if !strings.Contains(r.Detail, want) {
					t.Errorf("detail = %q, want it to contain %q", r.Detail, want)
				}
			}
			for _, unwanted := range tc.notInDetail {
				if strings.Contains(r.Detail, unwanted) {
					t.Errorf("detail = %q, must not contain %q", r.Detail, unwanted)
				}
			}
			if !strings.Contains(r.FixHint, tc.wantHint) {
				t.Errorf("fix hint = %q, want it to contain %q", r.FixHint, tc.wantHint)
			}
			if tc.noHint && r.FixHint != "" {
				t.Errorf("fix hint = %q, want none", r.FixHint)
			}
			// The GUI prints these texts as they come
			for _, text := range []string{r.Label, r.Detail, r.FixHint, r.Scope} {
				if i := strings.IndexFunc(text, func(c rune) bool { return c > unicode.MaxASCII }); i >= 0 {
					t.Errorf("text %q holds a non-ASCII character at byte %d", text, i)
				}
			}
		})
	}
}

// TestRunAllReportsEveryCheckInOrder runs all twelve checks on a healthy host
// and gets them in registration order, each with its label, group, scope and
// a non-blocking status.
func TestRunAllReportsEveryCheckInOrder(t *testing.T) {
	want := []struct {
		id     string
		group  Group
		scope  string
		status Status
	}{
		{"docker", GroupCore, "", StatusOK},
		{"net_admin", GroupCore, "", StatusOK},
		{"storage", GroupCore, "", StatusOK},
		{"disk_space", GroupCore, "", StatusOK},
		{"home_path", GroupCore, "", StatusOK},
		{"network_modules", GroupCore, "", StatusOK},
		{"clock", GroupCore, "", StatusOK},
		{"kvm", GroupCapabilities, "vm nodes", StatusOK},
		{"can", GroupCapabilities, "can scenarios", StatusOK},
		{"wireless", GroupCapabilities, "wifi scenarios", StatusOK},
		{"hardware", GroupCapabilities, "hardware nodes", StatusInfo},
		{"images", GroupImages, "informational", StatusInfo},
	}
	results := New(healthyConfig(), healthyDocker(), healthyHost()).RunAll(t.Context())
	if len(results) != len(want) {
		t.Fatalf("RunAll returned %d results, want %d", len(results), len(want))
	}
	for i, w := range want {
		r := results[i]
		if r.ID != w.id || r.Group != w.group || r.Scope != w.scope || r.Status != w.status || r.Label == "" || r.Detail == "" {
			t.Errorf("results[%d] = %+v, want id %q group %q scope %q status %q with a label and detail", i, r, w.id, w.group, w.scope, w.status)
		}
	}
}

// TestRunOneUnknownIDReportsNotFound returns false for an id no check has.
func TestRunOneUnknownIDReportsNotFound(t *testing.T) {
	if r, ok := New(healthyConfig(), healthyDocker(), healthyHost()).RunOne(t.Context(), "nope"); ok {
		t.Fatalf("RunOne(nope) = %+v, true; want false", r)
	}
}

// TestCheckDocker tells a permission problem from a stopped daemon, and
// refuses a rootless daemon and warns on a userns-remapped one by name.
func TestCheckDocker(t *testing.T) {
	runCases(t, "docker", []checkCase{
		{name: "reachable daemon reports its version", wantStatus: StatusOK, wantDetail: []string{"27.3.1"}, noHint: true},
		{
			name:       "permission denied asks for the docker group",
			docker:     func(d *fakeDocker) { d.pingErr = errors.New("Got permission denied while trying to connect") },
			wantStatus: StatusError, wantDetail: []string{"Permission denied"}, wantHint: "usermod -aG docker",
		},
		{
			name:       "stopped daemon asks to start it",
			docker:     func(d *fakeDocker) { d.pingErr = errors.New("cannot connect to the Docker daemon") },
			wantStatus: StatusError, wantDetail: []string{"not reachable"}, wantHint: "systemctl start docker",
		},
		{
			name:       "unreadable daemon info is a warning",
			docker:     func(d *fakeDocker) { d.version, d.versionErr = "", errors.New("version call failed") },
			wantStatus: StatusWarning, wantDetail: []string{"could not be read", "version call failed", "rootless"},
		},
		{
			name:       "empty version is reported as unknown",
			docker:     func(d *fakeDocker) { d.version = "" },
			wantStatus: StatusOK, wantDetail: []string{"unknown"},
		},
		{
			name:       "rootless daemon is an error",
			docker:     func(d *fakeDocker) { d.options = []string{"name=seccomp,profile=builtin", "name=rootless"} },
			wantStatus: StatusError, wantDetail: []string{"27.3.1", "rootless"}, wantHint: "DOCKER_HOST",
		},
		{
			name:       "userns-remapped daemon is a warning",
			docker:     func(d *fakeDocker) { d.options = []string{"name=userns"} },
			wantStatus: StatusWarning, wantDetail: []string{"27.3.1", "user namespaces"}, wantHint: "userns-remap",
		},
		{
			name:       "option names match whole fields only",
			docker:     func(d *fakeDocker) { d.options = []string{"name=cgroupns", "name=rootlessness"} },
			wantStatus: StatusOK, noHint: true,
		},
	})
}

// TestCheckNetAdmin requires every link capability effective, names each
// missing one by what it blocks, and prescribes the setcap grant.
func TestCheckNetAdmin(t *testing.T) {
	without := func(bit int) func(*fakeHost) {
		return func(h *fakeHost) { h.effective = grantedCaps &^ (1 << bit) }
	}
	runCases(t, "net_admin", []checkCase{
		{name: "the documented grant passes", wantStatus: StatusOK, noHint: true},
		{name: "a root mask passes", host: func(h *fakeHost) { h.effective = 1<<41 - 1 }, wantStatus: StatusOK},
		{
			name: "nothing granted names all four", host: func(h *fakeHost) { h.effective = 0 },
			wantStatus: StatusError, wantDetail: []string{"CAP_NET_ADMIN (", "CAP_SYS_PTRACE", "CAP_SYS_ADMIN", "CAP_NET_RAW"},
			wantHint: "setcap cap_net_admin,cap_net_raw,cap_sys_ptrace,cap_sys_admin+eip",
		},
		{
			name: "CAP_NET_ADMIN alone is not enough", host: func(h *fakeHost) { h.effective = 1 << unix.CAP_NET_ADMIN },
			wantStatus: StatusError, wantDetail: []string{"CAP_SYS_PTRACE", "CAP_SYS_ADMIN", "CAP_NET_RAW"}, notInDetail: []string{"CAP_NET_ADMIN ("},
		},
		{name: "missing CAP_NET_ADMIN", host: without(unix.CAP_NET_ADMIN), wantStatus: StatusError, wantDetail: []string{"CAP_NET_ADMIN (veth"}, notInDetail: []string{"CAP_SYS_PTRACE", "CAP_SYS_ADMIN", "CAP_NET_RAW"}},
		{name: "missing CAP_SYS_PTRACE", host: without(unix.CAP_SYS_PTRACE), wantStatus: StatusError, wantDetail: []string{"CAP_SYS_PTRACE (opening"}, notInDetail: []string{"CAP_NET_ADMIN (", "CAP_SYS_ADMIN", "CAP_NET_RAW"}},
		{name: "missing CAP_SYS_ADMIN", host: without(unix.CAP_SYS_ADMIN), wantStatus: StatusError, wantDetail: []string{"CAP_SYS_ADMIN (setns"}, notInDetail: []string{"CAP_NET_ADMIN (", "CAP_SYS_PTRACE", "CAP_NET_RAW"}},
		{name: "missing CAP_NET_RAW", host: without(unix.CAP_NET_RAW), wantStatus: StatusError, wantDetail: []string{"CAP_NET_RAW (the observer"}, notInDetail: []string{"CAP_NET_ADMIN (", "CAP_SYS_PTRACE", "CAP_SYS_ADMIN"}},
		{
			name: "an unreadable mask is an error naming why", host: func(h *fakeHost) { h.capsErr = errors.New("proc read failed") },
			wantStatus: StatusError, wantDetail: []string{"capabilities", "proc read failed"}, noHint: true,
		},
	})
}

// TestCheckStorage passes writable directories and names each one that is
// not, with its error and a chown remedy.
func TestCheckStorage(t *testing.T) {
	runCases(t, "storage", []checkCase{
		{name: "both writable", wantStatus: StatusOK, wantDetail: []string{"/srv/scenarios and /srv/vm"}, noHint: true},
		{
			name:       "an unwritable directory is named with its error",
			host:       func(h *fakeHost) { h.writableErr = map[string]error{"/srv/vm": errors.New("read-only file system")} },
			wantStatus: StatusError, wantDetail: []string{"/srv/vm (read-only file system)"}, notInDetail: []string{"/srv/scenarios"},
			wantHint: "chown -R $USER:$USER /srv/scenarios /srv/vm",
		},
	})
}

// TestCheckDiskSpace passes above the threshold and only warns below it or
// when the free space cannot be read.
func TestCheckDiskSpace(t *testing.T) {
	runCases(t, "disk_space", []checkCase{
		{name: "plenty", host: func(h *fakeHost) { h.free = 30 << 30 }, wantStatus: StatusOK, wantDetail: []string{"/srv/scenarios has 30.0 GiB free"}},
		{name: "exactly the threshold passes", host: func(h *fakeHost) { h.free = 20 << 30 }, wantStatus: StatusOK},
		{
			name: "below the threshold warns", host: func(h *fakeHost) { h.free = 512 << 20 },
			wantStatus: StatusWarning, wantDetail: []string{"512.0 MiB free, below the 20.0 GiB"}, wantHint: "Delete old observed runs",
		},
		{name: "unreadable free space warns", host: func(h *fakeHost) { h.freeErr = errors.New("statfs failed") }, wantStatus: StatusWarning, wantDetail: []string{"statfs failed"}},
	})
}

// TestDiskSpaceFigures carries the filesystem's figures on the disk_space
// check whenever it could be read, above or below the threshold, and on no
// other check.
func TestDiskSpaceFigures(t *testing.T) {
	cases := []struct {
		name        string
		total, free uint64
		freeErr     error
		want        *DiskFigures
	}{
		{name: "above the threshold", total: 100 << 30, free: 30 << 30, want: &DiskFigures{Used: 70 << 30, Total: 100 << 30, Threshold: 20 << 30}},
		{name: "below the threshold", total: 100 << 30, free: 1 << 30, want: &DiskFigures{Used: 99 << 30, Total: 100 << 30, Threshold: 20 << 30}},
		{name: "free above total saturates", total: 1 << 30, free: 30 << 30, want: &DiskFigures{Used: 0, Total: 1 << 30, Threshold: 20 << 30}},
		{name: "unreadable filesystem", freeErr: errors.New("statfs failed")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := healthyHost()
			h.total, h.free, h.freeErr = tc.total, tc.free, tc.freeErr
			for _, r := range New(healthyConfig(), healthyDocker(), h).RunAll(t.Context()) {
				want := tc.want
				if r.ID != "disk_space" {
					want = nil
				}
				if !reflect.DeepEqual(r.Disk, want) {
					t.Errorf("check %q: disk figures = %+v, want %+v", r.ID, r.Disk, want)
				}
			}
		})
	}
}

// TestFormatBytes renders bytes below 1 KiB as is and larger values in the
// largest binary unit, up to EiB.
func TestFormatBytes(t *testing.T) {
	for n, want := range map[uint64]string{
		0:              "0 B",
		1023:           "1023 B",
		1024:           "1.0 KiB",
		1536:           "1.5 KiB",
		1 << 30:        "1.0 GiB",
		math.MaxUint64: "16.0 EiB",
	} {
		if got := formatBytes(n); got != want {
			t.Errorf("formatBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

// TestCheckHomePath requires, inside a container, that both directories sit
// under a mount whose daemon-side source is the same path, choosing the
// longest covering mount.
func TestCheckHomePath(t *testing.T) {
	inContainer := func(mounts map[string]string) func(*fakeDocker) {
		return func(d *fakeDocker) { d.mounts, d.inContainer = mounts, true }
	}
	runCases(t, "home_path", []checkCase{
		{name: "native host", wantStatus: StatusOK, wantDetail: []string{"Running on the host"}},
		{
			name:       "inspect failure warns",
			docker:     func(d *fakeDocker) { d.inContainer, d.mountsErr = true, errors.New("denied") },
			wantStatus: StatusWarning, wantDetail: []string{"denied"},
		},
		{name: "same-path bind", docker: inContainer(map[string]string{"/srv": "/srv"}), wantStatus: StatusOK, wantDetail: []string{"same path"}},
		{name: "root mount covers everything", docker: inContainer(map[string]string{"/": "/"}), wantStatus: StatusOK},
		{
			name:       "named volume is an error",
			docker:     inContainer(map[string]string{"/srv": "/var/lib/docker/volumes/v/_data"}),
			wantStatus: StatusError, wantDetail: []string{"not at the same path"}, wantHint: "HERACLES_HOME",
		},
		{name: "no covering mount is an error", docker: inContainer(map[string]string{"/other": "/other"}), wantStatus: StatusError, wantDetail: []string{"not on a mount"}},
		{
			name:       "longest prefix wins",
			docker:     inContainer(map[string]string{"/srv": "/srv", "/srv/vm": "/elsewhere"}),
			wantStatus: StatusError, wantDetail: []string{"/srv/vm is mounted from /elsewhere"}, notInDetail: []string{"scenarios"},
		},
		{name: "sibling prefix is not a cover", docker: inContainer(map[string]string{"/sr": "/x", "/srv": "/srv"}), wantStatus: StatusOK},
	})
}

// TestCheckNetworkModules makes a module the kernel lacks a core error and a
// module tree it cannot read a warning.
func TestCheckNetworkModules(t *testing.T) {
	runCases(t, "network_modules", []checkCase{
		{name: "all available", wantStatus: StatusOK, wantDetail: []string{"veth, sch_netem available"}},
		{
			name: "missing module is an error", host: func(h *fakeHost) { h.modules["sch_netem"] = false },
			wantStatus: StatusError, wantDetail: []string{"sch_netem"}, notInDetail: []string{"veth"}, wantHint: "linux-modules-extra",
		},
		{
			name: "unreadable tree is a warning", host: func(h *fakeHost) { h.moduleErr = errors.New("no module index") },
			wantStatus: StatusWarning, wantDetail: []string{"no module index"}, wantHint: "/lib/modules",
		},
	})
}

// TestCheckClock only warns on an unsynchronized or unreadable clock.
func TestCheckClock(t *testing.T) {
	runCases(t, "clock", []checkCase{
		{name: "synchronized", wantStatus: StatusOK},
		{name: "unsynchronized warns", host: func(h *fakeHost) { h.synced = false }, wantStatus: StatusWarning, wantHint: "timedatectl"},
		{name: "unreadable warns", host: func(h *fakeHost) { h.clockErr = errors.New("adjtimex failed") }, wantStatus: StatusWarning, wantDetail: []string{"adjtimex failed"}},
	})
}

// TestKVMUsable checks the exported answer follows the kvm check's own
// judgment of the device and ignores the tun device.
func TestKVMUsable(t *testing.T) {
	h := healthyHost()
	h.devices[deployment.TunDevice] = false
	if !New(healthyConfig(), healthyDocker(), h).KVMUsable(t.Context()) {
		t.Fatal("KVMUsable = false on a host whose KVM device works")
	}
	h.kvmErr = &fs.PathError{Op: "open", Path: deployment.KVMDevice, Err: unix.ENOENT}
	if New(healthyConfig(), healthyDocker(), h).KVMUsable(t.Context()) {
		t.Fatal("KVMUsable = true on a host without the KVM device")
	}
}

// TestCheckKVM passes a usable KVM and tun, and warns with the cause for
// every way a host can fail vm nodes.
func TestCheckKVM(t *testing.T) {
	openFails := func(errno unix.Errno) func(*fakeHost) {
		return func(h *fakeHost) { h.kvmErr = &fs.PathError{Op: "open", Path: deployment.KVMDevice, Err: errno} }
	}
	and := func(first, second func(*fakeHost)) func(*fakeHost) {
		return func(h *fakeHost) { first(h); second(h) }
	}
	runCases(t, "kvm", []checkCase{
		{name: "opened", wantStatus: StatusOK, wantDetail: []string{"usable", deployment.TunDevice + " present", "qemu-runner"}},
		{name: "not openable, judged from CPU and module", host: openFails(unix.EACCES), wantStatus: StatusOK, wantDetail: []string{"VT-x/AMD-V", "not opened"}},
		{name: "absent", host: openFails(unix.ENOENT), wantStatus: StatusWarning, wantDetail: []string{deployment.KVMDevice + " not present"}, wantHint: "docker-run.sh --vms"},
		{
			name: "no hypervisor, CPU without virtualization", host: and(openFails(unix.ENODEV), func(h *fakeHost) { h.virt = false }),
			wantStatus: StatusWarning, wantDetail: []string{"no hypervisor", "nested virtualization"}, wantHint: "nestedVirtualization=true",
		},
		{name: "no hypervisor, CPU capable", host: openFails(unix.ENXIO), wantStatus: StatusWarning, wantDetail: []string{"no KVM module is loaded"}},
		{
			name: "no hypervisor, CPU flags unreadable", host: and(openFails(unix.ENODEV), func(h *fakeHost) { h.virtErr = errors.New("cpuinfo gone") }),
			wantStatus: StatusWarning, wantDetail: []string{"cpuinfo gone"},
		},
		{name: "not openable, CPU without virtualization", host: and(openFails(unix.EPERM), func(h *fakeHost) { h.virt = false }), wantStatus: StatusWarning, wantDetail: []string{"not openable by this process", "device's group", "no VT-x/AMD-V"}},
		{
			name: "not openable, CPU flags unreadable", host: and(openFails(unix.EACCES), func(h *fakeHost) { h.virtErr = errors.New("cpuinfo gone") }),
			wantStatus: StatusWarning, wantDetail: []string{"cpuinfo gone"},
		},
		{
			name: "not openable, no vendor module", host: and(openFails(unix.EACCES), func(h *fakeHost) { h.modules["kvm_intel"] = false }),
			wantStatus: StatusWarning, wantDetail: []string{"none of kvm_intel, kvm_amd"},
		},
		{
			name: "not openable, vendor modules unreadable", host: and(openFails(unix.EACCES), func(h *fakeHost) { h.moduleErr = errors.New("no module index") }),
			wantStatus: StatusWarning, wantDetail: []string{"could not check", "no module index"}, notInDetail: []string{"none of"},
		},
		{name: "ioctl fails", host: func(h *fakeHost) { h.kvmErr = errors.New("KVM_CREATE_VM: invalid argument") }, wantStatus: StatusWarning, wantDetail: []string{"KVM_CREATE_VM"}},
		{
			name: "tun absent", host: func(h *fakeHost) { delete(h.devices, deployment.TunDevice) },
			wantStatus: StatusWarning, wantDetail: []string{deployment.TunDevice + " not present"}, wantHint: "modprobe tun",
		},
		{name: "tun unreadable", host: func(h *fakeHost) { h.deviceErr = errors.New("stat failed") }, wantStatus: StatusWarning, wantDetail: []string{"stat failed"}},
	})
}

// TestCheckCAN only warns, naming missing and unreadable modules and the can
// install profile.
func TestCheckCAN(t *testing.T) {
	runCases(t, "can", []checkCase{
		{name: "all available", wantStatus: StatusOK, wantDetail: []string{"vcan, can_raw available"}},
		{name: "missing module warns", host: func(h *fakeHost) { h.modules["can_raw"] = false }, wantStatus: StatusWarning, wantDetail: []string{"not available", "can_raw"}, wantHint: "modprobe vcan can_raw"},
		{name: "unreadable tree warns", host: func(h *fakeHost) { h.moduleErr = errors.New("no module index") }, wantStatus: StatusWarning, wantDetail: []string{"could not check", "no module index"}},
	})
}

// TestCheckWireless warns on a missing hwsim module or binary and on a
// capability not permitted to the daemons or modprobe, judging the permitted
// mask rather than the effective one.
func TestCheckWireless(t *testing.T) {
	notPermitted := func(bit int) func(*fakeHost) {
		return func(h *fakeHost) { h.permitted &^= 1 << bit }
	}
	runCases(t, "wireless", []checkCase{
		{name: "everything present", wantStatus: StatusOK, wantDetail: []string{"mac80211_hwsim available; iw, hostapd present"}},
		{
			name: "missing module and binary", host: func(h *fakeHost) { h.modules["mac80211_hwsim"] = false; h.present["hostapd"] = false },
			wantStatus: StatusWarning, wantDetail: []string{"mac80211_hwsim not available", "missing binaries: hostapd"},
			notInDetail: []string{"iw,"}, wantHint: "mac80211_hwsim",
		},
		{name: "unreadable module", host: func(h *fakeHost) { h.moduleErr = errors.New("index unreadable") }, wantStatus: StatusWarning, wantDetail: []string{"could not check mac80211_hwsim", "index unreadable"}},
		{
			name: "CAP_NET_RAW not permitted", host: notPermitted(unix.CAP_NET_RAW),
			wantStatus: StatusWarning, wantDetail: []string{"hostapd/wpa_supplicant cannot be started", "CAP_NET_RAW"}, wantHint: "setcap cap_net_admin",
		},
		{
			name: "CAP_NET_ADMIN not permitted", host: notPermitted(unix.CAP_NET_ADMIN),
			wantStatus: StatusWarning, wantDetail: []string{"hostapd/wpa_supplicant cannot be started", "CAP_NET_ADMIN"},
		},
		{
			name: "CAP_SYS_MODULE not permitted", host: notPermitted(unix.CAP_SYS_MODULE),
			wantStatus: StatusWarning, wantDetail: []string{"CAP_SYS_MODULE"}, notInDetail: []string{"hostapd/wpa_supplicant"}, wantHint: "docker-run.sh --wireless",
		},
		{
			name: "effective narrower than permitted is enough", host: func(h *fakeHost) { h.effective = 1 << unix.CAP_NET_ADMIN },
			wantStatus: StatusOK,
		},
		{name: "unreadable capabilities", host: func(h *fakeHost) { h.capsErr = errors.New("proc read failed") }, wantStatus: StatusWarning, wantDetail: []string{"proc read failed"}},
	})
}

// TestCheckHardware is informational with nothing declared, refuses a port
// the host cannot give up, and warns on an absent or unreadable entry or a
// guard that could not run.
func TestCheckHardware(t *testing.T) {
	declared := func(c *Config) {
		c.HardwarePorts = map[string]string{"uplink-a": "enp3s0"}
		c.HardwareDevices = map[string]string{"mcu-a": "/dev/ttyACM0"}
	}
	declaring := func(port, iface string) func(*Config) {
		return func(c *Config) { declared(c); c.HardwarePorts[port] = iface }
	}
	controlPlaneOn := func(h *fakeHost) { h.addrIface = map[string]string{"192.0.2.10": "enp3s0"} }
	runCases(t, "hardware", []checkCase{
		{name: "nothing declared", wantStatus: StatusInfo, wantDetail: []string{"fully emulated"}, noHint: true},
		{name: "all present", cfg: declared, wantStatus: StatusOK, wantDetail: []string{"1 port(s) and 1 device(s)"}, noHint: true},
		{name: "a declared radio resolves", cfg: declaring("lab-radio", "phy1"), host: func(h *fakeHost) { h.radios["phy1"] = true }, wantStatus: StatusOK},
		{
			name: "absent port and device warn", cfg: declared, host: func(h *fakeHost) { h.ifaces["enp3s0"] = false; h.devices["/dev/ttyACM0"] = false },
			wantStatus: StatusWarning, wantDetail: []string{"not found on this host", "uplink-a (enp3s0)", "mcu-a (/dev/ttyACM0)"}, wantHint: "ip -brief link show",
		},
		{
			name:       "the default-route port is an error that outranks absent entries",
			cfg:        func(c *Config) { declaring("uplink-b", "eth0")(c); c.HardwareDevices["mcu-b"] = "/dev/ttyACM9" },
			wantStatus: StatusError, wantDetail: []string{"uplink-b (eth0) carries the default route"}, notInDetail: []string{"mcu-b"}, wantHint: "ip route show default",
		},
		{
			name:       "the control plane's port is an error",
			cfg:        func(c *Config) { declared(c); c.APIAddress = "192.0.2.10:8080" },
			host:       controlPlaneOn,
			wantStatus: StatusError, wantDetail: []string{"uplink-a (enp3s0) holds the control plane's address"},
		},
		{
			name:       "a malformed API address protects nothing",
			cfg:        func(c *Config) { declared(c); c.APIAddress = "192.0.2.10" },
			host:       controlPlaneOn,
			wantStatus: StatusOK,
		},
		{
			name: "unreadable probes are not absence", cfg: declared,
			host: func(h *fakeHost) {
				h.ifaceErr = errors.New("sysfs unavailable")
				h.deviceErr = errors.New("stat failed")
			},
			wantStatus: StatusWarning, wantDetail: []string{"could not check", "sysfs unavailable", "stat failed"}, notInDetail: []string{"not found on this host"},
		},
		{
			name: "an unreadable radio probe is not absence", cfg: declaring("lab-radio", "phy1"),
			host:       func(h *fakeHost) { h.radioErr = errors.New("ieee80211 unavailable") },
			wantStatus: StatusWarning, wantDetail: []string{"lab-radio (phy1): ieee80211 unavailable"},
		},
		{
			name: "an unreadable routing table is reported", cfg: declaring("uplink-b", "eth0"),
			host:       func(h *fakeHost) { h.routeErr = errors.New("proc unavailable"); h.ifaces["eth0"] = true },
			wantStatus: StatusWarning, wantDetail: []string{"default route (proc unavailable)"},
		},
		{
			name:       "an unresolvable control plane interface is reported",
			cfg:        func(c *Config) { declared(c); c.APIAddress = "192.0.2.10:8080" },
			host:       func(h *fakeHost) { h.addrErr = errors.New("unreadable") },
			wantStatus: StatusWarning, wantDetail: []string{"control plane's interface (unreadable)"},
		},
	})
}

// TestCheckHardwareDetailIsSorted lists declared entries in name order,
// whatever the map's iteration order.
func TestCheckHardwareDetailIsSorted(t *testing.T) {
	cfg := healthyConfig()
	cfg.HardwarePorts = map[string]string{"port-c": "ethC", "port-a": "ethA", "port-b": "ethB"}
	s := New(cfg, healthyDocker(), healthyHost())
	for range 20 {
		r, _ := s.RunOne(t.Context(), "hardware")
		if !strings.Contains(r.Detail, "port-a (ethA), port-b (ethB), port-c (ethC)") {
			t.Fatalf("detail = %q, want the ports in name order", r.Detail)
		}
	}
}

// TestCheckImages is informational on present or absent images and an error
// when an image cannot be inspected.
func TestCheckImages(t *testing.T) {
	runCases(t, "images", []checkCase{
		{name: "all present", wantStatus: StatusInfo, wantDetail: []string{runnerImage + ", " + qemuImage + ", " + frrImage + ", " + openplcImage + " present"}, notInDetail: []string{"absent"}},
		{name: "all absent", docker: func(d *fakeDocker) { d.exists = nil }, wantStatus: StatusInfo, wantDetail: []string{"absent, built on next deploy"}, notInDetail: []string{"present"}},
		{
			name: "mixed", docker: func(d *fakeDocker) { d.exists = map[string]bool{runnerImage: true} },
			wantStatus: StatusInfo, wantDetail: []string{runnerImage + " present; " + qemuImage + ", " + frrImage + ", " + openplcImage + " absent"},
		},
		{name: "inspect error is not absence", docker: func(d *fakeDocker) { d.existsErr = errors.New("daemon error") }, wantStatus: StatusError, wantDetail: []string{"could not check", "daemon error"}},
	})
}
