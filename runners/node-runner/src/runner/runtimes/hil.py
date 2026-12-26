"""The hardware-in-the-loop plant driver: a real board as the process.

When a plant's spec names a ``device``, each step writes the actuators to the
board and reads its sensors back over its line protocol.
`HilLink` is that protocol, `SerialChannel` the serial I/O and `HilPlant` the
stepper joining them to process memory. Every failure is fatal: a late reply, a
missing sensor or a board declaring other signals stops the node rather than
publish a stale value.
"""

from __future__ import annotations

import contextlib
import math
import re
import time
from collections.abc import Callable, Iterable, Mapping, Sequence
from typing import Protocol

import serial

from runner.process_memory import ProcessMemory
from runner.runtimes.stepper import MS_PER_SECOND, Stepper, StepperError

#: The line terminator every frame ends with, per the protocol.
_EOL = "\n"

#: The line rate both ends are fixed at. It is part of the protocol rather than
#: a setting: the two ends have to agree on a number and have no channel to
#: negotiate one over.
BAUD = 115200

#: The longest frame the protocol allows, in bytes. A board that never sends a
#: terminator would otherwise grow the read buffer without bound.
MAX_LINE = 512

#: How long to wait for an identify reply before asking again, in seconds.
_ASK_AGAIN_S = 0.5

#: Frame leaders: identify, set-and-sample, values, error.
_IDENTIFY = "I"
_SET = "S"
_VALUES = "V"
_ERROR = "E"

#: A signal name, matching the scenario's own grammar: the firmware speaks the
#: author's names and translates nothing.
_NAME = re.compile(r"^[a-z0-9_]+$")

#: The declaration fields of an identify reply.
_SENSORS_FIELD = "sensors"
_ACTUATORS_FIELD = "actuators"


class HilError(StepperError):
    """The board is absent, mismatched, silent, or answering off-protocol."""


class LineChannel(Protocol):
    """A bidirectional line-oriented channel to the board.

    Narrow on purpose: it is what makes the protocol above testable without a
    serial port, and the serial port replaceable without touching the protocol.
    """

    def send(self, line: str) -> None:
        """Write one frame, terminator included."""

    def receive(self, timeout: float) -> str:
        """Read one frame within timeout seconds, or return an empty string.

        The timeout bounds the whole frame, not each byte: a board dribbling
        one character at a time must not be able to hold the node's loop past
        its step.
        """

    def close(self) -> None:
        """Release the underlying channel."""


class SerialChannel:
    """A `LineChannel` over a real serial port, opened with pyserial.

    The whole of this driver's host I/O. It sets the read timeout per call
    rather than once, because the protocol uses a wide window for the handshake
    and the plant's step for every exchange after it.
    """

    def __init__(self, path: str) -> None:
        """Open the serial device at path at the protocol's line rate.

        Raises:
            HilError: if the device cannot be opened.
        """
        try:
            self._port = serial.Serial(path, BAUD)
        except serial.SerialException as error:
            raise HilError(f"open serial device {path}: {error}") from error

    def send(self, line: str) -> None:
        """Write one frame as ASCII bytes."""
        self._port.write(line.encode("ascii"))
        self._port.flush()

    def receive(self, timeout: float) -> str:
        """Read one newline-terminated frame, or return "" on timeout.

        The port is given whatever is left of the deadline before each read, so
        `read_frame` bounds the frame as a whole.
        """

        def read(remaining: float) -> bytes:
            self._port.timeout = remaining
            return bytes(self._port.read(1))

        return read_frame(read, timeout)

    def close(self) -> None:
        """Close the serial port."""
        self._port.close()


