"""Tests for the DNP3 stack: addresses, and a real outstation and master over loopback TCP."""

import asyncio
import socket
import time
from collections.abc import Callable
from dataclasses import replace
from unittest.mock import Mock

import pytest
from dnp3.core.flags import IIN, AnalogQuality, BinaryQuality, CounterQuality
from dnp3.outstation.outstation import _serialize_analog_input

import stacks
from runner.process_memory import ProcessMemory
from runner.protocols.backend import ProcessMemoryBackend
from runner.protocols.dnp3_stack import (
    Dnp3Point,
    Dnp3Stack,
    _command_fault,
    _from_raw,
    _to_raw,
    parse_address,
)


def _free_port() -> int:
    """Return a loopback port nothing listens on."""
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 0))
        return int(probe.getsockname()[1])


def _wait_until(predicate: Callable[[], bool], timeout: float = 10.0) -> bool:
    """Poll predicate until it holds or timeout seconds pass."""
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return True
        time.sleep(0.05)
    return False


def test_parse_address_reads_group_index_direction_and_scale() -> None:
    """Qualifiers come in any order; a bare address is an unscaled input."""
    assert parse_address("bi:0") == Dnp3Point("bi", 0, "input", 1.0)
    assert parse_address("ai:3:0.01") == Dnp3Point("ai", 3, "input", 0.01)
    assert parse_address("ao:2:0.1:OUTPUT") == Dnp3Point("ao", 2, "output", 0.1)
    assert parse_address("bo:7:output") == Dnp3Point("bo", 7, "output", 1.0)
    assert parse_address("counter:65535") == Dnp3Point("counter", 65535, "input", 1.0)
    assert parse_address("bi:0:input:1") == Dnp3Point("bi", 0, "input", 1.0)


@pytest.mark.parametrize(
    ("address", "match"),
    [
        ("xx:0", "must be"),
        ("bi:x", "must be"),
        ("ai:65536", "must be"),
        ("bi:0:output", "only bo and ao"),
        ("counter:0:output", "only bo and ao"),
        ("bi:0:0.5", "ai/ao only"),
        ("ai:0:0", "ai/ao only"),
        ("ai:0:1:2", "scale more than once"),
        ("bo:0:input:output", "direction more than once"),
        ("ai:0:high", "unknown qualifier"),
    ],
)
def test_parse_address_rejects_bad_addresses(address: str, match: str) -> None:
    """An unknown group, bad index or misplaced qualifier is refused with its reason."""
    with pytest.raises(ValueError, match=match):
        parse_address(address)


def test_scale_maps_engineering_values_to_int32_raw() -> None:
    """An analog travels as round(value / scale), unlimited, and reads back raw * scale."""
    point = parse_address("ai:0:0.01")
    assert _to_raw(point, 21.456) == 2146
    assert _from_raw(point, 2146) == pytest.approx(21.46)
    assert _to_raw(point, 1e12) == 1e14
    assert _to_raw(point, float("inf")) == float("inf")
    assert _to_raw(parse_address("counter:0"), 2**32 + 5) == 5
    assert _to_raw(parse_address("bi:0"), True) is True


