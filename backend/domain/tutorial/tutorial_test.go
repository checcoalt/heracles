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

// validCatalog is a two-section catalog whose second chapter embeds a template.
const validCatalog = `sections:
  - id: basics
    title: Basics
    description: First steps.
    chapters:
      - slug: intro
        title: Intro
        subtitle: What it is
        topics: [Concepts]
      - slug: first-process
        title: First Process
        subtitle: A plant
        topics: [Plant, Signals]
  - id: more
    title: More
    description: Later.
`

// scenarioBlockOf wraps body in a heracles-scenario fenced block.
func scenarioBlockOf(body string) string {
	return "```" + scenarioBlockLang + "\n" + body + "\n```\n"
}

// writeTree writes files (relative path to content) under a fresh directory.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// validTree is the files of a catalog that loads.
func validTree() map[string]string {
	return map[string]string{
		"catalog.yaml":                     validCatalog,
		"chapters/basics/intro.md":         "## Overview\n",
		"chapters/basics/first-process.md": "## Steps\n\n" + scenarioBlockOf("template: tank"),
		"scenarios/tank/src/scenario.yaml": "nodes: []\n",
	}
}

// withFile returns validTree with rel set to content.
func withFile(rel, content string) map[string]string {
	files := validTree()
	files[rel] = content
	return files
}

// withoutFile returns validTree without rel.
func withoutFile(rel string) map[string]string {
	files := validTree()
	delete(files, rel)
	return files
}

