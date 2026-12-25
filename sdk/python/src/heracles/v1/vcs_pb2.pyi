import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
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

class ChangeKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    CHANGE_KIND_UNSPECIFIED: _ClassVar[ChangeKind]
    CHANGE_KIND_ADDED: _ClassVar[ChangeKind]
    CHANGE_KIND_DELETED: _ClassVar[ChangeKind]
    CHANGE_KIND_MODIFIED: _ClassVar[ChangeKind]

class FileMode(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    FILE_MODE_UNSPECIFIED: _ClassVar[FileMode]
    FILE_MODE_REGULAR: _ClassVar[FileMode]
    FILE_MODE_EXECUTABLE: _ClassVar[FileMode]
    FILE_MODE_SYMLINK: _ClassVar[FileMode]
    FILE_MODE_SUBMODULE: _ClassVar[FileMode]

class VersionControlReason(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    VERSION_CONTROL_REASON_UNSPECIFIED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_NOT_LINKED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_ALREADY_LINKED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_LINK_AMBIGUOUS: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_BINDING_CHANGED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PREPARATION_EXPIRED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REPOSITORY_MISSING: _ClassVar[VersionControlReason]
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
    VERSION_CONTROL_REASON_IGNORED_FILE_IN_THE_WAY: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_HISTORY_LOSS_UNACKNOWLEDGED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_NOT_REMOTE: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_INVALID_REMOTE_NAME: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_UNAVAILABLE: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_NOT_FOUND: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_ACCESS_DENIED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_MOVED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PUSH_REJECTED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PUSH_UNCERTAIN: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_DIVERGED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_NOT_FETCHED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_AHEAD: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_RATE_LIMITED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PREVIEW_STALE: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PULL_REQUEST_UNCERTAIN: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PULL_REQUEST_REJECTED: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_PULL_REQUEST_INVALID: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOTE_OPERATION_PENDING: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_REMOVAL_STALE: _ClassVar[VersionControlReason]
    VERSION_CONTROL_REASON_BRANCH_PROTECTED: _ClassVar[VersionControlReason]
REMOTE_FRESHNESS_UNSPECIFIED: RemoteFreshness
REMOTE_FRESHNESS_UNKNOWN: RemoteFreshness
REMOTE_FRESHNESS_CURRENT: RemoteFreshness
REMOTE_FRESHNESS_STALE: RemoteFreshness
REMOTE_FRESHNESS_UNVERIFIABLE: RemoteFreshness
CHANGE_KIND_UNSPECIFIED: ChangeKind
CHANGE_KIND_ADDED: ChangeKind
CHANGE_KIND_DELETED: ChangeKind
CHANGE_KIND_MODIFIED: ChangeKind
FILE_MODE_UNSPECIFIED: FileMode
FILE_MODE_REGULAR: FileMode
FILE_MODE_EXECUTABLE: FileMode
FILE_MODE_SYMLINK: FileMode
FILE_MODE_SUBMODULE: FileMode
VERSION_CONTROL_REASON_UNSPECIFIED: VersionControlReason
VERSION_CONTROL_REASON_NOT_LINKED: VersionControlReason
VERSION_CONTROL_REASON_ALREADY_LINKED: VersionControlReason
VERSION_CONTROL_REASON_LINK_AMBIGUOUS: VersionControlReason
VERSION_CONTROL_REASON_BINDING_CHANGED: VersionControlReason
VERSION_CONTROL_REASON_PREPARATION_EXPIRED: VersionControlReason
VERSION_CONTROL_REASON_REPOSITORY_MISSING: VersionControlReason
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
VERSION_CONTROL_REASON_IGNORED_FILE_IN_THE_WAY: VersionControlReason
VERSION_CONTROL_REASON_HISTORY_LOSS_UNACKNOWLEDGED: VersionControlReason
VERSION_CONTROL_REASON_NOT_REMOTE: VersionControlReason
VERSION_CONTROL_REASON_INVALID_REMOTE_NAME: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_UNAVAILABLE: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_NOT_FOUND: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_ACCESS_DENIED: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_MOVED: VersionControlReason
VERSION_CONTROL_REASON_PUSH_REJECTED: VersionControlReason
VERSION_CONTROL_REASON_PUSH_UNCERTAIN: VersionControlReason
VERSION_CONTROL_REASON_DIVERGED: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_NOT_FETCHED: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_AHEAD: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_RATE_LIMITED: VersionControlReason
VERSION_CONTROL_REASON_PREVIEW_STALE: VersionControlReason
VERSION_CONTROL_REASON_PULL_REQUEST_UNCERTAIN: VersionControlReason
VERSION_CONTROL_REASON_PULL_REQUEST_REJECTED: VersionControlReason
VERSION_CONTROL_REASON_PULL_REQUEST_INVALID: VersionControlReason
VERSION_CONTROL_REASON_REMOTE_OPERATION_PENDING: VersionControlReason
VERSION_CONTROL_REASON_REMOVAL_STALE: VersionControlReason
VERSION_CONTROL_REASON_BRANCH_PROTECTED: VersionControlReason

class InspectRepositoryRequest(_message.Message):
    __slots__ = ("path",)
    PATH_FIELD_NUMBER: _ClassVar[int]
    path: str
    def __init__(self, path: _Optional[str] = ...) -> None: ...

class InspectRepositoryResponse(_message.Message):
    __slots__ = ("roots", "repositories", "path", "head", "branches")
    ROOTS_FIELD_NUMBER: _ClassVar[int]
    REPOSITORIES_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    HEAD_FIELD_NUMBER: _ClassVar[int]
    BRANCHES_FIELD_NUMBER: _ClassVar[int]
    roots: _containers.RepeatedScalarFieldContainer[str]
    repositories: _containers.RepeatedScalarFieldContainer[str]
    path: str
    head: str
    branches: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, roots: _Optional[_Iterable[str]] = ..., repositories: _Optional[_Iterable[str]] = ..., path: _Optional[str] = ..., head: _Optional[str] = ..., branches: _Optional[_Iterable[str]] = ...) -> None: ...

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
    __slots__ = ("revision", "binding")
    REVISION_FIELD_NUMBER: _ClassVar[int]
    BINDING_FIELD_NUMBER: _ClassVar[int]
    revision: str
    binding: Binding
    def __init__(self, revision: _Optional[str] = ..., binding: _Optional[_Union[Binding, _Mapping]] = ...) -> None: ...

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
    __slots__ = ("revision", "binding")
    REVISION_FIELD_NUMBER: _ClassVar[int]
    BINDING_FIELD_NUMBER: _ClassVar[int]
    revision: str
    binding: Binding
    def __init__(self, revision: _Optional[str] = ..., binding: _Optional[_Union[Binding, _Mapping]] = ...) -> None: ...

class Binding(_message.Message):
    __slots__ = ("scenario_path", "base_branch", "work_branch", "state", "remote")
    SCENARIO_PATH_FIELD_NUMBER: _ClassVar[int]
    BASE_BRANCH_FIELD_NUMBER: _ClassVar[int]
    WORK_BRANCH_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    REMOTE_FIELD_NUMBER: _ClassVar[int]
    scenario_path: str
    base_branch: str
    work_branch: str
    state: str
    remote: RemoteRepository
    def __init__(self, scenario_path: _Optional[str] = ..., base_branch: _Optional[str] = ..., work_branch: _Optional[str] = ..., state: _Optional[str] = ..., remote: _Optional[_Union[RemoteRepository, _Mapping]] = ...) -> None: ...

class RemoteRepository(_message.Message):
    __slots__ = ("owner", "name")
    OWNER_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    owner: str
    name: str
    def __init__(self, owner: _Optional[str] = ..., name: _Optional[str] = ...) -> None: ...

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
    __slots__ = ("change",)
    CHANGE_FIELD_NUMBER: _ClassVar[int]
    change: Change
    def __init__(self, change: _Optional[_Union[Change, _Mapping]] = ...) -> None: ...

class VersionControlStatus(_message.Message):
    __slots__ = ("revision", "binding", "base", "current", "changes", "remote", "branches", "history", "history_more")
    REVISION_FIELD_NUMBER: _ClassVar[int]
    BINDING_FIELD_NUMBER: _ClassVar[int]
    BASE_FIELD_NUMBER: _ClassVar[int]
    CURRENT_FIELD_NUMBER: _ClassVar[int]
    CHANGES_FIELD_NUMBER: _ClassVar[int]
    REMOTE_FIELD_NUMBER: _ClassVar[int]
    BRANCHES_FIELD_NUMBER: _ClassVar[int]
    HISTORY_FIELD_NUMBER: _ClassVar[int]
    HISTORY_MORE_FIELD_NUMBER: _ClassVar[int]
    revision: str
    binding: Binding
    base: Commit
    current: Commit
    changes: _containers.RepeatedCompositeFieldContainer[Change]
    remote: RemoteStatus
    branches: _containers.RepeatedCompositeFieldContainer[LocalBranch]
    history: _containers.RepeatedCompositeFieldContainer[Commit]
    history_more: bool
    def __init__(self, revision: _Optional[str] = ..., binding: _Optional[_Union[Binding, _Mapping]] = ..., base: _Optional[_Union[Commit, _Mapping]] = ..., current: _Optional[_Union[Commit, _Mapping]] = ..., changes: _Optional[_Iterable[_Union[Change, _Mapping]]] = ..., remote: _Optional[_Union[RemoteStatus, _Mapping]] = ..., branches: _Optional[_Iterable[_Union[LocalBranch, _Mapping]]] = ..., history: _Optional[_Iterable[_Union[Commit, _Mapping]]] = ..., history_more: _Optional[bool] = ...) -> None: ...

class LocalBranch(_message.Message):
    __slots__ = ("name", "on_github")
    NAME_FIELD_NUMBER: _ClassVar[int]
    ON_GITHUB_FIELD_NUMBER: _ClassVar[int]
    name: str
    on_github: bool
    def __init__(self, name: _Optional[str] = ..., on_github: _Optional[bool] = ...) -> None: ...

class Comparison(_message.Message):
    __slots__ = ("local_only", "remote_only")
    LOCAL_ONLY_FIELD_NUMBER: _ClassVar[int]
    REMOTE_ONLY_FIELD_NUMBER: _ClassVar[int]
    local_only: int
    remote_only: int
    def __init__(self, local_only: _Optional[int] = ..., remote_only: _Optional[int] = ...) -> None: ...

class RemoteStatus(_message.Message):
    __slots__ = ("verified_at", "failed_at", "freshness", "base", "branch")
    VERIFIED_AT_FIELD_NUMBER: _ClassVar[int]
    FAILED_AT_FIELD_NUMBER: _ClassVar[int]
    FRESHNESS_FIELD_NUMBER: _ClassVar[int]
    BASE_FIELD_NUMBER: _ClassVar[int]
    BRANCH_FIELD_NUMBER: _ClassVar[int]
    verified_at: _timestamp_pb2.Timestamp
    failed_at: _timestamp_pb2.Timestamp
    freshness: RemoteFreshness
    base: Comparison
    branch: Comparison
    def __init__(self, verified_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., failed_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., freshness: _Optional[_Union[RemoteFreshness, str]] = ..., base: _Optional[_Union[Comparison, _Mapping]] = ..., branch: _Optional[_Union[Comparison, _Mapping]] = ...) -> None: ...

class Commit(_message.Message):
    __slots__ = ("hash", "parents", "author_name", "author_email", "authored_at", "message", "published")
    HASH_FIELD_NUMBER: _ClassVar[int]
    PARENTS_FIELD_NUMBER: _ClassVar[int]
    AUTHOR_NAME_FIELD_NUMBER: _ClassVar[int]
    AUTHOR_EMAIL_FIELD_NUMBER: _ClassVar[int]
    AUTHORED_AT_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    PUBLISHED_FIELD_NUMBER: _ClassVar[int]
    hash: str
    parents: _containers.RepeatedScalarFieldContainer[str]
    author_name: str
    author_email: str
    authored_at: _timestamp_pb2.Timestamp
    message: str
    published: bool
    def __init__(self, hash: _Optional[str] = ..., parents: _Optional[_Iterable[str]] = ..., author_name: _Optional[str] = ..., author_email: _Optional[str] = ..., authored_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., message: _Optional[str] = ..., published: _Optional[bool] = ...) -> None: ...

class Change(_message.Message):
    __slots__ = ("path", "kind", "from_mode", "to_mode", "from_size", "to_size", "patch", "no_patch")
    PATH_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    FROM_MODE_FIELD_NUMBER: _ClassVar[int]
    TO_MODE_FIELD_NUMBER: _ClassVar[int]
    FROM_SIZE_FIELD_NUMBER: _ClassVar[int]
    TO_SIZE_FIELD_NUMBER: _ClassVar[int]
    PATCH_FIELD_NUMBER: _ClassVar[int]
    NO_PATCH_FIELD_NUMBER: _ClassVar[int]
    path: str
    kind: ChangeKind
    from_mode: FileMode
    to_mode: FileMode
    from_size: int
    to_size: int
    patch: str
    no_patch: str
    def __init__(self, path: _Optional[str] = ..., kind: _Optional[_Union[ChangeKind, str]] = ..., from_mode: _Optional[_Union[FileMode, str]] = ..., to_mode: _Optional[_Union[FileMode, str]] = ..., from_size: _Optional[int] = ..., to_size: _Optional[int] = ..., patch: _Optional[str] = ..., no_patch: _Optional[str] = ...) -> None: ...

class CreateBranchRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_binding", "name")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_BINDING_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_binding: str
    name: str
    def __init__(self, scenario_id: _Optional[str] = ..., expected_binding: _Optional[str] = ..., name: _Optional[str] = ...) -> None: ...

class CreateBranchResponse(_message.Message):
    __slots__ = ("binding",)
    BINDING_FIELD_NUMBER: _ClassVar[int]
    binding: Binding
    def __init__(self, binding: _Optional[_Union[Binding, _Mapping]] = ...) -> None: ...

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

class SwitchBranchResponse(_message.Message):
    __slots__ = ("revision", "binding")
    REVISION_FIELD_NUMBER: _ClassVar[int]
    BINDING_FIELD_NUMBER: _ClassVar[int]
    revision: str
    binding: Binding
    def __init__(self, revision: _Optional[str] = ..., binding: _Optional[_Union[Binding, _Mapping]] = ...) -> None: ...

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
    __slots__ = ("preparation_id", "branch", "changes")
    PREPARATION_ID_FIELD_NUMBER: _ClassVar[int]
    BRANCH_FIELD_NUMBER: _ClassVar[int]
    CHANGES_FIELD_NUMBER: _ClassVar[int]
    preparation_id: str
    branch: str
    changes: _containers.RepeatedCompositeFieldContainer[Change]
    def __init__(self, preparation_id: _Optional[str] = ..., branch: _Optional[str] = ..., changes: _Optional[_Iterable[_Union[Change, _Mapping]]] = ...) -> None: ...

class CommitRequest(_message.Message):
    __slots__ = ("scenario_id", "preparation_id", "message")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    PREPARATION_ID_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    preparation_id: str
    message: str
    def __init__(self, scenario_id: _Optional[str] = ..., preparation_id: _Optional[str] = ..., message: _Optional[str] = ...) -> None: ...

class CommitResponse(_message.Message):
    __slots__ = ("commit",)
    COMMIT_FIELD_NUMBER: _ClassVar[int]
    commit: Commit
    def __init__(self, commit: _Optional[_Union[Commit, _Mapping]] = ...) -> None: ...

class InspectRemoteRepositoryRequest(_message.Message):
    __slots__ = ("owner", "name")
    OWNER_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    owner: str
    name: str
    def __init__(self, owner: _Optional[str] = ..., name: _Optional[str] = ...) -> None: ...

class InspectRemoteRepositoryResponse(_message.Message):
    __slots__ = ("owner", "name", "default_branch", "branches")
    OWNER_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    DEFAULT_BRANCH_FIELD_NUMBER: _ClassVar[int]
    BRANCHES_FIELD_NUMBER: _ClassVar[int]
    owner: str
    name: str
    default_branch: str
    branches: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, owner: _Optional[str] = ..., name: _Optional[str] = ..., default_branch: _Optional[str] = ..., branches: _Optional[_Iterable[str]] = ...) -> None: ...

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
    __slots__ = ("owner", "name", "branch", "scenario_path", "scenario_id", "replacement")
    OWNER_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    BRANCH_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_PATH_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    REPLACEMENT_FIELD_NUMBER: _ClassVar[int]
    owner: str
    name: str
    branch: str
    scenario_path: str
    scenario_id: str
    replacement: ImportReplacement
    def __init__(self, owner: _Optional[str] = ..., name: _Optional[str] = ..., branch: _Optional[str] = ..., scenario_path: _Optional[str] = ..., scenario_id: _Optional[str] = ..., replacement: _Optional[_Union[ImportReplacement, _Mapping]] = ...) -> None: ...

