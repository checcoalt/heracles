"""Tests for the GOOSE stack, including a real publisher<->subscriber loopback.

Unlike Modbus (plain TCP) or CANopen (python-can's in-process "virtual" bus),
GOOSE has no privilege-free transport: every `GooseStack` instance opens a raw
AF_PACKET socket, which needs `CAP_NET_RAW` even on the loopback interface --
confirmed live, publishing on "lo" specifically segfaults inside libiec61850
(no real hardware MAC for it to use), so the loopback test below needs a real
veth pair, which in turn needs `CAP_NET_ADMIN` to create. Every test that
instantiates a `GooseStack` is therefore gated on root, the same
root/capability-gating convention as the Go netlink integration tests
(`backend/adapters/netlink/client_integration_test.go`'s `t.Skip` pattern).
Pure address/validation checks need no socket at all and run unconditionally.
"""

import math
import os
import shutil
import socket
import subprocess
import time
import uuid
from collections.abc import Callable, Iterator
from pathlib import Path
from types import SimpleNamespace

import pytest

from runner.node import _build_stack
from runner.openplc import IecAddress, OpenPLCBackend, OpenPLCError
from runner.process_memory import ProcessMemory, SignalValue
from runner.protocols.backend import PointRef, ProcessMemoryBackend, SignalDType
from runner.protocols.base import IpMedium
from runner.protocols.goose import (
    EthernetMedium,
    GooseIcdStack,
    GooseStack,
    GooseType,
    IcdMedium,
    MmsIdentity,
    _changed,
    _mac_octets,
    _mms_dtype,
    _new_mms_value,
    _parse_address,
    _parse_icd_address,
    _read_mms_value,
    fit_value,
)
from runner.protocols.mms import MmsClientStack, MmsPoint
from runner.protocols.mms import parse_address as parse_mms_address
from runner.spec import ProtocolBinding

_GOCBREF = "IED1LD0/LLN0$GO$gcb01"
_DATASET_REF = "IED1LD0/LLN0$goose1"
_DST_MAC = "01:0c:cd:01:00:01"
_APPID = 1000

#: A real libiec61850 model config with a GOOSE control block already
#: defined (see tests/fixtures/README.md for its provenance), used by the
#: GooseIcdStack tests below instead of authoring a throwaway one by hand.
_ICD_MODEL_CFG = Path(__file__).parent / "fixtures" / "simpleIO_direct_control_goose.cfg"
_ICD_REF = "simpleIOGenericIO/GGIO1.SPCSO1.stVal"


def test_parse_address() -> None:
    """All three GOOSE types parse; malformed addresses are rejected."""
    assert _parse_address("goose:0:bool") == (0, "bool")
    assert _parse_address("goose:1:real") == (1, "real")
    assert _parse_address("goose:2:int") == (2, "int")
    for bad in ("goose:0", "sdo:0:bool", "goose:x:bool", "goose:-1:bool", "goose:0:string"):
        with pytest.raises(ValueError, match="unsupported goose address"):
            _parse_address(bad)


def test_changed_bool_and_int_use_exact_equality() -> None:
    """A status position (bool/int) counts as changed on any difference."""
    dtypes: tuple[SignalDType, ...] = ("bool", "int")
    assert _changed((True, 1), (True, 1), dtypes, analog_deadband=1.0) is False
    assert _changed((True, 1), (False, 1), dtypes, analog_deadband=1.0) is True
    assert _changed((True, 1), (True, 2), dtypes, analog_deadband=1.0) is True


def test_changed_real_within_deadband_is_not_changed() -> None:
    """A real position drifting by no more than the deadband does not count."""
    assert _changed((12.05,), (12.0,), ("real",), analog_deadband=0.1) is False


def test_changed_real_beyond_deadband_is_changed() -> None:
    """A real position moving past the deadband counts as changed."""
    assert _changed((12.2,), (12.0,), ("real",), analog_deadband=0.1) is True


def test_changed_real_default_deadband_is_exact_equality() -> None:
    """The zero default deadband preserves exact-equality semantics."""
    assert _changed((12.0,), (12.0,), ("real",), analog_deadband=0.0) is False
    assert _changed((12.0001,), (12.0,), ("real",), analog_deadband=0.0) is True


@pytest.mark.parametrize(
    ("current", "last", "changed"),
    [(math.nan, 1.0, True), (1.0, math.nan, True), (math.nan, math.nan, False)],
)
def test_changed_real_to_or_from_nan_is_a_change(
    current: float, last: float, changed: bool
) -> None:
    """NaN is farther than any deadband from a number, and equal to itself."""
    assert _changed((current,), (last,), ("real",), 10.0) is changed


def test_changed_mixed_dataset_deadband_applies_only_to_real() -> None:
    """A mixed dataset applies exact equality to bool/int and the deadband to real."""
    dtypes: tuple[SignalDType, ...] = ("bool", "real")
    # The real position alone drifts within the deadband: no change.
    assert _changed((True, 12.05), (True, 12.0), dtypes, analog_deadband=0.1) is False
    # The bool position flips: changed, regardless of the real deadband.
    assert _changed((False, 12.05), (True, 12.0), dtypes, analog_deadband=0.1) is True


def _require_root() -> None:
    if os.geteuid() != 0:
        pytest.skip("goose test needs root: CAP_NET_RAW for the raw socket, CAP_NET_ADMIN for veth")


@pytest.fixture
def veth_pair() -> Iterator[tuple[str, str]]:
    """A real veth pair, torn down unconditionally even if the test fails.

    GOOSE has no in-process virtual medium to substitute the way CANopen's
    tests use python-can's "virtual" bustype -- libiec61850 always opens a
    real AF_PACKET socket -- so exercising the actual wire needs a real
    interface pair.
    """
    _require_root()
    if shutil.which("ip") is None:
        pytest.skip("goose loopback test needs the `ip` command to create a veth pair")

    suffix = uuid.uuid4().hex[:8]
    iface_a, iface_b = f"gtest{suffix}a", f"gtest{suffix}b"
    created = False
    try:
        subprocess.run(
            ["ip", "link", "add", iface_a, "type", "veth", "peer", "name", iface_b],
            check=True,
            capture_output=True,
        )
        created = True
        subprocess.run(["ip", "link", "set", iface_a, "up"], check=True, capture_output=True)
        subprocess.run(["ip", "link", "set", iface_b, "up"], check=True, capture_output=True)
        yield iface_a, iface_b
    except subprocess.CalledProcessError as error:
        pytest.skip(f"cannot set up a veth pair for the goose loopback test: {error.stderr!r}")
    finally:
        if created:
            subprocess.run(["ip", "link", "delete", iface_a], check=False, capture_output=True)


def test_start_is_idempotent_and_stop_safe(veth_pair: tuple[str, str]) -> None:
    """A subscriber stack starts once and stops cleanly, even called twice."""
    iface_a, _ = veth_pair
    medium = EthernetMedium("subscriber", iface_a, _DST_MAC, _APPID, _GOCBREF, _DATASET_REF)
    stack = GooseStack(medium, ProcessMemoryBackend(ProcessMemory()), {})
    stack.start()
    assert stack.is_running
    stack.start()  # idempotent
    stack.stop()
    assert not stack.is_running
    stack.stop()  # safe when stopped


