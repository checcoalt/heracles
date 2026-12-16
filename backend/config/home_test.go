package config

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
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
	// So does the recovery directory, outside the scenarios.
	if cfg.VCS.RecoveryDir != filepath.Join(home, "var", "recovery") {
		t.Fatalf("VCS.RecoveryDir = %q", cfg.VCS.RecoveryDir)
	}
	if info, err := os.Stat(cfg.VCS.RecoveryDir); err != nil || !info.IsDir() {
		t.Fatalf("recovery directory not created: %v", err)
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

// TestBootstrapIsNoOpOnSecondCall checks a home with every key is left as
// it is, with no backup.
func TestBootstrapIsNoOpOnSecondCall(t *testing.T) {
	frameworkRoot := newFrameworkRoot(t)
	home := filepath.Join(t.TempDir(), "heracles-home")

	if _, _, err := Bootstrap(frameworkRoot, home); err != nil {
		t.Fatalf("first Bootstrap() error = %v", err)
	}
	configPath := filepath.Join(home, "config.toml")
	before, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read bootstrapped config: %v", err)
	}

	// A second bootstrap from a different (e.g. upgraded) framework root
	// must not touch an already-bootstrapped home config that has every key.
	otherFrameworkRoot := newFrameworkRoot(t)
	if _, migration, err := Bootstrap(otherFrameworkRoot, home); err != nil || migration.Applied() {
		t.Fatalf("second Bootstrap() = %+v, %v; want no change", migration, err)
	}
	after, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config after second bootstrap: %v", err)
	}
	if string(before) != string(after) {
		t.Fatal("second Bootstrap() modified an already-bootstrapped home config.toml")
	}
	if backups, _ := filepath.Glob(configPath + ".bak-*"); len(backups) != 0 {
		t.Fatalf("a no-op bootstrap kept backups: %v", backups)
	}
}

