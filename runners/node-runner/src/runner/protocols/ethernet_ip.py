"""EtherNet/IP stack: a cpppo CIP server (Logix-like tags) or client on the IoBackend seam.

A server publishes its ``input`` tags and takes clients' writes to its
``output`` tags; a client polls a remote's ``input`` tags and writes its
``output`` tags. An address is a Logix tag name with an optional CIP atomic
type and direction in either order (``Level``, ``Mode:DINT``,
``HMI_Setpoint:DINT:output``); the default is a ``REAL`` input. With
``implicit_io`` the server is also a class 1 adapter and the client a scanner
(`runner.protocols.enip_io`).

The server patches cpppo where a client can tell it from a real device: it
answers the Symbol Object browse (class 0x6B) pycomm3 needs, refuses writes to
Read Only tags (0x0F), accepts pycomm3's connected writes, returns CIP errors
for missing objects, encapsulation status 0x64 for an unknown session and 0x65
for an over-long frame, and answers UDP discovery from its own socket. cpppo
keeps the served tags in module-global state, so one server runs per process.
"""

from __future__ import annotations

import contextlib
import logging
import re
import socket
import struct
import threading
import time
import zlib
from collections.abc import Mapping
from dataclasses import dataclass
from typing import Any, cast

from cpppo import apidict
from cpppo.automata import rememberable
from cpppo.dotdict import dotdict
from cpppo.server.enip import client, device, logix, ucmm
from cpppo.server.enip import defaults as enip_defaults
from cpppo.server.enip import main as enip_main
from cpppo.server.enip import parser as enip_parser

from runner.process_memory import SignalValue
from runner.protocols.backend import IoBackend, PointRef, SignalDType
from runner.protocols.base import (
    DEFAULT_INTERVAL,
    ChangeShadow,
    IpMedium,
    PeriodicThread,
    ProtocolStack,
    parse_qualifiers,
)
from runner.protocols.enip_io import (
    ASSEMBLY_CLASS,
    DEFAULT_CONFIG_ASSEMBLY,
    DEFAULT_INPUT_ASSEMBLY,
    DEFAULT_OUTPUT_ASSEMBLY,
    IO_PORT,
    AdapterAssemblies,
    AssemblyLayout,
    IoExchange,
    check_forward_open,
    timeout_multiplier,
)

_logger = logging.getLogger(__name__)

#: The CIP data type a tag is served/read as when its address carries no
#: explicit type suffix.
_DEFAULT_CIP_TYPE = "REAL"
#: How long to wait for the server thread to bind its listen socket.
_START_TIMEOUT = 5.0
#: The control dict's lock timeout, used to signal the server thread to stop.
_CONTROL_TIMEOUT = 1.0
#: Probed instead of a bind-all address, which is not a valid connect target.
_LOOPBACK = "127.0.0.1"
#: The wildcard address: a node serves its protocols on every one of its interfaces.
_ANY_HOST = "0.0.0.0"  # noqa: S104 -- a node's servers listen on all its interfaces by design
#: How often the UDP responder wakes to check whether it was stopped.
_UDP_POLL = 0.1
#: Largest datagram the UDP responder reads; a List* request is a bare header.
_UDP_MAX_DATAGRAM = 4096

#: Encapsulation header (Vol 2, 2-3.1): command, length, session handle,
#: status, sender context, options.
_ENCAP_HEADER = struct.Struct("<HHII8sI")
#: Largest encapsulated data portion the specification allows (Vol 2, 2-3.1).
_MAX_ENCAP_LENGTH = 65511
#: Encapsulation status: invalid session handle / invalid length (Vol 2, 2-3.3).
_ENCAP_INVALID_SESSION = 0x64
_ENCAP_INVALID_LENGTH = 0x65
#: SendRRData and SendUnitData: the commands that must carry a registered session.
_SESSION_COMMANDS = frozenset({0x6F, 0x70})
#: ListServices, ListIdentity, ListInterfaces: the commands valid over UDP.
_UDP_COMMANDS = frozenset({0x04, 0x63, 0x64})

#: CIP general status codes (Vol 1, Appendix B) the server's own checks return.
_CIP_CONNECTION_FAILURE = 0x01
_CIP_PATH_SEGMENT_ERROR = 0x04
_CIP_PATH_DESTINATION_UNKNOWN = 0x05
_CIP_SERVICE_NOT_SUPPORTED = 0x08
_CIP_PRIVILEGE_VIOLATION = 0x0F
_CIP_ATTRIBUTE_NOT_SUPPORTED = 0x14
_CIP_OBJECT_DOES_NOT_EXIST = 0x16
#: Connection Manager extended status: transport class and trigger combination
#: not supported (Vol 1, Table 3-5.29).
_CM_TRANSPORT_NOT_SUPPORTED = 0x0103
#: Transport classes of implicit (cyclic UDP) I/O, which this stack does not produce.
_IMPLICIT_TRANSPORT_CLASSES = frozenset({0, 1})
#: Get/Set Attribute Single: the services that name one attribute in their path.
_ATTRIBUTE_SINGLE_SERVICES = frozenset({0x0E, 0x10})
#: CIP class id of the Message Router, which cpppo's Logix dialect serves tags from.
_MESSAGE_ROUTER_CLASS = 0x02
#: Request context cpppo's parser gives each write to a tag attribute, and its
#: service code: Write Tag, Write Tag Fragmented, Set Attribute Single.
_WRITE_SERVICES: dict[str, int] = {
    "write_tag": 0x4D,
    "write_frag": 0x53,
    "set_attribute_single": 0x10,
}
#: A CIP reply sets this bit on the request's service code.
_REPLY_BIT = 0x80

#: CIP elementary atomic type codes (CIP Vol 1, Appendix C) this stack serves.
#: Also the address-suffix vocabulary a scenario's tag map may use.
_ATOMIC_TYPE_CODES: dict[str, int] = {
    "BOOL": 0xC1,
    "SINT": 0xC2,
    "INT": 0xC3,
    "DINT": 0xC4,
    "REAL": 0xCA,
}

#: ``struct`` format of each CIP atomic type on the wire, to tell a value that
#: cannot be encoded before it reaches cpppo.
_CIP_STRUCT_FORMAT: dict[str, str] = {
    "BOOL": "<B",
    "SINT": "<b",
    "INT": "<h",
    "DINT": "<i",
    "REAL": "<f",
}

#: Logix tag-name syntax: identifier members (letter or underscore first) joined
#: by dots, each with an optional ``[i]``/``[i,j]`` index, behind an optional
#: ``Program:<name>.`` scope prefix -- the only colon a tag name may contain.
_TAG_NAME = re.compile(
    r"(?:[Pp][Rr][Oo][Gg][Rr][Aa][Mm]:[A-Za-z_][A-Za-z0-9_]*\.)?"
    r"[A-Za-z_][A-Za-z0-9_]*(?:\[\d+(?:,\d+)*\])?"
    r"(?:\.[A-Za-z_][A-Za-z0-9_]*(?:\[\d+(?:,\d+)*\])?)*"
)

#: Backend signal type each CIP atomic type reads/writes as. The wire value's
#: Python type (bool/int/float) is what `IoBackend` coerces to and from.
_CIP_TYPE_DTYPE: dict[str, SignalDType] = {
    "BOOL": "bool",
    "SINT": "int",
    "INT": "int",
    "DINT": "int",
    "REAL": "real",
}


