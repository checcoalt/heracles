package vcs

import (
	"errors"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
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
	// ErrRepositoryMissing is returned for a linked scenario whose Git
	// repository is gone from its storage: it can only be unlinked.
	ErrRepositoryMissing = errors.New("the scenario's Git repository is missing from its storage")
	// ErrPreparationExpired is returned for a commit preparation that is
	// unknown, expired, replaced by a newer one, or made by a previous backend
	// run.
	ErrPreparationExpired = errors.New("the commit preparation expired or does not exist")
	// ErrDirtySources is returned when an operation that replaces the
	// sources finds them different from the current branch's tree.
	ErrDirtySources = errors.New("the sources have uncommitted changes")
	// ErrIgnoredCollision is storage.ErrIgnoredCollision.
	ErrIgnoredCollision = storage.ErrIgnoredCollision
	// ErrDeployActive is returned when the scenario is registered in the
	// runtime (starting, running, paused, or stopping).
	ErrDeployActive = errors.New("the scenario is deployed")
	// ErrRepositoryUnsupported wraps every refusal of a source repository:
	// not a repository, an unsupported layout, or an incomplete history.
	ErrRepositoryUnsupported = errors.New("unsupported source repository")
	// ErrRepositoryRootDenied is returned for a repository path outside the
	// configured roots.
	ErrRepositoryRootDenied = errors.New("the repository path is outside the configured local repository roots")
	// ErrLimitExceeded is domainvcs.ErrLimitExceeded.
	ErrLimitExceeded = domainvcs.ErrLimitExceeded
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
	// ErrMessageRequired is returned for an empty commit message.
	ErrMessageRequired = errors.New("a commit message is required")
	// ErrAuthorRequired is returned while the configuration names no complete
	// commit author.
	ErrAuthorRequired = errors.New("commits need an author: set vcs.author_name and vcs.author_email")
	// ErrBranchExists is domainvcs.ErrRefExists.
	ErrBranchExists = domainvcs.ErrRefExists
	// ErrBranchNotFound is domainvcs.ErrRefNotFound.
	ErrBranchNotFound = domainvcs.ErrRefNotFound
	// ErrInvalidBranchName is domainvcs.ErrInvalidBranchName.
	ErrInvalidBranchName = domainvcs.ErrInvalidBranchName
	// ErrInvalidScenarioPath is domainvcs.ErrInvalidScenarioPath.
	ErrInvalidScenarioPath = domainvcs.ErrInvalidScenarioPath
	// ErrScenarioNotInTarget is returned when the target branch holds no
	// scenario at the bound path.
	ErrScenarioNotInTarget = errors.New("the target branch holds no scenario at the bound path")
	// ErrHeadChanged is returned when the branch moved since the caller read
	// it.
	ErrHeadChanged = errors.New("the branch moved since it was read")
	// ErrUnsupportedContent is domainvcs.ErrUnsupportedContent.
	ErrUnsupportedContent = domainvcs.ErrUnsupportedContent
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
	ErrRemoteNotFound = errors.New("the GitHub repository or branch was not found or is not accessible to this authorization")
	// ErrRemoteAccessDenied is returned when the authorization may not do
	// this on the repository (no write access for the account or the GitHub
	// App's installation).
	ErrRemoteAccessDenied = errors.New("this GitHub authorization may not do this on the repository")
	// ErrRemoteMoved is returned when GitHub answered with a redirect (a
	// renamed or transferred repository), which is never followed.
	ErrRemoteMoved = errors.New("the GitHub repository moved; link it under its new name")
	// ErrPushRejected is returned when GitHub received a push and refused
	// it: certain, the remote branch did not move.
	ErrPushRejected = errors.New("GitHub refused the push")
	// ErrBranchProtected is returned when GitHub refused a push because the
	// branch is protected (branch protection or a ruleset): certain, the
	// remote branch did not move, and only GitHub's settings can change it.
	ErrBranchProtected = errors.New("GitHub refused the push: the branch is protected")
	// ErrPushUncertain is domainvcs.ErrOutcomeUnknown.
	ErrPushUncertain = domainvcs.ErrOutcomeUnknown
	// ErrRemoteAhead is domainvcs.ErrRemoteAhead.
	ErrRemoteAhead = domainvcs.ErrRemoteAhead
	// ErrDiverged is returned when the selected branch and the branch of GitHub
	// an update would apply each have commits the other lacks.
	ErrDiverged = errors.New("this branch and GitHub's each have commits the other lacks; merge them outside Heracles")
	// ErrRemoteNotFetched is returned when an update names a branch that GitHub
	// did not have at the last fetch.
	ErrRemoteNotFetched = errors.New("GitHub did not have the branch when it was last checked")
	// ErrHeadNotPublished is returned when a pull request would leave out
	// commits that GitHub does not have.
	ErrHeadNotPublished = errors.New("the work branch has commits that are not on GitHub; push them first")
	// ErrPreviewStale is returned when the work branch, here or on GitHub, is
	// not at the commit of the preview the client confirms.
	ErrPreviewStale = errors.New("the preview is out of date: the work branch moved since it was read")
	// ErrNothingToPropose is returned when the base already holds every
	// commit of the work branch, or shares no history with it.
	ErrNothingToPropose = errors.New("there is nothing to propose: the base branch has every commit of the work branch, or shares no history with it")
	// ErrPullRequestUncertain is returned when a creation may or may not have
	// reached GitHub. Another one reuses the pull request if it is open.
	ErrPullRequestUncertain = errors.New("the pull request may have reached GitHub; open it again, and it is reused if it did")
	// ErrPullRequestRejected is returned when GitHub refused the creation.
	ErrPullRequestRejected = errors.New("GitHub refused the pull request")
	// ErrPullRequestInvalid is returned for a creation without a title.
	ErrPullRequestInvalid = errors.New("a pull request needs a title")
	// ErrRemoteOperationPending is returned while a push or a pull request
	// of the scenario is being sent, by what cannot run beside it.
	ErrRemoteOperationPending = errors.New("a push or a pull request of this scenario is being sent; wait for it to end")
	// ErrHistoryLossUnacknowledged is returned when a linked scenario would
	// be deleted or replaced without the token of an inspection of its
	// state: its local Git history would go unseen.
	ErrHistoryLossUnacknowledged = errors.New("removing this scenario's Git storage requires inspecting and confirming it first")
	// ErrRemovalStale is returned when the scenario changed since the
	// removal summary the client confirms.
	ErrRemovalStale = errors.New("the scenario changed since its removal summary was read")
	// ErrRemoteRateLimited is returned, with the wait GitHub asks for in the
	// text, at GitHub's rate limit.
	ErrRemoteRateLimited = errors.New("GitHub's rate limit was reached")
)
