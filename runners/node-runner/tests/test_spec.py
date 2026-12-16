"""Tests for the node spec: the host -> guest JSON contract."""

import copy
import json
from pathlib import Path
from typing import Any

import pytest

from runner import spec

#: A valid logging block, merged into every fixture that does not exercise the
#: logging validation itself.
_LOGGING_JSON = {"level": "info", "format": "text", "io_snapshot_interval_ms": 1000}
#: A valid field-bus block, required by every well-shaped spec fixture below.
_BUS_JSON = {"exchange_timeout_ms": 5000}


def _plant_json() -> dict[str, object]:
    return {
        "name": "tank",
        "runtime": "plant",
        "plant": {
            "script": "def derivatives(state, inputs):\n    return {'level': inputs['inflow']}\n",
            "sensors": ["level"],
            "actuators": ["inflow"],
            "step_ms": 100,
        },
        "protocols": [
            {
                "protocol": "modbus_tcp",
                "role": "server",
                "config": {"port": "502"},
                "signals": {"level": "hr:0"},
            }
        ],
        "logging": _LOGGING_JSON,
        "bus": _BUS_JSON,
    }


def test_load_plant() -> None:
    """A plant spec parses into typed values, including its protocol binding."""
    node = spec.load(json.dumps(_plant_json()))
    assert node.name == "tank"
    assert node.runtime == "plant"
    assert node.controller is None
    assert node.plant is not None
    assert node.plant.script.startswith("def derivatives")
    assert node.plant.fmu == ""
    assert node.plant.sensors == ("level",)
    assert node.plant.actuators == ("inflow",)
    assert node.plant.step_ms == 100
    assert len(node.protocols) == 1
    binding = node.protocols[0]
    assert binding.protocol == "modbus_tcp"
    assert binding.role == "server"
    assert binding.config == {"port": "502"}
    assert binding.signals == {"level": "hr:0"}


def test_load_plant_fmu_source() -> None:
    """A plant spec may carry an FMU source instead of a script."""
    node = spec.load(
        json.dumps(
            {
                "name": "tank",
                "runtime": "plant",
                "plant": {"fmu": "models/tank.fmu", "sensors": ["level"], "step_ms": 10},
                "logging": _LOGGING_JSON,
                "bus": _BUS_JSON,
            }
        )
    )
    assert node.plant is not None
    assert node.plant.fmu == "models/tank.fmu"
    assert node.plant.script == ""


def test_load_plant_device_source() -> None:
    """A plant spec may name a real board instead of a model to integrate."""
    node = spec.load(
        json.dumps(
            {
                "name": "tank",
                "runtime": "plant",
                "plant": {
                    "device": "mcu-a",
                    "sensors": ["level"],
                    "actuators": ["pump"],
                    "step_ms": 50,
                    "handshake_timeout_ms": 5000,
                },
                "logging": _LOGGING_JSON,
                "bus": _BUS_JSON,
            }
        )
    )
    assert node.plant is not None
    assert node.plant.device == "mcu-a"
    assert node.plant.handshake_timeout_ms == 5000
    assert node.plant.script == ""
    assert node.plant.fmu == ""


def test_load_controller() -> None:
    """A controller spec parses the script, field-bus I/O, and scan interval."""
    node = spec.load(
        json.dumps(
            {
                "name": "plc",
                "runtime": "controller",
                "controller": {
                    "script": "line.py",
                    "inputs": ["level"],
                    "outputs": ["inflow"],
                    "step_ms": 50,
                },
                "logging": _LOGGING_JSON,
                "bus": _BUS_JSON,
            }
        )
    )
    assert node.runtime == "controller"
    assert node.plant is None
    assert node.controller is not None
    assert node.controller.script == "line.py"
    assert node.controller.inputs == ("level",)
    assert node.controller.outputs == ("inflow",)
    assert node.controller.step_ms == 50


def test_load_protocol_only_controller() -> None:
    """A controller may carry protocols with no config or signals."""
    node = spec.load(
        json.dumps(
            {
                "name": "plc",
                "runtime": "controller",
                "controller": {"script": "x", "step_ms": 1},
                "protocols": [{"protocol": "modbus_tcp", "role": "client"}],
                "logging": _LOGGING_JSON,
                "bus": _BUS_JSON,
            }
        )
    )
    assert node.plant is None
    assert node.protocols[0].config == {} and node.protocols[0].signals == {}


