package tutorial

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
)

// Bounds of a chapter's images. They are fixed rather than config keys: the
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

// ChapterImages returns the images the Markdown of chapter slug cites, as
// loaded at startup; an unknown slug is ErrChapterNotFound.
func (c *Catalog) ChapterImages(slug string) ([]Image, error) {
	for _, s := range c.Sections {
		for _, ch := range s.Chapters {
			if ch.Slug == slug {
				return ch.Images, nil
			}
		}
	}
	return nil, fmt.Errorf("%w: %q", ErrChapterNotFound, slug)
}

// loadImages reads the images md, a chapter in directory dir, cites, each
// once, in order of first appearance. A reference that does not follow
// imageNamePattern is not served. A file that is missing, not regular, reached
// through a symlink leaving dir or over a size bound is left out, with a WARN.
func loadImages(dir, md string, logger *slog.Logger) []Image {
	var images []Image
	seen := map[string]bool{}
	budget := maxChapterImagesBytes
	for _, m := range imagePattern.FindAllStringSubmatch(md, -1) {
		name := m[1] + m[2]
		if seen[name] || !imageNamePattern.MatchString(name) {
			continue
		}
		seen[name] = true
		content, err := readImage(dir, name, budget)
		if err != nil {
			logger.Warn("tutorial image left out", "dir", dir, "image", name, "reason", err)
			continue
		}
		budget -= len(content)
		images = append(images, Image{Name: name, MediaType: imageMediaType, Content: content})
	}
	return images
}

// readImage reads the regular file name directly under dir, refusing one
// larger than maxImageBytes or than budget, the bytes the chapter has left.
func readImage(dir, name string, budget int) ([]byte, error) {
	f, err := os.OpenInRoot(dir, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	switch {
	case err != nil:
		return nil, err
	case !info.Mode().IsRegular():
		return nil, errors.New("not a regular file")
	case info.Size() > maxImageBytes:
		return nil, fmt.Errorf("larger than the %d bytes allowed for an image", maxImageBytes)
	case info.Size() > int64(budget):
		return nil, fmt.Errorf("does not fit the %d bytes allowed for a chapter's images", maxChapterImagesBytes)
	}
	return io.ReadAll(f)
}
