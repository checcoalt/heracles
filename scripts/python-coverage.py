"""Check a coverage.py JSON report against the Python gate's floors.

Used by scripts/python-quality.sh, never imported. It reads the report written by
`pytest --cov --cov-branch --cov-report=json`, drops the excluded files, and prints
one line per floor:

    TOTAL_LINES <pct>
    TOTAL_BRANCHES <pct>
    PACKAGE <dir> <pct>
    DIFF <covered> <total>

PACKAGE is the line coverage of each directory holding measured files. DIFF counts the
executable lines added or changed against the diff base; untracked files count whole.

    python3 scripts/python-coverage.py <report.json> <project-dir> <repo-root> <exclude> [<base>]
"""

import json
import os
import re
import subprocess
import sys
from collections import defaultdict


def changed_lines(project: str, base: str) -> dict[str, set[int]]:
    """Return the lines added or changed under project against base, by absolute path."""
    diff = subprocess.run(
        ["git", "-C", project, "diff", "-U0", "--no-color", base, "--", "*.py"],
        check=True,
        capture_output=True,
        text=True,
    ).stdout
    top = subprocess.run(
        ["git", "-C", project, "rev-parse", "--show-toplevel"],
        check=True,
        capture_output=True,
        text=True,
    ).stdout.strip()
    lines: dict[str, set[int]] = defaultdict(set)
    current = ""
    for line in diff.splitlines():
        if line.startswith("+++ "):
            current = os.path.join(top, line[6:]) if line[4:6] == "b/" else ""
        elif line.startswith("@@ ") and current:
            match = re.match(r"@@ -\S+ \+(\d+)(?:,(\d+))? @@", line)
            if match:
                start, count = int(match.group(1)), int(match.group(2) or "1")
                lines[current].update(range(start, start + count))
    untracked = subprocess.run(
        ["git", "-C", project, "ls-files", "--others", "--exclude-standard", "--full-name", "--", "*.py"],
        check=True,
        capture_output=True,
        text=True,
    ).stdout.split()
    for rel in untracked:
        lines[os.path.join(top, rel)].add(-1)
    return lines


def main() -> int:
    """Print the coverage lines for the report given on the command line."""
    report_path, project, root, exclude = sys.argv[1:5]
    base = sys.argv[5] if len(sys.argv) > 5 else ""
    skipped = {os.path.normpath(os.path.join(root, p.strip())) for p in exclude.split(",") if p.strip()}
    with open(report_path, encoding="utf-8") as f:
        report = json.load(f)
    changed = changed_lines(project, base) if base else {}

    stmts = covered = branches = covered_branches = diff_total = diff_covered = 0
    per_dir: dict[str, list[int]] = defaultdict(lambda: [0, 0])
    for name, data in report["files"].items():
        path = os.path.normpath(os.path.join(project, name))
        if path in skipped or os.path.basename(path).startswith("test_"):
            continue
        summary = data["summary"]
        stmts += summary["num_statements"]
        covered += summary["covered_lines"]
        branches += summary.get("num_branches", 0)
        covered_branches += summary.get("covered_branches", 0)
        rel_dir = os.path.relpath(os.path.dirname(path), root)
        per_dir[rel_dir][0] += summary["num_statements"]
        per_dir[rel_dir][1] += summary["covered_lines"]
        if path in changed:
            executed = set(data["executed_lines"])
            executable = executed | set(data["missing_lines"])
            wanted = executable if -1 in changed[path] else executable & changed[path]
            diff_total += len(wanted)
            diff_covered += len(wanted & executed)

    print(f"TOTAL_LINES {100 * covered / stmts if stmts else 100:.1f}")
    print(f"TOTAL_BRANCHES {100 * covered_branches / branches if branches else 100:.1f}")
    for rel_dir, (n, c) in sorted(per_dir.items()):
        if n:
            print(f"PACKAGE {rel_dir} {100 * c / n:.1f}")
    print(f"DIFF {diff_covered} {diff_total}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
