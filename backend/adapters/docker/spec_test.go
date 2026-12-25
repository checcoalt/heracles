package docker

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
)

// TestContainerSpecValidateValid checks well-formed specs pass, including the
// minimal case (name + image only) and one carrying command, env, and binds.
func TestContainerSpecValidateValid(t *testing.T) {
	cases := map[string]ContainerSpec{
		"minimal": {Name: "plc1", Image: "python:3.12-slim"},
		"full": {
			Name:  "sim.a-1",
			Image: "ghcr.io/heracles/sim:latest",
			Cmd:   []string{"python", "/app/sim.py"},
			Env:   []string{"RATE=10"},
			Binds: []string{"/srv/scenario/var/bus:/bus"},
			Files: []ContainerFile{{Path: "/home/agent/notebook.md", Content: []byte("# notes\n"), Mode: 0o644}},
		},
		"vm": {
			Name:    "workstation",
			Image:   "heracles/qemu-runner:latest",
			Devices: []string{"/dev/kvm:/dev/kvm", "/dev/ttyACM0:/dev/heracles-hil"},
			CapAdd:  []string{"NET_ADMIN"},
		},
		"hil device group": {
			Name:     "tank",
			Image:    "heracles/node-runner:latest",
			Devices:  []string{"/dev/ttyUSB0:/dev/heracles-hil"},
			GroupAdd: []string{"984"},
		},
		"host access": {
			Name:           "custom1",
			Image:          "heracles/built:abc123",
			PublishedPorts: []string{"8888:8888", "9000:9000/udp"},
			PublishAddress: netip.MustParseAddr("127.0.0.1"),
		},
		"security hardened": {
			Name:           "hardened1",
			Image:          "heracles/built:abc123",
			User:           "1000:1000",
			ReadonlyRootfs: true,
			SecurityOpt:    []string{"no-new-privileges:true"},
			PidsLimit:      256,
			CapDrop:        []string{"ALL"},
			UsernsMode:     "host",
		},
		"security named user": {
			Name:  "hardened2",
			Image: "img",
			User:  "app",
		},
	}
	for name, spec := range cases {
		t.Run(name, func(t *testing.T) {
			if err := spec.Validate(); err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
		})
	}
}

