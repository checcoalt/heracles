"""The runner's structured logging, in the backend's plain slog encodings.

The spec's ``logging`` block (level, format) selects the encoding of every line
the runner writes to stdout: ``text`` renders slog's ``TextHandler`` line
(``time=... level=INFO msg=... key=value ...``), ``json`` its ``JSONHandler``
object. A line never carries ANSI color: it lands in the container's log, which
the backend records and streams as data.
"""

from __future__ import annotations

import json
import logging
import math
import sys
from collections.abc import Iterator, Mapping
from datetime import UTC, datetime

#: The level below DEBUG that the spec's ``trace`` selects.
TRACE = 5

#: The extra key whose mapping is rendered as attributes after the others, for
#: names a LogRecord would refuse or that could shadow the line's own keys.
ATTRS = "attrs"

#: The floor of every logger outside ``runner``: third-party libraries log
#: through the root logger, and their verbose levels sit on the request path.
_LIBRARY_LEVEL = logging.WARNING

#: The spec's level names, as config.toml spells them, to stdlib levels.
_LEVELS: dict[str, int] = {
    "trace": TRACE,
    "debug": logging.DEBUG,
    "info": logging.INFO,
    "warn": logging.WARNING,
    "error": logging.ERROR,
}

#: The level names slog prints, by stdlib level.
_LEVEL_NAMES: dict[int, str] = {
    TRACE: "TRACE",
    logging.DEBUG: "DEBUG",
    logging.INFO: "INFO",
    logging.WARNING: "WARN",
    logging.ERROR: "ERROR",
}

#: The attributes every LogRecord carries; anything else is a caller's extra.
_RESERVED_RECORD_ATTRS = frozenset(logging.LogRecord("", 0, "", 0, "", (), None).__dict__) | {
    "message",
    "asctime",
    ATTRS,
}

#: Go's escapes for the characters strconv.Quote writes as a backslash sequence.
_GO_ESCAPES = {
    "\a": "\\a",
    "\b": "\\b",
    "\f": "\\f",
    "\n": "\\n",
    "\r": "\\r",
    "\t": "\\t",
    "\v": "\\v",
    '"': '\\"',
    "\\": "\\\\",
}


def _level_name(record: logging.LogRecord) -> str:
    """Return the record's level as slog names it."""
    return _LEVEL_NAMES.get(record.levelno, record.levelname)


def _printable(char: str) -> bool:
    """Report whether char is printable as Go's unicode.IsPrint sees it."""
    return char.isprintable() and not "\ud800" <= char <= "\udfff"


def _needs_quoting(text: str) -> bool:
    """Report whether slog's text handler quotes text: empty, a space, '=', '"' or unprintable."""
    if not text:
        return True
    return any(c in ' ="' or c == "\ufffd" or not _printable(c) for c in text)


def _go_quote(text: str) -> str:
    """Quote text as Go's strconv.Quote does."""
    out = ['"']
    for char in text:
        if char in _GO_ESCAPES:
            out.append(_GO_ESCAPES[char])
        elif _printable(char):
            out.append(char)
        elif ord(char) < 0x80:
            out.append(f"\\x{ord(char):02x}")
        elif ord(char) < 0x10000:
            out.append(f"\\u{ord(char):04x}")
        else:
            out.append(f"\\U{ord(char):08x}")
    out.append('"')
    return "".join(out)


def _text_value(value: object) -> str:
    """Render value as slog's text handler does: quoted only when it must be."""
    text = str(value)
    return _go_quote(text) if _needs_quoting(text) else text


def _exception(record: logging.LogRecord) -> str | None:
    """Return the exception a ``logger.exception`` call carries as one line, or None."""
    if not record.exc_info or record.exc_info[1] is None:
        return None
    error = record.exc_info[1]
    return f"{type(error).__name__}: {error}"


