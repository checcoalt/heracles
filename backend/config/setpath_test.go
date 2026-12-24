package config

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// baseSetPathConfig is a complete, valid config (validBase from
// config_test.go, with no [hardware] extra), so a test can isolate the one
// field it edits.
func baseSetPathConfig(t *testing.T) *AppConfig {
	t.Helper()
	cfg, err := Parse([]byte(validBase))
	if err != nil {
		t.Fatalf("Parse(validBase): %v", err)
	}
	return cfg
}

// TestSetPathScalarKinds checks SetPath parses a value for every scalar kind.
func TestSetPathScalarKinds(t *testing.T) {
	cases := []struct {
		name  string
		path  string
		value string
		check func(t *testing.T, cfg *AppConfig)
	}{
		{"string", "logging.level", "debug", func(t *testing.T, cfg *AppConfig) {
			if cfg.Logging.Level != "debug" {
				t.Fatalf("Logging.Level = %q, want debug", cfg.Logging.Level)
			}
		}},
		{"bool", "logging.color", "true", func(t *testing.T, cfg *AppConfig) {
			if !cfg.Logging.Color {
				t.Fatal("Logging.Color = false, want true")
			}
		}},
		{"int", "vcs.preparation_max", "3", func(t *testing.T, cfg *AppConfig) {
			if cfg.VCS.PreparationMax != 3 {
				t.Fatalf("VCS.PreparationMax = %d, want 3", cfg.VCS.PreparationMax)
			}
		}},
		{"int64", "management.import_max_bytes", "1024", func(t *testing.T, cfg *AppConfig) {
			if cfg.Management.ImportMaxBytes != 1024 {
				t.Fatalf("Management.ImportMaxBytes = %d, want 1024", cfg.Management.ImportMaxBytes)
			}
		}},
		{"duration", "deployment.stop_timeout", "3s", func(t *testing.T, cfg *AppConfig) {
			if cfg.Deployment.StopTimeout != 3*time.Second {
				t.Fatalf("Deployment.StopTimeout = %v, want 3s", cfg.Deployment.StopTimeout)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := baseSetPathConfig(t)
			if err := SetPath(cfg, tc.path, tc.value); err != nil {
				t.Fatalf("SetPath(%q, %q) = %v", tc.path, tc.value, err)
			}
			tc.check(t, cfg)
		})
	}
}

// TestSetListPath checks SetListPath sets a list, each item whole, and clears a list.
func TestSetListPath(t *testing.T) {
	cfg := baseSetPathConfig(t)
	// Each entry is taken whole: a comma inside one does not split it.
	if err := SetListPath(cfg, "diagnostics.wireless_binaries", []string{"iw", "a,b"}); err != nil {
		t.Fatalf("SetListPath(strings): %v", err)
	}
	if got := cfg.Diagnostics.WirelessBinaries; len(got) != 2 || got[0] != "iw" || got[1] != "a,b" {
		t.Fatalf("Diagnostics.WirelessBinaries = %q, want [iw a,b]", got)
	}
	if err := SetListPath(cfg, "diagnostics.wireless_binaries", nil); err != nil {
		t.Fatalf("SetListPath(empty): %v", err)
	}
	if len(cfg.Diagnostics.WirelessBinaries) != 0 {
		t.Fatalf("Diagnostics.WirelessBinaries = %v, want empty", cfg.Diagnostics.WirelessBinaries)
	}
}

// TestSetListPathInvalid checks SetListPath refuses a non-list field, a blank or malformed item and an unknown path.
func TestSetListPathInvalid(t *testing.T) {
	cases := []struct {
		name  string
		path  string
		items []string
	}{
		{"scalar field", "logging.level", []string{"debug"}},
		{"empty entry", "diagnostics.wireless_binaries", []string{"iw", " "}},
		{"unknown field", "logging.nope", []string{"x"}},
		{"map field", "hardware.ports", []string{"x"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := SetListPath(baseSetPathConfig(t), tc.path, tc.items); err == nil {
				t.Fatalf("SetListPath(%q, %q) = nil error, want one", tc.path, tc.items)
			}
		})
	}
}

// TestSetPathInvalid checks SetPath refuses an unknown path, a malformed value and a non-scalar target.
func TestSetPathInvalid(t *testing.T) {
	cases := []struct {
		name  string
		path  string
		value string
	}{
		{"unknown top-level section", "nope.level", "x"},
		{"unknown leaf field", "logging.nope", "x"},
		{"path into a non-struct scalar", "logging.level.nope", "x"},
		{"invalid bool", "logging.color", "not-a-bool"},
		{"invalid int", "vcs.preparation_max", "not-a-number"},
		{"invalid duration", "deployment.stop_timeout", "not-a-duration"},
		{"map field is not editable", "hardware.ports", "x=y"},
		{"blank map key", "hardware.ports.", "x"},
		{"invalid duration in a section", "editing.unreachable_after", "soon"},
		{"empty path", "", "x"},
		{"list field takes a list", "diagnostics.wireless_binaries", "iw"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := baseSetPathConfig(t)
			if err := SetPath(cfg, tc.path, tc.value); err == nil {
				t.Fatalf("SetPath(%q, %q) = nil error, want one", tc.path, tc.value)
			}
		})
	}
}

