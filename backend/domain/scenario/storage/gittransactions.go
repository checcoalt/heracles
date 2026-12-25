package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"heracles/backend/domain/vcs"
	"heracles/backend/logging"
)

// Journaled transactions: source replacements staged under
// .heracles/git/transactions/<random>/ with a journal that recovery replays
// after a crash.
const (
	journalFile = "journal.json"
	// txSrcRel holds a source replacement's staged src/ and, during the
	// swap, the previous one.
	txSrcRel    = "src"
	txSrcOldRel = "src.old"
)

// journal is a transaction's on-disk record, written just before src/ moves:
// a transaction without one changed nothing outside its directory.
type journal struct {
	Format int `json:"format"`
	// Binding is the binding a source replacement installs, state token included.
	Binding *Binding `json:"binding"`
	// Refs are the idempotent compare-and-set branch moves of a source replacement.
	Refs []vcs.RefMove `json:"refs,omitempty"`
}

// transaction is one source replacement in progress.
type transaction struct {
	scenarioDir string
	path        string
	journal     journal
	finished    bool
	// published is set once the transaction changed something outside its own
	// directory; from then on it only rolls forward.
	published bool
	// stores opens the scenario's private store for the journaled branch
	// moves; nil for a transaction that moves none.
	stores vcs.StoreOpener
}

// writeJournal persists the journal atomically within the transaction
// directory.
func (tx *transaction) writeJournal() error {
	data, err := json.Marshal(tx.journal)
	if err != nil {
		return fmt.Errorf("encode journal: %w", err)
	}
	if err := writeFileAtomic(tx.path, filepath.Join(tx.path, journalFile), data, filePerm); err != nil {
		return fmt.Errorf("write journal: %w", err)
	}
	return nil
}

// finish removes the transaction once its outcome is in place: the journal
// first, so what cannot be removed after it is never replayed.
func (tx *transaction) finish(ctx context.Context) error {
	if err := os.Remove(filepath.Join(tx.path, journalFile)); err != nil {
		return fmt.Errorf("remove finished transaction: %w", err)
	}
	tx.finished = true
	removeLeftover(ctx, tx.path)
	return nil
}

// removeLeftover removes a transaction directory without a journal, which
// nothing depends on, and warns when it cannot.
func removeLeftover(ctx context.Context, path string) {
	if err := os.RemoveAll(path); err != nil {
		logging.FromContext(ctx, nil).Warn("cannot remove what a source replacement left", "path", path, "error", err)
	}
}

// discard removes an unfinished transaction that changed nothing outside
// its own directory; one that already started publishing is kept for
// recovery to complete.
func (tx *transaction) discard() {
	if !tx.finished && !tx.published {
		_ = os.RemoveAll(tx.path)
	}
}

// SourceReplacement is a journaled swap of a scenario's src/ with a committed
// subtree, together with the binding and branch moves that go with it. The
// caller stages and validates the tree in SrcDir, then Commits.
type SourceReplacement struct {
	tx *transaction
}

// PreserveIgnored copies the src/ entries include rejects (the ignored ones)
// into dest before the swap, hard-linking files where possible. It returns
// ErrIgnoredCollision when one would overwrite a target entry and
// ErrSourceUnstable when one changed meanwhile.
func (r *Repository) PreserveIgnored(ctx context.Context, id, dest string, include func(SourceEntry) bool) error {
	logging.Trace(ctx, nil, "preserve ignored sources", "scenario_id", id, "dest", dest)
	entries, err := r.ScanSource(ctx, id)
	if err != nil {
		return err
	}
	dir, err := r.Dir(id)
	if err != nil {
		return err
	}
	// Recreate each ignored entry under dest, refusing collisions.
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if include(e) {
			continue
		}
		target := filepath.Join(dest, filepath.FromSlash(e.Path))
		source := filepath.Join(dir, srcRel, filepath.FromSlash(e.Path))
		if e.Stamp.Mode.IsDir() {
			if err := mkdirIgnored(target, e.Path); err != nil {
				return err
			}
			continue
		}
		if err := mkdirIgnored(filepath.Dir(target), e.Path); err != nil {
			return err
		}
		if _, err := os.Lstat(target); err == nil {
			return fmt.Errorf("ignored file %q would be overwritten: %w", e.Path, ErrIgnoredCollision)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if e.Stamp.Mode.IsRegular() {
			if _, err := linkOrCopy(source, target, e.Stamp); err != nil {
				return err
			}
		} else if e.Stamp.Mode.Type() == fs.ModeSymlink {
			if err := os.Symlink(e.Target, target); err != nil {
				return err
			}
		} else if err := os.Link(source, target); err != nil {
			return err
		}
		info, err := os.Lstat(source)
		if err != nil || stampOf(info) != e.Stamp {
			return ErrSourceUnstable
		}
	}
	return nil
}

