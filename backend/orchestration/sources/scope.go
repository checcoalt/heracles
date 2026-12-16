package sources

import (
	"path"
	"strings"

	"heracles/backend/domain/scenario/storage"
)

// nodesDir is the src/-relative directory of a scenario's local node types.
const nodesDir = "nodes"

// Scope is the set of source changes a mutation may make; Mutate reports any
// other change observed while it ran as ErrExternalChange.
type Scope struct {
	// paths are src/-relative slash paths, each covering its ancestors and
	// descendants.
	paths []string
	// dependencies admits adding or dropping a shared-type reference.
	dependencies bool
	// types are the shared types turned into local copies: their dependency
	// must disappear, and no other dependency may change.
	types map[string]bool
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

// Descriptor scopes a mutation to the scenario descriptor, including the
// shared types it starts or stops referencing. A change to a type referenced
// both before and after stays out of scope.
func Descriptor() Scope {
	return Scope{paths: []string{descriptorPath}, dependencies: true}
}

// Materialized scopes a mutation that copies the given shared types into
// src/nodes/: the copies (with src/nodes/ itself, as their ancestor) and the
// disappearance of exactly those types' shared dependencies. Any other file
// under src/nodes/ stays out of scope.
func Materialized(typeIDs ...string) Scope {
	paths := make([]string, 0, len(typeIDs))
	types := make(map[string]bool, len(typeIDs))
	for _, id := range typeIDs {
		paths = append(paths, nodesDir+"/"+id+".yaml")
		types[id] = true
	}
	return Scope{paths: paths, types: types}
}

// All scopes a mutation that replaces the whole source tree (a branch
// switch), dependency changes included.
func All() Scope {
	return Scope{all: true}
}

// outside returns, sorted, the changes from before to after that s does not
// cover.
func (s Scope) outside(before, after storage.SourceState) []string {
	if s.all {
		return nil
	}
	kept := keptTypes(before, after)
	var out []string
	for _, change := range before.Changes(after) {
		if !s.admits(change, kept) {
			out = append(out, change)
		}
	}
	return out
}

// admits reports whether one Changes entry is within s, given the types
// referenced both before and after the mutation.
func (s Scope) admits(change string, kept map[string]bool) bool {
	typeID, isType := strings.CutPrefix(change, storage.DependencyChangePrefix)
	switch {
	case isType && kept[typeID]:
		return false
	case isType && s.types != nil:
		return s.types[typeID]
	case isType:
		return s.dependencies
	default:
		return s.coversPath(change)
	}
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

// keptTypes returns the shared types referenced both before and after.
func keptTypes(before, after storage.SourceState) map[string]bool {
	referenced := make(map[string]bool, len(before.Dependencies))
	for _, d := range before.Dependencies {
		referenced[d.TypeID] = true
	}
	kept := map[string]bool{}
	for _, d := range after.Dependencies {
		if referenced[d.TypeID] {
			kept[d.TypeID] = true
		}
	}
	return kept
}
