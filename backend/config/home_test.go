package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestHome checks the data root is $HERACLES_HOME when set, ~/.heracles
// otherwise, and an error when neither can be resolved.
func TestHome(t *testing.T) {
	cases := []struct {
		name, env, userHome, want string
		wantErr                   bool
	}{
		{name: "environment override", env: "/srv/heracles", userHome: "/home/op", want: "/srv/heracles"},
		{name: "under the user home", userHome: "/home/op", want: "/home/op/.heracles"},
		{name: "no user home", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(heraclesHomeEnv, tc.env)
			t.Setenv("HOME", tc.userHome)
			home, err := Home()
			if home != tc.want || (err != nil) != tc.wantErr {
				t.Fatalf("Home() = %q, %v; want %q (error %v)", home, err, tc.want, tc.wantErr)
			}
		})
	}
}

// TestInHome checks a relative directory moves under the home and an
// absolute or empty one is kept.
func TestInHome(t *testing.T) {
	for dir, want := range map[string]string{
		"var/recovery": "/h/var/recovery",
		"/data/x":      "/data/x",
		"":             "",
	} {
		if got := inHome("/h", dir); got != want {
			t.Errorf("inHome(/h, %q) = %q, want %q", dir, got, want)
		}
	}
}

// newFrameworkRoot copies the repository's own config.toml (the real
// template Bootstrap seeds a home from) plus a custom node type example into
// a temp dir, standing in for a real Heracles checkout.
func newFrameworkRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	data, err := os.ReadFile(filepath.Join("..", "..", "config.toml"))
	if err != nil {
		t.Fatalf("read repository config.toml: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "config.toml"), data, 0o644); err != nil {
		t.Fatalf("write framework config.toml: %v", err)
	}
	examplesDir := filepath.Join(root, "custom-node-examples")
	if err := os.MkdirAll(examplesDir, 0o755); err != nil {
		t.Fatalf("create custom node examples dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(examplesDir, "windows.yaml"), []byte("runtime: vm\n"), 0o644); err != nil {
		t.Fatalf("write custom node example: %v", err)
	}
	return root
}

// TestBootstrapCreatesHomeLayout checks a new home gets its directories, the
// seeded examples and a config.toml with the home's paths resolved.
func TestBootstrapCreatesHomeLayout(t *testing.T) {
	frameworkRoot := newFrameworkRoot(t)
	home := filepath.Join(t.TempDir(), "heracles-home")

	configPath, _, err := Bootstrap(frameworkRoot, home)
	if err != nil {
		t.Fatalf("Bootstrap() error = %v", err)
	}
	wantConfigPath := filepath.Join(home, "config.toml")
	if configPath != wantConfigPath {
		t.Fatalf("Bootstrap() configPath = %q, want %q", configPath, wantConfigPath)
	}

	for _, dir := range []string{
		filepath.Join(home, "scenarios"),
		filepath.Join(home, "nodes", "custom"),
		filepath.Join(home, "vm"),
	} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Fatalf("expected directory %q to exist, err = %v", dir, err)
		}
	}

	if _, err := os.Stat(filepath.Join(home, "nodes", "custom", "windows.yaml")); err != nil {
		t.Fatalf("expected custom node type example to be seeded: %v", err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load(bootstrapped config) error = %v", err)
	}
	if cfg.Paths.ScenariosDir != filepath.Join(home, "scenarios") {
		t.Fatalf("Paths.ScenariosDir = %q", cfg.Paths.ScenariosDir)
	}
	if cfg.Paths.CustomNodeTypesDir != filepath.Join(home, "nodes", "custom") {
		t.Fatalf("Paths.CustomNodeTypesDir = %q", cfg.Paths.CustomNodeTypesDir)
	}
	if cfg.Paths.VMDir != filepath.Join(home, "vm") {
		t.Fatalf("Paths.VMDir = %q", cfg.Paths.VMDir)
	}
	if cfg.Management.UploadDir != filepath.Join(home, "uploads") {
		t.Fatalf("Management.UploadDir = %q", cfg.Management.UploadDir)
	}
	// A relative repository root follows the home, and is created so the
	// operator can see where a local repository goes.
	if len(cfg.VCS.LocalRepositoryRoots) != 1 || cfg.VCS.LocalRepositoryRoots[0] != filepath.Join(home, "repositories") {
		t.Fatalf("VCS.LocalRepositoryRoots = %v", cfg.VCS.LocalRepositoryRoots)
	}
	if info, err := os.Stat(filepath.Join(home, "repositories")); err != nil || !info.IsDir() {
		t.Fatalf("repositories root not created: %v", err)
	}
	// The wireless daemons' work directory is written by the server too, so
	// it lives in the home, never in the working directory (the read-only
	// framework checkout, in a container).
	if cfg.Wireless.WorkDir != filepath.Join(home, "var", "wireless") {
		t.Fatalf("Wireless.WorkDir = %q, want it in the home", cfg.Wireless.WorkDir)
	}
	// NodeTypesDir and ProtocolTypesDir stay framework-relative, untouched.
	if cfg.Paths.NodeTypesDir != "nodes" {
		t.Fatalf("Paths.NodeTypesDir = %q, want unchanged \"nodes\"", cfg.Paths.NodeTypesDir)
	}
	if cfg.Paths.ProtocolTypesDir != "protocols" {
		t.Fatalf("Paths.ProtocolTypesDir = %q, want unchanged \"protocols\"", cfg.Paths.ProtocolTypesDir)
	}
}

