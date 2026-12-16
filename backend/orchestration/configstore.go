package orchestration

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"

	"heracles/backend/config"
	"heracles/backend/domain/deployment"
	"heracles/backend/logging"
)

// ErrConfigSaveFailed wraps a host I/O fault persisting config.toml, told
// apart from an invalid edit.
var ErrConfigSaveFailed = errors.New("config: save failed")

// GetConfig returns the saved configuration and the running one, each with
// its framework images' build arguments resolved against their Dockerfiles.
func (o *Orchestrator) GetConfig(_ context.Context) (ConfigView, error) {
	return ConfigView{Saved: resolveConfig(o.savedCfg.Load()), Running: resolveConfig(o.cfg)}, nil
}

// PutConfig applies dotted-path edits (config.SetPath, config.SetListPath)
// and then entry removals (config.RemovePath) to the saved configuration,
// validates and persists it; the running one changes only at the next
// restart. Calls are serialized.
func (o *Orchestrator) PutConfig(ctx context.Context, updates map[string]string, lists map[string][]string, removals []string) (ResolvedConfig, error) {
	o.putConfigMu.Lock()
	defer o.putConfigMu.Unlock()

	saved := o.savedCfg.Load()
	next := *saved
	for path, value := range updates {
		// A path in both maps has no single meaning; refuse rather than pick one.
		if _, dup := lists[path]; dup {
			return ResolvedConfig{}, fmt.Errorf("config: path %q is given both as a value and as a list", path)
		}
		if err := config.SetPath(&next, path, value); err != nil {
			return ResolvedConfig{}, fmt.Errorf("config: %w", err)
		}
	}
	for path, items := range lists {
		if err := config.SetListPath(&next, path, items); err != nil {
			return ResolvedConfig{}, fmt.Errorf("config: %w", err)
		}
	}
	for _, path := range removals {
		if err := config.RemovePath(&next, path); err != nil {
			return ResolvedConfig{}, fmt.Errorf("config: %w", err)
		}
	}
	// Validate first so a rejected edit is told apart from a Save fault.
	if err := config.Validate(&next); err != nil {
		return ResolvedConfig{}, fmt.Errorf("config: %w", err)
	}
	if err := checkNewBuildArgs(saved, &next); err != nil {
		return ResolvedConfig{}, fmt.Errorf("config: %w", err)
	}
	logging.Trace(ctx, o.logger, "save config", "path", o.configPath)
	if err := config.Save(o.configPath, &next); err != nil {
		return ResolvedConfig{}, fmt.Errorf("%w: %w", ErrConfigSaveFailed, err)
	}
	o.savedCfg.Store(&next)
	return resolveConfig(&next), nil
}

// ConfigView is the backend's configuration as saved to config.toml and as
// the running process uses it; the two differ after a PutConfig until the
// next restart.
type ConfigView struct {
	// Saved is config.toml's current content.
	Saved ResolvedConfig
	// Running is the configuration fixed at boot.
	Running ResolvedConfig
}

// ResolvedConfig is a configuration with the build arguments of the
// framework images it builds resolved against their Dockerfiles.
type ResolvedConfig struct {
	*config.AppConfig
	// BuildArgs has one entry per built framework image, by table name.
	BuildArgs []FrameworkBuildArgs
}

// BuildArg is one build argument of a framework image.
type BuildArg = deployment.BuildArg

// FrameworkBuildArgs is one framework image's build arguments.
type FrameworkBuildArgs struct {
	// Image is the image's [deployment.build_args] table: frr, openplc,
	// runner or qemu.
	Image string
	// Args are its Dockerfile's ARGs, then any override naming none.
	Args []BuildArg
	// Err is why the Dockerfile could not be read; Args is then empty.
	Err error
}

// resolveConfig resolves cfg's build arguments, one image at a time in
// table order; nil stays nil.
func resolveConfig(cfg *config.AppConfig) ResolvedConfig {
	if cfg == nil {
		return ResolvedConfig{}
	}
	images := builtImages(cfg)
	out := ResolvedConfig{AppConfig: cfg}
	for _, key := range slices.Sorted(maps.Keys(images)) {
		args, err := images[key].ResolveBuildArgs()
		out.BuildArgs = append(out.BuildArgs, FrameworkBuildArgs{Image: string(key), Args: args, Err: err})
	}
	return out
}

// checkNewBuildArgs refuses an override next adds or changes that its
// image's Dockerfile does not declare. An unreadable Dockerfile is left to
// the deploy, which reports it.
func checkNewBuildArgs(saved, next *config.AppConfig) error {
	before := builtImages(saved)
	for key, img := range builtImages(next) {
		changed := maps.Clone(img.BuildArgs)
		maps.DeleteFunc(changed, func(name, value string) bool {
			old, ok := before[key].BuildArgs[name]
			return ok && old == value
		})
		if len(changed) == 0 {
			continue
		}
		img.BuildArgs = changed
		if err := img.CheckBuildArgs(); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("deployment.build_args.%s: %w", key, err)
		}
	}
	return nil
}
