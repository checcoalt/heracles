"""MQTT stacks: an embedded broker, and clients exchanging a node's points through one.

The ``broker`` role serves MQTT 3.1.1 and 5 with a mosquitto process the stack
starts and stops, as a gateway or a SCADA server with a built-in broker does;
it maps no points. The ``client`` role connects to a broker (a node's own, a
mosquitto node, or a real one) with paho-mqtt, speaking MQTT 3.1.1 or 5, and
exchanges points in one of three payload formats:

- ``plain``: a topic per point, its value as text (``21.5``, ``true``);
- ``json``: a topic per point, ``{"value": ..., "timestamp": <ms>}``;
- ``sparkplug``: Sparkplug B over pysparkplug's payloads, as an ``edge`` node
  (births, data, deaths and commands for its metrics) or a ``host``
  application (reading an edge node's metrics, commanding its writable ones),
  sent over paho directly (pysparkplug's own client opens no MQTT 5 session).

An address is a topic (plain, json) or a metric name (sparkplug), optionally
suffixed with a type (``boolean``, ``int32``, ``int64``, ``float``,
``double``; default ``double``) and a direction (``input``, the default:
this node publishes the point; ``output``: this node receives it).
"""

from __future__ import annotations

import base64
import hashlib
import json
import logging
import math
import secrets
import shutil
import subprocess
import tempfile
import threading
import time
from collections import deque
from collections.abc import Callable, Mapping
from dataclasses import dataclass
from pathlib import Path
from typing import Any, cast

import paho.mqtt.client as paho
import pysparkplug as spb

from runner.process_memory import SignalValue
from runner.protocols.backend import IoBackend, PointRef, SignalDType, coerce
from runner.protocols.base import (
    DEFAULT_INTERVAL,
    PeriodicThread,
    ProtocolStack,
    parse_qualifiers,
)

_logger = logging.getLogger(__name__)

#: The payload formats a client speaks.
FORMATS = ("plain", "json", "sparkplug")
#: A Sparkplug client's part: an edge node or a host application.
SPARKPLUG_ROLES = ("edge", "host")

#: The types an address may declare, each with its backend type and Sparkplug datatype.
_TYPES: dict[str, tuple[SignalDType, spb.DataType]] = {
    "boolean": ("bool", spb.DataType.BOOLEAN),
    "int32": ("int", spb.DataType.INT32),
    "int64": ("int", spb.DataType.INT64),
    "float": ("real", spb.DataType.FLOAT),
    "double": ("real", spb.DataType.DOUBLE),
}
#: The type of an address that names none.
_DEFAULT_TYPE = "double"

#: The Sparkplug metric a host writes true to ask an edge node to publish its
#: births again; every edge node announces it in its NBIRTH.
_REBIRTH = "Node Control/Rebirth"
#: How long a client's connect may block before the cycle gives up.
_CONNECT_TIMEOUT = 5.0

#: The MQTT versions a client speaks, by name; the first is the default.
PROTOCOL_VERSIONS = ("3.1.1", "5")
#: paho's protocol constant of each version.
_PAHO_PROTOCOL = {"3.1.1": paho.MQTTv311, "5": paho.MQTTv5}

#: The broker program the ``broker`` role runs, looked up on PATH.
_MOSQUITTO = "mosquitto"
#: How long the broker may take to listen, and to exit once asked to.
_BROKER_START_TIMEOUT = 5.0
_BROKER_STOP_TIMEOUT = 5.0
#: The broker's log kept in memory: its last lines, each cut at a fixed length.
BROKER_LOG_LINES = 64
BROKER_LOG_LINE_BYTES = 1024
#: The words mosquitto logs once its listeners are open.
_BROKER_RUNNING = " running"
#: mosquitto's PBKDF2-SHA512 password hash ($7$): its iterations and salt length.
_PASSWORD_ITERATIONS = 101
_PASSWORD_SALT_BYTES = 12


@dataclass(frozen=True)
class MqttEndpoint:
    """Where a broker listens, or where a client dials."""

    role: str
    host: str
    port: int


@dataclass(frozen=True)
class _Point:
    """A signal's parsed address: its topic or metric name, type and direction."""

    name: str
    type_name: str
    direction: str

    @property
    def dtype(self) -> SignalDType:
        """The backend type of the point."""
        return _TYPES[self.type_name][0]

    @property
    def datatype(self) -> spb.DataType:
        """The point's Sparkplug datatype."""
        return _TYPES[self.type_name][1]


def _parse_point(address: str) -> _Point:
    """Parse ``"topic-or-metric[:type][:direction]"``; the head may itself hold colons.

    Raises:
        ValueError: if the head is empty, holds an MQTT wildcard, starts with
            ``$`` (reserved for the broker), or a qualifier repeats.
    """
    head, type_name, direction = parse_qualifiers(address, tuple(_TYPES), _DEFAULT_TYPE)
    if not head or "+" in head or "#" in head or head.startswith("$"):
        raise ValueError(
            f"mqtt address {address!r} needs a topic or metric with no wildcard and no leading $"
        )
    return _Point(head, type_name, direction)


