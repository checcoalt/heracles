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
from collections.abc import Callable, Iterable, Mapping
from dataclasses import dataclass
from pathlib import Path
from typing import Any, cast

import paho.mqtt.client as paho
import pysparkplug as spb

from runner.process_memory import PointSample, SignalValue
from runner.protocols.backend import IoBackend, PointRef, SignalDType, coerce
from runner.protocols.base import (
    DEFAULT_INTERVAL,
    Faults,
    IpMedium,
    ProtocolStack,
    parse_qualifiers,
    saturate,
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
#: The metric pairing an edge node's NBIRTH with the NDEATH of the same session.
_BD_SEQ = "bdSeq"
#: How long a client's connect may block before the cycle gives up.
_CONNECT_TIMEOUT = 5.0

#: The MQTT versions a client speaks, by name; the first is the default.
PROTOCOL_VERSIONS = ("3.1.1", "5")

#: The numbers taken for milliseconds since the epoch, the years 1973 to 5138:
#: a present time in seconds is far below, one in microseconds far above.
_TIMESTAMP_MS = (100_000_000_000, 100_000_000_000_000)

#: The broker program the ``broker`` role runs, looked up on PATH.
_MOSQUITTO = "mosquitto"
#: How long the broker may take to listen, and to exit once asked to.
_BROKER_START_TIMEOUT = 5.0
_BROKER_STOP_TIMEOUT = 5.0
#: The broker's log kept in memory: its last lines, each cut at a fixed length.
BROKER_LOG_LINES = 64
BROKER_LOG_LINE_BYTES = 1024
#: How many of them the error of a broker that ended carries.
_BROKER_LAST_WORDS = 5
#: The words mosquitto logs once its listeners are open.
_BROKER_RUNNING = " running"
#: mosquitto's PBKDF2-SHA512 password hash ($7$): its iterations and salt length.
_PASSWORD_ITERATIONS = 101
_PASSWORD_SALT_BYTES = 12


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


def encode_sample(sample: PointSample, fmt: str) -> bytes:
    """Encode a backend sample as a plain or JSON payload.

    JSON carries when the value was acquired, in milliseconds since the epoch. It
    has no NaN or infinity (RFC 8259): such a value is null.
    """
    value = sample.value
    if fmt == "json":
        finite = value if math.isfinite(value) else None
        return json.dumps({"value": finite, "timestamp": sample.timestamp_ms}).encode()
    if isinstance(value, bool):
        return b"true" if value else b"false"
    return str(value).encode()


def decode_payload(payload: bytes, fmt: str, dtype: SignalDType) -> tuple[SignalValue, int | None]:
    """Decode a plain or JSON payload into a value of dtype and when it was acquired, in ms.

    A JSON payload is an object with a ``value`` or a bare JSON value; a plain
    one is a number or, for a boolean, true/false/on/off/1/0. The time is None
    when the payload names none in milliseconds since the epoch: devices also
    send seconds, text, or nothing.

    Raises:
        ValueError: if the payload holds no value of dtype.
        OverflowError: if its value is too large for dtype.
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
        timestamp = parsed.get("timestamp") if isinstance(parsed, dict) else None
        value = coerce(raw, dtype)
        low, high = _TIMESTAMP_MS
        if isinstance(timestamp, (int, float)) and low <= timestamp < high:
            return value, int(timestamp)
        return value, None
    if dtype == "bool":
        lowered = text.lower()
        if lowered in ("true", "on", "1"):
            return True, None
        if lowered in ("false", "off", "0"):
            return False, None
        raise ValueError(f"payload {text!r} is not a boolean")
    try:
        return coerce(float(text), dtype), None
    except ValueError as error:
        raise ValueError(f"payload {text!r} is not a number") from error


def mosquitto_password_line(user: str, password: str) -> str:
    """Return ``user``'s line of a mosquitto password file, its password hashed as ``$7$``."""
    salt = secrets.token_bytes(_PASSWORD_SALT_BYTES)
    digest = hashlib.pbkdf2_hmac("sha512", password.encode(), salt, _PASSWORD_ITERATIONS)
    encoded_salt = base64.b64encode(salt).decode()
    encoded_digest = base64.b64encode(digest).decode()
    return f"{user}:$7${_PASSWORD_ITERATIONS}${encoded_salt}${encoded_digest}"


def mosquitto_config(endpoint: IpMedium, password_file: Path | None) -> str:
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

    def __init__(self, endpoint: IpMedium, *, users: Mapping[str, str] | None = None) -> None:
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
        log = BrokerLog(process)
        try:
            self._wait_listening(process, log)
        except OSError:
            _terminate(process)
            workdir.cleanup()
            raise
        self._process = process
        self._workdir = workdir
        threading.Thread(target=self._watch, args=(process, log), daemon=True).start()

    def _watch(self, process: subprocess.Popen[bytes], log: BrokerLog) -> None:
        """Log the broker's end, with its last words, unless `stop` caused it."""
        exit_code = process.wait()
        if self._process is not process:
            return
        log.join()
        _logger.error(
            "mqtt broker ended",
            extra={"exit_code": exit_code, "log": " | ".join(log.tail()[-_BROKER_LAST_WORDS:])},
        )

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
        process, self._process = self._process, None
        if process is not None:
            _terminate(process)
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
        endpoint: IpMedium,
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
        self._faults = Faults("mqtt")
        self._client: paho.Client | None = None
        self._loop_started = False
        self._connected = threading.Event()

    def start(self) -> None:
        """Start the client's network loop and publish worker; idempotent."""
        if self.is_running:
            return
        client = _paho_client(self._session)
        client.on_connect = self._on_connect
        client.on_disconnect = self._on_disconnect
        client.on_message = self._on_message
        self._client = client
        self._start_worker(self._interval, self._sync)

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
            if not sample.timestamp_ms:
                continue  # never written: there is no value to publish yet
            value = sample.value
            now = time.monotonic()
            refresh = (
                self._refresh_interval > 0
                and now - self._published_at.get(name, -math.inf) >= self._refresh_interval
            )
            if name in self._published and self._published[name] == value and not refresh:
                continue
            info = client.publish(
                point.name,
                encode_sample(sample, self._fmt),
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
            self._faults.report(str(self._endpoint), str(error), kind="peer")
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
            self._faults.report(str(self._endpoint), f"refused: {rc}", kind="peer")
            return
        self._faults.report(str(self._endpoint), None, kind="peer")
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
            self._faults.report(str(self._endpoint), f"connection lost: {rc}", kind="peer")

    def _on_message(
        self, _client: paho.Client, _userdata: object, message: paho.MQTTMessage
    ) -> None:
        """Write a subscribed topic's value to its output point.

        A payload it cannot use is only reported: an exception would end paho's network thread.
        """
        name = self._by_topic.get(message.topic)
        if name is None:
            return
        point = self._points[name]
        try:
            value, timestamp_ms = decode_payload(message.payload, self._fmt, point.dtype)
        except Exception as error:
            self._faults.report(name, str(error))
            return
        self._backend.write_sample(PointRef(name, point.dtype), value, timestamp_ms=timestamp_ms)
        self._faults.report(name, None)

    def stop(self) -> None:
        """Stop the worker and disconnect; safe when not running."""
        self._stop_worker()
        if self._client is not None:
            self._client.disconnect()
            self._client.loop_stop()
            self._client = None
        self._loop_started = False
        self._connected.clear()
        self._published.clear()
        self._published_at.clear()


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

    def __init__(self, session: MqttSession, faults: Faults) -> None:
        """Build the paho client for ``session``; nothing is sent until :meth:`connect`."""
        self._faults = faults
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
            """Decode ``raw`` against its edge node's or device's birth, which it may be.

            A message that fails is only reported: an exception would end paho's network thread.
            """
            try:
                parsed = spb.Topic.from_str(raw.topic)
                key = (parsed.group_id, parsed.edge_node_id, parsed.device_id)
                message = spb.Message.from_mqtt_message(raw, birth=self._births.get(key))
                if isinstance(message.payload, (spb.NBirth, spb.DBirth)):
                    self._births[key] = message.payload
                callback(self, message)
            except Exception as error:
                self._faults.report(raw.topic, repr(error))
                return
            self._faults.report(raw.topic, None)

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
                self._faults.report(f"{host}:{port}", f"refused: {rc}", kind="peer")
                return
            self._faults.report(f"{host}:{port}", None, kind="peer")
            self._births.clear()
            for topic, qos in self._subscriptions.items():
                self._paho.subscribe(topic, int(qos))
            callback(self)

        def on_disconnect(
            _client: paho.Client, _userdata: object, rc: object, _properties: object = None
        ) -> None:
            """Report a session that was lost, not one the stack closed; paho reconnects."""
            if _reason_code(rc) != paho.MQTT_ERR_SUCCESS:
                self._faults.report(f"{host}:{port}", f"connection lost: {rc}", kind="peer")

        self._paho.on_connect = on_connect
        self._paho.on_disconnect = on_disconnect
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


def _metric(name: str, datatype: spb.DataType, value: SignalValue) -> spb.Metric:
    """Return a metric stamped now."""
    return spb.Metric(
        timestamp=spb.get_current_timestamp(), name=name, datatype=datatype, value=value
    )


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
        endpoint: IpMedium,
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
        self._faults = Faults("mqtt")
        self._client: _SparkplugClient | None = None
        self._connected = threading.Event()
        # The bdSeq of the current session; the first connection makes it 0
        self._bd_seq = -1
        # Host: the bdSeq of the edge node's session it follows, None before its birth
        self._edge_bd_seq: object = None
        self._seq = 0
        # Held while a birth or data goes out, so no data slips into a rebirth
        self._lock = threading.Lock()

    def start(self) -> None:
        """Start the publish worker; it connects on its first cycle. Idempotent."""
        if self.is_running:
            return
        self._start_worker(self._interval, self._sync)

    # -- namespace ---------------------------------------------------------

    def _topic(self, kind: str) -> spb.Topic:
        """Return the topic of message type kind: the device's for a D kind, else the node's."""
        return spb.Topic(
            message_type=spb.MessageType(kind),
            group_id=self._identity.group_id,
            edge_node_id=self._identity.edge_node_id,
            device_id=(self._identity.device_id or None) if kind[0] == "D" else None,
        )

    def _kind(self, node: str, device: str) -> str:
        """Pick the node-level or device-level message type."""
        return device if self._identity.device_id else node

    def _read(self, name: str) -> SignalValue:
        """Return a point's backend value, fitted to its integer type when it has one."""
        point = self._points[name]
        value = self._backend.read_point(PointRef(name, point.dtype))
        if point.dtype != "int":
            return value
        limit = 2**31 if point.datatype == spb.DataType.INT32 else 2**63
        fitted, saturated = saturate(value, -limit, limit - 1)
        self._faults.report(
            f"publish:{name}", "value saturated to its metric type" if saturated else None
        )
        return fitted

    def _publish(self, client: _SparkplugClient, kind: str, metrics: Iterable[spb.Metric]) -> None:
        """Publish metrics as one message of type kind; births and data take a sequence number."""
        message_type = spb.MessageType(kind)
        fields: dict[str, Any] = {
            "timestamp": spb.get_current_timestamp(),
            "metrics": tuple(metrics),
        }
        if kind not in ("NCMD", "DCMD"):
            fields["seq"] = self._seq
            self._seq = (self._seq + 1) % 256
        client.publish(
            spb.Message(
                topic=self._topic(kind),
                payload=cast("Any", message_type.payload)(**fields),
                qos=spb.QoS.AT_MOST_ONCE,
                retain=False,
            ),
            include_dtypes=True,
        )

    def _publish_changed(self, client: _SparkplugClient, kind: str, names: Iterable[str]) -> None:
        """Publish the named points whose value changed since it was last sent, in one message."""
        with self._lock:
            values = {name: self._read(name) for name in names}
            changed = {n: v for n, v in values.items() if self._sent.get(n) != v}
            if changed:
                self._publish(client, kind, self._metrics(changed))
                self._sent.update(changed)

    def _metrics(self, values: Mapping[str, SignalValue]) -> list[spb.Metric]:
        """Return the metric of each point with its value."""
        return [
            _metric(self._points[name].name, self._points[name].datatype, value)
            for name, value in values.items()
        ]

    # -- connection --------------------------------------------------------

    def _sync(self) -> bool:
        """Connect when not yet connected, then publish what changed.

        Returns False while the broker cannot be reached, so the worker retries soon.
        """
        if self._client is None and not self._connect():
            return False
        client = self._client
        if client is None or not self._connected.is_set():
            return True
        try:
            if self._identity.role == "edge":
                self._publish_changed(client, self._kind("NDATA", "DDATA"), self._points)
            else:
                commands = [n for n, p in self._points.items() if p.direction == "input"]
                self._publish_changed(client, self._kind("NCMD", "DCMD"), commands)
        except spb.MQTTError as error:
            # A publish raced a lost connection; paho reconnects and rebirths
            _logger.debug("sparkplug publish failed", extra={"error": str(error)})
        return True

    def _connect(self) -> bool:
        """Build the client, set its will, subscribe and connect; False if the broker is down."""
        client = _SparkplugClient(self._session, self._faults)
        if self._identity.role == "edge":
            client.set_will(self._death(self._bd_seq + 1))
            for kind in {"NCMD", self._kind("NCMD", "DCMD")}:
                client.subscribe(self._topic(kind), spb.QoS.AT_LEAST_ONCE, self._on_command)
        else:
            client.set_will(self._state(online=False))
            for kind in ("NBIRTH", "NDATA", "DBIRTH", "DDATA"):
                client.subscribe(self._topic(kind), spb.QoS.AT_MOST_ONCE, self._on_data)
            client.subscribe(self._topic("NDEATH"), spb.QoS.AT_LEAST_ONCE, self._on_death)
        try:
            client.connect(
                self._endpoint.host,
                port=self._endpoint.port,
                keepalive=self._session.keepalive,
                callback=self._on_connect,
            )
        except (OSError, spb.MQTTError) as error:
            self._faults.report(str(self._endpoint), str(error), kind="peer")
            return False
        self._client = client
        return self._connected.wait(timeout=_CONNECT_TIMEOUT)

    def _on_connect(self, client: _SparkplugClient) -> None:
        """Announce the session on each (re)connection: births for an edge, STATE for a host."""
        if self._identity.role == "edge":
            # This session's will carried the next bdSeq; the following one's must differ again
            self._bd_seq = (self._bd_seq + 1) % 256
            self._publish_births(client)
            client.set_will(self._death(self._bd_seq + 1))
        else:
            with self._lock:
                self._sent.clear()
            self._edge_bd_seq = None
            client.publish(self._state(online=True))
            # A host that joins after the edge node's births asks for them again
            self._publish(client, "NCMD", [_metric(_REBIRTH, spb.DataType.BOOLEAN, True)])
        self._connected.set()

    # -- edge node ---------------------------------------------------------

    def _death(self, bd_seq: int) -> spb.Message:
        """Return the NDEATH pairing with the births of session bd_seq, modulo 256."""
        return spb.Message(
            topic=self._topic("NDEATH"),
            payload=spb.NDeath(
                timestamp=spb.get_current_timestamp(),
                bd_seq_metric=_metric(_BD_SEQ, spb.DataType.INT64, bd_seq % 256),
            ),
            qos=spb.QoS.AT_LEAST_ONCE,
            retain=False,
        )

    def _publish_births(self, client: _SparkplugClient) -> None:
        """Publish the NBIRTH (and DBIRTH) announcing every metric, from seq 0.

        A rebirth keeps the session's bdSeq, which its will carries too.
        """
        with self._lock:
            self._seq = 0
            values = {name: self._read(name) for name in self._points}
            metrics = self._metrics(values)
            control = [
                _metric(_BD_SEQ, spb.DataType.INT64, self._bd_seq),
                _metric(_REBIRTH, spb.DataType.BOOLEAN, False),
            ]
            if self._identity.device_id:
                self._publish(client, "NBIRTH", control)
                self._publish(client, "DBIRTH", metrics)
            else:
                self._publish(client, "NBIRTH", control + metrics)
            self._sent = values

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
            if metric.name == _BD_SEQ and message.topic.message_type == spb.MessageType.NBIRTH:
                self._edge_bd_seq = metric.value
                self._faults.report(self._edge(), None, kind="edge")
            name = self._by_metric.get(metric.name or "")
            if name is not None and self._points[name].direction == "output":
                self._write(name, metric.value)

    def _on_death(self, _client: _SparkplugClient, message: spb.Message) -> None:
        """Report the edge node's death; its points keep their last values.

        The will of a session the edge node has already replaced comes after the
        new births, with an older bdSeq, and is no death. Before any birth, a
        death can only be believed.
        """
        if self._edge_bd_seq in (None, cast("Any", message.payload).bd_seq_metric.value):
            self._faults.report(self._edge(), "announced its death", kind="edge")

    def _edge(self) -> str:
        """Return the edge node's name in its group, for log lines."""
        return f"{self._identity.group_id}/{self._identity.edge_node_id}"

    def _write(self, name: str, value: object) -> None:
        """Write a received metric value to its point; a null or odd value fails it alone."""
        point = self._points[name]
        if value is None:
            self._faults.report(name, "null metric")
            return
        try:
            self._backend.write_point(PointRef(name, point.dtype), cast("SignalValue", value))
        except (TypeError, ValueError, OverflowError) as error:
            self._faults.report(name, repr(error))
            return
        self._faults.report(name, None)

    def stop(self) -> None:
        """Stop the worker and leave cleanly (NDEATH, or STATE offline); safe when stopped."""
        self._stop_worker()
        client, self._client = self._client, None
        if client is not None:
            try:
                if self._connected.is_set():
                    client.publish(
                        self._death(self._bd_seq)
                        if self._identity.role == "edge"
                        else self._state(online=False)
                    )
            except spb.MQTTError:
                pass
            client.disconnect()
        self._connected.clear()
        self._sent.clear()
