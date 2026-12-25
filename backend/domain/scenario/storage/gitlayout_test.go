package storage

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"heracles/backend/adapters/gitstore"
	"heracles/backend/domain/vcs"
)

// linkedFixture is sourceFixture with an instance identity and a published
// git/ area holding an empty "repository.git" directory (the layout, not a
// real store: this package never opens one).
func linkedFixture(t *testing.T) (*Repository, string, Binding) {
	t.Helper()
	r, srcDir := sourceFixture(t)
	instance, err := r.EnsureInstance(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	st, err := r.NewLinkStaging(t.Context(), "demo")
	if err != nil {
		t.Fatalf("NewLinkStaging: %v", err)
	}
	mustMkdir(t, st.RepositoryDir())
	b, err := st.Publish(t.Context(), r, "demo", Binding{Instance: instance, Path: "scenarios/demo", BaseBranch: "main"}, RemoteState{})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	return r, filepath.Dir(srcDir), b
}

// openBytes serves blobs from a map for StageSubtree.
func openBytes(blobs map[string]string) func(string) (io.ReadCloser, int64, error) {
	return func(hash string) (io.ReadCloser, int64, error) {
		content, ok := blobs[hash]
		if !ok {
			return nil, 0, errors.New("no such blob")
		}
		return io.NopCloser(strings.NewReader(content)), int64(len(content)), nil
	}
}

// TestBindingRoundTrip checks a binding writes and reads back with a fresh
// state token, and reads as ErrRecoveryNeeded for another instance.
func TestBindingRoundTrip(t *testing.T) {
	r, dir, b := linkedFixture(t)
	if b.State == "" || b.Format != bindingFormat {
		t.Fatalf("published binding = %+v", b)
	}
	read, err := r.ReadBinding(t.Context(), "demo", b.Instance)
	if err != nil || read != b {
		t.Fatalf("ReadBinding = %+v, %v; want %+v", read, err, b)
	}
	if _, err := r.ReadBinding(t.Context(), "demo", "another-instance"); !errors.Is(err, ErrRecoveryNeeded) {
		t.Fatalf("binding of another instance = %v", err)
	}
	b.WorkBranch = "feature/x"
	written, err := r.WriteBinding(t.Context(), "demo", b)
	if err != nil || written.WorkBranch != "feature/x" || written.State == b.State {
		t.Fatalf("WriteBinding = %+v, %v (the state token must change)", written, err)
	}
	if again, _ := r.ReadBinding(t.Context(), "demo", b.Instance); again != written {
		t.Fatalf("ReadBinding after write = %+v", again)
	}
	writeFile(t, filepath.Join(dir, gitBindingRel), "{broken")
	if _, err := r.ReadBinding(t.Context(), "demo", b.Instance); !errors.Is(err, ErrRecoveryNeeded) {
		t.Fatalf("malformed binding = %v", err)
	}
	if _, err := r.ReadBinding(t.Context(), "ghost", b.Instance); err == nil {
		t.Fatal("missing scenario accepted")
	}

	// An unlinked scenario.
	other, _ := sourceFixture(t)
	if _, err := other.ReadBinding(t.Context(), "demo", "x"); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("unlinked ReadBinding = %v", err)
	}
	if _, err := other.WriteBinding(t.Context(), "demo", Binding{}); err == nil {
		t.Fatalf("unlinked WriteBinding = %v", err)
	}
	if p, err := other.GitRepositoryDir(t.Context(), "demo"); err != nil || !strings.HasSuffix(p, gitRepositoryRel) {
		t.Fatalf("GitRepositoryDir = %q, %v", p, err)
	}
}

