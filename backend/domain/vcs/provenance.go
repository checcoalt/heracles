package vcs

// Provenance identifies the sources one deploy ran, in terms that outlive
// the process and the machine.
type Provenance struct {
	// Tree is the git tree id of the deploy snapshot's src/: the scenario's
	// own files and the shared node types inlined into src/nodes/.
	Tree string
	// Commit is the head of the selected branch when the snapshot was taken;
	// empty for a scenario not linked to a repository.
	Commit string
	// Clean reports that the versioned src/ (ignored files aside) equals
	// Commit's subtree; false without Commit.
	Clean bool
}
