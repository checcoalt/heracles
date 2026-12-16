"""The launcher's log: one line per record, in the backend's console format.

A line reads ``HH:MM:SS.mmm LEVEL [component] message key=value ...``, with the
level and component colored as ``backend/logging`` colors them (docs/cli-output.md).
"""

from __future__ import annotations

import logging
import os
import time
from typing import TextIO

#: The logger every launcher module writes through.
LOGGER_NAME = "qemu_runner"

#: The component a record names when it sets none of its own.
_COMPONENT = "qemu-runner"

_RESET = "\033[0m"
_DIM = "\033[2m"
_MAGENTA = "\033[35m"

#: Level names as the backend prints them, with their colors.
_LEVELS: dict[int, tuple[str, str]] = {
    logging.DEBUG: ("DEBUG", "\033[36m"),
    logging.INFO: ("INFO", "\033[32m"),
    logging.WARNING: ("WARN", "\033[33m"),
    logging.ERROR: ("ERROR", "\033[31m"),
}

#: ASCII escapes for the characters a quoted value spells out.
_ESCAPES = {"\\": "\\\\", '"': '\\"', "\n": "\\n", "\r": "\\r", "\t": "\\t"}


def fields(**values: object) -> dict[str, object]:
    """Return ``extra`` for a logging call that attaches ``values`` as key=value fields."""
    return {"attrs": values}


def quote(text: str) -> str:
    """Return text unchanged when plain, else double-quoted with every non-printable escaped.

    Text is plain when it is printable ASCII without a space, a quote or an
    ``=``; the quoted form is ASCII too, so guest-controlled text cannot drive
    the terminal.
    """
    if text and all(" " < c <= "~" and c not in '"=' for c in text):
        return text
    return '"' + "".join(_escape(c) for c in text) + '"'


def _escape(char: str) -> str:
    """Return char as it appears inside a quoted value."""
    if char in _ESCAPES:
        return _ESCAPES[char]
    if " " <= char <= "~":
        return char
    code = ord(char)
    if code <= 0xFF:
        return f"\\x{code:02x}"
    if code <= 0xFFFF:
        return f"\\u{code:04x}"
    return f"\\U{code:08x}"


class ConsoleFormatter(logging.Formatter):
    """Format a record as one console line, colored or plain."""

    def __init__(self, color: bool) -> None:
        """Create a formatter that colors its lines when ``color`` is true."""
        super().__init__()
        self._color = color

    def format(self, record: logging.LogRecord) -> str:
        """Return the record as ``time LEVEL [component] message key=value ...``."""
        name, level_color = _LEVELS.get(record.levelno, (record.levelname, ""))
        clock = time.strftime("%H:%M:%S", time.localtime(record.created))
        component = str(getattr(record, "component", _COMPONENT))
        attrs: dict[str, object] = getattr(record, "attrs", {})
        parts = [
            self._paint(_DIM, f"{clock}.{int(record.msecs):03d}"),
            self._paint(level_color, f"{name:<5}"),
            self._paint(_MAGENTA, f"[{quote(component)}]"),
            quote(record.getMessage()),
            *(f"{key}={quote(str(value))}" for key, value in attrs.items()),
        ]
        return " ".join(parts)

    def _paint(self, color: str, text: str) -> str:
        """Wrap text in color and a reset when coloring, else return it as is."""
        if not self._color or not color:
            return text
        return f"{color}{text}{_RESET}"


def colors_enabled(stream: TextIO) -> bool:
    """Report whether to color stream: not when NO_COLOR is set or it is not a terminal."""
    if os.environ.get("NO_COLOR"):
        return False
    return stream.isatty()


def configure(stream: TextIO) -> None:
    """Send the launcher's records at INFO and above to stream, replacing earlier handlers."""
    handler = logging.StreamHandler(stream)
    handler.setFormatter(ConsoleFormatter(colors_enabled(stream)))
    logger = logging.getLogger(LOGGER_NAME)
    logger.handlers = [handler]
    logger.setLevel(logging.INFO)
    logger.propagate = False