// TestBindingAtTheRepositoryRootRoundTrips checks a root scenario path round-trips.
func TestBindingAtTheRepositoryRootRoundTrips(t *testing.T) {
	// The root scenario's path is the canonical ".", persisted and read back
	// as any other path; an empty path stays malformed.
	r, _, b := linkedFixture(t)
	b.Path = vcs.RootScenarioPath
	written, err := r.WriteBinding(t.Context(), "demo", b)
	if err != nil || written.Path != vcs.RootScenarioPath || written.SelectedBranch() != "main" {
		t.Fatalf("WriteBinding(root) = %+v, %v", written, err)
	}
	read, err := r.ReadBinding(t.Context(), "demo", b.Instance)
	if err != nil || read != written {
		t.Fatalf("ReadBinding(root) = %+v, %v; want %+v", read, err, written)
	}
	read.WorkBranch = "work"
	if read.SelectedBranch() != "work" {
		t.Fatalf("SelectedBranch with a work branch = %q", read.SelectedBranch())
	}
	b.Path = ""
	if _, err := r.WriteBinding(t.Context(), "demo", b); err != nil {
		t.Fatalf("WriteBinding(empty path): %v", err)
	}
	if _, err := r.ReadBinding(t.Context(), "demo", b.Instance); !errors.Is(err, ErrRecoveryNeeded) {
		t.Fatalf("ReadBinding(empty path) = %v, want ErrRecoveryNeeded", err)
	}
}

