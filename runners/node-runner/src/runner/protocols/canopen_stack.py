"""CANopen SDO stack: a canopen local (slave) or remote (master) node on the IoBackend seam.

A slave serves its ``input`` points from its Object Dictionary and takes a
master's writes to its ``output`` points; a master polls each target's
``input`` points and writes its ``output`` points. An address is
``sdo:<index>`` (``sdo:0x2000``), optionally with ``:input``/``:output``; a
master may name another target as ``sdo:<node_id>:<index>``. Every point is a
REAL32. ``CanMedium.iface`` is the vcan interface the backend resolved from
the binding's ``bus``.
"""

from __future__ import annotations

import errno
import logging
import os
import time
from collections.abc import Mapping
from dataclasses import dataclass
from typing import Literal

import canopen
from canopen.objectdictionary import ObjectDictionary, ODVariable

from runner import medium
from runner.protocols.backend import IoBackend, PointRef
from runner.protocols.base import (
    DEFAULT_DIRECTION,
    DEFAULT_INTERVAL,
    DIRECTIONS,
    ChangeShadow,
    PeriodicThread,
    ProtocolStack,
)

_logger = logging.getLogger(__name__)

#: A stack's role: a slave publishes its Object Dictionary over SDO; a master
#: polls one remote slave's.
CanopenRole = Literal["master", "slave"]

#: The python-can bus type the stack connects with in production: a real
#: SocketCAN device. Tests substitute "virtual" so the round trip runs without
#: a kernel CAN interface.
_DEFAULT_BUSTYPE = "socketcan"

#: SDO failures a poll treats as "no value this cycle" rather than fatal: an
#: aborted transfer (the remote rejected the request) or a communication
#: failure (no response before the library's own timeout).
_SDO_POLL_ERRORS = (canopen.SdoAbortedError, canopen.SdoCommunicationError)


@dataclass(frozen=True)
class CanMedium:
    """A CAN transport endpoint: the local SocketCAN interface and CANopen role.

    node_id is this stack's own CANopen node id for a slave, or the id of the
    single remote node a master polls.
    """

    role: CanopenRole
    iface: str
    node_id: int
    bustype: str = _DEFAULT_BUSTYPE


def _connect_retry(network: canopen.Network, can_medium: CanMedium) -> None:
    """Connect network to can_medium's interface, waiting while it is missing.

    python-can's socketcan backend raises ``OSError(errno.ENODEV, ...)`` from
    the bind(2) call when the interface does not exist yet -- exactly the
    startup race this stack has with canbus.Manager (see CanopenStack.start's
    own doc comment). Polls for the interface's existence under sysfs first,
    rather than retrying network.connect() itself: canopen.Network.connect
    constructs a whole new socket per attempt, and python-can's own __init__
    does not close it on a failed bind (see the socketcan backend's
    Bus.__init__), so churning that in a tight retry loop would leak a file
    descriptor per attempt instead of relying on this process's own netns
    view of /sys/class/net, which costs nothing per check. Reuses
    runner.medium's shared retry timing (the same window BusClient
    tolerates for its own concurrently-starting host front) rather than
    inventing a second one.

    Raises:
        OSError: if the interface is still missing once the retry deadline
            passes, or on any other connection failure once it exists.
    """
    # The startup race is specific to a real kernel netdev (socketcan): the
    # "virtual" bustype tests substitute is an in-process channel name, never
    # a /sys/class/net entry, so waiting on one would just burn the whole
    # deadline on every test that uses it.
    if can_medium.bustype == _DEFAULT_BUSTYPE:
        deadline = time.monotonic() + medium.CONNECT_DEADLINE_S
        while not os.path.exists(f"/sys/class/net/{can_medium.iface}"):
            if time.monotonic() >= deadline:
                raise OSError(errno.ENODEV, f"no such device: {can_medium.iface!r}")
            time.sleep(medium.CONNECT_INTERVAL_S)
    network.connect(interface=can_medium.bustype, channel=can_medium.iface)


def _parse_address(address: str) -> tuple[int | None, int, str]:
    """Parse ``sdo:[<node_id>:]<index>[:direction]`` into its three parts.

    ``node_id`` is ``None`` when the address names none explicitly -- a master
    then targets its medium's own default node id (see `CanopenStack`); a
    slave's own node id always comes from its medium, never an address (see
    the module docstring), and an address that names one is rejected at
    ``start()``, not here (parsing alone can't know the role yet).
    ``direction`` is ``input`` (the default) or ``output``.

    Raises:
        ValueError: if the address is not a supported CANopen SDO address, its
            index is out of range, or its direction is unrecognized.
    """
    parts = address.split(":")
    if not parts or parts[0] != "sdo":
        raise ValueError(
            f"unsupported canopen address {address!r} "
            "(want sdo:<index> or sdo:<node_id>:<index>, e.g. sdo:0x2000, "
            "optionally suffixed :input or :output)"
        )
    rest = parts[1:]
    direction = DEFAULT_DIRECTION
    if rest and rest[-1].lower() in DIRECTIONS:
        direction = rest[-1].lower()
        rest = rest[:-1]
    node_id: int | None = None
    if len(rest) == 1:
        (index_str,) = rest
    elif len(rest) == 2:
        node_id_str, index_str = rest
        try:
            node_id = int(node_id_str, 0)
        except ValueError as error:
            raise ValueError(f"unsupported canopen address {address!r}: invalid node id") from error
    else:
        raise ValueError(
            f"unsupported canopen address {address!r} "
            "(want sdo:<index> or sdo:<node_id>:<index>, e.g. sdo:0x2000)"
        )
    try:
        index = int(index_str, 0)
    except ValueError as error:
        raise ValueError(f"unsupported canopen address {address!r}: invalid index") from error
    if not 0 <= index <= 0xFFFF:
        raise ValueError(f"unsupported canopen address {address!r}: index out of 16-bit range")
    return node_id, index, direction


