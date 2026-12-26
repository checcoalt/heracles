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
	// TransferMaxBytes caps the bytes one Git operation moves: those of the
	// objects copied from a local repository, read from GitHub or pushed to it.
	TransferMaxBytes int64 `toml:"transfer_max_bytes"`
	// TransferMaxObjects caps the objects copied or fetched the same way.
	TransferMaxObjects int64 `toml:"transfer_max_objects"`
	// SubtreeMaxFiles caps the files of a scenario imported, applied to src/, or
	// committed, and the entries of an imported archive.
	SubtreeMaxFiles int `toml:"subtree_max_files"`
	// SubtreeMaxFileBytes caps one file of such a scenario.
	SubtreeMaxFileBytes int64 `toml:"subtree_max_file_bytes"`
	// SubtreeMaxBytes caps the sum of the sizes of its files, and an archive
	// uploaded to be imported.
	SubtreeMaxBytes int64 `toml:"subtree_max_bytes"`
	// DiffMaxBytes caps the unified diff text shown for one file, and for all
	// those of a commit preparation together.
	DiffMaxBytes int64 `toml:"diff_max_bytes"`
	// DiffTimeout caps the time spent computing that text.
	DiffTimeout time.Duration `toml:"diff_timeout"`
	// OperationTimeout bounds one local version-control operation.
	OperationTimeout time.Duration `toml:"operation_timeout"`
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
		positive("vcs.transfer_max_bytes", v.TransferMaxBytes),
		positive("vcs.transfer_max_objects", v.TransferMaxObjects),
		positive("vcs.subtree_max_files", v.SubtreeMaxFiles),
		positive("vcs.subtree_max_file_bytes", v.SubtreeMaxFileBytes),
		positive("vcs.subtree_max_bytes", v.SubtreeMaxBytes),
		positive("vcs.diff_max_bytes", v.DiffMaxBytes),
		positive("vcs.diff_timeout", v.DiffTimeout),
		positive("vcs.operation_timeout", v.OperationTimeout),
		positive("vcs.history_page_size", v.HistoryPageSize),
	)
}
