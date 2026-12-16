"""Tests for the PLC scan engine: program compilation, I/O, fixed-step scans."""

from collections.abc import Callable

import pytest

from runner.process_memory import ProcessMemory
from runner.runtimes.plc import PinError, PlcProgram, PlcScan, ProgramError, ScanIo
from runner.runtimes.script import BLOCK_LIBRARY
from runner.runtimes.stepper import IdleStepper, dt_seconds

_PROPORTIONAL = """
pid = Pid(2.0, 0.0, 0.0, out_min=-100.0, out_max=100.0)

def scan(io, dt):
    io.bus.write("out", pid.update(5.0, io.bus.read("level"), dt))
"""

_INTEGRATING = """
pid = Pid(0.0, 1.0, 0.0, out_min=-100.0, out_max=100.0)

def scan(io, dt):
    io.bus.write("out", pid.update(1.0, 0.0, dt))
"""

_RECORD_DT = """
def scan(io, dt):
    io.data.write("seen_dt", dt)
"""


#: The pins most tests below declare: one input and one output.
_PINS = {"inputs": ("level",), "outputs": ("out",)}


def test_scan_io_reads_absent_as_zero() -> None:
    """A name with no stored value reads as 0.0 on either view; a write round-trips."""
    memory = ProcessMemory()
    io = ScanIo(memory, **_PINS)
    assert io.bus.read("level") == 0.0
    assert io.data.read("missing") == 0.0
    io.bus.write("out", 3.5)
    io.data.write("served", 1.5)
    assert memory.snapshot() == {"out": pytest.approx(3.5), "served": pytest.approx(1.5)}
    assert io.data.read("served") == pytest.approx(1.5)


def test_scan_io_views_share_one_table() -> None:
    """A bus output is the same cell a protocol binding serves; a bus input reads the table."""
    memory = ProcessMemory()
    io = ScanIo(memory, **_PINS)
    memory.write("level", 2.0)
    assert io.bus.read("level") == pytest.approx(2.0)
    assert io.bus.valid("level", 5)
    io.bus.write("out", 4.0)
    assert memory.get("out") == pytest.approx(4.0)
    memory.write("setpoint", 7.0)
    assert io.data.valid("setpoint", 5)
    assert not io.data.valid("never_written", 5)


@pytest.mark.parametrize(
    ("access", "message"),
    [
        (lambda io: io.bus.read("out"), "not a declared field-bus input"),
        (lambda io: io.bus.valid("other", 1.0), "not a declared field-bus input"),
        (lambda io: io.bus.write("level", 1.0), "not a declared field-bus output"),
        (lambda io: io.bus.write("other", 1.0), "not a declared field-bus output"),
        (lambda io: io.data.read("level"), "a field-bus pin"),
        (lambda io: io.data.valid("out", 1.0), "a field-bus pin"),
        (lambda io: io.data.write("out", 1.0), "a field-bus pin"),
    ],
)
def test_scan_io_refuses_the_wrong_view(access: Callable[[ScanIo], object], message: str) -> None:
    """A bus access outside the declared pins, or a data access to a pin, is a PinError."""
    memory = ProcessMemory()
    with pytest.raises(PinError, match=message):
        access(ScanIo(memory, **_PINS))
    assert memory.snapshot() == {}


def test_scan_fails_on_an_undeclared_bus_write() -> None:
    """The engine surfaces a scan's PinError instead of writing the stray name."""
    memory = ProcessMemory()
    engine = PlcScan(PlcProgram(_INTEGRATING), memory, inputs=(), outputs=(), step_ms=100)
    with pytest.raises(PinError, match="'out'"):
        engine.step()
    assert memory.snapshot() == {}


def test_program_runs_proportional_law() -> None:
    """A scan reads the input, runs the law, and writes the output."""
    memory = ProcessMemory()
    memory.write("level", 3.0)
    engine = PlcScan(PlcProgram(_PROPORTIONAL), memory, **_PINS, step_ms=100)
    engine.step()
    assert memory.snapshot()["out"] == pytest.approx(4.0)  # 2 * (5 - 3)


