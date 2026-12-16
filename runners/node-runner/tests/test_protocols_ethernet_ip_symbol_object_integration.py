"""Integration test: an unmodified Logix client browses, reads, and writes.

The acceptance criteria for the Symbol Object and connected-write work,
exercised by a real ``pycomm3.LogixDriver`` (default ``init_tags=True``, and
its default connected session) against the loopback ``EthernetIpStack``
server, with zero client changes:

- ``open()`` succeeds (Symbol Object tag-list upload), ``get_tag_list()`` and
  symbolic ``read()`` return the served tags/values, typed and access-flagged
  as configured;
- a connected ``write()`` to an ``output`` tag succeeds and the value reaches
  the backend (pycomm3 packs a duplicate request into the connected data item,
  which the server trims to one request -- see
  ``_install_connected_write_trim``);
- the load-bearing invariant that the emulated identity revision stays below
  Symbol Instance Addressing;
- UCMM Identity is not regressed.
"""

from __future__ import annotations

import socket
import time
from collections.abc import Callable, Iterator
from dataclasses import dataclass

import pytest

from runner.process_memory import ProcessMemory
from runner.protocols.backend import ProcessMemoryBackend
from runner.protocols.base import IpMedium
from runner.protocols.ethernet_ip import (
    _INSTANCE_ID_ADDRESSING_REVISION,
    EthernetIpStack,
)

_SEED = {"LIT101": 10.5, "FIT102": 20.25}
_TYPED_SIGNALS = {
    "LIT101": "LIT101",
    "FIT102": "FIT102",
    "Mode": "Mode:DINT",
    "HMI_Setpoint": "HMI_Setpoint:DINT:output",
}


def _free_port() -> int:
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 0))
        return int(probe.getsockname()[1])


def _wait_until(predicate: Callable[[], bool], timeout: float = 10.0) -> bool:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return True
        time.sleep(0.05)
    return False


@dataclass(frozen=True)
class _CipServer:
    """A running `EthernetIpStack` server: its address, and the backend it syncs."""

    address: str
    memory: ProcessMemory


@pytest.fixture
def cip_server() -> Iterator[_CipServer]:
    """Run one `EthernetIpStack` server; yield its address and process memory."""
    port = _free_port()
    memory = ProcessMemory()
    memory.write("LIT101", _SEED["LIT101"])
    memory.write("FIT102", _SEED["FIT102"])
    memory.write("Mode", 7)
    stack = EthernetIpStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(memory),
        _TYPED_SIGNALS,
        interval=0.05,
    )
    stack.start()
    time.sleep(0.1)  # let the first sync tick seed the served tags
    try:
        yield _CipServer(f"127.0.0.1:{port}", memory)
    finally:
        stack.stop()


def test_logix_client_opens_browses_and_reads_unmodified(cip_server: _CipServer) -> None:
    """An unmodified LogixDriver opens, browses the typed/access-flagged tag list, and reads."""
    from pycomm3 import LogixDriver

    with LogixDriver(cip_server.address) as plc:
        assert plc.connected

        tag_list = plc.get_tag_list()
        by_name = {t["tag_name"]: t for t in tag_list}
        assert set(by_name) == set(_TYPED_SIGNALS)
        assert by_name["LIT101"]["data_type"] == "REAL"
        assert by_name["Mode"]["data_type"] == "DINT"
        assert by_name["LIT101"]["external_access"] == "Read Only"
        assert by_name["HMI_Setpoint"]["external_access"] == "Read/Write"

        for name, expected in _SEED.items():
            result = plc.read(name)
            assert result.error is None
            assert result.value == pytest.approx(expected)


def test_logix_client_connected_write_reaches_the_backend(cip_server: _CipServer) -> None:
    """A connected write to an `output` tag reaches the backend on the next sync.

    pycomm3 packs the same Write Tag twice into the connected data item; the
    server trims it to one request (`_install_connected_write_trim`) so the
    write is applied instead of being rejected with 0x2105.
    """
    from pycomm3 import LogixDriver

    with LogixDriver(cip_server.address) as plc:
        result = plc.write(("HMI_Setpoint", 55))
        assert result and result.error is None

    assert _wait_until(lambda: cip_server.memory.get("HMI_Setpoint") == 55)


def test_emulated_revision_stays_on_symbolic_addressing(cip_server: _CipServer) -> None:
    """Load-bearing: served revision < 21 so the client reads symbolically.

    A future bump (cpppo upgrade, identity config) to revision >= 21 would switch
    the client to Symbol Instance Addressing, which the Symbol Object does not
    resolve -- this must fail loudly here rather than degrade silently.
    """
    from pycomm3 import CIPDriver, LogixDriver

    identity = CIPDriver.list_identity(cip_server.address)
    major = identity["revision"]["major"]
    assert major < _INSTANCE_ID_ADDRESSING_REVISION

    with LogixDriver(cip_server.address) as plc:
        assert plc._cfg["use_instance_ids"] is False


def test_identity_ucmm_still_works(cip_server: _CipServer) -> None:
    """No regression: UCMM Identity (identify) is unaffected by the browse object."""
    from pycomm3 import CIPDriver

    identity = CIPDriver.list_identity(cip_server.address)
    assert identity is not None
    assert identity["product_name"]


def test_list_identity_reports_the_configured_identity() -> None:
    """A configured identity reaches ListIdentity in operational state."""
    from pycomm3 import CIPDriver

    from runner.protocols.ethernet_ip import EnipIdentity

    identity = EnipIdentity(
        vendor_id=1,
        device_type=14,
        product_code=166,
        revision=(20, 13),
        serial_number=0x00C0FFEE,
        product_name="1769-L33ER/A LOGIX5333ER",
    )
    port = _free_port()
    stack = EthernetIpStack(
        IpMedium("server", "127.0.0.1", port),
        ProcessMemoryBackend(ProcessMemory()),
        {"Mode": "Mode:DINT"},
        interval=0.05,
        identity=identity,
    )
    stack.start()
    try:
        found = CIPDriver.list_identity(f"127.0.0.1:{port}")
    finally:
        stack.stop()
    assert found["product_code"] == 166
    assert found["revision"] == {"major": 20, "minor": 13}
    assert found["serial"] == "00c0ffee"
    assert found["product_name"] == "1769-L33ER/A LOGIX5333ER"
    assert found["state"] == 3


def test_identity_rejects_a_revision_on_instance_addressing() -> None:
    """A revision from 21 on would switch Logix clients to addressing the server does not serve."""
    from runner.protocols.ethernet_ip import EnipIdentity

    with pytest.raises(ValueError, match=r"revision 21\.0"):
        EnipIdentity(revision=(21, 0))
    with pytest.raises(ValueError, match="vendor_id"):
        EnipIdentity(vendor_id=0x10000)
    with pytest.raises(ValueError, match="product_name"):
        EnipIdentity(product_name="")
    assert EnipIdentity().serial_for("plc1") == EnipIdentity().serial_for("plc1")
    assert EnipIdentity().serial_for("plc1") != EnipIdentity().serial_for("plc2")
    assert EnipIdentity(serial_number=7).serial_for("plc1") == 7


def test_list_identity_reports_the_address_the_request_reached(cip_server: _CipServer) -> None:
    """ListIdentity carries the server's interface address, never 0.0.0.0."""
    from pycomm3 import CIPDriver

    identity = CIPDriver.list_identity(cip_server.address)
    assert identity["ip_address"] == "127.0.0.1"
