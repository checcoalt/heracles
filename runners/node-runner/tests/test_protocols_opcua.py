"""Tests for the OPC-UA stack, including a real server<->client loopback."""

import asyncio
import datetime
import logging
import socket
import time
from collections.abc import Callable, Coroutine
from pathlib import Path
from typing import Any, TypeVar, cast

import pytest
from asyncua import Client, Node, Server, ua
from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import rsa
from cryptography.x509.oid import ExtendedKeyUsageOID, NameOID

from runner.process_memory import ProcessMemory
from runner.protocols import opcua
from runner.protocols.backend import PointRef, ProcessMemoryBackend
from runner.protocols.base import LOOP_TIMEOUT, EventLoopThread, IpMedium
from runner.protocols.opcua import OpcuaIdentity, OpcuaSecurity, OpcuaStack, _parse_point

_T = TypeVar("_T")


def _parse_node(address: str) -> tuple[str, str, str]:
    """Parse an address into its NodeId's text, type name and direction."""
    point = _parse_point(address)
    return point.node_id.to_string(), point.vtype.name.lower(), point.direction


def test_parse_node_defaults_to_float_input() -> None:
    """An address with no qualifier is a Float input, as a PLC publishes an analog value."""
    assert _parse_node("ns=2;s=Level") == ("ns=2;s=Level", "float", "input")


def test_parse_node_reads_explicit_type_and_direction_in_either_order() -> None:
    """OPC UA built-in type names and the direction are recognised in either order and case."""
    assert _parse_node("ns=2;s=Mode:int16") == ("ns=2;s=Mode", "int16", "input")
    assert _parse_node("ns=2;s=Setpoint:int32:output") == ("ns=2;s=Setpoint", "int32", "output")
    assert _parse_node("ns=2;s=Setpoint:output:Double") == ("ns=2;s=Setpoint", "double", "output")
    assert _parse_node("ns=2;s=Alarm:BOOLEAN") == ("ns=2;s=Alarm", "boolean", "input")


def test_parse_node_keeps_colons_inside_the_node_id() -> None:
    """Only trailing qualifiers are peeled: colon-bearing identifiers survive whole."""
    assert _parse_node("ns=6;s=::Program:var:int32:output") == (
        "ns=6;s=::Program:var",
        "int32",
        "output",
    )
    assert _parse_node("ns=2;s=Level:string") == ("ns=2;s=Level:string", "float", "input")
    assert _parse_node("nsu=urn:plant:line1;s=Tank Level") == (
        "s=Tank Level;nsu=urn:plant:line1",
        "float",
        "input",
    )


def test_stack_rejects_a_malformed_node_id() -> None:
    """A head asyncua cannot decode as a NodeId is a ValueError at construction."""
    with pytest.raises(ValueError, match="invalid OPC-UA NodeId"):
        OpcuaStack(
            IpMedium("client", "127.0.0.1", 1),
            ProcessMemoryBackend(ProcessMemory()),
            {"level": "Level"},
        )


def test_parse_node_rejects_duplicate_type() -> None:
    """Two type qualifiers on the same address raise."""
    with pytest.raises(ValueError, match="type more than once"):
        _parse_node("ns=2;s=Level:int32:float")


def test_parse_node_rejects_duplicate_direction() -> None:
    """Two direction qualifiers on the same address raise."""
    with pytest.raises(ValueError, match="direction more than once"):
        _parse_node("ns=2;s=Level:input:output")


def _free_port() -> int:
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 0))
        return int(probe.getsockname()[1])


def _wait_until(predicate: Callable[[], bool], timeout: float = 10.0) -> bool:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return True
        time.sleep(0.05)
    return False


def test_start_is_idempotent_and_stop_safe() -> None:
    """A client stack starts once and stops cleanly, even called twice."""
    stack = OpcuaStack(
        IpMedium("client", "127.0.0.1", 1), ProcessMemoryBackend(ProcessMemory()), {}
    )
    stack.start()
    assert stack.is_running
    stack.start()  # idempotent
    stack.stop()
    assert not stack.is_running
    stack.stop()  # safe when stopped


def test_start_server_stops_the_loop_when_init_fails(monkeypatch: pytest.MonkeyPatch) -> None:
    """An `_init_server` failure stops the background loop thread, not just the worker.

    `is_running` is worker-based (see `OpcuaStack.is_running`), and the worker
    is only created after `_init_server` succeeds -- so a raise in `_init_server`
    would otherwise leave the loop thread running forever with nothing tracking
    it, the same class of leak `ethernet_ip.py`'s partial-server regression
    test guards against.
    """

    async def _boom() -> None:
        raise RuntimeError("boom")

    stack = OpcuaStack(
        IpMedium("server", "127.0.0.1", _free_port()), ProcessMemoryBackend(ProcessMemory()), {}
    )
    monkeypatch.setattr(stack, "_init_server", _boom)

    with pytest.raises(RuntimeError, match="boom"):
        stack.start()

    assert not stack.is_running
    assert stack._loop._thread is None


