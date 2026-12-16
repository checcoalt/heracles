package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"heracles/backend/orchestration"
	"heracles/backend/orchestration/githubauth"
	"heracles/backend/orchestration/vcs"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
)

// fakeVersionControl is a scriptable vcs.VersionControl for handler tests:
// it records what it was asked and returns canned values or err.
type fakeVersionControl struct {
	err error

	gotWithSecrets bool

	info     vcs.RepositoryInfo
	entries  []string
	link     vcs.LinkResult
	status   vcs.Status
	branches vcs.BranchList
	history  []vcs.CommitInfo
	branch   vcs.BranchResult
	prep     vcs.Preparation
	commit   vcs.CommitResult

	gotPath, gotBranch, gotID, gotRevision, gotBinding, gotName, gotPrep, gotMessage string
	gotImport                                                                        vcs.ImportRequest
	gotLink                                                                          vcs.LinkRequest
	gotOrigin                                                                        vcs.BranchOrigin
	gotAuthor                                                                        vcs.Author
	gotLimit                                                                         int

	remoteInfo vcs.RemoteRepositoryInfo
	remoteList vcs.RemoteScenarioList
	preview    vcs.PushPreview
	push       vcs.PushResult
	update     vcs.UpdateResult

	gotMethod, gotToken string
	gotRemoteImport     vcs.RemoteImportRequest
	gotRemoteLink       vcs.RemoteLinkRequest
	gotPush             vcs.PushRequest
	gotUpdate           vcs.UpdateRequest

	prPreview  vcs.PullRequestPreview
	prResult   vcs.PullRequestResult
	removal    vcs.RemovalReport
	unlink     vcs.UnlinkResult
	recoveries vcs.RecoveryList

	gotPullRequest    vcs.PullRequestRequest
	gotRemovalToken   string
	gotEditingSession string
	fileDiff          vcs.FileDiff
}

func (f *fakeVersionControl) InspectRepository(_ context.Context, path string) (vcs.RepositoryInfo, error) {
	f.gotPath = path
	return f.info, f.err
}

func (f *fakeVersionControl) ListRepositoryScenarios(_ context.Context, path, branch string) ([]string, error) {
	f.gotPath, f.gotBranch = path, branch
	return f.entries, f.err
}

func (f *fakeVersionControl) ImportScenario(_ context.Context, req vcs.ImportRequest) (vcs.LinkResult, error) {
	f.gotImport = req
	return f.link, f.err
}

func (f *fakeVersionControl) LinkScenario(_ context.Context, id, expectedRevision string, req vcs.LinkRequest) (vcs.LinkResult, error) {
	f.gotID, f.gotRevision, f.gotLink = id, expectedRevision, req
	return f.link, f.err
}

func (f *fakeVersionControl) Status(_ context.Context, id string) (vcs.Status, error) {
	f.gotID = id
	return f.status, f.err
}

func (f *fakeVersionControl) DiffFile(_ context.Context, id, path string) (vcs.FileDiff, error) {
	f.gotID, f.gotPath = id, path
	return f.fileDiff, f.err
}

func (f *fakeVersionControl) ListBranches(_ context.Context, id string) (vcs.BranchList, error) {
	f.gotID = id
	return f.branches, f.err
}

func (f *fakeVersionControl) History(_ context.Context, id, branch string, limit int) ([]vcs.CommitInfo, error) {
	f.gotID, f.gotBranch, f.gotLimit = id, branch, limit
	return f.history, f.err
}

func (f *fakeVersionControl) CreateBranch(_ context.Context, id, expectedRevision, expectedBinding, name string, from vcs.BranchOrigin) (vcs.BranchResult, error) {
	f.gotID, f.gotRevision, f.gotBinding, f.gotName, f.gotOrigin = id, expectedRevision, expectedBinding, name, from
	return f.branch, f.err
}

func (f *fakeVersionControl) SwitchBranch(_ context.Context, id, expectedRevision, expectedBinding, name string) (vcs.BranchResult, error) {
	f.gotID, f.gotRevision, f.gotBinding, f.gotName = id, expectedRevision, expectedBinding, name
	return f.branch, f.err
}

func (f *fakeVersionControl) PrepareCommit(_ context.Context, id, expectedRevision, expectedBinding string, includeSecrets bool) (vcs.Preparation, error) {
	f.gotID, f.gotRevision, f.gotBinding, f.gotWithSecrets = id, expectedRevision, expectedBinding, includeSecrets
	return f.prep, f.err
}

