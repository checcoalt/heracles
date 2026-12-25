//go:build e2e

package e2e

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// fixtureTutorials is the suite's own tutorial catalog, relative to the
// checkout's root: one chapter embedding the templates the tests deploy.
const fixtureTutorials = "e2e/testdata/tutorials"

// TestTutorialFixtureCatalogReachesTheWire checks the catalog the backend
// loaded reaches the wire: a chapter with its text, the topology of a template it
// embeds, and NotFound for a template no chapter embeds.
func TestTutorialFixtureCatalogReachesTheWire(t *testing.T) {
	srv := harness.Start(t, harness.WithTutorials(fixtureTutorials))
	ctx := context.Background()

	list, err := srv.Tutorial.ListTutorials(ctx, connect.NewRequest(&heraclesv1.ListTutorialsRequest{}))
	if err != nil {
		t.Fatalf("ListTutorials: %v", err)
	}
	var chapter *heraclesv1.TutorialChapter
	for _, s := range list.Msg.GetSections() {
		for _, c := range s.GetChapters() {
			if c.GetSlug() == "start-fixtures" {
				chapter = c
			}
		}
	}
	if chapter == nil || chapter.GetMinutes() < 1 {
		t.Fatalf("ListTutorials: no start-fixtures chapter with its reading time in %v", list.Msg.GetSections())
	}
	content, err := srv.Tutorial.GetChapter(ctx, connect.NewRequest(&heraclesv1.GetChapterRequest{Slug: chapter.GetSlug()}))
	if err != nil || !strings.Contains(content.Msg.GetMarkdown(), "template: coupled-processes") {
		t.Fatalf("GetChapter = %v, %v; want the text embedding its templates", content, err)
	}

	tmpl, err := srv.Tutorial.GetTemplate(ctx, connect.NewRequest(&heraclesv1.GetTemplateRequest{TemplateId: "coupled-processes"}))
	if err != nil {
		t.Fatalf("GetTemplate: %v", err)
	}
	var names []string
	for _, n := range tmpl.Msg.GetTopology().GetNodes() {
		names = append(names, n.GetName())
	}
	if tmpl.Msg.GetName() == "" || strings.Join(names, ",") != "tank-a,tank-b,plc" {
		t.Errorf("GetTemplate = %q with nodes %v, want tank-a, tank-b and plc", tmpl.Msg.GetName(), names)
	}

	_, err = srv.Tutorial.GetTemplate(ctx, connect.NewRequest(&heraclesv1.GetTemplateRequest{TemplateId: "no-such-template"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("GetTemplate(no-such-template) code = %v, want NotFound", connect.CodeOf(err))
	}
	_, err = srv.Management.CreateScenario(ctx, connect.NewRequest(&heraclesv1.CreateScenarioRequest{ScenarioId: "e2e-no-template", Template: "no-such-template"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("CreateScenario from an unknown template: code = %v, want NotFound", connect.CodeOf(err))
	}
}