def test_client_poll_failure_is_swallowed() -> None:
    """A client polling a peer that is not listening skips the cycle, not crashes.

    Exercises the `except (OSError, TimeoutError, uaerrors.UaError)` branch in
    `_poll`: no OPC-UA server is bound to this port, so every poll cycle fails
    to connect, and the worker must keep running rather than dying on the
    first failed cycle (`PeriodicThread` would otherwise just log it, but the
    stack's own catch is what turns a connection refusal into a routine retry
    instead of a five-second `asyncio.TimeoutError` propagating per cycle).
    """
    stack = OpcuaStack(
        IpMedium("client", "127.0.0.1", _free_port()),
        ProcessMemoryBackend(ProcessMemory()),
        {"level": "ns=2;s=Level"},
        interval=0.05,
    )
    stack.start()
    try:
        time.sleep(0.2)
        assert stack.is_running
    finally:
        stack.stop()
    assert not stack.is_running


def test_server_publishes_to_client() -> None:
    """A server publishes the node's signals; a client reads them into its table.

    Exercises the real asyncua OPC-UA wire over a loopback port: two REAL
    signals flow from the server's backend to the client's backend.
    """
    port = _free_port()
    signals = {"level": "ns=2;s=Level", "inflow": "ns=2;s=Inflow"}

    server_memory = ProcessMemory()
    server_memory.write("level", 1.5)
    server_memory.write("inflow", 0.25)
    server = OpcuaStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(server_memory),
        signals,
        interval=0.1,
    )

    client_memory = ProcessMemory()
    client = OpcuaStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(client_memory),
        signals,
        interval=0.1,
    )

    server.start()
    client.start()
    try:
        backend = ProcessMemoryBackend(client_memory)
        assert _wait_until(
            lambda: (
                "level" in client_memory.snapshot()
                and "inflow" in client_memory.snapshot()
                and backend.read_point(PointRef("level", "real")) == pytest.approx(1.5, abs=1e-3)
                and backend.read_point(PointRef("inflow", "real")) == pytest.approx(0.25, abs=1e-3)
            )
        )
    finally:
        client.stop()
        server.stop()
    assert not client.is_running
    assert not server.is_running


def test_server_publishes_typed_nodes() -> None:
    """A server's node carries its declared type, not always REAL/Double.

    Exercises the real asyncua wire: a `bool` node must read back as a
    Python bool, not a float that merely compares equal to 0.0/1.0.
    """
    port = _free_port()
    signals = {"trip": "ns=2;s=Trip:boolean", "mode": "ns=2;s=Mode:int32"}

    server_memory = ProcessMemory()
    server_memory.write("trip", True)
    server_memory.write("mode", 7)
    server = OpcuaStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(server_memory),
        signals,
        interval=0.1,
    )

    client_memory = ProcessMemory()
    client = OpcuaStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(client_memory),
        signals,
        interval=0.1,
    )

    server.start()
    client.start()
    try:
        backend = ProcessMemoryBackend(client_memory)
        assert _wait_until(
            lambda: (
                "trip" in client_memory.snapshot()
                and "mode" in client_memory.snapshot()
                and backend.read_point(PointRef("trip", "bool")) is True
                and backend.read_point(PointRef("mode", "int")) == 7
            )
        )
    finally:
        client.stop()
        server.stop()


def test_client_writes_output_node_to_server() -> None:
    """A client writes its `output` node; the server pulls the write into its backend.

    Exercises the real asyncua wire in the write direction: an `output` node
    flows from the client's backend to the server's, the opposite of an
    `input` node.
    """
    port = _free_port()
    signals = {"setpoint": "ns=2;s=Setpoint:int32:output"}

    server_memory = ProcessMemory()
    server = OpcuaStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(server_memory),
        signals,
        interval=0.1,
    )

    client_memory = ProcessMemory()
    client_memory.write("setpoint", 42)
    client = OpcuaStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(client_memory),
        signals,
        interval=0.1,
    )

    server.start()
    client.start()
    try:
        assert _wait_until(lambda: server_memory.get("setpoint") == 42)
    finally:
        client.stop()
        server.stop()


def test_client_keeps_one_session_across_polls(monkeypatch: pytest.MonkeyPatch) -> None:
    """Polls reuse one connected session instead of opening one per poll, and re-read each time."""
    port = _free_port()
    connects: list[int] = []
    real_connect = Client.connect

    async def counting_connect(self: Client) -> None:
        connects.append(1)
        await real_connect(self)

    monkeypatch.setattr(Client, "connect", counting_connect)
    server_memory = ProcessMemory()
    server_memory.write("level", 1.5)
    server = OpcuaStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(server_memory),
        {"level": "ns=2;s=Level"},
        interval=0.05,
    )
    client_memory = ProcessMemory()
    client = OpcuaStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(client_memory),
        {"level": "ns=2;s=Level"},
        interval=0.05,
        mode="poll",
    )
    server.start()
    client.start()
    try:
        assert _wait_until(lambda: "level" in client_memory.snapshot())
        client_memory.write("level", 0.0)
        assert _wait_until(lambda: client_memory.snapshot()["level"] == pytest.approx(1.5))
    finally:
        client.stop()
        server.stop()
    assert len(connects) == 1