def _parse_tag(address: str) -> tuple[str, str, str]:
    """Parse ``"Tag[:TYPE][:DIRECTION]"`` into its tag, CIP type (default ``REAL``) and direction.

    The tag must follow Logix tag-name syntax (`_TAG_NAME`), so a trailing
    segment that is neither a type nor a direction is rejected, not taken as
    part of the name.

    Raises:
        ValueError: if the tag name is not a valid Logix tag name, or a
            qualifier is given twice.
    """
    tag, cip_type, direction = parse_qualifiers(address, _ATOMIC_TYPE_CODES, _DEFAULT_CIP_TYPE)
    # parse_qualifiers keeps an unrecognized trailing segment in the head, so a
    # typo'd qualifier ("Mode:DINTX") surfaces here as an invalid tag name.
    if not _TAG_NAME.fullmatch(tag):
        raise ValueError(
            f"invalid tag name {tag!r} in address {address!r}: want a Logix tag name "
            f"(e.g. Level, Tank.Level[2], Program:Main.Level) followed by an optional "
            f"CIP type ({sorted(_ATOMIC_TYPE_CODES)}) and direction (input, output)"
        )
    return tag, cip_type, direction


def _atomic_type_code(cip_type: str) -> int:
    """Return the CIP atomic type code for a CIP type name (already uppercase)."""
    return _ATOMIC_TYPE_CODES[cip_type]


def _encodable(value: SignalValue, cip_type: str) -> bool:
    """Whether ``value`` fits the wire encoding of ``cip_type`` (e.g. a DINT within 32 bits)."""
    try:
        struct.pack(_CIP_STRUCT_FORMAT[cip_type], int(value) if cip_type == "BOOL" else value)
    except (struct.error, OverflowError):
        return False
    return True


def _wire_literal(value: SignalValue, cip_type: str) -> str:
    """Format a backend value as a cpppo ``(TYPE)value`` write literal.

    ``BOOL`` is coerced through ``int`` (cpppo parses ``1``/``0``, not Python's
    ``True``/``False`` spelling); every other type's ``str()`` is what cpppo's
    own operation parser expects.
    """
    if cip_type == "BOOL":
        return f"({cip_type}){int(value)}"
    return f"({cip_type}){value}"


# -- Symbol Object browse (so unmodified Logix clients work) -----------------
#
# A Logix client (pycomm3 ``LogixDriver``) opens by uploading
# the controller's tag list from the **Symbol Object** (CIP class 0x6B) via
# ``Get_Instance_Attribute_List`` (service 0x55). cpppo's Logix dialect serves
# Read/Write Tag (0x4C/0x4D...) but not that browse, so the client's ``open()``
# fails before it can read anything. The pieces below let the cpppo server answer
# the browse with the configured tags, so a Logix client connects unmodified.

#: CIP class id of the Logix Symbol Object (the tag-browse object).
_SYMBOL_OBJECT_CLASS = 0x6B
#: CIP ``Get_Instance_Attribute_List`` service code (the tag-list upload).
_GET_INSTANCE_ATTRIBUTE_LIST = 0x55

#: ``software_control`` bit that marks a *base* (non-alias) tag. A Logix client
#: reads it to set ``alias=False`` (pycomm3 ``BASE_TAG_BIT == 1 << 26``).
_BASE_TAG_BIT = 1 << 26
#: External-access codes for attribute 10 (pycomm3 ``EXTERNAL_ACCESS``): an
#: ``input`` tag (backend -> wire) is Read Only; an ``output`` tag (wire ->
#: backend) is Read/Write, since a client is expected to set it.
_EXTERNAL_ACCESS_READ_WRITE = 0x00
_EXTERNAL_ACCESS_READ_ONLY = 0x02


def _external_access_for(direction: str) -> int:
    """External-access byte for a tag's direction: ``input`` -> Read Only."""
    return _EXTERNAL_ACCESS_READ_ONLY if direction == "input" else _EXTERNAL_ACCESS_READ_WRITE


#: A Logix client switches from symbolic ANSI-segment tag addressing to Symbol
#: *Instance* Addressing at controller revision >= 21 (pycomm3
#: ``MIN_VER_INSTANCE_IDS``). The Symbol Object below enables tag *browse* and
#: symbolic Read Tag, but does NOT make per-tag instance ids resolvable, so reads
#: must stay on the symbolic path -- i.e. the emulated identity revision MUST stay
#: below this. cpppo's default identity is rev 20 ("1756-L61/B LOGIX5561"); the
#: integration test asserts the served revision stays under this threshold.
_INSTANCE_ID_ADDRESSING_REVISION = 21


def _encode_symbol_instance_list(tags: list[tuple[int, str, str, int]]) -> bytes:
    """Encode tags as a Logix Symbol Object ``Get_Instance_Attribute_List`` reply.

    Replicates, byte-for-byte and in order, the per-instance record a Logix client
    consumes for the attribute set ``[1, 2, 3, 5, 6, 8, 10]`` at controller
    revision >= 18 (external access present) -- the layout in pycomm3's
    ``_parse_instance_attribute_list``::

        UDINT instance_id
        UINT  name_len, <name bytes>        (attr 1:  symbol name)
        UINT  symbol_type                   (attr 2:  atomic code, scalar)
        UDINT symbol_address       = 0      (attr 3)
        UDINT symbol_object_address = 0     (attr 5)
        UDINT software_control     = base   (attr 6:  BASE_TAG_BIT -> base tag)
        UDINT dim1, UDINT dim2, UDINT dim3  (attr 8:  0, 0, 0 -- scalar)
        USINT external_access               (attr 10)

    The name is *not* padded to an even length: pycomm3's ``STRING`` is a
    ``UINT`` length followed by exactly that many bytes.

    Args:
        tags: ``(instance_id, tag_name, cip_type, external_access)`` per served
            tag, in ascending ``instance_id`` order. ``cip_type`` is a CIP
            atomic name (``"REAL"``); ``external_access`` is the attr-10 byte
            (``0x00`` Read/Write, ``0x02`` Read Only).

    Returns:
        The concatenated instance records -- the CIP reply data payload.
    """
    out = bytearray()
    for instance_id, name, cip_type, external_access in tags:
        name_bytes = name.encode("iso-8859-1")
        out += struct.pack("<I", instance_id)
        out += struct.pack("<H", len(name_bytes)) + name_bytes
        out += struct.pack("<H", _atomic_type_code(cip_type))
        out += struct.pack("<I", 0)  # symbol address
        out += struct.pack("<I", 0)  # symbol object address
        out += struct.pack("<I", _BASE_TAG_BIT)  # software control (base tag)
        out += struct.pack("<III", 0, 0, 0)  # dimensions 1..3 (scalar)
        out += struct.pack("<B", external_access)
    return bytes(out)


