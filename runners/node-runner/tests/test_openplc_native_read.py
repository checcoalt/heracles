"""Tests for runners/openplc-runner/image_read.c and the reader that loads it.

The helper is compiled here with the image's own flags; no running PLC is needed.
"""

from __future__ import annotations

import ctypes
import shutil
import subprocess
from collections.abc import Callable
from pathlib import Path
from types import SimpleNamespace

import pytest

from runner.openplc import BufferAccessTable, NativeImageReader, OpenPLCError, parse_address

_SOURCE = Path(__file__).resolve().parents[2] / "openplc-runner" / "image_read.c"
#: The compiler flags of the openplc-runner Dockerfile, warnings as errors included.
_FLAGS = ["-shared", "-fPIC", "-O2", "-Wall", "-Wextra", "-Werror"]
#: The C type of the runtime's lock and unlock callbacks.
_CALLBACK = ctypes.CFUNCTYPE(None)


@pytest.fixture(scope="module")
def library(tmp_path_factory: pytest.TempPathFactory) -> Path:
    """Compile image_read.c as the image build does."""
    compiler = shutil.which("cc")
    if compiler is None:
        pytest.skip("a C compiler is required to build image_read.c")
    library = tmp_path_factory.mktemp("image_read") / "image_read.so"
    subprocess.run([compiler, *_FLAGS, str(_SOURCE), "-o", str(library)], check=True)
    return library


@pytest.fixture
def reader(library: Path) -> NativeImageReader:
    """The bridge's reader over the compiled helper."""
    return NativeImageReader(str(library))


@pytest.fixture
def image_read(library: Path) -> Callable[..., int]:
    """The raw heracles_image_read entry point, typed as the reader types it."""
    function = ctypes.CDLL(str(library)).heracles_image_read
    function.argtypes = [
        ctypes.c_void_p,
        ctypes.c_void_p,
        ctypes.c_void_p,
        ctypes.c_size_t,
        ctypes.c_size_t,
        ctypes.c_uint,
        ctypes.POINTER(ctypes.c_uint64),
    ]
    function.restype = ctypes.c_int
    return function


class _Lock:
    """Lock and unlock callbacks that record their calls."""

    def __init__(self) -> None:
        self.calls: list[str] = []
        self.lock = _CALLBACK(lambda: self.calls.append("lock"))
        self.unlock = _CALLBACK(lambda: self.calls.append("unlock"))

    def pointers(self) -> tuple[ctypes.c_void_p, ctypes.c_void_p]:
        """The callbacks as the raw pointers heracles_image_read takes."""
        return ctypes.cast(self.lock, ctypes.c_void_p), ctypes.cast(self.unlock, ctypes.c_void_p)


@pytest.mark.parametrize(
    ("ctype", "width", "value"),
    [
        (ctypes.c_uint8, 1, 0xA5),
        (ctypes.c_uint16, 2, 0xBEEF),
        (ctypes.c_uint32, 4, 0x42480000),
        (ctypes.c_uint64, 8, 0x0123456789ABCDEF),
    ],
    ids=["byte", "word", "double word", "long word"],
)
def test_image_read_widens_each_cell_width_under_the_lock(
    image_read: Callable[..., int], ctype: type, width: int, value: int
) -> None:
    """A mapped cell is copied whole, zero-extended, between one lock and one unlock."""
    lock = _Lock()
    cell = ctype(value)
    table = (ctypes.c_void_p * 1)(ctypes.addressof(cell))
    result = ctypes.c_uint64(0xFFFFFFFFFFFFFFFF)
    assert image_read(*lock.pointers(), table, 1, 0, width, ctypes.byref(result)) == 0
    assert result.value == value
    assert lock.calls == ["lock", "unlock"]


def test_image_read_leaves_the_result_of_an_unmapped_cell(image_read: Callable[..., int]) -> None:
    """A NULL cell pointer fails after balancing the lock, without touching the result."""
    lock = _Lock()
    table = (ctypes.c_void_p * 1)(None)
    result = ctypes.c_uint64(7)
    assert image_read(*lock.pointers(), table, 1, 0, 4, ctypes.byref(result)) == -1
    assert result.value == 7
    assert lock.calls == ["lock", "unlock"]


@pytest.mark.parametrize(
    ("missing", "index", "width"),
    [
        (None, 1, 4),
        (None, 0, 3),
        (None, 0, 0),
        ("lock", 0, 4),
        ("unlock", 0, 4),
        ("table", 0, 4),
        ("result", 0, 4),
    ],
    ids=[
        "index past the table",
        "width not a power of two",
        "zero width",
        "no lock",
        "no unlock",
        "no table",
        "no result",
    ],
)
def test_image_read_refuses_an_invalid_argument_without_locking(
    image_read: Callable[..., int], missing: str | None, index: int, width: int
) -> None:
    """An invalid argument fails before the lock is taken, leaving the result alone."""
    lock = _Lock()
    cell = ctypes.c_uint32(1)
    table = (ctypes.c_void_p * 1)(ctypes.addressof(cell))
    result = ctypes.c_uint64(7)
    lock_fn, unlock_fn = lock.pointers()
    call: dict[str, object] = {
        "lock": lock_fn,
        "unlock": unlock_fn,
        "table": table,
        "result": ctypes.byref(result),
    }
    if missing is not None:
        call[missing] = None
    rc = image_read(call["lock"], call["unlock"], call["table"], 1, index, width, call["result"])
    assert rc == -1
    assert result.value == 7
    assert lock.calls == []


def test_native_read_unlocks_even_for_an_unmapped_cell(reader: NativeImageReader) -> None:
    """Valid copies and absent pointers both balance the runtime's image lock."""
    lock = _Lock()
    cell = ctypes.c_uint32(0x42480000)  # IEEE 754 50 Hz
    table = (ctypes.POINTER(ctypes.c_uint32) * 2)(
        ctypes.pointer(cell), ctypes.POINTER(ctypes.c_uint32)()
    )
    args = SimpleNamespace(
        buffer_size=2, image_lock=lock.lock, image_unlock=lock.unlock, dint_input=table
    )
    adapter = BufferAccessTable(SimpleNamespace(runtime_args=args), native_reader=reader)
    assert adapter.read(parse_address("%ID0")) == cell.value
    assert lock.calls == ["lock", "unlock"]
    with pytest.raises(OpenPLCError, match="unavailable"):
        reader.read(args, parse_address("%ID1"))
    assert lock.calls == ["lock", "unlock", "lock", "unlock"]
    with pytest.raises(OpenPLCError, match="outside"):
        reader.read(args, parse_address("%ID2"))
    assert len(lock.calls) == 4


def test_native_bit_read_uses_the_correct_row_and_bit(reader: NativeImageReader) -> None:
    """Boolean located arrays use eight pointers per row, unlike numeric tables."""
    lock = _Lock()
    cell = ctypes.c_uint8(1)
    rows = ((ctypes.POINTER(ctypes.c_uint8) * 8) * 2)()
    rows[1][3] = ctypes.pointer(cell)
    args = SimpleNamespace(
        buffer_size=2, image_lock=lock.lock, image_unlock=lock.unlock, bool_input=rows
    )
    assert reader.read(args, parse_address("%IX1.3")) == 1
    with pytest.raises(OpenPLCError, match="unavailable"):
        reader.read(args, parse_address("%IX1.2"))
