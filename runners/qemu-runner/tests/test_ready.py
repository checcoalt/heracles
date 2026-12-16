"""Tests for the readiness probe: the port and lease checks and the exit codes."""

from __future__ import annotations

import json
import socket
from collections.abc import Callable
from pathlib import Path

import pytest

from conftest import iface_json, make_vm, vm_json
from qemu_runner import ready

_TWO_IFACES = [iface_json(1), iface_json(2)]


def _fake_connect(reachable: set[str]) -> Callable[[tuple[str, int], float], socket.socket]:
    """Return a create_connection stand-in that succeeds only for the given guest addresses."""

    def connect(target: tuple[str, int], timeout: float) -> socket.socket:
        if target[0] in reachable:
            return socket.socket()
        raise ConnectionRefusedError("refused")

    return connect


@pytest.mark.parametrize(
    ("reachable", "expected"),
    [({"10.20.0.5"}, True), (set(), False)],
    ids=["one guest address answers", "none answers"],
)
def test_port_check(monkeypatch: pytest.MonkeyPatch, reachable: set[str], expected: bool) -> None:
    """With a port, the guest is ready once a connect succeeds on any of its addresses."""
    monkeypatch.setattr(socket, "create_connection", _fake_connect(reachable))
    vm = make_vm(ready={"port": 22}, interfaces=_TWO_IFACES)
    assert ready.ready(vm) is expected


@pytest.mark.parametrize(
    ("leases", "expected"),
    [
        ("1700000000 52:54:00:12:34:02 10.20.0.5 box *\n", True),
        ("1700000000 52:54:00:aa:bb:cc 10.99.0.9 other *\nshort line\n\n", False),
        ("", False),
        (None, False),
    ],
    ids=["guest leased", "other client only", "empty file", "no file yet"],
)
def test_lease_check(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path, leases: str | None, expected: bool
) -> None:
    """Without a port, the guest is ready once any of its addresses is in the lease file."""
    path = tmp_path / "dnsmasq.leases"
    if leases is not None:
        path.write_text(leases, encoding="utf-8")
    monkeypatch.setattr(ready, "LEASES_PATH", str(path))
    assert ready.ready(make_vm(interfaces=_TWO_IFACES)) is expected


def test_port_open_against_a_real_listener() -> None:
    """_port_open connects to a listening port and reports a closed one as not open."""
    listener = socket.socket()
    listener.bind(("127.0.0.1", 0))
    listener.listen(1)
    port = listener.getsockname()[1]
    assert ready._port_open("127.0.0.1", port) is True
    listener.close()
    assert ready._port_open("127.0.0.1", port) is False


@pytest.mark.parametrize(
    ("reachable", "code"), [({"10.10.0.5"}, 0), (set(), 1)], ids=["ready", "not ready"]
)
def test_main_exit_code_follows_readiness(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path, reachable: set[str], code: int
) -> None:
    """Main exits 0 when ready and 1 while not ready yet."""
    monkeypatch.setattr(socket, "create_connection", _fake_connect(reachable))
    path = tmp_path / "spec.json"
    path.write_text(json.dumps(vm_json(ready={"port": 22})), encoding="utf-8")
    assert ready.main([str(path)]) == code


@pytest.mark.parametrize(
    "content",
    [None, b"\xff\xfe", b'{"name": "x"}'],
    ids=["missing", "not UTF-8", "invalid spec"],
)
def test_main_exits_two_for_an_unreadable_spec(
    tmp_path: Path, capsys: pytest.CaptureFixture[str], content: bytes | None
) -> None:
    """A spec that cannot be read is fatal: exit 2, with one ERROR line naming the path."""
    path = tmp_path / "spec.json"
    if content is not None:
        path.write_bytes(content)
    assert ready.main([str(path)]) == 2
    err = capsys.readouterr().err
    assert 'ERROR [qemu-runner] "cannot load spec" path=' in err


@pytest.mark.parametrize("argv", [[], ["a", "b"]], ids=["no argument", "two arguments"])
def test_main_exits_two_for_wrong_arguments(argv: list[str]) -> None:
    """Wrong arguments are fatal: exit 2."""
    assert ready.main(argv) == 2
