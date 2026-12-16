package vcs

import (
	"bytes"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// SubtreeLimits bounds a scenario subtree being imported, applied, or
// committed.
type SubtreeLimits struct {
	// MaxFiles is the most files the subtree may hold.
	MaxFiles int
	// MaxFileBytes is the largest single file.
	MaxFileBytes int64
	// MaxTotalBytes is the largest sum of file sizes.
	MaxTotalBytes int64
	// MaxPathBytes is the longest slash path within the subtree.
	MaxPathBytes int
}

// maxComponentLen bounds one path component (NAME_MAX on Linux and the
// macOS default).
const maxComponentLen = 255

// windowsReserved are the device names NTFS refuses as a file name,
// compared case-insensitively and without extension.
var windowsReserved = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// lfsPointerPrefix opens every Git LFS pointer file.
var lfsPointerPrefix = []byte("version https://git-lfs.github.com/spec/")

// LFSProbeBytes is how many leading bytes of a file IsLFSPointer needs.
const LFSProbeBytes = 64

// RootScenarioPath is the scenario path of a src/ at the repository root;
// "" is never read as the root.
const RootScenarioPath = "."

// ValidateScenarioPath checks a repository directory whose src/scenario.yaml
// is a descriptor: RootScenarioPath, or a clean relative slash path every
// supported filesystem accepts (e.g. "scenarios/water-plant").
func ValidateScenarioPath(p string) error {
	if p == RootScenarioPath {
		return nil
	}
	if why := slashPathProblem(p); why != "" {
		return fmt.Errorf("path %q: %s: %w", p, why, ErrInvalidScenarioPath)
	}
	return nil
}

// slashPathProblem names what makes p unusable as a clean relative slash
// path on the supported filesystems, or "" when it is fine.
func slashPathProblem(p string) string {
	switch {
	case p == "":
		return "empty"
	case strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/"):
		return "must be relative without a trailing slash"
	case path.Clean(p) != p:
		return "must be a clean slash path"
	}
	// Each component: no dot segments, no .git in any case or NTFS short name, portable
	for _, comp := range strings.Split(p, "/") {
		switch {
		case comp == "." || comp == "..":
			return "must not contain . or .. components"
		case strings.EqualFold(comp, ".git") || strings.EqualFold(comp, "git~1"):
			return "must not contain a .git component"
		}
		if why := componentProblem(comp); why != "" {
			return why
		}
	}
	return ""
}

// componentProblem names what makes one non-empty path component unusable
// on one of the supported filesystems (ext4, APFS, NTFS), or "".
func componentProblem(comp string) string {
	switch {
	case !utf8.ValidString(comp):
		return fmt.Sprintf("component %q is not valid UTF-8", comp)
	case len(comp) > maxComponentLen:
		return fmt.Sprintf("component %q is longer than %d bytes", comp, maxComponentLen)
	case strings.HasSuffix(comp, ".") || strings.HasSuffix(comp, " "):
		return fmt.Sprintf("component %q ends with a dot or a space", comp)
	}
	for _, r := range comp {
		if r < 0x20 || r == 0x7f || strings.ContainsRune("\\:*?\"<>|", r) {
			return fmt.Sprintf("component %q contains %q", comp, r)
		}
	}
	base := strings.ToUpper(comp)
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	if windowsReserved[base] {
		return fmt.Sprintf("component %q is a reserved device name", comp)
	}
	return ""
}

// CheckPortability refuses a subtree listing with non-file modes, paths the
// supported filesystems reject or would merge, or sizes over limits; every
// failure wraps ErrUnsupportedContent.
func CheckPortability(entries []TreeEntry, limits SubtreeLimits) error {
	fail := func(why string) error {
		return fmt.Errorf("%s: %w", why, ErrUnsupportedContent)
	}
	overLimit := func(why string) error {
		return fmt.Errorf("%s: %w: %w", why, ErrUnsupportedContent, ErrLimitExceeded)
	}
	if len(entries) > limits.MaxFiles {
		return overLimit(fmt.Sprintf("%d files exceed the limit of %d", len(entries), limits.MaxFiles))
	}
	var total int64
	names := map[string]foldedName{}
	for _, e := range entries {
		// Mode, then size budget, then path, then collisions
		if why := entryModeProblem(e); why != "" {
			return fail(why)
		}
		if e.Size > limits.MaxFileBytes {
			return overLimit(fmt.Sprintf("%q is %d bytes, over the %d-byte limit", e.Path, e.Size, limits.MaxFileBytes))
		}
		total += e.Size
		if total > limits.MaxTotalBytes {
			return overLimit(fmt.Sprintf("the subtree exceeds %d bytes", limits.MaxTotalBytes))
		}
		if len(e.Path) > limits.MaxPathBytes {
			return overLimit(fmt.Sprintf("%q is longer than %d bytes", e.Path, limits.MaxPathBytes))
		}
		if why := slashPathProblem(e.Path); why != "" {
			return fail(fmt.Sprintf("%q: %s", e.Path, why))
		}
		if err := foldPath(names, e.Path); err != nil {
			return err
		}
	}
	return nil
}

// entryModeProblem names why e is not a regular or executable file, or "".
func entryModeProblem(e TreeEntry) string {
	switch e.Mode {
	case ModeRegular, ModeExecutable:
		return ""
	case ModeSymlink:
		return fmt.Sprintf("%q is a symbolic link", e.Path)
	case ModeSubmodule:
		return fmt.Sprintf("%q is a submodule", e.Path)
	default:
		return fmt.Sprintf("%q has an unsupported mode", e.Path)
	}
}

// foldedName is the first spelling seen for a folded name, and whether it
// named a directory.
type foldedName struct {
	spelling string
	dir      bool
}

// foldPath records p and each of its directory prefixes in names under
// their NFC lower-case fold, and refuses one that a case- or
// normalization-insensitive filesystem would merge with an earlier entry.
func foldPath(names map[string]foldedName, p string) error {
	comps := strings.Split(p, "/")
	for i := range comps {
		spelling := strings.Join(comps[:i+1], "/")
		dir := i < len(comps)-1
		key := strings.ToLower(norm.NFC.String(spelling))
		seen, ok := names[key]
		switch {
		case !ok:
			names[key] = foldedName{spelling: spelling, dir: dir}
		case seen.dir != dir:
			return fmt.Errorf("%q and %q are a file and a directory a case-insensitive filesystem would merge: %w", seen.spelling, spelling, ErrUnsupportedContent)
		case seen.spelling != spelling:
			return fmt.Errorf("%q and %q differ only by case or Unicode normalization: %w", seen.spelling, spelling, ErrUnsupportedContent)
		}
	}
	return nil
}

// IsLFSPointer reports whether head, a file's first LFSProbeBytes bytes,
// opens a Git LFS pointer file.
func IsLFSPointer(head []byte) bool {
	return bytes.HasPrefix(head, lfsPointerPrefix)
}

// SrcPrefix is the repository path of the src/ tree of the scenario at
// scenarioPath: "src" for the root, "<path>/src" otherwise.
func SrcPrefix(scenarioPath string) string {
	if scenarioPath == RootScenarioPath {
		return "src"
	}
	return scenarioPath + "/src"
}

// InScenario reports whether the repository path p lies inside the
// directory of the scenario at scenarioPath; the root holds everything.
func InScenario(scenarioPath, p string) bool {
	if scenarioPath == RootScenarioPath {
		return true
	}
	return strings.HasPrefix(p, scenarioPath+"/")
}

// ScenarioPaths returns every directory of a flattened whole-tree listing
// that holds a descriptor at <dir>/src/scenario.yaml, the root first, then
// the others in listing order. A scenario lying inside another one's src/
// is left out: their sources would overlap.
func ScenarioPaths(entries []TreeEntry) []string {
	const descriptor = "src/scenario.yaml"
	// Collect every directory holding a descriptor
	var found []string
	for _, e := range entries {
		if e.Path == descriptor {
			found = append([]string{RootScenarioPath}, found...)
			continue
		}
		if dir, ok := strings.CutSuffix(e.Path, "/"+descriptor); ok && ValidateScenarioPath(dir) == nil {
			found = append(found, dir)
		}
	}
	// Drop those nested in another scenario's src/
	var out []string
	for _, dir := range found {
		nested := false
		for _, other := range found {
			if other != dir && strings.HasPrefix(dir+"/", SrcPrefix(other)+"/") {
				nested = true
				break
			}
		}
		if !nested {
			out = append(out, dir)
		}
	}
	return out
}