// TestLinkStagingPublishAndRecovery checks a link staging is refused when
// already linked or without a repository, is discarded cleanly, and is removed
// by the recovery when its run was interrupted.
func TestLinkStagingPublishAndRecovery(t *testing.T) {
	r, dir, _ := linkedFixture(t)
	if _, err := r.NewLinkStaging(t.Context(), "demo"); !errors.Is(err, ErrAlreadyLinked) {
		t.Fatalf("second link = %v, want ErrAlreadyLinked", err)
	}

	other, otherSrc := sourceFixture(t)
	instance, _ := other.EnsureInstance(t.Context(), "demo")
	binding := Binding{Instance: instance, Path: "p", BaseBranch: "main"}
	st, err := other.NewLinkStaging(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	// Publishing without a repository in the staging is refused.
	if _, err := st.Publish(t.Context(), other, "demo", binding, RemoteState{}); err == nil {
		t.Fatal("published a staging without a repository")
	}
	st.Discard()
	if _, err := os.Stat(st.path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("Discard left the staging")
	}
	// An interrupted link: the recovery removes its staging, download included,
	// and the scenario can be linked again.
	left, err := other.NewLinkStaging(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	writeNested(t, filepath.Join(left.RepositoryDir(), "HEAD"), "ref: refs/heads/main\n")
	writeFile(t, left.PackPath(), "PACK")
	if err := other.RecoverLocal(t.Context(), "demo", testStores); err != nil {
		t.Fatalf("RecoverLocal: %v", err)
	}
	if _, err := os.Stat(left.path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the link staging survived recovery")
	}
	// Two links at once: the second to publish finds the first's area.
	first, err := other.NewLinkStaging(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	second, err := other.NewLinkStaging(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	mustMkdir(t, first.RepositoryDir())
	mustMkdir(t, second.RepositoryDir())
	if _, err := first.Publish(t.Context(), other, "demo", binding, RemoteState{}); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if _, err := second.Publish(t.Context(), other, "demo", binding, RemoteState{}); !errors.Is(err, ErrAlreadyLinked) {
		t.Fatalf("publishing over a linked scenario = %v, want ErrAlreadyLinked", err)
	}
	if _, err := other.ReadBinding(t.Context(), "demo", instance); err != nil {
		t.Fatalf("binding after publishing: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(filepath.Dir(otherSrc), gitRel)); len(entries) != 2 {
		t.Fatalf("git/ holds %v, want the repository and the binding", entries)
	}

	// A leftover staged binding write is dropped too.
	writeFile(t, filepath.Join(dir, gitRel, ".tmp-binding.json-1"), "{}")
	if err := r.RecoverLocal(t.Context(), "demo", testStores); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, gitRel, ".tmp-binding.json-1")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("staged binding survived recovery")
	}
}

// TestImportStaging checks an import staging publishes with its binding and
// remote state, and refuses a taken or invalid id, an invalid scenario, a
// missing repository and an incomplete remote, leaving nothing behind.
func TestImportStaging(t *testing.T) {
	root := t.TempDir()
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	// stage fills a staging the way an import does, outside any lock.
	stage := func(id, descriptor string, withRepo bool) *ImportStaging {
		t.Helper()
		is, err := r.NewImportStaging(t.Context(), id, false)
		if err != nil {
			t.Fatalf("NewImportStaging(%s, false): %v", id, err)
		}
		writeNested(t, filepath.Join(is.SrcDir(), "scenario.yaml"), descriptor)
		if withRepo {
			writeNested(t, filepath.Join(is.RepositoryDir(), "HEAD"), "ref: refs/heads/main\n")
		}
		writeFile(t, is.PackPath(), "PACK")
		return is
	}
	is := stage("fresh", "id: fresh\nnodes: []\n", true)
	remote := Remote{Provider: RemoteProvider, Base: RemoteRepository{ID: 5, Owner: "org", Name: "s"}}
	published, err := is.Publish(t.Context(), r, "fresh", Binding{Path: "scenarios/fresh", BaseBranch: "main", Remote: remote}, RemoteState{VerifiedAt: time.Unix(1_700_000_000, 0).UTC()})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	instance, err := r.EnsureInstance(t.Context(), "fresh")
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.ReadBinding(t.Context(), "fresh", instance)
	if err != nil || b.Path != "scenarios/fresh" || b.Remote != remote || b.Instance != instance || b != published {
		t.Fatalf("binding after import = %+v, %v", b, err)
	}
	if st, err := r.ReadRemoteState(t.Context(), "fresh", instance, remote); err != nil || st.VerifiedAt.IsZero() {
		t.Fatalf("remote state after import = %+v, %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(root, "fresh", localTmpRel, incomingPackName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the downloaded pack was published with the scenario: %v", err)
	}
	if _, err := r.NewImportStaging(t.Context(), "fresh", false); !errors.Is(err, ErrExists) {
		t.Fatalf("staging a taken id = %v, want ErrExists", err)
	}
	// The id taken while the staging filled: publication refused, nothing left.
	late := stage("late", "id: late\nnodes: []\n", true)
	writeNested(t, filepath.Join(root, "late", srcRel, "scenario.yaml"), "id: late\nnodes: []\n")
	if _, err := late.Publish(t.Context(), r, "late", Binding{Path: "s/late", BaseBranch: "main"}, RemoteState{}); !errors.Is(err, ErrExists) {
		t.Fatalf("publishing over a taken id = %v, want ErrExists", err)
	}
	late.Discard()
	// An invalid tree, a missing repository, an incomplete remote: refused.
	broken := stage("broken", "not: [valid", true)
	if _, err := broken.Publish(t.Context(), r, "broken", Binding{Path: "s/b", BaseBranch: "main"}, RemoteState{}); err == nil {
		t.Fatal("invalid scenario imported")
	}
	broken.Discard()
	norepo := stage("norepo", "id: norepo\nnodes: []\n", false)
	if _, err := norepo.Publish(t.Context(), r, "norepo", Binding{Path: "s/n", BaseBranch: "main"}, RemoteState{}); err == nil {
		t.Fatal("import without a repository accepted")
	}
	norepo.Discard()
	partial := stage("partial", "id: partial\nnodes: []\n", true)
	if _, err := partial.Publish(t.Context(), r, "partial", Binding{Path: "s/p", BaseBranch: "main", Remote: Remote{Base: RemoteRepository{ID: 1}}}, RemoteState{}); err == nil {
		t.Fatal("import with an incomplete remote accepted")
	}
	partial.Discard()
	if err := os.RemoveAll(filepath.Join(root, "late")); err != nil {
		t.Fatal(err)
	}
	ids, _ := r.IDs(t.Context())
	if strings.Join(ids, ",") != "fresh" {
		t.Fatalf("IDs after failed imports = %v", ids)
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 {
		t.Fatalf("scenarios root holds %d entries, want only fresh: %v", len(entries), entries)
	}
	if _, err := r.NewImportStaging(t.Context(), "../x", false); err == nil {
		t.Fatal("invalid id accepted")
	}
}

// realStore replaces the fixture's placeholder repository with a real bare
// store holding two commits, c1 and c2, and branch work at c1.
func realStore(t *testing.T, dir string) (string, string) {
	t.Helper()
	path := filepath.Join(dir, gitRepositoryRel)
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	s, err := gitstore.Init(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	sig := gitstore.Signature{Name: "T", Email: "t@example.org", When: time.Unix(1_700_000_000, 0)}
	tree, err := s.ReplaceSubtree("", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	c1, err := s.WriteCommit(tree, nil, sig, "one")
	if err != nil {
		t.Fatal(err)
	}
	c2, err := s.WriteCommit(tree, []string{c1}, sig, "two")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateBranch("work", c1); err != nil {
		t.Fatal(err)
	}
	return c1, c2
}

// branchAt reads branch of the store at the fixture's repository.
func branchAt(t *testing.T, dir, branch string) string {
	t.Helper()
	s, err := gitstore.Open(t.Context(), filepath.Join(dir, gitRepositoryRel))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	h, err := s.Branch(branch)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// gitStores opens private stores with the Git adapter, as the composition
// root does.
type gitStores struct{}

// Open opens the bare store at path.
func (gitStores) Open(ctx context.Context, path string) (vcs.Store, error) {
	s, err := gitstore.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// testStores is the store opener the recovery tests replay branch moves
// through.
var testStores vcs.StoreOpener = gitStores{}

// TestUnlinkKeepsTheScenarioAndTrashesACopy checks an unlink leaves the
// sources, the secrets, the identity and the runs, and that the trash gives the
// scenario back linked, without its runs.
func TestUnlinkKeepsTheScenarioAndTrashesACopy(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scenarios")
	writeClearScenario(t, root)
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	dir := filepath.Join(root, "demo")
	if err := r.SealSource(t.Context(), "demo"); err != nil {
		t.Fatal(err)
	}
	instance, err := r.EnsureInstance(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Unlink(t.Context(), "demo"); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("Unlink of an unlinked scenario = %v, want ErrNotLinked", err)
	}
	st, err := r.NewLinkStaging(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	mustMkdir(t, st.RepositoryDir())
	binding, err := st.Publish(t.Context(), r, "demo", Binding{Instance: instance, Path: "p", BaseBranch: "main"}, RemoteState{})
	if err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(dir, srcRel, "files", "tool.sh")
	writeNested(t, tool, "#!/bin/sh\n")
	if err := os.Chmod(tool, 0o755); err != nil {
		t.Fatal(err)
	}
	writeNested(t, filepath.Join(dir, "var", "runs", "r1", "log"), "run")
	if err := syscall.Mkfifo(filepath.Join(dir, srcRel, "files", "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := r.ScanSource(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}

	if err := r.Unlink(t.Context(), "demo"); err != nil {
		t.Fatalf("Unlink: %v", err)
	}
	if after, err := r.ScanSource(t.Context(), "demo"); err != nil || !slices.Equal(after, before) {
		t.Fatalf("sources after the unlink = %+v, %v; want %+v", after, err, before)
	}
	if _, err := r.ReadBinding(t.Context(), "demo", instance); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("binding after the unlink = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "var", "runs", "r1", "log")); err != nil {
		t.Fatalf("the runs went: %v", err)
	}
	assertSecretsLoad(t, r, "demo")
	if left, _ := os.ReadDir(filepath.Join(dir, localTmpRel)); len(left) != 0 {
		t.Fatalf("the unlink left %v", left)
	}

	list, err := r.ListTrash(t.Context())
	if err != nil || len(list) != 1 || list[0].Scenario != "demo" {
		t.Fatalf("trash = %+v, %v", list, err)
	}
	if err := r.RestoreTrashed(t.Context(), list[0].Name, "back"); err != nil {
		t.Fatal(err)
	}
	if again, err := r.EnsureInstance(t.Context(), "back"); err != nil || again != instance {
		t.Fatalf("restored identity = %q, %v", again, err)
	}
	if read, err := r.ReadBinding(t.Context(), "back", instance); err != nil || read != binding {
		t.Fatalf("restored binding = %+v, %v; want %+v", read, err, binding)
	}
	assertSecretsLoad(t, r, "back")
	if info, err := os.Stat(filepath.Join(root, "back", secretsRel)); err != nil || info.Mode().Perm() != secretPerm {
		t.Fatalf("restored secrets = %v, %v; want the owner alone to read them", info, err)
	}
	if info, err := os.Stat(filepath.Join(root, "back", srcRel, "files", "tool.sh")); err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("restored script = %v, %v; want it executable", info, err)
	}
	if info, err := os.Lstat(filepath.Join(root, "back", srcRel, "files", "pipe")); err != nil || info.Mode().Type() != fs.ModeNamedPipe {
		t.Fatalf("restored pipe = %v, %v", info, err)
	}
	if info, err := os.Stat(filepath.Join(root, "back")); err != nil || info.Mode().Perm() != dirPerm {
		t.Fatalf("restored directory = %v, %v; want the permissions of a scenario's", info, err)
	}
	if _, err := os.Stat(filepath.Join(root, "back", "var")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the restored scenario has runs: %v", err)
	}
}

// TestAFailedUnlinkChangesNothing checks a scenario that cannot be copied or
// moved to the trash stays linked, and the trash as it was.
func TestAFailedUnlinkChangesNothing(t *testing.T) {
	r, dir, b := linkedFixture(t)
	trash, err := r.trashDir()
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, trash, "a file in the way")
	if err := r.Unlink(t.Context(), "demo"); err == nil {
		t.Fatal("Unlink without a trash succeeded")
	}
	if err := os.Remove(trash); err != nil {
		t.Fatal(err)
	}
	restore := chmodRestore(t, filepath.Join(dir, srcRel, "files"), 0)
	if err := r.Unlink(t.Context(), "demo"); err == nil {
		t.Fatal("Unlink with unreadable sources succeeded")
	}
	restore()
	// The Git area cannot leave the scenario: the last step fails.
	restore = chmodRestore(t, filepath.Join(dir, localRel), 0o500)
	if err := r.Unlink(t.Context(), "demo"); err == nil {
		t.Fatal("Unlink of a Git area that cannot move succeeded")
	}
	restore()
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.Unlink(cancelled, "demo"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Unlink = %v", err)
	}
	if left, err := os.ReadDir(filepath.Join(dir, localTmpRel)); err != nil || len(left) != 0 {
		t.Fatalf("the failed unlinks left %v, %v", left, err)
	}
	if read, err := r.ReadBinding(t.Context(), "demo", b.Instance); err != nil || read != b {
		t.Fatalf("binding = %+v, %v; want it unchanged", read, err)
	}
	if list, err := r.ListTrash(t.Context()); err != nil || len(list) != 0 {
		t.Fatalf("trash = %+v, %v", list, err)
	}
}

// TestUnlinkReportsOtherFailures checks Unlink reports ErrNotLinked only for a
// missing Git area, and any other failure as itself.
func TestUnlinkReportsOtherFailures(t *testing.T) {
	r, dir, _ := linkedFixture(t)
	defer chmodRestore(t, filepath.Join(dir, localRel), 0o600)()
	if err := r.Unlink(t.Context(), "demo"); errors.Is(err, ErrNotLinked) || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("Unlink = %v, want the permission error", err)
	}
}

// TestImportStagingDir checks the staging's directory holds its src/.
func TestImportStagingDir(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir(), nil)
	is, err := r.NewImportStaging(t.Context(), "demo", false)
	if err != nil {
		t.Fatalf("NewImportStaging: %v", err)
	}
	if filepath.Dir(is.SrcDir()) != is.Dir() {
		t.Fatalf("SrcDir %q is not under Dir %q", is.SrcDir(), is.Dir())
	}
}
