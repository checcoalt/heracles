package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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
	r, srcDir, _ := sourceFixture(t)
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
	other, _, _ := sourceFixture(t)
	if _, err := other.ReadBinding(t.Context(), "demo", "x"); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("unlinked ReadBinding = %v", err)
	}
	if _, err := other.WriteBinding(t.Context(), "demo", Binding{}); !errors.Is(err, ErrNotLinked) {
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
// already linked or without a repository, is discarded cleanly, and publishes
// over leftover scaffolding.
func TestLinkStagingPublishAndRecovery(t *testing.T) {
	r, dir, _ := linkedFixture(t)
	if _, err := r.NewLinkStaging(t.Context(), "demo"); !errors.Is(err, ErrAlreadyLinked) {
		t.Fatalf("second link = %v, want ErrAlreadyLinked", err)
	}

	other, otherSrc, _ := sourceFixture(t)
	instance, _ := other.EnsureInstance(t.Context(), "demo")
	st, err := other.NewLinkStaging(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	// Publishing without a repository in the staging is refused.
	if _, err := st.Publish(t.Context(), other, "demo", Binding{Instance: instance, Path: "p", BaseBranch: "main"}, RemoteState{}); err == nil {
		t.Fatal("published a staging without a repository")
	}
	st.Discard()
	if _, err := os.Stat(st.path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("Discard left the staging")
	}

	// Empty transaction scaffolding left by a materialization of the
	// unlinked scenario does not block the link; real content does.
	scaffold, _, _ := sourceFixture(t)
	scaffoldInstance, _ := scaffold.EnsureInstance(t.Context(), "demo")
	if _, err := scaffold.MaterializeTypes(t.Context(), "demo"); err != nil {
		t.Fatal(err)
	}
	st2, err := scaffold.NewLinkStaging(t.Context(), "demo")
	if err != nil {
		t.Fatalf("NewLinkStaging over scaffolding: %v", err)
	}
	mustMkdir(t, st2.RepositoryDir())
	if _, err := st2.Publish(t.Context(), scaffold, "demo", Binding{Instance: scaffoldInstance, Path: "p", BaseBranch: "main"}, RemoteState{}); err != nil {
		t.Fatalf("Publish over scaffolding: %v", err)
	}
	if _, err := scaffold.ReadBinding(t.Context(), "demo", scaffoldInstance); err != nil {
		t.Fatalf("binding after publishing over scaffolding: %v", err)
	}

	// A marked staging an interrupted run left is removed at recovery; a
	// directory that merely looks like one is kept.
	otherDir := filepath.Dir(otherSrc)
	left := filepath.Join(otherDir, localRel, gitLinkStagingPrefix+"left")
	writeNested(t, filepath.Join(left, "repository.git", "HEAD"), "ref: refs/heads/main\n")
	writeFile(t, filepath.Join(left, stagingMarker), filepath.Base(left))
	kept := filepath.Join(otherDir, localRel, gitLinkStagingPrefix+"kept")
	writeNested(t, filepath.Join(kept, "note"), "mine")
	if err := other.RecoverLocal(t.Context(), "demo", testStores); err != nil {
		t.Fatalf("RecoverLocal: %v", err)
	}
	if _, err := os.Stat(left); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("marked link staging survived recovery")
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatal("unmarked directory was removed")
	}
	// Leftover staged binding writes and preparations are dropped too.
	writeFile(t, filepath.Join(dir, gitRel, ".tmp-binding.json-1"), "{}")
	if err := r.WritePreparation(t.Context(), "demo", "p1", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if err := r.RecoverLocal(t.Context(), "demo", testStores); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, gitRel, ".tmp-binding.json-1")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("staged binding survived recovery")
	}
	if _, err := r.ReadPreparation(t.Context(), "demo", "p1"); !errors.Is(err, ErrPreparationNotFound) {
		t.Fatalf("preparation survived recovery: %v", err)
	}
}