def test_block_state_persists_across_scans() -> None:
    """The PID integrator carries over between scans, not reset each cycle."""
    memory = ProcessMemory()
    engine = PlcScan(PlcProgram(_INTEGRATING), memory, **_PINS, step_ms=1000)
    engine.step()
    assert memory.snapshot()["out"] == pytest.approx(1.0)  # integral after 1s
    engine.step()
    assert memory.snapshot()["out"] == pytest.approx(2.0)  # accrues, not reset


def test_step_passes_fixed_dt() -> None:
    """Every scan runs with the constant dt derived from step_ms."""
    memory = ProcessMemory()
    engine = PlcScan(PlcProgram(_RECORD_DT), memory, **_PINS, step_ms=250)
    assert engine.dt == pytest.approx(0.25)
    engine.step()
    assert memory.snapshot()["seen_dt"] == pytest.approx(0.25)


def test_step_rejects_non_positive() -> None:
    """A non-positive step is an error."""
    with pytest.raises(ValueError, match="step_ms must be positive"):
        PlcScan(PlcProgram(_RECORD_DT), ProcessMemory(), **_PINS, step_ms=0)


def test_program_rejects_syntax_error() -> None:
    """A script that does not compile is a ProgramError."""
    with pytest.raises(ProgramError, match="does not compile"):
        PlcProgram("def scan(io, dt)\n    pass")


def test_program_rejects_missing_scan() -> None:
    """A script without a scan function is a ProgramError."""
    with pytest.raises(ProgramError, match="must define a callable"):
        PlcProgram("x = 1")


def test_program_rejects_non_callable_scan() -> None:
    """A script whose scan is not callable is a ProgramError."""
    with pytest.raises(ProgramError, match="must define a callable"):
        PlcProgram("scan = 42")


def test_program_rejects_a_failing_top_level() -> None:
    """A script whose top-level code raises is a ProgramError."""
    with pytest.raises(ProgramError, match="failed to load"):
        PlcProgram("1 / 0")


def test_script_sees_the_whole_block_library() -> None:
    """Every function block is in scope for an authored script without an import."""
    names = ", ".join(sorted(BLOCK_LIBRARY))
    program = PlcProgram(f"blocks = [{names}]\ndef scan(io, dt):\n    pass\n")
    program.run(ScanIo(ProcessMemory(), **_PINS), 0.1)


def test_idle_stepper_and_dt_seconds() -> None:
    """A step in milliseconds becomes dt in seconds; a non-positive one is refused."""
    assert IdleStepper(250).dt == pytest.approx(0.25)
    with pytest.raises(ValueError, match="step_ms must be positive"):
        dt_seconds(0)


_DECLARED_PINS = """
INPUTS = ("level",)
OUTPUTS = ["out"]

def scan(io, dt):
    io.bus.write("out", io.bus.read("level"))
"""


def test_declared_pins_matching_the_wiring_start() -> None:
    """INPUTS and OUTPUTS equal to the wiring let the scan start."""
    program = PlcProgram(_DECLARED_PINS)
    assert (program.inputs, program.outputs) == (("level",), ("out",))
    PlcScan(program, ProcessMemory(), inputs=("level",), outputs=("out",), step_ms=100)


def test_a_legacy_program_has_no_declared_pins() -> None:
    """A script without the constants reports None for both and is not checked."""
    program = PlcProgram(_PROPORTIONAL)
    assert (program.inputs, program.outputs) == (None, None)
    PlcScan(program, ProcessMemory(), inputs=("x",), outputs=("y",), step_ms=100)


@pytest.mark.parametrize(
    ("inputs", "outputs", "message"),
    [(("level", "temp"), ("out",), "INPUTS is"), (("level",), (), "OUTPUTS is")],
)
def test_declared_pins_differing_from_the_wiring_fail(
    inputs: tuple[str, ...], outputs: tuple[str, ...], message: str
) -> None:
    """A pin constant that drifted from the wiring fails at start."""
    with pytest.raises(ProgramError, match=message):
        PlcScan(
            PlcProgram(_DECLARED_PINS), ProcessMemory(), inputs=inputs, outputs=outputs, step_ms=100
        )


def test_a_pin_constant_that_is_not_a_list_of_strings_fails() -> None:
    """A constant rebound to anything but a tuple or list of strings is refused."""
    with pytest.raises(ProgramError, match="must be a tuple or list of strings"):
        PlcProgram("OUTPUTS = 'out'\n" + _DECLARED_PINS.replace('OUTPUTS = ["out"]\n', ""))