class HilLink:
    """The line protocol over a channel: identify, then one exchange per step.

    Holds no state of its own beyond the channel: the board is the state.
    """

    def __init__(self, channel: LineChannel, device: str) -> None:
        """Bind the protocol to a channel, named for errors by its logical name.

        device is the name the operator wrote in the host's inventory, which is
        the one they can act on -- the guest never sees the host device path.
        """
        self._channel = channel
        self._device = device

    def identify(self, timeout: float) -> tuple[frozenset[str], frozenset[str]]:
        """Return the sensors and actuators the firmware declares.

        Opening the port restarts many boards: a bootloader eats what it is sent
        for a moment, and may print lines of its own. So the request is repeated
        until a declaration comes, and any other line is skipped. timeout bounds
        the whole wait; it comes from the host's own configuration, since how
        long a start takes is a property of the board.

        Raises:
            HilError: if no declaration comes in time, or it names an invalid
                signal.
        """
        deadline = time.monotonic() + timeout
        line = ""
        while (remaining := deadline - time.monotonic()) > 0:
            self._channel.send(_IDENTIFY + _EOL)
            ask_again = time.monotonic() + min(remaining, _ASK_AGAIN_S)
            while (left := ask_again - time.monotonic()) > 0:
                # Boot output in another baud rate may be longer than a frame
                with contextlib.suppress(HilError):
                    line = self._channel.receive(left).strip() or line
                declared = _declaration(line)
                if declared is not None:
                    return declared
        raise HilError(
            f"device {self._device!r} did not identify itself within {timeout:g}s, "
            f"last line {line!r}"
        )

    def exchange(
        self, actuators: Mapping[str, float], sensors: Sequence[str], timeout: float
    ) -> dict[str, float]:
        """Apply the actuators and return the sample of every named sensor.

        Raises:
            HilError: if the board does not answer within timeout, answers an
                error, answers an unparsable frame, or omits a sensor. A missing
                sensor is an error rather than a zero: a plant that publishes a
                value the board never measured is the failure this driver exists
                to make impossible.
        """
        body = self._request(_format_pairs(actuators), timeout)
        sample = _parse_pairs(body, self._device)
        missing = [name for name in sensors if name not in sample]
        if missing:
            raise HilError(f"device {self._device!r} did not report sensor(s) {missing}")
        return {name: sample[name] for name in sensors}

    def close(self) -> None:
        """Release the channel."""
        self._channel.close()

    def _request(self, body: str, timeout: float) -> str:
        """Send one set-and-sample frame and return the body of the value frame answering it.

        Late answers to the repeated requests of `identify` are skipped.

        Raises:
            HilError: on a request longer than `MAX_LINE`, which a board would
                cut, a timeout, an ``E`` reply, or any other reply.
        """
        frame = (f"{_SET} {body}" if body else _SET) + _EOL
        if len(frame) > MAX_LINE:
            raise HilError(f"request to device {self._device!r} longer than {MAX_LINE} bytes")
        self._channel.send(frame)
        deadline = time.monotonic() + timeout
        reply = self._channel.receive(timeout).strip()
        while _declaration(reply) is not None:
            reply = self._channel.receive(deadline - time.monotonic()).strip()
        if not reply:
            raise HilError(f"device {self._device!r} did not answer {_SET!r} within {timeout:g}s")
        head, _, rest = reply.partition(" ")
        if head == _ERROR:
            raise HilError(f"device {self._device!r} reported: {rest}")
        if head != _VALUES:
            raise HilError(f"device {self._device!r} answered {reply!r}, want a {_VALUES!r} frame")
        return rest


class HilPlant(Stepper):
    """A plant stepped by a real board: exchange once per fixed step.

    Constructing it performs the handshake, so a mismatched or absent board
    fails at node startup rather than mid-run.
    """

    def __init__(
        self,
        link: HilLink,
        memory: ProcessMemory,
        *,
        device: str,
        sensors: tuple[str, ...],
        actuators: tuple[str, ...],
        step_ms: int,
        handshake_timeout_ms: int,
    ) -> None:
        """Verify the board declares exactly the signals the scenario expects.

        Unlike the simulated `PlantSim`, this publishes no sample at
        construction: the first values reach process memory on the first
        ``step``. Sampling here would mean an exchange, and an exchange applies
        actuators -- a real one, on real hardware, before the node's loop has
        started.

        Raises:
            HilError: if the firmware's declared signals do not match the
                scenario's.
        """
        super().__init__(step_ms)
        self._link = link
        self._memory = memory
        self._device = device
        self._sensors = sensors
        self._actuators = actuators

        declared_sensors, declared_actuators = link.identify(handshake_timeout_ms / MS_PER_SECOND)
        _match(device, "sensor", declared_sensors, sensors)
        _match(device, "actuator", declared_actuators, actuators)

    def step(self) -> None:
        """Write the actuators to the board and publish the sensors it returns.

        Raises:
            HilError: if the exchange fails; see `HilLink.exchange`.
        """
        inputs = {name: float(self._memory.get(name, 0.0)) for name in self._actuators}
        sample = self._link.exchange(inputs, self._sensors, self.dt)
        for name, value in sample.items():
            self._memory.write(name, value)

    def close(self) -> None:
        """Release the link to the board."""
        self._link.close()


