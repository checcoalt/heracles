package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

// validBase is a complete, valid configuration without the optional
// sections; the tests below perturb one line of it at a time.
const validBase = `
[paths]
scenarios_dir = "scenarios"
node_types_dir = "nodes"
custom_node_types_dir = "nodes/custom"
protocol_types_dir = "protocols"
vm_dir = "vm"
tutorials_dir = "tutorials"
[orchestration]
event_buffer_size = 64
teardown_timeout = "60s"
evidence_timeout = "30s"
source_lock_warn_after = "5s"
[api]
address = "127.0.0.1:8080"
read_header_timeout = "5s"
shutdown_timeout = "10s"
idle_timeout = "120s"
[deployment]
runner_image = "heracles/node-runner:latest"
runner_context = "runners/node-runner"
qemu_image = "heracles/qemu-runner:latest"
qemu_context = "runners/qemu-runner"
frr_image = "heracles/frr:latest"
frr_context = "runners/frr"
openplc_image = "heracles/openplc-runner:latest"
openplc_context = "runners"
openplc_dockerfile = "openplc-runner/Dockerfile"
openplc_step = "100ms"
openplc_compile_timeout = "120s"
openplc_project_max_bytes = 67108864
opcua_key_bits = 2048
opcua_certificate_validity = "87600h"
stop_timeout = "5s"
cleanup_timeout = "15s"
readiness_timeout = "180s"
readiness_interval = "2s"
network_attach_timeout = "15s"
network_attach_interval = "200ms"
failure_log_lines = 20
default_pids_limit = 512
bind_mount_allowlist = []
dns_blackhole = "192.0.2.1"
published_port_address = "127.0.0.1"
[management]
import_max_bytes = 67108864
export_chunk_bytes = 65536
max_file_bytes = 1048576
vm_image_max_bytes = 4294967296
upload_dir = "var/uploads"
upload_chunk_bytes = 4194304
upload_ttl = "1h"
max_upload_sessions = 8
[wireless]
work_dir = "var/wireless"
daemon_stop_timeout = "3s"
radio_rename_timeout = "5s"
radio_rename_poll_interval = "50ms"
daemon_start_grace = "500ms"
daemon_log_tail_bytes = 2048
[signal]
max_connections = 64
exchange_timeout = "5s"
start_margin = "200ms"
start_timeout = "60s"
[can]
default_bitrate = 500000
tx_queue_frames = 64
restart = "100ms"
[ethernet]
netem_limit = 1000
[vcs]
local_repository_roots = ["repositories"]
author_name = ""
author_email = ""
import_max_bytes = 268435456
import_max_objects = 200000
subtree_max_files = 5000
subtree_max_file_bytes = 67108864
subtree_max_bytes = 268435456
subtree_max_path_bytes = 1024
branch_name_max_bytes = 200
diff_max_bytes = 262144
diff_max_file_bytes = 1048576
operation_timeout = "120s"
preparation_ttl = "15m"
preparation_max = 8
commit_message_max_bytes = 65536
history_page_size = 50
[shell]
read_buffer_bytes = 4096
max_terminal_dimension = 1000
[display]
read_buffer_bytes = 65536
[diagnostics]
wireless_binaries = ["iw", "hostapd", "wpa_supplicant"]
hwsim_module = "mac80211_hwsim"
network_modules = ["veth", "bridge"]
can_modules = ["vcan"]
kvm_modules = ["kvm_intel", "kvm_amd"]
min_free_bytes = 21474836480
[host_usage]
sample_window = "500ms"
[observer]
chunk_bytes = 47185920
max_run_bytes = 10737418240
signal_sample_interval = "100ms"
actor_workspace = "/home/agent/workspace"
media_queue_records = 65536
[ui]
deployment_poll_interval = "2s"
scenario_list_retry_backoff = ["600ms", "1500ms"]
node_metrics_poll_interval = "2s"
host_usage_poll_interval = "2s"
signals_poll_interval = "1s"
autosave_debounce = "2s"
undo_coalesce_window = "300ms"
copy_feedback = "2s"
toast_duration = "4s"
error_toast_duration = "8s"
toolbar_auto_hide_delay = "2s"
upload_row_linger = "1500ms"
canvas_refit_debounce = "200ms"
source_request_timeout = "30s"
editing_heartbeat = "15s"
[editing]
unreachable_after = "60s"
[logging]
level = "info"
format = "text"
io_snapshot_interval = "1000ms"
`

