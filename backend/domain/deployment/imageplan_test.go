package deployment

import (
	"context"
	"slices"
	"strings"
	"testing"

	"heracles/backend/schema"
)

func TestImagePlanRef(t *testing.T) {
	m := testManager(&fakeDeployer{})
	node := schema.Node{Name: "n", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine:3.20"}}
	ref, build, err := m.imagePlan(node)
	if err != nil || ref != "alpine:3.20" || build != nil {
		t.Fatalf("ref plan wrong: ref=%q build=%v err=%v", ref, build, err)
	}
}

func TestImagePlanPackagesOnRunner(t *testing.T) {
	m := testManager(&fakeDeployer{})
	node := schema.Node{
		Name:    "plc",
		Runtime: schema.RuntimeController,
		Image:   &schema.ImageSource{Packages: &schema.ImagePackages{Pip: []string{"numpy"}}},
	}
	ref, build, err := m.imagePlan(node)
	if err != nil || build == nil {
		t.Fatalf("packages plan wrong: %v", err)
	}
	if !strings.HasPrefix(ref, builtRepository+":") || build.Tag != ref {
		t.Fatalf("packages tag wrong: ref=%q", ref)
	}
	df := build.Dockerfile
	if !strings.Contains(df, "FROM "+testRunnerImage) || !strings.Contains(df, "USER root") ||
		!strings.Contains(df, "pip install --no-cache-dir --break-system-packages numpy") || !strings.Contains(df, "USER "+runnerUser) {
		t.Fatalf("runner package Dockerfile wrong:\n%s", df)
	}
}

func TestImagePlanPackagesOnBase(t *testing.T) {
	m := testManager(&fakeDeployer{})
	node := schema.Node{
		Name:    "kali",
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Packages: &schema.ImagePackages{Base: "kalilinux/kali-rolling:latest", Apt: []string{"nmap", "tcpdump"}}},
	}
	ref, build, err := m.imagePlan(node)
	if err != nil || build == nil {
		t.Fatalf("packages plan wrong: %v", err)
	}
	if !strings.HasPrefix(ref, builtRepository+":") || build.Tag != ref {
		t.Fatalf("packages tag wrong: ref=%q", ref)
	}
	df := build.Dockerfile
	if !strings.Contains(df, "FROM kalilinux/kali-rolling:latest") ||
		!strings.Contains(df, "apt-get install -y --no-install-recommends nmap tcpdump") ||
		strings.Contains(df, "USER root") {
		t.Fatalf("base package Dockerfile wrong:\n%s", df)
	}
}

// TestImagePlanOfFrameworkRuntimes checks a node with no image source runs its
// runtime's framework image as it is, and an image node with none is refused.
func TestImagePlanOfFrameworkRuntimes(t *testing.T) {
	m := testManager(&fakeDeployer{})
	for runtime, want := range map[schema.Runtime]string{
		schema.RuntimePlant: testRunnerImage, schema.RuntimeController: testRunnerImage,
		schema.RuntimeNetwork: testNetworkImage, schema.RuntimeProxy: testNetworkImage, schema.RuntimeDNS: testNetworkImage,
		schema.RuntimeVM: testQemuImage, schema.RuntimeOpenPLC: testOpenPLCImage, schema.RuntimeHardware: testHardwareImage,
	} {
		ref, build, err := m.imagePlan(schema.Node{Name: "n", Runtime: runtime})
		if err != nil || ref != want || build != nil {
			t.Errorf("%s runs %q (build %v, err %v), want %q as it is", runtime, ref, build, err, want)
		}
	}
	if ref, _, err := m.imagePlan(schema.Node{Name: "n", Runtime: schema.RuntimeImage}); err == nil {
		t.Errorf("an image node with no image runs %q, want an error", ref)
	}
}

