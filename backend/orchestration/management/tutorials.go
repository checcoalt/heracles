package management

import (
	"context"

	"heracles/backend/domain/tutorial"
	"heracles/backend/schema"
)

// Template loads tutorial template id as CreateScenario would copy it,
// resolved against the node-type library. Templates are read-only, so no
// scenario lock is taken.
func (o *Library) Template(ctx context.Context, id string) (*schema.Scenario, error) {
	dir, err := o.tutorials.TemplateDir(id)
	if err != nil {
		return nil, err
	}
	return o.repo().LoadScenarioDir(ctx, dir, id)
}

// Tutorials returns the tutorial catalog's sections in display order.
func (o *Library) Tutorials() []tutorial.Section {
	return o.tutorials.Sections
}

// TutorialChapterImages returns the images the Markdown of the chapter with
// slug cites, read from the catalog's directory now; an unknown slug is
// ErrChapterNotFound. The catalog is read-only, so no lock is taken.
func (o *Library) TutorialChapterImages(ctx context.Context, slug string) ([]tutorial.Image, error) {
	return o.tutorials.ChapterImages(ctx, slug)
}
