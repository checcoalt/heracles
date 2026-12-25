package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"heracles/backend/config"
	"heracles/backend/logging"
)

// errUsage reports arguments the command does not accept.
var errUsage = errors.New("usage: heracles [-config path]")

// usageError is a command line the binary refuses; it exits with code 2.
type usageError struct{ error }

// Unwrap returns the refusal.
func (e usageError) Unwrap() error { return e.error }

// options are the command-line flags.
type options struct {
	// configPath is -config: an explicit config.toml, or "" for the home.
	configPath string
}

// parseFlags parses args. -h prints the usage to w and returns
// flag.ErrHelp; a refused command line is a usageError, returned unprinted
// for finish to report.
func parseFlags(args []string, w io.Writer) (options, error) {
	var opts options
	fs := flag.NewFlagSet("heracles", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&opts.configPath, "config", "", "path to config.toml (default: $HERACLES_HOME/config.toml, else ~/.heracles/config.toml, created from the working directory's config.toml on first run)")
	err := fs.Parse(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		printUsage(w, fs)
		return opts, err
	case err != nil:
		return opts, usageError{fmt.Errorf("%w (heracles -h lists the flags)", err)}
	case fs.NArg() != 0:
		return opts, usageError{errUsage}
	}
	return opts, nil
}

// printUsage writes the usage line and every flag with its description.
func printUsage(w io.Writer, fs *flag.FlagSet) {
	_, _ = fmt.Fprintln(w, errUsage)
	fs.SetOutput(w)
	fs.PrintDefaults()
}

// prepareConfig resolves, then loads and validates the configuration, in
// two stages; the second first loads the .env next to the file. It then creates
// the storage directories the configuration names, warning when it cannot. The
// framework root is the working directory: the checkout, or the
// container's WORKDIR.
func prepareConfig(w io.Writer, opts options) (*config.AppConfig, string, error) {
	var configPath string
	var defaults *config.AppConfig
	if err := stage(w, "Preparing configuration", func() (string, error) {
		frameworkRoot, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("resolve framework root: %w", err)
		}
		if configPath, defaults, err = resolveConfig(frameworkRoot, opts.configPath); err != nil {
			return "", err
		}
		return "Configuration file " + configPath, nil
	}); err != nil {
		return nil, "", err
	}
	var cfg *config.AppConfig
	err := stage(w, "Loading configuration", func() (string, error) {
		if err := loadDotEnv(filepath.Join(filepath.Dir(configPath), ".env")); err != nil {
			return "", err
		}
		var err error
		if cfg, err = config.LoadOver(configPath, *defaults); err != nil {
			return "", err
		}
		return "Configuration loaded from " + configPath, nil
	})
	if err != nil {
		return nil, configPath, err
	}
	// The host checks say what a directory that is still missing blocks
	if err := createStorage(cfg.Paths.ScenariosDir, cfg.Paths.VMDir); err != nil {
		printTagged(w, "[WARN]", logging.ColorYellow, err.Error())
	}
	return cfg, configPath, nil
}

// createStorage creates each directory of dirs that is missing, for a path set
// by hand, but not its parents: a missing one is more likely a disk that is not
// mounted. It goes on past a failure and returns them all.
func createStorage(dirs ...string) error {
	var failed error
	for _, dir := range dirs {
		// #nosec G301 -- node containers, running as other users, read the directory's content through bind mounts.
		if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			failed = errors.Join(failed, fmt.Errorf("create storage directory: %w", err))
		}
	}
	return failed
}

// resolveConfig returns the config.toml to load and the defaults of the keys
// it lacks, taken from frameworkRoot's: an explicit path as is, otherwise the
// home's (config.Home), created on the first run.
func resolveConfig(frameworkRoot, flagValue string) (string, *config.AppConfig, error) {
	if flagValue != "" {
		defaults, err := config.Load(filepath.Join(frameworkRoot, "config.toml"))
		if err != nil {
			return "", nil, fmt.Errorf("load framework config: %w", err)
		}
		return flagValue, defaults, nil
	}
	home, err := config.Home()
	if err != nil {
		return "", nil, err
	}
	return config.Bootstrap(frameworkRoot, home)
}
