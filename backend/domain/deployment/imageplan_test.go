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

func TestImagePlanRunner(t *testing.T) {
	m := testManager(&fakeDeployer{})
	node := schema.Node{Name: "n", Runtime: schema.RuntimePlant}
	ref, build, err := m.imagePlan(node)
	if err != nil || ref != testRunnerImage || build == nil || build.ContextDir != testRunnerContext {
		t.Fatalf("runner plan wrong: ref=%q build=%+v err=%v", ref, build, err)
	}
}

func TestNodeImageRepository(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"kali", "heracles/kali"},
		{"Attacker_Node", "heracles/attacker_node"},
		{"My Node 123!", "heracles/my-node-123"},
		{"", "heracles/custom"},
	}
	for _, c := range cases {
		if got := nodeImageRepository(c.input); got != c.want {
			t.Errorf("nodeImageRepository(%q) = %q, want %q", c.input, got, c.want)
		}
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
	if !strings.HasPrefix(ref, "heracles/plc:") || build.Tag != ref {
		t.Fatalf("packages tag wrong: ref=%q", ref)
	}
	df := build.Dockerfile
	if !strings.Contains(df, "FROM "+testRunnerImage) || !strings.Contains(df, "USER root") ||
		!strings.Contains(df, "pip install --no-cache-dir numpy") || !strings.Contains(df, "USER "+runnerUser) {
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
	if !strings.HasPrefix(ref, "heracles/kali:") || build.Tag != ref {
		t.Fatalf("packages tag wrong: ref=%q", ref)
	}
	df := build.Dockerfile
	if !strings.Contains(df, "FROM kalilinux/kali-rolling:latest") ||
		!strings.Contains(df, "apt-get install -y --no-install-recommends nmap tcpdump") ||
		strings.Contains(df, "USER root") {
		t.Fatalf("base package Dockerfile wrong:\n%s", df)
	}
}

// TestImagePlanNetworkPackagesOnFRR checks a network node's packages layer with
// no base of its own builds on the FRR framework image as a plain system base:
// no switch to and from the runner's unprivileged user.
func TestImagePlanNetworkPackagesOnFRR(t *testing.T) {
	m := testManager(&fakeDeployer{})
	node := schema.Node{
		Name:    "router-1",
		Runtime: schema.RuntimeNetwork,
		Image:   &schema.ImageSource{Packages: &schema.ImagePackages{Apt: []string{"iproute2"}}},
	}
	ref, build, err := m.imagePlan(node)
	if err != nil || build == nil {
		t.Fatalf("packages plan wrong: %v", err)
	}
	if !strings.HasPrefix(ref, "heracles/router-1:") || build.Tag != ref {
		t.Fatalf("packages tag wrong: ref=%q", ref)
	}
	df := build.Dockerfile
	if !strings.HasPrefix(df, "FROM "+testFRRImage+"\n") || strings.Contains(df, "USER ") ||
		!strings.Contains(df, "apt-get install -y --no-install-recommends iproute2") {
		t.Fatalf("FRR package Dockerfile wrong:\n%s", df)
	}
}

// TestFrameworkBase checks which framework image each image source derives
// from: the runtime's own for a packages layer without a base, the runner for a
// runner runtime with no source, and none for anything that names its image.
func TestFrameworkBase(t *testing.T) {
	pkgs := func(base string) *schema.ImageSource {
		return &schema.ImageSource{Packages: &schema.ImagePackages{Base: base, Apt: []string{"x"}}}
	}
	cases := []struct {
		name    string
		runtime schema.Runtime
		image   *schema.ImageSource
		want    FrameworkImageKey
	}{
		{"network packages without base", schema.RuntimeNetwork, pkgs(""), FrameworkFRR},
		{"network packages on a base", schema.RuntimeNetwork, pkgs("debian:12-slim"), ""},
		{"network ref", schema.RuntimeNetwork, &schema.ImageSource{Ref: "alpine"}, ""},
		{"runner runtime without source", schema.RuntimePlant, nil, FrameworkRunner},
		{"runner runtime packages", schema.RuntimeController, pkgs(""), FrameworkRunner},
		{"image packages on a base", schema.RuntimeImage, pkgs("kali"), ""},
		{"image build", schema.RuntimeImage, &schema.ImageSource{Build: &schema.ImageBuild{Dockerfile: "FROM x"}}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := frameworkBase(schema.Node{Runtime: c.runtime, Image: c.image}); got != c.want {
				t.Fatalf("frameworkBase = %q, want %q", got, c.want)
			}
		})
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
		!strings.HasPrefix(ref, "heracles/a:") {
		t.Fatalf("build plan wrong: %+v err=%v", build, err)
	}
}

func TestHashedTagStableAndSensitive(t *testing.T) {
	a := hashedTag("heracles/node", "FROM x\nRUN a\n")
	if a != hashedTag("heracles/node", "FROM x\nRUN a\n") {
		t.Fatal("hashedTag not stable for equal inputs")
	}
	if a == hashedTag("heracles/node", "FROM x\nRUN b\n") {
		t.Fatal("hashedTag did not change with the Dockerfile")
	}
	if a == hashedTag("heracles/other", "FROM x\nRUN a\n") {
		t.Fatal("hashedTag did not change with the repo")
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
	if !strings.HasPrefix(f.built[1], "heracles/plc:") {
		t.Fatalf("second build = %q, want a content-hash tag under heracles/plc", f.built[1])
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
	if err := m.BuildImages(context.Background(), nodes, nil); err != nil {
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
	if err := testManager(f).BuildImages(context.Background(), nodes, nil); err == nil {
		t.Fatal("BuildImages = nil, want the pull failure")
	}
}

// TestBuildImagesFRRBeforeRoutingLayer checks the FRR framework image is built
// before a network node's packages layer that derives from it, and only when
// some node derives from it.
func TestBuildImagesFRRBeforeRoutingLayer(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	nodes := []schema.Node{
		{Name: "router-1", Runtime: schema.RuntimeNetwork,
			Image: &schema.ImageSource{Packages: &schema.ImagePackages{Apt: []string{"iproute2"}}}},
		{Name: "switch-1", Runtime: schema.RuntimeNetwork,
			Image: &schema.ImageSource{Packages: &schema.ImagePackages{Base: "debian:12-slim", Apt: []string{"iproute2"}}}},
	}
	if err := m.BuildImages(context.Background(), nodes, nil); err != nil {
		t.Fatalf("BuildImages: %v", err)
	}
	if len(f.built) != 3 || f.built[0] != testFRRImage {
		t.Fatalf("built = %v, want the FRR image first, then the two node layers", f.built)
	}
	for _, tag := range f.built {
		if tag == testRunnerImage {
			t.Fatalf("built = %v: no node derives from the runner", f.built)
		}
	}

	f = &fakeDeployer{}
	m = testManager(f)
	if err := m.BuildImages(context.Background(), nodes[1:], nil); err != nil {
		t.Fatalf("BuildImages: %v", err)
	}
	if len(f.built) != 1 || f.built[0] == testFRRImage {
		t.Fatalf("built = %v, want only the switch layer: nothing derives from FRR", f.built)
	}
}

// TestBuildImagesNilReport checks a nil report is tolerated (Deploy's own call
// TestBuildImagesNilReport checks a nil report is allowed and the images are
// still made available.
func TestBuildImagesNilReport(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	nodes := []schema.Node{{Name: "img", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine"}}}
	if err := m.BuildImages(context.Background(), nodes, nil); err != nil {
		t.Fatalf("BuildImages: %v", err)
	}
	if want := []string{"alpine always=false"}; !slices.Equal(f.pulled, want) {
		t.Fatalf("pulled = %v, want %v", f.pulled, want)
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
	if err := m.BuildImages(context.Background(), nodes, nil); err != nil {
		t.Fatalf("BuildImages: %v", err)
	}
	if len(f.built) != 0 {
		t.Fatalf("built = %v, want nothing", f.built)
	}
	if want := []string{"registry.example/runner:1 always=false"}; !slices.Equal(f.pulled, want) {
		t.Fatalf("pulled = %v, want %v", f.pulled, want)
	}
}

// TestFrameworkImagesFor checks the framework images a scenario needs are
// its runtimes' own and the bases its node images derive from, each once,
// sorted, and that an unknown runtime is an error.
func TestFrameworkImagesFor(t *testing.T) {
	nodes := []schema.Node{
		{Name: "plc", Runtime: schema.RuntimeController},
		{Name: "tank", Runtime: schema.RuntimePlant},
		{Name: "vm", Runtime: schema.RuntimeVM},
		{Name: "r1", Runtime: schema.RuntimeNetwork, Image: &schema.ImageSource{Packages: &schema.ImagePackages{Apt: []string{"tcpdump"}}}},
		{Name: "web", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "nginx:1"}},
	}
	got, err := FrameworkImagesFor(nodes)
	want := []FrameworkImageKey{FrameworkFRR, FrameworkQemu, FrameworkRunner}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("FrameworkImagesFor = %v, %v, want %v", got, err, want)
	}
	if got, err := FrameworkImagesFor(nil); err != nil || len(got) != 0 {
		t.Fatalf("FrameworkImagesFor(nil) = %v, %v, want none", got, err)
	}
	if _, err := FrameworkImagesFor([]schema.Node{{Name: "x", Runtime: "bogus"}}); err == nil {
		t.Fatal("FrameworkImagesFor accepted an unknown runtime")
	}
}
