"""Tests for the MQTT stacks: addresses, payloads, and a real broker with real clients."""

import base64
import hashlib
import json
import shutil
import socket
import subprocess
import sys
import threading
import time
from collections.abc import Callable, Iterator
from pathlib import Path
from typing import Any, cast
from unittest.mock import MagicMock, Mock

import paho.mqtt.client as paho
import pysparkplug as spb
import pytest

from runner.node import NodeError, _build_stack
from runner.process_memory import PointSample, ProcessMemory
from runner.protocols import mqtt
from runner.protocols.backend import ProcessMemoryBackend
from runner.protocols.base import Faults, IpMedium
from runner.protocols.mqtt import (
    MqttBrokerStack,
    MqttClientStack,
    MqttSession,
    SparkplugIdentity,
    SparkplugStack,
    _metric,
    _parse_point,
    _Point,
    _SparkplugClient,
    decode_payload,
    encode_sample,
    mosquitto_config,
    mosquitto_password_line,
)
from runner.spec import ProtocolBinding

#: Marks a test running the real broker program, which the runner image ships.
needs_mosquitto = pytest.mark.skipif(
    shutil.which("mosquitto") is None,
    reason="the MQTT broker role runs mosquitto; install mosquitto on the host",
)


def _free_port() -> int:
    """Return a loopback port nothing listens on."""
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 0))
        return int(probe.getsockname()[1])


def _wait_until(predicate: Callable[[], bool], timeout: float = 8.0) -> bool:
    """Poll predicate until it holds or timeout seconds pass."""
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return True
        time.sleep(0.05)
    return False


def test_parse_point_reads_topic_type_and_direction() -> None:
    """A topic keeps its slashes and colons; type and direction peel from the right."""
    assert _parse_point("plant/tank/level") == _Point("plant/tank/level", "double", "input")
    assert _parse_point("plant/pump/run:boolean:output") == _Point(
        "plant/pump/run", "boolean", "output"
    )
    assert _parse_point("Tank/Level:Float") == _Point("Tank/Level", "float", "input")
    assert _parse_point("a:b/c:int32") == _Point("a:b/c", "int32", "input")


@pytest.mark.parametrize("address", ["", "plant/+/level", "plant/#", "$SYS/broker", ":output"])
def test_parse_point_rejects_wildcards_reserved_and_empty_topics(address: str) -> None:
    """A point needs one concrete topic, never a wildcard or a broker-reserved one."""
    with pytest.raises(ValueError, match="address"):
        _parse_point(address)


#: An acquisition time, in milliseconds since the epoch.
_ACQUIRED = 1_798_000_000_000


def _sample(value: float) -> PointSample:
    """A sample of value, acquired at `_ACQUIRED`."""
    return PointSample(value, _ACQUIRED, 0)


def test_plain_payloads_round_trip() -> None:
    """Plain payloads carry the value as text; booleans read the usual spellings."""
    assert encode_sample(_sample(21.5), "plain") == b"21.5"
    assert encode_sample(_sample(True), "plain") == b"true"
    assert decode_payload(b" 21.5 ", "plain", "real") == (21.5, None)
    assert decode_payload(b"7", "plain", "int") == (7, None)
    for text, value in ((b"ON", True), (b"1", True), (b"false", False), (b"off", False)):
        assert decode_payload(text, "plain", "bool") == (value, None)
    with pytest.raises(ValueError, match="not a boolean"):
        decode_payload(b"maybe", "plain", "bool")
    with pytest.raises(ValueError, match="not a number"):
        decode_payload(b"n/a", "plain", "real")


def test_json_payloads_round_trip() -> None:
    """JSON payloads carry the value and when it was acquired; a bare JSON value is read too."""
    encoded = encode_sample(_sample(3), "json")
    assert json.loads(encoded) == {"value": 3, "timestamp": _ACQUIRED}
    assert decode_payload(encoded, "json", "int") == (3, _ACQUIRED)
    assert decode_payload(b"4.5", "json", "real") == (4.5, None)
    with pytest.raises(ValueError, match="not JSON"):
        decode_payload(b"{", "json", "real")
    with pytest.raises(ValueError, match="no number"):
        decode_payload(b'{"value": "high"}', "json", "real")


