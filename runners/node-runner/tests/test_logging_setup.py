"""Tests for the runner's logging: slog's text and JSON lines, levels and the library floor."""

import json
import logging
import re
from collections.abc import Callable

import pytest

from runner import logging_setup

Configure = Callable[[str, str], None]

#: slog's text time: RFC 3339 in UTC with milliseconds.
_TEXT_TIME = re.compile(r"^time=\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z level=INFO msg=io ")


def _log(msg: str, extra: dict[str, object] | None = None) -> None:
    """Log msg at INFO on a runner logger, with extra fields."""
    logging.getLogger("runner.test").info(msg, extra=extra)


def test_text_line_has_slogs_shape(
    runner_log: Configure, capsys: pytest.CaptureFixture[str]
) -> None:
    """A text line is time, level, msg, then the extras, in slog's order and time format."""
    runner_log("info", "text")
    _log("io", {"node": "plc1", "level_pct": 0.5, "on": True})
    out = capsys.readouterr().out
    assert _TEXT_TIME.match(out)
    assert out.endswith(" msg=io node=plc1 level_pct=0.5 on=True\n")


def test_json_line_has_slogs_shape(
    runner_log: Configure, capsys: pytest.CaptureFixture[str]
) -> None:
    """A JSON line is one object: time in UTC to the microsecond, level, msg, the extras."""
    runner_log("info", "json")
    _log("io", {"node": "plc1", "level_pct": 0.5})
    payload = json.loads(capsys.readouterr().out)
    assert list(payload) == ["time", "level", "msg", "node", "level_pct"]
    assert re.fullmatch(r"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d{1,6})?Z", payload["time"])
    assert (payload["level"], payload["msg"], payload["node"]) == ("INFO", "io", "plc1")


@pytest.mark.parametrize("fmt", ["text", "json"])
def test_attrs_never_shadow_the_lines_own_keys(
    fmt: str, runner_log: Configure, capsys: pytest.CaptureFixture[str]
) -> None:
    """Attributes named like the line's keys follow them instead of replacing them."""
    runner_log("info", fmt)
    _log("io", {logging_setup.ATTRS: {"level": 1.25, "msg": 2.0, "name": 3.0}})
    out = capsys.readouterr().out
    if fmt == "text":
        assert " level=INFO msg=io level=1.25 msg=2.0 name=3.0" in out
    else:
        pairs = json.loads(out, object_pairs_hook=lambda items: items)
        assert [key for key, _ in pairs] == ["time", "level", "msg", "level", "msg", "name"]
        assert pairs[1][1] == "INFO"


@pytest.mark.parametrize(
    ("value", "rendered"),
    [
        ("x", "x"),
        ("a b", '"a b"'),
        ('k="v"\nnext', '"k=\\"v\\"\\nnext"'),
        ("", '""'),
        ("back\\slash", "back\\slash"),
        ("\x1b[31mred", '"\\x1b[31mred"'),
        ("\u200b", '"\\u200b"'),
        ("\U000e0001", '"\\U000e0001"'),
    ],
    ids=["plain", "space", "quote-and-newline", "empty", "backslash", "escape", "bmp", "astral"],
)
def test_text_values_are_quoted_as_go_does(
    value: str, rendered: str, runner_log: Configure, capsys: pytest.CaptureFixture[str]
) -> None:
    """A value is quoted only when slog would, and escaped as strconv.Quote does."""
    runner_log("info", "text")
    _log("io", {"v": value})
    out = capsys.readouterr().out
    assert out.count("\n") == 1
    assert out.endswith(f" v={rendered}\n")


