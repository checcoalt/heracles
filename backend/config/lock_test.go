package config

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestSaveCannotEnterTheMigrationReadReplaceWindow reproduces a writer trying
// to enter after the migrator's final read, before its replacement. The lock
// is held across both, so the writer refuses rather than losing its update.
func TestSaveCannotEnterTheMigrationReadReplaceWindow(t *testing.T) {
	path, canonical, original := olderConfig(t, true, true)
	lock, err := lockConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.file.Close() })
	cfg, err := Load(canonical)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Logging.Level = "debug"
	checked, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// This writer starts strictly after the read, without a timing assumption.
	result := make(chan error, 1)
	go func() { result <- Save(path, cfg) }()
	if err := <-result; !errors.Is(err, errConfigBusy) {
		t.Fatalf("Save between read and replacement = %v, want errConfigBusy", err)
	}
	// Continue the actual migration transaction. The competing writer never
	// changed the original, and the lock still covers the final replacement.
	keys, lines, err := canonicalKeys(canonical, nil)
	if err != nil {
		t.Fatal(err)
	}
	missing, md, err := missingKeys(checked, keys)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := insertKeys(checked, md, missing, lines)
	if err != nil {
		t.Fatal(err)
	}
	if err := replaceFile(path, original, candidate, 0o600); err != nil {
		t.Fatal(err)
	}
	// Atomic rename changed the config inode, but not the lock's identity.
	if _, err := lockConfig(path); !errors.Is(err, errConfigBusy) {
		t.Fatalf("second lock after replacement = %v, want errConfigBusy", err)
	}
	if err := lock.file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, cfg); err != nil {
		t.Fatalf("retry after migration completed: %v", err)
	}
	saved, err := Load(path)
	if err != nil || saved.Logging.Level != "debug" {
		t.Fatalf("the retried update was lost: %v, %v", saved, err)
	}
}

// TestConfigWritersObserveTheSameCrossProcessLock checks writers in two processes contend for the same lock.
func TestConfigWritersObserveTheSameCrossProcessLock(t *testing.T) {
	path, canonical, original := olderConfig(t, true, true)
	lock, err := lockConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.file.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConfigWriterProcess$", "-test.v")
	cmd.Env = append(os.Environ(), "HERACLES_CONFIG_LOCK_TEST_PATH="+path, "HERACLES_CONFIG_LOCK_TEST_CANONICAL="+canonical)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("independent writer process: %v\n%s", err, output)
	}
	requireUntouched(t, path, original)
	if err := lock.file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(path, canonical); err != nil {
		t.Fatalf("migration after the lock was released: %v", err)
	}
}

// TestConfigWriterProcess is invoked in an independent process so a mutex
// alone cannot satisfy the cross-process exclusion test.
func TestConfigWriterProcess(t *testing.T) {
	path := os.Getenv("HERACLES_CONFIG_LOCK_TEST_PATH")
	if path == "" {
		return
	}
	canonical := os.Getenv("HERACLES_CONFIG_LOCK_TEST_CANONICAL")
	cfg, err := Load(canonical)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(path, cfg); !errors.Is(err, errConfigBusy) {
		t.Fatalf("Save = %v, want errConfigBusy", err)
	}
	if _, err := Migrate(path, canonical); !errors.Is(err, errConfigBusy) {
		t.Fatalf("Migrate = %v, want errConfigBusy", err)
	}
	if _, _, err := Bootstrap(filepath.Dir(canonical), filepath.Dir(path)); !errors.Is(err, errConfigBusy) {
		t.Fatalf("Bootstrap = %v, want errConfigBusy", err)
	}
}

// TestBootstrapLocksBeforeCreatingAnAbsentConfiguration checks Bootstrap takes the lock before creating a missing configuration.
func TestBootstrapLocksBeforeCreatingAnAbsentConfiguration(t *testing.T) {
	root := newFrameworkRoot(t)
	home := t.TempDir()
	path := filepath.Join(home, "config.toml")
	lock, err := lockConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.file.Close() })
	if _, _, err := Bootstrap(root, home); !errors.Is(err, errConfigBusy) {
		t.Fatalf("Bootstrap = %v, want errConfigBusy", err)
	}
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 1 || entries[0].Name() != "config.toml.lock" {
		t.Fatalf("a refused bootstrap created home data: %v, %v", entries, err)
	}
	if err := lock.file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Bootstrap(root, home); err != nil {
		t.Fatalf("bootstrap after release: %v", err)
	}
}

// TestConfigurationAliasesUseTheSameLockAndKeepTheSymlink checks symlinked paths to one configuration share its lock and keep the link.
func TestConfigurationAliasesUseTheSameLockAndKeepTheSymlink(t *testing.T) {
	path, canonical, _ := olderConfig(t, true, true)
	dirAlias := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(filepath.Dir(path), dirAlias); err != nil {
		t.Fatal(err)
	}
	fileAlias := filepath.Join(t.TempDir(), "config.toml")
	if err := os.Symlink(path, fileAlias); err != nil {
		t.Fatal(err)
	}
	lock, err := lockConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.file.Close() })
	cfg, err := Load(canonical)
	if err != nil {
		t.Fatal(err)
	}
	for _, alias := range []string{filepath.Join(dirAlias, "config.toml"), fileAlias} {
		if err := Save(alias, cfg); !errors.Is(err, errConfigBusy) {
			t.Fatalf("Save(%q) = %v, want errConfigBusy", alias, err)
		}
		if _, err := Migrate(alias, canonical); !errors.Is(err, errConfigBusy) {
			t.Fatalf("Migrate(%q) = %v, want errConfigBusy", alias, err)
		}
	}
	if err := lock.file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(fileAlias, canonical); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(fileAlias); err != nil || target != path {
		t.Fatalf("migration replaced the symlink: %q, %v", target, err)
	}
	if err := Save(fileAlias, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Readlink(fileAlias); err != nil {
		t.Fatalf("Save replaced the symlink: %v", err)
	}
}

// TestMigrationFailureReleasesTheConfigurationLock checks a failed migration releases the lock.
func TestMigrationFailureReleasesTheConfigurationLock(t *testing.T) {
	path, _, original := olderConfig(t, true, true)
	if _, err := Migrate(path, filepath.Join(t.TempDir(), "absent.toml")); err == nil {
		t.Fatal("migration without a canonical file succeeded")
	}
	requireUntouched(t, path, original)
	cfg, err := Parse(repoConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(path, cfg); err != nil {
		t.Fatalf("failed migration kept the lock: %v", err)
	}
}

// TestConfigLockRefusesUnsafeSidecarsAndDanglingConfigLinks checks lockConfig refuses a non-regular sidecar and a dangling config link.
func TestConfigLockRefusesUnsafeSidecarsAndDanglingConfigLinks(t *testing.T) {
	path, canonical, original := olderConfig(t, true, true)
	foreign := filepath.Join(t.TempDir(), "foreign")
	content := []byte("untouched")
	if err := os.WriteFile(foreign, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreign, path+".lock"); err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(path, canonical); err == nil {
		t.Fatal("migration followed a symlink sidecar")
	}
	got, err := os.ReadFile(foreign)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("the foreign file changed: %q, %v", got, err)
	}
	requireUntouched(t, path, original)
	dangling := filepath.Join(t.TempDir(), "config.toml")
	if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), dangling); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(canonical)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(dangling, cfg); err == nil {
		t.Fatal("Save replaced a dangling config symlink")
	}
	if _, err := os.Readlink(dangling); err != nil {
		t.Fatal("the dangling symlink was removed")
	}
}
