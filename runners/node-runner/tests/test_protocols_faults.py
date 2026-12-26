"""Tests that a stack logs what fails once, and its recovery, whatever the protocol."""

import logging
import socket
import threading
import time
import uuid
from collections.abc import Callable
from types import SimpleNamespace

import canopen
import pytest

from runner.process_memory import ProcessMemory
from runner.protocols.backend import ProcessMemoryBackend
from runner.protocols.base import Faults, IpMedium, PeriodicThread, ProtocolStack
from runner.protocols.canopen_stack import CanMedium, CanopenStack
from runner.protocols.dnp3_stack import Dnp3Link, Dnp3Stack
from runner.protocols.ethernet_ip import EthernetIpStack
from runner.protocols.modbus import ModbusStack
from runner.protocols.mqtt import MqttClientStack, MqttSession
from runner.protocols.opcua import OpcuaStack

_INTERVAL = 0.1


def _free_port() -> int:
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 0))
        return int(probe.getsockname()[1])


def _wait_until(predicate: Callable[[], bool], timeout: float = 8.0) -> bool:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return True
        time.sleep(0.02)
    return False


def _table() -> ProcessMemoryBackend:
    return ProcessMemoryBackend(ProcessMemory())


def _modbus(role: str, port: int) -> ProtocolStack:
    medium = IpMedium("server" if role == "server" else "client", "127.0.0.1", port)
    return ModbusStack(medium, _table(), {"level": "hr:0"}, interval=_INTERVAL)


def _ethernet_ip(role: str, port: int) -> ProtocolStack:
    medium = IpMedium("server" if role == "server" else "client", "127.0.0.1", port)
    return EthernetIpStack(medium, _table(), {"level": "Level"}, interval=_INTERVAL)


def _opcua(role: str, port: int) -> ProtocolStack:
    medium = IpMedium("server" if role == "server" else "client", "127.0.0.1", port)
    return OpcuaStack(medium, _table(), {"level": "ns=2;s=Level"}, interval=_INTERVAL)


def _dnp3(role: str, port: int) -> ProtocolStack:
    link = Dnp3Link("outstation" if role == "server" else "master", "127.0.0.1", port)
    return Dnp3Stack(link, _table(), {"level": "ai:0"}, interval=_INTERVAL)


def _records(caplog: pytest.LogCaptureFixture) -> list[logging.LogRecord]:
    """Return the runner's records, without the libraries' own."""
    return [r for r in caplog.records if r.name.startswith("runner")]


def _messages(caplog: pytest.LogCaptureFixture) -> list[str]:
    """Return the runner's messages."""
    return [r.getMessage() for r in _records(caplog)]


@pytest.mark.parametrize(
    ("build", "protocol"),
    [(_modbus, "modbus"), (_ethernet_ip, "ethernet_ip"), (_opcua, "opcua"), (_dnp3, "dnp3")],
)
def test_a_client_logs_an_unreachable_peer_once_and_its_return(
    build: Callable[[str, int], ProtocolStack], protocol: str, caplog: pytest.LogCaptureFixture
) -> None:
    """A dead peer is one warning naming it, however many polls fail; its return is one line."""
    port = _free_port()
    client, server = build("client", port), build("server", port)
    failed, recovered = f"{protocol} peer failed", f"{protocol} peer recovered"
    with caplog.at_level("INFO", logger="runner"):
        client.start()
        try:
            assert _wait_until(lambda: failed in _messages(caplog))
            time.sleep(5 * _INTERVAL)
            assert _messages(caplog) == [failed]
            assert _records(caplog)[-1].levelno == logging.WARNING
            assert _records(caplog)[-1].__dict__["peer"] == f"127.0.0.1:{port}"
            server.start()
            assert _wait_until(lambda: recovered in _messages(caplog))
        finally:
            client.stop()
            server.stop()


def test_an_mqtt_client_logs_an_unreachable_broker_once(caplog: pytest.LogCaptureFixture) -> None:
    """A broker that is not there is one warning, however many connections fail."""
    medium = IpMedium("client", "127.0.0.1", _free_port())
    session = MqttSession("node")
    client = MqttClientStack(
        medium, _table(), {"level": "level"}, session=session, interval=_INTERVAL
    )
    with caplog.at_level("INFO", logger="runner"):
        client.start()
        try:
            assert _wait_until(lambda: bool(_messages(caplog)))
            time.sleep(5 * _INTERVAL)
        finally:
            client.stop()
    assert _messages(caplog) == ["mqtt peer failed"]


def test_a_canopen_master_logs_a_silent_slave_once(caplog: pytest.LogCaptureFixture) -> None:
    """A slave that does not answer is one warning, for all its points and polls."""
    medium = CanMedium("master", f"vt-{uuid.uuid4()}", node_id=3, bustype="virtual")
    signals = {"level": "sdo:0x2000", "flow": "sdo:0x2001"}
    master = CanopenStack(medium, _table(), signals, interval=_INTERVAL)
    with caplog.at_level("INFO", logger="runner"):
        master.start()
        try:
            assert _wait_until(lambda: bool(_messages(caplog)))
            time.sleep(1.5)  # a request waits 0.3 s for its answer
        finally:
            master.stop()
    assert _messages(caplog) == ["canopen peer failed"]
    assert _records(caplog)[0].__dict__["peer"] == "node 3"


