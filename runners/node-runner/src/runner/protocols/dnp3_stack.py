"""DNP3 stack: a dnp3py outstation or master on the IoBackend seam, over TCP.

An address is ``<group>:<index>`` followed, in any order, by a direction
(``input``, the default, or ``output``) and, for an analog point, a scale:
``bi`` binary input, ``bo`` binary output, ``ai`` analog input, ``ao``
analog output, ``counter``. Analogs travel as 32-bit integers (g30v1,
g40v1), as many real outstations send them, carrying ``raw * scale``.

An outstation serves ``input`` points from the backend, raising events
(binary inputs in class 1, analogs in class 2, counters in class 3); a
``bo``/``ao`` ``output`` point also accepts the master's commands (CROB,
analog output block), which write the backend, while its status follows the
backend. A master polls the outstation (an integrity poll on connecting and
every ``integrity_interval``, a class 1/2/3 event poll every interval, with an
integrity poll when the outstation says it dropped events) into its ``input``
points, and commands its ``bo``/``ao`` ``output`` points when their value
changes, by direct operate or select-before-operate; a refused command goes out
again at the next poll.
"""

from __future__ import annotations

import asyncio
import logging
import math
import time
from collections.abc import Mapping
from dataclasses import dataclass
from typing import Any, cast

from dnp3.core.enums import CommandStatus, ControlCode, OperationType, TripCloseCode
from dnp3.core.flags import IIN, AnalogQuality, BinaryQuality, CounterQuality
from dnp3.database import (
    AnalogInputConfig,
    AnalogOutputConfig,
    BinaryInputConfig,
    BinaryOutputConfig,
    CounterConfig,
    Database,
    DatabaseConfig,
    EventClass,
)
from dnp3.master import CommandBuilder, Master, MasterConfig, MasterTcpRunner
from dnp3.master.handler import AnalogValue, BinaryValue, CounterValue, ResponseInfo
from dnp3.outstation import CommandResult, Outstation, OutstationConfig, OutstationTcpRunner
from dnp3.transport_io.channel import ChannelError

from runner.process_memory import SignalValue
from runner.protocols.backend import IoBackend, PointRef, SignalDType
from runner.protocols.base import (
    DEFAULT_DIRECTION,
    DEFAULT_INTERVAL,
    DIRECTIONS,
    LOOP_TIMEOUT,
    EventLoopThread,
    Faults,
    ProtocolStack,
    saturate,
)

_logger = logging.getLogger(__name__)

#: Each point group's backend type, and whether a master may command it.
_GROUPS: dict[str, tuple[SignalDType, bool]] = {
    "bi": ("bool", False),
    "bo": ("bool", True),
    "ai": ("real", False),
    "ao": ("real", True),
    "counter": ("int", False),
}
#: The groups whose values are numbers a scale applies to.
_ANALOG = frozenset({"ai", "ao"})
#: The event class each group's points report in, the common outstation layout.
_EVENT_CLASS = {
    "bi": EventClass.CLASS_1,
    "bo": EventClass.CLASS_1,
    "ai": EventClass.CLASS_2,
    "counter": EventClass.CLASS_3,
}
#: A DNP3 point index is 16 bits.
_MAX_INDEX = 65535
#: The ways a master issues a command.
COMMAND_MODES = ("direct", "sbo")
#: The control codes that turn a binary output on; the others turn it off.
_ON_CODES = frozenset({OperationType.LATCH_ON, OperationType.PULSE_ON})
#: The 32-bit signed range an analog command carries (g41v1).
_INT32 = (-(2**31), 2**31 - 1)
#: A counter is 32 bits and rolls over to 0.
_COUNTER_MODULUS = 2**32


@dataclass(frozen=True)
class Dnp3Point:
    """A parsed DNP3 address: group, index, direction and scale."""

    group: str
    index: int
    direction: str
    scale: float

    @property
    def dtype(self) -> SignalDType:
        """The point's backend type."""
        return _GROUPS[self.group][0]


