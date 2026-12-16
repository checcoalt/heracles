package tutorial

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"heracles/backend/logging"
)

// Bounds of ChapterImages. They are fixed rather than config keys: the
// catalog ships with the backend, so the bounds guard against a stray file,
// not against a tenant.
const (
	// maxImageBytes caps one image, a diagram several times over.
	maxImageBytes = 512 << 10
	// maxChapterImagesBytes caps the images of one chapter together. They
	// travel in one unary message, which must stay under the 4 MiB a gRPC
	// client accepts by default.
	maxChapterImagesBytes = 2 << 20
)

// imageMediaType is the media type of the one image format served, SVG.
const imageMediaType = "image/svg+xml"

// imagePattern matches an inline Markdown image, `![alt](dest)` with an
// optional quoted title, and captures its destination: in angle brackets
// (group 1) or bare (group 2).
var imagePattern = regexp.MustCompile(`!\[[^\]\n]*\]\([ \t]*(?:<([^<>\n]*)>|([^\s()<>]+))(?:[ \t]+(?:"[^"\n]*"|'[^'\n]*'))?[ \t]*\)`)

// imageNamePattern is the rule of a served image reference: a plain .svg
// file name. It has no path separator, no "..", no URL scheme, no query or
// fragment and no escape, so it names a file of the chapter's own directory.
var imageNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*\.svg$`)

// ErrChapterNotFound reports a chapter slug the catalog does not know.
var ErrChapterNotFound = errors.New("tutorial chapter not found")

// Image is one diagram a chapter's Markdown cites.
type Image struct {
	// Name is the reference exactly as the Markdown cites it.
	Name string
	// MediaType is the content's media type.
	MediaType string
	// Content is the file as it is on disk, neither checked nor rewritten.
	Content []byte
}

// ChapterImages reads the images the Markdown of chapter slug cites, in
// order of first appearance. The references are the ones Load found, so the
// answer matches the Markdown the catalog holds; the files are read now. A
// cited image that is missing, not a regular file, reached through a symlink
// leaving the chapter's directory or over a size bound is left out and
// logged at WARN the first time. An unknown slug is ErrChapterNotFound.
func (c *Catalog) ChapterImages(ctx context.Context, slug string) ([]Image, error) {
	sectionID, ch, ok := c.locate(slug)
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrChapterNotFound, slug)
	}
	if len(ch.Images) == 0 {
		return nil, nil
	}
	logging.Trace(ctx, nil, "read chapter images", "chapter", slug, "cited", len(ch.Images))
	dir, err := c.openChapterDir(sectionID)
	if err != nil {
		return nil, fmt.Errorf("tutorial: chapter %q: %w", slug, err)
	}
	defer func() { _ = dir.Close() }()
	var images []Image
	budget := maxChapterImagesBytes
	for _, name := range ch.Images {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		content, err := readImage(dir, name, budget)
		if err != nil {
			c.warnOnce(ctx, slug, name, err)
			continue
		}
		budget -= len(content)
		images = append(images, Image{Name: name, MediaType: imageMediaType, Content: content})
	}
	return images, nil
}

// locate returns the chapter with slug, the id of its section and whether
// it exists.
func (c *Catalog) locate(slug string) (string, Chapter, bool) {
	for _, s := range c.Sections {
		if i := slices.IndexFunc(s.Chapters, func(ch Chapter) bool { return ch.Slug == slug }); i >= 0 {
			return s.ID, s.Chapters[i], true
		}
	}
	return "", Chapter{}, false
}

// openChapterDir opens the directory of section sectionID's chapters as a
// root of its own, reached through a root on the tutorials directory: a
// symlink cannot lead a read out of either.
func (c *Catalog) openChapterDir(sectionID string) (*os.Root, error) {
	root, err := os.OpenRoot(c.root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return root.OpenRoot(filepath.Join(chaptersDir, sectionID))
}

// warnOnce logs that image name of chapter slug is left out, once for the
// life of the catalog: a page opened many times must not repeat the line.
func (c *Catalog) warnOnce(ctx context.Context, slug, name string, reason error) {
	if _, seen := c.warned.LoadOrStore(slug+"/"+name, struct{}{}); seen {
		return
	}
	logging.FromContext(ctx, nil).Warn("tutorial image left out", "chapter", slug, "image", name, "reason", reason)
}

// readImage reads the regular file name directly under dir, refusing one
// larger than maxImageBytes or than budget, the bytes the answer has left.
func readImage(dir *os.Root, name string, budget int) ([]byte, error) {
	// Checked before opening: opening a FIFO would block.
	info, err := dir.Stat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	// One byte over the limit tells an oversized file without reading it all.
	limit := min(maxImageBytes, budget)
	content, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	switch {
	case len(content) > maxImageBytes:
		return nil, fmt.Errorf("larger than the %d bytes allowed for an image", maxImageBytes)
	case len(content) > limit:
		return nil, fmt.Errorf("does not fit the %d bytes allowed for a chapter's images", maxChapterImagesBytes)
	}
	return content, nil
}

// imageReferences returns the images md cites that ChapterImages may serve:
// the destinations of its inline images that follow imageNamePattern, each
// once, in order of first appearance. Fenced code blocks and code spans are
// skipped, since an image written there is shown as text.
func imageReferences(md string) []string {
	var names []string
	fence := ""
	for line := range strings.Lines(md) {
		marker, rest := fenceMarker(line)
		if fence != "" {
			// A fence closes on a run of its own character, at least as long.
			if marker != "" && marker[0] == fence[0] && len(marker) >= len(fence) && strings.TrimSpace(rest) == "" {
				fence = ""
			}
			continue
		}
		// An info string holding a backtick makes a code span, not a fence.
		if marker != "" && (marker[0] != '`' || !strings.Contains(rest, "`")) {
			fence = marker
			continue
		}
		for _, m := range imagePattern.FindAllStringSubmatch(stripCodeSpans(line), -1) {
			name := m[1] + m[2]
			if imageNamePattern.MatchString(name) && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	return names
}

// fenceMarker returns the run of three or more backticks or tildes line
// starts with, after any indentation, and what follows it; marker is empty
// when the line starts with no such run.
func fenceMarker(line string) (marker, rest string) {
	s := strings.TrimLeft(line, " \t")
	if s == "" || (s[0] != '`' && s[0] != '~') {
		return "", ""
	}
	n := len(s) - len(strings.TrimLeft(s, s[:1]))
	if n < 3 {
		return "", ""
	}
	return s[:n], s[n:]
}

// stripCodeSpans returns line without its code spans: each run of backticks
// up to the next run of the same length. A run that never closes is text.
func stripCodeSpans(line string) string {
	var b strings.Builder
	for {
		open := strings.IndexByte(line, '`')
		if open < 0 {
			break
		}
		n := len(line[open:]) - len(strings.TrimLeft(line[open:], "`"))
		end := closingRun(line[open+n:], n)
		if end < 0 {
			b.WriteString(line[:open+n])
			line = line[open+n:]
			continue
		}
		b.WriteString(line[:open])
		line = line[open+n+end+n:]
	}
	b.WriteString(line)
	return b.String()
}

// closingRun returns the index in s of the first run of exactly n
// backticks, or -1 when there is none.
func closingRun(s string, n int) int {
	for i := 0; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		run := len(s[i:]) - len(strings.TrimLeft(s[i:], "`"))
		if run == n {
			return i
		}
		i += run
	}
	return -1
}
