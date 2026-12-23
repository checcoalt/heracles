package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// repoConfig returns the repository's own config.toml.
func repoConfig(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "config.toml"))
	if err != nil {
		t.Fatalf("read repository config.toml: %v", err)
	}
	return data
}

// canonicalConfig parses the repository's config.toml.
func canonicalConfig(t *testing.T) *AppConfig {
	t.Helper()
	cfg, err := Parse(repoConfig(t))
	if err != nil {
		t.Fatalf("Parse(config.toml): %v", err)
	}
	return cfg
}

// TestSaveRoundTrips checks a saved configuration loads back equal, every
// section included, under the header.
func TestSaveRoundTrips(t *testing.T) {
	cfg := canonicalConfig(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load(saved): %v", err)
	}
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("round trip changed the configuration:\ngot  %+v\nwant %+v", got, cfg)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(data), configHeader) {
		t.Fatalf("saved file does not open with the header (%v)", err)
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
			if err := Save(path, canonicalConfig(t)); err != nil {
				t.Fatalf("Save: %v", err)
			}
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != tc.want {
				t.Fatalf("mode = %v (%v), want %v", info.Mode().Perm(), err, tc.want)
			}
			if _, err := Load(path); err != nil {
				t.Fatalf("Load(saved): %v", err)
			}
		})
	}
}

// TestSaveRefusesAnInvalidConfig checks Save validates first and writes
// nothing for an invalid or nil configuration.
func TestSaveRefusesAnInvalidConfig(t *testing.T) {
	invalid := canonicalConfig(t)
	invalid.Logging.Level = "not-a-level"
	for name, cfg := range map[string]*AppConfig{"invalid": invalid, "nil": nil} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := Save(path, cfg); err == nil {
				t.Fatal("Save = nil error, want one")
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("Save wrote %q anyway", path)
			}
		})
	}
}

// TestSaveRefusesAMissingDirectory checks Save fails when the file's
// directory does not exist.
func TestSaveRefusesAMissingDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent", "config.toml")
	if err := Save(path, canonicalConfig(t)); err == nil {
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
	if err := Save(link, canonicalConfig(t)); err == nil {
		t.Fatal("Save through a dangling link = nil error, want one")
	}
	if err := os.WriteFile(target, []byte("stale = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Save(link, canonicalConfig(t)); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was replaced (%v)", err)
	}
	if _, err := Load(target); err != nil {
		t.Fatalf("Load(target): %v", err)
	}
}