def _fields(record: logging.LogRecord, *, source: object | None) -> Iterator[tuple[str, object]]:
    """Yield the record's fields in slog's order, duplicates included.

    The order is time, level, source (when given), msg, the caller's extras,
    the ``attrs`` mapping, and the exception.
    """
    yield "time", datetime.fromtimestamp(record.created, tz=UTC)
    yield "level", _level_name(record)
    if source is not None:
        yield "source", source
    yield "msg", record.getMessage()
    for key, value in record.__dict__.items():
        if key not in _RESERVED_RECORD_ATTRS:
            yield key, value
    attrs = record.__dict__.get(ATTRS)
    if isinstance(attrs, Mapping):
        yield from attrs.items()
    exception = _exception(record)
    if exception is not None:
        yield "exception", exception


def _text_time(instant: datetime) -> str:
    """Render instant as slog's text handler does: RFC 3339 with milliseconds."""
    return instant.isoformat(timespec="milliseconds").replace("+00:00", "Z")


def _json_time(instant: datetime) -> str:
    """Render instant as slog's JSON handler does: RFC 3339, trailing zeros dropped."""
    seconds, _, fraction = instant.isoformat(timespec="microseconds").partition(".")
    fraction = fraction.removesuffix("+00:00").rstrip("0")
    return f"{seconds}.{fraction}Z" if fraction else f"{seconds}Z"


def _json_value(value: object) -> object:
    """Return value as the JSON encoder takes it: a non-finite float as its text."""
    if isinstance(value, datetime):
        return _json_time(value)
    if isinstance(value, float) and not math.isfinite(value):
        return str(value)
    return value


class _TextFormatter(logging.Formatter):
    """Renders one record as slog's text line: ``time=... level=... msg="..." key=val ...``."""

    def __init__(self, *, add_source: bool) -> None:
        """Build the formatter; add_source writes ``source=file:line`` as slog does at debug."""
        super().__init__()
        self._add_source = add_source

    def format(self, record: logging.LogRecord) -> str:
        """Return the record as one text line."""
        source = f"{record.pathname}:{record.lineno}" if self._add_source else None
        parts = []
        for key, value in _fields(record, source=source):
            text = _text_time(value) if isinstance(value, datetime) else _text_value(value)
            parts.append(f"{_text_value(key)}={text}")
        return " ".join(parts)


class _JSONFormatter(logging.Formatter):
    """Renders one record as slog's JSON object, duplicate keys kept in order."""

    def __init__(self, *, add_source: bool) -> None:
        """Build the formatter; add_source writes slog's ``source`` object at debug."""
        super().__init__()
        self._add_source = add_source

    def format(self, record: logging.LogRecord) -> str:
        """Return the record as one JSON object."""
        source = (
            {"function": record.funcName, "file": record.pathname, "line": record.lineno}
            if self._add_source
            else None
        )
        members = [
            f"{json.dumps(key)}:{json.dumps(_json_value(value), default=str)}"
            for key, value in _fields(record, source=source)
        ]
        return "{" + ",".join(members) + "}"


def configure(level: str, fmt: str) -> None:
    """Configure the runner's loggers at level, encoded as fmt ("text" or "json").

    The ``runner`` logger takes level, every other logger at least WARNING; one
    stdout handler on the root serves both. Call-site source is written at
    debug and trace, as the backend does. Calling it again replaces the handler.
    """
    runner_level = _LEVELS.get(level, logging.INFO)
    add_source = runner_level <= logging.DEBUG
    formatter: logging.Formatter = (
        _JSONFormatter(add_source=add_source)
        if fmt == "json"
        else _TextFormatter(add_source=add_source)
    )
    handler = logging.StreamHandler(sys.stdout)
    handler.setFormatter(formatter)
    root = logging.getLogger()
    root.setLevel(max(runner_level, _LIBRARY_LEVEL))
    root.handlers = [handler]
    logging.getLogger("runner").setLevel(runner_level)