@pytest.mark.parametrize(
    "timestamp",
    ['"2026-12-26T12:00Z"', "1798288760", "1798288760000000", "1" + "0" * 400, "null", None],
    ids=["text", "seconds", "microseconds", "absurd", "null", "none"],
)
def test_json_without_a_timestamp_in_milliseconds_dates_from_its_arrival(
    timestamp: str | None,
) -> None:
    """A device that stamps its values otherwise, or not at all, does not look stale for ever."""
    stamp = "" if timestamp is None else f', "timestamp": {timestamp}'
    payload = f'{{"value": 1.5{stamp}}}'.encode()
    assert decode_payload(payload, "json", "real") == (1.5, None)


@pytest.mark.parametrize("value", [float("inf"), float("nan")])
def test_json_carries_a_non_finite_value_as_null(value: float) -> None:
    """JSON has no Infinity or NaN: the value is null."""
    encoded = encode_sample(_sample(value), "json")

    def refuse(constant: str) -> None:
        raise AssertionError(f"{constant} is not JSON")

    assert json.loads(encoded, parse_constant=refuse)["value"] is None


def test_a_point_never_written_is_not_published() -> None:
    """A topic appears with the node's first value, not with a zero nobody measured."""
    memory = ProcessMemory()
    stack = MqttClientStack(
        IpMedium("client", "127.0.0.1", 1),
        ProcessMemoryBackend(memory),
        {"level": "level", "flow": "flow"},
        session=MqttSession("node"),
    )
    client = Mock()
    client.publish.return_value.rc = 0
    stack._client = client
    stack._connected.set()
    memory.write("level", 0.0)
    stack._sync()
    assert [call.args[0] for call in client.publish.call_args_list] == ["level"]


@needs_mosquitto
def test_a_broker_that_ends_by_itself_is_an_error(caplog: pytest.LogCaptureFixture) -> None:
    """A dead broker is logged with its last words; one the node stops is not."""
    stack = MqttBrokerStack(IpMedium("server", "127.0.0.1", _free_port()))
    with caplog.at_level("INFO", logger="runner"):
        stack.start()
        assert stack._process is not None
        stack._process.kill()
        assert _wait_until(lambda: bool(caplog.records))
        stack.stop()
        stack.start()
        stack.stop()
        time.sleep(0.2)
    (record,) = caplog.records
    assert (record.levelname, record.getMessage()) == ("ERROR", "mqtt broker ended")
    assert record.__dict__["exit_code"] == -9
    assert "running" in record.__dict__["log"]


def test_a_host_logs_an_edge_nodes_death_and_return(caplog: pytest.LogCaptureFixture) -> None:
    """Only the death of the session it follows counts; an old session's will comes too late."""
    host = _sparkplug(1, ProcessMemory(), {"level": "Level:float:output"}, "host", "scada")
    edge = _sparkplug(1, ProcessMemory(), {"level": "Level:float"}, "edge", "edge1")
    client = _SparkplugClient(MqttSession("host"), host._faults)

    def birth(bd_seq: int) -> None:
        metrics = (_metric("bdSeq", spb.DataType.INT64, bd_seq),)
        payload = spb.NBirth(timestamp=1, seq=0, metrics=metrics)
        message = spb.Message(host._topic("NBIRTH"), payload, spb.QoS.AT_MOST_ONCE, False)
        host._on_data(client, message)

    with caplog.at_level("INFO", logger="runner"):
        birth(4)
        host._on_death(client, edge._death(3))
        assert caplog.records == []
        host._on_death(client, edge._death(4))
        host._on_death(client, edge._death(4))
        birth(5)
    assert [r.getMessage() for r in caplog.records] == ["mqtt edge failed", "mqtt edge recovered"]
    assert caplog.records[0].__dict__["edge"] == "plant/edge1"


def test_a_host_that_missed_the_births_believes_any_death(caplog: pytest.LogCaptureFixture) -> None:
    """On a new connection the host follows no session yet, so a death is its edge node's."""
    host = _sparkplug(1, ProcessMemory(), {"level": "Level:float:output"}, "host", "scada")
    edge = _sparkplug(1, ProcessMemory(), {"level": "Level:float"}, "edge", "edge1")
    client = Mock()
    host._edge_bd_seq = 4  # of the session before the host lost the broker
    host._on_connect(client)
    with caplog.at_level("INFO", logger="runner"):
        host._on_death(client, edge._death(7))
    assert [r.getMessage() for r in caplog.records] == ["mqtt edge failed"]


