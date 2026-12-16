package management

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/orchestration/sources"
	"heracles/backend/schema"
)

// secretScenario is scenario demo with one node holding a secret env entry.
const secretScenario = "id: demo\nname: Demo\ndescription: a plant\nnodes:\n  - {name: n, env: [\"TOKEN=t0k\", \"MODE=fast\"]}\n"

// TestDuplicateScenario checks the copy has the new id and name, the
// revision DuplicateScenario returned, and the source's topology with its
// secret sealed, while the source keeps its own.
func TestDuplicateScenario(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, secretScenario)
	// A running source is still duplicated: only its sources are read.
	o := newLibrary(t, testMgmtConfig(scenarios, t.TempDir(), t.TempDir()), staticRunningChecker{running: map[string]bool{"demo": true}})
	ctx := context.Background()

	rev, err := o.DuplicateScenario(ctx, "demo", revisionOf(t, o), "copy", "The Copy")
	if err != nil {
		t.Fatalf("DuplicateScenario: %v", err)
	}
	topology, current, err := o.GetTopology(ctx, "copy")
	if err != nil {
		t.Fatalf("GetTopology(copy): %v", err)
	}
	if current != rev {
		t.Fatalf("DuplicateScenario returned revision %q, the copy is at %q", rev, current)
	}
	if env := strings.Join(topology.Nodes[0].Env, " "); env != "TOKEN="+schema.RedactedSecret+" MODE=fast" {
		t.Fatalf("copy env = %q, want the secret sealed", env)
	}
	sc, err := o.repo().Load(ctx, "copy")
	if err != nil || sc.ID != "copy" || sc.Name != "The Copy" || sc.Description != "a plant" {
		t.Fatalf("copy = %+v, %v; want the new id and name over the source's description", sc, err)
	}
	source, _, err := o.GetTopology(ctx, "demo")
	if err != nil || source.Nodes[0].Env[0] != "TOKEN=t0k" {
		t.Fatalf("source env = %v, %v; want its secret kept", source.Nodes, err)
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
	rev := revisionOf(t, o)

	if _, err := o.DuplicateScenario(ctx, "demo", "stale", "copy", ""); !errors.Is(err, sources.ErrStaleRevision) {
		t.Fatalf("stale revision = %v, want ErrStaleRevision", err)
	}
	if _, err := o.DuplicateScenario(ctx, "demo", "", "copy", ""); !errors.Is(err, sources.ErrRevisionRequired) {
		t.Fatalf("no revision = %v, want ErrRevisionRequired", err)
	}
	if _, err := o.DuplicateScenario(ctx, "absent", rev, "copy", ""); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unknown source = %v, want fs.ErrNotExist", err)
	}
	if _, err := o.DuplicateScenario(ctx, "demo", rev, "a/b", ""); err == nil || !strings.Contains(err.Error(), `invalid scenario id "a/b"`) {
		t.Fatalf("invalid id = %v, want CreateScenario's refusal", err)
	}
	if _, err := o.CreateScenario(ctx, "a/b", "", "", "", ""); err == nil || !strings.Contains(err.Error(), `invalid scenario id "a/b"`) {
		t.Fatalf("CreateScenario(invalid id) = %v", err)
	}
	entries, err := os.ReadDir(scenarios)
	if err != nil || len(entries) != 1 {
		t.Fatalf("scenarios root = %v, %v; want only demo", entries, err)
	}
	if _, err := o.DuplicateScenario(ctx, "demo", rev, "demo", ""); !errors.Is(err, ErrScenarioExists) {
		t.Fatalf("taken id = %v, want ErrScenarioExists", err)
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
// placeholder standing for no stored value fail with the save's message.
func TestRenderNodeTypeRefusesWhatASaveRefuses(t *testing.T) {
	o := newTestMgmt(t, t.TempDir(), t.TempDir(), t.TempDir())
	ctx := context.Background()
	cases := map[string]struct {
		id   string
		node schema.Node
	}{
		"invalid id":         {"Bad-Id", schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "x:1"}}},
		"orphan placeholder": {"my_box", schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "x:1"}, Env: []string{"TOKEN=" + schema.RedactedSecret}}},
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

// TestRenderNodeTypeNeverReturnsAStoredSecret checks a secret sent as the
// placeholder is rendered as the placeholder, while the save it previews
// still keeps the stored value.
func TestRenderNodeTypeNeverReturnsAStoredSecret(t *testing.T) {
	custom := t.TempDir()
	o := newTestMgmt(t, t.TempDir(), t.TempDir(), custom)
	ctx := context.Background()
	node := func(token string) schema.Node {
		return schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "x:1"}, Env: []string{"TOKEN=" + token}}
	}
	if err := o.CreateNodeType(ctx, "my_box", node("s3cret")); err != nil {
		t.Fatalf("CreateNodeType: %v", err)
	}

	yaml, err := o.RenderNodeType(ctx, "my_box", node(schema.RedactedSecret))
	if err != nil {
		t.Fatalf("RenderNodeType: %v", err)
	}
	if strings.Contains(yaml, "s3cret") || !strings.Contains(yaml, "TOKEN="+schema.RedactedSecret) {
		t.Fatalf("rendering = %q, want the placeholder and no stored value", yaml)
	}
	types, err := o.ListNodeTypes(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.UpdateNodeType(ctx, "my_box", types[0].Revision, node(schema.RedactedSecret)); err != nil {
		t.Fatalf("UpdateNodeType: %v", err)
	}
	stored, _ := os.ReadFile(filepath.Join(custom, "my_box.yaml"))
	if !strings.Contains(string(stored), "TOKEN=s3cret") {
		t.Fatalf("the save lost the stored secret: %q", stored)
	}
}
