"""OPC-UA stack: an asyncua server or client on the IoBackend seam.

A server publishes its ``input`` nodes and takes clients' writes to its
``output`` nodes; a client follows a remote's ``input`` nodes, by subscription
(the default, as an HMI does) or by polling (as some SCADA drivers do), and
writes an ``output`` node when its value changes. An address is a NodeId string
(``ns=2;s=Level``, ``nsu=urn:plant;s=Level`` or ``i=1001``), optionally
suffixed with an OPC UA built-in type and a direction in either order
(``"ns=2;s=Mode:int16:output"``); only trailing segments naming one are
qualifiers, so an identifier may itself hold colons. A bare address is a
``Float`` input. A server places a dotted string identifier (``Tank.Level``)
in a folder per prefix (``Tank``), as Kepware and Siemens servers browse.

asyncua is asyncio-only, so both roles run on a private event loop thread that
the synchronous `PeriodicThread` schedules each cycle onto. The server and the
client each keep one session for the stack's lifetime; a client whose session
fails reopens it on the next cycle, while a Bad status on one node only skips
that node. A server builds its address space in `prepare`, which takes about a
second, and only opens its endpoint in `start`.
"""

from __future__ import annotations

import contextlib
import logging
import math
from collections.abc import Mapping
from dataclasses import dataclass, field
from datetime import UTC, datetime
from pathlib import Path
from typing import Any, NamedTuple, cast

from asyncua import Client, Node, Server, ua
from asyncua.common.subscription import DataChangeNotif
from asyncua.common.ua_utils import data_type_to_variant_type
from asyncua.crypto import security_policies
from asyncua.crypto.permission_rules import User, UserRole
from asyncua.crypto.truststore import TrustStore
from asyncua.crypto.validator import CertificateValidator, CertificateValidatorOptions
from asyncua.ua import uaerrors

from runner.process_memory import SignalValue
from runner.protocols.backend import IoBackend, PointRef, SignalDType, zero
from runner.protocols.base import (
    DEFAULT_INTERVAL,
    ChangeShadow,
    EventLoopThread,
    IpMedium,
    PeriodicThread,
    ProtocolStack,
    parse_qualifiers,
    saturate,
    to_float32,
)

_logger = logging.getLogger(__name__)

#: The OPC UA built-in types an address may declare, by their lowercase name.
_TYPES: dict[str, ua.VariantType] = {
    "boolean": ua.VariantType.Boolean,
    "sbyte": ua.VariantType.SByte,
    "byte": ua.VariantType.Byte,
    "int16": ua.VariantType.Int16,
    "uint16": ua.VariantType.UInt16,
    "int32": ua.VariantType.Int32,
    "uint32": ua.VariantType.UInt32,
    "int64": ua.VariantType.Int64,
    "uint64": ua.VariantType.UInt64,
    "float": ua.VariantType.Float,
    "double": ua.VariantType.Double,
}
#: The type of an address that names none: an analog value, as PLCs publish it.
_DEFAULT_TYPE = "float"
#: Each integer type's range, which a served value saturates to.
_INTEGER_RANGES: dict[ua.VariantType, tuple[int, int]] = {
    ua.VariantType.SByte: (-(2**7), 2**7 - 1),
    ua.VariantType.Byte: (0, 2**8 - 1),
    ua.VariantType.Int16: (-(2**15), 2**15 - 1),
    ua.VariantType.UInt16: (0, 2**16 - 1),
    ua.VariantType.Int32: (-(2**31), 2**31 - 1),
    ua.VariantType.UInt32: (0, 2**32 - 1),
    ua.VariantType.Int64: (-(2**63), 2**63 - 1),
    ua.VariantType.UInt64: (0, 2**64 - 1),
}
#: The client's ways to follow its inputs: a subscription or a periodic Read.
MODES = ("subscription", "poll")

