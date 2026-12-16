"""Tests that the package metadata admits only runtimes the generated bindings accept."""

from __future__ import annotations

import re
import tomllib
from pathlib import Path

import pytest

#: The SDK project's root.
PROJECT = Path(__file__).parent.parent
#: The generated bindings, from scripts/gen-python-sdk.sh.
BINDINGS = PROJECT / "src" / "heracles" / "v1"


def version(text: str) -> tuple[int, ...]:
    """Return a dotted release number as a comparable tuple."""
    return tuple(int(part) for part in text.split("."))


def floor(dependency: str) -> tuple[int, ...]:
    """Return the lower bound pyproject.toml declares for one runtime dependency."""
    project = tomllib.loads((PROJECT / "pyproject.toml").read_text())["project"]
    for requirement in project["dependencies"]:
        match = re.fullmatch(rf"{dependency}>=([\d.]+),<\d+", requirement)
        if match:
            return version(match.group(1))
    raise AssertionError(f"{dependency} has no >=X,<Y requirement")


def generated(pattern: str, glob: str) -> set[tuple[int, ...]]:
    """Return every version the bindings matching ``glob`` declare with ``pattern``."""
    found: set[tuple[int, ...]] = set()
    for path in BINDINGS.glob(glob):
        match = re.search(pattern, path.read_text(), re.MULTILINE)
        if match:
            found.add(version(match.group(1)))
    return found


@pytest.mark.parametrize(
    ("dependency", "pattern", "glob"),
    [
        ("protobuf", r"^# Protobuf Python Version: ([\d.]+)$", "*_pb2.py"),
        ("grpcio", r"^GRPC_GENERATED_VERSION = '([\d.]+)'$", "*_pb2_grpc.py"),
    ],
    ids=["protobuf", "grpcio"],
)
def test_dependency_floor_covers_the_generated_code(
    dependency: str, pattern: str, glob: str
) -> None:
    """An install at the declared floor imports the bindings, which refuse an older runtime."""
    versions = generated(pattern, glob)
    assert versions, f"no generated module declares a {dependency} version"
    assert floor(dependency) >= max(versions)


def test_package_is_typed() -> None:
    """The wheel carries the PEP 561 marker, so callers' type checkers read the SDK's hints."""
    assert (PROJECT / "src" / "heracles" / "py.typed").is_file()
