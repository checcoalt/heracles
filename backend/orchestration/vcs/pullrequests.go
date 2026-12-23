package vcs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	domaingithub "heracles/backend/domain/github"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/logging"
)

// PullRequestSide is one side of the pair a pull request joins: the
// repository by its verified identity, the branch, and the commit observed
// on GitHub.
type PullRequestSide struct {
	Repository RemoteRepository
	Branch     string
	SHA        string
}

// PullRequestInfo is an open pull request of the pair, as GitHub reported it.
type PullRequestInfo struct {
	Number int
	Draft  bool
	Title  string
	// URL is the pull request's page on GitHub, checked against the base
	// repository and the number.
	URL       string
	Author    string
	HeadSHA   string
	BaseSHA   string
	CreatedAt time.Time
}

// PullRequestPreview is what a pull request of the work branch toward the
// base branch would propose, read without creating anything.
type PullRequestPreview struct {
	// Account is the GitHub account a creation would be made as.
	Account string
	// BindingState is the binding the preview read, to confirm a creation
	// with.
	BindingState string
	Head         PullRequestSide
	Base         PullRequestSide
	// LocalHead is the work branch's local head; Unpublished counts local
	// commits the publication lacks (capped).
	LocalHead          string
	Unpublished        int
	UnpublishedCapped  bool
	MergeBase          string
	MultipleMergeBases bool
	// Commits are the proposal's commits, newest first, capped.
	Commits       []CommitInfo
	CommitsCapped bool
	// Changes are the whole proposal's changed paths across the repository
	// (merge-base semantics, renames detected); ChangesComplete is false
	// when github.pull_request_max_files cut the list.
	Changes         []Change
	ChangesComplete bool
	// PatchTruncated reports that github.pull_request_diff_max_bytes cut
	// the patch text; every change still has its summary.
	PatchTruncated bool
	// ScenarioPath is the scenario's directory in the repository
	// (vcs.RootScenarioPath for the root), for an optional filter;
	// OutsideChanges counts the changes outside it, none for the root.
	ScenarioPath   string
	OutsideChanges int
	// Uncommitted counts the saved changes not committed: never proposed.
	Uncommitted int
	// Open is the open pull request of the pair, nil when none.
	Open *PullRequestInfo
	// Blocked is why a new pull request cannot be created from here, nil
	// when it can (an open one is reused instead of created).
	Blocked error
	// SuggestedTitle and SuggestedBody prefill the creation form.
	SuggestedTitle string
	SuggestedBody  string
}

// PullRequestRequest confirms a creation with what its preview showed.
type PullRequestRequest struct {
	ExpectedBinding string
	HeadSHA         string
	BaseSHA         string
	Title           string
	Body            string
}

// PullRequestOutcome is how a creation ended.
type PullRequestOutcome int

// The outcomes of a creation.
const (
	// PullRequestCreated: GitHub created it.
	PullRequestCreated PullRequestOutcome = iota + 1
	// PullRequestReused: an open pull request of the pair already existed.
	PullRequestReused
)

// PullRequestResult is a creation's outcome.
type PullRequestResult struct {
	Outcome     PullRequestOutcome
	PullRequest *PullRequestInfo
	// HeadMoved reports a created pull request whose head is not the commit
	// the preview showed: the branch moved during the creation. The pull
	// request is left as GitHub made it.
	HeadMoved bool
}

// prTarget is what a pull request operation reads under the lock.
type prTarget struct {
	binding   Binding
	localHead string
}

// readPullRequestTarget reads, under the lock, the binding and the work
// branch's head, requiring a remote, a publication, and a work branch
// distinct from the base (ErrNoWorkBranch): a pull request proposes one
// branch to another.
func (s *Service) readPullRequestTarget(ctx context.Context, id string) (prTarget, error) {
	var t prTarget
	_, err := s.sources.Read(ctx, id, func() error {
		binding, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		if err := requirePublication(id, binding); err != nil {
			return err
		}
		if binding.WorkBranch == "" {
			return ErrNoWorkBranch
		}
		if t.localHead, err = store.Branch(binding.WorkBranch); err != nil {
			return repositoryError(err)
		}
		t.binding = binding
		return nil
	})
	return t, err
}

// prPair names the pair of a binding.
func prPair(b Binding) (base, head domaingithub.RepositoryRef) {
	return domaingithub.RepositoryRef{ID: b.Remote.Base.ID, Owner: b.Remote.Base.Owner, Name: b.Remote.Base.Name},
		domaingithub.RepositoryRef{ID: b.Remote.Publication.ID, Owner: b.Remote.Publication.Owner, Name: b.Remote.Publication.Name}
}