// mutated returns validBase with its first from replaced by to, failing the
// test when from is not there.
func mutated(t *testing.T, from, to string) string {
	t.Helper()
	if !strings.Contains(validBase, from) {
		t.Fatalf("validBase has no %q", from)
	}
	return strings.Replace(validBase, from, to, 1)
}

// requireRefused asserts Parse refuses doc with an error naming key.
func requireRefused(t *testing.T, doc, key string) {
	t.Helper()
	if _, err := Parse([]byte(doc)); err == nil || !strings.Contains(err.Error(), key) {
		t.Fatalf("Parse error = %v, want one naming %s", err, key)
	}
}

// TestParseDecodesEveryValueKind checks each Go type a key maps to decodes
// from its TOML form.
func TestParseDecodesEveryValueKind(t *testing.T) {
	cfg, err := Parse([]byte(validBase))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cases := []struct {
		name      string
		got, want any
	}{
		{"string", cfg.Paths.ScenariosDir, "scenarios"},
		{"int", cfg.Orchestration.EventBufferSize, 64},
		{"int64", cfg.Management.VMImageMaxBytes, int64(4294967296)},
		{"duration", cfg.API.ReadHeaderTimeout, 5 * time.Second},
		{"bool left out", cfg.Logging.Color, false},
		{"string list", cfg.Diagnostics.WirelessBinaries, []string{"iw", "hostapd", "wpa_supplicant"}},
		{"empty list", cfg.Deployment.BindMountAllowlist, []string{}},
		{"duration list", cfg.UI.ScenarioListRetryBackoff, []time.Duration{600 * time.Millisecond, 1500 * time.Millisecond}},
		{"IP address", cfg.Deployment.DNSBlackhole, netip.MustParseAddr("192.0.2.1")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !reflect.DeepEqual(tc.got, tc.want) {
				t.Fatalf("got %#v, want %#v", tc.got, tc.want)
			}
		})
	}
}

// TestParseIgnoresUnmodelledKeys checks a table or a key the backend does not
// model is ignored, the rest of the document intact.
func TestParseIgnoresUnmodelledKeys(t *testing.T) {
	cases := map[string]string{
		"foreign table":            validBase + "[foreign_tool]\nsetting = 80.0\n",
		"foreign key in a section": mutated(t, "[diagnostics]\n", "[diagnostics]\nqemu_binary = \"qemu\"\n"),
	}
	for name, doc := range cases {
		t.Run(name, func(t *testing.T) {
			cfg, err := Parse([]byte(doc))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if cfg.Diagnostics.HwsimModule != "mac80211_hwsim" {
				t.Fatalf("HwsimModule = %q, want the section intact", cfg.Diagnostics.HwsimModule)
			}
		})
	}
}

// TestParseRefusesMalformedTOML checks a document that is not TOML is refused.
func TestParseRefusesMalformedTOML(t *testing.T) {
	if _, err := Parse([]byte("paths = = =")); err == nil || !strings.Contains(err.Error(), "parse config") {
		t.Fatalf("Parse = %v, want a parse error", err)
	}
}

// TestValidateRefusesNil checks a nil configuration is an error, not a panic.
func TestValidateRefusesNil(t *testing.T) {
	if err := Validate(nil); err == nil {
		t.Fatal("Validate(nil) = nil, want an error")
	}
}

// TestLoad checks Load parses the file at path and fails on a missing one.
func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(validBase), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil || cfg.Paths.ScenariosDir != "scenarios" {
		t.Fatalf("Load = %+v, %v", cfg, err)
	}
	if _, err := Load(filepath.Join(t.TempDir(), "absent.toml")); err == nil || !strings.Contains(err.Error(), "read config") {
		t.Fatalf("Load(absent) = %v, want a read error", err)
	}
}