@pytest.mark.parametrize("fmt", ["plain", "json"])
@pytest.mark.parametrize("payload", [b"inf", b"1e999", b"Infinity", b"[" * 200_000, b"\xff"])
def test_client_survives_a_bad_message(fmt: str, payload: bytes) -> None:
    """A payload an int point cannot hold is dropped, and the next one is still received."""
    memory = ProcessMemory()
    stack = MqttClientStack(
        IpMedium("client", "127.0.0.1", 1),
        ProcessMemoryBackend(memory),
        {"count": "plant/count:int32:output"},
        fmt=fmt,
        session=MqttSession("c"),
    )
    message = paho.MQTTMessage(topic=b"plant/count")
    message.payload = payload
    stack._on_message(MagicMock(), None, message)
    assert "count" not in memory.snapshot()
    message.payload = b"7"
    stack._on_message(MagicMock(), None, message)
    assert memory.get("count") == 7


def test_client_rejects_a_bad_format_or_a_topic_mapped_twice() -> None:
    """Only plain and json are topic formats, and two outputs cannot share a topic."""
    backend = ProcessMemoryBackend(ProcessMemory())
    endpoint = IpMedium("client", "127.0.0.1", 1883)
    session = MqttSession("c")
    with pytest.raises(ValueError, match="format"):
        MqttClientStack(endpoint, backend, {}, session=session, fmt="sparkplug")
    with pytest.raises(ValueError, match="mapped twice"):
        MqttClientStack(
            endpoint, backend, {"a": "t:output", "b": "t:int32:output"}, session=session
        )


@pytest.mark.parametrize("acknowledged", [False, True], ids=["pending-connack", "lost-session"])
def test_client_leaves_pending_or_lost_session_to_network_loop(
    monkeypatch: pytest.MonkeyPatch, acknowledged: bool
) -> None:
    """A pending CONNACK or lost session must not trigger a competing CONNECT."""
    client = MagicMock(spec=paho.Client)
    monkeypatch.setattr(mqtt, "_paho_client", lambda _session: client)
    monkeypatch.setattr("runner.protocols.base.PeriodicThread", MagicMock())
    monkeypatch.setattr(mqtt, "_CONNECT_TIMEOUT", 0)
    stack = MqttClientStack(
        IpMedium("client", "127.0.0.1", 1883),
        ProcessMemoryBackend(ProcessMemory()),
        {},
        session=MqttSession("reconnect-regression"),
    )
    stack.start()
    try:
        stack._sync()
        if acknowledged:
            client.on_connect(client, None, {}, paho.CONNACK_ACCEPTED)
            client.on_disconnect(client, None, paho.MQTT_ERR_CONN_LOST)
        for _ in range(10):
            assert not stack._sync()
        assert client.connect.call_count == 1
        assert client.loop_start.call_count == 1
    finally:
        stack.stop()

    # The same stack can start again, including after stopping before CONNACK.
    client.reset_mock()
    stack.start()
    try:
        stack._sync()
        assert client.connect.call_count == 1
        assert client.loop_start.call_count == 1
    finally:
        stack.stop()


def test_client_retries_initial_failure_before_network_loop_starts(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """An initial TCP failure remains retryable; pending MQTT is owned by Paho."""
    client = MagicMock(spec=paho.Client)
    client.connect.side_effect = [ConnectionRefusedError("offline"), None]
    monkeypatch.setattr(mqtt, "_paho_client", lambda _session: client)
    monkeypatch.setattr("runner.protocols.base.PeriodicThread", MagicMock())
    monkeypatch.setattr(mqtt, "_CONNECT_TIMEOUT", 0)
    stack = MqttClientStack(
        IpMedium("client", "127.0.0.1", 1883),
        ProcessMemoryBackend(ProcessMemory()),
        {},
        session=MqttSession("initial-retry-regression"),
    )
    stack.start()
    try:
        assert not stack._sync()
        client.loop_start.assert_not_called()
        assert not stack._sync()
        for _ in range(10):
            assert not stack._sync()
        assert client.connect.call_count == 2
        client.loop_start.assert_called_once()
    finally:
        stack.stop()


@pytest.fixture
def broker() -> Iterator[int]:
    """Run an anonymous broker on a free loopback port; yield the port."""
    if shutil.which("mosquitto") is None:
        pytest.skip("the MQTT broker role runs mosquitto; install mosquitto on the host")
    port = _free_port()
    stack = MqttBrokerStack(IpMedium("server", "127.0.0.1", port))
    stack.start()
    try:
        yield port
    finally:
        stack.stop()
    assert not stack.is_running


def _client(
    port: int, memory: ProcessMemory, signals: dict[str, str], **session: object
) -> MqttClientStack:
    """Return a 0.05 s plain client on the loopback broker."""
    fmt = str(session.pop("fmt", "plain"))
    return MqttClientStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(memory),
        signals,
        session=MqttSession(**session),  # type: ignore[arg-type]
        fmt=fmt,
        interval=0.05,
    )