// prLimits are the configured bounds of the pull request calls.
func (s *Service) prLimits() domaingithub.PullRequestLimits {
	g := s.cfg.GitHub
	return domaingithub.PullRequestLimits{MaxBytes: g.PullRequestResponseMaxBytes, MaxMessageBytes: g.RemoteMessageMaxBytes}
}

// remoteHead reads branch's commit on repository repo from its
// advertisement, "" when the branch is absent.
func (s *Service) remoteHead(ctx context.Context, auth RemoteAuthorization, repo RemoteRepository, branch string) (string, error) {
	refs, err := withToken(ctx, auth, func(token string) ([]Ref, error) {
		r, err := s.remoteOf(repo.Owner, repo.Name, token)
		if err != nil {
			return nil, err
		}
		return r.Branches(ctx, s.transferLimits())
	})
	if err != nil {
		return "", remoteFailure(ctx, auth, err)
	}
	for _, ref := range refs {
		if ref.Name == branch {
			return ref.Hash, nil
		}
	}
	return "", nil
}

// openPullRequest returns the open pull request of b's pair, matched by
// numeric ids, nil when there is none.
func (s *Service) openPullRequest(ctx context.Context, auth RemoteAuthorization, b Binding) (*PullRequestInfo, error) {
	base, head := prPair(b)
	spec := head.Owner + ":" + b.WorkBranch
	prs, err := withToken(ctx, auth, func(token string) ([]domaingithub.PullRequest, error) {
		return s.repos.OpenPullRequests(ctx, token, base.Owner, base.Name, domaingithub.PullRequestQuery{Head: spec, Base: b.BaseBranch}, s.prLimits())
	})
	if err != nil {
		return nil, remoteFailure(ctx, auth, err)
	}
	for _, pr := range prs {
		if domaingithub.MatchesPullRequestPair(pr, base, head, b.WorkBranch, b.BaseBranch) {
			info := pullRequestInfo(pr)
			return &info, nil
		}
	}
	return nil, nil
}

// pullRequestInfo converts a validated pull request.
func pullRequestInfo(pr domaingithub.PullRequest) PullRequestInfo {
	return PullRequestInfo{Number: pr.Number, Draft: pr.Draft, Title: pr.Title, URL: pr.HTMLURL, Author: pr.Author,
		HeadSHA: pr.Head.SHA, BaseSHA: pr.Base.SHA, CreatedAt: pr.CreatedAt}
}

// PreviewPullRequest reads what a pull request from the work branch to the
// base branch would propose: both repositories re-verified, their heads,
// the pair's open pull request and, from the local objects, the commits and
// changes since the merge base. It creates nothing; a refusal is in
// Blocked.
func (s *Service) PreviewPullRequest(ctx context.Context, auth RemoteAuthorization, id string) (PullRequestPreview, error) {
	if err := s.requireRemotes(); err != nil {
		return PullRequestPreview{}, err
	}
	t, err := s.readPullRequestTarget(ctx, id)
	if err != nil {
		return PullRequestPreview{}, err
	}
	rctx, cancel := s.remoteContext(ctx, auth)
	defer cancel()
	b := t.binding
	p := PullRequestPreview{
		Account:      auth.Login(),
		BindingState: b.State,
		Head:         PullRequestSide{Repository: b.Remote.Publication, Branch: b.WorkBranch},
		Base:         PullRequestSide{Repository: b.Remote.Base, Branch: b.BaseBranch},
		LocalHead:    t.localHead,
		ScenarioPath: b.Path,
	}
	for _, repo := range []RemoteRepository{b.Remote.Base, b.Remote.Publication} {
		if err := s.confirmIdentity(rctx, auth, repo); err != nil {
			return PullRequestPreview{}, err
		}
	}
	if p.Base.SHA, err = s.remoteHead(rctx, auth, b.Remote.Base, b.BaseBranch); err != nil {
		return PullRequestPreview{}, err
	}
	if p.Base.SHA == "" {
		return PullRequestPreview{}, fmt.Errorf("the base branch %q is gone from GitHub: %w", b.BaseBranch, ErrBranchNotFound)
	}
	if p.Head.SHA, err = s.remoteHead(rctx, auth, b.Remote.Publication, b.WorkBranch); err != nil {
		return PullRequestPreview{}, err
	}
	if p.Open, err = s.openPullRequest(rctx, auth, b); err != nil {
		return PullRequestPreview{}, err
	}
	if err := rctx.Err(); err != nil {
		return PullRequestPreview{}, remoteFailure(rctx, auth, err)
	}
	_, err = s.sources.Read(ctx, id, func() error {
		current, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		if current.State != b.State {
			return ErrBindingChanged
		}
		uncommitted, err := s.uncommittedCount(ctx, id, store, current, t.localHead)
		if err != nil {
			return err
		}
		p.Uncommitted = uncommitted
		return s.describeProposal(ctx, store, &p)
	})
	if err != nil {
		return PullRequestPreview{}, err
	}
	return p, nil
}

