package deployment

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/domain/medium"
	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// testManagerConfig is the standard test ManagerConfig: the framework's own
// images, the hardware inventory, and the logging settings every test manager
// shares, so a test that only varies the node under inspection does not
// restate every framework image, context, and logging setting.
func testManagerConfig() ManagerConfig {
	return ManagerConfig{
		Home: testHomeID,
		Framework: map[FrameworkImageKey]FrameworkImage{
			FrameworkRunner:   {Ref: testRunnerImage, ContextDir: testRunnerContext},
			FrameworkQemu:     {Ref: testQemuImage, ContextDir: testQemuContext},
			FrameworkFRR:      {Ref: testFRRImage, ContextDir: testFRRContext},
			FrameworkOpenPLC:  {Ref: testOpenPLCImage, ContextDir: testOpenPLCContext, Dockerfile: testOpenPLCDockerfile},
			FrameworkHardware: {Ref: testHardwareImage, Cmd: testHardwareIdleCmd},
		},
		Hardware: HardwareConfig{
			Devices:     testHardwareDevices,
			HandshakeMs: testHilHandshakeMs,
		},
		Logging:            LoggingConfig{Level: "info", Format: "text", IOSnapshotIntervalMs: 1000},
		OpenPLCStep:        testOpenPLCStep,
		BusExchangeTimeout: testBusExchangeTimeout,
		FailureLogLines:    20,
		DefaultPidsLimit:   512,

		Egress:                &fakeEgressRules{},
		Resolver:              &fakeResolver{},
		NetworkAttachTimeout:  time.Second,
		NetworkAttachInterval: time.Millisecond,
		CleanupTimeout:        time.Minute,
	}
}

// quiet is a report nobody reads.
func quiet(string) {}

// testManager builds a Manager over dep with the standard test fixtures.
func testManager(dep Deployer) *Manager {
	cfg := testManagerConfig()
	cfg.OpenPLCCompiler = NewOpenPLCCompiler(dep, cfg.Framework[FrameworkOpenPLC], time.Second, testOpenPLCProjectMaxBytes, cfg.DefaultPidsLimit, cfg.FailureLogLines)
	return NewManager(dep, testScenarioID, cfg)
}

// TestApplyHostAccessResources checks an authored resource limit reaches the
// container spec in the daemon's own units: whole nano-CPUs and bytes.
func TestApplyHostAccessResources(t *testing.T) {
	node := schema.Node{
		Name:      "plc1",
		Runtime:   schema.RuntimeImage,
		Image:     &schema.ImageSource{Ref: "img1"},
		Resources: &schema.Resources{CPU: 1.5, MemoryMiB: 256},
	}
	spec, err := testManager(&fakeDeployer{}).specFor(t.Context(), node, nil, nil, nil, Layout{})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if spec.NanoCPUs != 1_500_000_000 {
		t.Errorf("NanoCPUs = %d, want 1.5 CPUs in nano units", spec.NanoCPUs)
	}
	if spec.MemoryBytes != 256*1024*1024 {
		t.Errorf("MemoryBytes = %d, want 256 MiB in bytes", spec.MemoryBytes)
	}
}

// TestApplyHostAccessCPUSet checks an authored core-pinning mask reaches the
// container spec's CpusetCpus verbatim, independently of CPU/MemoryMiB.
func TestApplyHostAccessCPUSet(t *testing.T) {
	node := schema.Node{
		Name:      "plc1",
		Runtime:   schema.RuntimeImage,
		Image:     &schema.ImageSource{Ref: "img1"},
		Resources: &schema.Resources{CPUSet: "0-2"},
	}
	spec, err := testManager(&fakeDeployer{}).specFor(t.Context(), node, nil, nil, nil, Layout{})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if spec.CpusetCpus != "0-2" {
		t.Errorf("CpusetCpus = %q, want %q", spec.CpusetCpus, "0-2")
	}
}