class ImportReplacement(_message.Message):
    __slots__ = ("expected_revision", "removal_token")
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    REMOVAL_TOKEN_FIELD_NUMBER: _ClassVar[int]
    expected_revision: str
    removal_token: str
    def __init__(self, expected_revision: _Optional[str] = ..., removal_token: _Optional[str] = ...) -> None: ...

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

class FetchRemoteRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class FetchRemoteResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class PushRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_binding", "expected_head")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_BINDING_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_HEAD_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_binding: str
    expected_head: str
    def __init__(self, scenario_id: _Optional[str] = ..., expected_binding: _Optional[str] = ..., expected_head: _Optional[str] = ...) -> None: ...

class PushResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class UpdateBranchRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_revision", "expected_binding", "source_branch")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_BINDING_FIELD_NUMBER: _ClassVar[int]
    SOURCE_BRANCH_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_revision: str
    expected_binding: str
    source_branch: str
    def __init__(self, scenario_id: _Optional[str] = ..., expected_revision: _Optional[str] = ..., expected_binding: _Optional[str] = ..., source_branch: _Optional[str] = ...) -> None: ...

class UpdateBranchResponse(_message.Message):
    __slots__ = ("revision", "sources_replaced")
    REVISION_FIELD_NUMBER: _ClassVar[int]
    SOURCES_REPLACED_FIELD_NUMBER: _ClassVar[int]
    revision: str
    sources_replaced: bool
    def __init__(self, revision: _Optional[str] = ..., sources_replaced: _Optional[bool] = ...) -> None: ...

