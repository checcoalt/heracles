"""Tests for the plant driver: model compilation, fixed-step integration, I/O."""

import pytest

from runner.process_memory import ProcessMemory
from runner.runtimes.plant import ModelError, PlantModel, PlantSim

_TANK = """
def initial():
    return {"level": 2.0}

def derivatives(state, inputs):
    return {"level": inputs["inflow"] - 1.0}

def outputs(state, inputs):
    return {"level": state["level"]}
"""

# A flowmeter on the outlet: a measurement the state determines, not a state.
_FLOWMETER = """
def initial():
    return {"level": 4.0}

def derivatives(state, inputs):
    return {"level": -0.5 * state["level"]}

def outputs(state, inputs):
    return {"level": state["level"], "outflow": 0.5 * state["level"]}
"""

_RECORD_INPUT = """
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
    PlantSim(PlantModel(_FLOWMETER), memory, sensors=("outflow",), actuators=(), step_ms=100)
    assert "level" not in memory.snapshot()


def test_sensor_missing_from_outputs_fails_at_start() -> None:
    """A declared sensor outputs() does not report is a ModelError, not a silent zero."""
    with pytest.raises(ModelError, match=r"does not return sensor\(s\) \['pressure'\]"):
        PlantSim(
            PlantModel(_TANK),
            ProcessMemory(),
            sensors=("level", "pressure"),
            actuators=(),
            step_ms=100,
        )


def test_sensor_dropped_by_outputs_mid_run_fails_the_step() -> None:
    """outputs() that stops reporting a declared sensor fails that step."""
    sim = PlantSim(
        PlantModel(_VANISHING), ProcessMemory(), sensors=("level",), actuators=(), step_ms=1000
    )
    with pytest.raises(ModelError, match="no longer returns sensor 'level'"):
        sim.step()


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


def test_step_rejects_non_positive() -> None:
    """A non-positive step is an error."""
    with pytest.raises(ValueError, match="step_ms must be positive"):
        PlantSim(
            PlantModel(_TANK),
            ProcessMemory(),
            sensors=("level",),
            actuators=(),
            step_ms=0,
        )


def test_model_rejects_syntax_error() -> None:
    """A script that does not compile is a ModelError."""
    with pytest.raises(ModelError, match="does not compile"):
        PlantModel("def derivatives(state, inputs)\n    pass")


def test_model_rejects_missing_initial() -> None:
    """A script without an initial function is a ModelError."""
    with pytest.raises(ModelError, match="must define a callable 'initial'"):
        PlantModel("def derivatives(state, inputs):\n    return {}")


def test_model_rejects_missing_derivatives() -> None:
    """A script without a derivatives function is a ModelError."""
    with pytest.raises(ModelError, match="must define a callable 'derivatives'"):
        PlantModel("def initial():\n    return {}")


def test_model_rejects_missing_outputs() -> None:
    """A script without an outputs function is a ModelError: no sensor would be measured."""
    with pytest.raises(ModelError, match="must define a callable 'outputs'"):
        PlantModel("def initial():\n    return {}\ndef derivatives(state, inputs):\n    return {}")


def test_model_rejects_non_callable() -> None:
    """A script whose model function is not callable is a ModelError."""
    with pytest.raises(ModelError, match="must define a callable"):
        PlantModel("initial = 1\nderivatives = 2")


def test_model_rejects_a_failing_top_level() -> None:
    """A script whose top-level code raises is a ModelError."""
    with pytest.raises(ModelError, match="failed to load"):
        PlantModel("raise RuntimeError('boom')")


def test_initial_rejects_a_failing_or_non_numeric_state() -> None:
    """An initial() that raises or returns a non-number is a ModelError."""
    derivatives = (
        "def derivatives(state, inputs):\n    return {}\n"
        "def outputs(state, inputs):\n    return {}\n"
    )
    with pytest.raises(ModelError, match="initial"):
        PlantModel("def initial():\n    return 1 / 0\n" + derivatives).initial()
    with pytest.raises(ModelError, match="initial"):
        PlantModel("def initial():\n    return {'level': 'x'}\n" + derivatives).initial()


def test_outputs_rejects_a_failing_or_non_numeric_measurement() -> None:
    """An outputs() that raises or returns a non-number is a ModelError."""
    model = "def initial():\n    return {}\ndef derivatives(state, inputs):\n    return {}\n"
    failing = model + "def outputs(state, inputs):\n    return 1 / 0\n"
    non_numeric = model + "def outputs(state, inputs):\n    return {'level': 'x'}\n"
    with pytest.raises(ModelError, match="outputs"):
        PlantModel(failing).outputs({}, {})
    with pytest.raises(ModelError, match="outputs"):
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


def test_a_legacy_script_has_no_declared_constants() -> None:
    """A script without the constants reports None for both."""
    model = PlantModel(_TANK)
    assert (model.sensors, model.actuators) == (None, None)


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
    with pytest.raises(ModelError, match=message):
        _declared_sim(_DECLARED, sensors, actuators)


def test_outputs_returning_more_than_sensors_fails_when_declared() -> None:
    """With SENSORS declared, outputs() must return exactly them."""
    source = 'SENSORS = ("level",)\nACTUATORS = ()\n' + _FLOWMETER
    with pytest.raises(ModelError, match="returns \\['outflow'\\], not listed in SENSORS"):
        _declared_sim(source, ("level",), ())


def test_outputs_returning_more_than_sensors_is_kept_for_a_legacy_script() -> None:
    """A legacy script may still return extra keys, as before."""
    _declared_sim(_FLOWMETER, ("level",), ())


@pytest.mark.parametrize(
    "constant", ['SENSORS = "level"', "SENSORS = (1,)", 'ACTUATORS = {"a": 1}']
)
def test_a_signal_constant_that_is_not_a_list_of_strings_fails(constant: str) -> None:
    """A constant rebound to anything but a tuple or list of strings is refused."""
    with pytest.raises(ModelError, match="must be a tuple or list of strings"):
        PlantModel(constant + "\n" + _TANK)