// mustLoad loads files written to a fresh directory, failing the test on error.
func mustLoad(t *testing.T, files map[string]string) *Catalog {
	t.Helper()
	cat, err := Load(writeTree(t, files), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cat
}

func TestLoadReadsSectionsChaptersInOrder(t *testing.T) {
	cat := mustLoad(t, validTree())
	if len(cat.Sections) != 2 || cat.Sections[0].ID != "basics" || cat.Sections[1].ID != "more" {
		t.Fatalf("sections = %+v", cat.Sections)
	}
	if s := cat.Sections[0]; s.Title != "Basics" || s.Description != "First steps." {
		t.Errorf("section metadata = %q, %q", s.Title, s.Description)
	}
	if len(cat.Sections[1].Chapters) != 0 {
		t.Errorf("empty section has chapters: %+v", cat.Sections[1].Chapters)
	}
	if got := cat.Sections[0].Chapters; len(got) != 2 || got[0].Slug != "intro" || got[1].Slug != "first-process" {
		t.Fatalf("chapters = %+v", got)
	}
	ch := cat.Sections[0].Chapters[1]
	if ch.Title != "First Process" || ch.Subtitle != "A plant" {
		t.Errorf("chapter = %+v", ch)
	}
	if !slices.Equal(ch.Topics, []string{"Plant", "Signals"}) {
		t.Errorf("topics = %v", ch.Topics)
	}
	if ch.Markdown != validTree()["chapters/basics/first-process.md"] {
		t.Errorf("markdown = %q", ch.Markdown)
	}
}

func TestLoadEmbeddedTemplates(t *testing.T) {
	cases := []struct {
		name string
		md   string
		want []string
	}{
		{"no blocks", "## Steps\n", nil},
		{"one block", scenarioBlockOf("template: tank"), []string{"tank"}},
		{"blocks in order with repeats", scenarioBlockOf("template: tank") + "text\n" + scenarioBlockOf("template: pump") + scenarioBlockOf("template: tank"), []string{"tank", "pump", "tank"}},
		{"other fenced blocks ignored", "```yaml\ntemplate: missing\n```\n" + scenarioBlockOf("template: tank"), []string{"tank"}},
		{"trailing blanks after fences", "```" + scenarioBlockLang + " \t\ntemplate: tank\n``` \n", []string{"tank"}},
		{"block indented in a list item", "1. Try it:\n\n   ```" + scenarioBlockLang + "\n   template: tank\n   ```\n", []string{"tank"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := withFile("chapters/basics/first-process.md", tc.md)
			files["scenarios/pump/src/scenario.yaml"] = "nodes: []\n"
			if !slices.Contains(tc.want, "pump") {
				delete(files, "scenarios/pump/src/scenario.yaml")
			}
			if !slices.Contains(tc.want, "tank") {
				delete(files, "scenarios/tank/src/scenario.yaml")
			}
			cat := mustLoad(t, files)
			if got := cat.Sections[0].Chapters[1].Templates; !slices.Equal(got, tc.want) {
				t.Errorf("templates = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLoadAllowsTemplateSharedByChapters(t *testing.T) {
	cat := mustLoad(t, withFile("chapters/basics/intro.md", scenarioBlockOf("template: tank")))
	for _, ch := range cat.Sections[0].Chapters {
		if !slices.Equal(ch.Templates, []string{"tank"}) {
			t.Errorf("chapter %q templates = %v", ch.Slug, ch.Templates)
		}
	}
}

func TestLoadRefusals(t *testing.T) {
	dupSlug := strings.Replace(validCatalog, "slug: first-process", "slug: intro", 1)
	dupSection := strings.Replace(validCatalog, "id: more", "id: basics", 1)
	unreadableTemplates := withFile("chapters/basics/first-process.md", "## Steps\n")
	delete(unreadableTemplates, "scenarios/tank/src/scenario.yaml")
	unreadableTemplates["scenarios"] = "not a directory"
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"missing catalog", withoutFile("catalog.yaml"), "read catalog"},
		{"malformed catalog", withFile("catalog.yaml", "sections: ["), "decode catalog"},
		{"unknown catalog field", withFile("catalog.yaml", "sections: []\nextra: 1\n"), "decode catalog"},
		{"invalid section id", withFile("catalog.yaml", strings.Replace(validCatalog, "id: more", "id: More", 1)), `invalid section id "More"`},
		{"invalid chapter slug", withFile("catalog.yaml", strings.Replace(validCatalog, "slug: intro", "slug: ../intro", 1)), `invalid chapter slug "../intro"`},
		{"empty chapter slug", withFile("catalog.yaml", strings.Replace(validCatalog, "slug: intro", "slug: ''", 1)), `invalid chapter slug ""`},
		{"duplicate chapter slug", withFile("catalog.yaml", dupSlug), `duplicate chapter slug "intro"`},
		{"duplicate section id", withFile("catalog.yaml", dupSection), `duplicate section id "basics"`},
		{"missing chapter file", withoutFile("chapters/basics/intro.md"), `chapter "intro"`},
		{"malformed block", withFile("chapters/basics/first-process.md", scenarioBlockOf("template: [")), "heracles-scenario block"},
		{"unknown block field", withFile("chapters/basics/first-process.md", scenarioBlockOf("template: tank\nname: x")), "heracles-scenario block"},
		{"empty block", withFile("chapters/basics/first-process.md", "```"+scenarioBlockLang+"\n```\n"), "heracles-scenario block"},
		{"block without template", withFile("chapters/basics/first-process.md", scenarioBlockOf("template: ''")), `invalid template id ""`},
		{"invalid template id", withFile("chapters/basics/first-process.md", scenarioBlockOf("template: ../tank")), `invalid template id "../tank"`},
		{"indented block naming a missing template", withFile("chapters/basics/intro.md", "1. Try it:\n\n   ```"+scenarioBlockLang+"\n   template: pump\n   ```\n"), `chapter "intro": template "pump"`},
		{"missing template", withFile("chapters/basics/first-process.md", scenarioBlockOf("template: tank")+scenarioBlockOf("template: pump")), `chapter "first-process": template "pump"`},
		{"unembedded template", withFile("scenarios/pump/src/scenario.yaml", "nodes: []\n"), `template "pump" is embedded by no chapter`},
		{"unreadable templates directory", unreadableTemplates, "read templates"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cat, err := Load(writeTree(t, tc.files), slog.New(slog.DiscardHandler))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want it to contain %q", err, tc.want)
			}
			if cat != nil {
				t.Errorf("Load returned a catalog with error %v", err)
			}
		})
	}
}

func TestTemplateDir(t *testing.T) {
	dir := writeTree(t, validTree())
	cat, err := Load(dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	got, err := cat.TemplateDir("tank")
	if err != nil || got != filepath.Join(dir, "scenarios", "tank") {
		t.Errorf("TemplateDir(tank) = %q, %v", got, err)
	}
	for _, id := range []string{"absent", "../tank", ""} {
		if got, err := cat.TemplateDir(id); !errors.Is(err, ErrTemplateNotFound) || got != "" {
			t.Errorf("TemplateDir(%q) = %q, %v; want ErrTemplateNotFound", id, got, err)
		}
	}
}

func TestLoadWithoutTemplatesDirectory(t *testing.T) {
	files := withFile("chapters/basics/first-process.md", "## Steps\n")
	delete(files, "scenarios/tank/src/scenario.yaml")
	cat := mustLoad(t, files)
	if _, err := cat.TemplateDir("tank"); !errors.Is(err, ErrTemplateNotFound) {
		t.Errorf("TemplateDir(tank) error = %v, want ErrTemplateNotFound", err)
	}
}

// TestLoadLogsASummary checks Load reports what it loaded.
func TestLoadLogsASummary(t *testing.T) {
	var out bytes.Buffer
	dir := writeTree(t, validTree())
	if _, err := Load(dir, slog.New(slog.NewTextHandler(&out, nil))); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"msg=\"tutorials loaded\"", "sections=2", "chapters=2"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("log = %q, want %q", out.String(), want)
		}
	}
}