def _install_symbol_object(
    tags: list[tuple[str, str, int]],
) -> None:
    """Register the Symbol Object so a Logix client can browse the served tags.

    Teaches cpppo's shared CIP request parser the ``Get_Instance_Attribute_List``
    service (0x55) and installs a CIP class-0x6B (Symbol Object) instance that
    answers it by enumerating ``tags`` (each a ``(name, cip_type,
    external_access)`` triple), so a Logix client and a type-aware recon see the
    real DINT/BOOL/REAL mix and the Read-Only/Read-Write split. Parser
    registration is idempotent and the object is created once, so this is safe to
    call on every server start. The reply bytes come from the unit-tested
    :func:`_encode_symbol_instance_list`; this wrapper only owns the cpppo wiring
    (parser machine, routing object, reply framing).
    """
    from cpppo.dotdict import dotdict
    from cpppo.server.enip.device import Object
    from cpppo.server.enip.parser import EPATH, USINT, octets
    from cpppo.server.enip.parser import status as cip_status

    reply_service = _GET_INSTANCE_ATTRIBUTE_LIST | 0x80
    records = [(i + 1, name, cip_type, access) for i, (name, cip_type, access) in enumerate(tags)]

    # Teach the shared CIP request parser to recognise service 0x55. cpppo's
    # parser/service registry is a single object shared by every device class, so
    # this registers globally; guard it so repeated server starts don't re-add it.
    encoded = Object.parser.encode(_GET_INSTANCE_ATTRIBUTE_LIST)
    if encoded not in Object.service:

        def _request_machine() -> Any:  # noqa: ANN401 - cpppo's parser state is untyped
            service = USINT(context="service")
            service[True] = path = EPATH(context="path")
            # Absorb the request body (attribute count + ids); the reply always
            # returns the canonical attribute set, so the body is not inspected.
            path[True] = body = octets(
                "gial",
                context="get_instance_attribute_list",
                octets_extension=".request_data",
                terminal=True,
            )
            body[True] = body
            return service

        Object.register_service_parser(
            number=_GET_INSTANCE_ATTRIBUTE_LIST,
            name="Get Instance Attribute List",
            short="gial",
            machine=_request_machine(),
        )

    class _SymbolObject(Object):  # type: ignore[misc]  # cpppo Object is untyped
        """CIP Symbol Object (class 0x6B): answers the tag-list browse (0x55)."""

        class_id = _SYMBOL_OBJECT_CLASS

        def request(self, data: Any, addr: Any = None) -> bool:  # noqa: ANN401 - cpppo's request/reply state is an untyped dotdict
            if data.get("service") != _GET_INSTANCE_ATTRIBUTE_LIST:
                handled: bool = super().request(data, addr=addr)
                return handled
            # Status defaults to failure until the reply is fully built.
            data.status = 0x08
            data.pop("status_ext", None)
            payload = _encode_symbol_instance_list(records)
            data.service = reply_service
            data.get_instance_attribute_list = dotdict()
            data.get_instance_attribute_list.data = list(payload)
            data.status = 0x00
            data.input = bytearray(self.produce(data))
            return True

        def produce(self, data: Any) -> bytes:  # noqa: ANN401 - cpppo's request/reply state is an untyped dotdict
            # cpppo's base produce is a classmethod, but it is only ever invoked
            # as ``self.produce(data)`` on the routed target; an instance override
            # is sufficient and keeps the reply framing next to request().
            if data.get("service") != reply_service:
                delegated: bytes = super().produce(data)
                return delegated
            # Reply: service (0x55|0x80), reserved, general status, ext-status
            # size, then the enumerated instance records.
            reply = bytearray()
            reply += bytes(USINT.produce(data.service))
            reply += b"\x00"  # reserved
            reply += bytes(cip_status.produce(data))
            if data.status == 0x00:
                reply += bytes(data.get_instance_attribute_list.data)
            return bytes(reply)

    # Create the Symbol Object's class instance (0x6B / 0) once; cpppo's lazy
    # Logix setup leaves an already-registered object untouched.
    if device.lookup(_SYMBOL_OBJECT_CLASS, 0) is None:
        _SymbolObject(name="Symbol Object", instance_id=0)


# -- Connected Write Tag fix (so an unmodified Logix client can write) -------
#
# pycomm3's ``LogixDriver`` issues writes over a *connected* session (Forward
# Open) and packs the **same** Write Tag request twice into one connected data
# item -- ``[seq][write][seq][write]`` -- which a real Logix controller
# tolerates (it reads one request and ignores the trailing bytes). cpppo does
# not: its Write Tag parser reads the data field greedily to the end of the
# connected item (``typed_data`` has no ``elements`` bound), so it decodes
# multiple elements instead of one and rejects the write with ``0x2105``
# ("access beyond end of the object"). Reads and the tag browse are
# single-request and unaffected; unconnected (UCMM) writes already work.
#
# The fix trims a connected Write Tag request to exactly one request before
# cpppo parses it -- the conformant behaviour a real controller exhibits.

#: CIP Write Tag service code (request).
_CIP_WRITE_TAG_SERVICE = 0x4D
#: Byte width of each CIP atomic type, keyed by its type code (CIP Vol 1, App C).
_CIP_ATOMIC_SIZEOF: dict[int, int] = {
    0xC1: 1,  # BOOL
    0xC2: 1,  # SINT
    0xC6: 1,  # USINT
    0xC3: 2,  # INT
    0xC7: 2,  # UINT
    0xC4: 4,  # DINT
    0xC8: 4,  # UDINT
    0xCA: 4,  # REAL
    0xC5: 8,  # LINT
    0xCB: 8,  # LREAL
}


def _one_cip_write_request_len(payload: bytes) -> int | None:
    """Return the byte length of the first CIP Write Tag request in ``payload``.

    A Write Tag request is ``service(1) | path_size(1) | path(path_size*2) |
    type(2) | elements(2) | data(elements*sizeof(type))``. Returns the length of
    exactly one such request, so a caller can discard any trailing bytes (e.g. a
    duplicate request appended by some clients).

    Args:
        payload: The CIP request bytes (a Write Tag request, possibly with
            trailing bytes after it).

    Returns:
        The length in bytes of one Write Tag request, or ``None`` if ``payload``
        is not a Write Tag, is too short to measure, or carries an atomic type of
        unknown width (in which case the caller must leave it untouched).
    """
    if len(payload) < 2 or payload[0] != _CIP_WRITE_TAG_SERVICE:
        return None
    type_off = 2 + payload[1] * 2  # past service + path-size + path words
    if len(payload) < type_off + 4:
        return None
    type_code = payload[type_off] | (payload[type_off + 1] << 8)
    elements = payload[type_off + 2] | (payload[type_off + 3] << 8)
    size = _CIP_ATOMIC_SIZEOF.get(type_code)
    if size is None:
        return None
    return type_off + 4 + elements * size


def _install_connected_write_trim() -> None:
    """Trim a connected Write Tag request to one request before cpppo parses it.

    Wraps ``cpppo``'s ``Connection_Manager.request`` (the entry point for a
    connected CIP request) so that, when the request is a Write Tag carrying more
    bytes than one complete request, the surplus (a duplicate appended by pycomm3
    over a connected session) is dropped. Idempotent and global, like the Symbol
    Object wiring; reads, browse, and unconnected writes are left untouched.
    """
    cm = device.Connection_Manager
    if getattr(cm, "_heracles_write_trim", False):
        return
    original_request = cm.request

    def request(self: Any, data: Any, addr: Any = None) -> bool:  # noqa: ANN401 - cpppo's request state is an untyped dotdict
        req = data.get("request")
        if req is not None:
            buf = req.get("input")
            if buf:
                raw = bytes(bytearray(buf))
                length = _one_cip_write_request_len(raw)
                if length is not None and 0 < length < len(raw):
                    req.input = bytearray(raw[:length])
        handled: bool = original_request(self, data, addr=addr)
        return handled

    cm.request = request
    cm._heracles_write_trim = True


# -- Specification conformance guards ----------------------------------------
#
# cpppo answers several malformed or unsupported requests in ways no ODVA
# conformant device does: it drops the TCP session on a request to a missing
# object, accepts any Forward Open, ignores the session handle, and waits for an
# encapsulation payload of any length. The guards below give those requests the
# status a conformant target returns, so a client (or an attacker's recon) sees
# a realistic device. Each is idempotent, like the Symbol Object wiring.


def _cip_error_reply(service: int, status: int) -> bytes:
    """Encode a bare CIP error reply: reply service, reserved, status, no extended status."""
    return bytes([service | _REPLY_BIT, 0, status, 0])


