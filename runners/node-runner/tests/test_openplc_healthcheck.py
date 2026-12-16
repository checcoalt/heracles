"""Tests for runners/openplc-runner/healthcheck.py, loaded by path.

The health record is written by the real `runner.openplc.Bridge`, so the two
sides of that file stay in step; the REST API is a local HTTPS server with a
self-signed certificate, as the runtime's is.
"""

from __future__ import annotations

import http.server
import importlib.util
import json
import shutil
import ssl
import subprocess
import threading
import time
import types
from collections.abc import Iterator
from pathlib import Path

import pytest

from runner import openplc

_SCRIPT = Path(__file__).resolve().parents[2] / "openplc-runner" / "healthcheck.py"
#: A valid openplc node's spec, as the backend mounts it.
_SPEC = {
    "name": "plc",
    "runtime": "openplc",
    "logging": {"level": "info", "format": "text", "io_snapshot_interval_ms": 1000},
    "bus": {"exchange_timeout_ms": 5000},
    "openplc": {"io": {"level": "%ID0"}, "step_ms": 100},
}


def _load() -> types.ModuleType:
    spec = importlib.util.spec_from_file_location("healthcheck", _SCRIPT)
    assert spec is not None and spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


health = _load()


def _write_json(path: Path, value: object) -> Path:
    path.write_text(json.dumps(value), encoding="utf-8")
    return path


def test_paths_match_the_bridge() -> None:
    """The check reads the spec and the health record where the bridge uses them."""
    assert Path(openplc.SPEC_PATH) == health.SPEC_PATH
    assert Path("/run/heracles-bridge-health.json") == health.HEALTH_PATH


@pytest.mark.parametrize(
    ("spec", "expected"),
    [
        (None, False),
        (_SPEC, True),
        ({**_SPEC, "openplc": None}, False),
        ({"name": "plc", "runtime": "controller"}, False),
        ([_SPEC], False),
    ],
    ids=["no spec", "openplc block", "null openplc block", "another runtime", "not an object"],
)
def test_has_bridge_needs_an_openplc_block(tmp_path: Path, spec: object, expected: bool) -> None:
    """Only a mounted spec with an openplc block gives the bridge a PLC to run."""
    path = tmp_path / "spec.json"
    if spec is not None:
        _write_json(path, spec)
    assert health.has_bridge(path) is expected


def test_has_bridge_raises_on_a_corrupt_spec(tmp_path: Path) -> None:
    """A spec that is not JSON is an error, which main turns into unhealthy."""
    path = tmp_path / "spec.json"
    path.write_text("{", encoding="utf-8")
    with pytest.raises(ValueError):
        health.has_bridge(path)


_NOW = 1000.0


@pytest.mark.parametrize(
    ("record", "expected"),
    [
        ({"running": True, "at": _NOW - 1, "max_age": 2.0, "error": ""}, True),
        ({"running": True, "at": _NOW - 2, "max_age": 2.0, "error": ""}, True),
        ({"running": True, "at": _NOW - 2.5, "max_age": 2.0, "error": ""}, False),
        ({"running": True, "at": _NOW + 1, "max_age": 2.0, "error": ""}, False),
        ({"running": False, "at": _NOW, "max_age": 2.0, "error": ""}, False),
        ({"running": True, "at": _NOW, "max_age": 2.0, "error": "bus lost"}, False),
        ({"running": True, "max_age": 2.0}, False),
        ({"running": True, "at": "now", "max_age": 2.0}, False),
        (["running"], False),
    ],
    ids=[
        "fresh",
        "exactly max_age old",
        "stale",
        "stamped in the future",
        "stopped",
        "failed",
        "no timestamp",
        "timestamp not a number",
        "not an object",
    ],
)
def test_bridge_healthy_needs_a_fresh_error_free_running_record(
    tmp_path: Path, record: object, expected: bool
) -> None:
    """The record must say running, carry no error and be at most max_age old."""
    path = _write_json(tmp_path / "health.json", record)
    assert health.bridge_healthy(path, _NOW) is expected


def test_bridge_healthy_is_false_without_a_record(tmp_path: Path) -> None:
    """A bridge that never ran has written no record."""
    assert health.bridge_healthy(tmp_path / "absent.json", _NOW) is False


