"""GOOSE stack (IEC 61850): a publisher or subscriber over a positional dataset.

On the wire a GOOSE dataset is an ordered, unnamed list of typed values, so an
address is ``goose:<position>:<type>``: the 0-based slot both ends agree on, and
``bool``/``real``/``int``. Positions must be contiguous from 0. Roles are
``publisher`` and ``subscriber``.

A publisher samples its dataset every ``MIN_RETRANSMIT_MS`` and keeps a
heartbeat at ``MAX_RETRANSMIT_MS``. When a signal changes (beyond
``analog_deadband`` for a ``real``) it publishes at once with a new ``stNum``
and bursts from ``MIN_RETRANSMIT_MS``, doubling back to the heartbeat: the
schedule a ``stNum``/``sqNum`` spoofing attack targets. A subscriber is event-driven
through the library's ``GooseHandler`` director class, and logs a publisher it
no longer hears once the last frame's ``timeAllowedToLive`` is over. `GooseIcdStack` serves or
polls a real IEC 61850 model instead.

pyiec61850 is built with SWIG ``-threads`` (``iec61850/build.sh``), so a call
into libiec61850 releases the GIL while it joins its own threads.
"""

from __future__ import annotations

import logging
import math
import threading
import time
from collections.abc import Callable, Mapping
from dataclasses import dataclass
from typing import Literal, Protocol

try:
    import pyiec61850 as iec
except ImportError:  # pragma: no cover - exercised only where pyiec61850 is absent
    # Built only in the image; the pure address logic stays testable without it
    iec = None

from runner import medium
from runner.process_memory import SignalValue
from runner.protocols.backend import IoBackend, PointRef, SignalDType
from runner.protocols.base import (
    DEFAULT_INTERVAL,
    Faults,
    ProtocolStack,
    saturate,
    to_float32,
    wait_for_iface,
)
from runner.protocols.iec61850_model import parse_model

_logger = logging.getLogger(__name__)

#: A stack's role: a publisher sends a dataset; a subscriber receives one.
GooseRole = Literal["publisher", "subscriber"]

#: A GOOSE dataset member's type: a backend type, or one of IEC 61850's
#: status types: a double-point position (``dbpos``, a 2-bit bit-string,
#: 0 intermediate, 1 off, 2 on, 3 bad), a ``quality`` (a 13-bit bit-string)
#: or a ``timestamp`` (UtcTime, in seconds since the epoch).
#: An IED's attribute may also be a ``uint``, which reads as an ``int``.
GooseType = Literal["bool", "real", "int", "uint", "dbpos", "quality", "timestamp"]
_TYPES: tuple[GooseType, ...] = ("bool", "real", "int", "dbpos", "quality", "timestamp")
#: The backend type each GOOSE type is read and written as.
_BACKEND_TYPES: dict[GooseType, SignalDType] = {
    "bool": "bool",
    "real": "real",
    "int": "int",
    "uint": "int",
    "dbpos": "int",
    "quality": "int",
    "timestamp": "real",
}
#: The bit-string sizes of IEC 61850's Dbpos and Quality.
_DBPOS_BITS = 2
_QUALITY_BITS = 13
#: The range each integer type is encoded in.
_RANGES: dict[GooseType, tuple[int, int]] = {
    "int": (-(2**31), 2**31 - 1),
    "uint": (0, 2**32 - 1),
    "dbpos": (0, 2**_DBPOS_BITS - 1),
    "quality": (0, 2**_QUALITY_BITS - 1),
}
#: The last UtcTime in ms: its seconds are 32 bits.
_MAX_TIMESTAMP_MS = (2**32 - 1) * 1000
#: How often a subscriber checks that its publisher is still heard, in seconds.
_WATCH_INTERVAL_S = 1.0
#: How long past its time allowed to live a frame still counts, in seconds: right
#: after a change that time is 12 ms, less than a busy host may delay a frame.
_LIFE_GRACE_S = 1.0