def encode_value(value: SignalValue, fmt: str) -> bytes:
    """Encode a backend value as a plain or JSON payload."""
    if fmt == "json":
        return json.dumps({"value": value, "timestamp": int(time.time() * 1000)}).encode()
    if isinstance(value, bool):
        return b"true" if value else b"false"
    return str(value).encode()


def decode_value(payload: bytes, fmt: str, dtype: SignalDType) -> SignalValue:
    """Decode a plain or JSON payload into a value of dtype.

    A JSON payload is an object with a ``value`` or a bare JSON value; a plain
    one is a number or, for a boolean, true/false/on/off/1/0.

    Raises:
        ValueError: if the payload holds no value of dtype.
    """
    text = payload.decode("utf-8", errors="replace").strip()
    if fmt == "json":
        try:
            parsed = json.loads(text)
        except json.JSONDecodeError as error:
            raise ValueError(f"payload {text!r} is not JSON") from error
        raw = parsed.get("value") if isinstance(parsed, dict) else parsed
        if not isinstance(raw, (bool, int, float)):
            raise ValueError(f"payload {text!r} carries no number or boolean")
        return coerce(raw, dtype)
    if dtype == "bool":
        lowered = text.lower()
        if lowered in ("true", "on", "1"):
            return True
        if lowered in ("false", "off", "0"):
            return False
        raise ValueError(f"payload {text!r} is not a boolean")
    try:
        return coerce(float(text), dtype)
    except ValueError as error:
        raise ValueError(f"payload {text!r} is not a number") from error


class _Faults:
    """Logs each point's fault, or its recovery, once per change of state."""

    def __init__(self) -> None:
        """Start with no point faulty."""
        self._faults: dict[str, str] = {}
        self._lock = threading.Lock()

    def report(self, point: str, fault: str | None) -> None:
        """Record point's current fault, or None when it is healthy."""
        with self._lock:
            if self._faults.get(point) == fault:
                return
            if fault is None:
                del self._faults[point]
            else:
                self._faults[point] = fault
        if fault is None:
            _logger.info("mqtt point recovered", extra={"point": point})
        else:
            _logger.warning("mqtt point failed", extra={"point": point, "error": fault})


def mosquitto_password_line(user: str, password: str) -> str:
    """Return ``user``'s line of a mosquitto password file, its password hashed as ``$7$``."""
    salt = secrets.token_bytes(_PASSWORD_SALT_BYTES)
    digest = hashlib.pbkdf2_hmac("sha512", password.encode(), salt, _PASSWORD_ITERATIONS)
    encoded_salt = base64.b64encode(salt).decode()
    encoded_digest = base64.b64encode(digest).decode()
    return f"{user}:$7${_PASSWORD_ITERATIONS}${encoded_salt}${encoded_digest}"


def mosquitto_config(endpoint: MqttEndpoint, password_file: Path | None) -> str:
    """Return a mosquitto.conf serving MQTT 3.1.1 and 5 on ``endpoint``.

    With a password file, anonymous clients are refused. No ``$SYS`` topics,
    whose version string would name the broker, and nothing persisted.
    """
    lines = [
        f"listener {endpoint.port} {endpoint.host}",
        f"allow_anonymous {'false' if password_file else 'true'}",
        "persistence false",
        "sys_interval 0",
        "log_dest stderr",
    ]
    if password_file:
        lines.append(f"password_file {password_file}")
    return "\n".join(lines) + "\n"


class BrokerLog:
    """Reads a broker's stderr on a thread, keeping a bounded tail of it.

    Each line goes to the DEBUG log; only the last `BROKER_LOG_LINES`, each
    cut at `BROKER_LOG_LINE_BYTES`, stay in memory, however long the broker
    runs or whatever its clients make it write.
    """

    def __init__(self, process: subprocess.Popen[bytes]) -> None:
        """Start reading process's stderr, which must be a pipe.

        Raises:
            ValueError: if process's stderr is not a pipe.
        """
        if process.stderr is None:
            raise ValueError("the broker's stderr is not a pipe")
        self._stream = process.stderr
        self._lines: deque[str] = deque(maxlen=BROKER_LOG_LINES)
        self._lock = threading.Lock()
        self._running = threading.Event()
        self._ended = threading.Event()
        self._thread = threading.Thread(target=self._read, daemon=True)
        self._thread.start()

    def _read(self) -> None:
        """Keep each line until the stream ends; a longer line is cut into pieces."""
        try:
            while chunk := self._stream.readline(BROKER_LOG_LINE_BYTES):
                line = chunk.decode(errors="replace").rstrip("\r\n")
                with self._lock:
                    self._lines.append(line)
                _logger.debug("mosquitto", extra={"line": line})
                if _BROKER_RUNNING in line:
                    self._running.set()
        finally:
            self._ended.set()

    def wait_running(self, timeout: float) -> bool:
        """Wait until the broker reports running; False if its stderr ends or time runs out."""
        deadline = time.monotonic() + timeout
        while not self._running.is_set():
            remaining = deadline - time.monotonic()
            if self._ended.is_set() or remaining <= 0:
                return self._running.is_set()
            self._running.wait(min(remaining, 0.05))
        return True

    def tail(self) -> list[str]:
        """The last lines the broker wrote."""
        with self._lock:
            return list(self._lines)

    def join(self) -> None:
        """Wait for the reader to end, after the broker has exited."""
        self._thread.join(timeout=_BROKER_STOP_TIMEOUT)