// TestApplyHostAccessZeroResources checks an all-zero resources block leaves
// both limits unset rather than pinning the container to zero CPU or memory,
// which the daemon would reject.
func TestApplyHostAccessZeroResources(t *testing.T) {
	node := schema.Node{
		Name:      "plc1",
		Runtime:   schema.RuntimeImage,
		Image:     &schema.ImageSource{Ref: "img1"},
		Resources: &schema.Resources{},
	}
	spec, err := testManager(&fakeDeployer{}).specFor(t.Context(), node, nil, nil, nil, Layout{})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if spec.NanoCPUs != 0 || spec.MemoryBytes != 0 {
		t.Errorf("limits = %d/%d, want both unset", spec.NanoCPUs, spec.MemoryBytes)
	}
}

// TestApplyBindsModes checks what each mode gives the node: a scenario file is
// staged under SpecDir and mounted read-only, or copied into the container with
// its content and permission bits; a host folder is mounted from where it is,
// read-only unless the bind says rw.
func TestApplyBindsModes(t *testing.T) {
	srcDir := t.TempDir()
	specDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "data"), []byte("hello"), 0o740); err != nil {
		t.Fatalf("seed data: %v", err)
	}
	cfg := testManagerConfig()
	cfg.BindMountAllowlist = []string{"/srv/shared"}
	node := schema.Node{
		Name:    "plc1",
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "img1"},
		Binds:   binds("data:/data", "data:/own/data:copy", "/srv/shared/plugin:/plugin", "/srv/shared/out:/out:rw"),
	}
	spec, err := NewManager(&fakeDeployer{}, testScenarioID, cfg).specFor(t.Context(), node, nil, nil, nil, Layout{SrcDir: srcDir, SpecDir: specDir})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if len(spec.Binds) != 3 {
		t.Fatalf("Binds = %v, want 3 entries", spec.Binds)
	}
	if !strings.HasSuffix(spec.Binds[0], ":/data:ro") {
		t.Fatalf("Binds[0] = %q, want the staged copy mounted read-only at /data", spec.Binds[0])
	}
	hostPath := strings.TrimSuffix(spec.Binds[0], ":/data:ro")
	if !strings.HasPrefix(hostPath, specDir) {
		t.Fatalf("Binds[0] host path = %q, want it under specDir %q", hostPath, specDir)
	}
	if data, err := os.ReadFile(hostPath); err != nil || string(data) != "hello" {
		t.Fatalf("staged data = %q, err = %v, want %q, nil", data, err, "hello")
	}
	if want := []string{"/srv/shared/plugin:/plugin:ro", "/srv/shared/out:/out"}; !slices.Equal(spec.Binds[1:], want) {
		t.Fatalf("host binds = %q, want %q", spec.Binds[1:], want)
	}
	if want := []docker.ContainerFile{{Path: "/own/data", Content: []byte("hello"), Mode: 0o740}}; !reflect.DeepEqual(spec.Files, want) {
		t.Fatalf("Files = %+v, want %+v", spec.Files, want)
	}
}

// TestApplyHostAccessRelativeBindWithoutSrcDir checks a relative bind fails
// the spec when the layout carries no source directory to resolve it
// against -- there is no scenario file to read, so mounting a relative host
// path verbatim (undefined, daemon-cwd-relative behavior) would be worse
// than refusing it outright.
func TestApplyHostAccessRelativeBindWithoutSrcDir(t *testing.T) {
	node := schema.Node{
		Name:    "plc1",
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "img1"},
		Binds:   binds("data:/data"),
	}
	_, err := testManager(&fakeDeployer{}).specFor(t.Context(), node, nil, nil, nil, Layout{})
	if err == nil {
		t.Fatal("expected an error for a relative bind with no source directory to resolve it against")
	}
}

// TestApplyHostAccessRelativeBindRejectsEscape checks a relative bind using
// ".." to walk out of the scenario's own source directory is rejected --
// even when an operator's allowlist prefix is broad enough to cover the
// path it would resolve to (an ancestor shared by more than one scenario's
// src/ tree), a relative bind must stay inside its own scenario.
func TestApplyHostAccessRelativeBindRejectsEscape(t *testing.T) {
	cfg := testManagerConfig()
	cfg.BindMountAllowlist = []string{"/srv/scenarios"}
	node := schema.Node{
		Name:    "plc1",
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "img1"},
		Binds:   []schema.Bind{{Source: "../other-scenario/secret", Path: "/x", Mode: schema.BindReadOnly}},
	}
	_, err := NewManager(&fakeDeployer{}, testScenarioID, cfg).specFor(t.Context(), node, nil, nil, nil, Layout{SrcDir: "/srv/scenarios/demo/src"})
	if err == nil {
		t.Fatal("expected an error for a relative bind escaping its own scenario source directory")
	}
}

