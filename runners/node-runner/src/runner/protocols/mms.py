"""IEC 61850 MMS client: the SCADA-to-IED path, over libiec61850's IedConnection.

A client connects to an IED's MMS server (TCP 102: a ``goose_icd`` publisher
node, or a real relay) and maps object references. An address is
``mms:<object reference>`` followed, in any order, by a functional
constraint and a direction: an ``input`` point is read every interval (FC
``ST`` by default, ``MX`` for measurements), an ``output`` point is written
when its value changes (FC ``SP`` by default, a setting). Each point's type
is learned from the IED on connecting, so a reference to a Dbpos, Quality or
UtcTime reads as the matching GOOSE type.
"""

from __future__ import annotations

import logging
from collections.abc import Mapping
from dataclasses import dataclass

try:
    import pyiec61850 as iec
except ImportError:  # pragma: no cover - exercised only where pyiec61850 is absent
    # pyiec61850 only exists in the node-runner image (see goose.py); the pure
    # address logic stays importable without it.
    iec = None

from runner.process_memory import SignalValue
from runner.protocols import goose
from runner.protocols.backend import IoBackend, PointRef
from runner.protocols.base import (
    DEFAULT_DIRECTION,
    DEFAULT_INTERVAL,
    DIRECTIONS,
    PeriodicThread,
    ProtocolStack,
)

_logger = logging.getLogger(__name__)

#: The functional constraints an address may name.
FUNCTIONAL_CONSTRAINTS = ("ST", "MX", "SP", "SV", "CF", "DC", "SG", "SE", "EX", "BL")
#: The functional constraint each direction uses when the address names none.
_DEFAULT_FC = {"input": "ST", "output": "SP"}


@dataclass(frozen=True)
class MmsPoint:
    """A parsed MMS address: object reference, functional constraint and direction."""

    reference: str
    fc: str
    direction: str


def parse_address(address: str) -> MmsPoint:
    """Parse ``mms:<reference>`` and its qualifiers (FC, direction) in any order.

    Raises:
        ValueError: if the prefix or reference is missing, or a qualifier is
            unknown or repeated.
    """
    prefix, _, rest = address.partition(":")
    reference, _, qualifiers = rest.partition(":")
    if prefix != "mms" or "/" not in reference or not reference.split("/", 1)[1]:
        raise ValueError(f"mms address {address!r} must be mms:<LD>/<LN>.<DO>.<DA>")
    fc: str | None = None
    direction: str | None = None
    for qualifier in filter(None, qualifiers.split(":") if qualifiers else []):
        if qualifier.upper() in FUNCTIONAL_CONSTRAINTS:
            if fc is not None:
                raise ValueError(f"mms address {address!r} sets the functional constraint twice")
            fc = qualifier.upper()
        elif qualifier.lower() in DIRECTIONS:
            if direction is not None:
                raise ValueError(f"mms address {address!r} sets the direction twice")
            direction = qualifier.lower()
        else:
            raise ValueError(f"mms address {address!r}: unknown qualifier {qualifier!r}")
    direction = direction or DEFAULT_DIRECTION
    return MmsPoint(reference, fc or _DEFAULT_FC[direction], direction)


@dataclass(frozen=True)
class MmsEndpoint:
    """The IED's MMS server."""

    host: str
    port: int = 102