def _path_status(service: int, path: Any) -> int | None:  # noqa: ANN401 - cpppo's parsed path is an untyped dotdict
    """Return the CIP error status for a request to ``path``, or None when cpppo can serve it.

    Resolves the path against cpppo's object directory: an unresolvable
    segment (e.g. an unknown symbolic tag) is a path segment error (0x04), an
    unknown class is a path destination unknown (0x05), a missing instance of a
    known class is object does not exist (0x16), a service the object does not
    implement is service not supported (0x08), and Get/Set Attribute Single on
    a missing attribute is attribute not supported (0x14).
    """
    try:
        class_id, instance_id, _ = device.resolve(path)
    except Exception:
        return _CIP_PATH_SEGMENT_ERROR
    target = device.lookup(class_id, instance_id)
    if target is None:
        # The class-level instance 0 exists for every class cpppo implements.
        known_class = device.lookup(class_id, 0) is not None
        return _CIP_OBJECT_DOES_NOT_EXIST if known_class else _CIP_PATH_DESTINATION_UNKNOWN
    if service not in target.service:
        return _CIP_SERVICE_NOT_SUPPORTED
    attribute_id = next(
        (segment["attribute"] for segment in path["segment"] if "attribute" in segment), None
    )
    if (
        service in _ATTRIBUTE_SINGLE_SERVICES
        and attribute_id is not None
        and str(attribute_id) not in target.attribute
    ):
        return _CIP_ATTRIBUTE_NOT_SUPPORTED
    return None


def _request_error(manager: Any, raw: bytes) -> bytes | None:  # noqa: ANN401 - cpppo's Connection_Manager is untyped
    """Return the CIP error reply for an unparsed request ``raw``, or None to let cpppo serve it.

    Parses only the service code and path, with the Connection Manager's own
    routing parser, and checks the path with `_path_status`.
    """
    target = dotdict()
    try:
        with (
            manager.parser_service_path as machine,
            contextlib.closing(machine.run(source=rememberable(raw), data=target)) as engine,
        ):
            for _ in engine:
                pass
        service = int(target.service)
        path = target.path
    except Exception:
        # A request whose path cannot even be parsed: a path segment error.
        return _cip_error_reply(raw[0], _CIP_PATH_SEGMENT_ERROR)
    status = _path_status(service, path)
    return None if status is None else _cip_error_reply(service, status)


def _forward_open(
    cm: Any,  # noqa: ANN401 -- cpppo's Connection_Manager is untyped
    data: Any,  # noqa: ANN401 -- cpppo's request state is an untyped dotdict
    addr: Any,  # noqa: ANN401 -- cpppo's peer address
    original_request: Any,  # noqa: ANN401 -- cpppo's unwrapped request method
) -> bool:
    """Serve a Forward Open: class 3 as cpppo does; class 0/1 only through the node's adapter.

    A class 0/1 one the adapter refuses (or that no adapter serves) gets
    general status 0x01 with the extended status naming why; an accepted one
    opens the adapter's connection once cpppo has assigned its ids.
    """
    if data.forward_open.transport_class_triggers & 0x0F not in _IMPLICIT_TRANSPORT_CLASSES:
        explicit: bool = original_request(cm, data, addr=addr)
        return explicit
    adapter = _IMPLICIT_ADAPTER
    ext = (
        _CM_TRANSPORT_NOT_SUPPORTED
        if adapter is None
        else check_forward_open(data.forward_open, adapter.assemblies, adapter.connections)
    )
    if ext is not None:
        data.service |= _REPLY_BIT
        data.status = _CIP_CONNECTION_FAILURE
        data.status_ext = {"size": 1, "data": [ext]}
        data.input = bytearray(cm.produce(data))
        return True
    accepted: bool = original_request(cm, data, addr=addr)
    if data.get("status") == 0 and adapter is not None:
        adapter.open(data.forward_open, addr)
    return accepted


def _install_request_guards() -> None:
    """Make the Connection Manager answer bad paths and implicit Forward Opens with a CIP status.

    Wraps ``Connection_Manager.request`` so an unconnected request to a missing
    class, instance, attribute or service gets its error reply (see
    `_path_status`) instead of an assertion that ends the TCP session. A
    Forward Open for transport class 0/1 goes to the node's implicit I/O
    adapter (`_ImplicitAdapter`), which validates it against its assemblies;
    without one it is refused with general status 0x01, extended 0x0103. A
    Forward Close also ends the adapter's matching connection.
    """
    cm = device.Connection_Manager
    if getattr(cm, "_heracles_request_guard", False):
        return
    original_request = cm.request

    def request(self: Any, data: Any, addr: Any = None) -> bool:  # noqa: ANN401 - cpppo's request state is an untyped dotdict
        if data and self.FWD_OPEN_CTX in data:
            return _forward_open(self, data, addr, original_request)
        elif data and self.FWD_CLOS_CTX in data and _IMPLICIT_ADAPTER is not None:
            closed: bool = original_request(self, data, addr=addr)
            fc = data.forward_close
            _IMPLICIT_ADAPTER.close((int(fc.O_vendor), int(fc.O_serial), int(fc.connection_serial)))
            return closed
        elif data and "request.input" in data and addr not in self.forwards:
            # An unconnected request still in raw form: check its path before
            # cpppo routes it, since cpppo asserts on a missing target.
            raw = bytes(bytearray(data.request.input))
            reply = _request_error(self, raw) if raw else None
            if reply is not None:
                data.request.input = bytearray(reply)
                return True
        handled: bool = original_request(self, data, addr=addr)
        return handled

    cm.request = request
    cm._heracles_request_guard = True


def _install_session_guard() -> None:
    """Reject a SendRRData/SendUnitData whose session handle is not the one registered.

    cpppo serves such a request regardless of its session handle; a
    conformant target returns encapsulation status 0x64 (invalid session
    handle), and cpppo then closes the TCP connection as it does on any
    non-zero encapsulation status.
    """
    manager = ucmm.UCMM
    if getattr(manager, "_heracles_session_guard", False):
        return
    original_request = manager.request

    def request(self: Any, data: Any, addr: Any = None) -> bool | None:  # noqa: ANN401 - cpppo's request state is an untyped dotdict
        if (
            data
            and data.get("enip.command") in _SESSION_COMMANDS
            and data.get("enip.session_handle") != self.sessions.get(addr)
        ):
            data.enip.status = _ENCAP_INVALID_SESSION
            data.enip.pop("input", None)
            return True
        handled: bool | None = original_request(self, data, addr=addr)
        return handled

    manager.request = request
    manager._heracles_session_guard = True


class _LengthGuard:
    """A TCP socket proxy that refuses an encapsulation longer than the specification allows.

    cpppo reads an encapsulation's whole data portion before validating it, so a
    header announcing more than `_MAX_ENCAP_LENGTH` bytes leaves the session
    waiting forever. This proxy follows the frame boundaries of the bytes it
    hands cpppo; at such a header it sends an encapsulation status 0x65 reply
    itself and reports EOF, so cpppo closes the connection. Every other socket
    attribute is the wrapped socket's.
    """

    def __init__(self, conn: socket.socket) -> None:
        """Wrap ``conn``, starting at a frame boundary."""
        self._conn = conn
        self._header = bytearray()
        self._payload_left = 0
        self._rejected: bytes | None = None

    def __getattr__(self, name: str) -> Any:  # noqa: ANN401 - delegates any socket attribute
        """Delegate every attribute but ``recv`` to the wrapped socket."""
        return getattr(self._conn, name)

    def recv(self, size: int) -> bytes:
        """Return the bytes before an over-long header, then EOF once it is refused."""
        if self._rejected is not None:
            return self._refuse()
        chunk = self._conn.recv(size)
        cut = self._scan(chunk)
        if cut is None:
            return chunk
        # Hand cpppo the complete frames first; refuse on its next read.
        return chunk[:cut] if cut else self._refuse()

    def _scan(self, chunk: bytes) -> int | None:
        """Track frame boundaries over ``chunk``; return where an over-long header starts in it."""
        i = 0
        while i < len(chunk):
            if self._payload_left:
                step = min(self._payload_left, len(chunk) - i)
                self._payload_left -= step
                i += step
                continue
            start = i - len(self._header)
            take = chunk[i : i + _ENCAP_HEADER.size - len(self._header)]
            self._header += take
            i += len(take)
            if len(self._header) < 4:
                continue
            length = int.from_bytes(self._header[2:4], "little")
            if length > _MAX_ENCAP_LENGTH:
                self._rejected = bytes(self._header)
                return max(start, 0)
            if len(self._header) == _ENCAP_HEADER.size:
                self._payload_left = length
                self._header.clear()
        return None

    def _refuse(self) -> bytes:
        """Send the 0x65 reply for the refused header (once) and report EOF."""
        header = (self._rejected or b"").ljust(_ENCAP_HEADER.size, b"\0")
        if self._rejected:
            command, _, session, _, context, _ = _ENCAP_HEADER.unpack(header)
            reply = _ENCAP_HEADER.pack(command, 0, session, _ENCAP_INVALID_LENGTH, context, 0)
            with contextlib.suppress(OSError):
                self._conn.sendall(reply)
            self._rejected = b""
        return b""