def test_first_poll_is_an_integrity_poll_on_a_host_just_started(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """The first poll reads every point even while the host's clock is below the interval."""
    polls: list[str] = []

    class Runner:
        async def integrity_poll(self) -> list[object]:
            polls.append("integrity")
            return []

        async def class_poll(self) -> list[object]:
            polls.append("class")
            return []

    stack = stacks.dnp3(
        stacks.dnp3_link("master", "127.0.0.1", 1),
        ProcessMemoryBackend(ProcessMemory()),
        {},
        integrity_interval=60.0,
    )
    monkeypatch.setattr(stack, "_master", object())
    monkeypatch.setattr(stack, "_master_runner", Runner())
    monkeypatch.setattr("time.monotonic", lambda: 5.0)
    for _ in range(2):
        assert asyncio.run(stack._poll())
    assert polls == ["integrity", "class"]


def _pair(
    port: int, outstation_memory: ProcessMemory, master_memory: ProcessMemory, mode: str = "direct"
) -> tuple[Dnp3Stack, Dnp3Stack]:
    """Return an outstation and a master on the loopback port, both at 0.1 s."""
    outstation = stacks.dnp3(
        stacks.dnp3_link("outstation", "127.0.0.1", port),
        ProcessMemoryBackend(outstation_memory),
        {
            "breaker": "bi:0",
            "level": "ai:0:0.01",
            "trips": "counter:0",
            "valve": "bo:0:output",
            "setpoint": "ao:0:0.1:output",
            "local": "bo:1",
        },
        interval=0.1,
    )
    master = stacks.dnp3(
        stacks.dnp3_link("master", "127.0.0.1", port),
        ProcessMemoryBackend(master_memory),
        {
            "breaker": "bi:0",
            "level": "ai:0:0.01",
            "trips": "counter:0",
            "valve_cmd": "bo:0:output",
            "setpoint_cmd": "ao:0:0.1:output",
            "local_cmd": "bo:1:output",
        },
        interval=0.1,
        integrity_interval=1.0,
        command_mode=mode,
    )
    return outstation, master


@pytest.mark.parametrize("mode", ["direct", "sbo"])
def test_master_polls_the_outstation_and_commands_its_outputs(mode: str) -> None:
    """Integrity and event polls fill the master; its commands reach the outstation's outputs."""
    port = _free_port()
    plant = ProcessMemory()
    plant.write("breaker", True)
    plant.write("level", 12.34)
    plant.write("trips", 3)
    scada = ProcessMemory()
    scada.write("valve_cmd", True)
    scada.write("setpoint_cmd", 4.5)
    scada.write("local_cmd", True)
    outstation, master = _pair(port, plant, scada, mode)
    outstation.start()
    master.start()
    try:
        assert _wait_until(
            lambda: (
                scada.get("breaker") is True
                and scada.get("level") == pytest.approx(12.34)
                and scada.get("trips") == 3
            )
        )
        assert _wait_until(lambda: plant.get("valve") is True)
        assert _wait_until(lambda: plant.get("setpoint") == pytest.approx(4.5))
        # An event poll carries the change without waiting for the integrity poll
        plant.write("breaker", False)
        plant.write("level", 7.5)
        assert _wait_until(
            lambda: scada.get("breaker") is False and scada.get("level") == pytest.approx(7.5)
        )
        scada.write("valve_cmd", False)
        assert _wait_until(lambda: plant.get("valve") is False)
        # bo:1 is an input on the outstation: the command is refused
        assert "local" not in plant.snapshot() or plant.get("local") is False
    finally:
        master.stop()
        outstation.stop()
    assert not master.is_running and not outstation.is_running


def test_master_connects_once_the_outstation_listens() -> None:
    """A master started before its outstation reads it as soon as it serves."""
    port = _free_port()
    plant = ProcessMemory()
    plant.write("level", 2.0)
    scada = ProcessMemory()
    outstation, master = _pair(port, plant, scada)
    master.start()
    try:
        time.sleep(0.3)
        outstation.start()
        try:
            assert _wait_until(lambda: scada.get("level") == pytest.approx(2.0))
        finally:
            outstation.stop()
    finally:
        master.stop()


def test_outstation_fails_to_start_on_a_taken_port() -> None:
    """A port already bound fails start instead of leaving a stack that serves nothing."""
    with socket.socket() as taken:
        taken.bind(("127.0.0.1", 0))
        taken.listen()
        port = int(taken.getsockname()[1])
        stack = stacks.dnp3(
            stacks.dnp3_link("outstation", "127.0.0.1", port),
            ProcessMemoryBackend(ProcessMemory()),
            {"a": "bi:0"},
        )
        with pytest.raises(OSError):
            stack.start()
        assert not stack.is_running


@pytest.mark.parametrize("group", ["bi", "bo", "ai", "ao", "counter"])
@pytest.mark.parametrize("value", [0, 7])
def test_static_outstation_points_are_online_from_first_serve(group: str, value: int) -> None:
    """A valid initial value stays ONLINE even when no value change triggers sync."""
    memory = ProcessMemory()
    memory.write("static", value)
    stack = stacks.dnp3(
        stacks.dnp3_link("outstation", "127.0.0.1", _free_port()),
        ProcessMemoryBackend(memory),
        {"static": f"{group}:0"},
        interval=60.0,
    )
    stack.start()
    try:
        database = stack._database
        assert database is not None
        getters = {
            "bi": database.get_binary_input,
            "bo": database.get_binary_output,
            "ai": database.get_analog_input,
            "ao": database.get_analog_output,
            "counter": database.get_counter,
        }
        point = getters[group](0)
        assert point is not None
        initial_quality = int(point.quality)
        assert initial_quality == 1  # ONLINE; RESTART and COMM_LOST are absent.
        initial_value = point.value
        for _ in range(3):
            stack._loop.run(stack._sync())
            assert point.value == initial_value
            assert int(point.quality) == initial_quality
        memory.write("static", 0 if value else 7)
        stack._loop.run(stack._sync())
        assert point.value != initial_value
        assert int(point.quality) == initial_quality
    finally:
        stack.stop()


@pytest.mark.parametrize("group", ["bi", "bo", "ai", "ao", "counter"])
def test_unchanged_outstation_sync_preserves_existing_quality(group: str) -> None:
    """An unchanged value must not be used as a reason to clear quality flags."""
    memory = ProcessMemory()
    memory.write("static", 7)
    stack = stacks.dnp3(
        stacks.dnp3_link("outstation", "127.0.0.1", _free_port()),
        ProcessMemoryBackend(memory),
        {"static": f"{group}:0"},
        interval=60.0,
    )
    stack.start()
    try:
        database = stack._database
        assert database is not None
        getters = {
            "bi": database.get_binary_input,
            "bo": database.get_binary_output,
            "ai": database.get_analog_input,
            "ao": database.get_analog_output,
            "counter": database.get_counter,
        }
        qualities: dict[str, BinaryQuality | AnalogQuality | CounterQuality] = {
            "bi": BinaryQuality.RESTART | BinaryQuality.COMM_LOST,
            "bo": BinaryQuality.RESTART | BinaryQuality.COMM_LOST,
            "ai": AnalogQuality.RESTART | AnalogQuality.COMM_LOST,
            "ao": AnalogQuality.RESTART | AnalogQuality.COMM_LOST,
            "counter": CounterQuality.RESTART | CounterQuality.COMM_LOST,
        }
        point = getters[group](0)
        assert point is not None
        point.quality = qualities[group]
        for _ in range(3):
            stack._loop.run(stack._sync())
            assert int(point.quality) == 6  # Neither stale flag is discarded.
    finally:
        stack.stop()


def test_outstation_flags_analogs_that_do_not_fit() -> None:
    """Past int32 a point reads as the limit with OVER_RANGE; NaN reads offline; others go on."""
    port = _free_port()
    plant = ProcessMemory()
    plant.write("level", float("inf"))
    plant.write("setpoint", float("nan"))
    plant.write("trips", 2**32 + 5)
    scada = ProcessMemory()
    outstation, master = _pair(port, plant, scada)
    outstation.start()
    try:
        database = outstation._database
        assert database is not None
        assert database.analog_outputs[0].quality == AnalogQuality(0)
        wire = _serialize_analog_input(database.analog_inputs[0])
        assert wire[0] == AnalogQuality.ONLINE | AnalogQuality.OVER_RANGE
        master.start()
        assert _wait_until(lambda: scada.get("trips") == 5)
        assert scada.get("level") == pytest.approx((2**31 - 1) * 0.01)
        plant.write("level", 1.0)
        plant.write("trips", 6)
        assert _wait_until(lambda: scada.get("trips") == 6 and scada.get("level") == 1.0)
    finally:
        master.stop()
        outstation.stop()


def test_master_rereads_everything_when_events_were_dropped() -> None:
    """A change whose event the full buffer dropped arrives with the next poll all the same."""
    link = ("127.0.0.1", _free_port())
    plant, scada = ProcessMemory(), ProcessMemory()
    signals = {"steady": "ai:0", "noisy": "ai:1"}
    for name in signals:
        plant.write(name, 0.0)
    outstation = stacks.dnp3(
        stacks.dnp3_link("outstation", *link), ProcessMemoryBackend(plant), signals, interval=3600
    )
    master = stacks.dnp3(stacks.dnp3_link("master", *link), ProcessMemoryBackend(scada), signals)
    master._loop.start()
    outstation.start()
    try:

        def sync() -> None:
            outstation._loop.run(outstation._sync())

        def poll() -> None:
            assert master._loop.run(master._poll())

        poll()
        plant.write("steady", 7.0)
        for value in range(1, 400):  # the buffer holds 300 events of a class
            plant.write("noisy", float(value))
            sync()
        poll()
        assert (scada.get("steady"), scada.get("noisy")) == (7.0, 399.0)
        # The outstation has room again: it stops announcing the overflow
        sync()
        assert outstation._outstation is not None
        assert IIN.EVENT_BUFFER_OVERFLOW not in outstation._outstation.iin
    finally:
        master.stop()
        outstation.stop()


@pytest.mark.parametrize("mode", ["direct", "sbo"])
def test_master_reports_a_refused_command_and_tries_again(
    mode: str, caplog: pytest.LogCaptureFixture
) -> None:
    """A refusal is one warning naming the point; the command goes out again until accepted."""
    plant, scada = ProcessMemory(), ProcessMemory()
    scada.write("valve_cmd", True)
    scada.write("local_cmd", True)
    outstation, master = _pair(_free_port(), plant, scada, mode)
    outstation.start()
    with caplog.at_level("INFO", logger="runner"):
        master.start()
        try:
            assert _wait_until(lambda: plant.get("valve") is True)
            time.sleep(0.5)
            assert "local_cmd" not in master._commanded
            local = outstation._points["local"]
            outstation._points["local"] = replace(local, direction="output")
            assert _wait_until(lambda: plant.get("local") is True)
            assert _wait_until(lambda: "local_cmd" in master._commanded)
        finally:
            master.stop()
            outstation.stop()
    logged = [(r.getMessage(), r.__dict__.get("command")) for r in caplog.records]
    assert logged == [
        ("dnp3 command failed", "local_cmd"),
        ("dnp3 command recovered", "local_cmd"),
    ]
    assert caplog.records[0].__dict__["error"] == "NOT_SUPPORTED"


@pytest.mark.parametrize(
    ("response", "fault"),
    [
        ("c081800028010000000001000000", None),
        ("c0818000290117010005000000" + "04", "NOT_SUPPORTED"),
        ("c0818000290117010005000000" + "63", "status 99"),
        ("c0818004", "no status in the answer"),
    ],
    ids=["accepted", "refused", "unknown-status", "empty"],
)
def test_command_fault_reads_the_status_that_ends_the_answer(
    response: str, fault: str | None
) -> None:
    """The answer echoes the command, its status last; an empty one is a refusal too."""
    assert _command_fault(bytes.fromhex(response)) == fault


@pytest.mark.parametrize("mode", ["direct", "sbo"])
def test_a_refusal_ends_when_the_value_returns_to_the_one_accepted(
    mode: str, caplog: pytest.LogCaptureFixture
) -> None:
    """Nothing is left to send, so the fault is over and the next refusal is logged again.

    A refused select is never followed by its operate.
    """
    plant, scada = ProcessMemory(), ProcessMemory()
    scada.write("valve_cmd", True)
    outstation, master = _pair(_free_port(), plant, scada, mode)
    for name in ("local_cmd", "setpoint_cmd"):
        master._points[name] = replace(master._points[name], direction="input")
    valve = outstation._points["valve"]

    def poll(value: bool) -> None:
        scada.write("valve_cmd", value)
        assert master._loop.run(master._poll())

    outstation.start()
    master._loop.start()
    try:
        with caplog.at_level("INFO", logger="runner"):
            poll(True)
            outstation._points["valve"] = replace(valve, direction="input")
            assert master._master is not None
            build_operate = Mock(wraps=master._master.build_operate)
            master._master.build_operate = build_operate  # type: ignore[method-assign]
            for value in (False, True, False):
                poll(value)
    finally:
        master.stop()
        outstation.stop()
    assert [r.getMessage() for r in caplog.records] == [
        "dnp3 command failed",
        "dnp3 command recovered",
        "dnp3 command failed",
    ]
    build_operate.assert_not_called()
