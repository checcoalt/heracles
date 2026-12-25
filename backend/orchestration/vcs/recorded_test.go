package vcs

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/orchestration/sources"
	"heracles/backend/schema"
)

// clearYAML is the shared repository's descriptor with a password in clear,
// written by hand: Heracles would lay it out differently.
const clearYAML = "id: plant\n# written by hand\nnodes:\n  - {name: a, image: box:1, env: [\"PASSWORD=s3cret\"]}\n"

// importClear imports as plant a repository whose descriptor holds a password.
func (f *fixture) importClear() {
	f.t.Helper()
	files := maps.Clone(repoFiles)
	files["scenarios/plant/src/scenario.yaml"] = clearYAML
	path, _ := f.bareSource("clear.git", files)
	f.importPlant("plant", path)
}

// savePassword saves plant's node a with password, "" for none, as the
// canvas does.
func (f *fixture) savePassword(password string) {
	f.t.Helper()
	sc, err := f.repo.Load(f.t.Context(), "plant")
	if err != nil {
		f.t.Fatal(err)
	}
	sc.Nodes[0].Env = nil
	if password != "" {
		sc.Nodes[0].Env = []string{"PASSWORD=" + password}
	}
	if err := f.repo.SaveTopology(f.t.Context(), "plant", sc.Topology); err != nil {
		f.t.Fatal(err)
	}
}

// password is the one plant's node a loads with.
func (f *fixture) password() string {
	f.t.Helper()
	sc, err := f.repo.Load(f.t.Context(), "plant")
	if err != nil {
		f.t.Fatal(err)
	}
	return strings.Join(sc.Nodes[0].Env, " ")
}

// commitAll commits plant's changes, with its secrets when asked.
func (f *fixture) commitAll(includeSecrets bool) CommitInfo {
	f.t.Helper()
	st := f.status("plant")
	prep, err := f.svc.PrepareCommit(f.t.Context(), "plant", st.Revision, st.Binding.State, includeSecrets)
	if err != nil {
		f.t.Fatalf("PrepareCommit: %v", err)
	}
	res, err := f.svc.Commit(f.t.Context(), "plant", prep.ID, "work")
	if err != nil {
		f.t.Fatalf("Commit: %v", err)
	}
	return res
}

// switchTo switches plant to branch.
func (f *fixture) switchTo(branch string) {
	f.t.Helper()
	st := f.status("plant")
	if _, err := f.svc.SwitchBranch(f.t.Context(), "plant", st.Revision, st.Binding.State, branch); err != nil {
		f.t.Fatalf("SwitchBranch(%s): %v", branch, err)
	}
}

// TestAPasswordBelongsToItsBranch checks each branch keeps its own value of the
// same field through saves on the others, and that a new branch starts with the
// values of the one it leaves.
func TestAPasswordBelongsToItsBranch(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.savePassword("main-pw")
	f.commitAll(false)
	f.workBranch("plant", "feature")
	if got := f.password(); got != "PASSWORD=main-pw" {
		t.Fatalf("env on a new branch = %q, want main's", got)
	}
	f.savePassword("feature-pw")

	f.switchTo("main")
	if got := f.password(); got != "PASSWORD=main-pw" {
		t.Fatalf("env back on main = %q", got)
	}
	// A save that has no password, and one that touches none.
	f.savePassword("")
	f.commitAll(false)
	if err := f.repo.SaveMetadata(t.Context(), "plant", "about", ""); err != nil {
		t.Fatal(err)
	}
	f.commitAll(false)
	f.switchTo("feature")
	if got := f.password(); got != "PASSWORD=feature-pw" {
		t.Fatalf("env back on feature = %q", got)
	}
	secrets := filepath.Join(f.root, "plant", ".heracles", "git", "branch-secrets.json")
	if info, err := os.Stat(secrets); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the other branches' secrets = %v, %v; want the owner alone to read them", info, err)
	}
	// An unlink keeps the values of the branch checked out.
	if err := f.svc.UnlinkScenario(t.Context(), "plant", f.status("plant").Revision); err != nil {
		t.Fatal(err)
	}
	if got := f.password(); got != "PASSWORD=feature-pw" {
		t.Fatalf("env after the unlink = %q", got)
	}
}