class MqttBrokerStack(ProtocolStack):
    """An embedded MQTT broker on the node's endpoint: a mosquitto process.

    It serves MQTT 3.1.1 and 5 clients alike. With ``users`` it refuses
    anonymous sessions and checks each password; without, it accepts anyone,
    as many plant brokers do.
    """

    def __init__(self, endpoint: MqttEndpoint, *, users: Mapping[str, str] | None = None) -> None:
        """Bind the broker to its endpoint and accepted users (None or empty: anonymous)."""
        self._endpoint = endpoint
        self._users = dict(users or {})
        self._process: subprocess.Popen[bytes] | None = None
        self._workdir: tempfile.TemporaryDirectory[str] | None = None

    def start(self) -> None:
        """Start the broker and wait until it listens; a second call while running is a no-op.

        Raises:
            OSError: if mosquitto is not installed, exits early, or does not
                listen within its start timeout.
        """
        if self._process is not None:
            return
        program = shutil.which(_MOSQUITTO)
        if program is None:
            raise OSError(f"the MQTT broker needs {_MOSQUITTO}, which is not installed")
        workdir = tempfile.TemporaryDirectory(prefix="mqtt-broker-")
        root = Path(workdir.name)
        password_file = None
        if self._users:
            password_file = root / "passwords"
            lines = (mosquitto_password_line(u, p) for u, p in self._users.items())
            password_file.write_text("\n".join(lines) + "\n")
        config = root / "mosquitto.conf"
        config.write_text(mosquitto_config(self._endpoint, password_file))
        process = subprocess.Popen(  # noqa: S603 -- list argv: which's absolute path, our config
            [program, "-c", str(config)], stdout=subprocess.DEVNULL, stderr=subprocess.PIPE
        )
        try:
            self._wait_listening(process, BrokerLog(process))
        except OSError:
            _terminate(process)
            workdir.cleanup()
            raise
        self._process = process
        self._workdir = workdir

    @staticmethod
    def _wait_listening(process: subprocess.Popen[bytes], log: BrokerLog) -> None:
        """Return once the broker reports running, which it does after opening its listener.

        Its own report, not a probe of the port: another program listening there would
        answer a probe while mosquitto exits on the taken address.

        Raises:
            OSError: if it exits first, or does not report running in time; its last log
                lines are in the message.
        """
        if log.wait_running(_BROKER_START_TIMEOUT):
            return
        words = " | ".join(log.tail()).strip()
        if process.poll() is not None:
            raise OSError(f"mosquitto exited at start: {words}")
        raise OSError(f"mosquitto did not start in time: {words}")

    def stop(self) -> None:
        """Stop the broker and drop its files; safe when not running."""
        if self._process is not None:
            _terminate(self._process)
            self._process = None
        if self._workdir is not None:
            self._workdir.cleanup()
            self._workdir = None

    @property
    def is_running(self) -> bool:
        """Whether the broker is listening."""
        return self._process is not None and self._process.poll() is None


def _terminate(process: subprocess.Popen[bytes]) -> None:
    """Ask ``process`` to exit, killing it if it does not in time."""
    process.terminate()
    try:
        process.wait(timeout=_BROKER_STOP_TIMEOUT)
    except subprocess.TimeoutExpired:
        process.kill()
        process.wait()


@dataclass(frozen=True)
class MqttSession:
    """A client's session settings: identity, credentials, quality of service, retention.

    ``version`` is the MQTT version the client speaks, one of :data:`PROTOCOL_VERSIONS`.
    """

    client_id: str
    username: str = ""
    password: str = ""
    qos: int = 0
    retain: bool = True
    keepalive: int = 60
    version: str = PROTOCOL_VERSIONS[0]

    def __post_init__(self) -> None:
        """Refuse an MQTT version no client speaks.

        Raises:
            ValueError: if ``version`` is not one of :data:`PROTOCOL_VERSIONS`.
        """
        if self.version not in PROTOCOL_VERSIONS:
            raise ValueError(f"MQTT version {self.version!r} is not 3.1.1 or 5")


def _reason_code(rc: object) -> int:
    """The numeric code of a CONNACK or DISCONNECT result: an MQTT 3.1.1 int or an MQTT 5 reason.

    Raises:
        TypeError: if rc is neither an int nor carries an int ``value``.
    """
    code = getattr(rc, "value", rc)
    if not isinstance(code, int):
        raise TypeError(f"MQTT result {rc!r} has no numeric code")
    return code