def _listening(port: int) -> bool:
    """Whether something accepts TCP connections on the loopback port."""
    try:
        socket.create_connection(("127.0.0.1", port), timeout=1).close()
    except OSError:
        return False
    return True


def test_prepare_builds_the_server_without_listening() -> None:
    """A prepared server has its address space but opens its endpoint only on start."""
    port = _free_port()
    stack = OpcuaStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(ProcessMemory()),
        {"level": "ns=2;s=Level"},
    )
    stack.prepare()
    try:
        stack.prepare()  # idempotent
        assert set(stack._nodes) == {"level"}
        assert not stack.is_running
        assert not _listening(port)
        stack.start()
        assert stack.is_running
        assert _listening(port)
    finally:
        stack.stop()
    assert stack._loop._thread is None


def test_stop_releases_a_prepared_server_never_started() -> None:
    """A node stopped before its start instant releases its prepared server and loop."""
    stack = OpcuaStack(
        IpMedium("server", "127.0.0.1", _free_port()),
        ProcessMemoryBackend(ProcessMemory()),
        {"level": "ns=2;s=Level"},
    )
    stack.prepare()
    stack.stop()
    assert stack._server is None
    assert stack._loop._thread is None


def test_start_stops_the_loop_when_the_server_cannot_listen() -> None:
    """A server whose port is taken fails to start and leaves no loop thread behind."""
    with socket.socket() as taken:
        taken.bind(("127.0.0.1", 0))
        taken.listen()
        port = int(taken.getsockname()[1])
        stack = OpcuaStack(
            IpMedium("server", "127.0.0.1", port),
            ProcessMemoryBackend(ProcessMemory()),
            {"level": "ns=2;s=Level"},
        )
        with pytest.raises(OSError):
            stack.start()
    assert not stack.is_running
    assert stack._server is None
    assert stack._loop._thread is None


def test_client_poll_asks_for_a_prompt_retry_only_when_unreached() -> None:
    """A refused connect asks the worker to retry soon; a failed exchange on a session does not."""
    stack = OpcuaStack(
        IpMedium("client", "127.0.0.1", _free_port()),
        ProcessMemoryBackend(ProcessMemory()),
        {"level": "ns=2;s=Level"},
        mode="poll",
    )
    stack.prepare()
    try:
        assert stack._poll() is False

        class _BrokenSession:
            async def read_attributes(self, nodes: object) -> None:
                raise OSError("connection reset")

            async def disconnect(self) -> None:
                return None

        stack._nodes = {"level": cast("Node", object())}
        stack._client = _BrokenSession()
        assert stack._poll() is True
        assert stack._client is None
    finally:
        stack.stop()


def _server_stack(
    port: int,
    memory: ProcessMemory,
    signals: dict[str, str],
    security: OpcuaSecurity | None = None,
    identity: OpcuaIdentity | None = None,
    **kwargs: str,
) -> OpcuaStack:
    """Return a 0.05 s server stack on the loopback port."""
    return OpcuaStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(memory),
        signals,
        interval=0.05,
        security=security,
        identity=identity,
        **kwargs,
    )


def _client_stack(
    port: int,
    memory: ProcessMemory,
    signals: dict[str, str],
    security: OpcuaSecurity | None = None,
    identity: OpcuaIdentity | None = None,
    **kwargs: str,
) -> OpcuaStack:
    """Return a 0.05 s client stack dialling the loopback port."""
    return OpcuaStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(memory),
        signals,
        interval=0.05,
        security=security,
        identity=identity,
        **kwargs,
    )


