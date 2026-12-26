package main

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"heracles/backend/config"
	"heracles/backend/orchestration/diagnostics"
)

// fakeDockerProbe answers every Docker check of diagnostics.Service as
// passing, unless infoErr makes the daemon unreachable.
type fakeDockerProbe struct {
	infoErr error
}

// ServerInfo reports a test daemon with no security options, or infoErr.
func (f fakeDockerProbe) ServerInfo(context.Context) (string, []string, error) {
	return "test", nil, f.infoErr
}

// ImageExists finds every image.
func (fakeDockerProbe) ImageExists(context.Context, string) (bool, error) { return true, nil }

// SelfMounts reports a process outside a container.
func (fakeDockerProbe) SelfMounts(context.Context) (map[string]string, bool, error) {
	return nil, false, nil
}

// fakeDeviceProbe gives every device to a node.
type fakeDeviceProbe struct{}

// Present finds every device.
func (fakeDeviceProbe) Present(context.Context, string, string) error { return nil }

// Group reports the group of every device.
func (fakeDeviceProbe) Group(context.Context, string, string) (string, error) { return "20", nil }

// fakeHostProbe answers every host check of diagnostics.Service as passing.
type fakeHostProbe struct{}

// Capabilities grants every capability.
func (fakeHostProbe) Capabilities(context.Context) (uint64, uint64, error) {
	return 1<<41 - 1, 1<<41 - 1, nil
}

// Writable accepts every directory.
func (fakeHostProbe) Writable(context.Context, string) error { return nil }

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

// ModuleLoaded finds none loaded.
func (fakeHostProbe) ModuleLoaded(context.Context, string) bool { return false }

// RadioInterface finds no radio.
func (fakeHostProbe) RadioInterface(context.Context, string) (string, bool, error) {
	return "", false, nil
}

// InterfaceExists finds every interface.
func (fakeHostProbe) InterfaceExists(context.Context, string) (bool, error) { return true, nil }

// ClockSynchronized reports a synchronized clock.
func (fakeHostProbe) ClockSynchronized(context.Context) (bool, error) { return true, nil }

// InterfaceForAddress resolves no address.
func (fakeHostProbe) InterfaceForAddress(context.Context, string) (string, error) { return "", nil }

// DefaultRouteInterfaces reports one default route.
func (fakeHostProbe) DefaultRouteInterfaces(context.Context) ([]string, error) {
	return []string{"eth0"}, nil
}

// TestVerifyEnvironment checks every check is printed under its tag, and
// that a check in error fails the stage, naming it and printing its remedy,
// before the firewall is probed; a failed probe fails it after the checks.
func TestVerifyEnvironment(t *testing.T) {
	cases := []struct {
		name     string
		docker   fakeDockerProbe
		probeErr error
		probed   bool
		wantErr  string
		wantLine string
	}{
		{name: "healthy host", probed: true, wantLine: "  [OK]   Docker daemon - "},
		{name: "firewall unreadable", probeErr: errors.New("read the ruleset"), probed: true, wantErr: "read the ruleset", wantLine: "  [FAIL] read the ruleset\n"},
		{name: "docker unreachable", docker: fakeDockerProbe{infoErr: errors.New("connection refused")}, wantErr: "environment verification failed: Docker daemon", wantLine: "  [FAIL] Docker daemon - The Docker daemon does not answer: connection refused\n         sudo systemctl enable --now docker\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			diag := diagnostics.New(diagnostics.Config{ScenariosDir: "/scenarios", VMDir: "/vm", CheckTimeout: time.Minute}, c.docker, fakeDeviceProbe{}, fakeHostProbe{})
			var out bytes.Buffer
			probed := false
			err := verifyEnvironment(t.Context(), diag, func(context.Context) error { probed = true; return c.probeErr }, &out)
			if c.wantErr == "" && err != nil || c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
				t.Fatalf("verifyEnvironment = %v, want error %q", err, c.wantErr)
			}
			if !strings.Contains(out.String(), c.wantLine) || probed != c.probed {
				t.Fatalf("firewall probed %v, output %q; want %v and %q", probed, out.String(), c.probed, c.wantLine)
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
	for name, image := range cfg.Deployment.Images.All() {
		image.Image = name + ":1"
	}
	cfg.API.Address = "127.0.0.1:8080"
	cfg.Paths.ScenariosDir, cfg.Paths.VMDir = "/s", "/vm"
	cfg.Diagnostics.HwsimModule = "mac80211_hwsim"
	cfg.Diagnostics.CheckTimeout = time.Second
	cfg.Diagnostics.MinFreeBytes = 1 << 30
	cfg.Hardware.Ports = map[string]string{"lab": "eth9"}
	cfg.Hardware.Devices = map[string]string{"board": "/dev/ttyUSB0"}
	want := diagnostics.Config{
		RunnerImage: "runner:1", QEMUImage: "qemu:1", NetworkImage: "network:1", OpenPLCImage: "openplc:1",
		APIAddress: "127.0.0.1:8080", ScenariosDir: "/s", VMDir: "/vm",
		HwsimModule: "mac80211_hwsim", CheckTimeout: time.Second,
		MinFreeBytes: 1 << 30, HardwarePorts: map[string]string{"lab": "eth9"}, HardwareDevices: map[string]string{"board": "/dev/ttyUSB0"},
	}
	if got := diagnosticsConfig(cfg); !reflect.DeepEqual(got, want) {
		t.Fatalf("diagnosticsConfig = %+v, want %+v", got, want)
	}
}
