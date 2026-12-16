package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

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
