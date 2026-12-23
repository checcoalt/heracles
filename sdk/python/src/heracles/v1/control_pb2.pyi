import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from heracles.v1 import topology_pb2 as _topology_pb2
from heracles.v1 import vcs_pb2 as _vcs_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class ProblemTargetKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PROBLEM_TARGET_KIND_UNSPECIFIED: _ClassVar[ProblemTargetKind]
    PROBLEM_TARGET_KIND_NODE: _ClassVar[ProblemTargetKind]
    PROBLEM_TARGET_KIND_BUS: _ClassVar[ProblemTargetKind]
    PROBLEM_TARGET_KIND_IMAGE: _ClassVar[ProblemTargetKind]
    PROBLEM_TARGET_KIND_SCENARIO: _ClassVar[ProblemTargetKind]

class EventKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    EVENT_KIND_UNSPECIFIED: _ClassVar[EventKind]
    EVENT_KIND_INFO: _ClassVar[EventKind]
    EVENT_KIND_WARNING: _ClassVar[EventKind]
    EVENT_KIND_ERROR: _ClassVar[EventKind]

class EventLevel(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    EVENT_LEVEL_UNSPECIFIED: _ClassVar[EventLevel]
    EVENT_LEVEL_TRACE: _ClassVar[EventLevel]
    EVENT_LEVEL_DEBUG: _ClassVar[EventLevel]
    EVENT_LEVEL_INFO: _ClassVar[EventLevel]
    EVENT_LEVEL_WARN: _ClassVar[EventLevel]
    EVENT_LEVEL_ERROR: _ClassVar[EventLevel]

class Dependency(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    DEPENDENCY_UNSPECIFIED: _ClassVar[Dependency]
    DEPENDENCY_DOCKER: _ClassVar[Dependency]

class DockerResourceKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    DOCKER_RESOURCE_KIND_UNSPECIFIED: _ClassVar[DockerResourceKind]
    DOCKER_RESOURCE_KIND_CONTAINERS: _ClassVar[DockerResourceKind]
    DOCKER_RESOURCE_KIND_IMAGES: _ClassVar[DockerResourceKind]
    DOCKER_RESOURCE_KIND_BUILD_CACHE: _ClassVar[DockerResourceKind]
    DOCKER_RESOURCE_KIND_VOLUMES: _ClassVar[DockerResourceKind]
    DOCKER_RESOURCE_KIND_NETWORKS: _ClassVar[DockerResourceKind]
PROBLEM_TARGET_KIND_UNSPECIFIED: ProblemTargetKind
PROBLEM_TARGET_KIND_NODE: ProblemTargetKind
PROBLEM_TARGET_KIND_BUS: ProblemTargetKind
PROBLEM_TARGET_KIND_IMAGE: ProblemTargetKind
PROBLEM_TARGET_KIND_SCENARIO: ProblemTargetKind
EVENT_KIND_UNSPECIFIED: EventKind
EVENT_KIND_INFO: EventKind
EVENT_KIND_WARNING: EventKind
EVENT_KIND_ERROR: EventKind
EVENT_LEVEL_UNSPECIFIED: EventLevel
EVENT_LEVEL_TRACE: EventLevel
EVENT_LEVEL_DEBUG: EventLevel
EVENT_LEVEL_INFO: EventLevel
EVENT_LEVEL_WARN: EventLevel
EVENT_LEVEL_ERROR: EventLevel
DEPENDENCY_UNSPECIFIED: Dependency
DEPENDENCY_DOCKER: Dependency
DOCKER_RESOURCE_KIND_UNSPECIFIED: DockerResourceKind
DOCKER_RESOURCE_KIND_CONTAINERS: DockerResourceKind
DOCKER_RESOURCE_KIND_IMAGES: DockerResourceKind
DOCKER_RESOURCE_KIND_BUILD_CACHE: DockerResourceKind
DOCKER_RESOURCE_KIND_VOLUMES: DockerResourceKind
DOCKER_RESOURCE_KIND_NETWORKS: DockerResourceKind

class ListRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class BuildRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_revision")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_revision: str
    def __init__(self, scenario_id: _Optional[str] = ..., expected_revision: _Optional[str] = ...) -> None: ...

class DeployRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_revision", "record")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    RECORD_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_revision: str
    record: bool
    def __init__(self, scenario_id: _Optional[str] = ..., expected_revision: _Optional[str] = ..., record: _Optional[bool] = ...) -> None: ...

class CheckScenarioRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class CheckScenarioResponse(_message.Message):
    __slots__ = ("problems",)
    PROBLEMS_FIELD_NUMBER: _ClassVar[int]
    problems: _containers.RepeatedCompositeFieldContainer[ScenarioProblem]
    def __init__(self, problems: _Optional[_Iterable[_Union[ScenarioProblem, _Mapping]]] = ...) -> None: ...

class ScenarioProblem(_message.Message):
    __slots__ = ("code", "target", "section", "message", "remedy")
    CODE_FIELD_NUMBER: _ClassVar[int]
    TARGET_FIELD_NUMBER: _ClassVar[int]
    SECTION_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    REMEDY_FIELD_NUMBER: _ClassVar[int]
    code: str
    target: ProblemTarget
    section: str
    message: str
    remedy: str
    def __init__(self, code: _Optional[str] = ..., target: _Optional[_Union[ProblemTarget, _Mapping]] = ..., section: _Optional[str] = ..., message: _Optional[str] = ..., remedy: _Optional[str] = ...) -> None: ...

class ProblemTarget(_message.Message):
    __slots__ = ("kind", "name", "field")
    KIND_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    FIELD_FIELD_NUMBER: _ClassVar[int]
    kind: ProblemTargetKind
    name: str
    field: str
    def __init__(self, kind: _Optional[_Union[ProblemTargetKind, str]] = ..., name: _Optional[str] = ..., field: _Optional[str] = ...) -> None: ...

class DestroyRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class PauseRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class PauseResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ResumeRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class ResumeResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class StatusRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class EventsRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class RestartNodeRequest(_message.Message):
    __slots__ = ("scenario_id", "node")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    node: str
    def __init__(self, scenario_id: _Optional[str] = ..., node: _Optional[str] = ...) -> None: ...

class RestartNodeResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class StopNodeRequest(_message.Message):
    __slots__ = ("scenario_id", "node")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    node: str
    def __init__(self, scenario_id: _Optional[str] = ..., node: _Optional[str] = ...) -> None: ...

class StopNodeResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ConditionLinkRequest(_message.Message):
    __slots__ = ("scenario_id", "node", "iface", "outbound", "inbound")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    IFACE_FIELD_NUMBER: _ClassVar[int]
    OUTBOUND_FIELD_NUMBER: _ClassVar[int]
    INBOUND_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    node: str
    iface: str
    outbound: _topology_pb2.LinkConditioning
    inbound: _topology_pb2.LinkConditioning
    def __init__(self, scenario_id: _Optional[str] = ..., node: _Optional[str] = ..., iface: _Optional[str] = ..., outbound: _Optional[_Union[_topology_pb2.LinkConditioning, _Mapping]] = ..., inbound: _Optional[_Union[_topology_pb2.LinkConditioning, _Mapping]] = ...) -> None: ...

class ConditionLinkResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class RemoveNodeRequest(_message.Message):
    __slots__ = ("scenario_id", "node")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    node: str
    def __init__(self, scenario_id: _Optional[str] = ..., node: _Optional[str] = ...) -> None: ...

class RemoveNodeResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class SnapshotRequest(_message.Message):
    __slots__ = ("scenario_id", "node", "name")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    node: str
    name: str
    def __init__(self, scenario_id: _Optional[str] = ..., node: _Optional[str] = ..., name: _Optional[str] = ...) -> None: ...

class SnapshotResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class RestoreSnapshotRequest(_message.Message):
    __slots__ = ("scenario_id", "node", "name")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    node: str
    name: str
    def __init__(self, scenario_id: _Optional[str] = ..., node: _Optional[str] = ..., name: _Optional[str] = ...) -> None: ...

class RestoreSnapshotResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListSnapshotsRequest(_message.Message):
    __slots__ = ("scenario_id", "node")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    node: str
    def __init__(self, scenario_id: _Optional[str] = ..., node: _Optional[str] = ...) -> None: ...

class ListSnapshotsResponse(_message.Message):
    __slots__ = ("snapshots",)
    SNAPSHOTS_FIELD_NUMBER: _ClassVar[int]
    snapshots: _containers.RepeatedCompositeFieldContainer[SnapshotInfo]
    def __init__(self, snapshots: _Optional[_Iterable[_Union[SnapshotInfo, _Mapping]]] = ...) -> None: ...

class SnapshotInfo(_message.Message):
    __slots__ = ("name", "taken", "size_bytes")
    NAME_FIELD_NUMBER: _ClassVar[int]
    TAKEN_FIELD_NUMBER: _ClassVar[int]
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    name: str
    taken: _timestamp_pb2.Timestamp
    size_bytes: int
    def __init__(self, name: _Optional[str] = ..., taken: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., size_bytes: _Optional[int] = ...) -> None: ...

class MetricsRequest(_message.Message):
    __slots__ = ("scenario_id", "node")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    node: str
    def __init__(self, scenario_id: _Optional[str] = ..., node: _Optional[str] = ...) -> None: ...

class NodeMetrics(_message.Message):
    __slots__ = ("node", "cpu_percent", "mem_bytes", "mem_limit_bytes", "net_rx_bytes", "net_tx_bytes", "uptime_seconds")
    NODE_FIELD_NUMBER: _ClassVar[int]
    CPU_PERCENT_FIELD_NUMBER: _ClassVar[int]
    MEM_BYTES_FIELD_NUMBER: _ClassVar[int]
    MEM_LIMIT_BYTES_FIELD_NUMBER: _ClassVar[int]
    NET_RX_BYTES_FIELD_NUMBER: _ClassVar[int]
    NET_TX_BYTES_FIELD_NUMBER: _ClassVar[int]
    UPTIME_SECONDS_FIELD_NUMBER: _ClassVar[int]
    node: str
    cpu_percent: float
    mem_bytes: int
    mem_limit_bytes: int
    net_rx_bytes: int
    net_tx_bytes: int
    uptime_seconds: int
    def __init__(self, node: _Optional[str] = ..., cpu_percent: _Optional[float] = ..., mem_bytes: _Optional[int] = ..., mem_limit_bytes: _Optional[int] = ..., net_rx_bytes: _Optional[int] = ..., net_tx_bytes: _Optional[int] = ..., uptime_seconds: _Optional[int] = ...) -> None: ...

class LinkDiagnosticsRequest(_message.Message):
    __slots__ = ("scenario_id", "node", "iface")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    IFACE_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    node: str
    iface: str
    def __init__(self, scenario_id: _Optional[str] = ..., node: _Optional[str] = ..., iface: _Optional[str] = ...) -> None: ...

class LinkDiagnosticsResponse(_message.Message):
    __slots__ = ("tx_packets", "rx_packets", "tx_dropped", "rx_dropped")
    TX_PACKETS_FIELD_NUMBER: _ClassVar[int]
    RX_PACKETS_FIELD_NUMBER: _ClassVar[int]
    TX_DROPPED_FIELD_NUMBER: _ClassVar[int]
    RX_DROPPED_FIELD_NUMBER: _ClassVar[int]
    tx_packets: int
    rx_packets: int
    tx_dropped: int
    rx_dropped: int
    def __init__(self, tx_packets: _Optional[int] = ..., rx_packets: _Optional[int] = ..., tx_dropped: _Optional[int] = ..., rx_dropped: _Optional[int] = ...) -> None: ...

class SignalDiagnosticsRequest(_message.Message):
    __slots__ = ("scenario_id", "signal_id")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    SIGNAL_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    signal_id: str
    def __init__(self, scenario_id: _Optional[str] = ..., signal_id: _Optional[str] = ...) -> None: ...

class SignalDiagnosticsResponse(_message.Message):
    __slots__ = ("value", "seq")
    VALUE_FIELD_NUMBER: _ClassVar[int]
    SEQ_FIELD_NUMBER: _ClassVar[int]
    value: float
    seq: int
    def __init__(self, value: _Optional[float] = ..., seq: _Optional[int] = ...) -> None: ...

class LogsRequest(_message.Message):
    __slots__ = ("scenario_id", "node", "follow", "tail")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    FOLLOW_FIELD_NUMBER: _ClassVar[int]
    TAIL_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    node: str
    follow: bool
    tail: int
    def __init__(self, scenario_id: _Optional[str] = ..., node: _Optional[str] = ..., follow: _Optional[bool] = ..., tail: _Optional[int] = ...) -> None: ...

class HealthRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class HealthResponse(_message.Message):
    __slots__ = ("checks",)
    CHECKS_FIELD_NUMBER: _ClassVar[int]
    checks: _containers.RepeatedCompositeFieldContainer[Check]
    def __init__(self, checks: _Optional[_Iterable[_Union[Check, _Mapping]]] = ...) -> None: ...

class Check(_message.Message):
    __slots__ = ("id", "ok", "detail")
    ID_FIELD_NUMBER: _ClassVar[int]
    OK_FIELD_NUMBER: _ClassVar[int]
    DETAIL_FIELD_NUMBER: _ClassVar[int]
    id: str
    ok: bool
    detail: str
    def __init__(self, id: _Optional[str] = ..., ok: _Optional[bool] = ..., detail: _Optional[str] = ...) -> None: ...

class ListResponse(_message.Message):
    __slots__ = ("summaries",)
    SUMMARIES_FIELD_NUMBER: _ClassVar[int]
    summaries: _containers.RepeatedCompositeFieldContainer[Summary]
    def __init__(self, summaries: _Optional[_Iterable[_Union[Summary, _Mapping]]] = ...) -> None: ...

class Summary(_message.Message):
    __slots__ = ("id", "node_count", "link_count", "signal_count", "name", "description", "icon", "runtime_counts", "revision", "github_repository", "node_types", "phase", "updated_at", "failure", "load_error")
    ID_FIELD_NUMBER: _ClassVar[int]
    NODE_COUNT_FIELD_NUMBER: _ClassVar[int]
    LINK_COUNT_FIELD_NUMBER: _ClassVar[int]
    SIGNAL_COUNT_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    ICON_FIELD_NUMBER: _ClassVar[int]
    RUNTIME_COUNTS_FIELD_NUMBER: _ClassVar[int]
    REVISION_FIELD_NUMBER: _ClassVar[int]
    GITHUB_REPOSITORY_FIELD_NUMBER: _ClassVar[int]
    NODE_TYPES_FIELD_NUMBER: _ClassVar[int]
    PHASE_FIELD_NUMBER: _ClassVar[int]
    UPDATED_AT_FIELD_NUMBER: _ClassVar[int]
    FAILURE_FIELD_NUMBER: _ClassVar[int]
    LOAD_ERROR_FIELD_NUMBER: _ClassVar[int]
    id: str
    node_count: int
    link_count: int
    signal_count: int
    name: str
    description: str
    icon: str
    runtime_counts: _containers.RepeatedCompositeFieldContainer[RuntimeCount]
    revision: str
    github_repository: _vcs_pb2.RemoteRepository
    node_types: _containers.RepeatedCompositeFieldContainer[NodeTypeCount]
    phase: str
    updated_at: _timestamp_pb2.Timestamp
    failure: str
    load_error: str
    def __init__(self, id: _Optional[str] = ..., node_count: _Optional[int] = ..., link_count: _Optional[int] = ..., signal_count: _Optional[int] = ..., name: _Optional[str] = ..., description: _Optional[str] = ..., icon: _Optional[str] = ..., runtime_counts: _Optional[_Iterable[_Union[RuntimeCount, _Mapping]]] = ..., revision: _Optional[str] = ..., github_repository: _Optional[_Union[_vcs_pb2.RemoteRepository, _Mapping]] = ..., node_types: _Optional[_Iterable[_Union[NodeTypeCount, _Mapping]]] = ..., phase: _Optional[str] = ..., updated_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., failure: _Optional[str] = ..., load_error: _Optional[str] = ...) -> None: ...

class NodeTypeCount(_message.Message):
    __slots__ = ("type", "category", "count")
    TYPE_FIELD_NUMBER: _ClassVar[int]
    CATEGORY_FIELD_NUMBER: _ClassVar[int]
    COUNT_FIELD_NUMBER: _ClassVar[int]
    type: str
    category: str
    count: int
    def __init__(self, type: _Optional[str] = ..., category: _Optional[str] = ..., count: _Optional[int] = ...) -> None: ...

class RuntimeCount(_message.Message):
    __slots__ = ("runtime", "count")
    RUNTIME_FIELD_NUMBER: _ClassVar[int]
    COUNT_FIELD_NUMBER: _ClassVar[int]
    runtime: str
    count: int
    def __init__(self, runtime: _Optional[str] = ..., count: _Optional[int] = ...) -> None: ...

class StatusResponse(_message.Message):
    __slots__ = ("scenario_id", "phase", "nodes", "links", "run_id", "failure")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    PHASE_FIELD_NUMBER: _ClassVar[int]
    NODES_FIELD_NUMBER: _ClassVar[int]
    LINKS_FIELD_NUMBER: _ClassVar[int]
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    FAILURE_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    phase: str
    nodes: _containers.RepeatedCompositeFieldContainer[NodeStatus]
    links: _containers.RepeatedCompositeFieldContainer[LinkStatus]
    run_id: str
    failure: str
    def __init__(self, scenario_id: _Optional[str] = ..., phase: _Optional[str] = ..., nodes: _Optional[_Iterable[_Union[NodeStatus, _Mapping]]] = ..., links: _Optional[_Iterable[_Union[LinkStatus, _Mapping]]] = ..., run_id: _Optional[str] = ..., failure: _Optional[str] = ...) -> None: ...

class NodeStatus(_message.Message):
    __slots__ = ("name", "image", "state", "exit_code", "ip", "health")
    NAME_FIELD_NUMBER: _ClassVar[int]
    IMAGE_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    EXIT_CODE_FIELD_NUMBER: _ClassVar[int]
    IP_FIELD_NUMBER: _ClassVar[int]
    HEALTH_FIELD_NUMBER: _ClassVar[int]
    name: str
    image: str
    state: str
    exit_code: int
    ip: str
    health: str
    def __init__(self, name: _Optional[str] = ..., image: _Optional[str] = ..., state: _Optional[str] = ..., exit_code: _Optional[int] = ..., ip: _Optional[str] = ..., health: _Optional[str] = ...) -> None: ...

class LinkStatus(_message.Message):
    __slots__ = ("a", "b")
    A_FIELD_NUMBER: _ClassVar[int]
    B_FIELD_NUMBER: _ClassVar[int]
    a: str
    b: str
    def __init__(self, a: _Optional[str] = ..., b: _Optional[str] = ...) -> None: ...

class Event(_message.Message):
    __slots__ = ("kind", "scenario", "message", "time", "level", "component", "attrs")
    KIND_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    TIME_FIELD_NUMBER: _ClassVar[int]
    LEVEL_FIELD_NUMBER: _ClassVar[int]
    COMPONENT_FIELD_NUMBER: _ClassVar[int]
    ATTRS_FIELD_NUMBER: _ClassVar[int]
    kind: EventKind
    scenario: str
    message: str
    time: _timestamp_pb2.Timestamp
    level: EventLevel
    component: str
    attrs: _containers.RepeatedCompositeFieldContainer[EventAttr]
    def __init__(self, kind: _Optional[_Union[EventKind, str]] = ..., scenario: _Optional[str] = ..., message: _Optional[str] = ..., time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., level: _Optional[_Union[EventLevel, str]] = ..., component: _Optional[str] = ..., attrs: _Optional[_Iterable[_Union[EventAttr, _Mapping]]] = ...) -> None: ...

class EventAttr(_message.Message):
    __slots__ = ("key", "value")
    KEY_FIELD_NUMBER: _ClassVar[int]
    VALUE_FIELD_NUMBER: _ClassVar[int]
    key: str
    value: str
    def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...

class LogLine(_message.Message):
    __slots__ = ("text",)
    TEXT_FIELD_NUMBER: _ClassVar[int]
    text: str
    def __init__(self, text: _Optional[str] = ...) -> None: ...

class WatchModelExchangesRequest(_message.Message):
    __slots__ = ("scenario_id", "node")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    node: str
    def __init__(self, scenario_id: _Optional[str] = ..., node: _Optional[str] = ...) -> None: ...

class ModelExchangeEvent(_message.Message):
    __slots__ = ("exchange_id", "started", "request_chunk", "response_started", "response_chunk", "finished")
    EXCHANGE_ID_FIELD_NUMBER: _ClassVar[int]
    STARTED_FIELD_NUMBER: _ClassVar[int]
    REQUEST_CHUNK_FIELD_NUMBER: _ClassVar[int]
    RESPONSE_STARTED_FIELD_NUMBER: _ClassVar[int]
    RESPONSE_CHUNK_FIELD_NUMBER: _ClassVar[int]
    FINISHED_FIELD_NUMBER: _ClassVar[int]
    exchange_id: str
    started: ModelExchangeStarted
    request_chunk: bytes
    response_started: ModelExchangeResponseStarted
    response_chunk: bytes
    finished: ModelExchangeFinished
    def __init__(self, exchange_id: _Optional[str] = ..., started: _Optional[_Union[ModelExchangeStarted, _Mapping]] = ..., request_chunk: _Optional[bytes] = ..., response_started: _Optional[_Union[ModelExchangeResponseStarted, _Mapping]] = ..., response_chunk: _Optional[bytes] = ..., finished: _Optional[_Union[ModelExchangeFinished, _Mapping]] = ...) -> None: ...

class ModelExchangeStarted(_message.Message):
    __slots__ = ("provider", "method", "uri", "started")
    PROVIDER_FIELD_NUMBER: _ClassVar[int]
    METHOD_FIELD_NUMBER: _ClassVar[int]
    URI_FIELD_NUMBER: _ClassVar[int]
    STARTED_FIELD_NUMBER: _ClassVar[int]
    provider: str
    method: str
    uri: str
    started: _timestamp_pb2.Timestamp
    def __init__(self, provider: _Optional[str] = ..., method: _Optional[str] = ..., uri: _Optional[str] = ..., started: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class ModelExchangeResponseStarted(_message.Message):
    __slots__ = ("status", "content_type")
    STATUS_FIELD_NUMBER: _ClassVar[int]
    CONTENT_TYPE_FIELD_NUMBER: _ClassVar[int]
    status: int
    content_type: str
    def __init__(self, status: _Optional[int] = ..., content_type: _Optional[str] = ...) -> None: ...

class ModelExchangeFinished(_message.Message):
    __slots__ = ("finished", "status", "error")
    FINISHED_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    ERROR_FIELD_NUMBER: _ClassVar[int]
    finished: _timestamp_pb2.Timestamp
    status: int
    error: str
    def __init__(self, finished: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., status: _Optional[int] = ..., error: _Optional[str] = ...) -> None: ...

class DependencyUnavailable(_message.Message):
    __slots__ = ("dependency",)
    DEPENDENCY_FIELD_NUMBER: _ClassVar[int]
    dependency: Dependency
    def __init__(self, dependency: _Optional[_Union[Dependency, str]] = ...) -> None: ...

class ListDockerResourcesRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListDockerResourcesResponse(_message.Message):
    __slots__ = ("containers", "images", "volumes", "networks", "build_cache")
    CONTAINERS_FIELD_NUMBER: _ClassVar[int]
    IMAGES_FIELD_NUMBER: _ClassVar[int]
    VOLUMES_FIELD_NUMBER: _ClassVar[int]
    NETWORKS_FIELD_NUMBER: _ClassVar[int]
    BUILD_CACHE_FIELD_NUMBER: _ClassVar[int]
    containers: _containers.RepeatedCompositeFieldContainer[DockerContainerInfo]
    images: _containers.RepeatedCompositeFieldContainer[DockerImageInfo]
    volumes: _containers.RepeatedCompositeFieldContainer[DockerVolumeInfo]
    networks: _containers.RepeatedCompositeFieldContainer[DockerNetworkInfo]
    build_cache: DockerBuildCacheInfo
    def __init__(self, containers: _Optional[_Iterable[_Union[DockerContainerInfo, _Mapping]]] = ..., images: _Optional[_Iterable[_Union[DockerImageInfo, _Mapping]]] = ..., volumes: _Optional[_Iterable[_Union[DockerVolumeInfo, _Mapping]]] = ..., networks: _Optional[_Iterable[_Union[DockerNetworkInfo, _Mapping]]] = ..., build_cache: _Optional[_Union[DockerBuildCacheInfo, _Mapping]] = ...) -> None: ...

class DockerVolumeInfo(_message.Message):
    __slots__ = ("name", "driver", "size_bytes", "in_use", "is_heracles", "scenario_id", "home_id", "this_home")
    NAME_FIELD_NUMBER: _ClassVar[int]
    DRIVER_FIELD_NUMBER: _ClassVar[int]
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    IN_USE_FIELD_NUMBER: _ClassVar[int]
    IS_HERACLES_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    HOME_ID_FIELD_NUMBER: _ClassVar[int]
    THIS_HOME_FIELD_NUMBER: _ClassVar[int]
    name: str
    driver: str
    size_bytes: int
    in_use: bool
    is_heracles: bool
    scenario_id: str
    home_id: str
    this_home: bool
    def __init__(self, name: _Optional[str] = ..., driver: _Optional[str] = ..., size_bytes: _Optional[int] = ..., in_use: _Optional[bool] = ..., is_heracles: _Optional[bool] = ..., scenario_id: _Optional[str] = ..., home_id: _Optional[str] = ..., this_home: _Optional[bool] = ...) -> None: ...

class DockerNetworkInfo(_message.Message):
    __slots__ = ("id", "name", "driver", "builtin", "is_heracles", "scenario_id", "in_use", "home_id", "this_home")
    ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    DRIVER_FIELD_NUMBER: _ClassVar[int]
    BUILTIN_FIELD_NUMBER: _ClassVar[int]
    IS_HERACLES_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    IN_USE_FIELD_NUMBER: _ClassVar[int]
    HOME_ID_FIELD_NUMBER: _ClassVar[int]
    THIS_HOME_FIELD_NUMBER: _ClassVar[int]
    id: str
    name: str
    driver: str
    builtin: bool
    is_heracles: bool
    scenario_id: str
    in_use: bool
    home_id: str
    this_home: bool
    def __init__(self, id: _Optional[str] = ..., name: _Optional[str] = ..., driver: _Optional[str] = ..., builtin: _Optional[bool] = ..., is_heracles: _Optional[bool] = ..., scenario_id: _Optional[str] = ..., in_use: _Optional[bool] = ..., home_id: _Optional[str] = ..., this_home: _Optional[bool] = ...) -> None: ...

class DockerBuildCacheInfo(_message.Message):
    __slots__ = ("records", "size_bytes", "reclaimable_bytes")
    RECORDS_FIELD_NUMBER: _ClassVar[int]
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    RECLAIMABLE_BYTES_FIELD_NUMBER: _ClassVar[int]
    records: int
    size_bytes: int
    reclaimable_bytes: int
    def __init__(self, records: _Optional[int] = ..., size_bytes: _Optional[int] = ..., reclaimable_bytes: _Optional[int] = ...) -> None: ...

class DockerContainerInfo(_message.Message):
    __slots__ = ("id", "name", "image", "state", "status", "created_at", "is_heracles", "size_bytes", "scenario_id", "node", "home_id", "this_home")
    ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    IMAGE_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    CREATED_AT_FIELD_NUMBER: _ClassVar[int]
    IS_HERACLES_FIELD_NUMBER: _ClassVar[int]
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    HOME_ID_FIELD_NUMBER: _ClassVar[int]
    THIS_HOME_FIELD_NUMBER: _ClassVar[int]
    id: str
    name: str
    image: str
    state: str
    status: str
    created_at: int
    is_heracles: bool
    size_bytes: int
    scenario_id: str
    node: str
    home_id: str
    this_home: bool
    def __init__(self, id: _Optional[str] = ..., name: _Optional[str] = ..., image: _Optional[str] = ..., state: _Optional[str] = ..., status: _Optional[str] = ..., created_at: _Optional[int] = ..., is_heracles: _Optional[bool] = ..., size_bytes: _Optional[int] = ..., scenario_id: _Optional[str] = ..., node: _Optional[str] = ..., home_id: _Optional[str] = ..., this_home: _Optional[bool] = ...) -> None: ...

class DockerImageInfo(_message.Message):
    __slots__ = ("id", "repository", "tag", "size_bytes", "created_at", "is_heracles", "in_use")
    ID_FIELD_NUMBER: _ClassVar[int]
    REPOSITORY_FIELD_NUMBER: _ClassVar[int]
    TAG_FIELD_NUMBER: _ClassVar[int]
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    CREATED_AT_FIELD_NUMBER: _ClassVar[int]
    IS_HERACLES_FIELD_NUMBER: _ClassVar[int]
    IN_USE_FIELD_NUMBER: _ClassVar[int]
    id: str
    repository: str
    tag: str
    size_bytes: int
    created_at: int
    is_heracles: bool
    in_use: bool
    def __init__(self, id: _Optional[str] = ..., repository: _Optional[str] = ..., tag: _Optional[str] = ..., size_bytes: _Optional[int] = ..., created_at: _Optional[int] = ..., is_heracles: _Optional[bool] = ..., in_use: _Optional[bool] = ...) -> None: ...

class PruneDockerRequest(_message.Message):
    __slots__ = ("kind",)
    KIND_FIELD_NUMBER: _ClassVar[int]
    kind: DockerResourceKind
    def __init__(self, kind: _Optional[_Union[DockerResourceKind, str]] = ...) -> None: ...

class RemoveDockerContainerRequest(_message.Message):
    __slots__ = ("id",)
    ID_FIELD_NUMBER: _ClassVar[int]
    id: str
    def __init__(self, id: _Optional[str] = ...) -> None: ...

class RemoveDockerContainerResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class RemoveDockerImageRequest(_message.Message):
    __slots__ = ("id",)
    ID_FIELD_NUMBER: _ClassVar[int]
    id: str
    def __init__(self, id: _Optional[str] = ...) -> None: ...

class RemoveDockerImageResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class RemoveDockerVolumeRequest(_message.Message):
    __slots__ = ("name",)
    NAME_FIELD_NUMBER: _ClassVar[int]
    name: str
    def __init__(self, name: _Optional[str] = ...) -> None: ...

class RemoveDockerVolumeResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class RemoveDockerNetworkRequest(_message.Message):
    __slots__ = ("id",)
    ID_FIELD_NUMBER: _ClassVar[int]
    id: str
    def __init__(self, id: _Optional[str] = ...) -> None: ...

class RemoveDockerNetworkResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class PruneDockerResponse(_message.Message):
    __slots__ = ("space_reclaimed_bytes", "deleted")
    SPACE_RECLAIMED_BYTES_FIELD_NUMBER: _ClassVar[int]
    DELETED_FIELD_NUMBER: _ClassVar[int]
    space_reclaimed_bytes: int
    deleted: int
    def __init__(self, space_reclaimed_bytes: _Optional[int] = ..., deleted: _Optional[int] = ...) -> None: ...

class ListObservedRunsRequest(_message.Message):
    __slots__ = ("scenario_id", "run_id")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    run_id: str
    def __init__(self, scenario_id: _Optional[str] = ..., run_id: _Optional[str] = ...) -> None: ...

class ListObservedRunsResponse(_message.Message):
    __slots__ = ("runs",)
    RUNS_FIELD_NUMBER: _ClassVar[int]
    runs: _containers.RepeatedCompositeFieldContainer[ObservedRun]
    def __init__(self, runs: _Optional[_Iterable[_Union[ObservedRun, _Mapping]]] = ...) -> None: ...

class ObservedRun(_message.Message):
    __slots__ = ("scenario_id", "run_id", "revision", "started", "closed", "close_reason", "in_progress", "truncated", "notes", "size_bytes", "format_version", "node_exits", "conditioning_changes", "source", "start")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    REVISION_FIELD_NUMBER: _ClassVar[int]
    STARTED_FIELD_NUMBER: _ClassVar[int]
    CLOSED_FIELD_NUMBER: _ClassVar[int]
    CLOSE_REASON_FIELD_NUMBER: _ClassVar[int]
    IN_PROGRESS_FIELD_NUMBER: _ClassVar[int]
    TRUNCATED_FIELD_NUMBER: _ClassVar[int]
    NOTES_FIELD_NUMBER: _ClassVar[int]
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    FORMAT_VERSION_FIELD_NUMBER: _ClassVar[int]
    NODE_EXITS_FIELD_NUMBER: _ClassVar[int]
    CONDITIONING_CHANGES_FIELD_NUMBER: _ClassVar[int]
    SOURCE_FIELD_NUMBER: _ClassVar[int]
    START_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    run_id: str
    revision: str
    started: _timestamp_pb2.Timestamp
    closed: _timestamp_pb2.Timestamp
    close_reason: str
    in_progress: bool
    truncated: bool
    notes: _containers.RepeatedScalarFieldContainer[str]
    size_bytes: int
    format_version: int
    node_exits: _containers.RepeatedCompositeFieldContainer[NodeExit]
    conditioning_changes: _containers.RepeatedCompositeFieldContainer[ConditioningChange]
    source: ObservedSource
    start: ObservedStart
    def __init__(self, scenario_id: _Optional[str] = ..., run_id: _Optional[str] = ..., revision: _Optional[str] = ..., started: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., closed: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., close_reason: _Optional[str] = ..., in_progress: _Optional[bool] = ..., truncated: _Optional[bool] = ..., notes: _Optional[_Iterable[str]] = ..., size_bytes: _Optional[int] = ..., format_version: _Optional[int] = ..., node_exits: _Optional[_Iterable[_Union[NodeExit, _Mapping]]] = ..., conditioning_changes: _Optional[_Iterable[_Union[ConditioningChange, _Mapping]]] = ..., source: _Optional[_Union[ObservedSource, _Mapping]] = ..., start: _Optional[_Union[ObservedStart, _Mapping]] = ...) -> None: ...

class ObservedStart(_message.Message):
    __slots__ = ("monotonic_ns", "at")
    MONOTONIC_NS_FIELD_NUMBER: _ClassVar[int]
    AT_FIELD_NUMBER: _ClassVar[int]
    monotonic_ns: int
    at: _timestamp_pb2.Timestamp
    def __init__(self, monotonic_ns: _Optional[int] = ..., at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class ObservedSource(_message.Message):
    __slots__ = ("tree", "commit", "clean")
    TREE_FIELD_NUMBER: _ClassVar[int]
    COMMIT_FIELD_NUMBER: _ClassVar[int]
    CLEAN_FIELD_NUMBER: _ClassVar[int]
    tree: str
    commit: str
    clean: bool
    def __init__(self, tree: _Optional[str] = ..., commit: _Optional[str] = ..., clean: _Optional[bool] = ...) -> None: ...

class ConditioningChange(_message.Message):
    __slots__ = ("node", "iface", "outbound", "inbound", "at")
    NODE_FIELD_NUMBER: _ClassVar[int]
    IFACE_FIELD_NUMBER: _ClassVar[int]
    OUTBOUND_FIELD_NUMBER: _ClassVar[int]
    INBOUND_FIELD_NUMBER: _ClassVar[int]
    AT_FIELD_NUMBER: _ClassVar[int]
    node: str
    iface: str
    outbound: _topology_pb2.LinkConditioning
    inbound: _topology_pb2.LinkConditioning
    at: _timestamp_pb2.Timestamp
    def __init__(self, node: _Optional[str] = ..., iface: _Optional[str] = ..., outbound: _Optional[_Union[_topology_pb2.LinkConditioning, _Mapping]] = ..., inbound: _Optional[_Union[_topology_pb2.LinkConditioning, _Mapping]] = ..., at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class NodeExit(_message.Message):
    __slots__ = ("node", "exit_code", "at")
    NODE_FIELD_NUMBER: _ClassVar[int]
    EXIT_CODE_FIELD_NUMBER: _ClassVar[int]
    AT_FIELD_NUMBER: _ClassVar[int]
    node: str
    exit_code: int
    at: _timestamp_pb2.Timestamp
    def __init__(self, node: _Optional[str] = ..., exit_code: _Optional[int] = ..., at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class ListObservedFilesRequest(_message.Message):
    __slots__ = ("scenario_id", "run_id")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    run_id: str
    def __init__(self, scenario_id: _Optional[str] = ..., run_id: _Optional[str] = ...) -> None: ...

class ListObservedFilesResponse(_message.Message):
    __slots__ = ("files",)
    FILES_FIELD_NUMBER: _ClassVar[int]
    files: _containers.RepeatedCompositeFieldContainer[ObservedFile]
    def __init__(self, files: _Optional[_Iterable[_Union[ObservedFile, _Mapping]]] = ...) -> None: ...

class ObservedFile(_message.Message):
    __slots__ = ("path", "size_bytes")
    PATH_FIELD_NUMBER: _ClassVar[int]
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    path: str
    size_bytes: int
    def __init__(self, path: _Optional[str] = ..., size_bytes: _Optional[int] = ...) -> None: ...

class DownloadObservedFileRequest(_message.Message):
    __slots__ = ("scenario_id", "run_id", "path")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    run_id: str
    path: str
    def __init__(self, scenario_id: _Optional[str] = ..., run_id: _Optional[str] = ..., path: _Optional[str] = ...) -> None: ...

class DownloadObservedFileResponse(_message.Message):
    __slots__ = ("chunk",)
    CHUNK_FIELD_NUMBER: _ClassVar[int]
    chunk: bytes
    def __init__(self, chunk: _Optional[bytes] = ...) -> None: ...

class DownloadObservedRunRequest(_message.Message):
    __slots__ = ("scenario_id", "run_id")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    run_id: str
    def __init__(self, scenario_id: _Optional[str] = ..., run_id: _Optional[str] = ...) -> None: ...

class DownloadObservedRunResponse(_message.Message):
    __slots__ = ("chunk",)
    CHUNK_FIELD_NUMBER: _ClassVar[int]
    chunk: bytes
    def __init__(self, chunk: _Optional[bytes] = ...) -> None: ...

class ObservedRunRef(_message.Message):
    __slots__ = ("scenario_id", "run_id")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    run_id: str
    def __init__(self, scenario_id: _Optional[str] = ..., run_id: _Optional[str] = ...) -> None: ...

class DeleteObservedRunsRequest(_message.Message):
    __slots__ = ("runs", "older_than")
    RUNS_FIELD_NUMBER: _ClassVar[int]
    OLDER_THAN_FIELD_NUMBER: _ClassVar[int]
    runs: _containers.RepeatedCompositeFieldContainer[ObservedRunRef]
    older_than: _timestamp_pb2.Timestamp
    def __init__(self, runs: _Optional[_Iterable[_Union[ObservedRunRef, _Mapping]]] = ..., older_than: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class DeleteObservedRunsResponse(_message.Message):
    __slots__ = ("deleted", "space_reclaimed_bytes")
    DELETED_FIELD_NUMBER: _ClassVar[int]
    SPACE_RECLAIMED_BYTES_FIELD_NUMBER: _ClassVar[int]
    deleted: _containers.RepeatedCompositeFieldContainer[ObservedRunRef]
    space_reclaimed_bytes: int
    def __init__(self, deleted: _Optional[_Iterable[_Union[ObservedRunRef, _Mapping]]] = ..., space_reclaimed_bytes: _Optional[int] = ...) -> None: ...

class DownloadDeployLogRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class DownloadDeployLogResponse(_message.Message):
    __slots__ = ("chunk",)
    CHUNK_FIELD_NUMBER: _ClassVar[int]
    chunk: bytes
    def __init__(self, chunk: _Optional[bytes] = ...) -> None: ...

class GetConfigRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class GetConfigResponse(_message.Message):
    __slots__ = ("config", "running")
    CONFIG_FIELD_NUMBER: _ClassVar[int]
    RUNNING_FIELD_NUMBER: _ClassVar[int]
    config: AppConfig
    running: AppConfig
    def __init__(self, config: _Optional[_Union[AppConfig, _Mapping]] = ..., running: _Optional[_Union[AppConfig, _Mapping]] = ...) -> None: ...

class PutConfigRequest(_message.Message):
    __slots__ = ("updates", "list_updates", "removals")
    class UpdatesEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    class ListUpdatesEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: ConfigList
        def __init__(self, key: _Optional[str] = ..., value: _Optional[_Union[ConfigList, _Mapping]] = ...) -> None: ...
    UPDATES_FIELD_NUMBER: _ClassVar[int]
    LIST_UPDATES_FIELD_NUMBER: _ClassVar[int]
    REMOVALS_FIELD_NUMBER: _ClassVar[int]
    updates: _containers.ScalarMap[str, str]
    list_updates: _containers.MessageMap[str, ConfigList]
    removals: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, updates: _Optional[_Mapping[str, str]] = ..., list_updates: _Optional[_Mapping[str, ConfigList]] = ..., removals: _Optional[_Iterable[str]] = ...) -> None: ...

class ConfigList(_message.Message):
    __slots__ = ("items",)
    ITEMS_FIELD_NUMBER: _ClassVar[int]
    items: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, items: _Optional[_Iterable[str]] = ...) -> None: ...

class PutConfigResponse(_message.Message):
    __slots__ = ("config",)
    CONFIG_FIELD_NUMBER: _ClassVar[int]
    config: AppConfig
    def __init__(self, config: _Optional[_Union[AppConfig, _Mapping]] = ...) -> None: ...

class AppConfig(_message.Message):
    __slots__ = ("paths", "orchestration", "api", "deployment", "wireless", "management", "shell", "diagnostics", "hardware", "logging", "ui", "display", "host_usage", "signal", "can", "ethernet", "vcs", "editing", "github", "observer")
    PATHS_FIELD_NUMBER: _ClassVar[int]
    ORCHESTRATION_FIELD_NUMBER: _ClassVar[int]
    API_FIELD_NUMBER: _ClassVar[int]
    DEPLOYMENT_FIELD_NUMBER: _ClassVar[int]
    WIRELESS_FIELD_NUMBER: _ClassVar[int]
    MANAGEMENT_FIELD_NUMBER: _ClassVar[int]
    SHELL_FIELD_NUMBER: _ClassVar[int]
    DIAGNOSTICS_FIELD_NUMBER: _ClassVar[int]
    HARDWARE_FIELD_NUMBER: _ClassVar[int]
    LOGGING_FIELD_NUMBER: _ClassVar[int]
    UI_FIELD_NUMBER: _ClassVar[int]
    DISPLAY_FIELD_NUMBER: _ClassVar[int]
    HOST_USAGE_FIELD_NUMBER: _ClassVar[int]
    SIGNAL_FIELD_NUMBER: _ClassVar[int]
    CAN_FIELD_NUMBER: _ClassVar[int]
    ETHERNET_FIELD_NUMBER: _ClassVar[int]
    VCS_FIELD_NUMBER: _ClassVar[int]
    EDITING_FIELD_NUMBER: _ClassVar[int]
    GITHUB_FIELD_NUMBER: _ClassVar[int]
    OBSERVER_FIELD_NUMBER: _ClassVar[int]
    paths: PathsConfig
    orchestration: OrchestrationConfig
    api: ApiConfig
    deployment: DeploymentConfig
    wireless: WirelessConfig
    management: ManagementConfig
    shell: ShellConfig
    diagnostics: DiagnosticsConfig
    hardware: HardwareConfig
    logging: LoggingConfig
    ui: UiConfig
    display: DisplayConfig
    host_usage: HostUsageConfig
    signal: SignalConfig
    can: CanConfig
    ethernet: EthernetConfig
    vcs: VcsConfig
    editing: EditingConfig
    github: GithubConfig
    observer: ObserverConfig
    def __init__(self, paths: _Optional[_Union[PathsConfig, _Mapping]] = ..., orchestration: _Optional[_Union[OrchestrationConfig, _Mapping]] = ..., api: _Optional[_Union[ApiConfig, _Mapping]] = ..., deployment: _Optional[_Union[DeploymentConfig, _Mapping]] = ..., wireless: _Optional[_Union[WirelessConfig, _Mapping]] = ..., management: _Optional[_Union[ManagementConfig, _Mapping]] = ..., shell: _Optional[_Union[ShellConfig, _Mapping]] = ..., diagnostics: _Optional[_Union[DiagnosticsConfig, _Mapping]] = ..., hardware: _Optional[_Union[HardwareConfig, _Mapping]] = ..., logging: _Optional[_Union[LoggingConfig, _Mapping]] = ..., ui: _Optional[_Union[UiConfig, _Mapping]] = ..., display: _Optional[_Union[DisplayConfig, _Mapping]] = ..., host_usage: _Optional[_Union[HostUsageConfig, _Mapping]] = ..., signal: _Optional[_Union[SignalConfig, _Mapping]] = ..., can: _Optional[_Union[CanConfig, _Mapping]] = ..., ethernet: _Optional[_Union[EthernetConfig, _Mapping]] = ..., vcs: _Optional[_Union[VcsConfig, _Mapping]] = ..., editing: _Optional[_Union[EditingConfig, _Mapping]] = ..., github: _Optional[_Union[GithubConfig, _Mapping]] = ..., observer: _Optional[_Union[ObserverConfig, _Mapping]] = ...) -> None: ...

class PathsConfig(_message.Message):
    __slots__ = ("scenarios_dir", "node_types_dir", "protocol_types_dir", "vm_dir", "frontend_dist_dir", "custom_node_types_dir", "tutorials_dir")
    SCENARIOS_DIR_FIELD_NUMBER: _ClassVar[int]
    NODE_TYPES_DIR_FIELD_NUMBER: _ClassVar[int]
    PROTOCOL_TYPES_DIR_FIELD_NUMBER: _ClassVar[int]
    VM_DIR_FIELD_NUMBER: _ClassVar[int]
    FRONTEND_DIST_DIR_FIELD_NUMBER: _ClassVar[int]
    CUSTOM_NODE_TYPES_DIR_FIELD_NUMBER: _ClassVar[int]
    TUTORIALS_DIR_FIELD_NUMBER: _ClassVar[int]
    scenarios_dir: str
    node_types_dir: str
    protocol_types_dir: str
    vm_dir: str
    frontend_dist_dir: str
    custom_node_types_dir: str
    tutorials_dir: str
    def __init__(self, scenarios_dir: _Optional[str] = ..., node_types_dir: _Optional[str] = ..., protocol_types_dir: _Optional[str] = ..., vm_dir: _Optional[str] = ..., frontend_dist_dir: _Optional[str] = ..., custom_node_types_dir: _Optional[str] = ..., tutorials_dir: _Optional[str] = ...) -> None: ...

class OrchestrationConfig(_message.Message):
    __slots__ = ("event_buffer_size", "teardown_timeout", "evidence_timeout", "source_lock_warn_after")
    EVENT_BUFFER_SIZE_FIELD_NUMBER: _ClassVar[int]
    TEARDOWN_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    EVIDENCE_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    SOURCE_LOCK_WARN_AFTER_FIELD_NUMBER: _ClassVar[int]
    event_buffer_size: int
    teardown_timeout: str
    evidence_timeout: str
    source_lock_warn_after: str
    def __init__(self, event_buffer_size: _Optional[int] = ..., teardown_timeout: _Optional[str] = ..., evidence_timeout: _Optional[str] = ..., source_lock_warn_after: _Optional[str] = ...) -> None: ...

class ApiConfig(_message.Message):
    __slots__ = ("address", "read_header_timeout", "shutdown_timeout", "cors_origin", "allowed_origins", "idle_timeout")
    ADDRESS_FIELD_NUMBER: _ClassVar[int]
    READ_HEADER_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    SHUTDOWN_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    CORS_ORIGIN_FIELD_NUMBER: _ClassVar[int]
    ALLOWED_ORIGINS_FIELD_NUMBER: _ClassVar[int]
    IDLE_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    address: str
    read_header_timeout: str
    shutdown_timeout: str
    cors_origin: str
    allowed_origins: _containers.RepeatedScalarFieldContainer[str]
    idle_timeout: str
    def __init__(self, address: _Optional[str] = ..., read_header_timeout: _Optional[str] = ..., shutdown_timeout: _Optional[str] = ..., cors_origin: _Optional[str] = ..., allowed_origins: _Optional[_Iterable[str]] = ..., idle_timeout: _Optional[str] = ...) -> None: ...

class DeploymentConfig(_message.Message):
    __slots__ = ("runner_image", "runner_context", "qemu_image", "qemu_context", "openplc_image", "stop_timeout", "readiness_timeout", "readiness_interval", "failure_log_lines", "frr_image", "frr_context", "openplc_context", "openplc_dockerfile", "openplc_step", "openplc_compile_timeout", "openplc_project_max_bytes", "cleanup_timeout", "network_attach_timeout", "network_attach_interval", "pull_always", "opcua_key_bits", "opcua_certificate_validity", "bind_mount_allowlist", "default_pids_limit", "dns_blackhole", "published_port_address", "build_args")
    RUNNER_IMAGE_FIELD_NUMBER: _ClassVar[int]
    RUNNER_CONTEXT_FIELD_NUMBER: _ClassVar[int]
    QEMU_IMAGE_FIELD_NUMBER: _ClassVar[int]
    QEMU_CONTEXT_FIELD_NUMBER: _ClassVar[int]
    OPENPLC_IMAGE_FIELD_NUMBER: _ClassVar[int]
    STOP_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    READINESS_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    READINESS_INTERVAL_FIELD_NUMBER: _ClassVar[int]
    FAILURE_LOG_LINES_FIELD_NUMBER: _ClassVar[int]
    FRR_IMAGE_FIELD_NUMBER: _ClassVar[int]
    FRR_CONTEXT_FIELD_NUMBER: _ClassVar[int]
    OPENPLC_CONTEXT_FIELD_NUMBER: _ClassVar[int]
    OPENPLC_DOCKERFILE_FIELD_NUMBER: _ClassVar[int]
    OPENPLC_STEP_FIELD_NUMBER: _ClassVar[int]
    OPENPLC_COMPILE_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    OPENPLC_PROJECT_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    CLEANUP_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    NETWORK_ATTACH_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    NETWORK_ATTACH_INTERVAL_FIELD_NUMBER: _ClassVar[int]
    PULL_ALWAYS_FIELD_NUMBER: _ClassVar[int]
    OPCUA_KEY_BITS_FIELD_NUMBER: _ClassVar[int]
    OPCUA_CERTIFICATE_VALIDITY_FIELD_NUMBER: _ClassVar[int]
    BIND_MOUNT_ALLOWLIST_FIELD_NUMBER: _ClassVar[int]
    DEFAULT_PIDS_LIMIT_FIELD_NUMBER: _ClassVar[int]
    DNS_BLACKHOLE_FIELD_NUMBER: _ClassVar[int]
    PUBLISHED_PORT_ADDRESS_FIELD_NUMBER: _ClassVar[int]
    BUILD_ARGS_FIELD_NUMBER: _ClassVar[int]
    runner_image: str
    runner_context: str
    qemu_image: str
    qemu_context: str
    openplc_image: str
    stop_timeout: str
    readiness_timeout: str
    readiness_interval: str
    failure_log_lines: int
    frr_image: str
    frr_context: str
    openplc_context: str
    openplc_dockerfile: str
    openplc_step: str
    openplc_compile_timeout: str
    openplc_project_max_bytes: int
    cleanup_timeout: str
    network_attach_timeout: str
    network_attach_interval: str
    pull_always: bool
    opcua_key_bits: int
    opcua_certificate_validity: str
    bind_mount_allowlist: _containers.RepeatedScalarFieldContainer[str]
    default_pids_limit: int
    dns_blackhole: str
    published_port_address: str
    build_args: _containers.RepeatedCompositeFieldContainer[FrameworkImageBuildArgs]
    def __init__(self, runner_image: _Optional[str] = ..., runner_context: _Optional[str] = ..., qemu_image: _Optional[str] = ..., qemu_context: _Optional[str] = ..., openplc_image: _Optional[str] = ..., stop_timeout: _Optional[str] = ..., readiness_timeout: _Optional[str] = ..., readiness_interval: _Optional[str] = ..., failure_log_lines: _Optional[int] = ..., frr_image: _Optional[str] = ..., frr_context: _Optional[str] = ..., openplc_context: _Optional[str] = ..., openplc_dockerfile: _Optional[str] = ..., openplc_step: _Optional[str] = ..., openplc_compile_timeout: _Optional[str] = ..., openplc_project_max_bytes: _Optional[int] = ..., cleanup_timeout: _Optional[str] = ..., network_attach_timeout: _Optional[str] = ..., network_attach_interval: _Optional[str] = ..., pull_always: _Optional[bool] = ..., opcua_key_bits: _Optional[int] = ..., opcua_certificate_validity: _Optional[str] = ..., bind_mount_allowlist: _Optional[_Iterable[str]] = ..., default_pids_limit: _Optional[int] = ..., dns_blackhole: _Optional[str] = ..., published_port_address: _Optional[str] = ..., build_args: _Optional[_Iterable[_Union[FrameworkImageBuildArgs, _Mapping]]] = ...) -> None: ...

class FrameworkImageBuildArgs(_message.Message):
    __slots__ = ("image", "args", "error")
    IMAGE_FIELD_NUMBER: _ClassVar[int]
    ARGS_FIELD_NUMBER: _ClassVar[int]
    ERROR_FIELD_NUMBER: _ClassVar[int]
    image: str
    args: _containers.RepeatedCompositeFieldContainer[BuildArg]
    error: str
    def __init__(self, image: _Optional[str] = ..., args: _Optional[_Iterable[_Union[BuildArg, _Mapping]]] = ..., error: _Optional[str] = ...) -> None: ...

class BuildArg(_message.Message):
    __slots__ = ("name", "value", "default_value", "has_default", "overridden", "declared")
    NAME_FIELD_NUMBER: _ClassVar[int]
    VALUE_FIELD_NUMBER: _ClassVar[int]
    DEFAULT_VALUE_FIELD_NUMBER: _ClassVar[int]
    HAS_DEFAULT_FIELD_NUMBER: _ClassVar[int]
    OVERRIDDEN_FIELD_NUMBER: _ClassVar[int]
    DECLARED_FIELD_NUMBER: _ClassVar[int]
    name: str
    value: str
    default_value: str
    has_default: bool
    overridden: bool
    declared: bool
    def __init__(self, name: _Optional[str] = ..., value: _Optional[str] = ..., default_value: _Optional[str] = ..., has_default: _Optional[bool] = ..., overridden: _Optional[bool] = ..., declared: _Optional[bool] = ...) -> None: ...

class WirelessConfig(_message.Message):
    __slots__ = ("work_dir", "daemon_stop_timeout", "daemon_start_grace", "daemon_log_tail_bytes", "radio_rename_timeout", "radio_rename_poll_interval")
    WORK_DIR_FIELD_NUMBER: _ClassVar[int]
    DAEMON_STOP_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    DAEMON_START_GRACE_FIELD_NUMBER: _ClassVar[int]
    DAEMON_LOG_TAIL_BYTES_FIELD_NUMBER: _ClassVar[int]
    RADIO_RENAME_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    RADIO_RENAME_POLL_INTERVAL_FIELD_NUMBER: _ClassVar[int]
    work_dir: str
    daemon_stop_timeout: str
    daemon_start_grace: str
    daemon_log_tail_bytes: int
    radio_rename_timeout: str
    radio_rename_poll_interval: str
    def __init__(self, work_dir: _Optional[str] = ..., daemon_stop_timeout: _Optional[str] = ..., daemon_start_grace: _Optional[str] = ..., daemon_log_tail_bytes: _Optional[int] = ..., radio_rename_timeout: _Optional[str] = ..., radio_rename_poll_interval: _Optional[str] = ...) -> None: ...

class ManagementConfig(_message.Message):
    __slots__ = ("import_max_bytes", "export_chunk_bytes", "max_file_bytes", "vm_image_max_bytes", "upload_dir", "upload_chunk_bytes", "upload_ttl", "max_upload_sessions")
    IMPORT_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    EXPORT_CHUNK_BYTES_FIELD_NUMBER: _ClassVar[int]
    MAX_FILE_BYTES_FIELD_NUMBER: _ClassVar[int]
    VM_IMAGE_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    UPLOAD_DIR_FIELD_NUMBER: _ClassVar[int]
    UPLOAD_CHUNK_BYTES_FIELD_NUMBER: _ClassVar[int]
    UPLOAD_TTL_FIELD_NUMBER: _ClassVar[int]
    MAX_UPLOAD_SESSIONS_FIELD_NUMBER: _ClassVar[int]
    import_max_bytes: int
    export_chunk_bytes: int
    max_file_bytes: int
    vm_image_max_bytes: int
    upload_dir: str
    upload_chunk_bytes: int
    upload_ttl: str
    max_upload_sessions: int
    def __init__(self, import_max_bytes: _Optional[int] = ..., export_chunk_bytes: _Optional[int] = ..., max_file_bytes: _Optional[int] = ..., vm_image_max_bytes: _Optional[int] = ..., upload_dir: _Optional[str] = ..., upload_chunk_bytes: _Optional[int] = ..., upload_ttl: _Optional[str] = ..., max_upload_sessions: _Optional[int] = ...) -> None: ...

class ShellConfig(_message.Message):
    __slots__ = ("read_buffer_bytes", "max_terminal_dimension")
    READ_BUFFER_BYTES_FIELD_NUMBER: _ClassVar[int]
    MAX_TERMINAL_DIMENSION_FIELD_NUMBER: _ClassVar[int]
    read_buffer_bytes: int
    max_terminal_dimension: int
    def __init__(self, read_buffer_bytes: _Optional[int] = ..., max_terminal_dimension: _Optional[int] = ...) -> None: ...

class DisplayConfig(_message.Message):
    __slots__ = ("read_buffer_bytes",)
    READ_BUFFER_BYTES_FIELD_NUMBER: _ClassVar[int]
    read_buffer_bytes: int
    def __init__(self, read_buffer_bytes: _Optional[int] = ...) -> None: ...

class DiagnosticsConfig(_message.Message):
    __slots__ = ("wireless_binaries", "hwsim_module", "min_free_bytes", "network_modules", "can_modules", "kvm_modules")
    WIRELESS_BINARIES_FIELD_NUMBER: _ClassVar[int]
    HWSIM_MODULE_FIELD_NUMBER: _ClassVar[int]
    MIN_FREE_BYTES_FIELD_NUMBER: _ClassVar[int]
    NETWORK_MODULES_FIELD_NUMBER: _ClassVar[int]
    CAN_MODULES_FIELD_NUMBER: _ClassVar[int]
    KVM_MODULES_FIELD_NUMBER: _ClassVar[int]
    wireless_binaries: _containers.RepeatedScalarFieldContainer[str]
    hwsim_module: str
    min_free_bytes: int
    network_modules: _containers.RepeatedScalarFieldContainer[str]
    can_modules: _containers.RepeatedScalarFieldContainer[str]
    kvm_modules: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, wireless_binaries: _Optional[_Iterable[str]] = ..., hwsim_module: _Optional[str] = ..., min_free_bytes: _Optional[int] = ..., network_modules: _Optional[_Iterable[str]] = ..., can_modules: _Optional[_Iterable[str]] = ..., kvm_modules: _Optional[_Iterable[str]] = ...) -> None: ...

class HostUsageConfig(_message.Message):
    __slots__ = ("sample_window",)
    SAMPLE_WINDOW_FIELD_NUMBER: _ClassVar[int]
    sample_window: str
    def __init__(self, sample_window: _Optional[str] = ...) -> None: ...

class HardwareConfig(_message.Message):
    __slots__ = ("image", "idle_cmd", "handshake_timeout", "ports", "devices")
    class PortsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    class DevicesEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    IMAGE_FIELD_NUMBER: _ClassVar[int]
    IDLE_CMD_FIELD_NUMBER: _ClassVar[int]
    HANDSHAKE_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    PORTS_FIELD_NUMBER: _ClassVar[int]
    DEVICES_FIELD_NUMBER: _ClassVar[int]
    image: str
    idle_cmd: _containers.RepeatedScalarFieldContainer[str]
    handshake_timeout: str
    ports: _containers.ScalarMap[str, str]
    devices: _containers.ScalarMap[str, str]
    def __init__(self, image: _Optional[str] = ..., idle_cmd: _Optional[_Iterable[str]] = ..., handshake_timeout: _Optional[str] = ..., ports: _Optional[_Mapping[str, str]] = ..., devices: _Optional[_Mapping[str, str]] = ...) -> None: ...

class LoggingConfig(_message.Message):
    __slots__ = ("level", "format", "color", "io_snapshot_interval")
    LEVEL_FIELD_NUMBER: _ClassVar[int]
    FORMAT_FIELD_NUMBER: _ClassVar[int]
    COLOR_FIELD_NUMBER: _ClassVar[int]
    IO_SNAPSHOT_INTERVAL_FIELD_NUMBER: _ClassVar[int]
    level: str
    format: str
    color: bool
    io_snapshot_interval: str
    def __init__(self, level: _Optional[str] = ..., format: _Optional[str] = ..., color: _Optional[bool] = ..., io_snapshot_interval: _Optional[str] = ...) -> None: ...

class UiConfig(_message.Message):
    __slots__ = ("deployment_poll_interval_ms", "scenario_list_retry_backoff_ms", "node_metrics_poll_interval_ms", "host_usage_poll_interval_ms", "autosave_debounce_ms", "undo_coalesce_window_ms", "copy_feedback_ms", "toast_duration_ms", "error_toast_duration_ms", "toolbar_auto_hide_delay_ms", "upload_row_linger_ms", "editing_heartbeat_ms", "canvas_refit_debounce_ms", "signals_poll_interval_ms", "source_request_timeout_ms")
    DEPLOYMENT_POLL_INTERVAL_MS_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_LIST_RETRY_BACKOFF_MS_FIELD_NUMBER: _ClassVar[int]
    NODE_METRICS_POLL_INTERVAL_MS_FIELD_NUMBER: _ClassVar[int]
    HOST_USAGE_POLL_INTERVAL_MS_FIELD_NUMBER: _ClassVar[int]
    AUTOSAVE_DEBOUNCE_MS_FIELD_NUMBER: _ClassVar[int]
    UNDO_COALESCE_WINDOW_MS_FIELD_NUMBER: _ClassVar[int]
    COPY_FEEDBACK_MS_FIELD_NUMBER: _ClassVar[int]
    TOAST_DURATION_MS_FIELD_NUMBER: _ClassVar[int]
    ERROR_TOAST_DURATION_MS_FIELD_NUMBER: _ClassVar[int]
    TOOLBAR_AUTO_HIDE_DELAY_MS_FIELD_NUMBER: _ClassVar[int]
    UPLOAD_ROW_LINGER_MS_FIELD_NUMBER: _ClassVar[int]
    EDITING_HEARTBEAT_MS_FIELD_NUMBER: _ClassVar[int]
    CANVAS_REFIT_DEBOUNCE_MS_FIELD_NUMBER: _ClassVar[int]
    SIGNALS_POLL_INTERVAL_MS_FIELD_NUMBER: _ClassVar[int]
    SOURCE_REQUEST_TIMEOUT_MS_FIELD_NUMBER: _ClassVar[int]
    deployment_poll_interval_ms: int
    scenario_list_retry_backoff_ms: _containers.RepeatedScalarFieldContainer[int]
    node_metrics_poll_interval_ms: int
    host_usage_poll_interval_ms: int
    autosave_debounce_ms: int
    undo_coalesce_window_ms: int
    copy_feedback_ms: int
    toast_duration_ms: int
    error_toast_duration_ms: int
    toolbar_auto_hide_delay_ms: int
    upload_row_linger_ms: int
    editing_heartbeat_ms: int
    canvas_refit_debounce_ms: int
    signals_poll_interval_ms: int
    source_request_timeout_ms: int
    def __init__(self, deployment_poll_interval_ms: _Optional[int] = ..., scenario_list_retry_backoff_ms: _Optional[_Iterable[int]] = ..., node_metrics_poll_interval_ms: _Optional[int] = ..., host_usage_poll_interval_ms: _Optional[int] = ..., autosave_debounce_ms: _Optional[int] = ..., undo_coalesce_window_ms: _Optional[int] = ..., copy_feedback_ms: _Optional[int] = ..., toast_duration_ms: _Optional[int] = ..., error_toast_duration_ms: _Optional[int] = ..., toolbar_auto_hide_delay_ms: _Optional[int] = ..., upload_row_linger_ms: _Optional[int] = ..., editing_heartbeat_ms: _Optional[int] = ..., canvas_refit_debounce_ms: _Optional[int] = ..., signals_poll_interval_ms: _Optional[int] = ..., source_request_timeout_ms: _Optional[int] = ...) -> None: ...

class SignalConfig(_message.Message):
    __slots__ = ("max_connections", "exchange_timeout", "start_margin", "start_timeout")
    MAX_CONNECTIONS_FIELD_NUMBER: _ClassVar[int]
    EXCHANGE_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    START_MARGIN_FIELD_NUMBER: _ClassVar[int]
    START_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    max_connections: int
    exchange_timeout: str
    start_margin: str
    start_timeout: str
    def __init__(self, max_connections: _Optional[int] = ..., exchange_timeout: _Optional[str] = ..., start_margin: _Optional[str] = ..., start_timeout: _Optional[str] = ...) -> None: ...

class CanConfig(_message.Message):
    __slots__ = ("default_bitrate", "tx_queue_frames", "restart")
    DEFAULT_BITRATE_FIELD_NUMBER: _ClassVar[int]
    TX_QUEUE_FRAMES_FIELD_NUMBER: _ClassVar[int]
    RESTART_FIELD_NUMBER: _ClassVar[int]
    default_bitrate: int
    tx_queue_frames: int
    restart: str
    def __init__(self, default_bitrate: _Optional[int] = ..., tx_queue_frames: _Optional[int] = ..., restart: _Optional[str] = ...) -> None: ...

class EthernetConfig(_message.Message):
    __slots__ = ("netem_limit",)
    NETEM_LIMIT_FIELD_NUMBER: _ClassVar[int]
    netem_limit: int
    def __init__(self, netem_limit: _Optional[int] = ...) -> None: ...

class VcsConfig(_message.Message):
    __slots__ = ("author_name", "author_email", "import_max_bytes", "import_max_objects", "subtree_max_files", "subtree_max_file_bytes", "subtree_max_bytes", "subtree_max_path_bytes", "branch_name_max_bytes", "diff_max_bytes", "diff_max_file_bytes", "operation_timeout", "preparation_ttl", "preparation_max", "commit_message_max_bytes", "history_page_size", "local_repository_roots", "recovery_dir")
    AUTHOR_NAME_FIELD_NUMBER: _ClassVar[int]
    AUTHOR_EMAIL_FIELD_NUMBER: _ClassVar[int]
    IMPORT_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    IMPORT_MAX_OBJECTS_FIELD_NUMBER: _ClassVar[int]
    SUBTREE_MAX_FILES_FIELD_NUMBER: _ClassVar[int]
    SUBTREE_MAX_FILE_BYTES_FIELD_NUMBER: _ClassVar[int]
    SUBTREE_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    SUBTREE_MAX_PATH_BYTES_FIELD_NUMBER: _ClassVar[int]
    BRANCH_NAME_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    DIFF_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    DIFF_MAX_FILE_BYTES_FIELD_NUMBER: _ClassVar[int]
    OPERATION_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    PREPARATION_TTL_FIELD_NUMBER: _ClassVar[int]
    PREPARATION_MAX_FIELD_NUMBER: _ClassVar[int]
    COMMIT_MESSAGE_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    HISTORY_PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    LOCAL_REPOSITORY_ROOTS_FIELD_NUMBER: _ClassVar[int]
    RECOVERY_DIR_FIELD_NUMBER: _ClassVar[int]
    author_name: str
    author_email: str
    import_max_bytes: int
    import_max_objects: int
    subtree_max_files: int
    subtree_max_file_bytes: int
    subtree_max_bytes: int
    subtree_max_path_bytes: int
    branch_name_max_bytes: int
    diff_max_bytes: int
    diff_max_file_bytes: int
    operation_timeout: str
    preparation_ttl: str
    preparation_max: int
    commit_message_max_bytes: int
    history_page_size: int
    local_repository_roots: _containers.RepeatedScalarFieldContainer[str]
    recovery_dir: str
    def __init__(self, author_name: _Optional[str] = ..., author_email: _Optional[str] = ..., import_max_bytes: _Optional[int] = ..., import_max_objects: _Optional[int] = ..., subtree_max_files: _Optional[int] = ..., subtree_max_file_bytes: _Optional[int] = ..., subtree_max_bytes: _Optional[int] = ..., subtree_max_path_bytes: _Optional[int] = ..., branch_name_max_bytes: _Optional[int] = ..., diff_max_bytes: _Optional[int] = ..., diff_max_file_bytes: _Optional[int] = ..., operation_timeout: _Optional[str] = ..., preparation_ttl: _Optional[str] = ..., preparation_max: _Optional[int] = ..., commit_message_max_bytes: _Optional[int] = ..., history_page_size: _Optional[int] = ..., local_repository_roots: _Optional[_Iterable[str]] = ..., recovery_dir: _Optional[str] = ...) -> None: ...

class EditingConfig(_message.Message):
    __slots__ = ("unreachable_after",)
    UNREACHABLE_AFTER_FIELD_NUMBER: _ClassVar[int]
    unreachable_after: str
    def __init__(self, unreachable_after: _Optional[str] = ...) -> None: ...

class GithubConfig(_message.Message):
    __slots__ = ("enabled", "request_timeout", "max_response_bytes", "retry_limit", "retry_backoff", "refresh_margin", "refresh_retry_limit", "session_idle_timeout", "session_max_lifetime", "max_sessions", "session_poll_interval", "attempt_poll_interval", "fetch_max_bytes", "fetch_max_objects", "object_max_bytes", "push_max_bytes", "listing_max_bytes", "remote_operation_timeout", "remote_stale_after", "remote_message_max_bytes", "pull_request_page_size", "pull_request_max_pages", "pull_request_response_max_bytes", "pull_request_max_files", "pull_request_diff_max_bytes", "pull_request_title_max_bytes", "pull_request_body_max_bytes", "pull_request_rename_similarity", "pull_request_rename_limit", "client_id", "app_slug", "use_environment_proxy")
    ENABLED_FIELD_NUMBER: _ClassVar[int]
    REQUEST_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    MAX_RESPONSE_BYTES_FIELD_NUMBER: _ClassVar[int]
    RETRY_LIMIT_FIELD_NUMBER: _ClassVar[int]
    RETRY_BACKOFF_FIELD_NUMBER: _ClassVar[int]
    REFRESH_MARGIN_FIELD_NUMBER: _ClassVar[int]
    REFRESH_RETRY_LIMIT_FIELD_NUMBER: _ClassVar[int]
    SESSION_IDLE_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    SESSION_MAX_LIFETIME_FIELD_NUMBER: _ClassVar[int]
    MAX_SESSIONS_FIELD_NUMBER: _ClassVar[int]
    SESSION_POLL_INTERVAL_FIELD_NUMBER: _ClassVar[int]
    ATTEMPT_POLL_INTERVAL_FIELD_NUMBER: _ClassVar[int]
    FETCH_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    FETCH_MAX_OBJECTS_FIELD_NUMBER: _ClassVar[int]
    OBJECT_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    PUSH_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    LISTING_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    REMOTE_OPERATION_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    REMOTE_STALE_AFTER_FIELD_NUMBER: _ClassVar[int]
    REMOTE_MESSAGE_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    PULL_REQUEST_PAGE_SIZE_FIELD_NUMBER: _ClassVar[int]
    PULL_REQUEST_MAX_PAGES_FIELD_NUMBER: _ClassVar[int]
    PULL_REQUEST_RESPONSE_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    PULL_REQUEST_MAX_FILES_FIELD_NUMBER: _ClassVar[int]
    PULL_REQUEST_DIFF_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    PULL_REQUEST_TITLE_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    PULL_REQUEST_BODY_MAX_BYTES_FIELD_NUMBER: _ClassVar[int]
    PULL_REQUEST_RENAME_SIMILARITY_FIELD_NUMBER: _ClassVar[int]
    PULL_REQUEST_RENAME_LIMIT_FIELD_NUMBER: _ClassVar[int]
    CLIENT_ID_FIELD_NUMBER: _ClassVar[int]
    APP_SLUG_FIELD_NUMBER: _ClassVar[int]
    USE_ENVIRONMENT_PROXY_FIELD_NUMBER: _ClassVar[int]
    enabled: bool
    request_timeout: str
    max_response_bytes: int
    retry_limit: int
    retry_backoff: str
    refresh_margin: str
    refresh_retry_limit: int
    session_idle_timeout: str
    session_max_lifetime: str
    max_sessions: int
    session_poll_interval: str
    attempt_poll_interval: str
    fetch_max_bytes: int
    fetch_max_objects: int
    object_max_bytes: int
    push_max_bytes: int
    listing_max_bytes: int
    remote_operation_timeout: str
    remote_stale_after: str
    remote_message_max_bytes: int
    pull_request_page_size: int
    pull_request_max_pages: int
    pull_request_response_max_bytes: int
    pull_request_max_files: int
    pull_request_diff_max_bytes: int
    pull_request_title_max_bytes: int
    pull_request_body_max_bytes: int
    pull_request_rename_similarity: int
    pull_request_rename_limit: int
    client_id: str
    app_slug: str
    use_environment_proxy: bool
    def __init__(self, enabled: _Optional[bool] = ..., request_timeout: _Optional[str] = ..., max_response_bytes: _Optional[int] = ..., retry_limit: _Optional[int] = ..., retry_backoff: _Optional[str] = ..., refresh_margin: _Optional[str] = ..., refresh_retry_limit: _Optional[int] = ..., session_idle_timeout: _Optional[str] = ..., session_max_lifetime: _Optional[str] = ..., max_sessions: _Optional[int] = ..., session_poll_interval: _Optional[str] = ..., attempt_poll_interval: _Optional[str] = ..., fetch_max_bytes: _Optional[int] = ..., fetch_max_objects: _Optional[int] = ..., object_max_bytes: _Optional[int] = ..., push_max_bytes: _Optional[int] = ..., listing_max_bytes: _Optional[int] = ..., remote_operation_timeout: _Optional[str] = ..., remote_stale_after: _Optional[str] = ..., remote_message_max_bytes: _Optional[int] = ..., pull_request_page_size: _Optional[int] = ..., pull_request_max_pages: _Optional[int] = ..., pull_request_response_max_bytes: _Optional[int] = ..., pull_request_max_files: _Optional[int] = ..., pull_request_diff_max_bytes: _Optional[int] = ..., pull_request_title_max_bytes: _Optional[int] = ..., pull_request_body_max_bytes: _Optional[int] = ..., pull_request_rename_similarity: _Optional[int] = ..., pull_request_rename_limit: _Optional[int] = ..., client_id: _Optional[str] = ..., app_slug: _Optional[str] = ..., use_environment_proxy: _Optional[bool] = ...) -> None: ...

class ObserverConfig(_message.Message):
    __slots__ = ("chunk_bytes", "max_run_bytes", "signal_sample_interval", "actor_workspace", "media_queue_records", "model_proxy")
    CHUNK_BYTES_FIELD_NUMBER: _ClassVar[int]
    MAX_RUN_BYTES_FIELD_NUMBER: _ClassVar[int]
    SIGNAL_SAMPLE_INTERVAL_FIELD_NUMBER: _ClassVar[int]
    ACTOR_WORKSPACE_FIELD_NUMBER: _ClassVar[int]
    MEDIA_QUEUE_RECORDS_FIELD_NUMBER: _ClassVar[int]
    MODEL_PROXY_FIELD_NUMBER: _ClassVar[int]
    chunk_bytes: int
    max_run_bytes: int
    signal_sample_interval: str
    actor_workspace: str
    media_queue_records: int
    model_proxy: ModelProxyConfig
    def __init__(self, chunk_bytes: _Optional[int] = ..., max_run_bytes: _Optional[int] = ..., signal_sample_interval: _Optional[str] = ..., actor_workspace: _Optional[str] = ..., media_queue_records: _Optional[int] = ..., model_proxy: _Optional[_Union[ModelProxyConfig, _Mapping]] = ...) -> None: ...

class ModelProxyConfig(_message.Message):
    __slots__ = ("enabled", "read_header_timeout", "read_timeout", "idle_timeout", "failover_errors", "max_request_bytes", "watch_buffer_events", "listen", "allowed_paths")
    ENABLED_FIELD_NUMBER: _ClassVar[int]
    READ_HEADER_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    READ_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    IDLE_TIMEOUT_FIELD_NUMBER: _ClassVar[int]
    FAILOVER_ERRORS_FIELD_NUMBER: _ClassVar[int]
    MAX_REQUEST_BYTES_FIELD_NUMBER: _ClassVar[int]
    WATCH_BUFFER_EVENTS_FIELD_NUMBER: _ClassVar[int]
    LISTEN_FIELD_NUMBER: _ClassVar[int]
    ALLOWED_PATHS_FIELD_NUMBER: _ClassVar[int]
    enabled: bool
    read_header_timeout: str
    read_timeout: str
    idle_timeout: str
    failover_errors: int
    max_request_bytes: int
    watch_buffer_events: int
    listen: str
    allowed_paths: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, enabled: _Optional[bool] = ..., read_header_timeout: _Optional[str] = ..., read_timeout: _Optional[str] = ..., idle_timeout: _Optional[str] = ..., failover_errors: _Optional[int] = ..., max_request_bytes: _Optional[int] = ..., watch_buffer_events: _Optional[int] = ..., listen: _Optional[str] = ..., allowed_paths: _Optional[_Iterable[str]] = ...) -> None: ...