def _wait_until(predicate: Callable[[], bool], timeout: float = 5.0) -> bool:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return True
        time.sleep(0.05)
    return False


def test_publisher_publishes_to_subscriber(
    veth_pair: tuple[str, str], monkeypatch: pytest.MonkeyPatch
) -> None:
    """A publisher's dataset reaches a subscriber's backend over a real veth pair.

    Exercises the real `pyiec61850`/`libiec61850` wire: dataset encode/decode,
    the destination-MAC/APPID match the library requires (see the module
    docstring), and the initial publish landing in the subscriber's backend.
    """
    monkeypatch.setattr(GooseStack, "MIN_RETRANSMIT_MS", 50)
    monkeypatch.setattr(GooseStack, "MAX_RETRANSMIT_MS", 200)
    iface_pub, iface_sub = veth_pair
    signals = {"trip": "goose:0:bool", "current": "goose:1:real"}

    pub_memory = ProcessMemory()
    pub_memory.write("trip", False)
    pub_memory.write("current", 12.5)
    publisher = GooseStack(
        EthernetMedium("publisher", iface_pub, _DST_MAC, _APPID, _GOCBREF, _DATASET_REF),
        ProcessMemoryBackend(pub_memory),
        signals,
    )

    sub_memory = ProcessMemory()
    subscriber = GooseStack(
        EthernetMedium("subscriber", iface_sub, _DST_MAC, _APPID, _GOCBREF, _DATASET_REF),
        ProcessMemoryBackend(sub_memory),
        signals,
    )

    subscriber.start()
    publisher.start()
    try:
        backend = ProcessMemoryBackend(sub_memory)
        assert _wait_until(
            lambda: "trip" in sub_memory.snapshot() and "current" in sub_memory.snapshot()
        )
        assert backend.read_point(PointRef("trip", "bool")) is False
        assert backend.read_point(PointRef("current", "real")) == pytest.approx(12.5, abs=1e-3)
    finally:
        publisher.stop()
        subscriber.stop()
    assert not publisher.is_running
    assert not subscriber.is_running


def test_value_change_triggers_retransmission_burst(
    veth_pair: tuple[str, str], monkeypatch: pytest.MonkeyPatch
) -> None:
    """A value change bumps stNum and reaches the subscriber via the retransmission burst.

    This is the behavior a stNum/sqNum spoofing attack targets (see the
    module docstring): a change must propagate promptly through the burst,
    not wait for the next steady-state heartbeat.
    """
    monkeypatch.setattr(GooseStack, "MIN_RETRANSMIT_MS", 50)
    monkeypatch.setattr(GooseStack, "MAX_RETRANSMIT_MS", 200)
    iface_pub, iface_sub = veth_pair
    signals = {"trip": "goose:0:bool"}

    pub_memory = ProcessMemory()
    pub_memory.write("trip", False)
    publisher = GooseStack(
        EthernetMedium("publisher", iface_pub, _DST_MAC, _APPID, _GOCBREF, _DATASET_REF),
        ProcessMemoryBackend(pub_memory),
        signals,
    )

    sub_memory = ProcessMemory()
    subscriber = GooseStack(
        EthernetMedium("subscriber", iface_sub, _DST_MAC, _APPID, _GOCBREF, _DATASET_REF),
        ProcessMemoryBackend(sub_memory),
        signals,
    )

    subscriber.start()
    publisher.start()
    try:
        backend = ProcessMemoryBackend(sub_memory)
        assert _wait_until(lambda: sub_memory.get("trip") is False)

        pub_memory.write("trip", True)
        assert _wait_until(lambda: backend.read_point(PointRef("trip", "bool")) is True)
    finally:
        publisher.stop()
        subscriber.stop()


def test_parse_icd_address() -> None:
    """A valid reference parses; a malformed goose_icd address is rejected."""
    assert _parse_icd_address("goose_icd:IED1LD0/XCBR1.Pos.stVal") == "IED1LD0/XCBR1.Pos.stVal"
    for bad in ("goose_icd", "goose:IED1LD0/XCBR1.Pos.stVal", "goose_icd:", "goose_icd:   "):
        with pytest.raises(ValueError, match="unsupported goose_icd address"):
            _parse_icd_address(bad)


def test_mms_dtype_maps_every_supported_type() -> None:
    """Every SignalDType-equivalent MMS type maps to its SignalDType."""
    iec = pytest.importorskip("pyiec61850")
    assert _mms_dtype(iec.MmsValue_newBoolean(True)) == "bool"
    assert _mms_dtype(iec.MmsValue_newFloat(1.5)) == "real"
    assert _mms_dtype(iec.MmsValue_newIntegerFromInt32(3)) == "int"


@pytest.mark.parametrize("value", [2**32 - 1, 3 * 10**9, 0])
def test_an_unsigned_value_reads_back_as_it_was(value: int) -> None:
    """The upper half of an unsigned 32-bit integer does not read as a negative number."""
    pytest.importorskip("pyiec61850")
    assert _read_mms_value(_new_mms_value(value, "uint"), "int") == value


def test_mms_dtype_rejects_unsupported_type() -> None:
    """An MMS type with no SignalDType equivalent is rejected, not misread."""
    iec = pytest.importorskip("pyiec61850")
    with pytest.raises(ValueError, match="unsupported MMS type"):
        _mms_dtype(iec.MmsValue_newVisibleString("x"))


def _free_port() -> int:
    """Pick a free TCP port on loopback for one GooseIcdStack test run."""
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def test_icd_start_is_idempotent_and_stop_safe(veth_pair: tuple[str, str]) -> None:
    """An ICD publisher stack starts once and stops cleanly, even called twice."""
    iface_pub, _ = veth_pair
    medium = IcdMedium(
        "publisher", iface=iface_pub, model_config=str(_ICD_MODEL_CFG), port=_free_port()
    )
    stack = GooseIcdStack(medium, ProcessMemoryBackend(ProcessMemory()), {})
    stack.start()
    assert stack.is_running
    stack.start()  # idempotent
    stack.stop()
    assert not stack.is_running
    stack.stop()  # safe when stopped


def test_icd_start_rejects_unknown_reference(veth_pair: tuple[str, str]) -> None:
    """A signal referencing an object absent from the model fails fast, not silently."""
    iface_pub, _ = veth_pair
    medium = IcdMedium(
        "publisher", iface=iface_pub, model_config=str(_ICD_MODEL_CFG), port=_free_port()
    )
    stack = GooseIcdStack(
        medium, ProcessMemoryBackend(ProcessMemory()), {"nope": "goose_icd:Nonexistent/Ref.stVal"}
    )
    with pytest.raises(ValueError, match="not found in model"):
        stack.start()
    assert not stack.is_running


