"""The FMU plant driver: integrate an FMI 2.0 co-simulation unit once per step.

A plant's model may be a Functional Mock-up Unit (the spec's ``plant.fmu``)
instead of a script. `FmuPlant` gives it `PlantSim`'s contract: read actuators,
advance one ``dt``, write sensors. The model description is read with the
standard library, not fmpy's reader: that one imports lxml, which turns the
GIL back on in a free-threaded interpreter.
"""

from __future__ import annotations

import shutil
import tempfile
import xml.etree.ElementTree as ET
from dataclasses import dataclass
from pathlib import Path

from fmpy import extract
from fmpy.fmi2 import FMU2Slave

from runner.process_memory import ProcessMemory, SignalValue
from runner.protocols.base import saturate
from runner.runtimes.stepper import Stepper, StepperError


class FmuError(StepperError):
    """An FMU that cannot be loaded, or a sensor/actuator it does not declare."""


#: The largest model description read, in bytes.
MAX_MODEL_DESCRIPTION_BYTES = 64 * 1024 * 1024

#: The FMI types a signal may have. Each has its own value references, except
#: an Enumeration, which is read and written as an Integer.
_SIGNAL_TYPES = frozenset({"Real", "Integer", "Enumeration", "Boolean"})

#: The range of an FMI 2.0 Integer.
_INT_MIN, _INT_MAX = -(2**31), 2**31 - 1


@dataclass(frozen=True)
class Variable:
    """An FMU variable: its FMI type and its value reference within that type."""

    fmi_type: str
    ref: int


@dataclass(frozen=True)
class ModelDescription:
    """What the slave needs from ``modelDescription.xml``: its identity and variables."""

    guid: str
    model_identifier: str
    variables: dict[str, Variable]


def read_model_description(unzip_dir: str) -> ModelDescription:
    """Read the FMI 2.0 co-simulation description of the FMU unzipped in unzip_dir.

    Raises:
        FmuError: if the description is missing, larger than
            `MAX_MODEL_DESCRIPTION_BYTES`, malformed, not FMI 2.0, without a
            co-simulation interface or a guid, or has a variable without a
            value reference.
    """
    path = Path(unzip_dir) / "modelDescription.xml"
    try:
        size = path.stat().st_size
        if size > MAX_MODEL_DESCRIPTION_BYTES:
            raise FmuError(f"model description larger than {MAX_MODEL_DESCRIPTION_BYTES} bytes")
        # Expat >= 2.4 caps entity expansion and ElementTree fetches no external entity
        root = ET.fromstring(path.read_bytes())  # noqa: S314 -- the node's own FMU, size-capped
    except (OSError, ET.ParseError) as error:
        raise FmuError(f"cannot read the model description: {error}") from error
    if not root.get("fmiVersion", "").startswith("2."):
        raise FmuError(f"FMI {root.get('fmiVersion')!r} is not FMI 2.0")
    co_simulation = root.find("CoSimulation")
    if co_simulation is None or not co_simulation.get("modelIdentifier"):
        raise FmuError("the FMU does not declare a co-simulation interface")
    guid = root.get("guid")
    if not guid:
        raise FmuError("the model description has no guid")
    variables: dict[str, Variable] = {}
    for variable in root.iterfind("ModelVariables/ScalarVariable"):
        name, reference = variable.get("name"), variable.get("valueReference", "")
        if not name or not reference.isdigit():
            raise FmuError(f"variable {name!r} has no valueReference")
        fmi_type = next((child.tag for child in variable if child.tag != "Annotations"), "")
        variables[name] = Variable(fmi_type, int(reference))
    return ModelDescription(guid, co_simulation.get("modelIdentifier", ""), variables)


