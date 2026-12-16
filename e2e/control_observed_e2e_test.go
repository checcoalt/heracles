//go:build e2e

// This file covers ControlService's observer-run surface: listing the run a
// deploy opened, its files and their content, and deleting it once closed.
package e2e

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// TestControlObservedRuns checks a deploy's run is listed in progress with
// the id Status reports, watching model calls is refused with the model
// proxy off, its files can be listed and downloaded, deleting it is refused
// while it is live, and after Destroy it is closed and deleted.
func TestControlObservedRuns(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-observed-runs"
	createAndDeploy(t, srv, id)

	runID := currentRunID(t, srv, id)

	// The canonical config leaves the model proxy off: no actor call to watch
	err := streamErr(srv.Control.WatchModelExchanges(ctx, connect.NewRequest(&heraclesv1.WatchModelExchangesRequest{ScenarioId: id, Node: boxNode})))
	requireCode(t, "WatchModelExchanges with the proxy off", err, connect.CodeFailedPrecondition)

	list, err := srv.Control.ListObservedRuns(ctx, connect.NewRequest(&heraclesv1.ListObservedRunsRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("ListObservedRuns: %v", err)
	}
	if runs := list.Msg.GetRuns(); len(runs) != 1 || runs[0].GetRunId() != runID || !runs[0].GetInProgress() {
		t.Fatalf("ListObservedRuns = %+v, want %s in progress", runs, runID)
	}

	files, err := srv.Control.ListObservedFiles(ctx, connect.NewRequest(&heraclesv1.ListObservedFilesRequest{ScenarioId: id, RunId: runID}))
	if err != nil {
		t.Fatalf("ListObservedFiles: %v", err)
	}
	var hasRunJSON bool
	for _, f := range files.Msg.GetFiles() {
		hasRunJSON = hasRunJSON || f.GetPath() == "run.json"
	}
	if !hasRunJSON {
		t.Fatalf("ListObservedFiles = %+v, want run.json", files.Msg.GetFiles())
	}

	if content := download(t, srv, id, runID, "run.json"); !strings.Contains(string(content), runID) {
		t.Fatalf("run.json = %q, want it to name run %s", content, runID)
	}

	ref := []*heraclesv1.ObservedRunRef{{ScenarioId: id, RunId: runID}}
	_, err = srv.Control.DeleteObservedRuns(ctx, connect.NewRequest(&heraclesv1.DeleteObservedRunsRequest{Runs: ref}))
	requireCode(t, "deleting the live run", err, connect.CodeFailedPrecondition)

	destroy(t, srv, id)
	list, err = srv.Control.ListObservedRuns(ctx, connect.NewRequest(&heraclesv1.ListObservedRunsRequest{ScenarioId: id}))
	if err != nil || len(list.Msg.GetRuns()) != 1 || list.Msg.GetRuns()[0].GetCloseReason() != "destroy" {
		t.Fatalf("closed run = %+v, %v; want one closed by destroy", list, err)
	}

	deleted, err := srv.Control.DeleteObservedRuns(ctx, connect.NewRequest(&heraclesv1.DeleteObservedRunsRequest{Runs: ref}))
	if err != nil {
		t.Fatalf("DeleteObservedRuns: %v", err)
	}
	if len(deleted.Msg.GetDeleted()) != 1 || deleted.Msg.GetSpaceReclaimedBytes() == 0 {
		t.Fatalf("DeleteObservedRuns = %+v, want the run deleted and its space reclaimed", deleted.Msg)
	}
	if list, err = srv.Control.ListObservedRuns(ctx, connect.NewRequest(&heraclesv1.ListObservedRunsRequest{ScenarioId: id})); err != nil || len(list.Msg.GetRuns()) != 0 {
		t.Fatalf("ListObservedRuns after the delete = %+v, %v; want none", list, err)
	}
}
