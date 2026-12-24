package api

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"heracles/backend/orchestration/management"

	"heracles/backend/orchestration"
	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
)

// newTutorialClient serves a TutorialHandler over mgmt and returns a client.
func newTutorialClient(t *testing.T, mgmt management.Management) heraclesv1connect.TutorialServiceClient {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(heraclesv1connect.NewTutorialServiceHandler(NewTutorialHandler(mgmt)))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return heraclesv1connect.NewTutorialServiceClient(srv.Client(), srv.URL)
}

func TestListTutorialsTranslatesTheCatalog(t *testing.T) {
	mgmt := &fakeManagement{tutorials: []orchestration.TutorialSection{
		{ID: "basics", Title: "Basics", Description: "First steps.", Chapters: []orchestration.TutorialChapter{
			{Slug: "intro", Title: "Intro", Subtitle: "What it is", Topics: []string{"Concepts"}, Markdown: "## Overview\n", Templates: []string{"tank"}},
		}},
		{ID: "empty", Title: "Empty"},
	}}
	resp, err := newTutorialClient(t, mgmt).ListTutorials(context.Background(), connect.NewRequest(&heraclesv1.ListTutorialsRequest{}))
	if err != nil {
		t.Fatalf("ListTutorials: %v", err)
	}
	sections := resp.Msg.GetSections()
	if len(sections) != 2 || sections[0].GetId() != "basics" || sections[0].GetDescription() != "First steps." || sections[1].GetTitle() != "Empty" {
		t.Fatalf("sections = %v", sections)
	}
	ch := sections[0].GetChapters()[0]
	if ch.GetSlug() != "intro" || ch.GetTitle() != "Intro" || ch.GetSubtitle() != "What it is" ||
		len(ch.GetTopics()) != 1 || ch.GetMarkdown() != "## Overview\n" {
		t.Errorf("chapter = %v", ch)
	}
	if len(sections[1].GetChapters()) != 0 {
		t.Errorf("empty section has chapters %v", sections[1].GetChapters())
	}
}

func TestGetTemplateReturnsMetadataAndTopology(t *testing.T) {
	mgmt := &fakeManagement{template: &schema.Scenario{
		ID: "tank", Name: "Draining Tank", Description: "A tank.", Icon: "Gauge",
		Signals: []schema.Signal{{ID: "level"}},
		Nodes:   []schema.Node{{Name: "tank", Runtime: schema.RuntimePlant}},
	}}
	resp, err := newTutorialClient(t, mgmt).GetTemplate(context.Background(), connect.NewRequest(&heraclesv1.GetTemplateRequest{TemplateId: "tank"}))
	if err != nil {
		t.Fatalf("GetTemplate: %v", err)
	}
	if mgmt.gotID != "tank" {
		t.Errorf("template id = %q", mgmt.gotID)
	}
	got := resp.Msg
	if got.GetName() != "Draining Tank" || got.GetDescription() != "A tank." || got.GetIcon() != "Gauge" {
		t.Errorf("metadata = %v", got)
	}
	if len(got.GetTopology().GetNodes()) != 1 || got.GetTopology().GetNodes()[0].GetName() != "tank" ||
		len(got.GetTopology().GetSignals()) != 1 || got.GetTopology().GetRevision() != "" {
		t.Errorf("topology = %v", got.GetTopology())
	}
}

func TestGetChapterImagesTranslatesTheImages(t *testing.T) {
	mgmt := &fakeManagement{chapterImages: []orchestration.TutorialImage{
		{Name: "a.svg", MediaType: "image/svg+xml", Content: []byte("<svg>a</svg>")},
		{Name: "b.svg", MediaType: "image/svg+xml", Content: []byte{0x00, 0xff}},
	}}
	resp, err := newTutorialClient(t, mgmt).GetChapterImages(context.Background(), connect.NewRequest(&heraclesv1.GetChapterImagesRequest{Slug: "intro"}))
	if err != nil {
		t.Fatalf("GetChapterImages: %v", err)
	}
	if mgmt.gotID != "intro" {
		t.Errorf("slug = %q", mgmt.gotID)
	}
	images := resp.Msg.GetImages()
	if len(images) != 2 {
		t.Fatalf("images = %v", images)
	}
	if images[0].GetName() != "a.svg" || images[0].GetMediaType() != "image/svg+xml" || string(images[0].GetContent()) != "<svg>a</svg>" {
		t.Errorf("first image = %v", images[0])
	}
	if images[1].GetName() != "b.svg" || !bytes.Equal(images[1].GetContent(), []byte{0x00, 0xff}) {
		t.Errorf("second image = %v", images[1])
	}
}

func TestGetChapterImagesWithoutImagesIsEmpty(t *testing.T) {
	resp, err := newTutorialClient(t, &fakeManagement{}).GetChapterImages(context.Background(), connect.NewRequest(&heraclesv1.GetChapterImagesRequest{Slug: "intro"}))
	if err != nil || len(resp.Msg.GetImages()) != 0 {
		t.Fatalf("GetChapterImages = %v, %v; want no images", resp, err)
	}
}

func TestGetChapterImagesUnknownChapterIsNotFound(t *testing.T) {
	mgmt := &fakeManagement{chapterImagesErr: fmt.Errorf("%w: %q", management.ErrChapterNotFound, "absent")}
	_, err := newTutorialClient(t, mgmt).GetChapterImages(context.Background(), connect.NewRequest(&heraclesv1.GetChapterImagesRequest{Slug: "absent"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestGetChapterImagesReadFailureIsInternal(t *testing.T) {
	mgmt := &fakeManagement{chapterImagesErr: fmt.Errorf("tutorial: chapter %q: permission denied", "intro")}
	_, err := newTutorialClient(t, mgmt).GetChapterImages(context.Background(), connect.NewRequest(&heraclesv1.GetChapterImagesRequest{Slug: "intro"}))
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", connect.CodeOf(err))
	}
}

func TestGetTemplateUnknownIsNotFound(t *testing.T) {
	mgmt := &fakeManagement{templateErr: fmt.Errorf("%w: %q", management.ErrTemplateNotFound, "absent")}
	_, err := newTutorialClient(t, mgmt).GetTemplate(context.Background(), connect.NewRequest(&heraclesv1.GetTemplateRequest{TemplateId: "absent"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestGetTemplateInvalidIsInternal(t *testing.T) {
	mgmt := &fakeManagement{templateErr: fmt.Errorf("template %q: unknown node type", "tank")}
	_, err := newTutorialClient(t, mgmt).GetTemplate(context.Background(), connect.NewRequest(&heraclesv1.GetTemplateRequest{TemplateId: "tank"}))
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", connect.CodeOf(err))
	}
}