@pytest.mark.parametrize(
    ("level", "visible"),
    [
        ("trace", ["TRACE", "DEBUG", "INFO", "WARN", "ERROR"]),
        ("debug", ["DEBUG", "INFO", "WARN", "ERROR"]),
        ("info", ["INFO", "WARN", "ERROR"]),
        ("warn", ["WARN", "ERROR"]),
        ("error", ["ERROR"]),
        ("verbose", ["INFO", "WARN", "ERROR"]),
    ],
)
def test_level_filters_and_names_as_slog(
    level: str, visible: list[str], runner_log: Configure, capsys: pytest.CaptureFixture[str]
) -> None:
    """Each level lets itself and above through, named as slog does; an unknown one is info."""
    runner_log(level, "json")
    logger = logging.getLogger("runner.test")
    for levelno in (logging_setup.TRACE, logging.DEBUG, logging.INFO, logging.WARNING, 40):
        logger.log(levelno, "m")
    lines = capsys.readouterr().out.splitlines()
    assert [json.loads(line)["level"] for line in lines] == visible


@pytest.mark.parametrize(("level", "sourced"), [("trace", True), ("debug", True), ("info", False)])
def test_source_is_written_at_debug_and_trace(
    level: str, sourced: bool, runner_log: Configure, capsys: pytest.CaptureFixture[str]
) -> None:
    """At debug and trace a line names its call site between level and msg, as slog does."""
    runner_log(level, "text")
    logging.getLogger("runner.test").warning("w")
    text = capsys.readouterr().out
    source = re.search(r" level=WARN source=\S+test_logging_setup\.py:\d+ msg=w", text)
    assert bool(source) is sourced
    runner_log(level, "json")
    logging.getLogger("runner.test").warning("w")
    payload = json.loads(capsys.readouterr().out)
    assert ("source" in payload) is sourced
    if sourced:
        assert payload["source"]["function"] == "test_source_is_written_at_debug_and_trace"


def test_libraries_stay_at_warning_under_a_lower_level(
    runner_log: Configure, capsys: pytest.CaptureFixture[str]
) -> None:
    """Trace reaches the runner's loggers only; a library logs from WARNING up."""
    runner_log("trace", "text")
    logging.getLogger("runner.test").log(logging_setup.TRACE, "runner trace")
    library = logging.getLogger("enip.srv")
    library.info("library info")
    library.warning("library warning")
    out = capsys.readouterr().out
    assert "runner trace" in out
    assert "library info" not in out
    assert "library warning" in out


def test_a_level_above_warning_applies_to_libraries(
    runner_log: Configure, capsys: pytest.CaptureFixture[str]
) -> None:
    """The library floor never lowers a configured level above it."""
    runner_log("error", "text")
    logging.getLogger("enip.srv").warning("library warning")
    logging.getLogger("runner.test").warning("runner warning")
    assert capsys.readouterr().out == ""


def test_configure_replaces_its_handler(
    runner_log: Configure, capsys: pytest.CaptureFixture[str]
) -> None:
    """Configuring twice writes each line once."""
    runner_log("info", "text")
    runner_log("info", "text")
    _log("once")
    assert capsys.readouterr().out.count("once") == 1


@pytest.mark.parametrize("fmt", ["text", "json"])
def test_an_exception_stays_on_its_line(
    fmt: str, runner_log: Configure, capsys: pytest.CaptureFixture[str]
) -> None:
    """``logger.exception`` adds its type and message as one last field, no traceback."""
    runner_log("info", fmt)
    try:
        raise ValueError("bad register")
    except ValueError:
        logging.getLogger("runner.test").exception("cycle failed", extra={"node": "plc1"})
    out = capsys.readouterr().out
    assert out.count("\n") == 1
    if fmt == "json":
        payload = json.loads(out)
        assert (payload["exception"], payload["node"]) == ("ValueError: bad register", "plc1")
    else:
        assert out.endswith(' node=plc1 exception="ValueError: bad register"\n')


_OPAQUE = object()


@pytest.mark.parametrize(
    ("value", "encoded"),
    [(_OPAQUE, str(_OPAQUE)), (float("nan"), "nan"), (float("inf"), "inf")],
    ids=["unserializable", "nan", "infinity"],
)
def test_json_encodes_any_value(
    value: object, encoded: str, runner_log: Configure, capsys: pytest.CaptureFixture[str]
) -> None:
    """A value JSON cannot hold is written as its text, so the line stays valid JSON."""
    runner_log("info", "json")
    _log("io", {"v": value})
    assert json.loads(capsys.readouterr().out)["v"] == encoded
