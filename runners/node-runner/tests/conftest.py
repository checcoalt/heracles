"""Shared test fixtures: a stand-in for the field-bus front, and a minimal FMU.

The FMU is built at test time from tests/fixtures/tank.c rather than committed as a
binary, so the fixture stays portable, inspectable, and free of a platform-
specific artifact in the repository. The model is the same tank as `_TANK` in
test_runtimes_plant.py (initial ``level`` 2.0, ``level' = inflow - 1.0``), so the
FMU-backed integrator gets the same known-answer coverage as the script-backed
one, letting the two be compared directly.
"""

from __future__ import annotations

import logging
import shutil
import socket
import subprocess
import threading
import time
import zipfile
from collections.abc import Callable, Iterator, Mapping
from pathlib import Path

import pytest

from runner import logging_setup

#: `modelIdentifier` matches the compiled library's basename ("tank"); the
#: value references match tests/fixtures/tank.c's switch statements.
_MODEL_DESCRIPTION = (
    '<?xml version="1.0" encoding="UTF-8"?>\n'
    '<fmiModelDescription fmiVersion="2.0" modelName="heracles_test_tank"\n'
    '                      guid="{12345678-1234-1234-1234-123456789abc}">\n'
    '  <CoSimulation modelIdentifier="tank"/>\n'
    "  <ModelVariables>\n"
    '    <ScalarVariable name="inflow" valueReference="0" causality="input">\n'
    '      <Real start="0.0"/>\n'
    "    </ScalarVariable>\n"
    '    <ScalarVariable name="level" valueReference="1" causality="output" initial="exact">\n'
    '      <Real start="2.0"/>\n'
    "    </ScalarVariable>\n"
    '    <ScalarVariable name="mode" valueReference="0" causality="input">\n'
    "      <Integer/>\n"
    "    </ScalarVariable>\n"
    '    <ScalarVariable name="next_mode" valueReference="1" causality="output">\n'
    "      <Enumeration/>\n"
    "    </ScalarVariable>\n"
    '    <ScalarVariable name="valve" valueReference="0" causality="input">\n'
    "      <Boolean/>\n"
    "    </ScalarVariable>\n"
    '    <ScalarVariable name="valve_shut" valueReference="1" causality="output">\n'
    "      <Boolean/>\n"
    "    </ScalarVariable>\n"
    '    <ScalarVariable name="label" valueReference="0" causality="output">\n'
    "      <String/>\n"
    "    </ScalarVariable>\n"
    "  </ModelVariables>\n"
    "</fmiModelDescription>\n"
)


@pytest.fixture(scope="session")
def _tank_shared_library(tmp_path_factory: pytest.TempPathFactory) -> Path:
    """Compile the tank model's FMI 2.0 shared library once for the whole run."""
    if shutil.which("gcc") is None:
        pytest.skip("gcc is required to build the test FMU fixture")
    source = Path(__file__).parent / "fixtures" / "tank.c"
    library = tmp_path_factory.mktemp("tank-fmu-build") / "tank.so"
    subprocess.run(
        ["gcc", "-shared", "-fPIC", "-o", str(library), str(source)],
        check=True,
    )
    return library


@pytest.fixture
def tank_fmu(tmp_path: Path, _tank_shared_library: Path) -> Path:
    """Package the compiled tank model as a minimal FMI 2.0 co-simulation FMU.

    The same model as `_TANK` in test_runtimes_plant.py: initial ``level`` 2.0,
    ``level' = inflow - 1.0``, exposed as an ``inflow`` input and a ``level``
    output, plus integer and boolean variables with the same value references.
    """
    from fmpy import platform, sharedLibraryExtension

    archive = tmp_path / "tank.fmu"
    with zipfile.ZipFile(archive, "w") as zf:
        zf.writestr("modelDescription.xml", _MODEL_DESCRIPTION)
        zf.write(_tank_shared_library, f"binaries/{platform}/tank{sharedLibraryExtension}")
    return archive