@dataclass(frozen=True)
class EthernetMedium:
    """A GOOSE transport endpoint: the local interface, role, and GoCB identity.

    ``dst_mac`` is the destination multicast MAC as ``"xx:xx:xx:xx:xx:xx"``;
    ``appid`` is the GOOSE APPID; ``gocbref``/``dataset_ref`` are the GoCB and
    dataset reference strings a publisher and its subscribers must share to be
    the same GOOSE instance. ``vlan_id``/``vlan_priority`` fill the 802.1Q tag
    a publisher puts on every frame (VLAN 0 is a priority-only tag).
    ``go_id`` is the GoCB's GoID a publisher sends (empty: the gocbref, the
    standard's default value) and ``conf_rev`` its configuration revision.
    """

    role: GooseRole
    iface: str
    dst_mac: str
    appid: int
    gocbref: str
    dataset_ref: str
    vlan_id: int = 0
    vlan_priority: int = 4
    go_id: str = ""
    conf_rev: int = 1


def _parse_address(address: str) -> tuple[int, GooseType]:
    """Parse a ``goose:<position>:<type>`` address into dataset position and type.

    Raises:
        ValueError: if the address is not a supported goose address.
    """
    parts = address.split(":")
    if len(parts) != 3 or parts[0] != "goose" or parts[2] not in _TYPES:
        raise ValueError(
            f"unsupported goose address {address!r} "
            f"(want goose:<position>:<type>, type one of {_TYPES})"
        )
    try:
        position = int(parts[1])
    except ValueError as error:
        raise ValueError(f"unsupported goose address {address!r}: invalid position") from error
    if position < 0:
        raise ValueError(f"unsupported goose address {address!r}: position must not be negative")
    return position, parts[2]


def _changed(
    current: tuple[SignalValue, ...],
    last: tuple[SignalValue, ...],
    dtypes: tuple[GooseType, ...],
    analog_deadband: float,
) -> bool:
    """Whether the dataset changed enough to warrant a retransmission burst.

    A ``bool``/``int`` position (a status, not a measurement) changes on any
    difference, matching a real IED: GOOSE exists to report discrete state
    transitions. A ``real`` position only counts as changed once it moves by
    more than ``analog_deadband`` from ``last`` -- without this, a
    continuously-drifting analog (a live plant simulation, not a static bench
    value) would differ from its last snapshot on every tick by floating-point
    noise alone, so the publisher would never settle into its heartbeat and
    would burst on ``stNum`` forever instead of on real events. NaN is beyond
    any deadband from a number.
    """
    for cur, prev, dtype in zip(current, last, dtypes, strict=True):
        if dtype == "real":
            if math.isnan(cur) != math.isnan(prev) or abs(cur - prev) > analog_deadband:
                return True
        elif cur != prev:
            return True
    return False


def _create_publisher_retry(comm_params: object, iface: str) -> object:
    """Build a GoosePublisher on iface, retrying a transient ``None`` result.

    ``GoosePublisher_createEx`` can return ``None`` for an interface that
    exists but is not ready, and every later call would dereference it in C
    (a segfault, not an exception).

    Raises:
        OSError: if the result is still ``None`` once the deadline passes.
    """
    deadline = time.monotonic() + medium.CONNECT_DEADLINE_S
    while True:
        # Tagged like a relay or libiec61850's own GoCB: Linux moves the tag
        # out of the frame before a receiver's raw socket, so it still matches.
        publisher = iec.GoosePublisher_createEx(comm_params, iface, True)
        if publisher is not None:
            return publisher
        if time.monotonic() >= deadline:
            raise OSError(f"GoosePublisher_createEx kept returning None for interface {iface!r}")
        time.sleep(medium.CONNECT_INTERVAL_S)


def _mac_octets(mac: str) -> list[int]:
    """Parse ``"xx:xx:xx:xx:xx:xx"`` into six integers.

    Raises:
        ValueError: if mac is not six colon-separated hex octets.
    """
    octets = mac.split(":")
    if len(octets) != 6:
        raise ValueError(f"invalid MAC address {mac!r} (want six colon-separated octets)")
    try:
        return [int(octet, 16) for octet in octets]
    except ValueError as error:
        raise ValueError(f"invalid MAC address {mac!r}") from error


def fit_value(value: SignalValue, dtype: GooseType) -> tuple[SignalValue, str | None]:
    """Return value within what dtype encodes, and why it had to change, None if it did not.

    The bindings refuse a value out of range, and with it the whole frame.
    """
    fitted, saturated = value, False
    if dtype == "real":
        fitted, saturated = to_float32(value)
    elif dtype in _RANGES:
        fitted, saturated = saturate(value, *_RANGES[dtype])
    elif dtype == "timestamp" and not 0 <= value * 1000 <= _MAX_TIMESTAMP_MS:
        fitted, saturated = saturate(value * 1000, 0, _MAX_TIMESTAMP_MS)[0] / 1000, True
    return fitted, f"value saturated to {dtype}" if saturated else None


