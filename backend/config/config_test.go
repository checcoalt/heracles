package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// parse decodes data over the shipped hardware, github and model proxy
// settings, which validBase leaves out, with GitHub off.
func parse(data []byte) (*AppConfig, error) {
	shipped, cfg := &AppConfig{}, &AppConfig{}
	if err := load(filepath.Join("..", "..", "config.toml"), shipped); err != nil {
		return nil, err
	}
	cfg.Hardware, cfg.GitHub, cfg.Observer.ModelProxy = shipped.Hardware, shipped.GitHub, shipped.Observer.ModelProxy
	cfg.GitHub.Enabled = false
	return cfg, decode(data, cfg)
}

// validBase is a valid configuration without the hardware, github and
// model proxy sections; the tests below perturb one line of it at a time.
const validBase = `
[paths]
scenarios_dir = "scenarios"
node_types_dir = "nodes"
custom_node_types_dir = "custom-nodes"
protocol_types_dir = "protocols"
vm_dir = "vm"
tutorials_dir = "tutorials"
[orchestration]
teardown_timeout = "60s"
evidence_timeout = "30s"
source_lock_warn_after = "5s"
[api]
address = "127.0.0.1:8080"
read_header_timeout = "5s"
shutdown_timeout = "10s"
idle_timeout = "120s"
node_socket_timeout = "30s"
[deployment]
openplc_step = "100ms"
openplc_compile_timeout = "120s"
openplc_project_max_bytes = 67108864
opcua_key_bits = 2048
opcua_certificate_validity = "87600h"
stop_timeout = "5s"
cleanup_timeout = "15s"
readiness_timeout = "180s"
readiness_interval = "2s"
vm_monitor_timeout = "30s"
vm_snapshot_timeout = "10m"
network_attach_timeout = "15s"
network_attach_interval = "200ms"
failure_log_lines = 20
default_pids_limit = 512
bind_mount_allowlist = []
dns_blackhole = "192.0.2.1"
published_port_address = "127.0.0.1"
[deployment.images.runner]
image = "heracles/node-runner:latest"
context = "runners/node-runner"
[deployment.images.qemu]
image = "heracles/qemu-runner:latest"
context = "runners/qemu-runner"
[deployment.images.frr]
image = "heracles/frr:latest"
context = "runners/frr"
[deployment.images.openplc]
image = "heracles/openplc-runner:latest"
context = "runners"
dockerfile = "openplc-runner/Dockerfile"
[management]
import_max_bytes = 67108864
download_chunk_bytes = 65536
max_file_bytes = 1048576
node_code_max_bytes = 67108864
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
diff_timeout = "2s"
operation_timeout = "120s"
preparation_ttl = "15m"
commit_message_max_bytes = 65536
history_page_size = 50
[diagnostics]
hwsim_module = "mac80211_hwsim"
min_free_bytes = 21474836480
check_timeout = "15s"
[host_usage]
sample_window = "500ms"
[observer]
chunk_bytes = 47185920
min_free_bytes = 2147483648
space_check_interval = "1s"
signal_sample_interval = "100ms"
actor_workspace = "/home/agent/workspace"
media_queue_records = 65536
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
	if _, err := parse([]byte(doc)); err == nil || !strings.Contains(err.Error(), key) {
		t.Fatalf("Parse error = %v, want one naming %s", err, key)
	}
}

// TestParseDecodesEveryValueKind checks each Go type a key maps to decodes
// from its TOML form.
func TestParseDecodesEveryValueKind(t *testing.T) {
	cfg, err := parse([]byte(validBase))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cases := []struct {
		name      string
		got, want any
	}{
		{"string", cfg.Paths.ScenariosDir, "scenarios"},
		{"int", cfg.Management.DownloadChunkBytes, 65536},
		{"int64", cfg.Management.VMImageMaxBytes, int64(4294967296)},
		{"duration", cfg.API.ReadHeaderTimeout, 5 * time.Second},
		{"bool left out", cfg.Logging.Color, false},
		{"string list", cfg.VCS.LocalRepositoryRoots, []string{"repositories"}},
		{"empty list", cfg.Deployment.BindMountAllowlist, []string{}},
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

// TestUnknownKeysAreRefused checks a key or a table the backend does not model
// is refused by its full name, every one of them at once, and that a key about
// an image, wherever it is under [deployment], says where an image is set.
func TestUnknownKeysAreRefused(t *testing.T) {
	const images = "[deployment.images.<image>]"
	cases := map[string]struct {
		doc  string
		want []string
		hint bool
	}{
		"foreign table":       {validBase + "[foreign_tool]\nsetting = 80.0\n", []string{"foreign_tool.setting"}, false},
		"foreign key":         {mutated(t, "[diagnostics]\n", "[diagnostics]\nqemu_binary = \"qemu\"\n"), []string{"diagnostics.qemu_binary"}, false},
		"deployment typo":     {mutated(t, "[deployment]\n", "[deployment]\nstop_timout = \"5s\"\n"), []string{"deployment.stop_timout"}, false},
		"image beside others": {mutated(t, "[deployment]\n", "[deployment]\nfrr_image = \"x\"\nfrr_context = \"y\"\n"), []string{"deployment.frr_image", "deployment.frr_context"}, true},
		"build arguments":     {validBase + "[deployment.build_args.frr]\nFRR_VERSION = \"x\"\n", []string{"deployment.build_args.frr.FRR_VERSION"}, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parse([]byte(tc.doc))
			if err == nil {
				t.Fatal("parse = nil error, want the unknown keys refused")
			}
			for _, key := range tc.want {
				if !strings.Contains(err.Error(), key) {
					t.Errorf("parse = %v, want it to name %s", err, key)
				}
			}
			if strings.Contains(err.Error(), images) != tc.hint {
				t.Errorf("parse = %v, naming %s want %v", err, images, tc.hint)
			}
		})
	}
}

// TestParseRefusesMalformedTOML checks a document that is not TOML is refused.
func TestParseRefusesMalformedTOML(t *testing.T) {
	if _, err := parse([]byte("paths = = =")); err == nil || !strings.Contains(err.Error(), "parse config") {
		t.Fatalf("Parse = %v, want a parse error", err)
	}
}

// TestLoad checks load reads the file over the given values, and names the
// file it cannot read or refuses.
func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := load(path, &AppConfig{}); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("load(missing) = %v, want an error naming the file", err)
	}
	if err := os.WriteFile(path, []byte("[logging]\nlevel = \"debug\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := canonicalConfig(t)
	if err := load(path, cfg); err != nil || cfg.Logging.Level != "debug" || cfg.Logging.Format != "text" {
		t.Fatalf("load = %v, logging %+v; want the level of the file, the format as given", err, cfg.Logging)
	}
	if err := load(path, &AppConfig{}); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("load(incomplete) = %v, want a refusal naming the file", err)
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
		{"custom types in the catalog", `custom_node_types_dir = "custom-nodes"`, `custom_node_types_dir = "nodes/../nodes/custom"`, "paths.custom_node_types_dir"},
		{"custom types being the catalog", `custom_node_types_dir = "custom-nodes"`, `custom_node_types_dir = "nodes"`, "paths.custom_node_types_dir"},
		{"negative teardown", `teardown_timeout = "60s"`, `teardown_timeout = "-1s"`, "orchestration.teardown_timeout"},
		{"zero evidence budget", `evidence_timeout = "30s"`, `evidence_timeout = "0s"`, "orchestration.evidence_timeout"},
		{"zero source lock warning", `source_lock_warn_after = "5s"`, `source_lock_warn_after = "0s"`, "orchestration.source_lock_warn_after"},
		{"blank api address", `address = "127.0.0.1:8080"`, `address = ""`, "api.address"},
		{"api address with a host name", `address = "127.0.0.1:8080"`, `address = "localhost:8080"`, "api.address"},
		{"api address without a port", `address = "127.0.0.1:8080"`, `address = "127.0.0.1"`, "api.address"},
		{"api address with an empty port", `address = "127.0.0.1:8080"`, `address = "127.0.0.1:"`, "api.address"},
		{"zero header timeout", `read_header_timeout = "5s"`, `read_header_timeout = "0s"`, "api.read_header_timeout"},
		{"spaces as a scenarios dir", `scenarios_dir = "scenarios"`, `scenarios_dir = "   "`, "paths.scenarios_dir"},
		{"blank runner image", `image = "heracles/node-runner:latest"`, `image = ""`, "deployment.images.runner.image"},
		{"blank frr context", `context = "runners/frr"`, `context = " "`, "deployment.images.frr.context"},
		{"zero openplc step", `openplc_step = "100ms"`, `openplc_step = "0s"`, "deployment.openplc_step"},
		{"opcua key below the profiles", "opcua_key_bits = 2048", "opcua_key_bits = 1024", "deployment.opcua_key_bits"},
		{"opcua key above the profiles", "opcua_key_bits = 2048", "opcua_key_bits = 8192", "deployment.opcua_key_bits"},
		{"zero certificate validity", `opcua_certificate_validity = "87600h"`, `opcua_certificate_validity = "0s"`, "deployment.opcua_certificate_validity"},
		{"cleanup not above stop", `cleanup_timeout = "15s"`, `cleanup_timeout = "5s"`, "deployment.cleanup_timeout"},
		{"zero failure log lines", "failure_log_lines = 20", "failure_log_lines = 0", "deployment.failure_log_lines"},
		{"zero pids limit", "default_pids_limit = 512", "default_pids_limit = 0", "deployment.default_pids_limit"},
		{"dockerfile outside its context", `dockerfile = "openplc-runner/Dockerfile"`, `dockerfile = "../Dockerfile"`, "deployment.images.openplc.dockerfile"},
		{"absolute dockerfile", `dockerfile = "openplc-runner/Dockerfile"`, `dockerfile = "/etc/Dockerfile"`, "deployment.images.openplc.dockerfile"},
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
		{"signal exchange under a millisecond", `exchange_timeout = "5s"`, `exchange_timeout = "500us"`, "signal.exchange_timeout"},
		{"openplc step under a millisecond", `openplc_step = "100ms"`, `openplc_step = "500us"`, "deployment.openplc_step"},
		{"openplc step with a fraction", `openplc_step = "100ms"`, `openplc_step = "2.5ms"`, "deployment.openplc_step"},
		{"zero signal start margin", `start_margin = "200ms"`, `start_margin = "0s"`, "signal.start_margin"},
		{"zero signal start timeout", `start_timeout = "60s"`, `start_timeout = "0s"`, "signal.start_timeout"},
		{"zero can bitrate", "default_bitrate = 500000", "default_bitrate = 0", "can.default_bitrate"},
		{"can bitrate above the maximum", "default_bitrate = 500000", "default_bitrate = 1000001", "can.default_bitrate"},
		{"zero can queue", "tx_queue_frames = 64", "tx_queue_frames = 0", "can.tx_queue_frames"},
		{"zero can restart", `restart = "100ms"`, `restart = "0s"`, "can.restart"},
		{"zero netem limit", "netem_limit = 1000", "netem_limit = 0", "ethernet.netem_limit"},
		{"netem limit past 32 bits", "netem_limit = 1000", "netem_limit = 4294967296", "ethernet.netem_limit"},
		{"author name with a line break", `author_name = ""`, `author_name = "A\nB"`, "vcs.author_name"},
		{"author email in brackets", `author_email = ""`, `author_email = "<a@x>"`, "vcs.author_email"},
		{"no time for a diff", `diff_timeout = "2s"`, `diff_timeout = "0s"`, "vcs.diff_timeout"},
		{"blank repository root", `local_repository_roots = ["repositories"]`, `local_repository_roots = [" "]`, "vcs.local_repository_roots"},
		{"zero vcs import objects", "import_max_objects = 200000", "import_max_objects = 0", "vcs.import_max_objects"},
		{"negative subtree files", "subtree_max_files = 5000", "subtree_max_files = -1", "vcs.subtree_max_files"},
		{"zero history page", "history_page_size = 50", "history_page_size = 0", "vcs.history_page_size"},
		{"zero node socket timeout", `node_socket_timeout = "30s"`, `node_socket_timeout = "0s"`, "api.node_socket_timeout"},
		{"zero vm monitor timeout", `vm_monitor_timeout = "30s"`, `vm_monitor_timeout = "0s"`, "deployment.vm_monitor_timeout"},
		{"vm snapshot timeout within the monitor's", `vm_snapshot_timeout = "10m"`, `vm_snapshot_timeout = "30s"`, "deployment.vm_snapshot_timeout"},
		{"blank hwsim module", `hwsim_module = "mac80211_hwsim"`, `hwsim_module = ""`, "diagnostics.hwsim_module"},
		{"zero free bytes", "min_free_bytes = 21474836480", "min_free_bytes = 0", "diagnostics.min_free_bytes"},
		{"zero check timeout", `check_timeout = "15s"`, `check_timeout = "0s"`, "diagnostics.check_timeout"},
		{"negative sample window", `sample_window = "500ms"`, `sample_window = "-1s"`, "host_usage.sample_window"},
		{"zero chunk", "chunk_bytes = 47185920", "chunk_bytes = 0", "observer.chunk_bytes"},
		{"zero reserve", "min_free_bytes = 2147483648\nspace", "min_free_bytes = 0\nspace", "observer.min_free_bytes"},
		{"zero space check", `space_check_interval = "1s"`, `space_check_interval = "0s"`, "observer.space_check_interval"},
		{"zero signal sampling", `signal_sample_interval = "100ms"`, `signal_sample_interval = "0s"`, "observer.signal_sample_interval"},
		{"zero media queue", "media_queue_records = 65536", "media_queue_records = 0", "observer.media_queue_records"},
		{"relative actor workspace", `actor_workspace = "/home/agent/workspace"`, `actor_workspace = "workspace"`, "observer.actor_workspace"},
		{"root actor workspace", `actor_workspace = "/home/agent/workspace"`, `actor_workspace = "/"`, "observer.actor_workspace"},
		{"unclean actor workspace", `actor_workspace = "/home/agent/workspace"`, `actor_workspace = "/home/../workspace"`, "observer.actor_workspace"},
		{"named port", `address = "127.0.0.1:8080"`, `address = "127.0.0.1:http"`, "api.address"},
		{"port out of range", `address = "127.0.0.1:8080"`, `address = "127.0.0.1:80800"`, "api.address"},
		{"unknown log level", `level = "info"`, `level = "verbose"`, "logging.level"},
		{"unknown log format", `format = "text"`, `format = "xml"`, "logging.format"},
		{"snapshot interval under a millisecond", `io_snapshot_interval = "1000ms"`, `io_snapshot_interval = "500us"`, "logging.io_snapshot_interval"},
		{"negative snapshot interval", `io_snapshot_interval = "1000ms"`, `io_snapshot_interval = "-1ms"`, "logging.io_snapshot_interval"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requireRefused(t, mutated(t, tc.from, tc.to), tc.key)
		})
	}
}

// TestParseAcceptsOptionalValues checks the values a key may take to mean
// "none" or a narrower choice parse as written.
func TestParseAcceptsOptionalValues(t *testing.T) {
	cases := []struct {
		name, from, to string
		check          func(*AppConfig) bool
	}{
		{"no repository roots", `local_repository_roots = ["repositories"]`, "local_repository_roots = []", func(c *AppConfig) bool { return len(c.VCS.LocalRepositoryRoots) == 0 }},
		{"the context's own dockerfile", `dockerfile = "openplc-runner/Dockerfile"`, `dockerfile = ""`, func(c *AppConfig) bool { return c.Deployment.Images.OpenPLC.Dockerfile == "" }},
		{"an absolute bind allowlist entry", "bind_mount_allowlist = []", `bind_mount_allowlist = ["/srv/heracles"]`, func(c *AppConfig) bool {
			return reflect.DeepEqual(c.Deployment.BindMountAllowlist, []string{"/srv/heracles"})
		}},
		{"no actor workspace", `actor_workspace = "/home/agent/workspace"`, `actor_workspace = ""`, func(c *AppConfig) bool { return c.Observer.ActorWorkspace == "" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := parse([]byte(mutated(t, tc.from, tc.to)))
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
	cfg, err := parse([]byte(validBase + `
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
	empty, err := parse([]byte(validBase))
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
		{"no envelope image", "[hardware]\nimage = \"\"\n", "hardware.image"},
		{"no idle command", "[hardware]\nidle_cmd = []\n", "hardware.idle_cmd"},
		{"idle command with a blank entry", "[hardware]\nimage = \"alpine:3.20\"\nidle_cmd = [\"sleep\", \"\"]\n[hardware.ports]\nuplink-a = \"enp3s0\"\n", "hardware.idle_cmd"},
		{"no handshake timeout", "[hardware]\nhandshake_timeout = \"0s\"\n", "hardware.handshake_timeout"},
		{"handshake timeout under a millisecond", "[hardware]\nhandshake_timeout = \"500us\"\n", "hardware.handshake_timeout"},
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
		if _, err := parse(doc); err == nil || !strings.Contains(err.Error(), `"port-a"`) {
			t.Fatalf("Parse error = %v, want it to name port-a", err)
		}
	}
}

