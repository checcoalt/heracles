import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from heracles.v1 import editing_pb2 as _editing_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class RemoteFreshness(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    REMOTE_FRESHNESS_UNSPECIFIED: _ClassVar[RemoteFreshness]
    REMOTE_FRESHNESS_UNKNOWN: _ClassVar[RemoteFreshness]
    REMOTE_FRESHNESS_CURRENT: _ClassVar[RemoteFreshness]
    REMOTE_FRESHNESS_STALE: _ClassVar[RemoteFreshness]
    REMOTE_FRESHNESS_UNVERIFIABLE: _ClassVar[RemoteFreshness]

class RelationKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    RELATION_KIND_UNSPECIFIED: _ClassVar[RelationKind]
    RELATION_KIND_SAME: _ClassVar[RelationKind]
    RELATION_KIND_AHEAD: _ClassVar[RelationKind]
    RELATION_KIND_BEHIND: _ClassVar[RelationKind]
    RELATION_KIND_DIVERGED: _ClassVar[RelationKind]

class ChangeKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    CHANGE_KIND_UNSPECIFIED: _ClassVar[ChangeKind]
    CHANGE_KIND_ADDED: _ClassVar[ChangeKind]
    CHANGE_KIND_DELETED: _ClassVar[ChangeKind]
    CHANGE_KIND_MODIFIED: _ClassVar[ChangeKind]
    CHANGE_KIND_RENAMED: _ClassVar[ChangeKind]

class FileMode(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    FILE_MODE_UNSPECIFIED: _ClassVar[FileMode]
    FILE_MODE_REGULAR: _ClassVar[FileMode]
    FILE_MODE_EXECUTABLE: _ClassVar[FileMode]
    FILE_MODE_SYMLINK: _ClassVar[FileMode]
    FILE_MODE_SUBMODULE: _ClassVar[FileMode]

class BranchOrigin(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    BRANCH_ORIGIN_UNSPECIFIED: _ClassVar[BranchOrigin]
    BRANCH_ORIGIN_CURRENT: _ClassVar[BranchOrigin]
    BRANCH_ORIGIN_BASE: _ClassVar[BranchOrigin]

class PushOutcome(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PUSH_OUTCOME_UNSPECIFIED: _ClassVar[PushOutcome]
    PUSH_OUTCOME_PUBLISHED: _ClassVar[PushOutcome]
    PUSH_OUTCOME_NOT_PUBLISHED: _ClassVar[PushOutcome]
    PUSH_OUTCOME_NOTHING_PENDING: _ClassVar[PushOutcome]

class UpdateOutcome(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    UPDATE_OUTCOME_UNSPECIFIED: _ClassVar[UpdateOutcome]
    UPDATE_OUTCOME_UNCHANGED: _ClassVar[UpdateOutcome]
    UPDATE_OUTCOME_ALREADY_AHEAD: _ClassVar[UpdateOutcome]
    UPDATE_OUTCOME_FAST_FORWARDED: _ClassVar[UpdateOutcome]

class VersionControlReason(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    VERSION_CONTROL_REASON_UNSPECIFIED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_NOT_LINKED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_ALREADY_LINKED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_LINK_AMBIGUOUS: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_BINDING_CHANGED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PREPARATION_EXPIRED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PREPARATION_STALE: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_DIRTY_SOURCES: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_DEPLOY_ACTIVE: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REPOSITORY_UNSUPPORTED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REPOSITORY_ROOT_DENIED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_LIMIT_EXCEEDED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_RECOVERY_NEEDED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_NO_WORK_BRANCH: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_NOTHING_TO_COMMIT: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_MESSAGE_REQUIRED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_AUTHOR_REQUIRED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_BRANCH_EXISTS: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_BRANCH_NOT_FOUND: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_INVALID_BRANCH_NAME: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_INVALID_SCENARIO_PATH: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_SCENARIO_NOT_IN_TARGET: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_HEAD_CHANGED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_UNSUPPORTED_CONTENT: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_TOO_MANY_PREPARATIONS: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_HISTORY_LOSS_UNACKNOWLEDGED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_NOT_REMOTE: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_INVALID_REMOTE_NAME: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_UNAVAILABLE: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_NOT_FOUND: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_ACCESS_DENIED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_MOVED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_CHANGED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PUSH_REJECTED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PUSH_UNCERTAIN: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PUSH_PENDING: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_DIVERGED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_TARGET_CHANGED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_NOT_FETCHED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PUBLICATION_REQUIRED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PUBLICATION_INVALID: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_NOTHING_TO_PUSH: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_AHEAD: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_RATE_LIMITED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_HEAD_NOT_PUBLISHED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PREVIEW_STALE: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_NOTHING_TO_PROPOSE: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PREVIEW_INCOMPLETE: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PULL_REQUEST_PENDING: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PULL_REQUEST_UNCERTAIN: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PULL_REQUEST_REJECTED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PULL_REQUEST_INVALID: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_OPERATION_PENDING: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOVAL_STALE: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_RECOVERY_FAILED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_RECOVERY_CORRUPT: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_RECOVERY_NOT_FOUND: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_EDITING_IN_PROGRESS: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_BRANCH_PROTECTED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_AUTHOR_INVALID: _ClassVar[VersionControlReason]

class GitHubPullRequestState(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    GIT_HUB_PULL_REQUEST_STATE_UNSPECIFIED: _ClassVar[GitHubPullRequestState]
    GIT_HUB_PULL_REQUEST_STATE_OPEN: _ClassVar[GitHubPullRequestState]
    GIT_HUB_PULL_REQUEST_STATE_CLOSED: _ClassVar[GitHubPullRequestState]
    GIT_HUB_PULL_REQUEST_STATE_MERGED: _ClassVar[GitHubPullRequestState]

class GitHubPullRequestOutcome(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    GIT_HUB_PULL_REQUEST_OUTCOME_UNSPECIFIED: _ClassVar[GitHubPullRequestOutcome]
    GIT_HUB_PULL_REQUEST_OUTCOME_CREATED: _ClassVar[GitHubPullRequestOutcome]
    GIT_HUB_PULL_REQUEST_OUTCOME_REUSED: _ClassVar[GitHubPullRequestOutcome]
    GIT_HUB_PULL_REQUEST_OUTCOME_NOT_CREATED: _ClassVar[GitHubPullRequestOutcome]
    GIT_HUB_PULL_REQUEST_OUTCOME_NOTHING_PENDING: _ClassVar[GitHubPullRequestOutcome]
REMOTE_FRESHNESS_UNSPECIFIED: RemoteFreshness
REMOTE_FRESHNESS_UNKNOWN: RemoteFreshness
REMOTE_FRESHNESS_CURRENT: RemoteFreshness
REMOTE_FRESHNESS_STALE: RemoteFreshness
REMOTE_FRESHNESS_UNVERIFIABLE: RemoteFreshness
RELATION_KIND_UNSPECIFIED: RelationKind
RELATION_KIND_SAME: RelationKind
RELATION_KIND_AHEAD: RelationKind
RELATION_KIND_BEHIND: RelationKind
RELATION_KIND_DIVERGED: RelationKind
CHANGE_KIND_UNSPECIFIED: ChangeKind
CHANGE_KIND_ADDED: ChangeKind
CHANGE_KIND_DELETED: ChangeKind
CHANGE_KIND_MODIFIED: ChangeKind
CHANGE_KIND_RENAMED: ChangeKind
FILE_MODE_UNSPECIFIED: FileMode
FILE_MODE_REGULAR: FileMode
FILE_MODE_EXECUTABLE: FileMode
FILE_MODE_SYMLINK: FileMode
FILE_MODE_SUBMODULE: FileMode
BRANCH_ORIGIN_UNSPECIFIED: BranchOrigin
BRANCH_ORIGIN_CURRENT: BranchOrigin
BRANCH_ORIGIN_BASE: BranchOrigin
PUSH_OUTCOME_UNSPECIFIED: PushOutcome
PUSH_OUTCOME_PUBLISHED: PushOutcome
PUSH_OUTCOME_NOT_PUBLISHED: PushOutcome
PUSH_OUTCOME_NOTHING_PENDING: PushOutcome
UPDATE_OUTCOME_UNSPECIFIED: UpdateOutcome
UPDATE_OUTCOME_UNCHANGED: UpdateOutcome
UPDATE_OUTCOME_ALREADY_AHEAD: UpdateOutcome
UPDATE_OUTCOME_FAST_FORWARDED: UpdateOutcome
VERSION_CONTROL_REASON_UNSPECIFIED: VersionControlReason
VERSION_CONTROL_REASON_NOT_LINKED: VersionControlReason
VERSION_CONTROL_REASON_ALREADY_LINKED: VersionControlReason
VERSION_CONTROL_REASON_LINK_AMBIGUOUS: VersionControlReason
VERSION_CONTROL_REASON_BINDING_CHANGED: VersionControlReason
VERSION_CONTROL_REASON_PREPARATION_EXPIRED: VersionControlReason
VERSION_CONTROL_REASON_PREPARATION_STALE: VersionControlReason
VERSION_CONTROL_REASON_DIRTY_SOURCES: VersionControlReason
VERSION_CONTROL_REASON_DEPLOY_ACTIVE: VersionControlReason
VERSION_CONTROL_REASON_REPOSITORY_UNSUPPORTED: VersionControlReason
VERSION_CONTROL_REASON_REPOSITORY_ROOT_DENIED: VersionControlReason
VERSION_CONTROL_REASON_LIMIT_EXCEEDED: VersionControlReason
VERSION_CONTROL_REASON_RECOVERY_NEEDED: VersionControlReason
VERSION_CONTROL_REASON_NO_WORK_BRANCH: VersionControlReason
VERSION_CONTROL_REASON_NOTHING_TO_COMMIT: VersionControlReason
VERSION_CONTROL_REASON_MESSAGE_REQUIRED: VersionControlReason
VERSION_CONTROL_REASON_AUTHOR_REQUIRED: VersionControlReason
VERSION_CONTROL_REASON_BRANCH_EXISTS: VersionControlReason
VERSION_CONTROL_REASON_BRANCH_NOT_FOUND: VersionControlReason
VERSION_CONTROL_REASON_INVALID_BRANCH_NAME: VersionControlReason
VERSION_CONTROL_REASON_INVALID_SCENARIO_PATH: VersionControlReason
VERSION_CONTROL_REASON_SCENARIO_NOT_IN_TARGET: VersionControlReason
VERSION_CONTROL_REASON_HEAD_CHANGED: VersionControlReason
VERSION_CONTROL_REASON_UNSUPPORTED_CONTENT: VersionControlReason
VERSION_CONTROL_REASON_TOO_MANY_PREPARATIONS: VersionControlReason
VERSION_CONTROL_REASON_HISTORY_LOSS_UNACKNOWLEDGED: VersionControlReason
VERSION_CONTROL_REASON_NOT_REMOTE: VersionControlReason
VERSION_CONTROL_REASON_INVALID_REMOTE_NAME: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_UNAVAILABLE: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_NOT_FOUND: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_ACCESS_DENIED: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_MOVED: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_CHANGED: VersionControlReason
VERSION_CONTROL_REASON_PUSH_REJECTED: VersionControlReason
VERSION_CONTROL_REASON_PUSH_UNCERTAIN: VersionControlReason
VERSION_CONTROL_REASON_PUSH_PENDING: VersionControlReason
VERSION_CONTROL_REASON_DIVERGED: VersionControlReason
VERSION_CONTROL_REASON_TARGET_CHANGED: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_NOT_FETCHED: VersionControlReason
VERSION_CONTROL_REASON_PUBLICATION_REQUIRED: VersionControlReason
VERSION_CONTROL_REASON_PUBLICATION_INVALID: VersionControlReason
VERSION_CONTROL_REASON_NOTHING_TO_PUSH: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_AHEAD: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_RATE_LIMITED: VersionControlReason
VERSION_CONTROL_REASON_HEAD_NOT_PUBLISHED: VersionControlReason
VERSION_CONTROL_REASON_PREVIEW_STALE: VersionControlReason
VERSION_CONTROL_REASON_NOTHING_TO_PROPOSE: VersionControlReason
VERSION_CONTROL_REASON_PREVIEW_INCOMPLETE: VersionControlReason
VERSION_CONTROL_REASON_PULL_REQUEST_PENDING: VersionControlReason
VERSION_CONTROL_REASON_PULL_REQUEST_UNCERTAIN: VersionControlReason
VERSION_CONTROL_REASON_PULL_REQUEST_REJECTED: VersionControlReason
VERSION_CONTROL_REASON_PULL_REQUEST_INVALID: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_OPERATION_PENDING: VersionControlReason
VERSION_CONTROL_REASON_REMOVAL_STALE: VersionControlReason
VERSION_CONTROL_REASON_RECOVERY_FAILED: VersionControlReason
VERSION_CONTROL_REASON_RECOVERY_CORRUPT: VersionControlReason
VERSION_CONTROL_REASON_RECOVERY_NOT_FOUND: VersionControlReason
VERSION_CONTROL_REASON_EDITING_IN_PROGRESS: VersionControlReason
VERSION_CONTROL_REASON_BRANCH_PROTECTED: VersionControlReason
VERSION_CONTROL_REASON_AUTHOR_INVALID: VersionControlReason
GIT_HUB_PULL_REQUEST_STATE_UNSPECIFIED: GitHubPullRequestState
GIT_HUB_PULL_REQUEST_STATE_OPEN: GitHubPullRequestState
GIT_HUB_PULL_REQUEST_STATE_CLOSED: GitHubPullRequestState
GIT_HUB_PULL_REQUEST_STATE_MERGED: GitHubPullRequestState
GIT_HUB_PULL_REQUEST_OUTCOME_UNSPECIFIED: GitHubPullRequestOutcome
GIT_HUB_PULL_REQUEST_OUTCOME_CREATED: GitHubPullRequestOutcome
GIT_HUB_PULL_REQUEST_OUTCOME_REUSED: GitHubPullRequestOutcome
GIT_HUB_PULL_REQUEST_OUTCOME_NOT_CREATED: GitHubPullRequestOutcome
GIT_HUB_PULL_REQUEST_OUTCOME_NOTHING_PENDING: GitHubPullRequestOutcome

class InspectRepositoryRequest(_message.Message):
    __slots__ = ("path",)
    PATH_FIELD_NUMBER: _ClassVar[int]
    path: str
    def __init__(self, path: _Optional[str] = ...) -> None: ...

class InspectRepositoryResponse(_message.Message):
    __slots__ = ("roots", "repositories", "path", "bare", "head", "branches")
    ROOTS_FIELD_NUMBER: _ClassVar[int]
    REPOSITORIES_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    BARE_FIELD_NUMBER: _ClassVar[int]
    HEAD_FIELD_NUMBER: _ClassVar[int]
    BRANCHES_FIELD_NUMBER: _ClassVar[int]
    roots: _containers.RepeatedScalarFieldContainer[str]
    repositories: _containers.RepeatedScalarFieldContainer[str]
    path: str
    bare: bool
    head: str
    branches: _containers.RepeatedCompositeFieldContainer[Branch]
    def __init__(self, roots: _Optional[_Iterable[str]] = ..., repositories: _Optional[_Iterable[str]] = ..., path: _Optional[str] = ..., bare: _Optional[bool] = ..., head: _Optional[str] = ..., branches: _Optional[_Iterable[_Union[Branch, _Mapping]]] = ...) -> None: ...

class Branch(_message.Message):
    __slots__ = ("name", "commit")
    NAME_FIELD_NUMBER: _ClassVar[int]
    COMMIT_FIELD_NUMBER: _ClassVar[int]
    name: str
    commit: str
    def __init__(self, name: _Optional[str] = ..., commit: _Optional[str] = ...) -> None: ...

class ListRepositoryScenariosRequest(_message.Message):
    __slots__ = ("path", "branch")
    PATH_FIELD_NUMBER: _ClassVar[int]
    BRANCH_FIELD_NUMBER: _ClassVar[int]
    path: str
    branch: str
    def __init__(self, path: _Optional[str] = ..., branch: _Optional[str] = ...) -> None: ...

class ListRepositoryScenariosResponse(_message.Message):
    __slots__ = ("paths",)
    PATHS_FIELD_NUMBER: _ClassVar[int]
    paths: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, paths: _Optional[_Iterable[str]] = ...) -> None: ...

class ImportScenarioRequest(_message.Message):
    __slots__ = ("repository_path", "branch", "scenario_path", "scenario_id", "replacement")
    REPOSITORY_PATH_FIELD_NUMBER: _ClassVar[int]
    BRANCH_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_PATH_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    REPLACEMENT_FIELD_NUMBER: _ClassVar[int]
    repository_path: str
    branch: str
    scenario_path: str
    scenario_id: str
    replacement: ImportReplacement
    def __init__(self, repository_path: _Optional[str] = ..., branch: _Optional[str] = ..., scenario_path: _Optional[str] = ..., scenario_id: _Optional[str] = ..., replacement: _Optional[_Union[ImportReplacement, _Mapping]] = ...) -> None: ...

class ImportScenarioResponse(_message.Message):
    __slots__ = ("revision", "binding", "recovery")
    REVISION_FIELD_NUMBER: _ClassVar[int]
    BINDING_FIELD_NUMBER: _ClassVar[int]
    RECOVERY_FIELD_NUMBER: _ClassVar[int]
    revision: str
    binding: Binding
    recovery: str
    def __init__(self, revision: _Optional[str] = ..., binding: _Optional[_Union[Binding, _Mapping]] = ..., recovery: _Optional[str] = ...) -> None: ...

class LinkScenarioRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_revision", "repository_path", "branch", "scenario_path")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    REPOSITORY_PATH_FIELD_NUMBER: _ClassVar[int]
    BRANCH_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_PATH_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_revision: str
    repository_path: str
    branch: str
    scenario_path: str
    def __init__(self, scenario_id: _Optional[str] = ..., expected_revision: _Optional[str] = ..., repository_path: _Optional[str] = ..., branch: _Optional[str] = ..., scenario_path: _Optional[str] = ...) -> None: ...

class LinkScenarioResponse(_message.Message):
    __slots__ = ("revision", "binding", "materialized_types")
    REVISION_FIELD_NUMBER: _ClassVar[int]
    BINDING_FIELD_NUMBER: _ClassVar[int]
    MATERIALIZED_TYPES_FIELD_NUMBER: _ClassVar[int]
    revision: str
    binding: Binding
    materialized_types: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, revision: _Optional[str] = ..., binding: _Optional[_Union[Binding, _Mapping]] = ..., materialized_types: _Optional[_Iterable[str]] = ...) -> None: ...

class Binding(_message.Message):
    __slots__ = ("scenario_path", "base_branch", "work_branch", "state", "source_repository", "remote")
    SCENARIO_PATH_FIELD_NUMBER: _ClassVar[int]
    BASE_BRANCH_FIELD_NUMBER: _ClassVar[int]
    WORK_BRANCH_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    SOURCE_REPOSITORY_FIELD_NUMBER: _ClassVar[int]
    REMOTE_FIELD_NUMBER: _ClassVar[int]
    scenario_path: str
    base_branch: str
    work_branch: str
    state: str
    source_repository: str
    remote: RemoteBinding
    def __init__(self, scenario_path: _Optional[str] = ..., base_branch: _Optional[str] = ..., work_branch: _Optional[str] = ..., state: _Optional[str] = ..., source_repository: _Optional[str] = ..., remote: _Optional[_Union[RemoteBinding, _Mapping]] = ...) -> None: ...

class RemoteBinding(_message.Message):
    __slots__ = ("base", "publication")
    BASE_FIELD_NUMBER: _ClassVar[int]
    PUBLICATION_FIELD_NUMBER: _ClassVar[int]
    base: RemoteRepository
    publication: RemoteRepository
    def __init__(self, base: _Optional[_Union[RemoteRepository, _Mapping]] = ..., publication: _Optional[_Union[RemoteRepository, _Mapping]] = ...) -> None: ...

class RemoteRepository(_message.Message):
    __slots__ = ("id", "owner", "name")
    ID_FIELD_NUMBER: _ClassVar[int]
    OWNER_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    id: int
    owner: str
    name: str
    def __init__(self, id: _Optional[int] = ..., owner: _Optional[str] = ..., name: _Optional[str] = ...) -> None: ...

class GetStatusRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class DiffFileRequest(_message.Message):
    __slots__ = ("scenario_id", "path")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    path: str
    def __init__(self, scenario_id: _Optional[str] = ..., path: _Optional[str] = ...) -> None: ...

class DiffFileResponse(_message.Message):
    __slots__ = ("revision", "change")
    REVISION_FIELD_NUMBER: _ClassVar[int]
    CHANGE_FIELD_NUMBER: _ClassVar[int]
    revision: str
    change: Change
    def __init__(self, revision: _Optional[str] = ..., change: _Optional[_Union[Change, _Mapping]] = ...) -> None: ...

class VersionControlStatus(_message.Message):
    __slots__ = ("revision", "linked", "binding", "base", "current", "changes", "remote")
    REVISION_FIELD_NUMBER: _ClassVar[int]
    LINKED_FIELD_NUMBER: _ClassVar[int]
    BINDING_FIELD_NUMBER: _ClassVar[int]
    BASE_FIELD_NUMBER: _ClassVar[int]
    CURRENT_FIELD_NUMBER: _ClassVar[int]
    CHANGES_FIELD_NUMBER: _ClassVar[int]
    REMOTE_FIELD_NUMBER: _ClassVar[int]
    revision: str
    linked: bool
    binding: Binding
    base: Commit
    current: Commit
    changes: _containers.RepeatedCompositeFieldContainer[Change]
    remote: RemoteStatus
    def __init__(self, revision: _Optional[str] = ..., linked: _Optional[bool] = ..., binding: _Optional[_Union[Binding, _Mapping]] = ..., base: _Optional[_Union[Commit, _Mapping]] = ..., current: _Optional[_Union[Commit, _Mapping]] = ..., changes: _Optional[_Iterable[_Union[Change, _Mapping]]] = ..., remote: _Optional[_Union[RemoteStatus, _Mapping]] = ...) -> None: ...

class Comparison(_message.Message):
    __slots__ = ("known", "kind", "local_only", "remote_only", "local_capped", "remote_capped", "merge_base")
    KNOWN_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    LOCAL_ONLY_FIELD_NUMBER: _ClassVar[int]
    REMOTE_ONLY_FIELD_NUMBER: _ClassVar[int]
    LOCAL_CAPPED_FIELD_NUMBER: _ClassVar[int]
    REMOTE_CAPPED_FIELD_NUMBER: _ClassVar[int]
    MERGE_BASE_FIELD_NUMBER: _ClassVar[int]
    known: bool
    kind: RelationKind
    local_only: int
    remote_only: int
    local_capped: bool
    remote_capped: bool
    merge_base: str
    def __init__(self, known: _Optional[bool] = ..., kind: _Optional[_Union[RelationKind, str]] = ..., local_only: _Optional[int] = ..., remote_only: _Optional[int] = ..., local_capped: _Optional[bool] = ..., remote_capped: _Optional[bool] = ..., merge_base: _Optional[str] = ...) -> None: ...

class PendingPush(_message.Message):
    __slots__ = ("branch", "old_commit", "new_commit", "started_at", "uncertain")
    BRANCH_FIELD_NUMBER: _ClassVar[int]
    OLD_COMMIT_FIELD_NUMBER: _ClassVar[int]
    NEW_COMMIT_FIELD_NUMBER: _ClassVar[int]
    STARTED_AT_FIELD_NUMBER: _ClassVar[int]
    UNCERTAIN_FIELD_NUMBER: _ClassVar[int]
    branch: str
    old_commit: str
    new_commit: str
    started_at: _timestamp_pb2.Timestamp
    uncertain: bool
    def __init__(self, branch: _Optional[str] = ..., old_commit: _Optional[str] = ..., new_commit: _Optional[str] = ..., started_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., uncertain: _Optional[bool] = ...) -> None: ...

class RemoteStatus(_message.Message):
    __slots__ = ("base_head", "publication_head", "verified_at", "attempted_at", "failure", "freshness", "base", "publication", "pending", "push_in_flight", "pending_pull_request", "pull_request_in_flight")
    BASE_HEAD_FIELD_NUMBER: _ClassVar[int]
    PUBLICATION_HEAD_FIELD_NUMBER: _ClassVar[int]
    VERIFIED_AT_FIELD_NUMBER: _ClassVar[int]
    ATTEMPTED_AT_FIELD_NUMBER: _ClassVar[int]
    FAILURE_FIELD_NUMBER: _ClassVar[int]
    FRESHNESS_FIELD_NUMBER: _ClassVar[int]
    BASE_FIELD_NUMBER: _ClassVar[int]
    PUBLICATION_FIELD_NUMBER: _ClassVar[int]
    PENDING_FIELD_NUMBER: _ClassVar[int]
    PUSH_IN_FLIGHT_FIELD_NUMBER: _ClassVar[int]
    PENDING_PULL_REQUEST_FIELD_NUMBER: _ClassVar[int]
    PULL_REQUEST_IN_FLIGHT_FIELD_NUMBER: _ClassVar[int]
    base_head: str
    publication_head: str
    verified_at: _timestamp_pb2.Timestamp
    attempted_at: _timestamp_pb2.Timestamp
    failure: str
    freshness: RemoteFreshness
    base: Comparison
    publication: Comparison
    pending: PendingPush
    push_in_flight: bool
    pending_pull_request: PendingGitHubPullRequest
    pull_request_in_flight: bool
    def __init__(self, base_head: _Optional[str] = ..., publication_head: _Optional[str] = ..., verified_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., attempted_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., failure: _Optional[str] = ..., freshness: _Optional[_Union[RemoteFreshness, str]] = ..., base: _Optional[_Union[Comparison, _Mapping]] = ..., publication: _Optional[_Union[Comparison, _Mapping]] = ..., pending: _Optional[_Union[PendingPush, _Mapping]] = ..., push_in_flight: _Optional[bool] = ..., pending_pull_request: _Optional[_Union[PendingGitHubPullRequest, _Mapping]] = ..., pull_request_in_flight: _Optional[bool] = ...) -> None: ...

class PendingGitHubPullRequest(_message.Message):
    __slots__ = ("head_branch", "head_sha", "base_branch", "base_sha", "title", "started_at", "uncertain")
    HEAD_BRANCH_FIELD_NUMBER: _ClassVar[int]
    HEAD_SHA_FIELD_NUMBER: _ClassVar[int]
    BASE_BRANCH_FIELD_NUMBER: _ClassVar[int]
    BASE_SHA_FIELD_NUMBER: _ClassVar[int]
    TITLE_FIELD_NUMBER: _ClassVar[int]
    STARTED_AT_FIELD_NUMBER: _ClassVar[int]
    UNCERTAIN_FIELD_NUMBER: _ClassVar[int]
    head_branch: str
    head_sha: str
    base_branch: str
    base_sha: str
    title: str
    started_at: _timestamp_pb2.Timestamp
    uncertain: bool
    def __init__(self, head_branch: _Optional[str] = ..., head_sha: _Optional[str] = ..., base_branch: _Optional[str] = ..., base_sha: _Optional[str] = ..., title: _Optional[str] = ..., started_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., uncertain: _Optional[bool] = ...) -> None: ...

class Commit(_message.Message):
    __slots__ = ("hash", "parents", "author_name", "author_email", "authored_at", "message")
    HASH_FIELD_NUMBER: _ClassVar[int]
    PARENTS_FIELD_NUMBER: _ClassVar[int]
    AUTHOR_NAME_FIELD_NUMBER: _ClassVar[int]
    AUTHOR_EMAIL_FIELD_NUMBER: _ClassVar[int]
    AUTHORED_AT_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    hash: str
    parents: _containers.RepeatedScalarFieldContainer[str]
    author_name: str
    author_email: str
    authored_at: _timestamp_pb2.Timestamp
    message: str
    def __init__(self, hash: _Optional[str] = ..., parents: _Optional[_Iterable[str]] = ..., author_name: _Optional[str] = ..., author_email: _Optional[str] = ..., authored_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., message: _Optional[str] = ...) -> None: ...

class Change(_message.Message):
    __slots__ = ("path", "kind", "from_mode", "to_mode", "from_size", "to_size", "textual", "from_path", "patch")
    PATH_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    FROM_MODE_FIELD_NUMBER: _ClassVar[int]
    TO_MODE_FIELD_NUMBER: _ClassVar[int]
    FROM_SIZE_FIELD_NUMBER: _ClassVar[int]
    TO_SIZE_FIELD_NUMBER: _ClassVar[int]
    TEXTUAL_FIELD_NUMBER: _ClassVar[int]
    FROM_PATH_FIELD_NUMBER: _ClassVar[int]
    PATCH_FIELD_NUMBER: _ClassVar[int]
    path: str
    kind: ChangeKind
    from_mode: FileMode
    to_mode: FileMode
    from_size: int
    to_size: int
    textual: bool
    from_path: str
    patch: str
    def __init__(self, path: _Optional[str] = ..., kind: _Optional[_Union[ChangeKind, str]] = ..., from_mode: _Optional[_Union[FileMode, str]] = ..., to_mode: _Optional[_Union[FileMode, str]] = ..., from_size: _Optional[int] = ..., to_size: _Optional[int] = ..., textual: _Optional[bool] = ..., from_path: _Optional[str] = ..., patch: _Optional[str] = ...) -> None: ...

class ListBranchesRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class ListBranchesResponse(_message.Message):
    __slots__ = ("branches", "base_branch", "work_branch")
    BRANCHES_FIELD_NUMBER: _ClassVar[int]
    BASE_BRANCH_FIELD_NUMBER: _ClassVar[int]
    WORK_BRANCH_FIELD_NUMBER: _ClassVar[int]
    branches: _containers.RepeatedCompositeFieldContainer[Branch]
    base_branch: str
    work_branch: str
    def __init__(self, branches: _Optional[_Iterable[_Union[Branch, _Mapping]]] = ..., base_branch: _Optional[str] = ..., work_branch: _Optional[str] = ...) -> None: ...

class GetHistoryRequest(_message.Message):
    __slots__ = ("scenario_id", "branch", "limit")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    BRANCH_FIELD_NUMBER: _ClassVar[int]
    LIMIT_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    branch: str
    limit: int
    def __init__(self, scenario_id: _Optional[str] = ..., branch: _Optional[str] = ..., limit: _Optional[int] = ...) -> None: ...

class GetHistoryResponse(_message.Message):
    __slots__ = ("commits",)
    COMMITS_FIELD_NUMBER: _ClassVar[int]
    commits: _containers.RepeatedCompositeFieldContainer[Commit]
    def __init__(self, commits: _Optional[_Iterable[_Union[Commit, _Mapping]]] = ...) -> None: ...

class CreateBranchRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_revision", "expected_binding", "name", "origin")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_BINDING_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    ORIGIN_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_revision: str
    expected_binding: str
    name: str
    origin: BranchOrigin
    def __init__(self, scenario_id: _Optional[str] = ..., expected_revision: _Optional[str] = ..., expected_binding: _Optional[str] = ..., name: _Optional[str] = ..., origin: _Optional[_Union[BranchOrigin, str]] = ...) -> None: ...

class SwitchBranchRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_revision", "expected_binding", "name")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_BINDING_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_revision: str
    expected_binding: str
    name: str
    def __init__(self, scenario_id: _Optional[str] = ..., expected_revision: _Optional[str] = ..., expected_binding: _Optional[str] = ..., name: _Optional[str] = ...) -> None: ...

class BranchResponse(_message.Message):
    __slots__ = ("revision", "binding", "sources_replaced")
    REVISION_FIELD_NUMBER: _ClassVar[int]
    BINDING_FIELD_NUMBER: _ClassVar[int]
    SOURCES_REPLACED_FIELD_NUMBER: _ClassVar[int]
    revision: str
    binding: Binding
    sources_replaced: bool
    def __init__(self, revision: _Optional[str] = ..., binding: _Optional[_Union[Binding, _Mapping]] = ..., sources_replaced: _Optional[bool] = ...) -> None: ...

class PrepareCommitRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_revision", "expected_binding", "include_secrets")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_BINDING_FIELD_NUMBER: _ClassVar[int]
    INCLUDE_SECRETS_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_revision: str
    expected_binding: str
    include_secrets: bool
    def __init__(self, scenario_id: _Optional[str] = ..., expected_revision: _Optional[str] = ..., expected_binding: _Optional[str] = ..., include_secrets: _Optional[bool] = ...) -> None: ...

class Preparation(_message.Message):
    __slots__ = ("preparation_id", "revision", "binding", "branch", "parent_commit", "changes", "patch", "patch_truncated", "materialized_types", "expires_at")
    PREPARATION_ID_FIELD_NUMBER: _ClassVar[int]
    REVISION_FIELD_NUMBER: _ClassVar[int]
    BINDING_FIELD_NUMBER: _ClassVar[int]
    BRANCH_FIELD_NUMBER: _ClassVar[int]
    PARENT_COMMIT_FIELD_NUMBER: _ClassVar[int]
    CHANGES_FIELD_NUMBER: _ClassVar[int]
    PATCH_FIELD_NUMBER: _ClassVar[int]
    PATCH_TRUNCATED_FIELD_NUMBER: _ClassVar[int]
    MATERIALIZED_TYPES_FIELD_NUMBER: _ClassVar[int]
    EXPIRES_AT_FIELD_NUMBER: _ClassVar[int]
    preparation_id: str
    revision: str
    binding: Binding
    branch: str
    parent_commit: str
    changes: _containers.RepeatedCompositeFieldContainer[Change]
    patch: str
    patch_truncated: bool
    materialized_types: _containers.RepeatedScalarFieldContainer[str]
    expires_at: _timestamp_pb2.Timestamp
    def __init__(self, preparation_id: _Optional[str] = ..., revision: _Optional[str] = ..., binding: _Optional[_Union[Binding, _Mapping]] = ..., branch: _Optional[str] = ..., parent_commit: _Optional[str] = ..., changes: _Optional[_Iterable[_Union[Change, _Mapping]]] = ..., patch: _Optional[str] = ..., patch_truncated: _Optional[bool] = ..., materialized_types: _Optional[_Iterable[str]] = ..., expires_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class CommitRequest(_message.Message):
    __slots__ = ("scenario_id", "preparation_id", "message", "author_name", "author_email")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    PREPARATION_ID_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    AUTHOR_NAME_FIELD_NUMBER: _ClassVar[int]
    AUTHOR_EMAIL_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    preparation_id: str
    message: str
    author_name: str
    author_email: str
    def __init__(self, scenario_id: _Optional[str] = ..., preparation_id: _Optional[str] = ..., message: _Optional[str] = ..., author_name: _Optional[str] = ..., author_email: _Optional[str] = ...) -> None: ...

class CommitResponse(_message.Message):
    __slots__ = ("commit", "binding")
    COMMIT_FIELD_NUMBER: _ClassVar[int]
    BINDING_FIELD_NUMBER: _ClassVar[int]
    commit: Commit
    binding: Binding
    def __init__(self, commit: _Optional[_Union[Commit, _Mapping]] = ..., binding: _Optional[_Union[Binding, _Mapping]] = ...) -> None: ...

class InspectRemoteRepositoryRequest(_message.Message):
    __slots__ = ("owner", "name")
    OWNER_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    owner: str
    name: str
    def __init__(self, owner: _Optional[str] = ..., name: _Optional[str] = ...) -> None: ...

class GitHubRepository(_message.Message):
    __slots__ = ("identity", "private", "archived", "disabled", "default_branch", "fork", "parent", "source", "can_pull", "can_push", "html_url")
    IDENTITY_FIELD_NUMBER: _ClassVar[int]
    PRIVATE_FIELD_NUMBER: _ClassVar[int]
    ARCHIVED_FIELD_NUMBER: _ClassVar[int]
    DISABLED_FIELD_NUMBER: _ClassVar[int]
    DEFAULT_BRANCH_FIELD_NUMBER: _ClassVar[int]
    FORK_FIELD_NUMBER: _ClassVar[int]
    PARENT_FIELD_NUMBER: _ClassVar[int]
    SOURCE_FIELD_NUMBER: _ClassVar[int]
    CAN_PULL_FIELD_NUMBER: _ClassVar[int]
    CAN_PUSH_FIELD_NUMBER: _ClassVar[int]
    HTML_URL_FIELD_NUMBER: _ClassVar[int]
    identity: RemoteRepository
    private: bool
    archived: bool
    disabled: bool
    default_branch: str
    fork: bool
    parent: RemoteRepository
    source: RemoteRepository
    can_pull: bool
    can_push: bool
    html_url: str
    def __init__(self, identity: _Optional[_Union[RemoteRepository, _Mapping]] = ..., private: _Optional[bool] = ..., archived: _Optional[bool] = ..., disabled: _Optional[bool] = ..., default_branch: _Optional[str] = ..., fork: _Optional[bool] = ..., parent: _Optional[_Union[RemoteRepository, _Mapping]] = ..., source: _Optional[_Union[RemoteRepository, _Mapping]] = ..., can_pull: _Optional[bool] = ..., can_push: _Optional[bool] = ..., html_url: _Optional[str] = ...) -> None: ...

class RemoteRepositoryInfo(_message.Message):
    __slots__ = ("repository", "branches")
    REPOSITORY_FIELD_NUMBER: _ClassVar[int]
    BRANCHES_FIELD_NUMBER: _ClassVar[int]
    repository: GitHubRepository
    branches: _containers.RepeatedCompositeFieldContainer[Branch]
    def __init__(self, repository: _Optional[_Union[GitHubRepository, _Mapping]] = ..., branches: _Optional[_Iterable[_Union[Branch, _Mapping]]] = ...) -> None: ...

class ListRemoteScenariosRequest(_message.Message):
    __slots__ = ("owner", "name", "branch")
    OWNER_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    BRANCH_FIELD_NUMBER: _ClassVar[int]
    owner: str
    name: str
    branch: str
    def __init__(self, owner: _Optional[str] = ..., name: _Optional[str] = ..., branch: _Optional[str] = ...) -> None: ...

class ListRemoteScenariosResponse(_message.Message):
    __slots__ = ("paths", "truncated")
    PATHS_FIELD_NUMBER: _ClassVar[int]
    TRUNCATED_FIELD_NUMBER: _ClassVar[int]
    paths: _containers.RepeatedScalarFieldContainer[str]
    truncated: bool
    def __init__(self, paths: _Optional[_Iterable[str]] = ..., truncated: _Optional[bool] = ...) -> None: ...

class ImportRemoteScenarioRequest(_message.Message):
    __slots__ = ("owner", "name", "branch", "scenario_path", "scenario_id", "publication_owner", "publication_name", "replacement")
    OWNER_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    BRANCH_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_PATH_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    PUBLICATION_OWNER_FIELD_NUMBER: _ClassVar[int]
    PUBLICATION_NAME_FIELD_NUMBER: _ClassVar[int]
    REPLACEMENT_FIELD_NUMBER: _ClassVar[int]
    owner: str
    name: str
    branch: str
    scenario_path: str
    scenario_id: str
    publication_owner: str
    publication_name: str
    replacement: ImportReplacement
    def __init__(self, owner: _Optional[str] = ..., name: _Optional[str] = ..., branch: _Optional[str] = ..., scenario_path: _Optional[str] = ..., scenario_id: _Optional[str] = ..., publication_owner: _Optional[str] = ..., publication_name: _Optional[str] = ..., replacement: _Optional[_Union[ImportReplacement, _Mapping]] = ...) -> None: ...

class ImportReplacement(_message.Message):
    __slots__ = ("expected_revision", "removal_token", "editing_session")
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    REMOVAL_TOKEN_FIELD_NUMBER: _ClassVar[int]
    EDITING_SESSION_FIELD_NUMBER: _ClassVar[int]
    expected_revision: str
    removal_token: str
    editing_session: str
    def __init__(self, expected_revision: _Optional[str] = ..., removal_token: _Optional[str] = ..., editing_session: _Optional[str] = ...) -> None: ...

class LinkRemoteScenarioRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_revision", "owner", "name", "branch", "scenario_path")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    OWNER_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    BRANCH_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_PATH_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_revision: str
    owner: str
    name: str
    branch: str
    scenario_path: str
    def __init__(self, scenario_id: _Optional[str] = ..., expected_revision: _Optional[str] = ..., owner: _Optional[str] = ..., name: _Optional[str] = ..., branch: _Optional[str] = ..., scenario_path: _Optional[str] = ...) -> None: ...

class SetPublicationRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_binding", "owner", "name")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_BINDING_FIELD_NUMBER: _ClassVar[int]
    OWNER_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_binding: str
    owner: str
    name: str
    def __init__(self, scenario_id: _Optional[str] = ..., expected_binding: _Optional[str] = ..., owner: _Optional[str] = ..., name: _Optional[str] = ...) -> None: ...

class SetPublicationResponse(_message.Message):
    __slots__ = ("binding",)
    BINDING_FIELD_NUMBER: _ClassVar[int]
    binding: Binding
    def __init__(self, binding: _Optional[_Union[Binding, _Mapping]] = ...) -> None: ...

class FetchRemoteRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class PreviewPushRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class PushPreview(_message.Message):
    __slots__ = ("destination", "branch", "remote_head", "local_head", "commits", "commits_capped", "outside_changes", "outside_capped", "blocked", "blocked_message", "changes", "changes_capped")
    DESTINATION_FIELD_NUMBER: _ClassVar[int]
    BRANCH_FIELD_NUMBER: _ClassVar[int]
    REMOTE_HEAD_FIELD_NUMBER: _ClassVar[int]
    LOCAL_HEAD_FIELD_NUMBER: _ClassVar[int]
    COMMITS_FIELD_NUMBER: _ClassVar[int]
    COMMITS_CAPPED_FIELD_NUMBER: _ClassVar[int]
    OUTSIDE_CHANGES_FIELD_NUMBER: _ClassVar[int]
    OUTSIDE_CAPPED_FIELD_NUMBER: _ClassVar[int]
    BLOCKED_FIELD_NUMBER: _ClassVar[int]
    BLOCKED_MESSAGE_FIELD_NUMBER: _ClassVar[int]
    CHANGES_FIELD_NUMBER: _ClassVar[int]
    CHANGES_CAPPED_FIELD_NUMBER: _ClassVar[int]
    destination: RemoteRepository
    branch: str
    remote_head: str
    local_head: str
    commits: _containers.RepeatedCompositeFieldContainer[Commit]
    commits_capped: bool
    outside_changes: _containers.RepeatedCompositeFieldContainer[Change]
    outside_capped: bool
    blocked: VersionControlReason
    blocked_message: str
    changes: _containers.RepeatedCompositeFieldContainer[Change]
    changes_capped: bool
    def __init__(self, destination: _Optional[_Union[RemoteRepository, _Mapping]] = ..., branch: _Optional[str] = ..., remote_head: _Optional[str] = ..., local_head: _Optional[str] = ..., commits: _Optional[_Iterable[_Union[Commit, _Mapping]]] = ..., commits_capped: _Optional[bool] = ..., outside_changes: _Optional[_Iterable[_Union[Change, _Mapping]]] = ..., outside_capped: _Optional[bool] = ..., blocked: _Optional[_Union[VersionControlReason, str]] = ..., blocked_message: _Optional[str] = ..., changes: _Optional[_Iterable[_Union[Change, _Mapping]]] = ..., changes_capped: _Optional[bool] = ...) -> None: ...

class PushRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_binding", "expected_local_head", "expected_remote_head")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_BINDING_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_LOCAL_HEAD_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REMOTE_HEAD_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_binding: str
    expected_local_head: str
    expected_remote_head: str
    def __init__(self, scenario_id: _Optional[str] = ..., expected_binding: _Optional[str] = ..., expected_local_head: _Optional[str] = ..., expected_remote_head: _Optional[str] = ...) -> None: ...

class ReconcilePushRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class PushResponse(_message.Message):
    __slots__ = ("outcome", "commit", "status")
    OUTCOME_FIELD_NUMBER: _ClassVar[int]
    COMMIT_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    outcome: PushOutcome
    commit: str
    status: VersionControlStatus
    def __init__(self, outcome: _Optional[_Union[PushOutcome, str]] = ..., commit: _Optional[str] = ..., status: _Optional[_Union[VersionControlStatus, _Mapping]] = ...) -> None: ...

class PullRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_revision", "expected_binding", "expected_head", "expected_target")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_BINDING_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_HEAD_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_TARGET_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_revision: str
    expected_binding: str
    expected_head: str
    expected_target: str
    def __init__(self, scenario_id: _Optional[str] = ..., expected_revision: _Optional[str] = ..., expected_binding: _Optional[str] = ..., expected_head: _Optional[str] = ..., expected_target: _Optional[str] = ...) -> None: ...

class UpdateFromBaseRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_revision", "expected_binding", "expected_head", "expected_target")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_BINDING_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_HEAD_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_TARGET_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_revision: str
    expected_binding: str
    expected_head: str
    expected_target: str
    def __init__(self, scenario_id: _Optional[str] = ..., expected_revision: _Optional[str] = ..., expected_binding: _Optional[str] = ..., expected_head: _Optional[str] = ..., expected_target: _Optional[str] = ...) -> None: ...

class UpdateResponse(_message.Message):
    __slots__ = ("revision", "binding", "sources_replaced", "outcome", "base_advanced")
    REVISION_FIELD_NUMBER: _ClassVar[int]
    BINDING_FIELD_NUMBER: _ClassVar[int]
    SOURCES_REPLACED_FIELD_NUMBER: _ClassVar[int]
    OUTCOME_FIELD_NUMBER: _ClassVar[int]
    BASE_ADVANCED_FIELD_NUMBER: _ClassVar[int]
    revision: str
    binding: Binding
    sources_replaced: bool
    outcome: UpdateOutcome
    base_advanced: bool
    def __init__(self, revision: _Optional[str] = ..., binding: _Optional[_Union[Binding, _Mapping]] = ..., sources_replaced: _Optional[bool] = ..., outcome: _Optional[_Union[UpdateOutcome, str]] = ..., base_advanced: _Optional[bool] = ...) -> None: ...

class VersionControlError(_message.Message):
    __slots__ = ("reason", "local_commit", "remote_commit", "merge_base", "local_only", "remote_only", "retry_after_seconds")
    REASON_FIELD_NUMBER: _ClassVar[int]
    LOCAL_COMMIT_FIELD_NUMBER: _ClassVar[int]
    REMOTE_COMMIT_FIELD_NUMBER: _ClassVar[int]
    MERGE_BASE_FIELD_NUMBER: _ClassVar[int]
    LOCAL_ONLY_FIELD_NUMBER: _ClassVar[int]
    REMOTE_ONLY_FIELD_NUMBER: _ClassVar[int]
    RETRY_AFTER_SECONDS_FIELD_NUMBER: _ClassVar[int]
    reason: VersionControlReason
    local_commit: str
    remote_commit: str
    merge_base: str
    local_only: int
    remote_only: int
    retry_after_seconds: int
    def __init__(self, reason: _Optional[_Union[VersionControlReason, str]] = ..., local_commit: _Optional[str] = ..., remote_commit: _Optional[str] = ..., merge_base: _Optional[str] = ..., local_only: _Optional[int] = ..., remote_only: _Optional[int] = ..., retry_after_seconds: _Optional[int] = ...) -> None: ...

class PreviewGitHubPullRequestRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class GitHubPullRequestSide(_message.Message):
    __slots__ = ("repository", "branch", "sha")
    REPOSITORY_FIELD_NUMBER: _ClassVar[int]
    BRANCH_FIELD_NUMBER: _ClassVar[int]
    SHA_FIELD_NUMBER: _ClassVar[int]
    repository: RemoteRepository
    branch: str
    sha: str
    def __init__(self, repository: _Optional[_Union[RemoteRepository, _Mapping]] = ..., branch: _Optional[str] = ..., sha: _Optional[str] = ...) -> None: ...

class GitHubPullRequest(_message.Message):
    __slots__ = ("number", "state", "draft", "title", "url", "author", "head_sha", "base_sha", "created_at")
    NUMBER_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    DRAFT_FIELD_NUMBER: _ClassVar[int]
    TITLE_FIELD_NUMBER: _ClassVar[int]
    URL_FIELD_NUMBER: _ClassVar[int]
    AUTHOR_FIELD_NUMBER: _ClassVar[int]
    HEAD_SHA_FIELD_NUMBER: _ClassVar[int]
    BASE_SHA_FIELD_NUMBER: _ClassVar[int]
    CREATED_AT_FIELD_NUMBER: _ClassVar[int]
    number: int
    state: GitHubPullRequestState
    draft: bool
    title: str
    url: str
    author: str
    head_sha: str
    base_sha: str
    created_at: _timestamp_pb2.Timestamp
    def __init__(self, number: _Optional[int] = ..., state: _Optional[_Union[GitHubPullRequestState, str]] = ..., draft: _Optional[bool] = ..., title: _Optional[str] = ..., url: _Optional[str] = ..., author: _Optional[str] = ..., head_sha: _Optional[str] = ..., base_sha: _Optional[str] = ..., created_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class GitHubPullRequestPreview(_message.Message):
    __slots__ = ("account", "head", "base", "local_head", "unpublished", "unpublished_capped", "merge_base", "multiple_merge_bases", "commits", "commits_capped", "changes", "changes_complete", "patch_truncated", "scenario_path", "outside_changes", "uncommitted", "open", "others", "list_truncated", "blocked", "blocked_message", "suggested_title", "suggested_body", "binding_state")
    ACCOUNT_FIELD_NUMBER: _ClassVar[int]
    HEAD_FIELD_NUMBER: _ClassVar[int]
    BASE_FIELD_NUMBER: _ClassVar[int]
    LOCAL_HEAD_FIELD_NUMBER: _ClassVar[int]
    UNPUBLISHED_FIELD_NUMBER: _ClassVar[int]
    UNPUBLISHED_CAPPED_FIELD_NUMBER: _ClassVar[int]
    MERGE_BASE_FIELD_NUMBER: _ClassVar[int]
    MULTIPLE_MERGE_BASES_FIELD_NUMBER: _ClassVar[int]
    COMMITS_FIELD_NUMBER: _ClassVar[int]
    COMMITS_CAPPED_FIELD_NUMBER: _ClassVar[int]
    CHANGES_FIELD_NUMBER: _ClassVar[int]
    CHANGES_COMPLETE_FIELD_NUMBER: _ClassVar[int]
    PATCH_TRUNCATED_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_PATH_FIELD_NUMBER: _ClassVar[int]
    OUTSIDE_CHANGES_FIELD_NUMBER: _ClassVar[int]
    UNCOMMITTED_FIELD_NUMBER: _ClassVar[int]
    OPEN_FIELD_NUMBER: _ClassVar[int]
    OTHERS_FIELD_NUMBER: _ClassVar[int]
    LIST_TRUNCATED_FIELD_NUMBER: _ClassVar[int]
    BLOCKED_FIELD_NUMBER: _ClassVar[int]
    BLOCKED_MESSAGE_FIELD_NUMBER: _ClassVar[int]
    SUGGESTED_TITLE_FIELD_NUMBER: _ClassVar[int]
    SUGGESTED_BODY_FIELD_NUMBER: _ClassVar[int]
    BINDING_STATE_FIELD_NUMBER: _ClassVar[int]
    account: str
    head: GitHubPullRequestSide
    base: GitHubPullRequestSide
    local_head: str
    unpublished: int
    unpublished_capped: bool
    merge_base: str
    multiple_merge_bases: bool
    commits: _containers.RepeatedCompositeFieldContainer[Commit]
    commits_capped: bool
    changes: _containers.RepeatedCompositeFieldContainer[Change]
    changes_complete: bool
    patch_truncated: bool
    scenario_path: str
    outside_changes: int
    uncommitted: int
    open: GitHubPullRequest
    others: _containers.RepeatedCompositeFieldContainer[GitHubPullRequest]
    list_truncated: bool
    blocked: VersionControlReason
    blocked_message: str
    suggested_title: str
    suggested_body: str
    binding_state: str
    def __init__(self, account: _Optional[str] = ..., head: _Optional[_Union[GitHubPullRequestSide, _Mapping]] = ..., base: _Optional[_Union[GitHubPullRequestSide, _Mapping]] = ..., local_head: _Optional[str] = ..., unpublished: _Optional[int] = ..., unpublished_capped: _Optional[bool] = ..., merge_base: _Optional[str] = ..., multiple_merge_bases: _Optional[bool] = ..., commits: _Optional[_Iterable[_Union[Commit, _Mapping]]] = ..., commits_capped: _Optional[bool] = ..., changes: _Optional[_Iterable[_Union[Change, _Mapping]]] = ..., changes_complete: _Optional[bool] = ..., patch_truncated: _Optional[bool] = ..., scenario_path: _Optional[str] = ..., outside_changes: _Optional[int] = ..., uncommitted: _Optional[int] = ..., open: _Optional[_Union[GitHubPullRequest, _Mapping]] = ..., others: _Optional[_Iterable[_Union[GitHubPullRequest, _Mapping]]] = ..., list_truncated: _Optional[bool] = ..., blocked: _Optional[_Union[VersionControlReason, str]] = ..., blocked_message: _Optional[str] = ..., suggested_title: _Optional[str] = ..., suggested_body: _Optional[str] = ..., binding_state: _Optional[str] = ...) -> None: ...

class CreateGitHubPullRequestRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_binding", "head_sha", "base_sha", "title", "body")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_BINDING_FIELD_NUMBER: _ClassVar[int]
    HEAD_SHA_FIELD_NUMBER: _ClassVar[int]
    BASE_SHA_FIELD_NUMBER: _ClassVar[int]
    TITLE_FIELD_NUMBER: _ClassVar[int]
    BODY_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_binding: str
    head_sha: str
    base_sha: str
    title: str
    body: str
    def __init__(self, scenario_id: _Optional[str] = ..., expected_binding: _Optional[str] = ..., head_sha: _Optional[str] = ..., base_sha: _Optional[str] = ..., title: _Optional[str] = ..., body: _Optional[str] = ...) -> None: ...

class ReconcileGitHubPullRequestRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class GitHubPullRequestResult(_message.Message):
    __slots__ = ("outcome", "pull_request", "head_moved")
    OUTCOME_FIELD_NUMBER: _ClassVar[int]
    PULL_REQUEST_FIELD_NUMBER: _ClassVar[int]
    HEAD_MOVED_FIELD_NUMBER: _ClassVar[int]
    outcome: GitHubPullRequestOutcome
    pull_request: GitHubPullRequest
    head_moved: bool
    def __init__(self, outcome: _Optional[_Union[GitHubPullRequestOutcome, str]] = ..., pull_request: _Optional[_Union[GitHubPullRequest, _Mapping]] = ..., head_moved: _Optional[bool] = ...) -> None: ...

class InspectRemovalRequest(_message.Message):
    __slots__ = ("scenario_id", "editing_session")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EDITING_SESSION_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    editing_session: str
    def __init__(self, scenario_id: _Optional[str] = ..., editing_session: _Optional[str] = ...) -> None: ...

class RemovalBranch(_message.Message):
    __slots__ = ("name", "head", "unpublished", "capped", "selected", "base")
    NAME_FIELD_NUMBER: _ClassVar[int]
    HEAD_FIELD_NUMBER: _ClassVar[int]
    UNPUBLISHED_FIELD_NUMBER: _ClassVar[int]
    CAPPED_FIELD_NUMBER: _ClassVar[int]
    SELECTED_FIELD_NUMBER: _ClassVar[int]
    BASE_FIELD_NUMBER: _ClassVar[int]
    name: str
    head: str
    unpublished: int
    capped: bool
    selected: bool
    base: bool
    def __init__(self, name: _Optional[str] = ..., head: _Optional[str] = ..., unpublished: _Optional[int] = ..., capped: _Optional[bool] = ..., selected: _Optional[bool] = ..., base: _Optional[bool] = ...) -> None: ...

class RemovalReport(_message.Message):
    __slots__ = ("revision", "linked", "uncommitted", "branches", "remote", "remote_pending", "recovery_dir", "token", "editing_sessions")
    REVISION_FIELD_NUMBER: _ClassVar[int]
    LINKED_FIELD_NUMBER: _ClassVar[int]
    UNCOMMITTED_FIELD_NUMBER: _ClassVar[int]
    BRANCHES_FIELD_NUMBER: _ClassVar[int]
    REMOTE_FIELD_NUMBER: _ClassVar[int]
    REMOTE_PENDING_FIELD_NUMBER: _ClassVar[int]
    RECOVERY_DIR_FIELD_NUMBER: _ClassVar[int]
    TOKEN_FIELD_NUMBER: _ClassVar[int]
    EDITING_SESSIONS_FIELD_NUMBER: _ClassVar[int]
    revision: str
    linked: bool
    uncommitted: _containers.RepeatedCompositeFieldContainer[Change]
    branches: _containers.RepeatedCompositeFieldContainer[RemovalBranch]
    remote: RemoteStatus
    remote_pending: bool
    recovery_dir: str
    token: str
    editing_sessions: _containers.RepeatedCompositeFieldContainer[_editing_pb2.EditingSession]
    def __init__(self, revision: _Optional[str] = ..., linked: _Optional[bool] = ..., uncommitted: _Optional[_Iterable[_Union[Change, _Mapping]]] = ..., branches: _Optional[_Iterable[_Union[RemovalBranch, _Mapping]]] = ..., remote: _Optional[_Union[RemoteStatus, _Mapping]] = ..., remote_pending: _Optional[bool] = ..., recovery_dir: _Optional[str] = ..., token: _Optional[str] = ..., editing_sessions: _Optional[_Iterable[_Union[_editing_pb2.EditingSession, _Mapping]]] = ...) -> None: ...

class UnlinkScenarioRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_revision", "removal_token", "editing_session")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    REMOVAL_TOKEN_FIELD_NUMBER: _ClassVar[int]
    EDITING_SESSION_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_revision: str
    removal_token: str
    editing_session: str
    def __init__(self, scenario_id: _Optional[str] = ..., expected_revision: _Optional[str] = ..., removal_token: _Optional[str] = ..., editing_session: _Optional[str] = ...) -> None: ...

class UnlinkScenarioResponse(_message.Message):
    __slots__ = ("revision", "recovery")
    REVISION_FIELD_NUMBER: _ClassVar[int]
    RECOVERY_FIELD_NUMBER: _ClassVar[int]
    revision: str
    recovery: str
    def __init__(self, revision: _Optional[str] = ..., recovery: _Optional[str] = ...) -> None: ...

class ListRecoveriesRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class Recovery(_message.Message):
    __slots__ = ("name", "size", "scenario", "reason", "created_at", "revision", "branches", "damaged")
    NAME_FIELD_NUMBER: _ClassVar[int]
    SIZE_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    CREATED_AT_FIELD_NUMBER: _ClassVar[int]
    REVISION_FIELD_NUMBER: _ClassVar[int]
    BRANCHES_FIELD_NUMBER: _ClassVar[int]
    DAMAGED_FIELD_NUMBER: _ClassVar[int]
    name: str
    size: int
    scenario: str
    reason: str
    created_at: _timestamp_pb2.Timestamp
    revision: str
    branches: _containers.RepeatedCompositeFieldContainer[Branch]
    damaged: bool
    def __init__(self, name: _Optional[str] = ..., size: _Optional[int] = ..., scenario: _Optional[str] = ..., reason: _Optional[str] = ..., created_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., revision: _Optional[str] = ..., branches: _Optional[_Iterable[_Union[Branch, _Mapping]]] = ..., damaged: _Optional[bool] = ...) -> None: ...

class ListRecoveriesResponse(_message.Message):
    __slots__ = ("recoveries", "configured")
    RECOVERIES_FIELD_NUMBER: _ClassVar[int]
    CONFIGURED_FIELD_NUMBER: _ClassVar[int]
    recoveries: _containers.RepeatedCompositeFieldContainer[Recovery]
    configured: bool
    def __init__(self, recoveries: _Optional[_Iterable[_Union[Recovery, _Mapping]]] = ..., configured: _Optional[bool] = ...) -> None: ...

class RestoreRecoveryRequest(_message.Message):
    __slots__ = ("name", "scenario_id")
    NAME_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    name: str
    scenario_id: str
    def __init__(self, name: _Optional[str] = ..., scenario_id: _Optional[str] = ...) -> None: ...

class RestoreRecoveryResponse(_message.Message):
    __slots__ = ("revision", "binding")
    REVISION_FIELD_NUMBER: _ClassVar[int]
    BINDING_FIELD_NUMBER: _ClassVar[int]
    revision: str
    binding: Binding
    def __init__(self, revision: _Optional[str] = ..., binding: _Optional[_Union[Binding, _Mapping]] = ...) -> None: ...