// TestBootstrapMigratesAnOlderHome: a home bootstrapped by a version from
// before the editing keys is brought up to date by the next bootstrap --
// the keys added from the framework's config.toml, the previous file kept,
// the scenarios untouched -- and a bootstrap after that changes nothing.
func TestBootstrapMigratesAnOlderHome(t *testing.T) {
	frameworkRoot := newFrameworkRoot(t)
	home := filepath.Join(t.TempDir(), "heracles-home")
	configPath, _, err := Bootstrap(frameworkRoot, home)
	if err != nil {
		t.Fatalf("Bootstrap() error = %v", err)
	}
	current, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	// What the earlier version wrote: the same file without the two keys.
	older := regexp.MustCompile(`(?m)^\s*editing_heartbeat\s*=.*\n`).ReplaceAllString(string(current), "")
	older = regexp.MustCompile(`(?m)^\[editing\]\n(\s*unreachable_after\s*=.*\n)?`).ReplaceAllString(older, "")
	if older == string(current) {
		t.Fatal("the editing keys were not found in the bootstrapped config")
	}
	if err := os.WriteFile(configPath, []byte(older), 0o600); err != nil {
		t.Fatal(err)
	}
	demo := filepath.Join(home, "scenarios", "demo", "src", "scenario.yaml")
	demoBefore := []byte("id: demo\n")
	if err := os.MkdirAll(filepath.Dir(demo), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(demo, demoBefore, 0o644); err != nil {
		t.Fatal(err)
	}

	got, migration, err := Bootstrap(frameworkRoot, home)
	if err != nil {
		t.Fatalf("Bootstrap() of an older home: %v", err)
	}
	if got != configPath || !migration.Applied() || len(migration.Added) != 2 {
		t.Fatalf("Bootstrap() of an older home = %q, %+v", got, migration)
	}
	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("the migrated home config does not load: %v", err)
	}
	canonical, err := Load(filepath.Join(frameworkRoot, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UI.EditingHeartbeat != canonical.UI.EditingHeartbeat || cfg.Editing.UnreachableAfter != canonical.Editing.UnreachableAfter {
		t.Fatalf("migrated timings = %v/%v, want the framework's %v/%v", cfg.UI.EditingHeartbeat, cfg.Editing.UnreachableAfter, canonical.UI.EditingHeartbeat, canonical.Editing.UnreachableAfter)
	}
	// The home's own paths survived the migration.
	if cfg.Paths.ScenariosDir != filepath.Join(home, "scenarios") {
		t.Fatalf("scenarios_dir = %q after the migration", cfg.Paths.ScenariosDir)
	}
	kept, err := os.ReadFile(migration.Backup)
	if err != nil || string(kept) != older {
		t.Fatalf("backup = %v, %v; want the older file as it was", err == nil, err)
	}
	if demoAfter, err := os.ReadFile(demo); err != nil || string(demoAfter) != string(demoBefore) {
		t.Fatal("the migration touched a scenario")
	}
	if _, again, err := Bootstrap(frameworkRoot, home); err != nil || again.Applied() {
		t.Fatalf("Bootstrap() after the migration = %+v, %v; want no change", again, err)
	}
	if backups, _ := filepath.Glob(configPath + ".bak-*"); len(backups) != 1 {
		t.Fatalf("backups after two bootstraps = %v, want exactly the one of the migration", backups)
	}
}

// TestBootstrapMigratesAnOlderHomeIntoTheHomeLayout: the keys a migration
// adds to an existing home take the values a new home gets, the home's own
// directories included -- never the canonical file's bare relative paths,
// which a process started elsewhere (a container, whose working directory
// is the read-only framework checkout) could not create.
func TestBootstrapMigratesAnOlderHomeIntoTheHomeLayout(t *testing.T) {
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
	current, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	// A home from before the recovery directory and the local repository
	// roots existed: both lines gone.
	older := regexp.MustCompile(`(?m)^\s*recovery_dir\s*=.*\n`).ReplaceAllString(string(current), "")
	older = regexp.MustCompile(`(?m)^\s*local_repository_roots\s*=.*\n`).ReplaceAllString(older, "")
	if older == string(current) || strings.Contains(older, "recovery_dir") || strings.Contains(older, "local_repository_roots") {
		t.Fatal("the keys were not taken out of the bootstrapped config")
	}
	if err := os.WriteFile(configPath, []byte(older), 0o600); err != nil {
		t.Fatal(err)
	}
	// Started from a working directory that is not the home, as a container
	// is: a relative path would land there.
	t.Chdir(t.TempDir())

	_, migration, err := Bootstrap(frameworkRoot, home)
	if err != nil {
		t.Fatalf("Bootstrap() of the older home: %v", err)
	}
	if !migration.Applied() || len(migration.Added) != 2 {
		t.Fatalf("migration = %+v, want the two keys added", migration)
	}
	wantRecovery := "vcs.recovery_dir = " + strconv.Quote(filepath.Join(home, "var", "recovery"))
	wantRoots := "vcs.local_repository_roots = [" + strconv.Quote(filepath.Join(home, "repositories")) + "]"
	if migration.Added[0] != wantRoots || migration.Added[1] != wantRecovery {
		t.Fatalf("migration added %v, want %q and %q", migration.Added, wantRoots, wantRecovery)
	}
	migrated, err := Load(configPath)
	if err != nil {
		t.Fatalf("the migrated home config does not load: %v", err)
	}
	if !reflect.DeepEqual(migrated, fresh) {
		t.Fatalf("a migrated home differs from a new one:\n%+v\nwant\n%+v", migrated, fresh)
	}
	if !filepath.IsAbs(migrated.VCS.RecoveryDir) || !strings.HasPrefix(migrated.VCS.RecoveryDir, home) {
		t.Fatalf("recovery_dir = %q, want a directory of the home", migrated.VCS.RecoveryDir)
	}
}

// homeWithWorkDir bootstraps a home and rewrites its wireless.work_dir line
// to value (a TOML literal), as a home written by an earlier version or by
// hand holds it. It returns the framework root, the home and its config.
func homeWithWorkDir(t *testing.T, value string) (frameworkRoot, home, configPath string) {
	t.Helper()
	frameworkRoot = newFrameworkRoot(t)
	home = filepath.Join(t.TempDir(), "heracles-home")
	configPath, _, err := Bootstrap(frameworkRoot, home)
	if err != nil {
		t.Fatalf("Bootstrap() error = %v", err)
	}
	current, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^\s*work_dir\s*=.*$`)
	if !re.Match(current) {
		t.Fatal("the bootstrapped config has no work_dir line")
	}
	if err := os.WriteFile(configPath, re.ReplaceAll(current, []byte("work_dir = "+value)), 0o600); err != nil {
		t.Fatal(err)
	}
	return frameworkRoot, home, configPath
}

// TestBootstrapMovesTheOldRelativeWorkDirIntoTheHome: a home still holding
// the framework's relative wireless.work_dir -- which resolves against the
// working directory, the read-only checkout in a container -- gets the value
// a new home has, on its own line, with a backup kept; a second bootstrap
// changes nothing.
func TestBootstrapMovesTheOldRelativeWorkDirIntoTheHome(t *testing.T) {
	frameworkRoot, home, configPath := homeWithWorkDir(t, `"var/wireless"`)
	t.Chdir(t.TempDir())

	_, migration, err := Bootstrap(frameworkRoot, home)
	if err != nil {
		t.Fatalf("Bootstrap() of a home with the old work_dir: %v", err)
	}
	want := "wireless.work_dir = " + strconv.Quote(filepath.Join(home, "var", "wireless"))
	if len(migration.Added) != 0 || !reflect.DeepEqual(migration.Replaced, []string{want}) || migration.Backup == "" {
		t.Fatalf("migration = %+v, want only %q replaced, with a backup", migration, want)
	}
	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("the migrated home config does not load: %v", err)
	}
	if cfg.Wireless.WorkDir != filepath.Join(home, "var", "wireless") {
		t.Fatalf("Wireless.WorkDir = %q, want it in the home", cfg.Wireless.WorkDir)
	}
	if _, again, err := Bootstrap(frameworkRoot, home); err != nil || again.Applied() {
		t.Fatalf("Bootstrap() after the migration = %+v, %v; want no change", again, err)
	}
}

// TestBootstrapKeepsAWorkDirOfTheUsersOwn: an absolute work_dir, or a
// relative one other than the framework's, is the operator's choice and is
// left as it is.
func TestBootstrapKeepsAWorkDirOfTheUsersOwn(t *testing.T) {
	for name, value := range map[string]string{
		"absolute":        `"/srv/heracles/wireless"`,
		"custom relative": `"run/wifi"`,
	} {
		t.Run(name, func(t *testing.T) {
			frameworkRoot, home, configPath := homeWithWorkDir(t, value)
			before, err := os.ReadFile(configPath)
			if err != nil {
				t.Fatal(err)
			}
			if _, migration, err := Bootstrap(frameworkRoot, home); err != nil || migration.Applied() {
				t.Fatalf("Bootstrap() = %+v, %v; want no change", migration, err)
			}
			after, err := os.ReadFile(configPath)
			if err != nil || string(after) != string(before) {
				t.Fatalf("the config changed: %v", err)
			}
		})
	}
}

// TestMigrateKeepsRelativeWorkDirWithoutAHome: an explicit -config file
// knows no home, so its relative work_dir stays the working directory's.
func TestMigrateKeepsRelativeWorkDirWithoutAHome(t *testing.T) {
	path, canonical, _ := olderConfig(t, true, false)
	m, err := Migrate(path, canonical)
	if err != nil || len(m.Replaced) != 0 {
		t.Fatalf("Migrate() = %+v, %v; want nothing replaced", m, err)
	}
	cfg, err := Load(path)
	if err != nil || cfg.Wireless.WorkDir != "var/wireless" {
		t.Fatalf("Load() = %q, %v; want the relative work_dir kept", cfg.Wireless.WorkDir, err)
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

// TestBootstrapWritesNoBuildArgOverrides checks neither a new home nor the
// migration of a home that predates [deployment.build_args] gets an
// override: the canonical tables list the defaults only as comments.
func TestBootstrapWritesNoBuildArgOverrides(t *testing.T) {
	frameworkRoot := newFrameworkRoot(t)
	home := filepath.Join(t.TempDir(), "heracles-home")
	configPath, _, err := Bootstrap(frameworkRoot, home)
	if err != nil {
		t.Fatalf("Bootstrap() error = %v", err)
	}
	requireNoOverrides := func(stage string) {
		t.Helper()
		cfg, err := Load(configPath)
		if err != nil {
			t.Fatalf("%s: Load: %v", stage, err)
		}
		b := cfg.Deployment.BuildArgs
		if len(b.FRR)+len(b.OpenPLC)+len(b.Runner)+len(b.QEMU) != 0 {
			t.Fatalf("%s: build_args = %+v, want no override", stage, b)
		}
	}
	requireNoOverrides("new home")

	current, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	older := regexp.MustCompile(`(?m)^\[deployment\.build_args(\.[a-z]+)?\]\n`).ReplaceAllString(string(current), "")
	if err := os.WriteFile(configPath, []byte(older), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, migration, err := Bootstrap(frameworkRoot, home); err != nil || len(migration.Added) != 0 {
		t.Fatalf("Bootstrap(older home) = %+v, %v; want nothing added", migration, err)
	}
	requireNoOverrides("migrated home")
}

// TestBootstrapKeepsCanonicalDurationsOfACopiedConfig checks a home whose
// config is a copy of the framework's keeps every key it shares with it:
// only home directories move, never a duration a new home spells otherwise
// ("60s" there, "1m0s" in a new home's re-encoded line).
func TestBootstrapKeepsCanonicalDurationsOfACopiedConfig(t *testing.T) {
	frameworkRoot := newFrameworkRoot(t)
	home := filepath.Join(t.TempDir(), "heracles-home")
	if _, _, err := Bootstrap(frameworkRoot, home); err != nil {
		t.Fatalf("Bootstrap() error = %v", err)
	}
	canonical, err := os.ReadFile(filepath.Join(frameworkRoot, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), canonical, 0o600); err != nil {
		t.Fatal(err)
	}

	_, migration, err := Bootstrap(frameworkRoot, home)
	if err != nil {
		t.Fatalf("Bootstrap() of the copied config: %v", err)
	}
	for _, line := range migration.Replaced {
		if strings.HasPrefix(line, "orchestration.teardown_timeout") || strings.Contains(line, "_timeout =") {
			t.Fatalf("migration replaced %q, want durations left as written (all replaced: %v)", line, migration.Replaced)
		}
	}
}