def _install_length_guard() -> None:
    """Serve every cpppo TCP session through a `_LengthGuard`.

    cpppo's server loop resolves its per-connection target, ``enip_srv``, from
    its module when the server starts, so replacing it there wraps each
    accepted socket.
    """
    if getattr(enip_main.enip_srv, "_heracles_length_guard", False):
        return
    original_srv = enip_main.enip_srv

    def enip_srv(conn: socket.socket, addr: Any, **kwds: Any) -> Any:  # noqa: ANN401 - cpppo's server target is untyped
        if conn.type == socket.SOCK_STREAM:
            conn = cast("socket.socket", _LengthGuard(conn))
        return original_srv(conn, addr, **kwds)

    enip_srv._heracles_length_guard = True  # type: ignore[attr-defined]
    enip_main.enip_srv = enip_srv


def _install_read_only_guard(read_only: list[Any]) -> None:
    """Refuse a client write to a Read Only (``input``) tag with CIP status 0x0F.

    A Logix controller refuses an external write to a tag whose External
    Access is Read Only with a privilege violation; cpppo would accept it and
    the next sync would silently revert it. Wraps the request handler of the
    running Message Router instance (the one cpppo serves tags from), so the
    guard covers unconnected, connected and Multiple Service Packet writes, and
    goes away with the instance on ``stop``.

    Args:
        read_only: the cpppo ``Attribute`` of each Read Only tag.
    """
    # cpppo creates its CIP objects on the first request; create them now to wrap the router.
    logix.setup()
    router = device.lookup(_MESSAGE_ROUTER_CLASS, 1)
    protected = {id(attribute) for attribute in read_only}
    original_request = router.request

    def request(data: Any, addr: Any = None) -> bool:  # noqa: ANN401 - cpppo's request state is an untyped dotdict
        context = next((c for c in _WRITE_SERVICES if c in data), None)
        if context is not None and not data.get("service", 0) & _REPLY_BIT:
            try:
                attribute = device.lookup(*device.resolve(data.path, attribute=1))
            except Exception:
                attribute = None
            if attribute is not None and id(attribute) in protected:
                data.service = _WRITE_SERVICES[context] | _REPLY_BIT
                data.status = _CIP_PRIVILEGE_VIOLATION
                data.pop("status_ext", None)
                data.input = bytearray(router.produce(data))
                return True
        handled: bool = original_request(data, addr=addr)
        return handled

    router.request = request


class _UdpListResponder:
    """Answers EtherNet/IP discovery over UDP: ListIdentity, ListServices, ListInterfaces.

    cpppo's own UDP server thread never checks its stop signal while waiting
    for a datagram, so it would keep the port bound after ``stop``. This
    responder owns its socket and thread instead and closes both on ``stop``;
    each reply is still built by cpppo's encapsulation parser and UCMM, so it is
    byte-for-byte the reply the TCP side gives. Other commands are not valid
    over UDP and are dropped.
    """

    def __init__(self, host: str, port: int) -> None:
        """Describe the UDP endpoint to bind."""
        self._address = (host, port)
        self._stop = threading.Event()
        self._sock: socket.socket | None = None
        self._thread: threading.Thread | None = None

    def start(self) -> None:
        """Bind the UDP port and start answering on a daemon thread."""
        sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        sock.bind(self._address)
        sock.settimeout(_UDP_POLL)
        self._sock = sock
        self._thread = threading.Thread(target=self._serve, args=(sock,), daemon=True)
        self._thread.start()

    def _serve(self, sock: socket.socket) -> None:
        """Answer each valid List* datagram until stopped."""
        while not self._stop.is_set():
            try:
                message, peer = sock.recvfrom(_UDP_MAX_DATAGRAM)
            except TimeoutError:
                continue
            except OSError:
                return
            reply = _udp_reply(message, peer)
            if reply is not None:
                with contextlib.suppress(OSError):
                    sock.sendto(reply, peer)

    def stop(self) -> None:
        """Stop the thread and close the socket, releasing the UDP port."""
        self._stop.set()
        if self._thread is not None:
            self._thread.join()
            self._thread = None
        if self._sock is not None:
            self._sock.close()
            self._sock = None


def _udp_reply(message: bytes, peer: tuple[str, int]) -> bytes | None:
    """Return cpppo's reply to a UDP List* request, or None for anything else.

    Args:
        message: one datagram, a whole encapsulation.
        peer: the sender's address.

    Returns:
        The encoded encapsulation reply, or None when the datagram is not a
        complete ListIdentity/ListServices/ListInterfaces request.
    """
    if (
        len(message) < _ENCAP_HEADER.size
        or _ENCAP_HEADER.unpack_from(message)[0] not in _UDP_COMMANDS
    ):
        return None
    data = dotdict()
    try:
        with (
            enip_parser.enip_machine(name="enip_udp", context="enip") as machine,
            contextlib.closing(
                machine.run(path="request", source=rememberable(message), data=data)
            ) as engine,
        ):
            for _, state in engine:
                # The whole datagram is in the source; needing more means it was truncated.
                if state is None:
                    return None
        # A device reports the address of the interface the request came in on
        _set_interface_address(_local_address(peer[0]))
        if not logix.process(peer, data=data):
            return None
        return bytes(enip_parser.enip_encode(data.response.enip))
    except Exception:
        _logger.debug("ethernet_ip UDP request dropped", extra={"peer": peer[0]})
        return None


@dataclass(frozen=True)
class ImplicitIo:
    """A binding's class 1 I/O settings: assemblies, and a scanner's RPI and timeout.

    ``rpi_ms`` and ``timeout_multiplier`` (the Forward Open code, 0-7 for x4
    to x512) apply to a scanner, which listens for its adapter's datagrams on
    ``io_host`` (every interface by default); ``io_port`` is the UDP port both
    ends use.
    """

    input_assembly: int = DEFAULT_INPUT_ASSEMBLY
    output_assembly: int = DEFAULT_OUTPUT_ASSEMBLY
    config_assembly: int = DEFAULT_CONFIG_ASSEMBLY
    rpi_ms: float = 50.0
    timeout_multiplier: int = 0
    io_port: int = IO_PORT
    io_host: str = _ANY_HOST


