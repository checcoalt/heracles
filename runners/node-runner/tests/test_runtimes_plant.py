"""Tests for the plant driver: model compilation, fixed-step integration, I/O."""

import pytest

from runner.process_memory import ProcessMemory
from runner.runtimes.plant import PlantModel, PlantSim
from runner.runtimes.script import ScriptError

_TANK = """
SENSORS = ("level",)
ACTUATORS = ("inflow",)

def initial():
    return {"level": 2.0}

def derivatives(state, inputs):
    return {"level": inputs["inflow"] - 1.0}

def outputs(state, inputs):
    return {"level": state["level"]}
"""

# A flowmeter on the outlet: a measurement the state determines, not a state.
_FLOWMETER = """
SENSORS = ("level", "outflow")

def initial():
    return {"level": 4.0}

def derivatives(state, inputs):
    return {"level": -0.5 * state["level"]}

def outputs(state, inputs):
    return {"level": state["level"], "outflow": 0.5 * state["level"]}
"""

_RECORD_INPUT = """
SENSORS = ("echo",)
ACTUATORS = ("actuator",)

seen = {}

def initial():
    return {"echo": 0.0}

def derivatives(state, inputs):
    return {"echo": inputs["actuator"]}

def outputs(state, inputs):
    return {"echo": state["echo"]}
"""

# outputs() reports a sensor only while the level stays positive.
_VANISHING = """
SENSORS = ("level",)

def initial():
    return {"level": 1.0}

def derivatives(state, inputs):
    return {"level": -2.0}

def outputs(state, inputs):
    return {"level": state["level"]} if state["level"] > 0 else {}
"""


def test_initial_state_published_before_first_step() -> None:
    """A sensor reads the model's initial state before any integration runs."""
    memory = ProcessMemory()
    PlantSim(
        PlantModel(_TANK),
        memory,
        sensors=("level",),
        actuators=("inflow",),
        step_ms=1000,
    )
    assert memory.snapshot()["level"] == pytest.approx(2.0)


def test_step_integrates_forward_euler() -> None:
    """One step advances the state by dt * derivative and writes the sensor."""
    memory = ProcessMemory()
    memory.write("inflow", 3.0)
    sim = PlantSim(
        PlantModel(_TANK),
        memory,
        sensors=("level",),
        actuators=("inflow",),
        step_ms=1000,
    )
    sim.step()
    assert memory.snapshot()["level"] == pytest.approx(4.0)  # 2 + 1s * (3 - 1)
    sim.step()
    assert memory.snapshot()["level"] == pytest.approx(6.0)  # accrues across steps


def test_actuator_absent_reads_as_zero() -> None:
    """An actuator with no value yet feeds the model as 0.0."""
    memory = ProcessMemory()
    sim = PlantSim(
        PlantModel(_TANK),
        memory,
        sensors=("level",),
        actuators=("inflow",),
        step_ms=1000,
    )
    sim.step()
    assert memory.snapshot()["level"] == pytest.approx(1.0)  # 2 + 1s * (0 - 1)


def test_sensor_publishes_a_measured_quantity_that_is_not_a_state() -> None:
    """A sensor reads what outputs() measures, here a flow the state determines."""
    memory = ProcessMemory()
    sim = PlantSim(
        PlantModel(_FLOWMETER),
        memory,
        sensors=("level", "outflow"),
        actuators=(),
        step_ms=1000,
    )
    assert memory.snapshot()["outflow"] == pytest.approx(2.0)  # 0.5 * 4
    sim.step()
    assert memory.snapshot()["level"] == pytest.approx(2.0)  # 4 + 1s * (-2)
    assert memory.snapshot()["outflow"] == pytest.approx(1.0)


def test_state_is_not_published_unless_measured() -> None:
    """A state variable no sensor declares stays inside the model."""
    memory = ProcessMemory()
    script = _FLOWMETER.replace('"level", "outflow"', '"outflow",').replace(
        '"level": state["level"], ', ""
    )
    PlantSim(PlantModel(script), memory, sensors=("outflow",), actuators=(), step_ms=100)
    assert "level" not in memory.snapshot()