// TestParseRefusesInvalidValues checks each validation rule refuses a value
// that breaks it, naming the key. A missing key is covered by
// TestParseRequiresEveryKey.
func TestParseRefusesInvalidValues(t *testing.T) {
	cases := []struct {
		name, from, to, key string
	}{
		{"blank scenarios dir", `scenarios_dir = "scenarios"`, `scenarios_dir = ""`, "paths.scenarios_dir"},
		{"zero event buffer", "event_buffer_size = 64", "event_buffer_size = 0", "orchestration.event_buffer_size"},
		{"negative teardown", `teardown_timeout = "60s"`, `teardown_timeout = "-1s"`, "orchestration.teardown_timeout"},
		{"zero evidence budget", `evidence_timeout = "30s"`, `evidence_timeout = "0s"`, "orchestration.evidence_timeout"},
		{"zero source lock warning", `source_lock_warn_after = "5s"`, `source_lock_warn_after = "0s"`, "orchestration.source_lock_warn_after"},
		{"blank api address", `address = "127.0.0.1:8080"`, `address = ""`, "api.address"},
		{"api address with a host name", `address = "127.0.0.1:8080"`, `address = "localhost:8080"`, "api.address"},
		{"api address without a port", `address = "127.0.0.1:8080"`, `address = "127.0.0.1"`, "api.address"},
		{"api address with an empty port", `address = "127.0.0.1:8080"`, `address = "127.0.0.1:"`, "api.address"},
		{"zero header timeout", `read_header_timeout = "5s"`, `read_header_timeout = "0s"`, "api.read_header_timeout"},
		{"wildcard cors origin", "idle_timeout = \"120s\"\n", "idle_timeout = \"120s\"\ncors_origin = \"*\"\n", "api.cors_origin"},
		{"cors origin with a path", "idle_timeout = \"120s\"\n", "idle_timeout = \"120s\"\ncors_origin = \"http://localhost:5173/\"\n", "api.cors_origin"},
		{"blank runner image", `runner_image = "heracles/node-runner:latest"`, `runner_image = ""`, "deployment.runner_image"},
		{"zero openplc step", `openplc_step = "100ms"`, `openplc_step = "0s"`, "deployment.openplc_step"},
		{"opcua key below the profiles", "opcua_key_bits = 2048", "opcua_key_bits = 1024", "deployment.opcua_key_bits"},
		{"opcua key above the profiles", "opcua_key_bits = 2048", "opcua_key_bits = 8192", "deployment.opcua_key_bits"},
		{"zero certificate validity", `opcua_certificate_validity = "87600h"`, `opcua_certificate_validity = "0s"`, "deployment.opcua_certificate_validity"},
		{"cleanup not above stop", `cleanup_timeout = "15s"`, `cleanup_timeout = "5s"`, "deployment.cleanup_timeout"},
		{"zero failure log lines", "failure_log_lines = 20", "failure_log_lines = 0", "deployment.failure_log_lines"},
		{"zero pids limit", "default_pids_limit = 512", "default_pids_limit = 0", "deployment.default_pids_limit"},
		{"dockerfile outside its context", `openplc_dockerfile = "openplc-runner/Dockerfile"`, `openplc_dockerfile = "../Dockerfile"`, "deployment.openplc_dockerfile"},
		{"absolute dockerfile", `openplc_dockerfile = "openplc-runner/Dockerfile"`, `openplc_dockerfile = "/etc/Dockerfile"`, "deployment.openplc_dockerfile"},
		{"no published port address", `published_port_address = "127.0.0.1"`, `published_port_address = ""`, "deployment.published_port_address"},
		{"relative bind allowlist entry", "bind_mount_allowlist = []", `bind_mount_allowlist = ["dev-mounts"]`, "deployment.bind_mount_allowlist"},
		{"root bind allowlist entry", "bind_mount_allowlist = []", `bind_mount_allowlist = ["/"]`, "deployment.bind_mount_allowlist"},
		{"doubled root bind allowlist entry", "bind_mount_allowlist = []", `bind_mount_allowlist = ["//"]`, "deployment.bind_mount_allowlist"},
		{"IPv6 dns blackhole", `dns_blackhole = "192.0.2.1"`, `dns_blackhole = "2001:db8::1"`, "deployment.dns_blackhole"},
		{"loopback dns blackhole", `dns_blackhole = "192.0.2.1"`, `dns_blackhole = "127.0.0.1"`, "deployment.dns_blackhole"},
		{"zero import limit", "import_max_bytes = 67108864", "import_max_bytes = 0", "management.import_max_bytes"},
		{"blank upload dir", `upload_dir = "var/uploads"`, `upload_dir = ""`, "management.upload_dir"},
		{"negative upload chunk", "upload_chunk_bytes = 4194304", "upload_chunk_bytes = -1", "management.upload_chunk_bytes"},
		{"zero upload ttl", `upload_ttl = "1h"`, `upload_ttl = "0s"`, "management.upload_ttl"},
		{"zero upload sessions", "max_upload_sessions = 8", "max_upload_sessions = 0", "management.max_upload_sessions"},
		{"blank wireless work dir", `work_dir = "var/wireless"`, `work_dir = ""`, "wireless.work_dir"},
		{"zero daemon start grace", `daemon_start_grace = "500ms"`, `daemon_start_grace = "0s"`, "wireless.daemon_start_grace"},
		{"negative daemon log tail", "daemon_log_tail_bytes = 2048", "daemon_log_tail_bytes = -1", "wireless.daemon_log_tail_bytes"},
		{"zero radio rename poll", `radio_rename_poll_interval = "50ms"`, `radio_rename_poll_interval = "0s"`, "wireless.radio_rename_poll_interval"},
		{"zero signal connections", "max_connections = 64", "max_connections = 0", "signal.max_connections"},
		{"zero signal exchange", `exchange_timeout = "5s"`, `exchange_timeout = "0s"`, "signal.exchange_timeout"},
		{"zero signal start margin", `start_margin = "200ms"`, `start_margin = "0s"`, "signal.start_margin"},
		{"zero signal start timeout", `start_timeout = "60s"`, `start_timeout = "0s"`, "signal.start_timeout"},
		{"zero can bitrate", "default_bitrate = 500000", "default_bitrate = 0", "can.default_bitrate"},
		{"can bitrate above the maximum", "default_bitrate = 500000", "default_bitrate = 1000001", "can.default_bitrate"},
		{"zero can queue", "tx_queue_frames = 64", "tx_queue_frames = 0", "can.tx_queue_frames"},
		{"zero can restart", `restart = "100ms"`, `restart = "0s"`, "can.restart"},
		{"zero netem limit", "netem_limit = 1000", "netem_limit = 0", "ethernet.netem_limit"},
		{"netem limit past 32 bits", "netem_limit = 1000", "netem_limit = 4294967296", "ethernet.netem_limit"},
		{"blank repository root", `local_repository_roots = ["repositories"]`, `local_repository_roots = [" "]`, "vcs.local_repository_roots"},
		{"zero vcs import objects", "import_max_objects = 200000", "import_max_objects = 0", "vcs.import_max_objects"},
		{"negative subtree files", "subtree_max_files = 5000", "subtree_max_files = -1", "vcs.subtree_max_files"},
		{"zero history page", "history_page_size = 50", "history_page_size = 0", "vcs.history_page_size"},
		{"blank recovery dir", "history_page_size = 50", "history_page_size = 50\nrecovery_dir = \"  \"", "vcs.recovery_dir"},
		{"zero shell buffer", "read_buffer_bytes = 4096", "read_buffer_bytes = 0", "shell.read_buffer_bytes"},
		{"zero terminal dimension", "max_terminal_dimension = 1000", "max_terminal_dimension = 0", "shell.max_terminal_dimension"},
		{"zero display buffer", "read_buffer_bytes = 65536", "read_buffer_bytes = 0", "display.read_buffer_bytes"},
		{"no wireless binaries", `wireless_binaries = ["iw", "hostapd", "wpa_supplicant"]`, "wireless_binaries = []", "diagnostics.wireless_binaries"},
		{"no kvm modules", `kvm_modules = ["kvm_intel", "kvm_amd"]`, "kvm_modules = []", "diagnostics.kvm_modules"},
		{"blank hwsim module", `hwsim_module = "mac80211_hwsim"`, `hwsim_module = ""`, "diagnostics.hwsim_module"},
		{"zero free bytes", "min_free_bytes = 21474836480", "min_free_bytes = 0", "diagnostics.min_free_bytes"},
		{"negative sample window", `sample_window = "500ms"`, `sample_window = "-1s"`, "host_usage.sample_window"},
		{"zero chunk", "chunk_bytes = 47185920", "chunk_bytes = 0", "observer.chunk_bytes"},
		{"run budget below a chunk", "chunk_bytes = 47185920", "chunk_bytes = 99999999999", "observer.max_run_bytes"},
		{"zero signal sampling", `signal_sample_interval = "100ms"`, `signal_sample_interval = "0s"`, "observer.signal_sample_interval"},
		{"zero media queue", "media_queue_records = 65536", "media_queue_records = 0", "observer.media_queue_records"},
		{"relative actor workspace", `actor_workspace = "/home/agent/workspace"`, `actor_workspace = "workspace"`, "observer.actor_workspace"},
		{"root actor workspace", `actor_workspace = "/home/agent/workspace"`, `actor_workspace = "/"`, "observer.actor_workspace"},
		{"unclean actor workspace", `actor_workspace = "/home/agent/workspace"`, `actor_workspace = "/home/../workspace"`, "observer.actor_workspace"},
		{"sub-millisecond backoff step", `["600ms", "1500ms"]`, `["600ms", "0s"]`, "ui.scenario_list_retry_backoff[1]"},
		{"zero unreachable_after", `unreachable_after = "60s"`, `unreachable_after = "0s"`, "editing.unreachable_after"},
		{"unreachable_after not above the heartbeat", `unreachable_after = "60s"`, `unreachable_after = "15s"`, "editing.unreachable_after"},
		{"unknown log level", `level = "info"`, `level = "verbose"`, "logging.level"},
		{"unknown log format", `format = "text"`, `format = "xml"`, "logging.format"},
		{"negative snapshot interval", `io_snapshot_interval = "1000ms"`, `io_snapshot_interval = "-1ms"`, "logging.io_snapshot_interval"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requireRefused(t, mutated(t, tc.from, tc.to), tc.key)
		})
	}
}