class FakeFront:
    """The host's signal-loop front, reduced, serving any number of connections.

    It serves values, records publishes and hands out a start instant.
    ``WAIT_START <node>`` records the node in ``waiting`` and is answered
    with ``start_ns`` (the front's creation by default), or held until
    `set_start` when ``hold`` is true, as the backend holds it until every
    simulated node is ready.
    """

    def __init__(
        self,
        path: str,
        values: Mapping[str, float],
        *,
        hold: bool = False,
        force_error: bool = False,
    ) -> None:
        """Listen on path, serving values to GET."""
        self.values = dict(values)
        self.received: dict[str, float] = {}
        self.requests: list[str] = []
        #: The nodes that asked for the start, in order.
        self.waiting: list[str] = []
        self.start_ns = time.monotonic_ns()
        self._started = threading.Event()
        if not hold:
            self._started.set()
        self._force_error = force_error
        self._sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self._sock.bind(path)
        self._sock.listen(8)
        threading.Thread(target=self._accept, daemon=True).start()

    def set_start(self, start_ns: int) -> None:
        """Set the start instant, answering every held ``WAIT_START``."""
        self.start_ns = start_ns
        self._started.set()

    def _accept(self) -> None:
        while True:
            try:
                conn, _ = self._sock.accept()
            except OSError:
                return
            threading.Thread(target=self._serve, args=(conn,), daemon=True).start()

    def _serve(self, conn: socket.socket) -> None:
        with conn, conn.makefile("rw", encoding="ascii", newline="\n") as stream:
            try:
                for raw in stream:
                    stream.write(self._respond(raw.strip()) + "\n")
                    stream.flush()
            except OSError:
                return

    def _respond(self, line: str) -> str:
        self.requests.append(line)
        if self._force_error:
            return "ERR rejected"
        if line.startswith("GET "):
            names = line.split()[1:]
            unknown = [name for name in names if name not in self.values]
            if unknown:
                return f"ERR unknown signal: {unknown[0]}"
            return "VALS " + " ".join(f"{name}={self.values[name]}" for name in names)
        if line.startswith("SET_ALL"):
            for token in line[len("SET_ALL") :].split():
                name, _, value = token.partition("=")
                self.received[name] = float(value)
            return "OK"
        if line.startswith("WAIT_START "):
            self.waiting.append(line.removeprefix("WAIT_START "))
            self._started.wait()
            return f"START {self.start_ns}"
        return "ERR unknown command"

    def stop(self) -> None:
        """Stop listening."""
        self._sock.close()


@pytest.fixture
def fake_front(tmp_path: Path) -> Iterator[Callable[..., FakeFront]]:
    """Build fake fronts on sockets under tmp_path, stopping them all afterwards.

    The factory takes the socket's file name, the values to serve, and
    FakeFront's keyword options.
    """
    fronts: list[FakeFront] = []

    def make(
        name: str = "bus.sock", values: Mapping[str, float] | None = None, **options: bool
    ) -> FakeFront:
        front = FakeFront(str(tmp_path / name), values or {}, **options)
        fronts.append(front)
        return front

    yield make
    for front in fronts:
        front.stop()


@pytest.fixture
def bus_front(
    fake_front: Callable[..., FakeFront], tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> FakeFront:
    """A fake front where every node assembled in the test finds the field bus."""
    monkeypatch.setattr("runner.node._BUS_SOCKET", str(tmp_path / "bus.sock"))
    return fake_front()


@pytest.fixture
def runner_log() -> Iterator[Callable[[str, str], None]]:
    """Configure the runner's logging for one test, restoring the root logger afterwards.

    The fixture is `logging_setup.configure`; it replaces the root handlers, so
    they and both levels are put back when the test ends.
    """
    root = logging.getLogger()
    runner = logging.getLogger("runner")
    handlers, root_level, runner_level = list(root.handlers), root.level, runner.level
    yield logging_setup.configure
    root.handlers = handlers
    root.setLevel(root_level)
    runner.setLevel(runner_level)