// TestSpecForBindDeniedByDefault checks a scenario's authored bind mount is
// rejected when the deploying host's ManagerConfig sets no
// BindMountAllowlist, the secure-by-default posture (testManagerConfig
// itself sets none).
func TestSpecForBindDeniedByDefault(t *testing.T) {
	node := schema.Node{
		Name:    "plc1",
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "img1"},
		Binds:   binds("/srv/data:/data"),
	}
	_, err := testManager(&fakeDeployer{}).specFor(t.Context(), node, nil, nil, nil, Layout{})
	if err == nil {
		t.Fatal("expected an error for an authored bind with no host allowlist configured")
	}
}

// TestSpecForBindDenylistOverridesAllowlist checks an operator's allowlist
// cannot reopen a fixed-denylist root: a scenario's bind targeting one still
// fails the spec even when the allowlist would otherwise cover it.
func TestSpecForBindDenylistOverridesAllowlist(t *testing.T) {
	cfg := testManagerConfig()
	cfg.BindMountAllowlist = []string{"/var/run"}
	node := schema.Node{
		Name:    "plc1",
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "img1"},
		Binds:   binds("/var/run/docker.sock:/var/run/docker.sock"),
	}
	_, err := NewManager(&fakeDeployer{}, testScenarioID, cfg).specFor(t.Context(), node, nil, nil, nil, Layout{})
	if err == nil {
		t.Fatal("expected an error for a bind targeting a denylisted root")
	}
}

// TestHardwareSpecAppliesHostAccess checks a hardware node's authored host
// access is applied like every other runtime's: the envelope image takes no
// capability, but the author's published port and resource limit are not
// silently dropped.
func TestHardwareSpecAppliesHostAccess(t *testing.T) {
	node := schema.Node{
		Name:           "field1",
		Runtime:        schema.RuntimeHardware,
		Hardware:       &schema.HardwareSpec{},
		PublishedPorts: []schema.PublishedPort{{HostPort: 1502, ContainerPort: 502, Proto: schema.PortTCP}},
		Resources:      &schema.Resources{MemoryMiB: 64},
	}
	spec, err := testManager(&fakeDeployer{}).specFor(t.Context(), node, nil, nil, nil, Layout{})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if len(spec.PublishedPorts) != 1 || spec.PublishedPorts[0] != "1502:502" {
		t.Errorf("PublishedPorts = %v, want the authored port", spec.PublishedPorts)
	}
	if spec.MemoryBytes != 64*1024*1024 {
		t.Errorf("MemoryBytes = %d, want the authored limit", spec.MemoryBytes)
	}
	if len(spec.CapAdd) != 0 {
		t.Errorf("CapAdd = %v, want a hardware node to stay unprivileged", spec.CapAdd)
	}
}

// TestSpecForCarriesPublishAddress checks the configured bind address reaches
// every node's spec.
func TestSpecForCarriesPublishAddress(t *testing.T) {
	m := testManager(&fakeDeployer{})
	m.cfg.PublishAddress = netip.MustParseAddr("127.0.0.1")
	node := schema.Node{Name: "field1", Runtime: schema.RuntimeHardware, Hardware: &schema.HardwareSpec{}, PublishedPorts: []schema.PublishedPort{{HostPort: 1502, ContainerPort: 502, Proto: schema.PortTCP}}}
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if spec.PublishAddress != m.cfg.PublishAddress {
		t.Errorf("PublishAddress = %v, want the configured %v", spec.PublishAddress, m.cfg.PublishAddress)
	}
}

