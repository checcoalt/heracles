package tutorial

import (
	"bytes"
	"errors"
	"log/slog"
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

// TestLoadImagesReferences checks which references of a chapter are served.
func TestLoadImagesReferences(t *testing.T) {
	cases := []struct {
		name string
		md   string
		want []string
	}{
		{"no image", "## Steps\n\nSee [the docs](docs.svg).\n", nil},
		{"plain image", "![Diagram of tank, plc](tank.svg)\n", []string{"tank.svg"}},
		{"image with a double-quoted title", `![Tank](tank.svg "The tank")` + "\n", []string{"tank.svg"}},
		{"image with a single-quoted title", "![Tank](tank.svg 'The tank')\n", []string{"tank.svg"}},
		{"destination in angle brackets", "![Tank](<tank.svg>)\n", []string{"tank.svg"}},
		{"empty alt and blanks around the destination", "![]( tank.svg )\n", []string{"tank.svg"}},
		{"two images on separate lines", "![A](a.svg)\n\ntext\n\n![B](b-2.svg)\n", []string{"a.svg", "b-2.svg"}},
		{"two images on one line", "![A](a.svg) and ![B](b.svg)\n", []string{"a.svg", "b.svg"}},
		{"image inside a list item", "1. Look:\n\n   ![A](a.svg)\n", []string{"a.svg"}},
		{"last line without a newline", "![A](a.svg)", []string{"a.svg"}},
		{"duplicate references", "![A](a.svg)\n![B](b.svg)\n![A again](a.svg)\n", []string{"a.svg", "b.svg"}},
		{"reference with a path", "![A](img/a.svg)\n![B](./b.svg)\n", nil},
		{"reference climbing out", "![A](../a.svg)\n![B](..svg)\n", nil},
		{"absolute path", "![A](/etc/a.svg)\n", nil},
		{"backslash path", `![A](img\a.svg)` + "\n", nil},
		{"http URL", "![A](http://example.com/a.svg)\n![B](https://example.com/b.svg)\n", nil},
		{"other URL schemes", "![A](file:a.svg)\n![B](data:image/svg+xml,a.svg)\n", nil},
		{"query and fragment", "![A](a.svg?v=1)\n![B](b.svg#top)\n", nil},
		{"percent escape", "![A](a%2Fb.svg)\n", nil},
		{"non-svg extension", "![A](a.png)\n![B](b.svg.png)\n![C](c.SVG)\n![D](d)\n", nil},
		{"hidden file", "![A](.svg)\n![B](.a.svg)\n", nil},
		{"name with a space", "![A](<my a.svg>)\n", nil},
		{"reference-style image", "![A][a]\n\n[a]: a.svg\n", nil},
		{"link is not an image", "[A](a.svg)\n", nil},
		{"refused references beside a served one", "![A](../a.svg) ![B](b.svg) ![C](c.png)\n", []string{"b.svg"}},
	}
	dir := t.TempDir()
	for _, name := range []string{"a.svg", "b.svg", "b-2.svg", "c.svg", "tank.svg", "a.png", "c.SVG", "d", ".svg", ".a.svg", "my a.svg"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logger, out := warnLogger()
			var got []string
			for _, img := range loadImages(dir, tc.md, logger) {
				got = append(got, img.Name)
			}
			if !slices.Equal(got, tc.want) || out.Len() != 0 {
				t.Errorf("loadImages(%q) = %v, want %v; log %q", tc.md, got, tc.want, out)
			}
		})
	}
}

// warnLogger returns a logger that writes warnings to the returned buffer.
func warnLogger() (*slog.Logger, *bytes.Buffer) {
	var out bytes.Buffer
	return slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelWarn})), &out
}

// imagesTree is validTree whose intro chapter cites a.svg and b.svg, both
// present next to it.
func imagesTree() map[string]string {
	files := withFile("chapters/basics/intro.md", "![A](a.svg)\n\n![B](b.svg \"B\")\n\n![A](a.svg)\n")
	files["chapters/basics/a.svg"] = svgOf("a")
	files["chapters/basics/b.svg"] = svgOf("b")
	return files
}

func TestChapterImagesReturnsCitedFilesInOrder(t *testing.T) {
	logger, out := warnLogger()
	cat, err := Load(writeTree(t, imagesTree()), logger)
	if err != nil {
		t.Fatal(err)
	}
	images, err := cat.ChapterImages("intro")
	if err != nil {
		t.Fatalf("ChapterImages: %v", err)
	}
	if len(images) != 2 {
		t.Fatalf("images = %+v", images)
	}
	for i, name := range []string{"a.svg", "b.svg"} {
		img := images[i]
		if img.Name != name || img.MediaType != "image/svg+xml" || string(img.Content) != svgOf(strings.TrimSuffix(name, ".svg")) {
			t.Errorf("image %d = %q, %q, %q", i, img.Name, img.MediaType, img.Content)
		}
	}
	if out.Len() != 0 {
		t.Errorf("unexpected log: %s", out)
	}
}

func TestChapterImagesWithoutReferencesIsEmpty(t *testing.T) {
	files := imagesTree()
	// An uncited file next to the chapter is not served.
	files["chapters/basics/first-process.svg"] = svgOf("uncited")
	images, err := mustLoad(t, files).ChapterImages("first-process")
	if err != nil || len(images) != 0 {
		t.Errorf("ChapterImages = %+v, %v; want none", images, err)
	}
}