def test_client_skips_a_bad_node_and_keeps_its_session(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """A node the server lacks fails alone: later points update, the session stays, one log line."""
    port = _free_port()
    connects: list[int] = []
    real_connect = Client.connect

    async def counting_connect(self: Client) -> None:
        connects.append(1)
        await real_connect(self)

    monkeypatch.setattr(Client, "connect", counting_connect)
    server_memory = ProcessMemory()
    server_memory.write("level", 1.5)
    server_memory.write("mode", 3)
    server = _server_stack(
        port, server_memory, {"level": "ns=2;s=Level", "mode": "ns=2;s=Mode:int32:output"}
    )
    client_memory = ProcessMemory()
    client_memory.write("mode", 9)
    client = _client_stack(
        port,
        client_memory,
        {
            "missing": "ns=2;s=Missing",
            "level": "ns=2;s=Level",
            "gone": "ns=2;s=Gone:int32:output",
            "mode": "ns=2;s=Mode:int32:output",
        },
    )
    server.start()
    with caplog.at_level(logging.WARNING, logger="runner.protocols.opcua"):
        client.start()
        try:
            assert _wait_until(lambda: client_memory.get("level") == pytest.approx(1.5))
            assert _wait_until(lambda: server_memory.get("mode") == 9)
            time.sleep(0.3)  # several more cycles must not log again
        finally:
            client.stop()
            server.stop()
    assert len(connects) == 1
    failed = [r for r in caplog.records if r.getMessage() == "opcua point failed"]
    assert sorted(r.__dict__["point"] for r in failed) == ["gone", "missing"]
    assert {r.__dict__["error"] for r in failed} == {"BadNodeIdUnknown"}


def test_client_reports_recovery_once(caplog: pytest.LogCaptureFixture) -> None:
    """A point's fault and its recovery are each logged once."""
    stack = _client_stack(1, ProcessMemory(), {"level": "ns=2;s=Level"})
    with caplog.at_level(logging.INFO, logger="runner.protocols.base"):
        stack._faults.report("level", "BadWaitingForInitialData")
        stack._faults.report("level", "BadWaitingForInitialData")
        stack._faults.report("level", None)
        stack._faults.report("level", None)
    assert [r.getMessage() for r in caplog.records] == [
        "opcua point failed",
        "opcua point recovered",
    ]


def test_client_writes_each_node_in_its_own_data_type() -> None:
    """A client writes an Int32 and a Float node as Int32 and Float, not Int64/Double.

    asyncua's server, like a real PLC, answers BadTypeMismatch to a value of
    the wrong built-in type.
    """
    port = _free_port()
    loop = EventLoopThread()
    loop.start()

    async def serve() -> Server:
        server = Server()
        await server.init()
        server.set_endpoint(f"opc.tcp://127.0.0.1:{port}")
        index = await server.register_namespace("urn:test:plc")
        objects = server.get_objects_node()
        for name, variant in (("Speed", ua.VariantType.Int32), ("Gain", ua.VariantType.Float)):
            node = await objects.add_variable(
                ua.NodeId(name, index), ua.QualifiedName(name, index), ua.Variant(0, variant)
            )
            await node.set_writable()
        await server.start()
        return server

    async def read(server: Server, name: str) -> ua.Variant:
        value = await server.get_node(f"ns=2;s={name}").read_data_value()
        assert value.Value is not None
        return value.Value

    server = loop.run(serve(), timeout=60)
    memory = ProcessMemory()
    memory.write("speed", 7)
    memory.write("gain", 2.5)
    client = _client_stack(
        port, memory, {"speed": "ns=2;s=Speed:int32:output", "gain": "ns=2;s=Gain:output"}
    )
    client.start()
    try:
        assert _wait_until(lambda: loop.run(read(server, "Speed")).Value == 7)
        assert _wait_until(lambda: loop.run(read(server, "Gain")).Value == pytest.approx(2.5))
        assert loop.run(read(server, "Speed")).VariantType == ua.VariantType.Int32
        assert loop.run(read(server, "Gain")).VariantType == ua.VariantType.Float
    finally:
        client.stop()
        loop.run(server.stop(), timeout=60)
        loop.stop()


def _inspect(url: str, probe: Callable[[Client], Coroutine[Any, Any, _T]]) -> _T:
    """Connect a plain asyncua client to url, run probe on it, and return its result."""

    async def run() -> _T:
        client = Client(url)
        await client.connect()
        try:
            return await probe(client)
        finally:
            await client.disconnect()

    return asyncio.run(run())


def test_server_registers_every_namespace_its_addresses_use() -> None:
    """ns=N maps to NamespaceArray index N, and browse names live in that namespace."""
    port = _free_port()
    server = _server_stack(
        port,
        ProcessMemory(),
        {"level": "ns=2;s=Level", "flow": "ns=3;s=Flow"},
        namespace_uri="urn:plant:line1",
    )

    async def probe(client: Client) -> tuple[list[str], ua.QualifiedName]:
        names = await client.get_namespace_array()
        return names, await client.get_node("ns=3;s=Flow").read_browse_name()

    server.start()
    try:
        names, browse_name = _inspect(f"opc.tcp://127.0.0.1:{port}", probe)
    finally:
        server.stop()
    assert names[2:] == ["urn:plant:line1", "urn:plant:line1:3"]
    assert browse_name == ua.QualifiedName("flow", 3)


def test_colon_and_nsu_node_ids_flow_end_to_end() -> None:
    """A colon-bearing identifier and an nsu= address both cross the wire, on a path."""
    port = _free_port()
    signals = {"var": "ns=2;s=::Program:var:int32", "tank": "nsu=urn:plant:tanks;s=Tank Level"}
    server_memory = ProcessMemory()
    server_memory.write("var", 11)
    server_memory.write("tank", 0.75)
    server = _server_stack(port, server_memory, signals, path="/plc")
    client_memory = ProcessMemory()
    client = _client_stack(port, client_memory, signals, path="plc")
    server.start()
    client.start()
    try:
        assert _wait_until(
            lambda: (
                client_memory.get("var") == 11 and client_memory.get("tank") == pytest.approx(0.75)
            )
        )
    finally:
        client.stop()
        server.stop()


def test_endpoint_url_has_no_path_unless_configured() -> None:
    """The endpoint is opc.tcp://host:port, with the binding's path appended when set."""
    memory = ProcessMemory()
    assert _client_stack(4840, memory, {})._endpoint_url() == "opc.tcp://127.0.0.1:4840"
    assert _client_stack(4840, memory, {}, path="/plc/")._endpoint_url() == (
        "opc.tcp://127.0.0.1:4840/plc/"
    )


def test_server_accepts_only_anonymous_sessions() -> None:
    """With no security policy the server offers only anonymous tokens and rejects credentials."""
    port = _free_port()
    server = _server_stack(port, ProcessMemory(), {"level": "ns=2;s=Level"})
    url = f"opc.tcp://127.0.0.1:{port}"

    async def tokens(client: Client) -> set[ua.UserTokenType]:
        endpoints = await client.get_endpoints()
        return {t.TokenType for e in endpoints for t in e.UserIdentityTokens}

    async def login() -> None:
        client = Client(url)
        client.set_user("admin")
        client.set_password("secret")
        await client.connect()
        await client.disconnect()

    server.start()
    try:
        assert _inspect(url, tokens) == {ua.UserTokenType.Anonymous}
        with pytest.raises(ua.UaError):
            asyncio.run(login())
    finally:
        server.stop()


def test_client_watchdog_runs_at_the_poll_interval() -> None:
    """The client's session watchdog probes at the binding's interval, not asyncua's 1 s."""
    port = _free_port()
    server = _server_stack(port, ProcessMemory(), {"level": "ns=2;s=Level"})
    client = OpcuaStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(ProcessMemory()),
        {"level": "ns=2;s=Level"},
        interval=2.5,
    )
    server.start()
    client.start()
    try:
        assert _wait_until(lambda: client._client is not None)
        assert client._client is not None
        assert client._client._watchdog_intervall == 2.5
    finally:
        client.stop()
        server.stop()