def test_icd_publisher_value_reaches_an_mms_client(
    veth_pair: tuple[str, str],
) -> None:
    """A publisher's model value reaches an MMS client's backend over real MMS.

    Exercises the real `pyiec61850`/`libiec61850` MMS wire end to end: model
    load, `IedServer_updateAttributeValue`, and an `IedConnection` client
    polling the same reference.
    """
    iface_pub, _ = veth_pair
    port = _free_port()
    pub_memory = ProcessMemory()
    pub_memory.write("trip", False)
    publisher = GooseIcdStack(
        IcdMedium("publisher", iface=iface_pub, model_config=str(_ICD_MODEL_CFG), port=port),
        ProcessMemoryBackend(pub_memory),
        {"trip": f"goose_icd:{_ICD_REF}"},
    )
    client_memory = ProcessMemory()
    client = MmsClientStack(
        IpMedium("client", "127.0.0.1", port),
        ProcessMemoryBackend(client_memory),
        {"trip": f"mms:{_ICD_REF}"},
        interval=0.05,
    )
    publisher.start()
    try:
        client.start()
        try:
            assert _wait_until(lambda: client_memory.get("trip") is False)
            pub_memory.write("trip", True)
            assert _wait_until(lambda: client_memory.get("trip") is True)
        finally:
            client.stop()
    finally:
        publisher.stop()
    assert not publisher.is_running and not client.is_running


def test_icd_subscriber_receives_the_publishers_goose_from_its_model(
    veth_pair: tuple[str, str],
) -> None:
    """A goose_icd subscriber configured from the publisher's model receives its GOOSE.

    The subscriber resolves gcbEvents (data set, APPID, MAC, VLAN, member
    types) from the same .cfg the publisher serves, and maps a status and its
    quality at their data set positions.
    """
    iface_pub, iface_sub = veth_pair
    pub_memory = ProcessMemory()
    pub_memory.write("trip", False)
    publisher = GooseIcdStack(
        IcdMedium(
            "publisher", iface=iface_pub, model_config=str(_ICD_MODEL_CFG), port=_free_port()
        ),
        ProcessMemoryBackend(pub_memory),
        {"trip": f"goose_icd:{_ICD_REF}"},
    )
    sub_memory = ProcessMemory()
    subscriber = GooseIcdStack(
        IcdMedium(
            "subscriber", iface=iface_sub, model_config=str(_ICD_MODEL_CFG), gocb="gcbEvents"
        ),
        ProcessMemoryBackend(sub_memory),
        {
            "trip": f"goose_icd:{_ICD_REF}",
            "trip_q": "goose_icd:simpleIOGenericIO/GGIO1.SPCSO1.q",
        },
    )
    publisher.start()
    try:
        subscriber.start()
        try:
            pub_memory.write("trip", True)
            assert _wait_until(lambda: sub_memory.get("trip") is True, timeout=10)
            assert isinstance(sub_memory.get("trip_q"), int)
        finally:
            subscriber.stop()
    finally:
        publisher.stop()


class _FakeIec:
    """A stand-in for `pyiec61850` recording every call by name.

    Unset functions return ``None``; ``returns`` maps a function name to a
    callable producing its result, so a test scripts only what it observes.
    """

    IED_ERROR_OK = 0
    IED_ERROR_NOT_CONNECTED = 1
    IED_ERROR_CONNECTION_LOST = 3
    IED_ERROR_TIMEOUT = 20
    IEC61850_FC_ST = "ST"
    IEC61850_FC_SP = "SP"
    MMS_BOOLEAN = "bool"
    MMS_FLOAT = "float"
    MMS_INTEGER = "int"
    MMS_UNSIGNED = "unsigned"
    MMS_BIT_STRING = "bit-string"
    MMS_UTC_TIME = "utc-time"
    MMS_DATA_ACCESS_ERROR = "data-access-error"

    def __init__(self, returns: dict[str, Callable[..., object]] | None = None) -> None:
        self.calls: list[tuple[str, tuple[object, ...]]] = []
        life: Callable[..., object] = lambda _: 2000  # noqa: E731
        self._returns = {"GooseSubscriber_getTimeAllowedToLive": life, **(returns or {})}
        subscribed = self._returns.get("subscribe", lambda: True)

        class GooseHandler:
            def __disown__(self) -> None:
                return None

        class GooseSubscriberForPython:
            def setLibiec61850GooseSubscriber(self, subscriber: object) -> None:  # noqa: N802
                del subscriber

            def setEventHandler(self, handler: object) -> None:  # noqa: N802
                del handler

            def subscribe(self) -> bool:
                return bool(subscribed())

        self.GooseHandler = GooseHandler
        self.GooseSubscriberForPython = GooseSubscriberForPython

    def __getattr__(self, name: str) -> Callable[..., object]:
        def call(*args: object) -> object:
            self.calls.append((name, args))
            produce = self._returns.get(name)
            return produce(*args) if produce is not None else None

        return call

    def names(self) -> list[str]:
        """The called function names, in order."""
        return [name for name, _ in self.calls]


def _goose_medium(role: str, dst_mac: str = _DST_MAC) -> EthernetMedium:
    return EthernetMedium(
        role,  # type: ignore[arg-type]
        "lo",
        dst_mac,
        _APPID,
        _GOCBREF,
        _DATASET_REF,
    )


def test_mac_octets_parses_and_rejects() -> None:
    """A MAC parses into six octets; anything else is a ValueError."""
    assert _mac_octets("01:0c:cd:01:00:ff") == [1, 12, 205, 1, 0, 255]
    for bad in ("01:0c:cd:01:00", "01:0c:cd:01:00:zz"):
        with pytest.raises(ValueError, match="invalid MAC"):
            _mac_octets(bad)


def test_goose_stack_rejects_a_bad_dst_mac_at_construction() -> None:
    """A malformed dst_mac fails construction, before any socket is opened."""
    with pytest.raises(ValueError, match="invalid MAC"):
        GooseStack(_goose_medium("subscriber", "nope"), ProcessMemoryBackend(ProcessMemory()), {})


