package config

import (
	"cmp"
	"errors"
	"strings"
	"time"
)

// VCS holds settings for a scenario's local version control: where local
// repositories may be read from, the fallback commit author, and the limits
// of every import, branch switch, commit preparation and diff.
type VCS struct {
	// LocalRepositoryRoots are the directories a local repository may be
	// imported or linked from; empty disables local import and link.
	LocalRepositoryRoots []string `toml:"local_repository_roots"`
	// AuthorName and AuthorEmail are the commit author used when a request
	// names none; both empty requires every commit to name one.
	AuthorName  string `toml:"author_name"`
	AuthorEmail string `toml:"author_email"`
	// ImportMaxBytes caps the object bytes replicated from a source
	// repository.
	ImportMaxBytes int64 `toml:"import_max_bytes"`
	// ImportMaxObjects caps the objects replicated the same way.
	ImportMaxObjects int64 `toml:"import_max_objects"`
	// SubtreeMaxFiles caps the files of a scenario subtree imported,
	// applied to src/, or committed.
	SubtreeMaxFiles int `toml:"subtree_max_files"`
	// SubtreeMaxFileBytes caps one file of such a subtree.
	SubtreeMaxFileBytes int64 `toml:"subtree_max_file_bytes"`
	// SubtreeMaxBytes caps the sum of a subtree's file sizes.
	SubtreeMaxBytes int64 `toml:"subtree_max_bytes"`
	// SubtreeMaxPathBytes caps one slash path within such a subtree.
	SubtreeMaxPathBytes int `toml:"subtree_max_path_bytes"`
	// BranchNameMaxBytes caps a branch name, which becomes a file path.
	BranchNameMaxBytes int `toml:"branch_name_max_bytes"`
	// DiffMaxBytes caps the unified diff text a commit preparation shows.
	DiffMaxBytes int64 `toml:"diff_max_bytes"`
	// DiffMaxFileBytes is the largest file that gets a textual diff.
	DiffMaxFileBytes int64 `toml:"diff_max_file_bytes"`
	// OperationTimeout bounds one local version-control operation.
	OperationTimeout time.Duration `toml:"operation_timeout"`
	// PreparationTTL is how long a commit preparation stays valid without
	// being committed.
	PreparationTTL time.Duration `toml:"preparation_ttl"`
	// PreparationMax caps the live preparations per scenario.
	PreparationMax int `toml:"preparation_max"`
	// CommitMessageMaxBytes caps a commit message.
	CommitMessageMaxBytes int `toml:"commit_message_max_bytes"`
	// HistoryPageSize caps the commits one history read returns.
	HistoryPageSize int `toml:"history_page_size"`
	// RecoveryDir is where a linked scenario's recovery archive is written
	// before it is deleted or unlinked; empty refuses both.
	RecoveryDir string `toml:"recovery_dir"`
}

// validate checks every root and the recovery directory are not blank and
// every limit is positive.
func (v VCS) validate() error {
	for _, root := range v.LocalRepositoryRoots {
		if strings.TrimSpace(root) == "" {
			return errors.New("config: vcs.local_repository_roots must not contain a blank entry")
		}
	}
	if err := cmp.Or(
		positive("vcs.import_max_bytes", v.ImportMaxBytes),
		positive("vcs.import_max_objects", v.ImportMaxObjects),
		positive("vcs.subtree_max_files", v.SubtreeMaxFiles),
		positive("vcs.subtree_max_file_bytes", v.SubtreeMaxFileBytes),
		positive("vcs.subtree_max_bytes", v.SubtreeMaxBytes),
		positive("vcs.subtree_max_path_bytes", v.SubtreeMaxPathBytes),
		positive("vcs.branch_name_max_bytes", v.BranchNameMaxBytes),
		positive("vcs.diff_max_bytes", v.DiffMaxBytes),
		positive("vcs.diff_max_file_bytes", v.DiffMaxFileBytes),
		positive("vcs.operation_timeout", v.OperationTimeout),
		positive("vcs.preparation_ttl", v.PreparationTTL),
		positive("vcs.preparation_max", v.PreparationMax),
		positive("vcs.commit_message_max_bytes", v.CommitMessageMaxBytes),
		positive("vcs.history_page_size", v.HistoryPageSize),
	); err != nil {
		return err
	}
	if v.RecoveryDir != "" && strings.TrimSpace(v.RecoveryDir) == "" {
		return errors.New("config: vcs.recovery_dir must not be blank")
	}
	return nil
}
