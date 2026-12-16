package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"heracles/backend/domain/scenario"
	"heracles/backend/domain/vcs"
	"heracles/backend/logging"
)

// Journaled transactions: multi-file mutations (type materialization, source
// replacement) staged under .heracles/git/transactions/<random>/ with a
// journal that recovery replays after a crash.
const (
	journalFile = "journal.json"
	// txFilesRel holds a materialization's staged files, src/-relative.
	txFilesRel = "files"
	// txSrcRel holds a source replacement's staged src/ and, during the
	// swap, the previous one.
	txSrcRel    = "src"
	txSrcOldRel = "src.old"

	opMaterialize    = "materialize"
	opReplaceSources = "replace-sources"

	// statePrepared: nothing outside the transaction was touched; roll back.
	statePrepared = "prepared"
	// statePublishing: src/ may have changed; roll forward.
	statePublishing = "publishing"
)

// journal is a transaction's on-disk record.
type journal struct {
	Format int    `json:"format"`
	Op     string `json:"op"`
	State  string `json:"state"`
	// Files are the src/-relative paths a materialization publishes.
	Files []string `json:"files,omitempty"`
	// Binding is the binding a source replacement installs, state token included.
	Binding *Binding `json:"binding,omitempty"`
	// Refs are the idempotent compare-and-set branch moves of a source replacement.
	Refs []vcs.RefMove `json:"refs,omitempty"`
}

// transaction is one in-progress journaled mutation.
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

// beginTransaction creates a transaction directory for scenario id with j
// in state prepared.
func (r *Repository) beginTransaction(id string, j journal) (*transaction, error) {
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return nil, err
	}
	parent := filepath.Join(dir, gitTransactionsRel)
	if err := os.MkdirAll(parent, dirPerm); err != nil {
		return nil, fmt.Errorf("prepare transactions of scenario %q: %w", id, err)
	}
	path, err := os.MkdirTemp(parent, j.Op+"-")
	if err != nil {
		return nil, fmt.Errorf("prepare transaction of scenario %q: %w", id, err)
	}
	// Stamp the journal and write it.
	j.Format = journalFormat
	j.State = statePrepared
	tx := &transaction{scenarioDir: dir, path: path, journal: j}
	if err := tx.writeJournal(); err != nil {
		tx.discard()
		return nil, err
	}
	return tx, nil
}

// writeJournal persists the journal atomically within the transaction
// directory.
func (tx *transaction) writeJournal() error {
	data, err := json.Marshal(tx.journal)
	if err != nil {
		return fmt.Errorf("encode journal: %w", err)
	}
	if err := writeFileAtomic(tx.path, filepath.Join(tx.path, journalFile), data); err != nil {
		return fmt.Errorf("write journal: %w", err)
	}
	return nil
}

// markPublishing records in the journal that src/ may now change, so a
// crash from here on rolls forward.
func (tx *transaction) markPublishing() error {
	tx.journal.State = statePublishing
	return tx.writeJournal()
}

// finish removes the transaction directory once its outcome is in place.
func (tx *transaction) finish() error {
	tx.finished = true
	if err := os.RemoveAll(tx.path); err != nil {
		return fmt.Errorf("remove finished transaction: %w", err)
	}
	return nil
}

// discard removes an unfinished transaction that changed nothing outside
// its own directory; one that already started publishing is kept for
// recovery to complete.
func (tx *transaction) discard() {
	if !tx.finished && !tx.published {
		_ = os.RemoveAll(tx.path)
	}
}