// TestContainerSpecValidateRejects checks each malformed field is rejected
// with an error naming the container.
func TestContainerSpecValidateRejects(t *testing.T) {
	loopback := netip.MustParseAddr("127.0.0.1")
	cases := map[string]ContainerSpec{
		"empty name":                 {Name: "", Image: "img"},
		"name bad start":             {Name: "-plc", Image: "img"},
		"name bad char":              {Name: "pl c", Image: "img"},
		"hostname bad char":          {Name: "plc", Image: "img", Hostname: "pl c"},
		"missing image":              {Name: "plc", Image: ""},
		"bind no colon":              {Name: "plc", Image: "img", Binds: []string{"/host/bus"}},
		"bind empty host":            {Name: "plc", Image: "img", Binds: []string{":/bus"}},
		"bind empty target":          {Name: "plc", Image: "img", Binds: []string{"/host/bus:"}},
		"bind unknown mode":          {Name: "plc", Image: "img", Binds: []string{"/host/bus:/bus:rw"}},
		"bind relative":              {Name: "plc", Image: "img", Binds: []string{"bus:/bus"}},
		"file relative":              {Name: "plc", Image: "img", Files: []ContainerFile{{Path: "notes.md"}}},
		"file unclean":               {Name: "plc", Image: "img", Files: []ContainerFile{{Path: "/home/../etc/passwd"}}},
		"file root":                  {Name: "plc", Image: "img", Files: []ContainerFile{{Path: "/"}}},
		"device no colon":            {Name: "plc", Image: "img", Devices: []string{"/dev/kvm"}},
		"device empty host":          {Name: "plc", Image: "img", Devices: []string{":/dev/kvm"}},
		"device empty target":        {Name: "plc", Image: "img", Devices: []string{"/dev/kvm:"}},
		"device relative":            {Name: "plc", Image: "img", Devices: []string{"dev/kvm:/dev/kvm"}},
		"empty capability":           {Name: "plc", Image: "img", CapAdd: []string{""}},
		"device permissions segment": {Name: "plc", Image: "img", Devices: []string{"/dev/ttyUSB0:/dev/ttyS0:rw"}},
		"file nul byte":              {Name: "plc", Image: "img", Files: []ContainerFile{{Path: "/a\x00b"}}},
		"ports without address":      {Name: "plc", Image: "img", PublishedPorts: []string{"8080:80"}},
		"port no colon":              {Name: "plc", Image: "img", PublishedPorts: []string{"8080"}, PublishAddress: loopback},
		"port out of range":          {Name: "plc", Image: "img", PublishedPorts: []string{"8080:70000"}, PublishAddress: loopback},
		"port bad proto":             {Name: "plc", Image: "img", PublishedPorts: []string{"8080:80/quic"}, PublishAddress: loopback},
		"port not numeric":           {Name: "plc", Image: "img", PublishedPorts: []string{"8080:web"}, PublishAddress: loopback},
		"empty dropped capability":   {Name: "plc", Image: "img", CapDrop: []string{""}},
		"bad user syntax":            {Name: "plc", Image: "img", User: "1000::1000"},
		"bad user chars":             {Name: "plc", Image: "img", User: "1000 1000"},
		"negative pids limit":        {Name: "plc", Image: "img", PidsLimit: -1},
		"negative nano cpus":         {Name: "plc", Image: "img", NanoCPUs: -1},
		"negative memory bytes":      {Name: "plc", Image: "img", MemoryBytes: -1},
		"port with sign":             {Name: "plc", Image: "img", PublishedPorts: []string{"+8080:80"}, PublishAddress: loopback},
		"empty security opt":         {Name: "plc", Image: "img", SecurityOpt: []string{""}},
		"empty supplementary group":  {Name: "plc", Image: "img", GroupAdd: []string{""}},
	}
	for name, spec := range cases {
		t.Run(name, func(t *testing.T) {
			err := spec.Validate()
			if err == nil {
				t.Fatalf("Validate() = nil, want an error for %s", name)
			}
			if !strings.Contains(err.Error(), "container") {
				t.Fatalf("Validate() = %v, want an error naming the container", err)
			}
		})
	}
}

// TestToCreateConfigFull checks every spec field maps onto the Docker config:
// image, hostname, ownership labels, env, command override, and bind mounts.
func TestToCreateConfigFull(t *testing.T) {
	spec := ContainerSpec{
		Name:     "heracles-demo-sim1",
		Hostname: "sim1",
		Labels:   map[string]string{"heracles.scenario": "demo", "heracles.node": "sim1"},
		Image:    "ghcr.io/heracles/sim:latest",
		Cmd:      []string{"python", "/app/sim.py"},
		Env:      []string{"RATE=10"},
		Binds:    []string{"/srv/var/bus:/bus", "/srv/spec.json:/spec.json:ro"},
		Init:     true,
	}
	cfg, host := toCreateConfig(spec)

	if host.Init == nil || !*host.Init {
		t.Error("Init not set, want Docker's init as PID 1")
	}

	if cfg.Image != spec.Image {
		t.Errorf("Image = %q, want %q", cfg.Image, spec.Image)
	}
	if cfg.Hostname != spec.Hostname {
		t.Errorf("Hostname = %q, want %q", cfg.Hostname, spec.Hostname)
	}
	if cfg.Labels["heracles.scenario"] != "demo" || cfg.Labels["heracles.node"] != "sim1" {
		t.Errorf("Labels = %v, want the spec's ownership labels", cfg.Labels)
	}
	if len(cfg.Cmd) != len(spec.Cmd) || cfg.Cmd[0] != "python" {
		t.Errorf("Cmd = %v, want %v", cfg.Cmd, spec.Cmd)
	}
	if len(cfg.Env) != 1 || cfg.Env[0] != "RATE=10" {
		t.Errorf("Env = %v, want %v", cfg.Env, spec.Env)
	}
	// As mounts, not as Docker's binds, which make a folder of a missing source
	want := []mount.Mount{
		{Type: mount.TypeBind, Source: "/srv/var/bus", Target: "/bus"},
		{Type: mount.TypeBind, Source: "/srv/spec.json", Target: "/spec.json", ReadOnly: true},
	}
	if len(host.Binds) != 0 || !reflect.DeepEqual(host.Mounts, want) {
		t.Errorf("Binds = %v, Mounts = %+v; want only the mounts %+v", host.Binds, host.Mounts, want)
	}
}

