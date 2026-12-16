"""Tests for the field-bus client, including a real loopback over a Unix socket."""

import contextlib
import socket
import threading
import time
from collections.abc import Callable, Iterator
from pathlib import Path

import pytest

from conftest import FakeFront
from runner.medium import BusClient, BusError, _build_set_all, _parse_start, _parse_vals
from runner.process_memory import ProcessMemory
from runner.protocols.backend import ProcessMemoryBackend

#: A generous exchange bound for tests whose front always answers.
_TIMEOUT_S = 5.0


def test_parse_vals_reads_pairs() -> None:
    """A well-formed VALS reply parses into a name-to-value mapping."""
    assert _parse_vals("VALS level=4.2 inflow=0.0") == {"level": 4.2, "inflow": 0.0}
    assert _parse_vals("VALS") == {}


def test_parse_vals_rejects_bad_replies() -> None:
    """A non-VALS line or a malformed token is a BusError."""
    for bad in ("OK", "VALS level", "VALS level=x"):
        with pytest.raises(BusError):
            _parse_vals(bad)


def test_build_set_all() -> None:
    """Outputs build a SET_ALL line; no outputs is the bare command."""
    assert _build_set_all({"inflow": 1.5}) == "SET_ALL inflow=1.5"
    assert _build_set_all({}) == "SET_ALL"


def test_exchange_before_connect_raises() -> None:
    """Pulling or pushing before connecting is a BusError."""
    client = BusClient(
        "/nonexistent.sock",
        ProcessMemoryBackend(ProcessMemory()),
        exchange_timeout_s=_TIMEOUT_S,
        inputs=("level",),
    )
    with pytest.raises(BusError, match="not connected"):
        client.pull()


@contextlib.contextmanager
def _connected(client: BusClient) -> Iterator[BusClient]:
    """Connect client for the block, closing it afterwards."""
    client.connect()
    try:
        yield client
    finally:
        client.close()


def test_pull_writes_only_declared_inputs(
    tmp_path: Path, fake_front: Callable[..., FakeFront]
) -> None:
    """Pulling reads the node's inputs into memory and ignores other signals."""
    path = str(tmp_path / "bus.sock")
    fake_front(values={"level": 4.2, "other": 9.0})
    memory = ProcessMemory()
    client = BusClient(
        path, ProcessMemoryBackend(memory), exchange_timeout_s=_TIMEOUT_S, inputs=("level",)
    )
    try:
        client.connect()
        client.pull()
    finally:
        client.close()
    assert memory.snapshot()["level"] == pytest.approx(4.2)
    assert "other" not in memory.snapshot()  # not a declared input


def test_pull_raises_on_missing_declared_input(
    tmp_path: Path, fake_front: Callable[..., FakeFront]
) -> None:
    """A declared input absent from the bus's reply raises instead of going stale."""
    path = str(tmp_path / "bus.sock")
    fake_front(values={"level": 4.2})
    memory = ProcessMemory()
    client = BusClient(
        path, ProcessMemoryBackend(memory), exchange_timeout_s=_TIMEOUT_S, inputs=("level", "ghost")
    )
    try:
        client.connect()
        with pytest.raises(BusError, match="ghost"):
            client.pull()
    finally:
        client.close()
    assert "ghost" not in memory.snapshot()


def test_pull_does_not_write_partial_values_on_missing_input(
    tmp_path: Path, fake_front: Callable[..., FakeFront]
) -> None:
    """A missing input aborts the whole pull: even present inputs are not written."""
    path = str(tmp_path / "bus.sock")
    fake_front(values={"level": 4.2})
    memory = ProcessMemory()
    client = BusClient(
        path, ProcessMemoryBackend(memory), exchange_timeout_s=_TIMEOUT_S, inputs=("level", "ghost")
    )
    try:
        client.connect()
        with pytest.raises(BusError):
            client.pull()
    finally:
        client.close()
    assert "level" not in memory.snapshot()


def test_push_publishes_outputs(tmp_path: Path, fake_front: Callable[..., FakeFront]) -> None:
    """Pushing sends the node's output signals from memory to the bus."""
    path = str(tmp_path / "bus.sock")
    front = fake_front()
    memory = ProcessMemory()
    memory.write("inflow", 1.5)
    with _connected(
        BusClient(
            path, ProcessMemoryBackend(memory), exchange_timeout_s=_TIMEOUT_S, outputs=("inflow",)
        )
    ) as client:
        client.push()
    assert front.received == {"inflow": 1.5}


def test_round_trip_on_one_connection(tmp_path: Path, fake_front: Callable[..., FakeFront]) -> None:
    """A single connection both pulls inputs and pushes outputs."""
    path = str(tmp_path / "bus.sock")
    front = fake_front(values={"level": 2.0})
    memory = ProcessMemory()
    memory.write("inflow", 0.7)
    with _connected(
        BusClient(
            path,
            ProcessMemoryBackend(memory),
            exchange_timeout_s=_TIMEOUT_S,
            inputs=("level",),
            outputs=("inflow",),
        )
    ) as client:
        client.pull()
        client.push()
    assert memory.snapshot()["level"] == pytest.approx(2.0)
    assert front.received == {"inflow": 0.7}


def test_error_reply_raises(tmp_path: Path, fake_front: Callable[..., FakeFront]) -> None:
    """An ERR reply from the front becomes a BusError carrying the reason."""
    path = str(tmp_path / "bus.sock")
    fake_front(force_error=True)
    with (
        _connected(
            BusClient(
                path,
                ProcessMemoryBackend(ProcessMemory()),
                exchange_timeout_s=_TIMEOUT_S,
                outputs=("inflow",),
            )
        ) as client,
        pytest.raises(BusError, match="rejected"),
    ):
        client.push()


