#!/usr/bin/env python3
"""Check that every repository path cited in a comment, a page or a script exists.

A path counts when it starts with a top-level directory of the repository and ends
with a file extension, such as docs/quality.md; one written from its own package or
page, such as protocols/base.py, is found by its end. Generated code, lock files and
tests are left out: they name files of their own.

Usage: python3 scripts/check-cited-paths.py
"""

import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SKIP = re.compile(
    r"(^|/)(gen|generated|testdata|tests|e2e|v1)/|_test\.go$|\.test\.tsx?$|sample|\.stories\.|lock|go\.sum$"
)


#: Paths of another tree: the site the documentation build writes, and FRR's sources.
OTHER_TREES = {"docs/index.html", "tools/etc/frr/vtysh.conf"}


def tracked() -> set[str]:
    """Return the tracked and new files, relative to the root."""
    command = ["git", "ls-files", "--cached", "--others", "--exclude-standard"]
    return set(subprocess.run(command, cwd=ROOT, capture_output=True, text=True, check=True).stdout.splitlines())


def missing(files: set[str]) -> list[str]:
    """Return "file:line: path" for every cited path that is not in files."""
    tops = "|".join(sorted({re.escape(f.split("/")[0]) for f in files if "/" in f and not f.startswith(".")}))
    cited = re.compile(rf"(?<![\w./~$}}-])(?:{tops})/[\w./-]*\w\.[a-z]+\b(?![/*{{(])")
    known = {f[i:] for f in files for i in [0, *(m.end() for m in re.finditer("/", f))]} | OTHER_TREES
    out = []
    for name in sorted(f for f in files if not SKIP.search(f)):
        try:
            text = (ROOT / name).read_text(encoding="utf-8")
        except (UnicodeDecodeError, FileNotFoundError):
            continue
        for number, line in enumerate(text.splitlines(), 1):
            out += [f"{name}:{number}: {p}" for p in cited.findall(line) if p not in known]
    return out


if __name__ == "__main__":
    found = missing(tracked())
    print("\n".join(found))
    sys.exit(1 if found else 0)