func (f *fakeVersionControl) Commit(_ context.Context, id, prepID, message string, author vcs.Author) (vcs.CommitResult, error) {
	f.gotID, f.gotPrep, f.gotMessage, f.gotAuthor = id, prepID, message, author
	return f.commit, f.err
}

// remoteCall records one remote call: the method, the scenario, and the
// token the authorization it received hands out ("" without one).
func (f *fakeVersionControl) remoteCall(ctx context.Context, method, id string, auth vcs.RemoteAuthorization) {
	f.gotID, f.gotMethod, f.gotToken = id, method, ""
	if auth != nil {
		f.gotToken, _ = auth.Token(ctx)
	}
}

func (f *fakeVersionControl) InspectRemoteRepository(ctx context.Context, auth vcs.RemoteAuthorization, owner, name string) (vcs.RemoteRepositoryInfo, error) {
	f.remoteCall(ctx, "InspectRemoteRepository", owner+"/"+name, auth)
	return f.remoteInfo, f.err
}

func (f *fakeVersionControl) ListRemoteScenarios(ctx context.Context, auth vcs.RemoteAuthorization, owner, name, branch string) (vcs.RemoteScenarioList, error) {
	f.remoteCall(ctx, "ListRemoteScenarios", owner+"/"+name, auth)
	f.gotBranch = branch
	return f.remoteList, f.err
}

func (f *fakeVersionControl) ImportRemoteScenario(ctx context.Context, auth vcs.RemoteAuthorization, req vcs.RemoteImportRequest) (vcs.LinkResult, error) {
	f.remoteCall(ctx, "ImportRemoteScenario", req.ScenarioID, auth)
	f.gotRemoteImport = req
	return f.link, f.err
}

func (f *fakeVersionControl) LinkRemoteScenario(ctx context.Context, auth vcs.RemoteAuthorization, id, expectedRevision string, req vcs.RemoteLinkRequest) (vcs.LinkResult, error) {
	f.remoteCall(ctx, "LinkRemoteScenario", id, auth)
	f.gotRevision, f.gotRemoteLink = expectedRevision, req
	return f.link, f.err
}

func (f *fakeVersionControl) SetPublication(ctx context.Context, auth vcs.RemoteAuthorization, id, expectedBinding, owner, name string) (vcs.Binding, error) {
	f.remoteCall(ctx, "SetPublication", id, auth)
	f.gotBinding, f.gotName = expectedBinding, owner+"/"+name
	return f.link.Binding, f.err
}

func (f *fakeVersionControl) FetchRemote(ctx context.Context, auth vcs.RemoteAuthorization, id string) (vcs.Status, error) {
	f.remoteCall(ctx, "FetchRemote", id, auth)
	return f.status, f.err
}

func (f *fakeVersionControl) PreviewPush(ctx context.Context, auth vcs.RemoteAuthorization, id string) (vcs.PushPreview, error) {
	f.remoteCall(ctx, "PreviewPush", id, auth)
	return f.preview, f.err
}

func (f *fakeVersionControl) Push(ctx context.Context, auth vcs.RemoteAuthorization, id string, req vcs.PushRequest) (vcs.PushResult, error) {
	f.remoteCall(ctx, "Push", id, auth)
	f.gotPush = req
	return f.push, f.err
}

func (f *fakeVersionControl) ReconcilePush(ctx context.Context, auth vcs.RemoteAuthorization, id string) (vcs.PushResult, error) {
	f.remoteCall(ctx, "ReconcilePush", id, auth)
	return f.push, f.err
}

func (f *fakeVersionControl) Pull(ctx context.Context, id string, req vcs.UpdateRequest) (vcs.UpdateResult, error) {
	f.remoteCall(ctx, "Pull", id, nil)
	f.gotUpdate = req
	return f.update, f.err
}

func (f *fakeVersionControl) UpdateFromBase(ctx context.Context, id string, req vcs.UpdateRequest) (vcs.UpdateResult, error) {
	f.remoteCall(ctx, "UpdateFromBase", id, nil)
	f.gotUpdate = req
	return f.update, f.err
}

func (f *fakeVersionControl) PreviewPullRequest(ctx context.Context, auth vcs.RemoteAuthorization, id string) (vcs.PullRequestPreview, error) {
	f.remoteCall(ctx, "PreviewPullRequest", id, auth)
	return f.prPreview, f.err
}