def parse_address(address: str) -> Dnp3Point:
    """Parse ``group:index`` and its qualifiers (direction, scale) in any order.

    Raises:
        ValueError: if the group or index is invalid, a qualifier repeats or
            is unknown, a scale is given to a non-analog point or is zero, or
            ``output`` names a group a master cannot command.
    """
    group, _, rest = address.partition(":")
    index_text, _, qualifiers = rest.partition(":")
    if group not in _GROUPS or not index_text.isdigit() or int(index_text) > _MAX_INDEX:
        raise ValueError(f"dnp3 address {address!r} must be <bi|bo|ai|ao|counter>:<index 0-65535>")
    direction: str | None = None
    scale: float | None = None
    for qualifier in filter(None, qualifiers.split(":") if qualifiers else []):
        lowered = qualifier.lower()
        if lowered in DIRECTIONS:
            if direction is not None:
                raise ValueError(f"dnp3 address {address!r} sets the direction more than once")
            direction = lowered
            continue
        try:
            value = float(lowered)
        except ValueError as error:
            raise ValueError(
                f"dnp3 address {address!r}: unknown qualifier {qualifier!r}"
            ) from error
        if scale is not None:
            raise ValueError(f"dnp3 address {address!r} sets the scale more than once")
        scale = value
    # Any group takes the neutral 1
    if scale is not None and (
        (group not in _ANALOG and scale != 1) or scale == 0 or scale != scale
    ):
        raise ValueError(f"dnp3 address {address!r}: a non-zero scale applies to ai/ao only")
    direction = direction or DEFAULT_DIRECTION
    if direction == "output" and not _GROUPS[group][1]:
        raise ValueError(f"dnp3 address {address!r}: only bo and ao points take commands")
    return Dnp3Point(group, int(index_text), direction, 1.0 if scale is None else scale)


def _to_raw(point: Dnp3Point, value: SignalValue) -> SignalValue:
    """Turn a backend value into its wire value: raw = value / scale, rounded, for an analog.

    A counter rolls over at 32 bits, and holds 0 for NaN or infinity. An
    analog may lie outside int32, or be NaN or infinite: what sends it decides.
    """
    if point.group == "counter":
        return int(value) % _COUNTER_MODULUS if math.isfinite(value) else 0
    if point.group not in _ANALOG:
        return value
    raw = float(value) / point.scale
    return float(round(raw)) if math.isfinite(raw) else raw


def _served_analog(raw: float) -> tuple[float, AnalogQuality]:
    """Return the value and quality an outstation holds for a raw analog.

    The library sends a value outside int32 as the limit with OVER_RANGE. NaN,
    which it refuses, is held as 0 with ONLINE clear: the point has no value.
    """
    if math.isnan(raw):
        return 0.0, AnalogQuality(0)
    return raw, AnalogQuality.ONLINE


def _from_raw(point: Dnp3Point, raw: float) -> SignalValue:
    """Turn a wire value into its backend value: raw * scale."""
    return float(raw) * point.scale if point.group in _ANALOG else raw


def _add_point(database: Database, point: Dnp3Point, raw: SignalValue) -> None:
    """Add the acquired backend value as ONLINE, in its group's event class."""
    if point.group == "bi":
        database.add_binary_input(
            point.index,
            BinaryInputConfig(event_class=_EVENT_CLASS["bi"]),
            value=bool(raw),
            quality=BinaryQuality.ONLINE,
        )
    elif point.group == "bo":
        database.add_binary_output(
            point.index,
            BinaryOutputConfig(event_class=_EVENT_CLASS["bo"]),
            value=bool(raw),
            quality=BinaryQuality.ONLINE,
        )
    elif point.group == "ai":
        number, quality = _served_analog(raw)
        database.add_analog_input(
            point.index,
            AnalogInputConfig(event_class=_EVENT_CLASS["ai"]),
            value=number,
            quality=quality,
        )
    elif point.group == "ao":
        number, quality = _served_analog(raw)
        database.add_analog_output(point.index, AnalogOutputConfig(), value=number, quality=quality)
    else:
        database.add_counter(
            point.index,
            CounterConfig(event_class=_EVENT_CLASS["counter"]),
            value=int(raw),
            quality=CounterQuality.ONLINE,
        )


