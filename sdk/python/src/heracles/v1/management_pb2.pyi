import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from heracles.v1 import topology_pb2 as _topology_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class ScenarioSourcePart(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    SCENARIO_SOURCE_PART_UNSPECIFIED: _ClassVar[ScenarioSourcePart]
    SCENARIO_SOURCE_PART_DESCRIPTOR: _ClassVar[ScenarioSourcePart]
    SCENARIO_SOURCE_PART_FILES: _ClassVar[ScenarioSourcePart]
    SCENARIO_SOURCE_PART_NODE_TYPES: _ClassVar[ScenarioSourcePart]
    SCENARIO_SOURCE_PART_OTHER: _ClassVar[ScenarioSourcePart]

class PackageEcosystem(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PACKAGE_ECOSYSTEM_UNSPECIFIED: _ClassVar[PackageEcosystem]
    PACKAGE_ECOSYSTEM_APT: _ClassVar[PackageEcosystem]
    PACKAGE_ECOSYSTEM_PIP: _ClassVar[PackageEcosystem]

class VMImageFormat(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    VM_IMAGE_FORMAT_UNSPECIFIED: _ClassVar[VMImageFormat]
    VM_IMAGE_FORMAT_UNKNOWN: _ClassVar[VMImageFormat]
    VM_IMAGE_FORMAT_QCOW2: _ClassVar[VMImageFormat]
    VM_IMAGE_FORMAT_ELF: _ClassVar[VMImageFormat]
    VM_IMAGE_FORMAT_ISO: _ClassVar[VMImageFormat]
    VM_IMAGE_FORMAT_RAW: _ClassVar[VMImageFormat]
    VM_IMAGE_FORMAT_VMDK: _ClassVar[VMImageFormat]
    VM_IMAGE_FORMAT_VDI: _ClassVar[VMImageFormat]
    VM_IMAGE_FORMAT_VHDX: _ClassVar[VMImageFormat]
    VM_IMAGE_FORMAT_GZIP: _ClassVar[VMImageFormat]
    VM_IMAGE_FORMAT_XZ: _ClassVar[VMImageFormat]
    VM_IMAGE_FORMAT_ZSTD: _ClassVar[VMImageFormat]
    VM_IMAGE_FORMAT_LINUX_KERNEL: _ClassVar[VMImageFormat]

class VMImageRole(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    VM_IMAGE_ROLE_UNSPECIFIED: _ClassVar[VMImageRole]
    VM_IMAGE_ROLE_DISK: _ClassVar[VMImageRole]
    VM_IMAGE_ROLE_KERNEL: _ClassVar[VMImageRole]
    VM_IMAGE_ROLE_USB: _ClassVar[VMImageRole]

class VMImageFix(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    VM_IMAGE_FIX_UNSPECIFIED: _ClassVar[VMImageFix]
    VM_IMAGE_FIX_CONVERT: _ClassVar[VMImageFix]
    VM_IMAGE_FIX_FLATTEN: _ClassVar[VMImageFix]
    VM_IMAGE_FIX_DECOMPRESS: _ClassVar[VMImageFix]

class VMImageUserKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    VM_IMAGE_USER_KIND_UNSPECIFIED: _ClassVar[VMImageUserKind]
    VM_IMAGE_USER_KIND_NODE_TYPE: _ClassVar[VMImageUserKind]
    VM_IMAGE_USER_KIND_SCENARIO: _ClassVar[VMImageUserKind]

class SourceConflictReason(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    SOURCE_CONFLICT_REASON_UNSPECIFIED: _ClassVar[SourceConflictReason]
    SOURCE_CONFLICT_REASON_REVISION_REQUIRED: _ClassVar[SourceConflictReason]
    SOURCE_CONFLICT_REASON_STALE_REVISION: _ClassVar[SourceConflictReason]
    SOURCE_CONFLICT_REASON_SOURCE_UNSTABLE: _ClassVar[SourceConflictReason]
    SOURCE_CONFLICT_REASON_EXTERNAL_CHANGE: _ClassVar[SourceConflictReason]

class SignalDirection(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    SIGNAL_DIRECTION_UNSPECIFIED: _ClassVar[SignalDirection]
    SIGNAL_DIRECTION_INPUT: _ClassVar[SignalDirection]
    SIGNAL_DIRECTION_OUTPUT: _ClassVar[SignalDirection]
    SIGNAL_DIRECTION_MEMORY: _ClassVar[SignalDirection]
SCENARIO_SOURCE_PART_UNSPECIFIED: ScenarioSourcePart
SCENARIO_SOURCE_PART_DESCRIPTOR: ScenarioSourcePart
SCENARIO_SOURCE_PART_FILES: ScenarioSourcePart
SCENARIO_SOURCE_PART_NODE_TYPES: ScenarioSourcePart
SCENARIO_SOURCE_PART_OTHER: ScenarioSourcePart
PACKAGE_ECOSYSTEM_UNSPECIFIED: PackageEcosystem
PACKAGE_ECOSYSTEM_APT: PackageEcosystem
PACKAGE_ECOSYSTEM_PIP: PackageEcosystem
VM_IMAGE_FORMAT_UNSPECIFIED: VMImageFormat
VM_IMAGE_FORMAT_UNKNOWN: VMImageFormat
VM_IMAGE_FORMAT_QCOW2: VMImageFormat
VM_IMAGE_FORMAT_ELF: VMImageFormat
VM_IMAGE_FORMAT_ISO: VMImageFormat
VM_IMAGE_FORMAT_RAW: VMImageFormat
VM_IMAGE_FORMAT_VMDK: VMImageFormat
VM_IMAGE_FORMAT_VDI: VMImageFormat
VM_IMAGE_FORMAT_VHDX: VMImageFormat
VM_IMAGE_FORMAT_GZIP: VMImageFormat
VM_IMAGE_FORMAT_XZ: VMImageFormat
VM_IMAGE_FORMAT_ZSTD: VMImageFormat
VM_IMAGE_FORMAT_LINUX_KERNEL: VMImageFormat
VM_IMAGE_ROLE_UNSPECIFIED: VMImageRole
VM_IMAGE_ROLE_DISK: VMImageRole
VM_IMAGE_ROLE_KERNEL: VMImageRole
VM_IMAGE_ROLE_USB: VMImageRole
VM_IMAGE_FIX_UNSPECIFIED: VMImageFix
VM_IMAGE_FIX_CONVERT: VMImageFix
VM_IMAGE_FIX_FLATTEN: VMImageFix
VM_IMAGE_FIX_DECOMPRESS: VMImageFix
VM_IMAGE_USER_KIND_UNSPECIFIED: VMImageUserKind
VM_IMAGE_USER_KIND_NODE_TYPE: VMImageUserKind
VM_IMAGE_USER_KIND_SCENARIO: VMImageUserKind
SOURCE_CONFLICT_REASON_UNSPECIFIED: SourceConflictReason
SOURCE_CONFLICT_REASON_REVISION_REQUIRED: SourceConflictReason
SOURCE_CONFLICT_REASON_STALE_REVISION: SourceConflictReason
SOURCE_CONFLICT_REASON_SOURCE_UNSTABLE: SourceConflictReason
SOURCE_CONFLICT_REASON_EXTERNAL_CHANGE: SourceConflictReason
SIGNAL_DIRECTION_UNSPECIFIED: SignalDirection
SIGNAL_DIRECTION_INPUT: SignalDirection
SIGNAL_DIRECTION_OUTPUT: SignalDirection
SIGNAL_DIRECTION_MEMORY: SignalDirection

class ExportRequest(_message.Message):
    __slots__ = ("scenario_id", "include_secrets")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    INCLUDE_SECRETS_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    include_secrets: bool
    def __init__(self, scenario_id: _Optional[str] = ..., include_secrets: _Optional[bool] = ...) -> None: ...

class ExportResponse(_message.Message):
    __slots__ = ("chunk",)
    CHUNK_FIELD_NUMBER: _ClassVar[int]
    chunk: bytes
    def __init__(self, chunk: _Optional[bytes] = ...) -> None: ...

class BeginUploadRequest(_message.Message):
    __slots__ = ("scenario_import", "vm_image")
    SCENARIO_IMPORT_FIELD_NUMBER: _ClassVar[int]
    VM_IMAGE_FIELD_NUMBER: _ClassVar[int]
    scenario_import: ScenarioImportTarget
    vm_image: VMImageTarget
    def __init__(self, scenario_import: _Optional[_Union[ScenarioImportTarget, _Mapping]] = ..., vm_image: _Optional[_Union[VMImageTarget, _Mapping]] = ...) -> None: ...

class ScenarioImportTarget(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class VMImageTarget(_message.Message):
    __slots__ = ("name",)
    NAME_FIELD_NUMBER: _ClassVar[int]
    name: str
    def __init__(self, name: _Optional[str] = ...) -> None: ...

class BeginUploadResponse(_message.Message):
    __slots__ = ("upload_id", "chunk_bytes")
    UPLOAD_ID_FIELD_NUMBER: _ClassVar[int]
    CHUNK_BYTES_FIELD_NUMBER: _ClassVar[int]
    upload_id: str
    chunk_bytes: int
    def __init__(self, upload_id: _Optional[str] = ..., chunk_bytes: _Optional[int] = ...) -> None: ...

class AppendUploadRequest(_message.Message):
    __slots__ = ("upload_id", "offset", "chunk")
    UPLOAD_ID_FIELD_NUMBER: _ClassVar[int]
    OFFSET_FIELD_NUMBER: _ClassVar[int]
    CHUNK_FIELD_NUMBER: _ClassVar[int]
    upload_id: str
    offset: int
    chunk: bytes
    def __init__(self, upload_id: _Optional[str] = ..., offset: _Optional[int] = ..., chunk: _Optional[bytes] = ...) -> None: ...

class AppendUploadResponse(_message.Message):
    __slots__ = ("received_bytes",)
    RECEIVED_BYTES_FIELD_NUMBER: _ClassVar[int]
    received_bytes: int
    def __init__(self, received_bytes: _Optional[int] = ...) -> None: ...

class CommitUploadRequest(_message.Message):
    __slots__ = ("upload_id",)
    UPLOAD_ID_FIELD_NUMBER: _ClassVar[int]
    upload_id: str
    def __init__(self, upload_id: _Optional[str] = ...) -> None: ...

class CommitUploadResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class AbortUploadRequest(_message.Message):
    __slots__ = ("upload_id",)
    UPLOAD_ID_FIELD_NUMBER: _ClassVar[int]
    upload_id: str
    def __init__(self, upload_id: _Optional[str] = ...) -> None: ...

class AbortUploadResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class CreateScenarioRequest(_message.Message):
    __slots__ = ("scenario_id", "name", "description", "icon", "template")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    ICON_FIELD_NUMBER: _ClassVar[int]
    TEMPLATE_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    name: str
    description: str
    icon: str
    template: str
    def __init__(self, scenario_id: _Optional[str] = ..., name: _Optional[str] = ..., description: _Optional[str] = ..., icon: _Optional[str] = ..., template: _Optional[str] = ...) -> None: ...

class CreateScenarioResponse(_message.Message):
    __slots__ = ("revision",)
    REVISION_FIELD_NUMBER: _ClassVar[int]
    revision: str
    def __init__(self, revision: _Optional[str] = ...) -> None: ...

class DuplicateScenarioRequest(_message.Message):
    __slots__ = ("scenario_id", "expected_revision", "id", "name")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    expected_revision: str
    id: str
    name: str
    def __init__(self, scenario_id: _Optional[str] = ..., expected_revision: _Optional[str] = ..., id: _Optional[str] = ..., name: _Optional[str] = ...) -> None: ...

class DuplicateScenarioResponse(_message.Message):
    __slots__ = ("revision",)
    REVISION_FIELD_NUMBER: _ClassVar[int]
    revision: str
    def __init__(self, revision: _Optional[str] = ...) -> None: ...

class GetTopologyRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class PutTopologyRequest(_message.Message):
    __slots__ = ("scenario_id", "topology", "expected_revision")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    TOPOLOGY_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    topology: _topology_pb2.Topology
    expected_revision: str
    def __init__(self, scenario_id: _Optional[str] = ..., topology: _Optional[_Union[_topology_pb2.Topology, _Mapping]] = ..., expected_revision: _Optional[str] = ...) -> None: ...

class PutTopologyResponse(_message.Message):
    __slots__ = ("revision",)
    REVISION_FIELD_NUMBER: _ClassVar[int]
    revision: str
    def __init__(self, revision: _Optional[str] = ...) -> None: ...

class PreviewNetworkScriptRequest(_message.Message):
    __slots__ = ("network_device",)
    NETWORK_DEVICE_FIELD_NUMBER: _ClassVar[int]
    network_device: _topology_pb2.NetworkDeviceConfig
    def __init__(self, network_device: _Optional[_Union[_topology_pb2.NetworkDeviceConfig, _Mapping]] = ...) -> None: ...

class PreviewNetworkScriptResponse(_message.Message):
    __slots__ = ("script",)
    SCRIPT_FIELD_NUMBER: _ClassVar[int]
    script: str
    def __init__(self, script: _Optional[str] = ...) -> None: ...

class DeleteRequest(_message.Message):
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

class DeleteResponse(_message.Message):
    __slots__ = ("recovery",)
    RECOVERY_FIELD_NUMBER: _ClassVar[int]
    recovery: str
    def __init__(self, recovery: _Optional[str] = ...) -> None: ...

class ListTrashRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class TrashedScenario(_message.Message):
    __slots__ = ("name", "scenario_id", "deleted_at")
    NAME_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    DELETED_AT_FIELD_NUMBER: _ClassVar[int]
    name: str
    scenario_id: str
    deleted_at: _timestamp_pb2.Timestamp
    def __init__(self, name: _Optional[str] = ..., scenario_id: _Optional[str] = ..., deleted_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class ListTrashResponse(_message.Message):
    __slots__ = ("scenarios",)
    SCENARIOS_FIELD_NUMBER: _ClassVar[int]
    scenarios: _containers.RepeatedCompositeFieldContainer[TrashedScenario]
    def __init__(self, scenarios: _Optional[_Iterable[_Union[TrashedScenario, _Mapping]]] = ...) -> None: ...

class RestoreFromTrashRequest(_message.Message):
    __slots__ = ("name", "scenario_id")
    NAME_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    name: str
    scenario_id: str
    def __init__(self, name: _Optional[str] = ..., scenario_id: _Optional[str] = ...) -> None: ...

class RestoreFromTrashResponse(_message.Message):
    __slots__ = ("revision",)
    REVISION_FIELD_NUMBER: _ClassVar[int]
    revision: str
    def __init__(self, revision: _Optional[str] = ...) -> None: ...

class PurgeFromTrashRequest(_message.Message):
    __slots__ = ("name",)
    NAME_FIELD_NUMBER: _ClassVar[int]
    name: str
    def __init__(self, name: _Optional[str] = ...) -> None: ...

class PurgeFromTrashResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class UpdateMetadataRequest(_message.Message):
    __slots__ = ("scenario_id", "description", "icon", "expected_revision")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    ICON_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    description: str
    icon: str
    expected_revision: str
    def __init__(self, scenario_id: _Optional[str] = ..., description: _Optional[str] = ..., icon: _Optional[str] = ..., expected_revision: _Optional[str] = ...) -> None: ...

class UpdateMetadataResponse(_message.Message):
    __slots__ = ("revision",)
    REVISION_FIELD_NUMBER: _ClassVar[int]
    revision: str
    def __init__(self, revision: _Optional[str] = ...) -> None: ...

class ListNodeTypesRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class WatchScenarioRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class ScenarioChangedEvent(_message.Message):
    __slots__ = ("revision", "parts")
    REVISION_FIELD_NUMBER: _ClassVar[int]
    PARTS_FIELD_NUMBER: _ClassVar[int]
    revision: str
    parts: _containers.RepeatedScalarFieldContainer[ScenarioSourcePart]
    def __init__(self, revision: _Optional[str] = ..., parts: _Optional[_Iterable[_Union[ScenarioSourcePart, str]]] = ...) -> None: ...

class ListNodeTypesResponse(_message.Message):
    __slots__ = ("types",)
    TYPES_FIELD_NUMBER: _ClassVar[int]
    types: _containers.RepeatedCompositeFieldContainer[NodeType]
    def __init__(self, types: _Optional[_Iterable[_Union[NodeType, _Mapping]]] = ...) -> None: ...

class WatchNodeTypesRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class NodeTypeChangedEvent(_message.Message):
    __slots__ = ("type_id", "scenario_id")
    TYPE_ID_FIELD_NUMBER: _ClassVar[int]
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    type_id: str
    scenario_id: str
    def __init__(self, type_id: _Optional[str] = ..., scenario_id: _Optional[str] = ...) -> None: ...

class NodeType(_message.Message):
    __slots__ = ("id", "category", "node", "catalog", "revision")
    ID_FIELD_NUMBER: _ClassVar[int]
    CATEGORY_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    CATALOG_FIELD_NUMBER: _ClassVar[int]
    REVISION_FIELD_NUMBER: _ClassVar[int]
    id: str
    category: str
    node: _topology_pb2.Node
    catalog: PackageCatalog
    revision: str
    def __init__(self, id: _Optional[str] = ..., category: _Optional[str] = ..., node: _Optional[_Union[_topology_pb2.Node, _Mapping]] = ..., catalog: _Optional[_Union[PackageCatalog, _Mapping]] = ..., revision: _Optional[str] = ...) -> None: ...

class PackageCatalog(_message.Message):
    __slots__ = ("version", "categories", "entries")
    VERSION_FIELD_NUMBER: _ClassVar[int]
    CATEGORIES_FIELD_NUMBER: _ClassVar[int]
    ENTRIES_FIELD_NUMBER: _ClassVar[int]
    version: int
    categories: _containers.RepeatedCompositeFieldContainer[PackageCategory]
    entries: _containers.RepeatedCompositeFieldContainer[PackageEntry]
    def __init__(self, version: _Optional[int] = ..., categories: _Optional[_Iterable[_Union[PackageCategory, _Mapping]]] = ..., entries: _Optional[_Iterable[_Union[PackageEntry, _Mapping]]] = ...) -> None: ...

class PackageCategory(_message.Message):
    __slots__ = ("id", "label")
    ID_FIELD_NUMBER: _ClassVar[int]
    LABEL_FIELD_NUMBER: _ClassVar[int]
    id: str
    label: str
    def __init__(self, id: _Optional[str] = ..., label: _Optional[str] = ...) -> None: ...

class PackageEntry(_message.Message):
    __slots__ = ("name", "category", "ecosystem", "default", "requires_cap")
    NAME_FIELD_NUMBER: _ClassVar[int]
    CATEGORY_FIELD_NUMBER: _ClassVar[int]
    ECOSYSTEM_FIELD_NUMBER: _ClassVar[int]
    DEFAULT_FIELD_NUMBER: _ClassVar[int]
    REQUIRES_CAP_FIELD_NUMBER: _ClassVar[int]
    name: str
    category: str
    ecosystem: PackageEcosystem
    default: bool
    requires_cap: _containers.RepeatedScalarFieldContainer[_topology_pb2.Capability]
    def __init__(self, name: _Optional[str] = ..., category: _Optional[str] = ..., ecosystem: _Optional[_Union[PackageEcosystem, str]] = ..., default: _Optional[bool] = ..., requires_cap: _Optional[_Iterable[_Union[_topology_pb2.Capability, str]]] = ...) -> None: ...

class CreateNodeTypeRequest(_message.Message):
    __slots__ = ("id", "node")
    ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    id: str
    node: _topology_pb2.Node
    def __init__(self, id: _Optional[str] = ..., node: _Optional[_Union[_topology_pb2.Node, _Mapping]] = ...) -> None: ...

class CreateNodeTypeResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class UpdateNodeTypeRequest(_message.Message):
    __slots__ = ("id", "node", "expected_revision")
    ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    id: str
    node: _topology_pb2.Node
    expected_revision: str
    def __init__(self, id: _Optional[str] = ..., node: _Optional[_Union[_topology_pb2.Node, _Mapping]] = ..., expected_revision: _Optional[str] = ...) -> None: ...

class UpdateNodeTypeResponse(_message.Message):
    __slots__ = ("revision",)
    REVISION_FIELD_NUMBER: _ClassVar[int]
    revision: str
    def __init__(self, revision: _Optional[str] = ...) -> None: ...

class RenderNodeTypeRequest(_message.Message):
    __slots__ = ("id", "node")
    ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    id: str
    node: _topology_pb2.Node
    def __init__(self, id: _Optional[str] = ..., node: _Optional[_Union[_topology_pb2.Node, _Mapping]] = ...) -> None: ...

class RenderNodeTypeResponse(_message.Message):
    __slots__ = ("yaml",)
    YAML_FIELD_NUMBER: _ClassVar[int]
    yaml: str
    def __init__(self, yaml: _Optional[str] = ...) -> None: ...

class DeleteNodeTypeRequest(_message.Message):
    __slots__ = ("id", "expected_revision")
    ID_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    id: str
    expected_revision: str
    def __init__(self, id: _Optional[str] = ..., expected_revision: _Optional[str] = ...) -> None: ...

class DeleteNodeTypeResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListProtocolTypesRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListProtocolTypesResponse(_message.Message):
    __slots__ = ("types",)
    TYPES_FIELD_NUMBER: _ClassVar[int]
    types: _containers.RepeatedCompositeFieldContainer[ProtocolType]
    def __init__(self, types: _Optional[_Iterable[_Union[ProtocolType, _Mapping]]] = ...) -> None: ...

class ProtocolType(_message.Message):
    __slots__ = ("id", "ui", "runtime", "roles", "config", "signals")
    ID_FIELD_NUMBER: _ClassVar[int]
    UI_FIELD_NUMBER: _ClassVar[int]
    RUNTIME_FIELD_NUMBER: _ClassVar[int]
    ROLES_FIELD_NUMBER: _ClassVar[int]
    CONFIG_FIELD_NUMBER: _ClassVar[int]
    SIGNALS_FIELD_NUMBER: _ClassVar[int]
    id: str
    ui: _topology_pb2.NodeUI
    runtime: ProtocolRuntime
    roles: _containers.RepeatedCompositeFieldContainer[ProtocolRole]
    config: _containers.RepeatedCompositeFieldContainer[FieldSpec]
    signals: ProtocolSignalSchema
    def __init__(self, id: _Optional[str] = ..., ui: _Optional[_Union[_topology_pb2.NodeUI, _Mapping]] = ..., runtime: _Optional[_Union[ProtocolRuntime, _Mapping]] = ..., roles: _Optional[_Iterable[_Union[ProtocolRole, _Mapping]]] = ..., config: _Optional[_Iterable[_Union[FieldSpec, _Mapping]]] = ..., signals: _Optional[_Union[ProtocolSignalSchema, _Mapping]] = ...) -> None: ...

class ProtocolRuntime(_message.Message):
    __slots__ = ("module", "class_name")
    MODULE_FIELD_NUMBER: _ClassVar[int]
    CLASS_NAME_FIELD_NUMBER: _ClassVar[int]
    module: str
    class_name: str
    def __init__(self, module: _Optional[str] = ..., class_name: _Optional[str] = ...) -> None: ...

class ProtocolRole(_message.Message):
    __slots__ = ("id", "label", "description")
    ID_FIELD_NUMBER: _ClassVar[int]
    LABEL_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    id: str
    label: str
    description: str
    def __init__(self, id: _Optional[str] = ..., label: _Optional[str] = ..., description: _Optional[str] = ...) -> None: ...

class FieldSpec(_message.Message):
    __slots__ = ("key", "label", "kind", "unit", "default", "required", "roles", "min", "max", "step", "options", "pattern")
    KEY_FIELD_NUMBER: _ClassVar[int]
    LABEL_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    UNIT_FIELD_NUMBER: _ClassVar[int]
    DEFAULT_FIELD_NUMBER: _ClassVar[int]
    REQUIRED_FIELD_NUMBER: _ClassVar[int]
    ROLES_FIELD_NUMBER: _ClassVar[int]
    MIN_FIELD_NUMBER: _ClassVar[int]
    MAX_FIELD_NUMBER: _ClassVar[int]
    STEP_FIELD_NUMBER: _ClassVar[int]
    OPTIONS_FIELD_NUMBER: _ClassVar[int]
    PATTERN_FIELD_NUMBER: _ClassVar[int]
    key: str
    label: str
    kind: str
    unit: str
    default: str
    required: bool
    roles: _containers.RepeatedScalarFieldContainer[str]
    min: float
    max: float
    step: float
    options: _containers.RepeatedCompositeFieldContainer[FieldOption]
    pattern: str
    def __init__(self, key: _Optional[str] = ..., label: _Optional[str] = ..., kind: _Optional[str] = ..., unit: _Optional[str] = ..., default: _Optional[str] = ..., required: _Optional[bool] = ..., roles: _Optional[_Iterable[str]] = ..., min: _Optional[float] = ..., max: _Optional[float] = ..., step: _Optional[float] = ..., options: _Optional[_Iterable[_Union[FieldOption, _Mapping]]] = ..., pattern: _Optional[str] = ...) -> None: ...

class FieldOption(_message.Message):
    __slots__ = ("value", "label")
    VALUE_FIELD_NUMBER: _ClassVar[int]
    LABEL_FIELD_NUMBER: _ClassVar[int]
    value: str
    label: str
    def __init__(self, value: _Optional[str] = ..., label: _Optional[str] = ...) -> None: ...

class ProtocolSignalSchema(_message.Message):
    __slots__ = ("label", "address", "fields")
    LABEL_FIELD_NUMBER: _ClassVar[int]
    ADDRESS_FIELD_NUMBER: _ClassVar[int]
    FIELDS_FIELD_NUMBER: _ClassVar[int]
    label: str
    address: AddressSchema
    fields: _containers.RepeatedCompositeFieldContainer[FieldSpec]
    def __init__(self, label: _Optional[str] = ..., address: _Optional[_Union[AddressSchema, _Mapping]] = ..., fields: _Optional[_Iterable[_Union[FieldSpec, _Mapping]]] = ...) -> None: ...

class AddressSchema(_message.Message):
    __slots__ = ("template", "pattern")
    TEMPLATE_FIELD_NUMBER: _ClassVar[int]
    PATTERN_FIELD_NUMBER: _ClassVar[int]
    template: str
    pattern: str
    def __init__(self, template: _Optional[str] = ..., pattern: _Optional[str] = ...) -> None: ...

class GetScenarioFileRequest(_message.Message):
    __slots__ = ("scenario_id", "path")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    path: str
    def __init__(self, scenario_id: _Optional[str] = ..., path: _Optional[str] = ...) -> None: ...

class GetScenarioFileResponse(_message.Message):
    __slots__ = ("content", "revision")
    CONTENT_FIELD_NUMBER: _ClassVar[int]
    REVISION_FIELD_NUMBER: _ClassVar[int]
    content: str
    revision: str
    def __init__(self, content: _Optional[str] = ..., revision: _Optional[str] = ...) -> None: ...

class PutScenarioFileRequest(_message.Message):
    __slots__ = ("scenario_id", "path", "content", "expected_revision")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    CONTENT_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    path: str
    content: str
    expected_revision: str
    def __init__(self, scenario_id: _Optional[str] = ..., path: _Optional[str] = ..., content: _Optional[str] = ..., expected_revision: _Optional[str] = ...) -> None: ...

class PutScenarioFileResponse(_message.Message):
    __slots__ = ("revision",)
    REVISION_FIELD_NUMBER: _ClassVar[int]
    revision: str
    def __init__(self, revision: _Optional[str] = ...) -> None: ...

class DownloadScenarioFileRequest(_message.Message):
    __slots__ = ("scenario_id", "path")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    path: str
    def __init__(self, scenario_id: _Optional[str] = ..., path: _Optional[str] = ...) -> None: ...

class DownloadScenarioFileResponse(_message.Message):
    __slots__ = ("chunk", "revision")
    CHUNK_FIELD_NUMBER: _ClassVar[int]
    REVISION_FIELD_NUMBER: _ClassVar[int]
    chunk: bytes
    revision: str
    def __init__(self, chunk: _Optional[bytes] = ..., revision: _Optional[str] = ...) -> None: ...

class ListScenarioFilesRequest(_message.Message):
    __slots__ = ("scenario_id",)
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    def __init__(self, scenario_id: _Optional[str] = ...) -> None: ...

class ListScenarioFilesResponse(_message.Message):
    __slots__ = ("entries", "revision")
    ENTRIES_FIELD_NUMBER: _ClassVar[int]
    REVISION_FIELD_NUMBER: _ClassVar[int]
    entries: _containers.RepeatedCompositeFieldContainer[ScenarioFileEntry]
    revision: str
    def __init__(self, entries: _Optional[_Iterable[_Union[ScenarioFileEntry, _Mapping]]] = ..., revision: _Optional[str] = ...) -> None: ...

class ScenarioFileEntry(_message.Message):
    __slots__ = ("path", "is_dir", "size_bytes")
    PATH_FIELD_NUMBER: _ClassVar[int]
    IS_DIR_FIELD_NUMBER: _ClassVar[int]
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    path: str
    is_dir: bool
    size_bytes: int
    def __init__(self, path: _Optional[str] = ..., is_dir: _Optional[bool] = ..., size_bytes: _Optional[int] = ...) -> None: ...

class UploadScenarioFileRequest(_message.Message):
    __slots__ = ("scenario_id", "path", "content", "expected_revision")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    CONTENT_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    path: str
    content: bytes
    expected_revision: str
    def __init__(self, scenario_id: _Optional[str] = ..., path: _Optional[str] = ..., content: _Optional[bytes] = ..., expected_revision: _Optional[str] = ...) -> None: ...

class UploadScenarioFileResponse(_message.Message):
    __slots__ = ("revision",)
    REVISION_FIELD_NUMBER: _ClassVar[int]
    revision: str
    def __init__(self, revision: _Optional[str] = ...) -> None: ...

class DeleteScenarioFileRequest(_message.Message):
    __slots__ = ("scenario_id", "path", "expected_revision")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    path: str
    expected_revision: str
    def __init__(self, scenario_id: _Optional[str] = ..., path: _Optional[str] = ..., expected_revision: _Optional[str] = ...) -> None: ...

class DeleteScenarioFileResponse(_message.Message):
    __slots__ = ("revision",)
    REVISION_FIELD_NUMBER: _ClassVar[int]
    revision: str
    def __init__(self, revision: _Optional[str] = ...) -> None: ...

class MakeScenarioDirectoryRequest(_message.Message):
    __slots__ = ("scenario_id", "path", "expected_revision")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    path: str
    expected_revision: str
    def __init__(self, scenario_id: _Optional[str] = ..., path: _Optional[str] = ..., expected_revision: _Optional[str] = ...) -> None: ...

class MakeScenarioDirectoryResponse(_message.Message):
    __slots__ = ("revision",)
    REVISION_FIELD_NUMBER: _ClassVar[int]
    revision: str
    def __init__(self, revision: _Optional[str] = ...) -> None: ...

class RenameScenarioFileRequest(_message.Message):
    __slots__ = ("scenario_id", "old_path", "new_path", "expected_revision")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    OLD_PATH_FIELD_NUMBER: _ClassVar[int]
    NEW_PATH_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_REVISION_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    old_path: str
    new_path: str
    expected_revision: str
    def __init__(self, scenario_id: _Optional[str] = ..., old_path: _Optional[str] = ..., new_path: _Optional[str] = ..., expected_revision: _Optional[str] = ...) -> None: ...

class RenameScenarioFileResponse(_message.Message):
    __slots__ = ("revision",)
    REVISION_FIELD_NUMBER: _ClassVar[int]
    revision: str
    def __init__(self, revision: _Optional[str] = ...) -> None: ...

class ListVMImagesRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListVMImagesResponse(_message.Message):
    __slots__ = ("images", "free_bytes", "max_upload_bytes", "total_bytes", "folder", "kvm_usable")
    IMAGES_FIELD_NUMBER: _ClassVar[int]
    FREE_BYTES_FIELD_NUMBER: _ClassVar[int]
    MAX_UPLOAD_BYTES_FIELD_NUMBER: _ClassVar[int]
    TOTAL_BYTES_FIELD_NUMBER: _ClassVar[int]
    FOLDER_FIELD_NUMBER: _ClassVar[int]
    KVM_USABLE_FIELD_NUMBER: _ClassVar[int]
    images: _containers.RepeatedCompositeFieldContainer[VMImage]
    free_bytes: int
    max_upload_bytes: int
    total_bytes: int
    folder: str
    kvm_usable: bool
    def __init__(self, images: _Optional[_Iterable[_Union[VMImage, _Mapping]]] = ..., free_bytes: _Optional[int] = ..., max_upload_bytes: _Optional[int] = ..., total_bytes: _Optional[int] = ..., folder: _Optional[str] = ..., kvm_usable: _Optional[bool] = ...) -> None: ...

class VMImage(_message.Message):
    __slots__ = ("name", "size_bytes", "modified_at", "used_by", "format", "format_text", "virtual_size_bytes", "usable_as", "problem", "fix", "unreadable")
    NAME_FIELD_NUMBER: _ClassVar[int]
    SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    MODIFIED_AT_FIELD_NUMBER: _ClassVar[int]
    USED_BY_FIELD_NUMBER: _ClassVar[int]
    FORMAT_FIELD_NUMBER: _ClassVar[int]
    FORMAT_TEXT_FIELD_NUMBER: _ClassVar[int]
    VIRTUAL_SIZE_BYTES_FIELD_NUMBER: _ClassVar[int]
    USABLE_AS_FIELD_NUMBER: _ClassVar[int]
    PROBLEM_FIELD_NUMBER: _ClassVar[int]
    FIX_FIELD_NUMBER: _ClassVar[int]
    UNREADABLE_FIELD_NUMBER: _ClassVar[int]
    name: str
    size_bytes: int
    modified_at: _timestamp_pb2.Timestamp
    used_by: _containers.RepeatedCompositeFieldContainer[VMImageUser]
    format: VMImageFormat
    format_text: str
    virtual_size_bytes: int
    usable_as: _containers.RepeatedScalarFieldContainer[VMImageRole]
    problem: str
    fix: VMImageFix
    unreadable: bool
    def __init__(self, name: _Optional[str] = ..., size_bytes: _Optional[int] = ..., modified_at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping]] = ..., used_by: _Optional[_Iterable[_Union[VMImageUser, _Mapping]]] = ..., format: _Optional[_Union[VMImageFormat, str]] = ..., format_text: _Optional[str] = ..., virtual_size_bytes: _Optional[int] = ..., usable_as: _Optional[_Iterable[_Union[VMImageRole, str]]] = ..., problem: _Optional[str] = ..., fix: _Optional[_Union[VMImageFix, str]] = ..., unreadable: _Optional[bool] = ...) -> None: ...

class VMImageUser(_message.Message):
    __slots__ = ("kind", "id", "name")
    KIND_FIELD_NUMBER: _ClassVar[int]
    ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    kind: VMImageUserKind
    id: str
    name: str
    def __init__(self, kind: _Optional[_Union[VMImageUserKind, str]] = ..., id: _Optional[str] = ..., name: _Optional[str] = ...) -> None: ...

class InspectVMImageRequest(_message.Message):
    __slots__ = ("name", "header")
    NAME_FIELD_NUMBER: _ClassVar[int]
    HEADER_FIELD_NUMBER: _ClassVar[int]
    name: str
    header: bytes
    def __init__(self, name: _Optional[str] = ..., header: _Optional[bytes] = ...) -> None: ...

class InspectVMImageResponse(_message.Message):
    __slots__ = ("image", "name_problem", "name_taken")
    IMAGE_FIELD_NUMBER: _ClassVar[int]
    NAME_PROBLEM_FIELD_NUMBER: _ClassVar[int]
    NAME_TAKEN_FIELD_NUMBER: _ClassVar[int]
    image: VMImage
    name_problem: str
    name_taken: bool
    def __init__(self, image: _Optional[_Union[VMImage, _Mapping]] = ..., name_problem: _Optional[str] = ..., name_taken: _Optional[bool] = ...) -> None: ...

class DeleteVMImageRequest(_message.Message):
    __slots__ = ("name",)
    NAME_FIELD_NUMBER: _ClassVar[int]
    name: str
    def __init__(self, name: _Optional[str] = ...) -> None: ...

class DeleteVMImageResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class SourceConflict(_message.Message):
    __slots__ = ("reason",)
    REASON_FIELD_NUMBER: _ClassVar[int]
    reason: SourceConflictReason
    def __init__(self, reason: _Optional[_Union[SourceConflictReason, str]] = ...) -> None: ...

class ListOpenPlcVariablesRequest(_message.Message):
    __slots__ = ("scenario_id", "path")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    path: str
    def __init__(self, scenario_id: _Optional[str] = ..., path: _Optional[str] = ...) -> None: ...

class ListOpenPlcVariablesResponse(_message.Message):
    __slots__ = ("variables",)
    VARIABLES_FIELD_NUMBER: _ClassVar[int]
    variables: _containers.RepeatedCompositeFieldContainer[OpenPlcVariable]
    def __init__(self, variables: _Optional[_Iterable[_Union[OpenPlcVariable, _Mapping]]] = ...) -> None: ...

class ListNodeSignalsRequest(_message.Message):
    __slots__ = ("scenario_id", "node")
    SCENARIO_ID_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    scenario_id: str
    node: str
    def __init__(self, scenario_id: _Optional[str] = ..., node: _Optional[str] = ...) -> None: ...

class ListNodeSignalsResponse(_message.Message):
    __slots__ = ("signals", "nodes")
    SIGNALS_FIELD_NUMBER: _ClassVar[int]
    NODES_FIELD_NUMBER: _ClassVar[int]
    signals: _containers.RepeatedCompositeFieldContainer[NodeSignal]
    nodes: _containers.RepeatedCompositeFieldContainer[NodeSignals]
    def __init__(self, signals: _Optional[_Iterable[_Union[NodeSignal, _Mapping]]] = ..., nodes: _Optional[_Iterable[_Union[NodeSignals, _Mapping]]] = ...) -> None: ...

class NodeSignals(_message.Message):
    __slots__ = ("node", "signals", "error")
    NODE_FIELD_NUMBER: _ClassVar[int]
    SIGNALS_FIELD_NUMBER: _ClassVar[int]
    ERROR_FIELD_NUMBER: _ClassVar[int]
    node: str
    signals: _containers.RepeatedCompositeFieldContainer[NodeSignal]
    error: str
    def __init__(self, node: _Optional[str] = ..., signals: _Optional[_Iterable[_Union[NodeSignal, _Mapping]]] = ..., error: _Optional[str] = ...) -> None: ...

class NodeSignal(_message.Message):
    __slots__ = ("name", "direction", "address", "type", "source")
    NAME_FIELD_NUMBER: _ClassVar[int]
    DIRECTION_FIELD_NUMBER: _ClassVar[int]
    ADDRESS_FIELD_NUMBER: _ClassVar[int]
    TYPE_FIELD_NUMBER: _ClassVar[int]
    SOURCE_FIELD_NUMBER: _ClassVar[int]
    name: str
    direction: SignalDirection
    address: str
    type: str
    source: str
    def __init__(self, name: _Optional[str] = ..., direction: _Optional[_Union[SignalDirection, str]] = ..., address: _Optional[str] = ..., type: _Optional[str] = ..., source: _Optional[str] = ...) -> None: ...

class OpenPlcVariable(_message.Message):
    __slots__ = ("name", "address", "type", "supported", "reason")
    NAME_FIELD_NUMBER: _ClassVar[int]
    ADDRESS_FIELD_NUMBER: _ClassVar[int]
    TYPE_FIELD_NUMBER: _ClassVar[int]
    SUPPORTED_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    name: str
    address: str
    type: str
    supported: bool
    reason: str
    def __init__(self, name: _Optional[str] = ..., address: _Optional[str] = ..., type: _Optional[str] = ..., supported: _Optional[bool] = ..., reason: _Optional[str] = ...) -> None: ...
