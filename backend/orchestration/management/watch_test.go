package management

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/domain/scenario/scenariotest"
	"heracles/backend/orchestration/sources"
	"heracles/backend/schema"
)

// TestNodeIDsThroughTheLibrary checks a node written without an id reads
// with its name as id, a save writes it so a rename keeps it, a duplicate
// copies it, and a topology repeating an id is refused naming it.
func TestNodeIDsThroughTheLibrary(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes:\n  - {name: a}\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()

	topology, rev, err := o.GetTopology(ctx, "demo")
	if err != nil || topology.Nodes[0].ID != "a" {
		t.Fatalf("GetTopology = %+v, %v; want the legacy node's id to be its name", topology.Nodes, err)
	}
	topology.Nodes[0].Name = "renamed"
	topology.Nodes = append(topology.Nodes, schema.Node{ID: "k7", Name: "fresh", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}})
	if _, err := o.PutTopology(ctx, "demo", rev, scenariotest.Typed(topology)); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(scenarios, "demo", "src", "scenario.yaml"))
	if err != nil || !strings.Contains(string(data), "id: a\n") {
		t.Fatalf("descriptor = %q, %v; want the defaulted id written", data, err)
	}
	topology, rev, err = o.GetTopology(ctx, "demo")
	if err != nil || topology.Nodes[0].ID != "a" || topology.Nodes[0].Name != "renamed" || topology.Nodes[1].ID != "k7" {
		t.Fatalf("GetTopology after rename = %+v, %v; want ids a and k7", topology.Nodes, err)
	}

	if _, err := o.DuplicateScenario(ctx, "demo", rev, "copy", "Copy"); err != nil {
		t.Fatalf("DuplicateScenario: %v", err)
	}
	if copied, _, err := o.GetTopology(ctx, "copy"); err != nil || copied.Nodes[0].ID != "a" || copied.Nodes[1].ID != "k7" {
		t.Fatalf("copy nodes = %+v, %v; want the source's ids", copied.Nodes, err)
	}

	topology.Nodes[1].ID = "a"
	if _, err := o.PutTopology(ctx, "demo", rev, scenariotest.Typed(topology)); err == nil || !strings.Contains(err.Error(), `duplicate node id "a"`) {
		t.Fatalf("PutTopology with a repeated id = %v, want it refused naming the id", err)
	}
}

// TestWatchScenario checks the stream's first change is the current
// revision, each write through the Library follows with the revision it
// returned and the area it touched, and a delete ends the stream.
func TestWatchScenario(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	changes := make(chan sources.Change)
	ended := make(chan error, 1)
	go func() {
		ended <- o.WatchScenario(ctx, "demo", func(c sources.Change) error {
			changes <- c
			return nil
		})
	}()
	expect := func(want sources.Change) {
		t.Helper()
		select {
		case got := <-changes:
			if got != want {
				t.Fatalf("change = %+v, want %+v", got, want)
			}
		case err := <-ended:
			t.Fatalf("watch ended early: %v", err)
		}
	}
	rev := revisionOf(t, o)
	expect(sources.Change{Revision: rev})

	rev, err := o.UpdateMetadata(ctx, "demo", rev, "a plant", "flask")
	if err != nil {
		t.Fatalf("UpdateMetadata: %v", err)
	}
	expect(sources.Change{Revision: rev, Parts: sources.PartDescriptor})
	if rev, err = o.PutScenarioFile(ctx, "demo", rev, "files/run.py", "print(1)\n"); err != nil {
		t.Fatalf("PutScenarioFile: %v", err)
	}
	expect(sources.Change{Revision: rev, Parts: sources.PartFiles})

	if _, err := o.Delete(ctx, "demo", rev, "", ""); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := <-ended; !errors.Is(err, sources.ErrScenarioRemoved) {
		t.Fatalf("watch ended with %v, want ErrScenarioRemoved", err)
	}
}

// TestWatchScenarioPassesEmitErrors checks a failing emit ends the watch
// with its error, and an unknown scenario is refused.
func TestWatchScenarioPassesEmitErrors(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	gone := errors.New("client gone")
	if err := o.WatchScenario(context.Background(), "demo", func(sources.Change) error { return gone }); !errors.Is(err, gone) {
		t.Fatalf("WatchScenario = %v, want the emit error", err)
	}
	if err := o.WatchScenario(context.Background(), "absent", func(sources.Change) error { return nil }); err == nil {
		t.Fatal("WatchScenario of an unknown scenario succeeded")
	}
}