def read_frame(read: Callable[[float], bytes], timeout: float) -> str:
    """Read one newline-terminated frame within timeout seconds, or return "".

    read is given the time left on the deadline and returns one byte, or empty
    when that time ran out. The deadline covers the **whole frame**: pyserial's
    own ``readline`` cannot be used here because it restarts the port timeout on
    every byte, so a board sending one character per timeout would hold the
    node's loop for an unbounded multiple of the step it is meant to answer
    within. Reading against a wall clock, capped at `MAX_LINE`, is what makes
    that bound real rather than declared.

    It is a free function over a read callable, not a method, so the bound is
    verifiable without a serial port -- which is the whole point of having it.

    Raises:
        HilError: if the line reaches `MAX_LINE` bytes without a terminator; a
            truncated frame could parse as a wrong value.
    """
    deadline = time.monotonic() + timeout
    frame = bytearray()
    while len(frame) < MAX_LINE:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            return ""
        chunk = read(remaining)
        if not chunk:
            return ""
        if chunk == b"\n":
            return frame.decode("ascii", errors="replace")
        frame += chunk
    raise HilError(f"frame longer than {MAX_LINE} bytes without a terminator")


def _match(device: str, what: str, declared: Iterable[str], wanted: Iterable[str]) -> None:
    """Check the firmware declares exactly the signals the scenario expects.

    Raises:
        HilError: naming the difference in both directions, because either one
            means the board is not the one this node was authored against.
    """
    have, want = frozenset(declared), frozenset(wanted)
    if have == want:
        return
    raise HilError(
        f"device {device!r} declares {what}s {sorted(have)}, "
        f"but the node is authored for {sorted(want)}",
    )


def _declaration(line: str) -> tuple[frozenset[str], frozenset[str]] | None:
    """Return the sensors and actuators an identify reply declares; None for any other line.

    Raises:
        HilError: if a declared name is not a valid signal name.
    """
    leader, *words = line.split() or [""]
    fields = dict(word.split("=", 1) for word in words if "=" in word)
    if leader != _IDENTIFY or not {_SENSORS_FIELD, _ACTUATORS_FIELD} & fields.keys():
        return None
    return _names(fields.get(_SENSORS_FIELD, "")), _names(fields.get(_ACTUATORS_FIELD, ""))


def _names(csv: str) -> frozenset[str]:
    """Split a comma-separated signal list, dropping the empty declaration.

    Raises:
        HilError: if a name is not a valid signal name.
    """
    names = [name for name in csv.split(",") if name]
    for name in names:
        if not _NAME.match(name):
            raise HilError(f"{name!r} is not a valid signal name")
    return frozenset(names)


def _format_pairs(values: Mapping[str, float]) -> str:
    """Render actuator values as the protocol's space-separated pairs, with every digit."""
    return " ".join(f"{name}={value!r}" for name, value in values.items())


def _parse_pairs(body: str, device: str) -> dict[str, float]:
    """Parse a value frame's body into a mapping.

    Raises:
        HilError: on a malformed pair, an invalid name, or a value that is not a
            finite number -- a sensor with nothing to report says so with an
            error frame, not with a NaN that would propagate into the field bus.
    """
    sample: dict[str, float] = {}
    for field in body.split():
        name, sep, raw = field.partition("=")
        if not sep or not _NAME.match(name):
            raise HilError(f"device {device!r} sent a malformed field {field!r}")
        try:
            value = float(raw)
        except ValueError as error:
            raise HilError(f"device {device!r} sent a non-numeric value {field!r}") from error
        if not math.isfinite(value):
            raise HilError(f"device {device!r} sent a non-finite value {field!r}")
        sample[name] = value
    return sample
