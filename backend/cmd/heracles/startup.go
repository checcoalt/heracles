package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"heracles/backend/config"
	"heracles/backend/logging"
)

// usage is what -h prints.
const usage = `usage: heracles

Starts the control plane, from the root of a Heracles checkout or image. It takes
no option: every setting is in config.toml, in the data directory that the
HERACLES_HOME environment variable names (default ~/.heracles), created on the
first run.
`

// usageError is a command line the binary refuses; it exits with code 2.
type usageError struct{ error }

// Unwrap returns the refusal.
func (e usageError) Unwrap() error { return e.error }

// checkArgs refuses any argument but -h, for which it prints the usage to w and
// reports help.
func checkArgs(args []string, w io.Writer) (help bool, err error) {
	switch {
	case len(args) == 0:
		return false, nil
	case len(args) == 1 && (args[0] == "-h" || args[0] == "--help"):
		_, _ = io.WriteString(w, usage)
		return true, nil
	default:
		return false, usageError{fmt.Errorf("unexpected argument %q: heracles takes none (heracles -h)", args[0])}
	}
}

// prepareConfig takes the home, then loads its .env and its configuration over
// the defaults of the framework root: the working directory, which is the
// checkout or the container's WORKDIR. It creates the storage directories the
// configuration names, warning when it cannot. The caller closes the lock last.
func prepareConfig(w io.Writer) (lock *config.Lock, file *config.File, cfg *config.AppConfig, err error) {
	err = stage(w, "Loading configuration", func() (string, error) {
		home, err := config.Home()
		if err != nil {
			return "", err
		}
		if lock, err = config.LockHome(home); err != nil {
			return "", err
		}
		if err := loadDotEnv(filepath.Join(home, ".env")); err != nil {
			return "", err
		}
		if file, cfg, err = config.Open(".", home); err != nil {
			return "", err
		}
		return "Configuration loaded from " + file.Path, nil
	})
	if err != nil {
		if lock != nil {
			lock.Close()
		}
		return nil, nil, nil, err
	}
	// The host checks say what a directory that is still missing blocks
	if err := createStorage(cfg.Paths.ScenariosDir, cfg.Paths.VMDir); err != nil {
		printTagged(w, "[WARN]", logging.ColorYellow, err.Error())
	}
	return lock, file, cfg, nil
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