def _new_mms_value(value: SignalValue, dtype: GooseType) -> object:
    """Build an MmsValue of dtype from a backend value within its range (see `fit_value`)."""
    if dtype == "bool":
        return iec.MmsValue_newBoolean(bool(value))
    if dtype == "real":
        return iec.MmsValue_newFloat(float(value))
    if dtype == "dbpos":
        # Dbpos is big-endian in its two bits, as libiec61850's Dbpos_toMmsValue
        bits = iec.MmsValue_newBitString(_DBPOS_BITS)
        iec.MmsValue_setBitStringFromIntegerBigEndian(bits, int(value))
        return bits
    if dtype == "quality":
        bits = iec.MmsValue_newBitString(_QUALITY_BITS)
        iec.MmsValue_setBitStringFromInteger(bits, int(value))
        return bits
    if dtype == "timestamp":
        return iec.MmsValue_newUtcTimeByMsTime(round(float(value) * 1000))
    if dtype == "uint":
        return iec.MmsValue_newUnsignedFromUint32(int(value))
    return iec.MmsValue_newIntegerFromInt32(int(value))


def _mms_matches(mms_value: object, dtype: GooseType) -> bool:
    """Whether an MmsValue's runtime type is the one dtype reads.

    The ``MmsValue_get``/``to`` accessors do not check the type: a boolean read
    of a bit-string returns a union field, a float read of an integer returns 0.
    """
    try:
        return _mms_dtype(mms_value) == dtype
    except ValueError:
        return False


def _read_mms_value(mms_value: object, dtype: GooseType) -> SignalValue:
    """Read an MmsValue of dtype into a backend value."""
    if dtype == "bool":
        return bool(iec.MmsValue_getBoolean(mms_value))
    if dtype == "real":
        return float(iec.MmsValue_toFloat(mms_value))
    if dtype == "dbpos":
        return int(iec.MmsValue_getBitStringAsIntegerBigEndian(mms_value))
    if dtype == "quality":
        return int(iec.MmsValue_getBitStringAsInteger(mms_value))
    if dtype == "timestamp":
        return int(iec.MmsValue_getUtcTimeInMs(mms_value)) / 1000
    return int(iec.MmsValue_toInt64(mms_value))


class _Disownable(Protocol):
    """A SWIG director object whose C++ ownership can be released to the caller."""

    def __disown__(self) -> None:
        """Release Python's ownership; the C++ side takes responsibility for freeing it."""


def _build_subscriber_handler(on_receive: Callable[[object], None]) -> _Disownable:
    """Build a `pyiec61850.GooseHandler` subclass wrapping on_receive(subscriber).

    Defined here rather than at module level because `iec.GooseHandler` does
    not exist when `pyiec61850` is absent, and the module must still import.
    """

    class _SubscriberHandler(iec.GooseHandler):  # type: ignore[misc] # iec is Any when pyiec61850 is absent
        def __init__(self) -> None:
            super().__init__()
            self._on_receive = on_receive

        def trigger(self) -> None:
            """Invoke on_receive with the subscriber handle the frame arrived on."""
            self._on_receive(self._libiec61850_goose_subscriber)

    return _SubscriberHandler()


