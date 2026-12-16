package api

import (
	"context"

	"heracles/backend/orchestration"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
)

// TutorialHandler serves the tutorial catalog and its scenario templates
// over the management library that loaded them.
type TutorialHandler struct {
	mgmt orchestration.Management
}

// NewTutorialHandler builds a handler over mgmt.
func NewTutorialHandler(mgmt orchestration.Management) *TutorialHandler {
	return &TutorialHandler{mgmt: mgmt}
}

// TutorialHandler implements the generated Connect server interface.
var _ heraclesv1connect.TutorialServiceHandler = (*TutorialHandler)(nil)

// ListTutorials returns every section with its chapters, in reading order.
func (h *TutorialHandler) ListTutorials(context.Context, *connect.Request[heraclesv1.ListTutorialsRequest]) (*connect.Response[heraclesv1.ListTutorialsResponse], error) {
	sections := h.mgmt.Tutorials()
	out := make([]*heraclesv1.TutorialSection, len(sections))
	for i, s := range sections {
		chapters := make([]*heraclesv1.TutorialChapter, len(s.Chapters))
		for j, c := range s.Chapters {
			chapters[j] = &heraclesv1.TutorialChapter{
				Slug: c.Slug, Title: c.Title, Subtitle: c.Subtitle, Topics: c.Topics, Markdown: c.Markdown,
			}
		}
		out[i] = &heraclesv1.TutorialSection{Id: s.ID, Title: s.Title, Description: s.Description, Chapters: chapters}
	}
	return connect.NewResponse(&heraclesv1.ListTutorialsResponse{Sections: out}), nil
}

// GetTemplate returns a template's metadata and topology, its secrets
// redacted.
func (h *TutorialHandler) GetTemplate(ctx context.Context, req *connect.Request[heraclesv1.GetTemplateRequest]) (*connect.Response[heraclesv1.GetTemplateResponse], error) {
	sc, err := h.mgmt.Template(ctx, req.Msg.GetTemplateId())
	if err != nil {
		return nil, mapManagementReadError(err)
	}
	topo, err := redactSecrets(ctx, h.mgmt, sc.Topology())
	if err != nil {
		return nil, mapManagementReadError(err)
	}
	return connect.NewResponse(&heraclesv1.GetTemplateResponse{
		Name: sc.Name, Description: sc.Description, Icon: sc.Icon, Topology: toProtoTopology(topo),
	}), nil
}

// GetChapterImages returns the images one chapter's Markdown cites, as the
// library read them; the client names only the chapter.
func (h *TutorialHandler) GetChapterImages(ctx context.Context, req *connect.Request[heraclesv1.GetChapterImagesRequest]) (*connect.Response[heraclesv1.GetChapterImagesResponse], error) {
	images, err := h.mgmt.TutorialChapterImages(ctx, req.Msg.GetSlug())
	if err != nil {
		return nil, mapManagementReadError(err)
	}
	out := make([]*heraclesv1.TutorialImage, len(images))
	for i, img := range images {
		out[i] = &heraclesv1.TutorialImage{Name: img.Name, MediaType: img.MediaType, Content: img.Content}
	}
	return connect.NewResponse(&heraclesv1.GetChapterImagesResponse{Images: out}), nil
}
