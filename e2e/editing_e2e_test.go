//go:build e2e

package e2e

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// editingReason returns the EditingError reason of err, or UNSPECIFIED when
// it carries none.
func editingReason(t *testing.T, err error) heraclesv1.EditingReason {
	t.Helper()
	return errorDetail[*heraclesv1.EditingError](t, err).GetReason()
}

// The sessions of this test, as two browser tabs in two browsers would
// name them.
const (
	sessionA = "e2e-session-a-00000001"
	sessionB = "e2e-session-b-00000001"
	clientA  = "e2e-browser-a"
	clientB  = "e2e-browser-b"
)

// dirtyWork is what a tab with an edited, unsaved file reports.
var dirtyWork = &heraclesv1.EditingWork{
	Buffers: []*heraclesv1.EditingBuffer{{Path: "files/run.py", State: heraclesv1.EditingBufferState_EDITING_BUFFER_STATE_DIRTY}},
	Canvas:  heraclesv1.EditingCanvasState_EDITING_CANVAS_STATE_SAVED,
}

// cleanWork is what a tab with everything saved reports.
var cleanWork = &heraclesv1.EditingWork{Canvas: heraclesv1.EditingCanvasState_EDITING_CANVAS_STATE_SAVED}

// scenarioWithAFile scaffolds an unlinked scenario id with one file under
// src/files/, registering its best-effort removal.
func scenarioWithAFile(t *testing.T, srv *harness.Server, id string) {
	t.Helper()
	ctx := context.Background()
	if _, err := srv.Management.CreateScenario(ctx, connect.NewRequest(&heraclesv1.CreateScenarioRequest{ScenarioId: id, Name: "E2E " + id})); err != nil {
		t.Fatalf("CreateScenario(%s): %v", id, err)
	}
	t.Cleanup(func() { teardownScenario(srv, id) })
	if _, err := srv.Management.PutScenarioFile(ctx, connect.NewRequest(&heraclesv1.PutScenarioFileRequest{ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Path: "files/run.py", Content: "print('v1')\n"})); err != nil {
		t.Fatalf("PutScenarioFile(%s): %v", id, err)
	}
}

// inspectAs reads id's removal summary as the tab holding session.
func inspectAs(t *testing.T, srv *harness.Server, id, session string) *heraclesv1.RemovalReport {
	t.Helper()
	report, err := srv.VersionControl.InspectRemoval(context.Background(), connect.NewRequest(&heraclesv1.InspectRemovalRequest{ScenarioId: id, EditingSession: session}))
	if err != nil {
		t.Fatalf("InspectRemoval(%s as %q): %v", id, session, err)
	}
	return report.Msg
}

// deleteAs asks to delete id, confirming token, as the tab holding session.
func deleteAs(srv *harness.Server, id, token, session string) error {
	_, err := srv.Management.Delete(context.Background(), connect.NewRequest(&heraclesv1.DeleteRequest{ScenarioId: id, ExpectedRevision: bestEffortRevision(srv, id), RemovalToken: token, EditingSession: session}))
	return err
}

// editingScenario is the scenario of the removal-guard test.
const editingScenario = "e2e-editing"

// requireEditingInProgress asserts err is the refusal a held scenario gets,
// and that editingScenario still exists with its file intact: nothing was
// removed.
func requireEditingInProgress(t *testing.T, srv *harness.Server, what string, err error) {
	t.Helper()
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_EDITING_IN_PROGRESS {
		t.Fatalf("%s = %v, want FailedPrecondition EDITING_IN_PROGRESS", what, err)
	}
	file, ferr := srv.Management.GetScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: editingScenario, Path: "files/run.py"}))
	if ferr != nil || file.Msg.GetContent() != "print('v1')\n" {
		t.Fatalf("after %s the scenario's file = %+v, %v; want it untouched", what, file, ferr)
	}
}