// mkdirIgnored creates dir, and its parents, for the ignored entry rel; a
// non-directory in the way is ErrIgnoredCollision, any other failure is
// returned as itself.
func mkdirIgnored(dir, rel string) error {
	err := os.MkdirAll(dir, dirPerm)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, syscall.ENOTDIR), errors.Is(err, fs.ErrExist):
		return fmt.Errorf("ignored entry %q collides with target: %w", rel, ErrIgnoredCollision)
	default:
		return fmt.Errorf("ignored entry %q: %w", rel, err)
	}
}

// ErrIgnoredCollision refuses a source replacement that would overwrite
// ignored local data. No sources, binding, or branch have moved yet.
var ErrIgnoredCollision = errors.New("the target would overwrite ignored local files")

// ErrHalfApplied is returned by a source replacement that stopped after it
// started to publish: replaying its journal (RecoverTransactions) completes it.
var ErrHalfApplied = errors.New("the source replacement is half applied")

// BeginSourceReplacement opens a replacement of scenario id's sources that
// installs target as the binding and makes the branch moves refs through
// stores; the new state token is journaled so a replay installs the same.
func (r *Repository) BeginSourceReplacement(ctx context.Context, id string, target Binding, refs []vcs.RefMove, stores vcs.StoreOpener) (*SourceReplacement, error) {
	logging.Trace(ctx, nil, "begin source replacement", "scenario_id", id, "branch", target.SelectedBranch(), "ref_moves", len(refs))
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return nil, err
	}
	target, err = newBindingState(target)
	if err != nil {
		return nil, err
	}
	parent := filepath.Join(dir, gitTransactionsRel)
	if err := os.MkdirAll(parent, dirPerm); err != nil {
		return nil, fmt.Errorf("prepare source replacement: %w", err)
	}
	path, err := os.MkdirTemp(parent, "replace-sources-")
	if err != nil {
		return nil, fmt.Errorf("prepare source replacement: %w", err)
	}
	tx := &transaction{scenarioDir: dir, path: path, stores: stores, journal: journal{Format: journalFormat, Binding: &target, Refs: refs}}
	if err := os.Mkdir(filepath.Join(tx.path, txSrcRel), dirPerm); err != nil {
		tx.discard()
		return nil, fmt.Errorf("prepare source replacement: %w", err)
	}
	return &SourceReplacement{tx: tx}, nil
}

// SrcDir is the staging directory the new src/ is assembled in.
func (sr *SourceReplacement) SrcDir() string {
	return filepath.Join(sr.tx.path, txSrcRel)
}

// Binding is the binding Commit installs, state token included.
func (sr *SourceReplacement) Binding() Binding {
	return *sr.tx.journal.Binding
}

// Seal takes the clear secrets out of the staged descriptor, which must be
// valid (ErrInvalidSource), and stages the secrets that go with it: those kept
// for the target's branch, or those of leaving, the branch checked out, while
// the target has none of its own.
func (sr *SourceReplacement) Seal(ctx context.Context, r *Repository, id, leaving string) error {
	tx := sr.tx
	logging.Trace(ctx, nil, "seal source replacement", "dir", tx.scenarioDir, "leaving", leaving)
	store, others, err := leaveBranch(tx.scenarioDir, leaving)
	if err != nil {
		return err
	}
	entering := sr.Binding().SelectedBranch()
	if own, ok := others[entering]; ok {
		store = own
	}
	delete(others, entering)
	if err := writeSecretStore(tx.path, store); err != nil {
		return err
	}
	if err := r.sealDir(tx.path, id); err != nil {
		return err
	}
	// Staged also when empty, since both files replace the live ones.
	if store, err = readSecretStore(tx.path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(tx.path, gitRel), dirPerm); err != nil {
		return fmt.Errorf("prepare source replacement: %w", err)
	}
	return errors.Join(writeSecrets(tx.path, secretsRel, store), writeSecrets(tx.path, branchSecretsRel, others))
}

// Commit moves the current src/ aside, makes the branch moves, swaps the
// staged src/ and secrets in and writes the binding. Once src/ is moved aside
// it only rolls forward: a later error is ErrHalfApplied and recovery
// completes it.
func (sr *SourceReplacement) Commit(ctx context.Context) error {
	tx := sr.tx
	logging.Trace(ctx, nil, "commit source replacement", "dir", tx.scenarioDir)
	if err := tx.writeJournal(); err != nil {
		return err
	}
	// Move src/ aside; from here on the transaction only rolls forward.
	live := filepath.Join(tx.scenarioDir, srcRel)
	old := filepath.Join(tx.path, txSrcOldRel)
	if err := os.Rename(live, old); err != nil {
		tx.discard()
		return fmt.Errorf("move sources aside: %w", err)
	}
	tx.published = true
	if err := completeReplacement(ctx, tx); err != nil {
		return fmt.Errorf("%w: %w", ErrHalfApplied, err)
	}
	return nil
}