// TestParseRefusesSubMillisecondUITimings checks every [ui] timing is at
// least 1ms, the resolution the web client receives it in.
func TestParseRefusesSubMillisecondUITimings(t *testing.T) {
	cfg, err := Parse([]byte(validBase))
	if err != nil {
		t.Fatal(err)
	}
	ui := reflect.ValueOf(cfg.UI)
	for i := range ui.NumField() {
		if _, ok := ui.Field(i).Interface().(time.Duration); !ok {
			continue
		}
		key := ui.Type().Field(i).Tag.Get("toml")
		line := regexp.MustCompile(`(?m)^` + key + ` = .*$`).FindString(validBase)
		for name, to := range map[string]string{"zero": "0s", "negative": "-1s", "sub-ms": "500us"} {
			t.Run(key+" "+name, func(t *testing.T) {
				requireRefused(t, mutated(t, line, key+` = "`+to+`"`), "ui."+key)
			})
		}
	}
}

// TestParseAcceptsOptionalValues checks the values a key may take to mean
// "none" or a narrower choice parse as written.
func TestParseAcceptsOptionalValues(t *testing.T) {
	cases := []struct {
		name, from, to string
		check          func(*AppConfig) bool
	}{
		{"no scenario-list retries", `["600ms", "1500ms"]`, "[]", func(c *AppConfig) bool { return len(c.UI.ScenarioListRetryBackoff) == 0 }},
		{"no repository roots", `local_repository_roots = ["repositories"]`, "local_repository_roots = []", func(c *AppConfig) bool { return len(c.VCS.LocalRepositoryRoots) == 0 }},
		{"a recovery dir", "history_page_size = 50", "history_page_size = 50\nrecovery_dir = \"/data/recovery\"", func(c *AppConfig) bool { return c.VCS.RecoveryDir == "/data/recovery" }},
		{"an exact cors origin", "idle_timeout = \"120s\"\n", "idle_timeout = \"120s\"\ncors_origin = \"http://localhost:5173\"\n", func(c *AppConfig) bool { return c.API.CORSOrigin == "http://localhost:5173" }},
		{"the context's own dockerfile", `openplc_dockerfile = "openplc-runner/Dockerfile"`, `openplc_dockerfile = ""`, func(c *AppConfig) bool { return c.Deployment.OpenPLCDockerfile == "" }},
		{"an absolute bind allowlist entry", "bind_mount_allowlist = []", `bind_mount_allowlist = ["/srv/heracles"]`, func(c *AppConfig) bool {
			return reflect.DeepEqual(c.Deployment.BindMountAllowlist, []string{"/srv/heracles"})
		}},
		{"no actor workspace", `actor_workspace = "/home/agent/workspace"`, `actor_workspace = ""`, func(c *AppConfig) bool { return c.Observer.ActorWorkspace == "" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Parse([]byte(mutated(t, tc.from, tc.to)))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if !tc.check(cfg) {
				t.Fatalf("parsed config does not hold %s", tc.to)
			}
		})
	}
}