@pytest.mark.parametrize(
    "payload",
    [
        "not json {",
        json.dumps([1, 2, 3]),
        json.dumps({"runtime": "plant"}),
        json.dumps({"name": "", "runtime": "plant"}),
        json.dumps({"name": "n", "runtime": "image"}),
        json.dumps({"name": "n", "runtime": "controller"}),
        json.dumps(
            {
                "name": "n",
                "runtime": "controller",
                "controller": {"script": "x", "step_ms": 1},
                "plant": {"fmu": "m", "sensors": ["s"], "step_ms": 1},
            }
        ),
        json.dumps({"name": "n", "runtime": "hmi"}),
        json.dumps({"name": "n", "runtime": "network"}),
        json.dumps(
            {
                "name": "n",
                "runtime": "plant",
                "plant": {"sensors": ["s"], "step_ms": 1},
            }
        ),
        json.dumps(
            {
                "name": "n",
                "runtime": "plant",
                "plant": {"script": "x", "fmu": "m", "sensors": ["s"], "step_ms": 1},
            }
        ),
        json.dumps(
            {
                "name": "n",
                "runtime": "plant",
                "plant": {"script": "x", "device": "mcu-a", "sensors": ["s"], "step_ms": 1},
            }
        ),
        json.dumps(
            {
                "name": "n",
                "runtime": "plant",
                "plant": {"device": 123, "sensors": ["s"], "step_ms": 1},
            }
        ),
        json.dumps(
            {
                "name": "n",
                "runtime": "plant",
                "plant": {"device": "mcu-a", "sensors": ["s"], "step_ms": 1},
            }
        ),
        json.dumps({"name": "n", "runtime": "plant", "plant": {"script": "x", "step_ms": 1}}),
        json.dumps(
            {
                "name": "n",
                "runtime": "plant",
                "plant": {"script": "x", "sensors": ["s"], "step_ms": 0},
            }
        ),
        json.dumps(
            {
                "name": "n",
                "runtime": "plant",
                "plant": {"script": "x", "sensors": ["s"], "step_ms": True},
            }
        ),
        json.dumps({"name": "n", "runtime": "controller", "controller": {"step_ms": 1}}),
        json.dumps(
            {
                "name": "n",
                "runtime": "plant",
                "plant": {"script": "x", "sensors": ["s"], "step_ms": 1},
                "protocols": [{"role": "client"}],
            }
        ),
        json.dumps(
            {
                "name": "n",
                "runtime": "plant",
                "plant": {"script": "x", "sensors": ["s"], "step_ms": 1},
                "protocols": [{"protocol": "m", "role": "c", "config": {"p": 1}}],
            }
        ),
        json.dumps(
            {
                "name": "n",
                "runtime": "plant",
                "plant": {"fmu": 123, "sensors": ["s"], "step_ms": 1},
            }
        ),
        json.dumps(
            {
                "name": "n",
                "runtime": "plant",
                "plant": {"script": "x", "sensors": "level", "step_ms": 1},
            }
        ),
        json.dumps(
            {
                "name": "n",
                "runtime": "plant",
                "plant": {"script": "x", "sensors": ["s"], "step_ms": 1},
                "protocols": "nope",
            }
        ),
        json.dumps(
            {
                "name": "n",
                "runtime": "plant",
                "plant": {"script": "x", "sensors": ["s"], "step_ms": 1},
                "logging": {"level": "verbose", "format": "text", "io_snapshot_interval_ms": 1000},
                "bus": _BUS_JSON,
            }
        ),
        json.dumps(
            {
                "name": "n",
                "runtime": "plant",
                "plant": {"script": "x", "sensors": ["s"], "step_ms": 1},
                "logging": {"level": "info", "format": "xml", "io_snapshot_interval_ms": 1000},
                "bus": _BUS_JSON,
            }
        ),
        json.dumps(
            {
                "name": "n",
                "runtime": "plant",
                "plant": {"script": "x", "sensors": ["s"], "step_ms": 1},
                "logging": {"level": "info", "format": "text", "io_snapshot_interval_ms": 0},
                "bus": _BUS_JSON,
            }
        ),
    ],
)
def test_load_rejects_bad_specs(payload: str) -> None:
    """Every malformed or inconsistent spec raises SpecError."""
    with pytest.raises(spec.SpecError):
        spec.load(payload)


def test_load_logging_block() -> None:
    """The logging block's level, format, and I/O snapshot interval parse."""
    node = spec.load(json.dumps(_plant_json()))
    assert node.logging.level == "info"
    assert node.logging.format == "text"
    assert node.logging.io_snapshot_interval_ms == 1000


