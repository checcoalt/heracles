package deployment

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"heracles/backend/schema"
)

// TestParseDockerfileArgs checks the ARG forms a Dockerfile may use.
func TestParseDockerfileArgs(t *testing.T) {
	cases := []struct {
		name, dockerfile string
		want             []DockerfileArg
	}{
		{"none", "FROM scratch\nRUN true\n", nil},
		{"default", "ARG A=1\nFROM scratch", []DockerfileArg{{Name: "A", Default: "1", HasDefault: true}}},
		{"no default", "ARG A\n", []DockerfileArg{{Name: "A"}}},
		{"empty default", "ARG A=\n", []DockerfileArg{{Name: "A", HasDefault: true}}},
		{"quoted defaults", "ARG A=\"x y\"\nARG B='z'\n", []DockerfileArg{{Name: "A", Default: "x y", HasDefault: true}, {Name: "B", Default: "z", HasDefault: true}}},
		{"several on one line", "ARG A=1 B\n", []DockerfileArg{{Name: "A", Default: "1", HasDefault: true}, {Name: "B"}}},
		{"lower-case instruction", "arg A=1\n", []DockerfileArg{{Name: "A", Default: "1", HasDefault: true}}},
		{"redeclared in a stage keeps the global default", "ARG A=1\nFROM x\nARG A\n", []DockerfileArg{{Name: "A", Default: "1", HasDefault: true}}},
		{"default given after a bare declaration", "ARG A\nARG A=2\n", []DockerfileArg{{Name: "A", Default: "2", HasDefault: true}}},
		{"comment skipped", "# ARG A=1\n", nil},
		{"continuation joined", "ARG A=1 \\\n    B=2\n", []DockerfileArg{{Name: "A", Default: "1", HasDefault: true}, {Name: "B", Default: "2", HasDefault: true}}},
		{"ARG inside a RUN line ignored", "RUN echo ARG A=1\n", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseDockerfileArgs(strings.NewReader(tc.dockerfile))
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseDockerfileArgs = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

// buildContext writes dockerfile into a fresh build context and returns it.
func buildContext(t *testing.T, dockerfile string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(dockerfile), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestResolveBuildArgs checks each ARG gets its effective value, overrides
// are marked, and an override the Dockerfile lacks is listed last.
func TestResolveBuildArgs(t *testing.T) {
	img := FrameworkImage{
		Ref:        "heracles/frr:test",
		ContextDir: buildContext(t, "ARG B=2\nARG A=1\nARG C\nFROM scratch\n"),
		BuildArgs:  map[string]string{"A": "9", "Z": "x", "Y": "y"},
	}
	got, err := img.ResolveBuildArgs()
	if err != nil {
		t.Fatal(err)
	}
	want := []BuildArg{
		{Name: "B", Value: "2", Default: "2", HasDefault: true, Declared: true},
		{Name: "A", Value: "9", Default: "1", HasDefault: true, Overridden: true, Declared: true},
		{Name: "C", Declared: true},
		{Name: "Y", Value: "y", Overridden: true},
		{Name: "Z", Value: "x", Overridden: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ResolveBuildArgs = %+v, want %+v", got, want)
	}
}

// TestResolveBuildArgsWithoutContextOrDockerfile checks a pulled image has
// no build arguments and an unreadable Dockerfile is an error.
func TestResolveBuildArgsWithoutContextOrDockerfile(t *testing.T) {
	if got, err := (FrameworkImage{Ref: "alpine"}).ResolveBuildArgs(); got != nil || err != nil {
		t.Fatalf("ResolveBuildArgs(no context) = %v, %v; want none", got, err)
	}
	missing := FrameworkImage{Ref: "x", ContextDir: t.TempDir(), Dockerfile: "sub/Dockerfile"}
	if _, err := missing.ResolveBuildArgs(); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "sub/Dockerfile") {
		t.Fatalf("ResolveBuildArgs(missing) = %v, want not-exist naming the Dockerfile", err)
	}
}

// TestCheckBuildArgs checks only an override naming no ARG is refused, the
// message naming it and the declared ARGs, and no override reads nothing.
func TestCheckBuildArgs(t *testing.T) {
	dir := buildContext(t, "ARG FRR_VERSION=1\nARG FRR_COMMIT=c\n")
	if err := (FrameworkImage{Ref: "r", ContextDir: dir, BuildArgs: map[string]string{"FRR_VERSION": "2"}}).CheckBuildArgs(); err != nil {
		t.Fatalf("CheckBuildArgs(declared) = %v", err)
	}
	err := FrameworkImage{Ref: "r", ContextDir: dir, BuildArgs: map[string]string{"FRR_VERSON": "2"}}.CheckBuildArgs()
	if err == nil || !strings.Contains(err.Error(), "FRR_VERSON") || !strings.Contains(err.Error(), "FRR_VERSION, FRR_COMMIT") {
		t.Fatalf("CheckBuildArgs(undeclared) = %v, want an error naming it and the declared ARGs", err)
	}
	if err := (FrameworkImage{Ref: "r", ContextDir: "/nonexistent"}).CheckBuildArgs(); err != nil {
		t.Fatalf("CheckBuildArgs(no overrides) = %v, want nil without reading", err)
	}
}

// TestBuildImagesPassesOverridesAndRefusesUndeclared checks a framework
// image is built with its overrides, and an override its Dockerfile does not
// declare fails before anything is built.
func TestBuildImagesPassesOverridesAndRefusesUndeclared(t *testing.T) {
	node := schema.Node{Name: "r1", Runtime: schema.RuntimeNetwork,
		Image: &schema.ImageSource{Packages: &schema.ImagePackages{Apt: []string{"iproute2"}}}}
	dir := buildContext(t, "ARG FRR_VERSION=frr-1\nFROM scratch\n")

	cfg := testManagerConfig()
	cfg.Framework[FrameworkFRR] = FrameworkImage{Ref: testFRRImage, ContextDir: dir, BuildArgs: map[string]string{"FRR_VERSION": "frr-2"}}
	f := &fakeDeployer{}
	if err := NewManager(f, testScenarioID, cfg).BuildImages(context.Background(), []schema.Node{node}, nil); err != nil {
		t.Fatalf("BuildImages: %v", err)
	}
	if f.buildSpecs[0].Tag != testFRRImage || !reflect.DeepEqual(f.buildSpecs[0].Args, map[string]string{"FRR_VERSION": "frr-2"}) {
		t.Fatalf("first build = %+v, want the FRR image with its override", f.buildSpecs[0])
	}

	cfg.Framework[FrameworkFRR] = FrameworkImage{Ref: testFRRImage, ContextDir: dir, BuildArgs: map[string]string{"FRR_VERSON": "frr-2"}}
	f = &fakeDeployer{}
	err := NewManager(f, testScenarioID, cfg).BuildImages(context.Background(), []schema.Node{node}, nil)
	if err == nil || !strings.Contains(err.Error(), "FRR_VERSON") || len(f.built) != 0 {
		t.Fatalf("BuildImages(undeclared) = %v, built %v; want a refusal before any build", err, f.built)
	}
}

// TestOpenPLCCompilerRefusesUndeclaredBuildArg checks a compile fails before
// building or running anything when an override names no ARG.
func TestOpenPLCCompilerRefusesUndeclaredBuildArg(t *testing.T) {
	f := &fakeDeployer{}
	image := FrameworkImage{Ref: testOpenPLCImage, ContextDir: buildContext(t, "ARG UV_IMAGE=uv\n"), BuildArgs: map[string]string{"NOPE": "x"}}
	_, err := NewOpenPLCCompiler(f, image, time.Second, testOpenPLCProjectMaxBytes, 512, 20).Compile(context.Background(), []byte("project"))
	if err == nil || !strings.Contains(err.Error(), "NOPE") || len(f.built) != 0 || len(f.deployed) != 0 {
		t.Fatalf("Compile = %v, built %v, deployed %d; want a refusal first", err, f.built, len(f.deployed))
	}
}

// repoRoot is the repository root, three levels above this package.
var repoRoot = filepath.Join("..", "..", "..")

// buildArgImages names each [deployment.build_args.<image>] table and the
// [deployment] keys of its build context and Dockerfile.
var buildArgImages = []struct{ table, contextKey, dockerfileKey string }{
	{"frr", "frr_context", ""},
	{"openplc", "openplc_context", "openplc_dockerfile"},
	{"runner", "runner_context", ""},
	{"qemu", "qemu_context", ""},
}

// canonicalDefaults returns, for the build_args tables of the checkout's
// config.toml, the commented "# NAME = "value"" lines, the [deployment]
// string keys, and every uncommented line setting an override.
func canonicalDefaults(t *testing.T) (tables map[string]map[string]string, deployment map[string]string, overrides []string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	header := regexp.MustCompile(`^\[([a-z_.]+)\]`)
	commented := regexp.MustCompile(`^#\s*([A-Z][A-Z0-9_]*)\s*=\s*"(.*)"\s*$`)
	key := regexp.MustCompile(`^([a-z_]+)\s*=\s*"(.*)"\s*$`)
	override := regexp.MustCompile(`^"?[A-Za-z0-9_-]+"?\s*=`)
	tables = map[string]map[string]string{}
	deployment = map[string]string{}
	section := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if m := header.FindStringSubmatch(line); m != nil {
			section = m[1]
			continue
		}
		if image, ok := strings.CutPrefix(section, "deployment.build_args."); ok {
			if tables[image] == nil {
				tables[image] = map[string]string{}
			}
			if m := commented.FindStringSubmatch(line); m != nil {
				tables[image][m[1]] = m[2]
			}
			if override.MatchString(line) {
				overrides = append(overrides, image+": "+line)
			}
			continue
		}
		if m := key.FindStringSubmatch(line); section == "deployment" && m != nil {
			deployment[m[1]] = m[2]
		}
	}
	return tables, deployment, overrides
}

// documentedArgs returns the ARG names the build_args table of
// docs/config-reference.md lists for each image.
func documentedArgs(t *testing.T) map[string][]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot, "docs", "config-reference.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(data), "### `[deployment.build_args.<image>]`")
	if !ok {
		t.Fatal("docs/config-reference.md has no build_args section")
	}
	section, _, _ = strings.Cut(section, "\n#")
	row := regexp.MustCompile("^\\| `([a-z]+)` \\| (.*) \\|$")
	name := regexp.MustCompile("`([A-Z][A-Z0-9_]*)`")
	out := map[string][]string{}
	for _, line := range strings.Split(section, "\n") {
		m := row.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		out[m[1]] = []string{}
		for _, n := range name.FindAllStringSubmatch(m[2], -1) {
			out[m[1]] = append(out[m[1]], n[1])
		}
	}
	return out
}

// TestCanonicalBuildArgsMatchTheDockerfiles checks the checkout's config.toml
// lists, commented out, every ARG default of each runner Dockerfile and no
// other, with the same value, sets no override, and that the configuration
// reference names the same ARGs.
func TestCanonicalBuildArgsMatchTheDockerfiles(t *testing.T) {
	tables, deployment, overrides := canonicalDefaults(t)
	if len(overrides) > 0 {
		t.Errorf("config.toml sets build argument overrides %v; the checkout's tables stay empty", overrides)
	}
	documented := documentedArgs(t)
	for _, image := range buildArgImages {
		t.Run(image.table, func(t *testing.T) {
			img := FrameworkImage{Ref: image.table, ContextDir: filepath.Join(repoRoot, deployment[image.contextKey])}
			if image.dockerfileKey != "" {
				img.Dockerfile = deployment[image.dockerfileKey]
			}
			args, err := img.ResolveBuildArgs()
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]string{}
			var names []string
			for _, a := range args {
				if a.HasDefault {
					want[a.Name] = a.Default
					names = append(names, a.Name)
				}
			}
			if got := tables[image.table]; !reflect.DeepEqual(got, want) {
				t.Errorf("config.toml [deployment.build_args.%s] comments = %v, want the Dockerfile defaults %v", image.table, got, want)
			}
			if got := documented[image.table]; !sameNames(got, names) {
				t.Errorf("docs/config-reference.md lists %v for %s, want %v", got, image.table, names)
			}
		})
	}
}

// sameNames reports whether a and b hold the same names, in any order.
func sameNames(a, b []string) bool {
	set := map[string]int{}
	for _, n := range a {
		set[n]++
	}
	for _, n := range b {
		set[n]--
	}
	for _, c := range set {
		if c != 0 {
			return false
		}
	}
	return len(a) == len(b)
}

// TestBuildScriptDefaultsMatchTheDockerfiles checks the libiec61850 pins
// node-runner/iec61850/build.sh falls back to equal the ARG defaults of both
// Dockerfiles that run it.
func TestBuildScriptDefaultsMatchTheDockerfiles(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRoot, "runners", "node-runner", "iec61850", "build.sh"))
	if err != nil {
		t.Fatal(err)
	}
	fallback := regexp.MustCompile(`(?m)^([A-Z][A-Z0-9_]*)=\$\{[A-Z0-9_]+:-([^}]*)\}$`)
	script := map[string]string{}
	for _, m := range fallback.FindAllStringSubmatch(string(data), -1) {
		script[m[1]] = m[2]
	}
	if len(script) == 0 {
		t.Fatal("build.sh declares no NAME=${NAME:-default} fallbacks")
	}
	for _, dockerfile := range []string{"node-runner/Dockerfile", "openplc-runner/Dockerfile"} {
		args, err := FrameworkImage{Ref: dockerfile, ContextDir: filepath.Join(repoRoot, "runners"), Dockerfile: dockerfile}.ResolveBuildArgs()
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range args {
			if want, ok := script[a.Name]; ok && a.Default != want {
				t.Errorf("%s: ARG %s=%s, build.sh falls back to %s", dockerfile, a.Name, a.Default, want)
			}
		}
	}
}
