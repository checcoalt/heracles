package sources

import (
	"path"
	"strings"

	"heracles/backend/domain/scenario/storage"
)

// Scope is the set of source changes a mutation may make; Mutate reports any
// other change observed while it ran as ErrExternalChange.
type Scope struct {
	// paths are src/-relative slash paths, each covering its ancestors and
	// descendants.
	paths []string
	// all admits every change.
	all bool
}

// Paths scopes a mutation to the given src/-relative slash paths, each with
// its ancestors (a parent directory it creates) and its descendants (the
// contents of a directory it moves).
func Paths(paths ...string) Scope {
	clean := make([]string, len(paths))
	for i, p := range paths {
		clean[i] = path.Clean(p)
	}
	return Scope{paths: clean}
}

// Descriptor scopes a mutation to the scenario descriptor and its node types.
func Descriptor() Scope {
	return Paths(storage.DescriptorFile, storage.TypesDir)
}

// All scopes a mutation that replaces the whole source tree (a branch
// switch).
func All() Scope {
	return Scope{all: true}
}

// outside returns, sorted, the changes from before to after that s does not
// cover.
func (s Scope) outside(before, after storage.SourceState) []string {
	if s.all {
		return nil
	}
	var out []string
	for _, change := range before.Changes(after) {
		if !s.coversPath(change) {
			out = append(out, change)
		}
	}
	return out
}

// coversPath reports whether a src/-relative path is one of s's paths, an
// ancestor or a descendant of one.
func (s Scope) coversPath(change string) bool {
	for _, p := range s.paths {
		if change == p || strings.HasPrefix(change, p+"/") || strings.HasPrefix(p, change+"/") {
			return true
		}
	}
	return false
}
