// Package tutorial reads the tutorial catalog: the sections and chapters the
// tutorial pages list, each chapter's Markdown, and the scenario templates
// the chapters embed through a `heracles-scenario` block.
//
// The catalog lives in one directory (config's [paths] tutorials_dir):
//
//	catalog.yaml                  sections and their chapters, in reading order
//	chapters/<section>/<slug>.md  each chapter's Markdown
//	chapters/<section>/<name>.svg the diagrams the chapters cite
//	scenarios/<template>/src/     each template, laid out as a scenario's source
package tutorial

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"gopkg.in/yaml.v3"
)

// Layout of the tutorials directory.
const (
	catalogFile  = "catalog.yaml"
	chaptersDir  = "chapters"
	templatesDir = "scenarios"
	// templateDescriptor is a template's descriptor, relative to its directory.
	templateDescriptor = "src/scenario.yaml"
)

// scenarioBlockLang is the info string of the fenced block a chapter embeds
// a template with; the block's body is YAML naming it (`template: <id>`).
const scenarioBlockLang = "heracles-scenario"

// slugPattern is the rule of section ids, chapter slugs and template ids:
// each names a directory or file, and a slug is a route segment.
var slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// scenarioBlockPattern matches a backtick-fenced heracles-scenario block,
// indented or not (as inside a list item), and captures its body.
var scenarioBlockPattern = regexp.MustCompile("(?ms)^[ \t]*```" + scenarioBlockLang + "[ \t]*\n(.*?)^[ \t]*```[ \t]*$")

// ErrTemplateNotFound reports a template id the catalog does not know.
var ErrTemplateNotFound = errors.New("tutorial template not found")

// ErrChapterNotFound reports a chapter slug the catalog does not know.
var ErrChapterNotFound = errors.New("tutorial chapter not found")

// wordsPerMinute is the reading speed Chapter.Minutes assumes.
const wordsPerMinute = 200

// Catalog is the loaded tutorials: sections in display order, and where
// their templates live.
type Catalog struct {
	Sections []Section
	// root is the tutorials directory the catalog was loaded from.
	root string
}

// Section is a named group of chapters.
type Section struct {
	ID          string
	Title       string
	Description string
	Chapters    []Chapter
}

// Chapter is one guided example.
type Chapter struct {
	Slug     string
	Title    string
	Subtitle string
	Topics   []string
	// Minutes is how long the Markdown takes to read, at least one.
	Minutes  int
	Markdown string
	// Templates are the templates the Markdown embeds, in order of appearance.
	Templates []string
	// Images are the diagrams the Markdown cites, by file name: SVG as it is on
	// disk, neither checked nor rewritten.
	Images map[string][]byte
}

// rawCatalog mirrors catalog.yaml.
type rawCatalog struct {
	Sections []rawSection `yaml:"sections"`
}

// rawSection mirrors one section of catalog.yaml.
type rawSection struct {
	ID          string       `yaml:"id"`
	Title       string       `yaml:"title"`
	Description string       `yaml:"description"`
	Chapters    []rawChapter `yaml:"chapters"`
}

// rawChapter mirrors one chapter entry of catalog.yaml.
type rawChapter struct {
	Slug     string   `yaml:"slug"`
	Title    string   `yaml:"title"`
	Subtitle string   `yaml:"subtitle"`
	Topics   []string `yaml:"topics"`
}

// scenarioBlock is the body of a heracles-scenario block.
type scenarioBlock struct {
	Template string `yaml:"template"`
}

// Load reads the catalog under dir, with every chapter's Markdown and images. It
// refuses a catalog whose ids are malformed or repeated, a chapter whose
// file or a diagram of it cannot be read, a block naming a template that does not exist, and a
// template no chapter embeds. It logs a summary of what it loaded on logger,
// which must not be nil.
func Load(dir string, logger *slog.Logger) (*Catalog, error) {
	raw, err := readCatalog(dir)
	if err != nil {
		return nil, err
	}
	cat := &Catalog{root: dir}
	sectionIDs, slugs := map[string]bool{}, map[string]bool{}
	for _, rs := range raw.Sections {
		if err := checkUnique("section id", rs.ID, sectionIDs); err != nil {
			return nil, err
		}
		s, err := cat.loadSection(rs, slugs)
		if err != nil {
			return nil, err
		}
		cat.Sections = append(cat.Sections, s)
	}
	if err := cat.checkAllEmbedded(); err != nil {
		return nil, err
	}
	chapters := 0
	for _, s := range cat.Sections {
		chapters += len(s.Chapters)
	}
	logger.Info("tutorials loaded", "dir", dir, "sections", len(cat.Sections), "chapters", chapters)
	return cat, nil
}

// Chapter returns the chapter with slug, or ErrChapterNotFound.
func (c *Catalog) Chapter(slug string) (Chapter, error) {
	for _, s := range c.Sections {
		for _, ch := range s.Chapters {
			if ch.Slug == slug {
				return ch, nil
			}
		}
	}
	return Chapter{}, fmt.Errorf("%w: %q", ErrChapterNotFound, slug)
}

