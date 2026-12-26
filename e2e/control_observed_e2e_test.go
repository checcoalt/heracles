//go:build e2e

// This file covers ControlService's observer-run surface: listing the run a
// deploy opened, its files and their content, deleting it once closed, and the pause of a
// recorded scenario on a disk nearly full.
package e2e

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// TestControlObservedRuns checks a deploy's run is listed in progress with
// the id Status reports, it is read with its files, which download, deleting it is
// refused while it is live, and after Destroy it is closed, downloads as it is on the
// disk, whole and one file, and is deleted.
func TestControlObservedRuns(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-observed-runs"
	createAndDeploy(t, srv, id)

	runID := currentRunID(t, srv, id)

	list, err := srv.Control.ListObservedRuns(ctx, connect.NewRequest(&heraclesv1.ListObservedRunsRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("ListObservedRuns: %v", err)
	}
	if runs := list.Msg.GetRuns(); len(runs) != 1 || runs[0].GetRunId() != runID || !runs[0].GetInProgress() {
		t.Fatalf("ListObservedRuns = %+v, want %s in progress", runs, runID)
	}

	run, err := srv.Control.GetObservedRun(ctx, connect.NewRequest(&heraclesv1.GetObservedRunRequest{ScenarioId: id, RunId: runID}))
	if err != nil {
		t.Fatalf("GetObservedRun: %v", err)
	}
	hasRunJSON := slices.ContainsFunc(run.Msg.GetFiles(), func(f *heraclesv1.ObservedFile) bool { return f.GetPath() == "run.json" })
	if !hasRunJSON || !run.Msg.GetRun().GetInProgress() {
		t.Fatalf("GetObservedRun = %+v, want run.json and a run in progress", run.Msg)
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
	recorded := recordedFiles(t, srv, id, runID)
	if archived := unpack(t, save(t, srv, "scenarios/"+id+"/runs/"+runID+"/archive", id+"-"+runID+".tar.gz")); !maps.Equal(archived, recorded) {
		t.Fatalf("the downloaded run holds %v, want the recorded %v", slices.Sorted(maps.Keys(archived)), slices.Sorted(maps.Keys(recorded)))
	}
	if content := save(t, srv, "scenarios/"+id+"/runs/"+runID+"/file?path=run.json", "run.json"); string(content) != recorded["run.json"] {
		t.Fatalf("downloaded run.json = %q, want %q", content, recorded["run.json"])
	}

	deleted, err := srv.Control.DeleteObservedRuns(ctx, connect.NewRequest(&heraclesv1.DeleteObservedRunsRequest{Runs: ref}))
	if err != nil || deleted.Msg.GetSpaceReclaimedBytes() == 0 {
		t.Fatalf("DeleteObservedRuns = %+v, %v; want its space reclaimed", deleted, err)
	}
	if _, err := srv.Control.DeleteObservedRuns(ctx, connect.NewRequest(&heraclesv1.DeleteObservedRunsRequest{Runs: ref})); err != nil {
		t.Fatalf("deleting a run already gone: %v", err)
	}
	_, err = srv.Control.GetObservedRun(ctx, connect.NewRequest(&heraclesv1.GetObservedRunRequest{ScenarioId: id, RunId: runID}))
	requireCode(t, "reading a deleted run", err, connect.CodeNotFound)
	if list, err = srv.Control.ListObservedRuns(ctx, connect.NewRequest(&heraclesv1.ListObservedRunsRequest{ScenarioId: id})); err != nil || len(list.Msg.GetRuns()) != 0 {
		t.Fatalf("ListObservedRuns after the delete = %+v, %v; want none", list, err)
	}
}

// recordedFiles returns the content of the files of run runID on the server's disk, by
// path in the run.
func recordedFiles(t *testing.T, srv *harness.Server, id, runID string) map[string]string {
	t.Helper()
	dir := os.DirFS(filepath.Join(filepath.Dir(srv.ConfigPath()), "scenarios", id, "observed", runID))
	files := map[string]string{}
	err := fs.WalkDir(dir, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		content, err := fs.ReadFile(dir, path)
		files[path] = string(content)
		return err
	})
	if err != nil || len(files) == 0 {
		t.Fatalf("recorded files of %s = %d, %v; want some", runID, len(files), err)
	}
	return files
}

// TestControlPausesARecordedScenarioOnAFullDisk checks a recorded scenario is frozen when
// the free space goes under the reserve, tells why, is not resumed before there is
// space, and then runs again. The reserve is set a little under what is free now, and a
// file that takes no time to make crosses it.
func TestControlPausesARecordedScenarioOnAFullDisk(t *testing.T) {
	const margin, filler = 256 << 20, 512 << 20
	var disk syscall.Statfs_t
	if err := syscall.Statfs(os.TempDir(), &disk); err != nil {
		t.Fatal(err)
	}
	free := int64(disk.Bavail) * disk.Bsize // #nosec G115 -- the free space of a real disk.
	if free < 4*filler {
		t.Skipf("%s has %d bytes free: too few to try", os.TempDir(), free)
	}
	srv := harness.Start(t, harness.EditConfig(func(text string) string {
		return strings.Replace(text, "min_free_bytes = 2147483648\n", fmt.Sprintf("min_free_bytes = %d\n", free-margin), 1)
	}))
	ctx := context.Background()
	const id = "e2e-full-disk"
	createAndDeploy(t, srv, id)
	runID := currentRunID(t, srv, id)
	phase := func() (heraclesv1.Phase, string) {
		status, err := srv.Control.Status(ctx, connect.NewRequest(&heraclesv1.StatusRequest{ScenarioId: id}))
		if err != nil {
			t.Fatalf("Status: %v", err)
		}
		return status.Msg.GetPhase(), status.Msg.GetPauseReason()
	}
	if got, _ := phase(); got != heraclesv1.Phase_PHASE_RUNNING {
		t.Fatalf("phase with space = %v, want running", got)
	}

	path := filepath.Join(srv.RepositoriesDir(), "filler")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Fallocate(int(f.Fd()), 0, 0, filler); err != nil {
		t.Fatalf("fallocate: %v", err)
	}
	if !waitFor(10*time.Second, 100*time.Millisecond, func() bool { got, _ := phase(); return got == heraclesv1.Phase_PHASE_PAUSED }) {
		got, _ := phase()
		t.Fatalf("phase without space = %v, want paused", got)
	}
	if _, reason := phase(); !strings.Contains(reason, "free") {
		t.Fatalf("pause reason = %q", reason)
	}
	_, err = srv.Control.Resume(ctx, connect.NewRequest(&heraclesv1.ResumeRequest{ScenarioId: id}))
	requireCode(t, "resuming without space", err, connect.CodeFailedPrecondition)

	if err := f.Truncate(0); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Control.Resume(ctx, connect.NewRequest(&heraclesv1.ResumeRequest{ScenarioId: id})); err != nil {
		t.Fatalf("Resume with space: %v", err)
	}
	if got, reason := phase(); got != heraclesv1.Phase_PHASE_RUNNING || reason != "" {
		t.Fatalf("after the resume = %v, %q; want running", got, reason)
	}
	run, err := srv.Control.GetObservedRun(ctx, connect.NewRequest(&heraclesv1.GetObservedRunRequest{ScenarioId: id, RunId: runID}))
	if err != nil {
		t.Fatalf("GetObservedRun: %v", err)
	}
	if p := run.Msg.GetRun().GetPauses(); len(p) != 1 || !strings.Contains(p[0].GetReason(), "less than") || p[0].GetEnd() == nil {
		t.Fatalf("pauses = %v, want one that ended, with its reason", p)
	}
}
