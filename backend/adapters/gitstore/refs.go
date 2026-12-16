package gitstore

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
)

// remoteRefPrefix is the namespace of remote-tracking references.
const remoteRefPrefix = "refs/remotes/"

// branchRefPrefix is the namespace of local branches.
const branchRefPrefix = "refs/heads/"

// RefMove is one compare-and-set move of a local branch, and the record the
// orchestration journal serializes (hence the JSON tags).
type RefMove struct {
	// Branch is the local branch's short name.
	Branch string `json:"branch"`
	// From is the commit the branch must still point at; empty creates it.
	From string `json:"from"`
	// To is the commit the branch moves to.
	To string `json:"to"`
}

// Relation describes how two commits' histories differ: the commits only
// one of them reaches, each count capped, and a merge base.
type Relation struct {
	// AOnly and BOnly count the commits reachable from A but not from B,
	// and from B but not from A, up to the cap passed to Relation.
	AOnly int
	BOnly int
	// AOnlyCapped and BOnlyCapped report that a count stopped at the cap.
	AOnlyCapped bool
	BOnlyCapped bool
	// MergeBase is one best common ancestor, or "" when the histories share
	// no commit.
	MergeBase string
	// MergeBases counts the best common ancestors: more than one (criss-
	// cross histories) means MergeBase is one choice among several.
	MergeBases int
}

// RemoteRef returns the commit the remote-tracking reference name points
// to, ErrRefNotFound when it does not exist. name is relative to
// refs/remotes/, e.g. "base/main".
func (s *Store) RemoteRef(name string) (string, error) {
	full, err := remoteRefName(name)
	if err != nil {
		return "", err
	}
	ref, err := s.repo.Storer.Reference(full)
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return "", fmt.Errorf("remote reference %q: %w", name, ErrRefNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("read remote reference %q: %w", name, err)
	}
	s.trace("read remote reference", "ref", name, "commit", ref.Hash().String())
	return ref.Hash().String(), nil
}

// SetRemoteRef points the remote-tracking reference name at commit hash,
// which must exist. It records an observation of a remote, so it moves
// unconditionally; the caller serializes it.
func (s *Store) SetRemoteRef(name, hash string) error {
	full, err := remoteRefName(name)
	if err != nil {
		return err
	}
	h, err := s.commitHash(hash)
	if err != nil {
		return err
	}
	if err := s.repo.Storer.SetReference(plumbing.NewHashReference(full, h)); err != nil {
		return fmt.Errorf("set remote reference %q: %w", name, err)
	}
	s.trace("set remote reference", "ref", name, "commit", hash)
	return nil
}

// RemoveRemoteRefs deletes the remote-tracking reference named name
// (relative to refs/remotes/) and every one under name/: "publication"
// drops a whole remote, "publication/work" one branch and never a sibling
// such as "publication/work-old". None existing is not an error.
func (s *Store) RemoveRemoteRefs(name string) error {
	ref, err := remoteRefName(name)
	if err != nil {
		return err
	}
	full := ref.String()
	iter, err := s.repo.Storer.IterReferences()
	if err != nil {
		return fmt.Errorf("list references: %w", err)
	}
	var doomed []plumbing.ReferenceName
	err = iter.ForEach(func(ref *plumbing.Reference) error {
		if n := ref.Name().String(); n == full || strings.HasPrefix(n, full+"/") {
			doomed = append(doomed, ref.Name())
		}
		return nil
	})
	iter.Close()
	if err != nil {
		return fmt.Errorf("list references: %w", err)
	}
	for _, name := range doomed {
		if err := s.repo.Storer.RemoveReference(name); err != nil {
			return fmt.Errorf("remove remote reference %q: %w", name, err)
		}
	}
	s.trace("removed remote references", "ref", name, "removed", len(doomed))
	return nil
}