// TestCopyFilePreservesMode checks a seeded file keeps the source's
// permission bits (in particular, the executable bit) instead of always
// landing at os.Create's default mode.
// TestCopyFilePreservesMode checks a seeded file keeps its source's mode.
func TestCopyFilePreservesMode(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.sh")
	if err := os.WriteFile(src, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write src: %v", err)
	}
	dst := filepath.Join(dir, "dst.sh")
	if err := copyFile(src, dst); err != nil {
		t.Fatalf("copyFile: %v", err)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatalf("stat dst: %v", err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("dst mode = %v, want 0755", info.Mode().Perm())
	}
}

// TestCopyDirRefusesSymlink checks a symlink under a seeded tree is refused
// rather than followed -- it has no legitimate use in framework example
// content and could otherwise smuggle content from outside the tree.
func TestCopyDirRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatalf("create src: %v", err)
	}
	target := filepath.Join(dir, "outside.txt")
	if err := os.WriteFile(target, []byte("secret"), 0o644); err != nil {
		t.Fatalf("write link target: %v", err)
	}
	if err := os.Symlink(target, filepath.Join(src, "link.txt")); err != nil {
		t.Skipf("symlinks not supported in this environment: %v", err)
	}
	if err := copyDir(src, dst); err == nil {
		t.Fatal("copyDir followed a symlink instead of refusing it")
	}
}

// TestBootstrapLeavesAnExistingHomeAlone checks a home written by an older
// version, its config.toml lacking keys, is not touched: what it lacks comes
// from the framework with the home's layout, whatever the working directory.
func TestBootstrapLeavesAnExistingHomeAlone(t *testing.T) {
	frameworkRoot := newFrameworkRoot(t)
	home := filepath.Join(t.TempDir(), "heracles-home")
	configPath, _, err := Bootstrap(frameworkRoot, home)
	if err != nil {
		t.Fatalf("Bootstrap() error = %v", err)
	}
	fresh, err := Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	older := "[paths]\nscenarios_dir = \"/srv/lab\"\n"
	if err := os.WriteFile(configPath, []byte(older), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())

	got, defaults, err := Bootstrap(frameworkRoot, home)
	if err != nil || got != configPath {
		t.Fatalf("Bootstrap() of the older home = %q, %v", got, err)
	}
	cfg, err := LoadOver(got, *defaults)
	if err != nil {
		t.Fatalf("LoadOver: %v", err)
	}
	fresh.Paths.ScenariosDir = "/srv/lab"
	// The inventories it does not declare are nil, those of a saved file empty
	fresh.Hardware.Ports, fresh.Hardware.Devices, fresh.Deployment.BuildArgs = nil, nil, BuildArgs{}
	if !reflect.DeepEqual(cfg, fresh) {
		t.Fatalf("an older home differs from a new one:\n%+v\nwant\n%+v", cfg, fresh)
	}
	files, err := filepath.Glob(filepath.Join(home, "config.toml*"))
	if now, rerr := os.ReadFile(configPath); err != nil || rerr != nil || len(files) != 1 || string(now) != older {
		t.Fatalf("the home changed: files %v, config %q (%v, %v)", files, now, err, rerr)
	}
}

// TestBootstrapWithoutExamples checks a framework root with no
// custom-node-examples/ still bootstraps, with an empty custom directory.
func TestBootstrapWithoutExamples(t *testing.T) {
	root := newFrameworkRoot(t)
	if err := os.RemoveAll(filepath.Join(root, "custom-node-examples")); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(t.TempDir(), "home")
	if _, _, err := Bootstrap(root, home); err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(home, "nodes", "custom"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("custom node types = %v, %v; want an empty directory", entries, err)
	}
}

// TestBootstrapFailures checks Bootstrap reports a home it cannot create, a
// framework config it cannot load, and examples it cannot copy, leaving no
// config.toml behind.
func TestBootstrapFailures(t *testing.T) {
	cases := map[string]func(t *testing.T) (root, home string){
		"home under a file": func(t *testing.T) (string, string) {
			file := filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(file, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			return newFrameworkRoot(t), filepath.Join(file, "home")
		},
		"no framework config": func(t *testing.T) (string, string) {
			return t.TempDir(), filepath.Join(t.TempDir(), "home")
		},
		"a symlink among the examples": func(t *testing.T) (string, string) {
			root := newFrameworkRoot(t)
			if err := os.Symlink("/etc/hostname", filepath.Join(root, "custom-node-examples", "link.yaml")); err != nil {
				t.Skipf("symlinks not supported: %v", err)
			}
			return root, filepath.Join(t.TempDir(), "home")
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			root, home := setup(t)
			if _, _, err := Bootstrap(root, home); err == nil {
				t.Fatal("Bootstrap = nil error, want one")
			}
			if _, err := os.Stat(filepath.Join(home, "config.toml")); err == nil {
				t.Fatalf("a failed Bootstrap left a config.toml (%v)", err)
			}
		})
	}
}

// TestBootstrapKeepsTheUsersNodeTypesWhenTheConfigIsGone checks a home whose
// config.toml was deleted is recreated without overwriting a custom node type
// the user edited under an example's name.
func TestBootstrapKeepsTheUsersNodeTypesWhenTheConfigIsGone(t *testing.T) {
	root := newFrameworkRoot(t)
	home := t.TempDir()
	configPath, _, err := Bootstrap(root, home)
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	edited := filepath.Join(home, "nodes", "custom", "windows.yaml")
	if err := os.WriteFile(edited, []byte("runtime: container\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(configPath); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Bootstrap(root, home); err != nil {
		t.Fatalf("second Bootstrap: %v", err)
	}
	got, err := os.ReadFile(edited)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "runtime: container\n" {
		t.Fatalf("custom node type = %q, want the user's edit kept", got)
	}
}