class GooseStack(ProtocolStack):
    """A GOOSE stack: publish a dataset with real retransmission timing, or subscribe to one."""

    #: timeAllowedToLive is this many times the interval to the next frame, as
    #: libiec61850's own GoCB sets it (mms_goose.c), so a receiver never
    #: expires a stream between two scheduled frames.
    TAL_FACTOR = 3
    #: The retransmit interval right after a change, doubling up to the heartbeat.
    MIN_RETRANSMIT_MS = 4
    #: The heartbeat: the retransmit interval of an unchanged dataset.
    MAX_RETRANSMIT_MS = 5000
    #: A `real` position must move by more than this to count as changed.
    #: Zero (the default) is exact equality -- unsurprising for a `bool`/`int`
    #: status dataset (the common GOOSE case), but a dataset that also carries
    #: a continuously-drifting analog should set this above the simulation's
    #: own noise floor; see `_changed`.
    DEFAULT_ANALOG_DEADBAND = 0.0

    def __init__(
        self,
        medium: EthernetMedium,
        backend: IoBackend,
        signals: Mapping[str, str],
        *,
        analog_deadband: float = DEFAULT_ANALOG_DEADBAND,
    ) -> None:
        """Wire the stack to its endpoint, backend, and signal-to-address map.

        Raises:
            ValueError: if a signal's address or ``dst_mac`` is invalid, the
                dataset's positions are not contiguous from 0, ``analog_deadband``
                is negative, or the VLAN id or priority is outside 802.1Q.
        """
        if not analog_deadband >= 0:
            raise ValueError(f"analog_deadband must be zero or positive, got {analog_deadband}")
        self._medium = medium
        self._dst_mac = _mac_octets(medium.dst_mac)
        self._backend = backend
        self._points: list[tuple[str, int, GooseType]] = sorted(
            ((name, *_parse_address(addr)) for name, addr in signals.items()),
            key=lambda point: point[1],
        )
        self._dtypes = tuple(dtype for _, _, dtype in self._points)
        self._analog_deadband = analog_deadband
        self._publisher: object | None = None
        self._receiver: object | None = None
        self._subscriber_wrapper: object | None = None
        self._handler: _Disownable | None = None
        self._faults = Faults("goose")
        # Subscriber: when the last frame heard stops being valid, on the monotonic clock.
        self._alive_until = 0.0
        self._stop = threading.Event()
        self._thread: threading.Thread | None = None

    def start(self) -> None:
        """Begin publishing or subscribing; idempotent."""
        if self.is_running:
            return
        if self._medium.role == "publisher":
            self._start_publisher()
        else:
            self._start_subscriber()

    def _start_publisher(self) -> None:
        """Open the publisher on the medium's interface and start the publish loop."""
        wait_for_iface(self._medium.iface)
        comm_params = iec.CommParameters()
        iec.CommParameters_setDstAddress(comm_params, *self._dst_mac)
        comm_params.appId = self._medium.appid
        comm_params.vlanId = self._medium.vlan_id
        comm_params.vlanPriority = self._medium.vlan_priority
        publisher = _create_publisher_retry(comm_params, self._medium.iface)
        iec.GoosePublisher_setGoCbRef(publisher, self._medium.gocbref)
        iec.GoosePublisher_setDataSetRef(publisher, self._medium.dataset_ref)
        iec.GoosePublisher_setGoID(publisher, self._medium.go_id or self._medium.gocbref)
        iec.GoosePublisher_setConfRev(publisher, self._medium.conf_rev)
        self._publisher = publisher
        self._stop.clear()
        self._thread = threading.Thread(target=self._publish_loop, daemon=True)
        self._thread.start()

    def _snapshot(self) -> tuple[SignalValue, ...]:
        """Read the current value of every mapped signal, in dataset order, as it is encoded."""
        values: list[SignalValue] = []
        for name, _, dtype in self._points:
            value = self._backend.read_point(PointRef(name, _BACKEND_TYPES[dtype]))
            fitted, fault = fit_value(value, dtype)
            self._faults.report(name, fault)
            values.append(fitted)
        return tuple(values)

    def _publish(self, values: tuple[SignalValue, ...], next_ms: int) -> None:
        """Send one frame of values, announcing the next one within ``next_ms``.

        timeAllowedToLive is set from ``next_ms`` before the frame is encoded,
        so it always covers the gap until the next scheduled frame.

        Raises:
            RuntimeError: if the library refuses the frame (the dataset does not
                fit one frame).
        """
        iec.GoosePublisher_setTimeAllowedToLive(self._publisher, next_ms * self.TAL_FACTOR)
        dataset = iec.LinkedList_create()
        mms_values = [
            _new_mms_value(value, dtype)
            for value, (_, _, dtype) in zip(values, self._points, strict=True)
        ]
        try:
            for mms_value in mms_values:
                iec.LinkedList_add(dataset, mms_value)
            if iec.GoosePublisher_publish(self._publisher, dataset) != 0:
                raise RuntimeError("GoosePublisher_publish refused the frame: dataset too large")
        finally:
            # LinkedList_destroy frees each element with a bare C free(), which
            # corrupts an MmsValue (a nested structure, not a flat allocation);
            # LinkedList_destroyDeep needs a C function pointer for its value
            # deleter, which pyiec61850 has no way to hand from Python either.
            # destroyStatic frees only the list nodes; the values are freed
            # explicitly below.
            iec.LinkedList_destroyStatic(dataset)
            for mms_value in mms_values:
                iec.MmsValue_delete(mms_value)

    def _publish_loop(self) -> None:
        """Sample the dataset every ``MIN_RETRANSMIT_MS`` and publish per `_publish_cycle`.

        Sampling at the burst interval, not at the retransmit schedule, sends a
        change within one sample even while the heartbeat is 5 s long. A cycle
        that raises is retried at the heartbeat, so one bad value never kills
        the publisher; a failing streak is logged when it starts and ends.
        """
        last: tuple[SignalValue, ...] | None = None
        retransmit_ms = 0
        due_ms = 0.0
        wait_s = 0.0
        while not self._stop.wait(wait_s):
            wait_s = self.MIN_RETRANSMIT_MS / 1000
            now_ms = time.monotonic() * 1000
            try:
                last, retransmit_ms, due_ms = self._publish_cycle(
                    last, retransmit_ms, due_ms, now_ms
                )
            except Exception as error:
                self._faults.report(self._medium.gocbref, repr(error), kind="publish")
                # Sleeping through the heartbeat, not one sample, is the retry.
                wait_s = self.MAX_RETRANSMIT_MS / 1000
                retransmit_ms, due_ms = self.MAX_RETRANSMIT_MS, now_ms + self.MAX_RETRANSMIT_MS
                continue
            self._faults.report(self._medium.gocbref, None, kind="publish")

    def _publish_cycle(
        self,
        last: tuple[SignalValue, ...] | None,
        retransmit_ms: int,
        due_ms: float,
        now_ms: float,
    ) -> tuple[tuple[SignalValue, ...], int, float]:
        """Publish if the dataset changed or a retransmit is due at ``now_ms``.

        Returns the dataset last sent, the current retransmit interval, and when
        the next retransmit is due: a change goes out at once with a new
        ``stNum`` and restarts the burst at ``MIN_RETRANSMIT_MS``; an unchanged
        dataset is resent when due, the interval doubling up to the heartbeat.
        """
        current = self._snapshot()
        if last is None:
            self._publish(current, self.MAX_RETRANSMIT_MS)
            return current, self.MAX_RETRANSMIT_MS, now_ms + self.MAX_RETRANSMIT_MS
        if _changed(current, last, self._dtypes, self._analog_deadband):
            iec.GoosePublisher_increaseStNum(self._publisher)
            self._publish(current, self.MIN_RETRANSMIT_MS)
            return current, self.MIN_RETRANSMIT_MS, now_ms + self.MIN_RETRANSMIT_MS
        if now_ms < due_ms:
            return last, retransmit_ms, due_ms
        retransmit_ms = min(retransmit_ms * 2, self.MAX_RETRANSMIT_MS)
        self._publish(last, retransmit_ms)
        return last, retransmit_ms, now_ms + retransmit_ms

    def _start_subscriber(self) -> None:
        """Register the subscriber on a receiver for the medium's interface and start it."""
        wait_for_iface(self._medium.iface)
        receiver = iec.GooseReceiver_create()
        subscriber = iec.GooseSubscriber_create(self._medium.gocbref, None)
        try:
            self._subscribe(receiver, subscriber)
        except BaseException:
            # Not yet handed to the receiver, so each is destroyed on its own.
            iec.GooseSubscriber_destroy(subscriber)
            iec.GooseReceiver_destroy(receiver)
            raise
        iec.GooseReceiver_addSubscriber(receiver, subscriber)
        # The first frame is due within the longest life one of our publishers announces
        self._extend_life(self.MAX_RETRANSMIT_MS * self.TAL_FACTOR)
        iec.GooseReceiver_start(receiver)
        self._receiver = receiver
        self._start_worker(_WATCH_INTERVAL_S, self._watch_publisher)

    def _extend_life(self, life_ms: int) -> None:
        """Expect the next frame within ``life_ms`` from now."""
        self._alive_until = time.monotonic() + life_ms / 1000 + _LIFE_GRACE_S

    def _watch_publisher(self) -> None:
        """Report whether the publisher is still heard; its last values stay either way."""
        silent = time.monotonic() > self._alive_until
        self._faults.report(
            self._medium.gocbref,
            "no frame within the time allowed to live" if silent else None,
            kind="peer",
        )

    def _subscribe(self, receiver: object, subscriber: object) -> None:
        """Configure the receiver and subscriber and register the frame handler.

        Raises:
            OSError: if the subscription is refused.
        """
        iec.GooseReceiver_setInterfaceId(receiver, self._medium.iface)
        # Without an explicit destination MAC/APPID, the subscriber's own
        # match check against a received frame never passes -- confirmed with
        # a live test: the frame reaches the socket's recvfrom() either way,
        # but no GOOSE event fires unless these are set (matching the
        # library's own goose_subscriber_example.c).
        iec.GooseSubscriber_setDstMac(subscriber, *self._dst_mac)
        iec.GooseSubscriber_setAppId(subscriber, self._medium.appid)

        handler = _build_subscriber_handler(self._on_frame)
        # Ownership passes to the C++ EventSubscriber below, which `delete`s it
        # on unsubscribe; without disowning, Python's GC would double-free it.
        handler.__disown__()
        wrapper = iec.GooseSubscriberForPython()
        wrapper.setLibiec61850GooseSubscriber(subscriber)
        wrapper.setEventHandler(handler)
        # The listener is set before the receiver gets the subscriber, as in
        # the library's goose_subscriber_example.c.
        if not wrapper.subscribe():
            raise OSError(f"failed to subscribe to goose control block {self._medium.gocbref!r}")
        self._subscriber_wrapper = wrapper
        self._handler = handler

    def _on_frame(self, subscriber: object) -> None:
        """Deliver a received frame, logging a failure instead of raising.

        This runs on libiec61850's receiver thread through a SWIG director, which
        turns an escaping exception into a C++ one that terminates the process.
        """
        fault: str | None = None
        try:
            self._extend_life(iec.GooseSubscriber_getTimeAllowedToLive(subscriber))
            self._deliver_frame(subscriber)
        except Exception as error:
            fault = repr(error)
        self._faults.report(self._medium.gocbref, fault, kind="frame")

    def _deliver_frame(self, subscriber: object) -> None:
        """Decode a received frame's dataset by position and write it to the backend.

        A position the frame lacks, or holding a value of another type than the
        address declares, is skipped rather than misread.
        """
        values = iec.GooseSubscriber_getDataSetValues(subscriber)
        size = iec.MmsValue_getArraySize(values)
        for name, position, dtype in self._points:
            if position >= size:
                self._faults.report(
                    name, f"frame has {size} values, position {position} is missing"
                )
                continue
            element = iec.MmsValue_getElement(values, position)
            if not _mms_matches(element, dtype):
                self._faults.report(name, f"position {position} does not hold a {dtype}")
                continue
            self._faults.report(name, None)
            self._backend.write_point(
                PointRef(name, _BACKEND_TYPES[dtype]), _read_mms_value(element, dtype)
            )

    def stop(self) -> None:
        """Stop publishing or subscribing and release the transport; safe when stopped."""
        self._stop_worker()
        self._stop.set()
        if self._thread is not None:
            self._thread.join()
            self._thread = None
        if self._publisher is not None:
            iec.GoosePublisher_destroy(self._publisher)
            self._publisher = None
        if self._receiver is not None:
            # This joins the receiver thread, which may be waiting for the GIL to
            # run _on_frame: the bindings are built with SWIG -threads, so the
            # call releases the GIL instead of deadlocking.
            iec.GooseReceiver_stop(self._receiver)
            iec.GooseReceiver_destroy(self._receiver)
            self._receiver = None
        self._subscriber_wrapper = None
        self._handler = None

    @property
    def is_running(self) -> bool:
        """Whether the stack is currently publishing or subscribing."""
        return self._thread is not None or self._receiver is not None


