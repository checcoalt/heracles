package orchestration

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"heracles/backend/config"
	"heracles/backend/domain/deployment"
	"heracles/backend/logging"
)

// ErrConfigSaveFailed wraps a host I/O fault persisting config.toml, told
// apart from an invalid edit.
var ErrConfigSaveFailed = errors.New("config: save failed")

// GetConfig returns the saved configuration, the running one, and the build
// arguments of the framework images the saved one builds.
func (o *Orchestrator) GetConfig(_ context.Context) (ConfigView, error) {
	saved := o.savedCfg.Load()
	// The one setting used as saved (CommitAuthor)
	running := *o.cfg
	running.VCS.AuthorName, running.VCS.AuthorEmail = saved.VCS.AuthorName, saved.VCS.AuthorEmail
	return ConfigView{Saved: saved, Running: &running, BuildArgs: buildArgsOf(saved)}, nil
}

// CommitAuthor returns the commit author, the one setting read as saved: the
// commit review asks for it and commits at once.
func (o *Orchestrator) CommitAuthor() (name, email string) {
	v := o.savedCfg.Load().VCS
	return strings.TrimSpace(v.AuthorName), strings.TrimSpace(v.AuthorEmail)
}

// PutConfig applies dotted-path edits (config.SetPath, config.SetListPath)
// and then entry removals (config.RemovePath) to the saved configuration,
// validates and persists it; the running one changes only at the next
// restart, the commit author apart. Calls are serialized.
func (o *Orchestrator) PutConfig(ctx context.Context, updates map[string]string, lists map[string][]string, removals []string) error {
	o.putConfigMu.Lock()
	defer o.putConfigMu.Unlock()

	saved := o.savedCfg.Load()
	next := *saved
	for path, value := range updates {
		// A path in both maps has no single meaning; refuse rather than pick one.
		if _, dup := lists[path]; dup {
			return fmt.Errorf("config: path %q is given both as a value and as a list", path)
		}
		if err := config.SetPath(&next, path, value); err != nil {
			return fmt.Errorf("config: %w", err)
		}
	}
	for path, items := range lists {
		if err := config.SetListPath(&next, path, items); err != nil {
			return fmt.Errorf("config: %w", err)
		}
	}
	for _, path := range removals {
		if err := config.RemovePath(&next, path); err != nil {
			return fmt.Errorf("config: %w", err)
		}
	}
	// Validate first so a rejected edit is told apart from a Save fault.
	if err := config.Validate(&next); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if err := checkNewBuildArgs(saved, &next); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	logging.Trace(ctx, o.logger, "save config", "path", o.configPath)
	if err := config.Save(o.configPath, &next); err != nil {
		return fmt.Errorf("%w: %w", ErrConfigSaveFailed, err)
	}
	o.savedCfg.Store(&next)
	return nil
}

// ConfigView is the backend's configuration as saved to config.toml and as
// the running process uses it; the two differ after a PutConfig until the
// next restart.
type ConfigView struct {
	// Saved is config.toml's current content.
	Saved *config.AppConfig
	// Running is the configuration fixed at boot, with the commit author as
	// saved.
	Running *config.AppConfig
	// BuildArgs has one entry per framework image Saved builds, by table name.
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

// buildArgsOf resolves the build arguments of the images cfg builds against
// their Dockerfiles, in table order.
func buildArgsOf(cfg *config.AppConfig) []FrameworkBuildArgs {
	images := builtImages(cfg)
	out := make([]FrameworkBuildArgs, 0, len(images))
	for _, key := range slices.Sorted(maps.Keys(images)) {
		args, err := images[key].ResolveBuildArgs()
		out = append(out, FrameworkBuildArgs{Image: string(key), Args: args, Err: err})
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
