"""Print the coverage figures of one test report, for the quality gates to check.

Used by scripts/*-quality.sh, never imported. It reads a Go cover profile, a
coverage.py JSON report or an istanbul JSON report, and prints one line per figure:

    LINES <pct>
    BRANCHES <pct>
    GROUP <name> <lines pct> <branches pct>
    DIFF <covered> <total>

Go counts statements where the others count lines, and measures no branches. A
TypeScript line is executable when a statement starts on it, and covered when one of
those ran. GROUP is each directory of measured files or, for TypeScript, each
top-level folder of src/. DIFF counts what was added or changed against the diff base,
nothing without one; untracked files count whole.

    python3 scripts/coverage.py go|python|typescript <report> <project-dir> <base> [<exclude>]
"""

import json
import os
import re
import subprocess
import sys
from collections import defaultdict
from collections.abc import Iterator
from typing import NamedTuple


class File(NamedTuple):
    """What the tests of one source file covered."""

    #: Path relative to the project directory.
    path: str
    #: First line, last line, weight and whether it ran, of each measured block.
    blocks: list[tuple[int, int, int, bool]]
    branches: int = 0
    branches_taken: int = 0


def read_go(report: str, project: str) -> Iterator[File]:
    """Read a Go cover profile; a block repeated by several test binaries counts once."""
    with open(os.path.join(project, "go.mod"), encoding="utf-8") as f:
        module = next(line.split()[1] for line in f if line.startswith("module "))
    files: dict[str, dict[str, tuple[int, int, int, bool]]] = defaultdict(dict)
    with open(report, encoding="utf-8") as f:
        next(f)
        for line in f:
            path, _, block = line.partition(":")
            span, weight, count = block.split()
            start, end = (int(position.split(".")[0]) for position in span.split(","))
            blocks = files[path.removeprefix(module + "/")]
            ran = int(count) > 0 or (span in blocks and blocks[span][3])
            blocks[span] = (start, end, int(weight), ran)
    for path, blocks in files.items():
        yield File(path, list(blocks.values()))


def read_python(report: str, _project: str) -> Iterator[File]:
    """Read a coverage.py JSON report, test files left out."""
    with open(report, encoding="utf-8") as f:
        files = json.load(f)["files"]
    for path, data in files.items():
        if os.path.basename(path).startswith("test_"):
            continue
        blocks = [(n, n, 1, True) for n in data["executed_lines"]]
        blocks += [(n, n, 1, False) for n in data["missing_lines"]]
        summary = data["summary"]
        yield File(path, blocks, summary["num_branches"], summary["covered_branches"])


def read_typescript(report: str, project: str) -> Iterator[File]:
    """Read an istanbul JSON report."""
    with open(report, encoding="utf-8") as f:
        files = json.load(f)
    for path, data in files.items():
        ran: dict[int, bool] = defaultdict(bool)
        for statement, location in data["statementMap"].items():
            ran[location["start"]["line"]] |= data["s"][statement] > 0
        branches = [count for counts in data["b"].values() for count in counts]
        blocks = [(line, line, 1, hit) for line, hit in ran.items()]
        yield File(os.path.relpath(path, project), blocks, len(branches), sum(1 for n in branches if n))


READERS = {"go": read_go, "python": read_python, "typescript": read_typescript}


def git(project: str, *args: str) -> list[str]:
    """Return the output lines of a git command run in project."""
    command = ["git", "-C", project, *args]
    return subprocess.run(command, check=True, capture_output=True, text=True).stdout.splitlines()


def changed_lines(project: str, base: str) -> dict[str, set[int] | None]:
    """Return the lines added or changed in each file since base, None for an untracked file."""
    changed: dict[str, set[int] | None] = {}
    lines: set[int] = set()
    for line in git(project, "diff", "-U0", "--relative", "--no-color", "--no-ext-diff", base):
        if line.startswith("+++ b/"):
            lines = set()
            changed[line[6:]] = lines
        elif match := re.match(r"@@ -\S+ \+(\d+)(?:,(\d+))? @@", line):
            start = int(match[1])
            lines.update(range(start, start + int(match[2] or "1")))
    changed.update(dict.fromkeys(git(project, "ls-files", "--others", "--exclude-standard")))
    return changed


def percent(covered: int, total: int) -> str:
    """Format covered/total as a percentage with one decimal; nothing to cover is 100."""
    return f"{100 * covered / total if total else 100:.1f}"


def main() -> None:
    """Print the figures of the report given on the command line."""
    language, report, project, base = sys.argv[1:5]
    excluded = sys.argv[5].split(",") if len(sys.argv) > 5 else []
    changed = changed_lines(project, base) if base else {}

    # Lines, covered lines, branches, taken branches
    total = [0, 0, 0, 0]
    groups: dict[str, list[int]] = defaultdict(lambda: [0, 0, 0, 0])
    diff_covered = diff_total = 0
    for file in READERS[language](report, project):
        if file.path in excluded:
            continue
        group = os.path.dirname(file.path) or "."
        if language == "typescript":
            group = (group.split("/") + ["."])[1]
        weight = sum(block[2] for block in file.blocks)
        covered = sum(block[2] for block in file.blocks if block[3])
        for i, n in enumerate((weight, covered, file.branches, file.branches_taken)):
            total[i] += n
            groups[group][i] += n
        if file.path in changed:
            lines = changed[file.path]
            touched = [b for b in file.blocks if lines is None or not lines.isdisjoint(range(b[0], b[1] + 1))]
            diff_total += sum(block[2] for block in touched)
            diff_covered += sum(block[2] for block in touched if block[3])

    print(f"LINES {percent(total[1], total[0])}")
    print(f"BRANCHES {percent(total[3], total[2])}")
    for name, (lines_total, lines_covered, branches, taken) in sorted(groups.items()):
        print(f"GROUP {name} {percent(lines_covered, lines_total)} {percent(taken, branches)}")
    print(f"DIFF {diff_covered} {diff_total}")


if __name__ == "__main__":
    main()