@dataclass(frozen=True)
class IcdMedium:
    """A GOOSE-ICD endpoint: a real model served, or a peer's model subscribed to.

    A publisher serves ``model_config`` (a ``.cfg`` generated offline from a
    real ``.icd``/``.cid``) on the MMS ``port`` and publishes its GOOSE over
    ``iface``. A subscriber reads the publisher's ``model_config`` to learn
    what control block ``gocb`` sends (data set, APPID, MAC, VLAN, member
    types) and receives it over ``iface``, as an IED configured from the
    other's CID does. The IED-to-SCADA polling path is the ``mms`` protocol.
    """

    role: GooseRole
    iface: str
    model_config: str
    port: int = 102
    gocb: str = ""


@dataclass(frozen=True)
class MmsIdentity:
    """What an IED's MMS server answers to an Identify request.

    libiec61850 answers with its own name by default, which no field device
    does; the default here is a generic IED's.
    """

    vendor_name: str = "Generic Automation"
    model_name: str = "IED-100"
    revision: str = "1.0"


def _parse_icd_address(address: str) -> str:
    """Parse a ``goose_icd:<object-reference>`` address into its reference.

    Raises:
        ValueError: if the address is not a supported goose_icd address.
    """
    prefix, sep, ref = address.partition(":")
    if prefix != "goose_icd" or not sep or not ref.strip():
        raise ValueError(
            f"unsupported goose_icd address {address!r} (want goose_icd:<object-reference>)"
        )
    return ref