@pytest.mark.parametrize("fmt", ["plain", "json"])
def test_clients_exchange_points_through_the_broker(broker: int, fmt: str) -> None:
    """One client publishes its inputs; another subscribes them as outputs, typed."""
    sensor = ProcessMemory()
    sensor.write("level", 1.25)
    sensor.write("running", True)
    scada = ProcessMemory()
    publisher = _client(
        broker,
        sensor,
        {"level": "plant/tank/level", "running": "plant/pump/run:boolean"},
        client_id="sensor",
        fmt=fmt,
    )
    subscriber = _client(
        broker,
        scada,
        {"level": "plant/tank/level:output", "running": "plant/pump/run:boolean:output"},
        client_id="scada",
        fmt=fmt,
    )
    subscriber.start()
    publisher.start()
    try:
        assert _wait_until(lambda: scada.get("level") == 1.25 and scada.get("running") is True)
        sensor.write("level", 2.5)
        assert _wait_until(lambda: scada.get("level") == 2.5)
    finally:
        publisher.stop()
        subscriber.stop()


def test_a_late_subscriber_gets_the_retained_value(broker: int) -> None:
    """Inputs are retained, so a client subscribing after the publish still reads them."""
    sensor = ProcessMemory()
    sensor.write("level", 0.75)
    publisher = _client(broker, sensor, {"level": "plant/level"}, client_id="sensor")
    publisher.start()
    try:
        time.sleep(0.5)
        scada = ProcessMemory()
        late = _client(broker, scada, {"level": "plant/level:output"}, client_id="late")
        late.start()
        try:
            assert _wait_until(lambda: scada.get("level") == 0.75)
        finally:
            late.stop()
    finally:
        publisher.stop()


@needs_mosquitto
def test_broker_with_users_refuses_anonymous_and_wrong_passwords() -> None:
    """A broker with users lets a listed user in and keeps the others out."""
    port = _free_port()
    broker = MqttBrokerStack(IpMedium("server", "127.0.0.1", port), users={"op": "secret"})
    broker.start()
    try:
        outcomes: dict[str, int] = {}
        for label, credentials in (
            ("ok", ("op", "secret")),
            ("bad", ("op", "nope")),
            ("anon", None),
        ):
            client = paho.Client(client_id=label)
            if credentials:
                client.username_pw_set(*credentials)
            done = threading.Event()

            def on_connect(
                _c: paho.Client,
                _u: object,
                _f: object,
                rc: int,
                label: str = label,
                done: threading.Event = done,
            ) -> None:
                outcomes[label] = rc
                done.set()

            client.on_connect = on_connect
            client.connect("127.0.0.1", port)
            client.loop_start()
            done.wait(5)
            client.disconnect()
            client.loop_stop()
        assert outcomes["ok"] == paho.CONNACK_ACCEPTED
        assert outcomes["bad"] != paho.CONNACK_ACCEPTED
        assert outcomes["anon"] != paho.CONNACK_ACCEPTED
    finally:
        broker.stop()


@needs_mosquitto
def test_client_retries_until_the_broker_listens() -> None:
    """A client started before its broker connects once the broker is up."""
    port = _free_port()
    scada = ProcessMemory()
    sensor = ProcessMemory()
    sensor.write("level", 3.0)
    subscriber = _client(port, scada, {"level": "plant/level:output"}, client_id="scada")
    publisher = _client(port, sensor, {"level": "plant/level"}, client_id="sensor")
    subscriber.start()
    publisher.start()
    try:
        time.sleep(0.3)
        broker = MqttBrokerStack(IpMedium("server", "127.0.0.1", port))
        broker.start()
        try:
            assert _wait_until(lambda: scada.get("level") == 3.0)
        finally:
            broker.stop()
    finally:
        publisher.stop()
        subscriber.stop()


