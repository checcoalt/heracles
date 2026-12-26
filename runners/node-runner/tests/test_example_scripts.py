"""The example scripts the web interface writes for a new plant and a new controller."""

from pathlib import Path

from runner.process_memory import ProcessMemory
from runner.runtimes.plant import PlantModel, PlantSim
from runner.runtimes.plc import PlcProgram, PlcScan

_EXAMPLES = Path(__file__).resolve().parents[3] / "frontend/src/screens/scenarioEditor/config"


def test_the_example_controller_holds_the_level_of_the_example_plant() -> None:
    """Both load with the real classes, and the level swings between the two thresholds."""
    model = PlantModel((_EXAMPLES / "plantExample.py").read_text(encoding="utf-8"))
    program = PlcProgram((_EXAMPLES / "controllerExample.py").read_text(encoding="utf-8"))
    # Placed side by side, each reads what the other writes.
    assert program.inputs == model.sensors
    assert program.outputs == model.actuators
    memory = ProcessMemory()
    plant = PlantSim(model, memory, sensors=model.sensors, actuators=model.actuators, step_ms=100)
    controller = PlcScan(
        program, memory, inputs=program.inputs, outputs=program.outputs, step_ms=100
    )
    levels = []
    for _ in range(2000):
        plant.step()
        controller.step()
        levels.append(float(memory.get("level", 0.0)))
    # Past the first filling, the level swings between the thresholds of the controller.
    settled = levels[1000:]
    assert 0.75 < min(settled) < 0.85
    assert 1.15 < max(settled) < 1.25
