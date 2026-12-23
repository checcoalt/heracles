package vcs

import (
	"errors"
	"fmt"
	"time"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/orchestration/editing"
)

// Errors a caller can act on. Each maps to one structured reason on the
// wire (api: VersionControlError); the source-revision errors of the
// coordinator pass through unchanged.
var (
	// ErrNotLinked is returned for an operation that needs a binding on a
	// scenario that has none.
	ErrNotLinked = storage.ErrNotLinked
	// ErrAlreadyLinked is returned when linking a linked scenario.
	ErrAlreadyLinked = storage.ErrAlreadyLinked
	// ErrLinkAmbiguous is returned when the repository already holds a
	// scenario at the chosen path whose content differs from the local
	// sources: import that one, or choose a new path.
	ErrLinkAmbiguous = errors.New("the repository already holds a different scenario at this path")
	// ErrBindingChanged is returned when the binding (branch, path, link)
	// changed since the caller read it.
	ErrBindingChanged = errors.New("the scenario's branch or binding changed since it was read")
	// ErrPreparationExpired is returned for a commit preparation that is
	// unknown, expired, or made by a previous backend run.
	ErrPreparationExpired = errors.New("the commit preparation expired or does not exist")
	// ErrPreparationStale is returned when the sources no longer match the
	// prepared content, byte for byte.
	ErrPreparationStale = errors.New("the sources changed after the commit was prepared")
	// ErrDirtySources is returned when an operation that replaces the
	// sources finds them different from the current branch's tree.
	ErrDirtySources = errors.New("the sources have uncommitted changes")
	// ErrDeployActive is returned when the scenario is registered in the
	// runtime (starting, running, paused, or stopping).
	ErrDeployActive = errors.New("the scenario is deployed")
	// ErrRepositoryUnsupported wraps every refusal of a source repository:
	// not a repository, an unsupported layout, or an incomplete history.
	ErrRepositoryUnsupported = errors.New("unsupported source repository")
	// ErrRepositoryRootDenied is returned for a repository path outside the
	// configured roots.
	ErrRepositoryRootDenied = errors.New("the repository path is outside the configured local repository roots")
	// ErrLimitExceeded wraps every configured limit a subtree or replication
	// exceeds.
	ErrLimitExceeded = errors.New("a version control limit was exceeded")
	// ErrRecoveryNeeded is storage.ErrRecoveryNeeded.
	ErrRecoveryNeeded = storage.ErrRecoveryNeeded
	// ErrNoWorkBranch is returned for an operation that needs a work branch
	// distinct from the base -- a pull request -- while the base branch
	// itself is selected. Commits and pushes need none: they go to the
	// selected branch, the base included.
	ErrNoWorkBranch = errors.New("a pull request needs a work branch distinct from the base branch")
	// ErrNothingToCommit is returned when the sources equal the branch's
	// tree.
	ErrNothingToCommit = errors.New("the sources equal the branch's last commit; nothing to commit")
	// ErrBranchOriginRequired is returned for a branch creation naming no
	// known origin.
	ErrBranchOriginRequired = errors.New("a branch origin is required")
	// ErrMessageRequired is returned for an empty commit message.
	ErrMessageRequired = errors.New("a commit message is required")
	// ErrAuthorRequired is domainvcs.ErrAuthorRequired.
	ErrAuthorRequired = domainvcs.ErrAuthorRequired
	// ErrInvalidAuthor is domainvcs.ErrInvalidAuthor.
	ErrInvalidAuthor = domainvcs.ErrInvalidAuthor
	// ErrBranchExists is returned when creating a branch whose name another
	// one has, or holds as a folder.
	ErrBranchExists = errors.New("the branch name is taken")
	// ErrBranchNotFound is returned for an unknown branch.
	ErrBranchNotFound = errors.New("branch not found")
	// ErrInvalidBranchName is domainvcs.ErrInvalidBranchName.
	ErrInvalidBranchName = domainvcs.ErrInvalidBranchName
	// ErrInvalidScenarioPath is domainvcs.ErrInvalidScenarioPath.
	ErrInvalidScenarioPath = domainvcs.ErrInvalidScenarioPath
	// ErrScenarioNotInTarget is returned when the target branch holds no
	// scenario at the bound path.
	ErrScenarioNotInTarget = errors.New("the target branch holds no scenario at the bound path")
	// ErrHeadChanged is returned when the work branch moved since the
	// commit was prepared.
	ErrHeadChanged = errors.New("the branch moved since the commit was prepared")
	// ErrUnsupportedContent is domainvcs.ErrUnsupportedContent.
	ErrUnsupportedContent = domainvcs.ErrUnsupportedContent
	// ErrTooManyPreparations is returned when a scenario already has the
	// configured number of live preparations.
	ErrTooManyPreparations = errors.New("too many pending commit preparations for this scenario")
	// ErrNotRemote is returned for a remote operation on a scenario not
	// linked to a GitHub repository.
	ErrNotRemote = errors.New("the scenario is not linked to a GitHub repository")
	// ErrInvalidRemoteName is returned for an owner or repository name
	// GitHub would not accept.
	ErrInvalidRemoteName = errors.New("invalid GitHub owner or repository name")
	// ErrRemoteUnavailable is returned when GitHub could not be reached,
	// timed out, failed, or answered outside the protocol.
	ErrRemoteUnavailable = errors.New("GitHub is unreachable or failing")
	// ErrRemoteNotFound is returned when the repository or branch does not
	// exist or is not visible to the authorized account and app.
	ErrRemoteNotFound = errors.New("the GitHub repository was not found or is not accessible to this authorization")
	// ErrRemoteAccessDenied is returned when the authorization may not do
	// this on the repository (no write access for the account or the GitHub
	// App's installation).
	ErrRemoteAccessDenied = errors.New("this GitHub authorization may not do this on the repository")
	// ErrRemoteMoved is returned when GitHub answered with a redirect (a
	// renamed or transferred repository), which is never followed.
	ErrRemoteMoved = errors.New("the GitHub repository moved; link it under its new name")
	// ErrRemoteChanged is returned when the remote branch moved since the
	// client read it; nothing was sent.
	ErrRemoteChanged = errors.New("the remote branch moved since it was read")
	// ErrPushRejected is returned when GitHub received a push and refused
	// it: certain, the remote branch did not move.
	ErrPushRejected = errors.New("GitHub refused the push")
	// ErrBranchProtected is returned when GitHub refused a push because the
	// branch is protected (branch protection or a ruleset): certain, the
	// remote branch did not move, and only GitHub's settings can change it.
	ErrBranchProtected = errors.New("GitHub refused the push: the branch is protected")
	// ErrPushUncertain is returned when a push failed after its request was
	// sent in full: it may have been applied. It must be verified before
	// another push.
	ErrPushUncertain = errors.New("the push may have reached GitHub; its outcome is unknown until verified")
	// ErrPushPending is returned while a push is in flight or its outcome is
	// still uncertain.
	ErrPushPending = errors.New("a push of this scenario is in flight or awaits verification")
	// ErrDiverged is returned when local and remote histories each have
	// commits the other lacks: a merge is needed, outside Heracles.
	ErrDiverged = errors.New("the local and remote histories diverged; merge them outside Heracles")
	// ErrTargetChanged is returned when the remote-tracking commit an update
	// would apply is not the one the client saw.
	ErrTargetChanged = errors.New("the remote state changed since it was read")
	// ErrRemoteNotFetched is returned when an update needs a remote branch
	// that was never fetched, or that the remote does not have.
	ErrRemoteNotFetched = errors.New("the remote branch has not been fetched")
	// ErrPublicationRequired is returned when an operation needs a
	// publication repository and none is chosen.
	ErrPublicationRequired = errors.New("choose a publication repository first")
	// ErrPublicationInvalid is returned for a publication repository that is
	// neither the base repository nor a fork in its network.
	ErrPublicationInvalid = errors.New("the publication repository must be the base repository or an existing fork of its network")
	// ErrNothingToPush is returned when the remote branch already has the
	// local commit.
	ErrNothingToPush = errors.New("the remote branch already has every local commit")
	// ErrRemoteAhead is returned when the remote branch has commits the
	// local one lacks and none of its own to publish: pull them first.
	ErrRemoteAhead = errors.New("the remote branch has commits the local branch lacks; pull them first")
	// ErrHeadNotPublished is returned when a pull request would propose
	// commits the publication repository does not have: push them first.
	ErrHeadNotPublished = errors.New("the work branch's commits are not published")
	// ErrPreviewStale is returned when the branches moved since the pull
	// request preview the client confirms.
	ErrPreviewStale = errors.New("the preview is out of date: the branches moved since it was read")
	// ErrNothingToPropose is returned when the base already holds every
	// commit of the work branch, or shares no history with it.
	ErrNothingToPropose = errors.New("there is nothing to propose")
	// ErrPreviewIncomplete is returned when the preview cannot show the whole
	// proposal (too many files, several merge bases): creation from
	// Heracles is refused, the pull request can be opened on GitHub.
	ErrPreviewIncomplete = errors.New("the preview cannot show the whole proposal")
	// ErrPullRequestPending is returned while a pull request creation, or a
	// verification, is in flight or awaits verification.
	ErrPullRequestPending = errors.New("a pull request creation is in flight or awaits verification")
	// ErrPullRequestUncertain is returned when a creation may or may not have
	// reached GitHub: verify before creating again.
	ErrPullRequestUncertain = errors.New("the pull request creation may or may not have reached GitHub")
	// ErrPullRequestRejected is returned when GitHub refused the creation.
	ErrPullRequestRejected = errors.New("GitHub refused the pull request")
	// ErrPullRequestInvalid is returned for a title or description GitHub
	// would refuse, or a creation without the preview's commits.
	ErrPullRequestInvalid = errors.New("the pull request's title or description is not valid")
	// ErrRemoteOperationPending is returned when a removal would discard
	// the record of a push or pull request creation still to be verified.
	ErrRemoteOperationPending = errors.New("a remote operation still awaits verification")
	// ErrHistoryLossUnacknowledged is returned when a linked scenario would
	// be deleted or unlinked without the token of an inspection of its
	// state: its local Git history would go unseen.
	ErrHistoryLossUnacknowledged = errors.New("removing this scenario's Git storage requires inspecting and confirming it first")
	// ErrEditingInProgress is editing.ErrEditingInProgress: an editing
	// session holds the scenario, so it cannot be deleted or unlinked.
	ErrEditingInProgress = editing.ErrEditingInProgress
	// ErrRemovalStale is returned when the scenario changed since the
	// removal summary the client confirms.
	ErrRemovalStale = errors.New("the scenario changed since its removal summary was read")
	// ErrRecoveryFailed is returned when the recovery archive could not be
	// written or verified: nothing was removed.
	ErrRecoveryFailed = errors.New("the recovery archive could not be written; nothing was removed")
	// ErrRecoveryCorrupt is storage.ErrRecoveryCorrupt.
	ErrRecoveryCorrupt = storage.ErrRecoveryCorrupt
	// ErrRecoveryNotFound is storage.ErrRecoveryNotFound.
	ErrRecoveryNotFound = storage.ErrRecoveryNotFound
)

// RemoteRateLimitedError is a GitHub rate limit with the wait it asks for.
type RemoteRateLimitedError struct {
	RetryAfter time.Duration
}

// Error implements error.
func (e *RemoteRateLimitedError) Error() string {
	return fmt.Sprintf("GitHub's rate limit was reached; retry after %s", e.RetryAfter)
}

// DivergedError details a divergence: the two heads, their merge base ("" when
// none), and the commits only each side has (capped).
type DivergedError struct {
	Local, Remote, MergeBase string
	LocalOnly, RemoteOnly    int
}

// Error implements error.
func (e *DivergedError) Error() string {
	return fmt.Sprintf("%s: local %s has %d commits the remote %s lacks, which has %d of its own (merge base %q)",
		ErrDiverged, short(e.Local), e.LocalOnly, short(e.Remote), e.RemoteOnly, short(e.MergeBase))
}

// Is makes a *DivergedError match ErrDiverged.
func (e *DivergedError) Is(target error) bool { return target == ErrDiverged }

// short is a commit id's short form for messages.
func short(hash string) string {
	if len(hash) > 7 {
		return hash[:7]
	}
	return hash
}