func (f *fakeVersionControl) CreatePullRequest(ctx context.Context, auth vcs.RemoteAuthorization, id string, req vcs.PullRequestRequest) (vcs.PullRequestResult, error) {
	f.remoteCall(ctx, "CreatePullRequest", id, auth)
	f.gotPullRequest = req
	return f.prResult, f.err
}

func (f *fakeVersionControl) ReconcilePullRequest(ctx context.Context, auth vcs.RemoteAuthorization, id string) (vcs.PullRequestResult, error) {
	f.remoteCall(ctx, "ReconcilePullRequest", id, auth)
	return f.prResult, f.err
}

func (f *fakeVersionControl) InspectRemoval(ctx context.Context, id, requester string) (vcs.RemovalReport, error) {
	f.remoteCall(ctx, "InspectRemoval", id, nil)
	f.gotEditingSession = requester
	return f.removal, f.err
}

func (f *fakeVersionControl) UnlinkScenario(ctx context.Context, id, expectedRevision, token, requester string) (vcs.UnlinkResult, error) {
	f.remoteCall(ctx, "UnlinkScenario", id, nil)
	f.gotRevision, f.gotRemovalToken, f.gotEditingSession = expectedRevision, token, requester
	return f.unlink, f.err
}

func (f *fakeVersionControl) ListRecoveries(ctx context.Context) (vcs.RecoveryList, error) {
	f.remoteCall(ctx, "ListRecoveries", "", nil)
	return f.recoveries, f.err
}

func (f *fakeVersionControl) RestoreRecovery(ctx context.Context, name, newID string) (vcs.LinkResult, error) {
	f.remoteCall(ctx, "RestoreRecovery", newID, nil)
	f.gotName = name
	return f.link, f.err
}