// TemplateDir returns the scenario directory of template id (the one
// holding its src/), or ErrTemplateNotFound when no chapter embeds it.
func (c *Catalog) TemplateDir(id string) (string, error) {
	if !c.embeds(id) {
		return "", fmt.Errorf("%w: %q", ErrTemplateNotFound, id)
	}
	return filepath.Join(c.root, templatesDir, id), nil
}

// readCatalog decodes dir's catalog.yaml, refusing unknown fields.
func readCatalog(dir string) (rawCatalog, error) {
	var raw rawCatalog
	// #nosec G304 -- dir is the backend-controlled tutorials_dir.
	data, err := os.ReadFile(filepath.Join(dir, catalogFile))
	if err != nil {
		return raw, fmt.Errorf("tutorial: read catalog: %w", err)
	}
	if err := decodeStrict(data, &raw); err != nil {
		return raw, fmt.Errorf("tutorial: decode catalog: %w", err)
	}
	return raw, nil
}

// loadSection builds section rs with its chapters; slugs holds the chapter
// slugs of the sections loaded so far, and gains rs's.
func (c *Catalog) loadSection(rs rawSection, slugs map[string]bool) (Section, error) {
	s := Section{ID: rs.ID, Title: rs.Title, Description: rs.Description}
	for _, rc := range rs.Chapters {
		if err := checkUnique("chapter slug", rc.Slug, slugs); err != nil {
			return Section{}, err
		}
		ch, err := c.loadChapter(rs.ID, rc)
		if err != nil {
			return Section{}, fmt.Errorf("tutorial: chapter %q: %w", rc.Slug, err)
		}
		s.Chapters = append(s.Chapters, ch)
	}
	return s, nil
}

// loadChapter reads the Markdown of chapter rc in section sectionID and
// the images it cites, and checks that every template it embeds exists.
func (c *Catalog) loadChapter(sectionID string, rc rawChapter) (Chapter, error) {
	dir := filepath.Join(c.root, chaptersDir, sectionID)
	// #nosec G304 -- built from tutorials_dir and slug-checked ids.
	md, err := os.ReadFile(filepath.Join(dir, rc.Slug+".md"))
	if err != nil {
		return Chapter{}, err
	}
	templates, err := embeddedTemplates(md)
	if err != nil {
		return Chapter{}, err
	}
	for _, id := range templates {
		if err := c.checkTemplate(id); err != nil {
			return Chapter{}, err
		}
	}
	images, err := loadImages(dir, md)
	if err != nil {
		return Chapter{}, err
	}
	return Chapter{
		Slug: rc.Slug, Title: rc.Title, Subtitle: rc.Subtitle, Topics: rc.Topics,
		Minutes:  max(1, (len(bytes.Fields(md))+wordsPerMinute-1)/wordsPerMinute),
		Markdown: string(md), Templates: templates, Images: images,
	}, nil
}

// checkUnique refuses an id that breaks the slug rule or is already in seen,
// then records it.
func checkUnique(kind, id string, seen map[string]bool) error {
	if !slugPattern.MatchString(id) {
		return fmt.Errorf("tutorial: invalid %s %q", kind, id)
	}
	if seen[id] {
		return fmt.Errorf("tutorial: duplicate %s %q", kind, id)
	}
	seen[id] = true
	return nil
}

// embeddedTemplates returns the templates md's heracles-scenario blocks
// name, in order of appearance.
func embeddedTemplates(md []byte) ([]string, error) {
	var ids []string
	for _, m := range scenarioBlockPattern.FindAllSubmatch(md, -1) {
		var b scenarioBlock
		if err := decodeStrict(m[1], &b); err != nil {
			return nil, fmt.Errorf("%s block: %w", scenarioBlockLang, err)
		}
		ids = append(ids, b.Template)
	}
	return ids, nil
}

// decodeStrict decodes the first YAML document in data into v, refusing
// fields v does not declare.
func decodeStrict(data []byte, v any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	return dec.Decode(v)
}

// checkTemplate refuses a template id that is malformed or names no
// template directory with a descriptor.
func (c *Catalog) checkTemplate(id string) error {
	if !slugPattern.MatchString(id) {
		return fmt.Errorf("invalid template id %q", id)
	}
	if _, err := os.Stat(filepath.Join(c.root, templatesDir, id, templateDescriptor)); err != nil {
		return fmt.Errorf("template %q: %w", id, err)
	}
	return nil
}

// checkAllEmbedded refuses a template directory no chapter embeds, since no
// page could reach it. A catalog without a templates directory passes.
func (c *Catalog) checkAllEmbedded() error {
	entries, err := os.ReadDir(filepath.Join(c.root, templatesDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("tutorial: read templates: %w", err)
	}
	for _, e := range entries {
		if e.IsDir() && !c.embeds(e.Name()) {
			return fmt.Errorf("tutorial: template %q is embedded by no chapter", e.Name())
		}
	}
	return nil
}

// embeds reports whether some chapter of the catalog embeds template id.
func (c *Catalog) embeds(id string) bool {
	for _, s := range c.Sections {
		for _, ch := range s.Chapters {
			if slices.Contains(ch.Templates, id) {
				return true
			}
		}
	}
	return false
}
