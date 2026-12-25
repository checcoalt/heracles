package vcs

import (
	"context"
	"errors"
	"fmt"
	"strings"

	domaingithub "heracles/backend/domain/github"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/logging"
)

// PullRequest is domaingithub.PullRequest.
type PullRequest = domaingithub.PullRequest

// PullRequestPreview is what a pull request of the work branch toward the
// base branch would propose, read without creating anything.
type PullRequestPreview struct {
	// Account is the GitHub account a creation would be made as.
	Account string
	// Binding is the one the preview read, with the repository and the
	// branches of the pair.
	Binding Binding
	// HeadSHA is the work branch's commit on GitHub, "" when it is not there.
	HeadSHA string
	// Open is the open pull request of the pair, nil when none; the fields below
	// describe a new one, and are empty with it.
	Open *PullRequest
	// Blocked is why a new one cannot be created from here, nil when it can;
	// what follows is empty with it.
	Blocked error
	// Commits and Files count what it would propose, against the base branch as
	// last fetched.
	Commits int
	Files   int
	// SuggestedTitle and SuggestedBody prefill the creation form.
	SuggestedTitle string
	SuggestedBody  string
}

// PullRequestRequest confirms a creation with what its preview showed.
type PullRequestRequest struct {
	ExpectedBinding string
	HeadSHA         string
	Title           string
	Body            string
}

// PullRequestResult is the pull request a creation ended with.
type PullRequestResult struct {
	PullRequest PullRequest
	// Reused reports that it was open already.
	Reused bool
}

// readProposal reads scenario id's binding and the head of its work branch. A
// pull request proposes one branch to another: with the base branch selected it
// is ErrNoWorkBranch.
func (s *Service) readProposal(ctx context.Context, id string) (binding Binding, head string, err error) {
	err = s.withRemote(ctx, id, func(b Binding, store domainvcs.Store) error {
		if b.WorkBranch == "" {
			return ErrNoWorkBranch
		}
		binding = b
		head, err = store.Branch(b.WorkBranch)
		return err
	})
	return binding, head, err
}

// publishedHead reads the commit of b's work branch on GitHub, "" when the
// branch is not there, once the repository is confirmed to be b's.
func (s *Service) publishedHead(ctx context.Context, auth RemoteAuthorization, b Binding) (string, error) {
	if err := s.confirmIdentity(ctx, auth, b.Remote); err != nil {
		return "", err
	}
	refs, err := withGit(ctx, s, auth, b.Remote, func(r domainvcs.Remote) ([]Ref, error) {
		return r.Branches(ctx, s.transferLimits())
	})
	for _, ref := range refs {
		if ref.Name == b.WorkBranch {
			return ref.Hash, nil
		}
	}
	return "", err
}

// openPullRequest returns the open pull request of b's work branch toward its
// base branch, nil when there is none.
func (s *Service) openPullRequest(ctx context.Context, auth RemoteAuthorization, b Binding) (*PullRequest, error) {
	q := domaingithub.PullRequestQuery{Head: b.Remote.Owner + ":" + b.WorkBranch, Base: b.BaseBranch}
	prs, err := withToken(ctx, auth, func(token string) ([]PullRequest, error) {
		return s.repos.OpenPullRequests(ctx, token, b.Remote.Owner, b.Remote.Name, q)
	})
	for _, pr := range prs {
		// The owner may have a fork with a branch of the same name
		if pr.HeadRepositoryID == b.Remote.ID {
			return &pr, nil
		}
	}
	return nil, err
}

// PreviewPullRequest reads what a pull request from the work branch to the base
// branch would propose: the work branch's commit on GitHub, the pair's open pull
// request or, without one, what a new one would hold. It creates nothing.
func (s *Service) PreviewPullRequest(ctx context.Context, auth RemoteAuthorization, id string) (PullRequestPreview, error) {
	b, _, err := s.readProposal(ctx, id)
	if err != nil {
		return PullRequestPreview{}, err
	}
	p := PullRequestPreview{Account: auth.Login(), Binding: b}
	err = s.onGitHub(ctx, auth, func(ctx context.Context) error {
		var err error
		if p.HeadSHA, err = s.publishedHead(ctx, auth, b); err != nil {
			return err
		}
		p.Open, err = s.openPullRequest(ctx, auth, b)
		return err
	})
	if err == nil && p.Open == nil {
		err = s.withStore(ctx, id, func(current Binding, store domainvcs.Store) error {
			if current.State != b.State {
				return ErrBindingChanged
			}
			return s.describeProposal(ctx, store, &p)
		})
	}
	if err != nil {
		return PullRequestPreview{}, err
	}
	return p, nil
}