// TestBuildImagesBuildsTheOpenPLCRunnerAndPullsHardware checks a scenario made
// only of openplc and hardware nodes builds the openplc-runner image alone,
// from its own context and Dockerfile, and pulls the framework image a
// hardware node runs; neither runs the plain runner image.
func TestBuildImagesBuildsTheOpenPLCRunnerAndPullsHardware(t *testing.T) {
	f := &fakeDeployer{}
	nodes := []schema.Node{
		{Name: "plc1", Runtime: schema.RuntimeOpenPLC},
		{Name: "field1", Runtime: schema.RuntimeHardware, Hardware: &schema.HardwareSpec{}},
	}
	if err := testManager(f).BuildImages(context.Background(), nodes, quiet); err != nil {
		t.Fatalf("BuildImages: %v", err)
	}
	want := docker.BuildSpec{Tag: testOpenPLCImage, ContextDir: testOpenPLCContext, DockerfilePath: testOpenPLCDockerfile}
	if len(f.buildSpecs) != 1 || f.buildSpecs[0].Tag != want.Tag || f.buildSpecs[0].ContextDir != want.ContextDir || f.buildSpecs[0].DockerfilePath != want.DockerfilePath {
		t.Fatalf("builds = %+v, want only %+v", f.buildSpecs, want)
	}
	if len(f.pulled) != 1 || f.pulled[0] != testHardwareImage+" always=false" {
		t.Fatalf("pulled = %v, want the hardware envelope image pulled in the image phase", f.pulled)
	}
}

// TestSpecForRelativeBindReadError checks a relative authored bind whose
// scenario file is not on disk fails the spec, rather than starting the node
// without the file its author declared.
func TestSpecForRelativeBindReadError(t *testing.T) {
	node := schema.Node{
		Name:    "plc1",
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "img1"},
		Binds:   binds("absent.cfg:/etc/app.cfg"),
	}
	_, err := testManager(&fakeDeployer{}).specFor(t.Context(), node, nil, nil, nil, Layout{SrcDir: t.TempDir(), SpecDir: t.TempDir()})
	if err == nil {
		t.Fatal("expected an error for a relative bind whose scenario file cannot be read")
	}
	if !strings.Contains(err.Error(), "bind") {
		t.Errorf("error = %v, want it to name the bind field", err)
	}
}

// TestSpecForRelativeBindWriteError checks a relative bind that cannot be
// materialized under the spec directory fails the spec too, for the same
// reason a read failure does.
func TestSpecForRelativeBindWriteError(t *testing.T) {
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "app.cfg"), []byte("k=v\n"), 0o600); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	// A plain file where the spec directory should go makes MkdirAll fail.
	specDir := filepath.Join(t.TempDir(), "spec")
	if err := os.WriteFile(specDir, []byte("x"), 0o600); err != nil {
		t.Fatalf("seed collision: %v", err)
	}
	node := schema.Node{
		Name:    "plc1",
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "img1"},
		Binds:   binds("app.cfg:/etc/app.cfg"),
	}
	if _, err := testManager(&fakeDeployer{}).specFor(t.Context(), node, nil, nil, nil, Layout{SrcDir: srcDir, SpecDir: specDir}); err == nil {
		t.Fatal("expected an error when the materialized bind cannot be written")
	}
}

// TestSpecForRelativeBindEmptyFile checks an intentionally empty
// scenario-relative bind file is still materialized and mounted: the author
// declared it, so its absence in the container would be a surprise even
// though its content is empty.
func TestSpecForRelativeBindEmptyFile(t *testing.T) {
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "app.cfg"), nil, 0o600); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	node := schema.Node{
		Name:    "plc1",
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "img1"},
		Binds:   binds("app.cfg:/etc/app.cfg"),
	}
	spec, err := testManager(&fakeDeployer{}).specFor(t.Context(), node, nil, nil, nil, Layout{SrcDir: srcDir, SpecDir: t.TempDir()})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if len(spec.Binds) != 1 || !strings.HasSuffix(spec.Binds[0], ":/etc/app.cfg:ro") {
		t.Fatalf("Binds = %v, want the file mounted read-only", spec.Binds)
	}
}

