package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"heracles/backend/orchestration/management"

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
	mgmt := &fakeManagement{tutorials: []management.TutorialSection{
		{ID: "basics", Title: "Basics", Description: "First steps.", Chapters: []management.TutorialChapter{
			{Slug: "intro", Title: "Intro", Subtitle: "What it is", Topics: []string{"Concepts"}, Minutes: 3, Markdown: "## Overview\n", Templates: []string{"tank"}},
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
		len(ch.GetTopics()) != 1 || ch.GetMinutes() != 3 {
		t.Errorf("chapter = %v", ch)
	}
	if len(sections[1].GetChapters()) != 0 {
		t.Errorf("empty section has chapters %v", sections[1].GetChapters())
	}
}

func TestGetTemplateReturnsMetadataAndTopology(t *testing.T) {
	mgmt := &fakeManagement{template: &schema.Scenario{
		Name: "Draining Tank", Description: "A tank.", Icon: "Gauge",
		Topology: schema.Topology{
			Signals: []schema.Signal{{ID: "level"}},
			Nodes:   []schema.Node{{Name: "tank", Runtime: schema.RuntimePlant}},
		},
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
		len(got.GetTopology().GetSignals()) != 1 {
		t.Errorf("topology = %v", got.GetTopology())
	}
}

func TestGetChapterReturnsTheTextAndItsImages(t *testing.T) {
	mgmt := &fakeManagement{chapter: management.TutorialChapter{Slug: "intro", Markdown: "## Overview\n", Images: map[string][]byte{"a.svg": []byte("<svg>a</svg>"), "b.svg": {0x00, 0xff}}}}
	resp, err := newTutorialClient(t, mgmt).GetChapter(context.Background(), connect.NewRequest(&heraclesv1.GetChapterRequest{Slug: "intro"}))
	if err != nil {
		t.Fatalf("GetChapter: %v", err)
	}
	if mgmt.gotID != "intro" || resp.Msg.GetMarkdown() != "## Overview\n" || !reflect.DeepEqual(resp.Msg.GetImages(), mgmt.chapter.Images) {
		t.Errorf("chapter %q = %v, want the text and both images as they are", mgmt.gotID, resp.Msg)
	}
}

func TestGetChapterUnknownIsNotFound(t *testing.T) {
	mgmt := &fakeManagement{chapterErr: fmt.Errorf("%w: %q", management.ErrChapterNotFound, "absent")}
	_, err := newTutorialClient(t, mgmt).GetChapter(context.Background(), connect.NewRequest(&heraclesv1.GetChapterRequest{Slug: "absent"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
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