// uncommittedCount counts the saved changes not committed on head.
func (s *Service) uncommittedCount(ctx context.Context, id string, store domainvcs.Store, b Binding, head string) (int, error) {
	committed, err := subtreeOrEmpty(store, head, srcPrefix(b))
	if err != nil {
		return 0, err
	}
	working, err := s.workingFiles(ctx, id, store, b, head, s.cache(id))
	if err != nil {
		return 0, err
	}
	return len(domainvcs.Compare(working, committed)), nil
}

// describeProposal fills a preview's publication check, commits, and
// changes from the store. The caller holds the scenario lock.
func (s *Service) describeProposal(ctx context.Context, store domainvcs.Store, p *PullRequestPreview) error {
	limit := s.cfg.VCS.HistoryPageSize
	block := func(err error) {
		if p.Blocked == nil {
			p.Blocked = err
		}
	}
	if p.Head.SHA == "" {
		var published []string
		if known, err := store.HasObject(p.Base.SHA); err != nil {
			return err
		} else if known {
			published = append(published, p.Base.SHA)
		}
		n, capped, err := store.Unpublished(p.LocalHead, published, limit)
		if err != nil {
			return err
		}
		p.Unpublished, p.UnpublishedCapped = n, capped
		block(fmt.Errorf("%w: the work branch is not on the publication repository; push it first", ErrHeadNotPublished))
		return nil
	}
	for _, sha := range []string{p.Head.SHA, p.Base.SHA} {
		known, err := store.HasObject(sha)
		if err != nil {
			return err
		}
		if !known {
			block(fmt.Errorf("%w: GitHub holds commits this installation has not fetched; fetch first", ErrRemoteNotFetched))
			return nil
		}
	}
	if p.Head.SHA != p.LocalHead {
		rel, err := store.Relation(p.LocalHead, p.Head.SHA, limit)
		if err != nil {
			return err
		}
		if domainvcs.Classify(rel) == domainvcs.RelationAhead {
			p.Unpublished, p.UnpublishedCapped = rel.AOnly, rel.AOnlyCapped
			block(fmt.Errorf("%w: %d local commits are not published; push them first", ErrHeadNotPublished, rel.AOnly))
		} else {
			block(fmt.Errorf("%w: the published work branch is not the local one; fetch and pull first", ErrRemoteChanged))
		}
	}
	rel, err := store.Relation(p.Head.SHA, p.Base.SHA, limit)
	if err != nil {
		return err
	}
	p.MergeBase, p.MultipleMergeBases = rel.MergeBase, rel.MergeBases > 1
	switch {
	case rel.MergeBase == "":
		block(fmt.Errorf("%w: the work branch shares no history with the base", ErrNothingToPropose))
		return nil
	case rel.AOnly == 0:
		block(fmt.Errorf("%w: the base already contains every commit of the work branch", ErrNothingToPropose))
		return nil
	case p.MultipleMergeBases:
		block(fmt.Errorf("%w: the histories have several merge bases; GitHub's view may differ, open the pull request there", ErrPreviewIncomplete))
	}
	if p.Commits, p.CommitsCapped, err = store.Unique(p.Head.SHA, p.Base.SHA, limit); err != nil {
		return err
	}
	fromTree, err := store.TreeOf(rel.MergeBase)
	if err != nil {
		return err
	}
	toTree, err := store.TreeOf(p.Head.SHA)
	if err != nil {
		return err
	}
	g := s.cfg.GitHub
	diff, err := store.DiffTrees(ctx, fromTree, toTree, "", s.proposalDiffOptions())
	if err != nil {
		return err
	}
	p.ChangesComplete, p.PatchTruncated = len(diff.Changes) <= g.PullRequestMaxFiles, diff.Truncated
	p.Changes = diff.Changes
	if !p.ChangesComplete {
		p.Changes = diff.Changes[:g.PullRequestMaxFiles]
		block(fmt.Errorf("%w: the proposal changes more than %d files; review it on GitHub", ErrPreviewIncomplete, g.PullRequestMaxFiles))
	}
	for _, c := range diff.Changes {
		if !domainvcs.InScenario(p.ScenarioPath, c.Path) && (c.FromPath == "" || !domainvcs.InScenario(p.ScenarioPath, c.FromPath)) {
			p.OutsideChanges++
		}
	}
	p.SuggestedTitle, p.SuggestedBody = suggestPullRequest(p.Commits, p.CommitsCapped, p.Head.Branch)
	return nil
}

