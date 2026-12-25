package management

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
		"scenarios/tank/src/scenario.yaml": "name: Tank\ndescription: Drains.\nicon: Gauge\nsignals:\n  - id: level\nnodes:\n  - name: tank\n    runtime: plant\n    plant:\n      script: files/tank.py\n      step: 100ms\n",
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
	if err := os.MkdirAll(filepath.Join(dir, "scenarios", "tank", "src"), 0o750); err != nil {
		t.Fatal(err)
	}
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
	if err := lib.CreateScenario(ctx, "my-tank", "My Tank", "", "", "tank"); err != nil {
		t.Fatalf("CreateScenario = %v", err)
	}
	topo, _, err := lib.GetScenario(ctx, "my-tank")
	if err != nil {
		t.Fatalf("GetScenario: %v", err)
	}
	if len(topo.Nodes) != 1 || topo.Nodes[0].Name != "tank" || topo.Name != "My Tank" || topo.Description != "Drains." || topo.Icon != "Gauge" {
		t.Errorf("scenario = %+v, want the template's under the new name", topo)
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
	err := lib.CreateScenario(context.Background(), "my-tank", "My Tank", "", "", "absent")
	if !errors.Is(err, ErrTemplateNotFound) {
		t.Fatalf("CreateScenario error = %v, want ErrTemplateNotFound", err)
	}
	if _, _, err := lib.GetScenario(context.Background(), "my-tank"); err == nil {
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

// TestTutorials checks the catalog's sections with their chapters.
func TestTutorials(t *testing.T) {
	lib := newTutorialsLibrary(t)
	s := lib.Tutorials()
	if len(s) != 1 || s[0].ID != "basics" || len(s[0].Chapters) != 1 || s[0].Chapters[0].Slug != "first-process" {
		t.Fatalf("Tutorials = %+v", s)
	}
}

// TestTutorialChapter checks a chapter comes with its text and its cited image,
// and an unknown slug is ErrChapterNotFound.
func TestTutorialChapter(t *testing.T) {
	lib := newTutorialsLibrary(t)
	ch, err := lib.TutorialChapter("first-process")
	if err != nil || !strings.HasPrefix(ch.Markdown, "## Steps") || string(ch.Images["tank.svg"]) != "<svg/>" {
		t.Errorf("TutorialChapter = %+v, %v; want the text and the image", ch, err)
	}
	if _, err := lib.TutorialChapter("absent"); !errors.Is(err, ErrChapterNotFound) {
		t.Errorf("TutorialChapter(absent) error = %v, want ErrChapterNotFound", err)
	}
}

// TestShippedCatalogLoads loads the repository's own tutorial catalog and
// requires at least one chapter, and every template a chapter embeds to load:
// tutorial.Load checks all the rest.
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
