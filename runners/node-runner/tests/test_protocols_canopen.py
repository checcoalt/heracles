"""Tests for the CANopen SDO stack.

Includes a real slave<->master loopback over python-can's in-process virtual
bus (no kernel vcan interface needed).
"""

import errno
import time
import uuid
from collections.abc import Callable

import pytest

from runner import medium as medium_module
from runner.process_memory import ProcessMemory
from runner.protocols.backend import PointRef, ProcessMemoryBackend
from runner.protocols.canopen_stack import (
    CanMedium,
    CanopenStack,
    _connect_retry,
    _parse_address,
)


def test_parse_address() -> None:
    """Hex and decimal indices parse, defaulting to no node id and `input`."""
    assert _parse_address("sdo:0x2000") == (None, 0x2000, "input")
    assert _parse_address("sdo:8192") == (None, 0x2000, "input")


def test_parse_address_rejects_malformed_addresses() -> None:
    """A malformed address, or one with too many or too few parts, is rejected."""
    for bad in ("sdo:", "sdo:xyz", "pdo:0x2000", "0x2000", "sdo:0x10000", "sdo:1:2:3:4"):
        with pytest.raises(ValueError, match="unsupported canopen address"):
            _parse_address(bad)


def test_parse_address_reads_explicit_direction() -> None:
    """An explicit, case-insensitive direction suffix selects that direction."""
    assert _parse_address("sdo:0x2000:output") == (None, 0x2000, "output")
    assert _parse_address("sdo:0x2000:OUTPUT") == (None, 0x2000, "output")
    assert _parse_address("sdo:0x2000:input") == (None, 0x2000, "input")


def test_parse_address_reads_explicit_node_id() -> None:
    """A master address may prefix an explicit target node id."""
    assert _parse_address("sdo:6:0x2000") == (6, 0x2000, "input")
    assert _parse_address("sdo:6:0x2000:output") == (6, 0x2000, "output")


def test_parse_address_rejects_invalid_node_id() -> None:
    """A non-numeric node id in a two-part address raises."""
    with pytest.raises(ValueError, match="invalid node id"):
        _parse_address("sdo:x:0x2000")


class _FakeNetwork:
    """Stands in for canopen.Network in _connect_retry's own unit tests.

    Recording rather than a real canopen.Network: _connect_retry's job is
    the wait-then-connect sequencing, not the CANopen wire itself (already
    covered by test_slave_publishes_to_master's real loopback), so a fake
    that just records whether/how connect was called is enough and needs no
    kernel or python-can backend at all.
    """

    def __init__(self) -> None:
        """Start with no recorded connect call."""
        self.connected_with: tuple[str, str] | None = None

    def connect(self, *, interface: str, channel: str) -> None:
        """Record the interface/channel connect was called with."""
        self.connected_with = (interface, channel)


