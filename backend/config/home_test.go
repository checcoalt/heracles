package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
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
// template Open takes the defaults from) plus a custom node type example into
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

// TestOpenCreatesHomeLayout checks a new home gets its directories, the
// seeded examples, a config.toml without any key and the home's paths.
func TestOpenCreatesHomeLayout(t *testing.T) {
	frameworkRoot := newFrameworkRoot(t)
	home := filepath.Join(t.TempDir(), "heracles-home")

	file, cfg, err := Open(frameworkRoot, home)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if want := filepath.Join(home, "config.toml"); file.Path != want || body(t, want) != "" {
		t.Fatalf("Open() path = %q with %q, want %q without any key", file.Path, body(t, want), want)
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

// TestOpenReadsTheChangesOverTheDefaults checks an existing home is not
// touched and its file wins over the shipped defaults, an empty list included,
// whatever the working directory; the defaults stay as shipped, and never
// declare the host's own ports, devices and build arguments.
func TestOpenReadsTheChangesOverTheDefaults(t *testing.T) {
	root := newFrameworkRoot(t)
	shipped := filepath.Join(root, "config.toml")
	data, err := os.ReadFile(shipped)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shipped, append(data, "\n[hardware.ports]\ntheirs = \"eth9\"\n[deployment.images.network.build_args]\nFRR_VERSION = \"theirs\"\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	const changes = `
[paths]
scenarios_dir = "/srv/lab"
[deployment.images.runner.build_args]
PYTHON = "mine"
[vcs]
local_repository_roots = []
[hardware]
idle_cmd = ["tail"]
[hardware.ports]
mine = "eth1"
`
	path := filepath.Join(home, "config.toml")
	if err := os.WriteFile(path, []byte(changes), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())

	file, cfg, err := Open(root, home)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	pristine, err := homeDefaults(shipped, home)
	if err != nil || !reflect.DeepEqual(file.Defaults, pristine) {
		t.Fatalf("reading the file changed the defaults (%v):\n%+v\nwant\n%+v", err, file.Defaults, pristine)
	}
	want := *pristine
	want.Paths.ScenariosDir = "/srv/lab"
	want.Deployment.Images.Runner.BuildArgs = map[string]string{"PYTHON": "mine"}
	want.VCS.LocalRepositoryRoots = []string{}
	want.Hardware.IdleCmd, want.Hardware.Ports = []string{"tail"}, map[string]string{"mine": "eth1"}
	if !reflect.DeepEqual(*cfg, want) {
		t.Fatalf("Open = %+v\nwant %+v", *cfg, want)
	}
	files, err := os.ReadDir(home)
	if now, rerr := os.ReadFile(path); err != nil || rerr != nil || len(files) != 1 || string(now) != changes {
		t.Fatalf("the home changed: files %v, config %q (%v, %v)", files, now, err, rerr)
	}
}

// TestAFullCopyOfTheDefaultsKeepsWorking checks a home whose file sets every
// key loads as written, and that a save leaves in it only what differs.
func TestAFullCopyOfTheDefaultsKeepsWorking(t *testing.T) {
	root, home := newFrameworkRoot(t), t.TempDir()
	full, err := homeDefaults(filepath.Join(root, "config.toml"), home)
	if err != nil {
		t.Fatal(err)
	}
	full.Logging.Level = "debug"
	path := filepath.Join(home, "config.toml")
	if err := (&File{Path: path, Defaults: &AppConfig{}}).Save(full); err != nil {
		t.Fatal(err)
	}
	file, cfg, err := Open(root, home)
	if err != nil || cfg.Logging.Level != "debug" {
		t.Fatalf("Open of a full copy = %+v, %v", cfg, err)
	}
	if err := file.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if got := body(t, path); got != "[logging]\n  level = \"debug\"\n" {
		t.Fatalf("saved full copy = %q, want the one change", got)
	}
}

// TestCheckDirectories checks the directories that would stop the next start are
// refused by their key, and one to create in its parent is not.
func TestCheckDirectories(t *testing.T) {
	dir := t.TempDir()
	good := Paths{ScenariosDir: dir, NodeTypesDir: dir, CustomNodeTypesDir: dir, ProtocolTypesDir: dir, VMDir: filepath.Join(dir, "new"), TutorialsDir: dir}
	if err := good.CheckDirectories(); err != nil {
		t.Fatalf("CheckDirectories = %v, want nil", err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	unmounted := filepath.Join(dir, "disk", "scenarios")
	cases := map[string]func(*Paths){
		"paths.scenarios_dir":         func(p *Paths) { p.ScenariosDir = unmounted },
		"paths.custom_node_types_dir": func(p *Paths) { p.CustomNodeTypesDir = file },
		"paths.vm_dir":                func(p *Paths) { p.VMDir = filepath.Join(file, "vm") },
		"paths.node_types_dir":        func(p *Paths) { p.NodeTypesDir = filepath.Join(dir, "absent") },
		"paths.protocol_types_dir":    func(p *Paths) { p.ProtocolTypesDir = file },
		"paths.tutorials_dir":         func(p *Paths) { p.TutorialsDir = filepath.Join(dir, "absent") },
	}
	for key, edit := range cases {
		t.Run(key, func(t *testing.T) {
			paths := good
			edit(&paths)
			if err := paths.CheckDirectories(); err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("CheckDirectories = %v, want a refusal naming %s", err, key)
			}
		})
	}
}

// TestCheckDirectoriesRefusesWhatItCannotWrite checks a storage directory this
// user cannot write into, or create in its parent, and a dangling link are
// refused by their key, while a catalog is only read.
func TestCheckDirectoriesRefusesWhatItCannotWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	dir := t.TempDir()
	locked, link := filepath.Join(dir, "locked"), filepath.Join(dir, "link")
	if err := os.Mkdir(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "gone"), link); err != nil {
		t.Fatal(err)
	}
	good := Paths{ScenariosDir: dir, NodeTypesDir: locked, CustomNodeTypesDir: dir, ProtocolTypesDir: locked, VMDir: dir, TutorialsDir: locked}
	if err := good.CheckDirectories(); err != nil {
		t.Fatalf("CheckDirectories with read-only catalogs = %v, want nil", err)
	}
	for name, path := range map[string]string{
		"a system directory": "/etc", "not writable": locked, "missing in a parent not writable": filepath.Join(locked, "x"), "dangling link": link,
	} {
		t.Run(name, func(t *testing.T) {
			paths := good
			paths.ScenariosDir = path
			if err := paths.CheckDirectories(); err == nil || !strings.Contains(err.Error(), "config: paths.scenarios_dir: ") {
				t.Fatalf("CheckDirectories with %s = %v, want a refusal", path, err)
			}
		})
	}
}

// TestOpenWithoutExamples checks a framework root with no
// custom-node-examples/ still opens, with an empty custom directory.
func TestOpenWithoutExamples(t *testing.T) {
	root := newFrameworkRoot(t)
	if err := os.RemoveAll(filepath.Join(root, "custom-node-examples")); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(t.TempDir(), "home")
	if _, _, err := Open(root, home); err != nil {
		t.Fatalf("Open: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(home, "nodes", "custom"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("custom node types = %v, %v; want an empty directory", entries, err)
	}
}

// TestOpenFailures checks Open reports a home it cannot create, a
// framework config it cannot load, and examples it cannot copy, leaving no
// config.toml behind.
func TestOpenFailures(t *testing.T) {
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
			if _, _, err := Open(root, home); err == nil {
				t.Fatal("Open = nil error, want one")
			}
			if _, err := os.Stat(filepath.Join(home, "config.toml")); err == nil {
				t.Fatalf("a failed Open left a config.toml (%v)", err)
			}
		})
	}
}

// TestOpenKeepsTheUsersNodeTypesWhenTheConfigIsGone checks a home whose
// config.toml was deleted is recreated without overwriting a custom node type
// the user edited under an example's name.
func TestOpenKeepsTheUsersNodeTypesWhenTheConfigIsGone(t *testing.T) {
	root := newFrameworkRoot(t)
	home := t.TempDir()
	file, _, err := Open(root, home)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	edited := filepath.Join(home, "nodes", "custom", "windows.yaml")
	if err := os.WriteFile(edited, []byte("runtime: container\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file.Path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Open(root, home); err != nil {
		t.Fatalf("second Open: %v", err)
	}
	got, err := os.ReadFile(edited)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "runtime: container\n" {
		t.Fatalf("custom node type = %q, want the user's edit kept", got)
	}
}
