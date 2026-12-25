package tutorial

import (
	"errors"
	"fmt"
	"io"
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
	// travel in one unary message with its text, which must stay under the
	// 4 MiB a gRPC client accepts by default.
	maxChapterImagesBytes = 2 << 20
)

// imagePattern matches a diagram, `![alt](name.svg)` alone on its line, and
// captures its name, which has no path separator and no URL scheme. The
// chapter page shows as diagrams the same lines.
var imagePattern = regexp.MustCompile(`(?m)^!\[[^\]]*\]\(([\w.-]+\.svg)\)$`)

// loadImages reads the diagrams md, a chapter in directory dir, cites, by name.
// It refuses a file that is missing, not regular, reached through a symlink
// leaving dir or over a size bound.
func loadImages(dir string, md []byte) (map[string][]byte, error) {
	images := map[string][]byte{}
	budget := maxChapterImagesBytes
	for _, m := range imagePattern.FindAllSubmatch(md, -1) {
		name := string(m[1])
		if images[name] != nil {
			continue
		}
		content, err := readImage(dir, name, budget)
		if err != nil {
			return nil, fmt.Errorf("image %q: %w", name, err)
		}
		budget -= len(content)
		images[name] = content
	}
	return images, nil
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