class _ImplicitAdapter:
    """The server's class 1 side: accepts scanners' connections and exchanges its assemblies.

    It produces its ``input`` tags as the T->O assembly and writes a running
    scanner's O->T assembly into its ``output`` tags, which the server's sync
    carries to the backend like any client write.
    """

    def __init__(
        self, server: _EnipServer, host: str, io: ImplicitIo, tags: tuple[tuple[str, str, str], ...]
    ) -> None:
        """Lay the assemblies out from the served tags and prepare the I/O exchange."""
        self._server = server
        self._io = io
        self.assemblies = AdapterAssemblies(
            io.input_assembly,
            io.output_assembly,
            io.config_assembly,
            AssemblyLayout.of((t, c) for t, c, d in tags if d == "input"),
            AssemblyLayout.of((t, c) for t, c, d in tags if d == "output"),
        )
        self._exchange = IoExchange(
            host,
            io.io_port,
            produce=self._produce,
            consume=self._consume,
            rx_run_idle=True,
            tx_run_idle=False,
        )

    def start(self) -> None:
        """Bind the I/O port and advertise class 0/1 UDP in ListServices, as an adapter does.

        Raises:
            OSError: if the port cannot be bound.
        """
        self._exchange.start()
        ucmm.UCMM.LISTSVCS_CIP_ENCAP = _LISTSVCS_ENCAP | ucmm.UCMM.LISTSVCS_CIP_UDP

    def open(self, fo: Any, addr: Any) -> None:  # noqa: ANN401 -- cpppo's reply dotdict and peer
        """Start exchanging with the scanner whose Forward Open cpppo just accepted."""
        key = (int(fo.O_vendor), int(fo.O_serial), int(fo.connection_serial))
        rpi = int(fo.T_O.RPI) / 1e6
        timeout = int(fo.O_T.RPI) / 1e6 * timeout_multiplier(int(fo.connection_timeout_multiplier))
        self._exchange.add(
            key,
            (addr[0], self._io.io_port),
            rx_id=int(fo.O_T.connection_ID),
            tx_id=int(fo.T_O.connection_ID),
            rpi=rpi,
            timeout=timeout,
        )
        _logger.info(
            "ethernet_ip implicit connection opened", extra={"peer": addr[0], "rpi_s": rpi}
        )

    def close(self, key: tuple[int, int, int]) -> None:
        """End a connection a Forward Close names."""
        if self._exchange.remove(key):
            _logger.info("ethernet_ip implicit connection closed", extra={"connection": key})

    def _produce(self) -> bytes:
        """Return the input assembly from the served tags' current values."""
        values = {tag: self._server.read(tag) for tag, _ in self.assemblies.inputs.members}
        return self.assemblies.inputs.encode(values)

    def _consume(self, data: bytes, run: bool | None) -> None:
        """Write a running scanner's output assembly into the served output tags."""
        if not run:
            # Idle: the scanner's outputs are not live, so they are not applied
            return
        for tag, value in self.assemblies.outputs.decode(data).items():
            self._server.publish(tag, value)

    @property
    def connections(self) -> int:
        """The number of live implicit connections."""
        return self._exchange.links

    def stop(self) -> None:
        """Close every connection and the I/O port, and stop advertising class 0/1."""
        self._exchange.stop()
        ucmm.UCMM.LISTSVCS_CIP_ENCAP = _LISTSVCS_ENCAP


#: The ListServices capability cpppo advertises: CIP encapsulation only. An
#: adapter adds class 0/1 UDP to it while it runs.
_LISTSVCS_ENCAP = ucmm.UCMM.LISTSVCS_CIP_ENCAP
#: A class 1 Forward Open's transport class/trigger byte: class 1, cyclic.
_CLASS1_CYCLIC = 0x01
#: The process's class 1 adapter: cpppo's Connection Manager is module-global,
#: so its Forward Open guard reaches the adapter here (one server per process).
_IMPLICIT_ADAPTER: _ImplicitAdapter | None = None


@dataclass(frozen=True)
class EnipIdentity:
    """The Identity object (class 0x01) a server serves and announces in ListIdentity.

    The defaults stay a Logix controller (vendor 1, device type 14), the
    device whose tag services the server emulates, so Logix clients that
    read it (pycomm3) recognise what they talk to. The revision stays below
    21: newer Logix revisions use Symbol Instance Addressing, which the
    server does not serve. ``serial_number`` 0 derives one per node.
    """

    vendor_id: int = 1
    device_type: int = 14
    product_code: int = 54
    revision: tuple[int, int] = (20, 11)
    serial_number: int = 0
    product_name: str = "1756-L61/B LOGIX5561"

    def __post_init__(self) -> None:
        """Check the fields fit their CIP types and the revision stays symbolic.

        Raises:
            ValueError: naming the first field out of range.
        """
        for label, value, high in (
            ("vendor_id", self.vendor_id, 0xFFFF),
            ("device_type", self.device_type, 0xFFFF),
            ("product_code", self.product_code, 0xFFFF),
            ("serial_number", self.serial_number, 0xFFFFFFFF),
        ):
            if not 0 <= value <= high:
                raise ValueError(f"{label} {value} is not 0 to {high}")
        major, minor = self.revision
        if not (1 <= major < _INSTANCE_ID_ADDRESSING_REVISION and 0 <= minor <= 0xFF):
            raise ValueError(
                f"revision {major}.{minor} must be 1.0 to "
                f"{_INSTANCE_ID_ADDRESSING_REVISION - 1}.255 (no Symbol Instance Addressing)"
            )
        if not 0 < len(self.product_name.encode()) <= _SSTRING_MAX:
            raise ValueError(f"product_name must be 1 to {_SSTRING_MAX} bytes")

    def serial_for(self, node: str) -> int:
        """Return the serial number to serve: the configured one, or one derived from node."""
        return self.serial_number or (zlib.crc32(node.encode()) or 1)


#: An SSTRING's longest content, and the Identity object's operational state.
_SSTRING_MAX = 255
_STATE_OPERATIONAL = 3


def _apply_identity(identity: EnipIdentity) -> None:
    """Write identity into cpppo's Identity object instance, in operational state."""
    major, minor = identity.revision
    values: dict[int, object] = {
        1: identity.vendor_id,
        2: identity.device_type,
        3: identity.product_code,
        # The revision INT carries the major in its low byte, the minor in its high one
        4: major | (minor << 8),
        6: identity.serial_for(socket.gethostname()),
        7: identity.product_name,
        8: _STATE_OPERATIONAL,
    }
    for attribute_id, value in values.items():
        attribute = device.lookup(_IDENTITY_CLASS, 1, attribute_id)
        if attribute is not None:
            attribute[0] = value


#: The Identity object's class, and the TCP/IP Interface object's class and
#: its Interface Configuration attribute (which ListIdentity reports).
_IDENTITY_CLASS = 0x01
_TCPIP_CLASS = 0xF5
_TCPIP_INTERFACE_CONFIGURATION = 5


def _set_interface_address(address: str) -> None:
    """Set the IP address the TCP/IP object holds, and ListIdentity therefore reports."""
    attribute = device.lookup(_TCPIP_CLASS, 1, _TCPIP_INTERFACE_CONFIGURATION)
    if attribute is not None:
        attribute[0] = dotdict(ip_address=address)


def _primary_address() -> str:
    """Return the node's primary address: its hostname's, as Docker writes it in /etc/hosts."""
    try:
        return socket.gethostbyname(socket.gethostname())
    except OSError:
        return _LOOPBACK


def _local_address(peer: str) -> str:
    """Return the local address the kernel routes replies to peer from.

    Connecting a UDP socket sends nothing; it only picks the route, so a
    server bound to every interface learns which one a request arrived on.
    """
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as probe:
        try:
            probe.connect((peer, _DISCARD_PORT))
        except OSError:
            return _LOOPBACK
        return str(probe.getsockname()[0])


#: Any port serves to pick a route; nothing is sent to it.
_DISCARD_PORT = 9