// newVCSClient serves the handler over a test server and returns a client.
func newVCSClient(t *testing.T, svc vcs.VersionControl) heraclesv1connect.VersionControlServiceClient {
	t.Helper()
	mux := http.NewServeMux()
	logger := slog.New(slog.DiscardHandler)
	disabled := githubauth.New(githubauth.Settings{State: githubauth.IntegrationDisabled}, nil, githubauth.SystemClock{}, logger)
	path, handler := heraclesv1connect.NewVersionControlServiceHandler(NewVersionControlHandler(svc, disabled, logger))
	mux.Handle(path, handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return heraclesv1connect.NewVersionControlServiceClient(srv.Client(), srv.URL)
}

// vcsReason extracts the VersionControlError detail of err, or UNSPECIFIED.
func vcsReason(t *testing.T, err error) heraclesv1.VersionControlReason {
	t.Helper()
	var cerr *connect.Error
	if !errors.As(err, &cerr) {
		t.Fatalf("error %v is not a Connect error", err)
	}
	for _, d := range cerr.Details() {
		msg, derr := d.Value()
		if derr != nil {
			t.Fatalf("decode detail: %v", derr)
		}
		if c, ok := msg.(*heraclesv1.VersionControlError); ok {
			return c.GetReason()
		}
	}
	return heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_UNSPECIFIED
}

var (
	when    = time.Unix(1_700_000_000, 0).UTC()
	binding = vcs.Binding{Path: "scenarios/plant", BaseBranch: "main", WorkBranch: "feature", State: "tok", SourceRepository: "/repos/lab.git"}
	commit  = vcs.CommitInfo{Hash: "abc", Parents: []string{"def"}, Author: vcs.Signature{Name: "A", Email: "a@x", When: when}, Message: "m\n"}
)

func TestVersionControlRoundTrips(t *testing.T) {
	ctx := context.Background()
	svc := &fakeVersionControl{
		info:     vcs.RepositoryInfo{Roots: []string{"/repos"}, Repositories: []string{"/repos/lab.git"}, Path: "/repos/lab.git", Bare: true, Head: "main", Branches: []vcs.Ref{{Name: "main", Hash: "abc"}}},
		entries:  []string{"scenarios/plant"},
		link:     vcs.LinkResult{Revision: "r1", Binding: binding, Materialized: []string{"box"}},
		status:   vcs.Status{Revision: "r1", Linked: true, Binding: binding, Base: commit, Current: commit, Changes: []vcs.Change{{Path: "files/a.py", Kind: vcs.ChangeModified, FromMode: vcs.ModeRegular, ToMode: vcs.ModeExecutable, FromSize: 1, ToSize: 2, Textual: true}}},
		branches: vcs.BranchList{Branches: []vcs.Ref{{Name: "main", Hash: "abc"}}, BaseBranch: "main", WorkBranch: "feature"},
		history:  []vcs.CommitInfo{commit},
		branch:   vcs.BranchResult{Revision: "r2", Binding: binding, SourcesReplaced: true},
		prep:     vcs.Preparation{ID: "p1", Revision: "r3", Binding: binding, Branch: "feature", ParentCommit: "abc", Changes: []vcs.Change{{Path: "x", Kind: vcs.ChangeAdded, ToMode: vcs.ModeSymlink}}, Patch: "diff", Truncated: true, Materialized: []string{"box"}, ExpiresAt: when},
		commit:   vcs.CommitResult{Commit: commit, Binding: binding},
	}
	client := newVCSClient(t, svc)

	info, err := client.InspectRepository(ctx, connect.NewRequest(&heraclesv1.InspectRepositoryRequest{Path: "lab.git"}))
	if err != nil || svc.gotPath != "lab.git" || !info.Msg.GetBare() || info.Msg.GetHead() != "main" || len(info.Msg.GetBranches()) != 1 || info.Msg.GetBranches()[0].GetCommit() != "abc" || info.Msg.GetRoots()[0] != "/repos" {
		t.Fatalf("InspectRepository = %+v, %v", info, err)
	}
	paths, err := client.ListRepositoryScenarios(ctx, connect.NewRequest(&heraclesv1.ListRepositoryScenariosRequest{Path: "lab.git", Branch: "main"}))
	if err != nil || svc.gotBranch != "main" || len(paths.Msg.GetPaths()) != 1 || paths.Msg.GetPaths()[0] != "scenarios/plant" {
		t.Fatalf("ListRepositoryScenarios = %+v, %v", paths, err)
	}
	imported, err := client.ImportScenario(ctx, connect.NewRequest(&heraclesv1.ImportScenarioRequest{RepositoryPath: "lab.git", Branch: "main", ScenarioPath: "scenarios/plant", ScenarioId: "plant"}))
	if err != nil || svc.gotImport != (vcs.ImportRequest{RepositoryPath: "lab.git", Branch: "main", ScenarioPath: "scenarios/plant", ScenarioID: "plant"}) || imported.Msg.GetRevision() != "r1" || imported.Msg.GetBinding().GetWorkBranch() != "feature" || imported.Msg.GetBinding().GetState() != "tok" || imported.Msg.GetRecovery() != "" {
		t.Fatalf("ImportScenario = %+v, %v", imported, err)
	}
	// A confirmed replacement carries the reviewed state and brings the
	// recovery archive back, as the GitHub import does.
	svc.link.Recovery = "plant-before.heracles-recovery.tar.gz"
	replaced, err := client.ImportScenario(ctx, connect.NewRequest(&heraclesv1.ImportScenarioRequest{RepositoryPath: "lab.git", Branch: "main", ScenarioPath: "scenarios/plant", ScenarioId: "plant",
		Replacement: &heraclesv1.ImportReplacement{ExpectedRevision: "old-revision", RemovalToken: "reviewed-token", EditingSession: "tab-aaaaaaaa"}}))
	if err != nil || svc.gotImport.Replacement == nil || *svc.gotImport.Replacement != (vcs.ImportReplacement{ExpectedRevision: "old-revision", RemovalToken: "reviewed-token", EditingSession: "tab-aaaaaaaa"}) || replaced.Msg.GetRecovery() != svc.link.Recovery {
		t.Fatalf("confirmed ImportScenario = %+v, %v; received %+v", replaced, err, svc.gotImport)
	}
	svc.link.Recovery = ""
	linked, err := client.LinkScenario(ctx, connect.NewRequest(&heraclesv1.LinkScenarioRequest{ScenarioId: "plant", ExpectedRevision: "r0", RepositoryPath: "lab.git", Branch: "main", ScenarioPath: "scenarios/plant"}))
	if err != nil || svc.gotRevision != "r0" || svc.gotLink.ScenarioPath != "scenarios/plant" || linked.Msg.GetMaterializedTypes()[0] != "box" || linked.Msg.GetBinding().GetSourceRepository() != "/repos/lab.git" {
		t.Fatalf("LinkScenario = %+v, %v", linked, err)
	}
	status, err := client.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: "plant"}))
	if err != nil || !status.Msg.GetLinked() || status.Msg.GetRevision() != "r1" || status.Msg.GetCurrent().GetHash() != "abc" || status.Msg.GetBase().GetAuthoredAt().AsTime() != when || status.Msg.GetBase().GetParents()[0] != "def" {
		t.Fatalf("GetStatus = %+v, %v", status, err)
	}
	ch := status.Msg.GetChanges()[0]
	if ch.GetKind() != heraclesv1.ChangeKind_CHANGE_KIND_MODIFIED || ch.GetFromMode() != heraclesv1.FileMode_FILE_MODE_REGULAR || ch.GetToMode() != heraclesv1.FileMode_FILE_MODE_EXECUTABLE || ch.GetFromSize() != 1 || ch.GetToSize() != 2 || !ch.GetTextual() {
		t.Fatalf("change = %+v", ch)
	}
	svc.fileDiff = vcs.FileDiff{Revision: "r1", Change: &vcs.Change{Path: "files/run.py", Kind: vcs.ChangeModified, FromMode: vcs.ModeRegular, ToMode: vcs.ModeRegular, Textual: true, Patch: "diff --git"}}
	diff, err := client.DiffFile(ctx, connect.NewRequest(&heraclesv1.DiffFileRequest{ScenarioId: "plant", Path: "files/run.py"}))
	if err != nil || svc.gotPath != "files/run.py" || diff.Msg.GetRevision() != "r1" || diff.Msg.GetChange().GetPatch() != "diff --git" || diff.Msg.GetChange().GetKind() != heraclesv1.ChangeKind_CHANGE_KIND_MODIFIED {
		t.Fatalf("DiffFile = %+v, %v", diff, err)
	}
	svc.fileDiff = vcs.FileDiff{Revision: "r1"}
	if same, err := client.DiffFile(ctx, connect.NewRequest(&heraclesv1.DiffFileRequest{ScenarioId: "plant", Path: "files/run.py"})); err != nil || same.Msg.GetChange() != nil {
		t.Fatalf("DiffFile(unchanged) = %+v, %v", same, err)
	}
	if _, err := client.DiffFile(ctx, connect.NewRequest(&heraclesv1.DiffFileRequest{ScenarioId: "plant"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("DiffFile without a path = %v", err)
	}
	svc.status = vcs.Status{Revision: "r1"}
	unlinked, err := client.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: "plant"}))
	if err != nil || unlinked.Msg.GetLinked() || unlinked.Msg.GetBinding() != nil || unlinked.Msg.GetCurrent() != nil {
		t.Fatalf("GetStatus(unlinked) = %+v, %v", unlinked, err)
	}
	branches, err := client.ListBranches(ctx, connect.NewRequest(&heraclesv1.ListBranchesRequest{ScenarioId: "plant"}))
	if err != nil || branches.Msg.GetBaseBranch() != "main" || branches.Msg.GetWorkBranch() != "feature" || len(branches.Msg.GetBranches()) != 1 {
		t.Fatalf("ListBranches = %+v, %v", branches, err)
	}
	history, err := client.GetHistory(ctx, connect.NewRequest(&heraclesv1.GetHistoryRequest{ScenarioId: "plant", Branch: "feature", Limit: 7}))
	if err != nil || svc.gotBranch != "feature" || svc.gotLimit != 7 || len(history.Msg.GetCommits()) != 1 || history.Msg.GetCommits()[0].GetMessage() != "m\n" || history.Msg.GetCommits()[0].GetAuthorEmail() != "a@x" {
		t.Fatalf("GetHistory = %+v, %v", history, err)
	}
	created, err := client.CreateBranch(ctx, connect.NewRequest(&heraclesv1.CreateBranchRequest{ScenarioId: "plant", ExpectedRevision: "r1", ExpectedBinding: "tok", Name: "feature", Origin: heraclesv1.BranchOrigin_BRANCH_ORIGIN_BASE}))
	if err != nil || svc.gotOrigin != vcs.FromBase || svc.gotBinding != "tok" || svc.gotName != "feature" || !created.Msg.GetSourcesReplaced() || created.Msg.GetRevision() != "r2" {
		t.Fatalf("CreateBranch = %+v, %v", created, err)
	}
	if _, err := client.CreateBranch(ctx, connect.NewRequest(&heraclesv1.CreateBranchRequest{ScenarioId: "plant", Name: "x", Origin: heraclesv1.BranchOrigin_BRANCH_ORIGIN_CURRENT})); err != nil || svc.gotOrigin != vcs.FromCurrent {
		t.Fatalf("CreateBranch(current) origin = %v, %v", svc.gotOrigin, err)
	}
	if _, err := client.CreateBranch(ctx, connect.NewRequest(&heraclesv1.CreateBranchRequest{ScenarioId: "plant", Name: "x"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("CreateBranch without an origin = %v, want INVALID_ARGUMENT", err)
	}
	switched, err := client.SwitchBranch(ctx, connect.NewRequest(&heraclesv1.SwitchBranchRequest{ScenarioId: "plant", ExpectedRevision: "r1", ExpectedBinding: "tok", Name: "main"}))
	if err != nil || svc.gotName != "main" || switched.Msg.GetBinding().GetBaseBranch() != "main" {
		t.Fatalf("SwitchBranch = %+v, %v", switched, err)
	}
	prep, err := client.PrepareCommit(ctx, connect.NewRequest(&heraclesv1.PrepareCommitRequest{ScenarioId: "plant", ExpectedRevision: "r1", ExpectedBinding: "tok", IncludeSecrets: true}))
	if err != nil || !svc.gotWithSecrets || prep.Msg.GetPreparationId() != "p1" || prep.Msg.GetRevision() != "r3" || prep.Msg.GetParentCommit() != "abc" || prep.Msg.GetPatch() != "diff" || !prep.Msg.GetPatchTruncated() || prep.Msg.GetExpiresAt().AsTime() != when || prep.Msg.GetChanges()[0].GetToMode() != heraclesv1.FileMode_FILE_MODE_SYMLINK || prep.Msg.GetMaterializedTypes()[0] != "box" {
		t.Fatalf("PrepareCommit = %+v, %v", prep, err)
	}
	committed, err := client.Commit(ctx, connect.NewRequest(&heraclesv1.CommitRequest{ScenarioId: "plant", PreparationId: "p1", Message: "msg", AuthorName: "Me", AuthorEmail: "me@x"}))
	if err != nil || svc.gotPrep != "p1" || svc.gotMessage != "msg" || svc.gotAuthor != (vcs.Author{Name: "Me", Email: "me@x"}) || committed.Msg.GetCommit().GetHash() != "abc" || committed.Msg.GetBinding().GetWorkBranch() != "feature" {
		t.Fatalf("Commit = %+v, %v", committed, err)
	}
	// A blank scenario id is refused before the service is reached.
	svc.gotID = ""
	if _, err := client.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: " "})); connect.CodeOf(err) != connect.CodeInvalidArgument || svc.gotID != "" {
		t.Fatalf("blank id = %v", err)
	}
}