def _mms_dtype(mms_value: object) -> GooseType:
    """Map an MmsValue's own runtime type to the closest GOOSE type.

    A goose_icd address carries no declared type the way a positional GOOSE
    address does (``goose:0:bool``): an object reference alone does not say
    what it points at, only the loaded model or a live read does, so the
    type is discovered here instead of parsed from the address.

    Raises:
        ValueError: if the underlying MMS type has no GOOSE type equivalent.
    """
    mms_type = iec.MmsValue_getType(mms_value)
    if mms_type == iec.MMS_BOOLEAN:
        return "bool"
    if mms_type == iec.MMS_FLOAT:
        return "real"
    if mms_type in (iec.MMS_INTEGER, iec.MMS_UNSIGNED):
        return "int"
    if mms_type == iec.MMS_BIT_STRING:
        size = iec.MmsValue_getBitStringSize(mms_value)
        if size == _DBPOS_BITS:
            return "dbpos"
        if size == _QUALITY_BITS:
            return "quality"
    if mms_type == iec.MMS_UTC_TIME:
        return "timestamp"
    raise ValueError(f"unsupported MMS type {mms_type!r} for a goose_icd point")


def attribute_dtype(mms_value: object) -> GooseType:
    """Return the type to write an IED's attribute as, from its current value.

    Raises:
        ValueError: if the underlying MMS type has no GOOSE type equivalent.
    """
    # An unsigned attribute takes no signed value
    if iec.MmsValue_getType(mms_value) == iec.MMS_UNSIGNED:
        return "uint"
    return _mms_dtype(mms_value)


