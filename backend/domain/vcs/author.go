package vcs

import (
	"fmt"
	"strings"
	"unicode"
)

// Author is a commit's author identity as a request or the configuration
// supplies it.
type Author struct {
	// Name is the author's display name.
	Name string
	// Email is the author's address.
	Email string
}

// ResolveAuthor trims both authors and returns explicit when complete,
// configured when explicit is empty, else ErrAuthorRequired. A name or
// email holding a control character, '<' or '>' is ErrInvalidAuthor.
func ResolveAuthor(explicit, configured Author) (Author, error) {
	explicit.Name, explicit.Email = strings.TrimSpace(explicit.Name), strings.TrimSpace(explicit.Email)
	configured.Name, configured.Email = strings.TrimSpace(configured.Name), strings.TrimSpace(configured.Email)
	var author Author
	switch {
	case explicit.Name != "" && explicit.Email != "":
		author = explicit
	case explicit.Name != "" || explicit.Email != "":
		return Author{}, ErrAuthorRequired
	case configured.Name != "" && configured.Email != "":
		author = configured
	default:
		return Author{}, ErrAuthorRequired
	}
	// Refuse a value that could add or break a commit header line
	for _, v := range []string{author.Name, author.Email} {
		if strings.ContainsFunc(v, func(r rune) bool { return unicode.IsControl(r) || r == '<' || r == '>' }) {
			return Author{}, fmt.Errorf("%q: %w", v, ErrInvalidAuthor)
		}
	}
	return author, nil
}
