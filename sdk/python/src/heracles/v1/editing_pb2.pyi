import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class EditingBufferState(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    EDITING_BUFFER_STATE_UNSPECIFIED: _ClassVar[EditingBufferState]
    EDITING_BUFFER_STATE_DIRTY: _ClassVar[EditingBufferState]
    EDITING_BUFFER_STATE_SAVING: _ClassVar[EditingBufferState]
    EDITING_BUFFER_STATE_ERROR: _ClassVar[EditingBufferState]

class EditingCanvasState(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    EDITING_CANVAS_STATE_UNSPECIFIED: _ClassVar[EditingCanvasState]
    EDITING_CANVAS_STATE_SAVED: _ClassVar[EditingCanvasState]
    EDITING_CANVAS_STATE_UNSAVED: _ClassVar[EditingCanvasState]
    EDITING_CANVAS_STATE_SAVING: _ClassVar[EditingCanvasState]
    EDITING_CANVAS_STATE_ERROR: _ClassVar[EditingCanvasState]

class EditingReason(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    EDITING_REASON_UNSPECIFIED: _ClassVar[EditingReason]
    EDITING_REASON_SESSION_UNKNOWN: _ClassVar[EditingReason]
    EDITING_REASON_SESSION_RELEASED: _ClassVar[EditingReason]
    EDITING_REASON_SESSION_LIVE: _ClassVar[EditingReason]
    EDITING_REASON_SESSION_STALE: _ClassVar[EditingReason]
    EDITING_REASON_INVALID: _ClassVar[EditingReason]
EDITING_BUFFER_STATE_UNSPECIFIED: EditingBufferState
EDITING_BUFFER_STATE_DIRTY: EditingBufferState
EDITING_BUFFER_STATE_SAVING: EditingBufferState
EDITING_BUFFER_STATE_ERROR: EditingBufferState
EDITING_CANVAS_STATE_UNSPECIFIED: EditingCanvasState
EDITING_CANVAS_STATE_SAVED: EditingCanvasState
EDITING_CANVAS_STATE_UNSAVED: EditingCanvasState
EDITING_CANVAS_STATE_SAVING: EditingCanvasState
EDITING_CANVAS_STATE_ERROR: EditingCanvasState
EDITING_REASON_UNSPECIFIED: EditingReason
EDITING_REASON_SESSION_UNKNOWN: EditingReason
EDITING_REASON_SESSION_RELEASED: EditingReason
EDITING_REASON_SESSION_LIVE: EditingReason
EDITING_REASON_SESSION_STALE: EditingReason
EDITING_REASON_INVALID: EditingReason

class EditingBuffer(_message.Message):
    __slots__ = ("path", "state")
    PATH_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    path: str
    state: EditingBufferState
    def __init__(self, path: _Optional[str] = ..., state: _Optional[_Union[EditingBufferState, str]] = ...) -> None: ...

class EditingWork(_message.Message):
    __slots__ = ("buffers", "canvas")
    BUFFERS_FIELD_NUMBER: _ClassVar[int]
    CANVAS_FIELD_NUMBER: _ClassVar[int]
    buffers: _containers.RepeatedCompositeFieldContainer[EditingBuffer]
    canvas: EditingCanvasState
    def __init__(self, buffers: _Optional[_Iterable[_Union[EditingBuffer, _Mapping]]] = ..., canvas: _Optional[_Union[EditingCanvasState, str]] = ...) -> None: ...

class EditingSession(_message.Message):
    __slots__ = ("session_id", "client_id", "opened_at", "reachable", "last_seen", "work", "generation", "requester")
    SESSION_ID_FIELD_NUMBER: _ClassVar[int]
    CLIENT_ID_FIELD_NUMBER: _ClassVar[int]
    OPENED_AT_FIELD_NUMBER: _ClassVar[int]
    REACHABLE_FIELD_NUMBER: _ClassVar[int]
    LAST_SEEN_FIELD_NUMBER: _ClassVar[int]
    WORK_FIELD_NUMBER: _ClassVar[int]
    GENERATION_FIELD_NUMBER: _ClassVar[int]
    REQUESTER_FIELD_NUMBER: _ClassVar[int]
    session_id: str
    client_id: str
    opened_at: _timestamp_pb2.Timestamp
    reachable: bool
    last_seen: _timestamp_pb2.Timestamp
    work: EditingWork
    generation: int
    requester: bool
    def __init__(self, session_id: _Optional[str] = ..., client_id: _Optional[str] = ..., opened_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., reachable: _Optional[bool] = ..., last_seen: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., work: _Optional[_Union[EditingWork, _Mapping]] = ..., generation: _Optional[int] = ..., requester: _Optional[bool] = ...) -> None: ...

class OpenEditingSessionRequest(_message.Message):
    __slots__ = ("scenario_id", "session_id", "client_id", "work")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    SESSION_ID_FIELD_NUMBER: _ClassVar[int]
    CLIENT_ID_FIELD_NUMBER: _ClassVar[int]
    WORK_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    session_id: str
    client_id: str
    work: EditingWork
    def __init__(self, scenario_id: _Optional[str] = ..., session_id: _Optional[str] = ..., client_id: _Optional[str] = ..., work: _Optional[_Union[EditingWork, _Mapping]] = ...) -> None: ...

class EditingSessionResponse(_message.Message):
    __slots__ = ("generation",)
    GENERATION_FIELD_NUMBER: _ClassVar[int]
    generation: int
    def __init__(self, generation: _Optional[int] = ...) -> None: ...

class UpdateEditingSessionRequest(_message.Message):
    __slots__ = ("scenario_id", "session_id", "sequence", "work")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    SESSION_ID_FIELD_NUMBER: _ClassVar[int]
    SEQUENCE_FIELD_NUMBER: _ClassVar[int]
    WORK_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    session_id: str
    sequence: int
    work: EditingWork
    def __init__(self, scenario_id: _Optional[str] = ..., session_id: _Optional[str] = ..., sequence: _Optional[int] = ..., work: _Optional[_Union[EditingWork, _Mapping]] = ...) -> None: ...

class TouchEditingSessionRequest(_message.Message):
    __slots__ = ("scenario_id", "session_id")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    SESSION_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    session_id: str
    def __init__(self, scenario_id: _Optional[str] = ..., session_id: _Optional[str] = ...) -> None: ...

class TouchEditingSessionResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class CloseEditingSessionRequest(_message.Message):
    __slots__ = ("scenario_id", "session_id")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    SESSION_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    session_id: str
    def __init__(self, scenario_id: _Optional[str] = ..., session_id: _Optional[str] = ...) -> None: ...

class CloseEditingSessionResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ReleaseEditingSessionRequest(_message.Message):
    __slots__ = ("scenario_id", "session_id", "generation")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    SESSION_ID_FIELD_NUMBER: _ClassVar[int]
    GENERATION_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    session_id: str
    generation: int
    def __init__(self, scenario_id: _Optional[str] = ..., session_id: _Optional[str] = ..., generation: _Optional[int] = ...) -> None: ...

class ReleaseEditingSessionResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class EditingError(_message.Message):
    __slots__ = ("reason",)
    REASON_FIELD_NUMBER: _ClassVar[int]
    reason: EditingReason
    def __init__(self, reason: _Optional[_Union[EditingReason, str]] = ...) -> None: ...