@needs_mosquitto
@pytest.mark.parametrize("version", ["3.1.1", "5"])
def test_clients_restore_subscriptions_and_values_after_broker_restart(version: str) -> None:
    """A fresh broker gets unchanged inputs and renewed subscriptions automatically."""
    port = _free_port()
    broker = MqttBrokerStack(IpMedium("server", "127.0.0.1", port))
    sensor, scada = ProcessMemory(), ProcessMemory()
    sensor.write("level", 3.0)
    publisher = _client(port, sensor, {"level": "plant/level"}, client_id="sensor", version=version)
    subscriber = _client(
        port, scada, {"level": "plant/level:output"}, client_id="scada", version=version
    )
    broker.start()
    publisher.start()
    subscriber.start()
    try:
        assert _wait_until(lambda: scada.get("level") == 3.0)
        broker.stop()
        assert _wait_until(
            lambda: not publisher._connected.is_set() and not subscriber._connected.is_set()
        )
        scada.write("level", -1.0)
        broker.start()
        assert _wait_until(lambda: scada.get("level") == 3.0)
        sensor.write("level", 4.0)
        assert _wait_until(lambda: scada.get("level") == 4.0)
    finally:
        publisher.stop()
        subscriber.stop()
        broker.stop()


@pytest.mark.parametrize("fmt", ["plain", "json"])
def test_mqtt5_and_311_clients_share_the_broker(broker: int, fmt: str) -> None:
    """A client speaking MQTT 5 publishes; one speaking 3.1.1 and one speaking 5 both read."""
    sensor = ProcessMemory()
    sensor.write("level", 4.5)
    old, new = ProcessMemory(), ProcessMemory()
    publisher = _client(
        broker, sensor, {"level": "plant/level"}, client_id="sensor5", version="5", fmt=fmt
    )
    readers = [
        _client(broker, old, {"level": "plant/level:output"}, client_id="scada311", fmt=fmt),
        _client(
            broker, new, {"level": "plant/level:output"}, client_id="scada5", version="5", fmt=fmt
        ),
    ]
    for stack in (*readers, publisher):
        stack.start()
    try:
        assert _wait_until(lambda: old.get("level") == 4.5 and new.get("level") == 4.5)
        sensor.write("level", 5.5)
        assert _wait_until(lambda: old.get("level") == 5.5 and new.get("level") == 5.5)
    finally:
        for stack in (publisher, *readers):
            stack.stop()


@needs_mosquitto
def test_broker_with_users_refuses_an_mqtt5_client_with_a_wrong_password() -> None:
    """The password check holds for MQTT 5 clients too."""
    port = _free_port()
    broker = MqttBrokerStack(IpMedium("server", "127.0.0.1", port), users={"op": "secret"})
    broker.start()
    try:
        memory = ProcessMemory()
        memory.write("level", 1.0)
        good = _client(
            port,
            memory,
            {"level": "a/level"},
            client_id="good",
            version="5",
            username="op",
            password="secret",
        )
        bad = _client(
            port,
            memory,
            {"level": "b/level"},
            client_id="bad",
            version="5",
            username="op",
            password="nope",
        )
        good.start()
        bad.start()
        try:
            assert _wait_until(lambda: good._connected.is_set())
            time.sleep(0.5)
            assert not bad._connected.is_set()
        finally:
            good.stop()
            bad.stop()
    finally:
        broker.stop()


@needs_mosquitto
def test_broker_reports_a_port_it_cannot_listen_on() -> None:
    """A port already taken makes mosquitto exit, and start says so instead of hanging."""
    with socket.socket() as taken:
        taken.bind(("127.0.0.1", 0))
        taken.listen()
        port = int(taken.getsockname()[1])
        broker = MqttBrokerStack(IpMedium("server", "127.0.0.1", port))
        with pytest.raises(OSError, match="mosquitto"):
            broker.start()
        assert not broker.is_running


def test_broker_needs_mosquitto_installed(monkeypatch: pytest.MonkeyPatch) -> None:
    """Without the program the broker refuses to start, naming what is missing."""
    monkeypatch.setattr(shutil, "which", lambda _name: None)
    broker = MqttBrokerStack(IpMedium("server", "127.0.0.1", _free_port()))
    with pytest.raises(OSError, match="mosquitto, which is not installed"):
        broker.start()
    broker.stop()


