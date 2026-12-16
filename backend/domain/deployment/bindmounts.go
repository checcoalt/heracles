package deployment

import (
	"fmt"
	"path/filepath"
	"strings"
)

// bindDenylist are the host roots an authored bind may never target, whatever
// the allowlist says. The check is lexical, so both spellings of /run are
// listed. Framework-generated binds never reach it: their host paths live
// under Heracles-owned directories.
var bindDenylist = []string{
	"/etc", "/root", "/boot", "/sys", "/proc", "/dev", "/run", "/var/run", "/var/lib/docker",
}

// validateAuthoredBind checks an authored absolute bind
// ("hostPath:containerPath[:ro]"): its host side must be outside the
// denylist and under a prefix of allowlist, both as written and after
// resolving symlinks. An empty allowlist denies every bind.
func validateAuthoredBind(bind string, allowlist []string) error {
	host, _, ok := strings.Cut(bind, ":")
	if !ok {
		return fmt.Errorf("bind %q must be \"hostPath:containerPath[:ro]\"", bind)
	}
	clean := filepath.Clean(host)
	if isDenylisted(clean) {
		return fmt.Errorf("bind %q: host path %q is never permitted", bind, host)
	}
	if !underAnyPrefix(clean, allowlist) {
		return fmt.Errorf("bind %q: host path %q is not under this host's configured deployment.bind_mount_allowlist", bind, host)
	}
	// A symlink must not lead the bind out of the checked roots; a missing path is Docker's to report
	if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != clean {
		if isDenylisted(resolved) {
			return fmt.Errorf("bind %q: host path %q resolves to the never-permitted %q", bind, host, resolved)
		}
		if !underAnyPrefix(resolved, allowlist) {
			return fmt.Errorf("bind %q: host path %q resolves to %q, which is not under this host's configured deployment.bind_mount_allowlist", bind, host, resolved)
		}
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
