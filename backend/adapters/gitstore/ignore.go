package gitstore

import (
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// IgnoreFile is one repository-relative .gitignore and its current bytes.
// Files outside the scenario's working src/ come from the selected commit;
// callers supply the working copies of those inside src/.
type IgnoreFile struct {
	// Path is repository-relative, ending in .gitignore.
	Path string
	// Content is the file's bytes.
	Content []byte
}

// IgnoreMatcher applies repository .gitignore rules to repository-relative
// paths. It checks excluded parents as well: a negation cannot resurrect
// a child of an excluded directory.
type IgnoreMatcher struct {
	matcher gitignore.Matcher
}

// NewIgnoreMatcher builds the matcher with deeper files taking precedence
// over their ancestors and the last matching line winning within one file.
// It does not load machine-specific global excludes or info/exclude.
func NewIgnoreMatcher(files []IgnoreFile) IgnoreMatcher {
	// Shallow files first, so deeper ones take precedence
	files = append([]IgnoreFile(nil), files...)
	sort.Slice(files, func(i, j int) bool {
		a, b := strings.Count(files[i].Path, "/"), strings.Count(files[j].Path, "/")
		if a != b {
			return a < b
		}
		return files[i].Path < files[j].Path
	})
	// Parse each file's lines in the directory it lives in
	var patterns []gitignore.Pattern
	for _, file := range files {
		var domain []string
		if dir := path.Dir(file.Path); dir != "." {
			domain = strings.Split(dir, "/")
		}
		for _, line := range strings.Split(string(file.Content), "\n") {
			line = strings.TrimSuffix(line, "\r")
			if !strings.HasSuffix(line, "\\ ") {
				line = strings.TrimRight(line, " ")
			}
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			// A trailing /** excludes descendants, not the directory itself.
			// Requiring a final component preserves Git's !child exceptions.
			if strings.HasSuffix(line, "/**") {
				line += "/*"
			}
			patterns = append(patterns, gitignore.ParsePattern(line, domain))
		}
	}
	return IgnoreMatcher{matcher: gitignore.NewMatcher(patterns)}
}

// Match reports whether p is ignored, with directories matched explicitly
// before their descendants. An empty path is the repository root.
func (m IgnoreMatcher) Match(p string, isDir bool) bool {
	if m.matcher == nil || p == "" || p == "." {
		return false
	}
	parts := strings.Split(p, "/")
	for i := 1; i < len(parts); i++ {
		if m.matcher.Match(parts[:i], true) {
			return true
		}
	}
	return m.matcher.Match(parts, isDir)
}

// IgnoreFiles reads the selected commit's .gitignore files above prefix,
// from the repository root down to prefix's parent; an empty prefix has
// none. Files at or below prefix belong to the working tree and are not read
// here. Symlinks are never followed. maxBytes bounds all returned contents
// together.
func (s *Store) IgnoreFiles(hash, prefix string, maxBytes int64) ([]IgnoreFile, error) {
	root, err := s.subtree(hash, "")
	if err != nil {
		return nil, err
	}
	var parts []string
	if prefix != "" {
		parts = strings.Split(prefix, "/")
	}
	var files []IgnoreFile
	var total int64
	for i := range parts {
		name := path.Join(strings.Join(parts[:i], "/"), ".gitignore")
		entry, err := root.FindEntry(name)
		if errors.Is(err, object.ErrEntryNotFound) || errors.Is(err, object.ErrDirectoryNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read ignore entry %q: %w", name, err)
		}
		if entry.Mode != filemode.Regular && entry.Mode != filemode.Executable {
			continue
		}
		f, size, err := s.OpenBlob(entry.Hash.String())
		if err != nil {
			return nil, err
		}
		if size > maxBytes-total {
			_ = f.Close()
			return nil, fmt.Errorf("repository ignore files exceed %d bytes: %w", maxBytes, ErrLimitExceeded)
		}
		data, err := io.ReadAll(io.LimitReader(f, size+1))
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		if int64(len(data)) != size {
			return nil, fmt.Errorf("ignore file %q changed size", name)
		}
		total += size
		files = append(files, IgnoreFile{Path: name, Content: data})
	}
	s.trace("read ignore files", "commit", hash, "prefix", prefix, "files", len(files), "bytes", total)
	return files, nil
}