class GooseIcdStack(ProtocolStack):
    """A GOOSE stack backed by a real IEC 61850 model loaded from a ``.cfg``.

    A publisher serves the model with ``IedServer`` and publishes its GOOSE
    control block; every interval it writes the node's values into the model,
    and the library sends what changed and the heartbeats. A subscriber resolves the
    publisher's control block from its model and receives its GOOSE with a
    positional subscriber, each signal at its reference's data set position
    and type; a reference the data set does not carry as one attribute is an
    error at start.
    """

    def __init__(
        self,
        medium: IcdMedium,
        backend: IoBackend,
        signals: Mapping[str, str],
        *,
        interval: float = DEFAULT_INTERVAL,
        identity: MmsIdentity | None = None,
    ) -> None:
        """Wire the stack to its endpoint, backend, signal-to-reference map and MMS identity.

        A publisher updates its model every ``interval`` seconds.

        Raises:
            ValueError: if a signal's address is invalid.
        """
        self._medium = medium
        self._interval = interval
        self._identity = identity or MmsIdentity()
        self._backend = backend
        self._faults = Faults("goose")
        self._refs: dict[str, str] = {
            name: _parse_icd_address(addr) for name, addr in signals.items()
        }
        self._model: object | None = None
        self._server: object | None = None
        self._nodes: dict[str, tuple[object, GooseType]] = {}
        self._subscriber: GooseStack | None = None

    def start(self) -> None:
        """Begin serving a model over GOOSE/MMS, or subscribing to one; idempotent."""
        if self.is_running:
            return
        if self._medium.role == "publisher":
            self._start_publisher()
        else:
            self._start_subscriber()

    def _start_publisher(self) -> None:
        """Load the model, serve it on the MMS port, and start the publish tick.

        Raises:
            OSError: if the model does not load or the server does not start.
            ValueError: if a mapped reference is not in the model or has an
                unsupported type.
        """
        wait_for_iface(self._medium.iface)
        model = iec.ConfigFileParser_createModelFromConfigFileEx(self._medium.model_config)
        if model is None:
            raise OSError(f"failed to load model config {self._medium.model_config!r}")
        server = iec.IedServer_create(model)
        iec.IedServer_setGooseInterfaceId(server, self._medium.iface)
        identity = self._identity
        iec.IedServer_setServerIdentity(
            server, identity.vendor_name, identity.model_name, identity.revision
        )
        # Force a false-to-true GoEna transition regardless of the .cfg's own
        # starting value: the library publishes only after seeing one.
        iec.IedServer_disableGoosePublishing(server)
        iec.IedServer_enableGoosePublishing(server)
        iec.IedServer_start(server, self._medium.port)
        # IedServer_start returns nothing: a port that cannot be bound leaves
        # the server stopped, and only isRunning tells.
        if not iec.IedServer_isRunning(server):
            iec.IedServer_destroy(server)
            iec.IedModel_destroy(model)
            raise OSError(
                f"IEC 61850 server did not start on port {self._medium.port} "
                "(port in use, or binding it is not permitted)"
            )
        try:
            nodes = self._resolve_nodes(model, server)
        except BaseException:
            iec.IedServer_stop(server)
            iec.IedServer_destroy(server)
            iec.IedModel_destroy(model)
            raise
        self._model = model
        self._server = server
        self._nodes = nodes
        self._start_worker(self._interval, self._update_model)

    def _resolve_nodes(self, model: object, server: object) -> dict[str, tuple[object, GooseType]]:
        """Find each mapped reference's data attribute in the model, with its type.

        Raises:
            ValueError: if a reference is not in the model or has an
                unsupported type.
        """
        nodes: dict[str, tuple[object, GooseType]] = {}
        for name, ref in self._refs.items():
            raw_node = iec.IedModel_getModelNodeByObjectReference(model, ref)
            if raw_node is None:
                raise ValueError(
                    f"object reference {ref!r} not found in model {self._medium.model_config!r}"
                )
            node = iec.toDataAttribute(raw_node)
            nodes[name] = (node, attribute_dtype(iec.IedServer_getAttributeValue(server, node)))
        return nodes

    def _update_model(self) -> None:
        """Write every mapped signal into the model.

        The library does the rest on its server's thread: it publishes a
        change, with its ``stNum``, ``sqNum`` and burst, and the heartbeats.
        """
        iec.IedServer_lockDataModel(self._server)
        try:
            for name, (node, dtype) in self._nodes.items():
                value = self._backend.read_point(PointRef(name, _BACKEND_TYPES[dtype]))
                fitted, fault = fit_value(value, dtype)
                self._faults.report(name, fault)
                mms_value = _new_mms_value(fitted, dtype)
                try:
                    iec.IedServer_updateAttributeValue(self._server, node, mms_value)
                finally:
                    iec.MmsValue_delete(mms_value)
        finally:
            iec.IedServer_unlockDataModel(self._server)

    def _start_subscriber(self) -> None:
        """Resolve the publisher's control block from its model and start receiving it.

        Raises:
            OSError: if the model cannot be read.
            ValueError: if the model, the control block or a reference is
                unusable.
        """
        with open(self._medium.model_config, encoding="utf-8") as model_file:
            subscription = parse_model(model_file.read()).subscription(self._medium.gocb)
        positions = {ref: (i, dtype) for i, (ref, dtype) in enumerate(subscription.members)}
        signals: dict[str, str] = {}
        for name, ref in self._refs.items():
            position, dtype = positions.get(ref, (-1, None))
            if dtype is None:
                raise ValueError(
                    f"object reference {ref!r} is not a single attribute of "
                    f"{subscription.dataset_ref!r}"
                )
            signals[name] = f"goose:{position}:{dtype}"
        medium = EthernetMedium(
            role="subscriber",
            iface=self._medium.iface,
            dst_mac=subscription.dst_mac,
            appid=subscription.appid,
            gocbref=subscription.gocbref,
            dataset_ref=subscription.dataset_ref,
            vlan_id=subscription.vlan_id,
            vlan_priority=subscription.vlan_priority,
        )
        subscriber = GooseStack(medium, self._backend, signals)
        subscriber.start()
        self._subscriber = subscriber

    def stop(self) -> None:
        """Stop serving or subscribing and release the transport; safe when stopped."""
        self._stop_worker()
        if self._server is not None:
            iec.IedServer_stop(self._server)
            iec.IedServer_destroy(self._server)
            self._server = None
        if self._model is not None:
            iec.IedModel_destroy(self._model)
            self._model = None
        self._nodes = {}
        if self._subscriber is not None:
            self._subscriber.stop()
            self._subscriber = None

    @property
    def is_running(self) -> bool:
        """Whether the stack is currently serving a model or subscribing to one."""
        return super().is_running or self._subscriber is not None
