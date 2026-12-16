"""Check that every design token the frontend reads is defined.

Used by scripts/typescript-quality.sh, never imported. stylelint's
declaration-strict-value only checks that a color goes through a var(); it never
checks that the token resolves, and the browser drops an undefined one silently.

A literal reference var(--name) passes when --name is declared in a stylesheet
under src/ or injected from TS/TSX (style={{ '--name': ... }}, setProperty).
A reference built at run time, var(--stem-${x}-suffix), passes when at least
one declared token has that stem and suffix, so a renamed family still fails.
A reference with no literal stem, var(--${x}), cannot be checked and is skipped.

    python3 scripts/check-design-tokens.py <frontend-dir>
"""

import pathlib
import re
import sys

DEFINED = re.compile(r"^\s*(--[a-z0-9-]+)\s*:", re.M)
LITERAL = re.compile(r"var\(\s*(--[a-z0-9-]+)(?![a-z0-9-]*\$\{)")
TEMPLATE = re.compile(r"var\(\s*(--[a-z0-9-]*)\$\{[^}]*\}([a-z0-9-]*)")
INJECTED = (
    re.compile(r"['\"](--[a-z0-9-]+)['\"]\s*:"),
    re.compile(r"setProperty\(\s*['\"](--[a-z0-9-]+)"),
    re.compile(r"\{\s*(--[a-z0-9-]+)\s*:"),
)
BLOCK_COMMENT = re.compile(r"/\*.*?\*/", re.S)
LINE_COMMENT = re.compile(r"^\s*//.*$", re.M)


def code_only(path: pathlib.Path) -> str:
    """Return the file's text without comments, so prose naming a token is no reference."""
    return LINE_COMMENT.sub("", BLOCK_COMMENT.sub("", path.read_text(encoding="utf-8")))


def family_resolves(stem: str, suffix: str, defined: set[str]) -> bool:
    """Report whether a declared token fills the template stem${...}suffix."""
    pattern = re.compile(re.escape(stem) + r"[a-z0-9-]+" + re.escape(suffix) + "$")
    return any(pattern.match(token) for token in defined)


def main() -> int:
    """Print the undefined references under the frontend given on the command line."""
    root = pathlib.Path(sys.argv[1] if len(sys.argv) > 1 else ".")
    src = root / "src"
    css = sorted(src.rglob("*.css"))
    scripts = sorted(p for p in src.rglob("*.ts*") if p.suffix in (".ts", ".tsx") and ".test." not in p.name)

    defined: set[str] = set()
    for path in css:
        defined |= set(DEFINED.findall(code_only(path)))
    for path in scripts:
        text = code_only(path)
        for pattern in INJECTED:
            defined |= set(pattern.findall(text))

    missing: dict[str, set[str]] = {}
    for path in css + scripts:
        text = code_only(path)
        rel = str(path.relative_to(root))
        for token in LITERAL.findall(text):
            if token not in defined:
                missing.setdefault(token, set()).add(rel)
        for stem, suffix in TEMPLATE.findall(text):
            if stem != "--" and not family_resolves(stem, suffix, defined):
                missing.setdefault(f"{stem}${{...}}{suffix}", set()).add(rel)

    if not missing:
        print(f"every var(--token) reference resolves ({len(defined)} tokens defined)")
        return 0
    print("undefined design tokens (they render as nothing):", file=sys.stderr)
    for token in sorted(missing):
        for rel in sorted(missing[token]):
            print(f"  {token:40s} {rel}", file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
