package management

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// secretScenario is scenario demo with one node holding a secret env entry.
const secretScenario = "name: Demo\ndescription: a plant\nnodes:\n  - {name: n, image: img, env: [\"TOKEN=t0k\", \"MODE=fast\"]}\n"

// TestDuplicateScenario checks the copy has the new name and the source's
// description and topology, its secret included, and leaves the source as it was.
func TestDuplicateScenario(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, secretScenario)
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()
	before := revisionOf(t, o)

	if err := o.DuplicateScenario(ctx, "demo", "copy", "The Copy"); err != nil {
		t.Fatalf("DuplicateScenario: %v", err)
	}
	sc, _, err := o.GetScenario(ctx, "copy")
	if err != nil {
		t.Fatalf("GetScenario(copy): %v", err)
	}
	if env := strings.Join(sc.Nodes[0].Env, " "); env != "TOKEN=t0k MODE=fast" || sc.Name != "The Copy" || sc.Description != "a plant" {
		t.Fatalf("copy = %+v, want the new name over the source's content", sc)
	}
	data, err := os.ReadFile(filepath.Join(scenarios, "copy", "src", "scenario.yaml"))
	if err != nil || strings.Contains(string(data), "t0k") {
		t.Fatalf("the copy's scenario.yaml = %s, %v; want no secret in clear", data, err)
	}
	if after := revisionOf(t, o); after != before {
		t.Fatal("the duplicate changed its source")
	}
	if left, _ := os.ReadDir(filepath.Join(scenarios, "demo", ".heracles", "snapshots")); len(left) != 0 {
		t.Fatalf("the duplicate left snapshots behind: %v", left)
	}
}

// TestDuplicateScenarioRefusals checks each refusal's sentinel and that
// none of them creates the copy.
func TestDuplicateScenarioRefusals(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, secretScenario)
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()

	if err := o.DuplicateScenario(ctx, "absent", "copy", ""); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unknown source = %v, want fs.ErrNotExist", err)
	}
	if err := o.DuplicateScenario(ctx, "demo", "a/b", ""); !errors.Is(err, ErrInvalidScenarioID) {
		t.Fatalf("invalid id = %v, want ErrInvalidScenarioID", err)
	}
	if err := o.CreateScenario(ctx, "a/b", "", "", "", ""); !errors.Is(err, ErrInvalidScenarioID) {
		t.Fatalf("CreateScenario(invalid id) = %v, want ErrInvalidScenarioID", err)
	}
	if err := o.DuplicateScenario(ctx, "demo", "demo", ""); !errors.Is(err, ErrScenarioExists) {
		t.Fatalf("taken id = %v, want ErrScenarioExists", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := o.DuplicateScenario(cancelled, "demo", "copy", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled = %v, want the cancellation", err)
	}
	entries, err := os.ReadDir(scenarios)
	if err != nil || len(entries) != 1 {
		t.Fatalf("scenarios root = %v, %v; want only demo", entries, err)
	}
}

// TestRenderNodeTypeIsWhatASaveStores checks the rendering equals the file
// CreateNodeType then writes, and that rendering wrote nothing.
func TestRenderNodeTypeIsWhatASaveStores(t *testing.T) {
	custom := t.TempDir()
	o := newTestMgmt(t, t.TempDir(), t.TempDir(), custom)
	ctx := context.Background()
	box := schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "debian:12-slim"}, Env: []string{"MODE=fast"}}

	yaml, err := o.RenderNodeType(ctx, "my_box", box)
	if err != nil {
		t.Fatalf("RenderNodeType: %v", err)
	}
	if entries, _ := os.ReadDir(custom); len(entries) != 0 {
		t.Fatalf("RenderNodeType wrote %v", entries)
	}
	if err := o.CreateNodeType(ctx, "my_box", box); err != nil {
		t.Fatalf("CreateNodeType: %v", err)
	}
	stored, err := os.ReadFile(filepath.Join(custom, "my_box.yaml"))
	if err != nil || string(stored) != yaml {
		t.Fatalf("rendered %q, stored %q (err %v)", yaml, stored, err)
	}
}

// TestRenderNodeTypeRefusesWhatASaveRefuses checks an invalid id and a
// provider API key fail with the save's message.
func TestRenderNodeTypeRefusesWhatASaveRefuses(t *testing.T) {
	o := newTestMgmt(t, t.TempDir(), t.TempDir(), t.TempDir())
	ctx := context.Background()
	cases := map[string]struct {
		id   string
		node schema.Node
	}{
		"invalid id":       {"Bad-Id", schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "x:1"}}},
		"provider API key": {"my_box", schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "x:1"}, Actor: true, ModelProviders: []schema.ModelProvider{{Name: "p", BaseURL: "https://api.example.invalid/v1", Model: "m", APIKey: "k"}}}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, renderErr := o.RenderNodeType(ctx, c.id, c.node)
			saveErr := o.CreateNodeType(ctx, c.id, c.node)
			if renderErr == nil || saveErr == nil || renderErr.Error() != saveErr.Error() {
				t.Fatalf("RenderNodeType = %v, CreateNodeType = %v; want the same refusal", renderErr, saveErr)
			}
		})
	}
}
