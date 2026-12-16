"""Tests for the GIL watch: probing, naming the module that enabled it, the image check."""

import importlib
import sys
import warnings
from collections.abc import Callable, Iterator

import pytest

from runner import gil

_ENABLED = (
    "The global interpreter lock (GIL) has been enabled to load module '{}', which has not"
    " declared that it can run safely without the GIL."
)


@pytest.fixture(autouse=True)
def _fresh_watch(monkeypatch: pytest.MonkeyPatch) -> Iterator[None]:
    """Give each test its own watch state and restore the warning handler."""
    monkeypatch.setattr(gil, "_watch", gil._Watch())
    monkeypatch.setattr(warnings, "showwarning", warnings.showwarning)
    yield


def _interpreter(monkeypatch: pytest.MonkeyPatch, *, free: bool, gil_on: bool) -> None:
    """Make the interpreter look free-threaded or not, with the GIL on or off."""
    monkeypatch.setattr(gil, "free_threaded", lambda: free)
    monkeypatch.setattr(sys, "_is_gil_enabled", lambda: gil_on, raising=False)


def _enable(module: str) -> None:
    """Issue the warning CPython issues when module turns the GIL on."""
    warnings.warn(_ENABLED.format(module), RuntimeWarning, stacklevel=1)


@pytest.mark.parametrize(
    ("probe", "want"),
    [(None, True), (lambda: True, True), (lambda: False, False)],
    ids=["no-probe", "gil", "free-threaded"],
)
def test_gil_enabled_reads_the_interpreter(
    monkeypatch: pytest.MonkeyPatch, probe: Callable[[], bool] | None, want: bool
) -> None:
    """The GIL state is the interpreter's own; an interpreter without the probe has the GIL."""
    if probe is None:
        monkeypatch.delattr(sys, "_is_gil_enabled", raising=False)
    else:
        monkeypatch.setattr(sys, "_is_gil_enabled", probe, raising=False)
    assert gil.gil_enabled() is want


def test_watch_names_each_module_and_passes_other_warnings_on() -> None:
    """A GIL warning is recorded, not shown; any other warning reaches the previous handler."""
    with warnings.catch_warnings(record=True) as shown:
        warnings.simplefilter("always")
        gil.watch()
        gil.watch()
        _enable("lxml.etree")
        _enable("wrapt._wrappers")
        warnings.warn("unrelated", RuntimeWarning, stacklevel=1)
    assert gil.enablers() == ("lxml.etree", "wrapt._wrappers")
    assert [str(w.message) for w in shown] == ["unrelated"]


@pytest.mark.parametrize(
    ("free", "gil_on", "logged"),
    [(True, True, True), (True, False, False), (False, True, False)],
    ids=["free-threaded-gil-on", "free-threaded-gil-off", "gil-build"],
)
def test_report_warns_only_when_a_free_threaded_build_has_the_gil(
    monkeypatch: pytest.MonkeyPatch,
    runner_log: Callable[[str, str], None],
    capsys: pytest.CaptureFixture[str],
    free: bool,
    gil_on: bool,
    logged: bool,
) -> None:
    """The startup report names the modules, and only on a build meant to run without the GIL."""
    runner_log("info", "text")
    _interpreter(monkeypatch, free=free, gil_on=gil_on)
    with warnings.catch_warnings():
        warnings.simplefilter("always")
        gil.watch()
        _enable("lxml.etree")
        gil.report()
    out = capsys.readouterr().out
    assert ('level=WARN msg="GIL enabled" extension=lxml.etree' in out) is logged


def test_after_the_report_a_module_is_logged_when_it_loads(
    runner_log: Callable[[str, str], None], capsys: pytest.CaptureFixture[str]
) -> None:
    """A module that turns the GIL on mid-run is a WARN line of its own."""
    runner_log("info", "text")
    with warnings.catch_warnings():
        warnings.simplefilter("always")
        gil.watch()
        gil.report()
        capsys.readouterr()
        _enable("late_ext")
    assert 'level=WARN msg="GIL enabled" extension=late_ext' in capsys.readouterr().out


def test_check_refuses_an_interpreter_that_is_not_free_threaded(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """The image check fails on a build that always has the GIL."""
    _interpreter(monkeypatch, free=False, gil_on=True)
    assert gil.check(()) == "not a free-threaded interpreter"


def test_check_names_the_module_that_turned_the_gil_on(monkeypatch: pytest.MonkeyPatch) -> None:
    """Importing a module that enables the GIL fails the check, naming it."""
    state = {"on": False}

    def import_module(name: str) -> None:
        _enable(name)
        state["on"] = True

    monkeypatch.setattr(gil, "free_threaded", lambda: True)
    monkeypatch.setattr(sys, "_is_gil_enabled", lambda: state["on"], raising=False)
    monkeypatch.setattr(importlib, "import_module", import_module)
    with warnings.catch_warnings():
        warnings.simplefilter("always")
        assert gil.check(("legacy_ext",)) == "GIL enabled by legacy_ext"


def test_check_passes_when_the_gil_stays_off(monkeypatch: pytest.MonkeyPatch) -> None:
    """Modules that all declare free-threading support pass."""
    _interpreter(monkeypatch, free=True, gil_on=False)
    assert gil.check(("json",)) is None


@pytest.mark.parametrize(
    ("argv", "failure", "code"),
    [([], None, 0), ([], "GIL enabled by x", 1), (["extra"], None, 2)],
    ids=["pass", "fail", "usage"],
)
def test_main_exit_codes(
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
    argv: list[str],
    failure: str | None,
    code: int,
) -> None:
    """The check exits 0 when it passes, 1 naming the failure, 2 on a usage error."""
    monkeypatch.setattr(gil, "check", lambda: failure)
    assert gil.main(argv) == code
    if failure is not None:
        assert failure in capsys.readouterr().err


@pytest.mark.skipif(not gil.free_threaded(), reason="needs a free-threaded interpreter")
def test_the_runner_modules_keep_the_gil_off() -> None:
    """On the image's interpreter, everything a node loads leaves the GIL off."""
    assert gil.check() is None
