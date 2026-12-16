package api

import (
	"context"
	"errors"
	"log/slog"

	"heracles/backend/logging"
	"heracles/backend/orchestration"
	"heracles/backend/orchestration/githubauth"
	"heracles/backend/orchestration/vcs"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// VersionControlHandler serves the VersionControlService contract over a
// vcs.VersionControl. A remote operation first resolves the calling
// session's GitHub authorization from auth: the cookie, plus the CSRF
// header for one that changes state.
type VersionControlHandler struct {
	svc    vcs.VersionControl
	auth   *githubauth.Service
	logger *slog.Logger
}

// NewVersionControlHandler builds a handler over svc and the GitHub
// authorization service; logger is the fallback of its success lines.
func NewVersionControlHandler(svc vcs.VersionControl, auth *githubauth.Service, logger *slog.Logger) *VersionControlHandler {
	return &VersionControlHandler{svc: svc, auth: auth, logger: logging.WithComponent(logger, "api")}
}

// VersionControlHandler implements the generated Connect server interface.
var _ heraclesv1connect.VersionControlServiceHandler = (*VersionControlHandler)(nil)

// InspectRepository describes a local repository, or only the configured
// roots when the request names none.
func (h *VersionControlHandler) InspectRepository(ctx context.Context, req *connect.Request[heraclesv1.InspectRepositoryRequest]) (*connect.Response[heraclesv1.InspectRepositoryResponse], error) {
	info, err := h.svc.InspectRepository(ctx, req.Msg.GetPath())
	if err != nil {
		return nil, mapVCSError(err)
	}
	return connect.NewResponse(&heraclesv1.InspectRepositoryResponse{
		Roots:        info.Roots,
		Repositories: info.Repositories,
		Path:         info.Path,
		Bare:         info.Bare,
		Head:         info.Head,
		Branches:     toProtoBranches(info.Branches),
	}), nil
}

// ListRepositoryScenarios lists the scenarios committed on one branch of a
// local repository.
func (h *VersionControlHandler) ListRepositoryScenarios(ctx context.Context, req *connect.Request[heraclesv1.ListRepositoryScenariosRequest]) (*connect.Response[heraclesv1.ListRepositoryScenariosResponse], error) {
	paths, err := h.svc.ListRepositoryScenarios(ctx, req.Msg.GetPath(), req.Msg.GetBranch())
	if err != nil {
		return nil, mapVCSError(err)
	}
	return connect.NewResponse(&heraclesv1.ListRepositoryScenariosResponse{Paths: paths}), nil
}

// ImportScenario creates a new scenario from a repository's committed
// content.
func (h *VersionControlHandler) ImportScenario(ctx context.Context, req *connect.Request[heraclesv1.ImportScenarioRequest]) (*connect.Response[heraclesv1.ImportScenarioResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	res, err := h.svc.ImportScenario(ctx, vcs.ImportRequest{
		RepositoryPath: req.Msg.GetRepositoryPath(),
		Branch:         req.Msg.GetBranch(),
		ScenarioPath:   req.Msg.GetScenarioPath(),
		ScenarioID:     id,
		Replacement:    importReplacement(req.Msg.GetReplacement()),
	})
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario imported from repository", "scenario_id", id, "repository", res.Binding.SourceRepository, "branch", res.Binding.BaseBranch)
	return connect.NewResponse(&heraclesv1.ImportScenarioResponse{Revision: res.Revision, Binding: toProtoBinding(res.Binding), Recovery: res.Recovery}), nil
}

// importReplacement maps the confirmation of an import over an occupied id;
// an absent one stays absent, so the import refuses the id.
func importReplacement(confirmed *heraclesv1.ImportReplacement) *vcs.ImportReplacement {
	if confirmed == nil {
		return nil
	}
	return &vcs.ImportReplacement{ExpectedRevision: confirmed.GetExpectedRevision(), RemovalToken: confirmed.GetRemovalToken(), EditingSession: confirmed.GetEditingSession()}
}

// LinkScenario links an existing scenario to a local repository.
func (h *VersionControlHandler) LinkScenario(ctx context.Context, req *connect.Request[heraclesv1.LinkScenarioRequest]) (*connect.Response[heraclesv1.LinkScenarioResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	res, err := h.svc.LinkScenario(ctx, id, req.Msg.GetExpectedRevision(), vcs.LinkRequest{
		RepositoryPath: req.Msg.GetRepositoryPath(),
		Branch:         req.Msg.GetBranch(),
		ScenarioPath:   req.Msg.GetScenarioPath(),
	})
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario linked to repository", "scenario_id", id, "repository", res.Binding.SourceRepository, "branch", res.Binding.BaseBranch)
	return connect.NewResponse(&heraclesv1.LinkScenarioResponse{Revision: res.Revision, Binding: toProtoBinding(res.Binding), MaterializedTypes: res.Materialized}), nil
}

// GetStatus reports a scenario's version-control state.
func (h *VersionControlHandler) GetStatus(ctx context.Context, req *connect.Request[heraclesv1.GetStatusRequest]) (*connect.Response[heraclesv1.VersionControlStatus], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	st, err := h.svc.Status(ctx, id)
	if err != nil {
		return nil, mapVCSError(err)
	}
	return connect.NewResponse(toProtoVCSStatus(st)), nil
}

// DiffFile reports one source file's change against the selected head,
// with its unified diff when textual.
func (h *VersionControlHandler) DiffFile(ctx context.Context, req *connect.Request[heraclesv1.DiffFileRequest]) (*connect.Response[heraclesv1.DiffFileResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	if req.Msg.GetPath() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("path is required"))
	}
	d, err := h.svc.DiffFile(ctx, id, req.Msg.GetPath())
	if err != nil {
		return nil, mapVCSError(err)
	}
	out := &heraclesv1.DiffFileResponse{Revision: d.Revision}
	if d.Change != nil {
		out.Change = toProtoChanges([]vcs.Change{*d.Change})[0]
		out.Change.Patch = d.Change.Patch
	}
	return connect.NewResponse(out), nil
}

// ListBranches lists a scenario's branches.
func (h *VersionControlHandler) ListBranches(ctx context.Context, req *connect.Request[heraclesv1.ListBranchesRequest]) (*connect.Response[heraclesv1.ListBranchesResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	list, err := h.svc.ListBranches(ctx, id)
	if err != nil {
		return nil, mapVCSError(err)
	}
	return connect.NewResponse(&heraclesv1.ListBranchesResponse{Branches: toProtoBranches(list.Branches), BaseBranch: list.BaseBranch, WorkBranch: list.WorkBranch}), nil
}

// GetHistory lists a branch's commits.
func (h *VersionControlHandler) GetHistory(ctx context.Context, req *connect.Request[heraclesv1.GetHistoryRequest]) (*connect.Response[heraclesv1.GetHistoryResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	log, err := h.svc.History(ctx, id, req.Msg.GetBranch(), int(req.Msg.GetLimit()))
	if err != nil {
		return nil, mapVCSError(err)
	}
	out := &heraclesv1.GetHistoryResponse{Commits: make([]*heraclesv1.Commit, len(log))}
	for i, c := range log {
		out.Commits[i] = toProtoCommit(c)
	}
	return connect.NewResponse(out), nil
}

// CreateBranch creates and selects a branch.
func (h *VersionControlHandler) CreateBranch(ctx context.Context, req *connect.Request[heraclesv1.CreateBranchRequest]) (*connect.Response[heraclesv1.BranchResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	var origin vcs.BranchOrigin
	switch req.Msg.GetOrigin() {
	case heraclesv1.BranchOrigin_BRANCH_ORIGIN_CURRENT:
		origin = vcs.FromCurrent
	case heraclesv1.BranchOrigin_BRANCH_ORIGIN_BASE:
		origin = vcs.FromBase
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("a branch origin is required"))
	}
	res, err := h.svc.CreateBranch(ctx, id, req.Msg.GetExpectedRevision(), req.Msg.GetExpectedBinding(), req.Msg.GetName(), origin)
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("branch created", "scenario_id", id, "branch", req.Msg.GetName(), "sources_replaced", res.SourcesReplaced)
	return connect.NewResponse(toProtoBranchResult(res)), nil
}

// SwitchBranch selects a branch and installs its tree.
func (h *VersionControlHandler) SwitchBranch(ctx context.Context, req *connect.Request[heraclesv1.SwitchBranchRequest]) (*connect.Response[heraclesv1.BranchResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	res, err := h.svc.SwitchBranch(ctx, id, req.Msg.GetExpectedRevision(), req.Msg.GetExpectedBinding(), req.Msg.GetName())
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("branch switched", "scenario_id", id, "branch", req.Msg.GetName())
	return connect.NewResponse(toProtoBranchResult(res)), nil
}

// PrepareCommit stages a commit for confirmation, with the stored secrets in
// clear only when the request sets include_secrets.
func (h *VersionControlHandler) PrepareCommit(ctx context.Context, req *connect.Request[heraclesv1.PrepareCommitRequest]) (*connect.Response[heraclesv1.Preparation], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	prep, err := h.svc.PrepareCommit(ctx, id, req.Msg.GetExpectedRevision(), req.Msg.GetExpectedBinding(), req.Msg.GetIncludeSecrets())
	if err != nil {
		return nil, mapVCSError(err)
	}
	return connect.NewResponse(&heraclesv1.Preparation{
		PreparationId:     prep.ID,
		Revision:          prep.Revision,
		Binding:           toProtoBinding(prep.Binding),
		Branch:            prep.Branch,
		ParentCommit:      prep.ParentCommit,
		Changes:           toProtoChanges(prep.Changes),
		Patch:             prep.Patch,
		PatchTruncated:    prep.Truncated,
		MaterializedTypes: prep.Materialized,
		ExpiresAt:         timestamppb.New(prep.ExpiresAt),
	}), nil
}

// Commit records a prepared commit.
func (h *VersionControlHandler) Commit(ctx context.Context, req *connect.Request[heraclesv1.CommitRequest]) (*connect.Response[heraclesv1.CommitResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	res, err := h.svc.Commit(ctx, id, req.Msg.GetPreparationId(), req.Msg.GetMessage(), vcs.Author{Name: req.Msg.GetAuthorName(), Email: req.Msg.GetAuthorEmail()})
	if err != nil {
		return nil, mapVCSError(err)
	}
	logging.FromContext(ctx, h.logger).Info("commit recorded", "scenario_id", id, "branch", res.Binding.SelectedBranch(), "commit", res.Commit.Hash)
	return connect.NewResponse(&heraclesv1.CommitResponse{Commit: toProtoCommit(res.Commit), Binding: toProtoBinding(res.Binding)}), nil
}

// mapVCSError maps a version-control error to its Connect error: a refusal
// of the GitHub session with its GitHubError detail, a source conflict, a
// version-control refusal with its detail, a taken or missing scenario, or
// Internal.
func mapVCSError(err error) *connect.Error {
	if session := gitHubAuthError(err); session != nil {
		return session
	}
	if conflict := sourceConflictError(err); conflict != nil {
		return conflict
	}
	if vcsErr := versionControlError(err); vcsErr != nil {
		return vcsErr
	}
	if cerr := contextError(err); cerr != nil {
		return cerr
	}
	if errors.Is(err, orchestration.ErrScenarioExists) {
		return connect.NewError(connect.CodeAlreadyExists, err)
	}
	return connect.NewError(connect.CodeInternal, err)
}

// versionControlErrors maps each version-control sentinel to its Connect
// code and wire reason (vcs.proto, VersionControlReason).
var versionControlErrors = []struct {
	err    error
	code   connect.Code
	reason heraclesv1.VersionControlReason
}{
	{vcs.ErrNotLinked, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_NOT_LINKED},
	{vcs.ErrAlreadyLinked, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_ALREADY_LINKED},
	{vcs.ErrLinkAmbiguous, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_LINK_AMBIGUOUS},
	{vcs.ErrBindingChanged, connect.CodeAborted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_BINDING_CHANGED},
	{vcs.ErrPreparationExpired, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PREPARATION_EXPIRED},
	{vcs.ErrPreparationStale, connect.CodeAborted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PREPARATION_STALE},
	{vcs.ErrDirtySources, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_DIRTY_SOURCES},
	{vcs.ErrDeployActive, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_DEPLOY_ACTIVE},
	{vcs.ErrRepositoryRootDenied, connect.CodePermissionDenied, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REPOSITORY_ROOT_DENIED},
	{vcs.ErrRepositoryUnsupported, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REPOSITORY_UNSUPPORTED},
	{vcs.ErrLimitExceeded, connect.CodeResourceExhausted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_LIMIT_EXCEEDED},
	{vcs.ErrTooManyPreparations, connect.CodeResourceExhausted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_TOO_MANY_PREPARATIONS},
	{vcs.ErrRecoveryNeeded, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_RECOVERY_NEEDED},
	{vcs.ErrNoWorkBranch, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_NO_WORK_BRANCH},
	{vcs.ErrNothingToCommit, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_NOTHING_TO_COMMIT},
	{vcs.ErrMessageRequired, connect.CodeInvalidArgument, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_MESSAGE_REQUIRED},
	{vcs.ErrAuthorRequired, connect.CodeInvalidArgument, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_AUTHOR_REQUIRED},
	{vcs.ErrInvalidAuthor, connect.CodeInvalidArgument, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_AUTHOR_INVALID},
	{vcs.ErrBranchExists, connect.CodeAlreadyExists, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_BRANCH_EXISTS},
	{vcs.ErrBranchNotFound, connect.CodeNotFound, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_BRANCH_NOT_FOUND},
	{vcs.ErrInvalidBranchName, connect.CodeInvalidArgument, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_INVALID_BRANCH_NAME},
	{vcs.ErrInvalidScenarioPath, connect.CodeInvalidArgument, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_INVALID_SCENARIO_PATH},
	{vcs.ErrScenarioNotInTarget, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_SCENARIO_NOT_IN_TARGET},
	{vcs.ErrHeadChanged, connect.CodeAborted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_HEAD_CHANGED},
	{vcs.ErrUnsupportedContent, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_UNSUPPORTED_CONTENT},
	{vcs.ErrHistoryLossUnacknowledged, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_HISTORY_LOSS_UNACKNOWLEDGED},
	{vcs.ErrNotRemote, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_NOT_REMOTE},
	{vcs.ErrInvalidRemoteName, connect.CodeInvalidArgument, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_INVALID_REMOTE_NAME},
	{vcs.ErrPushUncertain, connect.CodeUnavailable, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PUSH_UNCERTAIN},
	{vcs.ErrPushPending, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PUSH_PENDING},
	{vcs.ErrPushRejected, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PUSH_REJECTED},
	{vcs.ErrBranchProtected, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_BRANCH_PROTECTED},
	{vcs.ErrRemoteChanged, connect.CodeAborted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_CHANGED},
	{vcs.ErrDiverged, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_DIVERGED},
	{vcs.ErrTargetChanged, connect.CodeAborted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_TARGET_CHANGED},
	{vcs.ErrRemoteNotFetched, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_NOT_FETCHED},
	{vcs.ErrPublicationRequired, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PUBLICATION_REQUIRED},
	{vcs.ErrPublicationInvalid, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PUBLICATION_INVALID},
	{vcs.ErrNothingToPush, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_NOTHING_TO_PUSH},
	{vcs.ErrRemoteAhead, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_AHEAD},
	{vcs.ErrRemoteNotFound, connect.CodeNotFound, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_NOT_FOUND},
	{vcs.ErrRemoteAccessDenied, connect.CodePermissionDenied, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_ACCESS_DENIED},
	{vcs.ErrRemoteMoved, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_MOVED},
	{vcs.ErrRemoteUnavailable, connect.CodeUnavailable, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_UNAVAILABLE},
	{vcs.ErrHeadNotPublished, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_HEAD_NOT_PUBLISHED},
	{vcs.ErrPreviewStale, connect.CodeAborted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PREVIEW_STALE},
	{vcs.ErrNothingToPropose, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_NOTHING_TO_PROPOSE},
	{vcs.ErrPreviewIncomplete, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PREVIEW_INCOMPLETE},
	{vcs.ErrPullRequestPending, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PULL_REQUEST_PENDING},
	{vcs.ErrPullRequestUncertain, connect.CodeUnavailable, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PULL_REQUEST_UNCERTAIN},
	{vcs.ErrPullRequestRejected, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PULL_REQUEST_REJECTED},
	{vcs.ErrPullRequestInvalid, connect.CodeInvalidArgument, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_PULL_REQUEST_INVALID},
	{vcs.ErrRemoteOperationPending, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_OPERATION_PENDING},
	{vcs.ErrRemovalStale, connect.CodeAborted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOVAL_STALE},
	{vcs.ErrRecoveryFailed, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_RECOVERY_FAILED},
	{vcs.ErrRecoveryCorrupt, connect.CodeDataLoss, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_RECOVERY_CORRUPT},
	{vcs.ErrRecoveryNotFound, connect.CodeNotFound, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_RECOVERY_NOT_FOUND},
	{vcs.ErrEditingInProgress, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_EDITING_IN_PROGRESS},
}

// versionControlError returns the Connect error for a version-control
// refusal, carrying a VersionControlError detail, or nil for any other
// error. The management handler's Delete shares it for the removal guard's
// refusals.
func versionControlError(err error) *connect.Error {
	code, reason, ok := versionControlCode(err)
	if !ok {
		return nil
	}
	cerr := connect.NewError(code, err)
	detail := &heraclesv1.VersionControlError{Reason: reason}
	remoteErrorDetail(err, detail)
	if d, detailErr := connect.NewErrorDetail(detail); detailErr == nil {
		cerr.AddDetail(d)
	}
	return cerr
}

// versionControlCode is the Connect code and wire reason of a
// version-control refusal; false for any other error.
func versionControlCode(err error) (connect.Code, heraclesv1.VersionControlReason, bool) {
	var rl *vcs.RemoteRateLimitedError
	if errors.As(err, &rl) {
		return connect.CodeResourceExhausted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_RATE_LIMITED, true
	}
	for _, c := range versionControlErrors {
		if errors.Is(err, c.err) {
			return c.code, c.reason, true
		}
	}
	return connect.CodeUnknown, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_UNSPECIFIED, false
}

// versionControlReason is the wire reason of a version-control refusal,
// UNSPECIFIED for any other error.
func versionControlReason(err error) heraclesv1.VersionControlReason {
	_, reason, _ := versionControlCode(err)
	return reason
}

// toProtoBinding maps a binding; the instance identity stays local.
func toProtoBinding(b vcs.Binding) *heraclesv1.Binding {
	out := &heraclesv1.Binding{
		ScenarioPath:     b.Path,
		BaseBranch:       b.BaseBranch,
		WorkBranch:       b.WorkBranch,
		State:            b.State,
		SourceRepository: b.SourceRepository,
	}
	if b.Remote.IsSet() {
		out.Remote = &heraclesv1.RemoteBinding{Base: toProtoRemoteRepository(b.Remote.Base), Publication: toProtoRemoteRepository(b.Remote.Publication)}
	}
	return out
}

// toProtoCommit maps a commit description.
func toProtoCommit(c vcs.CommitInfo) *heraclesv1.Commit {
	return &heraclesv1.Commit{
		Hash:        c.Hash,
		Parents:     c.Parents,
		AuthorName:  c.Author.Name,
		AuthorEmail: c.Author.Email,
		AuthoredAt:  timestamppb.New(c.Author.When),
		Message:     c.Message,
	}
}

// toProtoBranches maps branch references.
func toProtoBranches(refs []vcs.Ref) []*heraclesv1.Branch {
	out := make([]*heraclesv1.Branch, len(refs))
	for i, r := range refs {
		out[i] = &heraclesv1.Branch{Name: r.Name, Commit: r.Hash}
	}
	return out
}

// toProtoBranchResult maps a branch creation or switch result.
func toProtoBranchResult(res vcs.BranchResult) *heraclesv1.BranchResponse {
	return &heraclesv1.BranchResponse{Revision: res.Revision, Binding: toProtoBinding(res.Binding), SourcesReplaced: res.SourcesReplaced}
}

// changeKindToProto maps change kinds; an unknown kind reads as unspecified.
var changeKindToProto = map[vcs.ChangeKind]heraclesv1.ChangeKind{
	vcs.ChangeAdded:    heraclesv1.ChangeKind_CHANGE_KIND_ADDED,
	vcs.ChangeDeleted:  heraclesv1.ChangeKind_CHANGE_KIND_DELETED,
	vcs.ChangeModified: heraclesv1.ChangeKind_CHANGE_KIND_MODIFIED,
	vcs.ChangeRenamed:  heraclesv1.ChangeKind_CHANGE_KIND_RENAMED,
}

// fileModeToProto maps tree entry modes; the zero mode (an absent side)
// reads as unspecified.
var fileModeToProto = map[vcs.Mode]heraclesv1.FileMode{
	vcs.ModeRegular:    heraclesv1.FileMode_FILE_MODE_REGULAR,
	vcs.ModeExecutable: heraclesv1.FileMode_FILE_MODE_EXECUTABLE,
	vcs.ModeSymlink:    heraclesv1.FileMode_FILE_MODE_SYMLINK,
	vcs.ModeSubmodule:  heraclesv1.FileMode_FILE_MODE_SUBMODULE,
}

// toProtoChanges maps a change summary; per-path patches stay out (only a
// pull request preview carries them, see toProtoPullRequestPreview).
func toProtoChanges(changes []vcs.Change) []*heraclesv1.Change {
	out := make([]*heraclesv1.Change, len(changes))
	for i, c := range changes {
		out[i] = &heraclesv1.Change{
			Path:     c.Path,
			FromPath: c.FromPath,
			Kind:     changeKindToProto[c.Kind],
			FromMode: fileModeToProto[c.FromMode],
			ToMode:   fileModeToProto[c.ToMode],
			FromSize: c.FromSize,
			ToSize:   c.ToSize,
			Textual:  c.Textual,
		}
	}
	return out
}