def test_broker_config_and_password_file() -> None:
    """The config listens on the endpoint and optionally requires a password.

    It publishes no $SYS; a password line is mosquitto's PBKDF2-SHA512 hash.
    """
    endpoint = IpMedium("server", "0.0.0.0", 1884)
    anonymous = mosquitto_config(endpoint, None)
    assert "listener 1884 0.0.0.0" in anonymous
    assert "allow_anonymous true" in anonymous
    assert "sys_interval 0" in anonymous
    assert "password_file" not in anonymous
    guarded = mosquitto_config(endpoint, Path("/tmp/pw"))
    assert "allow_anonymous false" in guarded
    assert "password_file /tmp/pw" in guarded
    user, hashed = mosquitto_password_line("op", "secret").split(":", 1)
    _, scheme, iterations, salt, digest = hashed.split("$")
    assert (user, scheme, iterations) == ("op", "7", "101")
    assert len(base64.b64decode(salt)) == 12
    assert base64.b64decode(digest) == hashlib.pbkdf2_hmac(
        "sha512", b"secret", base64.b64decode(salt), 101
    )


def test_session_refuses_an_unknown_mqtt_version() -> None:
    """Only 3.1.1 and 5 are spoken."""
    assert MqttSession("c").version == "3.1.1"
    with pytest.raises(ValueError, match=r"is not 3\.1\.1 or 5"):
        MqttSession("c", version="4")


def _sparkplug(
    port: int,
    memory: ProcessMemory,
    signals: dict[str, str],
    role: str,
    client_id: str,
    device: str = "",
    version: str = "3.1.1",
) -> SparkplugStack:
    """Return a 0.05 s Sparkplug stack for the plant/edge1 namespace on the loopback broker."""
    return SparkplugStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(memory),
        signals,
        identity=SparkplugIdentity(role, "plant", "edge1", device_id=device, host_id="scada"),
        session=MqttSession(client_id, version=version),
        interval=0.05,
    )


class _Sniffer:
    """A raw Sparkplug subscriber recording every message of the plant group."""

    def __init__(self, port: int) -> None:
        """Subscribe to the whole namespace and STATE."""
        self.messages: list[spb.Message] = []
        self._client = spb.Client(client_id="sniffer")
        for topic in ("spBv1.0/plant/#", "spBv1.0/STATE/#"):
            self._client.subscribe(spb.Topic.from_str(topic), spb.QoS.AT_MOST_ONCE, self._record)
        self._client.connect("127.0.0.1", port=port)

    def _record(self, _client: spb.Client, message: spb.Message) -> None:
        """Keep a message."""
        self.messages.append(message)

    def kinds(self) -> list[str]:
        """Return the message types seen, in order."""
        return [str(m.topic.message_type) for m in self.messages]

    def close(self) -> None:
        """Disconnect."""
        self._client.disconnect()


@pytest.mark.parametrize(
    ("edge_version", "host_version"), [("3.1.1", "3.1.1"), ("5", "5"), ("5", "3.1.1")]
)
def test_sparkplug_edge_and_host_exchange_metrics_and_commands(
    broker: int, edge_version: str, host_version: str
) -> None:
    """An edge node's births and data reach a host; the host commands the edge.

    They speak MQTT 3.1.1, 5, or one of each.
    """
    sniffer = _Sniffer(broker)
    plant = ProcessMemory()
    plant.write("level", 1.5)
    plant.write("setpoint", 0.5)
    edge = _sparkplug(
        broker,
        plant,
        {"level": "Tank/Level:float", "setpoint": "Tank/Setpoint:float:output"},
        "edge",
        "edge1",
        version=edge_version,
    )
    scada = ProcessMemory()
    scada.write("setpoint", 0.8)
    host = _sparkplug(
        broker,
        scada,
        {"level": "Tank/Level:float:output", "setpoint": "Tank/Setpoint:float"},
        "host",
        "scada",
        version=host_version,
    )
    edge.start()
    try:
        assert _wait_until(lambda: "NBIRTH" in sniffer.kinds())
        host.start()
        # The host joins after the births: its rebirth request lets it learn the level
        assert _wait_until(lambda: scada.get("level") == pytest.approx(1.5))
        assert _wait_until(lambda: plant.get("setpoint") == pytest.approx(0.8))
        plant.write("level", 2.0)
        assert _wait_until(lambda: scada.get("level") == pytest.approx(2.0))
        birth = next(m for m in sniffer.messages if str(m.topic.message_type) == "NBIRTH")
        names = {metric.name for metric in cast("spb.NBirth", birth.payload).metrics}
        assert {"bdSeq", "Node Control/Rebirth", "Tank/Level", "Tank/Setpoint"} <= names
        assert "STATE" in sniffer.kinds() and "NCMD" in sniffer.kinds()
        assert sniffer.kinds().count("NBIRTH") >= 2  # the rebirth
    finally:
        host.stop()
        edge.stop()
    assert _wait_until(lambda: "NDEATH" in sniffer.kinds())
    sniffer.close()


