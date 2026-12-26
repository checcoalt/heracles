"""Tests for the EtherNet/IP stack, including a real server<->client loopback."""

import logging
import socket
import struct
import threading
import time
from collections.abc import Callable, Iterator
from typing import ClassVar

import pytest
from cpppo.server.enip import client as enip_client
from pycomm3 import LogixDriver

from runner.node import NodeError, _build_stack
from runner.process_memory import ProcessMemory, SignalValue
from runner.protocols.backend import PointRef, ProcessMemoryBackend
from runner.protocols.base import IpMedium
from runner.protocols.ethernet_ip import (
    EthernetIpStack,
    _LengthGuard,
    _route_options,
)
from runner.spec import ProtocolBinding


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
    stack = EthernetIpStack(
        IpMedium("client", "127.0.0.1", 1), ProcessMemoryBackend(ProcessMemory()), {}
    )
    stack.start()
    assert stack.is_running
    stack.start()  # idempotent
    stack.stop()
    assert not stack.is_running
    stack.stop()  # safe when stopped


class _FailingServer:
    """An `_EnipServer` double whose `start()` always raises."""

    instances: ClassVar[list["_FailingServer"]] = []

    def __init__(self, host: str, port: int, tags: tuple[str, ...], identity: object) -> None:
        self.stopped = False
        _FailingServer.instances.append(self)

    def start(self) -> None:
        raise RuntimeError("boom")

    def stop(self) -> None:
        self.stopped = True


def test_start_server_stops_partial_server_when_start_fails(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """An `_EnipServer.start()` failure releases the partially-started server.

    Regression test: `self._server` used to be assigned before `start()` was
    called, so a failure left a dangling reference to a server whose thread
    could still be alive; a retry then built a second `_EnipServer` without
    ever stopping the first, leaking its thread/socket. Now the partial
    server's own `stop()` is called before the exception propagates.
    """
    _FailingServer.instances = []
    monkeypatch.setattr("runner.protocols.ethernet_ip._EnipServer", _FailingServer)
    stack = EthernetIpStack(
        IpMedium("server", "127.0.0.1", 1), ProcessMemoryBackend(ProcessMemory()), {}
    )

    with pytest.raises(RuntimeError, match="boom"):
        stack.start()

    assert not stack.is_running
    assert len(_FailingServer.instances) == 1
    assert _FailingServer.instances[0].stopped


def test_server_publishes_to_client() -> None:
    """A server publishes the node's tags; a client reads them into its table.

    Exercises the real cpppo EtherNet/IP wire over a loopback port: two REAL tags
    flow from the server's backend to the client's backend.
    """
    port = _free_port()
    signals = {"level": "Level", "inflow": "Inflow"}

    server_memory = ProcessMemory()
    server_memory.write("level", 1.5)
    server_memory.write("inflow", 0.25)
    server = EthernetIpStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(server_memory),
        signals,
        interval=0.1,
    )

    client_memory = ProcessMemory()
    client = EthernetIpStack(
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


def test_client_writes_output_tag_to_server() -> None:
    """A client writes its `output` tag; the server pulls the client's write into its backend.

    Exercises the real cpppo EtherNet/IP wire in the write direction: an `output`
    tag flows from the client's backend to the server's, the opposite of an
    `input` tag.
    """
    port = _free_port()
    signals = {"setpoint": "Setpoint:DINT:output"}

    server_memory = ProcessMemory()
    server = EthernetIpStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(server_memory),
        signals,
        interval=0.1,
    )

    client_memory = ProcessMemory()
    client_memory.write("setpoint", 42)
    client = EthernetIpStack(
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


def test_server_output_tag_follows_the_backend_until_a_client_writes() -> None:
    """A setpoint the node holds is served; a client's write still reaches the node."""
    memory = ProcessMemory()
    memory.write("setpoint", 42)
    stack = EthernetIpStack(
        IpMedium("server", "127.0.0.1", _free_port()),
        ProcessMemoryBackend(memory),
        {"setpoint": "Setpoint:DINT:output"},
        interval=3600,  # synced by hand below
    )
    stack.start()
    try:
        server = stack._server
        assert server is not None
        assert server.read("Setpoint") == 42
        memory.write("setpoint", 50)
        stack._sync()
        assert server.read("Setpoint") == 50
        server.publish("Setpoint", 7)  # as a client's write leaves it
        memory.write("setpoint", 60)
        stack._sync()
        assert memory.get("setpoint") == 7
        stack._sync()
        assert (server.read("Setpoint"), memory.get("setpoint")) == (7, 7)
    finally:
        stack.stop()


def test_client_keeps_one_session_across_polls(monkeypatch: pytest.MonkeyPatch) -> None:
    """Polls reuse one registered session instead of opening one per poll."""
    port = _free_port()
    sessions: list[int] = []
    real_register = enip_client.connector.register

    def counting_register(self: object, *args: object, **kwargs: object) -> object:
        sessions.append(1)
        return real_register(self, *args, **kwargs)

    # Every new session sends one CIP Register.
    monkeypatch.setattr(enip_client.connector, "register", counting_register)
    server_memory = ProcessMemory()
    server_memory.write("level", 1.5)
    server = EthernetIpStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(server_memory),
        {"level": "Level"},
        interval=0.05,
    )
    client_memory = ProcessMemory()
    client = EthernetIpStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(client_memory),
        {"level": "Level"},
        interval=0.05,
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
    assert len(sessions) == 1