// RemoteRefs maps every remote-tracking reference, by its name relative
// to refs/remotes/ ("base/main"), to its commit.
func (s *Store) RemoteRefs() (map[string]string, error) {
	iter, err := s.repo.Storer.IterReferences()
	if err != nil {
		return nil, fmt.Errorf("list references: %w", err)
	}
	defer iter.Close()
	out := map[string]string{}
	err = iter.ForEach(func(ref *plumbing.Reference) error {
		if name, ok := strings.CutPrefix(ref.Name().String(), remoteRefPrefix); ok && ref.Type() == plumbing.HashReference {
			out[name] = ref.Hash().String()
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list references: %w", err)
	}
	s.trace("listed remote references", "count", len(out))
	return out, nil
}

// Tips returns the commit of every local branch and remote-tracking
// reference, sorted and without duplicates: the commits this store already
// holds with their complete history.
func (s *Store) Tips() ([]string, error) {
	iter, err := s.repo.Storer.IterReferences()
	if err != nil {
		return nil, fmt.Errorf("list references: %w", err)
	}
	defer iter.Close()
	seen := map[string]bool{}
	err = iter.ForEach(func(ref *plumbing.Reference) error {
		n := ref.Name().String()
		if ref.Type() == plumbing.HashReference && (strings.HasPrefix(n, branchRefPrefix) || strings.HasPrefix(n, remoteRefPrefix)) {
			seen[ref.Hash().String()] = true
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list references: %w", err)
	}
	out := make([]string, 0, len(seen))
	for h := range seen {
		out = append(out, h)
	}
	sort.Strings(out)
	s.trace("listed tips", "count", len(out))
	return out, nil
}

// ApplyRefMoves moves local branches as moves say, each one a
// compare-and-set that is idempotent: a branch already at To is accepted, a
// branch at From is moved (a missing one created, for an empty From),
// anything else is ErrRefChanged and stops.
func (s *Store) ApplyRefMoves(moves []RefMove) error {
	for _, m := range moves {
		current, err := s.Branch(m.Branch)
		if m.From == "" && errors.Is(err, ErrRefNotFound) {
			if err := s.CreateBranch(m.Branch, m.To); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		switch current {
		case m.To:
			s.log.Debug("branch already moved", "branch", m.Branch, "to", m.To)
			continue
		case m.From:
			if err := s.UpdateBranch(m.Branch, m.From, m.To); err != nil {
				return err
			}
		default:
			return fmt.Errorf("branch %q is at %s, neither %s nor %s: %w", m.Branch, current, m.From, m.To, ErrRefChanged)
		}
	}
	return nil
}

// Relation compares the histories of commits a and b over the whole commit
// graph -- never a subtree -- and counts, up to limit each, the commits only
// one of them reaches, with a merge base.
func (s *Store) Relation(a, b string, limit int) (Relation, error) {
	ca, err := s.commitObject(a)
	if err != nil {
		return Relation{}, err
	}
	cb, err := s.commitObject(b)
	if err != nil {
		return Relation{}, err
	}
	ancA, err := ancestors(ca)
	if err != nil {
		return Relation{}, err
	}
	ancB, err := ancestors(cb)
	if err != nil {
		return Relation{}, err
	}
	out := Relation{}
	out.AOnly, out.AOnlyCapped = countMissing(ancA, ancB, limit)
	out.BOnly, out.BOnlyCapped = countMissing(ancB, ancA, limit)
	bases, err := ca.MergeBase(cb)
	if err != nil {
		return Relation{}, fmt.Errorf("merge base of %s and %s: %w", a, b, err)
	}
	if len(bases) > 0 {
		out.MergeBase = bases[0].Hash.String()
	}
	out.MergeBases = len(bases)
	s.trace("related histories", "a", a, "b", b, "a_only", out.AOnly, "b_only", out.BOnly, "merge_base", out.MergeBase)
	return out, nil
}

// Unpublished counts, up to limit, the commits reachable from head that no
// commit of published reaches -- the local work no known remote copy holds
// -- and reports whether the count stopped at the limit. An empty published
// counts head's whole history.
func (s *Store) Unpublished(head string, published []string, limit int) (int, bool, error) {
	c, err := s.commitObject(head)
	if err != nil {
		return 0, false, err
	}
	mine, err := ancestors(c)
	if err != nil {
		return 0, false, err
	}
	// Walk the published histories once: a walk stops where an earlier one went
	known := map[plumbing.Hash]bool{}
	for _, p := range published {
		pc, err := s.commitObject(p)
		if err != nil {
			return 0, false, err
		}
		iter := object.NewCommitPreorderIter(pc, known, nil)
		err = iter.ForEach(func(cm *object.Commit) error {
			known[cm.Hash] = true
			return nil
		})
		iter.Close()
		if err != nil {
			return 0, false, walkError(p, err)
		}
	}
	n, capped := countMissing(mine, known, limit)
	s.trace("counted unpublished commits", "head", head, "published", len(published), "count", n, "capped", capped)
	return n, capped, nil
}

// Unique lists, newest first in go-git's pre-order walk, up to limit commits
// reachable from from and not from exclude ("" excludes nothing), and
// reports whether more remain.
func (s *Store) Unique(from, exclude string, limit int) ([]CommitInfo, bool, error) {
	cf, err := s.commitObject(from)
	if err != nil {
		return nil, false, err
	}
	seen := map[plumbing.Hash]bool{}
	if exclude != "" {
		ce, err := s.commitObject(exclude)
		if err != nil {
			return nil, false, err
		}
		if seen, err = ancestors(ce); err != nil {
			return nil, false, err
		}
	}
	iter := object.NewCommitPreorderIter(cf, seen, nil)
	defer iter.Close()
	var out []CommitInfo
	more := false
	err = iter.ForEach(func(c *object.Commit) error {
		if len(out) == limit {
			more = true
			return storer.ErrStop
		}
		out = append(out, toCommitInfo(c))
		return nil
	})
	if err != nil {
		return nil, false, walkError(from, err)
	}
	s.trace("listed unique commits", "from", from, "exclude", exclude, "count", len(out), "more", more)
	return out, more, nil
}

// ancestors returns every commit reachable from c, c included.
func ancestors(c *object.Commit) (map[plumbing.Hash]bool, error) {
	seen := map[plumbing.Hash]bool{}
	iter := object.NewCommitPreorderIter(c, nil, nil)
	defer iter.Close()
	err := iter.ForEach(func(cm *object.Commit) error {
		seen[cm.Hash] = true
		return nil
	})
	if err != nil {
		return nil, walkError(c.Hash.String(), err)
	}
	return seen, nil
}

// walkError maps a failed walk of from's history: a missing commit means
// the history is incomplete.
func walkError(from string, err error) error {
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		return fmt.Errorf("history of %s: %w", from, ErrIncompleteHistory)
	}
	return fmt.Errorf("walk history of %s: %w", from, err)
}

// countMissing counts the members of from absent from other, stopping at
// limit.
func countMissing(from, other map[plumbing.Hash]bool, limit int) (int, bool) {
	n := 0
	for h := range from {
		if other[h] {
			continue
		}
		if n == limit {
			return n, true
		}
		n++
	}
	return n, false
}

// remoteRefName validates a remote-tracking reference name relative to
// refs/remotes/ and returns the full name.
func remoteRefName(name string) (plumbing.ReferenceName, error) {
	if name == "" || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.Contains(name, "..") || strings.Contains(name, "//") {
		return "", fmt.Errorf("invalid remote reference name %q", name)
	}
	return plumbing.ReferenceName(remoteRefPrefix + name), nil
}