func TestImagePlanPipOnBaseBreaksSystemPackages(t *testing.T) {
	m := testManager(&fakeDeployer{})
	node := schema.Node{
		Name:    "kali",
		Runtime: schema.RuntimeImage,
		Image: &schema.ImageSource{Packages: &schema.ImagePackages{
			Base: "kalilinux/kali-rolling:latest",
			Apt:  []string{"python3-pip"},
			Pip:  []string{"pymodbus"},
		}},
	}
	_, build, err := m.imagePlan(node)
	if err != nil || build == nil {
		t.Fatalf("packages plan wrong: %v", err)
	}
	df := build.Dockerfile
	if !strings.Contains(df, "pip install --no-cache-dir --break-system-packages pymodbus") {
		t.Fatalf("system base pip Dockerfile should break-system-packages:\n%s", df)
	}
}

func TestImagePlanBuild(t *testing.T) {
	m := testManager(&fakeDeployer{})

	node := schema.Node{Name: "a", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{
		Build: &schema.ImageBuild{Dockerfile: "FROM alpine\nRUN true\n"},
	}}
	ref, build, err := m.imagePlan(node)
	if err != nil || build == nil || build.Dockerfile != "FROM alpine\nRUN true\n" ||
		!strings.HasPrefix(ref, builtRepository+":") {
		t.Fatalf("build plan wrong: %+v err=%v", build, err)
	}
}

// TestImagePlanSharesTheImageOfEqualSources checks two nodes with the same
// packages run one image, and other packages another.
func TestImagePlanSharesTheImageOfEqualSources(t *testing.T) {
	m := testManager(&fakeDeployer{})
	ref := func(name, pkg string) string {
		ref, _, err := m.imagePlan(schema.Node{Name: name, Runtime: schema.RuntimeController,
			Image: &schema.ImageSource{Packages: &schema.ImagePackages{Pip: []string{pkg}}}})
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	if a, b := ref("a", "numpy"), ref("b", "numpy"); a != b {
		t.Errorf("equal sources run %s and %s", a, b)
	}
	if a, b := ref("a", "numpy"), ref("a", "scipy"); a == b {
		t.Errorf("different sources share %s", a)
	}
}

func TestBuildImagesRunnerFirstThenDistinct(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	nodes := []schema.Node{
		{Name: "plc", Runtime: schema.RuntimeController,
			Image: &schema.ImageSource{Packages: &schema.ImagePackages{Pip: []string{"numpy"}}}},
		{Name: "plant", Runtime: schema.RuntimePlant},
		{Name: "img", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine"}},
	}
	var reported []string
	if err := m.BuildImages(context.Background(), nodes, func(msg string) { reported = append(reported, msg) }); err != nil {
		t.Fatalf("BuildImages: %v", err)
	}
	if len(f.built) != 2 || f.built[0] != testRunnerImage {
		t.Fatalf("built = %v, want the runner first then one derived image", f.built)
	}
	if !strings.HasPrefix(f.built[1], builtRepository+":") {
		t.Fatalf("second build = %q, want a content-hash tag under heracles/node", f.built[1])
	}
	want := []string{
		"building " + testRunnerImage, testRunnerImage + ": output of " + testRunnerImage, "built " + testRunnerImage,
		"building " + f.built[1], f.built[1] + ": output of " + f.built[1], "built " + f.built[1],
		"pulling alpine",
	}
	if !slices.Equal(reported, want) {
		t.Fatalf("reported = %q, want %q", reported, want)
	}
	if len(f.pulled) != 1 || f.pulled[0] != "alpine always=false" {
		t.Fatalf("pulled = %v, want the ref image pulled once, after the builds", f.pulled)
	}
}

// TestBuildImagesPullsRegistryImagesBeforeAnyNodeStarts checks every registry
// image a node runs is pulled in the image phase, under the configured pull
// policy, and that a failed pull fails the phase rather than a node's start.
func TestBuildImagesPullsRegistryImagesBeforeAnyNodeStarts(t *testing.T) {
	nodes := []schema.Node{
		{Name: "a", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "wireshark:1"}},
		{Name: "b", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "wireshark:1"}},
		{Name: "c", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "mosquitto:2"}},
	}
	f := &fakeDeployer{}
	m := testManager(f)
	m.cfg.PullAlways = true
	if err := m.BuildImages(context.Background(), nodes, quiet); err != nil {
		t.Fatalf("BuildImages: %v", err)
	}
	want := []string{"mosquitto:2 always=true", "wireshark:1 always=true"}
	slices.Sort(f.pulled)
	if strings.Join(f.pulled, ",") != strings.Join(want, ",") {
		t.Fatalf("pulled = %v, want each distinct ref once, with the pull policy: %v", f.pulled, want)
	}
	if len(f.deployed) != 0 {
		t.Fatalf("deployed = %v, want no container started by the image phase", f.deployed)
	}

	f = &fakeDeployer{pullErr: true}
	if err := testManager(f).BuildImages(context.Background(), nodes, quiet); err == nil {
		t.Fatal("BuildImages = nil, want the pull failure")
	}
}