def test_sensor_missing_from_outputs_fails_at_start() -> None:
    """A declared sensor outputs() does not report is a ScriptError, not a silent zero."""
    with pytest.raises(ScriptError, match=r"does not return sensor\(s\) \['pressure'\]"):
        PlantSim(
            PlantModel(_TANK + 'SENSORS = ("level", "pressure")\n'),
            ProcessMemory(),
            sensors=("level", "pressure"),
            actuators=("inflow",),
            step_ms=100,
        )


def test_sensor_dropped_by_outputs_mid_run_fails_the_step() -> None:
    """outputs() that stops reporting a declared sensor fails that step."""
    sim = PlantSim(
        PlantModel(_VANISHING), ProcessMemory(), sensors=("level",), actuators=(), step_ms=1000
    )
    with pytest.raises(ScriptError, match="no longer returns sensor 'level'"):
        sim.step()


def test_a_derivative_of_no_state_fails_the_step() -> None:
    """A rate under a name initial() does not hold is an error, not a new state nobody reads."""
    memory = ProcessMemory()
    script = (
        "SENSORS = ('level',)\n"
        "def initial():\n    return {'level': 1.0}\n"
        "def derivatives(state, inputs):\n    return {'level': 1.0, 'levle': 1.0}\n"
        "def outputs(state, inputs):\n    return {'level': state['level']}\n"
    )
    sim = PlantSim(PlantModel(script), memory, sensors=("level",), actuators=(), step_ms=1000)
    with pytest.raises(ScriptError, match="returns 'levle', not a state of initial"):
        sim.step()


def test_a_state_without_a_derivative_stays_constant() -> None:
    """A state derivatives() does not name is a constant of the model."""
    memory = ProcessMemory()
    script = (
        "SENSORS = ('level',)\n"
        "def initial():\n    return {'level': 1.0, 'rate': 2.0}\n"
        "def derivatives(state, inputs):\n    return {'level': state['rate']}\n"
        "def outputs(state, inputs):\n    return {'level': state['level']}\n"
    )
    sim = PlantSim(PlantModel(script), memory, sensors=("level",), actuators=(), step_ms=1000)
    sim.step()
    sim.step()
    assert memory.snapshot()["level"] == pytest.approx(5.0)


def test_step_uses_fixed_dt() -> None:
    """The integration step is the constant dt derived from step_ms."""
    memory = ProcessMemory()
    memory.write("actuator", 4.0)
    sim = PlantSim(
        PlantModel(_RECORD_INPUT),
        memory,
        sensors=("echo",),
        actuators=("actuator",),
        step_ms=250,
    )
    assert sim.dt == pytest.approx(0.25)
    sim.step()
    assert memory.snapshot()["echo"] == pytest.approx(1.0)  # 0 + 0.25 * 4


def test_model_rejects_syntax_error() -> None:
    """A script that does not compile is a ScriptError."""
    with pytest.raises(ScriptError, match="does not compile"):
        PlantModel("def derivatives(state, inputs)\n    pass")


def test_a_model_function_that_exits_is_an_error() -> None:
    """A model function that calls sys.exit is a ScriptError naming its line, not a silent end."""
    model = PlantModel(_TANK + "def initial():\n    raise SystemExit(0)\n")
    line = _TANK.count("\n") + 2
    with pytest.raises(ScriptError, match=rf"initial\(\) failed at line {line}: SystemExit"):
        model.initial()


def test_model_rejects_missing_initial() -> None:
    """A script without an initial function is a ScriptError."""
    with pytest.raises(ScriptError, match="must define a callable 'initial'"):
        PlantModel("def derivatives(state, inputs):\n    return {}")


def test_model_rejects_missing_derivatives() -> None:
    """A script without a derivatives function is a ScriptError."""
    with pytest.raises(ScriptError, match="must define a callable 'derivatives'"):
        PlantModel("def initial():\n    return {}")


def test_model_rejects_missing_outputs() -> None:
    """A script without an outputs function is a ScriptError: no sensor would be measured."""
    with pytest.raises(ScriptError, match="must define a callable 'outputs'"):
        PlantModel("def initial():\n    return {}\ndef derivatives(state, inputs):\n    return {}")


