import datetime

from google.protobuf import duration_pb2 as _duration_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class Runtime(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    RUNTIME_UNSPECIFIED: _ClassVar[Runtime]
    RUNTIME_IMAGE: _ClassVar[Runtime]
    RUNTIME_PLANT: _ClassVar[Runtime]
    RUNTIME_CONTROLLER: _ClassVar[Runtime]
    RUNTIME_NETWORK: _ClassVar[Runtime]
    RUNTIME_VM: _ClassVar[Runtime]
    RUNTIME_OPENPLC: _ClassVar[Runtime]
    RUNTIME_HARDWARE: _ClassVar[Runtime]
    RUNTIME_BUS: _ClassVar[Runtime]
    RUNTIME_PROXY: _ClassVar[Runtime]
    RUNTIME_DNS: _ClassVar[Runtime]

class VmBoot(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    VM_BOOT_UNSPECIFIED: _ClassVar[VmBoot]
    VM_BOOT_DISK: _ClassVar[VmBoot]
    VM_BOOT_KERNEL: _ClassVar[VmBoot]

class VmDiskBus(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    VM_DISK_BUS_UNSPECIFIED: _ClassVar[VmDiskBus]
    VM_DISK_BUS_VIRTIO: _ClassVar[VmDiskBus]
    VM_DISK_BUS_SATA: _ClassVar[VmDiskBus]

class VmDisplay(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    VM_DISPLAY_UNSPECIFIED: _ClassVar[VmDisplay]
    VM_DISPLAY_SERIAL: _ClassVar[VmDisplay]
    VM_DISPLAY_GRAPHICAL: _ClassVar[VmDisplay]

class VmAccel(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    VM_ACCEL_UNSPECIFIED: _ClassVar[VmAccel]
    VM_ACCEL_KVM: _ClassVar[VmAccel]
    VM_ACCEL_EMULATED: _ClassVar[VmAccel]

class VmArch(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    VM_ARCH_UNSPECIFIED: _ClassVar[VmArch]
    VM_ARCH_X86_64: _ClassVar[VmArch]
    VM_ARCH_I386: _ClassVar[VmArch]

class Firmware(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    FIRMWARE_UNSPECIFIED: _ClassVar[Firmware]
    FIRMWARE_UEFI: _ClassVar[Firmware]
    FIRMWARE_BIOS: _ClassVar[Firmware]

class AnchorSide(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    ANCHOR_SIDE_UNSPECIFIED: _ClassVar[AnchorSide]
    ANCHOR_SIDE_TOP: _ClassVar[AnchorSide]
    ANCHOR_SIDE_RIGHT: _ClassVar[AnchorSide]
    ANCHOR_SIDE_BOTTOM: _ClassVar[AnchorSide]
    ANCHOR_SIDE_LEFT: _ClassVar[AnchorSide]

class ShapeGeometry(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    SHAPE_GEOMETRY_UNSPECIFIED: _ClassVar[ShapeGeometry]
    SHAPE_GEOMETRY_RECTANGLE: _ClassVar[ShapeGeometry]
    SHAPE_GEOMETRY_ELLIPSE: _ClassVar[ShapeGeometry]
    SHAPE_GEOMETRY_TRIANGLE: _ClassVar[ShapeGeometry]

class HardwareKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    HARDWARE_KIND_UNSPECIFIED: _ClassVar[HardwareKind]
    HARDWARE_KIND_ETHERNET: _ClassVar[HardwareKind]

class HardwareMode(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    HARDWARE_MODE_UNSPECIFIED: _ClassVar[HardwareMode]
    HARDWARE_MODE_MACVLAN: _ClassVar[HardwareMode]
    HARDWARE_MODE_PASSTHROUGH: _ClassVar[HardwareMode]

class Capability(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    CAPABILITY_UNSPECIFIED: _ClassVar[Capability]
    CAPABILITY_CHOWN: _ClassVar[Capability]
    CAPABILITY_DAC_OVERRIDE: _ClassVar[Capability]
    CAPABILITY_DAC_READ_SEARCH: _ClassVar[Capability]
    CAPABILITY_FOWNER: _ClassVar[Capability]
    CAPABILITY_FSETID: _ClassVar[Capability]
    CAPABILITY_KILL: _ClassVar[Capability]
    CAPABILITY_SETGID: _ClassVar[Capability]
    CAPABILITY_SETUID: _ClassVar[Capability]
    CAPABILITY_SETPCAP: _ClassVar[Capability]
    CAPABILITY_LINUX_IMMUTABLE: _ClassVar[Capability]
    CAPABILITY_NET_BIND_SERVICE: _ClassVar[Capability]
    CAPABILITY_NET_BROADCAST: _ClassVar[Capability]
    CAPABILITY_NET_ADMIN: _ClassVar[Capability]
    CAPABILITY_NET_RAW: _ClassVar[Capability]
    CAPABILITY_IPC_LOCK: _ClassVar[Capability]
    CAPABILITY_IPC_OWNER: _ClassVar[Capability]
    CAPABILITY_SYS_MODULE: _ClassVar[Capability]
    CAPABILITY_SYS_RAWIO: _ClassVar[Capability]
    CAPABILITY_SYS_CHROOT: _ClassVar[Capability]
    CAPABILITY_SYS_PTRACE: _ClassVar[Capability]
    CAPABILITY_SYS_PACCT: _ClassVar[Capability]
    CAPABILITY_SYS_ADMIN: _ClassVar[Capability]
    CAPABILITY_SYS_BOOT: _ClassVar[Capability]
    CAPABILITY_SYS_NICE: _ClassVar[Capability]
    CAPABILITY_SYS_RESOURCE: _ClassVar[Capability]
    CAPABILITY_SYS_TIME: _ClassVar[Capability]
    CAPABILITY_SYS_TTY_CONFIG: _ClassVar[Capability]
    CAPABILITY_MKNOD: _ClassVar[Capability]
    CAPABILITY_LEASE: _ClassVar[Capability]
    CAPABILITY_AUDIT_WRITE: _ClassVar[Capability]
    CAPABILITY_AUDIT_CONTROL: _ClassVar[Capability]
    CAPABILITY_SETFCAP: _ClassVar[Capability]
    CAPABILITY_MAC_OVERRIDE: _ClassVar[Capability]
    CAPABILITY_MAC_ADMIN: _ClassVar[Capability]
    CAPABILITY_SYSLOG: _ClassVar[Capability]
    CAPABILITY_WAKE_ALARM: _ClassVar[Capability]
    CAPABILITY_BLOCK_SUSPEND: _ClassVar[Capability]
    CAPABILITY_AUDIT_READ: _ClassVar[Capability]
    CAPABILITY_PERFMON: _ClassVar[Capability]
    CAPABILITY_BPF: _ClassVar[Capability]
    CAPABILITY_CHECKPOINT_RESTORE: _ClassVar[Capability]

class EgressMode(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    EGRESS_MODE_UNSPECIFIED: _ClassVar[EgressMode]
    EGRESS_MODE_NONE: _ClassVar[EgressMode]
    EGRESS_MODE_INTERNET: _ClassVar[EgressMode]
    EGRESS_MODE_ALLOWLIST: _ClassVar[EgressMode]

class RadioRole(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    RADIO_ROLE_UNSPECIFIED: _ClassVar[RadioRole]
    RADIO_ROLE_AP: _ClassVar[RadioRole]
    RADIO_ROLE_STATION: _ClassVar[RadioRole]
    RADIO_ROLE_MONITOR: _ClassVar[RadioRole]
    RADIO_ROLE_MESH: _ClassVar[RadioRole]

class SecurityMode(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    SECURITY_MODE_UNSPECIFIED: _ClassVar[SecurityMode]
    SECURITY_MODE_OPEN: _ClassVar[SecurityMode]
    SECURITY_MODE_WEP: _ClassVar[SecurityMode]
    SECURITY_MODE_WPA2_PSK: _ClassVar[SecurityMode]
    SECURITY_MODE_WPA3_SAE: _ClassVar[SecurityMode]
    SECURITY_MODE_WPA2_ENTERPRISE: _ClassVar[SecurityMode]
    SECURITY_MODE_WPA3_ENTERPRISE: _ClassVar[SecurityMode]

class EAPMethod(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    EAP_METHOD_UNSPECIFIED: _ClassVar[EAPMethod]
    EAP_METHOD_TLS: _ClassVar[EAPMethod]
    EAP_METHOD_PEAP_MSCHAPV2: _ClassVar[EAPMethod]
    EAP_METHOD_TTLS_MSCHAPV2: _ClassVar[EAPMethod]

class BusKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    BUS_KIND_UNSPECIFIED: _ClassVar[BusKind]
    BUS_KIND_CAN: _ClassVar[BusKind]
RUNTIME_UNSPECIFIED: Runtime
RUNTIME_IMAGE: Runtime
RUNTIME_PLANT: Runtime
RUNTIME_CONTROLLER: Runtime
RUNTIME_NETWORK: Runtime
RUNTIME_VM: Runtime
RUNTIME_OPENPLC: Runtime
RUNTIME_HARDWARE: Runtime
RUNTIME_BUS: Runtime
RUNTIME_PROXY: Runtime
RUNTIME_DNS: Runtime
VM_BOOT_UNSPECIFIED: VmBoot
VM_BOOT_DISK: VmBoot
VM_BOOT_KERNEL: VmBoot
VM_DISK_BUS_UNSPECIFIED: VmDiskBus
VM_DISK_BUS_VIRTIO: VmDiskBus
VM_DISK_BUS_SATA: VmDiskBus
VM_DISPLAY_UNSPECIFIED: VmDisplay
VM_DISPLAY_SERIAL: VmDisplay
VM_DISPLAY_GRAPHICAL: VmDisplay
VM_ACCEL_UNSPECIFIED: VmAccel
VM_ACCEL_KVM: VmAccel
VM_ACCEL_EMULATED: VmAccel
VM_ARCH_UNSPECIFIED: VmArch
VM_ARCH_X86_64: VmArch
VM_ARCH_I386: VmArch
FIRMWARE_UNSPECIFIED: Firmware
FIRMWARE_UEFI: Firmware
FIRMWARE_BIOS: Firmware
ANCHOR_SIDE_UNSPECIFIED: AnchorSide
ANCHOR_SIDE_TOP: AnchorSide
ANCHOR_SIDE_RIGHT: AnchorSide
ANCHOR_SIDE_BOTTOM: AnchorSide
ANCHOR_SIDE_LEFT: AnchorSide
SHAPE_GEOMETRY_UNSPECIFIED: ShapeGeometry
SHAPE_GEOMETRY_RECTANGLE: ShapeGeometry
SHAPE_GEOMETRY_ELLIPSE: ShapeGeometry
SHAPE_GEOMETRY_TRIANGLE: ShapeGeometry
HARDWARE_KIND_UNSPECIFIED: HardwareKind
HARDWARE_KIND_ETHERNET: HardwareKind
HARDWARE_MODE_UNSPECIFIED: HardwareMode
HARDWARE_MODE_MACVLAN: HardwareMode
HARDWARE_MODE_PASSTHROUGH: HardwareMode
CAPABILITY_UNSPECIFIED: Capability
CAPABILITY_CHOWN: Capability
CAPABILITY_DAC_OVERRIDE: Capability
CAPABILITY_DAC_READ_SEARCH: Capability
CAPABILITY_FOWNER: Capability
CAPABILITY_FSETID: Capability
CAPABILITY_KILL: Capability
CAPABILITY_SETGID: Capability
CAPABILITY_SETUID: Capability
CAPABILITY_SETPCAP: Capability
CAPABILITY_LINUX_IMMUTABLE: Capability
CAPABILITY_NET_BIND_SERVICE: Capability
CAPABILITY_NET_BROADCAST: Capability
CAPABILITY_NET_ADMIN: Capability
CAPABILITY_NET_RAW: Capability
CAPABILITY_IPC_LOCK: Capability
CAPABILITY_IPC_OWNER: Capability
CAPABILITY_SYS_MODULE: Capability
CAPABILITY_SYS_RAWIO: Capability
CAPABILITY_SYS_CHROOT: Capability
CAPABILITY_SYS_PTRACE: Capability
CAPABILITY_SYS_PACCT: Capability
CAPABILITY_SYS_ADMIN: Capability
CAPABILITY_SYS_BOOT: Capability
CAPABILITY_SYS_NICE: Capability
CAPABILITY_SYS_RESOURCE: Capability
CAPABILITY_SYS_TIME: Capability
CAPABILITY_SYS_TTY_CONFIG: Capability
CAPABILITY_MKNOD: Capability
CAPABILITY_LEASE: Capability
CAPABILITY_AUDIT_WRITE: Capability
CAPABILITY_AUDIT_CONTROL: Capability
CAPABILITY_SETFCAP: Capability
CAPABILITY_MAC_OVERRIDE: Capability
CAPABILITY_MAC_ADMIN: Capability
CAPABILITY_SYSLOG: Capability
CAPABILITY_WAKE_ALARM: Capability
CAPABILITY_BLOCK_SUSPEND: Capability
CAPABILITY_AUDIT_READ: Capability
CAPABILITY_PERFMON: Capability
CAPABILITY_BPF: Capability
CAPABILITY_CHECKPOINT_RESTORE: Capability
EGRESS_MODE_UNSPECIFIED: EgressMode
EGRESS_MODE_NONE: EgressMode
EGRESS_MODE_INTERNET: EgressMode
EGRESS_MODE_ALLOWLIST: EgressMode
RADIO_ROLE_UNSPECIFIED: RadioRole
RADIO_ROLE_AP: RadioRole
RADIO_ROLE_STATION: RadioRole
RADIO_ROLE_MONITOR: RadioRole
RADIO_ROLE_MESH: RadioRole
SECURITY_MODE_UNSPECIFIED: SecurityMode
SECURITY_MODE_OPEN: SecurityMode
SECURITY_MODE_WEP: SecurityMode
SECURITY_MODE_WPA2_PSK: SecurityMode
SECURITY_MODE_WPA3_SAE: SecurityMode
SECURITY_MODE_WPA2_ENTERPRISE: SecurityMode
SECURITY_MODE_WPA3_ENTERPRISE: SecurityMode
EAP_METHOD_UNSPECIFIED: EAPMethod
EAP_METHOD_TLS: EAPMethod
EAP_METHOD_PEAP_MSCHAPV2: EAPMethod
EAP_METHOD_TTLS_MSCHAPV2: EAPMethod
BUS_KIND_UNSPECIFIED: BusKind
BUS_KIND_CAN: BusKind

class ImageSource(_message.Message):
    __slots__ = ("ref", "build", "packages")
    REF_FIELD_NUMBER: _ClassVar[int]
    BUILD_FIELD_NUMBER: _ClassVar[int]
    PACKAGES_FIELD_NUMBER: _ClassVar[int]
    ref: str
    build: ImageBuild
    packages: ImagePackages
    def __init__(self, ref: _Optional[str] = ..., build: _Optional[_Union[ImageBuild, _Mapping]] = ..., packages: _Optional[_Union[ImagePackages, _Mapping]] = ...) -> None: ...

class ImageBuild(_message.Message):
    __slots__ = ("dockerfile",)
    DOCKERFILE_FIELD_NUMBER: _ClassVar[int]
    dockerfile: str
    def __init__(self, dockerfile: _Optional[str] = ...) -> None: ...

class ImagePackages(_message.Message):
    __slots__ = ("base", "apt", "pip")
    BASE_FIELD_NUMBER: _ClassVar[int]
    APT_FIELD_NUMBER: _ClassVar[int]
    PIP_FIELD_NUMBER: _ClassVar[int]
    base: str
    apt: _containers.RepeatedScalarFieldContainer[str]
    pip: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, base: _Optional[str] = ..., apt: _Optional[_Iterable[str]] = ..., pip: _Optional[_Iterable[str]] = ...) -> None: ...

class Plant(_message.Message):
    __slots__ = ("script", "fmu", "device", "sensors", "actuators", "step")
    SCRIPT_FIELD_NUMBER: _ClassVar[int]
    FMU_FIELD_NUMBER: _ClassVar[int]
    DEVICE_FIELD_NUMBER: _ClassVar[int]
    SENSORS_FIELD_NUMBER: _ClassVar[int]
    ACTUATORS_FIELD_NUMBER: _ClassVar[int]
    STEP_FIELD_NUMBER: _ClassVar[int]
    script: str
    fmu: str
    device: str
    sensors: _containers.RepeatedScalarFieldContainer[str]
    actuators: _containers.RepeatedScalarFieldContainer[str]
    step: _duration_pb2.Duration
    def __init__(self, script: _Optional[str] = ..., fmu: _Optional[str] = ..., device: _Optional[str] = ..., sensors: _Optional[_Iterable[str]] = ..., actuators: _Optional[_Iterable[str]] = ..., step: _Optional[_Union[datetime.timedelta, _duration_pb2.Duration, _Mapping]] = ...) -> None: ...

class Controller(_message.Message):
    __slots__ = ("script", "inputs", "outputs", "step")
    SCRIPT_FIELD_NUMBER: _ClassVar[int]
    INPUTS_FIELD_NUMBER: _ClassVar[int]
    OUTPUTS_FIELD_NUMBER: _ClassVar[int]
    STEP_FIELD_NUMBER: _ClassVar[int]
    script: str
    inputs: _containers.RepeatedScalarFieldContainer[str]
    outputs: _containers.RepeatedScalarFieldContainer[str]
    step: _duration_pb2.Duration
    def __init__(self, script: _Optional[str] = ..., inputs: _Optional[_Iterable[str]] = ..., outputs: _Optional[_Iterable[str]] = ..., step: _Optional[_Union[datetime.timedelta, _duration_pb2.Duration, _Mapping]] = ...) -> None: ...

class VmSource(_message.Message):
    __slots__ = ("disk", "cpu", "memory_mib", "firmware", "nic", "ready_port", "usb_image", "boot", "kernel_args", "disk_bus", "display", "accel", "cpu_model", "arch", "initrd")
    DISK_FIELD_NUMBER: _ClassVar[int]
    CPU_FIELD_NUMBER: _ClassVar[int]
    MEMORY_MIB_FIELD_NUMBER: _ClassVar[int]
    FIRMWARE_FIELD_NUMBER: _ClassVar[int]
    NIC_FIELD_NUMBER: _ClassVar[int]
    READY_PORT_FIELD_NUMBER: _ClassVar[int]
    USB_IMAGE_FIELD_NUMBER: _ClassVar[int]
    BOOT_FIELD_NUMBER: _ClassVar[int]
    KERNEL_ARGS_FIELD_NUMBER: _ClassVar[int]
    DISK_BUS_FIELD_NUMBER: _ClassVar[int]
    DISPLAY_FIELD_NUMBER: _ClassVar[int]
    ACCEL_FIELD_NUMBER: _ClassVar[int]
    CPU_MODEL_FIELD_NUMBER: _ClassVar[int]
    ARCH_FIELD_NUMBER: _ClassVar[int]
    INITRD_FIELD_NUMBER: _ClassVar[int]
    disk: str
    cpu: int
    memory_mib: int
    firmware: Firmware
    nic: str
    ready_port: int
    usb_image: str
    boot: VmBoot
    kernel_args: str
    disk_bus: VmDiskBus
    display: VmDisplay
    accel: VmAccel
    cpu_model: str
    arch: VmArch
    initrd: str
    def __init__(self, disk: _Optional[str] = ..., cpu: _Optional[int] = ..., memory_mib: _Optional[int] = ..., firmware: _Optional[_Union[Firmware, str]] = ..., nic: _Optional[str] = ..., ready_port: _Optional[int] = ..., usb_image: _Optional[str] = ..., boot: _Optional[_Union[VmBoot, str]] = ..., kernel_args: _Optional[str] = ..., disk_bus: _Optional[_Union[VmDiskBus, str]] = ..., display: _Optional[_Union[VmDisplay, str]] = ..., accel: _Optional[_Union[VmAccel, str]] = ..., cpu_model: _Optional[str] = ..., arch: _Optional[_Union[VmArch, str]] = ..., initrd: _Optional[str] = ...) -> None: ...

class OpenPlcSource(_message.Message):
    __slots__ = ("program", "io", "inputs", "outputs", "step")
    class IoEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    PROGRAM_FIELD_NUMBER: _ClassVar[int]
    IO_FIELD_NUMBER: _ClassVar[int]
    INPUTS_FIELD_NUMBER: _ClassVar[int]
    OUTPUTS_FIELD_NUMBER: _ClassVar[int]
    STEP_FIELD_NUMBER: _ClassVar[int]
    program: str
    io: _containers.ScalarMap[str, str]
    inputs: _containers.RepeatedScalarFieldContainer[str]
    outputs: _containers.RepeatedScalarFieldContainer[str]
    step: _duration_pb2.Duration
    def __init__(self, program: _Optional[str] = ..., io: _Optional[_Mapping[str, str]] = ..., inputs: _Optional[_Iterable[str]] = ..., outputs: _Optional[_Iterable[str]] = ..., step: _Optional[_Union[datetime.timedelta, _duration_pb2.Duration, _Mapping]] = ...) -> None: ...

class ProtocolBinding(_message.Message):
    __slots__ = ("protocol", "role", "config", "signals")
    class ConfigEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    class SignalsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    PROTOCOL_FIELD_NUMBER: _ClassVar[int]
    ROLE_FIELD_NUMBER: _ClassVar[int]
    CONFIG_FIELD_NUMBER: _ClassVar[int]
    SIGNALS_FIELD_NUMBER: _ClassVar[int]
    protocol: str
    role: str
    config: _containers.ScalarMap[str, str]
    signals: _containers.ScalarMap[str, str]
    def __init__(self, protocol: _Optional[str] = ..., role: _Optional[str] = ..., config: _Optional[_Mapping[str, str]] = ..., signals: _Optional[_Mapping[str, str]] = ...) -> None: ...

class InterfaceLayout(_message.Message):
    __slots__ = ("name", "placement", "bus")
    NAME_FIELD_NUMBER: _ClassVar[int]
    PLACEMENT_FIELD_NUMBER: _ClassVar[int]
    BUS_FIELD_NUMBER: _ClassVar[int]
    name: str
    placement: str
    bus: str
    def __init__(self, name: _Optional[str] = ..., placement: _Optional[str] = ..., bus: _Optional[str] = ...) -> None: ...

class BusLayout(_message.Message):
    __slots__ = ("x", "y")
    X_FIELD_NUMBER: _ClassVar[int]
    Y_FIELD_NUMBER: _ClassVar[int]
    x: float
    y: float
    def __init__(self, x: _Optional[float] = ..., y: _Optional[float] = ...) -> None: ...

class NodeLayout(_message.Message):
    __slots__ = ("x", "y", "interfaces")
    X_FIELD_NUMBER: _ClassVar[int]
    Y_FIELD_NUMBER: _ClassVar[int]
    INTERFACES_FIELD_NUMBER: _ClassVar[int]
    x: float
    y: float
    interfaces: _containers.RepeatedCompositeFieldContainer[InterfaceLayout]
    def __init__(self, x: _Optional[float] = ..., y: _Optional[float] = ..., interfaces: _Optional[_Iterable[_Union[InterfaceLayout, _Mapping]]] = ...) -> None: ...

class AnnotationBend(_message.Message):
    __slots__ = ("x", "y")
    X_FIELD_NUMBER: _ClassVar[int]
    Y_FIELD_NUMBER: _ClassVar[int]
    x: float
    y: float
    def __init__(self, x: _Optional[float] = ..., y: _Optional[float] = ...) -> None: ...

class AnnotationAnchor(_message.Message):
    __slots__ = ("node", "side")
    NODE_FIELD_NUMBER: _ClassVar[int]
    SIDE_FIELD_NUMBER: _ClassVar[int]
    node: str
    side: AnchorSide
    def __init__(self, node: _Optional[str] = ..., side: _Optional[_Union[AnchorSide, str]] = ...) -> None: ...

class ArrowAnnotation(_message.Message):
    __slots__ = ("id", "x1", "y1", "x2", "y2", "color", "dashed", "double_headed", "protocol", "bend", "start_anchor", "end_anchor", "locked")
    ID_FIELD_NUMBER: _ClassVar[int]
    X1_FIELD_NUMBER: _ClassVar[int]
    Y1_FIELD_NUMBER: _ClassVar[int]
    X2_FIELD_NUMBER: _ClassVar[int]
    Y2_FIELD_NUMBER: _ClassVar[int]
    COLOR_FIELD_NUMBER: _ClassVar[int]
    DASHED_FIELD_NUMBER: _ClassVar[int]
    DOUBLE_HEADED_FIELD_NUMBER: _ClassVar[int]
    PROTOCOL_FIELD_NUMBER: _ClassVar[int]
    BEND_FIELD_NUMBER: _ClassVar[int]
    START_ANCHOR_FIELD_NUMBER: _ClassVar[int]
    END_ANCHOR_FIELD_NUMBER: _ClassVar[int]
    LOCKED_FIELD_NUMBER: _ClassVar[int]
    id: str
    x1: float
    y1: float
    x2: float
    y2: float
    color: str
    dashed: bool
    double_headed: bool
    protocol: str
    bend: AnnotationBend
    start_anchor: AnnotationAnchor
    end_anchor: AnnotationAnchor
    locked: bool
    def __init__(self, id: _Optional[str] = ..., x1: _Optional[float] = ..., y1: _Optional[float] = ..., x2: _Optional[float] = ..., y2: _Optional[float] = ..., color: _Optional[str] = ..., dashed: _Optional[bool] = ..., double_headed: _Optional[bool] = ..., protocol: _Optional[str] = ..., bend: _Optional[_Union[AnnotationBend, _Mapping]] = ..., start_anchor: _Optional[_Union[AnnotationAnchor, _Mapping]] = ..., end_anchor: _Optional[_Union[AnnotationAnchor, _Mapping]] = ..., locked: _Optional[bool] = ...) -> None: ...

class BoundaryAnnotation(_message.Message):
    __slots__ = ("id", "x1", "y1", "x2", "y2", "color", "label", "bend", "locked")
    ID_FIELD_NUMBER: _ClassVar[int]
    X1_FIELD_NUMBER: _ClassVar[int]
    Y1_FIELD_NUMBER: _ClassVar[int]
    X2_FIELD_NUMBER: _ClassVar[int]
    Y2_FIELD_NUMBER: _ClassVar[int]
    COLOR_FIELD_NUMBER: _ClassVar[int]
    LABEL_FIELD_NUMBER: _ClassVar[int]
    BEND_FIELD_NUMBER: _ClassVar[int]
    LOCKED_FIELD_NUMBER: _ClassVar[int]
    id: str
    x1: float
    y1: float
    x2: float
    y2: float
    color: str
    label: str
    bend: AnnotationBend
    locked: bool
    def __init__(self, id: _Optional[str] = ..., x1: _Optional[float] = ..., y1: _Optional[float] = ..., x2: _Optional[float] = ..., y2: _Optional[float] = ..., color: _Optional[str] = ..., label: _Optional[str] = ..., bend: _Optional[_Union[AnnotationBend, _Mapping]] = ..., locked: _Optional[bool] = ...) -> None: ...

class ZoneAnnotation(_message.Message):
    __slots__ = ("id", "x", "y", "w", "h", "color", "label", "dashed", "locked")
    ID_FIELD_NUMBER: _ClassVar[int]
    X_FIELD_NUMBER: _ClassVar[int]
    Y_FIELD_NUMBER: _ClassVar[int]
    W_FIELD_NUMBER: _ClassVar[int]
    H_FIELD_NUMBER: _ClassVar[int]
    COLOR_FIELD_NUMBER: _ClassVar[int]
    LABEL_FIELD_NUMBER: _ClassVar[int]
    DASHED_FIELD_NUMBER: _ClassVar[int]
    LOCKED_FIELD_NUMBER: _ClassVar[int]
    id: str
    x: float
    y: float
    w: float
    h: float
    color: str
    label: str
    dashed: bool
    locked: bool
    def __init__(self, id: _Optional[str] = ..., x: _Optional[float] = ..., y: _Optional[float] = ..., w: _Optional[float] = ..., h: _Optional[float] = ..., color: _Optional[str] = ..., label: _Optional[str] = ..., dashed: _Optional[bool] = ..., locked: _Optional[bool] = ...) -> None: ...

class SubnetLabelAnnotation(_message.Message):
    __slots__ = ("id", "x", "y", "w", "h", "color", "label", "sublabel", "locked")
    ID_FIELD_NUMBER: _ClassVar[int]
    X_FIELD_NUMBER: _ClassVar[int]
    Y_FIELD_NUMBER: _ClassVar[int]
    W_FIELD_NUMBER: _ClassVar[int]
    H_FIELD_NUMBER: _ClassVar[int]
    COLOR_FIELD_NUMBER: _ClassVar[int]
    LABEL_FIELD_NUMBER: _ClassVar[int]
    SUBLABEL_FIELD_NUMBER: _ClassVar[int]
    LOCKED_FIELD_NUMBER: _ClassVar[int]
    id: str
    x: float
    y: float
    w: float
    h: float
    color: str
    label: str
    sublabel: str
    locked: bool
    def __init__(self, id: _Optional[str] = ..., x: _Optional[float] = ..., y: _Optional[float] = ..., w: _Optional[float] = ..., h: _Optional[float] = ..., color: _Optional[str] = ..., label: _Optional[str] = ..., sublabel: _Optional[str] = ..., locked: _Optional[bool] = ...) -> None: ...

class TextAnnotation(_message.Message):
    __slots__ = ("id", "x", "y", "w", "h", "color", "text", "locked")
    ID_FIELD_NUMBER: _ClassVar[int]
    X_FIELD_NUMBER: _ClassVar[int]
    Y_FIELD_NUMBER: _ClassVar[int]
    W_FIELD_NUMBER: _ClassVar[int]
    H_FIELD_NUMBER: _ClassVar[int]
    COLOR_FIELD_NUMBER: _ClassVar[int]
    TEXT_FIELD_NUMBER: _ClassVar[int]
    LOCKED_FIELD_NUMBER: _ClassVar[int]
    id: str
    x: float
    y: float
    w: float
    h: float
    color: str
    text: str
    locked: bool
    def __init__(self, id: _Optional[str] = ..., x: _Optional[float] = ..., y: _Optional[float] = ..., w: _Optional[float] = ..., h: _Optional[float] = ..., color: _Optional[str] = ..., text: _Optional[str] = ..., locked: _Optional[bool] = ...) -> None: ...

class ImageAnnotation(_message.Message):
    __slots__ = ("id", "x", "y", "w", "h", "path", "aspect_ratio", "alt", "locked")
    ID_FIELD_NUMBER: _ClassVar[int]
    X_FIELD_NUMBER: _ClassVar[int]
    Y_FIELD_NUMBER: _ClassVar[int]
    W_FIELD_NUMBER: _ClassVar[int]
    H_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    ASPECT_RATIO_FIELD_NUMBER: _ClassVar[int]
    ALT_FIELD_NUMBER: _ClassVar[int]
    LOCKED_FIELD_NUMBER: _ClassVar[int]
    id: str
    x: float
    y: float
    w: float
    h: float
    path: str
    aspect_ratio: float
    alt: str
    locked: bool
    def __init__(self, id: _Optional[str] = ..., x: _Optional[float] = ..., y: _Optional[float] = ..., w: _Optional[float] = ..., h: _Optional[float] = ..., path: _Optional[str] = ..., aspect_ratio: _Optional[float] = ..., alt: _Optional[str] = ..., locked: _Optional[bool] = ...) -> None: ...

class ShapeAnnotation(_message.Message):
    __slots__ = ("id", "x", "y", "w", "h", "color", "geometry", "filled", "dashed", "label", "locked")
    ID_FIELD_NUMBER: _ClassVar[int]
    X_FIELD_NUMBER: _ClassVar[int]
    Y_FIELD_NUMBER: _ClassVar[int]
    W_FIELD_NUMBER: _ClassVar[int]
    H_FIELD_NUMBER: _ClassVar[int]
    COLOR_FIELD_NUMBER: _ClassVar[int]
    GEOMETRY_FIELD_NUMBER: _ClassVar[int]
    FILLED_FIELD_NUMBER: _ClassVar[int]
    DASHED_FIELD_NUMBER: _ClassVar[int]
    LABEL_FIELD_NUMBER: _ClassVar[int]
    LOCKED_FIELD_NUMBER: _ClassVar[int]
    id: str
    x: float
    y: float
    w: float
    h: float
    color: str
    geometry: ShapeGeometry
    filled: bool
    dashed: bool
    label: str
    locked: bool
    def __init__(self, id: _Optional[str] = ..., x: _Optional[float] = ..., y: _Optional[float] = ..., w: _Optional[float] = ..., h: _Optional[float] = ..., color: _Optional[str] = ..., geometry: _Optional[_Union[ShapeGeometry, str]] = ..., filled: _Optional[bool] = ..., dashed: _Optional[bool] = ..., label: _Optional[str] = ..., locked: _Optional[bool] = ...) -> None: ...

class Annotation(_message.Message):
    __slots__ = ("arrow", "boundary", "zone", "subnet_label", "text", "image", "basic_shape")
    ARROW_FIELD_NUMBER: _ClassVar[int]
    BOUNDARY_FIELD_NUMBER: _ClassVar[int]
    ZONE_FIELD_NUMBER: _ClassVar[int]
    SUBNET_LABEL_FIELD_NUMBER: _ClassVar[int]
    TEXT_FIELD_NUMBER: _ClassVar[int]
    IMAGE_FIELD_NUMBER: _ClassVar[int]
    BASIC_SHAPE_FIELD_NUMBER: _ClassVar[int]
    arrow: ArrowAnnotation
    boundary: BoundaryAnnotation
    zone: ZoneAnnotation
    subnet_label: SubnetLabelAnnotation
    text: TextAnnotation
    image: ImageAnnotation
    basic_shape: ShapeAnnotation
    def __init__(self, arrow: _Optional[_Union[ArrowAnnotation, _Mapping]] = ..., boundary: _Optional[_Union[BoundaryAnnotation, _Mapping]] = ..., zone: _Optional[_Union[ZoneAnnotation, _Mapping]] = ..., subnet_label: _Optional[_Union[SubnetLabelAnnotation, _Mapping]] = ..., text: _Optional[_Union[TextAnnotation, _Mapping]] = ..., image: _Optional[_Union[ImageAnnotation, _Mapping]] = ..., basic_shape: _Optional[_Union[ShapeAnnotation, _Mapping]] = ...) -> None: ...

class NodeUI(_message.Message):
    __slots__ = ("icon", "label", "description")
    ICON_FIELD_NUMBER: _ClassVar[int]
    LABEL_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    icon: str
    label: str
    description: str
    def __init__(self, icon: _Optional[str] = ..., label: _Optional[str] = ..., description: _Optional[str] = ...) -> None: ...

class Node(_message.Message):
    __slots__ = ("name", "runtime", "type", "configured", "image", "cmd", "env", "plant", "controller", "vm", "protocols", "ui", "category", "script", "binds", "published_ports", "openplc", "resources", "url", "hardware", "network_device", "security", "egress", "resolver", "proxy", "dns", "actor", "seed_files", "model_providers", "interfaces", "gateway", "id")
    NAME_FIELD_NUMBER: _ClassVar[int]
    RUNTIME_FIELD_NUMBER: _ClassVar[int]
    TYPE_FIELD_NUMBER: _ClassVar[int]
    CONFIGURED_FIELD_NUMBER: _ClassVar[int]
    IMAGE_FIELD_NUMBER: _ClassVar[int]
    CMD_FIELD_NUMBER: _ClassVar[int]
    ENV_FIELD_NUMBER: _ClassVar[int]
    PLANT_FIELD_NUMBER: _ClassVar[int]
    CONTROLLER_FIELD_NUMBER: _ClassVar[int]
    VM_FIELD_NUMBER: _ClassVar[int]
    PROTOCOLS_FIELD_NUMBER: _ClassVar[int]
    UI_FIELD_NUMBER: _ClassVar[int]
    CATEGORY_FIELD_NUMBER: _ClassVar[int]
    SCRIPT_FIELD_NUMBER: _ClassVar[int]
    BINDS_FIELD_NUMBER: _ClassVar[int]
    PUBLISHED_PORTS_FIELD_NUMBER: _ClassVar[int]
    OPENPLC_FIELD_NUMBER: _ClassVar[int]
    RESOURCES_FIELD_NUMBER: _ClassVar[int]
    URL_FIELD_NUMBER: _ClassVar[int]
    HARDWARE_FIELD_NUMBER: _ClassVar[int]
    NETWORK_DEVICE_FIELD_NUMBER: _ClassVar[int]
    SECURITY_FIELD_NUMBER: _ClassVar[int]
    EGRESS_FIELD_NUMBER: _ClassVar[int]
    RESOLVER_FIELD_NUMBER: _ClassVar[int]
    PROXY_FIELD_NUMBER: _ClassVar[int]
    DNS_FIELD_NUMBER: _ClassVar[int]
    ACTOR_FIELD_NUMBER: _ClassVar[int]
    SEED_FILES_FIELD_NUMBER: _ClassVar[int]
    MODEL_PROVIDERS_FIELD_NUMBER: _ClassVar[int]
    INTERFACES_FIELD_NUMBER: _ClassVar[int]
    GATEWAY_FIELD_NUMBER: _ClassVar[int]
    ID_FIELD_NUMBER: _ClassVar[int]
    name: str
    runtime: Runtime
    type: str
    configured: _containers.RepeatedScalarFieldContainer[str]
    image: ImageSource
    cmd: _containers.RepeatedScalarFieldContainer[str]
    env: _containers.RepeatedScalarFieldContainer[str]
    plant: Plant
    controller: Controller
    vm: VmSource
    protocols: _containers.RepeatedCompositeFieldContainer[ProtocolBinding]
    ui: NodeUI
    category: str
    script: str
    binds: _containers.RepeatedScalarFieldContainer[str]
    published_ports: _containers.RepeatedScalarFieldContainer[str]
    openplc: OpenPlcSource
    resources: Resources
    url: str
    hardware: HardwareSpec
    network_device: NetworkDeviceConfig
    security: ContainerSecurity
    egress: Egress
    resolver: str
    proxy: ProxyConfig
    dns: DnsConfig
    actor: bool
    seed_files: _containers.RepeatedCompositeFieldContainer[SeedFile]
    model_providers: _containers.RepeatedCompositeFieldContainer[ModelProvider]
    interfaces: _containers.RepeatedCompositeFieldContainer[Interface]
    gateway: str
    id: str
    def __init__(self, name: _Optional[str] = ..., runtime: _Optional[_Union[Runtime, str]] = ..., type: _Optional[str] = ..., configured: _Optional[_Iterable[str]] = ..., image: _Optional[_Union[ImageSource, _Mapping]] = ..., cmd: _Optional[_Iterable[str]] = ..., env: _Optional[_Iterable[str]] = ..., plant: _Optional[_Union[Plant, _Mapping]] = ..., controller: _Optional[_Union[Controller, _Mapping]] = ..., vm: _Optional[_Union[VmSource, _Mapping]] = ..., protocols: _Optional[_Iterable[_Union[ProtocolBinding, _Mapping]]] = ..., ui: _Optional[_Union[NodeUI, _Mapping]] = ..., category: _Optional[str] = ..., script: _Optional[str] = ..., binds: _Optional[_Iterable[str]] = ..., published_ports: _Optional[_Iterable[str]] = ..., openplc: _Optional[_Union[OpenPlcSource, _Mapping]] = ..., resources: _Optional[_Union[Resources, _Mapping]] = ..., url: _Optional[str] = ..., hardware: _Optional[_Union[HardwareSpec, _Mapping]] = ..., network_device: _Optional[_Union[NetworkDeviceConfig, _Mapping]] = ..., security: _Optional[_Union[ContainerSecurity, _Mapping]] = ..., egress: _Optional[_Union[Egress, _Mapping]] = ..., resolver: _Optional[str] = ..., proxy: _Optional[_Union[ProxyConfig, _Mapping]] = ..., dns: _Optional[_Union[DnsConfig, _Mapping]] = ..., actor: _Optional[bool] = ..., seed_files: _Optional[_Iterable[_Union[SeedFile, _Mapping]]] = ..., model_providers: _Optional[_Iterable[_Union[ModelProvider, _Mapping]]] = ..., interfaces: _Optional[_Iterable[_Union[Interface, _Mapping]]] = ..., gateway: _Optional[str] = ..., id: _Optional[str] = ...) -> None: ...

class SeedFile(_message.Message):
    __slots__ = ("src", "dst")
    SRC_FIELD_NUMBER: _ClassVar[int]
    DST_FIELD_NUMBER: _ClassVar[int]
    src: str
    dst: str
    def __init__(self, src: _Optional[str] = ..., dst: _Optional[str] = ...) -> None: ...

class HardwareSpec(_message.Message):
    __slots__ = ("kind", "port", "mode")
    KIND_FIELD_NUMBER: _ClassVar[int]
    PORT_FIELD_NUMBER: _ClassVar[int]
    MODE_FIELD_NUMBER: _ClassVar[int]
    kind: HardwareKind
    port: str
    mode: HardwareMode
    def __init__(self, kind: _Optional[_Union[HardwareKind, str]] = ..., port: _Optional[str] = ..., mode: _Optional[_Union[HardwareMode, str]] = ...) -> None: ...

class Resources(_message.Message):
    __slots__ = ("cpu", "memory_mib", "cpuset")
    CPU_FIELD_NUMBER: _ClassVar[int]
    MEMORY_MIB_FIELD_NUMBER: _ClassVar[int]
    CPUSET_FIELD_NUMBER: _ClassVar[int]
    cpu: float
    memory_mib: int
    cpuset: str
    def __init__(self, cpu: _Optional[float] = ..., memory_mib: _Optional[int] = ..., cpuset: _Optional[str] = ...) -> None: ...

class ContainerSecurity(_message.Message):
    __slots__ = ("user", "readonly_rootfs", "security_opt", "pids_limit", "userns_mode", "cap_add", "allow_new_privileges")
    USER_FIELD_NUMBER: _ClassVar[int]
    READONLY_ROOTFS_FIELD_NUMBER: _ClassVar[int]
    SECURITY_OPT_FIELD_NUMBER: _ClassVar[int]
    PIDS_LIMIT_FIELD_NUMBER: _ClassVar[int]
    USERNS_MODE_FIELD_NUMBER: _ClassVar[int]
    CAP_ADD_FIELD_NUMBER: _ClassVar[int]
    ALLOW_NEW_PRIVILEGES_FIELD_NUMBER: _ClassVar[int]
    user: str
    readonly_rootfs: bool
    security_opt: _containers.RepeatedScalarFieldContainer[str]
    pids_limit: int
    userns_mode: str
    cap_add: _containers.RepeatedScalarFieldContainer[Capability]
    allow_new_privileges: bool
    def __init__(self, user: _Optional[str] = ..., readonly_rootfs: _Optional[bool] = ..., security_opt: _Optional[_Iterable[str]] = ..., pids_limit: _Optional[int] = ..., userns_mode: _Optional[str] = ..., cap_add: _Optional[_Iterable[_Union[Capability, str]]] = ..., allow_new_privileges: _Optional[bool] = ...) -> None: ...

class Egress(_message.Message):
    __slots__ = ("mode", "allow")
    MODE_FIELD_NUMBER: _ClassVar[int]
    ALLOW_FIELD_NUMBER: _ClassVar[int]
    mode: EgressMode
    allow: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, mode: _Optional[_Union[EgressMode, str]] = ..., allow: _Optional[_Iterable[str]] = ...) -> None: ...

class ProxyConfig(_message.Message):
    __slots__ = ("upstream", "ports")
    UPSTREAM_FIELD_NUMBER: _ClassVar[int]
    PORTS_FIELD_NUMBER: _ClassVar[int]
    upstream: str
    ports: _containers.RepeatedScalarFieldContainer[int]
    def __init__(self, upstream: _Optional[str] = ..., ports: _Optional[_Iterable[int]] = ...) -> None: ...

class ModelProvider(_message.Message):
    __slots__ = ("name", "base_url", "model", "api_key", "export_key", "allow_insecure_http")
    NAME_FIELD_NUMBER: _ClassVar[int]
    BASE_URL_FIELD_NUMBER: _ClassVar[int]
    MODEL_FIELD_NUMBER: _ClassVar[int]
    API_KEY_FIELD_NUMBER: _ClassVar[int]
    EXPORT_KEY_FIELD_NUMBER: _ClassVar[int]
    ALLOW_INSECURE_HTTP_FIELD_NUMBER: _ClassVar[int]
    name: str
    base_url: str
    model: str
    api_key: str
    export_key: bool
    allow_insecure_http: bool
    def __init__(self, name: _Optional[str] = ..., base_url: _Optional[str] = ..., model: _Optional[str] = ..., api_key: _Optional[str] = ..., export_key: _Optional[bool] = ..., allow_insecure_http: _Optional[bool] = ...) -> None: ...

class DnsConfig(_message.Message):
    __slots__ = ("records",)
    class RecordsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    RECORDS_FIELD_NUMBER: _ClassVar[int]
    records: _containers.ScalarMap[str, str]
    def __init__(self, records: _Optional[_Mapping[str, str]] = ...) -> None: ...

class NetworkDeviceConfig(_message.Message):
    __slots__ = ("vlans", "stp", "mirrors", "router", "routes", "nat", "dnat", "forward_allow", "rate_limit", "firewall", "log_drops", "vpn", "custom_lines", "routing")
    VLANS_FIELD_NUMBER: _ClassVar[int]
    STP_FIELD_NUMBER: _ClassVar[int]
    MIRRORS_FIELD_NUMBER: _ClassVar[int]
    ROUTER_FIELD_NUMBER: _ClassVar[int]
    ROUTES_FIELD_NUMBER: _ClassVar[int]
    NAT_FIELD_NUMBER: _ClassVar[int]
    DNAT_FIELD_NUMBER: _ClassVar[int]
    FORWARD_ALLOW_FIELD_NUMBER: _ClassVar[int]
    RATE_LIMIT_FIELD_NUMBER: _ClassVar[int]
    FIREWALL_FIELD_NUMBER: _ClassVar[int]
    LOG_DROPS_FIELD_NUMBER: _ClassVar[int]
    VPN_FIELD_NUMBER: _ClassVar[int]
    CUSTOM_LINES_FIELD_NUMBER: _ClassVar[int]
    ROUTING_FIELD_NUMBER: _ClassVar[int]
    vlans: _containers.RepeatedCompositeFieldContainer[VlanRule]
    stp: bool
    mirrors: _containers.RepeatedCompositeFieldContainer[MirrorRule]
    router: bool
    routes: _containers.RepeatedCompositeFieldContainer[RouteRule]
    nat: str
    dnat: _containers.RepeatedCompositeFieldContainer[DnatRule]
    forward_allow: _containers.RepeatedCompositeFieldContainer[ForwardAllowRule]
    rate_limit: _containers.RepeatedCompositeFieldContainer[RateLimitRule]
    firewall: bool
    log_drops: bool
    vpn: VpnConfig
    custom_lines: _containers.RepeatedScalarFieldContainer[str]
    routing: RoutingConfig
    def __init__(self, vlans: _Optional[_Iterable[_Union[VlanRule, _Mapping]]] = ..., stp: _Optional[bool] = ..., mirrors: _Optional[_Iterable[_Union[MirrorRule, _Mapping]]] = ..., router: _Optional[bool] = ..., routes: _Optional[_Iterable[_Union[RouteRule, _Mapping]]] = ..., nat: _Optional[str] = ..., dnat: _Optional[_Iterable[_Union[DnatRule, _Mapping]]] = ..., forward_allow: _Optional[_Iterable[_Union[ForwardAllowRule, _Mapping]]] = ..., rate_limit: _Optional[_Iterable[_Union[RateLimitRule, _Mapping]]] = ..., firewall: _Optional[bool] = ..., log_drops: _Optional[bool] = ..., vpn: _Optional[_Union[VpnConfig, _Mapping]] = ..., custom_lines: _Optional[_Iterable[str]] = ..., routing: _Optional[_Union[RoutingConfig, _Mapping]] = ...) -> None: ...

class RoutingConfig(_message.Message):
    __slots__ = ("router_id", "ospf", "bgp", "ospf6", "rip", "ripng", "isis", "vrrp")
    ROUTER_ID_FIELD_NUMBER: _ClassVar[int]
    OSPF_FIELD_NUMBER: _ClassVar[int]
    BGP_FIELD_NUMBER: _ClassVar[int]
    OSPF6_FIELD_NUMBER: _ClassVar[int]
    RIP_FIELD_NUMBER: _ClassVar[int]
    RIPNG_FIELD_NUMBER: _ClassVar[int]
    ISIS_FIELD_NUMBER: _ClassVar[int]
    VRRP_FIELD_NUMBER: _ClassVar[int]
    router_id: str
    ospf: OspfConfig
    bgp: BgpConfig
    ospf6: Ospf6Config
    rip: RipConfig
    ripng: RipngConfig
    isis: IsisConfig
    vrrp: _containers.RepeatedCompositeFieldContainer[VrrpInstance]
    def __init__(self, router_id: _Optional[str] = ..., ospf: _Optional[_Union[OspfConfig, _Mapping]] = ..., bgp: _Optional[_Union[BgpConfig, _Mapping]] = ..., ospf6: _Optional[_Union[Ospf6Config, _Mapping]] = ..., rip: _Optional[_Union[RipConfig, _Mapping]] = ..., ripng: _Optional[_Union[RipngConfig, _Mapping]] = ..., isis: _Optional[_Union[IsisConfig, _Mapping]] = ..., vrrp: _Optional[_Iterable[_Union[VrrpInstance, _Mapping]]] = ...) -> None: ...

class VrrpInstance(_message.Message):
    __slots__ = ("iface", "vrid", "virtual_ips", "priority", "preempt", "version")
    IFACE_FIELD_NUMBER: _ClassVar[int]
    VRID_FIELD_NUMBER: _ClassVar[int]
    VIRTUAL_IPS_FIELD_NUMBER: _ClassVar[int]
    PRIORITY_FIELD_NUMBER: _ClassVar[int]
    PREEMPT_FIELD_NUMBER: _ClassVar[int]
    VERSION_FIELD_NUMBER: _ClassVar[int]
    iface: str
    vrid: int
    virtual_ips: _containers.RepeatedScalarFieldContainer[str]
    priority: int
    preempt: bool
    version: int
    def __init__(self, iface: _Optional[str] = ..., vrid: _Optional[int] = ..., virtual_ips: _Optional[_Iterable[str]] = ..., priority: _Optional[int] = ..., preempt: _Optional[bool] = ..., version: _Optional[int] = ...) -> None: ...

class OspfConfig(_message.Message):
    __slots__ = ("interfaces", "auth", "redistribute")
    INTERFACES_FIELD_NUMBER: _ClassVar[int]
    AUTH_FIELD_NUMBER: _ClassVar[int]
    REDISTRIBUTE_FIELD_NUMBER: _ClassVar[int]
    interfaces: _containers.RepeatedCompositeFieldContainer[OspfInterface]
    auth: OspfAuth
    redistribute: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, interfaces: _Optional[_Iterable[_Union[OspfInterface, _Mapping]]] = ..., auth: _Optional[_Union[OspfAuth, _Mapping]] = ..., redistribute: _Optional[_Iterable[str]] = ...) -> None: ...

class OspfInterface(_message.Message):
    __slots__ = ("iface", "area", "cost", "passive", "network")
    IFACE_FIELD_NUMBER: _ClassVar[int]
    AREA_FIELD_NUMBER: _ClassVar[int]
    COST_FIELD_NUMBER: _ClassVar[int]
    PASSIVE_FIELD_NUMBER: _ClassVar[int]
    NETWORK_FIELD_NUMBER: _ClassVar[int]
    iface: str
    area: str
    cost: int
    passive: bool
    network: str
    def __init__(self, iface: _Optional[str] = ..., area: _Optional[str] = ..., cost: _Optional[int] = ..., passive: _Optional[bool] = ..., network: _Optional[str] = ...) -> None: ...

class OspfAuth(_message.Message):
    __slots__ = ("key_id", "key")
    KEY_ID_FIELD_NUMBER: _ClassVar[int]
    KEY_FIELD_NUMBER: _ClassVar[int]
    key_id: int
    key: str
    def __init__(self, key_id: _Optional[int] = ..., key: _Optional[str] = ...) -> None: ...

class Ospf6Config(_message.Message):
    __slots__ = ("interfaces", "auth", "redistribute")
    INTERFACES_FIELD_NUMBER: _ClassVar[int]
    AUTH_FIELD_NUMBER: _ClassVar[int]
    REDISTRIBUTE_FIELD_NUMBER: _ClassVar[int]
    interfaces: _containers.RepeatedCompositeFieldContainer[OspfInterface]
    auth: Ospf6Auth
    redistribute: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, interfaces: _Optional[_Iterable[_Union[OspfInterface, _Mapping]]] = ..., auth: _Optional[_Union[Ospf6Auth, _Mapping]] = ..., redistribute: _Optional[_Iterable[str]] = ...) -> None: ...

class Ospf6Auth(_message.Message):
    __slots__ = ("key_id", "algorithm", "key")
    KEY_ID_FIELD_NUMBER: _ClassVar[int]
    ALGORITHM_FIELD_NUMBER: _ClassVar[int]
    KEY_FIELD_NUMBER: _ClassVar[int]
    key_id: int
    algorithm: str
    key: str
    def __init__(self, key_id: _Optional[int] = ..., algorithm: _Optional[str] = ..., key: _Optional[str] = ...) -> None: ...

class PasswordAuth(_message.Message):
    __slots__ = ("mode", "key")
    MODE_FIELD_NUMBER: _ClassVar[int]
    KEY_FIELD_NUMBER: _ClassVar[int]
    mode: str
    key: str
    def __init__(self, mode: _Optional[str] = ..., key: _Optional[str] = ...) -> None: ...

class RipConfig(_message.Message):
    __slots__ = ("interfaces", "auth", "redistribute")
    INTERFACES_FIELD_NUMBER: _ClassVar[int]
    AUTH_FIELD_NUMBER: _ClassVar[int]
    REDISTRIBUTE_FIELD_NUMBER: _ClassVar[int]
    interfaces: _containers.RepeatedCompositeFieldContainer[RipInterface]
    auth: PasswordAuth
    redistribute: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, interfaces: _Optional[_Iterable[_Union[RipInterface, _Mapping]]] = ..., auth: _Optional[_Union[PasswordAuth, _Mapping]] = ..., redistribute: _Optional[_Iterable[str]] = ...) -> None: ...

class RipInterface(_message.Message):
    __slots__ = ("iface", "passive")
    IFACE_FIELD_NUMBER: _ClassVar[int]
    PASSIVE_FIELD_NUMBER: _ClassVar[int]
    iface: str
    passive: bool
    def __init__(self, iface: _Optional[str] = ..., passive: _Optional[bool] = ...) -> None: ...

class RipngConfig(_message.Message):
    __slots__ = ("interfaces", "redistribute")
    INTERFACES_FIELD_NUMBER: _ClassVar[int]
    REDISTRIBUTE_FIELD_NUMBER: _ClassVar[int]
    interfaces: _containers.RepeatedCompositeFieldContainer[RipngInterface]
    redistribute: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, interfaces: _Optional[_Iterable[_Union[RipngInterface, _Mapping]]] = ..., redistribute: _Optional[_Iterable[str]] = ...) -> None: ...

class RipngInterface(_message.Message):
    __slots__ = ("iface",)
    IFACE_FIELD_NUMBER: _ClassVar[int]
    iface: str
    def __init__(self, iface: _Optional[str] = ...) -> None: ...

class IsisConfig(_message.Message):
    __slots__ = ("net", "level", "interfaces", "auth", "redistribute")
    NET_FIELD_NUMBER: _ClassVar[int]
    LEVEL_FIELD_NUMBER: _ClassVar[int]
    INTERFACES_FIELD_NUMBER: _ClassVar[int]
    AUTH_FIELD_NUMBER: _ClassVar[int]
    REDISTRIBUTE_FIELD_NUMBER: _ClassVar[int]
    net: str
    level: str
    interfaces: _containers.RepeatedCompositeFieldContainer[IsisInterface]
    auth: PasswordAuth
    redistribute: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, net: _Optional[str] = ..., level: _Optional[str] = ..., interfaces: _Optional[_Iterable[_Union[IsisInterface, _Mapping]]] = ..., auth: _Optional[_Union[PasswordAuth, _Mapping]] = ..., redistribute: _Optional[_Iterable[str]] = ...) -> None: ...

class IsisInterface(_message.Message):
    __slots__ = ("iface", "metric", "passive", "network")
    IFACE_FIELD_NUMBER: _ClassVar[int]
    METRIC_FIELD_NUMBER: _ClassVar[int]
    PASSIVE_FIELD_NUMBER: _ClassVar[int]
    NETWORK_FIELD_NUMBER: _ClassVar[int]
    iface: str
    metric: int
    passive: bool
    network: str
    def __init__(self, iface: _Optional[str] = ..., metric: _Optional[int] = ..., passive: _Optional[bool] = ..., network: _Optional[str] = ...) -> None: ...

class BgpConfig(_message.Message):
    __slots__ = ("asn", "neighbors", "networks", "redistribute")
    ASN_FIELD_NUMBER: _ClassVar[int]
    NEIGHBORS_FIELD_NUMBER: _ClassVar[int]
    NETWORKS_FIELD_NUMBER: _ClassVar[int]
    REDISTRIBUTE_FIELD_NUMBER: _ClassVar[int]
    asn: int
    neighbors: _containers.RepeatedCompositeFieldContainer[BgpNeighbor]
    networks: _containers.RepeatedScalarFieldContainer[str]
    redistribute: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, asn: _Optional[int] = ..., neighbors: _Optional[_Iterable[_Union[BgpNeighbor, _Mapping]]] = ..., networks: _Optional[_Iterable[str]] = ..., redistribute: _Optional[_Iterable[str]] = ...) -> None: ...

class BgpNeighbor(_message.Message):
    __slots__ = ("address", "remote_asn", "password", "prefixes_in", "prefixes_out", "max_prefix")
    ADDRESS_FIELD_NUMBER: _ClassVar[int]
    REMOTE_ASN_FIELD_NUMBER: _ClassVar[int]
    PASSWORD_FIELD_NUMBER: _ClassVar[int]
    PREFIXES_IN_FIELD_NUMBER: _ClassVar[int]
    PREFIXES_OUT_FIELD_NUMBER: _ClassVar[int]
    MAX_PREFIX_FIELD_NUMBER: _ClassVar[int]
    address: str
    remote_asn: int
    password: str
    prefixes_in: _containers.RepeatedScalarFieldContainer[str]
    prefixes_out: _containers.RepeatedScalarFieldContainer[str]
    max_prefix: int
    def __init__(self, address: _Optional[str] = ..., remote_asn: _Optional[int] = ..., password: _Optional[str] = ..., prefixes_in: _Optional[_Iterable[str]] = ..., prefixes_out: _Optional[_Iterable[str]] = ..., max_prefix: _Optional[int] = ...) -> None: ...

class VlanRule(_message.Message):
    __slots__ = ("iface", "mode", "vlan_ids", "addresses")
    IFACE_FIELD_NUMBER: _ClassVar[int]
    MODE_FIELD_NUMBER: _ClassVar[int]
    VLAN_IDS_FIELD_NUMBER: _ClassVar[int]
    ADDRESSES_FIELD_NUMBER: _ClassVar[int]
    iface: str
    mode: str
    vlan_ids: _containers.RepeatedScalarFieldContainer[int]
    addresses: _containers.RepeatedCompositeFieldContainer[VlanAddress]
    def __init__(self, iface: _Optional[str] = ..., mode: _Optional[str] = ..., vlan_ids: _Optional[_Iterable[int]] = ..., addresses: _Optional[_Iterable[_Union[VlanAddress, _Mapping]]] = ...) -> None: ...

class VlanAddress(_message.Message):
    __slots__ = ("vlan_id", "address")
    VLAN_ID_FIELD_NUMBER: _ClassVar[int]
    ADDRESS_FIELD_NUMBER: _ClassVar[int]
    vlan_id: int
    address: str
    def __init__(self, vlan_id: _Optional[int] = ..., address: _Optional[str] = ...) -> None: ...

class RouteRule(_message.Message):
    __slots__ = ("destination", "via")
    DESTINATION_FIELD_NUMBER: _ClassVar[int]
    VIA_FIELD_NUMBER: _ClassVar[int]
    destination: str
    via: str
    def __init__(self, destination: _Optional[str] = ..., via: _Optional[str] = ...) -> None: ...

class DnatRule(_message.Message):
    __slots__ = ("port", "dest_ip", "dest_port")
    PORT_FIELD_NUMBER: _ClassVar[int]
    DEST_IP_FIELD_NUMBER: _ClassVar[int]
    DEST_PORT_FIELD_NUMBER: _ClassVar[int]
    port: int
    dest_ip: str
    dest_port: int
    def __init__(self, port: _Optional[int] = ..., dest_ip: _Optional[str] = ..., dest_port: _Optional[int] = ...) -> None: ...

class ForwardAllowRule(_message.Message):
    __slots__ = ("in_iface", "out_iface", "protocol", "src_ip", "dst_ip", "dst_port", "src_mac")
    IN_IFACE_FIELD_NUMBER: _ClassVar[int]
    OUT_IFACE_FIELD_NUMBER: _ClassVar[int]
    PROTOCOL_FIELD_NUMBER: _ClassVar[int]
    SRC_IP_FIELD_NUMBER: _ClassVar[int]
    DST_IP_FIELD_NUMBER: _ClassVar[int]
    DST_PORT_FIELD_NUMBER: _ClassVar[int]
    SRC_MAC_FIELD_NUMBER: _ClassVar[int]
    in_iface: str
    out_iface: str
    protocol: str
    src_ip: str
    dst_ip: str
    dst_port: int
    src_mac: str
    def __init__(self, in_iface: _Optional[str] = ..., out_iface: _Optional[str] = ..., protocol: _Optional[str] = ..., src_ip: _Optional[str] = ..., dst_ip: _Optional[str] = ..., dst_port: _Optional[int] = ..., src_mac: _Optional[str] = ...) -> None: ...

class RateLimitRule(_message.Message):
    __slots__ = ("iface", "rate")
    IFACE_FIELD_NUMBER: _ClassVar[int]
    RATE_FIELD_NUMBER: _ClassVar[int]
    iface: str
    rate: str
    def __init__(self, iface: _Optional[str] = ..., rate: _Optional[str] = ...) -> None: ...

class MirrorRule(_message.Message):
    __slots__ = ("to", "direction")
    FROM_FIELD_NUMBER: _ClassVar[int]
    TO_FIELD_NUMBER: _ClassVar[int]
    DIRECTION_FIELD_NUMBER: _ClassVar[int]
    to: str
    direction: str
    def __init__(self, to: _Optional[str] = ..., direction: _Optional[str] = ..., **kwargs) -> None: ...

class WireguardPeer(_message.Message):
    __slots__ = ("public_key", "allowed_ips", "endpoint", "persistent_keepalive")
    PUBLIC_KEY_FIELD_NUMBER: _ClassVar[int]
    ALLOWED_IPS_FIELD_NUMBER: _ClassVar[int]
    ENDPOINT_FIELD_NUMBER: _ClassVar[int]
    PERSISTENT_KEEPALIVE_FIELD_NUMBER: _ClassVar[int]
    public_key: str
    allowed_ips: str
    endpoint: str
    persistent_keepalive: int
    def __init__(self, public_key: _Optional[str] = ..., allowed_ips: _Optional[str] = ..., endpoint: _Optional[str] = ..., persistent_keepalive: _Optional[int] = ...) -> None: ...

class VpnConfig(_message.Message):
    __slots__ = ("listen_port", "address", "private_key", "peers")
    LISTEN_PORT_FIELD_NUMBER: _ClassVar[int]
    ADDRESS_FIELD_NUMBER: _ClassVar[int]
    PRIVATE_KEY_FIELD_NUMBER: _ClassVar[int]
    PEERS_FIELD_NUMBER: _ClassVar[int]
    listen_port: int
    address: str
    private_key: str
    peers: _containers.RepeatedCompositeFieldContainer[WireguardPeer]
    def __init__(self, listen_port: _Optional[int] = ..., address: _Optional[str] = ..., private_key: _Optional[str] = ..., peers: _Optional[_Iterable[_Union[WireguardPeer, _Mapping]]] = ...) -> None: ...

class Endpoint(_message.Message):
    __slots__ = ("node", "iface")
    NODE_FIELD_NUMBER: _ClassVar[int]
    IFACE_FIELD_NUMBER: _ClassVar[int]
    node: str
    iface: str
    def __init__(self, node: _Optional[str] = ..., iface: _Optional[str] = ...) -> None: ...

class Interface(_message.Message):
    __slots__ = ("name", "address", "mac", "radio")
    NAME_FIELD_NUMBER: _ClassVar[int]
    ADDRESS_FIELD_NUMBER: _ClassVar[int]
    MAC_FIELD_NUMBER: _ClassVar[int]
    RADIO_FIELD_NUMBER: _ClassVar[int]
    name: str
    address: str
    mac: str
    radio: Radio
    def __init__(self, name: _Optional[str] = ..., address: _Optional[str] = ..., mac: _Optional[str] = ..., radio: _Optional[_Union[Radio, _Mapping]] = ...) -> None: ...

class Radio(_message.Message):
    __slots__ = ("role", "ssid", "frequency_mhz", "security", "bridge", "hidden_ssid", "mac_allowlist", "mac_denylist", "port")
    ROLE_FIELD_NUMBER: _ClassVar[int]
    SSID_FIELD_NUMBER: _ClassVar[int]
    FREQUENCY_MHZ_FIELD_NUMBER: _ClassVar[int]
    SECURITY_FIELD_NUMBER: _ClassVar[int]
    BRIDGE_FIELD_NUMBER: _ClassVar[int]
    HIDDEN_SSID_FIELD_NUMBER: _ClassVar[int]
    MAC_ALLOWLIST_FIELD_NUMBER: _ClassVar[int]
    MAC_DENYLIST_FIELD_NUMBER: _ClassVar[int]
    PORT_FIELD_NUMBER: _ClassVar[int]
    role: RadioRole
    ssid: str
    frequency_mhz: float
    security: RadioSecurity
    bridge: str
    hidden_ssid: bool
    mac_allowlist: _containers.RepeatedScalarFieldContainer[str]
    mac_denylist: _containers.RepeatedScalarFieldContainer[str]
    port: str
    def __init__(self, role: _Optional[_Union[RadioRole, str]] = ..., ssid: _Optional[str] = ..., frequency_mhz: _Optional[float] = ..., security: _Optional[_Union[RadioSecurity, _Mapping]] = ..., bridge: _Optional[str] = ..., hidden_ssid: _Optional[bool] = ..., mac_allowlist: _Optional[_Iterable[str]] = ..., mac_denylist: _Optional[_Iterable[str]] = ..., port: _Optional[str] = ...) -> None: ...

class RadioSecurity(_message.Message):
    __slots__ = ("mode", "passphrase", "pmf", "enterprise")
    MODE_FIELD_NUMBER: _ClassVar[int]
    PASSPHRASE_FIELD_NUMBER: _ClassVar[int]
    PMF_FIELD_NUMBER: _ClassVar[int]
    ENTERPRISE_FIELD_NUMBER: _ClassVar[int]
    mode: SecurityMode
    passphrase: str
    pmf: bool
    enterprise: EnterpriseSecurity
    def __init__(self, mode: _Optional[_Union[SecurityMode, str]] = ..., passphrase: _Optional[str] = ..., pmf: _Optional[bool] = ..., enterprise: _Optional[_Union[EnterpriseSecurity, _Mapping]] = ...) -> None: ...

class EnterpriseSecurity(_message.Message):
    __slots__ = ("radius_server_addr", "radius_shared_secret", "eap_method", "identity", "password", "client_cert", "client_key", "ca_cert")
    RADIUS_SERVER_ADDR_FIELD_NUMBER: _ClassVar[int]
    RADIUS_SHARED_SECRET_FIELD_NUMBER: _ClassVar[int]
    EAP_METHOD_FIELD_NUMBER: _ClassVar[int]
    IDENTITY_FIELD_NUMBER: _ClassVar[int]
    PASSWORD_FIELD_NUMBER: _ClassVar[int]
    CLIENT_CERT_FIELD_NUMBER: _ClassVar[int]
    CLIENT_KEY_FIELD_NUMBER: _ClassVar[int]
    CA_CERT_FIELD_NUMBER: _ClassVar[int]
    radius_server_addr: str
    radius_shared_secret: str
    eap_method: EAPMethod
    identity: str
    password: str
    client_cert: str
    client_key: str
    ca_cert: str
    def __init__(self, radius_server_addr: _Optional[str] = ..., radius_shared_secret: _Optional[str] = ..., eap_method: _Optional[_Union[EAPMethod, str]] = ..., identity: _Optional[str] = ..., password: _Optional[str] = ..., client_cert: _Optional[str] = ..., client_key: _Optional[str] = ..., ca_cert: _Optional[str] = ...) -> None: ...

class Link(_message.Message):
    __slots__ = ("a", "b", "route_offset", "a_to_b", "b_to_a")
    A_FIELD_NUMBER: _ClassVar[int]
    B_FIELD_NUMBER: _ClassVar[int]
    ROUTE_OFFSET_FIELD_NUMBER: _ClassVar[int]
    A_TO_B_FIELD_NUMBER: _ClassVar[int]
    B_TO_A_FIELD_NUMBER: _ClassVar[int]
    a: Endpoint
    b: Endpoint
    route_offset: float
    a_to_b: LinkConditioning
    b_to_a: LinkConditioning
    def __init__(self, a: _Optional[_Union[Endpoint, _Mapping]] = ..., b: _Optional[_Union[Endpoint, _Mapping]] = ..., route_offset: _Optional[float] = ..., a_to_b: _Optional[_Union[LinkConditioning, _Mapping]] = ..., b_to_a: _Optional[_Union[LinkConditioning, _Mapping]] = ...) -> None: ...

class LinkConditioning(_message.Message):
    __slots__ = ("delay", "jitter", "loss_percent", "corrupt_percent", "rate_bits_per_sec")
    DELAY_FIELD_NUMBER: _ClassVar[int]
    JITTER_FIELD_NUMBER: _ClassVar[int]
    LOSS_PERCENT_FIELD_NUMBER: _ClassVar[int]
    CORRUPT_PERCENT_FIELD_NUMBER: _ClassVar[int]
    RATE_BITS_PER_SEC_FIELD_NUMBER: _ClassVar[int]
    delay: _duration_pb2.Duration
    jitter: _duration_pb2.Duration
    loss_percent: float
    corrupt_percent: float
    rate_bits_per_sec: int
    def __init__(self, delay: _Optional[_Union[datetime.timedelta, _duration_pb2.Duration, _Mapping]] = ..., jitter: _Optional[_Union[datetime.timedelta, _duration_pb2.Duration, _Mapping]] = ..., loss_percent: _Optional[float] = ..., corrupt_percent: _Optional[float] = ..., rate_bits_per_sec: _Optional[int] = ...) -> None: ...

class Signal(_message.Message):
    __slots__ = ("id",)
    ID_FIELD_NUMBER: _ClassVar[int]
    id: str
    def __init__(self, id: _Optional[str] = ...) -> None: ...

class CanBus(_message.Message):
    __slots__ = ("bitrate",)
    BITRATE_FIELD_NUMBER: _ClassVar[int]
    bitrate: int
    def __init__(self, bitrate: _Optional[int] = ...) -> None: ...

class Bus(_message.Message):
    __slots__ = ("name", "kind", "members", "can")
    NAME_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    MEMBERS_FIELD_NUMBER: _ClassVar[int]
    CAN_FIELD_NUMBER: _ClassVar[int]
    name: str
    kind: BusKind
    members: _containers.RepeatedScalarFieldContainer[str]
    can: CanBus
    def __init__(self, name: _Optional[str] = ..., kind: _Optional[_Union[BusKind, str]] = ..., members: _Optional[_Iterable[str]] = ..., can: _Optional[_Union[CanBus, _Mapping]] = ...) -> None: ...

class NodeType(_message.Message):
    __slots__ = ("id", "category", "node", "revision")
    ID_FIELD_NUMBER: _ClassVar[int]
    CATEGORY_FIELD_NUMBER: _ClassVar[int]
    NODE_FIELD_NUMBER: _ClassVar[int]
    REVISION_FIELD_NUMBER: _ClassVar[int]
    id: str
    category: str
    node: Node
    revision: str
    def __init__(self, id: _Optional[str] = ..., category: _Optional[str] = ..., node: _Optional[_Union[Node, _Mapping]] = ..., revision: _Optional[str] = ...) -> None: ...

class Topology(_message.Message):
    __slots__ = ("types", "nodes", "links", "signals", "layout", "buses", "bus_layout", "annotations", "revision")
    class LayoutEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: NodeLayout
        def __init__(self, key: _Optional[str] = ..., value: _Optional[_Union[NodeLayout, _Mapping]] = ...) -> None: ...
    class BusLayoutEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: BusLayout
        def __init__(self, key: _Optional[str] = ..., value: _Optional[_Union[BusLayout, _Mapping]] = ...) -> None: ...
    TYPES_FIELD_NUMBER: _ClassVar[int]
    NODES_FIELD_NUMBER: _ClassVar[int]
    LINKS_FIELD_NUMBER: _ClassVar[int]
    SIGNALS_FIELD_NUMBER: _ClassVar[int]
    LAYOUT_FIELD_NUMBER: _ClassVar[int]
    BUSES_FIELD_NUMBER: _ClassVar[int]
    BUS_LAYOUT_FIELD_NUMBER: _ClassVar[int]
    ANNOTATIONS_FIELD_NUMBER: _ClassVar[int]
    REVISION_FIELD_NUMBER: _ClassVar[int]
    types: _containers.RepeatedCompositeFieldContainer[NodeType]
    nodes: _containers.RepeatedCompositeFieldContainer[Node]
    links: _containers.RepeatedCompositeFieldContainer[Link]
    signals: _containers.RepeatedCompositeFieldContainer[Signal]
    layout: _containers.MessageMap[str, NodeLayout]
    buses: _containers.RepeatedCompositeFieldContainer[Bus]
    bus_layout: _containers.MessageMap[str, BusLayout]
    annotations: _containers.RepeatedCompositeFieldContainer[Annotation]
    revision: str
    def __init__(self, types: _Optional[_Iterable[_Union[NodeType, _Mapping]]] = ..., nodes: _Optional[_Iterable[_Union[Node, _Mapping]]] = ..., links: _Optional[_Iterable[_Union[Link, _Mapping]]] = ..., signals: _Optional[_Iterable[_Union[Signal, _Mapping]]] = ..., layout: _Optional[_Mapping[str, NodeLayout]] = ..., buses: _Optional[_Iterable[_Union[Bus, _Mapping]]] = ..., bus_layout: _Optional[_Mapping[str, BusLayout]] = ..., annotations: _Optional[_Iterable[_Union[Annotation, _Mapping]]] = ..., revision: _Optional[str] = ...) -> None: ...
