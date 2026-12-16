"""The guest's serial console: one reader of QEMU's pty, broadcast over a Unix socket.

The launcher opens the console (``open_console``) and serves it on a thread
(``serve``): every byte the guest writes goes to the launcher's stdout and to
every connected client, and every client's input goes to the guest. A pty hands
each byte to only one reader, so this module is the only one.

Run as ``python -m qemu_runner.console``, it is the lookup the backend's
``deployment.FindConsole`` executes: it prints the socket path and exits 0 once
the console is served, and exits 1 otherwise.
"""

from __future__ import annotations

import contextlib
import logging
import os
import socket
import sys
import termios
import threading
import tty

from qemu_runner.log import LOGGER_NAME, fields

#: The Unix socket the console is broadcast on.
CONSOLE_SOCK_PATH = "/run/qemu-runner/console.sock"
#: The record holding CONSOLE_SOCK_PATH, written once the socket listens.
CONSOLE_RECORD_PATH = "/run/qemu-runner/console.path"
#: Pending connections the socket queues.
_BACKLOG = 4
#: Clients served at once; a further connection is closed on accept.
MAX_CLIENTS = 8
#: Bytes read from the pty or a client in one call.
_CHUNK = 4096

_log = logging.getLogger(f"{LOGGER_NAME}.console")


def open_console(pty_path: str) -> tuple[socket.socket, int]:
    """Listen on CONSOLE_SOCK_PATH and open the guest's pty in raw mode.

    Raises:
        OSError: if the socket cannot listen or the pty cannot be opened;
            nothing is left open.
    """
    with contextlib.suppress(FileNotFoundError):
        os.remove(CONSOLE_SOCK_PATH)
    server = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    pty_fd = -1
    try:
        server.bind(CONSOLE_SOCK_PATH)
        # Exec sessions connect as root without DAC_OVERRIDE, an "other" to the qemu-owned
        # socket, and connecting needs only write; the 0770 directory keeps others out
        os.chmod(CONSOLE_SOCK_PATH, 0o602)  # noqa: S103 -- other-write is what root's connect needs
        server.listen(_BACKLOG)
        pty_fd = os.open(pty_path, os.O_RDWR)
        # Raw mode passes bytes through like a serial line, prompts included
        tty.setraw(pty_fd)
    except (OSError, termios.error) as error:
        if pty_fd >= 0:
            os.close(pty_fd)
        server.close()
        raise OSError(f"cannot open the console on {pty_path!r}: {error}") from error
    return server, pty_fd


def publish() -> None:
    """Record CONSOLE_SOCK_PATH at CONSOLE_RECORD_PATH, for the lookup to print."""
    with open(CONSOLE_RECORD_PATH, "w", encoding="ascii") as handle:
        handle.write(CONSOLE_SOCK_PATH + "\n")


def serve(server: socket.socket, pty_fd: int) -> None:
    """Broadcast the guest's pty to stdout and to clients until it closes, then close both."""
    clients: list[socket.socket] = []
    lock = threading.Lock()
    threading.Thread(
        target=_accept_clients, args=(server, pty_fd, clients, lock), daemon=True
    ).start()
    try:
        while True:
            try:
                chunk = os.read(pty_fd, _CHUNK)
            except OSError:
                return
            if not chunk:
                return
            sys.stdout.buffer.write(chunk)
            sys.stdout.buffer.flush()
            _broadcast(chunk, clients, lock)
    finally:
        # Closing the server also ends _accept_clients
        os.close(pty_fd)
        server.close()


def _accept_clients(
    server: socket.socket, pty_fd: int, clients: list[socket.socket], lock: threading.Lock
) -> None:
    """Accept clients until the server closes, each relayed onto the pty by its own thread."""
    while True:
        try:
            conn, _ = server.accept()
        except OSError:
            return
        with lock:
            admitted = len(clients) < MAX_CLIENTS
            if admitted:
                clients.append(conn)
        if not admitted:
            _log.warning("console client refused", extra=fields(max_clients=MAX_CLIENTS))
            conn.close()
            continue
        threading.Thread(
            target=_relay_input, args=(conn, pty_fd, clients, lock), daemon=True
        ).start()


def _relay_input(
    conn: socket.socket, pty_fd: int, clients: list[socket.socket], lock: threading.Lock
) -> None:
    """Forward one client's bytes onto the pty until it disconnects, then drop it."""
    with contextlib.suppress(OSError):
        while data := conn.recv(_CHUNK):
            os.write(pty_fd, data)
    with lock:
        if conn in clients:
            clients.remove(conn)
    conn.close()


def _broadcast(chunk: bytes, clients: list[socket.socket], lock: threading.Lock) -> None:
    """Send chunk to every client without blocking; drop and shut down one that cannot take it."""
    with lock:
        dead = []
        for conn in clients:
            try:
                sent = conn.send(chunk, socket.MSG_DONTWAIT)
            except OSError:
                sent = -1
            if sent != len(chunk):
                dead.append(conn)
        for conn in dead:
            clients.remove(conn)
            with contextlib.suppress(OSError):
                conn.shutdown(socket.SHUT_RDWR)


def main() -> int:
    """Print the served console's socket path and return 0, or return 1 when none is served."""
    try:
        with open(CONSOLE_RECORD_PATH, encoding="ascii") as handle:
            path = handle.read().strip()
    except OSError:
        return 1
    if not path:
        return 1
    print(path)
    return 0


if __name__ == "__main__":
    sys.exit(main())
