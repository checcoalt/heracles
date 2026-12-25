package config

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// VCS holds settings for a scenario's local version control: where local
// repositories may be read from, the commit author, and the limits
// of every import, branch switch, commit preparation and diff.
type VCS struct {
	// LocalRepositoryRoots are the directories a local repository may be
	// imported or linked from; empty disables local import and link.
	LocalRepositoryRoots []string `toml:"local_repository_roots"`
	// AuthorName and AuthorEmail are the author of every commit; while either
	// is empty no commit is recorded.
	AuthorName  string `toml:"author_name"`
	AuthorEmail string `toml:"author_email"`
	// ImportMaxBytes caps the object bytes replicated from a source
	// repository.
	ImportMaxBytes int64 `toml:"import_max_bytes"`
	// ImportMaxObjects caps the objects replicated the same way.
	ImportMaxObjects int64 `toml:"import_max_objects"`
	// SubtreeMaxFiles caps the files of a scenario imported, applied to src/, or
	// committed, and the entries of an imported archive.
	SubtreeMaxFiles int `toml:"subtree_max_files"`
	// SubtreeMaxFileBytes caps one file of such a scenario.
	SubtreeMaxFileBytes int64 `toml:"subtree_max_file_bytes"`
	// SubtreeMaxBytes caps the sum of the sizes of its files.
	SubtreeMaxBytes int64 `toml:"subtree_max_bytes"`
	// SubtreeMaxPathBytes caps one slash path in it, relative to src/.
	SubtreeMaxPathBytes int `toml:"subtree_max_path_bytes"`
	// BranchNameMaxBytes caps a branch name, which becomes a file path.
	BranchNameMaxBytes int `toml:"branch_name_max_bytes"`
	// DiffMaxBytes caps the unified diff text shown for one file, and for all
	// those of a commit preparation together.
	DiffMaxBytes int64 `toml:"diff_max_bytes"`
	// DiffMaxFileBytes is the largest file that gets a textual diff.
	DiffMaxFileBytes int64 `toml:"diff_max_file_bytes"`
	// DiffTimeout caps the time spent computing that text.
	DiffTimeout time.Duration `toml:"diff_timeout"`
	// OperationTimeout bounds one local version-control operation.
	OperationTimeout time.Duration `toml:"operation_timeout"`
	// PreparationTTL is how long a commit preparation stays valid without
	// being committed.
	PreparationTTL time.Duration `toml:"preparation_ttl"`
	// CommitMessageMaxBytes caps a commit message.
	CommitMessageMaxBytes int `toml:"commit_message_max_bytes"`
	// HistoryPageSize caps the commits a history lists.
	HistoryPageSize int `toml:"history_page_size"`
}

// validate checks every root is not blank, the author fits a commit and every
// limit is positive.
func (v VCS) validate() error {
	for _, root := range v.LocalRepositoryRoots {
		if strings.TrimSpace(root) == "" {
			return errors.New("config: vcs.local_repository_roots must not contain a blank entry")
		}
	}
	// Either would add or break a line of the commit's header
	for key, value := range map[string]string{"vcs.author_name": v.AuthorName, "vcs.author_email": v.AuthorEmail} {
		if strings.ContainsFunc(value, func(r rune) bool { return unicode.IsControl(r) || r == '<' || r == '>' }) {
			return fmt.Errorf("config: %s must not contain a line break, a control character, '<' or '>'", key)
		}
	}
	return cmp.Or(
		positive("vcs.import_max_bytes", v.ImportMaxBytes),
		positive("vcs.import_max_objects", v.ImportMaxObjects),
		positive("vcs.subtree_max_files", v.SubtreeMaxFiles),
		positive("vcs.subtree_max_file_bytes", v.SubtreeMaxFileBytes),
		positive("vcs.subtree_max_bytes", v.SubtreeMaxBytes),
		positive("vcs.subtree_max_path_bytes", v.SubtreeMaxPathBytes),
		positive("vcs.branch_name_max_bytes", v.BranchNameMaxBytes),
		positive("vcs.diff_max_bytes", v.DiffMaxBytes),
		positive("vcs.diff_max_file_bytes", v.DiffMaxFileBytes),
		positive("vcs.diff_timeout", v.DiffTimeout),
		positive("vcs.operation_timeout", v.OperationTimeout),
		positive("vcs.preparation_ttl", v.PreparationTTL),
		positive("vcs.commit_message_max_bytes", v.CommitMessageMaxBytes),
		positive("vcs.history_page_size", v.HistoryPageSize),
	)
}