// TestBuildImagesOneForEveryNetworkDevice checks a switch, a router, a firewall,
// a proxy and a dns node together need the network image and no other.
func TestBuildImagesOneForEveryNetworkDevice(t *testing.T) {
	f := &fakeDeployer{}
	nodes := []schema.Node{
		{Name: "switch-1", Runtime: schema.RuntimeNetwork, NetworkDevice: &schema.NetworkDeviceConfig{Mode: schema.NetworkModeSwitch}},
		{Name: "router-1", Runtime: schema.RuntimeNetwork, NetworkDevice: &schema.NetworkDeviceConfig{Mode: schema.NetworkModeRouter}},
		{Name: "firewall-1", Runtime: schema.RuntimeNetwork, NetworkDevice: &schema.NetworkDeviceConfig{Mode: schema.NetworkModeFirewall}},
		{Name: "proxy-1", Runtime: schema.RuntimeProxy},
		{Name: "dns-1", Runtime: schema.RuntimeDNS},
	}
	if err := testManager(f).BuildImages(t.Context(), nodes, quiet); err != nil {
		t.Fatalf("BuildImages: %v", err)
	}
	if !slices.Equal(f.built, []string{testNetworkImage}) || len(f.pulled) != 0 {
		t.Fatalf("built %v, pulled %v; want the network image alone", f.built, f.pulled)
	}
}

// TestBuildImagesSaysPullingOnlyWhenItPulls checks an image this host already has
// is neither pulled nor reported, unless every one is to be pulled again.
func TestBuildImagesSaysPullingOnlyWhenItPulls(t *testing.T) {
	nodes := []schema.Node{{Name: "img", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine"}}}
	for always, want := range map[bool][]string{false: nil, true: {"pulling alpine"}} {
		f := &fakeDeployer{imageID: "sha256:here"}
		m := testManager(f)
		m.cfg.PullAlways = always
		var reported []string
		if err := m.BuildImages(t.Context(), nodes, func(msg string) { reported = append(reported, msg) }); err != nil {
			t.Fatalf("BuildImages: %v", err)
		}
		if !slices.Equal(reported, want) || len(f.pulled) != len(want) {
			t.Errorf("pull always %v: reported %q, pulled %v; want %q", always, reported, f.pulled, want)
		}
	}
}

// TestBuildImagesPullsARegistryRunner checks a runner image with no build
// context is pulled for a node with no image source, never built from an
// empty context.
func TestBuildImagesPullsARegistryRunner(t *testing.T) {
	f := &fakeDeployer{}
	cfg := testManagerConfig()
	cfg.Framework[FrameworkRunner] = FrameworkImage{Ref: "registry.example/runner:1"}
	m := NewManager(f, testScenarioID, cfg)
	nodes := []schema.Node{{Name: "plc", Runtime: schema.RuntimeController, Controller: &schema.Controller{Script: "c.py"}}}
	if err := m.BuildImages(context.Background(), nodes, quiet); err != nil {
		t.Fatalf("BuildImages: %v", err)
	}
	if len(f.built) != 0 {
		t.Fatalf("built = %v, want nothing", f.built)
	}
	if want := []string{"registry.example/runner:1 always=false"}; !slices.Equal(f.pulled, want) {
		t.Fatalf("pulled = %v, want %v", f.pulled, want)
	}
}
