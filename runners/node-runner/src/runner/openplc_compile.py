"""Compile an OpenPLC Editor project into the program.zip the OpenPLC runtime accepts.

Runs inside the openplc-runner image, which carries the OpenPLC Editor v4.3 and
its headless CLI: ``python -m runner.openplc_compile <project.zip> <program.zip>
<max-bytes>``, where max-bytes bounds the unpacked project (config.toml's
``deployment.openplc_project_max_bytes``).
The project archive is the Editor's own project folder (``project.json``,
``pous/``, ``devices/``), at the archive root or under one top folder. The
Editor compiles it for the OpenPLC Runtime v4 target -- Structured Text to
C++ through STruC++ -- and the build's sources become the program archive the
backend uploads to the runtime, the same archive the Editor itself uploads.

Exit status: 0 compiled, 1 the project does not compile or is not a project
(the reason on stderr), 2 wrong usage.
"""

from __future__ import annotations

import json
import os
import subprocess
import sys
import tempfile
import zipfile
from pathlib import Path, PurePosixPath

#: Where the openplc-runner image puts the Editor (mirrors its Dockerfile).
EDITOR = "/opt/openplc-editor/open-plc-editor"

#: The Editor target whose build the OpenPLC Runtime v4 accepts.
TARGET = "OpenPLC Runtime v4"

#: The file that marks an Editor project's root folder.
PROJECT_FILE = "project.json"

#: The subfolder of the Editor's build directory holding the program's sources.
BUILD_SOURCES = "src"


class CompileError(Exception):
    """A project that is not an Editor project, or that the Editor cannot compile."""


def extract_project(archive: Path, dest: Path, max_bytes: int) -> Path:
    """Extract the project archive into dest and return the project's root folder.

    Raises:
        CompileError: if the archive is not a zip, names a path outside dest,
            unpacks to more than max_bytes, or holds no project file at its
            root or under one top folder.
    """
    try:
        with zipfile.ZipFile(archive) as zf:
            for name in zf.namelist():
                parts = PurePosixPath(name).parts
                if PurePosixPath(name).is_absolute() or ".." in parts:
                    raise CompileError(f"the project archive names a path outside it: {name}")
            # zipfile stops at each entry's declared size, so the sum bounds the disk used.
            unpacked = sum(info.file_size for info in zf.infolist())
            if unpacked > max_bytes:
                raise CompileError(
                    f"the project unpacks to {unpacked} bytes, more than the {max_bytes} allowed"
                )
            zf.extractall(dest)
    except zipfile.BadZipFile as error:
        raise CompileError(f"the project is not a zip archive: {error}") from error
    candidates = [dest, *(p for p in dest.iterdir() if p.is_dir())]
    for root in candidates:
        if (root / PROJECT_FILE).is_file():
            return root
    raise CompileError(f"not an OpenPLC Editor project: no {PROJECT_FILE} in the archive")


def _compile_errors(stderr: str) -> str:
    """Keep the Editor's own error lines, without the browser engine's noise."""
    lines = [line for line in stderr.splitlines() if line.startswith("error:")]
    return "\n".join(lines) or stderr.strip()


def _result(stdout: str) -> dict[str, object]:
    """Parse the one JSON document the Editor's CLI prints on stdout."""
    for line in reversed(stdout.splitlines()):
        line = line.strip()
        if line.startswith("{"):
            try:
                parsed = json.loads(line)
            except json.JSONDecodeError:
                continue
            if isinstance(parsed, dict):
                return parsed
    return {}


def _zip_tree(root: Path, archive: Path) -> None:
    """Write every file under root into archive, by its path relative to root."""
    with zipfile.ZipFile(archive, "w", zipfile.ZIP_DEFLATED) as zf:
        for path in sorted(root.rglob("*")):
            if path.is_file():
                zf.write(path, path.relative_to(root).as_posix())


def compile_project(
    project_zip: Path, program_zip: Path, max_bytes: int, editor: str = EDITOR
) -> None:
    """Compile the Editor project in project_zip and write the program archive.

    Raises:
        CompileError: if the archive is not an Editor project, unpacks to more
            than max_bytes, or the Editor reports it does not compile, with the
            Editor's error lines.
    """
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        root = extract_project(project_zip, work / "project", max_bytes)
        home = work / "home"
        home.mkdir()
        proc = subprocess.run(  # noqa: S603 -- list argv: the Editor's absolute path and our temp paths
            [
                editor,
                "--no-sandbox",
                "--cli",
                "compile",
                str(root),
                "--target",
                TARGET,
                "--json",
                "--user-data",
                str(work / "user-data"),
            ],
            capture_output=True,
            text=True,
            check=False,
            env={**os.environ, "HOME": str(home)},
        )
        result = _result(proc.stdout)
        if proc.returncode != 0 or result.get("ok") is not True:
            reason = _compile_errors(proc.stderr) or f"the Editor exited with {proc.returncode}"
            raise CompileError(reason)
        build = Path(str(result.get("buildDirectory", ""))) / BUILD_SOURCES
        if not build.is_dir():
            raise CompileError(f"the Editor reported no build sources at {build}")
        _zip_tree(build, program_zip)


def main(argv: list[str]) -> int:
    """Compile argv's project archive into argv's program archive; return the exit status."""
    if len(argv) != 3 or not argv[2].isdigit():
        usage = "usage: python -m runner.openplc_compile <project.zip> <program.zip> <max-bytes>"
        print(usage, file=sys.stderr)
        return 2
    try:
        compile_project(Path(argv[0]), Path(argv[1]), int(argv[2]))
    except CompileError as error:
        print(error, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
