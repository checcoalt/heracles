"""The PLC scan engine: run an authored control program once per cycle.

The script (the spec's ``controller.script``) runs with the function-block
library in scope, creates its blocks at top level and defines ``scan(io, dt)``,
called every cycle. ``io.bus`` reads the declared field-bus ``inputs`` and
writes the ``outputs`` and refuses any other name; ``io.data`` reaches every
other value of the data table (the protocol bindings' points) and refuses a
pin. A name never written reads as zero. The script runs unrestricted inside
the node's container.

It declares its pins as module constants, ``INPUTS`` and ``OUTPUTS``, each a
tuple or list of string literals the backend reads without running the
script; at start they must match the wiring. A legacy script without them is
not checked.
"""

from __future__ import annotations

from collections.abc import Callable
from typing import cast

from runner.process_memory import ProcessMemory, SignalValue
from runner.runtimes.script import check_declared, declared_names, failure, load_script
from runner.runtimes.stepper import dt_seconds

#: The name the PLC script is compiled under, which locates its lines in a traceback.
_FILENAME = "<plc-script>"


class ProgramError(Exception):
    """A PLC script that does not compile or does not define a usable ``scan``."""


class PinError(RuntimeError):
    """A scan reached a name through the wrong view of the node's I/O.

    A field-bus access to a name the spec does not declare as that kind of
    pin, or a data-table access to a declared pin. It is a `RuntimeError`, so
    the running node fails with it as a `NodeError` naming the signal.
    """


class FieldBusIo:
    """The script's field-bus pins: read the declared inputs, write the declared outputs."""

    def __init__(
        self, memory: ProcessMemory, inputs: frozenset[str], outputs: frozenset[str]
    ) -> None:
        """Bind to the process memory and the pins the spec declares."""
        self._memory = memory
        self._inputs = inputs
        self._outputs = outputs

    def read(self, name: str) -> SignalValue:
        """Return an input's current value, or ``0.0`` before the bus delivers it.

        Raises:
            PinError: if ``name`` is not a declared input.
        """
        return self._memory.get(self._input(name), 0.0)

    def valid(self, name: str, max_age: float) -> bool:
        """Whether an input has a valid acquisition no older than max_age seconds.

        Raises:
            PinError: if ``name`` is not a declared input.
        """
        return self._memory.sample(self._input(name)).is_valid(max_age)

    def write(self, name: str, value: SignalValue) -> None:
        """Store an output's value for the field bus to push.

        Raises:
            PinError: if ``name`` is not a declared output.
        """
        if name not in self._outputs:
            raise PinError(f"io.bus.write({name!r}): not a declared field-bus output")
        self._memory.write(name, value)

    def _input(self, name: str) -> str:
        """Return ``name`` if it is a declared input.

        Raises:
            PinError: if it is not.
        """
        if name not in self._inputs:
            raise PinError(f"io.bus read of {name!r}: not a declared field-bus input")
        return name


class DataTableIo:
    """The script's data table: every value of the node that is not a field-bus pin.

    These are the values the node's protocol bindings serve or write; nothing
    else syncs them.
    """

    def __init__(self, memory: ProcessMemory, pins: frozenset[str]) -> None:
        """Bind to the process memory, excluding the node's field-bus pins."""
        self._memory = memory
        self._pins = pins

    def read(self, name: str) -> SignalValue:
        """Return the value stored under ``name``, or ``0.0`` if none is.

        Raises:
            PinError: if ``name`` is a field-bus pin.
        """
        return self._memory.get(self._local(name), 0.0)

    def valid(self, name: str, max_age: float) -> bool:
        """Whether ``name`` has a valid acquisition no older than max_age seconds.

        Raises:
            PinError: if ``name`` is a field-bus pin.
        """
        return self._memory.sample(self._local(name)).is_valid(max_age)

    def write(self, name: str, value: SignalValue) -> None:
        """Store ``name``'s value for the protocol bindings to serve.

        Raises:
            PinError: if ``name`` is a field-bus pin.
        """
        self._memory.write(self._local(name), value)

    def _local(self, name: str) -> str:
        """Return ``name`` if it is not a field-bus pin.

        Raises:
            PinError: if it is one.
        """
        if name in self._pins:
            raise PinError(f"io.data access to {name!r}: a field-bus pin, reached through io.bus")
        return name