// problemKeys returns "code node field section" of each problem, in order,
// failing on one without its texts.
func problemKeys(t *testing.T, problems []scenario.Problem) []string {
	t.Helper()
	var out []string
	for _, p := range problems {
		out = append(out, strings.Join([]string{p.Code, p.Target.Name, p.Target.Field, p.Section}, " "))
		if !strings.Contains(p.Message, `"`+p.Target.Name+`"`) || p.Remedy == "" || p.Target.Kind != scenario.TargetNode {
			t.Errorf("problem %+v lacks its texts or target", p)
		}
	}
	return out
}

// TestHostProblems checks each bind outside the allowlist, each actor without the
// model proxy and each device missing, or given twice under any name, is
// a problem on its node; a bind of the scenario's own file, an allowed one, an
// actor with the proxy on and a device named once are not.
func TestHostProblems(t *testing.T) {
	plant := func(name, device string) schema.Node {
		return schema.Node{Name: name, Plant: &schema.Plant{Device: device}}
	}
	sc := &schema.Scenario{Topology: schema.Topology{Nodes: []schema.Node{
		{Name: "web", Binds: binds("/srv/data:/data", "/etc/passwd:/p", "files/a.conf:/a.conf", "/opt/x:/x")},
		{Name: "agent", Actor: true},
		plant("none", "ghost"), plant("mine", "mcu-a"), plant("twin", "board"),
	}}}
	cfg := ManagerConfig{BindMountAllowlist: []string{"/srv"}}
	cfg.Hardware.Devices = map[string]string{"mcu-a": "/dev/ttyACM0", "board": "/dev/ttyACM0"}
	problems := HostProblems(sc, cfg)
	want := []string{
		"bind_refused web /etc/passwd:/p container",
		"bind_refused web /opt/x:/x container",
		"actor_without_model_proxy agent  actor",
		"hardware_missing none ghost general",
		"hardware_taken twin device /dev/ttyACM0 general",
	}
	if got := problemKeys(t, problems); !slices.Equal(got, want) {
		t.Fatalf("problems = %q, want %q", got, want)
	}
	if m := problems[4].Message; !strings.Contains(m, `node "mine" already holds device /dev/ttyACM0`) {
		t.Errorf("held device = %q, want its holder named", m)
	}
	sc.Nodes = sc.Nodes[1:2]
	cfg.Actor = &ActorConfig{}
	if got := HostProblems(sc, cfg); got != nil {
		t.Errorf("an actor with the model proxy on = %+v, want no problem", got)
	}
}

// TestDeviceClaims checks a plant takes the host's path of its device, once per
// plant, and that a name the inventory lacks, or no device, takes none.
func TestDeviceClaims(t *testing.T) {
	nodes := []schema.Node{
		{Name: "plc"},
		{Name: "soft", Plant: &schema.Plant{}},
		{Name: "ghost", Plant: &schema.Plant{Device: "none"}},
		{Name: "tank", Plant: &schema.Plant{Device: "mcu-a"}},
	}
	want := []medium.Claim{{Node: "tank", Resource: "device /dev/ttyACM0", Exclusive: true}}
	if got := DeviceClaims(nodes, map[string]string{"mcu-a": "/dev/ttyACM0"}); !slices.Equal(got, want) {
		t.Fatalf("claims = %+v, want %+v", got, want)
	}
}

