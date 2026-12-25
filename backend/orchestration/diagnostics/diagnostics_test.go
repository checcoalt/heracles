package diagnostics

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"heracles/backend/domain/deployment"

	"golang.org/x/sys/unix"
)

// fakeDocker is a scripted DockerProbe.
type fakeDocker struct {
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

// fakeDevices is a scripted DeviceProbe: bad maps a device to why the daemon
// cannot give it to a node.
type fakeDevices struct {
	bad map[string]error
	// wait makes every probe last until its context ends.
	wait bool
	// probes counts the calls.
	probes atomic.Int32
}

// Present answers from bad, for the image vm nodes run.
func (f *fakeDevices) Present(ctx context.Context, image, path string) error {
	f.probes.Add(1)
	if f.wait {
		<-ctx.Done()
		return ctx.Err()
	}
	if image != qemuImage {
		return errors.New("looked for from " + image)
	}
	return f.bad[path]
}

// Group answers from bad, for the image a serial line is lent to.
func (f *fakeDevices) Group(ctx context.Context, image, path string) (string, error) {
	if f.wait {
		<-ctx.Done()
		return "", ctx.Err()
	}
	if image != runnerImage {
		return "", errors.New("read from " + image)
	}
	return "20", f.bad[path]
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
	missing       map[string]bool
	loaded        map[string]bool
	moduleErr     error
	ifaces        map[string]bool
	ifaceErr      error
	radios        map[string]string
	radioErr      error
	defaultRoutes []string
	routeErr      error
	addrIface     map[string]string
	addrErr       error
	synced        bool
	clockErr      error
}

// Capabilities returns the scripted masks.
func (f *fakeHost) Capabilities(context.Context) (effective, permitted uint64, err error) {
	return f.effective, f.permitted, f.capsErr
}

// Writable returns the error scripted for path.
func (f *fakeHost) Writable(_ context.Context, path string) error { return f.writableErr[path] }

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

// ModuleLoaded answers from loaded.
func (f *fakeHost) ModuleLoaded(_ context.Context, name string) bool { return f.loaded[name] }

// ModuleAvailable finds every module but missing, or fails with moduleErr.
func (f *fakeHost) ModuleAvailable(_ context.Context, name string) (bool, error) {
	if f.moduleErr != nil {
		return false, f.moduleErr
	}
	return !f.missing[name], nil
}

// InterfaceExists answers from ifaces, or fails with ifaceErr.
func (f *fakeHost) InterfaceExists(_ context.Context, name string) (bool, error) {
	if f.ifaceErr != nil {
		return false, f.ifaceErr
	}
	return f.ifaces[name], nil
}

// RadioInterface answers from radios, or fails with radioErr.
func (f *fakeHost) RadioInterface(_ context.Context, name string) (string, bool, error) {
	iface, ok := f.radios[name]
	return iface, ok, f.radioErr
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
		RunnerImage:  runnerImage,
		QEMUImage:    qemuImage,
		FRRImage:     frrImage,
		OpenPLCImage: openplcImage,
		APIAddress:   "0.0.0.0:8080",
		ScenariosDir: "/srv/scenarios",
		VMDir:        "/srv/vm",
		HwsimModule:  "mac80211_hwsim",
		MinFreeBytes: 20 << 30,
		CheckTimeout: time.Minute,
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
		effective:     grantedCaps,
		permitted:     grantedCaps | 1<<unix.CAP_SYS_MODULE,
		present:       map[string]bool{"iw": true, "hostapd": true, "wpa_supplicant": true, "modprobe": true},
		missing:       map[string]bool{},
		ifaces:        map[string]bool{"enp3s0": true},
		radios:        map[string]string{},
		defaultRoutes: []string{"eth0"},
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
	// badDevices maps a device to why the daemon cannot give it to a node.
	badDevices map[string]error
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

// runCheck runs the check id alone.
func runCheck(t *testing.T, s *Service, id string) Result {
	t.Helper()
	for _, c := range s.checks {
		if c.id == id {
			return c.result(t.Context(), s.cfg.CheckTimeout)
		}
	}
	t.Fatalf("no check %q", id)
	return Result{}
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
			r := runCheck(t, New(cfg, d, &fakeDevices{bad: tc.badDevices}, h), id)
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

// TestRunAllReportsEveryCheckInOrder runs every check on a healthy host and
// gets them in registration order, each with its label, scope and a
// non-blocking status.
func TestRunAllReportsEveryCheckInOrder(t *testing.T) {
	want := []struct {
		id     string
		scope  string
		status Status
	}{
		{"docker", "", StatusOK},
		{"net_admin", "", StatusOK},
		{"storage", "", StatusOK},
		{"disk_space", "", StatusOK},
		{"home_path", "", StatusOK},
		{"network_modules", "", StatusOK},
		{"clock", "", StatusOK},
		{"vm_storage", "vm nodes", StatusOK},
		{"tun", "vm nodes", StatusOK},
		{"kvm", "KVM-accelerated vm nodes", StatusOK},
		{"can", "can scenarios", StatusOK},
		{"wireless", "wifi scenarios", StatusOK},
		{"hardware", "hardware nodes", StatusInfo},
		{"images", "", StatusInfo},
	}
	results := New(healthyConfig(), healthyDocker(), &fakeDevices{}, healthyHost()).RunAll(t.Context())
	if len(results) != len(want) {
		t.Fatalf("RunAll returned %d results, want %d", len(results), len(want))
	}
	for i, w := range want {
		r := results[i]
		if r.ID != w.id || r.Scope != w.scope || r.Status != w.status || r.Label == "" || r.Detail == "" {
			t.Errorf("results[%d] = %+v, want id %q scope %q status %q with a label and detail", i, r, w.id, w.scope, w.status)
		}
	}
}

// TestRunAllBoundsEachCheck checks a daemon that accepts a request and never
// answers costs only its own check's budget: every result comes back, and what
// it was asked is not verified rather than wrong.
func TestRunAllBoundsEachCheck(t *testing.T) {
	cfg := healthyConfig()
	cfg.CheckTimeout = 20 * time.Millisecond
	cfg.HardwareDevices = map[string]string{"mcu-a": "/dev/ttyACM0", "mcu-b": "/dev/ttyACM1"}
	for _, r := range New(cfg, healthyDocker(), &fakeDevices{wait: true}, healthyHost()).RunAll(t.Context()) {
		if device := r.ID == "kvm" || r.ID == "tun"; device && (r.Status != StatusInfo || !strings.Contains(r.Detail, "not verified: context deadline exceeded")) {
			t.Errorf("%s = %+v, want it not verified", r.ID, r)
		}
		if r.ID == "hardware" && (r.Status != StatusInfo || !strings.Contains(r.Detail, "not verified: mcu-a, mcu-b (")) {
			t.Errorf("hardware = %+v, want both devices not verified", r)
		}
		if r.Status == StatusWarning || r.Status == StatusError {
			t.Errorf("%s = %+v, want nothing blocked", r.ID, r)
		}
	}
}

// TestCheckDocker tells a permission problem from a stopped daemon, and
// refuses a rootless daemon and warns on a userns-remapped one by name.
func TestCheckDocker(t *testing.T) {
	runCases(t, "docker", []checkCase{
		{name: "reachable daemon reports its version", wantStatus: StatusOK, wantDetail: []string{"27.3.1"}, noHint: true},
		{
			name:       "permission denied asks for the docker group",
			docker:     func(d *fakeDocker) { d.versionErr = errors.New("Got permission denied while trying to connect") },
			wantStatus: StatusError, wantDetail: []string{"Permission denied"}, wantHint: "restart Heracles",
		},
		{
			name:       "a daemon that does not answer is quoted",
			docker:     func(d *fakeDocker) { d.versionErr = errors.New("tls: bad certificate") },
			wantStatus: StatusError, wantDetail: []string{"does not answer: tls: bad certificate"}, wantHint: "systemctl enable --now docker",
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
			wantHint: "setcap cap_net_admin,cap_net_raw,cap_sys_ptrace,cap_sys_admin+eip ./heracles",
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

// TestCheckStorage tells a missing scenarios directory from one that is not
// writable, each with its remedy; the VM directory is not its business.
func TestCheckStorage(t *testing.T) {
	runCases(t, "storage", []checkCase{
		{name: "writable, whatever the VM directory", host: func(h *fakeHost) { h.writableErr = map[string]error{"/srv/vm": fs.ErrPermission} }, wantStatus: StatusOK, wantDetail: []string{"/srv/scenarios"}, notInDetail: []string{"/srv/vm"}, noHint: true},
		{
			name: "not writable", host: func(h *fakeHost) { h.writableErr = map[string]error{"/srv/scenarios": fs.ErrPermission} },
			wantStatus: StatusError, wantDetail: []string{"/srv/scenarios is not writable (permission denied)"}, wantHint: "chown -R $USER:$USER /srv/scenarios",
		},
		{
			name: "missing, never created", host: func(h *fakeHost) { h.writableErr = map[string]error{"/srv/scenarios": fs.ErrNotExist} },
			wantStatus: StatusError, wantDetail: []string{"/srv/scenarios does not exist"}, wantHint: "mkdir -p /srv/scenarios",
		},
	})
}

// TestCheckVMStorage only warns, about vm nodes: a directory missing, not
// writable or, in a container, not at the path the daemon sees.
func TestCheckVMStorage(t *testing.T) {
	runCases(t, "vm_storage", []checkCase{
		{name: "usable", wantStatus: StatusOK, wantDetail: []string{"/srv/vm"}, noHint: true},
		{
			name: "missing", host: func(h *fakeHost) { h.writableErr = map[string]error{"/srv/vm": fs.ErrNotExist} },
			wantStatus: StatusWarning, wantDetail: []string{"/srv/vm does not exist"}, wantHint: "mkdir -p /srv/vm",
		},
		{
			name: "not writable", host: func(h *fakeHost) { h.writableErr = map[string]error{"/srv/vm": fs.ErrPermission} },
			wantStatus: StatusWarning, wantDetail: []string{"/srv/vm is not writable"}, wantHint: "chown",
		},
		{
			name: "mounted elsewhere", docker: func(d *fakeDocker) {
				d.inContainer, d.mounts = true, map[string]string{"/srv": "/srv", "/srv/vm": "/elsewhere"}
			},
			wantStatus: StatusWarning, wantDetail: []string{"/srv/vm is mounted from /elsewhere"}, wantHint: "HERACLES_HOME",
		},
		{
			name: "mounts not inspectable", docker: func(d *fakeDocker) { d.inContainer, d.mountsErr = true, errors.New("denied") },
			wantStatus: StatusWarning, wantDetail: []string{"denied"},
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

// TestCheckHomePath requires, inside a container, that the scenarios sit
// under a mount whose daemon-side source is the same path, choosing the
// longest covering mount.
func TestCheckHomePath(t *testing.T) {
	inContainer := func(mounts map[string]string) func(*fakeDocker) {
		return func(d *fakeDocker) { d.mounts, d.inContainer = mounts, true }
	}
	runCases(t, "home_path", []checkCase{
		{name: "native host", wantStatus: StatusOK, wantDetail: []string{"same path"}},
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
			docker:     inContainer(map[string]string{"/srv": "/srv", "/srv/scenarios": "/elsewhere"}),
			wantStatus: StatusError, wantDetail: []string{"/srv/scenarios is mounted from /elsewhere"},
		},
		{name: "sibling prefix is not a cover", docker: inContainer(map[string]string{"/sr": "/x", "/srv": "/srv"}), wantStatus: StatusOK},
	})
}

// TestCheckNetworkModules makes a module the kernel lacks an error and a
// module tree it cannot read a warning.
func TestCheckNetworkModules(t *testing.T) {
	runCases(t, "network_modules", []checkCase{
		{name: "all available", wantStatus: StatusOK, wantDetail: []string{"veth", "nft_ct available"}},
		{
			name: "missing module is an error", host: func(h *fakeHost) { h.missing["sch_netem"] = true },
			wantStatus: StatusError, wantDetail: []string{"sch_netem"}, notInDetail: []string{"veth"}, wantHint: "linux-modules-extra",
		},
		{
			name: "unreadable tree is a warning", host: func(h *fakeHost) { h.moduleErr = errors.New("no module index") },
			wantStatus: StatusWarning, wantDetail: []string{"no module index"}, wantHint: "-v /lib/modules",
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

// TestKVMUsable checks the answer is the last verdict of the kvm check, true
// before there is one, that it starts no probe of its own, and that a run which
// could not verify the device changes nothing.
func TestKVMUsable(t *testing.T) {
	docker, devices := healthyDocker(), &fakeDevices{bad: map[string]error{deployment.KVMDevice: errors.New("no such file or directory")}}
	s := New(healthyConfig(), docker, devices, healthyHost())
	usable := func(when string, want bool) {
		t.Helper()
		before := devices.probes.Load()
		if got := s.KVMUsable(); got != want {
			t.Errorf("%s: KVMUsable = %v, want %v", when, got, want)
		}
		if devices.probes.Load() != before {
			t.Errorf("%s: KVMUsable started a probe", when)
		}
	}
	usable("before any check", true)
	runCheck(t, s, "kvm")
	usable("missing", false)
	docker.exists[qemuImage] = false
	runCheck(t, s, "kvm")
	usable("missing, then not verified", false)
	docker.exists[qemuImage], devices.bad = true, nil
	runCheck(t, s, "kvm")
	usable("present", true)
}

// TestCheckVMDevices looks for each device from a vm node's image and says what a
// missing one costs: without tun no vm node starts, without KVM an emulated
// one still does. A device nothing can look at yet is not verified.
func TestCheckVMDevices(t *testing.T) {
	gone := errors.New("no such file or directory")
	unbuilt := func(d *fakeDocker) { d.exists[qemuImage] = false }
	unread := func(d *fakeDocker) { d.existsErr = errors.New("daemon error") }
	runCases(t, "kvm", []checkCase{
		{name: "present, which says nothing of a VM", wantStatus: StatusOK, wantDetail: []string{deployment.KVMDevice + " is present"}, notInDetail: []string{"open", "usable"}, noHint: true},
		{
			name: "missing", badDevices: map[string]error{deployment.KVMDevice: gone, deployment.TunDevice: gone},
			wantStatus: StatusWarning, wantDetail: []string{"no such file", "only with accel: emulated"}, wantHint: "sudo modprobe kvm_intel",
		},
		{name: "no image to look from", docker: unbuilt, wantStatus: StatusInfo, wantDetail: []string{"not verified", qemuImage}, noHint: true},
		{name: "image unreadable", docker: unread, wantStatus: StatusInfo, wantDetail: []string{"not verified", "daemon error"}, noHint: true},
	})
	runCases(t, "tun", []checkCase{
		{name: "present without KVM", badDevices: map[string]error{deployment.KVMDevice: gone}, wantStatus: StatusOK, noHint: true},
		{
			name: "missing", badDevices: map[string]error{deployment.TunDevice: gone},
			wantStatus: StatusWarning, wantDetail: []string{"no vm node can start"}, wantHint: "sudo modprobe tun",
		},
	})
}

// TestCheckCAN only warns, naming missing and unreadable modules with the
// remedy of each.
func TestCheckCAN(t *testing.T) {
	runCases(t, "can", []checkCase{
		{name: "all available", wantStatus: StatusOK, wantDetail: []string{"vcan, can_raw available"}},
		{name: "missing module warns", host: func(h *fakeHost) { h.missing["can_raw"] = true }, wantStatus: StatusWarning, wantDetail: []string{"not available", "can_raw"}, wantHint: "linux-modules-extra"},
		{name: "unreadable tree warns", host: func(h *fakeHost) { h.moduleErr = errors.New("no module index") }, wantStatus: StatusWarning, wantDetail: []string{"could not check", "no module index"}, wantHint: "-v /lib/modules"},
	})
}

// TestCheckWireless warns on a missing or already loaded hwsim module, a
// missing program and a module grant not permitted, each with its own remedy
// only.
func TestCheckWireless(t *testing.T) {
	runCases(t, "wireless", []checkCase{
		{name: "everything present", wantStatus: StatusOK, wantDetail: []string{"mac80211_hwsim available; iw, hostapd, wpa_supplicant, modprobe present"}, noHint: true},
		{
			name: "missing module and program", host: func(h *fakeHost) { h.missing["mac80211_hwsim"] = true; h.present["hostapd"] = false },
			wantStatus: StatusWarning, wantDetail: []string{"not available in the running kernel: mac80211_hwsim", "missing programs: hostapd"},
			notInDetail: []string{"iw,"}, wantHint: "apt-get install iw hostapd",
		},
		{name: "unreadable module", host: func(h *fakeHost) { h.moduleErr = errors.New("index unreadable") }, wantStatus: StatusWarning, wantDetail: []string{"could not check: mac80211_hwsim", "index unreadable"}},
		{
			name: "a loaded module is refused by the deploy", host: func(h *fakeHost) { h.loaded = map[string]bool{"mac80211_hwsim": true} },
			wantStatus: StatusWarning, wantDetail: []string{"mac80211_hwsim is loaded"}, wantHint: "sudo modprobe -r mac80211_hwsim",
		},
		{
			name: "CAP_SYS_MODULE effective is not asked, permitted is", host: func(h *fakeHost) { h.permitted &^= 1 << unix.CAP_SYS_MODULE },
			wantStatus: StatusWarning, wantDetail: []string{"CAP_SYS_MODULE"},
			wantHint: "setcap cap_net_admin,cap_net_raw,cap_sys_ptrace,cap_sys_admin,cap_sys_module+eip ./heracles",
		},
		{name: "unreadable capabilities", host: func(h *fakeHost) { h.capsErr = errors.New("proc read failed") }, wantStatus: StatusWarning, wantDetail: []string{"proc read failed"}},
	})
	h := healthyHost()
	h.permitted &^= 1 << unix.CAP_SYS_MODULE
	if r := runCheck(t, New(healthyConfig(), healthyDocker(), &fakeDevices{}, h), "wireless"); strings.Contains(r.FixHint, "apt-get") {
		t.Errorf("fix hint = %q, want no package remedy for a missing capability", r.FixHint)
	}
}

// TestCheckHardware is informational with nothing declared, and warns about
// each entry a deploy would refuse, a radio whose interface is the uplink
// included; a device no container can look at yet is not verified.
func TestCheckHardware(t *testing.T) {
	declared := func(c *Config) {
		c.HardwarePorts = map[string]string{"uplink-a": "enp3s0"}
		c.HardwareDevices = map[string]string{"mcu-a": "/dev/ttyACM0"}
	}
	declaring := func(port, iface string) func(*Config) {
		return func(c *Config) { declared(c); c.HardwarePorts[port] = iface }
	}
	noRunner := func(d *fakeDocker) { d.exists[runnerImage] = false }
	runCases(t, "hardware", []checkCase{
		{name: "nothing declared", wantStatus: StatusInfo, wantDetail: []string{"fully emulated"}, noHint: true},
		{name: "all present", cfg: declared, wantStatus: StatusOK, wantDetail: []string{"1 port(s) and 1 device(s)"}, noHint: true},
		{name: "a declared radio resolves", cfg: declaring("lab-radio", "phy1"), host: func(h *fakeHost) { h.radios["phy1"] = "" }, wantStatus: StatusOK},
		{
			name: "absent port and device", cfg: declared, host: func(h *fakeHost) { h.ifaces["enp3s0"] = false },
			badDevices: map[string]error{"/dev/ttyACM0": errors.New("no such file or directory")},
			wantStatus: StatusWarning, wantDetail: []string{"uplink-a (enp3s0) not found on this host", "mcu-a: no such file"}, wantHint: "ip -brief link show",
		},
		{
			name: "the default-route port", cfg: declaring("uplink-b", "eth0"), host: func(h *fakeHost) { h.ifaces["eth0"] = true },
			wantStatus: StatusWarning, wantDetail: []string{"uplink-b (eth0) carries this host's default route"}, wantHint: "ip route show default",
		},
		{
			name: "a radio carrying the default route", cfg: declaring("lab-radio", "phy0"), host: func(h *fakeHost) { h.radios["phy0"] = "eth0" },
			wantStatus: StatusWarning, wantDetail: []string{"lab-radio (phy0) carries this host's default route"},
		},
		{
			name:       "the control plane's port",
			cfg:        func(c *Config) { declared(c); c.APIAddress = "192.0.2.10:8080" },
			host:       func(h *fakeHost) { h.addrIface = map[string]string{"192.0.2.10": "enp3s0"} },
			wantStatus: StatusWarning, wantDetail: []string{"uplink-a (enp3s0) holds the control plane's address"},
		},
		{
			name: "an unreadable port is not absence", cfg: declared, host: func(h *fakeHost) { h.ifaceErr = errors.New("sysfs unavailable") },
			wantStatus: StatusWarning, wantDetail: []string{"could not check uplink-a (enp3s0): sysfs unavailable"}, notInDetail: []string{"not found"},
		},
		{
			name: "an unreadable radio is not absence", cfg: declaring("lab-radio", "phy1"), host: func(h *fakeHost) { h.radioErr = errors.New("ieee80211 unavailable") },
			wantStatus: StatusWarning, wantDetail: []string{"could not check lab-radio (phy1): ieee80211 unavailable"},
		},
		{
			name: "an unreadable routing table", cfg: declared, host: func(h *fakeHost) { h.routeErr = errors.New("proc unavailable") },
			wantStatus: StatusWarning, wantDetail: []string{"which ports the host keeps", "proc unavailable"},
		},
		{
			name: "devices alone need no routing table", cfg: func(c *Config) { declared(c); c.HardwarePorts = nil }, host: func(h *fakeHost) { h.routeErr = errors.New("proc unavailable") },
			wantStatus: StatusOK, wantDetail: []string{"0 port(s) and 1 device(s)"},
		},
		{
			name: "no image to look from", cfg: declared, docker: noRunner,
			wantStatus: StatusInfo, wantDetail: []string{"not verified: mcu-a (", runnerImage}, noHint: true,
		},
		{
			name: "an unverified device is named beside an absent port", cfg: declared, docker: noRunner, host: func(h *fakeHost) { h.ifaces["enp3s0"] = false },
			wantStatus: StatusWarning, wantDetail: []string{"uplink-a (enp3s0) not found", "not verified: mcu-a ("},
		},
	})
}

// TestCheckHardwareDetailIsSorted lists declared entries in name order,
// whatever the map's iteration order.
func TestCheckHardwareDetailIsSorted(t *testing.T) {
	cfg := healthyConfig()
	cfg.HardwarePorts = map[string]string{"port-c": "ethC", "port-a": "ethA", "port-b": "ethB"}
	s := New(cfg, healthyDocker(), &fakeDevices{}, healthyHost())
	for range 20 {
		if r := runCheck(t, s, "hardware"); !strings.HasPrefix(r.Detail, "port-a (ethA) not found on this host; port-b (ethB)") {
			t.Fatalf("detail = %q, want the ports in name order", r.Detail)
		}
	}
}

// TestCheckImages is informational on present or absent images and a warning
// when an image cannot be inspected.
func TestCheckImages(t *testing.T) {
	runCases(t, "images", []checkCase{
		{name: "all present", wantStatus: StatusInfo, wantDetail: []string{runnerImage + ", " + qemuImage + ", " + frrImage + ", " + openplcImage + " present"}, notInDetail: []string{"absent"}},
		{name: "all absent", docker: func(d *fakeDocker) { d.exists = nil }, wantStatus: StatusInfo, wantDetail: []string{"absent, built on next deploy"}, notInDetail: []string{"present"}},
		{
			name: "mixed", docker: func(d *fakeDocker) { d.exists = map[string]bool{runnerImage: true} },
			wantStatus: StatusInfo, wantDetail: []string{runnerImage + " present; " + qemuImage + ", " + frrImage + ", " + openplcImage + " absent"},
		},
		{name: "inspect error is not absence", docker: func(d *fakeDocker) { d.existsErr = errors.New("daemon error") }, wantStatus: StatusWarning, wantDetail: []string{"could not check", "daemon error"}},
	})
}