// TestVersionControlErrorsCarryCodeAndDetail checks every sentinel crosses
// the wire as its documented code with a VersionControlError detail, that
// source conflicts keep their own detail, and that other errors map to the
// generic codes.
func TestVersionControlErrorsCarryCodeAndDetail(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		err    error
		code   connect.Code
		reason heraclesv1.VersionControlReason
	}{
		{vcs.ErrNotLinked, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_NOT_LINKED},
		{vcs.ErrAlreadyLinked, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_ALREADY_LINKED},
		{vcs.ErrLinkAmbiguous, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_LINK_AMBIGUOUS},
		{vcs.ErrBindingChanged, connect.CodeAborted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_BINDING_CHANGED},
		{vcs.ErrPreparationExpired, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PREPARATION_EXPIRED},
		{vcs.ErrPreparationStale, connect.CodeAborted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PREPARATION_STALE},
		{vcs.ErrDirtySources, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_DIRTY_SOURCES},
		{vcs.ErrDeployActive, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_DEPLOY_ACTIVE},
		{vcs.ErrRepositoryUnsupported, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REPOSITORY_UNSUPPORTED},
		{vcs.ErrRepositoryRootDenied, connect.CodePermissionDenied, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REPOSITORY_ROOT_DENIED},
		{vcs.ErrLimitExceeded, connect.CodeResourceExhausted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_LIMIT_EXCEEDED},
		{vcs.ErrRecoveryNeeded, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_RECOVERY_NEEDED},
		{vcs.ErrNoWorkBranch, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_NO_WORK_BRANCH},
		{vcs.ErrNothingToCommit, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_NOTHING_TO_COMMIT},
		{vcs.ErrMessageRequired, connect.CodeInvalidArgument, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_MESSAGE_REQUIRED},
		{vcs.ErrAuthorRequired, connect.CodeInvalidArgument, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_AUTHOR_REQUIRED},
		{vcs.ErrBranchExists, connect.CodeAlreadyExists, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_BRANCH_EXISTS},
		{vcs.ErrBranchNotFound, connect.CodeNotFound, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_BRANCH_NOT_FOUND},
		{vcs.ErrInvalidBranchName, connect.CodeInvalidArgument, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_INVALID_BRANCH_NAME},
		{vcs.ErrInvalidScenarioPath, connect.CodeInvalidArgument, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_INVALID_SCENARIO_PATH},
		{vcs.ErrScenarioNotInTarget, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_SCENARIO_NOT_IN_TARGET},
		{vcs.ErrHeadChanged, connect.CodeAborted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_HEAD_CHANGED},
		{vcs.ErrUnsupportedContent, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_UNSUPPORTED_CONTENT},
		{vcs.ErrTooManyPreparations, connect.CodeResourceExhausted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_TOO_MANY_PREPARATIONS},
		{vcs.ErrBranchProtected, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_BRANCH_PROTECTED},
	}
	for _, c := range cases {
		svc := &fakeVersionControl{err: fmt.Errorf("scenario %q: %w", "plant", c.err)}
		_, err := newVCSClient(t, svc).PrepareCommit(ctx, connect.NewRequest(&heraclesv1.PrepareCommitRequest{ScenarioId: "plant", ExpectedRevision: "r1"}))
		if connect.CodeOf(err) != c.code {
			t.Fatalf("%v: code = %v, want %v", c.err, connect.CodeOf(err), c.code)
		}
		if got := vcsReason(t, err); got != c.reason {
			t.Fatalf("%v: reason = %v, want %v", c.err, got, c.reason)
		}
	}
	// A stale revision keeps the SourceConflict detail.
	svc := &fakeVersionControl{err: fmt.Errorf("scenario %q: %w", "plant", orchestration.ErrStaleRevision)}
	_, err := newVCSClient(t, svc).PrepareCommit(ctx, connect.NewRequest(&heraclesv1.PrepareCommitRequest{ScenarioId: "plant", ExpectedRevision: "r1"}))
	if connect.CodeOf(err) != connect.CodeAborted || conflictReason(t, err) != heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_STALE_REVISION {
		t.Fatalf("stale revision = %v", err)
	}
	// A taken id, a cancelled operation, and anything else.
	svc = &fakeVersionControl{err: fmt.Errorf("scenario %q: %w", "plant", orchestration.ErrScenarioExists)}
	if _, err := newVCSClient(t, svc).ImportScenario(ctx, connect.NewRequest(&heraclesv1.ImportScenarioRequest{ScenarioId: "plant"})); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("existing scenario = %v", err)
	}
	svc = &fakeVersionControl{err: context.DeadlineExceeded}
	if _, err := newVCSClient(t, svc).ImportScenario(ctx, connect.NewRequest(&heraclesv1.ImportScenarioRequest{ScenarioId: "plant"})); connect.CodeOf(err) != connect.CodeDeadlineExceeded {
		t.Fatalf("timeout = %v", err)
	}
	svc = &fakeVersionControl{err: errors.New("boom")}
	_, err = newVCSClient(t, svc).InspectRepository(ctx, connect.NewRequest(&heraclesv1.InspectRepositoryRequest{}))
	if connect.CodeOf(err) != connect.CodeInternal || vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_UNSPECIFIED {
		t.Fatalf("other error = %v", err)
	}
	// Every service method surfaces the error.
	svc = &fakeVersionControl{err: vcs.ErrNotLinked}
	client := newVCSClient(t, svc)
	calls := map[string]func() error{
		"ListRepositoryScenarios": func() error {
			_, err := client.ListRepositoryScenarios(ctx, connect.NewRequest(&heraclesv1.ListRepositoryScenariosRequest{}))
			return err
		},
		"LinkScenario": func() error {
			_, err := client.LinkScenario(ctx, connect.NewRequest(&heraclesv1.LinkScenarioRequest{ScenarioId: "p"}))
			return err
		},
		"GetStatus": func() error {
			_, err := client.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: "p"}))
			return err
		},
		"ListBranches": func() error {
			_, err := client.ListBranches(ctx, connect.NewRequest(&heraclesv1.ListBranchesRequest{ScenarioId: "p"}))
			return err
		},
		"GetHistory": func() error {
			_, err := client.GetHistory(ctx, connect.NewRequest(&heraclesv1.GetHistoryRequest{ScenarioId: "p"}))
			return err
		},
		"CreateBranch": func() error {
			_, err := client.CreateBranch(ctx, connect.NewRequest(&heraclesv1.CreateBranchRequest{ScenarioId: "p", Name: "b", Origin: heraclesv1.BranchOrigin_BRANCH_ORIGIN_CURRENT}))
			return err
		},
		"SwitchBranch": func() error {
			_, err := client.SwitchBranch(ctx, connect.NewRequest(&heraclesv1.SwitchBranchRequest{ScenarioId: "p", Name: "b"}))
			return err
		},
		"Commit": func() error {
			_, err := client.Commit(ctx, connect.NewRequest(&heraclesv1.CommitRequest{ScenarioId: "p", PreparationId: "x", Message: "m"}))
			return err
		},
	}
	for name, call := range calls {
		if err := call(); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("%s: %v, want FAILED_PRECONDITION", name, err)
		}
	}
	// Blank ids are refused everywhere a scenario is named.
	for name, call := range map[string]func() error{
		"ImportScenario": func() error {
			_, err := client.ImportScenario(ctx, connect.NewRequest(&heraclesv1.ImportScenarioRequest{}))
			return err
		},
		"LinkScenario": func() error {
			_, err := client.LinkScenario(ctx, connect.NewRequest(&heraclesv1.LinkScenarioRequest{}))
			return err
		},
		"ListBranches": func() error {
			_, err := client.ListBranches(ctx, connect.NewRequest(&heraclesv1.ListBranchesRequest{}))
			return err
		},
		"GetHistory": func() error {
			_, err := client.GetHistory(ctx, connect.NewRequest(&heraclesv1.GetHistoryRequest{}))
			return err
		},
		"CreateBranch": func() error {
			_, err := client.CreateBranch(ctx, connect.NewRequest(&heraclesv1.CreateBranchRequest{}))
			return err
		},
		"SwitchBranch": func() error {
			_, err := client.SwitchBranch(ctx, connect.NewRequest(&heraclesv1.SwitchBranchRequest{}))
			return err
		},
		"PrepareCommit": func() error {
			_, err := client.PrepareCommit(ctx, connect.NewRequest(&heraclesv1.PrepareCommitRequest{}))
			return err
		},
		"Commit": func() error {
			_, err := client.Commit(ctx, connect.NewRequest(&heraclesv1.CommitRequest{}))
			return err
		},
	} {
		if err := call(); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("%s with a blank id: %v, want INVALID_ARGUMENT", name, err)
		}
	}
}