def test_server_output_node_follows_the_backend_until_a_client_writes() -> None:
    """A setpoint the backend changes is served; a client's write still reaches the backend."""
    port = _free_port()
    memory = ProcessMemory()
    memory.write("setpoint", 42)
    server = _server_stack(port, memory, {"setpoint": "ns=2;s=Setpoint:int32:output"})
    url = f"opc.tcp://127.0.0.1:{port}"

    async def read(client: Client) -> object:
        return await client.get_node("ns=2;s=Setpoint").read_value()

    async def write(client: Client) -> None:
        await client.get_node("ns=2;s=Setpoint").write_value(7, ua.VariantType.Int32)

    server.start()
    try:
        assert _wait_until(lambda: _inspect(url, read) == 42)
        memory.write("setpoint", 50)
        assert _wait_until(lambda: _inspect(url, read) == 50)
        _inspect(url, write)
        assert _wait_until(lambda: memory.get("setpoint") == 7)
        time.sleep(0.2)
        assert _inspect(url, read) == 7
    finally:
        server.stop()


def test_server_places_dotted_identifiers_in_folders() -> None:
    """``Tank.Level`` browses as Objects/Tank/Level, with the variable's declared DataType."""
    port = _free_port()
    server = _server_stack(
        port,
        ProcessMemory(),
        {"level": "ns=2;s=Tank.Level", "count": "ns=2;s=Tank.Pump.Starts:uint16"},
    )

    async def probe(client: Client) -> tuple[list[str], ua.QualifiedName, ua.VariantType]:
        tank = client.get_node("ns=2;s=Tank")
        children = [str((await c.read_browse_name()).Name) for c in await tank.get_children()]
        name = await client.get_node("ns=2;s=Tank.Pump.Starts").read_browse_name()
        kind = (await client.get_node("ns=2;s=Tank.Level").read_data_value()).Value
        assert kind is not None
        return sorted(children), name, kind.VariantType

    server.start()
    try:
        children, name, kind = _inspect(f"opc.tcp://127.0.0.1:{port}", probe)
    finally:
        server.stop()
    assert children == ["Level", "Pump"]
    assert name == ua.QualifiedName("Starts", 2)
    assert kind == ua.VariantType.Float


def test_stack_rejects_an_identifier_that_is_another_signals_folder() -> None:
    """``Tank`` cannot be both a variable and the folder of ``Tank.Level``."""
    with pytest.raises(ValueError, match="also the folder"):
        _server_stack(1, ProcessMemory(), {"tank": "ns=2;s=Tank", "level": "ns=2;s=Tank.Level"})


def test_stack_rejects_an_unknown_mode() -> None:
    """A client mode other than subscription or poll is refused."""
    with pytest.raises(ValueError, match="mode"):
        _client_stack(1, ProcessMemory(), {}, mode="push")