// TestEditingSessionsGuardRemovalAgainstTheBinary acts as two tabs of two
// browsers: an open editing session elsewhere, dirty or clean, blocks a
// delete with or without a token; a reachable session cannot be released,
// a silent one can at its current generation, after which older tokens are
// stale; a recreated id inherits no session.
func TestEditingSessionsGuardRemovalAgainstTheBinary(t *testing.T) {
	// Short timings, so the silence that makes a session unreachable fits
	// the test; both tabs touch their sessions while they are "open".
	srv := harness.Start(t, harness.WithEditingTimings("2s", "500ms"))
	ctx := context.Background()
	const id = editingScenario
	scenarioWithAFile(t, srv, id)

	// Tab A opens the scenario and edits a file without saving.
	opened, err := srv.Editing.OpenEditingSession(ctx, connect.NewRequest(&heraclesv1.OpenEditingSessionRequest{ScenarioId: id, SessionId: sessionA, ClientId: clientA, Work: dirtyWork}))
	if err != nil || opened.Msg.GetGeneration() == 0 {
		t.Fatalf("OpenEditingSession(A) = %+v, %v", opened, err)
	}

	// Tab B, another browser, reads the summary: A's session, its unsaved
	// work, reachable, not the requester; a token even without Git storage.
	report := inspectAs(t, srv, id, "")
	if report.GetLinked() || report.GetToken() == "" || len(report.GetEditingSessions()) != 1 {
		t.Fatalf("InspectRemoval = %+v", report)
	}
	a := report.GetEditingSessions()[0]
	if a.GetSessionId() != sessionA || a.GetClientId() != clientA || !a.GetReachable() || a.GetRequester() || a.GetGeneration() != opened.Msg.GetGeneration() {
		t.Fatalf("session A in the summary = %+v", a)
	}
	if w := a.GetWork(); len(w.GetBuffers()) != 1 || w.GetBuffers()[0].GetPath() != "files/run.py" || w.GetBuffers()[0].GetState() != heraclesv1.EditingBufferState_EDITING_BUFFER_STATE_DIRTY || w.GetCanvas() != heraclesv1.EditingCanvasState_EDITING_CANVAS_STATE_SAVED {
		t.Fatalf("session A's work in the summary = %+v", w)
	}

	// B confirms with the token: refused. A direct API call with no token at
	// all, and one naming a session the backend does not know: refused.
	requireEditingInProgress(t, srv, "Delete from B with the token", deleteAs(srv, id, report.GetToken(), ""))
	requireEditingInProgress(t, srv, "Delete with no token", deleteAs(srv, id, "", ""))
	requireEditingInProgress(t, srv, "Delete as an unknown session", deleteAs(srv, id, report.GetToken(), "e2e-session-unknown-0001"))
	// A's own tab cannot remove it either while it holds unsaved text.
	requireEditingInProgress(t, srv, "Delete from A with unsaved text", deleteAs(srv, id, inspectAs(t, srv, id, sessionA).GetToken(), sessionA))

	// A late report (an older sequence) changes nothing; the current one does.
	if _, err := srv.Editing.UpdateEditingSession(ctx, connect.NewRequest(&heraclesv1.UpdateEditingSessionRequest{ScenarioId: id, SessionId: sessionA, Sequence: 2, Work: cleanWork})); err != nil {
		t.Fatalf("UpdateEditingSession(A, 2, clean): %v", err)
	}
	if _, err := srv.Editing.UpdateEditingSession(ctx, connect.NewRequest(&heraclesv1.UpdateEditingSessionRequest{ScenarioId: id, SessionId: sessionA, Sequence: 1, Work: dirtyWork})); err != nil {
		t.Fatalf("UpdateEditingSession(A, 1, dirty) late: %v", err)
	}
	if w := inspectAs(t, srv, id, sessionA).GetEditingSessions()[0].GetWork(); len(w.GetBuffers()) != 0 {
		t.Fatalf("a late report overrode the current one: %+v", w)
	}

	// A is clean, but still open: B is still refused. A, as the requester
	// of its own clean session, would be allowed -- the summary says so.
	requireEditingInProgress(t, srv, "Delete from B with A clean but open", deleteAs(srv, id, inspectAs(t, srv, id, "").GetToken(), ""))
	if asA := inspectAs(t, srv, id, sessionA); len(asA.GetEditingSessions()) != 1 || !asA.GetEditingSessions()[0].GetRequester() {
		t.Fatalf("summary as A = %+v", asA)
	}

	// A report between the summary and the confirmation -- a save starting,
	// text typed, even a report that is still clean -- moves A's generation,
	// and the token A read before it no longer confirms.
	tokenBeforeReport := inspectAs(t, srv, id, sessionA).GetToken()
	if _, err := srv.Editing.UpdateEditingSession(ctx, connect.NewRequest(&heraclesv1.UpdateEditingSessionRequest{ScenarioId: id, SessionId: sessionA, Sequence: 3, Work: cleanWork})); err != nil {
		t.Fatalf("UpdateEditingSession(A, 3, clean): %v", err)
	}
	err = deleteAs(srv, id, tokenBeforeReport, sessionA)
	if connect.CodeOf(err) != connect.CodeAborted || vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOVAL_STALE {
		t.Fatalf("Delete with the token read before A reported again = %v, want Aborted REMOVAL_STALE", err)
	}

	// Tab B opens its own session on the scenario (clean) before A removes:
	// A is now refused too, by B's session, until B closes it.
	if _, err := srv.Editing.OpenEditingSession(ctx, connect.NewRequest(&heraclesv1.OpenEditingSessionRequest{ScenarioId: id, SessionId: sessionB, ClientId: clientB, Work: cleanWork})); err != nil {
		t.Fatalf("OpenEditingSession(B): %v", err)
	}
	requireEditingInProgress(t, srv, "Delete from A with B open", deleteAs(srv, id, inspectAs(t, srv, id, sessionA).GetToken(), sessionA))
	if _, err := srv.Editing.CloseEditingSession(ctx, connect.NewRequest(&heraclesv1.CloseEditingSessionRequest{ScenarioId: id, SessionId: sessionB})); err != nil {
		t.Fatalf("CloseEditingSession(B): %v", err)
	}

	// A reports unsaved text again and then goes silent (a suspended tab).
	// Releasing it while it can be heard is refused; a release naming an
	// older generation is refused too; the one naming the generation the
	// summary shows, once the silence passed, releases it. A's next
	// heartbeat learns the session is gone.
	if _, err := srv.Editing.UpdateEditingSession(ctx, connect.NewRequest(&heraclesv1.UpdateEditingSessionRequest{ScenarioId: id, SessionId: sessionA, Sequence: 4, Work: dirtyWork})); err != nil {
		t.Fatalf("UpdateEditingSession(A, 4, dirty): %v", err)
	}
	a = inspectAs(t, srv, id, "").GetEditingSessions()[0]
	_, err = srv.Editing.ReleaseEditingSession(ctx, connect.NewRequest(&heraclesv1.ReleaseEditingSessionRequest{ScenarioId: id, SessionId: sessionA, Generation: a.GetGeneration()}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || editingReason(t, err) != heraclesv1.EditingReason_EDITING_REASON_SESSION_LIVE {
		t.Fatalf("ReleaseEditingSession of a reachable session = %v, want FailedPrecondition SESSION_LIVE", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for a.GetReachable() {
		if time.Now().After(deadline) {
			t.Fatalf("session A still reachable after the configured silence: %+v", a)
		}
		time.Sleep(200 * time.Millisecond)
		a = inspectAs(t, srv, id, "").GetEditingSessions()[0]
	}
	// Silence alone removed nothing: the deletion is still refused.
	requireEditingInProgress(t, srv, "Delete with A unreachable", deleteAs(srv, id, inspectAs(t, srv, id, "").GetToken(), ""))
	_, err = srv.Editing.ReleaseEditingSession(ctx, connect.NewRequest(&heraclesv1.ReleaseEditingSessionRequest{ScenarioId: id, SessionId: sessionA, Generation: a.GetGeneration() - 1}))
	if connect.CodeOf(err) != connect.CodeAborted || editingReason(t, err) != heraclesv1.EditingReason_EDITING_REASON_SESSION_STALE {
		t.Fatalf("ReleaseEditingSession at an older generation = %v, want Aborted SESSION_STALE", err)
	}
	tokenBeforeRelease := inspectAs(t, srv, id, "").GetToken()
	if _, err := srv.Editing.ReleaseEditingSession(ctx, connect.NewRequest(&heraclesv1.ReleaseEditingSessionRequest{ScenarioId: id, SessionId: sessionA, Generation: a.GetGeneration()})); err != nil {
		t.Fatalf("ReleaseEditingSession(A) once unreachable: %v", err)
	}
	_, err = srv.Editing.TouchEditingSession(ctx, connect.NewRequest(&heraclesv1.TouchEditingSessionRequest{ScenarioId: id, SessionId: sessionA}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || editingReason(t, err) != heraclesv1.EditingReason_EDITING_REASON_SESSION_RELEASED {
		t.Fatalf("TouchEditingSession(A) after its release = %v, want FailedPrecondition SESSION_RELEASED", err)
	}
	if report = inspectAs(t, srv, id, ""); len(report.GetEditingSessions()) != 0 {
		t.Fatalf("sessions after the release = %+v", report.GetEditingSessions())
	}
	// The summary read before the release no longer confirms; the current
	// one does, and the scenario goes.
	err = deleteAs(srv, id, tokenBeforeRelease, "")
	if connect.CodeOf(err) != connect.CodeAborted || vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOVAL_STALE {
		t.Fatalf("Delete with the token read before the release = %v, want Aborted REMOVAL_STALE", err)
	}
	if err := deleteAs(srv, id, report.GetToken(), ""); err != nil {
		t.Fatalf("Delete with no session left: %v", err)
	}
	_, err = srv.Editing.TouchEditingSession(ctx, connect.NewRequest(&heraclesv1.TouchEditingSessionRequest{ScenarioId: id, SessionId: sessionB}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("TouchEditingSession on the removed scenario = %v, want NotFound", err)
	}

	// The same id recreated is another scenario: no session of the removed
	// one follows it, and its removal needs nothing but its own token.
	scenarioWithAFile(t, srv, id)
	if report = inspectAs(t, srv, id, ""); len(report.GetEditingSessions()) != 0 {
		t.Fatalf("a recreated scenario inherited sessions: %+v", report.GetEditingSessions())
	}
	if err := deleteAs(srv, id, report.GetToken(), ""); err != nil {
		t.Fatalf("Delete of the recreated scenario: %v", err)
	}
}

// TestEditingSessionsGuardUnlinkAgainstTheBinary repeats the guard on a
// scenario linked to a local repository: with a session open elsewhere,
// unlinking its Git storage and deleting it are both refused and no
// recovery archive is written; once that session closes, the unlink
// proceeds as before. A session on another scenario never blocks.
func TestEditingSessionsGuardUnlinkAgainstTheBinary(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-editing-linked"
	importLocal(t, srv, id)
	const other = "e2e-editing-other"
	scenarioWithAFile(t, srv, other)

	// A session on another scenario is no business of this one.
	if _, err := srv.Editing.OpenEditingSession(ctx, connect.NewRequest(&heraclesv1.OpenEditingSessionRequest{ScenarioId: other, SessionId: sessionB, ClientId: clientB, Work: dirtyWork})); err != nil {
		t.Fatalf("OpenEditingSession(other): %v", err)
	}
	if report := inspectAs(t, srv, id, ""); len(report.GetEditingSessions()) != 0 {
		t.Fatalf("a session on another scenario appeared: %+v", report.GetEditingSessions())
	}

	if _, err := srv.Editing.OpenEditingSession(ctx, connect.NewRequest(&heraclesv1.OpenEditingSessionRequest{ScenarioId: id, SessionId: sessionA, ClientId: clientA, Work: dirtyWork})); err != nil {
		t.Fatalf("OpenEditingSession(A): %v", err)
	}
	report := inspectAs(t, srv, id, "")
	if !report.GetLinked() || len(report.GetEditingSessions()) != 1 {
		t.Fatalf("InspectRemoval = %+v", report)
	}
	_, err := srv.VersionControl.UnlinkScenario(ctx, connect.NewRequest(&heraclesv1.UnlinkScenarioRequest{ScenarioId: id, ExpectedRevision: report.GetRevision(), RemovalToken: report.GetToken()}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_EDITING_IN_PROGRESS {
		t.Fatalf("UnlinkScenario with a session open = %v, want FailedPrecondition EDITING_IN_PROGRESS", err)
	}
	err = deleteAs(srv, id, report.GetToken(), "")
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_EDITING_IN_PROGRESS {
		t.Fatalf("Delete with a session open = %v, want FailedPrecondition EDITING_IN_PROGRESS", err)
	}
	if recoveries, err := srv.VersionControl.ListRecoveries(ctx, connect.NewRequest(&heraclesv1.ListRecoveriesRequest{})); err != nil || len(recoveries.Msg.GetRecoveries()) != 0 {
		t.Fatalf("a refused removal wrote an archive: %+v, %v", recoveries, err)
	}
	if status, err := srv.VersionControl.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: id})); err != nil || !status.Msg.GetLinked() {
		t.Fatalf("status after the refusals = %+v, %v; want still linked", status, err)
	}

	// The tab saves and closes its editor: the session goes, the unlink
	// proceeds with the current summary.
	if _, err := srv.Editing.CloseEditingSession(ctx, connect.NewRequest(&heraclesv1.CloseEditingSessionRequest{ScenarioId: id, SessionId: sessionA})); err != nil {
		t.Fatalf("CloseEditingSession(A): %v", err)
	}
	report = inspectAs(t, srv, id, "")
	if len(report.GetEditingSessions()) != 0 {
		t.Fatalf("sessions after the close = %+v", report.GetEditingSessions())
	}
	unlinked, err := srv.VersionControl.UnlinkScenario(ctx, connect.NewRequest(&heraclesv1.UnlinkScenarioRequest{ScenarioId: id, ExpectedRevision: report.GetRevision(), RemovalToken: report.GetToken()}))
	if err != nil || unlinked.Msg.GetRecovery() == "" {
		t.Fatalf("UnlinkScenario once the session closed = %+v, %v", unlinked, err)
	}
}