def test_load_file(tmp_path: Path) -> None:
    """A spec reads from a file path."""
    path = tmp_path / "spec.json"
    path.write_text(json.dumps(_plant_json()), encoding="utf-8")
    node = spec.load_file(str(path))
    assert node.name == "tank"


def _openplc_json() -> dict[str, object]:
    return {
        "name": "plc",
        "runtime": "openplc",
        "openplc": {
            "io": {"level": "%ID0", "inflow": "%QD0", "pump_on": "%QX0.0"},
            "inputs": ["level"],
            "outputs": ["inflow"],
            "step_ms": 50,
        },
        "logging": _LOGGING_JSON,
        "bus": _BUS_JSON,
    }


def test_load_openplc() -> None:
    """An openplc spec parses its signal-to-variable map and field-bus I/O."""
    node = spec.load(json.dumps(_openplc_json()))
    assert node.runtime == "openplc"
    assert node.plant is None
    assert node.controller is None
    assert node.openplc is not None
    assert node.openplc.io == {"level": "%ID0", "inflow": "%QD0", "pump_on": "%QX0.0"}
    assert node.openplc.inputs == ("level",)
    assert node.openplc.outputs == ("inflow",)
    assert node.openplc.step_ms == 50


def test_openplc_block_is_required_for_openplc_and_forbidden_elsewhere() -> None:
    """The openplc block goes with runtime openplc and no other."""
    missing = _openplc_json()
    del missing["openplc"]
    with pytest.raises(spec.SpecError, match="openplc block is required"):
        spec.load(json.dumps(missing))
    extra = _plant_json()
    extra["openplc"] = _openplc_json()["openplc"]
    with pytest.raises(spec.SpecError, match="openplc block is required"):
        spec.load(json.dumps(extra))


def test_openplc_field_bus_signals_need_an_io_entry() -> None:
    """A field-bus input or output with no variable behind it is inconsistent."""
    data = _openplc_json()
    block = data["openplc"]
    assert isinstance(block, dict)
    block["outputs"] = ["inflow", "valve"]
    with pytest.raises(spec.SpecError, match=r"\['valve'\] have no io entry"):
        spec.load(json.dumps(data))


def test_load_file_rejects_non_utf8(tmp_path: Path) -> None:
    """A spec file that is not UTF-8 is a SpecError, not a decode traceback."""
    path = tmp_path / "spec.json"
    path.write_bytes(b"\xff\xfe{}")
    with pytest.raises(spec.SpecError, match="not UTF-8"):
        spec.load_file(str(path))


def _with(path: tuple[str | int, ...], key: str, value: object) -> str:
    """Return the plant fixture as JSON with key set to value in the object at path."""
    payload = copy.deepcopy(_plant_json())
    target: Any = payload
    for step in path:
        target = target[step]
    target[key] = value
    return json.dumps(payload)


@pytest.mark.parametrize(
    ("path", "message"),
    [
        ((), "spec: unknown key 'colour'"),
        (("plant",), "plant: unknown key 'colour'"),
        (("logging",), "logging: unknown key 'colour'"),
        (("bus",), "bus: unknown key 'colour'"),
        (("protocols", 0), r"protocols\[0\]: unknown key 'colour'"),
    ],
)
def test_load_rejects_an_unknown_key(path: tuple[str | int, ...], message: str) -> None:
    """A key the contract does not define is refused, naming the object it sits in."""
    with pytest.raises(spec.SpecError, match=message):
        spec.load(_with(path, "colour", "blue"))


@pytest.mark.parametrize(
    ("path", "key", "value", "message"),
    [
        (("plant",), "step_ms", 0, "plant.step_ms must be a positive integer"),
        (("logging",), "level", "loud", "logging.level must be one of"),
        (("bus",), "exchange_timeout_ms", "5", "bus.exchange_timeout_ms must be a positive"),
        (("protocols", 0), "role", "", r"protocols\[0\].role must be a non-empty string"),
        (("protocols", 0), "config", {"port": 502}, r"protocols\[0\].config must be an object"),
        (("plant",), "sensors", ["level", ""], "plant.sensors must be a list of non-empty strings"),
    ],
)
def test_load_names_the_field_it_refuses(
    path: tuple[str, ...], key: str, value: object, message: str
) -> None:
    """A refused field is named by its full path in the spec."""
    with pytest.raises(spec.SpecError, match=message):
        spec.load(_with(path, key, value))