@pytest.mark.parametrize(
    ("running", "expected"), [(True, True), (False, False)], ids=["running", "stopped"]
)
def test_bridge_healthy_reads_the_bridges_own_record(
    tmp_path: Path, running: bool, expected: bool
) -> None:
    """A record written by runner.openplc.Bridge is read as the bridge meant it."""
    spec = _write_json(tmp_path / "spec.json", _SPEC)
    record = tmp_path / "health.json"
    bridge = openplc.Bridge(object(), str(spec), health_path=str(record))  # type: ignore[arg-type]
    bridge._write_health(running)
    assert health.bridge_healthy(record, time.monotonic()) is expected


class _Handler(http.server.BaseHTTPRequestHandler):
    """Answers every GET with the status the server was given."""

    def do_GET(self) -> None:
        self.send_response(self.server.status)  # type: ignore[attr-defined]
        self.end_headers()

    def log_message(self, *args: object) -> None:
        """Keep the test output quiet."""


@pytest.fixture(scope="module")
def certificate(tmp_path_factory: pytest.TempPathFactory) -> tuple[Path, Path]:
    """A self-signed certificate and key for 127.0.0.1."""
    openssl = shutil.which("openssl")
    if openssl is None:
        pytest.skip("openssl is required to make a self-signed certificate")
    folder = tmp_path_factory.mktemp("tls")
    cert, key = folder / "cert.pem", folder / "key.pem"
    subprocess.run(
        [
            openssl,
            *("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1"),
            *("-subj", "/CN=openplc", "-keyout", str(key), "-out", str(cert)),
        ],
        check=True,
        capture_output=True,
    )
    return cert, key


@pytest.fixture
def api(certificate: tuple[Path, Path]) -> Iterator[http.server.HTTPServer]:
    """A local HTTPS server standing in for the runtime's REST API."""
    server = http.server.HTTPServer(("127.0.0.1", 0), _Handler)
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(*certificate)
    server.socket = context.wrap_socket(server.socket, server_side=True)
    server.status = 200  # type: ignore[attr-defined]
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        yield server
    finally:
        server.shutdown()
        server.server_close()
        thread.join()


def _url(server: http.server.HTTPServer) -> str:
    return f"https://127.0.0.1:{server.server_address[1]}/api/version"


@pytest.mark.parametrize(
    ("status", "expected"), [(200, True), (204, False)], ids=["ok", "no content"]
)
def test_api_healthy_accepts_the_self_signed_api_only_on_200(
    api: http.server.HTTPServer, status: int, expected: bool
) -> None:
    """The runtime's self-signed certificate is accepted; only a 200 is healthy."""
    api.status = status  # type: ignore[attr-defined]
    assert health.api_healthy(_url(api)) is expected


def test_api_healthy_refuses_a_url_that_is_not_https() -> None:
    """Only https reaches urlopen: no file: or plain http URL is opened."""
    with pytest.raises(ValueError, match="not https"):
        health.api_healthy("file:///etc/passwd")


def test_api_healthy_raises_on_an_http_error(api: http.server.HTTPServer) -> None:
    """An HTTP error is an OSError, which main turns into unhealthy."""
    api.status = 503  # type: ignore[attr-defined]
    with pytest.raises(OSError):
        health.api_healthy(_url(api))


@pytest.fixture
def paths(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> tuple[Path, Path]:
    """Point the check's spec and health record at tmp_path, an unreachable API by default."""
    spec, record = tmp_path / "spec.json", tmp_path / "health.json"
    monkeypatch.setattr(health, "SPEC_PATH", spec)
    monkeypatch.setattr(health, "HEALTH_PATH", record)
    monkeypatch.setattr(health, "API_URL", "https://127.0.0.1:9/api/version")
    return spec, record


def test_main_checks_the_bridge_when_the_spec_configures_one(paths: tuple[Path, Path]) -> None:
    """With an openplc spec the record decides, not the API."""
    spec, record = paths
    _write_json(spec, _SPEC)
    assert health.main() == 1
    _write_json(record, {"running": True, "at": time.monotonic(), "max_age": 5.0, "error": ""})
    assert health.main() == 0


def test_main_checks_the_api_without_a_bridge(
    paths: tuple[Path, Path], api: http.server.HTTPServer, monkeypatch: pytest.MonkeyPatch
) -> None:
    """A bare runtime is healthy while its API answers, unhealthy when it cannot be reached."""
    assert health.main() == 1
    monkeypatch.setattr(health, "API_URL", _url(api))
    assert health.main() == 0


def test_main_reports_a_corrupt_spec_as_unhealthy(paths: tuple[Path, Path]) -> None:
    """An unreadable spec is an exit code of 1, not a traceback."""
    spec, _ = paths
    spec.write_bytes(b"\xff{")
    assert health.main() == 1
