package vcs

import (
	"fmt"
	"strings"
)

// maxBranchNameBytes bounds a branch name, which becomes a file path.
const maxBranchNameBytes = 200

// ValidateBranchName checks name against git's check-ref-format rules for a
// branch, refuses a "refs/" prefix and any name longer than maxBranchNameBytes;
// failures wrap ErrInvalidBranchName.
func ValidateBranchName(name string) error {
	fail := func(why string) error {
		return fmt.Errorf("branch %q: %s: %w", name, why, ErrInvalidBranchName)
	}
	// Whole-name rules
	switch {
	case name == "":
		return fail("empty")
	case len(name) > maxBranchNameBytes:
		return fail("too long")
	case name == "@", name == "HEAD":
		return fail("reserved")
	case strings.HasPrefix(name, "-"):
		return fail("must not start with a dash")
	case strings.HasPrefix(name, "refs/"):
		return fail("must not start with refs/")
	case strings.HasPrefix(name, "/"), strings.HasSuffix(name, "/"):
		return fail("must not start or end with a slash")
	case strings.HasSuffix(name, "."):
		return fail("must not end with a dot")
	case strings.Contains(name, "//"):
		return fail("must not contain consecutive slashes")
	case strings.Contains(name, ".."):
		return fail("must not contain \"..\"")
	case strings.Contains(name, "@{"):
		return fail("must not contain \"@{\"")
	}
	// Forbidden characters
	for _, r := range name {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(" ~^:?*[\\", r) {
			return fail(fmt.Sprintf("must not contain %q", r))
		}
	}
	// Per-component rules
	for _, comp := range strings.Split(name, "/") {
		if strings.HasPrefix(comp, ".") {
			return fail("a component must not start with a dot")
		}
		if strings.HasSuffix(comp, ".lock") {
			return fail("a component must not end with .lock")
		}
	}
	return nil
}