// MaterializeTypes copies each shared node type scenario id references into
// its src/nodes/, all or nothing through a journaled transaction, and returns
// the copied ids in reference order. Types already local are left untouched.
func (r *Repository) MaterializeTypes(ctx context.Context, id string) ([]string, error) {
	logging.Trace(ctx, nil, "materialize shared types", "scenario_id", id)
	dir, err := r.Dir(id)
	if err != nil {
		return nil, err
	}
	d, err := readDescriptor(dir, id)
	if err != nil {
		return nil, err
	}
	localDir := filepath.Join(dir, localNodesRel)
	pending, err := r.pendingTypes(localDir, d.TypeRefs())
	if err != nil {
		return nil, err
	}
	if len(pending) == 0 {
		return nil, nil
	}
	// Stage every file, then journal the publication and link them into src/.
	files := make([]string, len(pending))
	ids := make([]string, len(pending))
	for i, p := range pending {
		files[i] = nodesRel + "/" + p.name
		ids[i] = strings.TrimSuffix(p.name, ".yaml")
	}
	if err := r.sealMaterialized(ctx, dir, pending, files); err != nil {
		return nil, err
	}
	tx, err := r.beginTransaction(id, journal{Op: opMaterialize, Files: files})
	if err != nil {
		return nil, err
	}
	defer tx.discard()
	for i, p := range pending {
		staged := filepath.Join(tx.path, txFilesRel, filepath.FromSlash(files[i]))
		if err := os.MkdirAll(filepath.Dir(staged), dirPerm); err != nil {
			return nil, fmt.Errorf("stage node type %q: %w", p.name, err)
		}
		// #nosec G306 -- a node type is non-secret scenario source, kept world-readable.
		if err := os.WriteFile(staged, p.content, filePerm); err != nil {
			return nil, fmt.Errorf("stage node type %q: %w", p.name, err)
		}
	}
	if err := tx.markPublishing(); err != nil {
		return nil, err
	}
	if err := publishMaterialized(tx, true); err != nil {
		return nil, err
	}
	if err := tx.finish(); err != nil {
		return nil, err
	}
	return ids, nil
}

// sealMaterialized takes the clear secrets of the pending types, to be
// written at files, out into the store of the scenario rooted at dir.
func (r *Repository) sealMaterialized(ctx context.Context, dir string, pending []pendingType, files []string) error {
	keys, err := r.secretKeys(ctx)
	if err != nil {
		return err
	}
	store, err := readSecretStore(dir)
	if err != nil {
		return err
	}
	sealed := false
	for i := range pending {
		content, secrets, err := scenario.SealType(pending[i].content, typeIDOf(files[i]), keys)
		if err != nil {
			return err
		}
		pending[i].content = content
		store.merge(files[i], secrets)
		sealed = sealed || len(secrets) > 0
	}
	if !sealed {
		return nil
	}
	return writeSecretStore(dir, store)
}

// publishMaterialized links every staged file of a materialization into
// src/. With rollback, a failure removes the files this call placed and
// reports it; without (a replay), a file already in place is accepted when
// its content equals the staged one and ErrRecoveryNeeded otherwise.
func publishMaterialized(tx *transaction, rollback bool) error {
	var placed []string
	undo := func() {
		for _, p := range placed {
			_ = os.Remove(p)
		}
	}
	// Link each staged file into src/; on a replay accept an identical existing file.
	for _, rel := range tx.journal.Files {
		staged := filepath.Join(tx.path, txFilesRel, filepath.FromSlash(rel))
		target := filepath.Join(tx.scenarioDir, srcRel, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), dirPerm); err != nil {
			undo()
			return fmt.Errorf("prepare %s: %w", filepath.Dir(rel), err)
		}
		err := os.Link(staged, target)
		switch {
		case err == nil:
			placed = append(placed, target)
		case errors.Is(err, fs.ErrExist) && !rollback:
			if !sameContent(staged, target) {
				return fmt.Errorf("%s differs from the staged copy: %w", rel, ErrRecoveryNeeded)
			}
		case errors.Is(err, fs.ErrNotExist) && !rollback:
			// Already moved into place by the crashed run: the target must exist.
			if _, serr := os.Lstat(target); serr != nil {
				return fmt.Errorf("%s is neither staged nor in place: %w", rel, ErrRecoveryNeeded)
			}
			continue
		default:
			undo()
			return fmt.Errorf("publish node type %s: %w", rel, err)
		}
		_ = os.Remove(staged)
	}
	return nil
}