// TestToCreateConfigEntrypoint checks an entrypoint override reaches the
// config and an empty one keeps the image's.
func TestToCreateConfigEntrypoint(t *testing.T) {
	cfg, _ := toCreateConfig(ContainerSpec{Name: "plc1", Image: "img", Entrypoint: []string{"/bin/run"}})
	if len(cfg.Entrypoint) != 1 || cfg.Entrypoint[0] != "/bin/run" {
		t.Errorf("Entrypoint = %v, want [/bin/run]", cfg.Entrypoint)
	}
	cfg, _ = toCreateConfig(ContainerSpec{Name: "plc1", Image: "img"})
	if cfg.Entrypoint != nil {
		t.Errorf("Entrypoint = %v, want nil", cfg.Entrypoint)
	}
}

// TestToCreateConfigNoCmd checks an empty command leaves Cmd nil so the image's
// own default command is kept.
func TestToCreateConfigNoCmd(t *testing.T) {
	cfg, _ := toCreateConfig(ContainerSpec{Name: "plc1", Image: "img"})
	if cfg.Cmd != nil {
		t.Errorf("Cmd = %v, want nil (keep image default)", cfg.Cmd)
	}
}

// TestToCreateConfigDevicesAndCaps checks each device maps its two sides to the
// daemon's own mapping with rwm permissions, and its capabilities are added. The
// two sides differ for a hardware-in-the-loop plant, whose host serial line is
// mapped at the fixed path the guest opens, so the split is asserted directly.
func TestToCreateConfigDevicesAndCaps(t *testing.T) {
	spec := ContainerSpec{
		Name:    "workstation",
		Image:   "heracles/qemu-runner:latest",
		Devices: []string{"/dev/kvm:/dev/kvm", "/dev/ttyACM0:/dev/heracles-hil"},
		CapAdd:  []string{"NET_ADMIN"},
	}
	_, host := toCreateConfig(spec)

	if len(host.Devices) != 2 {
		t.Fatalf("Devices = %v, want two mappings", host.Devices)
	}
	kvm := host.Devices[0]
	if kvm.PathOnHost != "/dev/kvm" || kvm.PathInContainer != "/dev/kvm" || kvm.CgroupPermissions != "rwm" {
		t.Errorf("device mapping wrong: %+v", kvm)
	}
	hil := host.Devices[1]
	if hil.PathOnHost != "/dev/ttyACM0" || hil.PathInContainer != "/dev/heracles-hil" {
		t.Errorf("device mapping wrong: %+v, want the host path mapped at the guest's fixed path", hil)
	}
	if len(host.CapAdd) != 1 || host.CapAdd[0] != "NET_ADMIN" {
		t.Errorf("CapAdd = %v, want [NET_ADMIN]", host.CapAdd)
	}
}