// describeProposal fills what p says of a new pull request from the store. The
// caller holds the scenario lock.
func (s *Service) describeProposal(ctx context.Context, store domainvcs.Store, p *PullRequestPreview) error {
	head, err := store.Branch(p.Binding.WorkBranch)
	if err != nil {
		return err
	}
	if p.HeadSHA != head {
		// GitHub's commit in the local history: the later ones were not pushed
		unpublished := p.HeadSHA == ""
		if !unpublished {
			unpublished, err = store.Contains(head, p.HeadSHA)
		}
		if p.Blocked = ErrRemoteAhead; unpublished {
			p.Blocked = ErrHeadNotPublished
		}
		return err
	}
	base, err := store.RemoteRef(domainvcs.RemoteRefName(p.Binding.BaseBranch))
	if err != nil {
		return err
	}
	rel, err := store.Relation(head, base)
	if err != nil {
		return repositoryError(err)
	}
	if rel.MergeBase == "" || rel.AOnly == 0 {
		p.Blocked = ErrNothingToPropose
		return nil
	}
	commits, more, err := store.Unique(head, base, s.cfg.VCS.HistoryPageSize)
	if err != nil {
		return repositoryError(err)
	}
	fromTree, err := store.TreeOf(rel.MergeBase)
	if err != nil {
		return err
	}
	toTree, err := store.TreeOf(head)
	if err != nil {
		return err
	}
	p.Commits = rel.AOnly
	p.SuggestedTitle, p.SuggestedBody = suggestPullRequest(commits, more, p.Binding.WorkBranch)
	p.Files, err = store.ChangedFiles(ctx, fromTree, toTree)
	return err
}

// suggestPullRequest proposes a title -- the only commit's summary, else
// the branch -- and a body listing the commits.
func suggestPullRequest(commits []CommitInfo, more bool, branch string) (string, string) {
	title := branch
	if len(commits) == 1 {
		title = firstLine(commits[0].Message)
	}
	var body strings.Builder
	for _, c := range commits {
		fmt.Fprintf(&body, "- %s\n", firstLine(c.Message))
	}
	if more {
		body.WriteString("- ...\n")
	}
	return title, body.String()
}

// firstLine is a commit message's summary line.
func firstLine(message string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(message), "\n")
	return strings.TrimSpace(line)
}

// CreatePullRequest opens the pull request a preview showed: the work branch
// must be, here and on GitHub, at the commit confirmed (ErrPreviewStale). One
// already open for the pair is returned instead. A creation GitHub did not
// confirm is ErrPullRequestUncertain, and repeating it settles it.
func (s *Service) CreatePullRequest(ctx context.Context, auth RemoteAuthorization, id string, req PullRequestRequest) (PullRequestResult, error) {
	if strings.TrimSpace(req.Title) == "" {
		return PullRequestResult{}, ErrPullRequestInvalid
	}
	if !s.beginPublish(id) {
		return PullRequestResult{}, ErrRemoteOperationPending
	}
	defer s.endPublish(id)
	b, head, err := s.readProposal(ctx, id)
	if err != nil {
		return PullRequestResult{}, err
	}
	if err := checkBinding(b, req.ExpectedBinding); err != nil {
		return PullRequestResult{}, err
	}
	if head != req.HeadSHA {
		return PullRequestResult{}, ErrPreviewStale
	}
	var res PullRequestResult
	err = s.onGitHub(ctx, auth, func(ctx context.Context) error {
		published, err := s.publishedHead(ctx, auth, b)
		if err != nil {
			return err
		}
		if published != req.HeadSHA {
			return ErrPreviewStale
		}
		res, err = s.sendPullRequest(ctx, auth, b, req)
		return err
	})
	return res, err
}

// sendPullRequest asks GitHub for the pull request, and looks for an open one of
// the pair when it refuses: it allows one.
func (s *Service) sendPullRequest(ctx context.Context, auth RemoteAuthorization, b Binding, req PullRequestRequest) (PullRequestResult, error) {
	logging.Trace(ctx, s.logger, "send pull request", "base", b.BaseBranch, "head", b.WorkBranch)
	pr, err := withToken(ctx, auth, func(token string) (PullRequest, error) {
		return s.repos.CreatePullRequest(ctx, token, b.Remote.Owner, b.Remote.Name,
			domaingithub.NewPullRequest{Title: req.Title, Body: req.Body, Head: b.WorkBranch, Base: b.BaseBranch})
	})
	var refused *domaingithub.ValidationError
	if !errors.As(err, &refused) {
		return PullRequestResult{PullRequest: pr}, err
	}
	open, lookErr := s.openPullRequest(ctx, auth, b)
	if lookErr != nil {
		logging.FromContext(ctx, s.logger).Warn("could not look for an open pull request", "error", lookErr)
	}
	if open == nil {
		return PullRequestResult{}, err
	}
	return PullRequestResult{PullRequest: *open, Reused: true}, nil
}