class MqttClientStack(ProtocolStack):
    """An MQTT client exchanging points as plain or JSON payloads, a topic per point.

    ``input`` points are published when their value changes (and all of them
    again after a reconnect), retained by default so a late subscriber gets
    the last value; ``output`` points are subscribed and written to the backend.
    """

    def __init__(
        self,
        endpoint: MqttEndpoint,
        backend: IoBackend,
        signals: Mapping[str, str],
        *,
        session: MqttSession,
        fmt: str = FORMATS[0],
        interval: float = DEFAULT_INTERVAL,
        refresh_interval: float = 0.0,
    ) -> None:
        """Wire the client to its broker, backend, points, session and payload format.

        Raises:
            ValueError: if an address is malformed, a topic is mapped twice, or
                the format is not plain or json.
        """
        if fmt not in FORMATS[:2]:
            raise ValueError(f"format {fmt!r} is not plain or json")
        self._endpoint = endpoint
        self._backend = backend
        self._points = {name: _parse_point(addr) for name, addr in signals.items()}
        self._by_topic: dict[str, str] = {}
        for name, point in self._points.items():
            if point.direction == "output":
                if point.name in self._by_topic:
                    raise ValueError(f"topic {point.name!r} is mapped twice")
                self._by_topic[point.name] = name
        self._session = session
        self._fmt = fmt
        self._interval = interval
        self._published: dict[str, SignalValue] = {}
        if not math.isfinite(refresh_interval) or refresh_interval < 0:
            raise ValueError("refresh_interval must be finite and non-negative")
        self._refresh_interval = refresh_interval
        self._published_at: dict[str, float] = {}
        self._faults = _Faults()
        self._client: paho.Client | None = None
        self._loop_started = False
        self._connected = threading.Event()
        self._worker: PeriodicThread | None = None

    def start(self) -> None:
        """Start the client's network loop and publish worker; idempotent."""
        if self._worker is not None:
            return
        client = _paho_client(self._session)
        client.on_connect = self._on_connect
        client.on_disconnect = self._on_disconnect
        client.on_message = self._on_message
        self._client = client
        self._worker = PeriodicThread(self._interval, self._sync)
        self._worker.start()

    def _sync(self) -> bool:
        """Wait for the session, then publish the inputs whose value changed.

        Before the network loop starts, retry failed initial TCP connections.
        Afterwards Paho alone owns reconnects, including a pending CONNACK.
        Returns False while disconnected, so the worker checks again soon.
        """
        client = self._client
        if client is None:
            return True
        if not self._connected.is_set() and (self._loop_started or not self._connect(client)):
            return False
        for name, point in self._points.items():
            if point.direction != "input":
                continue
            sample = self._backend.sample(PointRef(name, point.dtype))
            value = sample.value
            now = time.monotonic()
            refresh = (
                self._refresh_interval > 0
                and now - self._published_at.get(name, -math.inf) >= self._refresh_interval
            )
            if name in self._published and self._published[name] == value and not refresh:
                continue
            payload = encode_value(value, self._fmt)
            if self._fmt == "json":
                payload = json.dumps(
                    {
                        "value": value,
                        "timestamp": int(time.time() * 1000),
                        "sample_timestamp": sample.timestamp_ms,
                        "sequence": sample.sequence,
                        "valid": sample.valid,
                    }
                ).encode()
            info = client.publish(
                point.name,
                payload,
                qos=self._session.qos,
                retain=self._session.retain,
            )
            if info.rc == paho.MQTT_ERR_SUCCESS:
                self._published[name] = value
                self._published_at[name] = now
        return True

    def _connect(self, client: paho.Client) -> bool:
        """Open the connection the first time; paho reconnects on its own afterwards."""
        try:
            client.connect(
                self._endpoint.host,
                self._endpoint.port,
                self._session.keepalive,
                **_clean_start(self._session),
            )
        except OSError as error:
            _logger.debug(
                "mqtt connect failed", extra={"broker": self._endpoint.host, "error": str(error)}
            )
            return False
        client.loop_start()
        self._loop_started = True
        return self._connected.wait(timeout=_CONNECT_TIMEOUT)

    def _on_connect(
        self,
        client: paho.Client,
        _userdata: object,
        _flags: object,
        rc: object,
        _properties: object = None,
    ) -> None:
        """Subscribe the output topics and republish every input on each (re)connection.

        ``rc`` is an int under MQTT 3.1.1 and a reason code, with ``properties``, under MQTT 5.
        """
        if _reason_code(rc) != paho.CONNACK_ACCEPTED:
            _logger.warning("mqtt connection refused", extra={"reason": str(rc)})
            return
        self._published.clear()
        self._published_at.clear()
        for topic in self._by_topic:
            client.subscribe(topic, qos=self._session.qos)
        self._connected.set()

    def _on_disconnect(
        self, _client: paho.Client, _userdata: object, rc: object, _properties: object = None
    ) -> None:
        """Note the lost connection; paho's loop reconnects (``properties`` under MQTT 5)."""
        self._connected.clear()
        if _reason_code(rc) != paho.MQTT_ERR_SUCCESS:
            _logger.debug("mqtt connection lost", extra={"rc": str(rc)})

    def _on_message(
        self, _client: paho.Client, _userdata: object, message: paho.MQTTMessage
    ) -> None:
        """Write a subscribed topic's value to its output point; a bad payload fails it alone."""
        name = self._by_topic.get(message.topic)
        if name is None:
            return
        point = self._points[name]
        try:
            value = decode_value(message.payload, self._fmt, point.dtype)
        except ValueError as error:
            self._faults.report(name, str(error))
            return
        timestamp_ms = None
        valid = True
        if self._fmt == "json":
            metadata = json.loads(message.payload)
            if isinstance(metadata, dict):
                timestamp = metadata.get("sample_timestamp", metadata.get("timestamp"))
                valid = metadata.get("valid", True) is True
                if isinstance(timestamp, (int, float)) and math.isfinite(timestamp):
                    timestamp_ms = int(timestamp)
                else:
                    valid = False
        self._backend.write_sample(
            PointRef(name, point.dtype), value, timestamp_ms=timestamp_ms, valid=valid
        )
        self._faults.report(name, None)

    def stop(self) -> None:
        """Stop the worker and disconnect; safe when not running."""
        if self._worker is not None:
            self._worker.stop()
            self._worker = None
        if self._client is not None:
            self._client.disconnect()
            self._client.loop_stop()
            self._client = None
        self._loop_started = False
        self._connected.clear()
        self._published.clear()
        self._published_at.clear()

    @property
    def is_running(self) -> bool:
        """Whether the client is running."""
        return self._worker is not None