#: A security policy's asyncua client class and server endpoint prefix, by
#: the policy's OPC UA name.
_POLICIES: dict[str, tuple[type[security_policies.SecurityPolicy], str]] = {
    "Basic256Sha256": (security_policies.SecurityPolicyBasic256Sha256, "Basic256Sha256"),
    "Aes128_Sha256_RsaOaep": (
        security_policies.SecurityPolicyAes128Sha256RsaOaep,
        "Aes128Sha256RsaOaep",
    ),
    "Aes256_Sha256_RsaPss": (
        security_policies.SecurityPolicyAes256Sha256RsaPss,
        "Aes256Sha256RsaPss",
    ),
}
#: The policy that neither signs nor encrypts.
POLICY_NONE = "None"
#: The message security modes a secured policy may use.
SECURITY_MODES = ("SignAndEncrypt", "Sign")


@dataclass(frozen=True)
class OpcuaSecurity:
    """A binding's security: policy, mode, PKI files, peers it trusts, and users.

    ``policy`` is ``None`` or one of `_POLICIES`; a secured policy needs the
    node's ``certificate`` and ``private_key`` and a ``trust_dir`` holding the
    certificates (or their CA) of the peers it accepts. ``auto_accept`` skips
    that check, as a misconfigured device does; ``allow_none`` makes a server
    offer the None endpoint too. A server's ``users`` map names to
    passwords; a client logs in as ``username`` when set.
    """

    policy: str = POLICY_NONE
    mode: str = SECURITY_MODES[0]
    application_uri: str = ""
    certificate: str = ""
    private_key: str = ""
    trust_dir: str = ""
    auto_accept: bool = False
    allow_none: bool = False
    users: Mapping[str, str] = field(default_factory=dict)
    username: str = ""
    password: str = ""

    def __post_init__(self) -> None:
        """Check the policy and mode are known and a secured policy has its PKI.

        Raises:
            ValueError: naming the first problem.
        """
        if self.policy != POLICY_NONE and self.policy not in _POLICIES:
            raise ValueError(f"security_policy {self.policy!r} is not None or {sorted(_POLICIES)}")
        if self.mode not in SECURITY_MODES:
            raise ValueError(f"security_mode {self.mode!r} is not one of {SECURITY_MODES}")
        if self.secured and not (self.certificate and self.private_key and self.trust_dir):
            raise ValueError(f"security_policy {self.policy!r} needs a certificate and a key")

    @property
    def secured(self) -> bool:
        """Whether the policy signs (and maybe encrypts) every message."""
        return self.policy != POLICY_NONE

    def server_policies(self) -> list[ua.SecurityPolicyType]:
        """Return the endpoints a server offers: the policy's, plus None when allowed."""
        if not self.secured:
            return [ua.SecurityPolicyType.NoSecurity]
        offered = [getattr(ua.SecurityPolicyType, f"{_POLICIES[self.policy][1]}_{self.mode}")]
        if self.allow_none:
            offered.append(ua.SecurityPolicyType.NoSecurity)
        return offered

    async def validator(self, peer: CertificateValidatorOptions) -> CertificateValidator | None:
        """Return the check a peer's certificate must pass, or None to accept any.

        A secured binding trusts the certificates (or CAs) in its trust_dir,
        and checks the peer's validity, application URI and key usages.
        """
        if not self.secured or self.auto_accept:
            return None
        store = TrustStore([Path(self.trust_dir)], [])
        await store.load()
        return CertificateValidator(CertificateValidatorOptions.TRUSTED_VALIDATION | peer, store)