// TestToCreateConfigGroupAdd checks the supplementary groups reach the
// daemon's host config verbatim, so a mapped device's owning gid is joined.
func TestToCreateConfigGroupAdd(t *testing.T) {
	_, host := toCreateConfig(ContainerSpec{
		Name:     "tank",
		Image:    "heracles/node-runner:latest",
		Devices:  []string{"/dev/ttyUSB0:/dev/heracles-hil"},
		GroupAdd: []string{"984"},
	})
	if len(host.GroupAdd) != 1 || host.GroupAdd[0] != "984" {
		t.Fatalf("GroupAdd = %v, want [984]", host.GroupAdd)
	}
}

// TestToCreateConfigNoDevices checks a node with no devices or capabilities leaves
// both nil, so an ordinary container gets no extra grants.
func TestToCreateConfigNoDevices(t *testing.T) {
	_, host := toCreateConfig(ContainerSpec{Name: "plc1", Image: "img"})
	if host.Devices != nil || host.CapAdd != nil {
		t.Errorf("Devices = %v, CapAdd = %v, want both nil", host.Devices, host.CapAdd)
	}
}

// TestToCreateConfigResources checks the CPU quota, memory limit, and
// core-pinning mask all reach the daemon's HostConfig.Resources verbatim.
func TestToCreateConfigResources(t *testing.T) {
	spec := ContainerSpec{
		Name:        "plc1",
		Image:       "img",
		NanoCPUs:    1_500_000_000,
		MemoryBytes: 256 * 1024 * 1024,
		CpusetCpus:  "0-2",
	}
	_, host := toCreateConfig(spec)

	if host.NanoCPUs != spec.NanoCPUs {
		t.Errorf("NanoCPUs = %d, want %d", host.NanoCPUs, spec.NanoCPUs)
	}
	if host.Memory != spec.MemoryBytes {
		t.Errorf("Memory = %d, want %d", host.Memory, spec.MemoryBytes)
	}
	if host.CpusetCpus != spec.CpusetCpus {
		t.Errorf("CpusetCpus = %q, want %q", host.CpusetCpus, spec.CpusetCpus)
	}
}

// TestToCreateConfigSecurity checks every hardening field reaches the
// daemon's config/HostConfig verbatim: User on Config, the rest on
// HostConfig, and PidsLimit as a non-nil pointer (the SDK's own convention
// for "explicitly set", distinct from the zero-value "not sent" case
// TestToCreateConfigSecurityDefaults covers).
func TestToCreateConfigSecurity(t *testing.T) {
	spec := ContainerSpec{
		Name:           "hardened1",
		Image:          "img",
		User:           "1000:1000",
		ReadonlyRootfs: true,
		SecurityOpt:    []string{"no-new-privileges:true"},
		PidsLimit:      256,
		CapDrop:        []string{"ALL"},
		UsernsMode:     "host",
	}
	cfg, host := toCreateConfig(spec)

	if cfg.User != spec.User {
		t.Errorf("User = %q, want %q", cfg.User, spec.User)
	}
	if !host.ReadonlyRootfs {
		t.Error("ReadonlyRootfs = false, want true")
	}
	if len(host.SecurityOpt) != 1 || host.SecurityOpt[0] != "no-new-privileges:true" {
		t.Errorf("SecurityOpt = %v, want [no-new-privileges:true]", host.SecurityOpt)
	}
	if host.PidsLimit == nil || *host.PidsLimit != 256 {
		t.Errorf("PidsLimit = %v, want a pointer to 256", host.PidsLimit)
	}
	if len(host.CapDrop) != 1 || host.CapDrop[0] != "ALL" {
		t.Errorf("CapDrop = %v, want [ALL]", host.CapDrop)
	}
	if host.UsernsMode != container.UsernsMode("host") {
		t.Errorf("UsernsMode = %q, want %q", host.UsernsMode, "host")
	}
}