def test_sparkplug_device_metrics_use_dbirth_and_ddata(broker: int) -> None:
    """A device's metrics travel in DBIRTH/DDATA under its edge node's NBIRTH."""
    sniffer = _Sniffer(broker)
    plant = ProcessMemory()
    plant.write("flow", 4.0)
    edge = _sparkplug(broker, plant, {"flow": "Flow:double"}, "edge", "edge1", device="pump1")
    edge.start()
    try:
        assert _wait_until(lambda: "DBIRTH" in sniffer.kinds())
        plant.write("flow", 5.0)
        assert _wait_until(lambda: "DDATA" in sniffer.kinds())
        node_birth = next(m for m in sniffer.messages if str(m.topic.message_type) == "NBIRTH")
        names = {metric.name for metric in cast("spb.NBirth", node_birth.payload).metrics}
        assert "Flow" not in names
    finally:
        edge.stop()
        sniffer.close()


def test_sparkplug_stack_rejects_a_metric_mapped_twice_or_reserved() -> None:
    """Two points cannot share a metric, and the rebirth metric belongs to the stack."""
    memory = ProcessMemory()
    with pytest.raises(ValueError, match="mapped twice or reserved"):
        _sparkplug(1, memory, {"a": "M", "b": "M:int32"}, "edge", "e")
    with pytest.raises(ValueError, match="mapped twice or reserved"):
        _sparkplug(1, memory, {"a": "Node Control/Rebirth:boolean"}, "edge", "e")


def test_build_stack_passes_the_mqtt_version_to_the_client() -> None:
    """A client binding speaks the configured version, 3.1.1 when none is set."""
    backend = ProcessMemoryBackend(ProcessMemory())
    config = {"host": "broker", "port": "1883", "client_id": "c"}
    default = _build_stack(ProtocolBinding("mqtt", "client", config, {}), backend)
    chosen = _build_stack(
        ProtocolBinding("mqtt", "client", {**config, "version": "5"}, {}), backend
    )
    assert isinstance(default, MqttClientStack) and isinstance(chosen, MqttClientStack)
    assert default._session.version == "3.1.1"
    assert chosen._session.version == "5"
    with pytest.raises(NodeError, match=r"3\.1\.1 or 5"):
        _build_stack(ProtocolBinding("mqtt", "client", {**config, "version": "4"}, {}), backend)


def _stderr_writer(script: str) -> subprocess.Popen[bytes]:
    """Start a Python child that runs script, its stderr piped."""
    return subprocess.Popen(
        [sys.executable, "-c", script], stdout=subprocess.DEVNULL, stderr=subprocess.PIPE
    )


def test_broker_log_keeps_a_bounded_tail_and_sees_the_running_line() -> None:
    """However much the broker writes, the reader keeps a fixed tail of short lines."""
    script = (
        "import sys\n"
        "sys.stderr.write('mosquitto version 2 running\\n')\n"
        "for i in range(5000): sys.stderr.write('client %d connected\\n' % i)\n"
        "sys.stderr.write('x' * 100000 + '\\n')\n"
        "sys.stderr.write('last line\\n')\n"
    )
    process = _stderr_writer(script)
    log = mqtt.BrokerLog(process)
    assert log.wait_running(timeout=5)
    process.wait(timeout=5)
    log.join()
    tail = log.tail()
    assert len(tail) <= mqtt.BROKER_LOG_LINES
    assert all(len(line) <= mqtt.BROKER_LOG_LINE_BYTES for line in tail)
    assert tail[-1] == "last line"


def test_reason_code_reads_an_int_or_a_reason_and_refuses_others() -> None:
    """MQTT 3.1.1 passes an int and MQTT 5 a reason carrying one; anything else is refused."""
    assert mqtt._reason_code(paho.CONNACK_ACCEPTED) == paho.CONNACK_ACCEPTED
    assert mqtt._reason_code(paho.ReasonCodes(paho.CONNACK >> 4, "Success")) == 0
    with pytest.raises(TypeError, match="no numeric code"):
        mqtt._reason_code("0")