@pytest.mark.parametrize(
    ("value", "address", "expected", "status"),
    [
        (70000, "ns=2;s=V:int16", 32767, "UncertainEngineeringUnitsExceeded"),
        (float("-inf"), "ns=2;s=V:int16:output", -32768, "UncertainEngineeringUnitsExceeded"),
        (float("nan"), "ns=2;s=V:int16:output", None, "BadOutOfRange"),
        (1e39, "ns=2;s=V:float", float("inf"), "UncertainEngineeringUnitsExceeded"),
        (12, "ns=2;s=V:int16", 12, "Good"),
    ],
)
def test_server_flags_a_value_outside_its_type(
    value: float, address: str, expected: float | None, status: str
) -> None:
    """A value past its node's type is served at the limit, Uncertain; NaN on an integer is Bad.

    The sync goes on: a client's later write still reaches the backend.
    """
    port = _free_port()
    memory = ProcessMemory()
    memory.write("v", value)
    server = _server_stack(port, memory, {"v": address})

    async def read(client: Client) -> tuple[object, str]:
        data = await client.get_node("ns=2;s=V").read_data_value(raise_on_bad_status=False)
        return data.Value.Value, data.StatusCode.name

    server.start()
    try:
        assert _wait_until(
            lambda: _inspect(f"opc.tcp://127.0.0.1:{port}", read) == (expected, status)
        )
        if address.endswith(":output"):

            async def write(client: Client) -> None:
                await client.get_node("ns=2;s=V").write_value(ua.Variant(7, ua.VariantType.Int16))

            _inspect(f"opc.tcp://127.0.0.1:{port}", write)
            assert _wait_until(lambda: memory.get("v") == 7)
    finally:
        server.stop()


def test_subscription_client_follows_server_changes_and_writes_on_change(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """A subscribing client sees each published change and writes an output once per value."""
    port = _free_port()
    server_memory = ProcessMemory()
    server_memory.write("level", 1.5)
    server = _server_stack(
        port,
        server_memory,
        {"level": "ns=2;s=Level", "speed": "ns=2;s=Speed:int32:output"},
    )
    writes: list[int] = []
    real_write = Client.write_values

    async def counting_write(
        self: Client,
        nodes: list[Node],
        values: list[ua.DataValue],
        raise_on_partial_error: bool = True,
    ) -> list[ua.StatusCode]:
        writes.append(1)
        results: list[ua.StatusCode] = await real_write(self, nodes, values, raise_on_partial_error)
        return results

    monkeypatch.setattr(Client, "write_values", counting_write)
    client_memory = ProcessMemory()
    client_memory.write("speed", 1200)
    client = _client_stack(
        port, client_memory, {"level": "ns=2;s=Level", "speed": "ns=2;s=Speed:int32:output"}
    )
    server.start()
    client.start()
    try:
        assert _wait_until(lambda: client_memory.get("level") == pytest.approx(1.5))
        server_memory.write("level", 2.25)
        assert _wait_until(lambda: client_memory.get("level") == pytest.approx(2.25))
        assert _wait_until(lambda: server_memory.get("speed") == 1200)
        time.sleep(0.3)  # several cycles with an unchanged output
        assert len(writes) == 1
        client_memory.write("speed", 1300)
        assert _wait_until(lambda: server_memory.get("speed") == 1300)
        assert len(writes) == 2
    finally:
        client.stop()
        server.stop()


def _issue(
    directory: Path,
    name: str,
    issuer: tuple[x509.Certificate, rsa.RSAPrivateKey] | None = None,
) -> tuple[x509.Certificate, rsa.RSAPrivateKey]:
    """Issue a CA (no issuer) or an application certificate it signs, as DER and a PEM key.

    The application certificate names ``urn:<name>:opcua``, as the backend's
    scenario PKI does.
    """
    key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
    subject = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, name)])
    now = datetime.datetime.now(datetime.UTC)
    builder = (
        x509.CertificateBuilder()
        .subject_name(subject)
        .issuer_name(issuer[0].subject if issuer else subject)
        .public_key(key.public_key())
        .serial_number(x509.random_serial_number())
        .not_valid_before(now - datetime.timedelta(hours=1))
        .not_valid_after(now + datetime.timedelta(days=1))
    )
    if issuer is None:
        builder = builder.add_extension(x509.BasicConstraints(ca=True, path_length=None), True)
        builder = builder.add_extension(
            x509.KeyUsage(False, False, False, False, False, True, True, False, False), True
        )
    else:
        builder = builder.add_extension(
            x509.SubjectAlternativeName(
                [x509.UniformResourceIdentifier(f"urn:{name}:opcua"), x509.DNSName(name)]
            ),
            False,
        )
        builder = builder.add_extension(
            x509.KeyUsage(True, True, True, True, False, False, False, False, False), True
        )
        builder = builder.add_extension(
            x509.ExtendedKeyUsage(
                [ExtendedKeyUsageOID.SERVER_AUTH, ExtendedKeyUsageOID.CLIENT_AUTH]
            ),
            False,
        )
    cert = builder.sign(issuer[1] if issuer else key, hashes.SHA256())
    (directory / f"{name}.der").write_bytes(cert.public_bytes(serialization.Encoding.DER))
    (directory / f"{name}.key.pem").write_bytes(
        key.private_bytes(
            serialization.Encoding.PEM,
            serialization.PrivateFormat.PKCS8,
            serialization.NoEncryption(),
        )
    )
    return cert, key


