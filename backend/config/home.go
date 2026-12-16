package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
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

// Bootstrap ensures home holds a config.toml derived from frameworkRoot's
// and returns its path. A new home gets the layout of homeConfig, its
// directories and the example custom node types; an existing one is
// migrated, its missing keys taking the values a new home would get, and the
// returned Migration says what changed. The whole step holds the sidecar lock.
func Bootstrap(frameworkRoot, home string) (string, Migration, error) {
	configPath := filepath.Join(home, "config.toml")
	// #nosec G301 -- node containers, running as other users, read the home's content through bind mounts; config.toml itself is written 0600.
	if err := os.MkdirAll(home, 0o755); err != nil {
		return "", Migration{}, fmt.Errorf("create home %q: %w", home, err)
	}
	lock, err := lockConfig(configPath)
	if err != nil {
		return "", Migration{}, err
	}
	defer func() { _ = lock.file.Close() }()
	canonical := filepath.Join(frameworkRoot, "config.toml")
	cfg, err := homeConfig(canonical, home)
	if err != nil {
		return "", Migration{}, err
	}
	switch _, err := os.Stat(lock.path); {
	case err == nil:
		migration, err := migrateHome(lock.path, canonical, cfg)
		migration.Path = configPath
		return configPath, migration, err
	case !os.IsNotExist(err):
		return "", Migration{}, fmt.Errorf("stat %q: %w", configPath, err)
	}
	if err := createHome(frameworkRoot, lock.path, cfg); err != nil {
		return "", Migration{}, err
	}
	return configPath, Migration{}, nil
}

// migrateHome migrates the existing home configuration at path, its missing
// keys taking their values from cfg, the configuration a new home gets.
func migrateHome(path, canonical string, cfg *AppConfig) (Migration, error) {
	values, err := homeValues(cfg)
	if err != nil {
		return Migration{}, err
	}
	return migrateLocked(path, canonical, values)
}

// createHome creates the home's writable directories, seeds the example
// custom node types from frameworkRoot and writes cfg to path.
func createHome(frameworkRoot, path string, cfg *AppConfig) error {
	dirs := append([]string{cfg.Paths.ScenariosDir, cfg.Paths.CustomNodeTypesDir, cfg.Paths.VMDir}, cfg.VCS.LocalRepositoryRoots...)
	if cfg.VCS.RecoveryDir != "" {
		dirs = append(dirs, cfg.VCS.RecoveryDir)
	}
	for _, dir := range dirs {
		// #nosec G301 -- node containers, running as other users, read the home's content through bind mounts; config.toml itself is written 0600.
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create %q: %w", dir, err)
		}
	}
	if err := seedCustomNodeTypeExamples(frameworkRoot, cfg.Paths.CustomNodeTypesDir); err != nil {
		return err
	}
	if err := saveLocked(path, cfg); err != nil {
		return fmt.Errorf("write %q: %w", path, err)
	}
	return nil
}

// homeConfig is the configuration a new home gets: the canonical config.toml
// with scenarios, custom node types, VM images and uploads under home, and a
// relative repository root, recovery or wireless work directory resolved
// into it. Every other value, read-only framework paths included, is kept.
func homeConfig(canonical, home string) (*AppConfig, error) {
	cfg, err := Load(canonical)
	if err != nil {
		return nil, fmt.Errorf("load framework config: %w", err)
	}
	cfg.Paths.ScenariosDir = filepath.Join(home, "scenarios")
	cfg.Paths.CustomNodeTypesDir = filepath.Join(home, "nodes", "custom")
	cfg.Paths.VMDir = filepath.Join(home, "vm")
	cfg.Management.UploadDir = filepath.Join(home, "uploads")
	for i, root := range cfg.VCS.LocalRepositoryRoots {
		if !filepath.IsAbs(root) {
			cfg.VCS.LocalRepositoryRoots[i] = filepath.Join(home, root)
		}
	}
	cfg.VCS.RecoveryDir = inHome(home, cfg.VCS.RecoveryDir)
	cfg.Wireless.WorkDir = inHome(home, cfg.Wireless.WorkDir)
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

// homeValues returns a mapping from each canonical key to its value in cfg,
// as TOML encodes it; a key cfg does not model keeps its canonical value.
func homeValues(cfg *AppConfig) (func(canonicalKey, any) any, error) {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(cfg); err != nil {
		return nil, fmt.Errorf("encode home config: %w", err)
	}
	var raw map[string]any
	md, err := toml.Decode(buf.String(), &raw)
	if err != nil {
		return nil, fmt.Errorf("decode home config: %w", err)
	}
	return func(k canonicalKey, canonical any) any {
		if !md.IsDefined(k.path()...) {
			return canonical
		}
		return valueAt(raw, toml.Key(k.path()))
	}, nil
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