// TestHostProblemsVMNetwork checks every way a vm's spec cannot give its guest a
// network is the node's problem, in the words the spec fails with.
func TestHostProblemsVMNetwork(t *testing.T) {
	second := []wire{{"eth1", "10.0.0.5/24", "peer", "10.0.0.1/24"}, {"eth2", "", "peer2", ""}}
	sound := second[:1]
	cases := []struct {
		name  string
		wires []wire
		edit  func(*schema.Node)
		want  string // empty for a sound network
	}{
		{"sound", sound, nil, ""},
		{"no address", nil, nil, "no wired interface with an address"},
		{"a second cabled interface without one", second, nil, `interface "eth2" is linked and needs an address`},
		{"no free address", []wire{{"eth1", "10.0.0.1/30", "peer", "10.0.0.2/30"}}, nil, `interface "eth1"`},
		{"gateway off its subnets", sound, func(n *schema.Node) { n.Gateway = "10.9.0.1" }, "gateway 10.9.0.1"},
		{"gateway on a wireless subnet", sound, func(n *schema.Node) {
			n.Gateway = "10.1.0.1"
			n.Interfaces = append(n.Interfaces, schema.Interface{Name: "wlan0", Address: "10.1.0.2/24", Radio: &schema.Radio{}})
		}, "gateway 10.1.0.1"},
		{"unknown resolver, the descriptor's own problem", sound, func(n *schema.Node) { n.Resolver = "ghost" }, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			node, nodes, links := vmTopology("vm", tc.wires...)
			if tc.edit != nil {
				tc.edit(&node)
			}
			nodes[slices.IndexFunc(nodes, func(n schema.Node) bool { return n.Name == "vm" })] = node
			got := HostProblems(&schema.Scenario{Topology: schema.Topology{Nodes: nodes, Links: links}}, ManagerConfig{})
			if tc.want == "" {
				if got != nil {
					t.Fatalf("problems = %+v, want none", got)
				}
				return
			}
			if keys := problemKeys(t, got); !slices.Equal(keys, []string{"vm_network_unusable vm  interfaces"}) || !strings.Contains(got[0].Message, tc.want) {
				t.Errorf("problems = %+v, want one on vm saying %q", got, tc.want)
			}
		})
	}
}

// TestFileProblems checks a scenario file of a bind that is missing, is a folder or
// leaves the source directory is a problem on its node, without the host's path,
// and that a file, and a host folder, are not.
func TestFileProblems(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "files"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "files", "a.conf"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	nodes := []schema.Node{{
		Name: "web",
		Binds: append(binds("files/a.conf:/a:copy", "files/gone:/b:copy", "files:/c", "files/a.conf:/d", "files/lost:/e", "/srv/x:/g"),
			schema.Bind{Source: "../out", Path: "/f", Mode: schema.BindReadOnly}),
	}, {
		// Their code and images are other checks' to report
		Name:       "code",
		Script:     "files/lost.sh",
		Plant:      &schema.Plant{Script: "files/lost.py"},
		Controller: &schema.Controller{Script: "files/lost.py"},
		OpenPLC:    &schema.OpenPLCSource{Program: "files/lost.zip"},
		VM:         &schema.VMSource{Disk: "files/lost.qcow2", Initrd: "lost"},
	}}
	problems := FileProblems(src, nodes)
	want := []string{
		"node_file_unusable web files/gone container",
		"node_file_unusable web files container",
		"node_file_unusable web files/lost container",
		"node_file_unusable web ../out container",
	}
	if got := problemKeys(t, problems); !slices.Equal(got, want) {
		t.Fatalf("problems = %q, want %q", got, want)
	}
	if m := problems[0].Message; m != `Node "web": bind "files/gone": no such file or directory.` {
		t.Errorf("message = %q", m)
	}
}

// TestFileProblemsOfBindings checks a GOOSE model and a trusted OPC UA certificate
// that are not files of the scenario are problems of their node's protocols; one
// that is there, and a trusted certificate no secured binding reads, are not.
func TestFileProblemsOfBindings(t *testing.T) {
	src := t.TempDir()
	writeSrcFile(t, src, "files/kepware.der", "x")
	binding := func(protocol string, config map[string]string) schema.ProtocolBinding {
		return schema.ProtocolBinding{Protocol: protocol, Role: "x", Config: config}
	}
	nodes := []schema.Node{{Name: "ied", Protocols: []schema.ProtocolBinding{
		binding("goose_icd", map[string]string{"model_config": "files/gone.cfg"}),
		binding("goose_icd", map[string]string{}),
		binding("opcua", map[string]string{"trusted": "files/kepware.der, files/lost.pem"}),
		binding("opcua", map[string]string{"trusted": "files/unread.der", "security_policy": "None"}),
	}}}
	problems := FileProblems(src, nodes)
	want := []string{
		"node_file_unusable ied files/gone.cfg protocols",
		"node_file_unusable ied files/lost.pem protocols",
	}
	if got := problemKeys(t, problems); !slices.Equal(got, want) {
		t.Fatalf("problems = %q, want %q", got, want)
	}
	if m := problems[1].Message; m != `Node "ied": opcua trusted certificate "files/lost.pem": no such file or directory.` {
		t.Errorf("message = %q", m)
	}
}
