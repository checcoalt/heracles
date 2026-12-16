package storage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/adapters/gitstore"
	"heracles/backend/domain/vcs"

	"golang.org/x/sys/unix"
)

// TestMaterializeTypesIsTransactional checks MaterializeTypes copies all
// pending types and recovery completes or rolls back an interrupted one.
func TestMaterializeTypesIsTransactional(t *testing.T) {
	root := t.TempDir()
	shared := t.TempDir()
	srcDir := filepath.Join(root, "demo", "src")
	mustMkdir(t, srcDir)
	writeFile(t, filepath.Join(shared, "box.yaml"), "runtime: image\nimage: {ref: shared:latest}\n")
	writeFile(t, filepath.Join(shared, "crate.yaml"), "runtime: image\nimage: {ref: crate:latest}\n")
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "id: demo\nnodes:\n  - {name: a, type: box}\n  - {name: b, type: crate}\n")
	r := NewRepository(root, shared, t.TempDir())

	ids, err := r.MaterializeTypes(t.Context(), "demo")
	if err != nil || strings.Join(ids, ",") != "box,crate" {
		t.Fatalf("MaterializeTypes = %v, %v", ids, err)
	}
	for _, id := range ids {
		if _, err := os.Stat(filepath.Join(srcDir, "nodes", id+".yaml")); err != nil {
			t.Fatalf("%s not materialized: %v", id, err)
		}
	}
	if again, err := r.MaterializeTypes(t.Context(), "demo"); err != nil || len(again) != 0 {
		t.Fatalf("second MaterializeTypes = %v, %v", again, err)
	}
	if entries, _ := os.ReadDir(filepath.Join(root, "demo", gitTransactionsRel)); len(entries) != 0 {
		t.Fatal("a finished transaction was left behind")
	}

	// A publication that fails on the second file rolls the first back.
	tx, err := r.beginTransaction("demo", journal{Op: opMaterialize, Files: []string{"nodes/one.yaml", "nodes/two.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	writeNested(t, filepath.Join(tx.path, txFilesRel, "nodes", "one.yaml"), "one")
	writeNested(t, filepath.Join(tx.path, txFilesRel, "nodes", "two.yaml"), "two")
	writeFile(t, filepath.Join(srcDir, "nodes", "two.yaml"), "already here")
	if err := publishMaterialized(tx, true); err == nil {
		t.Fatal("colliding publication succeeded")
	}
	if _, err := os.Stat(filepath.Join(srcDir, "nodes", "one.yaml")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the first file was not rolled back")
	}
	if data, _ := os.ReadFile(filepath.Join(srcDir, "nodes", "two.yaml")); string(data) != "already here" {
		t.Fatal("the existing file was replaced")
	}
	tx.discard()
	_ = os.Remove(filepath.Join(srcDir, "nodes", "two.yaml"))

	// A crash while publishing is rolled forward by recovery; one that never
	// started publishing is rolled back.
	tx, _ = r.beginTransaction("demo", journal{Op: opMaterialize, Files: []string{"nodes/one.yaml", "nodes/two.yaml"}})
	writeNested(t, filepath.Join(tx.path, txFilesRel, "nodes", "one.yaml"), "one")
	writeNested(t, filepath.Join(tx.path, txFilesRel, "nodes", "two.yaml"), "two")
	_ = tx.markPublishing()
	// Simulate the first file having been placed (link done, staged copy still there).
	if err := os.Link(filepath.Join(tx.path, txFilesRel, "nodes", "one.yaml"), filepath.Join(srcDir, "nodes", "one.yaml")); err != nil {
		t.Fatal(err)
	}
	prepared, _ := r.beginTransaction("demo", journal{Op: opMaterialize, Files: []string{"nodes/never.yaml"}})
	writeNested(t, filepath.Join(prepared.path, txFilesRel, "nodes", "never.yaml"), "never")
	if err := r.RecoverLocal(t.Context(), "demo", testStores); err != nil {
		t.Fatalf("RecoverLocal: %v", err)
	}
	for _, name := range []string{"one.yaml", "two.yaml"} {
		if _, err := os.Stat(filepath.Join(srcDir, "nodes", name)); err != nil {
			t.Fatalf("%s not rolled forward: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(srcDir, "nodes", "never.yaml")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("a prepared transaction was published")
	}
	if entries, _ := os.ReadDir(filepath.Join(root, "demo", gitTransactionsRel)); len(entries) != 0 {
		t.Fatalf("transactions left after recovery: %d", len(entries))
	}
	// Recovery is repeatable.
	if err := r.RecoverLocal(t.Context(), "demo", testStores); err != nil {
		t.Fatal(err)
	}

	// A staged copy that differs from a file already in place cannot be
	// resolved automatically.
	tx, _ = r.beginTransaction("demo", journal{Op: opMaterialize, Files: []string{"nodes/one.yaml"}})
	writeNested(t, filepath.Join(tx.path, txFilesRel, "nodes", "one.yaml"), "different")
	_ = tx.markPublishing()
	if err := r.RecoverLocal(t.Context(), "demo", testStores); !errors.Is(err, ErrRecoveryNeeded) {
		t.Fatalf("conflicting replay = %v, want ErrRecoveryNeeded", err)
	}
}

// TestImportReplacementPublishesACompleteFreshInstance checks a replacing
// import swaps in the new scenario with a fresh identity.
func TestImportReplacementPublishesACompleteFreshInstance(t *testing.T) {
	r, dir, b := linkedFixture(t)
	writeNested(t, filepath.Join(dir, srcRel, "local.txt"), "old local work")
	st, err := r.NewImportStaging(t.Context(), "demo", true)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Discard()
	writeNested(t, filepath.Join(st.SrcDir(), "scenario.yaml"), "id: imported\nname: replacement\nnodes: []\n")
	if err := os.MkdirAll(st.RepositoryDir(), dirPerm); err != nil {
		t.Fatal(err)
	}
	if err := st.Publish(t.Context(), r, "demo", b, RemoteState{}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, srcRel, "scenario.yaml")); !strings.Contains(string(data), "replacement") {
		t.Fatalf("replacement = %q", data)
	}
	if _, err := os.Stat(filepath.Join(dir, srcRel, "local.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("old sources survived replacement")
	}
	instance, err := r.EnsureInstance(t.Context(), "demo")
	if err != nil || instance == b.Instance {
		t.Fatalf("instance = %q, %v", instance, err)
	}
	written, err := r.ReadBinding(t.Context(), "demo", instance)
	if err != nil || written.Instance != instance || written.State == b.State {
		t.Fatalf("binding = %+v, %v", written, err)
	}
	if err := r.RecoverStaging(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Dir("demo"); err != nil {
		t.Fatal("recovery removed the replacement")
	}
}

// TestImportReplacementValidationFailureKeepsTheExistingScenario checks an
// invalid replacement leaves the existing scenario untouched.
func TestImportReplacementValidationFailureKeepsTheExistingScenario(t *testing.T) {
	r, dir, b := linkedFixture(t)
	st, err := r.NewImportStaging(t.Context(), "demo", true)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Discard()
	writeNested(t, filepath.Join(st.SrcDir(), "scenario.yaml"), "invalid: [")
	if err := st.Publish(t.Context(), r, "demo", b, RemoteState{}); err == nil {
		t.Fatal("invalid replacement published")
	}
	if instance, _ := r.EnsureInstance(t.Context(), "demo"); instance != b.Instance {
		t.Fatal("failed replacement changed identity")
	}
	if _, err := os.Stat(filepath.Join(dir, srcRel, "files", "run.py")); err != nil {
		t.Fatal("failed replacement removed sources")
	}
}

// TestImportReplacementRecoveryAfterAtomicExchange checks recovery removes the
// marked backup left by a crash right after the exchange.
func TestImportReplacementRecoveryAfterAtomicExchange(t *testing.T) {
	r, dir, _ := linkedFixture(t)
	st, err := r.NewImportStaging(t.Context(), "demo", true)
	if err != nil {
		t.Fatal(err)
	}
	writeNested(t, filepath.Join(st.SrcDir(), "scenario.yaml"), "id: demo\nname: downloaded\nnodes: []\n")
	// Reproduce a process stopping immediately after the exchange, before
	// cleanup: the old instance is the marked staging, the new one is live.
	if err := writeFileAtomic(dir, filepath.Join(dir, stagingMarker), []byte(filepath.Base(st.st.path))); err != nil {
		t.Fatal(err)
	}
	if err := unix.Renameat2(unix.AT_FDCWD, st.st.path, unix.AT_FDCWD, dir, unix.RENAME_EXCHANGE); err != nil {
		t.Fatal(err)
	}
	if err := r.RecoverStaging(t.Context()); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, srcRel, "scenario.yaml")); !strings.Contains(string(data), "downloaded") {
		t.Fatalf("recovery removed the replacement: %q", data)
	}
	if _, err := os.Stat(st.st.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("old replacement staging survived recovery")
	}
	if err := r.RecoverStaging(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// TestIgnoredFilesSurviveSourceReplacementRecovery checks preserved ignored
// entries survive a replacement completed by recovery.
func TestIgnoredFilesSurviveSourceReplacementRecovery(t *testing.T) {
	r, dir, b := linkedFixture(t)
	src := filepath.Join(dir, srcRel)
	writeNested(t, filepath.Join(src, "cache", "local.txt"), "local data\n")
	if err := os.Symlink("missing", filepath.Join(src, "cache", "link")); err != nil {
		t.Fatal(err)
	}
	sr, err := r.BeginSourceReplacement(t.Context(), "demo", b, nil, testStores)
	if err != nil {
		t.Fatal(err)
	}
	writeNested(t, filepath.Join(sr.SrcDir(), "scenario.yaml"), "id: demo\nname: recovered\nnodes: []\n")
	include := func(e SourceEntry) bool { return e.Path != "cache" && !strings.HasPrefix(e.Path, "cache/") }
	if err := r.PreserveIgnored(context.Background(), "demo", sr.SrcDir(), include); err != nil {
		t.Fatal(err)
	}
	if err := sr.tx.markPublishing(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(src, filepath.Join(sr.tx.path, txSrcOldRel)); err != nil {
		t.Fatal(err)
	}
	if err := r.RecoverLocal(t.Context(), "demo", testStores); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(src, "cache", "local.txt")); string(data) != "local data\n" {
		t.Fatalf("ignored file lost in recovery: %q", data)
	}
	if target, err := os.Readlink(filepath.Join(src, "cache", "link")); err != nil || target != "missing" {
		t.Fatalf("ignored symlink lost in recovery: %q, %v", target, err)
	}
	if data, _ := os.ReadFile(filepath.Join(src, "scenario.yaml")); !strings.Contains(string(data), "recovered") {
		t.Fatalf("replacement not recovered: %q", data)
	}
}

// TestSourceReplacementCommitAndRecovery checks Commit swaps sources and
// binding, and recovery completes a replacement interrupted at each step.
func TestSourceReplacementCommitAndRecovery(t *testing.T) {
	r, dir, b := linkedFixture(t)
	srcDir := filepath.Join(dir, srcRel)
	target := b
	target.WorkBranch = "feature"
	sr, err := r.BeginSourceReplacement(t.Context(), "demo", target, nil, testStores)
	if err != nil {
		t.Fatalf("BeginSourceReplacement: %v", err)
	}
	if sr.Binding().State == "" || sr.Binding().State == b.State || sr.Binding().WorkBranch != "feature" {
		t.Fatalf("journaled binding = %+v", sr.Binding())
	}
	writeNested(t, filepath.Join(sr.SrcDir(), "scenario.yaml"), "id: demo\nname: switched\nnodes: []\n")
	if err := sr.Commit(t.Context()); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(srcDir, "scenario.yaml")); !strings.Contains(string(data), "switched") {
		t.Fatalf("sources not replaced: %q", data)
	}
	if _, err := os.Stat(filepath.Join(srcDir, "files", "run.py")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("old sources survived the replacement")
	}
	if _, err := os.Stat(filepath.Join(dir, instanceRel)); err != nil {
		t.Fatal("the instance identity was touched")
	}
	read, err := r.ReadBinding(t.Context(), "demo", b.Instance)
	if err != nil || read != sr.Binding() {
		t.Fatalf("binding after commit = %+v, %v; want %+v", read, err, sr.Binding())
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, gitTransactionsRel)); len(entries) != 0 {
		t.Fatal("finished replacement left its transaction")
	}

	// Abort leaves everything as it is.
	sr, _ = r.BeginSourceReplacement(t.Context(), "demo", target, nil, testStores)
	writeNested(t, filepath.Join(sr.SrcDir(), "scenario.yaml"), "id: demo\nname: aborted\nnodes: []\n")
	sr.Abort()
	if data, _ := os.ReadFile(filepath.Join(srcDir, "scenario.yaml")); strings.Contains(string(data), "aborted") {
		t.Fatal("aborted replacement reached src/")
	}

	// Recovery: interrupted before the swap -> rolled back; after the first
	// rename -> rolled forward; after the second rename -> binding completed.
	sr, _ = r.BeginSourceReplacement(t.Context(), "demo", target, nil, testStores)
	writeNested(t, filepath.Join(sr.SrcDir(), "scenario.yaml"), "id: demo\nname: never\nnodes: []\n")
	_ = sr.tx.markPublishing()
	if err := r.RecoverLocal(t.Context(), "demo", testStores); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(srcDir, "scenario.yaml")); strings.Contains(string(data), "never") {
		t.Fatal("a swap that never started was rolled forward")
	}

	sr, _ = r.BeginSourceReplacement(t.Context(), "demo", target, nil, testStores)
	writeNested(t, filepath.Join(sr.SrcDir(), "scenario.yaml"), "id: demo\nname: forward\nnodes: []\n")
	_ = sr.tx.markPublishing()
	if err := os.Rename(srcDir, filepath.Join(sr.tx.path, txSrcOldRel)); err != nil {
		t.Fatal(err)
	}
	if err := r.RecoverLocal(t.Context(), "demo", testStores); err != nil {
		t.Fatalf("roll-forward recovery: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(srcDir, "scenario.yaml")); !strings.Contains(string(data), "forward") {
		t.Fatalf("sources not rolled forward: %q", data)
	}
	if read, _ := r.ReadBinding(t.Context(), "demo", b.Instance); read != sr.Binding() {
		t.Fatalf("binding not installed by recovery: %+v", read)
	}

	sr, _ = r.BeginSourceReplacement(t.Context(), "demo", target, nil, testStores)
	writeNested(t, filepath.Join(sr.SrcDir(), "scenario.yaml"), "id: demo\nname: binding-only\nnodes: []\n")
	_ = sr.tx.markPublishing()
	if err := os.Rename(srcDir, filepath.Join(sr.tx.path, txSrcOldRel)); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(sr.SrcDir(), srcDir); err != nil {
		t.Fatal(err)
	}
	if err := r.RecoverLocal(t.Context(), "demo", testStores); err != nil {
		t.Fatalf("binding-only recovery: %v", err)
	}
	if read, _ := r.ReadBinding(t.Context(), "demo", b.Instance); read != sr.Binding() {
		t.Fatalf("binding not completed by recovery: %+v", read)
	}

	// Both the live and the staged sources present is unresolvable.
	sr, _ = r.BeginSourceReplacement(t.Context(), "demo", target, nil, testStores)
	writeNested(t, filepath.Join(sr.SrcDir(), "scenario.yaml"), "id: demo\n")
	_ = sr.tx.markPublishing()
	mustMkdir(t, filepath.Join(sr.tx.path, txSrcOldRel))
	if err := r.RecoverLocal(t.Context(), "demo", testStores); !errors.Is(err, ErrRecoveryNeeded) {
		t.Fatalf("ambiguous replay = %v, want ErrRecoveryNeeded", err)
	}
	_ = os.RemoveAll(sr.tx.path)

	// A journal that is malformed, in an unknown state, or of an unknown
	// operation is never guessed at.
	for _, body := range []string{"{broken", `{"format":1,"op":"replace-sources","state":"weird"}`, `{"format":1,"op":"unknown","state":"publishing"}`} {
		txDir := filepath.Join(dir, gitTransactionsRel, "crafted")
		writeNested(t, filepath.Join(txDir, journalFile), body)
		if err := r.RecoverLocal(t.Context(), "demo", testStores); !errors.Is(err, ErrRecoveryNeeded) {
			t.Fatalf("journal %q: recovery = %v, want ErrRecoveryNeeded", body, err)
		}
		_ = os.RemoveAll(txDir)
	}
	// A transaction directory without a journal is removed.
	mustMkdir(t, filepath.Join(dir, gitTransactionsRel, "nojournal"))
	if err := r.RecoverLocal(t.Context(), "demo", testStores); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, gitTransactionsRel, "nojournal")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("journal-less transaction kept")
	}
}

// TestSourceReplacementFailuresLeaveNoHalfState checks a failed replacement
// either changes nothing or is completed by recovery.
func TestSourceReplacementFailuresLeaveNoHalfState(t *testing.T) {
	r, dir, b := linkedFixture(t)
	srcDir := filepath.Join(dir, srcRel)
	target := b
	target.WorkBranch = "feature"
	// The swap cannot start (no live src/ to move aside): nothing changes
	// and the transaction is dropped rather than left for recovery.
	sr, err := r.BeginSourceReplacement(t.Context(), "demo", target, nil, testStores)
	if err != nil {
		t.Fatal(err)
	}
	writeNested(t, filepath.Join(sr.SrcDir(), "scenario.yaml"), "id: demo\n")
	if err := os.Rename(srcDir, srcDir+".away"); err != nil {
		t.Fatal(err)
	}
	if err := sr.Commit(t.Context()); err == nil || errors.Is(err, ErrRecoveryNeeded) {
		t.Fatalf("Commit without live sources = %v, want a plain error", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, gitTransactionsRel)); len(entries) != 0 {
		t.Fatal("a swap that never started left its transaction")
	}
	if err := os.Rename(srcDir+".away", srcDir); err != nil {
		t.Fatal(err)
	}
	// The swap starts but the binding cannot be written: the error asks for
	// recovery, Abort keeps the transaction, recovery fails while the
	// obstacle stands and completes the replacement once it is gone.
	bindingPath := filepath.Join(dir, gitRel, bindingFile)
	if err := os.Remove(bindingPath); err != nil {
		t.Fatal(err)
	}
	mustMkdir(t, bindingPath)
	sr, err = r.BeginSourceReplacement(t.Context(), "demo", target, nil, testStores)
	if err != nil {
		t.Fatal(err)
	}
	writeNested(t, filepath.Join(sr.SrcDir(), "scenario.yaml"), "id: demo\nname: blocked\nnodes: []\n")
	if err := sr.Commit(t.Context()); !errors.Is(err, ErrRecoveryNeeded) {
		t.Fatalf("Commit with an unwritable binding = %v, want ErrRecoveryNeeded", err)
	}
	sr.Abort()
	if _, err := os.Stat(sr.tx.path); err != nil {
		t.Fatal("Abort after a started swap removed the transaction")
	}
	if err := r.RecoverLocal(t.Context(), "demo", testStores); err == nil {
		t.Fatal("recovery succeeded with the binding still unwritable")
	}
	if err := os.Remove(bindingPath); err != nil {
		t.Fatal(err)
	}
	if err := r.RecoverLocal(t.Context(), "demo", testStores); err != nil {
		t.Fatalf("recovery after removing the obstacle: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(srcDir, "scenario.yaml")); !strings.Contains(string(data), "blocked") {
		t.Fatalf("sources after recovery = %q", data)
	}
	if read, err := r.ReadBinding(t.Context(), "demo", b.Instance); err != nil || read != sr.Binding() {
		t.Fatalf("binding after recovery = %+v, %v", read, err)
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, gitTransactionsRel)); len(entries) != 0 {
		t.Fatal("recovered replacement left its transaction")
	}
}

// TestSourceReplacementMovesBranchesTransactionally checks journaled branch
// moves are applied by Commit, rolled forward by recovery, and never forced
// over a branch that moved elsewhere.
func TestSourceReplacementMovesBranchesTransactionally(t *testing.T) {
	stageNew := func(t *testing.T, r *Repository, b Binding, moves []vcs.RefMove) *SourceReplacement {
		t.Helper()
		sr, err := r.BeginSourceReplacement(t.Context(), "demo", b, moves, testStores)
		if err != nil {
			t.Fatal(err)
		}
		writeNested(t, filepath.Join(sr.SrcDir(), "scenario.yaml"), "id: demo\nnodes: []\n")
		writeNested(t, filepath.Join(sr.SrcDir(), "files", "new.txt"), "fast-forwarded")
		return sr
	}
	newFile := func(dir string) string {
		data, _ := os.ReadFile(filepath.Join(dir, srcRel, "files", "new.txt"))
		return string(data)
	}

	t.Run("commit", func(t *testing.T) {
		r, dir, b := linkedFixture(t)
		c1, c2 := realStore(t, dir)
		sr := stageNew(t, r, b, []vcs.RefMove{{Branch: "work", From: c1, To: c2}})
		if err := sr.Commit(t.Context()); err != nil {
			t.Fatalf("Commit: %v", err)
		}
		if branchAt(t, dir, "work") != c2 || newFile(dir) != "fast-forwarded" {
			t.Fatal("branch and sources did not move together")
		}
	})

	for _, branchMoved := range []bool{false, true} {
		t.Run(fmt.Sprintf("crash after the swap started, branch moved %v", branchMoved), func(t *testing.T) {
			r, dir, b := linkedFixture(t)
			c1, c2 := realStore(t, dir)
			sr := stageNew(t, r, b, []vcs.RefMove{{Branch: "work", From: c1, To: c2}})
			if err := sr.tx.markPublishing(); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(dir, srcRel), filepath.Join(sr.tx.path, txSrcOldRel)); err != nil {
				t.Fatal(err)
			}
			if branchMoved {
				if err := vcs.ApplyRefMovesAt(t.Context(), testStores, filepath.Join(dir, gitRepositoryRel), []vcs.RefMove{{Branch: "work", From: c1, To: c2}}); err != nil {
					t.Fatal(err)
				}
			}
			if err := r.RecoverLocal(t.Context(), "demo", testStores); err != nil {
				t.Fatalf("RecoverLocal: %v", err)
			}
			if branchAt(t, dir, "work") != c2 || newFile(dir) != "fast-forwarded" {
				t.Fatal("recovery did not complete branch and sources together")
			}
			read, err := r.ReadBinding(t.Context(), "demo", b.Instance)
			if err != nil || read != sr.Binding() {
				t.Fatalf("binding after recovery = %+v, %v", read, err)
			}
		})
	}

	t.Run("crash between two branch moves", func(t *testing.T) {
		r, dir, b := linkedFixture(t)
		c1, c2 := realStore(t, dir)
		s, err := gitstore.Open(t.Context(), filepath.Join(dir, gitRepositoryRel))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.CreateBranch("base", c1); err != nil {
			t.Fatal(err)
		}
		_ = s.Close()
		moves := []vcs.RefMove{{Branch: "work", From: c1, To: c2}, {Branch: "base", From: c1, To: c2}, {Branch: "fresh", To: c2}}
		sr := stageNew(t, r, b, moves)
		if err := sr.tx.markPublishing(); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(dir, srcRel), filepath.Join(sr.tx.path, txSrcOldRel)); err != nil {
			t.Fatal(err)
		}
		// Only the first move was made when the process stopped.
		if err := vcs.ApplyRefMovesAt(t.Context(), testStores, filepath.Join(dir, gitRepositoryRel), moves[:1]); err != nil {
			t.Fatal(err)
		}
		if err := r.RecoverLocal(t.Context(), "demo", testStores); err != nil {
			t.Fatalf("RecoverLocal: %v", err)
		}
		for _, branch := range []string{"work", "base", "fresh"} {
			if got := branchAt(t, dir, branch); got != c2 {
				t.Fatalf("%s = %s after recovery, want %s", branch, got, c2)
			}
		}
		if newFile(dir) != "fast-forwarded" {
			t.Fatal("recovery moved the branches without the sources")
		}
	})

	t.Run("crash before the swap", func(t *testing.T) {
		r, dir, b := linkedFixture(t)
		c1, c2 := realStore(t, dir)
		sr := stageNew(t, r, b, []vcs.RefMove{{Branch: "work", From: c1, To: c2}})
		if err := sr.tx.markPublishing(); err != nil {
			t.Fatal(err)
		}
		if err := r.RecoverLocal(t.Context(), "demo", testStores); err != nil {
			t.Fatal(err)
		}
		if branchAt(t, dir, "work") != c1 || newFile(dir) != "" {
			t.Fatal("a replacement that never swapped moved something")
		}
	})

	t.Run("branch moved elsewhere", func(t *testing.T) {
		r, dir, b := linkedFixture(t)
		c1, c2 := realStore(t, dir)
		// work is at c1: neither the journaled From (c2) nor To.
		sr := stageNew(t, r, b, []vcs.RefMove{{Branch: "work", From: c2, To: strings.Repeat("1", 40)}})
		err := sr.Commit(t.Context())
		if !errors.Is(err, ErrRecoveryNeeded) {
			t.Fatalf("Commit over a moved branch = %v, want ErrRecoveryNeeded", err)
		}
		if branchAt(t, dir, "work") != c1 {
			t.Fatal("the branch was forced")
		}
		if err := r.RecoverTransactions(t.Context(), "demo", testStores); !errors.Is(err, ErrRecoveryNeeded) {
			t.Fatalf("replay = %v, want ErrRecoveryNeeded (left for an operator)", err)
		}
	})
}