@dataclass(frozen=True)
class Dnp3Link:
    """A DNP3 TCP association: endpoint and the two link addresses."""

    role: str
    host: str
    port: int
    outstation_address: int = 10
    master_address: int = 1


class _CommandHandler:
    """dnp3py's command handler over the outstation's commandable points."""

    def __init__(self, stack: Dnp3Stack) -> None:
        """Bind to the stack whose points the commands write."""
        self._stack = stack

    def _binary(self, index: int, code: ControlCode, *, act: bool) -> CommandResult:
        """Validate (and, when act, apply) a CROB on binary output index."""
        name = self._stack.commandable("bo", index)
        if name is None:
            return CommandResult.not_supported(f"binary output {index} takes no command")
        if code.tcc == TripCloseCode.CLOSE:
            value = True
        elif code.tcc == TripCloseCode.TRIP:
            value = False
        elif code.op_type in _ON_CODES or code.op_type in (
            OperationType.LATCH_OFF,
            OperationType.PULSE_OFF,
        ):
            value = code.op_type in _ON_CODES
        else:
            return CommandResult.not_supported(f"control code 0x{int(code):02X}")
        if act:
            self._stack.command(name, value)
        return CommandResult.success()

    def _analog(self, index: int, value: float, *, act: bool) -> CommandResult:
        """Validate (and, when act, apply) an analog output command on index."""
        name = self._stack.commandable("ao", index)
        if name is None:
            return CommandResult.not_supported(f"analog output {index} takes no command")
        if act:
            self._stack.command(name, value)
        return CommandResult.success()

    def select_binary_output(
        self, index: int, code: ControlCode, count: int, on_time: int, off_time: int
    ) -> CommandResult:
        """Check a SELECT on a binary output."""
        del count, on_time, off_time
        return self._binary(index, code, act=False)

    def operate_binary_output(
        self,
        index: int,
        code: ControlCode,
        count: int,
        on_time: int,
        off_time: int,
        select_sequence: int,
    ) -> CommandResult:
        """Apply an OPERATE on a selected binary output."""
        del count, on_time, off_time, select_sequence
        return self._binary(index, code, act=True)

    def direct_operate_binary_output(
        self, index: int, code: ControlCode, count: int, on_time: int, off_time: int
    ) -> CommandResult:
        """Apply a DIRECT OPERATE on a binary output."""
        del count, on_time, off_time
        return self._binary(index, code, act=True)

    def select_analog_output(self, index: int, value: float) -> CommandResult:
        """Check a SELECT on an analog output."""
        return self._analog(index, value, act=False)

    def operate_analog_output(
        self, index: int, value: float, select_sequence: int
    ) -> CommandResult:
        """Apply an OPERATE on a selected analog output."""
        del select_sequence
        return self._analog(index, value, act=True)

    def direct_operate_analog_output(self, index: int, value: float) -> CommandResult:
        """Apply a DIRECT OPERATE on an analog output."""
        return self._analog(index, value, act=True)

    def cold_restart(self) -> int | None:
        """Refuse a cold restart: the node keeps running."""
        return None

    def warm_restart(self) -> int | None:
        """Refuse a warm restart: the node keeps running."""
        return None

    def freeze_counters(self, start: int, stop: int, clear: bool) -> CommandResult:
        """Refuse counter freezes: the outstation keeps no frozen counters."""
        del start, stop, clear
        return CommandResult.not_supported("counter freeze")


class _Master(Master):
    """dnp3py's master, keeping the answer to a command, whose status it does not read."""

    #: The last application fragment received.
    answer = b""

    def process_response(self, data: bytes) -> ResponseInfo | None:
        """Keep the fragment, then process it as the library does."""
        self.answer = data
        return super().process_response(data)