// proposalDiffOptions are the configured bounds of a proposal's diff, with
// rename detection on when both rename settings are positive.
func (s *Service) proposalDiffOptions() domainvcs.DiffOptions {
	g := s.cfg.GitHub
	opts := domainvcs.DiffOptions{MaxPatchBytes: g.PullRequestDiffMaxBytes, MaxFileBytes: s.cfg.VCS.DiffMaxFileBytes}
	if g.PullRequestRenameSimilarity > 0 && g.PullRequestRenameLimit > 0 {
		opts.DetectRenames, opts.RenameScore, opts.RenameLimit = true, uint(g.PullRequestRenameSimilarity), uint(g.PullRequestRenameLimit)
	}
	return opts
}

// suggestPullRequest proposes a title -- the only commit's summary, else
// the branch -- and a body listing the commits.
func suggestPullRequest(commits []CommitInfo, capped bool, branch string) (string, string) {
	title := branch
	if len(commits) == 1 {
		title = firstLine(commits[0].Message)
	}
	var body strings.Builder
	for _, c := range commits {
		fmt.Fprintf(&body, "- %s\n", firstLine(c.Message))
	}
	if capped {
		body.WriteString("- ...\n")
	}
	return title, body.String()
}

// firstLine is a commit message's summary line.
func firstLine(message string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(message), "\n")
	return strings.TrimSpace(line)
}

// validatePullRequest checks a creation's title and description.
func (s *Service) validatePullRequest(req PullRequestRequest) error {
	g := s.cfg.GitHub
	switch {
	case strings.TrimSpace(req.Title) == "":
		return fmt.Errorf("%w: a title is required", ErrPullRequestInvalid)
	case !utf8.ValidString(req.Title) || !utf8.ValidString(req.Body):
		return fmt.Errorf("%w: title and description must be text", ErrPullRequestInvalid)
	case len(req.Title) > g.PullRequestTitleMaxBytes:
		return fmt.Errorf("%w: the title exceeds %d bytes", ErrPullRequestInvalid, g.PullRequestTitleMaxBytes)
	case len(req.Body) > g.PullRequestBodyMaxBytes:
		return fmt.Errorf("%w: the description exceeds %d bytes", ErrPullRequestInvalid, g.PullRequestBodyMaxBytes)
	case req.HeadSHA == "" || req.BaseSHA == "":
		return fmt.Errorf("%w: the commits of the preview are required", ErrPullRequestInvalid)
	}
	return nil
}

// CreatePullRequest opens the pull request a preview showed. Under the lock
// it applies the preview's checks at the confirmed commits; without the lock
// it re-reads both branches, reuses an open pull request of the pair, or
// creates one. An outcome GitHub did not confirm is ErrPullRequestUncertain,
// and needs no record: another creation finds the pull request and reuses it.
func (s *Service) CreatePullRequest(ctx context.Context, auth RemoteAuthorization, id string, req PullRequestRequest) (PullRequestResult, error) {
	if err := s.requireRemotes(); err != nil {
		return PullRequestResult{}, err
	}
	if err := s.validatePullRequest(req); err != nil {
		return PullRequestResult{}, err
	}
	if !s.beginPublish(id) {
		return PullRequestResult{}, ErrRemoteOperationPending
	}
	defer s.endPublish(id)
	var binding Binding
	_, err := s.sources.Read(ctx, id, func() error {
		b, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		if err := checkBinding(b, req.ExpectedBinding); err != nil {
			return err
		}
		if err := requirePublication(id, b); err != nil {
			return err
		}
		if b.WorkBranch == "" {
			return ErrNoWorkBranch
		}
		head, err := store.Branch(b.WorkBranch)
		if err != nil {
			return repositoryError(err)
		}
		if head != req.HeadSHA {
			return fmt.Errorf("%w: the work branch moved since the preview", ErrPreviewStale)
		}
		// The preview's policy, applied here at the confirmed commits: a
		// proposal the preview would block is refused whoever calls.
		proposal := PullRequestPreview{Head: PullRequestSide{SHA: req.HeadSHA}, Base: PullRequestSide{SHA: req.BaseSHA}, LocalHead: head, ScenarioPath: b.Path}
		if err := s.describeProposal(ctx, store, &proposal); err != nil {
			return err
		}
		if proposal.Blocked != nil {
			return proposal.Blocked
		}
		binding = b
		return nil
	})
	if err != nil {
		return PullRequestResult{}, err
	}
	return s.sendPullRequest(ctx, auth, binding, req)
}