class MmsClientStack(ProtocolStack):
    """An MMS client reading and writing an IED's data attributes."""

    def __init__(
        self,
        endpoint: MmsEndpoint,
        backend: IoBackend,
        signals: Mapping[str, str],
        *,
        interval: float = DEFAULT_INTERVAL,
    ) -> None:
        """Wire the client to its IED, backend, and signal-to-reference map.

        Raises:
            ValueError: if an address is invalid.
        """
        self._endpoint = endpoint
        self._backend = backend
        self._points = {name: parse_address(addr) for name, addr in signals.items()}
        self._interval = interval
        self._connection: object | None = None
        self._types: dict[str, goose.GooseType] = {}
        self._written: dict[str, SignalValue] = {}
        self._peer_down = False
        self._worker: PeriodicThread | None = None

    def start(self) -> None:
        """Start polling; the IED is connected on the first cycle it is reachable."""
        if self._worker is not None:
            return
        self._worker = PeriodicThread(self._interval, self._poll)
        self._worker.start()

    def _poll(self) -> bool:
        """Read the inputs and write the changed outputs; False while the IED is unreachable."""
        if self._connection is None and not self._connect():
            return False
        for name, point in self._points.items():
            ok = self._read(name, point) if point.direction == "input" else self._write(name, point)
            if not ok:
                return False
        return True

    def _fc(self, point: MmsPoint) -> object:
        """Return libiec61850's constant for a point's functional constraint."""
        return getattr(iec, f"IEC61850_FC_{point.fc}")

    def _read_value(self, point: MmsPoint) -> tuple[object | None, int]:
        """Read a point's attribute as ``(MmsValue, IedClientError)``."""
        result = iec.IedConnection_readObject(self._connection, point.reference, self._fc(point))
        if isinstance(result, int):
            return None, result
        value, error = result
        return value, int(error)

    def _read(self, name: str, point: MmsPoint) -> bool:
        """Read one input point into the backend; False (and disconnect) on failure."""
        value, error = self._read_value(point)
        if error != iec.IED_ERROR_OK or value is None:
            self._disconnect(f"read of {point.reference!r} failed (IedClientError {error})")
            return False
        try:
            dtype = self._types[name]
            self._backend.write_point(
                PointRef(name, goose._BACKEND_TYPES[dtype]), goose._read_mms_value(value, dtype)
            )
        finally:
            # readObject hands over a new MmsValue the caller must free
            iec.MmsValue_delete(value)
        return True

    def _write(self, name: str, point: MmsPoint) -> bool:
        """Write an output point whose backend value changed; False (and disconnect) on failure."""
        dtype = self._types[name]
        value = self._backend.read_point(PointRef(name, goose._BACKEND_TYPES[dtype]))
        if name in self._written and self._written[name] == value:
            return True
        mms_value = goose._new_mms_value(value, dtype)
        try:
            result = iec.IedConnection_writeObject(
                self._connection, point.reference, self._fc(point), mms_value
            )
        finally:
            iec.MmsValue_delete(mms_value)
        error = result if isinstance(result, int) else int(result[-1])
        if error != iec.IED_ERROR_OK:
            self._disconnect(f"write of {point.reference!r} failed (IedClientError {error})")
            return False
        self._written[name] = value
        return True

    def _connect(self) -> bool:
        """Connect to the IED and learn each point's type; False if not possible yet."""
        connection = iec.IedConnection_create()
        error = iec.IedConnection_connect(connection, self._endpoint.host, self._endpoint.port)
        if error != iec.IED_ERROR_OK:
            iec.IedConnection_destroy(connection)
            self._report_down(f"connect failed (IedClientError {error})")
            return False
        self._connection = connection
        types: dict[str, goose.GooseType] = {}
        for name, point in self._points.items():
            value, error = self._read_value(point)
            if error != iec.IED_ERROR_OK or value is None:
                self._disconnect(f"read of {point.reference!r} failed (IedClientError {error})")
                return False
            try:
                types[name] = goose._mms_dtype(value)
            except ValueError as unsupported:
                self._disconnect(str(unsupported))
                return False
            finally:
                iec.MmsValue_delete(value)
        self._types = types
        self._written.clear()
        if self._peer_down:
            _logger.info("mms peer reachable", extra=self._peer_fields())
            self._peer_down = False
        return True

    def _disconnect(self, reason: str) -> None:
        """Drop the connection so the next cycle reconnects."""
        if self._connection is not None:
            iec.IedConnection_close(self._connection)
            iec.IedConnection_destroy(self._connection)
            self._connection = None
        self._types = {}
        self._report_down(reason)

    def _report_down(self, reason: str) -> None:
        """Log the IED becoming unreachable once, not on every cycle."""
        if not self._peer_down:
            _logger.warning("mms peer unreachable", extra={**self._peer_fields(), "error": reason})
            self._peer_down = True

    def _peer_fields(self) -> dict[str, object]:
        """The structured fields naming the IED."""
        return {"host": self._endpoint.host, "port": self._endpoint.port}

    def stop(self) -> None:
        """Stop polling and close the connection; safe when stopped."""
        if self._worker is not None:
            self._worker.stop()
            self._worker = None
        if self._connection is not None:
            iec.IedConnection_close(self._connection)
            iec.IedConnection_destroy(self._connection)
            self._connection = None
        self._types = {}

    @property
    def is_running(self) -> bool:
        """Whether the client is polling."""
        return self._worker is not None
