//go:build e2e

package e2e

import (
	"context"
	"strconv"
	"testing"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// currentRevision returns scenario id's current source revision, read the
// way a client must before any mutation: from what it last read.
func currentRevision(t testing.TB, srv *harness.Server, id string) string {
	t.Helper()
	resp, err := srv.Management.GetTopology(context.Background(), connect.NewRequest(&heraclesv1.GetTopologyRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("GetTopology(%q) for its revision: %v", id, err)
	}
	return resp.Msg.GetRevision()
}

// bestEffortRevision is currentRevision for a cleanup that must not fail
// the test when the scenario is already gone.
func bestEffortRevision(srv *harness.Server, id string) string {
	resp, err := srv.Management.GetTopology(context.Background(), connect.NewRequest(&heraclesv1.GetTopologyRequest{ScenarioId: id}))
	if err != nil {
		return ""
	}
	return resp.Msg.GetRevision()
}

// sourceConflictReason returns the SourceConflict reason of err, or
// UNSPECIFIED when it carries none.
func sourceConflictReason(t *testing.T, err error) heraclesv1.SourceConflictReason {
	t.Helper()
	return errorDetail[*heraclesv1.SourceConflict](t, err).GetReason()
}

// TestManagementRevisionContract checks the source-revision contract over
// the real binary (managementRevisionContract).
func TestManagementRevisionContract(t *testing.T) {
	managementRevisionContract(t, harness.Start(t))
}

// TestManagementRevisionContractUnderTheOriginPolicy repeats the contract
// with the GitHub integration active, its provenance policy guarding the
// whole server, as the same-origin browser traffic of the frontend: the
// policy must not change a single answer.
func TestManagementRevisionContractUnderTheOriginPolicy(t *testing.T) {
	managementRevisionContract(t, harness.Start(t, harness.WithGitHub(), harness.AsBrowser()))
}

// managementRevisionContract checks a mutation without a revision is
// refused, a write returns the revision every read then reports, a second
// client still holding the old revision is refused without effect, and the
// revision a List summary carries authorizes Delete.
func managementRevisionContract(t *testing.T, srv *harness.Server) {
	ctx := context.Background()
	const id = "e2e-revisions"

	created, err := srv.Management.CreateScenario(ctx, connect.NewRequest(&heraclesv1.CreateScenarioRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("CreateScenario: %v", err)
	}
	first := created.Msg.GetRevision()
	if first == "" || first != currentRevision(t, srv, id) {
		t.Fatalf("CreateScenario revision = %q, want the scenario's current one", first)
	}

	_, err = srv.Management.PutScenarioFile(ctx, connect.NewRequest(&heraclesv1.PutScenarioFileRequest{ScenarioId: id, Path: "files/a.py", Content: "x"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument || sourceConflictReason(t, err) != heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_REVISION_REQUIRED {
		t.Fatalf("PutScenarioFile without revision = %v, want INVALID_ARGUMENT / REVISION_REQUIRED", err)
	}

	written, err := srv.Management.PutScenarioFile(ctx, connect.NewRequest(&heraclesv1.PutScenarioFileRequest{ScenarioId: id, ExpectedRevision: first, Path: "files/a.py", Content: "first tab"}))
	if err != nil {
		t.Fatalf("PutScenarioFile: %v", err)
	}
	second := written.Msg.GetRevision()
	file, err := srv.Management.GetScenarioFile(ctx, connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: id, Path: "files/a.py"}))
	if err != nil || file.Msg.GetRevision() != second || file.Msg.GetContent() != "first tab" {
		t.Fatalf("GetScenarioFile = %+v, %v; want the first tab's write at %q", file, err, second)
	}
	listing, err := srv.Management.ListScenarioFiles(ctx, connect.NewRequest(&heraclesv1.ListScenarioFilesRequest{ScenarioId: id}))
	if err != nil || listing.Msg.GetRevision() != second {
		t.Fatalf("ListScenarioFiles = %+v, %v; want revision %q", listing, err, second)
	}

	_, err = srv.Management.PutScenarioFile(ctx, connect.NewRequest(&heraclesv1.PutScenarioFileRequest{ScenarioId: id, ExpectedRevision: first, Path: "files/a.py", Content: "stale tab"}))
	if connect.CodeOf(err) != connect.CodeAborted || sourceConflictReason(t, err) != heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_STALE_REVISION {
		t.Fatalf("stale PutScenarioFile = %v, want ABORTED / STALE_REVISION", err)
	}
	if again, err := srv.Management.GetScenarioFile(ctx, connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: id, Path: "files/a.py"})); err != nil || again.Msg.GetContent() != "first tab" {
		t.Fatalf("file after the stale write = %+v, %v; want the first tab's", again, err)
	}

	// Deploy and Build run only the revision the client saw; both refusals
	// happen before anything is read, so no image or container is touched.
	for _, rev := range []string{"", first} {
		want := connect.CodeAborted
		if rev == "" {
			want = connect.CodeInvalidArgument
		}
		err := streamErr(srv.Control.Deploy(ctx, connect.NewRequest(&heraclesv1.DeployRequest{ScenarioId: id, ExpectedRevision: rev, Record: true})))
		requireCode(t, "Deploy at revision "+strconv.Quote(rev), err, want)
		err = streamErr(srv.Control.Build(ctx, connect.NewRequest(&heraclesv1.BuildRequest{ScenarioId: id, ExpectedRevision: rev})))
		requireCode(t, "Build at revision "+strconv.Quote(rev), err, want)
	}

	list, err := srv.Control.List(ctx, connect.NewRequest(&heraclesv1.ListRequest{}))
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	summary := findSummary(list.Msg.GetSummaries(), id)
	if summary == nil || summary.GetRevision() != second {
		t.Fatalf("List summary = %+v, want revision %q", summary, second)
	}
	if _, err := srv.Management.Delete(ctx, connect.NewRequest(&heraclesv1.DeleteRequest{ScenarioId: id, ExpectedRevision: summary.GetRevision()})); err != nil {
		t.Fatalf("Delete with the listed revision: %v", err)
	}
}