class _EnipServer:
    """A cpppo EtherNet/IP server run on its own daemon thread.

    cpppo's server entry point blocks serving and builds the served tags from its
    argument list, so the lifecycle is owned here: the thread runs the TCP
    server, the tag attributes are captured once it is listening (to publish/read
    values through), and ``stop`` signals the server's control dict and joins the
    thread. Once listening, it also installs the Symbol Object browse, the
    connected Write Tag trim and the conformance guards, and starts the UDP
    discovery responder.
    """

    def __init__(
        self,
        host: str,
        port: int,
        tags: tuple[tuple[str, str, str], ...],
        identity: EnipIdentity,
    ) -> None:
        """Describe the endpoint, the (tag, cip_type, direction) triples served and the identity."""
        self._host = host
        self._port = port
        self._tags = tags
        self._identity = identity
        self._control = apidict(timeout=_CONTROL_TIMEOUT)
        self._thread: threading.Thread | None = None
        self._attributes: dict[str, Any] = {}
        self._udp: _UdpListResponder | None = None

    def start(self) -> None:
        """Start the TCP server and UDP responder, wait until listening, install the extensions.

        Raises:
            RuntimeError: if the server does not begin listening within the timeout.
            OSError: if the UDP port cannot be bound.
        """
        # cpppo's UDP server cannot be stopped (see _UdpListResponder): run it TCP only.
        argv = ["--address", f"{self._host}:{self._port}", "--no-udp"]
        argv += [f"{tag}={cip_type}" for tag, cip_type, _ in self._tags]
        _install_length_guard()
        self._thread = threading.Thread(
            target=lambda: enip_main.main(argv=argv, server={"control": self._control}),
            daemon=True,
        )
        self._thread.start()
        self._await_listening()
        self._attributes = {tag: enip_main.tags[tag].attribute for tag, _, _ in self._tags}
        _install_symbol_object(
            [
                (tag, cip_type, _external_access_for(direction))
                for tag, cip_type, direction in self._tags
            ]
        )
        _install_connected_write_trim()
        _install_request_guards()
        _install_session_guard()
        _install_read_only_guard(
            [self._attributes[tag] for tag, _, direction in self._tags if direction == "input"]
        )
        _apply_identity(self._identity)
        # Until a UDP request names its interface, report the bound or primary one
        bound = self._host not in ("", _ANY_HOST)
        _set_interface_address(self._host if bound else _primary_address())
        self._udp = _UdpListResponder(self._host, self._port)
        self._udp.start()

    def _await_listening(self) -> None:
        probe_host = self._host if self._host not in ("", _ANY_HOST) else _LOOPBACK
        deadline = time.monotonic() + _START_TIMEOUT
        while time.monotonic() < deadline:
            try:
                socket.create_connection((probe_host, self._port), timeout=0.2).close()
                return
            except OSError:
                time.sleep(0.05)
        raise RuntimeError(f"ethernet/ip server did not start within {_START_TIMEOUT}s")

    def publish(self, tag: str, value: SignalValue) -> None:
        """Update a served tag's value for clients to read."""
        self._attributes[tag].value = value

    def read(self, tag: str) -> SignalValue:
        """Return a served tag's current value (its own, or a client's last write)."""
        value: SignalValue = self._attributes[tag].value
        return value

    def stop(self) -> None:
        """Stop the UDP responder, signal the server to finish and join its thread."""
        if self._udp is not None:
            self._udp.stop()
            self._udp = None
        self._control["done"] = True
        if self._thread is not None:
            self._thread.join(timeout=_START_TIMEOUT)
            self._thread = None
        enip_main.tags.clear()
        device.lookup_reset()
        logix.setup_reset()


def _route_options(route_path: str | None) -> dict[str, Any]:
    """Translate a client's ``route_path`` option into cpppo request keywords.

    ``None`` keeps cpppo's default (backplane port 1, slot 0, i.e. ``"1/0"``);
    an empty string sends unrouted requests straight to the device's own
    Message Router, as a Micro800 or a drive expects; any other value is a
    ``port/link[/port/link...]`` route.

    Raises:
        ValueError: if the route is not a valid port/link sequence.
    """
    if route_path is None:
        return {}
    if not route_path.strip():
        return {"route_path": False, "send_path": ""}
    try:
        parsed = device.parse_route_path(route_path)
    except Exception as error:
        # cpppo signals a bad route with whatever its parsing step raises.
        raise ValueError(f"invalid route_path {route_path!r}: {error}") from error
    if not parsed or any(not isinstance(segment, dict) for segment in parsed):
        raise ValueError(f"invalid route_path {route_path!r}: want port/link[/port/link...]")
    return {"route_path": parsed}