def test_connect_retries_until_front_is_up(
    tmp_path: Path, fake_front: Callable[..., FakeFront]
) -> None:
    """A connect racing the front's startup waits for it instead of crashing."""
    path = str(tmp_path / "bus.sock")
    memory = ProcessMemory()

    def _late_start() -> None:
        fake_front(values={"level": 4.2})

    starter = threading.Timer(0.3, _late_start)
    starter.start()
    try:
        with _connected(
            BusClient(
                path, ProcessMemoryBackend(memory), exchange_timeout_s=_TIMEOUT_S, inputs=("level",)
            )
        ) as client:
            client.pull()
    finally:
        starter.join()
    assert memory.snapshot()["level"] == 4.2


def test_connect_gives_up_at_deadline(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    """A front that never appears raises the dial error once the deadline passes."""
    monkeypatch.setattr("runner.medium.CONNECT_DEADLINE_S", 0.2)
    monkeypatch.setattr("runner.medium.CONNECT_INTERVAL_S", 0.05)
    client = BusClient(
        str(tmp_path / "missing.sock"),
        ProcessMemoryBackend(ProcessMemory()),
        exchange_timeout_s=_TIMEOUT_S,
    )
    with pytest.raises(FileNotFoundError):
        client.connect()


def test_stalled_front_times_out_as_bus_error(tmp_path: Path) -> None:
    """A front that accepts but never answers fails the exchange instead of blocking."""
    path = str(tmp_path / "bus.sock")
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as listener:
        listener.bind(path)
        listener.listen(1)
        client = BusClient(
            path, ProcessMemoryBackend(ProcessMemory()), exchange_timeout_s=0.2, inputs=("level",)
        )
        client.connect()
        try:
            with pytest.raises(BusError, match="exchange failed"):
                client.pull()
        finally:
            client.close()


def test_parse_start_reads_the_instant() -> None:
    """A START reply carries the start instant in nanoseconds."""
    assert _parse_start("START 123456789") == 123456789


@pytest.mark.parametrize(
    "bad", ["START", "START -1", "START 1.5", "START 1 2", "VALS", "START \u00b2"]
)
def test_parse_start_rejects_bad_replies(bad: str) -> None:
    """Anything but START and a non-negative integer is a BusError."""
    with pytest.raises(BusError, match="START"):
        _parse_start(bad)


def _client(path: str, **signals: tuple[str, ...]) -> BusClient:
    """A client of the front at path for a node with the given inputs and outputs."""
    return BusClient(
        path, ProcessMemoryBackend(ProcessMemory()), exchange_timeout_s=_TIMEOUT_S, **signals
    )


def test_wait_start_returns_the_fronts_instant(
    tmp_path: Path, fake_front: Callable[..., FakeFront]
) -> None:
    """The client registers its node and hands out the instant the front answers with."""
    front = fake_front()
    with _connected(_client(str(tmp_path / "bus.sock"))) as client:
        assert client.wait_start("tank") == front.start_ns
    assert front.waiting == ["tank"]


def test_wait_start_outlasts_the_exchange_timeout(
    tmp_path: Path, fake_front: Callable[..., FakeFront]
) -> None:
    """The front holds WAIT_START until the backend sets the instant, past any exchange bound.

    The exchange timeout is restored afterwards, for the cycle's exchanges.
    """
    front = fake_front(hold=True)
    client = BusClient(
        str(tmp_path / "bus.sock"), ProcessMemoryBackend(ProcessMemory()), exchange_timeout_s=0.1
    )
    threading.Timer(0.3, front.set_start, args=(42,)).start()
    with _connected(client):
        assert client.wait_start("tank") == 42
        assert client._conn is not None and client._conn.gettimeout() == 0.1


def test_interrupt_ends_a_pending_wait(
    tmp_path: Path, fake_front: Callable[..., FakeFront]
) -> None:
    """Cutting the connection ends a wait the front would otherwise hold forever."""
    fake_front(hold=True)
    with _connected(_client(str(tmp_path / "bus.sock"))) as client:
        threading.Timer(0.2, client.interrupt).start()
        started = time.monotonic()
        with pytest.raises(BusError):
            client.wait_start("tank")
        assert time.monotonic() - started < _TIMEOUT_S


def test_interrupt_is_a_no_op_without_a_live_connection(
    tmp_path: Path, fake_front: Callable[..., FakeFront]
) -> None:
    """Interrupting before connecting, or twice, does nothing."""
    fake_front()
    client = _client(str(tmp_path / "bus.sock"))
    client.interrupt()
    with _connected(client):
        client.interrupt()
        client.interrupt()


def test_wait_start_before_connect_raises() -> None:
    """Waiting for the start before connecting is a BusError."""
    with pytest.raises(BusError, match="not connected"):
        _client("/nonexistent.sock").wait_start("tank")


def test_wait_start_reports_an_error_reply(
    tmp_path: Path, fake_front: Callable[..., FakeFront]
) -> None:
    """A front refusing WAIT_START fails the wait with its reason."""
    fake_front(force_error=True)
    with (
        _connected(_client(str(tmp_path / "bus.sock"))) as client,
        pytest.raises(BusError, match="rejected"),
    ):
        client.wait_start("tank")


def test_no_signals_exchanges_nothing(tmp_path: Path, fake_front: Callable[..., FakeFront]) -> None:
    """A node with no inputs does not GET_ALL, and one with no outputs does not SET_ALL."""
    front = fake_front(values={"level": 1.0})
    with _connected(_client(str(tmp_path / "bus.sock"))) as client:
        client.pull()
        client.push()
    assert front.requests == []
