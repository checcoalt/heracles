"""Tests for compiling an OpenPLC Editor project, against a stand-in for the Editor's CLI."""

from __future__ import annotations

import sys
import zipfile
from pathlib import Path

import pytest

from runner.openplc_compile import CompileError, compile_project, extract_project, main

#: A stand-in for the Editor's CLI: FAKE_EDITOR_MODE picks what it does.
_FAKE_EDITOR = f"""#!{sys.executable}
import json, os, sys
from pathlib import Path
args = sys.argv[1:]
assert args[:3] == ["--no-sandbox", "--cli", "compile"], args
assert args[4:6] == ["--target", "OpenPLC Runtime v4"], args
project = Path(args[3])
mode = os.environ.get("FAKE_EDITOR_MODE", "ok")
if mode == "fail":
    print('[1:1] ERROR:bus.cc noise', file=sys.stderr)
    print("error: main.st:1:12: error: Unexpected `;`", file=sys.stderr)
    print(json.dumps({{"ok": False}}))
    sys.exit(4)
build = project / "build" / "OpenPLC Runtime v4"
if mode != "nosources":
    (build / "src" / "conf").mkdir(parents=True)
    (build / "src" / "configuration.cpp").write_text((project / "pous" / "main.st").read_text())
    (build / "src" / "conf" / "ethercat.json").write_text("{{}}")
print("progress line")
print(json.dumps({{"ok": True, "buildDirectory": str(build)}}))
"""


#: A generous unpacked-size bound for projects that are not testing it.
_MAX_BYTES = 1 << 20


@pytest.fixture
def editor(tmp_path: Path) -> str:
    """Write the stand-in Editor and return its path."""
    path = tmp_path / "fake-editor"
    path.write_text(_FAKE_EDITOR)
    path.chmod(0o755)
    return str(path)


def _project_zip(tmp_path: Path, files: dict[str, str], name: str = "project.zip") -> Path:
    """Write a zip holding files, by archive path."""
    path = tmp_path / name
    with zipfile.ZipFile(path, "w") as zf:
        for arc, content in files.items():
            zf.writestr(arc, content)
    return path


def test_compile_project_zips_the_build_sources(tmp_path: Path, editor: str) -> None:
    """A project under one top folder compiles; the program holds the build's src/ tree."""
    project = _project_zip(
        tmp_path, {"tank/project.json": "{}", "tank/pous/main.st": "PROGRAM main END_PROGRAM"}
    )
    program = tmp_path / "program.zip"
    compile_project(project, program, _MAX_BYTES, editor)
    with zipfile.ZipFile(program) as zf:
        assert sorted(zf.namelist()) == ["conf/ethercat.json", "configuration.cpp"]
        assert zf.read("configuration.cpp") == b"PROGRAM main END_PROGRAM"


def test_compile_project_reports_the_editors_errors(
    tmp_path: Path, editor: str, monkeypatch: pytest.MonkeyPatch
) -> None:
    """A failed compile raises the Editor's own error lines, not the browser noise."""
    monkeypatch.setenv("FAKE_EDITOR_MODE", "fail")
    project = _project_zip(tmp_path, {"project.json": "{}", "pous/main.st": "x"})
    with pytest.raises(CompileError) as caught:
        compile_project(project, tmp_path / "program.zip", _MAX_BYTES, editor)
    assert str(caught.value) == "error: main.st:1:12: error: Unexpected `;`"


def test_compile_project_refuses_a_build_without_sources(
    tmp_path: Path, editor: str, monkeypatch: pytest.MonkeyPatch
) -> None:
    """A compile that reports success but writes no sources is an error, not an empty program."""
    monkeypatch.setenv("FAKE_EDITOR_MODE", "nosources")
    project = _project_zip(tmp_path, {"project.json": "{}", "pous/main.st": "x"})
    with pytest.raises(CompileError, match="no build sources"):
        compile_project(project, tmp_path / "program.zip", _MAX_BYTES, editor)


@pytest.mark.parametrize(
    ("files", "message"),
    [
        ({"pous/main.st": "x"}, "no project.json"),
        ({"../evil": "x", "project.json": "{}"}, "outside it"),
        ({"/abs": "x", "project.json": "{}"}, "outside it"),
    ],
)
def test_extract_project_refuses(tmp_path: Path, files: dict[str, str], message: str) -> None:
    """An archive with no project, or naming a path outside itself, is refused."""
    with pytest.raises(CompileError, match=message):
        extract_project(_project_zip(tmp_path, files), tmp_path / "out", _MAX_BYTES)


def test_extract_project_refuses_what_is_not_a_zip(tmp_path: Path) -> None:
    """A file that is not a zip archive is refused with the reason."""
    path = tmp_path / "project.zip"
    path.write_text("not a zip")
    with pytest.raises(CompileError, match="not a zip archive"):
        extract_project(path, tmp_path / "out", _MAX_BYTES)


def test_main_exit_status(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """Exit status of main: 2 on wrong usage, 1 with the reason on a project it cannot compile."""
    assert main([]) == 2
    project = _project_zip(tmp_path, {"pous/main.st": "x"})
    assert main([str(project), str(tmp_path / "program.zip")]) == 2
    assert main([str(project), str(tmp_path / "program.zip"), "lots"]) == 2
    assert main([str(project), str(tmp_path / "program.zip"), str(_MAX_BYTES)]) == 1
    assert "no project.json" in capsys.readouterr().err


def test_extract_project_refuses_an_archive_that_unpacks_past_the_bound(tmp_path: Path) -> None:
    """A highly compressed archive is refused before anything is written."""
    path = tmp_path / "bomb.zip"
    with zipfile.ZipFile(path, "w", zipfile.ZIP_DEFLATED) as zf:
        zf.writestr("project.json", "{}")
        zf.writestr("pous/pad.st", b"\0" * (2 << 20))
    assert path.stat().st_size < _MAX_BYTES
    out = tmp_path / "out"
    with pytest.raises(CompileError, match="more than the 1048576 allowed"):
        extract_project(path, out, _MAX_BYTES)
    assert not out.exists()