// TestDeleteForwardsTheRemovalToken checks the management Delete forwards
// the removal token and the editing session, answers
// with the recovery archive, and maps each removal guard refusal to its
// code and VersionControlError detail.
func TestDeleteForwardsTheRemovalToken(t *testing.T) {
	ctx := context.Background()
	mgmt := &fakeManagement{deleteRecovery: "demo-20231114T222320Z-0123abcd.heracles-recovery.tar.gz"}
	client := newMgmtClient(t, mgmt)
	resp, err := client.Delete(ctx, connect.NewRequest(&heraclesv1.DeleteRequest{ScenarioId: "demo", ExpectedRevision: "r1", RemovalToken: "tok", EditingSession: "tab-aaaaaaaa"}))
	if err != nil || mgmt.gotRemovalToken != "tok" || mgmt.gotEditingSession != "tab-aaaaaaaa" || resp.Msg.GetRecovery() != mgmt.deleteRecovery {
		t.Fatalf("Delete forwarded token %q, session %q, answered %v, err %v", mgmt.gotRemovalToken, mgmt.gotEditingSession, resp, err)
	}
	for _, c := range []struct {
		err    error
		code   connect.Code
		reason heraclesv1.VersionControlReason
	}{
		{vcs.ErrHistoryLossUnacknowledged, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_HISTORY_LOSS_UNACKNOWLEDGED},
		{vcs.ErrRemovalStale, connect.CodeAborted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOVAL_STALE},
		{vcs.ErrRemoteOperationPending, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_OPERATION_PENDING},
		{vcs.ErrRecoveryFailed, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_RECOVERY_FAILED},
	} {
		mgmt := &fakeManagement{deleteErr: fmt.Errorf("scenario %q: %w", "demo", c.err)}
		resp, err := newMgmtClient(t, mgmt).Delete(ctx, connect.NewRequest(&heraclesv1.DeleteRequest{ScenarioId: "demo", ExpectedRevision: "r1"}))
		if connect.CodeOf(err) != c.code || vcsReason(t, err) != c.reason || resp != nil {
			t.Fatalf("delete refused with %v = %v, want %v %v", c.err, err, c.code, c.reason)
		}
	}
}