@pytest.fixture(scope="module")
def pki(tmp_path_factory: pytest.TempPathFactory) -> Path:
    """A scenario-like PKI: a CA in trust/, plc and hmi under it, rogue under another CA."""
    root = tmp_path_factory.mktemp("pki")
    ca = _issue(root, "ca")
    # The trust store holds certificates only, as the backend mounts it
    trust = root / "trust"
    trust.mkdir()
    (trust / "ca.der").write_bytes((root / "ca.der").read_bytes())
    _issue(root, "plc", ca)
    _issue(root, "hmi", ca)
    _issue(root, "rogue", _issue(root, "otherca"))
    return root


def _security(pki: Path, node: str, **overrides: object) -> OpcuaSecurity:
    """Return node's Basic256Sha256 SignAndEncrypt security over the test PKI."""
    fields: dict[str, Any] = {
        "policy": "Basic256Sha256",
        "application_uri": f"urn:{node}:opcua",
        "certificate": str(pki / f"{node}.der"),
        "private_key": str(pki / f"{node}.key.pem"),
        "trust_dir": str(pki / "trust"),
        **overrides,
    }
    return OpcuaSecurity(**fields)


def _exchange(pki: Path, server_security: OpcuaSecurity, client_security: OpcuaSecurity) -> bool:
    """Serve one value and report whether the client reads it within a few seconds."""
    port = _free_port()
    server_memory = ProcessMemory()
    server_memory.write("level", 1.5)
    server = _server_stack(port, server_memory, {"level": "ns=2;s=Level"}, security=server_security)
    client_memory = ProcessMemory()
    client = _client_stack(port, client_memory, {"level": "ns=2;s=Level"}, security=client_security)
    server.start()
    client.start()
    try:
        return _wait_until(lambda: client_memory.get("level") == pytest.approx(1.5), timeout=6)
    finally:
        client.stop()
        server.stop()


def test_secured_server_and_client_exchange_under_the_scenario_ca(pki: Path) -> None:
    """Two nodes with certificates from the scenario CA exchange over SignAndEncrypt."""
    assert _exchange(pki, _security(pki, "plc"), _security(pki, "hmi"))


def test_secured_server_offers_only_its_policy_unless_none_is_allowed(pki: Path) -> None:
    """A client with no security cannot reach a secured server, unless it also offers None."""
    assert not _exchange(pki, _security(pki, "plc"), OpcuaSecurity())
    assert _exchange(pki, _security(pki, "plc", allow_none=True), OpcuaSecurity())


def test_secured_server_rejects_a_certificate_outside_its_trust(pki: Path) -> None:
    """A client certificate from another CA is refused, unless the server auto-accepts."""
    rogue = _security(pki, "rogue")
    assert not _exchange(pki, _security(pki, "plc"), rogue)
    assert _exchange(pki, _security(pki, "plc", auto_accept=True), rogue)


def test_server_users_need_their_password(pki: Path) -> None:
    """A server with users accepts a listed name and password and refuses anything else."""
    server = _security(pki, "plc", users={"op": "secret"})
    assert _exchange(pki, server, _security(pki, "hmi", username="op", password="secret"))
    assert not _exchange(pki, server, _security(pki, "hmi", username="op", password="wrong"))
    assert not _exchange(pki, server, _security(pki, "hmi", username="op"))
    assert not _exchange(pki, server, _security(pki, "hmi", username="ghost"))
    assert not _exchange(pki, server, _security(pki, "hmi"))


def test_security_rejects_a_missing_pki() -> None:
    """A secured policy without its PKI is refused."""
    with pytest.raises(ValueError, match="needs a certificate"):
        OpcuaSecurity(policy="Basic256Sha256")


