package management

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/domain/scenario/scenariotest"
	"heracles/backend/domain/tutorial"
)

// repoRoot is the repository checkout, holding the real nodes/ and tutorials/.
var repoRoot = filepath.Join("..", "..", "..")

// newTutorialsLibrary builds a Library whose catalog is a one-chapter
// tutorial embedding a draining-tank template, and returns it.
func newTutorialsLibrary(t *testing.T) *Library {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range map[string]string{
		"catalog.yaml": "sections:\n  - id: basics\n    title: Basics\n    chapters:\n" +
			"      - slug: first-process\n        title: First Process\n",
		"chapters/basics/first-process.md": "## Steps\n![Tank](tank.svg)\n```heracles-scenario\ntemplate: tank\n```\n",
		"chapters/basics/tank.svg":         "<svg/>",
		"scenarios/tank/src/scenario.yaml": "id: tank\nname: Tank\ndescription: Drains.\nicon: Gauge\nsignals:\n  - id: level\nnodes:\n  - name: tank\n    type: fixture_plant\n    runtime: plant\n    plant:\n      script: files/tank.py\n      sensors: [level]\n      step: 100ms\n",
		"scenarios/tank/src/files/tank.py": "def initial():\n    return {'level': 0.8}\n",
	} {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	scenariotest.WriteTypes(t, filepath.Join(dir, "scenarios", "tank", "src", "nodes"))
	cat, err := tutorial.Load(dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("tutorial.Load: %v", err)
	}
	lib := newTestMgmt(t, t.TempDir(), t.TempDir(), t.TempDir())
	lib.tutorials = cat
	return lib
}

// TestCreateScenarioFromTemplate checks a scenario created from a template
// carries its nodes and files.
func TestCreateScenarioFromTemplate(t *testing.T) {
	lib := newTutorialsLibrary(t)
	ctx := context.Background()
	rev, err := lib.CreateScenario(ctx, "my-tank", "My Tank", "Mine.", "Droplet", "tank")
	if err != nil || rev == "" {
		t.Fatalf("CreateScenario = %q, %v", rev, err)
	}
	topo, _, err := lib.GetTopology(ctx, "my-tank")
	if err != nil {
		t.Fatalf("GetTopology: %v", err)
	}
	if len(topo.Nodes) != 1 || topo.Nodes[0].Name != "tank" {
		t.Errorf("nodes = %+v", topo.Nodes)
	}
	script, _, err := lib.GetScenarioFile(ctx, "my-tank", "files/tank.py")
	if err != nil || !strings.Contains(script, "initial") {
		t.Errorf("files/tank.py = %q, %v", script, err)
	}
}

// TestCreateScenarioFromUnknownTemplate checks an unknown template is
// ErrTemplateNotFound and creates nothing.
func TestCreateScenarioFromUnknownTemplate(t *testing.T) {
	lib := newTutorialsLibrary(t)
	_, err := lib.CreateScenario(context.Background(), "my-tank", "My Tank", "", "", "absent")
	if !errors.Is(err, ErrTemplateNotFound) {
		t.Fatalf("CreateScenario error = %v, want ErrTemplateNotFound", err)
	}
	if _, _, err := lib.GetTopology(context.Background(), "my-tank"); err == nil {
		t.Error("a scenario was created from an unknown template")
	}
}

// TestTemplate checks a template loads with its metadata and nodes, and an
// unknown one is ErrTemplateNotFound.
func TestTemplate(t *testing.T) {
	lib := newTutorialsLibrary(t)
	sc, err := lib.Template(context.Background(), "tank")
	if err != nil {
		t.Fatalf("Template: %v", err)
	}
	if sc.Name != "Tank" || sc.Description != "Drains." || sc.Icon != "Gauge" || len(sc.Nodes) != 1 {
		t.Errorf("template = %+v", sc)
	}
	if _, err := lib.Template(context.Background(), "absent"); !errors.Is(err, ErrTemplateNotFound) {
		t.Errorf("Template(absent) error = %v, want ErrTemplateNotFound", err)
	}
}

// TestTutorials checks the catalog's sections, each chapter with its
// Markdown.
func TestTutorials(t *testing.T) {
	lib := newTutorialsLibrary(t)
	s := lib.Tutorials()
	if len(s) != 1 || s[0].ID != "basics" || len(s[0].Chapters) != 1 {
		t.Fatalf("Tutorials = %+v", s)
	}
	if md := s[0].Chapters[0].Markdown; !strings.HasPrefix(md, "## Steps") {
		t.Errorf("chapter Markdown = %q", md)
	}
}

// TestTutorialChapterImages checks a chapter's cited image is read from the
// catalog's directory, and an unknown slug is ErrChapterNotFound.
func TestTutorialChapterImages(t *testing.T) {
	lib := newTutorialsLibrary(t)
	images, err := lib.TutorialChapterImages(context.Background(), "first-process")
	if err != nil {
		t.Fatalf("TutorialChapterImages: %v", err)
	}
	if len(images) != 1 || images[0].Name != "tank.svg" || images[0].MediaType != "image/svg+xml" || string(images[0].Content) != "<svg/>" {
		t.Errorf("images = %+v", images)
	}
	if _, err := lib.TutorialChapterImages(context.Background(), "absent"); !errors.Is(err, ErrChapterNotFound) {
		t.Errorf("TutorialChapterImages(absent) error = %v, want ErrChapterNotFound", err)
	}
}

// TestShippedCatalogLoads loads the repository's own tutorial catalog and
// requires at least one chapter, every image a chapter cites to be served,
// and every template a chapter embeds to load against the real node-type
// library, so the shipped catalog never breaks the backend's startup.
func TestShippedCatalogLoads(t *testing.T) {
	cat, err := tutorial.Load(filepath.Join(repoRoot, "tutorials"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("tutorial.Load: %v", err)
	}
	lib := newTestMgmt(t, t.TempDir(), filepath.Join(repoRoot, "nodes"), t.TempDir())
	lib.tutorials = cat
	chapters := 0
	for _, s := range cat.Sections {
		for _, ch := range s.Chapters {
			chapters++
			if images, err := lib.TutorialChapterImages(context.Background(), ch.Slug); err != nil || len(images) != len(ch.Images) {
				t.Errorf("chapter %q serves %d of the %d images it cites (%v)", ch.Slug, len(images), len(ch.Images), err)
			}
			for _, id := range ch.Templates {
				if _, err := lib.Template(context.Background(), id); err != nil {
					t.Errorf("chapter %q, template %q: %v", ch.Slug, id, err)
				}
			}
		}
	}
	if chapters == 0 {
		t.Fatal("the shipped catalog has no chapter")
	}
}
