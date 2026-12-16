"""Check a vitest coverage report against the TypeScript gate's floors.

Used by scripts/typescript-quality.sh, never imported. It reads the istanbul JSON
report written by `vitest run --coverage --coverage.reporter=json` and prints one
line per figure:

    TOTAL_LINES <pct>
    TOTAL_BRANCHES <pct>
    FOLDER <name> <lines pct> <branches pct>
    DIFF <covered> <total>

A line is executable when a statement starts on it, and covered when one of those
statements ran, as istanbul counts lines. FOLDER is each top-level folder of src/
("." for the files directly in it). DIFF counts the executable lines added or
changed against the diff base; untracked files count whole.

    python3 scripts/typescript-coverage.py <coverage-final.json> <frontend-dir> [<base>]
"""

import json
import os
import re
import subprocess
import sys
from collections import defaultdict


def git(cwd: str, *args: str) -> str:
    """Return the output of a git command run in cwd."""
    return subprocess.run(["git", "-C", cwd, *args], check=True, capture_output=True, text=True).stdout


def changed_lines(frontend: str, base: str) -> dict[str, set[int]]:
    """Return the lines added or changed under frontend/src against base, by absolute path."""
    top = git(frontend, "rev-parse", "--show-toplevel").strip()
    lines: dict[str, set[int]] = defaultdict(set)
    current = ""
    for line in git(frontend, "diff", "-U0", "--no-color", base, "--", "src/*.ts", "src/*.tsx").splitlines():
        if line.startswith("+++ "):
            current = os.path.join(top, line[6:]) if line[4:6] == "b/" else ""
        elif line.startswith("@@ ") and current:
            match = re.match(r"@@ -\S+ \+(\d+)(?:,(\d+))? @@", line)
            if match:
                start, count = int(match.group(1)), int(match.group(2) or "1")
                lines[current].update(range(start, start + count))
    untracked = git(frontend, "ls-files", "--others", "--exclude-standard", "--full-name", "--", "src/*.ts", "src/*.tsx")
    for rel in untracked.split():
        lines[os.path.join(top, rel)].add(-1)
    return lines


def line_hits(data: dict) -> dict[int, int]:
    """Return the highest hit count of the statements starting on each line."""
    hits: dict[int, int] = {}
    for sid, loc in data["statementMap"].items():
        line = loc["start"]["line"]
        hits[line] = max(hits.get(line, 0), data["s"][sid])
    return hits


def pct(covered: int, total: int) -> str:
    """Format covered/total as a percentage with one decimal; nothing to cover is 100."""
    return f"{100 * covered / total if total else 100:.1f}"


def main() -> int:
    """Print the coverage lines for the report given on the command line."""
    report_path, frontend = sys.argv[1:3]
    base = sys.argv[3] if len(sys.argv) > 3 else ""
    src = os.path.realpath(os.path.join(frontend, "src"))
    with open(report_path, encoding="utf-8") as f:
        report = json.load(f)
    changed = {os.path.realpath(p): v for p, v in changed_lines(frontend, base).items()} if base else {}

    totals = [0, 0, 0, 0]
    per_folder: dict[str, list[int]] = defaultdict(lambda: [0, 0, 0, 0])
    diff_total = diff_covered = 0
    for name, data in report.items():
        path = os.path.realpath(name)
        rel = os.path.relpath(path, src)
        folder = rel.split(os.sep)[0] if os.sep in rel else "."
        hits = line_hits(data)
        branch_counts = [n for counts in data["b"].values() for n in counts]
        figures = (len(hits), sum(1 for n in hits.values() if n), len(branch_counts), sum(1 for n in branch_counts if n))
        for i, n in enumerate(figures):
            totals[i] += n
            per_folder[folder][i] += n
        if path in changed:
            wanted = set(hits) if -1 in changed[path] else set(hits) & changed[path]
            diff_total += len(wanted)
            diff_covered += sum(1 for line in wanted if hits[line])

    print(f"TOTAL_LINES {pct(totals[1], totals[0])}")
    print(f"TOTAL_BRANCHES {pct(totals[3], totals[2])}")
    for folder, (lines, covered, branches, taken) in sorted(per_folder.items()):
        print(f"FOLDER {folder} {pct(covered, lines)} {pct(taken, branches)}")
    print(f"DIFF {diff_covered} {diff_total}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