// TestAPasswordRemovedBeforeABranchIsKeptForTheBranchLeft checks work begun on
// main and moved to a new branch takes no password from main, whose commit
// still names its field.
func TestAPasswordRemovedBeforeABranchIsKeptForTheBranchLeft(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.savePassword("main-pw")
	f.commitAll(false)
	f.savePassword("")
	f.workBranch("plant", "feature")
	f.commitAll(false)
	f.switchTo("main")
	if got := f.password(); got != "PASSWORD=main-pw" {
		t.Fatalf("env back on main = %q", got)
	}
}

// TestASwitchSealsWhatTheBranchHoldsInClear checks the passwords of a commit
// made with secrets go to the store when its branch is checked out, and leave
// those of the branch left alone.
func TestASwitchSealsWhatTheBranchHoldsInClear(t *testing.T) {
	f := newFixture(t)
	f.importClear()
	f.workBranch("plant", "feature")
	f.savePassword("feature-pw")
	f.commitAll(false)
	f.switchTo("main")
	data, err := os.ReadFile(f.src("plant", "scenario.yaml"))
	if err != nil || strings.Contains(string(data), "s3cret") {
		t.Fatalf("descriptor on main = %q, %v; want it sealed", data, err)
	}
	if st := f.status("plant"); f.password() != "PASSWORD=s3cret" || len(st.Changes) != 0 {
		t.Fatalf("main has %q and changes %+v", f.password(), st.Changes)
	}
	f.switchTo("feature")
	if got := f.password(); got != "PASSWORD=feature-pw" {
		t.Fatalf("env back on feature = %q", got)
	}
}

// TestAPullSealsWhatItBrings checks a pull of a descriptor with a password in
// clear stores the password, and the next pull of a sealed one keeps it.
func TestAPullSealsWhatItBrings(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	r.importPlant("plant")
	bring := func(yaml string) {
		t.Helper()
		next := r.advance("owner", "trunk", "scenarios/plant/src", map[string]string{"scenario.yaml": yaml})
		st := r.fetch("plant")
		if _, err := r.svc.UpdateFromBase(t.Context(), "plant", UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: st.Current.Hash, ExpectedTarget: next}); err != nil {
			t.Fatalf("UpdateFromBase: %v", err)
		}
		data, err := os.ReadFile(r.src("plant", "scenario.yaml"))
		if err != nil || strings.Contains(string(data), "s3cret") {
			t.Fatalf("descriptor = %q, %v; want it sealed", data, err)
		}
		if got := r.password(); got != "PASSWORD=s3cret" || len(r.status("plant").Changes) != 0 {
			t.Fatalf("env = %q, changes %+v", got, r.status("plant").Changes)
		}
	}
	bring(clearYAML)
	bring(strings.Replace(clearYAML, "s3cret", schema.RedactedSecret, 1))
}