@dataclass(frozen=True)
class SparkplugIdentity:
    """Where a Sparkplug client sits in the namespace.

    An edge node publishes as ``group_id``/``edge_node_id`` (and
    ``device_id``, for a device's metrics); a host application reads and
    commands that edge node, and announces itself as ``host_id``.
    """

    role: str
    group_id: str
    edge_node_id: str
    device_id: str = ""
    host_id: str = ""

    def __post_init__(self) -> None:
        """Check the role and that the namespace elements are set.

        Raises:
            ValueError: naming the first problem.
        """
        if self.role not in SPARKPLUG_ROLES:
            raise ValueError(f"sparkplug_role {self.role!r} is not one of {SPARKPLUG_ROLES}")
        for label, value in (("group_id", self.group_id), ("edge_node_id", self.edge_node_id)):
            if not value or any(c in value for c in "/+#"):
                raise ValueError(f"sparkplug {label} {value!r} must be set, with no / + or #")


def _paho_client(session: MqttSession) -> paho.Client:
    """A paho client for ``session``: its id, version and credentials.

    MQTT 5 replaces the clean session with a clean start, given at connect
    (see :func:`_clean_start`).
    """
    if session.version == "5":
        client = paho.Client(client_id=session.client_id, protocol=paho.MQTTv5)
    else:
        client = paho.Client(client_id=session.client_id, clean_session=True)
    if session.username:
        client.username_pw_set(session.username, session.password or None)
    return client


def _clean_start(session: MqttSession) -> dict[str, bool]:
    """The connect arguments opening a fresh session: a clean start under MQTT 5, none else."""
    return {"clean_start": True} if session.version == "5" else {}


