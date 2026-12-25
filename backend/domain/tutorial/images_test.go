package tutorial

import (
	"bytes"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// svgOf returns a minimal SVG document holding label.
func svgOf(label string) string {
	return `<svg xmlns="http://www.w3.org/2000/svg"><title>` + label + `</title></svg>`
}

// TestLoadImagesReferences checks which lines of a chapter cite a diagram: the
// ones the chapter page shows as one.
func TestLoadImagesReferences(t *testing.T) {
	cases := []struct {
		name string
		md   string
		want []string
	}{
		{"no image", "## Steps\n\nSee [the docs](docs.svg).\n", nil},
		{"a diagram", "![Diagram of tank, plc](tank.svg)\n", []string{"tank.svg"}},
		{"empty alt, last line without a newline", "![](a.svg)", []string{"a.svg"}},
		{"two diagrams, one cited twice", "![A](a.svg)\n\ntext\n\n![B](b-2.svg)\n![A again](a.svg)\n", []string{"a.svg", "b-2.svg"}},
		{"inside a line", "See ![A](a.svg) here\n", nil},
		{"with a title", `![Tank](tank.svg "The tank")` + "\n", nil},
		{"with a path", "![A](img/a.svg)\n![B](./b.svg)\n![C](../a.svg)\n![D](/etc/a.svg)\n", nil},
		{"a URL", "![A](http://example.com/a.svg)\n![B](file:a.svg)\n![C](a.svg?v=1)\n", nil},
		{"another format", "![A](a.png)\n![B](b.svg.png)\n", nil},
	}
	dir := t.TempDir()
	for _, name := range []string{"a.svg", "b.svg", "b-2.svg", "tank.svg", "a.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			images, err := loadImages(dir, []byte(tc.md))
			if got := slices.Sorted(maps.Keys(images)); err != nil || !slices.Equal(got, tc.want) {
				t.Errorf("loadImages(%q) = %v, %v; want %v", tc.md, got, err, tc.want)
			}
			for name, content := range images {
				if string(content) != name {
					t.Errorf("%s = %q, want its own file", name, content)
				}
			}
		})
	}
}

// imagesTree is validTree whose intro chapter cites a.svg and b.svg, both
// present next to it.
func imagesTree() map[string]string {
	files := withFile("chapters/basics/intro.md", "![A](a.svg)\n\n![B](b.svg)\n")
	files["chapters/basics/a.svg"] = svgOf("a")
	files["chapters/basics/b.svg"] = svgOf("b")
	return files
}

// TestLoadRefusesABrokenDiagram checks each reason a cited image cannot be
// served refuses the catalog, naming the chapter and the image.
func TestLoadRefusesABrokenDiagram(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside.svg")
	if err := os.WriteFile(outside, []byte(svgOf("outside")), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		create func(path string) error
		reason string
	}{
		{"missing file", func(string) error { return nil }, "no such file"},
		{"over the image bound", func(path string) error {
			return os.WriteFile(path, bytes.Repeat([]byte("x"), maxImageBytes+1), 0o600)
		}, "allowed for an image"},
		{"a directory", func(path string) error { return os.Mkdir(path, 0o750) }, "not a regular file"},
		{"symlink out of the tutorials directory", func(path string) error { return os.Symlink(outside, path) }, "path escapes"},
		{"symlink out of the chapter's directory", func(path string) error { return os.Symlink("../../catalog.yaml", path) }, "path escapes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeTree(t, imagesTree())
			replaceWith(t, filepath.Join(dir, "chapters/basics/a.svg"), tc.create)
			_, err := Load(dir, slog.New(slog.DiscardHandler))
			for _, want := range []string{`chapter "intro"`, `image "a.svg"`, tc.reason} {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("Load = %v, want an error with %q", err, want)
				}
			}
		})
	}
}

// replaceWith removes path and calls create to put something else there.
func replaceWith(t *testing.T, path string, create func(path string) error) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := create(path); err != nil {
		t.Fatal(err)
	}
}

// TestLoadFollowsSymlinkInsideChapterDirectory checks a link that stays next to
// the chapter is read.
func TestLoadFollowsSymlinkInsideChapterDirectory(t *testing.T) {
	dir := writeTree(t, imagesTree())
	replaceWith(t, filepath.Join(dir, "chapters/basics/a.svg"), func(path string) error { return os.Symlink("b.svg", path) })
	cat, err := Load(dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if ch, err := cat.Chapter("intro"); err != nil || string(ch.Images["a.svg"]) != svgOf("b") {
		t.Errorf("images = %q, %v", ch.Images, err)
	}
}

// TestLoadAtTheImageBounds checks the images of a chapter may fill the bound of
// one image and of them all exactly, and not a byte more.
func TestLoadAtTheImageBounds(t *testing.T) {
	files := validTree()
	var md strings.Builder
	for i := range maxChapterImagesBytes / maxImageBytes {
		name := "full-" + string(rune('a'+i)) + ".svg"
		md.WriteString("![full](" + name + ")\n")
		files["chapters/basics/"+name] = strings.Repeat("x", maxImageBytes)
	}
	files["chapters/basics/intro.md"] = md.String()
	mustLoad(t, files)

	files["chapters/basics/intro.md"] = md.String() + "![over](over.svg)\n"
	files["chapters/basics/over.svg"] = "x"
	if _, err := Load(writeTree(t, files), slog.New(slog.DiscardHandler)); err == nil || !strings.Contains(err.Error(), "allowed for a chapter's images") {
		t.Fatalf("Load past the chapter's bound = %v, want a refusal", err)
	}
}

// TestChapter checks a chapter is found by its slug alone, its reading time
// rounded up, and that an unknown one is ErrChapterNotFound.
func TestChapter(t *testing.T) {
	for words, minutes := range map[int]int{0: 1, 200: 1, 201: 2, 1000: 5} {
		cat := mustLoad(t, withFile("chapters/basics/intro.md", strings.Repeat("word ", words)))
		if ch, err := cat.Chapter("intro"); err != nil || ch.Slug != "intro" || ch.Minutes != minutes {
			t.Errorf("chapter of %d words = %q, %d min, %v; want %d min", words, ch.Slug, ch.Minutes, err, minutes)
		}
	}
	cat := mustLoad(t, validTree())
	for _, slug := range []string{"absent", "", "../intro", "basics/intro"} {
		if _, err := cat.Chapter(slug); !errors.Is(err, ErrChapterNotFound) {
			t.Errorf("Chapter(%q) error = %v, want ErrChapterNotFound", slug, err)
		}
	}
}