// TestSetPathEditsTheExposureKeys checks the keys that bound what the host
// exposes -- listener, origins, lent host paths and addresses, identities --
// are edited like any other: every config.toml key is editable from Settings.
func TestSetPathEditsTheExposureKeys(t *testing.T) {
	cfg := baseSetPathConfig(t)
	scalars := map[string]string{
		"api.address":                       "0.0.0.0:9090",
		"api.cors_origin":                   "http://lab.example",
		"deployment.default_pids_limit":     "2048",
		"deployment.dns_blackhole":          "192.0.2.1",
		"deployment.published_port_address": "127.0.0.2",
		"github.client_id":                  "Iv1.abc",
		"github.app_slug":                   "heracles-lab",
		"github.use_environment_proxy":      "true",
		"observer.model_proxy.listen":       "172.30.0.1:11434",
	}
	for path, value := range scalars {
		if err := SetPath(cfg, path, value); err != nil {
			t.Fatalf("SetPath(%q, %q) = %v", path, value, err)
		}
	}
	lists := map[string][]string{
		"api.allowed_origins":                {"http://lab.example:8080"},
		"deployment.bind_mount_allowlist":    {"/srv/heracles"},
		"observer.model_proxy.allowed_paths": {"/v1/chat/completions"},
		"vcs.local_repository_roots":         {"/home/lab/repos"},
	}
	for path, items := range lists {
		if err := SetListPath(cfg, path, items); err != nil {
			t.Fatalf("SetListPath(%q) = %v", path, err)
		}
	}
	if cfg.API.Address != "0.0.0.0:9090" || cfg.Deployment.DefaultPidsLimit != 2048 ||
		!cfg.GitHub.UseEnvironmentProxy || cfg.Observer.ModelProxy.Listen != "172.30.0.1:11434" {
		t.Fatalf("scalar edits not applied: %+v", cfg)
	}
	if cfg.Deployment.DNSBlackhole.String() != "192.0.2.1" || cfg.Deployment.PublishedPortAddress.String() != "127.0.0.2" {
		t.Fatalf("address edits = %v, %v", cfg.Deployment.DNSBlackhole, cfg.Deployment.PublishedPortAddress)
	}
	if !slices.Equal(cfg.API.AllowedOrigins, lists["api.allowed_origins"]) ||
		!slices.Equal(cfg.Deployment.BindMountAllowlist, lists["deployment.bind_mount_allowlist"]) ||
		!slices.Equal(cfg.Observer.ModelProxy.AllowedPaths, lists["observer.model_proxy.allowed_paths"]) ||
		!slices.Equal(cfg.VCS.LocalRepositoryRoots, lists["vcs.local_repository_roots"]) {
		t.Fatalf("list edits not applied: %+v", cfg)
	}
}

// TestSetPathRejectsAMalformedAddress checks an IP field parses its value
// and keeps the old one on a malformed address.
func TestSetPathRejectsAMalformedAddress(t *testing.T) {
	cfg := baseSetPathConfig(t)
	before := cfg.Deployment.DNSBlackhole
	err := SetPath(cfg, "deployment.dns_blackhole", "not-an-ip")
	if err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("SetPath(malformed address) = %v, want an invalid-value error", err)
	}
	if cfg.Deployment.DNSBlackhole != before {
		t.Fatalf("DNSBlackhole = %v after a rejected edit, want %v", cfg.Deployment.DNSBlackhole, before)
	}
}

// TestSetPathMapEntry adds and replaces map entries, a key holding dots
// included, without aliasing the original map.
func TestSetPathMapEntry(t *testing.T) {
	saved := baseSetPathConfig(t)
	saved.Hardware.Devices = map[string]string{"mcu-a": "/dev/ttyACM0"}
	next := *saved
	if err := SetPath(&next, "hardware.devices.mcu-a", "/dev/ttyACM1"); err != nil {
		t.Fatalf("SetPath(replace): %v", err)
	}
	if err := SetPath(&next, "hardware.ports.uplink.v2", "enp3s0"); err != nil {
		t.Fatalf("SetPath(add): %v", err)
	}
	if got := next.Hardware.Devices["mcu-a"]; got != "/dev/ttyACM1" {
		t.Fatalf("devices[mcu-a] = %q, want /dev/ttyACM1", got)
	}
	if got := next.Hardware.Ports["uplink.v2"]; got != "enp3s0" {
		t.Fatalf("ports[uplink.v2] = %q, want enp3s0", got)
	}
	if got := saved.Hardware.Devices["mcu-a"]; got != "/dev/ttyACM0" {
		t.Fatalf("original map aliased by the edit: devices[mcu-a] = %q", got)
	}
	if err := SetListPath(&next, "hardware.ports.uplink", []string{"a"}); err == nil {
		t.Fatal("SetListPath on a map entry = nil error, want one")
	}
}