class FmuModel:
    """A loaded FMI 2.0 co-simulation slave: its variables and I/O calls.

    It unzips the FMU into a private temporary directory, which `close` removes.
    """

    def __init__(self, path: str) -> None:
        """Load the FMU at ``path`` and bring its slave instance up.

        Raises:
            FmuError: if the archive cannot be unzipped, its model description
                cannot be read, or the slave does not instantiate.
        """
        self._unzip_dir = tempfile.mkdtemp(prefix="heracles-fmu-")
        try:
            extract(path, unzipdir=self._unzip_dir)
            description = read_model_description(self._unzip_dir)
            self._variables = description.variables
            self._fmu = FMU2Slave(
                guid=description.guid,
                modelIdentifier=description.model_identifier,
                unzipDirectory=self._unzip_dir,
                instanceName="plant",
            )
            self._fmu.instantiate()
        except FmuError:
            shutil.rmtree(self._unzip_dir, ignore_errors=True)
            raise
        except Exception as error:
            shutil.rmtree(self._unzip_dir, ignore_errors=True)
            raise FmuError(f"failed to load FMU {path!r}: {error}") from error
        try:
            self._fmu.setupExperiment(startTime=0.0)
            self._fmu.enterInitializationMode()
            self._fmu.exitInitializationMode()
        except Exception as error:
            self.close()
            raise FmuError(f"failed to initialize FMU {path!r}: {error}") from error

    def signals(self, names: tuple[str, ...]) -> dict[str, Variable]:
        """Return the variable behind each of ``names``.

        Raises:
            FmuError: if a name is not a variable the FMU declares, or its type
                is not one a signal may have (a String).
        """
        found: dict[str, Variable] = {}
        for name in names:
            variable = self._variables.get(name)
            if variable is None:
                raise FmuError(f"FMU does not declare variable {name!r}")
            if variable.fmi_type not in _SIGNAL_TYPES:
                raise FmuError(f"FMU variable {name!r} is a {variable.fmi_type}, not a signal")
            found[name] = variable
        return found

    def write(self, variable: Variable, value: SignalValue) -> None:
        """Write an input into the FMU before a step, as the variable's own type."""
        match variable.fmi_type:
            case "Real":
                self._fmu.setReal([variable.ref], [float(value)])
            case "Boolean":
                self._fmu.setBoolean([variable.ref], [bool(value)])
            case _:
                self._fmu.setInteger([variable.ref], [saturate(value, _INT_MIN, _INT_MAX)[0]])

    def read(self, variable: Variable) -> SignalValue:
        """Read an output from the FMU, as the variable's own type."""
        value: SignalValue
        match variable.fmi_type:
            case "Real":
                (value,) = self._fmu.getReal([variable.ref])
            case "Boolean":
                value = bool(self._fmu.getBoolean([variable.ref])[0])
            case _:
                (value,) = self._fmu.getInteger([variable.ref])
        return value

    def do_step(self, current_time: float, step_size: float) -> None:
        """Advance the co-simulation slave by one communication step."""
        self._fmu.doStep(currentCommunicationPoint=current_time, communicationStepSize=step_size)

    def close(self) -> None:
        """Terminate the slave instance and remove its unzip directory."""
        try:
            self._fmu.terminate()
        finally:
            self._fmu.freeInstance()
            shutil.rmtree(self._unzip_dir, ignore_errors=True)


class FmuPlant(Stepper):
    """A fixed-step FMU integrator: advance a co-simulation slave each step.

    The FMU-backed counterpart of `runtimes.plant.PlantSim`.
    """

    has_initial_outputs = True

    def __init__(
        self,
        path: str,
        memory: ProcessMemory,
        *,
        sensors: tuple[str, ...],
        actuators: tuple[str, ...],
        step_ms: int,
    ) -> None:
        """Load the FMU at ``path`` and wire it to memory and I/O at ``step_ms``.

        Raises:
            FmuError: if the FMU cannot be loaded, or a sensor or actuator is
                not a variable of it that can be a signal.
        """
        super().__init__(step_ms)
        self._memory = memory
        self._steps = 0
        self._model = FmuModel(path)
        try:
            self._sensors = self._model.signals(sensors)
            self._actuators = self._model.signals(actuators)
            self._publish_sensors()
        except BaseException:
            self._model.close()
            raise

    def step(self) -> None:
        """Integrate one step: read actuators, advance the FMU, write sensors.

        Raises:
            FmuError: if the FMU refuses an input, the step or an output read.
        """
        try:
            for name, variable in self._actuators.items():
                self._model.write(variable, self._memory.get(name, 0.0))
            # Time from the step count, so float error does not accumulate.
            self._model.do_step(self._steps * self.dt, self.dt)
            self._publish_sensors()
        except Exception as error:
            raise FmuError(f"FMU step {self._steps} failed: {error!r}") from error
        self._steps += 1

    def _publish_sensors(self) -> None:
        """Write each sensor's current FMU output into process memory."""
        for name, variable in self._sensors.items():
            self._memory.write(name, self._model.read(variable))

    def close(self) -> None:
        """Terminate the FMU slave instance and release its unzip directory."""
        self._model.close()
