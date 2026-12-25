package api

import (
	"context"

	"heracles/backend/orchestration/management"

	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
)

// TutorialHandler serves the tutorial catalog and its scenario templates
// over the management library that loaded them.
type TutorialHandler struct {
	mgmt management.Management
}

// NewTutorialHandler builds a handler over mgmt.
func NewTutorialHandler(mgmt management.Management) *TutorialHandler {
	return &TutorialHandler{mgmt: mgmt}
}

// TutorialHandler implements the generated Connect server interface.
var _ heraclesv1connect.TutorialServiceHandler = (*TutorialHandler)(nil)

// ListTutorials returns every section with its chapters, in reading order,
// without their text.
func (h *TutorialHandler) ListTutorials(context.Context, *connect.Request[heraclesv1.ListTutorialsRequest]) (*connect.Response[heraclesv1.ListTutorialsResponse], error) {
	sections := h.mgmt.Tutorials()
	out := make([]*heraclesv1.TutorialSection, len(sections))
	for i, s := range sections {
		chapters := make([]*heraclesv1.TutorialChapter, len(s.Chapters))
		for j, c := range s.Chapters {
			chapters[j] = &heraclesv1.TutorialChapter{
				Slug: c.Slug, Title: c.Title, Subtitle: c.Subtitle, Topics: c.Topics, Minutes: int32(c.Minutes), // #nosec G115 -- the minutes of a text file
			}
		}
		out[i] = &heraclesv1.TutorialSection{Id: s.ID, Title: s.Title, Description: s.Description, Chapters: chapters}
	}
	return connect.NewResponse(&heraclesv1.ListTutorialsResponse{Sections: out}), nil
}

// GetTemplate returns a template.
func (h *TutorialHandler) GetTemplate(ctx context.Context, req *connect.Request[heraclesv1.GetTemplateRequest]) (*connect.Response[heraclesv1.Scenario], error) {
	sc, err := h.mgmt.Template(ctx, req.Msg.GetTemplateId())
	if err != nil {
		return nil, mapManagementError(err)
	}
	return connect.NewResponse(toProtoScenario(sc)), nil
}

// GetChapter returns one chapter's Markdown and the diagrams it cites.
func (h *TutorialHandler) GetChapter(_ context.Context, req *connect.Request[heraclesv1.GetChapterRequest]) (*connect.Response[heraclesv1.GetChapterResponse], error) {
	chapter, err := h.mgmt.TutorialChapter(req.Msg.GetSlug())
	if err != nil {
		return nil, mapManagementError(err)
	}
	return connect.NewResponse(&heraclesv1.GetChapterResponse{Markdown: chapter.Markdown, Images: chapter.Images}), nil
}