// TestParseVCS checks the [vcs] section decodes into its typed limits.
func TestParseVCS(t *testing.T) {
	cfg, err := parse([]byte(validBase))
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
		DiffTimeout:           2 * time.Second,
		OperationTimeout:      120 * time.Second,
		PreparationTTL:        15 * time.Minute,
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
`

// TestParseModelProxy checks an enabled proxy decodes, and a disabled one
// is held to the same rules.
func TestParseModelProxy(t *testing.T) {
	cfg, err := parse([]byte(validBase + validModelProxy))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := ModelProxy{Enabled: true, Listen: "0.0.0.0:8090", ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, AllowedPaths: []string{"/chat/completions"}, FailoverErrors: 3, MaxRequestBytes: 1024}
	if !reflect.DeepEqual(cfg.Observer.ModelProxy, want) {
		t.Fatalf("Observer.ModelProxy = %+v, want %+v", cfg.Observer.ModelProxy, want)
	}
	requireRefused(t, validBase+"\n[observer.model_proxy]\nenabled = false\nlisten = \"\"\n", "observer.model_proxy.listen")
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
		a := API{Address: addr, ReadHeaderTimeout: time.Second, ShutdownTimeout: time.Second, IdleTimeout: time.Second, NodeSocketTimeout: time.Second}
		if err := a.validate(); err != nil {
			t.Errorf("validate(%q) = %v, want nil", addr, err)
		}
	}
}

// TestParseBuildArgs checks an image's build arguments reach its own map, and
// no table means none.
func TestParseBuildArgs(t *testing.T) {
	cfg, err := parse([]byte(validBase + "\n[deployment.images.frr.build_args]\nFRR_VERSION = \"frr-10.7.1\"\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	images := cfg.Deployment.Images
	if want := map[string]string{"FRR_VERSION": "frr-10.7.1"}; !reflect.DeepEqual(images.FRR.BuildArgs, want) || images.OpenPLC.BuildArgs != nil {
		t.Fatalf("build arguments = %v and %v, want only frr's %v", images.FRR.BuildArgs, images.OpenPLC.BuildArgs, want)
	}
}

// TestParseBuildArgsInvalid checks a build argument with a name the
// Dockerfiles cannot declare, or a value that is empty or spans lines, is
// refused naming its key.
func TestParseBuildArgsInvalid(t *testing.T) {
	cases := []struct {
		name, table, line, key string
	}{
		{"lower-case name", "frr", `frr_version = "x"`, "deployment.images.frr.build_args.frr_version"},
		{"name starting with a digit", "runner", `1ARG = "x"`, "deployment.images.runner.build_args.1ARG"},
		{"name with a dash", "qemu", `"QEMU-VERSION" = "x"`, "deployment.images.qemu.build_args.QEMU-VERSION"},
		{"empty value", "openplc", `UV_IMAGE = ""`, "deployment.images.openplc.build_args.UV_IMAGE"},
		{"value with a newline", "frr", `FRR_VERSION = "frr-10\nRUN x"`, "deployment.images.frr.build_args.FRR_VERSION"},
		{"value with a carriage return", "frr", `FRR_VERSION = "frr-10\r"`, "deployment.images.frr.build_args.FRR_VERSION"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requireRefused(t, validBase+"\n[deployment.images."+tc.table+".build_args]\n"+tc.line+"\n", tc.key)
		})
	}
}