def test_model_rejects_non_callable() -> None:
    """A script whose model function is not callable is a ScriptError."""
    with pytest.raises(ScriptError, match="must define a callable"):
        PlantModel("initial = 1\nderivatives = 2")


def test_model_rejects_a_failing_top_level() -> None:
    """A script whose top-level code raises is a ScriptError."""
    with pytest.raises(ScriptError, match="failed to load"):
        PlantModel("raise RuntimeError('boom')")


def test_initial_rejects_a_failing_or_non_numeric_state() -> None:
    """An initial() that raises or returns a non-number is a ScriptError."""
    derivatives = (
        "def derivatives(state, inputs):\n    return {}\n"
        "def outputs(state, inputs):\n    return {}\n"
    )
    with pytest.raises(ScriptError, match="initial"):
        PlantModel("def initial():\n    return 1 / 0\n" + derivatives).initial()
    with pytest.raises(ScriptError, match="initial"):
        PlantModel("def initial():\n    return {'level': 'x'}\n" + derivatives).initial()


def test_outputs_rejects_a_failing_or_non_numeric_measurement() -> None:
    """An outputs() that raises or returns a non-number is a ScriptError."""
    model = "def initial():\n    return {}\ndef derivatives(state, inputs):\n    return {}\n"
    failing = model + "def outputs(state, inputs):\n    return 1 / 0\n"
    non_numeric = model + "def outputs(state, inputs):\n    return {'level': 'x'}\n"
    with pytest.raises(ScriptError, match="outputs"):
        PlantModel(failing).outputs({}, {})
    with pytest.raises(ScriptError, match="outputs"):
        PlantModel(non_numeric).outputs({}, {})


_DECLARED = """
SENSORS = ("level",)
ACTUATORS = ["inflow"]

def initial():
    return {"level": 2.0}

def derivatives(state, inputs):
    return {"level": inputs["inflow"]}

def outputs(state, inputs):
    return {"level": state["level"]}
"""


def _declared_sim(source: str, sensors: tuple[str, ...], actuators: tuple[str, ...]) -> PlantSim:
    """Build a plant from source wired with sensors and actuators."""
    return PlantSim(
        PlantModel(source), ProcessMemory(), sensors=sensors, actuators=actuators, step_ms=100
    )


def test_declared_constants_matching_the_wiring_start() -> None:
    """SENSORS and ACTUATORS equal to the wiring, in any order, let the plant start."""
    model = PlantModel(_DECLARED)
    assert (model.sensors, model.actuators) == (("level",), ("inflow",))
    _declared_sim(_DECLARED, ("level",), ("inflow",))


@pytest.mark.parametrize(
    ("sensors", "actuators", "message"),
    [
        (("level", "temp"), ("inflow",), "SENSORS is \\['level'\\]"),
        (("level",), (), "ACTUATORS is \\['inflow'\\]"),
    ],
)
def test_declared_constants_differing_from_the_wiring_fail(
    sensors: tuple[str, ...], actuators: tuple[str, ...], message: str
) -> None:
    """A constant that drifted from the wiring the backend read fails at start."""
    with pytest.raises(ScriptError, match=message):
        _declared_sim(_DECLARED, sensors, actuators)


def test_outputs_returning_more_than_sensors_fails_when_declared() -> None:
    """With SENSORS declared, outputs() must return exactly them."""
    source = _FLOWMETER + 'SENSORS = ("level",)\n'
    with pytest.raises(ScriptError, match="returns \\['outflow'\\], not listed in SENSORS"):
        _declared_sim(source, ("level",), ())


@pytest.mark.parametrize(
    "constant", ['SENSORS = "level"', "SENSORS = (1,)", 'ACTUATORS = {"a": 1}']
)
def test_a_signal_constant_that_is_not_a_list_of_strings_fails(constant: str) -> None:
    """A constant rebound to anything but a tuple or list of strings is refused."""
    with pytest.raises(ScriptError, match="must be a tuple or list of strings"):
        PlantModel(_TANK + constant)