def test_client_drops_a_failed_session_and_reconnects() -> None:
    """A poll against a peer that is gone drops the session; the next poll dials again."""
    client = EthernetIpStack(
        IpMedium("client", "127.0.0.1", _free_port()),
        ProcessMemoryBackend(ProcessMemory()),
        {"level": "Level"},
    )
    assert client._poll() is False  # nothing listening: the dial fails, retried soon
    assert client._conn is None


class _BrokenSession:
    """A connected cpppo session double whose exchange fails."""

    closed = False

    def __enter__(self) -> "_BrokenSession":
        return self

    def __exit__(self, *_: object) -> None:
        return None

    def __init__(self, error: Exception | None = None) -> None:
        self.error = error or OSError("connection reset")

    def synchronous(self, operations: object, **_: object) -> None:
        raise self.error

    def close(self) -> None:
        self.closed = True


def test_client_failed_exchange_on_a_connected_session_keeps_the_interval() -> None:
    """A session that fails mid-exchange is dropped, but the peer was reached: no prompt retry."""
    client = EthernetIpStack(
        IpMedium("client", "127.0.0.1", _free_port()),
        ProcessMemoryBackend(ProcessMemory()),
        {"level": "Level"},
    )
    session = _BrokenSession()
    client._conn = session
    assert client._poll() is True
    assert client._conn is None
    assert session.closed


def test_client_drops_the_session_on_any_exchange_failure() -> None:
    """A malformed or missing reply (AssertionError, struct.error) drops the session too."""
    for error in (AssertionError("no reply"), struct.error("bad reply")):
        client = EthernetIpStack(
            IpMedium("client", "127.0.0.1", _free_port()),
            ProcessMemoryBackend(ProcessMemory()),
            {"level": "Level"},
        )
        session = _BrokenSession(error)
        client._conn = session
        assert client._poll() is True
        assert client._conn is None
        assert session.closed


# -- client options ------------------------------------------------------------


def test_route_options_maps_default_empty_and_explicit_routes() -> None:
    """Unset keeps cpppo's default; empty means unrouted; a value is parsed."""
    assert _route_options(None) == {}
    assert _route_options("") == {"route_path": False, "send_path": ""}
    assert _route_options("1/0") == {"route_path": [{"port": 1, "link": 0}]}
    assert _route_options("1/0/2/10.0.0.5")["route_path"][1] == {"port": 2, "link": "10.0.0.5"}


@pytest.mark.parametrize("route", ["garbage", "0/1", "1"])
def test_route_options_rejects_an_invalid_route(route: str) -> None:
    """A route that is not a port/link sequence raises ValueError."""
    with pytest.raises(ValueError, match="route_path"):
        _route_options(route)