// TestToCreateConfigSecurityDefaults checks a spec with no security fields
// set leaves PidsLimit nil (the field is not sent, the daemon's own default
// applies) rather than a pointer to zero, which the SDK reads as "unlimited"
// -- an unintended, much weaker setting than "not specified".
func TestToCreateConfigSecurityDefaults(t *testing.T) {
	_, host := toCreateConfig(ContainerSpec{Name: "plc1", Image: "img"})
	if host.PidsLimit != nil {
		t.Errorf("PidsLimit = %v, want nil", host.PidsLimit)
	}
	if host.CapDrop != nil || host.SecurityOpt != nil {
		t.Errorf("CapDrop = %v, SecurityOpt = %v, want both nil", host.CapDrop, host.SecurityOpt)
	}
}

// TestToCreateConfigNameResolution checks DNS and ExtraHosts pass through to
// the host config unchanged, and stay nil when the spec leaves them unset so
// the daemon's own defaults apply.
func TestToCreateConfigNameResolution(t *testing.T) {
	blackhole := netip.MustParseAddr("192.0.2.1")
	_, host := toCreateConfig(ContainerSpec{
		Name:       "plc1",
		Image:      "img",
		DNS:        []netip.Addr{blackhole},
		ExtraHosts: []string{"github.com:140.82.121.4"},
	})
	if len(host.DNS) != 1 || host.DNS[0] != blackhole {
		t.Errorf("DNS = %v, want [%v]", host.DNS, blackhole)
	}
	if len(host.ExtraHosts) != 1 || host.ExtraHosts[0] != "github.com:140.82.121.4" {
		t.Errorf("ExtraHosts = %v, want [github.com:140.82.121.4]", host.ExtraHosts)
	}

	_, host = toCreateConfig(ContainerSpec{Name: "plc1", Image: "img"})
	if host.DNS != nil || host.ExtraHosts != nil {
		t.Errorf("DNS = %v, ExtraHosts = %v, want both nil", host.DNS, host.ExtraHosts)
	}
}

// TestToCreateConfigPublishedPorts checks a published port maps to both an
// exposed container port and a host port binding, so the daemon's -p mapping
// applies to a container the deployer creates through this path too.
func TestToCreateConfigPublishedPorts(t *testing.T) {
	spec := ContainerSpec{
		Name:           "gateway",
		Image:          "img",
		PublishedPorts: []string{"8080:80", "9443:443/tcp"},
		PublishAddress: netip.MustParseAddr("127.0.0.1"),
	}
	cfg, host := toCreateConfig(spec)

	if len(cfg.ExposedPorts) != 2 {
		t.Fatalf("ExposedPorts = %v, want 2 entries", cfg.ExposedPorts)
	}
	port80 := network.MustParsePort("80/tcp")
	if _, ok := cfg.ExposedPorts[port80]; !ok {
		t.Errorf("ExposedPorts = %v, want 80/tcp exposed", cfg.ExposedPorts)
	}
	bindings, ok := host.PortBindings[port80]
	if !ok || len(bindings) != 1 || bindings[0].HostPort != "8080" || bindings[0].HostIP != spec.PublishAddress {
		t.Errorf("PortBindings[80/tcp] = %v, want 127.0.0.1:8080", host.PortBindings[port80])
	}
	port443 := network.MustParsePort("443/tcp")
	if bindings, ok := host.PortBindings[port443]; !ok || bindings[0].HostPort != "9443" {
		t.Errorf("PortBindings[443/tcp] = %v, want host port 9443", host.PortBindings[port443])
	}
}

// TestToCreateConfigNoPublishedPorts checks a spec with no published ports
// leaves both the exposed-port set and the host bindings nil.
func TestToCreateConfigNoPublishedPorts(t *testing.T) {
	cfg, host := toCreateConfig(ContainerSpec{Name: "plc1", Image: "img"})
	if cfg.ExposedPorts != nil || host.PortBindings != nil {
		t.Errorf("ExposedPorts = %v, PortBindings = %v, want both nil", cfg.ExposedPorts, host.PortBindings)
	}
}
