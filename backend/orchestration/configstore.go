package orchestration

import (
	"context"
	"errors"
	"fmt"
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
func (o *Orchestrator) GetConfig() ConfigView {
	saved := o.savedCfg.Load()
	// The one setting used as saved (CommitAuthor)
	running := *o.cfg
	running.VCS.AuthorName, running.VCS.AuthorEmail = saved.VCS.AuthorName, saved.VCS.AuthorEmail
	return ConfigView{Saved: saved, Running: &running, BuildArgs: buildArgsOf(saved)}
}

// CommitAuthor returns the commit author, the one setting read as saved: the
// commit review asks for it and commits at once.
func (o *Orchestrator) CommitAuthor() (name, email string) {
	v := o.savedCfg.Load().VCS
	return strings.TrimSpace(v.AuthorName), strings.TrimSpace(v.AuthorEmail)
}

// PutConfig applies dotted-path edits (config.SetPath, config.SetListPath)
// and then entry removals (config.RemovePath) to the saved configuration,
// validates and saves it, and returns what GetConfig does; the running
// configuration changes only at the next restart, the commit author apart.
// Directories the next start could not use are refused. Calls are serialized.
func (o *Orchestrator) PutConfig(ctx context.Context, updates map[string]string, lists map[string][]string, removals []string) (ConfigView, error) {
	o.putConfigMu.Lock()
	defer o.putConfigMu.Unlock()

	saved := o.savedCfg.Load()
	next := *saved
	for path, value := range updates {
		if err := config.SetPath(&next, path, value); err != nil {
			return ConfigView{}, err
		}
	}
	for path, items := range lists {
		if err := config.SetListPath(&next, path, items); err != nil {
			return ConfigView{}, err
		}
	}
	for _, path := range removals {
		if err := config.RemovePath(&next, path); err != nil {
			return ConfigView{}, err
		}
	}
	if err := config.Validate(&next); err != nil {
		return ConfigView{}, err
	}
	// Only when edited: a disk unmounted since the start blocks no other edit
	if next.Paths != saved.Paths {
		if err := next.Paths.CheckDirectories(); err != nil {
			return ConfigView{}, err
		}
	}
	logging.Trace(ctx, o.logger, "save config", "path", o.configFile.Path)
	if err := o.configFile.Save(&next); err != nil {
		return ConfigView{}, fmt.Errorf("%w: %w", ErrConfigSaveFailed, err)
	}
	o.savedCfg.Store(&next)
	return o.GetConfig(), nil
}

// ConfigView is the backend's configuration as saved to config.toml and as
// the running process uses it; the two differ after a PutConfig until the
// next restart.
type ConfigView struct {
	// Saved is config.toml over the defaults, as read at boot or last written by
	// PutConfig.
	Saved *config.AppConfig
	// Running is the configuration fixed at boot, with the commit author as
	// saved.
	Running *config.AppConfig
	// BuildArgs has one entry per framework image Saved builds, by table name.
	BuildArgs []FrameworkBuildArgs
}

// BuildArg aliases deployment.DockerfileArg: an ARG a Dockerfile declares.
type BuildArg = deployment.DockerfileArg

// FrameworkBuildArgs is one framework image's build arguments.
type FrameworkBuildArgs struct {
	// Image is the image's [deployment.images] table: network, openplc, runner
	// or qemu.
	Image string
	// Args are the ARGs its Dockerfile declares.
	Args []BuildArg
	// Err is why the Dockerfile could not be read; Args is then empty.
	Err error
}

// buildArgsOf reads the build arguments of the images cfg builds from their
// Dockerfiles, sorted by table name.
func buildArgsOf(cfg *config.AppConfig) []FrameworkBuildArgs {
	images := builtImages(cfg)
	out := make([]FrameworkBuildArgs, 0, len(images))
	for _, key := range slices.Sorted(maps.Keys(images)) {
		args, err := images[key].DeclaredArgs()
		out = append(out, FrameworkBuildArgs{Image: string(key), Args: args, Err: err})
	}
	return out
}
