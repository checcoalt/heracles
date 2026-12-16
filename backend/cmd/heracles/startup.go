package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"heracles/backend/config"
)

// errUsage reports arguments the command does not accept.
var errUsage = errors.New("usage: heracles [-config path [-migrate-config]]")

// usageError is a command line the binary refuses; it exits with code 2.
type usageError struct{ error }

// Unwrap returns the refusal.
func (e usageError) Unwrap() error { return e.error }

// options are the command-line flags.
type options struct {
	// configPath is -config: an explicit config.toml, or "" for the home.
	configPath string
	// migrate is -migrate-config: add the missing keys to configPath.
	migrate bool
}

// parseFlags parses args. -h prints the usage to w and returns
// flag.ErrHelp; a refused command line is a usageError, returned unprinted
// for finish to report.
func parseFlags(args []string, w io.Writer) (options, error) {
	var opts options
	fs := flag.NewFlagSet("heracles", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&opts.configPath, "config", "", "path to config.toml (default: $HERACLES_HOME/config.toml, else ~/.heracles/config.toml, created from the working directory's config.toml on first run)")
	fs.BoolVar(&opts.migrate, "migrate-config", false, "with -config, add the keys this version requires and the file lacks, from the working directory's config.toml, keeping a backup (a home config.toml is migrated without it)")
	err := fs.Parse(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		printUsage(w, fs)
		return opts, err
	case err != nil:
		return opts, usageError{fmt.Errorf("%w (heracles -h lists the flags)", err)}
	case fs.NArg() != 0:
		return opts, usageError{errUsage}
	case opts.migrate && opts.configPath == "":
		return opts, usageError{fmt.Errorf("%w: -migrate-config applies to the file named by -config", errUsage)}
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
// two stages; the second first loads the .env next to the file. The
// framework root is the working directory: the checkout, or the
// container's WORKDIR.
func prepareConfig(w io.Writer, opts options) (*config.AppConfig, string, error) {
	var configPath, frameworkRoot string
	if err := stage(w, "Preparing configuration", func() (string, error) {
		var err error
		if frameworkRoot, err = os.Getwd(); err != nil {
			return "", fmt.Errorf("resolve framework root: %w", err)
		}
		var migration config.Migration
		if configPath, migration, err = resolveConfigPath(frameworkRoot, opts.configPath, opts.migrate); err != nil {
			return "", err
		}
		if migration.Applied() {
			return migrationMessage(migration), nil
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
		if cfg, err = config.Load(configPath); err != nil {
			if opts.configPath != "" {
				err = explainMissingKeys(configPath, filepath.Join(frameworkRoot, "config.toml"), err)
			}
			return "", err
		}
		return "Configuration loaded from " + configPath, nil
	})
	return cfg, configPath, err
}

// resolveConfigPath returns the config.toml to load and any migration
// applied: an explicit path as is (migrated only with migrate), otherwise
// the home's (config.Home), bootstrapped or migrated from frameworkRoot's.
func resolveConfigPath(frameworkRoot, flagValue string, migrate bool) (string, config.Migration, error) {
	if flagValue != "" && !migrate {
		return flagValue, config.Migration{}, nil
	}
	if flagValue != "" {
		migration, err := config.Migrate(flagValue, filepath.Join(frameworkRoot, "config.toml"))
		return flagValue, migration, err
	}
	home, err := config.Home()
	if err != nil {
		return "", config.Migration{}, err
	}
	return config.Bootstrap(frameworkRoot, home)
}

// explainMissingKeys tells a configuration that lacks keys of the checkout's
// config.toml at canonical from any other load failure: it names the file,
// the keys, and the way to add them without editing the file by hand.
func explainMissingKeys(path, canonical string, loadErr error) error {
	// #nosec G304 -- path is the config.toml the operator named.
	data, err := os.ReadFile(path)
	if err != nil {
		return loadErr
	}
	missing, err := config.MissingKeys(data, canonical)
	if err != nil || len(missing) == 0 {
		return loadErr
	}
	return fmt.Errorf("%w: config %q lacks %s, which this version requires; run \"heracles -config %s -migrate-config\" to add them from this checkout's config.toml (a backup of the file is kept), or add them by hand", loadErr, path, strings.Join(missing, ", "), path)
}

// migrationMessage is the stage result of an applied migration.
func migrationMessage(m config.Migration) string {
	var changes []string
	if len(m.Added) > 0 {
		changes = append(changes, "added "+strings.Join(m.Added, ", "))
	}
	if len(m.Replaced) > 0 {
		changes = append(changes, "rewrote "+strings.Join(m.Replaced, ", "))
	}
	return fmt.Sprintf("Configuration %s updated: %s from this checkout's config.toml; the previous file is kept at %s", m.Path, strings.Join(changes, "; "), m.Backup)
}
