package management

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
