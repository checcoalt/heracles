//go:build e2e

package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// vcsReason returns the VersionControlError reason of err, or UNSPECIFIED
// when it carries none.
func vcsReason(t *testing.T, err error) heraclesv1.VersionControlReason {
	t.Helper()
	return errorDetail[*heraclesv1.VersionControlError](t, err).GetReason()
}

// localRepository creates, with go-git and no git binary, a working-tree
// repository under the server's repository root holding one committed
// scenario on branch "main" plus content outside it, and leaves an
// uncommitted edit in the working tree that must never be imported.
func localRepository(t *testing.T, srv *harness.Server) (string, string) {
	t.Helper()
	dir := filepath.Join(srv.RepositoriesDir(), "lab")
	repo, err := git.PlainInitWithOptions(dir, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")}})
	if err != nil {
		t.Fatalf("init repository: %v", err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		".gitignore":                        "*.log\n",
		"README.md":                         "shared scenarios\n",
		"scenarios/plant/src/scenario.yaml": "id: plant\nname: Plant\nnodes: []\n",
		"scenarios/plant/src/files/run.py":  "print('v1')\n",
	}
	for p, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := wt.Add(p); err != nil {
			t.Fatal(err)
		}
	}
	sig := &object.Signature{Name: "Fixture", Email: "fixture@example.org", When: time.Unix(1_700_000_000, 0)}
	head, err := wt.Commit("initial scenario", &git.CommitOptions{Author: sig, Committer: sig})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenarios", "plant", "src", "files", "run.py"), []byte("print('dirty')\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, head.String()
}

// TestVersionControlLocalFlow drives the local version-control flow over the
// real binary (versionControlLocalFlow).
func TestVersionControlLocalFlow(t *testing.T) {
	versionControlLocalFlow(t, harness.Start(t))
}

// TestVersionControlLocalFlowUnderTheOriginPolicy repeats the local flow
// with the GitHub integration active, its provenance policy guarding the
// whole server, as the same-origin browser traffic of the frontend: the
// policy must not change a single answer.
func TestVersionControlLocalFlowUnderTheOriginPolicy(t *testing.T) {
	versionControlLocalFlow(t, harness.Start(t, harness.WithGitHub(), harness.AsBrowser()))
}

// versionControlLocalFlow imports a scenario from a local repository, edits
// it, prepares and commits on a new branch, edits again on a second branch,
// commits, switches between the branches, removes it with a recovery and
// restores it, and checks every precondition the contract promises on the
// way.
func versionControlLocalFlow(t *testing.T, srv *harness.Server) {
	ctx := context.Background()
	repoDir, head := localRepository(t, srv)
	const id = "e2e-vcs"
	t.Cleanup(func() { teardownScenario(srv, id) })

	// Inspect and scan the repository.
	info, err := srv.VersionControl.InspectRepository(ctx, connect.NewRequest(&heraclesv1.InspectRepositoryRequest{Path: "lab"}))
	if err != nil || info.Msg.GetPath() != repoDir || info.Msg.GetHead() != "main" || len(info.Msg.GetBranches()) != 1 {
		t.Fatalf("InspectRepository = %+v, %v", info, err)
	}
	roots, err := srv.VersionControl.InspectRepository(ctx, connect.NewRequest(&heraclesv1.InspectRepositoryRequest{}))
	if err != nil || len(roots.Msg.GetRepositories()) != 1 || roots.Msg.GetRoots()[0] != srv.RepositoriesDir() {
		t.Fatalf("InspectRepository(roots) = %+v, %v", roots, err)
	}
	paths, err := srv.VersionControl.ListRepositoryScenarios(ctx, connect.NewRequest(&heraclesv1.ListRepositoryScenariosRequest{Path: repoDir, Branch: "main"}))
	if err != nil || len(paths.Msg.GetPaths()) != 1 || paths.Msg.GetPaths()[0] != "scenarios/plant" {
		t.Fatalf("ListRepositoryScenarios = %+v, %v", paths, err)
	}
	_, err = srv.VersionControl.InspectRepository(ctx, connect.NewRequest(&heraclesv1.InspectRepositoryRequest{Path: "/"}))
	if connect.CodeOf(err) != connect.CodePermissionDenied || vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REPOSITORY_ROOT_DENIED {
		t.Fatalf("InspectRepository outside the roots = %v", err)
	}

	// Import: only committed content arrives.
	imported, err := srv.VersionControl.ImportScenario(ctx, connect.NewRequest(&heraclesv1.ImportScenarioRequest{RepositoryPath: repoDir, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioId: id}))
	if err != nil {
		t.Fatalf("ImportScenario: %v", err)
	}
	if imported.Msg.GetBinding().GetBaseBranch() != "main" || imported.Msg.GetBinding().GetWorkBranch() != "" {
		t.Fatalf("binding after import = %+v", imported.Msg.GetBinding())
	}
	file, err := srv.Management.GetScenarioFile(ctx, connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: id, Path: "files/run.py"}))
	if err != nil || file.Msg.GetContent() != "print('v1')\n" {
		t.Fatalf("imported file = %+v, %v (the working-tree edit must not be imported)", file, err)
	}
	status, err := srv.VersionControl.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: id}))
	if err != nil || !status.Msg.GetLinked() || status.Msg.GetCurrent().GetHash() != head || len(status.Msg.GetChanges()) != 0 || status.Msg.GetRevision() != imported.Msg.GetRevision() {
		t.Fatalf("status after import = %+v, %v", status, err)
	}
	_, err = srv.VersionControl.ImportScenario(ctx, connect.NewRequest(&heraclesv1.ImportScenarioRequest{RepositoryPath: repoDir, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioId: id}))
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("second import = %v, want ALREADY_EXISTS", err)
	}
	// Confirmed with the reviewed state, the same import replaces the
	// scenario whole and keeps its recovery archive, like a GitHub import.
	review, err := srv.VersionControl.InspectRemoval(ctx, connect.NewRequest(&heraclesv1.InspectRemovalRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("InspectRemoval before the replacement: %v", err)
	}
	replaced, err := srv.VersionControl.ImportScenario(ctx, connect.NewRequest(&heraclesv1.ImportScenarioRequest{RepositoryPath: repoDir, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioId: id,
		Replacement: &heraclesv1.ImportReplacement{ExpectedRevision: review.Msg.GetRevision(), RemovalToken: review.Msg.GetToken()}}))
	if err != nil || replaced.Msg.GetRecovery() == "" || replaced.Msg.GetRevision() == review.Msg.GetRevision() {
		t.Fatalf("confirmed replacement = %+v, %v", replaced, err)
	}
	if _, err := os.Stat(filepath.Join(srv.RecoveryDir(), replaced.Msg.GetRecovery())); err != nil {
		t.Fatalf("the replacement's recovery archive is missing: %v", err)
	}
	status, err = srv.VersionControl.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: id}))
	if err != nil || status.Msg.GetCurrent().GetHash() != head || len(status.Msg.GetChanges()) != 0 || status.Msg.GetRevision() != replaced.Msg.GetRevision() {
		t.Fatalf("status after the replacement = %+v, %v", status, err)
	}
	// An ignored source remains editable but never appears in the VCS view.
	ignored, err := srv.Management.PutScenarioFile(ctx, connect.NewRequest(&heraclesv1.PutScenarioFileRequest{ScenarioId: id, ExpectedRevision: status.Msg.GetRevision(), Path: "files/private.log", Content: "local output\n"}))
	if err != nil {
		t.Fatalf("write ignored file: %v", err)
	}
	status, err = srv.VersionControl.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: id}))
	if err != nil || len(status.Msg.GetChanges()) != 0 || status.Msg.GetRevision() != ignored.Msg.GetRevision() {
		t.Fatalf("status with ignored file = %+v, %v", status, err)
	}

	// With no work branch the base branch itself is selected and may be
	// committed to; right after the import there is nothing to commit.
	_, err = srv.VersionControl.PrepareCommit(ctx, connect.NewRequest(&heraclesv1.PrepareCommitRequest{ScenarioId: id, ExpectedRevision: status.Msg.GetRevision(), ExpectedBinding: status.Msg.GetBinding().GetState()}))
	if vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_NOTHING_TO_COMMIT {
		t.Fatalf("PrepareCommit on the clean base branch = %v", err)
	}

	// A work branch from the current head, then an edit and a commit.
	created, err := srv.VersionControl.CreateBranch(ctx, connect.NewRequest(&heraclesv1.CreateBranchRequest{ScenarioId: id, ExpectedRevision: status.Msg.GetRevision(), ExpectedBinding: status.Msg.GetBinding().GetState(), Name: "feature/one", Origin: heraclesv1.BranchOrigin_BRANCH_ORIGIN_CURRENT}))
	if err != nil || created.Msg.GetSourcesReplaced() || created.Msg.GetBinding().GetWorkBranch() != "feature/one" {
		t.Fatalf("CreateBranch = %+v, %v", created, err)
	}
	_, err = srv.VersionControl.CreateBranch(ctx, connect.NewRequest(&heraclesv1.CreateBranchRequest{ScenarioId: id, ExpectedRevision: created.Msg.GetRevision(), ExpectedBinding: status.Msg.GetBinding().GetState(), Name: "x", Origin: heraclesv1.BranchOrigin_BRANCH_ORIGIN_CURRENT}))
	if connect.CodeOf(err) != connect.CodeAborted || vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_BINDING_CHANGED {
		t.Fatalf("CreateBranch with the old binding = %v, want ABORTED / BINDING_CHANGED", err)
	}
	written, err := srv.Management.PutScenarioFile(ctx, connect.NewRequest(&heraclesv1.PutScenarioFileRequest{ScenarioId: id, ExpectedRevision: created.Msg.GetRevision(), Path: "files/run.py", Content: "print('v2')\n"}))
	if err != nil {
		t.Fatalf("PutScenarioFile: %v", err)
	}
	status, err = srv.VersionControl.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: id}))
	if err != nil || len(status.Msg.GetChanges()) != 1 || status.Msg.GetChanges()[0].GetPath() != "files/run.py" || status.Msg.GetChanges()[0].GetKind() != heraclesv1.ChangeKind_CHANGE_KIND_MODIFIED || status.Msg.GetRevision() != written.Msg.GetRevision() {
		t.Fatalf("status after the edit = %+v, %v", status, err)
	}
	prep, err := srv.VersionControl.PrepareCommit(ctx, connect.NewRequest(&heraclesv1.PrepareCommitRequest{ScenarioId: id, ExpectedRevision: status.Msg.GetRevision(), ExpectedBinding: status.Msg.GetBinding().GetState()}))
	if err != nil || prep.Msg.GetParentCommit() != head || len(prep.Msg.GetChanges()) != 1 || !strings.Contains(prep.Msg.GetPatch(), "+print('v2')") {
		t.Fatalf("PrepareCommit = %+v, %v", prep, err)
	}
	_, err = srv.VersionControl.Commit(ctx, connect.NewRequest(&heraclesv1.CommitRequest{ScenarioId: id, PreparationId: prep.Msg.GetPreparationId(), Message: "   "}))
	if vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_MESSAGE_REQUIRED {
		t.Fatalf("Commit without a message = %v", err)
	}
	_, err = srv.VersionControl.Commit(ctx, connect.NewRequest(&heraclesv1.CommitRequest{ScenarioId: id, PreparationId: prep.Msg.GetPreparationId(), Message: "edit"}))
	if vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_AUTHOR_REQUIRED {
		t.Fatalf("Commit without an author = %v (the root config.toml configures none)", err)
	}
	first, err := srv.VersionControl.Commit(ctx, connect.NewRequest(&heraclesv1.CommitRequest{ScenarioId: id, PreparationId: prep.Msg.GetPreparationId(), Message: "Edit run.py", AuthorName: "E2E", AuthorEmail: "e2e@example.org"}))
	if err != nil || first.Msg.GetCommit().GetParents()[0] != head || first.Msg.GetCommit().GetMessage() != "Edit run.py\n" {
		t.Fatalf("Commit = %+v, %v", first, err)
	}
	// A retry returns the same commit.
	again, err := srv.VersionControl.Commit(ctx, connect.NewRequest(&heraclesv1.CommitRequest{ScenarioId: id, PreparationId: prep.Msg.GetPreparationId(), Message: "Edit run.py", AuthorName: "E2E", AuthorEmail: "e2e@example.org"}))
	if err != nil || again.Msg.GetCommit().GetHash() != first.Msg.GetCommit().GetHash() {
		t.Fatalf("retried Commit = %+v, %v", again, err)
	}
	status, err = srv.VersionControl.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: id}))
	if err != nil || status.Msg.GetCurrent().GetHash() != first.Msg.GetCommit().GetHash() || len(status.Msg.GetChanges()) != 0 || status.Msg.GetBase().GetHash() != head {
		t.Fatalf("status after commit = %+v, %v", status, err)
	}
	history, err := srv.VersionControl.GetHistory(ctx, connect.NewRequest(&heraclesv1.GetHistoryRequest{ScenarioId: id}))
	if err != nil || len(history.Msg.GetCommits()) != 2 || history.Msg.GetCommits()[1].GetHash() != head {
		t.Fatalf("GetHistory = %+v, %v", history, err)
	}

	// A second branch from the base replaces the sources with the base tree.
	second, err := srv.VersionControl.CreateBranch(ctx, connect.NewRequest(&heraclesv1.CreateBranchRequest{ScenarioId: id, ExpectedRevision: status.Msg.GetRevision(), ExpectedBinding: status.Msg.GetBinding().GetState(), Name: "feature/two", Origin: heraclesv1.BranchOrigin_BRANCH_ORIGIN_BASE}))
	if err != nil || !second.Msg.GetSourcesReplaced() || second.Msg.GetBinding().GetWorkBranch() != "feature/two" {
		t.Fatalf("CreateBranch from base = %+v, %v", second, err)
	}
	file, err = srv.Management.GetScenarioFile(ctx, connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: id, Path: "files/run.py"}))
	if err != nil || file.Msg.GetContent() != "print('v1')\n" || file.Msg.GetRevision() != second.Msg.GetRevision() {
		t.Fatalf("sources after creating from base = %+v, %v", file, err)
	}
	file, err = srv.Management.GetScenarioFile(ctx, connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: id, Path: "files/private.log"}))
	if err != nil || file.Msg.GetContent() != "local output\n" {
		t.Fatalf("branch replacement lost ignored file = %+v, %v", file, err)
	}
	// An edit on the second branch, then a stale-revision refusal and a
	// commit.
	written, err = srv.Management.PutScenarioFile(ctx, connect.NewRequest(&heraclesv1.PutScenarioFileRequest{ScenarioId: id, ExpectedRevision: second.Msg.GetRevision(), Path: "files/two.py", Content: "two\n"}))
	if err != nil {
		t.Fatalf("PutScenarioFile on the second branch: %v", err)
	}
	_, err = srv.VersionControl.PrepareCommit(ctx, connect.NewRequest(&heraclesv1.PrepareCommitRequest{ScenarioId: id, ExpectedRevision: second.Msg.GetRevision(), ExpectedBinding: second.Msg.GetBinding().GetState()}))
	if connect.CodeOf(err) != connect.CodeAborted || sourceConflictReason(t, err) != heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_STALE_REVISION {
		t.Fatalf("PrepareCommit with a stale revision = %v", err)
	}
	prep, err = srv.VersionControl.PrepareCommit(ctx, connect.NewRequest(&heraclesv1.PrepareCommitRequest{ScenarioId: id, ExpectedRevision: written.Msg.GetRevision(), ExpectedBinding: second.Msg.GetBinding().GetState()}))
	if err != nil || len(prep.Msg.GetChanges()) != 1 || prep.Msg.GetChanges()[0].GetKind() != heraclesv1.ChangeKind_CHANGE_KIND_ADDED {
		t.Fatalf("PrepareCommit on the second branch = %+v, %v", prep, err)
	}
	// The sources changed after the preparation: the commit is refused and
	// the branch does not move.
	moved, err := srv.Management.PutScenarioFile(ctx, connect.NewRequest(&heraclesv1.PutScenarioFileRequest{ScenarioId: id, ExpectedRevision: prep.Msg.GetRevision(), Path: "files/two.py", Content: "two, edited later\n"}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = srv.VersionControl.Commit(ctx, connect.NewRequest(&heraclesv1.CommitRequest{ScenarioId: id, PreparationId: prep.Msg.GetPreparationId(), Message: "late", AuthorName: "E2E", AuthorEmail: "e2e@example.org"}))
	if connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("Commit after a later edit = %v, want ABORTED", err)
	}
	prep, err = srv.VersionControl.PrepareCommit(ctx, connect.NewRequest(&heraclesv1.PrepareCommitRequest{ScenarioId: id, ExpectedRevision: moved.Msg.GetRevision(), ExpectedBinding: second.Msg.GetBinding().GetState()}))
	if err != nil {
		t.Fatal(err)
	}
	committed, err := srv.VersionControl.Commit(ctx, connect.NewRequest(&heraclesv1.CommitRequest{ScenarioId: id, PreparationId: prep.Msg.GetPreparationId(), Message: "Add two.py", AuthorName: "E2E", AuthorEmail: "e2e@example.org"}))
	if err != nil || committed.Msg.GetCommit().GetParents()[0] != head {
		t.Fatalf("Commit on the second branch = %+v, %v", committed, err)
	}

	// Switching with dirty sources is refused; after cleaning, the switch
	// installs the first branch's tree and a new binding state.
	status, _ = srv.VersionControl.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: id}))
	dirtied, err := srv.Management.PutScenarioFile(ctx, connect.NewRequest(&heraclesv1.PutScenarioFileRequest{ScenarioId: id, ExpectedRevision: status.Msg.GetRevision(), Path: "files/two.py", Content: "dirty\n"}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = srv.VersionControl.SwitchBranch(ctx, connect.NewRequest(&heraclesv1.SwitchBranchRequest{ScenarioId: id, ExpectedRevision: dirtied.Msg.GetRevision(), ExpectedBinding: status.Msg.GetBinding().GetState(), Name: "feature/one"}))
	if vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_DIRTY_SOURCES {
		t.Fatalf("SwitchBranch with dirty sources = %v", err)
	}
	cleaned, err := srv.Management.PutScenarioFile(ctx, connect.NewRequest(&heraclesv1.PutScenarioFileRequest{ScenarioId: id, ExpectedRevision: dirtied.Msg.GetRevision(), Path: "files/two.py", Content: "two, edited later\n"}))
	if err != nil {
		t.Fatal(err)
	}
	switched, err := srv.VersionControl.SwitchBranch(ctx, connect.NewRequest(&heraclesv1.SwitchBranchRequest{ScenarioId: id, ExpectedRevision: cleaned.Msg.GetRevision(), ExpectedBinding: status.Msg.GetBinding().GetState(), Name: "feature/one"}))
	if err != nil || !switched.Msg.GetSourcesReplaced() || switched.Msg.GetBinding().GetWorkBranch() != "feature/one" || switched.Msg.GetBinding().GetState() == status.Msg.GetBinding().GetState() {
		t.Fatalf("SwitchBranch = %+v, %v", switched, err)
	}
	file, err = srv.Management.GetScenarioFile(ctx, connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: id, Path: "files/run.py"}))
	if err != nil || file.Msg.GetContent() != "print('v2')\n" {
		t.Fatalf("sources after the switch = %+v, %v", file, err)
	}
	_, err = srv.Management.GetScenarioFile(ctx, connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: id, Path: "files/two.py"}))
	if connect.CodeOf(err) != connect.CodeNotFound && connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("two.py survived the switch: %v", err)
	}
	branches, err := srv.VersionControl.ListBranches(ctx, connect.NewRequest(&heraclesv1.ListBranchesRequest{ScenarioId: id}))
	if err != nil || len(branches.Msg.GetBranches()) != 3 || branches.Msg.GetBaseBranch() != "main" || branches.Msg.GetWorkBranch() != "feature/one" {
		t.Fatalf("ListBranches = %+v, %v", branches, err)
	}

	removalFlow(t, srv, id, branches.Msg)
	// The source repository is untouched: its working-tree edit is still there.
	data, _ := os.ReadFile(filepath.Join(repoDir, "scenarios", "plant", "src", "files", "run.py"))
	if string(data) != "print('dirty')\n" {
		t.Fatalf("source repository changed: %q", data)
	}
}