def test_build_stack_forwards_ethernet_ip_timeout_and_route_path() -> None:
    """The ethernet_ip builder passes timeout and the raw route_path, empty included."""
    backend = ProcessMemoryBackend(ProcessMemory())
    config = {"host": "h", "port": "1", "timeout": "0.5", "route_path": ""}
    stack = _build_stack(ProtocolBinding("ethernet_ip", "client", config, {}), backend)
    assert isinstance(stack, EthernetIpStack)
    assert stack._timeout == 0.5
    assert stack._route == {"route_path": False, "send_path": ""}
    default = _build_stack(
        ProtocolBinding("ethernet_ip", "client", {"host": "h", "port": "1"}, {}), backend
    )
    assert isinstance(default, EthernetIpStack)
    assert default._timeout == EthernetIpStack.DEFAULT_TIMEOUT
    assert default._route == {}


@pytest.mark.parametrize(("key", "value"), [("timeout", "x"), ("route_path", "garbage")])
def test_build_stack_rejects_an_invalid_ethernet_ip_option(key: str, value: str) -> None:
    """A bad timeout or route_path is a NodeError naming the protocol."""
    config = {"host": "h", "port": "1", key: value}
    with pytest.raises(NodeError, match="ethernet_ip"):
        _build_stack(
            ProtocolBinding("ethernet_ip", "client", config, {}),
            ProcessMemoryBackend(ProcessMemory()),
        )


def test_client_reads_without_a_route_path() -> None:
    """An empty route_path sends unrouted requests, which the server serves too."""
    port = _free_port()
    server_memory = ProcessMemory()
    server_memory.write("level", 2.5)
    server = EthernetIpStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(server_memory),
        {"level": "Level"},
        interval=0.05,
    )
    client_memory = ProcessMemory()
    client = EthernetIpStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(client_memory),
        {"level": "Level"},
        interval=0.05,
        route_path="",
    )
    server.start()
    client.start()
    try:
        assert _wait_until(lambda: client_memory.get("level") == pytest.approx(2.5))
    finally:
        client.stop()
        server.stop()


def test_client_stop_returns_against_a_silent_peer() -> None:
    """A peer that accepts but never replies costs one timeout, not a hung stop()."""
    with socket.socket() as silent:
        silent.bind(("127.0.0.1", 0))
        silent.listen(4)  # the kernel completes the handshake; nothing ever answers
        client = EthernetIpStack(
            IpMedium("client", "127.0.0.1", silent.getsockname()[1]),
            ProcessMemoryBackend(ProcessMemory()),
            {"level": "Level"},
            interval=0.05,
            timeout=0.3,
        )
        begun = time.monotonic()
        assert client._poll() is False
        assert time.monotonic() - begun < 2.0
        client.start()
        time.sleep(0.1)
        begun = time.monotonic()
        client.stop()
        assert time.monotonic() - begun < 2.0


def test_client_saturates_an_out_of_range_output_and_logs_once(
    caplog: pytest.LogCaptureFixture,
) -> None:
    """An out-of-range output is written at its type's limit, logged once per change."""
    port = _free_port()
    signals = {"big": "Big:DINT:output", "small": "Small:DINT:output"}
    server_memory = ProcessMemory()
    server = EthernetIpStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(server_memory),
        signals,
        interval=0.05,
    )
    client_memory = ProcessMemory()
    client_memory.write("big", 2**31)
    client_memory.write("small", 7)
    client = EthernetIpStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(client_memory),
        signals,
        interval=0.05,
    )
    caplog.set_level(logging.INFO, logger="runner.protocols.base")
    server.start()
    client.start()
    try:
        assert _wait_until(lambda: server_memory.get("small") == 7)
        assert _wait_until(lambda: server_memory.get("big") == 2**31 - 1)
        time.sleep(0.3)  # several more polls
        messages = [r.getMessage() for r in caplog.records]
        assert messages.count("ethernet_ip point failed") == 1
        client_memory.write("big", 5)
        assert _wait_until(lambda: server_memory.get("big") == 5)
        assert any(r.getMessage() == "ethernet_ip point recovered" for r in caplog.records)
    finally:
        client.stop()
        server.stop()


# -- server conformance --------------------------------------------------------

_HEADER = struct.Struct("<HHII8sI")