// TestAnOutsideEditOfTheDescriptorIsAChange checks a comment added to a
// scenario committed with its passwords is not taken for the committed file, so
// a switch cannot drop it.
func TestAnOutsideEditOfTheDescriptorIsAChange(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	f.savePassword("s3cret")
	f.commitAll(true)
	data, err := os.ReadFile(f.src("plant", "scenario.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, f.src("plant", "scenario.yaml"), "# notes\n"+string(data))
	st := f.status("plant")
	if len(st.Changes) != 1 {
		t.Fatalf("changes = %+v, want the descriptor", st.Changes)
	}
	if _, err := f.svc.SwitchBranch(t.Context(), "plant", st.Revision, st.Binding.State, "main"); !errors.Is(err, ErrDirtySources) {
		t.Fatalf("SwitchBranch = %v, want ErrDirtySources", err)
	}
}

// TestACancelledReviewStoresNoPassword checks a review with secrets writes them
// only when it is committed, and then exactly as reviewed.
func TestACancelledReviewStoresNoPassword(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.savePassword("s3cret")
	published, err := f.repo.PublishedFiles("plant", true)
	if err != nil {
		t.Fatal(err)
	}
	revealed := string(published["scenario.yaml"])
	hash, err := domainvcs.HashBlob(strings.NewReader(revealed), int64(len(revealed)))
	if err != nil {
		t.Fatal(err)
	}
	stored := func() bool {
		t.Helper()
		has, err := f.openStore("plant").HasObject(hash)
		if err != nil {
			t.Fatal(err)
		}
		return has
	}
	st := f.status("plant")
	prep, err := f.svc.PrepareCommit(t.Context(), "plant", st.Revision, st.Binding.State, true)
	if err != nil {
		t.Fatal(err)
	}
	if patch := patchOf(prep, "scenario.yaml"); !strings.Contains(patch, "s3cret") {
		t.Fatalf("patch = %q, want the password reviewed", patch)
	}
	if stored() {
		t.Fatal("the review stored the password")
	}
	f.savePassword("changed after the review")
	if _, err := f.svc.Commit(t.Context(), "plant", prep.ID, "msg"); err != nil {
		t.Fatal(err)
	}
	if !stored() {
		t.Fatal("the commit does not hold what was reviewed")
	}
}

// TestASwitchSucceedsWhenTheOldSourcesCannotBeRemoved checks sources left over
// by a switch neither fail it nor block the scenario, in this process or the
// next.
func TestASwitchSucceedsWhenTheOldSourcesCannotBeRemoved(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	if err := os.Chmod(f.src("plant", "files"), 0o500); err != nil { // #nosec G302 -- read-only on purpose
		t.Fatal(err)
	}
	t.Cleanup(func() {
		left, _ := filepath.Glob(filepath.Join(f.root, "plant", ".heracles", "git", "transactions", "*", "src.old", "files"))
		for _, dir := range left {
			_ = os.Chmod(dir, 0o700) // #nosec G302 -- so the test's directory can go
		}
	})
	f.switchTo("main")
	f.switchTo("feature")
	want := f.status("plant").Binding
	coord, err := sources.New(t.Context(), f.repo, gitOpener{}, discardLogger, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	next := New(f.cfg, discardLogger, f.running, coord, gitOpener{}, nil)
	if st, err := next.Status(t.Context(), "plant"); err != nil || st.Binding != want {
		t.Fatalf("status after a restart = %+v, %v; want the binding %+v", st, err, want)
	}
}

// TestAReviewSharesItsLimits checks the size and the time of a diff are those of
// the whole review, not of each file.
func TestAReviewSharesItsLimits(t *testing.T) {
	reasons := func(t *testing.T, set func(f *fixture)) []string {
		t.Helper()
		f := newFixture(t)
		path, _ := f.bareSource("lab.git", repoFiles)
		f.importPlant("plant", path)
		set(f)
		writeFile(t, f.src("plant", "files/a.txt"), strings.Repeat("a\n", 100))
		writeFile(t, f.src("plant", "files/b.txt"), strings.Repeat("b\n", 100))
		prep, err := f.prepare("plant")
		if err != nil {
			t.Fatal(err)
		}
		return []string{prep.Changes[0].NoPatch, prep.Changes[1].NoPatch}
	}
	if got := reasons(t, func(f *fixture) { f.cfg.VCS.DiffMaxBytes = 600 }); !slices.Equal(got, []string{"", domainvcs.PatchTooLarge}) {
		t.Errorf("over the size together: %q", got)
	}
	if got := reasons(t, func(f *fixture) { f.cfg.VCS.DiffTimeout = 1 }); !slices.Equal(got, []string{domainvcs.PatchTooLarge, domainvcs.PatchTooLarge}) {
		t.Errorf("with no time left: %q", got)
	}
}

// TestACommitWithSecretsLeavesTheScenarioClean checks a commit that records
// the passwords leaves nothing to commit, so a switch goes through, and a
// password changed afterwards is a change.
func TestACommitWithSecretsLeavesTheScenarioClean(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	f.savePassword("s3cret")
	f.commitAll(true)

	if st := f.status("plant"); len(st.Changes) != 0 {
		t.Fatalf("changes after a commit with secrets = %+v", st.Changes)
	}
	if p, err := f.provenance(t.Context(), "plant"); err != nil || !p.Clean {
		t.Fatalf("provenance = %+v, %v; want clean", p, err)
	}
	f.savePassword("changed")
	if st := f.status("plant"); len(st.Changes) != 1 || st.Changes[0].Path != "scenario.yaml" {
		t.Fatalf("changes after another password = %+v, want the descriptor", st.Changes)
	}
	f.savePassword("s3cret")
	f.switchTo("main")
}

// TestStatusOfABrokenDescriptor checks a descriptor that does not decode is a
// change like any other, and hides no other file's.
func TestStatusOfABrokenDescriptor(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	writeFile(t, f.src("plant", "scenario.yaml"), "nodes: [\n")
	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	if st := f.status("plant"); len(st.Changes) != 2 {
		t.Fatalf("changes = %+v, want both files", st.Changes)
	}
	if _, err := f.svc.DiffFile(t.Context(), "plant", "files/run.py"); err != nil {
		t.Fatalf("DiffFile beside a broken descriptor = %v", err)
	}
}

// TestAnImportSealsThePasswords checks a scenario imported from Git keeps its
// passwords out of src/, still loads with them, and is as committed.
func TestAnImportSealsThePasswords(t *testing.T) {
	f := newFixture(t)
	f.importClear()
	data, err := os.ReadFile(f.src("plant", "scenario.yaml"))
	if err != nil || strings.Contains(string(data), "s3cret") || !strings.Contains(string(data), schema.RedactedSecret) {
		t.Fatalf("imported descriptor = %q, %v; want the placeholder", data, err)
	}
	if got := f.password(); got != "PASSWORD=s3cret" {
		t.Fatalf("env = %q, want the password", got)
	}
	if st := f.status("plant"); len(st.Changes) != 0 {
		t.Fatalf("changes after the import = %+v", st.Changes)
	}
}

// TestASealedCommitStoresNoPassword checks the Git area never holds the clear
// descriptor of a commit made without secrets.
func TestASealedCommitStoresNoPassword(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	writeFile(t, f.src("plant", "scenario.yaml"), clearYAML)
	f.commitAll(false)
	hash, err := domainvcs.HashBlob(strings.NewReader(clearYAML), int64(len(clearYAML)))
	if err != nil {
		t.Fatal(err)
	}
	store := f.openStore("plant")
	defer func() { _ = store.Close() }()
	if stored, err := store.HasObject(hash); err != nil || stored {
		t.Fatalf("the clear descriptor is in the Git area: %v, %v", stored, err)
	}
}

// TestALinkComparesWhatACommitRecords checks a scenario links to the path that
// holds it with its passwords in clear, and that the link seals its own.
func TestALinkComparesWhatACommitRecords(t *testing.T) {
	f := newFixture(t)
	files := maps.Clone(repoFiles)
	files["scenarios/plant/src/scenario.yaml"] = clearYAML
	path, _ := f.bareSource("clear.git", files)
	for rel, content := range files {
		if sub, ok := strings.CutPrefix(rel, "scenarios/plant/src/"); ok {
			writeFile(t, f.src("plant", sub), content)
		}
	}
	if err := os.Chmod(f.src("plant", "files/tool.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := f.repo.SealSource(t.Context(), "plant"); err != nil {
		t.Fatal(err)
	}
	req := LinkRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/plant"}
	res, err := f.svc.LinkScenario(t.Context(), "plant", f.status("plant").Revision, req)
	if err != nil {
		t.Fatalf("LinkScenario of the sealed scenario = %v", err)
	}
	if st := f.status("plant"); len(st.Changes) != 0 || st.Revision != res.Revision {
		t.Fatalf("status after the link = %+v", st)
	}

	writeFile(t, f.src("other", "scenario.yaml"), strings.Replace(clearYAML, "id: plant", "id: other", 1))
	req.ScenarioPath = "scenarios/other"
	res, err = f.svc.LinkScenario(t.Context(), "other", f.status("other").Revision, req)
	if err != nil {
		t.Fatalf("LinkScenario at a new path = %v", err)
	}
	data, err := os.ReadFile(f.src("other", "scenario.yaml"))
	if err != nil || strings.Contains(string(data), "s3cret") || f.status("other").Revision != res.Revision {
		t.Fatalf("linked descriptor = %q, %v; want it sealed at revision %s", data, err, res.Revision)
	}
}

// TestALinkRefusesAPathWhereAFileLies checks a folder that cannot hold the
// scenario is refused at once, not by the first commit.
func TestALinkRefusesAPathWhereAFileLies(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", map[string]string{"scenarios/x/src": "a file\n", "scenarios/y": "a file\n"})
	writeFile(t, f.src("local", "scenario.yaml"), "id: local\nnodes: []\n")
	for _, at := range []string{"scenarios/x", "scenarios/y"} {
		_, err := f.svc.LinkScenario(t.Context(), "local", f.status("local").Revision, LinkRequest{RepositoryPath: path, Branch: "main", ScenarioPath: at})
		if !errors.Is(err, ErrInvalidScenarioPath) {
			t.Fatalf("link at %s = %v, want ErrInvalidScenarioPath", at, err)
		}
	}
	if f.status("local").Linked {
		t.Fatal("a refused link left a binding")
	}
}

// TestAWriteOfTheGitAreaSucceedsBesideAnEdit checks a branch creation that
// went through says so when a source file changes while it runs.
func TestAWriteOfTheGitAreaSucceedsBesideAnEdit(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	st := f.status("plant")
	hooks := f.hook()
	hooks.onBranch = func(string) {
		hooks.onBranch = nil
		writeFile(t, f.src("plant", "files/run.py"), "print('edited outside')\n")
	}
	if _, err := f.svc.CreateBranch(t.Context(), "plant", st.Binding.State, "feature"); err != nil {
		t.Fatalf("CreateBranch = %v", err)
	}
	if got := f.status("plant").Binding.WorkBranch; got != "feature" {
		t.Fatalf("work branch = %q", got)
	}
}

// TestAMissingRepositoryIsNotAnUnlinkedScenario checks a binding whose
// repository is gone has an error of its own.
func TestAMissingRepositoryIsNotAnUnlinkedScenario(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	if err := os.RemoveAll(filepath.Join(f.root, "plant", ".heracles", "git", "repository.git")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Status(t.Context(), "plant"); !errors.Is(err, ErrRepositoryMissing) || errors.Is(err, ErrNotLinked) {
		t.Fatalf("Status = %v, want ErrRepositoryMissing", err)
	}
}

// TestAReviewReplacesTheOneBeforeIt checks a review can be closed and opened
// any number of times: the newest is the one that commits.
func TestAReviewReplacesTheOneBeforeIt(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	var ids []string
	for range 9 {
		prep, err := f.prepare("plant")
		if err != nil {
			t.Fatalf("review %d = %v", len(ids)+1, err)
		}
		ids = append(ids, prep.ID)
	}
	if _, err := f.svc.Commit(context.Background(), "plant", ids[0], "old"); !errors.Is(err, ErrPreparationExpired) {
		t.Fatalf("commit of a replaced review = %v", err)
	}
	if _, err := f.svc.Commit(context.Background(), "plant", ids[8], "new"); err != nil {
		t.Fatalf("commit of the newest review = %v", err)
	}
}

// TestInspectRemovalCountsTheCommitsOfALocalBase checks commits made on the
// base branch of a scenario linked to a local repository are reported.
func TestInspectRemovalCountsTheCommitsOfALocalBase(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.commitNote()
	if rep := f.inspect("plant"); len(rep.Branches) != 1 || rep.Branches[0].Unpublished != 1 {
		t.Fatalf("branches = %+v, want one commit only here", rep.Branches)
	}
}

// TestStatusListsTheBranchesAndTheHistory checks what the status says GitHub
// has: a branch pushed and left, with its commits, and not the newer ones.
func TestStatusListsTheBranchesAndTheHistory(t *testing.T) {
	r := newRemovalFixture(t)
	st := r.status("alpha")
	if want := []Branch{{"side", false}, {"trunk", true}, {"work", true}}; !slices.Equal(st.Branches, want) {
		t.Fatalf("branches = %+v, want %+v", st.Branches, want)
	}
	published := map[string]bool{}
	for _, c := range st.History {
		published[c.Hash] = c.Published
	}
	if want := map[string]bool{r.side: false, r.work: false, r.pushed: true, r.seed: true}; !maps.Equal(published, want) || st.HistoryMore {
		t.Fatalf("published = %v, want %v", published, want)
	}
	// The history read is kept, until a reference moves.
	r.push(r.side)
	if st = r.status("alpha"); !st.History[0].Published || !st.Branches[0].OnGitHub {
		t.Fatalf("after the push: %+v, %+v", st.Branches, st.History)
	}
	r.cfg.VCS.HistoryPageSize = 2
	r.commitEdit("alpha", "print('side 2')\n")
	if st = r.status("alpha"); len(st.History) != 2 || !st.HistoryMore || st.History[0].Published {
		t.Fatalf("a page of the history = %+v, more %v", st.History, st.HistoryMore)
	}
}

// TestInspectRepositoryFindsWhatARequestMayName checks a root that is a
// repository is listed, a root named twice counts once, one that cannot be read
// is an error, and a cancelled call stops.
func TestInspectRepositoryFindsWhatARequestMayName(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.cfg.VCS.LocalRepositoryRoots = []string{f.repos, path, f.repos}
	info, err := f.svc.InspectRepository(t.Context(), "")
	if err != nil || !slices.Equal(info.Roots, []string{f.repos, path}) || !slices.Equal(info.Repositories, []string{path}) {
		t.Fatalf("InspectRepository = %+v, %v", info, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := f.svc.InspectRepository(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled InspectRepository = %v", err)
	}
	f.cfg.VCS.LocalRepositoryRoots = []string{filepath.Join(path, "HEAD")}
	if _, err := f.svc.InspectRepository(t.Context(), ""); err == nil {
		t.Fatal("a root that cannot be read was taken for an empty one")
	}
}
