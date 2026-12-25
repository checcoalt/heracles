package management

import (
	"context"

	"heracles/backend/domain/tutorial"
	"heracles/backend/schema"
)

// TutorialSection aliases tutorial.Section.
type TutorialSection = tutorial.Section

// TutorialChapter aliases tutorial.Chapter.
type TutorialChapter = tutorial.Chapter

// Template loads tutorial template id with the node types it carries. Templates are read-only, so no scenario lock is taken.
func (o *Library) Template(ctx context.Context, id string) (*schema.Scenario, error) {
	dir, err := o.tutorials.TemplateDir(id)
	if err != nil {
		return nil, err
	}
	return o.repo().LoadScenarioDir(ctx, dir, id)
}

// Tutorials returns the tutorial catalog's sections in display order.
func (o *Library) Tutorials() []TutorialSection {
	return o.tutorials.Sections
}

// TutorialChapter returns the chapter with slug, or ErrChapterNotFound.
func (o *Library) TutorialChapter(slug string) (TutorialChapter, error) {
	return o.tutorials.Chapter(slug)
}