class EthernetIpStack(ProtocolStack):
    """An EtherNet/IP stack: serve the node's tags, or poll a remote's, by role."""

    #: Seconds a client waits to connect, or for a reply, before dropping the session.
    DEFAULT_TIMEOUT = 5.0

    def __init__(
        self,
        medium: IpMedium,
        backend: IoBackend,
        signals: Mapping[str, str],
        *,
        interval: float = DEFAULT_INTERVAL,
        timeout: float = DEFAULT_TIMEOUT,
        route_path: str | None = None,
        implicit: ImplicitIo | None = None,
        identity: EnipIdentity | None = None,
    ) -> None:
        """Wire the stack to its endpoint, backend, and signal-to-address map.

        ``timeout`` bounds a client's connect and each request/reply exchange,
        so a peer that never answers cannot stall the poll (or ``stop``).
        ``route_path`` is the client's Unconnected Send route (see
        `_route_options`). Both only affect the client role. ``implicit``
        turns class 1 I/O on: a server also serves its tags as assemblies
        to scanners; a client becomes a scanner, exchanging its tags as
        assemblies instead of polling them.

        Raises:
            ValueError: if an address or the route path is invalid.
        """
        self._medium = medium
        self._backend = backend
        self._points = {name: _parse_tag(address) for name, address in signals.items()}
        self._interval = interval
        self._timeout = timeout
        self._route = _route_options(route_path)
        self._server: _EnipServer | None = None
        self._conn: Any = None
        self._output_shadow = ChangeShadow()
        self._unencodable: set[str] = set()
        self._implicit = implicit
        self._identity = identity or EnipIdentity()
        self._adapter: _ImplicitAdapter | None = None
        self._scanner: Any = None
        self._exchange: IoExchange | None = None
        self._worker: PeriodicThread | None = None

    def start(self) -> None:
        """Begin serving (server role) or polling (client role); idempotent."""
        if self.is_running:
            return
        if self._medium.role == "server":
            self._start_server()
        else:
            self._start_client()

    def _start_server(self) -> None:
        server = _EnipServer(
            self._medium.host, self._medium.port, tuple(self._points.values()), self._identity
        )
        try:
            server.start()
        except Exception:
            # server.start() can raise after already spawning its server
            # thread (e.g. it never begins listening within its own
            # timeout); stop it here so a caller that retries start() does
            # not leak that thread/socket behind a fresh _EnipServer.
            server.stop()
            raise
        self._server = server
        if self._implicit is not None:
            self._start_adapter(server, self._implicit)
        # Seed the shadow with each output tag's just-registered default (cpppo
        # zeroes it), so the first sync doesn't mistake that default for a
        # client write and push it into the backend, clobbering whatever
        # value the backend already holds for it.
        for tag, _, direction in self._points.values():
            if direction == "output":
                self._output_shadow.seed(tag, server.read(tag))
        self._sync()
        self._worker = PeriodicThread(self._interval, self._sync)
        self._worker.start()

    def _start_adapter(self, server: _EnipServer, io: ImplicitIo) -> None:
        """Serve the tags as io's assemblies to class 1 scanners.

        Raises:
            OSError: if the I/O port cannot be bound.
        """
        global _IMPLICIT_ADAPTER
        adapter = _ImplicitAdapter(server, self._medium.host, io, tuple(self._points.values()))
        try:
            adapter.start()
        except OSError:
            server.stop()
            self._server = None
            raise
        self._adapter = adapter
        _IMPLICIT_ADAPTER = adapter

    def _sync(self) -> None:
        """Push ``input`` tags backend->wire and pull changed ``output`` tags wire->backend."""
        server = self._server
        if server is None:
            return
        for name, (tag, cip_type, direction) in self._points.items():
            dtype = _CIP_TYPE_DTYPE[cip_type]
            if direction == "input":
                server.publish(tag, self._backend.read_point(PointRef(name, dtype)))
            else:
                current = server.read(tag)
                if self._output_shadow.changed(tag, current):
                    self._backend.write_point(PointRef(name, dtype), current)

    def _start_client(self) -> None:
        self._worker = PeriodicThread(self._interval, self._poll)
        self._worker.start()

    def _poll(self) -> bool:
        """Read the remote's inputs and write its outputs over one kept session, or keep the scan.

        Any failed exchange (network error, ENIP status, a missing or malformed
        reply), or a peer not up yet, drops the session; the next poll
        registers a new one. Returns False when the peer could not be
        connected, so the worker retries soon.
        """
        if self._implicit is not None:
            return self._scan(self._implicit)
        try:
            if self._conn is None:
                self._conn = client.connector(
                    host=self._medium.host, port=self._medium.port, timeout=self._timeout
                )
            with self._conn:
                self._poll_inputs(self._conn)
                self._poll_outputs(self._conn)
        except Exception as error:
            # The session's framing is unknown after any failure, so it is not reused.
            _logger.debug(
                "ethernet_ip poll skipped",
                extra={"host": self._medium.host, "port": self._medium.port, "error": repr(error)},
            )
            connected = self._conn is not None
            self._close_session()
            return connected
        return True

    def _scan(self, io: ImplicitIo) -> bool:
        """Keep a class 1 connection to the adapter open per io; reopen one that timed out.

        Returns False when the adapter could not be reached or refused the
        connection, so the worker retries soon.
        """
        if self._exchange is not None and self._exchange.links:
            return True
        self._close_scan()
        outputs = AssemblyLayout.of((t, c) for t, c, d in self._points.values() if d == "output")
        inputs = AssemblyLayout.of((t, c) for t, c, d in self._points.values() if d == "input")
        rpi_us = int(io.rpi_ms * 1000)
        p2p = enip_defaults.Connection.TYPE_P2P
        path = (
            f'[{{"class":{ASSEMBLY_CLASS}}},{{"instance":{io.config_assembly}}},'
            f'{{"connection":{io.output_assembly}}},{{"connection":{io.input_assembly}}}]'
        )
        try:
            scanner = client.implicit(
                host=self._medium.host,
                port=self._medium.port,
                timeout=self._timeout,
                connection_path=path,
                # cpppo fills the connection parameters in place: dotdicts, not dicts
                O_T=dotdict(size=6 + outputs.size, RPI=rpi_us, type=p2p),
                T_O=dotdict(size=2 + inputs.size, RPI=rpi_us, type=p2p),
                transport_class_triggers=_CLASS1_CYCLIC,
                connection_timeout_multiplier=io.timeout_multiplier,
                **self._route,
            )
        except Exception as error:
            _logger.debug(
                "ethernet_ip forward open failed",
                extra={"host": self._medium.host, "error": repr(error)},
            )
            return False
        fo = scanner.established.forward_open
        exchange = IoExchange(
            io.io_host,
            io.io_port,
            produce=lambda: outputs.encode(
                {
                    t: self._backend.read_point(PointRef(n, _CIP_TYPE_DTYPE[c]))
                    for n, (t, c, d) in self._points.items()
                    if d == "output"
                }
            ),
            consume=lambda data, _run: self._take_inputs(inputs, data),
            rx_run_idle=False,
            tx_run_idle=True,
        )
        try:
            exchange.start()
        except OSError:
            scanner.close()
            raise
        exchange.add(
            (int(fo.O_vendor), int(fo.O_serial), int(fo.connection_serial)),
            (self._medium.host, io.io_port),
            rx_id=int(fo.T_O.connection_ID),
            tx_id=int(fo.O_T.connection_ID),
            rpi=rpi_us / 1e6,
            timeout=rpi_us / 1e6 * timeout_multiplier(io.timeout_multiplier),
        )
        self._scanner, self._exchange = scanner, exchange
        _logger.info(
            "ethernet_ip implicit connection established", extra={"host": self._medium.host}
        )
        return True

    def _take_inputs(self, inputs: AssemblyLayout, data: bytes) -> None:
        """Write the adapter's input assembly into the scanner's ``input`` points."""
        values = inputs.decode(data)
        for name, (tag, cip_type, direction) in self._points.items():
            if direction == "input" and tag in values:
                self._backend.write_point(PointRef(name, _CIP_TYPE_DTYPE[cip_type]), values[tag])

    def _close_scan(self) -> None:
        """Stop the I/O exchange and Forward Close the connection, if any."""
        if self._exchange is not None:
            self._exchange.stop()
            self._exchange = None
        if self._scanner is not None:
            with contextlib.suppress(Exception):
                self._scanner.close()
            self._scanner = None

    def _close_session(self) -> None:
        """Close the client session, if any."""
        if self._conn is not None:
            with contextlib.suppress(OSError):
                self._conn.close()
            self._conn = None

    def _poll_inputs(self, conn: Any) -> None:  # noqa: ANN401 - cpppo's connector is untyped
        """Read the remote's ``input`` tags into the backend."""
        points = [
            (name, tag, cip_type)
            for name, (tag, cip_type, d) in self._points.items()
            if d == "input"
        ]
        if not points:
            return
        operations = client.parse_operations([tag for _, tag, _ in points], **self._route)
        results = conn.synchronous(operations=operations, timeout=self._timeout)
        for (name, _tag, cip_type), result in zip(points, results, strict=False):
            _, _, _, _, status, value = result
            if status == 0 and value:
                self._backend.write_point(PointRef(name, _CIP_TYPE_DTYPE[cip_type]), value[0])

    def _poll_outputs(self, conn: Any) -> None:  # noqa: ANN401 - cpppo's connector is untyped
        """Write the backend's ``output`` tags to the remote, one request per tag.

        A value its CIP type cannot encode skips only that tag's write; a
        rejected write is simply retried on the next poll.
        """
        for name, (tag, cip_type, direction) in self._points.items():
            if direction != "output":
                continue
            value = self._backend.read_point(PointRef(name, _CIP_TYPE_DTYPE[cip_type]))
            if not self._track_encodable(name, value, cip_type):
                continue
            operations = client.parse_operations(
                [f"{tag}={_wire_literal(value, cip_type)}"], **self._route
            )
            # Drain the generator so the write is actually sent.
            list(conn.synchronous(operations=operations, timeout=self._timeout))

    def _track_encodable(self, name: str, value: SignalValue, cip_type: str) -> bool:
        """Whether ``value`` fits ``cip_type``, logging only when that changes for ``name``."""
        encodable = _encodable(value, cip_type)
        if not encodable and name not in self._unencodable:
            self._unencodable.add(name)
            _logger.warning(
                "ethernet_ip output value does not fit its CIP type; write skipped",
                extra={"signal": name, "value": value, "cip_type": cip_type},
            )
        elif encodable and name in self._unencodable:
            self._unencodable.discard(name)
            _logger.info(
                "ethernet_ip output value fits its CIP type again",
                extra={"signal": name, "cip_type": cip_type},
            )
        return encodable

    def stop(self) -> None:
        """Stop the worker and release the server or client; safe when stopped."""
        global _IMPLICIT_ADAPTER
        if self._worker is not None:
            self._worker.stop()
            self._worker = None
        self._close_session()
        self._close_scan()
        if self._adapter is not None:
            self._adapter.stop()
            if _IMPLICIT_ADAPTER is self._adapter:
                _IMPLICIT_ADAPTER = None
            self._adapter = None
        if self._server is not None:
            self._server.stop()
            self._server = None

    @property
    def is_running(self) -> bool:
        """Whether the stack is currently serving or polling."""
        return self._worker is not None