// TestPreserveIgnoredSeparatesCollisionsFromFailures checks PreserveIgnored
// reports ErrIgnoredCollision only when a target entry is in the way, and
// returns any other failure as itself.
func TestPreserveIgnoredSeparatesCollisionsFromFailures(t *testing.T) {
	cases := []struct {
		name      string
		prepare   func(t *testing.T, dest string)
		collision bool
	}{
		{"a file where an ignored directory goes", func(t *testing.T, dest string) {
			writeFile(t, filepath.Join(dest, "cache"), "tracked")
		}, true},
		{"a file where an ignored file goes", func(t *testing.T, dest string) {
			writeNested(t, filepath.Join(dest, "cache", "local.txt"), "tracked")
		}, true},
		{"a destination that cannot be written", func(t *testing.T, dest string) {
			t.Cleanup(chmodRestore(t, dest, 0o500))
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeScenarioDir(t, root, "demo")
			writeNested(t, filepath.Join(root, "demo", srcRel, "cache", "local.txt"), "local")
			r := NewRepository(root, t.TempDir(), t.TempDir())
			dest := t.TempDir()
			tc.prepare(t, dest)
			include := func(e SourceEntry) bool { return e.Path != "cache" && !strings.HasPrefix(e.Path, "cache/") }
			err := r.PreserveIgnored(context.Background(), "demo", dest, include)
			if got := errors.Is(err, ErrIgnoredCollision); got != tc.collision {
				t.Fatalf("PreserveIgnored = %v, want collision %v", err, tc.collision)
			}
			if !tc.collision && !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("PreserveIgnored = %v, want the permission error", err)
			}
		})
	}
}