// TestImportStaging checks an import staging publishes with its binding and
// remote state, and refuses a taken or invalid id, an invalid scenario, a
// missing repository and an incomplete remote, leaving nothing behind.
func TestImportStaging(t *testing.T) {
	root := t.TempDir()
	r := NewRepository(root, t.TempDir(), t.TempDir())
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
		pack, err := is.PackPath()
		if err != nil {
			t.Fatal(err)
		}
		writeNested(t, pack, "PACK")
		return is
	}
	is := stage("fresh", "id: fresh\nnodes: []\n", true)
	remote := Remote{Provider: RemoteProvider, Base: RemoteRepository{ID: 5, Owner: "org", Name: "s"}}
	if err := is.Publish(t.Context(), r, "fresh", Binding{Path: "scenarios/fresh", BaseBranch: "main", Remote: remote}, RemoteState{VerifiedAt: time.Unix(1_700_000_000, 0).UTC()}); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	instance, err := r.EnsureInstance(t.Context(), "fresh")
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.ReadBinding(t.Context(), "fresh", instance)
	if err != nil || b.Path != "scenarios/fresh" || b.Remote != remote || b.Instance != instance {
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
	if err := late.Publish(t.Context(), r, "late", Binding{Path: "s/late", BaseBranch: "main"}, RemoteState{}); !errors.Is(err, ErrExists) {
		t.Fatalf("publishing over a taken id = %v, want ErrExists", err)
	}
	late.Discard()
	// An invalid tree, a missing repository, an incomplete remote: refused.
	broken := stage("broken", "not: [valid", true)
	if err := broken.Publish(t.Context(), r, "broken", Binding{Path: "s/b", BaseBranch: "main"}, RemoteState{}); err == nil {
		t.Fatal("invalid scenario imported")
	}
	broken.Discard()
	norepo := stage("norepo", "id: norepo\nnodes: []\n", false)
	if err := norepo.Publish(t.Context(), r, "norepo", Binding{Path: "s/n", BaseBranch: "main"}, RemoteState{}); err == nil {
		t.Fatal("import without a repository accepted")
	}
	norepo.Discard()
	partial := stage("partial", "id: partial\nnodes: []\n", true)
	if err := partial.Publish(t.Context(), r, "partial", Binding{Path: "s/p", BaseBranch: "main", Remote: Remote{Base: RemoteRepository{ID: 1}}}, RemoteState{}); err == nil {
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

// TestPreparations checks preparations write, read, and remove idempotently.
func TestPreparations(t *testing.T) {
	r, _, _ := linkedFixture(t)
	payload := []byte(`{"files":[]}`)
	if err := r.WritePreparation(t.Context(), "demo", "abc", payload); err != nil {
		t.Fatalf("WritePreparation: %v", err)
	}
	data, err := r.ReadPreparation(t.Context(), "demo", "abc")
	if err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("ReadPreparation = %q, %v", data, err)
	}
	if err := r.RemovePreparation(t.Context(), "demo", "abc"); err != nil {
		t.Fatal(err)
	}
	if err := r.RemovePreparation(t.Context(), "demo", "abc"); err != nil {
		t.Fatalf("removing twice = %v", err)
	}
	if _, err := r.ReadPreparation(t.Context(), "demo", "abc"); !errors.Is(err, ErrPreparationNotFound) {
		t.Fatalf("ReadPreparation after remove = %v", err)
	}
	if err := r.WritePreparation(t.Context(), "ghost", "abc", payload); err == nil {
		t.Fatal("missing scenario accepted")
	}
	// The journal is plain JSON with the documented fields.
	var j journal
	if err := json.Unmarshal([]byte(`{"format":1,"op":"materialize","state":"prepared","files":["nodes/a.yaml"]}`), &j); err != nil || j.Files[0] != "nodes/a.yaml" {
		t.Fatalf("journal decode = %+v, %v", j, err)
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

// TestRemoveGitArea checks an unlinked scenario reports ErrNotLinked and a
// linked one loses its Git area but keeps its sources.
func TestRemoveGitArea(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())
	if err := r.RemoveGitArea(t.Context(), "demo"); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("unlinked RemoveGitArea = %v, want ErrNotLinked", err)
	}
	gitDir := filepath.Join(root, "demo", gitRel)
	writeNested(t, filepath.Join(gitDir, "binding.json"), "{}")
	if err := r.RemoveGitArea(t.Context(), "demo"); err != nil {
		t.Fatalf("RemoveGitArea: %v", err)
	}
	if _, err := os.Stat(gitDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("git area survived: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "demo", "src", "scenario.yaml")); err != nil {
		t.Fatalf("sources lost: %v", err)
	}
}

// TestImportStagingDir checks the staging's directory holds its src/.
func TestImportStagingDir(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	is, err := r.NewImportStaging(t.Context(), "demo", false)
	if err != nil {
		t.Fatalf("NewImportStaging: %v", err)
	}
	if filepath.Dir(is.SrcDir()) != is.Dir() {
		t.Fatalf("SrcDir %q is not under Dir %q", is.SrcDir(), is.Dir())
	}
}

// TestRemoveGitAreaReportsOtherFailures checks RemoveGitArea reports
// ErrNotLinked only for a missing Git area, and any other failure as itself.
func TestRemoveGitAreaReportsOtherFailures(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	writeNested(t, filepath.Join(root, "demo", gitBindingRel), "{}")
	r := NewRepository(root, t.TempDir(), t.TempDir())
	defer chmodRestore(t, filepath.Join(root, "demo", localRel), 0o600)()
	err := r.RemoveGitArea(t.Context(), "demo")
	if errors.Is(err, ErrNotLinked) || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("RemoveGitArea = %v, want the permission error", err)
	}
}
