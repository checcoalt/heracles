package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// heraclesHomeEnv overrides the default user data root (see Home).
const heraclesHomeEnv = "HERACLES_HOME"

// Home returns the user data root: $HERACLES_HOME if set, otherwise
// ~/.heracles.
func Home() (string, error) {
	if home := os.Getenv(heraclesHomeEnv); home != "" {
		return home, nil
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Join(userHome, ".heracles"), nil
}

// Open prepares home, taken by Lock, and returns its config.toml and the
// configuration it gives over the shipped defaults (homeDefaults). A new home
// gets its directories, the example custom node types and a config.toml that
// changes nothing; an existing one is left as it is.
func Open(frameworkRoot, home string) (*File, *AppConfig, error) {
	shipped := filepath.Join(frameworkRoot, "config.toml")
	defaults, err := homeDefaults(shipped, home)
	if err != nil {
		return nil, nil, err
	}
	file := &File{Path: filepath.Join(home, "config.toml"), Defaults: defaults}
	switch _, err := os.Stat(file.Path); {
	case errors.Is(err, fs.ErrNotExist):
		if err := createHome(frameworkRoot, file); err != nil {
			return nil, nil, err
		}
	case err != nil:
		return nil, nil, fmt.Errorf("stat config: %w", err)
	}
	// Defaults of its own: decoding writes into their lists
	cfg, err := homeDefaults(shipped, home)
	if err != nil {
		return nil, nil, err
	}
	if err := load(file.Path, cfg); err != nil {
		return nil, nil, err
	}
	return file, cfg, nil
}

// createHome creates the home's writable directories, seeds the example
// custom node types from frameworkRoot and writes file without any change.
func createHome(frameworkRoot string, file *File) error {
	paths := file.Defaults.Paths
	dirs := append([]string{paths.ScenariosDir, paths.CustomNodeTypesDir, paths.VMDir}, file.Defaults.VCS.LocalRepositoryRoots...)
	for _, dir := range dirs {
		// #nosec G301 -- node containers, running as other users, read the home's content through bind mounts; config.toml itself is written 0600.
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create home: %w", err)
		}
	}
	if err := seedCustomNodeTypeExamples(frameworkRoot, paths.CustomNodeTypesDir); err != nil {
		return err
	}
	return file.Save(file.Defaults)
}

// homeDefaults is the configuration of a home whose user changed nothing: the
// shipped config.toml with scenarios, custom node types, VM images and uploads
// under home, and a relative repository root or wireless work directory
// resolved into it. Every other value, read-only framework paths included, is
// kept. The host's ports and devices and the build arguments have no default:
// only the home's own file declares them.
func homeDefaults(shipped, home string) (*AppConfig, error) {
	cfg := &AppConfig{}
	if err := load(shipped, cfg); err != nil {
		return nil, fmt.Errorf("load the shipped configuration: %w", err)
	}
	cfg.Paths.ScenariosDir = filepath.Join(home, "scenarios")
	cfg.Paths.CustomNodeTypesDir = filepath.Join(home, "nodes", "custom")
	cfg.Paths.VMDir = filepath.Join(home, "vm")
	cfg.Management.UploadDir = filepath.Join(home, "uploads")
	for i, root := range cfg.VCS.LocalRepositoryRoots {
		cfg.VCS.LocalRepositoryRoots[i] = inHome(home, root)
	}
	cfg.Wireless.WorkDir = inHome(home, cfg.Wireless.WorkDir)
	cfg.Hardware.Ports, cfg.Hardware.Devices = nil, nil
	for _, image := range cfg.Deployment.Images.All() {
		image.BuildArgs = nil
	}
	return cfg, nil
}

// inHome resolves a relative writable directory to <home>/<dir>; an absolute
// one, or none, is kept.
func inHome(home, dir string) string {
	if dir == "" || filepath.IsAbs(dir) {
		return dir
	}
	return filepath.Join(home, dir)
}

// seedCustomNodeTypeExamples copies frameworkRoot's custom-node-examples/,
// when present, into the custom node-type directory.
func seedCustomNodeTypeExamples(frameworkRoot, customNodeTypesDir string) error {
	examplesSrc := filepath.Join(frameworkRoot, "custom-node-examples")
	if _, err := os.Stat(examplesSrc); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return fmt.Errorf("stat %q: %w", examplesSrc, err)
	}
	if err := copyDir(examplesSrc, customNodeTypesDir); err != nil {
		return fmt.Errorf("seed custom node type examples: %w", err)
	}
	return nil
}

// copyDir copies the tree at src into dst, refusing any symlink and keeping
// every file dst already has: a home recreated after its config.toml was
// deleted keeps the user's own node types.
func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			// #nosec G301 -- node type directories are read like the rest of the home.
			return os.MkdirAll(target, 0o755)
		case d.Type()&os.ModeSymlink != 0:
			// A symlink could point outside the framework tree
			return fmt.Errorf("seed %q: refusing to copy a symlink", path)
		default:
			if err := copyFile(path, target); !errors.Is(err, fs.ErrExist) {
				return err
			}
			return nil
		}
	})
}

// copyFile copies src to a new file dst with src's permissions; an existing
// dst is an fs.ErrExist error.
func copyFile(src, dst string) error {
	// #nosec G304 -- src is under the framework's own versioned tree, dst under the backend-controlled home directory.
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open %q: %w", src, err)
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return fmt.Errorf("stat %q: %w", src, err)
	}
	// #nosec G304 -- dst is under the backend-controlled home directory.
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return fmt.Errorf("create %q: %w", dst, err)
	}
	defer func() { _ = out.Close() }()
	if _, err := io.Copy(out, in); err != nil {
		return fmt.Errorf("copy %q to %q: %w", src, dst, err)
	}
	return out.Close()
}