def _command_fault(answer: bytes) -> str | None:
    """Return why the outstation refused a command, from its answer; None when it accepted.

    The answer to a request of one command is a 4-byte header, then the command
    echoed with its status in the last byte. An outstation that cannot even
    parse the request echoes nothing.
    """
    if len(answer) <= 4:
        return "no status in the answer"
    try:
        status = CommandStatus(answer[-1])
    except ValueError:
        return f"status {answer[-1]}"
    return None if status == CommandStatus.SUCCESS else status.name


class _SoeHandler:
    """dnp3py's sequence-of-events handler writing polled values into the master's points."""

    def __init__(self, stack: Dnp3Stack) -> None:
        """Bind to the stack whose input points the values fill."""
        self._stack = stack

    def _deliver(self, group: str, values: list[Any]) -> None:
        """Write each value of group to the input point at its index."""
        for value in values:
            self._stack.received(group, value.index, value.value)

    def on_binary_input(self, values: list[BinaryValue], info: ResponseInfo) -> None:
        """Store binary inputs."""
        self._deliver("bi", values)

    def on_binary_output(self, values: list[BinaryValue], info: ResponseInfo) -> None:
        """Store binary output statuses."""
        self._deliver("bo", values)

    def on_analog_input(self, values: list[AnalogValue], info: ResponseInfo) -> None:
        """Store analog inputs."""
        self._deliver("ai", values)

    def on_analog_output(self, values: list[AnalogValue], info: ResponseInfo) -> None:
        """Store analog output statuses."""
        self._deliver("ao", values)

    def on_counter(self, values: list[CounterValue], info: ResponseInfo) -> None:
        """Store counters."""
        self._deliver("counter", values)

    def on_frozen_counter(self, values: list[CounterValue], info: ResponseInfo) -> None:
        """Ignore frozen counters: no point maps them."""


