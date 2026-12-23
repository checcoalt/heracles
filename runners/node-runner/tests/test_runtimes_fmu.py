"""Tests for the FMU plant driver: model loading and fixed-step integration.

Mirrors test_runtimes_plant.py's coverage of the script-backed integrator,
against the `tank_fmu` fixture (conftest.py): the same tank model (initial
``level`` 2.0, ``level' = inflow - 1.0``), so the two backends are held to the
same known-answer standard.
"""

import subprocess
import sys
import tempfile
import zipfile
from pathlib import Path

import pytest

from runner.process_memory import ProcessMemory
from runner.runtimes import fmu
from runner.runtimes.fmu import FmuError, FmuPlant


def test_initial_state_published_before_first_step(tank_fmu: Path) -> None:
    """A sensor reads the FMU's start value before any step runs."""
    memory = ProcessMemory()
    plant = FmuPlant(str(tank_fmu), memory, sensors=("level",), actuators=("inflow",), step_ms=1000)
    assert memory.snapshot()["level"] == pytest.approx(2.0)
    plant.close()


def test_step_integrates_forward_euler(tank_fmu: Path) -> None:
    """One step advances the FMU by dt and writes the sensor back."""
    memory = ProcessMemory()
    memory.write("inflow", 3.0)
    plant = FmuPlant(str(tank_fmu), memory, sensors=("level",), actuators=("inflow",), step_ms=1000)
    plant.step()
    assert memory.snapshot()["level"] == pytest.approx(4.0)  # 2 + 1s * (3 - 1)
    plant.step()
    assert memory.snapshot()["level"] == pytest.approx(6.0)  # accrues across steps
    plant.close()


def test_actuator_absent_reads_as_zero(tank_fmu: Path) -> None:
    """An actuator with no value yet feeds the FMU as 0.0."""
    memory = ProcessMemory()
    plant = FmuPlant(str(tank_fmu), memory, sensors=("level",), actuators=("inflow",), step_ms=1000)
    plant.step()
    assert memory.snapshot()["level"] == pytest.approx(1.0)  # 2 + 1s * (0 - 1)
    plant.close()


def test_step_uses_fixed_dt(tank_fmu: Path) -> None:
    """The integration step is the constant dt derived from step_ms."""
    memory = ProcessMemory()
    memory.write("inflow", 4.0)
    plant = FmuPlant(str(tank_fmu), memory, sensors=("level",), actuators=("inflow",), step_ms=250)
    assert plant.dt == pytest.approx(0.25)
    plant.step()
    assert memory.snapshot()["level"] == pytest.approx(2.75)  # 2 + 0.25 * (4 - 1)
    plant.close()


def test_missing_archive_is_an_fmu_error(tmp_path: Path) -> None:
    """A path that does not resolve to an FMU archive is an FmuError."""
    with pytest.raises(FmuError, match="failed to load FMU"):
        FmuPlant(
            str(tmp_path / "missing.fmu"),
            ProcessMemory(),
            sensors=("level",),
            actuators=(),
            step_ms=100,
        )


def _record_unzip_dirs(monkeypatch: pytest.MonkeyPatch) -> list[str]:
    """Record every unzip directory the FMU loader creates."""
    made: list[str] = []
    real_mkdtemp = tempfile.mkdtemp

    def mkdtemp(prefix: str) -> str:
        made.append(real_mkdtemp(prefix=prefix))
        return made[-1]

    monkeypatch.setattr("runner.runtimes.fmu.tempfile.mkdtemp", mkdtemp)
    return made