class ScanIo:
    """The script's view of the node's signals: its field-bus pins and its data table."""

    def __init__(
        self, memory: ProcessMemory, *, inputs: tuple[str, ...], outputs: tuple[str, ...]
    ) -> None:
        """Split the process memory into the declared pins and the rest."""
        self.bus = FieldBusIo(memory, frozenset(inputs), frozenset(outputs))
        self.data = DataTableIo(memory, frozenset((*inputs, *outputs)))


class PlcProgram:
    """A compiled PLC script: its ``scan(io, dt)`` entry point and block state.

    Compiling runs the script once in a namespace holding the block library, so
    the top-level block instances it creates persist; the captured ``scan`` closes
    over them and is re-run each cycle.
    """

    def __init__(self, source: str) -> None:
        """Compile the script source and capture its ``scan`` function and pin constants.

        ``inputs`` and ``outputs`` are the script's ``INPUTS`` and
        ``OUTPUTS``, or None when it does not define them.

        Raises:
            ProgramError: if the source does not compile, its top-level code
                raises, it defines no callable ``scan``, or a pin constant is
                not a tuple or list of strings.
        """
        namespace = load_script(source, "PLC script", _FILENAME, ProgramError)
        scan = namespace.get("scan")
        if not callable(scan):
            raise ProgramError("PLC script must define a callable 'scan(io, dt)'")
        self._scan = cast("Callable[[ScanIo, float], None]", scan)
        self.inputs = declared_names(namespace, "INPUTS", "PLC script", ProgramError)
        self.outputs = declared_names(namespace, "OUTPUTS", "PLC script", ProgramError)

    def run(self, io: ScanIo, dt: float) -> None:
        """Run one scan of the program against the I/O for a cycle of ``dt``.

        Raises:
            PinError: if the scan reached a name through the wrong view.
            ProgramError: if the scan raised anything else, with its line.
        """
        try:
            self._scan(io, dt)
        except PinError:
            raise
        except Exception as cause:
            raise ProgramError(failure("PLC script's scan() failed", _FILENAME, cause)) from cause


class PlcScan:
    """A fixed-step scan engine: run a program against process memory each cycle.

    Each ``step`` runs one scan with a constant ``dt`` of ``step_ms / 1000`` seconds.
    Fixed ``dt`` does not control script side effects or concurrent input arrival.
    Driving ``step`` at the wall-clock cadence is the assembling runtime's concern, not the
    engine's.
    """

    def __init__(
        self,
        program: PlcProgram,
        memory: ProcessMemory,
        *,
        inputs: tuple[str, ...],
        outputs: tuple[str, ...],
        step_ms: int,
    ) -> None:
        """Wire the engine to its program, memory and field-bus pins at a fixed ``step_ms``.

        Raises:
            ValueError: if ``step_ms`` is not positive.
            ProgramError: if the script's ``INPUTS`` or ``OUTPUTS`` differ
                from the wiring.
        """
        check_declared(program.inputs, inputs, "INPUTS", "PLC script", ProgramError)
        check_declared(program.outputs, outputs, "OUTPUTS", "PLC script", ProgramError)
        self._program = program
        self._io = ScanIo(memory, inputs=inputs, outputs=outputs)
        self._dt = dt_seconds(step_ms)

    def step(self) -> None:
        """Run one scan: read inputs, run the program, write outputs."""
        self._program.run(self._io, self._dt)

    def close(self) -> None:
        """Release what the scan holds: nothing but its own memory."""

    @property
    def dt(self) -> float:
        """The fixed cycle time in seconds passed to the program each scan."""
        return self._dt
