"""Tests for the launcher's log line: format, quoting, color and configuration."""

from __future__ import annotations

import io
import logging
import re

import pytest

from qemu_runner import log


def _record(msg: str, level: int = logging.INFO, **extra: object) -> logging.LogRecord:
    """Return a record as a logging call with extra would create it."""
    record = logging.LogRecord("qemu_runner", level, __file__, 1, msg, None, None)
    record.__dict__.update(extra)
    return record


@pytest.mark.parametrize(
    ("text", "rendered"),
    [
        ("plain", "plain"),
        ("two words", '"two words"'),
        ("a=b", '"a=b"'),
        ('say "hi"', '"say \\"hi\\""'),
        ("", '""'),
        ("tab\there", '"tab\\there"'),
        ("\x1b[2J", '"\\x1b[2J"'),
        ("caf\u00e9", '"caf\\xe9"'),
        ("\u2192", '"\\u2192"'),
        ("\U0001f600", '"\\U0001f600"'),
        ("back\\slash", "back\\slash"),
    ],
)
def test_quote_keeps_plain_text_and_escapes_the_rest_to_ascii(text: str, rendered: str) -> None:
    """Plain printable ASCII stays raw; anything else is quoted with ASCII escapes."""
    assert log.quote(text) == rendered


@pytest.mark.parametrize(
    ("level", "name"),
    [
        (logging.DEBUG, "DEBUG"),
        (logging.INFO, "INFO "),
        (logging.WARNING, "WARN "),
        (logging.ERROR, "ERROR"),
        (logging.CRITICAL, "CRITICAL"),
    ],
)
def test_plain_line_has_time_level_component_message_and_fields(level: int, name: str) -> None:
    """A plain line is ``HH:MM:SS.mmm LEVEL [component] message key=value``."""
    record = _record("qemu exited", level, attrs={"status": 0, "vm": "plc 1"})
    line = log.ConsoleFormatter(color=False).format(record)
    rest = f'{name} [qemu-runner] "qemu exited" status=0 vm="plc 1"'
    assert re.fullmatch(r"\d\d:\d\d:\d\d\.\d{3} " + re.escape(rest), line)


def test_record_component_replaces_the_default() -> None:
    """A record's own component fills the bracketed column."""
    line = log.ConsoleFormatter(color=False).format(_record("warning", component="qemu"))
    assert " [qemu] warning" in line


def test_colored_line_uses_the_backend_palette() -> None:
    """Time dim, level in its color, component magenta, message and fields plain."""
    line = log.ConsoleFormatter(color=True).format(_record("ready", logging.WARNING))
    assert line.startswith("\033[2m")
    assert "\033[0m \033[33mWARN \033[0m \033[35m[qemu-runner]\033[0m ready" in line


@pytest.mark.parametrize(
    ("no_color", "tty", "expected"),
    [("", True, True), ("1", True, False), ("", False, False)],
    ids=["terminal", "NO_COLOR set", "not a terminal"],
)
def test_colors_enabled(
    monkeypatch: pytest.MonkeyPatch, no_color: str, tty: bool, expected: bool
) -> None:
    """Color only on a terminal and only while NO_COLOR is empty."""
    monkeypatch.setenv("NO_COLOR", no_color)

    class Stream(io.StringIO):
        def isatty(self) -> bool:
            return tty

    assert log.colors_enabled(Stream()) is expected


def test_configure_writes_info_and_above_once(monkeypatch: pytest.MonkeyPatch) -> None:
    """After configure, INFO lines reach the stream once and DEBUG does not.

    Reconfiguring does not duplicate them.
    """
    monkeypatch.delenv("NO_COLOR", raising=False)
    first, second = io.StringIO(), io.StringIO()
    log.configure(first)
    log.configure(second)
    logger = logging.getLogger("qemu_runner.test")
    logger.debug("hidden")
    logger.info("shown", extra=log.fields(n=1))
    assert first.getvalue() == ""
    lines = second.getvalue().splitlines()
    assert len(lines) == 1
    assert lines[0].endswith("INFO  [qemu-runner] shown n=1")