class _RawSession:
    """A raw EtherNet/IP TCP session: register, then send CIP requests in SendRRData."""

    def __init__(self, port: int) -> None:
        self.sock = socket.create_connection(("127.0.0.1", port), timeout=2.0)
        self.send(0x65, b"\x01\x00\x00\x00")
        self.session = self.receive()[1]

    def send(self, command: int, data: bytes, session: int = 0, length: int | None = None) -> None:
        size = len(data) if length is None else length
        self.sock.sendall(_HEADER.pack(command, size, session, 0, b"heracles", 0) + data)

    def receive(self) -> tuple[int, int, int, bytes, bytes]:
        """Return (command, session, status, context, data) of one reply; raise on EOF."""
        header = self._exactly(_HEADER.size)
        command, length, session, status, context, _ = _HEADER.unpack(header)
        return command, session, status, context, self._exactly(length)

    def _exactly(self, size: int) -> bytes:
        out = b""
        while len(out) < size:
            chunk = self.sock.recv(size - len(out))
            if not chunk:
                raise EOFError
            out += chunk
        return out

    def request(self, cip: bytes, session: int | None = None) -> tuple[int, bytes]:
        """Send ``cip`` unconnected; return (encapsulation status, CIP reply)."""
        cpf = struct.pack("<IHH", 0, 0, 2) + struct.pack("<HHHH", 0, 0, 0xB2, len(cip)) + cip
        self.send(0x6F, cpf, self.session if session is None else session)
        _, _, status, _, data = self.receive()
        return status, data[16:]

    def is_closed(self) -> bool:
        try:
            return self.sock.recv(1) == b""
        except OSError:
            return True

    def close(self) -> None:
        self.sock.close()


def _unconnected_send(request: bytes) -> bytes:
    """Wrap ``request`` in an Unconnected Send to the Connection Manager, route 1/0."""
    pad = b"\0" if len(request) % 2 else b""
    head = bytes([0x52, 2, 0x20, 0x06, 0x24, 0x01, 0x0A, 0x0E]) + struct.pack("<H", len(request))
    return head + request + pad + bytes([1, 0, 1, 0])


@pytest.fixture
def served() -> Iterator[tuple[int, ProcessMemory]]:
    """A running server with a Read Only DINT ``A`` (5) and a Read/Write DINT ``B``."""
    port = _free_port()
    memory = ProcessMemory()
    memory.write("a", 5)
    stack = EthernetIpStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(memory),
        {"a": "A:DINT", "b": "B:DINT:output"},
        interval=0.05,
    )
    stack.start()
    try:
        yield port, memory
    finally:
        stack.stop()


@pytest.mark.parametrize(
    ("request_bytes", "status"),
    [
        (bytes([0x01, 2, 0x20, 0xF6, 0x24, 1]), 0x05),  # Ethernet Link: class unknown
        (bytes([0x01, 2, 0x20, 0x04, 0x24, 100]), 0x05),  # Assembly: class unknown
        (bytes([0x01, 2, 0x20, 0x01, 0x24, 5]), 0x16),  # Identity instance 5
        (bytes([0x01, 2, 0x20, 0x06, 0x24, 1]), 0x08),  # Get All on the Connection Manager
        (bytes([0x0E, 3, 0x20, 0x01, 0x24, 1, 0x30, 99]), 0x14),  # Identity attribute 99
        (bytes([0x4C, 3, 0x91, 4]) + b"Nope" + b"\x01\x00", 0x04),  # unknown tag
    ],
)
@pytest.mark.parametrize("wrapped", [True, False])
def test_request_to_a_missing_object_gets_a_cip_status_and_keeps_the_session(
    served: tuple[int, ProcessMemory], request_bytes: bytes, status: int, wrapped: bool
) -> None:
    """A missing class/instance/attribute/service/tag gets a CIP error, not a dropped session."""
    session = _RawSession(served[0])
    try:
        cip = _unconnected_send(request_bytes) if wrapped else request_bytes
        encap, reply = session.request(cip)
        assert encap == 0
        assert reply[:3] == bytes([request_bytes[0] | 0x80, 0, status])
        # The same session still serves a valid request (Identity product name).
        encap, reply = session.request(bytes([0x0E, 3, 0x20, 0x01, 0x24, 1, 0x30, 7]))
        assert (encap, reply[2]) == (0, 0)
        assert b"LOGIX" in reply
    finally:
        session.close()


