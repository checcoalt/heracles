package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// canonicalConfig parses the repository's config.toml.
func canonicalConfig(t *testing.T) *AppConfig {
	t.Helper()
	cfg := &AppConfig{}
	if err := load(filepath.Join("..", "..", "config.toml"), cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

// body returns the file at path without the header Save opens it with.
func body(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text, ok := strings.CutPrefix(string(data), fileHeader)
	if !ok {
		t.Fatalf("saved file does not open with the header:\n%s", data)
	}
	return text
}

// TestSaveWritesOnlyTheChanges checks a file holds the values that differ from
// the defaults and nothing else, a cleared list included, and that a value put
// back to its default leaves it.
func TestSaveWritesOnlyTheChanges(t *testing.T) {
	file := &File{Path: filepath.Join(t.TempDir(), "config.toml"), Defaults: canonicalConfig(t)}
	cfg := canonicalConfig(t)
	if err := file.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if got := body(t, file.Path); got != "" {
		t.Fatalf("unchanged configuration saved as %q, want no key", got)
	}
	for path, value := range map[string]string{
		"logging.level": "debug", "deployment.stop_timeout": "9s", "deployment.dns_blackhole": "192.0.2.9",
		"hardware.ports.uplink-a": "enp3s0", "deployment.images.network.build_args.FRR_VERSION": "2",
	} {
		if err := SetPath(cfg, path, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := SetListPath(cfg, "vcs.local_repository_roots", nil); err != nil {
		t.Fatal(err)
	}
	if err := file.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	const want = `[deployment]
  dns_blackhole = "192.0.2.9"
  stop_timeout = "9s"
  [deployment.images]
    [deployment.images.network]
      [deployment.images.network.build_args]
        FRR_VERSION = "2"

[hardware]
  [hardware.ports]
    uplink-a = "enp3s0"

[logging]
  level = "debug"

[vcs]
  local_repository_roots = []
`
	if got := body(t, file.Path); got != want {
		t.Fatalf("saved file:\n%s\nwant:\n%s", got, want)
	}
	if err := SetPath(cfg, "logging.level", "info"); err != nil {
		t.Fatal(err)
	}
	if err := file.Save(cfg); err != nil || strings.Contains(body(t, file.Path), "logging") {
		t.Fatalf("a value back to its default is still in the file (%v)", err)
	}
}

// TestSaveRoundTrips checks every key, changed from its default, loads back
// equal.
func TestSaveRoundTrips(t *testing.T) {
	cfg := canonicalConfig(t)
	cfg.Hardware.Ports = map[string]string{"uplink.a": "enp3s0"}
	cfg.Hardware.Devices = map[string]string{"mcu-a": "/dev/ttyACM0"}
	// Over other defaults, every key is a change
	file := &File{Path: filepath.Join(t.TempDir(), "config.toml"), Defaults: &AppConfig{}}
	if err := file.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got := &AppConfig{}
	if err := load(file.Path, got); err != nil {
		t.Fatalf("load(saved): %v", err)
	}
	wantValues, wantLists := Flatten(cfg)
	values, lists := Flatten(got)
	if !reflect.DeepEqual(values, wantValues) {
		t.Fatalf("round trip changed the values:\ngot  %v\nwant %v", values, wantValues)
	}
	for path, items := range wantLists {
		if !slices.Equal(lists[path], items) {
			t.Errorf("round trip changed %s: %v, want %v", path, lists[path], items)
		}
	}
}

// TestSaveFileMode checks a new file is private and an existing one keeps
// its mode.
func TestSaveFileMode(t *testing.T) {
	cases := map[string]struct {
		existing os.FileMode
		want     os.FileMode
	}{
		"new file":      {0, newConfigMode},
		"existing 0644": {0o644, 0o644},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if tc.existing != 0 {
				if err := os.WriteFile(path, []byte("stale = true\n"), tc.existing); err != nil {
					t.Fatal(err)
				}
			}
			if err := (&File{Path: path, Defaults: canonicalConfig(t)}).Save(canonicalConfig(t)); err != nil {
				t.Fatalf("Save: %v", err)
			}
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != tc.want {
				t.Fatalf("mode = %v (%v), want %v", info.Mode().Perm(), err, tc.want)
			}
			body(t, path)
		})
	}
}

// TestSaveRefusesAMissingDirectory checks Save fails when the file's
// directory does not exist.
func TestSaveRefusesAMissingDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent", "config.toml")
	if err := (&File{Path: path, Defaults: canonicalConfig(t)}).Save(canonicalConfig(t)); err == nil {
		t.Fatal("Save into a missing directory = nil error, want one")
	}
}

// TestSaveKeepsASymlink checks a symlinked configuration keeps its link, the
// file it names being replaced, and a dangling link is refused.
func TestSaveKeepsASymlink(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "real.toml"), filepath.Join(dir, "config.toml")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	if err := (&File{Path: link, Defaults: canonicalConfig(t)}).Save(canonicalConfig(t)); err == nil {
		t.Fatal("Save through a dangling link = nil error, want one")
	}
	if err := os.WriteFile(target, []byte("stale = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (&File{Path: link, Defaults: canonicalConfig(t)}).Save(canonicalConfig(t)); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was replaced (%v)", err)
	}
	body(t, target)
}
