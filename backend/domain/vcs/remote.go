package vcs

import "time"

// Freshness says how far the remote state a scenario shows can be trusted.
type Freshness int

// The freshness values.
const (
	// FreshnessUnknown: the remote was never verified.
	FreshnessUnknown Freshness = iota + 1
	// FreshnessCurrent: the last verification succeeded within the stale
	// threshold.
	FreshnessCurrent
	// FreshnessStale: the last verification succeeded longer ago than the
	// threshold.
	FreshnessStale
	// FreshnessUnverifiable: the last attempt to verify failed.
	FreshnessUnverifiable
)

// RemoteFreshness classifies the remote state from when it was last
// verified, whether the last attempt failed, the time now, and the stale
// threshold.
func RemoteFreshness(verifiedAt time.Time, lastFailed bool, now time.Time, staleAfter time.Duration) Freshness {
	switch {
	case lastFailed:
		return FreshnessUnverifiable
	case verifiedAt.IsZero():
		return FreshnessUnknown
	case now.Sub(verifiedAt) > staleAfter:
		return FreshnessStale
	default:
		return FreshnessCurrent
	}
}

// RelationKind classifies two commits' histories.
type RelationKind int

// The relation kinds, from the point of view of the first commit (local)
// against the second (target).
const (
	// RelationSame: the same commit.
	RelationSame RelationKind = iota + 1
	// RelationAhead: the target is an ancestor of local; nothing to apply.
	RelationAhead
	// RelationBehind: local is an ancestor of the target; a fast-forward.
	RelationBehind
	// RelationDiverged: each has commits the other lacks; a merge is needed,
	// outside Heracles.
	RelationDiverged
)

// Classify reads a Relation computed with local first and the target
// second, with a limit of at least 1.
func Classify(r Relation) RelationKind {
	switch {
	case r.AOnly == 0 && r.BOnly == 0:
		return RelationSame
	case r.BOnly == 0:
		return RelationAhead
	case r.AOnly == 0:
		return RelationBehind
	default:
		return RelationDiverged
	}
}

// Remote-tracking reference namespaces: what the base repository's and the
// publication repository's branches pointed to when last observed.
const (
	BaseRemote        = "base"
	PublicationRemote = "publication"
)

// RemoteRefName names the remote-tracking reference of branch on remote
// (BaseRemote or PublicationRemote), relative to refs/remotes/.
func RemoteRefName(remote, branch string) string {
	return remote + "/" + branch
}
