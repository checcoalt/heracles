package deployment

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"heracles/backend/adapters/docker"
	"heracles/backend/schema"
)

// applyBinds adds node's binds to spec: a host folder is checked against the
// allowlist and mounted; a file of the scenario, read afresh from srcDir on every
// deploy and redeploy, is copied into the container before it starts, with its
// permission bits, or staged under specDir and mounted read-only.
func (m *Manager) applyBinds(ctx context.Context, spec *docker.ContainerSpec, node schema.Node, srcDir, specDir string) error {
	for _, b := range node.Binds {
		if b.FromHost() {
			if err := validateHostBind(b, m.cfg); err != nil {
				return err
			}
			mount := b.Source + ":" + b.Path
			if b.Mode != schema.BindReadWrite {
				mount += ":ro"
			}
			spec.Binds = append(spec.Binds, mount)
			continue
		}
		hostPath, info, err := srcFile(srcDir, b.Source, "bind")
		if err != nil {
			return err
		}
		content, err := os.ReadFile(hostPath) // #nosec G304 -- srcFile confined hostPath to srcDir.
		if err != nil {
			return fmt.Errorf("read bind %q: %w", b.Source, err)
		}
		if b.Mode == schema.BindCopy {
			spec.Files = append(spec.Files, docker.ContainerFile{Path: b.Path, Content: content, Mode: info.Mode().Perm()})
			continue
		}
		// Named after the node and the whole path, escaped: no two binds share a name
		staged, err := m.writeArtifact(ctx, specDir, url.PathEscape(node.Name+"/"+b.Source), content, specFilePerm)
		if err != nil {
			return err
		}
		spec.Binds = append(spec.Binds, staged+":"+b.Path+":ro")
	}
	return nil
}

// bindDenylist are the host roots an authored bind may never target, whatever
// the allowlist says. The check is lexical, so both spellings of /run are
// listed. Framework-generated binds never reach it: their host paths live
// under Heracles-owned directories.
var bindDenylist = []string{
	"/etc", "/root", "/boot", "/sys", "/proc", "/dev", "/run", "/var/run", "/var/lib/docker",
}

// validateHostBind checks a bind of a host path (checkHostPath), as written and
// where its links lead, so none takes it past what cfg permits.
func validateHostBind(bind schema.Bind, cfg ManagerConfig) error {
	if err := checkHostPath(bind.Source, cfg); err != nil {
		return fmt.Errorf("bind %q: %w", bind, err)
	}
	resolved, err := filepath.EvalSymlinks(bind.Source)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // Docker's to refuse
	}
	if err != nil {
		return fmt.Errorf("bind %q: resolve the host path: %w", bind, err)
	}
	if err := checkHostPath(resolved, cfg); err != nil {
		return fmt.Errorf("bind %q leads elsewhere: %w", bind, err)
	}
	return nil
}

// checkHostPath refuses the clean host path p when it is under the denylist, when it
// holds or is inside one of cfg's OwnDirs, and when no prefix of the allowlist
// covers it: an empty allowlist denies every path.
func checkHostPath(p string, cfg ManagerConfig) error {
	if isDenylisted(p) {
		return fmt.Errorf("host path %q is never permitted", p)
	}
	for _, own := range cfg.OwnDirs {
		dirs := []string{own}
		if resolved, err := filepath.EvalSymlinks(own); err == nil {
			dirs = append(dirs, resolved)
		}
		if underAnyPrefix(p, dirs) || slices.ContainsFunc(dirs, func(dir string) bool { return underAnyPrefix(dir, []string{p}) }) {
			return fmt.Errorf("host path %q is in, or contains, %q, where Heracles keeps the scenarios, their passwords and keys", p, own)
		}
	}
	if !underAnyPrefix(p, cfg.BindMountAllowlist) {
		return fmt.Errorf("host path %q is not under this host's configured deployment.bind_mount_allowlist", p)
	}
	return nil
}

// isDenylisted reports whether the clean path is the root or sits under a
// bindDenylist root.
func isDenylisted(clean string) bool {
	if clean == "/" {
		return true
	}
	return underAnyPrefix(clean, bindDenylist)
}

// underAnyPrefix reports whether the clean path equals or sits under one of
// prefixes, by whole path segments; the prefix "/" matches every path.
func underAnyPrefix(clean string, prefixes []string) bool {
	for _, p := range prefixes {
		p = filepath.Clean(p)
		if p == "/" || clean == p || strings.HasPrefix(clean, p+"/") {
			return true
		}
	}
	return false
}
