package vcs

import (
	"slices"
	"strings"
)

// WorkingFile is one file of a scenario's src/ as the working tree holds
// it: Path relative to src/, Mode, the blob id of its content and its size.
type WorkingFile = TreeEntry

// Compare lists the added, deleted and modified (content or mode) paths of
// working against committed, sorted by path.
func Compare(working []WorkingFile, committed []TreeEntry) []Change {
	before := make(map[string]TreeEntry, len(committed))
	for _, e := range committed {
		before[e.Path] = e
	}
	// Each working file is added, modified or unchanged
	var out []Change
	for _, w := range working {
		e, ok := before[w.Path]
		switch {
		case !ok:
			out = append(out, Change{Path: w.Path, Kind: ChangeAdded, ToMode: w.Mode, ToHash: w.Hash, ToSize: w.Size})
		case e.Hash != w.Hash || e.Mode != w.Mode:
			out = append(out, Change{Path: w.Path, Kind: ChangeModified, FromMode: e.Mode, ToMode: w.Mode, FromHash: e.Hash, ToHash: w.Hash, FromSize: e.Size, ToSize: w.Size})
		}
		delete(before, w.Path)
	}
	// What the working tree no longer holds is deleted
	for _, e := range before {
		out = append(out, Change{Path: e.Path, Kind: ChangeDeleted, FromMode: e.Mode, FromHash: e.Hash, FromSize: e.Size})
	}
	slices.SortFunc(out, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	return out
}

// ToFileSpecs converts a working listing to the specs the tree builder
// takes.
func ToFileSpecs(working []WorkingFile) []FileSpec {
	out := make([]FileSpec, len(working))
	for i, w := range working {
		out[i] = FileSpec{Path: w.Path, Mode: w.Mode, Hash: w.Hash}
	}
	return out
}