// sameContent reports whether two files hold the same bytes.
func sameContent(a, b string) bool {
	// #nosec G304 -- both paths are under the scenario's own directory.
	da, err := os.ReadFile(a)
	if err != nil {
		return false
	}
	// #nosec G304 -- both paths are under the scenario's own directory.
	db, err := os.ReadFile(b)
	if err != nil {
		return false
	}
	return bytes.Equal(da, db)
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
		if e.Kind == EntryDir {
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
		if e.Kind == EntryFile {
			if _, err := linkOrCopy(source, target, e.Stamp); err != nil {
				return err
			}
		} else if e.Kind == EntrySymlink {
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

// BeginSourceReplacement opens a replacement of scenario id's sources that
// installs target as the binding and makes the branch moves refs through
// stores; the new state token is journaled so a replay installs the same.
func (r *Repository) BeginSourceReplacement(ctx context.Context, id string, target Binding, refs []vcs.RefMove, stores vcs.StoreOpener) (*SourceReplacement, error) {
	logging.Trace(ctx, nil, "begin source replacement", "scenario_id", id, "branch", target.SelectedBranch(), "ref_moves", len(refs))
	state, err := randomHex(bindingStateBytes)
	if err != nil {
		return nil, err
	}
	target.Format = bindingFormat
	target.State = state
	tx, err := r.beginTransaction(id, journal{Op: opReplaceSources, Binding: &target, Refs: refs})
	if err != nil {
		return nil, err
	}
	tx.stores = stores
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

// Commit moves the current src/ aside, makes the branch moves, swaps the
// staged src/ in and writes the binding. Once src/ is moved aside it only rolls
// forward: a later error is ErrRecoveryNeeded and recovery completes it.
func (sr *SourceReplacement) Commit(ctx context.Context) error {
	tx := sr.tx
	logging.Trace(ctx, nil, "commit source replacement", "dir", tx.scenarioDir)
	if err := tx.markPublishing(); err != nil {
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
		return fmt.Errorf("%w: %w", ErrRecoveryNeeded, err)
	}
	return nil
}

// Abort drops a replacement that did not reach the swap; after a Commit
// that failed mid-way it leaves the transaction for recovery.
func (sr *SourceReplacement) Abort() {
	sr.tx.discard()
}

// completeReplacement finishes a source replacement whose old src/ is moved
// aside: it moves the branches, installs the staged src/ and the binding, and
// removes the transaction. Every step is idempotent so a replay converges.
func completeReplacement(ctx context.Context, tx *transaction) error {
	live := filepath.Join(tx.scenarioDir, srcRel)
	staged := filepath.Join(tx.path, txSrcRel)
	// Move the branches, install the staged src/, then the binding.
	if len(tx.journal.Refs) > 0 {
		if err := vcs.ApplyRefMovesAt(ctx, tx.stores, filepath.Join(tx.scenarioDir, gitRepositoryRel), tx.journal.Refs); err != nil {
			if errors.Is(err, vcs.ErrRefChanged) || errors.Is(err, vcs.ErrRefNotFound) {
				return fmt.Errorf("move branches: %w: %w", ErrRecoveryNeeded, err)
			}
			return fmt.Errorf("move branches: %w", err)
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
	return tx.finish()
}

// installBinding writes b verbatim as gitDir's binding unless the file
// already holds exactly it.
func installBinding(gitDir string, b Binding) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return fmt.Errorf("encode binding: %w", err)
	}
	// #nosec G304 -- a fixed name under the scenario's git area.
	if current, rerr := os.ReadFile(filepath.Join(gitDir, bindingFile)); rerr == nil && bytes.Equal(current, data) {
		return nil
	}
	if err := writeFileAtomic(gitDir, filepath.Join(gitDir, bindingFile), data); err != nil {
		return fmt.Errorf("write binding: %w", err)
	}
	return nil
}

// WritePreparation stores data as scenario id's commit preparation named
// name, under .heracles/git/preparations/; RecoverLocal removes every
// preparation at a process's first access, so none survives a restart.
func (r *Repository) WritePreparation(ctx context.Context, id, name string, data []byte) error {
	logging.Trace(ctx, nil, "write commit preparation", "scenario_id", id, "preparation", name)
	dir, err := r.gitDir(id)
	if err != nil {
		return err
	}
	parent := filepath.Join(dir, filepath.Base(gitPreparationsRel))
	if err := os.MkdirAll(parent, dirPerm); err != nil {
		return fmt.Errorf("prepare preparations of scenario %q: %w", id, err)
	}
	if err := writeFileAtomic(parent, filepath.Join(parent, name+".json"), data); err != nil {
		return fmt.Errorf("write preparation %q: %w", name, err)
	}
	return nil
}

// ReadPreparation returns the stored preparation name of scenario id, or
// ErrPreparationNotFound.
func (r *Repository) ReadPreparation(ctx context.Context, id, name string) ([]byte, error) {
	logging.Trace(ctx, nil, "read commit preparation", "scenario_id", id, "preparation", name)
	dir, err := r.gitDir(id)
	if err != nil {
		return nil, err
	}
	// #nosec G304 -- name is a backend-generated token under the scenario's git area.
	data, err := os.ReadFile(filepath.Join(dir, filepath.Base(gitPreparationsRel), name+".json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("preparation %q: %w", name, ErrPreparationNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("read preparation %q: %w", name, err)
	}
	return data, nil
}

// RemovePreparation deletes a stored preparation; a missing one is not an
// error.
func (r *Repository) RemovePreparation(ctx context.Context, id, name string) error {
	logging.Trace(ctx, nil, "remove commit preparation", "scenario_id", id, "preparation", name)
	dir, err := r.gitDir(id)
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, filepath.Base(gitPreparationsRel), name+".json")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove preparation %q: %w", name, err)
	}
	return nil
}

// recoverGit restores scenario dir's version-control area after a crash:
// it removes link stagings, staged binding writes, preparations and incoming
// downloads, then replays every transaction journal. A journal that cannot
// be resolved is ErrRecoveryNeeded and is left in place.
func recoverGit(ctx context.Context, dir string, stores vcs.StoreOpener) error {
	local := filepath.Join(dir, localRel)
	entries, err := os.ReadDir(local)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", localRel, err)
	}
	// Remove marked link stagings.
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), gitLinkStagingPrefix) {
			continue
		}
		// #nosec G304 -- a fixed marker name under the scenario's own directory.
		marker, err := os.ReadFile(filepath.Join(local, e.Name(), stagingMarker))
		if err == nil && string(marker) == e.Name() {
			if err := os.RemoveAll(filepath.Join(local, e.Name())); err != nil {
				return fmt.Errorf("remove link staging %q: %w", e.Name(), err)
			}
		}
	}
	gitDir := filepath.Join(dir, gitRel)
	if _, err := os.Stat(gitDir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	// Remove leftovers in git/, then replay the journals.
	leftovers, _ := filepath.Glob(filepath.Join(gitDir, ".tmp-*"))
	for _, p := range leftovers {
		if err := os.Remove(p); err != nil {
			return fmt.Errorf("remove staged binding %q: %w", filepath.Base(p), err)
		}
	}
	if err := os.RemoveAll(filepath.Join(dir, gitPreparationsRel)); err != nil {
		return fmt.Errorf("remove preparations: %w", err)
	}
	if err := removeMarkedChildren(filepath.Join(dir, gitIncomingRel)); err != nil {
		return err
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
			// Interrupted before its journal existed: nothing outside it was touched.
			if err := os.RemoveAll(path); err != nil {
				return fmt.Errorf("remove transaction %q: %w", e.Name(), err)
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("read journal of %q: %w", e.Name(), err)
		}
		var j journal
		if err := json.Unmarshal(data, &j); err != nil || j.Format != journalFormat {
			return fmt.Errorf("transaction %q has a malformed journal: %w", e.Name(), ErrRecoveryNeeded)
		}
		tx := &transaction{scenarioDir: dir, path: path, journal: j, stores: stores}
		if err := replay(ctx, tx); err != nil {
			return fmt.Errorf("transaction %q: %w", e.Name(), err)
		}
	}
	return nil
}

// replay resolves one journaled transaction.
func replay(ctx context.Context, tx *transaction) error {
	switch {
	case tx.journal.State == statePrepared:
		return tx.finish()
	case tx.journal.State != statePublishing:
		return fmt.Errorf("unknown journal state %q: %w", tx.journal.State, ErrRecoveryNeeded)
	case tx.journal.Op == opMaterialize:
		if err := publishMaterialized(tx, false); err != nil {
			return err
		}
		return tx.finish()
	case tx.journal.Op == opReplaceSources && tx.journal.Binding != nil:
		return replayReplacement(ctx, tx)
	default:
		return fmt.Errorf("unknown journal operation %q: %w", tx.journal.Op, ErrRecoveryNeeded)
	}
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
		return tx.finish()
	}
	return completeReplacement(ctx, tx)
}
