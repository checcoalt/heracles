"""Tests for the guest console: the pty broadcast server and the lookup the backend runs."""

from __future__ import annotations

import contextlib
import os
import pty
import select
import socket
import stat
import threading
import time
from collections.abc import Callable, Iterator
from pathlib import Path

import pytest

from qemu_runner import console


@pytest.fixture
def sock_path(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> str:
    """Point CONSOLE_SOCK_PATH at a temporary socket."""
    path = str(tmp_path / "console.sock")
    monkeypatch.setattr(console, "CONSOLE_SOCK_PATH", path)
    return path


@pytest.fixture
def guest(sock_path: str) -> Iterator[tuple[int, threading.Thread]]:
    """Serve a real pty as the guest console; yield its master end and the server thread."""
    master, slave = pty.openpty()
    slave_path = os.ttyname(slave)
    os.close(slave)
    server, pty_fd = console.open_console(slave_path)
    thread = threading.Thread(target=console.serve, args=(server, pty_fd), daemon=True)
    thread.start()
    yield master, thread
    with contextlib.suppress(OSError):
        os.close(master)


def _connect(path: str) -> socket.socket:
    """Connect a console client and return it with a receive timeout."""
    client = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    client.connect(path)
    client.settimeout(2.0)
    return client


def _read_fd(fd: int, size: int) -> bytes:
    """Read up to size bytes from fd, waiting at most two seconds in all."""
    deadline = time.monotonic() + 2.0
    data = b""
    while len(data) < size:
        remaining = deadline - time.monotonic()
        if remaining <= 0 or not select.select([fd], [], [], remaining)[0]:
            break
        data += os.read(fd, size - len(data))
    return data


def _wait_until(predicate: Callable[[], bool]) -> None:
    """Poll predicate for up to two seconds."""
    deadline = time.monotonic() + 2.0
    while not predicate():
        if time.monotonic() > deadline:
            raise AssertionError("condition never became true")
        time.sleep(0.01)


def _registered(client: socket.socket, master: int) -> None:
    """Prove a client is registered: a byte it sends reaches the guest."""
    client.sendall(b"x")
    assert _read_fd(master, 1) == b"x"


def test_open_console_listens_with_a_socket_any_exec_session_can_use(
    sock_path: str, tmp_path: Path
) -> None:
    """The socket accepts once open_console returns and is mode 0602; a stale file is replaced."""
    Path(sock_path).write_text("stale", encoding="ascii")
    master, slave = pty.openpty()
    server, pty_fd = console.open_console(os.ttyname(slave))
    client = _connect(sock_path)
    assert stat.S_IMODE(os.stat(sock_path).st_mode) == 0o602
    for closeable in (client, server):
        closeable.close()
    for fd in (pty_fd, master, slave):
        os.close(fd)


def test_open_console_closes_the_socket_when_the_pty_cannot_open(sock_path: str) -> None:
    """A pty that cannot open raises OSError and leaves the socket closed."""
    with pytest.raises(OSError, match="cannot open the console"):
        console.open_console("/dev/pts/does-not-exist")
    probe = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    with pytest.raises(OSError):
        probe.connect(sock_path)
    probe.close()


def test_serve_broadcasts_the_guest_and_relays_client_input(
    guest: tuple[int, threading.Thread],
    sock_path: str,
    capsysbinary: pytest.CaptureFixture[bytes],
) -> None:
    """Guest output reaches stdout and every client; each client's input reaches the guest."""
    master, _ = guest
    first, second = _connect(sock_path), _connect(sock_path)
    _registered(first, master)
    _registered(second, master)
    os.write(master, b"login: ")
    assert first.recv(16) == b"login: "
    assert second.recv(16) == b"login: "
    second.sendall(b"root\n")
    assert _read_fd(master, 5) == b"root\n"
    _wait_until(lambda: b"login: " in capsysbinary.readouterr().out)
    first.close()
    second.close()


def test_serve_closes_everything_when_the_guest_goes_away(
    guest: tuple[int, threading.Thread], sock_path: str
) -> None:
    """When the pty closes, serve returns and the socket stops accepting."""
    master, thread = guest
    client = _connect(sock_path)
    _registered(client, master)
    client.close()
    os.close(master)
    thread.join(timeout=2.0)
    assert not thread.is_alive()

    def refused() -> bool:
        probe = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        try:
            probe.connect(sock_path)
        except OSError:
            return True
        finally:
            probe.close()
        return False

    _wait_until(refused)


def test_serve_refuses_clients_beyond_the_cap(
    guest: tuple[int, threading.Thread], sock_path: str, monkeypatch: pytest.MonkeyPatch
) -> None:
    """With MAX_CLIENTS connected, a further client is closed at once; a freed slot is reused."""
    monkeypatch.setattr(console, "MAX_CLIENTS", 2)
    master, _ = guest
    admitted = [_connect(sock_path) for _ in range(2)]
    for client in admitted:
        _registered(client, master)
    extra = _connect(sock_path)
    assert extra.recv(16) == b""  # closed by the server
    admitted.pop().close()
    time.sleep(0.1)  # let the relay thread drop the closed client
    again = _connect(sock_path)
    _registered(again, master)
    for client in (*admitted, extra, again):
        client.close()


def test_broadcast_drops_a_hung_up_client_and_keeps_the_others() -> None:
    """A client whose peer is gone is dropped; the chunk still reaches the live one."""
    live, live_peer = socket.socketpair()
    dead, dead_peer = socket.socketpair()
    dead_peer.close()
    clients = [live, dead]
    console._broadcast(b"hello", clients, threading.Lock())
    assert live_peer.recv(16) == b"hello"
    assert clients == [live]
    for sock in (live, live_peer, dead):
        sock.close()


def test_broadcast_drops_a_client_that_stops_reading_instead_of_blocking() -> None:
    """A client with a full buffer is dropped and shut down rather than stalling the console."""
    stalled, stalled_peer = socket.socketpair()
    live, live_peer = socket.socketpair()
    with contextlib.suppress(BlockingIOError):
        while True:  # fill the stalled client's buffer, as a reader that stopped would
            stalled.send(b"x" * 65536, socket.MSG_DONTWAIT)
    clients = [stalled, live]
    console._broadcast(b"hello", clients, threading.Lock())
    assert clients == [live]
    assert live_peer.recv(16) == b"hello"
    stalled_peer.settimeout(2.0)
    while stalled_peer.recv(1 << 20):
        pass  # reaches EOF: the server side was shut down
    for sock in (stalled, stalled_peer, live, live_peer):
        sock.close()


def test_relay_input_writes_to_the_pty_and_drops_the_client_on_disconnect() -> None:
    """A client's bytes land on the pty; its disconnect removes it from the list."""
    client, server_side = socket.socketpair()
    read_fd, write_fd = os.pipe()
    clients = [server_side]
    client.sendall(b"assign wan\n")
    client.close()
    console._relay_input(server_side, write_fd, clients, threading.Lock())
    assert os.read(read_fd, 64) == b"assign wan\n"
    assert clients == []
    os.close(read_fd)
    os.close(write_fd)


def test_relay_input_drops_the_client_when_the_pty_write_fails() -> None:
    """A write error on the pty ends the relay and removes the client."""
    client, server_side = socket.socketpair()
    read_fd, write_fd = os.pipe()
    os.close(read_fd)  # writing to the pipe now fails with EPIPE
    clients = [server_side]
    client.sendall(b"x")
    console._relay_input(server_side, write_fd, clients, threading.Lock())
    assert clients == []
    client.close()
    os.close(write_fd)


def test_publish_then_lookup_prints_the_socket_path(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    """After publish, the lookup prints CONSOLE_SOCK_PATH alone and exits 0."""
    monkeypatch.setattr(console, "CONSOLE_RECORD_PATH", str(tmp_path / "console.path"))
    console.publish()
    assert console.main() == 0
    assert capsys.readouterr().out == console.CONSOLE_SOCK_PATH + "\n"


@pytest.mark.parametrize("content", [None, "", "\n"], ids=["no record", "empty", "blank"])
def test_lookup_exits_one_without_a_served_console(
    monkeypatch: pytest.MonkeyPatch,
    tmp_path: Path,
    capsys: pytest.CaptureFixture[str],
    content: str | None,
) -> None:
    """No record, or an empty one, means no console yet: exit 1 and print nothing."""
    record = tmp_path / "console.path"
    if content is not None:
        record.write_text(content, encoding="ascii")
    monkeypatch.setattr(console, "CONSOLE_RECORD_PATH", str(record))
    assert console.main() == 1
    assert capsys.readouterr().out == ""


def test_open_console_refuses_a_path_that_is_not_a_terminal(sock_path: str) -> None:
    """A path that opens but is no tty fails raw mode: OSError, the fd and socket closed."""
    with pytest.raises(OSError, match="cannot open the console"):
        console.open_console(os.devnull)
    probe = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    with pytest.raises(OSError):
        probe.connect(sock_path)
    probe.close()


def test_serve_returns_at_end_of_file(sock_path: str) -> None:
    """A console fd that reaches end of file ends serve, which closes it."""
    server = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    server.bind(sock_path)
    server.listen(1)
    read_fd, write_fd = os.pipe()
    os.close(write_fd)
    console.serve(server, read_fd)
    with pytest.raises(OSError):
        os.fstat(read_fd)
    assert server.fileno() == -1


def test_relay_input_closes_a_client_already_dropped_by_broadcast() -> None:
    """A client the broadcast already dropped is closed without touching the list."""
    client, server_side = socket.socketpair()
    read_fd, write_fd = os.pipe()
    others: list[socket.socket] = []
    client.close()
    console._relay_input(server_side, write_fd, others, threading.Lock())
    assert server_side.fileno() == -1
    assert others == []
    os.close(read_fd)
    os.close(write_fd)