// Abort drops a replacement that did not reach the swap; after a Commit
// that failed mid-way it leaves the transaction for recovery.
func (sr *SourceReplacement) Abort() {
	sr.tx.discard()
}

// completeReplacement finishes a source replacement whose old src/ is moved
// aside: it moves the branches, installs the staged secrets, src/ and the
// binding, and removes the transaction. Every step is idempotent so a replay
// converges.
func completeReplacement(ctx context.Context, tx *transaction) error {
	live := filepath.Join(tx.scenarioDir, srcRel)
	staged := filepath.Join(tx.path, txSrcRel)
	// Move the branches, install the secrets, the staged src/, then the binding.
	if len(tx.journal.Refs) > 0 {
		if err := vcs.ApplyRefMovesAt(ctx, tx.stores, filepath.Join(tx.scenarioDir, gitRepositoryRel), tx.journal.Refs); err != nil {
			if errors.Is(err, vcs.ErrRefChanged) || errors.Is(err, vcs.ErrRefNotFound) {
				return fmt.Errorf("move branches: %w: %w", ErrRecoveryNeeded, err)
			}
			return fmt.Errorf("move branches: %w", err)
		}
	}
	for _, rel := range []string{secretsRel, branchSecretsRel} {
		if err := os.Rename(filepath.Join(tx.path, rel), filepath.Join(tx.scenarioDir, rel)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("install secrets: %w", err)
		}
	}
	if _, err := os.Lstat(staged); err == nil {
		if _, lerr := os.Lstat(live); lerr == nil {
			return fmt.Errorf("both %s and the staged sources exist: %w", srcRel, ErrRecoveryNeeded)
		}
		if err := os.Rename(staged, live); err != nil {
			return fmt.Errorf("install sources: %w", err)
		}
	} else if _, lerr := os.Lstat(live); lerr != nil {
		return fmt.Errorf("neither %s nor the staged sources exist: %w", srcRel, ErrRecoveryNeeded)
	}
	gitDir := filepath.Join(tx.scenarioDir, gitRel)
	if err := installBinding(gitDir, *tx.journal.Binding); err != nil {
		return err
	}
	return tx.finish(ctx)
}

// recoverGit restores scenario dir's version-control area after a crash: it
// removes staged writes, then replays every transaction journal. A journal
// that cannot be resolved is ErrRecoveryNeeded and is left in place.
func recoverGit(ctx context.Context, dir string, stores vcs.StoreOpener) error {
	leftovers, _ := filepath.Glob(filepath.Join(dir, gitRel, ".tmp-*"))
	for _, p := range leftovers {
		if err := os.Remove(p); err != nil {
			return fmt.Errorf("remove staged write %q: %w", filepath.Base(p), err)
		}
	}
	return replayTransactions(ctx, dir, stores)
}

// replayTransactions resolves every journal under the scenario's
// transactions directory, moving journaled branches through stores.
func replayTransactions(ctx context.Context, dir string, stores vcs.StoreOpener) error {
	parent := filepath.Join(dir, gitTransactionsRel)
	entries, err := os.ReadDir(parent)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read transactions: %w", err)
	}
	// Replay each journaled transaction directory.
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(parent, e.Name())
		// #nosec G304 -- a fixed name under the scenario's own transactions directory.
		data, err := os.ReadFile(filepath.Join(path, journalFile))
		if errors.Is(err, fs.ErrNotExist) {
			// Interrupted before its journal existed, or finished.
			removeLeftover(ctx, path)
			continue
		}
		if err != nil {
			return fmt.Errorf("read journal of %q: %w", e.Name(), err)
		}
		var j journal
		if err := json.Unmarshal(data, &j); err != nil || j.Format != journalFormat || j.Binding == nil {
			return fmt.Errorf("transaction %q has a malformed journal: %w", e.Name(), ErrRecoveryNeeded)
		}
		tx := &transaction{scenarioDir: dir, path: path, journal: j, stores: stores}
		if err := replayReplacement(ctx, tx); err != nil {
			return fmt.Errorf("transaction %q: %w", e.Name(), err)
		}
	}
	return nil
}

// replayReplacement rolls a source replacement back when the live src/ was
// never moved aside, and completes it otherwise.
func replayReplacement(ctx context.Context, tx *transaction) error {
	old := filepath.Join(tx.path, txSrcOldRel)
	live := filepath.Join(tx.scenarioDir, srcRel)
	_, oldErr := os.Lstat(old)
	_, liveErr := os.Lstat(live)
	if errors.Is(oldErr, fs.ErrNotExist) && liveErr == nil {
		// The swap never started.
		return tx.finish(ctx)
	}
	return completeReplacement(ctx, tx)
}
