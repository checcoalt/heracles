// Package config reads, validates, edits and writes the backend's config.toml
// as typed structures, and prepares the user data home that holds it.
// Unmodelled sections and keys are ignored, never rejected.
package config

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/BurntSushi/toml"
)

// AppConfig is the backend's view of config.toml.
type AppConfig struct {
	// Paths holds the backend's runtime filesystem locations.
	Paths Paths `toml:"paths"`
	// Orchestration holds scenario-orchestration settings.
	Orchestration Orchestration `toml:"orchestration"`
	// API holds the control-plane server's network settings.
	API API `toml:"api"`
	// Deployment holds settings for deploying scenario nodes.
	Deployment Deployment `toml:"deployment"`
	// Management holds settings for scenario source import/export.
	Management Management `toml:"management"`
	// Wireless holds settings for the hwsim wireless-link path.
	Wireless Wireless `toml:"wireless"`
	// Shell holds settings for the per-node interactive shell WebSocket.
	Shell Shell `toml:"shell"`
	// Display holds settings for the per-node VM display WebSocket.
	Display Display `toml:"display"`
	// Diagnostics holds settings for the host-readiness checks.
	Diagnostics Diagnostics `toml:"diagnostics"`
	// HostUsage holds settings for the host-wide CPU/memory usage panel.
	HostUsage HostUsage `toml:"host_usage"`
	// Hardware holds the real ports and devices a scenario may attach.
	Hardware Hardware `toml:"hardware"`
	// Logging holds settings for the backend's and the runner's structured logs.
	Logging Logging `toml:"logging"`
	// Signal bounds the analog signal medium's bus socket.
	Signal Signal `toml:"signal"`
	// CAN holds host-side defaults for the CAN bus medium.
	CAN CAN `toml:"can"`
	// Ethernet holds host-side settings of the wired link medium.
	Ethernet Ethernet `toml:"ethernet"`
	// VCS holds the limits and defaults of a scenario's local version control.
	VCS VCS `toml:"vcs"`
	// Editing holds the policy for the editing sessions browser tabs open.
	Editing Editing `toml:"editing"`
	// GitHub holds the optional GitHub integration.
	GitHub GitHub `toml:"github"`
	// Observer holds the experiment observer's settings.
	Observer Observer `toml:"observer"`
}

// Load reads and validates the complete backend configuration at path.
func Load(path string) (*AppConfig, error) {
	return LoadOver(path, AppConfig{})
}

// LoadOver reads the configuration at path over defaults: a key the file
// lacks keeps its default, and the file itself is not touched. The host's
// ports and devices and the build arguments never have defaults: they are the
// user's own inventories, which the file alone declares.
func LoadOver(path string, defaults AppConfig) (*AppConfig, error) {
	// #nosec G304 -- path is the backend-controlled config.toml, not user input.
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	// The decoder would merge the file's entries into a default map
	defaults.Hardware.Ports, defaults.Hardware.Devices = nil, nil
	defaults.Deployment.BuildArgs = BuildArgs{}
	return parseOver(data, defaults)
}

// configHeader opens every file Save writes.
const configHeader = `# Heracles backend configuration. Every key is documented in
# docs/config-reference.md. This file is rewritten wholesale by the backend
# (PutConfig) as well as by hand; do not add comments here, they will not
# survive the next write.

`

// Save validates cfg and atomically replaces the file at path with it, as a
// complete TOML document, keeping an existing file's mode. A symlink at path
// keeps its link, its target being replaced; a dangling one is refused.
func Save(path string, cfg *AppConfig) error {
	if err := Validate(cfg); err != nil {
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		if path, err = filepath.EvalSymlinks(path); err != nil {
			return fmt.Errorf("resolve config: %w", err)
		}
	}
	var buf bytes.Buffer
	buf.WriteString(configHeader)
	if err := toml.NewEncoder(&buf).Encode(cfg); err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	mode := newConfigMode
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	if err := writeAtomic(path, buf.Bytes(), mode); err != nil {
		return fmt.Errorf("replace config %q: %w", path, err)
	}
	return nil
}

// Parse unmarshals and validates a complete in-memory configuration.
func Parse(data []byte) (*AppConfig, error) {
	return parseOver(data, AppConfig{})
}

// parseOver unmarshals data over cfg and validates the result.
func parseOver(data []byte, cfg AppConfig) (*AppConfig, error) {
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if err := Validate(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// newConfigMode is the mode of a newly created config.toml.
const newConfigMode os.FileMode = 0o600

// writeAtomic writes data to a new file at path through a temporary file in
// the same directory, renamed into place once synced.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if err := writeAndSync(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename %q into place: %w", tmpPath, err)
	}
	return nil
}

// writeAndSync writes data to f with mode, syncs and closes it.
func writeAndSync(f *os.File, data []byte, mode os.FileMode) error {
	if err := f.Chmod(mode); err != nil {
		_ = f.Close()
		return fmt.Errorf("set mode of %q: %w", f.Name(), err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %q: %w", f.Name(), err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("sync %q: %w", f.Name(), err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %q: %w", f.Name(), err)
	}
	return nil
}

// Validate checks every section of cfg for required values and well-formed
// ranges and returns the first problem, naming its key.
func Validate(cfg *AppConfig) error {
	if cfg == nil {
		return errors.New("config: cfg is nil")
	}
	return cmp.Or(
		cfg.Paths.validate(),
		cfg.Orchestration.validate(),
		cfg.API.validate(),
		cfg.Deployment.validate(),
		cfg.Management.validate(),
		cfg.Wireless.validate(),
		cfg.Shell.validate(),
		cfg.Display.validate(),
		cfg.Diagnostics.validate(),
		cfg.HostUsage.validate(),
		cfg.Signal.validate(),
		cfg.CAN.validate(),
		cfg.Ethernet.validate(),
		cfg.Hardware.validate(),
		cfg.Logging.validate(),
		cfg.Observer.validate(),
		cfg.VCS.validate(),
		cfg.Editing.validate(),
		cfg.GitHub.validate(),
	)
}

// number is a value positive accepts: a count, a size or a duration.
type number interface{ ~int | ~int64 }

// required refuses an empty value of key.
func required(key, value string) error {
	if value == "" {
		return fmt.Errorf("config: %s is required", key)
	}
	return nil
}

// nonEmpty refuses an empty list of key.
func nonEmpty[T any](key string, list []T) error {
	if len(list) == 0 {
		return fmt.Errorf("config: %s is required", key)
	}
	return nil
}

// positive refuses a value of key that is not above zero.
func positive[T number](key string, value T) error {
	if value <= 0 {
		return fmt.Errorf("config: %s must be positive", key)
	}
	return nil
}

// atLeastMillisecond refuses a duration of key below 1ms, which a client
// receiving whole milliseconds would see as zero.
func atLeastMillisecond(key string, d time.Duration) error {
	if d < time.Millisecond {
		return fmt.Errorf("config: %s must be at least 1ms", key)
	}
	return nil
}