// TestParseHardwareInventory checks the declared ports and devices reach the
// typed config under their logical names, and no section means none.
func TestParseHardwareInventory(t *testing.T) {
	cfg, err := Parse([]byte(validBase + `
[hardware]
image = "alpine:3.20"
idle_cmd = ["sleep", "infinity"]
handshake_timeout = "5000ms"
[hardware.ports]
uplink-a = "enp3s0"
lab-radio = "phy1"
[hardware.devices]
mcu-a = "/dev/ttyACM0"
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := Hardware{
		Image:            "alpine:3.20",
		IdleCmd:          []string{"sleep", "infinity"},
		Ports:            map[string]string{"uplink-a": "enp3s0", "lab-radio": "phy1"},
		Devices:          map[string]string{"mcu-a": "/dev/ttyACM0"},
		HandshakeTimeout: 5 * time.Second,
	}
	if !reflect.DeepEqual(cfg.Hardware, want) {
		t.Fatalf("Hardware = %+v, want %+v", cfg.Hardware, want)
	}
	empty, err := Parse([]byte(validBase))
	if err != nil || len(empty.Hardware.Ports) != 0 || len(empty.Hardware.Devices) != 0 {
		t.Fatalf("Hardware without a section = %+v, %v; want an empty inventory", empty.Hardware, err)
	}
}

// TestParseHardwareInvalid checks every malformed inventory is refused,
// naming the key.
func TestParseHardwareInvalid(t *testing.T) {
	const envelope = "[hardware]\nimage = \"alpine:3.20\"\nidle_cmd = [\"sleep\"]\n"
	cases := []struct {
		name, extra, key string
	}{
		{"port with no host resource", envelope + "[hardware.ports]\nuplink-a = \"\"\n", "hardware.ports"},
		{"port with a blank logical name", envelope + "[hardware.ports]\n\"\" = \"enp3s0\"\n", "hardware.ports"},
		{"port name that is only whitespace", envelope + "[hardware.ports]\n\"  \" = \"enp3s0\"\n", "hardware.ports"},
		{"ports with no envelope image", "[hardware.ports]\nuplink-a = \"enp3s0\"\n", "hardware.image"},
		{"ports with no idle command", "[hardware]\nimage = \"alpine:3.20\"\n[hardware.ports]\nuplink-a = \"enp3s0\"\n", "hardware.idle_cmd"},
		{"idle command with a blank entry", "[hardware]\nimage = \"alpine:3.20\"\nidle_cmd = [\"sleep\", \"\"]\n[hardware.ports]\nuplink-a = \"enp3s0\"\n", "hardware.idle_cmd"},
		{"devices with no handshake timeout", "[hardware.devices]\nmcu-a = \"/dev/ttyACM0\"\n", "hardware.handshake_timeout"},
		{"device with no host resource", "[hardware]\nhandshake_timeout = \"5s\"\n[hardware.devices]\nmcu-a = \"\"\n", "hardware.devices"},
		{"device with a blank logical name", "[hardware]\nhandshake_timeout = \"5s\"\n[hardware.devices]\n\"\" = \"/dev/ttyACM0\"\n", "hardware.devices"},
		{"relative device path", "[hardware]\nhandshake_timeout = \"5s\"\n[hardware.devices]\nmcu-a = \"dev/ttyACM0\"\n", "hardware.devices"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requireRefused(t, validBase+tc.extra, tc.key)
		})
	}
}

// TestParseHardwareErrorIsDeterministic checks an inventory with several bad
// entries always names the first in sorted order.
func TestParseHardwareErrorIsDeterministic(t *testing.T) {
	doc := []byte(validBase + "[hardware]\nimage = \"alpine:3.20\"\nidle_cmd = [\"sleep\"]\n[hardware.ports]\nport-c = \"\"\nport-a = \"\"\nport-b = \"\"\n")
	for range 20 {
		if _, err := Parse(doc); err == nil || !strings.Contains(err.Error(), `"port-a"`) {
			t.Fatalf("Parse error = %v, want it to name port-a", err)
		}
	}
}

// TestParseVCS checks the [vcs] section decodes into its typed limits.
func TestParseVCS(t *testing.T) {
	cfg, err := Parse([]byte(validBase))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := VCS{
		LocalRepositoryRoots:  []string{"repositories"},
		ImportMaxBytes:        268435456,
		ImportMaxObjects:      200000,
		SubtreeMaxFiles:       5000,
		SubtreeMaxFileBytes:   67108864,
		SubtreeMaxBytes:       268435456,
		SubtreeMaxPathBytes:   1024,
		BranchNameMaxBytes:    200,
		DiffMaxBytes:          262144,
		DiffMaxFileBytes:      1048576,
		OperationTimeout:      120 * time.Second,
		PreparationTTL:        15 * time.Minute,
		PreparationMax:        8,
		CommitMessageMaxBytes: 65536,
		HistoryPageSize:       50,
	}
	if !reflect.DeepEqual(cfg.VCS, want) {
		t.Fatalf("VCS = %+v, want %+v", cfg.VCS, want)
	}
}

// validModelProxy is an enabled [observer.model_proxy] section.
const validModelProxy = `
[observer.model_proxy]
enabled = true
listen = "0.0.0.0:8090"
read_header_timeout = "5s"
read_timeout = "30s"
idle_timeout = "120s"
allowed_paths = ["/chat/completions"]
failover_errors = 3
max_request_bytes = 1024
watch_buffer_events = 16
`

// TestParseModelProxy checks an enabled proxy decodes, and a disabled one
// needs no other key.
func TestParseModelProxy(t *testing.T) {
	cfg, err := Parse([]byte(validBase + validModelProxy))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := ModelProxy{Enabled: true, Listen: "0.0.0.0:8090", ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, AllowedPaths: []string{"/chat/completions"}, FailoverErrors: 3, MaxRequestBytes: 1024, WatchBufferEvents: 16}
	if !reflect.DeepEqual(cfg.Observer.ModelProxy, want) {
		t.Fatalf("Observer.ModelProxy = %+v, want %+v", cfg.Observer.ModelProxy, want)
	}
	if _, err := Parse([]byte(validBase + "\n[observer.model_proxy]\nenabled = false\nlisten = \"\"\n")); err != nil {
		t.Fatalf("Parse with a disabled proxy: %v", err)
	}
}

// TestParseModelProxyInvalid checks every rule of an enabled proxy.
func TestParseModelProxyInvalid(t *testing.T) {
	cases := []struct {
		name, from, to, key string
	}{
		{"blank listen", `listen = "0.0.0.0:8090"`, `listen = ""`, "observer.model_proxy.listen"},
		{"listen on a specific address", `listen = "0.0.0.0:8090"`, `listen = "127.0.0.1:8090"`, "observer.model_proxy.listen"},
		{"zero header timeout", `read_header_timeout = "5s"`, `read_header_timeout = "0s"`, "observer.model_proxy.read_header_timeout"},
		{"zero read timeout", `read_timeout = "30s"`, `read_timeout = "0s"`, "observer.model_proxy.read_timeout"},
		{"zero idle timeout", `idle_timeout = "120s"`, `idle_timeout = "0s"`, "observer.model_proxy.idle_timeout"},
		{"zero failover errors", "failover_errors = 3", "failover_errors = 0", "observer.model_proxy.failover_errors"},
		{"zero request bytes", "max_request_bytes = 1024", "max_request_bytes = 0", "observer.model_proxy.max_request_bytes"},
		{"zero watch buffer", "watch_buffer_events = 16", "watch_buffer_events = 0", "observer.model_proxy.watch_buffer_events"},
		{"no allowed paths", `allowed_paths = ["/chat/completions"]`, "allowed_paths = []", "observer.model_proxy.allowed_paths"},
		{"relative allowed path", `allowed_paths = ["/chat/completions"]`, `allowed_paths = ["chat/completions"]`, "observer.model_proxy.allowed_paths"},
		{"unclean allowed path", `allowed_paths = ["/chat/completions"]`, `allowed_paths = ["/chat/../models"]`, "observer.model_proxy.allowed_paths"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requireRefused(t, validBase+strings.Replace(validModelProxy, tc.from, tc.to, 1), tc.key)
		})
	}
}

// TestModelProxyPort checks Port returns the port of every wildcard
// spelling and refuses any other listen address.
func TestModelProxyPort(t *testing.T) {
	cases := []struct {
		listen string
		port   int
	}{
		{"0.0.0.0:8090", 8090},
		{"[::]:8090", 8090},
		{":8090", 8090},
		{"0.0.0.0", 0},
		{"127.0.0.1:8090", 0},
		{"localhost:8090", 0},
		{"0.0.0.0:http", 0},
		{"0.0.0.0:0", 0},
		{"0.0.0.0:65536", 0},
	}
	for _, tc := range cases {
		t.Run(tc.listen, func(t *testing.T) {
			port, err := ModelProxy{Listen: tc.listen}.Port()
			if port != tc.port || (err == nil) != (tc.port != 0) {
				t.Fatalf("Port() = %d, %v; want %d", port, err, tc.port)
			}
		})
	}
}

// TestAPIAddressAcceptsIPLiterals checks api.address takes an IPv4 or IPv6
// literal, or an empty host for every interface.
func TestAPIAddressAcceptsIPLiterals(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8080", "[::1]:8080", "0.0.0.0:9090", ":8080", "192.0.2.10:80"} {
		a := API{Address: addr, ReadHeaderTimeout: time.Second, ShutdownTimeout: time.Second, IdleTimeout: time.Second}
		if err := a.validate(); err != nil {
			t.Errorf("validate(%q) = %v, want nil", addr, err)
		}
	}
}

// TestParseBuildArgs checks each image's build arguments reach its own map,
// and no table means none.
func TestParseBuildArgs(t *testing.T) {
	cfg, err := Parse([]byte(validBase + `
[deployment.build_args.frr]
FRR_VERSION = "frr-10.7.1"
[deployment.build_args.openplc]
OPENPLC_EDITOR_VERSION = "4.3.2"
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := BuildArgs{FRR: map[string]string{"FRR_VERSION": "frr-10.7.1"}, OpenPLC: map[string]string{"OPENPLC_EDITOR_VERSION": "4.3.2"}}
	if !reflect.DeepEqual(cfg.Deployment.BuildArgs, want) {
		t.Fatalf("BuildArgs = %+v, want %+v", cfg.Deployment.BuildArgs, want)
	}
	empty, err := Parse([]byte(validBase))
	if err != nil || !reflect.DeepEqual(empty.Deployment.BuildArgs, BuildArgs{}) {
		t.Fatalf("BuildArgs without a table = %+v, %v; want none", empty.Deployment.BuildArgs, err)
	}
}

// TestParseBuildArgsInvalid checks a build argument with a name the
// Dockerfiles cannot declare, or a value that is empty or spans lines, is
// refused naming its key.
func TestParseBuildArgsInvalid(t *testing.T) {
	cases := []struct {
		name, table, line, key string
	}{
		{"lower-case name", "frr", `frr_version = "x"`, "deployment.build_args.frr.frr_version"},
		{"name starting with a digit", "runner", `1ARG = "x"`, "deployment.build_args.runner.1ARG"},
		{"name with a dash", "qemu", `"QEMU-VERSION" = "x"`, "deployment.build_args.qemu.QEMU-VERSION"},
		{"empty value", "openplc", `UV_IMAGE = ""`, "deployment.build_args.openplc.UV_IMAGE"},
		{"value with a newline", "frr", `FRR_VERSION = "frr-10\nRUN x"`, "deployment.build_args.frr.FRR_VERSION"},
		{"value with a carriage return", "frr", `FRR_VERSION = "frr-10\r"`, "deployment.build_args.frr.FRR_VERSION"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requireRefused(t, validBase+"\n[deployment.build_args."+tc.table+"]\n"+tc.line+"\n", tc.key)
		})
	}
}
