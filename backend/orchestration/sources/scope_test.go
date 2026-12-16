package sources

import (
	"slices"
	"testing"

	"heracles/backend/domain/scenario/storage"
)

// file is a src/ entry with a distinguishing inode.
func file(p string, inode uint64) storage.SourceEntry {
	return storage.SourceEntry{Path: p, Kind: storage.EntryFile, Stamp: storage.Stamp{Inode: inode}}
}

// dep is a shared-type dependency with a distinguishing inode.
func dep(typeID string, inode uint64) storage.TypeDependency {
	return storage.TypeDependency{TypeID: typeID, Path: "/lib/" + typeID + ".yaml", Stamp: storage.Stamp{Inode: inode}}
}

// TestScopeOutside checks which observed changes each scope reports as made
// outside the mutation.
func TestScopeOutside(t *testing.T) {
	before := storage.SourceState{
		Instance: "i1",
		Entries:  []storage.SourceEntry{file("files/a/b.py", 1), file("files/run.py", 1), file("scenario.yaml", 1)},
		Dependencies: []storage.TypeDependency{
			dep("box", 1), dep("crate", 1), dep("old", 1),
		},
	}
	// The descriptor and both files are rewritten, box is edited while still
	// referenced, crate turns into a local copy, old is replaced by new.
	after := storage.SourceState{
		Instance: "i1",
		Entries: []storage.SourceEntry{
			file("files/a/b.py", 2), file("files/run.py", 2), file("nodes", 1), file("nodes/crate.yaml", 1), file("scenario.yaml", 2),
		},
		Dependencies: []storage.TypeDependency{dep("box", 2), dep("new", 1)},
	}
	tests := []struct {
		name  string
		scope Scope
		want  []string
	}{
		{
			name:  "paths cover themselves and their ancestors only",
			scope: Paths("files/a/b.py"),
			want:  []string{storage.DependencyChangePrefix + "box", storage.DependencyChangePrefix + "crate", storage.DependencyChangePrefix + "new", storage.DependencyChangePrefix + "old", "files/run.py", "nodes", "nodes/crate.yaml", "scenario.yaml"},
		},
		{
			name:  "a directory path covers its descendants and is cleaned",
			scope: Paths("files/", "nodes/./"),
			want:  []string{storage.DependencyChangePrefix + "box", storage.DependencyChangePrefix + "crate", storage.DependencyChangePrefix + "new", storage.DependencyChangePrefix + "old", "scenario.yaml"},
		},
		{
			name:  "descriptor admits added and dropped references, not an edit of a kept type",
			scope: Descriptor(),
			want:  []string{storage.DependencyChangePrefix + "box", "files/a/b.py", "files/run.py", "nodes", "nodes/crate.yaml"},
		},
		{
			name:  "materialized admits its copies and their vanished dependency only",
			scope: Materialized("crate"),
			want:  []string{storage.DependencyChangePrefix + "box", storage.DependencyChangePrefix + "new", storage.DependencyChangePrefix + "old", "files/a/b.py", "files/run.py", "scenario.yaml"},
		},
		{
			name:  "materializing a type that stays referenced is outside",
			scope: Materialized("box"),
			want:  []string{storage.DependencyChangePrefix + "box", storage.DependencyChangePrefix + "crate", storage.DependencyChangePrefix + "new", storage.DependencyChangePrefix + "old", "files/a/b.py", "files/run.py", "nodes/crate.yaml", "scenario.yaml"},
		},
		{
			name:  "all admits everything",
			scope: All(),
			want:  nil,
		},
		{
			name:  "the zero scope admits nothing",
			scope: Scope{},
			want:  []string{storage.DependencyChangePrefix + "box", storage.DependencyChangePrefix + "crate", storage.DependencyChangePrefix + "new", storage.DependencyChangePrefix + "old", "files/a/b.py", "files/run.py", "nodes", "nodes/crate.yaml", "scenario.yaml"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.scope.outside(before, after); !slices.Equal(got, tt.want) {
				t.Fatalf("outside = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestScopeOutsideInstanceChange checks a changed instance identity (the
// scenario was replaced) is outside every scope except All.
func TestScopeOutsideInstanceChange(t *testing.T) {
	before := storage.SourceState{Instance: "i1"}
	after := storage.SourceState{Instance: "i2"}
	for _, scope := range []Scope{Paths("files"), Descriptor(), Materialized("box")} {
		if got := scope.outside(before, after); !slices.Equal(got, []string{""}) {
			t.Fatalf("outside = %q, want the instance change", got)
		}
	}
	if got := All().outside(before, after); got != nil {
		t.Fatalf("All().outside = %q, want nothing", got)
	}
}

// TestScopeCoversPath checks the path rule at its boundaries: a sibling
// sharing a prefix and the empty path are not covered.
func TestScopeCoversPath(t *testing.T) {
	s := Paths("files/a/b.py", "files/dir")
	tests := []struct {
		change string
		want   bool
	}{
		{"files/a/b.py", true},
		{"files/a", true},
		{"files", true},
		{"files/dir/x.py", true},
		{"files/a/c.py", false},
		{"files/dirx", false},
		{"files/a/b.pyc", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := s.coversPath(tt.change); got != tt.want {
			t.Errorf("coversPath(%q) = %v, want %v", tt.change, got, tt.want)
		}
	}
}
