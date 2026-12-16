"""Load an authored controller or plant script with the function-block library in scope.

The script is full Python, run without restriction inside the node's container,
which is the isolation boundary.
"""

from __future__ import annotations

from runner.runtimes.blocks import (
    FallingEdge,
    Pid,
    Pt1,
    Ramp,
    RisingEdge,
    TimerOff,
    TimerOn,
)

#: The block library every script sees, by the name it is written with.
BLOCK_LIBRARY: dict[str, object] = {
    "Pid": Pid,
    "Pt1": Pt1,
    "Ramp": Ramp,
    "TimerOn": TimerOn,
    "TimerOff": TimerOff,
    "RisingEdge": RisingEdge,
    "FallingEdge": FallingEdge,
}


def load_script(source: str, what: str, filename: str, error: type[Exception]) -> dict[str, object]:
    """Compile and run source once; return the namespace its top level leaves.

    ``what`` names the script in error messages ("PLC script").

    Raises:
        error: if the source does not compile or its top level raises.
    """
    namespace = dict(BLOCK_LIBRARY)
    try:
        code = compile(source, filename, "exec")
    except SyntaxError as cause:
        raise error(f"{what} does not compile: {cause}") from cause
    try:
        exec(code, namespace)  # nosemgrep  # noqa: S102 -- the node's own authored script, by design
    except Exception as cause:
        raise error(failure(f"{what} failed to load", filename, cause)) from cause
    return namespace


def failure(what: str, filename: str, cause: BaseException) -> str:
    """Return ``"<what> at line N: <cause>"``, N being the script line cause was raised from.

    The line is the deepest traceback frame in the script compiled as
    filename; without one the message carries no line.
    """
    line = None
    frame = cause.__traceback__
    while frame is not None:
        if frame.tb_frame.f_code.co_filename == filename:
            line = frame.tb_lineno
        frame = frame.tb_next
    where = "" if line is None else f" at line {line}"
    return f"{what}{where}: {cause!r}"


def declared_names(
    namespace: dict[str, object], name: str, what: str, error: type[Exception]
) -> tuple[str, ...] | None:
    """Return the script's signal constant ``name`` (``SENSORS``), or None if it defines none.

    The backend reads the same constant from the source to wire the node, so
    it must stay a tuple or list of strings once the script has run.

    Raises:
        error: if the constant is not a tuple or list of strings.
    """
    value = namespace.get(name)
    if value is None:
        return None
    if not isinstance(value, tuple | list) or not all(isinstance(v, str) for v in value):
        raise error(f"{what}'s {name} must be a tuple or list of strings, got {value!r}")
    return tuple(value)


def check_declared(
    declared: tuple[str, ...] | None,
    wired: tuple[str, ...],
    name: str,
    what: str,
    error: type[Exception],
) -> None:
    """Fail unless the script's constant names exactly the signals the spec wires.

    The backend wires what it read from the source; a script that rebinds the
    constant at run time would otherwise drift from its own wiring. A script
    without the constant (a legacy one) is not checked.

    Raises:
        error: if the two differ, naming both.
    """
    if declared is not None and set(declared) != set(wired):
        wiring = list(wired)
        raise error(f"{what}'s {name} is {list(declared)}, but the node is wired with {wiring}")
