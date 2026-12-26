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

class ProblemSeverity(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PROBLEM_SEVERITY_UNSPECIFIED: _ClassVar[ProblemSeverity]
    PROBLEM_SEVERITY_ERROR: _ClassVar[ProblemSeverity]
    PROBLEM_SEVERITY_WARNING: _ClassVar[ProblemSeverity]

class ProblemTargetKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PROBLEM_TARGET_KIND_UNSPECIFIED: _ClassVar[ProblemTargetKind]
    PROBLEM_TARGET_KIND_NODE: _ClassVar[ProblemTargetKind]
    PROBLEM_TARGET_KIND_BUS: _ClassVar[ProblemTargetKind]

class Phase(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PHASE_UNSPECIFIED: _ClassVar[Phase]
    PHASE_STARTING: _ClassVar[Phase]
    PHASE_RUNNING: _ClassVar[Phase]
    PHASE_PAUSED: _ClassVar[Phase]
    PHASE_STOPPING: _ClassVar[Phase]
    PHASE_STOPPED: _ClassVar[Phase]
    PHASE_FAILED: _ClassVar[Phase]

class EventLevel(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    EVENT_LEVEL_UNSPECIFIED: _ClassVar[EventLevel]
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
PROBLEM_SEVERITY_UNSPECIFIED: ProblemSeverity
PROBLEM_SEVERITY_ERROR: ProblemSeverity
PROBLEM_SEVERITY_WARNING: ProblemSeverity
PROBLEM_TARGET_KIND_UNSPECIFIED: ProblemTargetKind
PROBLEM_TARGET_KIND_NODE: ProblemTargetKind
PROBLEM_TARGET_KIND_BUS: ProblemTargetKind
PHASE_UNSPECIFIED: Phase
PHASE_STARTING: Phase
PHASE_RUNNING: Phase
PHASE_PAUSED: Phase
PHASE_STOPPING: Phase
PHASE_STOPPED: Phase
PHASE_FAILED: Phase
EVENT_LEVEL_UNSPECIFIED: EventLevel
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
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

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
    __slots__ = ("code", "target", "section", "message", "remedy", "severity")
    CODE_FIELD_NUMBER: _ClassVar[int]
    TARGET_FIELD_NUMBER: _ClassVar[int]
    SECTION_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    REMEDY_FIELD_NUMBER: _ClassVar[int]
    SEVERITY_FIELD_NUMBER: _ClassVar[int]
    code: str
    target: ProblemTarget
    section: str
    message: str
    remedy: str
    severity: ProblemSeverity
    def __init__(self, code: _Optional[str] = ..., target: _Optional[_Union[ProblemTarget, _Mapping]] = ..., section: _Optional[str] = ..., message: _Optional[str] = ..., remedy: _Optional[str] = ..., severity: _Optional[_Union[ProblemSeverity, str]] = ...) -> None: ...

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

class ResetNodeRequest(_message.Message):
    __slots__ = ("scenario_id", "node")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    node: str
    def __init__(self, scenario_id: _Optional[str] = ..., node: _Optional[str] = ...) -> None: ...

class ResetNodeResponse(_message.Message):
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
    __slots__ = ("cpu_percent", "mem_bytes", "mem_limit_bytes", "online_cpus")
    CPU_PERCENT_FIELD_NUMBER: _ClassVar[int]
    MEM_BYTES_FIELD_NUMBER: _ClassVar[int]
    MEM_LIMIT_BYTES_FIELD_NUMBER: _ClassVar[int]
    ONLINE_CPUS_FIELD_NUMBER: _ClassVar[int]
    cpu_percent: float
    mem_bytes: int
    mem_limit_bytes: int
    online_cpus: int
    def __init__(self, cpu_percent: _Optional[float] = ..., mem_bytes: _Optional[int] = ..., mem_limit_bytes: _Optional[int] = ..., online_cpus: _Optional[int] = ...) -> None: ...

class ReadSignalsRequest(_message.Message):
    __slots__ = ("scenario_id", "signal_ids")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    SIGNAL_IDS_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    signal_ids: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, scenario_id: _Optional[str] = ..., signal_ids: _Optional[_Iterable[str]] = ...) -> None: ...

class ReadSignalsResponse(_message.Message):
    __slots__ = ("signals",)
    class SignalsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: SignalValue
        def __init__(self, key: _Optional[str] = ..., value: _Optional[_Union[SignalValue, _Mapping]] = ...) -> None: ...
    SIGNALS_FIELD_NUMBER: _ClassVar[int]
    signals: _containers.MessageMap[str, SignalValue]
    def __init__(self, signals: _Optional[_Mapping[str, SignalValue]] = ...) -> None: ...

class SignalValue(_message.Message):
    __slots__ = ("value", "seq", "writer")
    VALUE_FIELD_NUMBER: _ClassVar[int]
    SEQ_FIELD_NUMBER: _ClassVar[int]
    WRITER_FIELD_NUMBER: _ClassVar[int]
    value: float
    seq: int
    writer: str
    def __init__(self, value: _Optional[float] = ..., seq: _Optional[int] = ..., writer: _Optional[str] = ...) -> None: ...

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

class ListResponse(_message.Message):
    __slots__ = ("summaries",)
    SUMMARIES_FIELD_NUMBER: _ClassVar[int]
    summaries: _containers.RepeatedCompositeFieldContainer[Summary]
    def __init__(self, summaries: _Optional[_Iterable[_Union[Summary, _Mapping]]] = ...) -> None: ...

class Summary(_message.Message):
    __slots__ = ("id", "link_count", "name", "description", "icon", "revision", "github_repository", "node_types", "phase", "updated_at", "failure", "load_error")
    ID_FIELD_NUMBER: _ClassVar[int]
    LINK_COUNT_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    ICON_FIELD_NUMBER: _ClassVar[int]
    REVISION_FIELD_NUMBER: _ClassVar[int]
    GITHUB_REPOSITORY_FIELD_NUMBER: _ClassVar[int]
    NODE_TYPES_FIELD_NUMBER: _ClassVar[int]
    PHASE_FIELD_NUMBER: _ClassVar[int]
    UPDATED_AT_FIELD_NUMBER: _ClassVar[int]
    FAILURE_FIELD_NUMBER: _ClassVar[int]
    LOAD_ERROR_FIELD_NUMBER: _ClassVar[int]
    id: str
    link_count: int
    name: str
    description: str
    icon: str
    revision: str
    github_repository: _vcs_pb2.RemoteRepository
    node_types: _containers.RepeatedCompositeFieldContainer[NodeTypeCount]
    phase: Phase
    updated_at: _timestamp_pb2.Timestamp
    failure: str
    load_error: str
    def __init__(self, id: _Optional[str] = ..., link_count: _Optional[int] = ..., name: _Optional[str] = ..., description: _Optional[str] = ..., icon: _Optional[str] = ..., revision: _Optional[str] = ..., github_repository: _Optional[_Union[_vcs_pb2.RemoteRepository, _Mapping]] = ..., node_types: _Optional[_Iterable[_Union[NodeTypeCount, _Mapping]]] = ..., phase: _Optional[_Union[Phase, str]] = ..., updated_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., failure: _Optional[str] = ..., load_error: _Optional[str] = ...) -> None: ...

class NodeTypeCount(_message.Message):
    __slots__ = ("type", "category", "count")
    TYPE_FIELD_NUMBER: _ClassVar[int]
    CATEGORY_FIELD_NUMBER: _ClassVar[int]
    COUNT_FIELD_NUMBER: _ClassVar[int]
    type: str
    category: str
    count: int
    def __init__(self, type: _Optional[str] = ..., category: _Optional[str] = ..., count: _Optional[int] = ...) -> None: ...

class StatusResponse(_message.Message):
    __slots__ = ("phase", "failure", "run_id", "nodes", "pause_reason", "links")
    PHASE_FIELD_NUMBER: _ClassVar[int]
    FAILURE_FIELD_NUMBER: _ClassVar[int]
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    NODES_FIELD_NUMBER: _ClassVar[int]
    PAUSE_REASON_FIELD_NUMBER: _ClassVar[int]
    LINKS_FIELD_NUMBER: _ClassVar[int]
    phase: Phase
    failure: str
    run_id: str
    nodes: _containers.RepeatedCompositeFieldContainer[NodeStatus]
    pause_reason: str
    links: _containers.RepeatedCompositeFieldContainer[LinkState]
    def __init__(self, phase: _Optional[_Union[Phase, str]] = ..., failure: _Optional[str] = ..., run_id: _Optional[str] = ..., nodes: _Optional[_Iterable[_Union[NodeStatus, _Mapping]]] = ..., pause_reason: _Optional[str] = ..., links: _Optional[_Iterable[_Union[LinkState, _Mapping]]] = ...) -> None: ...

class LinkState(_message.Message):
    __slots__ = ("deployed", "current")
    DEPLOYED_FIELD_NUMBER: _ClassVar[int]
    CURRENT_FIELD_NUMBER: _ClassVar[int]
    deployed: _topology_pb2.Link
    current: _topology_pb2.Link
    def __init__(self, deployed: _Optional[_Union[_topology_pb2.Link, _Mapping]] = ..., current: _Optional[_Union[_topology_pb2.Link, _Mapping]] = ...) -> None: ...

class NodeStatus(_message.Message):
    __slots__ = ("name", "image", "state", "exit_code", "ip", "health", "uptime_seconds")
    NAME_FIELD_NUMBER: _ClassVar[int]
    IMAGE_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    EXIT_CODE_FIELD_NUMBER: _ClassVar[int]
    IP_FIELD_NUMBER: _ClassVar[int]
    HEALTH_FIELD_NUMBER: _ClassVar[int]
    UPTIME_SECONDS_FIELD_NUMBER: _ClassVar[int]
    name: str
    image: str
    state: str
    exit_code: int
    ip: str
    health: str
    uptime_seconds: int
    def __init__(self, name: _Optional[str] = ..., image: _Optional[str] = ..., state: _Optional[str] = ..., exit_code: _Optional[int] = ..., ip: _Optional[str] = ..., health: _Optional[str] = ..., uptime_seconds: _Optional[int] = ...) -> None: ...

class Event(_message.Message):
    __slots__ = ("time", "level", "component", "message", "attrs")
    TIME_FIELD_NUMBER: _ClassVar[int]
    LEVEL_FIELD_NUMBER: _ClassVar[int]
    COMPONENT_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    ATTRS_FIELD_NUMBER: _ClassVar[int]
    time: _timestamp_pb2.Timestamp
    level: EventLevel
    component: str
    message: str
    attrs: _containers.RepeatedCompositeFieldContainer[EventAttr]
    def __init__(self, time: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., level: _Optional[_Union[EventLevel, str]] = ..., component: _Optional[str] = ..., message: _Optional[str] = ..., attrs: _Optional[_Iterable[_Union[EventAttr, _Mapping]]] = ...) -> None: ...

class EventAttr(_message.Message):
    __slots__ = ("key", "value")
    KEY_FIELD_NUMBER: _ClassVar[int]
    VALUE_FIELD_NUMBER: _ClassVar[int]
    key: str
    value: str
    def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...

class LogsResponse(_message.Message):
    __slots__ = ("chunk",)
    CHUNK_FIELD_NUMBER: _ClassVar[int]
    chunk: bytes
    def __init__(self, chunk: _Optional[bytes] = ...) -> None: ...

class DependencyUnavailable(_message.Message):
    __slots__ = ("dependency",)
    DEPENDENCY_FIELD_NUMBER: _ClassVar[int]
    dependency: Dependency
    def __init__(self, dependency: _Optional[_Union[Dependency, str]] = ...) -> None: ...

class ListDockerResourcesRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListDockerResourcesResponse(_message.Message):
    __slots__ = ("containers", "images", "volumes", "networks", "build_cache_records", "container_space", "image_space", "volume_space", "build_cache_space")
    CONTAINERS_FIELD_NUMBER: _ClassVar[int]
    IMAGES_FIELD_NUMBER: _ClassVar[int]
    VOLUMES_FIELD_NUMBER: _ClassVar[int]
    NETWORKS_FIELD_NUMBER: _ClassVar[int]
    BUILD_CACHE_RECORDS_FIELD_NUMBER: _ClassVar[int]
    CONTAINER_SPACE_FIELD_NUMBER: _ClassVar[int]
    IMAGE_SPACE_FIELD_NUMBER: _ClassVar[int]
    VOLUME_SPACE_FIELD_NUMBER: _ClassVar[int]
    BUILD_CACHE_SPACE_FIELD_NUMBER: _ClassVar[int]
    containers: _containers.RepeatedCompositeFieldContainer[DockerContainerInfo]
    images: _containers.RepeatedCompositeFieldContainer[DockerImageInfo]
    volumes: _containers.RepeatedCompositeFieldContainer[DockerVolumeInfo]
    networks: _containers.RepeatedCompositeFieldContainer[DockerNetworkInfo]
    build_cache_records: int
    container_space: DockerSpace
    image_space: DockerSpace
    volume_space: DockerSpace
    build_cache_space: DockerSpace
    def __init__(self, containers: _Optional[_Iterable[_Union[DockerContainerInfo, _Mapping]]] = ..., images: _Optional[_Iterable[_Union[DockerImageInfo, _Mapping]]] = ..., volumes: _Optional[_Iterable[_Union[DockerVolumeInfo, _Mapping]]] = ..., networks: _Optional[_Iterable[_Union[DockerNetworkInfo, _Mapping]]] = ..., build_cache_records: _Optional[int] = ..., container_space: _Optional[_Union[DockerSpace, _Mapping]] = ..., image_space: _Optional[_Union[DockerSpace, _Mapping]] = ..., volume_space: _Optional[_Union[DockerSpace, _Mapping]] = ..., build_cache_space: _Optional[_Union[DockerSpace, _Mapping]] = ...) -> None: ...

class DockerSpace(_message.Message):
    __slots__ = ("size_bytes", "reclaimable_bytes")
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    RECLAIMABLE_BYTES_FIELD_NUMBER: _ClassVar[int]
    size_bytes: int
    reclaimable_bytes: int
    def __init__(self, size_bytes: _Optional[int] = ..., reclaimable_bytes: _Optional[int] = ...) -> None: ...

class DockerContainerInfo(_message.Message):
    __slots__ = ("id", "name", "image", "state", "status", "created_at", "is_heracles", "size_bytes", "scenario_id", "node")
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
    def __init__(self, id: _Optional[str] = ..., name: _Optional[str] = ..., image: _Optional[str] = ..., state: _Optional[str] = ..., status: _Optional[str] = ..., created_at: _Optional[int] = ..., is_heracles: _Optional[bool] = ..., size_bytes: _Optional[int] = ..., scenario_id: _Optional[str] = ..., node: _Optional[str] = ...) -> None: ...

class DockerImageInfo(_message.Message):
    __slots__ = ("id", "tags", "size_bytes", "created_at", "is_heracles", "in_use")
    ID_FIELD_NUMBER: _ClassVar[int]
    TAGS_FIELD_NUMBER: _ClassVar[int]
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    CREATED_AT_FIELD_NUMBER: _ClassVar[int]
    IS_HERACLES_FIELD_NUMBER: _ClassVar[int]
    IN_USE_FIELD_NUMBER: _ClassVar[int]
    id: str
    tags: _containers.RepeatedScalarFieldContainer[str]
    size_bytes: int
    created_at: int
    is_heracles: bool
    in_use: bool
    def __init__(self, id: _Optional[str] = ..., tags: _Optional[_Iterable[str]] = ..., size_bytes: _Optional[int] = ..., created_at: _Optional[int] = ..., is_heracles: _Optional[bool] = ..., in_use: _Optional[bool] = ...) -> None: ...

class DockerVolumeInfo(_message.Message):
    __slots__ = ("name", "driver", "size_bytes", "in_use")
    NAME_FIELD_NUMBER: _ClassVar[int]
    DRIVER_FIELD_NUMBER: _ClassVar[int]
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    IN_USE_FIELD_NUMBER: _ClassVar[int]
    name: str
    driver: str
    size_bytes: int
    in_use: bool
    def __init__(self, name: _Optional[str] = ..., driver: _Optional[str] = ..., size_bytes: _Optional[int] = ..., in_use: _Optional[bool] = ...) -> None: ...

class DockerNetworkInfo(_message.Message):
    __slots__ = ("id", "name", "driver", "builtin", "is_heracles", "scenario_id", "in_use")
    ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    DRIVER_FIELD_NUMBER: _ClassVar[int]
    BUILTIN_FIELD_NUMBER: _ClassVar[int]
    IS_HERACLES_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    IN_USE_FIELD_NUMBER: _ClassVar[int]
    id: str
    name: str
    driver: str
    builtin: bool
    is_heracles: bool
    scenario_id: str
    in_use: bool
    def __init__(self, id: _Optional[str] = ..., name: _Optional[str] = ..., driver: _Optional[str] = ..., builtin: _Optional[bool] = ..., is_heracles: _Optional[bool] = ..., scenario_id: _Optional[str] = ..., in_use: _Optional[bool] = ...) -> None: ...

class PruneDockerRequest(_message.Message):
    __slots__ = ("kind",)
    KIND_FIELD_NUMBER: _ClassVar[int]
    kind: DockerResourceKind
    def __init__(self, kind: _Optional[_Union[DockerResourceKind, str]] = ...) -> None: ...

class PruneDockerResponse(_message.Message):
    __slots__ = ("space_reclaimed_bytes", "deleted")
    SPACE_RECLAIMED_BYTES_FIELD_NUMBER: _ClassVar[int]
    DELETED_FIELD_NUMBER: _ClassVar[int]
    space_reclaimed_bytes: int
    deleted: int
    def __init__(self, space_reclaimed_bytes: _Optional[int] = ..., deleted: _Optional[int] = ...) -> None: ...

class RemoveDockerResourceRequest(_message.Message):
    __slots__ = ("kind", "id")
    KIND_FIELD_NUMBER: _ClassVar[int]
    ID_FIELD_NUMBER: _ClassVar[int]
    kind: DockerResourceKind
    id: str
    def __init__(self, kind: _Optional[_Union[DockerResourceKind, str]] = ..., id: _Optional[str] = ...) -> None: ...

class RemoveDockerResourceResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListObservedRunsRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class ListObservedRunsResponse(_message.Message):
    __slots__ = ("runs",)
    RUNS_FIELD_NUMBER: _ClassVar[int]
    runs: _containers.RepeatedCompositeFieldContainer[ObservedRun]
    def __init__(self, runs: _Optional[_Iterable[_Union[ObservedRun, _Mapping]]] = ...) -> None: ...

class ObservedRun(_message.Message):
    __slots__ = ("scenario_id", "run_id", "load_error", "started", "closed", "close_reason", "in_progress", "notes", "size_bytes", "format_version", "node_exits", "conditioning_changes", "source", "start", "node_actions", "pauses")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    LOAD_ERROR_FIELD_NUMBER: _ClassVar[int]
    STARTED_FIELD_NUMBER: _ClassVar[int]
    CLOSED_FIELD_NUMBER: _ClassVar[int]
    CLOSE_REASON_FIELD_NUMBER: _ClassVar[int]
    IN_PROGRESS_FIELD_NUMBER: _ClassVar[int]
    NOTES_FIELD_NUMBER: _ClassVar[int]
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    FORMAT_VERSION_FIELD_NUMBER: _ClassVar[int]
    NODE_EXITS_FIELD_NUMBER: _ClassVar[int]
    CONDITIONING_CHANGES_FIELD_NUMBER: _ClassVar[int]
    SOURCE_FIELD_NUMBER: _ClassVar[int]
    START_FIELD_NUMBER: _ClassVar[int]
    NODE_ACTIONS_FIELD_NUMBER: _ClassVar[int]
    PAUSES_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    run_id: str
    load_error: str
    started: _timestamp_pb2.Timestamp
    closed: _timestamp_pb2.Timestamp
    close_reason: str
    in_progress: bool
    notes: _containers.RepeatedScalarFieldContainer[str]
    size_bytes: int
    format_version: int
    node_exits: _containers.RepeatedCompositeFieldContainer[NodeExit]
    conditioning_changes: _containers.RepeatedCompositeFieldContainer[ConditioningChange]
    source: ObservedSource
    start: ObservedStart
    node_actions: _containers.RepeatedCompositeFieldContainer[NodeAction]
    pauses: _containers.RepeatedCompositeFieldContainer[PauseInterval]
    def __init__(self, scenario_id: _Optional[str] = ..., run_id: _Optional[str] = ..., load_error: _Optional[str] = ..., started: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., closed: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., close_reason: _Optional[str] = ..., in_progress: _Optional[bool] = ..., notes: _Optional[_Iterable[str]] = ..., size_bytes: _Optional[int] = ..., format_version: _Optional[int] = ..., node_exits: _Optional[_Iterable[_Union[NodeExit, _Mapping]]] = ..., conditioning_changes: _Optional[_Iterable[_Union[ConditioningChange, _Mapping]]] = ..., source: _Optional[_Union[ObservedSource, _Mapping]] = ..., start: _Optional[_Union[ObservedStart, _Mapping]] = ..., node_actions: _Optional[_Iterable[_Union[NodeAction, _Mapping]]] = ..., pauses: _Optional[_Iterable[_Union[PauseInterval, _Mapping]]] = ...) -> None: ...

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

class NodeAction(_message.Message):
    __slots__ = ("node", "action", "start", "end", "error")
    NODE_FIELD_NUMBER: _ClassVar[int]
    ACTION_FIELD_NUMBER: _ClassVar[int]
    START_FIELD_NUMBER: _ClassVar[int]
    END_FIELD_NUMBER: _ClassVar[int]
    ERROR_FIELD_NUMBER: _ClassVar[int]
    node: str
    action: str
    start: _timestamp_pb2.Timestamp
    end: _timestamp_pb2.Timestamp
    error: str
    def __init__(self, node: _Optional[str] = ..., action: _Optional[str] = ..., start: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., end: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., error: _Optional[str] = ...) -> None: ...

class PauseInterval(_message.Message):
    __slots__ = ("start", "end", "error", "reason")
    START_FIELD_NUMBER: _ClassVar[int]
    END_FIELD_NUMBER: _ClassVar[int]
    ERROR_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    start: _timestamp_pb2.Timestamp
    end: _timestamp_pb2.Timestamp
    error: str
    reason: str
    def __init__(self, start: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., end: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., error: _Optional[str] = ..., reason: _Optional[str] = ...) -> None: ...

class GetObservedRunRequest(_message.Message):
    __slots__ = ("scenario_id", "run_id")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    run_id: str
    def __init__(self, scenario_id: _Optional[str] = ..., run_id: _Optional[str] = ...) -> None: ...

class GetObservedRunResponse(_message.Message):
    __slots__ = ("run", "files")
    RUN_FIELD_NUMBER: _ClassVar[int]
    FILES_FIELD_NUMBER: _ClassVar[int]
    run: ObservedRun
    files: _containers.RepeatedCompositeFieldContainer[ObservedFile]
    def __init__(self, run: _Optional[_Union[ObservedRun, _Mapping]] = ..., files: _Optional[_Iterable[_Union[ObservedFile, _Mapping]]] = ...) -> None: ...

class ObservedFile(_message.Message):
    __slots__ = ("path", "size_bytes")
    PATH_FIELD_NUMBER: _ClassVar[int]
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    path: str
    size_bytes: int
    def __init__(self, path: _Optional[str] = ..., size_bytes: _Optional[int] = ...) -> None: ...

class DownloadObservedFileRequest(_message.Message):
    __slots__ = ("scenario_id", "run_id", "path", "offset")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    OFFSET_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    run_id: str
    path: str
    offset: int
    def __init__(self, scenario_id: _Optional[str] = ..., run_id: _Optional[str] = ..., path: _Optional[str] = ..., offset: _Optional[int] = ...) -> None: ...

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
    __slots__ = ("runs",)
    RUNS_FIELD_NUMBER: _ClassVar[int]
    runs: _containers.RepeatedCompositeFieldContainer[ObservedRunRef]
    def __init__(self, runs: _Optional[_Iterable[_Union[ObservedRunRef, _Mapping]]] = ...) -> None: ...

class DeleteObservedRunsResponse(_message.Message):
    __slots__ = ("space_reclaimed_bytes",)
    SPACE_RECLAIMED_BYTES_FIELD_NUMBER: _ClassVar[int]
    space_reclaimed_bytes: int
    def __init__(self, space_reclaimed_bytes: _Optional[int] = ...) -> None: ...

class DownloadDeployLogRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class GetConfigRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class GetConfigResponse(_message.Message):
    __slots__ = ("config",)
    CONFIG_FIELD_NUMBER: _ClassVar[int]
    config: ConfigView
    def __init__(self, config: _Optional[_Union[ConfigView, _Mapping]] = ...) -> None: ...

class ConfigView(_message.Message):
    __slots__ = ("saved", "running", "build_args")
    SAVED_FIELD_NUMBER: _ClassVar[int]
    RUNNING_FIELD_NUMBER: _ClassVar[int]
    BUILD_ARGS_FIELD_NUMBER: _ClassVar[int]
    saved: AppConfig
    running: AppConfig
    build_args: _containers.RepeatedCompositeFieldContainer[FrameworkImageBuildArgs]
    def __init__(self, saved: _Optional[_Union[AppConfig, _Mapping]] = ..., running: _Optional[_Union[AppConfig, _Mapping]] = ..., build_args: _Optional[_Iterable[_Union[FrameworkImageBuildArgs, _Mapping]]] = ...) -> None: ...

class AppConfig(_message.Message):
    __slots__ = ("values", "lists")
    class ValuesEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    class ListsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: ConfigList
        def __init__(self, key: _Optional[str] = ..., value: _Optional[_Union[ConfigList, _Mapping]] = ...) -> None: ...
    VALUES_FIELD_NUMBER: _ClassVar[int]
    LISTS_FIELD_NUMBER: _ClassVar[int]
    values: _containers.ScalarMap[str, str]
    lists: _containers.MessageMap[str, ConfigList]
    def __init__(self, values: _Optional[_Mapping[str, str]] = ..., lists: _Optional[_Mapping[str, ConfigList]] = ...) -> None: ...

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
    config: ConfigView
    def __init__(self, config: _Optional[_Union[ConfigView, _Mapping]] = ...) -> None: ...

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
    __slots__ = ("name", "default_value")
    NAME_FIELD_NUMBER: _ClassVar[int]
    DEFAULT_VALUE_FIELD_NUMBER: _ClassVar[int]
    name: str
    default_value: str
    def __init__(self, name: _Optional[str] = ..., default_value: _Optional[str] = ...) -> None: ...