// removalFlow removes linked scenario id, whose branches are branches: the
// removal confirms the state it inspected and writes a recovery archive
// first; the archive restores every branch and the saved sources under a
// new id, a damaged one restores nothing, and an unlink keeps the sources.
func removalFlow(t *testing.T, srv *harness.Server, id string, branches *heraclesv1.ListBranchesResponse) {
	t.Helper()
	ctx := context.Background()
	inspect := func(id string) *heraclesv1.RemovalReport {
		t.Helper()
		report, err := srv.VersionControl.InspectRemoval(ctx, connect.NewRequest(&heraclesv1.InspectRemovalRequest{ScenarioId: id}))
		if err != nil {
			t.Fatalf("InspectRemoval(%s): %v", id, err)
		}
		return report.Msg
	}
	// Archives already there (a confirmed replacement earlier in the flow
	// keeps one) are not this removal's.
	existing, _ := os.ReadDir(srv.RecoveryDir())
	report := inspect(id)
	if !report.GetLinked() || report.GetToken() == "" || len(report.GetBranches()) != 3 || report.GetRemote() != nil || report.GetRecoveryDir() != srv.RecoveryDir() {
		t.Fatalf("InspectRemoval = %+v", report)
	}
	// Never without a removal token.
	_, err := srv.Management.Delete(ctx, connect.NewRequest(&heraclesv1.DeleteRequest{ScenarioId: id, ExpectedRevision: report.GetRevision()}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_HISTORY_LOSS_UNACKNOWLEDGED {
		t.Fatalf("Delete without a removal token = %v", err)
	}
	// A save after the inspection makes its token stale.
	saved, err := srv.Management.PutScenarioFile(ctx, connect.NewRequest(&heraclesv1.PutScenarioFileRequest{ScenarioId: id, ExpectedRevision: report.GetRevision(), Path: "files/draft.py", Content: "draft\n"}))
	if err != nil {
		t.Fatalf("PutScenarioFile: %v", err)
	}
	_, err = srv.Management.Delete(ctx, connect.NewRequest(&heraclesv1.DeleteRequest{ScenarioId: id, ExpectedRevision: saved.Msg.GetRevision(), RemovalToken: report.GetToken()}))
	if connect.CodeOf(err) != connect.CodeAborted || vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOVAL_STALE {
		t.Fatalf("Delete with a stale token = %v", err)
	}
	if entries, _ := os.ReadDir(srv.RecoveryDir()); len(entries) != len(existing) {
		t.Fatalf("a refused delete wrote %v", entries)
	}
	report = inspect(id)
	if len(report.GetUncommitted()) != 1 {
		t.Fatalf("uncommitted = %+v", report.GetUncommitted())
	}
	deleted, err := srv.Management.Delete(ctx, connect.NewRequest(&heraclesv1.DeleteRequest{ScenarioId: id, ExpectedRevision: report.GetRevision(), RemovalToken: report.GetToken()}))
	if err != nil || deleted.Msg.GetRecovery() == "" {
		t.Fatalf("Delete = %+v, %v", deleted, err)
	}
	archive := filepath.Join(srv.RecoveryDir(), deleted.Msg.GetRecovery())
	if _, err := os.Stat(archive); err != nil {
		t.Fatalf("recovery archive: %v", err)
	}
	recoveries, err := srv.VersionControl.ListRecoveries(ctx, connect.NewRequest(&heraclesv1.ListRecoveriesRequest{}))
	if err != nil || !recoveries.Msg.GetConfigured() || len(recoveries.Msg.GetRecoveries()) != len(existing)+1 {
		t.Fatalf("ListRecoveries = %+v, %v", recoveries, err)
	}
	if r := recoveries.Msg.GetRecoveries()[0]; r.GetName() != deleted.Msg.GetRecovery() || r.GetScenario() != id || r.GetReason() != "delete" || r.GetDamaged() || len(r.GetBranches()) != 3 {
		t.Fatalf("recovery = %+v", r)
	}

	// The archive brings every branch and the saved sources back.
	const restoredID = "e2e-vcs-restored"
	t.Cleanup(func() { teardownScenario(srv, restoredID) })
	restored, err := srv.VersionControl.RestoreRecovery(ctx, connect.NewRequest(&heraclesv1.RestoreRecoveryRequest{Name: deleted.Msg.GetRecovery(), ScenarioId: restoredID}))
	if err != nil || restored.Msg.GetBinding().GetWorkBranch() != branches.GetWorkBranch() {
		t.Fatalf("RestoreRecovery = %+v, %v", restored, err)
	}
	after, err := srv.VersionControl.ListBranches(ctx, connect.NewRequest(&heraclesv1.ListBranchesRequest{ScenarioId: restoredID}))
	if err != nil || len(after.Msg.GetBranches()) != len(branches.GetBranches()) {
		t.Fatalf("restored branches = %+v, %v", after, err)
	}
	for i, b := range branches.GetBranches() {
		if got := after.Msg.GetBranches()[i]; got.GetName() != b.GetName() || got.GetCommit() != b.GetCommit() {
			t.Fatalf("restored branch %s = %s, want %s", b.GetName(), got.GetCommit(), b.GetCommit())
		}
	}
	draft, err := srv.Management.GetScenarioFile(ctx, connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: restoredID, Path: "files/draft.py"}))
	if err != nil || draft.Msg.GetContent() != "draft\n" {
		t.Fatalf("restored draft = %+v, %v", draft, err)
	}

	// A damaged archive restores nothing.
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)/2] ^= 0xff
	const damaged = "e2e-damaged-20231114T222320Z-0123abcd.heracles-recovery.tar.gz"
	if err := os.WriteFile(filepath.Join(srv.RecoveryDir(), damaged), data, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = srv.VersionControl.RestoreRecovery(ctx, connect.NewRequest(&heraclesv1.RestoreRecoveryRequest{Name: damaged, ScenarioId: "e2e-vcs-damaged"}))
	if connect.CodeOf(err) != connect.CodeDataLoss || vcsReason(t, err) != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_RECOVERY_CORRUPT {
		t.Fatalf("RestoreRecovery of a damaged archive = %v", err)
	}
	if _, err := srv.Management.GetTopology(ctx, connect.NewRequest(&heraclesv1.GetTopologyRequest{ScenarioId: "e2e-vcs-damaged"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("a damaged restore left a scenario: %v", err)
	}

	// Unlinking keeps the sources and leaves a scenario without Git storage.
	report = inspect(restoredID)
	unlinked, err := srv.VersionControl.UnlinkScenario(ctx, connect.NewRequest(&heraclesv1.UnlinkScenarioRequest{ScenarioId: restoredID, ExpectedRevision: report.GetRevision(), RemovalToken: report.GetToken()}))
	if err != nil || unlinked.Msg.GetRecovery() == "" {
		t.Fatalf("UnlinkScenario = %+v, %v", unlinked, err)
	}
	status, err := srv.VersionControl.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: restoredID}))
	if err != nil || status.Msg.GetLinked() {
		t.Fatalf("status after the unlink = %+v, %v", status, err)
	}
	if draft, err := srv.Management.GetScenarioFile(ctx, connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: restoredID, Path: "files/draft.py"})); err != nil || draft.Msg.GetContent() != "draft\n" {
		t.Fatalf("draft after the unlink = %+v, %v", draft, err)
	}
	// A scenario without Git storage still gets a token: it names the editing sessions the
	// summary showed, so a session opened after it refuses the removal.
	if plain := inspect(restoredID); plain.GetLinked() || plain.GetToken() == "" || len(plain.GetEditingSessions()) != 0 {
		t.Fatalf("report after the unlink = %+v", plain)
	}
}