def test_a_modbus_request_the_server_refuses_is_named_once(
    caplog: pytest.LogCaptureFixture,
) -> None:
    """An address the server lacks is one warning naming the signal; the others keep flowing."""
    port = _free_port()
    server = _modbus("server", port)
    memory = ProcessMemory()
    client = ModbusStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(memory),
        {"level": "hr:0", "missing": "hr:500"},
        interval=_INTERVAL,
    )
    server.start()
    with caplog.at_level("INFO", logger="runner"):
        client.start()
        try:
            assert _wait_until(lambda: bool(_messages(caplog)))
            time.sleep(5 * _INTERVAL)
        finally:
            client.stop()
            server.stop()
    assert _messages(caplog) == ["modbus request failed"]
    assert _records(caplog)[0].__dict__["request"] == "read hr:500 (missing)"
    assert "level" in memory.snapshot()


def test_a_fault_whose_text_changes_is_still_one_fault(caplog: pytest.LogCaptureFixture) -> None:
    """An error text with a port or a time in it does not log at every cycle."""
    faults = Faults("modbus")
    with caplog.at_level("INFO", logger="runner"):
        for text in ("closed after 0.003 s", "closed after 0.004 s", None, "refused"):
            faults.report("10.0.0.1:502", text, kind="peer")
    failed = "modbus peer failed"
    assert _messages(caplog) == [failed, "modbus peer recovered", failed]
    assert _records(caplog)[0].__dict__["error"] == "closed after 0.003 s"


def test_a_canopen_index_that_never_answers_is_not_a_lost_node(
    caplog: pytest.LogCaptureFixture, monkeypatch: pytest.MonkeyPatch
) -> None:
    """A node that answers for one index is up: the silent index and the refused one are points."""

    class _Sdo:
        """The object dictionary of a remote node: one good index, one silent, one refused."""

        def __getitem__(self, index: int) -> object:
            if index == 0x2001:
                raise canopen.SdoCommunicationError("No SDO response received")
            if index == 0x2002:
                raise canopen.SdoAbortedError(0x06020000)
            return SimpleNamespace(raw=1.5)

    medium = CanMedium("master", f"vt-{uuid.uuid4()}", node_id=3, bustype="virtual")
    signals = {"level": "sdo:0x2000", "silent": "sdo:0x2001", "refused": "sdo:0x2002"}
    master = CanopenStack(medium, _table(), signals)
    monkeypatch.setattr(master, "_nodes", {3: SimpleNamespace(sdo=_Sdo())})
    with caplog.at_level("INFO", logger="runner"):
        for _ in range(3):
            master._poll()
    assert _messages(caplog) == ["canopen point failed"] * 2
    assert {r.__dict__["point"] for r in _records(caplog)} == {"silent", "refused"}


def test_an_ethernet_ip_tag_the_server_lacks_is_named_once(
    caplog: pytest.LogCaptureFixture,
) -> None:
    """A tag read or written with an error status is one warning naming the signal."""
    port = _free_port()
    server = _ethernet_ip("server", port)
    memory = ProcessMemory()
    client = EthernetIpStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(memory),
        {"level": "Level", "missing": "Missing", "lost": "Lost:REAL:output"},
        interval=_INTERVAL,
    )
    server.start()
    with caplog.at_level("INFO", logger="runner"):
        client.start()
        try:
            assert _wait_until(lambda: len(_messages(caplog)) >= 2)
            time.sleep(5 * _INTERVAL)
        finally:
            client.stop()
            server.stop()
    assert _messages(caplog) == ["ethernet_ip request failed"] * 2
    requests = {r.__dict__["request"] for r in _records(caplog)}
    assert requests == {"read Missing (missing)", "write Lost (lost)"}
    assert "level" in memory.snapshot()


def test_faults_keep_kinds_apart(caplog: pytest.LogCaptureFixture) -> None:
    """A point and a peer of the same name fail and recover on their own."""
    faults = Faults("modbus")
    with caplog.at_level("INFO", logger="runner"):
        faults.report("a", None)
        faults.report("a", "timeout", kind="peer")
        faults.report("a", None)
        faults.report("a", None, kind="peer")
    assert _messages(caplog) == ["modbus peer failed", "modbus peer recovered"]


def test_a_failing_callback_is_logged_once_per_streak(caplog: pytest.LogCaptureFixture) -> None:
    """A cycle that fails again and again is one warning, and one line when it works again."""
    calls = 0
    enough = threading.Event()

    def flaky() -> None:
        nonlocal calls
        calls += 1
        if calls >= 5:
            enough.set()
        if calls < 4:
            raise RuntimeError("bad frame")

    worker = PeriodicThread(0.01, flaky)
    with caplog.at_level("INFO", logger="runner"):
        worker.start()
        assert enough.wait(timeout=5)
        worker.stop()
    assert _messages(caplog) == ["periodic callback failed", "periodic callback recovered"]
