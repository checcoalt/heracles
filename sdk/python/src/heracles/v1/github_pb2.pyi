import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class GitHubIntegrationState(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    GIT_HUB_INTEGRATION_STATE_UNSPECIFIED: _ClassVar[GitHubIntegrationState]
    GIT_HUB_INTEGRATION_STATE_DISABLED: _ClassVar[GitHubIntegrationState]
    GIT_HUB_INTEGRATION_STATE_UNAVAILABLE: _ClassVar[GitHubIntegrationState]
    GIT_HUB_INTEGRATION_STATE_READY: _ClassVar[GitHubIntegrationState]

class GitHubAuthStatus(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    GIT_HUB_AUTH_STATUS_UNSPECIFIED: _ClassVar[GitHubAuthStatus]
    GIT_HUB_AUTH_STATUS_UNAUTHENTICATED: _ClassVar[GitHubAuthStatus]
    GIT_HUB_AUTH_STATUS_AUTHORIZING: _ClassVar[GitHubAuthStatus]
    GIT_HUB_AUTH_STATUS_AUTHORIZED: _ClassVar[GitHubAuthStatus]
    GIT_HUB_AUTH_STATUS_REAUTHORIZATION_REQUIRED: _ClassVar[GitHubAuthStatus]

class GitHubAttemptStatus(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    GIT_HUB_ATTEMPT_STATUS_UNSPECIFIED: _ClassVar[GitHubAttemptStatus]
    GIT_HUB_ATTEMPT_STATUS_REQUESTING_CODE: _ClassVar[GitHubAttemptStatus]
    GIT_HUB_ATTEMPT_STATUS_AWAITING_USER: _ClassVar[GitHubAttemptStatus]
    GIT_HUB_ATTEMPT_STATUS_VERIFYING: _ClassVar[GitHubAttemptStatus]
    GIT_HUB_ATTEMPT_STATUS_AUTHORIZED: _ClassVar[GitHubAttemptStatus]
    GIT_HUB_ATTEMPT_STATUS_DENIED: _ClassVar[GitHubAttemptStatus]
    GIT_HUB_ATTEMPT_STATUS_EXPIRED: _ClassVar[GitHubAttemptStatus]
    GIT_HUB_ATTEMPT_STATUS_CANCELLED: _ClassVar[GitHubAttemptStatus]
    GIT_HUB_ATTEMPT_STATUS_FAILED: _ClassVar[GitHubAttemptStatus]

class GitHubErrorReason(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    GIT_HUB_ERROR_REASON_UNSPECIFIED: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_INTEGRATION_DISABLED: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_INSECURE_CONFIGURATION: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_SESSION_REQUIRED: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_SESSION_ROTATED: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_CSRF_INVALID: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_SESSION_LIMIT: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_ATTEMPT_NOT_FOUND: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_ALREADY_AUTHORIZED: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_NOT_AUTHORIZED: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_REAUTHORIZATION_REQUIRED: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_CANCELLED: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_EXPIRED: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_DENIED: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_PROVIDER_CONFIGURATION: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_PROVIDER_REJECTED: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_PROVIDER_UNAVAILABLE: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_RATE_LIMITED: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_INVALID_PROVIDER_RESPONSE: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_FORBIDDEN: _ClassVar[GitHubErrorReason]
    GIT_HUB_ERROR_REASON_IDENTITY_MISMATCH: _ClassVar[GitHubErrorReason]
GIT_HUB_INTEGRATION_STATE_UNSPECIFIED: GitHubIntegrationState
GIT_HUB_INTEGRATION_STATE_DISABLED: GitHubIntegrationState
GIT_HUB_INTEGRATION_STATE_UNAVAILABLE: GitHubIntegrationState
GIT_HUB_INTEGRATION_STATE_READY: GitHubIntegrationState
GIT_HUB_AUTH_STATUS_UNSPECIFIED: GitHubAuthStatus
GIT_HUB_AUTH_STATUS_UNAUTHENTICATED: GitHubAuthStatus
GIT_HUB_AUTH_STATUS_AUTHORIZING: GitHubAuthStatus
GIT_HUB_AUTH_STATUS_AUTHORIZED: GitHubAuthStatus
GIT_HUB_AUTH_STATUS_REAUTHORIZATION_REQUIRED: GitHubAuthStatus
GIT_HUB_ATTEMPT_STATUS_UNSPECIFIED: GitHubAttemptStatus
GIT_HUB_ATTEMPT_STATUS_REQUESTING_CODE: GitHubAttemptStatus
GIT_HUB_ATTEMPT_STATUS_AWAITING_USER: GitHubAttemptStatus
GIT_HUB_ATTEMPT_STATUS_VERIFYING: GitHubAttemptStatus
GIT_HUB_ATTEMPT_STATUS_AUTHORIZED: GitHubAttemptStatus
GIT_HUB_ATTEMPT_STATUS_DENIED: GitHubAttemptStatus
GIT_HUB_ATTEMPT_STATUS_EXPIRED: GitHubAttemptStatus
GIT_HUB_ATTEMPT_STATUS_CANCELLED: GitHubAttemptStatus
GIT_HUB_ATTEMPT_STATUS_FAILED: GitHubAttemptStatus
GIT_HUB_ERROR_REASON_UNSPECIFIED: GitHubErrorReason
GIT_HUB_ERROR_REASON_INTEGRATION_DISABLED: GitHubErrorReason
GIT_HUB_ERROR_REASON_INSECURE_CONFIGURATION: GitHubErrorReason
GIT_HUB_ERROR_REASON_SESSION_REQUIRED: GitHubErrorReason
GIT_HUB_ERROR_REASON_SESSION_ROTATED: GitHubErrorReason
GIT_HUB_ERROR_REASON_CSRF_INVALID: GitHubErrorReason
GIT_HUB_ERROR_REASON_SESSION_LIMIT: GitHubErrorReason
GIT_HUB_ERROR_REASON_ATTEMPT_NOT_FOUND: GitHubErrorReason
GIT_HUB_ERROR_REASON_ALREADY_AUTHORIZED: GitHubErrorReason
GIT_HUB_ERROR_REASON_NOT_AUTHORIZED: GitHubErrorReason
GIT_HUB_ERROR_REASON_REAUTHORIZATION_REQUIRED: GitHubErrorReason
GIT_HUB_ERROR_REASON_CANCELLED: GitHubErrorReason
GIT_HUB_ERROR_REASON_EXPIRED: GitHubErrorReason
GIT_HUB_ERROR_REASON_DENIED: GitHubErrorReason
GIT_HUB_ERROR_REASON_PROVIDER_CONFIGURATION: GitHubErrorReason
GIT_HUB_ERROR_REASON_PROVIDER_REJECTED: GitHubErrorReason
GIT_HUB_ERROR_REASON_PROVIDER_UNAVAILABLE: GitHubErrorReason
GIT_HUB_ERROR_REASON_RATE_LIMITED: GitHubErrorReason
GIT_HUB_ERROR_REASON_INVALID_PROVIDER_RESPONSE: GitHubErrorReason
GIT_HUB_ERROR_REASON_FORBIDDEN: GitHubErrorReason
GIT_HUB_ERROR_REASON_IDENTITY_MISMATCH: GitHubErrorReason

class GitHubError(_message.Message):
    __slots__ = ("reason", "retry_after_seconds")
    REASON_FIELD_NUMBER: _ClassVar[int]
    RETRY_AFTER_SECONDS_FIELD_NUMBER: _ClassVar[int]
    reason: GitHubErrorReason
    retry_after_seconds: int
    def __init__(self, reason: _Optional[_Union[GitHubErrorReason, str]] = ..., retry_after_seconds: _Optional[int] = ...) -> None: ...

class GitHubIntegration(_message.Message):
    __slots__ = ("state", "problems", "authorizations_url", "installation_url")
    STATE_FIELD_NUMBER: _ClassVar[int]
    PROBLEMS_FIELD_NUMBER: _ClassVar[int]
    AUTHORIZATIONS_URL_FIELD_NUMBER: _ClassVar[int]
    INSTALLATION_URL_FIELD_NUMBER: _ClassVar[int]
    state: GitHubIntegrationState
    problems: _containers.RepeatedScalarFieldContainer[str]
    authorizations_url: str
    installation_url: str
    def __init__(self, state: _Optional[_Union[GitHubIntegrationState, str]] = ..., problems: _Optional[_Iterable[str]] = ..., authorizations_url: _Optional[str] = ..., installation_url: _Optional[str] = ...) -> None: ...

class GitHubAccount(_message.Message):
    __slots__ = ("id", "login", "name", "profile_url", "verified_at")
    ID_FIELD_NUMBER: _ClassVar[int]
    LOGIN_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    PROFILE_URL_FIELD_NUMBER: _ClassVar[int]
    VERIFIED_AT_FIELD_NUMBER: _ClassVar[int]
    id: int
    login: str
    name: str
    profile_url: str
    verified_at: _timestamp_pb2.Timestamp
    def __init__(self, id: _Optional[int] = ..., login: _Optional[str] = ..., name: _Optional[str] = ..., profile_url: _Optional[str] = ..., verified_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class GitHubAuthorizationAttempt(_message.Message):
    __slots__ = ("attempt_id", "status", "user_code", "verification_uri", "expires_at", "failure", "retrying", "retry_after_seconds")
    ATTEMPT_ID_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    USER_CODE_FIELD_NUMBER: _ClassVar[int]
    VERIFICATION_URI_FIELD_NUMBER: _ClassVar[int]
    EXPIRES_AT_FIELD_NUMBER: _ClassVar[int]
    FAILURE_FIELD_NUMBER: _ClassVar[int]
    RETRYING_FIELD_NUMBER: _ClassVar[int]
    RETRY_AFTER_SECONDS_FIELD_NUMBER: _ClassVar[int]
    attempt_id: str
    status: GitHubAttemptStatus
    user_code: str
    verification_uri: str
    expires_at: _timestamp_pb2.Timestamp
    failure: GitHubErrorReason
    retrying: bool
    retry_after_seconds: int
    def __init__(self, attempt_id: _Optional[str] = ..., status: _Optional[_Union[GitHubAttemptStatus, str]] = ..., user_code: _Optional[str] = ..., verification_uri: _Optional[str] = ..., expires_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., failure: _Optional[_Union[GitHubErrorReason, str]] = ..., retrying: _Optional[bool] = ..., retry_after_seconds: _Optional[int] = ...) -> None: ...

class GitHubSession(_message.Message):
    __slots__ = ("epoch", "state_version", "integration", "status", "account", "attempt", "authorized_at", "reauthorization_reason", "session_expires_at", "session_poll_interval_ms", "attempt_poll_interval_ms")
    EPOCH_FIELD_NUMBER: _ClassVar[int]
    STATE_VERSION_FIELD_NUMBER: _ClassVar[int]
    INTEGRATION_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    ACCOUNT_FIELD_NUMBER: _ClassVar[int]
    ATTEMPT_FIELD_NUMBER: _ClassVar[int]
    AUTHORIZED_AT_FIELD_NUMBER: _ClassVar[int]
    REAUTHORIZATION_REASON_FIELD_NUMBER: _ClassVar[int]
    SESSION_EXPIRES_AT_FIELD_NUMBER: _ClassVar[int]
    SESSION_POLL_INTERVAL_MS_FIELD_NUMBER: _ClassVar[int]
    ATTEMPT_POLL_INTERVAL_MS_FIELD_NUMBER: _ClassVar[int]
    epoch: str
    state_version: int
    integration: GitHubIntegration
    status: GitHubAuthStatus
    account: GitHubAccount
    attempt: GitHubAuthorizationAttempt
    authorized_at: _timestamp_pb2.Timestamp
    reauthorization_reason: GitHubErrorReason
    session_expires_at: _timestamp_pb2.Timestamp
    session_poll_interval_ms: int
    attempt_poll_interval_ms: int
    def __init__(self, epoch: _Optional[str] = ..., state_version: _Optional[int] = ..., integration: _Optional[_Union[GitHubIntegration, _Mapping]] = ..., status: _Optional[_Union[GitHubAuthStatus, str]] = ..., account: _Optional[_Union[GitHubAccount, _Mapping]] = ..., attempt: _Optional[_Union[GitHubAuthorizationAttempt, _Mapping]] = ..., authorized_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., reauthorization_reason: _Optional[_Union[GitHubErrorReason, str]] = ..., session_expires_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., session_poll_interval_ms: _Optional[int] = ..., attempt_poll_interval_ms: _Optional[int] = ...) -> None: ...

class GetSessionRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class GetSessionResponse(_message.Message):
    __slots__ = ("session", "csrf_token", "previous_session_ended")
    SESSION_FIELD_NUMBER: _ClassVar[int]
    CSRF_TOKEN_FIELD_NUMBER: _ClassVar[int]
    PREVIOUS_SESSION_ENDED_FIELD_NUMBER: _ClassVar[int]
    session: GitHubSession
    csrf_token: str
    previous_session_ended: bool
    def __init__(self, session: _Optional[_Union[GitHubSession, _Mapping]] = ..., csrf_token: _Optional[str] = ..., previous_session_ended: _Optional[bool] = ...) -> None: ...

class StartAuthorizationRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class StartAuthorizationResponse(_message.Message):
    __slots__ = ("session", "attempt", "csrf_token")
    SESSION_FIELD_NUMBER: _ClassVar[int]
    ATTEMPT_FIELD_NUMBER: _ClassVar[int]
    CSRF_TOKEN_FIELD_NUMBER: _ClassVar[int]
    session: GitHubSession
    attempt: GitHubAuthorizationAttempt
    csrf_token: str
    def __init__(self, session: _Optional[_Union[GitHubSession, _Mapping]] = ..., attempt: _Optional[_Union[GitHubAuthorizationAttempt, _Mapping]] = ..., csrf_token: _Optional[str] = ...) -> None: ...

class GetAuthorizationRequest(_message.Message):
    __slots__ = ("attempt_id",)
    ATTEMPT_ID_FIELD_NUMBER: _ClassVar[int]
    attempt_id: str
    def __init__(self, attempt_id: _Optional[str] = ...) -> None: ...

class GetAuthorizationResponse(_message.Message):
    __slots__ = ("session", "attempt")
    SESSION_FIELD_NUMBER: _ClassVar[int]
    ATTEMPT_FIELD_NUMBER: _ClassVar[int]
    session: GitHubSession
    attempt: GitHubAuthorizationAttempt
    def __init__(self, session: _Optional[_Union[GitHubSession, _Mapping]] = ..., attempt: _Optional[_Union[GitHubAuthorizationAttempt, _Mapping]] = ...) -> None: ...

class CancelAuthorizationRequest(_message.Message):
    __slots__ = ("attempt_id",)
    ATTEMPT_ID_FIELD_NUMBER: _ClassVar[int]
    attempt_id: str
    def __init__(self, attempt_id: _Optional[str] = ...) -> None: ...

class CancelAuthorizationResponse(_message.Message):
    __slots__ = ("session",)
    SESSION_FIELD_NUMBER: _ClassVar[int]
    session: GitHubSession
    def __init__(self, session: _Optional[_Union[GitHubSession, _Mapping]] = ...) -> None: ...

class LogoutRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class LogoutResponse(_message.Message):
    __slots__ = ("session",)
    SESSION_FIELD_NUMBER: _ClassVar[int]
    session: GitHubSession
    def __init__(self, session: _Optional[_Union[GitHubSession, _Mapping]] = ...) -> None: ...

class VerifyAccountRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class VerifyAccountResponse(_message.Message):
    __slots__ = ("session",)
    SESSION_FIELD_NUMBER: _ClassVar[int]
    session: GitHubSession
    def __init__(self, session: _Optional[_Union[GitHubSession, _Mapping]] = ...) -> None: ...
