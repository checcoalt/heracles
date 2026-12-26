"""The plant driver: integrate an authored physics model once per step.

The script (the spec's ``plant.script``) runs with the function-block library
in scope and defines three functions:

* ``initial() -> dict``: the state at startup, one key per state variable;
* ``derivatives(state, inputs) -> dict``: ``dx/dt`` per state variable, given
  the actuators as inputs; one it leaves out stays constant;
* ``outputs(state, inputs) -> dict``: what the sensors measure; every declared
  sensor must be a key.

It declares its signals as module constants, ``SENSORS`` and ``ACTUATORS``,
each a tuple or list of string literals the backend reads without running the
script. At start the constants must match the wiring and ``outputs()`` must
return exactly ``SENSORS``.

Each step reads the actuators, advances the state by forward Euler over
``step_ms / 1000`` seconds and writes the sensors. The script runs unrestricted
inside the node's container.
"""

from __future__ import annotations

from collections.abc import Callable, Mapping
from typing import cast

from runner.process_memory import ProcessMemory, SignalValue
from runner.runtimes.script import check_declared, declared_names, failure, load_script
from runner.runtimes.stepper import Stepper, StepperError

#: The model's interface: state given to a fresh model, its derivatives, and
#: what its sensors measure.
_Initial = Callable[[], Mapping[str, float]]
_Derivatives = Callable[[Mapping[str, float], Mapping[str, float]], Mapping[str, float]]
_Outputs = Callable[[Mapping[str, float], Mapping[str, float]], Mapping[str, float]]


#: The name the plant script is compiled under, which locates its lines in a traceback.
_FILENAME = "<plant-script>"


class ModelError(StepperError):
    """A plant script that does not compile or lacks its required functions."""


class PlantModel:
    """A compiled physics model: its ``initial``, ``derivatives`` and ``outputs`` functions.

    Compiling runs the script once in a namespace holding the block library, so
    any top-level block instances it creates persist and the captured functions
    close over them.
    """

    def __init__(self, source: str) -> None:
        """Compile the script source and capture its model functions and signal constants.

        ``sensors`` and ``actuators`` are the script's ``SENSORS`` and
        ``ACTUATORS``.

        Raises:
            ModelError: if the source does not compile, its top-level code
                raises, it does not define a callable ``initial``,
                ``derivatives`` and ``outputs``, or a signal constant is not
                a tuple or list of strings.
        """
        namespace = load_script(source, "plant script", _FILENAME, ModelError)
        self._initial = cast("_Initial", _require(namespace, "initial"))
        self._derivatives = cast("_Derivatives", _require(namespace, "derivatives"))
        self._outputs = cast("_Outputs", _require(namespace, "outputs"))
        self.sensors = declared_names(namespace, "SENSORS", "plant script", ModelError)
        self.actuators = declared_names(namespace, "ACTUATORS", "plant script", ModelError)

    def initial(self) -> dict[str, float]:
        """Return a fresh copy of the model's initial state.

        Raises:
            ModelError: if ``initial`` raises or returns a non-numeric state.
        """
        return _numbers("initial", self._initial)

    def derivatives(
        self, state: Mapping[str, float], inputs: Mapping[str, float]
    ) -> dict[str, float]:
        """Return ``dx/dt`` for the current state and actuator inputs.

        Raises:
            ModelError: if ``derivatives`` raises or returns a non-numeric rate.
        """
        return _numbers("derivatives", lambda: self._derivatives(state, inputs))

    def outputs(self, state: Mapping[str, float], inputs: Mapping[str, float]) -> dict[str, float]:
        """Return what the sensors measure for the current state and actuator inputs.

        Raises:
            ModelError: if ``outputs`` raises or returns a non-numeric value.
        """
        return _numbers("outputs", lambda: self._outputs(state, inputs))


def _numbers(function: str, call: Callable[[], Mapping[str, float]]) -> dict[str, float]:
    """Call one of the model's functions and return its mapping with float values.

    Raises:
        ModelError: if the call raises or exits, or a value is not a number,
            naming the function and the script line.
    """
    try:
        return {name: float(value) for name, value in call().items()}
    except (Exception, SystemExit) as error:
        message = failure(f"plant script's {function}() failed", _FILENAME, error)
        raise ModelError(message) from error


class PlantSim(Stepper):
    """A fixed-step integrator: advance a model against process memory each step.

    Each ``step`` reads the actuators, integrates the state one ``dt`` of
    ``step_ms / 1000`` seconds with forward Euler and writes the sensors back.
    Identical updates require identical model state, behavior, and input samples.
    """

    has_initial_outputs = True

    def __init__(
        self,
        model: PlantModel,
        memory: ProcessMemory,
        *,
        sensors: tuple[str, ...],
        actuators: tuple[str, ...],
        step_ms: int,
    ) -> None:
        """Wire the integrator to its model, memory, and I/O at a fixed ``step_ms``.

        Raises:
            ModelError: if the script's ``SENSORS`` or ``ACTUATORS`` differ
                from the wiring, or its ``outputs()`` does not return exactly
                ``SENSORS``, so a
                misnamed sensor fails at start rather than publishing a
                silent zero.
        """
        super().__init__(step_ms)
        check_declared(model.sensors, sensors, "SENSORS", "plant script", ModelError)
        check_declared(model.actuators, actuators, "ACTUATORS", "plant script", ModelError)
        self._model = model
        self._memory = memory
        self._sensors = sensors
        self._actuators = actuators
        self._state = model.initial()
        measured = model.outputs(dict(self._state), self._inputs())
        missing = [name for name in sensors if name not in measured]
        if missing:
            raise ModelError(f"plant script's outputs() does not return sensor(s) {missing}")
        extra = sorted(set(measured) - set(sensors))
        if extra:
            raise ModelError(f"plant script's outputs() returns {extra}, not listed in SENSORS")
        self._publish(measured)

    def step(self) -> None:
        """Integrate one step: read actuators, advance state, write sensors.

        Raises:
            ModelError: if a function of the script fails, ``derivatives()``
                names something that is not a state of ``initial()``, or
                ``outputs()`` drops a sensor.
        """
        inputs = self._inputs()
        rates = self._model.derivatives(dict(self._state), inputs)
        for name, rate in rates.items():
            if name not in self._state:
                raise ModelError(
                    f"plant script's derivatives() returns {name!r}, not a state of initial()"
                )
            self._state[name] += self.dt * rate
        self._publish(self._model.outputs(dict(self._state), inputs))

    def _inputs(self) -> dict[str, float]:
        """Read each actuator's current value from process memory."""
        return {name: float(self._memory.get(name, 0.0)) for name in self._actuators}

    def _publish(self, measured: Mapping[str, float]) -> None:
        """Write each sensor's measured value into process memory.

        Raises:
            ModelError: if ``outputs()`` stops reporting a declared sensor.
        """
        for name in self._sensors:
            if name not in measured:
                raise ModelError(f"plant script's outputs() no longer returns sensor {name!r}")
            value: SignalValue = measured[name]
            self._memory.write(name, value)


def _require(namespace: dict[str, object], name: str) -> object:
    """Return a callable the script must define, or raise ``ModelError``.

    Raises:
        ModelError: if ``name`` is missing or is not callable.
    """
    value = namespace.get(name)
    if not callable(value):
        raise ModelError(f"plant script must define a callable {name!r}")
    return value