def test_broker_log_needs_the_stderr_pipe() -> None:
    """A process whose stderr is not a pipe has nothing to read: refused."""
    process = subprocess.Popen([sys.executable, "-c", "pass"])
    process.wait(timeout=5)
    with pytest.raises(ValueError, match="not a pipe"):
        mqtt.BrokerLog(process)


def test_broker_log_reports_an_exit_before_running() -> None:
    """A broker that exits without its running line is not running, and its words are kept."""
    process = _stderr_writer("import sys; sys.stderr.write('Error: address in use\\n')")
    log = mqtt.BrokerLog(process)
    assert not log.wait_running(timeout=5)
    log.join()
    assert log.tail() == ["Error: address in use"]


class _RecordingClient:
    """Stands for a connected Sparkplug client: keeps its will and what is published."""

    def __init__(self) -> None:
        """Start with nothing sent."""
        self.will: spb.Message | None = None
        self.sent: list[spb.Message] = []

    def set_will(self, message: spb.Message) -> None:
        """Keep the will of the next connection."""
        self.will = message

    def publish(self, message: spb.Message, *, include_dtypes: bool = False) -> None:
        """Encode, as the real client does, and keep a message."""
        message.payload.encode(include_dtypes=include_dtypes)
        self.sent.append(message)


def _bd_seq(message: spb.Message | None) -> object:
    """Return the bdSeq of a birth or death."""
    assert message is not None
    payload = cast("Any", message.payload)
    if isinstance(payload, spb.NDeath):
        return payload.bd_seq_metric.value
    return next(m.value for m in payload.metrics if m.name == "bdSeq")


def test_sparkplug_rebirth_keeps_the_bdseq_of_the_session() -> None:
    """Births repeat the bdSeq of the session's will; only a new connection moves it."""
    stack = _sparkplug(1, ProcessMemory(), {"level": "Level"}, "edge", "e")
    client = _RecordingClient()
    rebirth = spb.Message(
        topic=stack._topic("NCMD"),
        payload=spb.NCmd(
            timestamp=1, metrics=(mqtt._metric(mqtt._REBIRTH, spb.DataType.BOOLEAN, True),)
        ),
        qos=spb.QoS.AT_MOST_ONCE,
        retain=False,
    )
    will: spb.Message | None = stack._death(stack._bd_seq + 1)
    for session in range(3):
        client.sent.clear()
        stack._on_connect(cast("Any", client))
        stack._on_command(cast("Any", client), rebirth)
        assert [_bd_seq(m) for m in client.sent] == [session, session]
        assert _bd_seq(will) == session
        will = client.will
    assert will is not None and will.qos == spb.QoS.AT_LEAST_ONCE


def test_sparkplug_publishes_an_integer_past_its_type_at_the_limit() -> None:
    """An int32 metric out of range saturates, so the other metrics still go out."""
    memory = ProcessMemory()
    memory.write("count", 2**40)
    memory.write("level", 1.5)
    stack = _sparkplug(1, memory, {"count": "Count:int32", "level": "Level"}, "edge", "e")
    client = _RecordingClient()
    stack._publish_births(cast("Any", client))
    values = {m.name: m.value for m in cast("spb.NBirth", client.sent[0].payload).metrics}
    assert values["Count"] == 2**31 - 1 and values["Level"] == 1.5


def test_sparkplug_client_survives_a_malformed_message() -> None:
    """A payload that is not Sparkplug is dropped, and the next one is still handed over."""
    client = mqtt._SparkplugClient(MqttSession("host"), Faults("mqtt"))
    received: list[spb.Message] = []
    topic = spb.Topic.from_str("spBv1.0/plant/NDATA/edge1")
    client.subscribe(topic, spb.QoS.AT_MOST_ONCE, lambda _client, m: received.append(m))
    raw = paho.MQTTMessage(topic=str(topic).encode())
    raw.payload = b"\xff\xff not protobuf"
    client._paho._handle_on_message(raw)
    assert received == []
    raw.payload = spb.NData(timestamp=1, seq=0, metrics=()).encode()
    client._paho._handle_on_message(raw)
    assert len(received) == 1