def _forward_open(transport: int) -> bytes:
    """A small Forward Open to the Message Router with the given transport class/trigger byte."""
    body = bytes([0x54, 2, 0x20, 0x06, 0x24, 0x01, 0x0A, 0x0E])
    body += struct.pack("<IIHHI", 0, 0x1234, 0x42, 0x1337, 0xCAFE)
    body += bytes([1, 0, 0, 0])  # timeout multiplier, reserved
    body += struct.pack("<IHIH", 100_000, 0x43F4, 100_000, 0x43F4)
    return body + bytes([transport, 2, 0x20, 0x02, 0x24, 0x01])


@pytest.mark.parametrize("transport", [0x00, 0x01])
def test_forward_open_for_implicit_io_is_refused(
    served: tuple[int, ProcessMemory], transport: int
) -> None:
    """A class 0/1 Forward Open gets 0x01/0x0103; a class 3 one still succeeds."""
    session = _RawSession(served[0])
    try:
        encap, reply = session.request(_forward_open(transport))
        assert encap == 0
        assert reply[:6] == bytes([0xD4, 0, 0x01, 1]) + struct.pack("<H", 0x0103)
        assert reply[6:14] == struct.pack("<HHI", 0x42, 0x1337, 0xCAFE)
        encap, reply = session.request(_forward_open(0xA3))
        assert (encap, reply[:3]) == (0, bytes([0xD4, 0, 0]))
    finally:
        session.close()


def test_list_services_does_not_advertise_udp_io(served: tuple[int, ProcessMemory]) -> None:
    """ListServices advertises CIP encapsulation (bit 5) but not class 0/1 UDP (bit 8)."""
    session = _RawSession(served[0])
    try:
        session.send(0x04, b"")
        data = session.receive()[4]
        capability = struct.unpack_from("<H", data, 8)[0]
        assert capability & 0x20
        assert not capability & 0x100
    finally:
        session.close()


def test_unknown_session_handle_gets_status_0x64(served: tuple[int, ProcessMemory]) -> None:
    """A SendRRData on a session handle never registered is refused with 0x64."""
    session = _RawSession(served[0])
    try:
        encap, _ = session.request(bytes([0x0E, 3, 0x20, 1, 0x24, 1, 0x30, 7]), session.session ^ 1)
        assert encap == 0x64
    finally:
        session.close()


def test_overlong_encapsulation_gets_status_0x65_and_closes(
    served: tuple[int, ProcessMemory],
) -> None:
    """A header announcing more than 65511 bytes is refused at once, not waited on."""
    session = _RawSession(served[0])
    try:
        session.send(0x6F, b"", session.session, length=0xFFFF)
        command, handle, status, context, data = session.receive()
        assert (command, handle, status, context, data) == (
            0x6F,
            session.session,
            0x65,
            b"heracles",
            b"",
        )
        assert session.is_closed()
    finally:
        session.close()


def test_length_guard_passes_whole_frames_before_refusing() -> None:
    """Frames before an over-long header reach cpppo; the refusal comes on the next read."""
    ours, peer = socket.socketpair()
    try:
        guard = _LengthGuard(ours)
        good = _HEADER.pack(0x6F, 2, 7, 0, b"ctx-good", 0) + b"ok"
        bad = _HEADER.pack(0x70, 0xFFFF, 9, 0, b"ctx-bad!", 0)
        peer.sendall(good + bad)
        time.sleep(0.05)
        assert guard.recv(4096) == good
        assert guard.recv(4096) == b""
        assert peer.recv(4096) == _HEADER.pack(0x70, 0, 9, 0x65, b"ctx-bad!", 0)
        assert guard.recv(4096) == b""
        assert guard.fileno() == ours.fileno()
    finally:
        ours.close()
        peer.close()