def test_unknown_sensor_is_an_fmu_error(tank_fmu: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    """A sensor the FMU does not declare is an FmuError, and the loaded FMU is released."""
    made = _record_unzip_dirs(monkeypatch)
    with pytest.raises(FmuError, match="pressure"):
        FmuPlant(
            str(tank_fmu),
            ProcessMemory(),
            sensors=("pressure",),
            actuators=("inflow",),
            step_ms=100,
        )
    assert len(made) == 1
    assert not Path(made[0]).exists()


def test_unknown_actuator_is_an_fmu_error(tank_fmu: Path) -> None:
    """An actuator the FMU does not declare is an FmuError."""
    with pytest.raises(FmuError, match="pump"):
        FmuPlant(
            str(tank_fmu),
            ProcessMemory(),
            sensors=("level",),
            actuators=("pump",),
            step_ms=100,
        )


def test_close_releases_the_unzip_directory(
    tank_fmu: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    """Closing frees the FMU instance and removes the directory it was unzipped into."""
    made = _record_unzip_dirs(monkeypatch)
    plant = FmuPlant(
        str(tank_fmu), ProcessMemory(), sensors=("level",), actuators=("inflow",), step_ms=100
    )
    assert Path(made[0]).is_dir()
    plant.close()
    assert not Path(made[0]).exists()


def test_a_failing_step_is_an_fmu_error(tank_fmu: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    """An FMU refusing a step fails it as an FmuError naming the step, not as fmpy's own error."""
    memory = ProcessMemory()
    plant = FmuPlant(str(tank_fmu), memory, sensors=("level",), actuators=("inflow",), step_ms=1000)
    plant.step()

    def refuse(current_time: float, step_size: float) -> None:
        raise RuntimeError("fmi2DoStep returned fmi2Error")

    monkeypatch.setattr(plant._model, "do_step", refuse)
    with pytest.raises(FmuError, match=r"FMU step 1 failed: RuntimeError"):
        plant.step()
    plant.close()


def test_loading_an_fmu_never_imports_lxml(tank_fmu: Path) -> None:
    """The model description is read without lxml, which turns the GIL back on."""
    script = (
        "import sys\n"
        "from runner.process_memory import ProcessMemory\n"
        "from runner.runtimes.fmu import FmuPlant\n"
        f"plant = FmuPlant({str(tank_fmu)!r}, ProcessMemory(), sensors=('level',),"
        " actuators=('inflow',), step_ms=100)\n"
        "plant.step()\n"
        "plant.close()\n"
        "print('lxml' in sys.modules)\n"
    )
    result = subprocess.run(
        [sys.executable, "-c", script], capture_output=True, text=True, check=True, timeout=60
    )
    assert result.stdout.strip() == "False"


def _fmu_with(tmp_path: Path, description: bytes) -> Path:
    """Write an FMU archive holding only the given model description."""
    archive = tmp_path / "model.fmu"
    with zipfile.ZipFile(archive, "w") as zf:
        zf.writestr("modelDescription.xml", description)
    return archive


_V2 = b'<fmiModelDescription fmiVersion="2.0" guid="{g}" modelName="m">'


@pytest.mark.parametrize(
    ("description", "match"),
    [
        (_V2 + b"<ModelVariables/></fmiModelDescription>", "co-simulation"),
        (
            b'<fmiModelDescription fmiVersion="1.0" guid="{g}"><CoSimulation_StandAlone/>'
            b"</fmiModelDescription>",
            "FMI 2.0",
        ),
        (b"<fmiModelDescription", "model description"),
        (
            _V2 + b'<CoSimulation modelIdentifier="m"/><ModelVariables>'
            b'<ScalarVariable name="x"/></ModelVariables></fmiModelDescription>',
            "valueReference",
        ),
        (
            b'<fmiModelDescription fmiVersion="2.0" modelName="m">'
            b'<CoSimulation modelIdentifier="m"/></fmiModelDescription>',
            "guid",
        ),
    ],
    ids=["no-co-simulation", "fmi-1", "malformed-xml", "variable-without-reference", "no-guid"],
)
def test_an_unusable_model_description_is_an_fmu_error(
    tmp_path: Path, description: bytes, match: str
) -> None:
    """A description the slave cannot be built from fails the load, naming what is wrong."""
    with pytest.raises(FmuError, match=match):
        FmuPlant(
            str(_fmu_with(tmp_path, description)),
            ProcessMemory(),
            sensors=(),
            actuators=(),
            step_ms=100,
        )


def test_an_oversized_model_description_is_refused(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    """A description past the fixed cap is refused before it is parsed."""
    monkeypatch.setattr(fmu, "MAX_MODEL_DESCRIPTION_BYTES", 16)
    with pytest.raises(FmuError, match="larger than 16 bytes"):
        FmuPlant(
            str(_fmu_with(tmp_path, _V2 + b"</fmiModelDescription>")),
            ProcessMemory(),
            sensors=(),
            actuators=(),
            step_ms=100,
        )


def test_each_signal_uses_the_accessors_of_its_type(tank_fmu: Path) -> None:
    """Variables of other types sharing a value reference are not mistaken for each other."""
    memory = ProcessMemory()
    memory.write("inflow", 3.0)
    memory.write("mode", 4.0)
    memory.write("valve", True)
    sensors = ("level", "next_mode", "valve_shut")
    plant = FmuPlant(
        str(tank_fmu), memory, sensors=sensors, actuators=("inflow", "mode", "valve"), step_ms=1000
    )
    values = memory.snapshot()
    assert [values[name] for name in sensors] == [2.0, 1, True]
    plant.step()
    values = memory.snapshot()
    assert [values[name] for name in sensors] == [4.0, 5, False]
    assert [type(values[name]) for name in sensors] == [float, int, bool]
    plant.close()


def test_a_string_signal_is_an_fmu_error(tank_fmu: Path) -> None:
    """A text variable cannot be a signal."""
    with pytest.raises(FmuError, match="'label' is a String"):
        FmuPlant(str(tank_fmu), ProcessMemory(), sensors=("label",), actuators=(), step_ms=100)