// TestRemovePath removes a map entry from a fresh copy of the map.
func TestRemovePath(t *testing.T) {
	saved := baseSetPathConfig(t)
	saved.Hardware.Ports = map[string]string{"a": "eth0", "b": "eth1"}
	next := *saved
	if err := RemovePath(&next, "hardware.ports.a"); err != nil {
		t.Fatalf("RemovePath(map entry): %v", err)
	}
	if _, ok := next.Hardware.Ports["a"]; ok || len(next.Hardware.Ports) != 1 {
		t.Fatalf("ports = %v, want only b", next.Hardware.Ports)
	}
	if len(saved.Hardware.Ports) != 2 {
		t.Fatal("original config aliased by the removal")
	}
}

// TestRemovePathInvalid checks RemovePath refuses an unknown entry, a field
// or an unknown section, leaving the map as it was.
func TestRemovePathInvalid(t *testing.T) {
	for _, path := range []string{
		"hardware.ports.missing",
		"logging.level",
		"hardware.ports",
		"hardware.ports.",
		"nope.x",
	} {
		cfg := baseSetPathConfig(t)
		cfg.Hardware.Ports = map[string]string{"a": "eth0"}
		if err := RemovePath(cfg, path); err == nil {
			t.Errorf("RemovePath(%q) = nil error, want one", path)
		}
		if len(cfg.Hardware.Ports) != 1 {
			t.Errorf("RemovePath(%q) changed the map: %v", path, cfg.Hardware.Ports)
		}
	}
}

// TestSetPathBuildArg checks a framework image's build argument is set and
// removed by its dotted path, image table then ARG name.
func TestSetPathBuildArg(t *testing.T) {
	next := *baseSetPathConfig(t)
	if err := SetPath(&next, "deployment.build_args.frr.FRR_VERSION", "frr-10.7.2"); err != nil {
		t.Fatalf("SetPath: %v", err)
	}
	if got := next.Deployment.BuildArgs.FRR["FRR_VERSION"]; got != "frr-10.7.2" {
		t.Fatalf("build_args.frr[FRR_VERSION] = %q, want frr-10.7.2", got)
	}
	if err := RemovePath(&next, "deployment.build_args.frr.FRR_VERSION"); err != nil {
		t.Fatalf("RemovePath: %v", err)
	}
	if _, ok := next.Deployment.BuildArgs.FRR["FRR_VERSION"]; ok {
		t.Fatal("build_args.frr[FRR_VERSION] still set after RemovePath")
	}
}

// TestFlattenIsWhatSetPathTakesBack checks every key of the shipped
// configuration, with entries in its maps, is flattened, and that setting each
// one on an empty configuration gives the same configuration back.
func TestFlattenIsWhatSetPathTakesBack(t *testing.T) {
	cfg, err := Load("../../config.toml")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Hardware.Ports = map[string]string{"uplink.a": "enp3s0"}
	cfg.Hardware.Devices = map[string]string{"mcu-a": "/dev/ttyACM0"}
	args := map[string]string{"VERSION": "1"}
	cfg.Deployment.BuildArgs = BuildArgs{FRR: args, OpenPLC: args, Runner: args, QEMU: args}

	values, lists := Flatten(cfg)
	for path, want := range map[string]string{
		"deployment.stop_timeout": cfg.Deployment.StopTimeout.String(), "logging.color": strconv.FormatBool(cfg.Logging.Color),
		"hardware.ports.uplink.a": "enp3s0", "deployment.build_args.frr.VERSION": "1", "observer.model_proxy.listen": cfg.Observer.ModelProxy.Listen,
	} {
		if got, ok := values[path]; !ok || got != want {
			t.Errorf("values[%q] = %q, %v; want %q", path, got, ok, want)
		}
	}
	var back AppConfig
	for path, value := range values {
		if err := SetPath(&back, path, value); err != nil {
			t.Error(err)
		}
	}
	for path, items := range lists {
		if err := SetListPath(&back, path, items); err != nil {
			t.Error(err)
		}
	}
	if !reflect.DeepEqual(&back, cfg) {
		t.Errorf("configuration rebuilt from its keys = %+v, want %+v", back, *cfg)
	}
	// An address left unset reads as empty, not as netip's "invalid IP"
	if values, _ := Flatten(&AppConfig{}); values["deployment.dns_blackhole"] != "" {
		t.Errorf("unset address = %q, want empty", values["deployment.dns_blackhole"])
	}
}