def _object_dictionary(indices: list[int]) -> ObjectDictionary:
    """Build a flat Object Dictionary with one REAL32 variable per index."""
    od = ObjectDictionary()
    for index in indices:
        variable = ODVariable(f"0x{index:x}", index, 0)
        variable.data_type = canopen.objectdictionary.datatypes.REAL32
        variable.access_type = "rw"
        od.add_object(variable)
    return od


class CanopenStack(ProtocolStack):
    """A CANopen SDO stack: serve the node's data, or poll a remote's, by role."""

    def __init__(
        self,
        medium: CanMedium,
        backend: IoBackend,
        signals: Mapping[str, str],
        *,
        interval: float = DEFAULT_INTERVAL,
    ) -> None:
        """Wire the stack to its endpoint, backend, and signal-to-address map.

        Raises:
            ValueError: if an address is invalid, or a slave address names an
                explicit node id (a slave only ever describes its own Object
                Dictionary; see the module docstring).
        """
        self._medium = medium
        self._backend = backend
        self._points = {name: _parse_address(addr) for name, addr in signals.items()}
        if medium.role == "slave" and any(nid is not None for nid, _, _ in self._points.values()):
            raise ValueError(
                "a canopen slave address must not name a node id -- it "
                "only ever describes its own Object Dictionary, not a target"
            )
        self._interval = interval
        self._network: canopen.Network | None = None
        self._nodes: dict[int, canopen.LocalNode | canopen.RemoteNode] = {}
        self._output_shadow = ChangeShadow()
        self._worker: PeriodicThread | None = None

    def _resolve_node_id(self, point_node_id: int | None) -> int:
        """The node id a point targets: its own, or the medium's default."""
        return point_node_id if point_node_id is not None else self._medium.node_id

    def start(self) -> None:
        """Connect to the bus and begin serving (slave) or polling (master); idempotent.

        The node's container and the host's canbus.Manager start concurrently:
        canbus.Manager only learns each member's namespace (and so only
        creates its vcan interface) once the deployer reports the container
        running, which is strictly after this process has already started
        (see orchestration/session.go's attachAll, called after Deploy).
        _connect_retry tolerates that startup race the same way
        runner.medium.dial_retry does for a Unix-socket front, instead of
        crashing the node on a race it cannot influence.

        Raises:
            OSError: if the vcan interface is still missing once the retry
                deadline passes, or on any other connection failure.
        """
        if self.is_running:
            return
        od = _object_dictionary(sorted({index for _, index, _ in self._points.values()}))
        network = canopen.Network()
        _connect_retry(network, self._medium)
        self._network = network
        if self._medium.role == "slave":
            local = canopen.LocalNode(self._medium.node_id, od)
            network.add_node(local)
            self._nodes = {self._medium.node_id: local}
            self._worker = PeriodicThread(self._interval, self._sync)
        else:
            target_ids = sorted({self._resolve_node_id(nid) for nid, _, _ in self._points.values()})
            self._nodes = {target_id: network.add_node(target_id, od) for target_id in target_ids}
            self._worker = PeriodicThread(self._interval, self._poll)
        self._worker.start()

    def _sync(self) -> None:
        """Slave: push ``input`` points backend->OD, pull changed ``output`` points OD->backend."""
        local = self._nodes.get(self._medium.node_id)
        if local is None:
            return
        for name, (_, index, direction) in self._points.items():
            if direction == "input":
                value = float(self._backend.read_point(PointRef(name, "real")))
                local.sdo[index].raw = value
            else:
                try:
                    current = float(local.sdo[index].raw)
                except _SDO_POLL_ERRORS:
                    continue  # no master has written this index yet
                if self._output_shadow.changed(name, current):
                    self._backend.write_point(PointRef(name, "real"), current)

    def _poll(self) -> None:
        """Master: read each target's ``input`` points, write its ``output`` points."""
        for name, (point_node_id, index, direction) in self._points.items():
            node = self._nodes.get(self._resolve_node_id(point_node_id))
            if node is None:
                continue
            try:
                if direction == "input":
                    value = float(node.sdo[index].raw)
                    self._backend.write_point(PointRef(name, "real"), value)
                else:
                    node.sdo[index].raw = float(self._backend.read_point(PointRef(name, "real")))
            except _SDO_POLL_ERRORS as error:
                _logger.debug(
                    "canopen point skipped",
                    extra={"point": name, "index": f"0x{index:x}", "error": str(error)},
                )

    def stop(self) -> None:
        """Stop the worker and disconnect from the bus; safe when stopped."""
        if self._worker is not None:
            self._worker.stop()
            self._worker = None
        if self._network is not None:
            self._network.disconnect()
            self._network = None
        self._nodes = {}

    @property
    def is_running(self) -> bool:
        """Whether the stack is currently serving or polling."""
        return self._worker is not None