class Dnp3Stack(ProtocolStack):
    """A DNP3 stack: serve the node's points as an outstation, or poll one as a master."""

    DEFAULT_INTEGRITY_INTERVAL = 60.0

    def __init__(
        self,
        link: Dnp3Link,
        backend: IoBackend,
        signals: Mapping[str, str],
        *,
        interval: float = DEFAULT_INTERVAL,
        integrity_interval: float = DEFAULT_INTEGRITY_INTERVAL,
        command_mode: str = COMMAND_MODES[0],
        timeout: float = 5.0,
    ) -> None:
        """Wire the stack to its association, backend and points.

        Raises:
            ValueError: if an address is invalid.
        """
        self._link = link
        self._backend = backend
        self._points = {name: parse_address(addr) for name, addr in signals.items()}
        self._by_key = {(p.group, p.index): n for n, p in self._points.items()}
        self._interval = interval
        self._integrity_interval = integrity_interval
        self._command_mode = command_mode
        self._timeout = timeout
        self._loop = EventLoopThread()
        # Outstation state.
        self._database: Database | None = None
        self._outstation: Outstation | None = None
        self._outstation_runner: OutstationTcpRunner | None = None
        self._serve_task: asyncio.Task[None] | None = None
        self._published: dict[str, SignalValue] = {}
        # Master state.
        self._master: _Master | None = None
        self._master_runner: MasterTcpRunner | None = None
        self._last_integrity = -math.inf
        self._faults = Faults("dnp3")
        self._commanded: dict[str, SignalValue] = {}

    # -- shared ------------------------------------------------------------

    def start(self) -> None:
        """Begin serving (outstation) or polling (master); idempotent.

        Raises:
            OSError: if an outstation cannot listen on its endpoint.
        """
        if self.is_running:
            return
        self._loop.start()
        try:
            if self._link.role == "outstation":
                self._loop.run(self._serve())
        except Exception:
            self._loop.stop()
            raise
        self._start_worker(self._interval, self._cycle)

    def _cycle(self) -> bool | None:
        """Run one sync (outstation) or poll (master) cycle on the loop thread."""
        if self._link.role == "outstation":
            self._loop.run(self._sync())
            return None
        return self._loop.run(self._poll(), timeout=self._timeout * 4 + LOOP_TIMEOUT)

    def commandable(self, group: str, index: int) -> str | None:
        """Return the outstation's ``output`` point at group:index, if any."""
        name = self._by_key.get((group, index))
        if name is None or self._points[name].direction != "output":
            return None
        return name

    def command(self, name: str, raw: SignalValue) -> None:
        """Write a command's value into its point and the served status."""
        point = self._points[name]
        value = _from_raw(point, float(raw)) if point.group in _ANALOG else bool(raw)
        self._backend.write_point(PointRef(name, point.dtype), value)
        # The status the outstation serves follows the command at once
        self._published[name] = self._backend.read_point(PointRef(name, point.dtype))
        self._update(point, self._published[name])

    def received(self, group: str, index: int, raw: object) -> None:
        """Write a polled value into the master's ``input`` point at group:index."""
        name = self._by_key.get((group, index))
        if name is None or self._points[name].direction != "input":
            return
        point = self._points[name]
        value = _from_raw(point, float(cast("float", raw))) if point.group in _ANALOG else raw
        self._backend.write_point(PointRef(name, point.dtype), cast("SignalValue", value))

    # -- outstation --------------------------------------------------------

    async def _serve(self) -> None:
        """Build the database and outstation, and listen; fail if the endpoint is taken."""
        counts = {g: sum(1 for p in self._points.values() if p.group == g) for g in _GROUPS}
        database = Database(
            config=DatabaseConfig(
                max_binary_inputs=max(counts["bi"], 1),
                max_binary_outputs=max(counts["bo"], 1),
                max_analog_inputs=max(counts["ai"], 1),
                max_analog_outputs=max(counts["ao"], 1),
                max_counters=max(counts["counter"], 1),
            )
        )
        for name, point in self._points.items():
            value = self._backend.read_point(PointRef(name, point.dtype))
            _add_point(database, point, _to_raw(point, value))
            self._published[name] = value
        self._database = database
        outstation = Outstation(
            config=OutstationConfig(
                address=self._link.outstation_address,
                master_address=self._link.master_address,
                analog_output_static_variation=1,
                time_sync_required=False,
            ),
            database=database,
            handler=_CommandHandler(self),
        )
        self._outstation = outstation
        runner = OutstationTcpRunner(
            outstation=outstation, host=self._link.host, port=self._link.port
        )
        self._outstation_runner = runner
        self._serve_task = asyncio.create_task(runner.run())
        # Listening, or the bind failed and the task holds the error
        deadline = time.monotonic() + LOOP_TIMEOUT
        while not runner.is_running and not self._serve_task.done():
            if time.monotonic() > deadline:
                raise TimeoutError("dnp3 outstation did not listen in time")
            await asyncio.sleep(0.01)
        if self._serve_task.done():
            try:
                self._serve_task.result()
            except ChannelError as error:
                # The listener could not bind: the same failure as any server's
                raise OSError(str(error)) from error

    async def _sync(self) -> None:
        """Publish every point whose backend value changed, raising its event."""
        for name, point in self._points.items():
            value = self._backend.read_point(PointRef(name, point.dtype))
            if self._published.get(name) != value:
                self._published[name] = value
                self._update(point, value)
        self._clear_overflow()

    def _clear_overflow(self) -> None:
        """Stop announcing dropped events once their buffer has room, which dnp3py never does."""
        outstation = self._outstation
        if outstation is None:
            return
        buffer = outstation.database.event_buffer
        classes = (buffer.class1, buffer.class2, buffer.class3)
        # Full until a master reads it, so the master has seen the indication
        if buffer.has_overflow and all(c.count < c.max_size for c in classes):
            for event_class in classes:
                event_class.reset_overflow()
            outstation._state.clear_event_overflow()

    def _update(self, point: Dnp3Point, value: SignalValue) -> None:
        """Set a point's value in the outstation's database."""
        database = self._database
        if database is None:
            return
        raw = _to_raw(point, value)
        if point.group == "bi":
            database.update_binary_input(point.index, value=bool(raw))
        elif point.group == "bo":
            database.update_binary_output(point.index, value=bool(raw))
        elif point.group == "ai":
            database.update_analog_input(point.index, *_served_analog(raw))
        elif point.group == "ao":
            database.update_analog_output(point.index, *_served_analog(raw))
        else:
            database.update_counter(point.index, value=int(raw))

    # -- master ------------------------------------------------------------

    async def _poll(self) -> bool:
        """Poll the outstation and send the changed commands; False if it is unreachable."""
        peer = f"{self._link.host}:{self._link.port}"
        try:
            master, runner = self._master, self._master_runner
            if master is None or runner is None:
                master, runner = await self._open()
            now = time.monotonic()
            due = now - self._last_integrity >= self._integrity_interval
            if not due:
                answers = await runner.class_poll()
                # Events were dropped: only the static values tell what changed
                due = any(IIN.EVENT_BUFFER_OVERFLOW in answer.iin for answer in answers)
            if due:
                await runner.integrity_poll()
                self._last_integrity = now
            await self._send_commands(master, runner)
        except Exception as error:
            self._faults.report(peer, repr(error), kind="peer")
            reached = self._master_runner is not None
            await self._close()
            return reached
        self._faults.report(peer, None, kind="peer")
        return True

    async def _open(self) -> tuple[_Master, MasterTcpRunner]:
        """Open the association and return it; the next poll is an integrity poll."""
        master = _Master(
            handler=_SoeHandler(self),
            config=MasterConfig(
                address=self._link.master_address,
                outstation_address=self._link.outstation_address,
                response_timeout=self._timeout,
            ),
        )
        runner = MasterTcpRunner(master=master, host=self._link.host, port=self._link.port)
        await runner.open()
        self._master, self._master_runner = master, runner
        self._last_integrity = -math.inf
        self._commanded.clear()
        return master, runner

    async def _send_commands(self, master: _Master, runner: MasterTcpRunner) -> None:
        """Command every ``output`` point whose value changed since the last command accepted."""
        for name, point in self._points.items():
            if point.direction != "output":
                continue
            value = self._backend.read_point(PointRef(name, point.dtype))
            if name in self._commanded and self._commanded[name] == value:
                # Nothing to send: a refusal of another value is over
                self._faults.report(name, None, kind="command")
                continue
            builder = CommandBuilder()
            if point.group == "bo":
                builder.add_crob(
                    point.index, ControlCode.LATCH_ON if value else ControlCode.LATCH_OFF
                )
            else:
                # A command carries no quality flag, so its value stops at the int32 limits
                builder.add_analog(point.index, float(saturate(_to_raw(point, value), *_INT32)[0]))
            fault: str | None = None
            if self._command_mode == "sbo":
                await runner.request(master.build_select(builder.build_select()))
                fault = _command_fault(master.answer)
                if fault is None:
                    await runner.request(master.build_operate(builder.build_operate()))
            else:
                await runner.request(master.build_direct_operate(builder.build_direct_operate()))
            fault = fault or _command_fault(master.answer)
            self._faults.report(name, fault, kind="command")
            if fault is None:
                self._commanded[name] = value

    async def _close(self) -> None:
        """Close the association, if open."""
        runner, self._master_runner = self._master_runner, None
        self._master = None
        if runner is not None:
            try:
                await runner.close()
            except Exception as error:
                _logger.debug("dnp3 close failed", extra={"error": repr(error)})

    def stop(self) -> None:
        """Stop the worker and release the outstation or association; safe when stopped."""
        self._stop_worker()
        if self._loop.running:
            self._loop.run(self._shutdown())
        self._loop.stop()
        self._published.clear()

    async def _shutdown(self) -> None:
        """Stop the outstation's server or close the master's association."""
        if self._outstation_runner is not None:
            await self._outstation_runner.stop()
            if self._serve_task is not None:
                await asyncio.gather(self._serve_task, return_exceptions=True)
            self._outstation_runner, self._serve_task, self._database = None, None, None
            self._outstation = None
        await self._close()
