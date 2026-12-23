package deployment

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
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
	}
}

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

// TestApplyHostAccessRelativeBind checks a relative authored bind is
// resolved against the scenario's source directory, read, and materialized
// into a fresh read-only copy under SpecDir -- unlike an absolute bind,
// which is passed to the daemon untouched (under a host prefix this test's
// manager allowlists).
func TestApplyHostAccessRelativeBind(t *testing.T) {
	srcDir := t.TempDir()
	specDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "data"), []byte("hello"), 0o600); err != nil {
		t.Fatalf("seed data: %v", err)
	}
	cfg := testManagerConfig()
	cfg.BindMountAllowlist = []string{"/srv/shared"}
	node := schema.Node{
		Name:    "plc1",
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "img1"},
		Binds:   []string{"data:/data", "/srv/shared/plugin:/plugin:ro"},
	}
	spec, err := NewManager(&fakeDeployer{}, testScenarioID, cfg).specFor(t.Context(), node, nil, nil, nil, Layout{SrcDir: srcDir, SpecDir: specDir})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if len(spec.Binds) != 2 {
		t.Fatalf("Binds = %v, want 2 entries", spec.Binds)
	}
	if !strings.HasSuffix(spec.Binds[0], ":/data:ro") {
		t.Fatalf("Binds[0] = %q, want the materialized copy mounted read-only at /data", spec.Binds[0])
	}
	hostPath := strings.TrimSuffix(spec.Binds[0], ":/data:ro")
	if !strings.HasPrefix(hostPath, specDir) {
		t.Fatalf("Binds[0] host path = %q, want it under specDir %q", hostPath, specDir)
	}
	if data, err := os.ReadFile(hostPath); err != nil || string(data) != "hello" {
		t.Fatalf("materialized data = %q, err = %v, want %q, nil", data, err, "hello")
	}
	if spec.Binds[1] != "/srv/shared/plugin:/plugin:ro" {
		t.Fatalf("Binds[1] = %q, want the absolute bind untouched", spec.Binds[1])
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
		Binds:   []string{"data:/data"},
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
		Binds:   []string{"../other-scenario/secret:/x"},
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
		Binds:   []string{"/srv/data:/data"},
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
		Binds:   []string{"/var/run/docker.sock:/var/run/docker.sock"},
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
		PublishedPorts: []string{"1502:502"},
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
	node := schema.Node{Name: "field1", Runtime: schema.RuntimeHardware, Hardware: &schema.HardwareSpec{}, PublishedPorts: []string{"1502:502"}}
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
	if err := testManager(f).BuildImages(context.Background(), nodes, nil); err != nil {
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
		Binds:   []string{"absent.cfg:/etc/app.cfg"},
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
		Binds:   []string{"app.cfg:/etc/app.cfg"},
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
		Binds:   []string{"app.cfg:/etc/app.cfg"},
	}
	spec, err := testManager(&fakeDeployer{}).specFor(t.Context(), node, nil, nil, nil, Layout{SrcDir: srcDir, SpecDir: t.TempDir()})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if len(spec.Binds) != 1 || !strings.HasSuffix(spec.Binds[0], ":/etc/app.cfg:ro") {
		t.Fatalf("Binds = %v, want the file mounted read-only", spec.Binds)
	}
}