class VersionControlError(_message.Message):
    __slots__ = ("reason",)
    REASON_FIELD_NUMBER: _ClassVar[int]
    reason: VersionControlReason
    def __init__(self, reason: _Optional[_Union[VersionControlReason, str]] = ...) -> None: ...

class PreviewGitHubPullRequestRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class GitHubPullRequest(_message.Message):
    __slots__ = ("number", "title", "url")
    NUMBER_FIELD_NUMBER: _ClassVar[int]
    TITLE_FIELD_NUMBER: _ClassVar[int]
    URL_FIELD_NUMBER: _ClassVar[int]
    number: int
    title: str
    url: str
    def __init__(self, number: _Optional[int] = ..., title: _Optional[str] = ..., url: _Optional[str] = ...) -> None: ...

class GitHubPullRequestPreview(_message.Message):
    __slots__ = ("account", "binding", "head_sha", "open", "blocked", "commits", "files", "suggested_title", "suggested_body")
    ACCOUNT_FIELD_NUMBER: _ClassVar[int]
    BINDING_FIELD_NUMBER: _ClassVar[int]
    HEAD_SHA_FIELD_NUMBER: _ClassVar[int]
    OPEN_FIELD_NUMBER: _ClassVar[int]
    BLOCKED_FIELD_NUMBER: _ClassVar[int]
    COMMITS_FIELD_NUMBER: _ClassVar[int]
    FILES_FIELD_NUMBER: _ClassVar[int]
    SUGGESTED_TITLE_FIELD_NUMBER: _ClassVar[int]
    SUGGESTED_BODY_FIELD_NUMBER: _ClassVar[int]
    account: str
    binding: Binding
    head_sha: str
    open: GitHubPullRequest
    blocked: str
    commits: int
    files: int
    suggested_title: str
    suggested_body: str
    def __init__(self, account: _Optional[str] = ..., binding: _Optional[_Union[Binding, _Mapping]] = ..., head_sha: _Optional[str] = ..., open: _Optional[_Union[GitHubPullRequest, _Mapping]] = ..., blocked: _Optional[str] = ..., commits: _Optional[int] = ..., files: _Optional[int] = ..., suggested_title: _Optional[str] = ..., suggested_body: _Optional[str] = ...) -> None: ...

class CreateGitHubPullRequestRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_binding", "head_sha", "title", "body")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_BINDING_FIELD_NUMBER: _ClassVar[int]
    HEAD_SHA_FIELD_NUMBER: _ClassVar[int]
    TITLE_FIELD_NUMBER: _ClassVar[int]
    BODY_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_binding: str
    head_sha: str
    title: str
    body: str
    def __init__(self, scenario_id: _Optional[str] = ..., expected_binding: _Optional[str] = ..., head_sha: _Optional[str] = ..., title: _Optional[str] = ..., body: _Optional[str] = ...) -> None: ...

class GitHubPullRequestResult(_message.Message):
    __slots__ = ("pull_request", "reused")
    PULL_REQUEST_FIELD_NUMBER: _ClassVar[int]
    REUSED_FIELD_NUMBER: _ClassVar[int]
    pull_request: GitHubPullRequest
    reused: bool
    def __init__(self, pull_request: _Optional[_Union[GitHubPullRequest, _Mapping]] = ..., reused: _Optional[bool] = ...) -> None: ...

class InspectRemovalRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class RemovalBranch(_message.Message):
    __slots__ = ("name", "unpublished")
    NAME_FIELD_NUMBER: _ClassVar[int]
    UNPUBLISHED_FIELD_NUMBER: _ClassVar[int]
    name: str
    unpublished: int
    def __init__(self, name: _Optional[str] = ..., unpublished: _Optional[int] = ...) -> None: ...

