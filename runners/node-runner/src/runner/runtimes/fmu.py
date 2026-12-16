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
from runner.runtimes.stepper import dt_seconds


class FmuError(Exception):
    """An FMU that cannot be loaded, or a sensor/actuator it does not declare."""


#: The largest model description read, in bytes.
MAX_MODEL_DESCRIPTION_BYTES = 64 * 1024 * 1024


@dataclass(frozen=True)
class ModelDescription:
    """What the slave needs from ``modelDescription.xml``: its identity and value references."""

    guid: str
    model_identifier: str
    value_refs: dict[str, int]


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
    value_refs: dict[str, int] = {}
    for variable in root.iterfind("ModelVariables/ScalarVariable"):
        name, reference = variable.get("name"), variable.get("valueReference", "")
        if not name or not reference.isdigit():
            raise FmuError(f"variable {name!r} has no valueReference")
        value_refs[name] = int(reference)
    return ModelDescription(guid, co_simulation.get("modelIdentifier", ""), value_refs)


class FmuModel:
    """A loaded FMI 2.0 co-simulation slave: its value references and I/O calls.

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
            self._value_refs = description.value_refs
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

    def value_refs(self, names: tuple[str, ...]) -> list[int]:
        """Return the value references for ``names``.

        Raises:
            FmuError: if a name is not a variable the FMU declares.
        """
        try:
            return [self._value_refs[name] for name in names]
        except KeyError as error:
            raise FmuError(f"FMU does not declare variable {error.args[0]!r}") from error

    def set_real(self, refs: list[int], values: list[float]) -> None:
        """Write real-valued inputs into the FMU before a step."""
        if refs:
            self._fmu.setReal(refs, values)

    def get_real(self, refs: list[int]) -> list[float]:
        """Read real-valued outputs from the FMU after a step."""
        if not refs:
            return []
        return list(self._fmu.getReal(refs))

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


class FmuPlant:
    """A fixed-step FMU integrator: advance a co-simulation slave each step.

    Mirrors `runtimes.plant.PlantSim`'s contract exactly (`dt`, `step`, `close`)
    so `node.py` builds whichever backend the spec names without any
    other part of the runner knowing which one is running.
    """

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
            ValueError: if ``step_ms`` is not positive.
            FmuError: if the FMU cannot be loaded, or names a sensor/actuator it
                does not declare.
        """
        self._memory = memory
        self._sensors = sensors
        self._actuators = actuators
        self._dt = dt_seconds(step_ms)
        self._steps = 0
        self._model = FmuModel(path)
        try:
            self._sensor_refs = self._model.value_refs(sensors)
            self._actuator_refs = self._model.value_refs(actuators)
            self._publish_sensors()
        except BaseException:
            self._model.close()
            raise

    def step(self) -> None:
        """Integrate one step: read actuators, advance the FMU, write sensors.

        Raises:
            FmuError: if the FMU refuses an input, the step or an output read.
        """
        values = [float(self._memory.get(name, 0.0)) for name in self._actuators]
        try:
            self._model.set_real(self._actuator_refs, values)
            # Time from the step count, so float error does not accumulate.
            self._model.do_step(self._steps * self._dt, self._dt)
            self._publish_sensors()
        except Exception as error:
            raise FmuError(f"FMU step {self._steps} failed: {error!r}") from error
        self._steps += 1

    def _publish_sensors(self) -> None:
        """Write each sensor's current FMU output into process memory."""
        for name, value in zip(self._sensors, self._model.get_real(self._sensor_refs), strict=True):
            signal: SignalValue = value
            self._memory.write(name, signal)

    def close(self) -> None:
        """Terminate the FMU slave instance and release its unzip directory."""
        self._model.close()

    @property
    def dt(self) -> float:
        """The fixed integration step in seconds taken each ``step``."""
        return self._dt