@dataclass(frozen=True)
class OpcuaIdentity:
    """What an application tells its peers it is: its description and, for a server, BuildInfo.

    A server announces ``application_name`` and ``product_uri`` in every
    endpoint's ApplicationDescription and serves all fields under
    ServerStatus.BuildInfo; a client sends its name and product URI in
    CreateSession. The defaults are a generic device's, replacing asyncua's
    own, which name the library; an empty ``application_name`` derives
    ``<product_name> OPC UA Server`` (or ``Client``).
    """

    application_name: str = ""
    manufacturer_name: str = "Generic Automation"
    product_name: str = "IO-100"
    product_uri: str = "urn:generic-automation:io-100"
    software_version: str = "1.0"
    build_number: str = "1"
    build_date: datetime = datetime(2024, 1, 15, tzinfo=UTC)

    async def apply_to_server(self, server: Server) -> None:
        """Set a server's application description and BuildInfo; call after ``init``."""
        server.set_server_name(self.application_name or f"{self.product_name} OPC UA Server")
        server.product_uri = self.product_uri
        server.manufacturer_name = self.manufacturer_name
        await server.set_build_info(
            self.product_uri,
            self.manufacturer_name,
            self.product_name,
            self.software_version,
            self.build_number,
            self.build_date,
        )

    def apply_to_client(self, client: Client) -> None:
        """Set a client's application description, as CreateSession carries it."""
        client.name = client.description = (
            self.application_name or f"{self.product_name} OPC UA Client"
        )
        client.product_uri = self.product_uri


class _UserManager:
    """asyncua's user manager over a fixed name-to-password map."""

    def __init__(self, users: Mapping[str, str]) -> None:
        """Bind the accepted users."""
        self._users = dict(users)

    def get_user(
        self,
        iserver: object,
        username: str | None = None,
        password: str | None = None,
        certificate: object = None,
    ) -> User | None:
        """Accept a listed user with its password, refuse anything else."""
        del iserver, certificate  # users log in by name and password only
        if (username, password) in self._users.items():
            return User(role=UserRole.User, name=username)
        return None


class _Point(NamedTuple):
    """A signal's parsed address: its NodeId, OPC UA type and direction."""

    node_id: ua.NodeId
    vtype: ua.VariantType
    direction: str

    @property
    def dtype(self) -> SignalDType:
        """The backend type: ``bool``, ``int`` for an integer type, else ``real``."""
        if self.vtype == ua.VariantType.Boolean:
            return "bool"
        return "int" if self.vtype in _INTEGER_RANGES else "real"


def _parse_node(address: str) -> tuple[str, str, str]:
    """Parse ``"NodeId[:type][:direction]"`` into NodeId, type (default ``float``), direction.

    Raises:
        ValueError: if the NodeId is empty or a qualifier is given twice.
    """
    return parse_qualifiers(address, tuple(_TYPES), _DEFAULT_TYPE)


def _parse_point(address: str) -> _Point:
    """Parse an address into a `_Point`, its NodeId decoded by asyncua.

    Raises:
        ValueError: if the address or its NodeId is malformed.
    """
    text, type_name, direction = _parse_node(address)
    try:
        node_id = ua.NodeId.from_string(text)
    except uaerrors.UaError as error:
        raise ValueError(f"invalid OPC-UA NodeId {text!r} in address {address!r}") from error
    return _Point(node_id, _TYPES[type_name], direction)


def _folder_path(node_id: ua.NodeId) -> list[str]:
    """Return the folder names a dotted string identifier sits in (``A.B.C`` -> ``[A, B]``)."""
    if node_id.NodeIdType != ua.NodeIdType.String:
        return []
    return str(node_id.Identifier).split(".")[:-1]


def _check_folders(points: Mapping[str, _Point]) -> None:
    """Reject a string identifier that is also another point's folder (``Tank`` and ``Tank.Level``).

    Raises:
        ValueError: naming both signals.
    """
    folders: dict[tuple[int, str], str] = {}
    for name, point in points.items():
        parts = _folder_path(point.node_id)
        for depth in range(1, len(parts) + 1):
            folders[(point.node_id.NamespaceIndex, ".".join(parts[:depth]))] = name
    for name, point in points.items():
        key = (point.node_id.NamespaceIndex, str(point.node_id.Identifier))
        if point.node_id.NodeIdType == ua.NodeIdType.String and key in folders:
            raise ValueError(
                f"signal {name!r} ({key[1]}) is also the folder of signal {folders[key]!r}"
            )


def _namespace_uri(node_id: ua.NodeId) -> str | None:
    """Return the namespace URI an ``nsu=`` NodeId names, or None for an ``ns=`` one."""
    if isinstance(node_id, ua.ExpandedNodeId):
        return cast("str | None", node_id.NamespaceUri)
    return None