def test_subscriber_start_failure_destroys_receiver_and_subscriber(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """A refused subscription releases what it created and leaves the stack stopped."""
    fake = _FakeIec(
        {
            "GooseReceiver_create": lambda: "receiver",
            "GooseSubscriber_create": lambda *_: "subscriber",
            "subscribe": lambda: False,
        }
    )
    monkeypatch.setattr("runner.protocols.goose.iec", fake)
    stack = GooseStack(_goose_medium("subscriber"), ProcessMemoryBackend(ProcessMemory()), {})
    with pytest.raises(OSError, match="failed to subscribe"):
        stack.start()
    assert ("GooseSubscriber_destroy", ("subscriber",)) in fake.calls
    assert ("GooseReceiver_destroy", ("receiver",)) in fake.calls
    assert "GooseReceiver_start" not in fake.names()
    assert not stack.is_running


class _RecordingStop:
    """A stop event that records each wait's timeout and stops after a set count."""

    def __init__(self, waits_before_stop: int) -> None:
        self.waits: list[float] = []
        self._left = waits_before_stop

    def wait(self, timeout: float) -> bool:
        """Record timeout; True (stop) once the budget of waits is spent."""
        self.waits.append(timeout)
        self._left -= 1
        return self._left < 0

    def set(self) -> None:
        """Spend the budget so the next wait stops."""
        self._left = 0


def test_publish_loop_retries_a_failing_cycle_at_the_heartbeat_and_logs_the_streak_once(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """A failing cycle is retried a heartbeat later, logged when the streak starts and ends."""
    stack = GooseStack(_goose_medium("publisher"), ProcessMemoryBackend(ProcessMemory()), {})
    outcomes = iter([OverflowError("int out of int32 range"), OSError("down"), None, None])

    def cycle(
        last: object, retransmit_ms: int, due_ms: float, now_ms: float
    ) -> tuple[tuple[()], int, float]:
        del last, retransmit_ms, due_ms, now_ms
        error = next(outcomes)
        if error is not None:
            raise error
        return (), 1, 0.0

    monkeypatch.setattr(stack, "_publish_cycle", cycle)
    stop = _RecordingStop(waits_before_stop=4)
    monkeypatch.setattr(stack, "_stop", stop)
    with caplog.at_level("INFO", logger="runner"):
        stack._publish_loop()
    heartbeat_s = GooseStack.MAX_RETRANSMIT_MS / 1000
    sample_s = GooseStack.MIN_RETRANSMIT_MS / 1000
    assert stop.waits == [0.0, heartbeat_s, heartbeat_s, sample_s, sample_s]
    assert [r.getMessage() for r in caplog.records] == [
        "goose publish failed",
        "goose publish recovered",
    ]


def _publisher_with(
    memory: ProcessMemory, monkeypatch: pytest.MonkeyPatch
) -> tuple[GooseStack, _FakeIec]:
    """A publisher of a one-bool dataset over a fake library, heartbeat 64 ms."""
    fake = _FakeIec({"GoosePublisher_publish": lambda *_: 0})
    monkeypatch.setattr("runner.protocols.goose.iec", fake)
    monkeypatch.setattr(GooseStack, "MAX_RETRANSMIT_MS", 64)
    stack = GooseStack(
        _goose_medium("publisher"),
        ProcessMemoryBackend(memory),
        {"trip": "goose:0:bool"},
    )
    return stack, fake


def test_publish_cycle_bursts_on_change_and_backs_off_to_the_heartbeat(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """The first frame waits a heartbeat, a change bursts, and steady data doubles back."""
    memory = ProcessMemory()
    memory.write("trip", False)
    stack, _ = _publisher_with(memory, monkeypatch)
    assert stack._publish_cycle(None, 0, 0.0, 0.0) == ((False,), 64, 64.0)
    memory.write("trip", True)
    assert stack._publish_cycle((False,), 64, 64.0, 10.0) == ((True,), 4, 14.0)
    assert stack._publish_cycle((True,), 4, 14.0, 14.0) == ((True,), 8, 22.0)
    assert stack._publish_cycle((True,), 8, 22.0, 22.0) == ((True,), 16, 38.0)


def test_publish_cycle_sends_a_change_at_once_mid_heartbeat(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """A change goes out on the sample that sees it, not when the heartbeat is next due."""
    memory = ProcessMemory()
    memory.write("trip", False)
    stack, fake = _publisher_with(memory, monkeypatch)
    stack._publish_cycle(None, 0, 0.0, 0.0)
    sent = fake.names().count("GoosePublisher_publish")
    # Unchanged and not yet due: nothing is sent.
    assert stack._publish_cycle((False,), 64, 64.0, 5.0) == ((False,), 64, 64.0)
    assert fake.names().count("GoosePublisher_publish") == sent
    # A change long before the heartbeat is due goes out immediately, with a new stNum.
    memory.write("trip", True)
    assert stack._publish_cycle((False,), 64, 64.0, 6.0) == ((True,), 4, 10.0)
    assert fake.names().count("GoosePublisher_publish") == sent + 1
    assert "GoosePublisher_increaseStNum" in fake.names()


def test_publish_sets_time_allowed_to_live_from_the_next_interval(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """Every frame carries a TAL of three times the gap to the next scheduled frame."""
    memory = ProcessMemory()
    memory.write("trip", False)
    stack, fake = _publisher_with(memory, monkeypatch)
    stack._publish_cycle(None, 0, 0.0, 0.0)
    memory.write("trip", True)
    stack._publish_cycle((False,), 64, 64.0, 10.0)
    stack._publish_cycle((True,), 4, 14.0, 14.0)
    stack._publish_cycle((True,), 32, 50.0, 50.0)
    tals = [args[1] for name, args in fake.calls if name == "GoosePublisher_setTimeAllowedToLive"]
    # Heartbeat 64, burst 4, then 8, then capped at the 64 ms heartbeat.
    assert tals == [192, 12, 24, 192]
    names = fake.names()
    assert names.index("GoosePublisher_setTimeAllowedToLive") < names.index(
        "GoosePublisher_publish"
    )


def test_publish_raises_and_frees_the_values_when_the_library_refuses_the_frame(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """A -1 from GoosePublisher_publish is an error, and the dataset is still freed."""
    memory = ProcessMemory()
    memory.write("trip", False)
    stack, fake = _publisher_with(memory, monkeypatch)
    fake._returns["GoosePublisher_publish"] = lambda *_: -1
    with pytest.raises(RuntimeError, match="refused the frame"):
        stack._publish_cycle(None, 0, 0.0, 0.0)
    assert {"LinkedList_destroyStatic", "MmsValue_delete"} <= set(fake.names())


def test_publisher_tags_frames_with_the_configured_vlan(monkeypatch: pytest.MonkeyPatch) -> None:
    """The publisher is created tagged, with the medium's VLAN id and priority."""
    params = SimpleNamespace()
    fake = _FakeIec(
        {
            "CommParameters": lambda: params,
            "GoosePublisher_createEx": lambda *_: "publisher",
            "GoosePublisher_publish": lambda *_: 0,
        }
    )
    monkeypatch.setattr("runner.protocols.goose.iec", fake)
    medium = EthernetMedium(
        "publisher", "lo", _DST_MAC, _APPID, _GOCBREF, _DATASET_REF, vlan_id=5, vlan_priority=6
    )
    stack = GooseStack(medium, ProcessMemoryBackend(ProcessMemory()), {})
    stack.start()
    stack.stop()
    assert (params.appId, params.vlanId, params.vlanPriority) == (_APPID, 5, 6)
    assert ("GoosePublisher_createEx", (params, "lo", True)) in fake.calls


def test_build_stack_reads_the_goose_vlan_options() -> None:
    """A goose binding's vlan_id/vlan_priority reach the medium; unset, they default to 0 and 4."""
    config = {
        "iface": "eth0",
        "dst_mac": _DST_MAC,
        "appid": "0x1000",
        "gocbref": _GOCBREF,
        "dataset_ref": _DATASET_REF,
    }
    backend = ProcessMemoryBackend(ProcessMemory())
    default = _build_stack(ProtocolBinding("goose", "publisher", config, {}), backend)
    tagged = _build_stack(
        ProtocolBinding(
            "goose", "publisher", {**config, "vlan_id": "10", "vlan_priority": "6"}, {}
        ),
        backend,
    )
    assert isinstance(default, GooseStack)
    assert isinstance(tagged, GooseStack)
    assert (default._medium.vlan_id, default._medium.vlan_priority) == (0, 4)
    assert (tagged._medium.vlan_id, tagged._medium.vlan_priority) == (10, 6)


def _subscriber_over(
    monkeypatch: pytest.MonkeyPatch, frame: dict[str, Callable[..., object]]
) -> tuple[GooseStack, ProcessMemory]:
    """A subscriber of one bool at position 0 over a fake library decoding frame."""
    monkeypatch.setattr("runner.protocols.goose.iec", _FakeIec(frame))
    memory = ProcessMemory()
    stack = GooseStack(
        _goose_medium("subscriber"), ProcessMemoryBackend(memory), {"trip": "goose:0:bool"}
    )
    return stack, memory


def test_subscriber_skips_a_value_of_another_type_and_logs_it_once(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """A bit-string where a bool is declared is not misread as True, and is logged per change.

    MmsValue_getBoolean does not check the type: on a Dbpos or Quality
    bit-string it reads a union field.
    """
    mms_type = "bit-string"
    stack, memory = _subscriber_over(
        monkeypatch,
        {
            "GooseSubscriber_getDataSetValues": lambda *_: "values",
            "MmsValue_getArraySize": lambda *_: 1,
            "MmsValue_getElement": lambda *_: "element",
            "MmsValue_getType": lambda _: mms_type,
            "MmsValue_getBoolean": lambda _: True,
        },
    )
    with caplog.at_level("INFO", logger="runner.protocols.base"):
        for _ in range(3):
            stack._on_frame("subscriber")
        assert "trip" not in memory.snapshot()
        mms_type = "bool"
        stack._on_frame("subscriber")
        stack._on_frame("subscriber")
    assert memory.get("trip") is True
    assert [r.getMessage() for r in caplog.records] == [
        "goose point failed",
        "goose point recovered",
    ]
    assert "does not hold a bool" in caplog.records[0].__dict__["error"]


def test_subscriber_logs_a_short_dataset_once_per_change(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """A frame shorter than the binding is logged when that starts, not on every frame."""
    stack, memory = _subscriber_over(
        monkeypatch,
        {
            "GooseSubscriber_getDataSetValues": lambda *_: "values",
            "MmsValue_getArraySize": lambda *_: 0,
        },
    )
    with caplog.at_level("INFO", logger="runner.protocols.base"):
        for _ in range(5):
            stack._on_frame("subscriber")
    assert "trip" not in memory.snapshot()
    assert [r.getMessage() for r in caplog.records] == ["goose point failed"]
    assert "position 0 is missing" in caplog.records[0].__dict__["error"]


def test_icd_publisher_fails_when_the_server_does_not_start(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """A server left stopped by IedServer_start (port not bindable) fails start and is freed."""
    fake = _FakeIec(
        {
            "ConfigFileParser_createModelFromConfigFileEx": lambda _: "model",
            "IedServer_create": lambda _: "server",
            "IedServer_isRunning": lambda _: False,
        }
    )
    monkeypatch.setattr("runner.protocols.goose.iec", fake)
    stack = GooseIcdStack(
        IcdMedium("publisher", iface="lo", model_config="model.cfg", port=102),
        ProcessMemoryBackend(ProcessMemory()),
        {},
    )
    with pytest.raises(OSError, match="did not start on port 102"):
        stack.start()
    assert {"IedServer_destroy", "IedModel_destroy"} <= set(fake.names())
    assert not stack.is_running


def _mms_client() -> MmsClientStack:
    return MmsClientStack(
        IpMedium("client", "127.0.0.1", 102),
        ProcessMemoryBackend(ProcessMemory()),
        {"trip": f"mms:{_ICD_REF}"},
    )


def _patch_iec(monkeypatch: pytest.MonkeyPatch, fake: object) -> None:
    """Replace pyiec61850 in both the GOOSE helpers and the MMS client."""
    monkeypatch.setattr("runner.protocols.goose.iec", fake)
    monkeypatch.setattr("runner.protocols.mms.iec", fake)


def _mms_reads(reads: dict[str, object]) -> Callable[..., object]:
    """An `IedConnection_readObject` answering each reference with its value or error code."""

    def read(_connection: object, reference: str, _fc: object) -> object:
        found = reads[reference]
        return found if isinstance(found, int) else (found, 0)

    return read


@pytest.mark.parametrize(
    ("bad_address", "bad_read", "error"),
    [
        ("mms:LD/A.cmd:ST:output", "bool", "write of 'LD/A.cmd' failed (IedClientError 21)"),
        ("mms:LD/A.cmd", 22, "read of 'LD/A.cmd' failed (IedClientError 22)"),
        ("mms:LD/A.cmd", "data-access-error", "read of 'LD/A.cmd' refused (data access error 10)"),
        ("mms:LD/A.cmd:output", "data-access-error", "read of 'LD/A.cmd' refused"),
        ("mms:LD/A.cmd", "octet-string", "unsupported MMS type 'octet-string'"),
    ],
    ids=["write-refused", "read-refused", "no-such-object", "output-of-no-object", "bad-type"],
)
def test_mms_client_leaves_out_only_the_point_the_ied_refuses(
    monkeypatch: pytest.MonkeyPatch,
    caplog: pytest.LogCaptureFixture,
    bad_address: str,
    bad_read: object,
    error: str,
) -> None:
    """A refused point is one warning and tried at every poll; the others are still exchanged."""
    fake = _FakeIec(
        {
            "IedConnection_create": lambda: "conn",
            "IedConnection_connect": lambda *_: 0,
            "IedConnection_readObject": _mms_reads({"LD/A.cmd": bad_read, "LD/B.stVal": "bool"}),
            "IedConnection_writeObject": lambda *_: 21,
            "MmsValue_getType": lambda value: value,
            "MmsValue_getDataAccessError": lambda _: 10,
            "MmsValue_getBoolean": lambda _: True,
        }
    )
    _patch_iec(monkeypatch, fake)
    memory = ProcessMemory()
    stack = MmsClientStack(
        IpMedium("client", "10.0.0.9", 102),
        ProcessMemoryBackend(memory),
        {"bad": bad_address, "good": "mms:LD/B.stVal"},
    )
    with caplog.at_level("INFO", logger="runner"):
        for _ in range(3):
            assert stack._poll() is True
    assert memory.get("good") is True
    assert [(r.getMessage(), r.__dict__["point"]) for r in caplog.records] == [
        ("mms point failed", "bad")
    ]
    assert error in caplog.records[0].__dict__["error"]
    names = fake.names()
    assert names.count("IedConnection_connect") == 1
    attempts = [args for n, args in fake.calls if n.endswith("Object") and args[1] == "LD/A.cmd"]
    assert len(attempts) >= 3


def test_mms_client_waits_for_its_peer_and_logs_the_outage_once(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """A peer not up yet is retried each cycle, logged once, and connected when it comes up."""
    peer_up = False
    fake = _FakeIec(
        {
            "IedConnection_create": lambda: "conn",
            "IedConnection_connect": lambda *_: 0 if peer_up else 20,
            "IedConnection_readObject": lambda *_: ("value", 0),
            "MmsValue_getType": lambda _: "bool",
            "MmsValue_getBoolean": lambda _: True,
        }
    )
    _patch_iec(monkeypatch, fake)
    stack = _mms_client()
    with caplog.at_level("INFO", logger="runner"):
        assert stack._poll() is False
        assert stack._poll() is False
        peer_up = True
        assert stack._poll() is True
    assert [r.getMessage() for r in caplog.records] == [
        "mms peer failed",
        "mms peer recovered",
    ]
    assert stack._backend.read_point(PointRef("trip", "bool")) is True
    assert fake.names().count("MmsValue_delete") == 1


@pytest.mark.parametrize("failed_read", [1, 3, 20, (None, 3)])
def test_mms_client_reconnects_after_a_failed_read(
    monkeypatch: pytest.MonkeyPatch, failed_read: object
) -> None:
    """A read lost with the connection drops it, and the next cycle connects again.

    SWIG returns a failed read's error code alone (a peer restarted under an
    open connection), not a ``(None, error)`` pair.
    """
    reads = iter([failed_read, ("value", 0)])
    fake = _FakeIec(
        {
            "IedConnection_create": lambda: "conn",
            "IedConnection_connect": lambda *_: 0,
            "IedConnection_readObject": lambda *_: next(reads),
            "MmsValue_getType": lambda _: "bool",
            "MmsValue_getBoolean": lambda _: True,
        }
    )
    _patch_iec(monkeypatch, fake)
    stack = _mms_client()
    assert stack._poll() is False  # connects, then the poll read fails
    assert stack._connection is None
    assert "IedConnection_destroy" in fake.names()
    assert stack._poll() is True  # reconnects and reads
    assert stack._connection == "conn"
    assert fake.names().count("IedConnection_connect") == 2


def test_mms_client_writes_an_output_once_per_value(monkeypatch: pytest.MonkeyPatch) -> None:
    """An output point is written with its FC when its value changes, not every cycle."""
    fake = _FakeIec(
        {
            "IedConnection_create": lambda: "conn",
            "IedConnection_connect": lambda *_: 0,
            "IedConnection_readObject": lambda *_: ("value", 0),
            "IedConnection_writeObject": lambda *_: 0,
            "MmsValue_getType": lambda _: "float",
            "MmsValue_newFloat": lambda v: ("float", v),
        }
    )
    _patch_iec(monkeypatch, fake)
    memory = ProcessMemory()
    memory.write("limit", 2.5)
    stack = MmsClientStack(
        IpMedium("client", "127.0.0.1", 102),
        ProcessMemoryBackend(memory),
        {"limit": "mms:relayPROT/PTOC1.StrVal.setMag.f:output"},
    )
    assert stack._poll() is True
    assert stack._poll() is True
    writes = [args for name, args in fake.calls if name == "IedConnection_writeObject"]
    assert writes == [("conn", "relayPROT/PTOC1.StrVal.setMag.f", "SP", ("float", 2.5))]
    memory.write("limit", 3.0)
    stack._poll()
    assert len([n for n in fake.names() if n == "IedConnection_writeObject"]) == 2


def test_mms_parse_address_reads_reference_fc_and_direction() -> None:
    """FC and direction come in any order; input reads ST, output writes SP by default."""
    assert parse_mms_address("mms:relayPROT/XCBR1.Pos.stVal") == MmsPoint(
        "relayPROT/XCBR1.Pos.stVal", "ST", "input"
    )
    assert parse_mms_address("mms:relayPROT/MMXU1.TotW.mag.f:mx") == MmsPoint(
        "relayPROT/MMXU1.TotW.mag.f", "MX", "input"
    )
    assert parse_mms_address("mms:relayPROT/PTOC1.StrVal.setMag.f:output:CF") == MmsPoint(
        "relayPROT/PTOC1.StrVal.setMag.f", "CF", "output"
    )
    for bad in (
        "goose:0:bool",
        "mms:noslash",
        "mms:a/b:ZZ",
        "mms:a/b:ST:MX",
        "mms:a/b:input:output",
    ):
        with pytest.raises(ValueError):
            parse_mms_address(bad)


def test_icd_subscriber_resolves_its_points_from_the_publishers_model(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """The subscriber maps each reference to its data set position and type, from the model."""
    built: list[tuple[EthernetMedium, dict[str, str]]] = []

    class _RecordingGooseStack:
        def __init__(
            self, medium: EthernetMedium, backend: object, signals: dict[str, str]
        ) -> None:
            del backend
            built.append((medium, dict(signals)))

        def start(self) -> None:
            return None

        def stop(self) -> None:
            return None

    monkeypatch.setattr("runner.protocols.goose.GooseStack", _RecordingGooseStack)
    stack = GooseIcdStack(
        IcdMedium("subscriber", iface="eth1", model_config=str(_ICD_MODEL_CFG), gocb="gcbEvents"),
        ProcessMemoryBackend(ProcessMemory()),
        {"trip": f"goose_icd:{_ICD_REF}", "q2": "goose_icd:simpleIOGenericIO/GGIO1.SPCSO2.q"},
    )
    stack.start()
    assert stack.is_running
    medium, signals = built[0]
    assert (medium.gocbref, medium.appid, medium.dst_mac) == (
        "simpleIOGenericIO/LLN0$GO$gcbEvents",
        4096,
        "01:0c:cd:01:00:01",
    )
    assert signals == {"trip": "goose:0:bool", "q2": "goose:3:quality"}
    stack.stop()
    assert not stack.is_running
    missing = GooseIcdStack(
        IcdMedium("subscriber", iface="eth1", model_config=str(_ICD_MODEL_CFG), gocb="gcbEvents"),
        ProcessMemoryBackend(ProcessMemory()),
        {"x": "goose_icd:simpleIOGenericIO/GGIO1.AnIn1.mag.f"},
    )
    with pytest.raises(ValueError, match="not a single attribute"):
        missing.start()


def test_icd_publisher_releases_the_server_when_a_reference_has_an_unsupported_type(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """A reference of an unsupported MMS type stops and frees the server and model."""
    fake = _FakeIec(
        {
            "ConfigFileParser_createModelFromConfigFileEx": lambda _: "model",
            "IedServer_create": lambda _: "server",
            "IedServer_isRunning": lambda _: True,
            "IedModel_getModelNodeByObjectReference": lambda *_: "node",
            "toDataAttribute": lambda node: node,
            "MmsValue_getType": lambda _: "visible-string",
        }
    )
    monkeypatch.setattr("runner.protocols.goose.iec", fake)
    stack = GooseIcdStack(
        IcdMedium("publisher", iface="lo", model_config="model.cfg"),
        ProcessMemoryBackend(ProcessMemory()),
        {"trip": f"goose_icd:{_ICD_REF}"},
    )
    with pytest.raises(ValueError, match="unsupported MMS type"):
        stack.start()
    names = fake.names()
    assert {"IedServer_stop", "IedServer_destroy", "IedModel_destroy"} <= set(names)
    assert not stack.is_running


def test_goose_stack_rejects_a_negative_deadband() -> None:
    """A negative analog deadband fails construction."""
    with pytest.raises(ValueError, match="analog_deadband"):
        GooseStack(
            _goose_medium("publisher"),
            ProcessMemoryBackend(ProcessMemory()),
            {},
            analog_deadband=-1,
        )


class _StoppingTable:
    """An OpenPLC image table that refuses writes while its PLC is stopping."""

    def __init__(self) -> None:
        self.raw: dict[IecAddress, int] = {}
        self.stopping = False

    def read(self, address: IecAddress) -> int:
        return self.raw.get(address, 0)

    def write(self, address: IecAddress, raw: int) -> None:
        if self.stopping:
            raise OpenPLCError(f"write {address}: Journal write failed with code -1")
        self.raw[address] = raw


def test_subscriber_frame_callback_contains_a_refused_write(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """A frame the PLC refuses during a stop is dropped and logged once per streak, never raised.

    The callback runs on libiec61850's thread through a SWIG director: an
    escaping exception would terminate the process.
    """
    fake = _FakeIec(
        {
            "GooseSubscriber_getDataSetValues": lambda *_: "values",
            "MmsValue_getArraySize": lambda *_: 1,
            "MmsValue_getElement": lambda *_: "element",
            "MmsValue_getType": lambda _: "float",
            "MmsValue_toFloat": lambda *_: 8.5,
        }
    )
    monkeypatch.setattr("runner.protocols.goose.iec", fake)
    table = _StoppingTable()
    backend = OpenPLCBackend(table, {"level": "%ID0"})
    stack = GooseStack(_goose_medium("subscriber"), backend, {"level": "goose:0:real"})
    level = PointRef("level", "real")

    with caplog.at_level("INFO", logger="runner"):
        stack._on_frame("subscriber")
        assert backend.read_point(level) == 8.5
        table.stopping = True
        for _ in range(3):
            stack._on_frame("subscriber")
        table.stopping = False
        stack._on_frame("subscriber")
        table.stopping = True
        stack._on_frame("subscriber")
    failed, recovered = "goose frame failed", "goose frame recovered"
    assert [r.getMessage() for r in caplog.records] == [failed, recovered, failed]
    assert "Journal write failed" in caplog.records[0].__dict__["error"]


def test_subscriber_stop_releases_the_receiver_after_stopping_it(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """Stop stops the receiver (joining its thread) before destroying it, and forgets it."""
    fake = _FakeIec(
        {
            "GooseReceiver_create": lambda: "receiver",
            "GooseSubscriber_create": lambda *_: "subscriber",
        }
    )
    monkeypatch.setattr("runner.protocols.goose.iec", fake)
    stack = GooseStack(_goose_medium("subscriber"), ProcessMemoryBackend(ProcessMemory()), {})
    stack.start()
    assert stack.is_running
    stack.stop()
    names = fake.names()
    assert names.index("GooseReceiver_stop") < names.index("GooseReceiver_destroy")
    assert not stack.is_running


def test_status_types_encode_as_iec61850_bit_strings_and_utc_time(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """Dbpos is a big-endian 2-bit string, Quality a 13-bit one, a timestamp a UtcTime in ms."""
    fake = _FakeIec(
        {
            "MmsValue_newBitString": lambda size: ("bits", size),
            "MmsValue_newUtcTimeByMsTime": lambda ms: ("utc", ms),
            "MmsValue_getBitStringAsIntegerBigEndian": lambda _: 2,
            "MmsValue_getBitStringAsInteger": lambda _: 0x40,
            "MmsValue_getUtcTimeInMs": lambda _: 1_700_000_000_500,
        }
    )
    monkeypatch.setattr("runner.protocols.goose.iec", fake)
    assert _new_mms_value(2, "dbpos") == ("bits", 2)
    assert ("MmsValue_setBitStringFromIntegerBigEndian", (("bits", 2), 2)) in fake.calls
    assert _new_mms_value(0x40, "quality") == ("bits", 13)
    assert ("MmsValue_setBitStringFromInteger", (("bits", 13), 0x40)) in fake.calls
    assert _new_mms_value(1.5, "timestamp") == ("utc", 1500)
    assert _read_mms_value("v", "dbpos") == 2
    assert _read_mms_value("v", "quality") == 0x40
    assert _read_mms_value("v", "timestamp") == pytest.approx(1_700_000_000.5)


@pytest.mark.parametrize(
    ("mms_type", "size", "expected"),
    [("bit-string", 2, "dbpos"), ("bit-string", 13, "quality"), ("utc-time", 0, "timestamp")],
)
def test_mms_dtype_tells_status_types_apart(
    monkeypatch: pytest.MonkeyPatch, mms_type: str, size: int, expected: str
) -> None:
    """A bit-string's size tells a Dbpos from a Quality; a UtcTime is a timestamp."""
    fake = _FakeIec(
        {"MmsValue_getType": lambda _: mms_type, "MmsValue_getBitStringSize": lambda _: size}
    )
    monkeypatch.setattr("runner.protocols.goose.iec", fake)
    assert _mms_dtype("v") == expected


def test_parse_address_accepts_the_status_types() -> None:
    """dbpos, quality and timestamp are GOOSE address types like bool, real and int."""
    assert _parse_address("goose:1:dbpos") == (1, "dbpos")
    assert _parse_address("goose:2:quality") == (2, "quality")
    assert _parse_address("goose:3:timestamp") == (3, "timestamp")


def test_publisher_sends_the_configured_goid_and_conf_rev(monkeypatch: pytest.MonkeyPatch) -> None:
    """GoID defaults to the gocbref, as the standard's GoCB does; both are configurable."""
    for medium, go_id, conf_rev in (
        (_goose_medium("publisher"), _GOCBREF, 1),
        (
            EthernetMedium(
                "publisher",
                "lo",
                _DST_MAC,
                _APPID,
                _GOCBREF,
                _DATASET_REF,
                go_id="BAY1_TRIP",
                conf_rev=7,
            ),
            "BAY1_TRIP",
            7,
        ),
    ):
        fake = _FakeIec(
            {
                "CommParameters": SimpleNamespace,
                "GoosePublisher_createEx": lambda *_: "publisher",
                "GoosePublisher_publish": lambda *_: 0,
            }
        )
        monkeypatch.setattr("runner.protocols.goose.iec", fake)
        stack = GooseStack(medium, ProcessMemoryBackend(ProcessMemory()), {})
        stack.start()
        stack.stop()
        assert ("GoosePublisher_setGoID", ("publisher", go_id)) in fake.calls
        assert ("GoosePublisher_setConfRev", ("publisher", conf_rev)) in fake.calls


def test_icd_publisher_answers_identify_with_its_identity(monkeypatch: pytest.MonkeyPatch) -> None:
    """The MMS server's Identify answer is the configured identity, never libiec61850's own."""
    for identity, expected in (
        (None, ("Generic Automation", "IED-100", "1.0")),
        (MmsIdentity("Acme", "REL-5", "3.2"), ("Acme", "REL-5", "3.2")),
    ):
        fake = _FakeIec(
            {
                "ConfigFileParser_createModelFromConfigFileEx": lambda _: "model",
                "IedServer_create": lambda _: "server",
                "IedServer_isRunning": lambda _: False,
            }
        )
        monkeypatch.setattr("runner.protocols.goose.iec", fake)
        monkeypatch.setattr("runner.protocols.goose.wait_for_iface", lambda _: None)
        stack = GooseIcdStack(
            IcdMedium("publisher", iface="lo", model_config="model.cfg"),
            ProcessMemoryBackend(ProcessMemory()),
            {},
            identity=identity,
        )
        with pytest.raises(OSError, match="did not start on port"):
            stack.start()
        assert ("IedServer_setServerIdentity", ("server", *expected)) in fake.calls


@pytest.mark.parametrize(
    ("dtype", "value", "fitted", "fault"),
    [
        ("int", 2**31, 2**31 - 1, True),
        ("int", -(2**40), -(2**31), True),
        ("int", 7, 7, False),
        ("real", 1e39, math.inf, True),
        ("real", 1.5, 1.5, False),
        ("timestamp", -5.0, 0.0, True),
        ("timestamp", math.nan, 0.0, True),
        ("timestamp", 1_700_000_000.123, 1_700_000_000.123, False),
        ("bool", True, True, False),
        ("uint", -1, 0, True),
        ("uint", 2**32, 2**32 - 1, True),
        ("dbpos", 5, 3, True),
        ("dbpos", math.nan, 0, True),
        ("dbpos", 2, 2, False),
        ("quality", 0x2000, 0x1FFF, True),
        ("quality", math.inf, 0x1FFF, True),
    ],
)
def test_fit_value_stops_at_the_limit_of_its_type(
    dtype: GooseType, value: SignalValue, fitted: SignalValue, fault: bool
) -> None:
    """A value past its type is the limit and a fault, which the bindings would refuse."""
    held, reason = fit_value(value, dtype)
    assert held == fitted
    assert (reason is not None) is fault


def test_a_value_past_its_type_leaves_the_dataset_published(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """One value out of range goes out as its limit, logged once, with the rest of the dataset."""
    fake = _FakeIec({"GoosePublisher_publish": lambda *_: 0})
    monkeypatch.setattr("runner.protocols.goose.iec", fake)
    memory = ProcessMemory()
    memory.write("trip", True)
    memory.write("count", 2**31)
    stack = GooseStack(
        _goose_medium("publisher"),
        ProcessMemoryBackend(memory),
        {"trip": "goose:0:bool", "count": "goose:1:int"},
    )
    with caplog.at_level("INFO", logger="runner"):
        sent, _, _ = stack._publish_cycle(None, 0, 0.0, 0.0)
        stack._publish_cycle(sent, 4, 0.0, 1.0)
    assert sent == (True, 2**31 - 1)
    assert ("MmsValue_newIntegerFromInt32", (2**31 - 1,)) in fake.calls
    assert [(r.getMessage(), r.__dict__["point"]) for r in caplog.records] == [
        ("goose point failed", "count")
    ]


def test_mms_client_writes_an_unsigned_attribute_as_unsigned_and_nan_once(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """An IED refuses a signed value for an unsigned attribute; a steady NaN is no change."""
    fake = _FakeIec(
        {
            "IedConnection_create": lambda: "conn",
            "IedConnection_connect": lambda *_: 0,
            "IedConnection_readObject": _mms_reads({"LD/A.n": "unsigned", "LD/A.f": "float"}),
            "IedConnection_writeObject": lambda *_: 0,
            "MmsValue_getType": lambda value: value,
            "MmsValue_newUnsignedFromUint32": lambda v: ("uint32", v),
            "MmsValue_newFloat": lambda _: "nan",
        }
    )
    _patch_iec(monkeypatch, fake)
    memory = ProcessMemory()
    memory.write("n", 7)
    memory.write("f", math.nan)
    stack = MmsClientStack(
        IpMedium("client", "127.0.0.1", 102),
        ProcessMemoryBackend(memory),
        {"n": "mms:LD/A.n:output", "f": "mms:LD/A.f:output"},
    )
    assert stack._poll() is True
    assert stack._poll() is True
    writes = [args[3] for name, args in fake.calls if name == "IedConnection_writeObject"]
    assert writes == [("uint32", 7), "nan"]


def test_icd_publisher_updates_an_unsigned_attribute_as_unsigned(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """The library drops a signed value given to an unsigned attribute without an error."""
    fake = _FakeIec(
        {
            "IedModel_getModelNodeByObjectReference": lambda *_: "node",
            "toDataAttribute": lambda node: node,
            "IedServer_getAttributeValue": lambda *_: "unsigned",
            "MmsValue_getType": lambda value: value,
            "MmsValue_newUnsignedFromUint32": lambda v: ("uint32", v),
        }
    )
    monkeypatch.setattr("runner.protocols.goose.iec", fake)
    memory = ProcessMemory()
    memory.write("n", 7)
    stack = GooseIcdStack(
        IcdMedium("publisher", iface="lo", model_config="model.cfg"),
        ProcessMemoryBackend(memory),
        {"n": "goose_icd:LD/A.n"},
    )
    stack._nodes = stack._resolve_nodes("model", "server")
    stack._update_model()
    assert ("IedServer_updateAttributeValue", (None, "node", ("uint32", 7))) in fake.calls


def test_mms_client_writes_the_limit_of_the_type_once(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """A command past its type goes out as the limit; the warning lasts as long as the value."""
    fake = _FakeIec(
        {
            "IedConnection_create": lambda: "conn",
            "IedConnection_connect": lambda *_: 0,
            "IedConnection_readObject": lambda *_: ("int", 0),
            "IedConnection_writeObject": lambda *_: 0,
            "MmsValue_getType": lambda value: value,
            "MmsValue_newIntegerFromInt32": lambda v: ("int32", v),
        }
    )
    _patch_iec(monkeypatch, fake)
    memory = ProcessMemory()
    memory.write("limit", 2**40)
    stack = MmsClientStack(
        IpMedium("client", "127.0.0.1", 102),
        ProcessMemoryBackend(memory),
        {"limit": "mms:LD/A.setVal:output"},
    )
    with caplog.at_level("INFO", logger="runner"):
        for value in (2**40, 2**40, 5):
            memory.write("limit", value)
            assert stack._poll() is True
    writes = [args[3] for name, args in fake.calls if name == "IedConnection_writeObject"]
    assert writes == [("int32", 2**31 - 1), ("int32", 5)]
    assert [r.getMessage() for r in caplog.records] == ["mms point failed", "mms point recovered"]


def test_subscriber_logs_a_publisher_that_goes_silent_and_its_return(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """A stream is lost once its last frame's time allowed to live is over, with some grace."""
    now = 100.0
    monkeypatch.setattr("runner.protocols.goose.time", SimpleNamespace(monotonic=lambda: now))
    stack, memory = _subscriber_over(
        monkeypatch,
        {
            "GooseSubscriber_getDataSetValues": lambda *_: "values",
            "MmsValue_getArraySize": lambda *_: 1,
            "MmsValue_getElement": lambda *_: "element",
            "MmsValue_getType": lambda _: "bool",
            "MmsValue_getBoolean": lambda _: True,
        },
    )

    def logged_at(instant: float) -> list[str]:
        nonlocal now
        now = instant
        caplog.clear()
        stack._watch_publisher()
        return [r.getMessage() for r in caplog.records]

    with caplog.at_level("INFO", logger="runner"):
        stack._on_frame("subscriber")
        assert logged_at(102.9) == []
        assert logged_at(103.1) == ["goose peer failed"]
        assert caplog.records[0].__dict__["peer"] == _GOCBREF
        assert logged_at(200.0) == []
        assert memory.get("trip") is True
        stack._on_frame("subscriber")
        assert logged_at(200.1) == ["goose peer recovered"]


def test_subscriber_that_never_hears_its_publisher_says_so(
    monkeypatch: pytest.MonkeyPatch, caplog: pytest.LogCaptureFixture
) -> None:
    """A wrong APPID or MAC is not silent: the first frame is due within a heartbeat's life."""
    monkeypatch.setattr(GooseStack, "MAX_RETRANSMIT_MS", 1)
    monkeypatch.setattr("runner.protocols.goose._LIFE_GRACE_S", 0.0)
    monkeypatch.setattr("runner.protocols.goose._WATCH_INTERVAL_S", 0.01)
    stack, _ = _subscriber_over(monkeypatch, {})
    with caplog.at_level("INFO", logger="runner"):
        stack.start()
        try:
            assert _wait_until(lambda: bool(caplog.records))
        finally:
            stack.stop()
    assert [r.getMessage() for r in caplog.records] == ["goose peer failed"]
