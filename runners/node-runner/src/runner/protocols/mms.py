"""IEC 61850 MMS client: the SCADA-to-IED path, over libiec61850's IedConnection.

A client connects to an IED's MMS server (TCP 102: a ``goose_icd`` publisher
node, or a real relay) and maps object references. An address is
``mms:<object reference>`` followed, in any order, by a functional
constraint and a direction: an ``input`` point is read every interval (FC
``ST`` by default, ``MX`` for measurements), an ``output`` point is written
when its value changes (FC ``SP`` by default, a setting). Each point's type
is the IED's, so a reference to a Dbpos, Quality or UtcTime reads as the
matching GOOSE type. A point the IED refuses is tried again at every poll and
leaves the others alone; only a lost connection ends the poll.
"""

from __future__ import annotations

import logging
from collections.abc import Iterator, Mapping
from contextlib import contextmanager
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
    Faults,
    IpMedium,
    ProtocolStack,
    _same,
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


class MmsClientStack(ProtocolStack):
    """An MMS client reading and writing an IED's data attributes."""

    DEFAULT_PORT = 102

    def __init__(
        self,
        endpoint: IpMedium,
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
        # The type of each output point, learned before its first write.
        self._types: dict[str, goose.GooseType] = {}
        self._written: dict[str, SignalValue] = {}
        self._faults = Faults("mms")

    def start(self) -> None:
        """Start polling; the IED is connected on the first cycle it is reachable."""
        if self.is_running:
            return
        self._start_worker(self._interval, self._poll)

    def _poll(self) -> bool:
        """Read the inputs and write the changed outputs; False while the IED is unreachable."""
        if self._connection is None and not self._connect():
            return False
        for name, point in self._points.items():
            exchange = self._read if point.direction == "input" else self._write
            try:
                fault = exchange(name, point)
            except ConnectionError as error:
                self._disconnect(str(error))
                return False
            self._faults.report(name, fault)
        self._report_peer(None)
        return True

    def _fc(self, point: MmsPoint) -> object:
        """Return libiec61850's constant for a point's functional constraint."""
        return getattr(iec, f"IEC61850_FC_{point.fc}")

    def _fault(self, operation: str, point: MmsPoint, error: int) -> str | None:
        """Return why the IED refused an operation on point, None if it did not.

        Raises:
            ConnectionError: if the error is the connection's, not the point's.
        """
        if error == iec.IED_ERROR_OK:
            return None
        fault = f"{operation} of {point.reference!r} failed (IedClientError {error})"
        if error in (
            iec.IED_ERROR_NOT_CONNECTED,
            iec.IED_ERROR_CONNECTION_LOST,
            iec.IED_ERROR_TIMEOUT,
        ):
            raise ConnectionError(fault)
        return fault

    @contextmanager
    def _attribute(self, point: MmsPoint) -> Iterator[tuple[object, goose.GooseType]]:
        """Read a point's attribute and yield it with its type, freeing it at the end.

        Raises:
            ConnectionError: if the connection is lost.
            ValueError: if the IED refuses the read, as for a reference it does
                not have, or the attribute has an unsupported type.
        """
        result = iec.IedConnection_readObject(self._connection, point.reference, self._fc(point))
        # A failed read is its error code alone
        value, error = (None, result) if isinstance(result, int) else result
        fault = self._fault("read", point, int(error))
        if fault is not None or value is None:
            raise ValueError(fault or f"read of {point.reference!r} returned no value")
        try:
            if iec.MmsValue_getType(value) == iec.MMS_DATA_ACCESS_ERROR:
                code = iec.MmsValue_getDataAccessError(value)
                raise ValueError(f"read of {point.reference!r} refused (data access error {code})")
            yield value, goose.attribute_dtype(value)
        finally:
            iec.MmsValue_delete(value)

    def _read(self, name: str, point: MmsPoint) -> str | None:
        """Read an input point into the backend; return why it could not be, if so.

        Raises:
            ConnectionError: if the connection is lost.
        """
        try:
            with self._attribute(point) as (value, dtype):
                self._backend.write_point(
                    PointRef(name, goose._BACKEND_TYPES[dtype]), goose._read_mms_value(value, dtype)
                )
        except ValueError as refused:
            return str(refused)
        return None

    def _write(self, name: str, point: MmsPoint) -> str | None:
        """Write an output point if its value changed; return what is wrong with it, if so.

        Raises:
            ConnectionError: if the connection is lost.
        """
        if name not in self._types:
            try:
                with self._attribute(point) as (_, dtype):
                    self._types[name] = dtype
            except ValueError as refused:
                return str(refused)
        dtype = self._types[name]
        value = self._backend.read_point(PointRef(name, goose._BACKEND_TYPES[dtype]))
        fitted, saturated = goose.fit_value(value, dtype)
        if name in self._written and _same(self._written[name], fitted):
            return saturated
        mms_value = goose._new_mms_value(fitted, dtype)
        try:
            result = iec.IedConnection_writeObject(
                self._connection, point.reference, self._fc(point), mms_value
            )
        finally:
            iec.MmsValue_delete(mms_value)
        fault = self._fault("write", point, result if isinstance(result, int) else int(result[-1]))
        if fault is None:
            self._written[name] = fitted
        return fault or saturated

    def _connect(self) -> bool:
        """Connect to the IED; False if not possible yet."""
        connection = iec.IedConnection_create()
        error = iec.IedConnection_connect(connection, self._endpoint.host, self._endpoint.port)
        if error != iec.IED_ERROR_OK:
            iec.IedConnection_destroy(connection)
            self._report_peer(f"connect failed (IedClientError {error})")
            return False
        self._connection = connection
        self._types.clear()
        self._written.clear()
        return True

    def _disconnect(self, reason: str) -> None:
        """Drop the connection so the next cycle reconnects."""
        if self._connection is not None:
            iec.IedConnection_close(self._connection)
            iec.IedConnection_destroy(self._connection)
            self._connection = None
        self._report_peer(reason)

    def _report_peer(self, fault: str | None) -> None:
        """Record why the IED cannot be used, or None once it can."""
        self._faults.report(str(self._endpoint), fault, kind="peer")

    def stop(self) -> None:
        """Stop polling and close the connection; safe when stopped."""
        self._stop_worker()
        if self._connection is not None:
            iec.IedConnection_close(self._connection)
            iec.IedConnection_destroy(self._connection)
            self._connection = None