def _in_namespace(node_id: ua.NodeId, index: int) -> ua.NodeId:
    """Return node_id's identifier placed in namespace ``index``."""
    return ua.NodeId(node_id.Identifier, index, node_id.NodeIdType)


def _typed_variant(value: SignalValue, vtype: ua.VariantType) -> tuple[ua.Variant, ua.StatusCode]:
    """Fit a backend value to a node's type; return the Variant and the status it is served with.

    A value outside the type's range is its limit, Uncertain (Part 8, 7.3);
    NaN has no integer and is Bad, which asyncua serves as null. An abstract
    type (BaseDataType, Number) lets asyncua infer the encoding.

    Raises:
        ValueError: if the node's type is neither boolean nor numeric.
    """
    fitted: SignalValue = value
    saturated = False
    if vtype == ua.VariantType.Boolean:
        fitted = bool(value)
    elif vtype in _INTEGER_RANGES:
        fitted, saturated = saturate(value, *_INTEGER_RANGES[vtype])
    elif vtype == ua.VariantType.Float:
        fitted, saturated = to_float32(value)
    elif vtype == ua.VariantType.Double:
        fitted = float(value)
    elif vtype == ua.VariantType.Variant:
        return ua.Variant(value), ua.StatusCode()
    else:
        raise ValueError(f"cannot write a {type(value).__name__} to a {vtype.name} node")
    code = ua.StatusCodes.Good
    if saturated:
        code = (
            ua.StatusCodes.BadOutOfRange
            if math.isnan(value)
            else ua.StatusCodes.UncertainEngineeringUnitsExceeded
        )
    return ua.Variant(fitted, vtype), ua.StatusCode(code)


#: Bound on server init, start and teardown: init builds asyncua's whole
#: standard address space, about 40 s under the coverage gate's tracing.
_INIT_TIMEOUT = 60.0


class _DataChangeHandler:
    """asyncua's subscription callback: store each notified input in the stack's backend."""

    def __init__(self, stack: OpcuaStack, names: Mapping[ua.NodeId, str]) -> None:
        """Bind to the stack and each monitored node's signal name."""
        self._stack = stack
        self._names = names

    def datachange_notification(self, node: Node, val: object, data: DataChangeNotif) -> None:
        """Store a notified value; a node the stack did not monitor is ignored."""
        del val  # the DataValue below carries it with its status
        name = self._names.get(node.nodeid)
        if name is not None:
            self._stack._store_input(name, data.monitored_item.Value)