def test_write_to_a_read_only_tag_is_refused_with_0x0f(
    served: tuple[int, ProcessMemory],
) -> None:
    """A cpppo client and pycomm3 both get 0x0F writing an ``input`` tag; ``output`` still works."""
    port, memory = served
    conn = enip_client.connector(host="127.0.0.1", port=port, timeout=2.0)
    with conn:
        operations = enip_client.parse_operations(["A=(DINT)9", "B=(DINT)3"])
        results = list(conn.synchronous(operations=operations, timeout=2.0))
    conn.close()
    assert [result[4] for result in results] == [0x0F, 0]
    with LogixDriver(f"127.0.0.1:{port}") as plc:
        refused = plc.write(("A", 11))
        assert refused.error
        assert plc.read("A").value == 5
    assert _wait_until(lambda: memory.get("b") == 3)
    assert memory.get("a") == 5


def test_server_restarts_on_the_same_port_in_process() -> None:
    """stop() releases TCP and UDP, so a new server binds the same port; UDP discovery answers."""
    port = _free_port()
    for _ in range(2):
        stack = EthernetIpStack(
            IpMedium("server", "127.0.0.1", port),
            ProcessMemoryBackend(ProcessMemory()),
            {"level": "Level"},
        )
        stack.start()
        try:
            with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as udp:
                udp.settimeout(2.0)
                udp.sendto(_HEADER.pack(0x63, 0, 0, 0, b"discover", 0), ("127.0.0.1", port))
                reply = udp.recv(1024)
            assert _HEADER.unpack_from(reply)[0] == 0x63
            assert b"LOGIX5561" in reply
        finally:
            stack.stop()
    assert threading.active_count() < 50


def test_udp_list_identity_reports_the_interface_it_reached() -> None:
    """A server on every interface reports, over UDP, the address the request came in on."""
    port = _free_port()
    stack = EthernetIpStack(
        IpMedium("server", "0.0.0.0", port), ProcessMemoryBackend(ProcessMemory()), {"l": "L"}
    )
    stack.start()
    try:
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as udp:
            udp.settimeout(2.0)
            udp.sendto(_HEADER.pack(0x63, 0, 0, 0, b"discover", 0), ("127.0.0.1", port))
            reply = udp.recv(1024)
    finally:
        stack.stop()
    # Header, item count, type id, length, version, then sockaddr family and port
    offset = _HEADER.size + 2 + 2 + 2 + 2 + 2 + 2
    assert socket.inet_ntoa(reply[offset : offset + 4]) == "127.0.0.1"


def _served_setpoint(memory: ProcessMemory, cip_type: str = "DINT") -> EthernetIpStack:
    """A server of one output tag, synced by hand."""
    return EthernetIpStack(
        IpMedium("server", "127.0.0.1", _free_port()),
        ProcessMemoryBackend(memory),
        {"setpoint": f"Setpoint:{cip_type}:output"},
        interval=3600,
    )


def test_a_restarted_server_serves_the_nodes_value_again() -> None:
    """The fresh tags of a second start are no client's write."""
    memory = ProcessMemory()
    memory.write("setpoint", 5)
    stack = _served_setpoint(memory)
    for _ in range(2):
        stack.start()
        try:
            assert stack._server is not None
            assert (stack._server.read("Setpoint"), memory.get("setpoint")) == (5, 5)
        finally:
            stack.stop()


def test_a_client_write_during_the_sync_reaches_the_node(monkeypatch: pytest.MonkeyPatch) -> None:
    """A write that lands while the node's own change is being fitted is not overwritten."""
    memory = ProcessMemory()
    memory.write("setpoint", 5)
    stack = _served_setpoint(memory)
    stack.start()
    try:
        server, backend = stack._server, stack._backend
        assert server is not None
        real_read = backend.read_point

        def slow_read(ref: PointRef) -> SignalValue:
            """Read the backend as slowly as an OpenPLC image, a client writing meanwhile."""
            value = real_read(ref)
            server.publish("Setpoint", 7)
            return value

        memory.write("setpoint", 6)
        with monkeypatch.context() as patch:
            patch.setattr(backend, "read_point", slow_read)
            stack._sync()
        assert memory.get("setpoint") == 7
    finally:
        stack.stop()
