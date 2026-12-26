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
    assert isinstance(node.block, spec.Plant)
    assert node.block.script.startswith("def derivatives")
    assert node.block.fmu == ""
    assert node.block.sensors == ("level",)
    assert node.block.actuators == ("inflow",)
    assert node.block.step_ms == 100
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
                "plant": {"fmu": "models/tank.fmu", "sensors": ["level"], "step_ms": 10},
                "logging": _LOGGING_JSON,
                "bus": _BUS_JSON,
            }
        )
    )
    assert isinstance(node.block, spec.Plant)
    assert node.block.fmu == "models/tank.fmu"
    assert node.block.script == ""


def test_load_plant_device_source() -> None:
    """A plant spec may name a real board instead of a model to integrate."""
    node = spec.load(
        json.dumps(
            {
                "name": "tank",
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
    assert isinstance(node.block, spec.Plant)
    assert node.block.device == "mcu-a"
    assert node.block.handshake_timeout_ms == 5000
    assert node.block.script == ""
    assert node.block.fmu == ""


def test_load_controller() -> None:
    """A controller spec parses the script, field-bus I/O, and scan interval."""
    node = spec.load(
        json.dumps(
            {
                "name": "plc",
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
    assert isinstance(node.block, spec.Controller)
    assert node.block.script == "line.py"
    assert node.block.inputs == ("level",)
    assert node.block.outputs == ("inflow",)
    assert node.block.step_ms == 50


def test_load_protocol_only_controller() -> None:
    """A controller may carry protocols with no config or signals."""
    node = spec.load(
        json.dumps(
            {
                "name": "plc",
                "controller": {"script": "x", "step_ms": 1},
                "protocols": [{"protocol": "modbus_tcp", "role": "client"}],
                "logging": _LOGGING_JSON,
                "bus": _BUS_JSON,
            }
        )
    )
    assert isinstance(node.block, spec.Controller)
    assert node.protocols[0].config == {} and node.protocols[0].signals == {}


@pytest.mark.parametrize(
    ("payload", "message"),
    [("not json {", "not valid JSON"), ("[1, 2, 3]", "spec must be a JSON object")],
)
def test_load_rejects_what_is_not_a_json_object(payload: str, message: str) -> None:
    """Text that is not a JSON object is refused."""
    with pytest.raises(spec.SpecError, match=message):
        spec.load(payload)


@pytest.mark.parametrize(
    ("block", "message"),
    [
        ({"plant": {"sensors": ["s"], "step_ms": 1}}, "exactly one source"),
        ({"plant": {"script": "x", "step_ms": 1}}, "at least one sensor or actuator"),
        (
            {"plant": {"device": "mcu-a", "sensors": ["s"], "step_ms": 1}},
            "plant.handshake_timeout_ms must be a positive integer",
        ),
        ({"controller": {"step_ms": 1}}, "controller.script must be a non-empty string"),
    ],
    ids=["no-source", "no-signal", "device-without-timeout", "no-script"],
)
def test_load_rejects_an_incomplete_block(block: dict[str, object], message: str) -> None:
    """A runtime block that lacks what its node needs is refused."""
    data = _plant_json()
    del data["plant"]
    with pytest.raises(spec.SpecError, match=message):
        spec.load(json.dumps({**data, **block}))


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
    assert isinstance(node.block, spec.OpenPLC)
    assert node.block.io == {"level": "%ID0", "inflow": "%QD0", "pump_on": "%QX0.0"}
    assert node.block.inputs == ("level",)
    assert node.block.outputs == ("inflow",)
    assert node.block.step_ms == 50


@pytest.mark.parametrize("blocks", [(), ("plant", "openplc"), ("plant", "controller")])
def test_a_spec_carries_exactly_one_runtime_block(blocks: tuple[str, ...]) -> None:
    """A spec without a runtime block, or with two, is refused."""
    every = {
        "plant": _plant_json()["plant"],
        "controller": {"script": "x", "step_ms": 1},
        "openplc": _openplc_json()["openplc"],
    }
    data = _plant_json()
    del data["plant"]
    data.update({kind: every[kind] for kind in blocks})
    with pytest.raises(spec.SpecError, match="exactly one block: plant, controller or openplc"):
        spec.load(json.dumps(data))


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
        ((), "name", "", "name must be a non-empty string"),
        ((), "protocols", "nope", "protocols must be a list"),
        (("plant",), "step_ms", 0, "plant.step_ms must be a positive integer"),
        (("plant",), "step_ms", True, "plant.step_ms must be a positive integer"),
        (("plant",), "fmu", 123, "plant.fmu must be a string"),
        (("plant",), "device", 123, "plant.device must be a string"),
        (("plant",), "fmu", "m", "exactly one source"),
        (("plant",), "device", "mcu-a", "exactly one source"),
        (("plant",), "sensors", "level", "plant.sensors must be a list"),
        (("logging",), "format", "xml", "logging.format must be one of"),
        (("logging",), "io_snapshot_interval_ms", 0, "io_snapshot_interval_ms must be a positive"),
        (("protocols", 0), "protocol", None, r"protocols\[0\].protocol must be a non-empty string"),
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