class _SparkplugClient:
    """Sparkplug B messages over a paho client speaking MQTT 3.1.1 or 5.

    It does what the stack needs of pysparkplug's ``Client``, which opens no
    MQTT 5 session (it always asks paho for a clean session and takes the
    3.1.1 connect callback): wills, subscriptions renewed on each
    (re)connection, publishes, and data decoded against the birth that
    announced its metrics. pysparkplug still builds and reads every message.
    """

    def __init__(self, session: MqttSession) -> None:
        """Build the paho client for ``session``; nothing is sent until :meth:`connect`."""
        self._session = session
        self._paho = _paho_client(session)
        self._subscriptions: dict[str, spb.QoS] = {}
        self._births: dict[tuple[str | None, str | None, str | None], spb.NBirth | spb.DBirth] = {}

    def set_will(self, message: spb.Message) -> None:
        """Register ``message`` as the will the broker publishes if the session drops."""
        self._paho.will_set(
            str(message.topic), message.payload.encode(), int(message.qos), message.retain
        )

    def subscribe(
        self,
        topic: spb.Topic,
        qos: spb.QoS,
        callback: Callable[[_SparkplugClient, spb.Message], None],
    ) -> None:
        """Hand every message on ``topic`` to ``callback``, decoded; renewed on each connection."""

        def on_message(_client: paho.Client, _userdata: object, raw: paho.MQTTMessage) -> None:
            """Decode ``raw`` against its edge node's or device's birth, which it may be."""
            parsed = spb.Topic.from_str(raw.topic)
            key = (parsed.group_id, parsed.edge_node_id, parsed.device_id)
            message = spb.Message.from_mqtt_message(raw, birth=self._births.get(key))
            if isinstance(message.payload, (spb.NBirth, spb.DBirth)):
                self._births[key] = message.payload
            callback(self, message)

        self._paho.message_callback_add(str(topic), on_message)
        self._subscriptions[str(topic)] = qos
        self._paho.subscribe(str(topic), int(qos))

    def connect(
        self,
        host: str,
        *,
        port: int,
        keepalive: int,
        callback: Callable[[_SparkplugClient], None],
    ) -> None:
        """Connect and run paho's loop; ``callback`` runs on each accepted (re)connection.

        Raises:
            OSError: if the broker cannot be reached.
        """

        def on_connect(
            _client: paho.Client,
            _userdata: object,
            _flags: object,
            rc: object,
            _properties: object = None,
        ) -> None:
            """Renew the subscriptions and hand over; a refused session is only logged."""
            if _reason_code(rc) != paho.CONNACK_ACCEPTED:
                _logger.warning("sparkplug connection refused", extra={"reason": str(rc)})
                return
            self._births.clear()
            for topic, qos in self._subscriptions.items():
                self._paho.subscribe(topic, int(qos))
            callback(self)

        self._paho.on_connect = on_connect
        self._paho.connect(host, port, keepalive, **_clean_start(self._session))
        self._paho.loop_start()

    def publish(self, message: spb.Message, *, include_dtypes: bool = False) -> None:
        """Publish ``message``, its metrics' datatypes included when ``include_dtypes`` (births).

        Raises:
            pysparkplug.MQTTError: if paho cannot queue it (no connection, among others).
        """
        info = self._paho.publish(
            str(message.topic),
            message.payload.encode(include_dtypes=include_dtypes),
            int(message.qos),
            message.retain,
        )
        if info.rc != paho.MQTT_ERR_SUCCESS:
            raise spb.MQTTError(paho.error_string(info.rc))

    def disconnect(self) -> None:
        """Leave cleanly, so the broker publishes no will, and stop paho's loop."""
        self._paho.disconnect()
        self._paho.loop_stop()