class OpcuaStack(ProtocolStack):
    """An OPC-UA stack: serve the node's signals, or poll a remote's, by role."""

    #: The URI a server registers for namespace 2 when its binding names none.
    DEFAULT_NAMESPACE_URI = "urn:opcua:objects"

    def __init__(
        self,
        medium: IpMedium,
        backend: IoBackend,
        signals: Mapping[str, str],
        *,
        interval: float = DEFAULT_INTERVAL,
        path: str = "",
        namespace_uri: str = DEFAULT_NAMESPACE_URI,
        mode: str = MODES[0],
        security: OpcuaSecurity | None = None,
        identity: OpcuaIdentity | None = None,
    ) -> None:
        """Wire the stack to its endpoint, backend, and signal-to-NodeId map.

        Args:
            medium: The endpoint to bind or dial.
            backend: The node's data table.
            signals: Each signal's address.
            interval: The sync or poll period, in seconds; also the client's
                session watchdog period.
            path: The endpoint URL's path (``/plc``); empty for none.
            namespace_uri: The server's URI for namespace 2; index N above 2
                gets ``<namespace_uri>:<N>``.
            mode: How a client follows its inputs: ``subscription`` (monitored
                items published every interval) or ``poll`` (a Read every
                interval).
            security: The binding's security; None for the None policy.
            identity: What the application announces; None for the generic default.

        Raises:
            ValueError: if an address is malformed, a signal's identifier is
                another's folder, or the mode is unknown.
        """
        if mode not in MODES:
            raise ValueError(f"mode {mode!r} is not one of {MODES}")
        self._medium = medium
        self._backend = backend
        self._points = {name: _parse_point(address) for name, address in signals.items()}
        _check_folders(self._points)
        self._mode = mode
        self._security = security or OpcuaSecurity()
        self._identity = identity or OpcuaIdentity()
        self._interval = interval
        self._path = path if not path or path.startswith("/") else f"/{path}"
        self._namespace_uri = namespace_uri
        self._loop = EventLoopThread()
        self._server: Server | None = None
        self._client: Client | None = None
        self._nodes: dict[str, Node] = {}
        self._variant_types: dict[str, ua.VariantType] = {}
        self._wire_shadow = ChangeShadow()
        self._backend_shadow = ChangeShadow()
        self._faults: dict[str, str] = {}
        # Client: the value last written to each output node this session.
        self._written: dict[str, SignalValue] = {}
        # Client: set when asyncua reports the session's connection lost.
        self._lost = False
        self._worker: PeriodicThread | None = None
        self._prepared = False

    def _endpoint_url(self) -> str:
        """Return the ``opc.tcp://host:port[path]`` URL the stack binds or dials."""
        return f"opc.tcp://{self._medium.host}:{self._medium.port}{self._path}"

    def prepare(self) -> None:
        """Start the event loop and, for a server, build its address space; idempotent.

        Nothing listens yet: `start` opens the endpoint.
        """
        if self._prepared:
            return
        self._loop.start()
        try:
            if self._medium.role == "server":
                self._server = self._loop.run(self._init_server(), timeout=_INIT_TIMEOUT)
        except Exception:
            # Leave no loop thread alive that nothing (is_running is worker-based) reports
            self._loop.stop()
            raise
        self._prepared = True

    def start(self) -> None:
        """Begin serving (server role) or polling (client role); idempotent.

        A stack not prepared yet is prepared first.
        """
        if self.is_running:
            return
        self.prepare()
        try:
            if self._medium.role == "server":
                self._start_server()
            else:
                self._start_client()
        except Exception:
            # As in prepare: a server that cannot listen leaves no loop thread behind
            self._server = None
            self._nodes = {}
            self._prepared = False
            self._loop.stop()
            raise

    def _start_server(self) -> None:
        """Open the prepared server's endpoint and start its sync worker.

        Raises:
            RuntimeError: if prepare built no server.
        """
        server = self._server
        if server is None:
            raise RuntimeError("the OPC UA server was not prepared")
        self._loop.run(server.start(), timeout=_INIT_TIMEOUT)
        # The node's initial zero is no client write: seeding it keeps the
        # first sync from pushing it into the backend over the backend's value
        for name, point in self._points.items():
            if point.direction == "output":
                self._wire_shadow.seed(name, zero(point.dtype))
        self._worker = PeriodicThread(self._interval, self._sync)
        self._worker.start()

    async def _init_server(self) -> Server:
        """Build the server and its address space, without listening."""
        security = self._security
        server = Server(user_manager=_UserManager(security.users) if security.users else None)
        await server.init()
        await self._identity.apply_to_server(server)
        server.set_endpoint(self._endpoint_url())
        if security.application_uri:
            await server.set_application_uri(security.application_uri)
        if security.secured:
            await server.load_certificate(security.certificate)
            await server.load_private_key(security.private_key)
            validator = await security.validator(CertificateValidatorOptions.PEER_CLIENT)
            if validator is not None:
                server.set_certificate_validator(validator.validate)
        server.set_security_policy(security.server_policies())
        # Listed users log in by name; without users, sessions are anonymous
        server.set_identity_tokens(
            [ua.UserNameIdentityToken] if security.users else [ua.AnonymousIdentityToken]
        )
        await self._register_namespaces(server)
        objects = server.get_objects_node()
        folders: dict[tuple[int, str], Node] = {}
        for name, point in self._points.items():
            node_id = point.node_id
            uri = _namespace_uri(node_id)
            if uri is not None:
                node_id = _in_namespace(node_id, await server.register_namespace(uri))
            parent = await self._folder(objects, folders, node_id)
            # A dotted identifier browses by its last segment, others by the signal name
            browse = str(node_id.Identifier).split(".")[-1] if _folder_path(node_id) else name
            node = await parent.add_variable(
                node_id,
                ua.QualifiedName(browse, node_id.NamespaceIndex),
                ua.Variant(zero(point.dtype), point.vtype),
                varianttype=point.vtype,
            )
            if point.direction == "output":
                await node.set_writable()
            self._nodes[name] = node
        return server

    @staticmethod
    async def _folder(
        objects: Node, folders: dict[tuple[int, str], Node], node_id: ua.NodeId
    ) -> Node:
        """Return the folder a node sits in, creating each missing level under Objects."""
        parent = objects
        path = _folder_path(node_id)
        for depth in range(1, len(path) + 1):
            key = (node_id.NamespaceIndex, ".".join(path[:depth]))
            if key not in folders:
                folders[key] = await parent.add_folder(
                    ua.NodeId(key[1], key[0]), ua.QualifiedName(path[depth - 1], key[0])
                )
            parent = folders[key]
        return parent

    async def _register_namespaces(self, server: Server) -> None:
        """Register a URI for every index from 2 to the highest ``ns=`` one, so ns=N is index N."""
        highest = max(
            (
                p.node_id.NamespaceIndex
                for p in self._points.values()
                if not _namespace_uri(p.node_id)
            ),
            default=0,
        )
        for index in range(2, highest + 1):
            await server.register_namespace(
                self._namespace_uri if index == 2 else f"{self._namespace_uri}:{index}"
            )

    def _sync(self) -> None:
        """Run one server sync cycle on the loop thread."""
        self._loop.run(self._sync_async())

    async def _sync_async(self) -> None:
        """Push ``input`` nodes backend->wire and reconcile ``output`` nodes both ways.

        An ``output`` node a client wrote since the last cycle goes to the
        backend; otherwise one the backend changed goes to the wire, so a
        client reading a setpoint sees the backend's value.
        """
        for name, point in self._points.items():
            node = self._nodes[name]
            ref = PointRef(name, point.dtype)
            if point.direction == "input":
                await node.write_value(self._served_value(name, point, ref))
                continue
            current = await self._held_value(node)
            backend_value = self._backend.read_point(ref)
            if current is not None and self._wire_shadow.changed(name, current):
                self._backend.write_point(ref, current)
                self._backend_shadow.seed(name, self._backend.read_point(ref))
            elif self._backend_shadow.changed(name, backend_value):
                await node.write_value(self._served_value(name, point, ref))
                # Seed what the node now holds: a Float rounds the backend's double
                self._wire_shadow.seed(name, await self._held_value(node))

    @staticmethod
    async def _held_value(node: Node) -> Any:  # noqa: ANN401 - asyncua's value is untyped
        """Return the value a served node holds: None under a Bad status, as Part 4 7.7.1 says."""
        return (await node.read_data_value(raise_on_bad_status=False)).Value.Value

    def _served_value(self, name: str, point: _Point, ref: PointRef) -> ua.DataValue:
        """Read a point from the backend as a DataValue of its node's type, with its status."""
        variant, status = _typed_variant(self._backend.read_point(ref), point.vtype)
        self._report(name, None if status.is_good() else status.name)
        return ua.DataValue(variant, status, SourceTimestamp=datetime.now(UTC))

    def _start_client(self) -> None:
        """Start the client's poll worker; it connects on its first poll."""
        self._worker = PeriodicThread(self._interval, self._poll)
        self._worker.start()

    def _poll(self) -> bool:
        """Follow the remote's inputs and write its changed outputs over one kept session.

        A failed exchange, a lost connection, or a peer not up yet drops the
        session; the next cycle opens a new one. A Bad status on a single node
        does not. Returns False when the peer could not be connected, so the
        worker retries soon.
        """
        try:
            self._loop.run(self._poll_async())
        except (OSError, TimeoutError, uaerrors.UaError) as error:
            _logger.debug(
                "opcua poll skipped",
                extra={"url": self._endpoint_url(), "error": repr(error)},
            )
            connected = self._client is not None
            self._loop.run(self._close_session())
            return connected
        return True

    async def _poll_async(self) -> None:
        """Connect (and subscribe) if needed, read inputs when polling, write changed outputs.

        Raises:
            ConnectionError: if asyncua reported the kept session's connection lost.
        """
        if self._client is None:
            # The watchdog probes the session at the poll's own pace, not asyncua's 1 s
            client = Client(url=self._endpoint_url(), watchdog_intervall=self._interval)
            client.connection_lost_callback = self._on_connection_lost
            await self._secure(client)
            self._lost = False
            await client.connect()
            self._client = client
            self._nodes = await self._resolve_nodes(client)
            if self._mode == "subscription":
                await self._subscribe(client)
        elif self._lost:
            raise ConnectionError("opc-ua session connection lost")
        if self._mode == "poll":
            await self._read_inputs(self._client)
        await self._write_outputs(self._client)

    async def _secure(self, client: Client) -> None:
        """Apply the binding's identity, credentials and security policy to a new client."""
        security = self._security
        self._identity.apply_to_client(client)
        if security.application_uri:
            client.application_uri = security.application_uri
        if security.username:
            client.set_user(security.username)
            client.set_password(security.password)  # nosemgrep -- an OPC UA session credential
        if not security.secured:
            return
        # Without a server certificate, asyncua reads it from the endpoints first
        await client.set_security(
            _POLICIES[security.policy][0],
            certificate=security.certificate,
            private_key=security.private_key,
            mode=getattr(ua.MessageSecurityMode, security.mode),
        )
        validator = await security.validator(CertificateValidatorOptions.PEER_SERVER)
        if validator is not None:
            client.certificate_validator = validator.validate

    async def _on_connection_lost(self, error: Exception) -> None:
        """Mark the session lost, so the next cycle reopens it."""
        del error  # the next cycle's ConnectionError carries the outcome
        self._lost = True

    async def _subscribe(self, client: Client) -> None:
        """Monitor every input node in one subscription published every interval."""
        names = self._resolved("input")
        if not names:
            return
        period_ms = self._interval * 1000
        handler = _DataChangeHandler(self, {self._nodes[n].nodeid: n for n in names})
        subscription = await client.create_subscription(period_ms, handler)
        results = await subscription.subscribe_data_change(
            [self._nodes[n] for n in names], sampling_interval=period_ms
        )
        for name, result in zip(names, cast("list[int | ua.StatusCode]", results), strict=True):
            if isinstance(result, ua.StatusCode):
                self._report(name, result.name)

    def _store_input(self, name: str, data: ua.DataValue) -> None:
        """Store one input node's DataValue in the backend; a Bad or unusable value is a fault."""
        if data.StatusCode is not None and data.StatusCode.is_bad():
            self._report(name, data.StatusCode.name)
            return
        value = data.Value.Value if data.Value is not None else None
        if value is None:
            self._report(name, "null value")
            return
        try:
            self._backend.write_point(PointRef(name, self._points[name].dtype), value)
        except (TypeError, ValueError, OverflowError) as error:
            # A value its type cannot hold fails this node only
            self._report(name, repr(error))
            return
        self._report(name, None)

    async def _resolve_nodes(self, client: Client) -> dict[str, Node]:
        """Map each point to its remote node, resolving ``nsu=`` URIs once per session.

        A point whose namespace URI the server does not publish is left out
        and reported as a fault.
        """
        namespaces: list[str] | None = None
        nodes: dict[str, Node] = {}
        for name, point in self._points.items():
            node_id = point.node_id
            uri = _namespace_uri(node_id)
            if uri is not None:
                # One NamespaceArray read serves every nsu= point
                if namespaces is None:
                    namespaces = await client.get_namespace_array()
                if uri not in namespaces:
                    self._report(name, f"namespace {uri} not on the server")
                    continue
                node_id = _in_namespace(node_id, namespaces.index(uri))
            nodes[name] = client.get_node(node_id)
        return nodes

    def _resolved(self, direction: str) -> list[str]:
        """Return the names of the resolved points flowing in direction."""
        return [
            name
            for name, point in self._points.items()
            if point.direction == direction and name in self._nodes
        ]

    async def _read_inputs(self, client: Client) -> None:
        """Read every input node in one request and store each Good value in the backend."""
        names = self._resolved("input")
        if not names:
            return
        values = await client.read_attributes([self._nodes[n] for n in names])
        for name, data in zip(names, values, strict=True):
            self._store_input(name, data)

    async def _write_outputs(self, client: Client) -> None:
        """Write the output nodes whose value changed in one request, each in its node's own type.

        A value is written once per session; a rejected write is retried.
        """
        names = self._resolved("output")
        await self._learn_variant_types(client, [n for n in names if n not in self._variant_types])
        written: list[str] = []
        values: list[ua.DataValue] = []
        sent: list[tuple[SignalValue, ua.StatusCode]] = []
        for name in names:
            vtype = self._variant_types.get(name)
            if vtype is None:
                continue
            ref = PointRef(name, self._points[name].dtype)
            try:
                variant, fit = _typed_variant(self._backend.read_point(ref), vtype)
            except ValueError as error:
                self._report(name, str(error))
                continue
            if fit.is_bad():
                self._report(name, fit.name)
                continue
            if name in self._written and self._written[name] == variant.Value:
                continue
            written.append(name)
            sent.append((variant.Value, fit))
            # No SourceTimestamp: many PLCs reject a write that carries one
            values.append(ua.DataValue(variant))
        if not written:
            return
        results = await client.write_values(
            [self._nodes[n] for n in written], values, raise_on_partial_error=False
        )
        for name, (value, fit), status in zip(written, sent, results, strict=True):
            fault = status if status.is_bad() else fit
            self._report(name, None if fault.is_good() else fault.name)
            if not status.is_bad():
                self._written[name] = value

    async def _learn_variant_types(self, client: Client, names: list[str]) -> None:
        """Read each named output node's DataType and cache its Variant type for the session."""
        if not names:
            return
        types = await client.read_attributes(
            [self._nodes[n] for n in names], ua.AttributeIds.DataType
        )
        for name, data in zip(names, types, strict=True):
            if data.StatusCode.is_bad():
                self._report(name, data.StatusCode.name)
                continue
            try:
                self._variant_types[name] = await data_type_to_variant_type(
                    client.get_node(data.Value.Value)
                )
            except uaerrors.UaError as error:
                # A vendor type off the built-in hierarchy fails this node only
                self._report(name, repr(error))

    def _report(self, name: str, fault: str | None) -> None:
        """Log a point's fault, or its recovery, once per change of state."""
        if self._faults.get(name) == fault:
            return
        extra = {"point": name, "node_id": self._points[name].node_id.to_string()}
        if fault is None:
            del self._faults[name]
            _logger.info("opcua point recovered", extra=extra)
            return
        self._faults[name] = fault
        _logger.warning("opcua point failed", extra={**extra, "status": fault})

    async def _close_session(self) -> None:
        """Disconnect the client session, if any, and drop its per-session caches."""
        client, self._client = self._client, None
        self._nodes = {}
        self._variant_types = {}
        self._written = {}
        if client is not None:
            with contextlib.suppress(OSError, TimeoutError, uaerrors.UaError):
                await client.disconnect()

    def stop(self) -> None:
        """Stop the worker and release the server, then the event loop; safe when stopped."""
        if self._worker is not None:
            self._worker.stop()
            self._worker = None
        if self._client is not None:
            self._loop.run(self._close_session())
        if self._server is not None:
            self._loop.run(self._server.stop(), timeout=_INIT_TIMEOUT)
            self._server = None
            self._nodes = {}
        self._loop.stop()
        self._prepared = False

    @property
    def is_running(self) -> bool:
        """Whether the stack is currently serving or polling."""
        return self._worker is not None
