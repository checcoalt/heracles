// Package config reads, validates, edits and writes the backend's config.toml
// as typed structures, and prepares the user data home that holds it. The
// home's file holds what the user changed; every other key has the value of
// the config.toml shipped with Heracles.
package config

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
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
	// GitHub holds the optional GitHub integration.
	GitHub GitHub `toml:"github"`
	// Observer holds the experiment observer's settings.
	Observer Observer `toml:"observer"`
}

// load reads the file at path over cfg, whose keys the file lacks keep their
// value, and validates the result. A key AppConfig does not model is refused.
func load(path string, cfg *AppConfig) error {
	// #nosec G304 -- path is the backend-controlled config.toml, not user input.
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read config: %w", err)
	}
	if err := decode(data, cfg); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// decode unmarshals data over cfg and validates the result.
func decode(data []byte, cfg *AppConfig) error {
	meta, err := toml.Decode(string(data), cfg)
	if err != nil {
		return fmt.Errorf("parse config: %w", err)
	}
	if unknown := meta.Undecoded(); len(unknown) > 0 {
		return unknownKeysError(unknown)
	}
	return Validate(cfg)
}

// imageKey matches a key of [deployment] that says something about an image.
var imageKey = regexp.MustCompile(`^deployment\.(build_args|\w+_(image|context|dockerfile)$)`)

// unknownKeysError names every key of a file that sets nothing, and the table
// that holds the settings of a framework image when one is among them.
func unknownKeysError(unknown []toml.Key) error {
	names, hint := make([]string, len(unknown)), ""
	for i, key := range unknown {
		names[i] = key.String()
		if imageKey.MatchString(names[i]) {
			hint = "; the keys of an image are image, context, dockerfile and build_args, in [deployment.images.<image>] for runner, qemu, frr and openplc"
		}
	}
	return fmt.Errorf("config: unknown keys: %s%s (docs/config-reference.md lists every key)", strings.Join(names, ", "), hint)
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
		cfg.GitHub.validate(),
	)
}

// number is a value positive accepts: a count, a size or a duration.
type number interface{ ~int | ~int64 }

// required refuses a blank value of key.
func required(key, value string) error {
	if strings.TrimSpace(value) == "" {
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