def test_connect_retry_waits_for_socketcan_interface_then_connects(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """A socketcan medium waits for /sys/class/net/<iface> before connecting.

    Simulates canbus.Manager's own startup race (see _connect_retry's doc
    comment): the interface does not exist for the first two polls, then
    appears -- without a real kernel vcan device, root, or the vcan module.
    """
    can_medium = CanMedium("slave", "vcan7", node_id=1, bustype="socketcan")
    calls = 0

    def fake_exists(path: str) -> bool:
        nonlocal calls
        assert path == "/sys/class/net/vcan7"
        calls += 1
        return calls > 2

    monkeypatch.setattr("os.path.exists", fake_exists)
    monkeypatch.setattr(medium_module, "CONNECT_INTERVAL_S", 0.0)
    network = _FakeNetwork()

    _connect_retry(network, can_medium)

    assert calls == 3
    assert network.connected_with == ("socketcan", "vcan7")


def test_connect_retry_times_out_when_interface_never_appears(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """A socketcan medium whose interface never appears fails loudly, not silently.

    connect() must never be called: raising before it is what tells the
    caller (CanopenStack.start, in turn NodeRuntime.run) this was a genuine
    failure, not a successful connection to nothing.
    """
    can_medium = CanMedium("slave", "vcan-ghost", node_id=1, bustype="socketcan")
    monkeypatch.setattr("os.path.exists", lambda _path: False)
    monkeypatch.setattr(medium_module, "CONNECT_DEADLINE_S", 0.05)
    monkeypatch.setattr(medium_module, "CONNECT_INTERVAL_S", 0.01)
    network = _FakeNetwork()

    with pytest.raises(OSError) as excinfo:
        _connect_retry(network, can_medium)

    assert excinfo.value.errno == errno.ENODEV
    assert network.connected_with is None


def test_connect_retry_skips_interface_wait_for_virtual_bustype(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """A virtual-bustype medium (the unit-test loopback) never waits on sysfs.

    A "virtual" channel is an in-process python-can name, never a kernel
    netdev: waiting on /sys/class/net for one would just burn the whole
    retry deadline on every other test in this file that uses it.
    """

    def exists_must_not_be_called(_path: str) -> bool:
        raise AssertionError("os.path.exists must not be consulted for a virtual bustype")

    can_medium = CanMedium("slave", f"vt-{uuid.uuid4()}", node_id=1, bustype="virtual")
    monkeypatch.setattr("os.path.exists", exists_must_not_be_called)
    network = _FakeNetwork()

    _connect_retry(network, can_medium)

    assert network.connected_with == ("virtual", can_medium.iface)


def test_start_is_idempotent_and_stop_safe() -> None:
    """A slave stack starts once and stops cleanly, even called twice."""
    medium = CanMedium("slave", f"vt-{uuid.uuid4()}", node_id=1, bustype="virtual")
    stack = CanopenStack(medium, ProcessMemoryBackend(ProcessMemory()), {})
    stack.start()
    assert stack.is_running
    stack.start()  # idempotent
    stack.stop()
    assert not stack.is_running
    stack.stop()  # safe when stopped


def _wait_until(predicate: Callable[[], bool], timeout: float = 5.0) -> bool:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return True
        time.sleep(0.02)
    return False


def test_slave_publishes_to_master() -> None:
    """A slave publishes the node's signals over SDO; a master polls them in.

    Exercises the real canopen/python-can wire over an in-process virtual CAN
    channel: both mapped signals flow from the slave's backend to the
    master's backend.
    """
    channel = f"vt-{uuid.uuid4()}"
    signals = {"level": "sdo:0x2000", "setpoint": "sdo:0x2001"}

    slave_memory = ProcessMemory()
    slave_memory.write("level", 4.2)
    slave_memory.write("setpoint", 7.5)
    slave = CanopenStack(
        CanMedium("slave", channel, node_id=2, bustype="virtual"),
        ProcessMemoryBackend(slave_memory),
        signals,
        interval=0.05,
    )

    master_memory = ProcessMemory()
    master = CanopenStack(
        CanMedium("master", channel, node_id=2, bustype="virtual"),
        ProcessMemoryBackend(master_memory),
        signals,
        interval=0.05,
    )

    slave.start()
    master.start()
    try:
        backend = ProcessMemoryBackend(master_memory)
        assert _wait_until(
            lambda: all(name in master_memory.snapshot() for name in ("level", "setpoint"))
        )
        assert backend.read_point(PointRef("level", "real")) == pytest.approx(4.2, abs=1e-3)
        assert backend.read_point(PointRef("setpoint", "real")) == pytest.approx(7.5, abs=1e-3)
    finally:
        master.stop()
        slave.stop()
    assert not master.is_running
    assert not slave.is_running


def test_slave_rejects_an_address_naming_a_node_id() -> None:
    """A slave address must not name a node id -- it only describes its own OD."""
    medium = CanMedium("slave", f"vt-{uuid.uuid4()}", node_id=1, bustype="virtual")
    with pytest.raises(ValueError, match="must not name a node id"):
        CanopenStack(medium, ProcessMemoryBackend(ProcessMemory()), {"level": "sdo:2:0x2000"})


def test_slave_delivers_a_masters_first_write_of_zero() -> None:
    """A master's first write of 0.0 reaches the slave's backend like any other value."""
    memory = ProcessMemory()
    memory.write("setpoint", 5.0)
    stack = CanopenStack(
        CanMedium("slave", f"vt-{uuid.uuid4()}", node_id=3, bustype="virtual"),
        ProcessMemoryBackend(memory),
        {"setpoint": "sdo:0x2000:output"},
        interval=3600,  # synced by hand below
    )
    stack.start()
    try:
        local = stack._nodes[3]
        stack._sync()  # nothing written yet: the backend keeps its value
        assert memory.get("setpoint") == 5.0
        local.sdo[0x2000].raw = 0.0
        stack._sync()
        assert memory.get("setpoint") == 0.0
    finally:
        stack.stop()


def test_master_writes_output_point_to_slave() -> None:
    """A master's `output` point is written to the slave; the slave pulls it into its backend.

    Exercises the real canopen/python-can wire in the write direction: an
    `output` point flows from the master's backend to the slave's, the
    opposite of an `input` point.
    """
    channel = f"vt-{uuid.uuid4()}"
    signals = {"setpoint": "sdo:0x2000:output"}

    slave_memory = ProcessMemory()
    slave = CanopenStack(
        CanMedium("slave", channel, node_id=3, bustype="virtual"),
        ProcessMemoryBackend(slave_memory),
        signals,
        interval=0.05,
    )

    master_memory = ProcessMemory()
    master_memory.write("setpoint", 12.5)
    master = CanopenStack(
        CanMedium("master", channel, node_id=3, bustype="virtual"),
        ProcessMemoryBackend(master_memory),
        signals,
        interval=0.05,
    )

    slave.start()
    master.start()
    try:
        assert _wait_until(lambda: slave_memory.get("setpoint") == pytest.approx(12.5, abs=1e-3))
    finally:
        master.stop()
        slave.stop()


def test_master_polls_multiple_targets_from_one_binding() -> None:
    """A master polls two slaves with different node ids from a single binding.

    Exercises the address-level node id override: one point targets node 4,
    the other node 5, neither matching the medium's own default node id.
    """
    channel = f"vt-{uuid.uuid4()}"

    slave_a_memory = ProcessMemory()
    slave_a_memory.write("level_a", 1.5)
    slave_a = CanopenStack(
        CanMedium("slave", channel, node_id=4, bustype="virtual"),
        ProcessMemoryBackend(slave_a_memory),
        {"level_a": "sdo:0x2000"},
        interval=0.05,
    )

    slave_b_memory = ProcessMemory()
    slave_b_memory.write("level_b", 2.5)
    slave_b = CanopenStack(
        CanMedium("slave", channel, node_id=5, bustype="virtual"),
        ProcessMemoryBackend(slave_b_memory),
        {"level_b": "sdo:0x2000"},
        interval=0.05,
    )

    master_memory = ProcessMemory()
    master = CanopenStack(
        CanMedium("master", channel, node_id=99, bustype="virtual"),
        ProcessMemoryBackend(master_memory),
        {"level_a": "sdo:4:0x2000", "level_b": "sdo:5:0x2000"},
        interval=0.05,
    )

    slave_a.start()
    slave_b.start()
    master.start()
    try:
        backend = ProcessMemoryBackend(master_memory)
        assert _wait_until(
            lambda: all(name in master_memory.snapshot() for name in ("level_a", "level_b"))
        )
        assert backend.read_point(PointRef("level_a", "real")) == pytest.approx(1.5, abs=1e-3)
        assert backend.read_point(PointRef("level_b", "real")) == pytest.approx(2.5, abs=1e-3)
    finally:
        master.stop()
        slave_b.stop()
        slave_a.stop()
