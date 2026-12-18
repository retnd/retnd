from __future__ import annotations

import re
from pathlib import Path

READERS_FILE = Path("scripts/architecture/core-provider-readers.txt")
MARKER = re.compile(r"CoreWithoutApps|RETND_CORE_WITHOUT_APPS")
MARKER_DEFINITION = "internal/testenv/sourcetree.go"
PROVIDER_LITERAL = re.compile(
    r"^(\./|/)?(apps|distribution)(/|$)|%[a-z]/(apps|distribution)(/|$)|(^|/)\.\./(\.\./)*(apps|distribution)(/|$)"
)
WALK = re.compile(r"\b(WalkDir|Walk|ReadDir|Glob)\b")
ROOT_MARKERS = ("go.mod", "go.work", ".git", "--show-toplevel")
CLIMB = re.compile(r"^(\.\./)*\.\.$")
SKIPPED_DIRS = ("testdata", "vendor", "node_modules")


def lex(source: str) -> tuple[str, list[tuple[int, str]]]:
    code: list[str] = []
    literals: list[tuple[int, str]] = []
    i, line, size = 0, 1, len(source)
    while i < size:
        char = source[i]
        if char == "\n":
            line += 1
            code.append(char)
            i += 1
        elif source.startswith("//", i):
            end = source.find("\n", i)
            i = size if end < 0 else end
        elif source.startswith("/*", i):
            end = source.find("*/", i + 2)
            end = size if end < 0 else end + 2
            line += source.count("\n", i, end)
            i = end
        elif char == '"':
            end, parts = i + 1, []
            while end < size and source[end] != '"':
                step = 2 if source[end] == "\\" else 1
                parts.append(source[end : end + step])
                end += step
            literals.append((line, "".join(parts)))
            code.append('""')
            i = end + 1
        elif char == "`":
            end = source.find("`", i + 1)
            end = size if end < 0 else end
            literals.append((line, source[i + 1 : end]))
            line += source.count("\n", i, end)
            code.append('""')
            i = end + 1
        elif char == "'":
            end = i + 1
            while end < size and source[end] != "'":
                end += 2 if source[end] == "\\" else 1
            i = end + 1
        else:
            code.append(char)
            i += 1
    return "".join(code), literals


def provider_literals(source: str) -> list[tuple[int, str]]:
    return [(line, text) for line, text in lex(source)[1] if PROVIDER_LITERAL.search(text)]


def uses_marker(source: str) -> bool:
    code, literals = lex(source)
    return MARKER.search(code) is not None or any(MARKER.search(text) for _, text in literals)


def root_walk(source: str, depth: int) -> tuple[int, str] | None:
    code, literals = lex(source)
    if WALK.search(code) is None and not any(text == "ls-files" for _, text in literals):
        return None
    dotdots: dict[int, int] = {}
    for line, text in literals:
        if text in ROOT_MARKERS:
            return line, text
        if CLIMB.match(text) and text.count("..") > depth:
            return line, text
        if text == "..":
            dotdots[line] = dotdots.get(line, 0) + 1
            if dotdots[line] > depth:
                return line, ".."
    return None


def scan(core: Path) -> dict[str, list[tuple[str, int, str]]]:
    found: dict[str, list[tuple[str, int, str]]] = {}
    for path in sorted(core.rglob("*.go")):
        relative = path.relative_to(core)
        if any(part in SKIPPED_DIRS for part in relative.parts):
            continue
        source = path.read_text(encoding="utf-8", errors="replace")
        name = f"core/{relative.as_posix()}"
        hits = [(name, line, f'names the provider tree ("{text}")') for line, text in provider_literals(source)]
        if relative.as_posix() != MARKER_DEFINITION and uses_marker(source):
            hits.append((name, 0, "uses the without-apps marker"))
        walked = root_walk(source, len(relative.parent.parts))
        if walked is not None:
            hits.append((name, walked[0], f'walks or lists from a root outside core ("{walked[1]}")'))
        if hits:
            found.setdefault(relative.parent.as_posix(), []).extend(hits)
    return found


def read_readers(root: Path) -> tuple[dict[str, str], list[str]]:
    entries: dict[str, str] = {}
    problems: list[str] = []
    path = root / READERS_FILE
    for number, raw in enumerate(path.read_text(encoding="utf-8").splitlines(), start=1):
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        directory, _, reason = (part.strip() for part in line.partition("|"))
        if not reason:
            problems.append(f"{READERS_FILE}:{number} lists {directory} with no reason: every entry says what it reads")
        elif directory in entries:
            problems.append(f"{READERS_FILE}:{number} lists {directory} twice")
        else:
            entries[directory] = reason
    return entries, problems
