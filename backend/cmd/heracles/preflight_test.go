package main

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"heracles/backend/config"
	"heracles/backend/orchestration/diagnostics"
)

// fakeDockerProbe answers every Docker check of diagnostics.Service as
// passing, unless pingErr makes the daemon unreachable.
type fakeDockerProbe struct {
	pingErr error
}

// Ping returns pingErr.
func (f fakeDockerProbe) Ping(context.Context) error { return f.pingErr }

// ServerInfo reports a test daemon with no security options.
func (fakeDockerProbe) ServerInfo(context.Context) (string, []string, error) {
	return "test", nil, nil
}

// ImageExists finds every image.
func (fakeDockerProbe) ImageExists(context.Context, string) (bool, error) { return true, nil }

// SelfMounts reports a process outside a container.
func (fakeDockerProbe) SelfMounts(context.Context) (map[string]string, bool, error) {
	return nil, false, nil
}

// fakeHostProbe answers every host check of diagnostics.Service as passing.
type fakeHostProbe struct{}

// Capabilities grants every capability.
func (fakeHostProbe) Capabilities(context.Context) (uint64, uint64, error) {
	return 1<<41 - 1, 1<<41 - 1, nil
}

// EnsureWritable accepts every directory.
func (fakeHostProbe) EnsureWritable(context.Context, string) error { return nil }

// DiskUsage reports 1 TiB free of 2 TiB.
func (fakeHostProbe) DiskUsage(context.Context, string) (total, free uint64, err error) {
	return 2 << 40, 1 << 40, nil
}

// LookPath finds every binary.
func (fakeHostProbe) LookPath(context.Context, string) (string, bool) {
	return "/usr/bin/true", true
}

// ModuleAvailable finds every kernel module.
func (fakeHostProbe) ModuleAvailable(context.Context, string) (bool, error) { return true, nil }

// InterfaceExists finds every interface.
func (fakeHostProbe) InterfaceExists(context.Context, string) (bool, error) { return true, nil }

// RadioExists finds every radio.
func (fakeHostProbe) RadioExists(context.Context, string) (bool, error) { return true, nil }

// DeviceExists finds every device.
func (fakeHostProbe) DeviceExists(context.Context, string) (bool, error) { return true, nil }

// OpenKVM opens /dev/kvm.
func (fakeHostProbe) OpenKVM(context.Context, string) error { return nil }

// VirtualizationExtensions reports them present.
func (fakeHostProbe) VirtualizationExtensions(context.Context) (bool, error) {
	return true, nil
}

// ClockSynchronized reports a synchronized clock.
func (fakeHostProbe) ClockSynchronized(context.Context) (bool, error) { return true, nil }

// InterfaceForAddress resolves no address.
func (fakeHostProbe) InterfaceForAddress(context.Context, string) (string, error) { return "", nil }

// DefaultRouteInterfaces reports one default route.
func (fakeHostProbe) DefaultRouteInterfaces(context.Context) ([]string, error) {
	return []string{"eth0"}, nil
}

// TestVerifyEnvironment checks every check is printed under its tag, and
// that only a core check in error fails the stage, naming that check.
func TestVerifyEnvironment(t *testing.T) {
	cases := []struct {
		name     string
		docker   fakeDockerProbe
		wantErr  string
		wantLine string
	}{
		{name: "healthy host", wantLine: "  [OK]   Docker daemon - "},
		{name: "docker unreachable", docker: fakeDockerProbe{pingErr: errors.New("connection refused")}, wantErr: "environment verification failed: Docker daemon", wantLine: "  [FAIL] Docker daemon - "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			diag := diagnostics.New(diagnostics.Config{ScenariosDir: "/scenarios", VMDir: "/vm"}, c.docker, fakeHostProbe{})
			var out bytes.Buffer
			err := verifyEnvironment(t.Context(), diag, &out)
			if c.wantErr == "" && err != nil || c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
				t.Fatalf("verifyEnvironment = %v, want error %q", err, c.wantErr)
			}
			if !strings.Contains(out.String(), c.wantLine) {
				t.Fatalf("output %q lacks %q", out.String(), c.wantLine)
			}
		})
	}
}

// TestWarnIfRoot checks a root run prints one [WARN] and its remedy, and
// any other user nothing.
func TestWarnIfRoot(t *testing.T) {
	var out bytes.Buffer
	warnIfRoot(&out, 1000)
	if out.Len() != 0 {
		t.Fatalf("warnIfRoot(1000) printed %q, want nothing", out.String())
	}
	warnIfRoot(&out, 0)
	want := "  [WARN] running as root - scenario files this process writes will be owned by root\n" +
		"         fix: sudo setcap cap_net_admin,cap_net_raw,cap_sys_ptrace,cap_sys_admin+eip on the binary, then run it without sudo\n"
	if out.String() != want {
		t.Fatalf("warnIfRoot(0) = %q, want %q", out.String(), want)
	}
}

// TestDiagnosticsConfig checks every diagnostics setting comes from its
// configuration key.
func TestDiagnosticsConfig(t *testing.T) {
	cfg := &config.AppConfig{}
	cfg.Deployment.RunnerImage, cfg.Deployment.QEMUImage = "runner:1", "qemu:1"
	cfg.Deployment.FRRImage, cfg.Deployment.OpenPLCImage = "frr:1", "openplc:1"
	cfg.API.Address = "127.0.0.1:8080"
	cfg.Paths.ScenariosDir, cfg.Paths.VMDir = "/s", "/vm"
	cfg.Diagnostics.WirelessBinaries = []string{"hostapd"}
	cfg.Diagnostics.HwsimModule = "mac80211_hwsim"
	cfg.Diagnostics.NetworkModules = []string{"veth"}
	cfg.Diagnostics.CANModules = []string{"vcan"}
	cfg.Diagnostics.KVMModules = []string{"kvm"}
	cfg.Diagnostics.MinFreeBytes = 1 << 30
	cfg.Hardware.Ports = map[string]string{"lab": "eth9"}
	cfg.Hardware.Devices = map[string]string{"board": "/dev/ttyUSB0"}
	want := diagnostics.Config{
		RunnerImage: "runner:1", QEMUImage: "qemu:1", FRRImage: "frr:1", OpenPLCImage: "openplc:1",
		APIAddress: "127.0.0.1:8080", ScenariosDir: "/s", VMDir: "/vm",
		WirelessBinaries: []string{"hostapd"}, HwsimModule: "mac80211_hwsim",
		NetworkModules: []string{"veth"}, CANModules: []string{"vcan"}, KVMModules: []string{"kvm"},
		MinFreeBytes: 1 << 30, HardwarePorts: map[string]string{"lab": "eth9"}, HardwareDevices: map[string]string{"board": "/dev/ttyUSB0"},
	}
	if got := diagnosticsConfig(cfg); !reflect.DeepEqual(got, want) {
		t.Fatalf("diagnosticsConfig = %+v, want %+v", got, want)
	}
}