def test_server_announces_its_identity_not_asyncuas() -> None:
    """Endpoints and BuildInfo carry the configured identity; the default names no library."""
    built = datetime.datetime(2023, 6, 1, tzinfo=datetime.UTC)
    identity = OpcuaIdentity(
        manufacturer_name="Acme",
        product_name="RTU-9",
        product_uri="urn:acme:rtu-9",
        software_version="4.2.1",
        build_number="311",
        build_date=built,
    )

    async def probe(client: Client) -> tuple[ua.ApplicationDescription, ua.BuildInfo]:
        endpoints = await client.get_endpoints()
        build = await client.get_node(ua.ObjectIds.Server_ServerStatus_BuildInfo).read_value()
        return endpoints[0].Server, build

    for configured, name, uri in (
        (identity, "RTU-9 OPC UA Server", "urn:acme:rtu-9"),
        (None, "IO-100 OPC UA Server", OpcuaIdentity().product_uri),
    ):
        port = _free_port()
        server = _server_stack(
            port, ProcessMemory(), {"level": "ns=2;s=Level"}, identity=configured
        )
        server.start()
        try:
            application, build = _inspect(f"opc.tcp://127.0.0.1:{port}", probe)
        finally:
            server.stop()
        assert application.ApplicationName.Text == name
        assert application.ProductUri == uri
        assert build.ProductUri == uri
        assert "FreeOpcUa" not in build.ManufacturerName
    assert (build.ManufacturerName, build.SoftwareVersion) == ("Generic Automation", "1.0")


def test_identity_describes_a_client_in_its_session() -> None:
    """A client's CreateSession description carries the identity's name and product URI."""
    client = Client("opc.tcp://127.0.0.1:4840")
    OpcuaIdentity(product_name="HMI-7", product_uri="urn:acme:hmi-7").apply_to_client(client)
    assert (client.name, client.description) == ("HMI-7 OPC UA Client", "HMI-7 OPC UA Client")
    assert client.product_uri == "urn:acme:hmi-7"
    OpcuaIdentity(application_name="Operator Station").apply_to_client(client)
    assert client.name == "Operator Station"


def test_a_restarted_server_serves_the_nodes_value_again() -> None:
    """The fresh address space of a second start is no client's write."""
    memory = ProcessMemory()
    memory.write("setpoint", 5)
    server = _server_stack(_free_port(), memory, {"setpoint": "ns=2;s=Setpoint:int32:output"})
    for _ in range(2):
        server.start()
        try:
            time.sleep(0.3)
            assert memory.get("setpoint") == 5
        finally:
            server.stop()


def test_an_array_written_to_a_scalar_is_undone_and_stops_nothing() -> None:
    """The node's value is served again, and every other point keeps its updates."""
    memory = ProcessMemory()
    memory.write("setpoint", 5.0)
    memory.write("level", 1.0)
    server = _server_stack(
        _free_port(), memory, {"setpoint": "ns=2;s=Setpoint:output", "level": "ns=2;s=Level"}
    )
    server.start()
    try:
        held = {name: server._nodes[name] for name in ("setpoint", "level")}
        array = ua.Variant([1.0, 2.0], server._points["setpoint"].vtype)
        server._loop.run(held["setpoint"].write_value(ua.DataValue(array)))
        memory.write("level", 2.0)
        assert _wait_until(lambda: server._loop.run(held["level"].read_value()) == 2.0)
        assert _wait_until(lambda: server._loop.run(server._held_value(held["setpoint"])) == 5.0)
        assert memory.get("setpoint") == 5.0
    finally:
        server.stop()


def test_a_fast_client_takes_the_last_value_and_leaves_the_link_alone(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """Only the newest value of a period travels, and the session is not probed at that pace."""
    port = _free_port()
    server_memory, memory = ProcessMemory(), ProcessMemory()
    signals = {"level": "ns=2;s=Level"}
    server = _server_stack(port, server_memory, signals)
    client = _client_stack(port, memory, signals)
    client._interval = 0.4
    stored: list[object] = []
    store = client._store_input

    def recording(name: str, data: ua.DataValue) -> None:
        stored.append(data)
        store(name, data)

    monkeypatch.setattr(client, "_store_input", recording)
    server.start()
    client.start()
    try:
        assert _wait_until(lambda: bool(stored))
        opened = client._client
        assert opened is not None
        assert opened._watchdog_intervall == opcua._MIN_WATCHDOG
        stored.clear()
        node = server._nodes["level"]
        for value in range(100):
            server_memory.write("level", float(value))
            server._loop.run(
                node.write_value(server._served_value("level", _parse_point("ns=2;s=Level"), value))
            )
        assert _wait_until(lambda: memory.get("level") == 99.0)
        assert len(stored) <= 3
    finally:
        client.stop()
        server.stop()


def test_opening_a_session_has_a_limit_of_its_own(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """A slow link gets more time than one cycle on the loop; past the limit the peer has failed."""
    assert opcua._SESSION_TIMEOUT > LOOP_TIMEOUT
    monkeypatch.setattr(opcua, "_SESSION_TIMEOUT", 0.3)

    async def never(_client: Client) -> None:
        await asyncio.sleep(30)

    monkeypatch.setattr(Client, "connect", never)
    client = _client_stack(_free_port(), ProcessMemory(), {"level": "ns=2;s=Level"})
    with caplog.at_level("WARNING", logger="runner"):
        client.start()
        try:
            assert _wait_until(lambda: bool(caplog.records), timeout=2)
        finally:
            client.stop()
    assert "did not finish within 0.3s" in caplog.records[0].__dict__["error"]