class SparkplugStack(ProtocolStack):
    """A Sparkplug B edge node or host application over MQTT 3.1.1 or 5.

    An edge node announces every point in its NBIRTH (or a device's DBIRTH),
    with the ``Node Control/Rebirth`` metric, publishes changed ``input``
    points as NDATA (DDATA), takes ``output`` points from NCMD (DCMD), and
    leaves an NDEATH with its bdSeq as its will; a rebirth request publishes
    the births again. A host application announces itself online in a
    retained STATE message (offline as its will), writes the edge node's
    metrics into its ``output`` points from births and data, and sends its
    changed ``input`` points to the edge node as NCMD (DCMD); on connecting it
    asks the edge node for a rebirth, so it learns every metric at once.
    """

    def __init__(
        self,
        endpoint: MqttEndpoint,
        backend: IoBackend,
        signals: Mapping[str, str],
        *,
        identity: SparkplugIdentity,
        session: MqttSession,
        interval: float = DEFAULT_INTERVAL,
    ) -> None:
        """Wire the stack to its broker, backend, metrics, namespace and session.

        Raises:
            ValueError: if an address is malformed or a metric is mapped twice.
        """
        self._endpoint = endpoint
        self._backend = backend
        self._points = {name: _parse_point(addr) for name, addr in signals.items()}
        self._by_metric: dict[str, str] = {}
        for name, point in self._points.items():
            if point.name in self._by_metric or point.name == _REBIRTH:
                raise ValueError(f"metric {point.name!r} is mapped twice or reserved")
            self._by_metric[point.name] = name
        self._identity = identity
        self._session = session
        self._interval = interval
        self._sent: dict[str, SignalValue] = {}
        self._faults = _Faults()
        self._client: _SparkplugClient | None = None
        self._connected = threading.Event()
        self._bd_seq = 0
        self._seq = 0
        self._lock = threading.Lock()
        self._worker: PeriodicThread | None = None

    def start(self) -> None:
        """Start the publish worker; it connects on its first cycle. Idempotent."""
        if self._worker is not None:
            return
        self._worker = PeriodicThread(self._interval, self._sync)
        self._worker.start()

    # -- namespace ---------------------------------------------------------

    def _topic(self, kind: str, device: bool = True) -> spb.Topic:
        """Return the edge node's (or its device's) topic of message type kind."""
        device_id = self._identity.device_id if device and self._identity.device_id else None
        return spb.Topic(
            message_type=spb.MessageType(kind),
            group_id=self._identity.group_id,
            edge_node_id=self._identity.edge_node_id,
            device_id=device_id,
        )

    def _kind(self, node: str, device: str) -> str:
        """Pick the node-level or device-level message type."""
        return device if self._identity.device_id else node

    def _metric(self, name: str, value: SignalValue | None = None) -> spb.Metric:
        """Return point name's metric now, with value or the backend's."""
        point = self._points[name]
        if value is None:
            value = self._backend.read_point(PointRef(name, point.dtype))
        return spb.Metric(
            timestamp=spb.get_current_timestamp(),
            name=point.name,
            datatype=point.datatype,
            value=value,
        )

    def _next_seq(self) -> int:
        """Return the next message sequence number, 0 to 255."""
        with self._lock:
            seq = self._seq
            self._seq = (self._seq + 1) % 256
            return seq

    # -- connection --------------------------------------------------------

    def _sync(self) -> bool:
        """Connect when not yet connected, then publish what changed.

        Returns False while the broker cannot be reached, so the worker retries soon.
        """
        if self._client is None and not self._connect():
            return False
        if not self._connected.is_set():
            return True
        try:
            if self._identity.role == "edge":
                self._publish_data()
            else:
                self._send_commands()
        except spb.MQTTError as error:
            # A publish raced a lost connection; paho reconnects and rebirths
            _logger.debug("sparkplug publish failed", extra={"error": str(error)})
        return True

    def _connect(self) -> bool:
        """Build the client, set its will, subscribe and connect; False if the broker is down."""
        client = _SparkplugClient(self._session)
        if self._identity.role == "edge":
            client.set_will(self._death())
            client.subscribe(
                self._topic(self._kind("NCMD", "DCMD")), spb.QoS.AT_LEAST_ONCE, self._on_command
            )
            if self._identity.device_id:
                client.subscribe(
                    self._topic("NCMD", device=False), spb.QoS.AT_LEAST_ONCE, self._on_command
                )
        else:
            client.set_will(self._state(online=False))
            for kind in ("NBIRTH", "NDATA", "DBIRTH", "DDATA"):
                topic = spb.Topic(
                    message_type=spb.MessageType(kind),
                    group_id=self._identity.group_id,
                    edge_node_id=self._identity.edge_node_id,
                    device_id=(self._identity.device_id or None) if kind[0] == "D" else None,
                )
                client.subscribe(topic, spb.QoS.AT_MOST_ONCE, self._on_data)
        try:
            client.connect(
                self._endpoint.host,
                port=self._endpoint.port,
                keepalive=self._session.keepalive,
                callback=self._on_connect,
            )
        except (OSError, spb.MQTTError) as error:
            _logger.debug("sparkplug connect failed", extra={"error": str(error)})
            return False
        self._client = client
        return self._connected.wait(timeout=_CONNECT_TIMEOUT)

    def _on_connect(self, client: _SparkplugClient) -> None:
        """Announce the session on each (re)connection: births for an edge, STATE for a host."""
        self._sent.clear()
        if self._identity.role == "edge":
            self._publish_births(client)
            # The next connection's will carries the next bdSeq, as its births will
            with self._lock:
                self._bd_seq = (self._bd_seq + 1) % 256
            client.set_will(self._death())
        else:
            client.publish(self._state(online=True))
            # A host that joins after the edge node's births asks for them again
            client.publish(
                spb.Message(
                    topic=self._topic("NCMD", device=False),
                    payload=spb.NCmd(
                        timestamp=spb.get_current_timestamp(),
                        metrics=(
                            spb.Metric(
                                timestamp=spb.get_current_timestamp(),
                                name=_REBIRTH,
                                datatype=spb.DataType.BOOLEAN,
                                value=True,
                            ),
                        ),
                    ),
                    qos=spb.QoS.AT_MOST_ONCE,
                    retain=False,
                ),
                include_dtypes=True,
            )
        self._connected.set()

    # -- edge node ---------------------------------------------------------

    def _death(self) -> spb.Message:
        """Return the NDEATH will carrying the current bdSeq."""
        return spb.Message(
            topic=self._topic("NDEATH", device=False),
            payload=spb.NDeath(
                timestamp=spb.get_current_timestamp(), bd_seq_metric=self._bd_seq_metric()
            ),
            qos=spb.QoS.AT_MOST_ONCE,
            retain=False,
        )

    def _bd_seq_metric(self) -> spb.Metric:
        """Return the bdSeq metric pairing a birth with its death."""
        return spb.Metric(
            timestamp=spb.get_current_timestamp(),
            name="bdSeq",
            datatype=spb.DataType.INT64,
            value=self._bd_seq,
        )

    def _publish_births(self, client: _SparkplugClient) -> None:
        """Publish the NBIRTH (and DBIRTH) announcing every metric, from seq 0."""
        with self._lock:
            self._seq = 0
        node_metrics = [
            self._bd_seq_metric(),
            spb.Metric(
                timestamp=spb.get_current_timestamp(),
                name=_REBIRTH,
                datatype=spb.DataType.BOOLEAN,
                value=False,
            ),
        ]
        metrics = [self._metric(name) for name in self._points]
        if not self._identity.device_id:
            node_metrics.extend(metrics)
        client.publish(
            spb.Message(
                topic=self._topic("NBIRTH", device=False),
                payload=spb.NBirth(
                    timestamp=spb.get_current_timestamp(),
                    seq=self._next_seq(),
                    metrics=tuple(node_metrics),
                ),
                qos=spb.QoS.AT_MOST_ONCE,
                retain=False,
            ),
            include_dtypes=True,
        )
        if self._identity.device_id:
            client.publish(
                spb.Message(
                    topic=self._topic("DBIRTH"),
                    payload=spb.DBirth(
                        timestamp=spb.get_current_timestamp(),
                        seq=self._next_seq(),
                        metrics=tuple(metrics),
                    ),
                    qos=spb.QoS.AT_MOST_ONCE,
                    retain=False,
                ),
                include_dtypes=True,
            )
        for name in self._points:
            self._sent[name] = self._backend.read_point(PointRef(name, self._points[name].dtype))

    def _publish_data(self) -> None:
        """Publish the points whose value changed since the last birth or data, in one message."""
        client = self._client
        if client is None:
            return
        changed: list[spb.Metric] = []
        for name, point in self._points.items():
            value = self._backend.read_point(PointRef(name, point.dtype))
            if self._sent.get(name) != value:
                changed.append(self._metric(name, value))
                self._sent[name] = value
        if not changed:
            return
        kind = self._kind("NDATA", "DDATA")
        payload_cls = spb.DData if self._identity.device_id else spb.NData
        client.publish(
            spb.Message(
                topic=self._topic(kind),
                payload=payload_cls(
                    timestamp=spb.get_current_timestamp(),
                    seq=self._next_seq(),
                    metrics=tuple(changed),
                ),
                qos=spb.QoS.AT_MOST_ONCE,
                retain=False,
            ),
            include_dtypes=True,
        )

    def _on_command(self, client: _SparkplugClient, message: spb.Message) -> None:
        """Apply an NCMD/DCMD: a rebirth request, or writes to ``output`` points."""
        for metric in cast("Any", message.payload).metrics:
            if metric.name == _REBIRTH:
                if metric.value:
                    self._publish_births(client)
                continue
            name = self._by_metric.get(metric.name or "")
            if name is None or self._points[name].direction != "output":
                self._faults.report(f"cmd:{metric.name}", "command for an unknown or input metric")
                continue
            self._write(name, metric.value)

    # -- host application ----------------------------------------------------

    def _state(self, *, online: bool) -> spb.Message:
        """Return the host's retained STATE message, online or (as its will) offline."""
        host_id = self._identity.host_id or self._session.client_id
        return spb.Message(
            topic=spb.Topic(message_type=spb.MessageType.STATE, sparkplug_host_id=host_id),
            payload=spb.State(timestamp=spb.get_current_timestamp(), online=online),
            qos=spb.QoS.AT_LEAST_ONCE,
            retain=True,
        )

    def _on_data(self, _client: _SparkplugClient, message: spb.Message) -> None:
        """Write an edge node's announced or changed metrics into the ``output`` points."""
        for metric in cast("Any", message.payload).metrics:
            name = self._by_metric.get(metric.name or "")
            if name is not None and self._points[name].direction == "output":
                self._write(name, metric.value)

    def _send_commands(self) -> None:
        """Send the edge node the ``input`` points whose value changed, in one NCMD/DCMD."""
        client = self._client
        if client is None:
            return
        changed: list[spb.Metric] = []
        for name, point in self._points.items():
            if point.direction != "input":
                continue
            value = self._backend.read_point(PointRef(name, point.dtype))
            if self._sent.get(name) != value:
                changed.append(self._metric(name, value))
                self._sent[name] = value
        if not changed:
            return
        payload_cls = spb.DCmd if self._identity.device_id else spb.NCmd
        client.publish(
            spb.Message(
                topic=self._topic(self._kind("NCMD", "DCMD")),
                payload=payload_cls(timestamp=spb.get_current_timestamp(), metrics=tuple(changed)),
                qos=spb.QoS.AT_MOST_ONCE,
                retain=False,
            ),
            include_dtypes=True,
        )

    def _write(self, name: str, value: object) -> None:
        """Write a received metric value to its point; a null or odd value fails it alone."""
        point = self._points[name]
        if value is None:
            self._faults.report(name, "null metric")
            return
        try:
            self._backend.write_point(PointRef(name, point.dtype), cast("SignalValue", value))
        except (TypeError, ValueError) as error:
            self._faults.report(name, repr(error))
            return
        self._faults.report(name, None)

    def stop(self) -> None:
        """Stop the worker and leave cleanly (NDEATH, or STATE offline); safe when stopped."""
        if self._worker is not None:
            self._worker.stop()
            self._worker = None
        client, self._client = self._client, None
        if client is not None:
            try:
                if self._connected.is_set():
                    client.publish(
                        self._death()
                        if self._identity.role == "edge"
                        else self._state(online=False)
                    )
            except spb.MQTTError:
                pass
            client.disconnect()
        self._connected.clear()
        self._sent.clear()

    @property
    def is_running(self) -> bool:
        """Whether the stack is running."""
        return self._worker is not None
