from google.protobuf.internal import containers as _containers
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class SampleRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class HostUsage(_message.Message):
    __slots__ = ("cpu_percent", "cpu_cores", "mem_used_bytes", "mem_total_bytes", "disk")
    CPU_PERCENT_FIELD_NUMBER: _ClassVar[int]
    CPU_CORES_FIELD_NUMBER: _ClassVar[int]
    MEM_USED_BYTES_FIELD_NUMBER: _ClassVar[int]
    MEM_TOTAL_BYTES_FIELD_NUMBER: _ClassVar[int]
    DISK_FIELD_NUMBER: _ClassVar[int]
    cpu_percent: float
    cpu_cores: _containers.RepeatedCompositeFieldContainer[CPUCore]
    mem_used_bytes: int
    mem_total_bytes: int
    disk: DiskUsage
    def __init__(self, cpu_percent: _Optional[float] = ..., cpu_cores: _Optional[_Iterable[_Union[CPUCore, _Mapping]]] = ..., mem_used_bytes: _Optional[int] = ..., mem_total_bytes: _Optional[int] = ..., disk: _Optional[_Union[DiskUsage, _Mapping]] = ...) -> None: ...

class CPUCore(_message.Message):
    __slots__ = ("index", "percent")
    INDEX_FIELD_NUMBER: _ClassVar[int]
    PERCENT_FIELD_NUMBER: _ClassVar[int]
    index: int
    percent: float
    def __init__(self, index: _Optional[int] = ..., percent: _Optional[float] = ...) -> None: ...

class DiskUsage(_message.Message):
    __slots__ = ("total_bytes", "free_bytes", "min_free_bytes")
    TOTAL_BYTES_FIELD_NUMBER: _ClassVar[int]
    FREE_BYTES_FIELD_NUMBER: _ClassVar[int]
    MIN_FREE_BYTES_FIELD_NUMBER: _ClassVar[int]
    total_bytes: int
    free_bytes: int
    min_free_bytes: int
    def __init__(self, total_bytes: _Optional[int] = ..., free_bytes: _Optional[int] = ..., min_free_bytes: _Optional[int] = ...) -> None: ...