// sendPullRequest runs the creation itself, without any lock.
func (s *Service) sendPullRequest(ctx context.Context, auth RemoteAuthorization, b Binding, req PullRequestRequest) (PullRequestResult, error) {
	logging.Trace(ctx, s.logger, "send pull request", "base", b.BaseBranch, "head", b.WorkBranch)
	rctx, cancel := s.remoteContext(ctx, auth)
	defer cancel()
	for _, repo := range []RemoteRepository{b.Remote.Base, b.Remote.Publication} {
		if err := s.confirmIdentity(rctx, auth, repo); err != nil {
			return PullRequestResult{}, err
		}
	}
	baseSHA, err := s.remoteHead(rctx, auth, b.Remote.Base, b.BaseBranch)
	if err != nil {
		return PullRequestResult{}, err
	}
	headSHA, err := s.remoteHead(rctx, auth, b.Remote.Publication, b.WorkBranch)
	if err != nil {
		return PullRequestResult{}, err
	}
	switch {
	case baseSHA == "":
		return PullRequestResult{}, fmt.Errorf("the base branch %q is gone from GitHub: %w", b.BaseBranch, ErrBranchNotFound)
	case headSHA == "":
		return PullRequestResult{}, fmt.Errorf("%w: the work branch is not on the publication repository; push it first", ErrHeadNotPublished)
	case baseSHA != req.BaseSHA || headSHA != req.HeadSHA:
		return PullRequestResult{}, fmt.Errorf("%w: the branches on GitHub moved since the preview", ErrPreviewStale)
	}
	if open, err := s.openPullRequest(rctx, auth, b); err != nil {
		return PullRequestResult{}, err
	} else if open != nil {
		logging.FromContext(ctx, s.logger).Debug("open pull request reused", "number", open.Number, "base", b.BaseBranch, "head", b.WorkBranch)
		return PullRequestResult{Outcome: PullRequestReused, PullRequest: open}, nil
	}
	base, head := prPair(b)
	spec, headRepo := domaingithub.PullRequestHead(base, head, b.WorkBranch)
	pr, err := withToken(rctx, auth, func(token string) (domaingithub.PullRequest, error) {
		return s.repos.CreatePullRequest(rctx, token, base.Owner, base.Name,
			domaingithub.NewPullRequest{Title: req.Title, Body: req.Body, Head: spec, HeadRepo: headRepo, Base: b.BaseBranch}, s.prLimits())
	})
	var validation *domaingithub.ValidationError
	switch {
	case err == nil:
		if !domaingithub.MatchesPullRequestPair(pr, base, head, b.WorkBranch, b.BaseBranch) {
			// Created, but not the pair asked for: only a search can say what
			// exists now.
			return PullRequestResult{}, fmt.Errorf("%w: GitHub answered with a pull request of another pair", ErrPullRequestUncertain)
		}
		info := pullRequestInfo(pr)
		return PullRequestResult{Outcome: PullRequestCreated, PullRequest: &info, HeadMoved: pr.Head.SHA != req.HeadSHA}, nil
	case errors.As(err, &validation):
		// A refusal is not proof that one exists: search, and reuse only a
		// pull request that matches the pair.
		open, lerr := s.openPullRequest(rctx, auth, b)
		if lerr == nil && open != nil {
			return PullRequestResult{Outcome: PullRequestReused, PullRequest: open}, nil
		}
		return PullRequestResult{}, fmt.Errorf("%w: %s", ErrPullRequestRejected, strings.Join(validation.Messages, "; "))
	case errors.Is(err, domaingithub.ErrOutcomeUnknown):
		return PullRequestResult{}, fmt.Errorf("%w: %w", ErrPullRequestUncertain, err)
	default:
		return PullRequestResult{}, remoteFailure(rctx, auth, err)
	}
}