class RemovalReport(_message.Message):
    __slots__ = ("revision", "linked", "uncommitted", "branches", "storage_damaged", "remote_pending", "token")
    REVISION_FIELD_NUMBER: _ClassVar[int]
    LINKED_FIELD_NUMBER: _ClassVar[int]
    UNCOMMITTED_FIELD_NUMBER: _ClassVar[int]
    BRANCHES_FIELD_NUMBER: _ClassVar[int]
    STORAGE_DAMAGED_FIELD_NUMBER: _ClassVar[int]
    REMOTE_PENDING_FIELD_NUMBER: _ClassVar[int]
    TOKEN_FIELD_NUMBER: _ClassVar[int]
    revision: str
    linked: bool
    uncommitted: _containers.RepeatedCompositeFieldContainer[Change]
    branches: _containers.RepeatedCompositeFieldContainer[RemovalBranch]
    storage_damaged: bool
    remote_pending: bool
    token: str
    def __init__(self, revision: _Optional[str] = ..., linked: _Optional[bool] = ..., uncommitted: _Optional[_Iterable[_Union[Change, _Mapping]]] = ..., branches: _Optional[_Iterable[_Union[RemovalBranch, _Mapping]]] = ..., storage_damaged: _Optional[bool] = ..., remote_pending: _Optional[bool] = ..., token: _Optional[str] = ...) -> None: ...

class UnlinkScenarioRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_revision")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_revision: str
    def __init__(self, scenario_id: _Optional[str] = ..., expected_revision: _Optional[str] = ...) -> None: ...

class UnlinkScenarioResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...