func TestChapterImagesUnknownSlug(t *testing.T) {
	cat := mustLoad(t, imagesTree())
	for _, slug := range []string{"absent", "", "../intro", "basics/intro"} {
		if images, err := cat.ChapterImages(slug); !errors.Is(err, ErrChapterNotFound) || images != nil {
			t.Errorf("ChapterImages(%q) = %+v, %v; want ErrChapterNotFound", slug, images, err)
		}
	}
}

// TestChapterImagesLeavesOut checks each reason a cited image is not
// served: the others still are, Load succeeds, and one WARN names it.
func TestChapterImagesLeavesOut(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside.svg")
	if err := os.WriteFile(outside, []byte(svgOf("outside")), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		// arrange changes the tree after it is written; dir is its root.
		arrange func(t *testing.T, dir string)
		reason  string
	}{
		{"missing file", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "chapters/basics/a.svg")); err != nil {
				t.Fatal(err)
			}
		}, "no such file"},
		{"over the image bound", func(t *testing.T, dir string) {
			big := bytes.Repeat([]byte("x"), maxImageBytes+1)
			if err := os.WriteFile(filepath.Join(dir, "chapters/basics/a.svg"), big, 0o600); err != nil {
				t.Fatal(err)
			}
		}, "allowed for an image"},
		{"a directory", func(t *testing.T, dir string) {
			replaceWith(t, filepath.Join(dir, "chapters/basics/a.svg"), func(path string) error { return os.Mkdir(path, 0o750) })
		}, "not a regular file"},
		{"symlink out of the tutorials directory", func(t *testing.T, dir string) {
			replaceWith(t, filepath.Join(dir, "chapters/basics/a.svg"), func(path string) error { return os.Symlink(outside, path) })
		}, "path escapes"},
		{"symlink out of the chapter's directory", func(t *testing.T, dir string) {
			replaceWith(t, filepath.Join(dir, "chapters/basics/a.svg"), func(path string) error { return os.Symlink("../../catalog.yaml", path) })
		}, "path escapes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeTree(t, imagesTree())
			tc.arrange(t, dir)
			logger, out := warnLogger()
			cat, err := Load(dir, logger)
			if err != nil {
				t.Fatal(err)
			}
			if images, err := cat.ChapterImages("intro"); err != nil || len(images) != 1 || images[0].Name != "b.svg" {
				t.Fatalf("images = %+v, %v; want only b.svg", images, err)
			}
			log := out.String()
			if strings.Count(log, "level=WARN") != 1 || !strings.Contains(log, "chapters/basics") ||
				!strings.Contains(log, "image=a.svg") || !strings.Contains(log, tc.reason) {
				t.Errorf("log = %q, want one WARN naming a.svg and %q", log, tc.reason)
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

// TestChapterImagesFollowsSymlinkInsideChapterDirectory checks a link that
// stays next to the chapter is read.
func TestChapterImagesFollowsSymlinkInsideChapterDirectory(t *testing.T) {
	dir := writeTree(t, imagesTree())
	replaceWith(t, filepath.Join(dir, "chapters/basics/a.svg"), func(path string) error { return os.Symlink("b.svg", path) })
	cat, err := Load(dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	images, err := cat.ChapterImages("intro")
	if err != nil || len(images) != 2 || string(images[0].Content) != svgOf("b") {
		t.Errorf("ChapterImages = %+v, %v", images, err)
	}
}

// TestChapterImagesAtTheImageBound checks an image of exactly the bound is
// served.
func TestChapterImagesAtTheImageBound(t *testing.T) {
	files := imagesTree()
	files["chapters/basics/a.svg"] = strings.Repeat("x", maxImageBytes)
	images, err := mustLoad(t, files).ChapterImages("intro")
	if err != nil || len(images) != 2 || len(images[0].Content) != maxImageBytes {
		t.Errorf("ChapterImages returned %d images, %v", len(images), err)
	}
}

// TestChapterImagesStopsAtTheChapterBound checks the images that no longer
// fit one answer are left out, while a later, smaller one still fits.
func TestChapterImagesStopsAtTheChapterBound(t *testing.T) {
	files := validTree()
	var md strings.Builder
	// One more full-size image than the chapter bound holds, then a small one.
	full := maxChapterImagesBytes / maxImageBytes
	for i := range full {
		name := "full-" + string(rune('a'+i)) + ".svg"
		md.WriteString("![full](" + name + ")\n")
		files["chapters/basics/"+name] = strings.Repeat("x", maxImageBytes)
	}
	md.WriteString("![over](over.svg)\n![small](small.svg)\n")
	files["chapters/basics/over.svg"] = "xx"
	files["chapters/basics/small.svg"] = "x"
	files["chapters/basics/intro.md"] = md.String()
	// Shrink the last full image so exactly one byte of the bound is left.
	files["chapters/basics/full-"+string(rune('a'+full-1))+".svg"] = strings.Repeat("x", maxImageBytes-1)

	logger, out := warnLogger()
	cat, err := Load(writeTree(t, files), logger)
	if err != nil {
		t.Fatal(err)
	}
	images, err := cat.ChapterImages("intro")
	if err != nil {
		t.Fatalf("ChapterImages: %v", err)
	}
	total := 0
	for _, img := range images {
		total += len(img.Content)
	}
	if len(images) != full+1 || images[full].Name != "small.svg" || total != maxChapterImagesBytes {
		t.Errorf("served %d images, %d bytes, last %q", len(images), total, images[len(images)-1].Name)
	}
	if log := out.String(); strings.Count(log, "level=WARN") != 1 || !strings.Contains(log, "image=over.svg") ||
		!strings.Contains(log, "allowed for a chapter's images") {
		t.Errorf("log = %q", log)
	}
}
