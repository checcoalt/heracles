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

// RemoteFreshness classifies the remote state from when it was last verified,
// when a later attempt failed (zero when none did), the time now, and the stale
// threshold.
func RemoteFreshness(verifiedAt, failedAt, now time.Time, staleAfter time.Duration) Freshness {
	switch {
	case !failedAt.IsZero():
		return FreshnessUnverifiable
	case verifiedAt.IsZero():
		return FreshnessUnknown
	case now.Sub(verifiedAt) > staleAfter:
		return FreshnessStale
	default:
		return FreshnessCurrent
	}
}

// RemoteRefName names the remote-tracking reference, relative to refs/remotes/,
// that records where branch was in the linked repository when last seen.
func RemoteRefName(branch string) string { return "origin/" + branch }
