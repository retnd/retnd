#!/usr/bin/env python3
"""Which guard scripts does scripts/ci-local.sh actually run? (#1530, #1531, #1533)

A guard is wired when a line of the gate RUNS it as a command: the line starts
with an executor (bash, sh, python3, `npx playwright test -c <config>`, or
ci-local.sh's own gate_selftest_with_ledger, which runs `bash <script>`),
optionally behind env assignments, a quoted lock wrapper such as "$pw_lock", a
`(cd <dir> &&`, ci-local.sh's gate_pw_locked (the Playwright lock), or the Chromium lane (`gate_ui_browser "<what>" bash
scripts/e2e/ui-browser.sh specs <config> | run <command>`, which runs the config
or the command), and the script it runs is the guard, without --check-anchors or
--dry-run (an anchors-only run is not a run of the controls), --list or --only
(a listing and one control are not the run), `|| ...` (a run that cannot fail),
or a spec filter after the config (a narrowed run). A step title, an
echo, a skip note, a `[ -f ]` or `[[ -f ]]` test, an assignment, shellcheck over
the file and `false && bash ...` all name the path without running it. The line
has to sit inside a gate_seg_* function that a `gate_run_segment` or `gate_run_shard_only`
line puts in a shard that is in scripts/release/gate-shards.txt. A loop
(`for t in a b; do bash scripts/tests/$t.test.sh`) is expanded.

    gate_wiring.py <root>            print "<guard> <TAB> <shards>" for each wired guard
    A path the release job (.github/workflows/release.yml) runs counts as wired in "release.yml".

    gate_wiring.py <root> --guards   print the guards the tree has, one per line
"""

from __future__ import annotations

import os
import re
import shlex
import sys
from pathlib import Path

GUARD_GLOBS = (
    "scripts/*/selftest*.sh",
    "scripts/*/ui-selftest.sh",
    "scripts/*/check-*.sh",
    "scripts/*/verify-*.sh",
    "scripts/*/run-tests-repo-gate.sh",
    "scripts/tests/*.test.sh",
    "ui/shared/e2e/playwright.config.ts",
)

EXECUTOR = re.compile(
    r"^\(?\s*(?:gate_ui_browser\s+\"[^\"]*\"\s+|gate_pw_locked\s+)?(?:cd\s+(?P<dir>\S+)\s+&&\s+)?"
    r"(?:[A-Za-z_]\w*=\S*\s+)*"
    r"(?:\"?\$\{?\w+\}?\"?\s+)?"
    r"(?:exec\s+)?(?P<prog>bash|sh|python3|npx|gate_selftest_with_ledger)\s+(?P<args>.*)$"
)
NOT_A_RUN = ("--check-anchors", "--dry-run", "--list", "--only", "||")
NOT_A_RUN_PREFIX = ("--only=", "--list=")
GATE_FUNCTION = "gate_"
SLICE_VALUE = re.compile(r"^(\d+|\$\{?\w+\}?)$")


def not_a_run(arg: str) -> bool:
    """A flag or a shell shape that makes the line something other than a full run."""
    # `; true` (alone or glued to the last word) ends the command with a status
    # nothing checks, the way `|| true` does.
    return arg in NOT_A_RUN or arg.startswith(NOT_A_RUN_PREFIX) or arg.startswith(";") or arg.endswith(";")
# The Chromium lane (#1532, #1537) runs what it is handed in a container: `specs
# <config>` runs that Playwright config, `run <command...>` runs the command.
LANE = "scripts/e2e/ui-browser.sh"
SEGMENT = re.compile(r"^(gate_seg_\w+)\(\) \{")
RUN_SEGMENT = re.compile(r'^gate_run_segment\s+"([^"]*)"\s+(gate_seg_\w+)')
RUN_ONLY = re.compile(r"^gate_run_shard_only\s+(\S+)\s+(gate_seg_\w+)")
RELEASE_RUN = re.compile(r"^\s*run:\s*(bash|python3)\s+(\S+)")
FOR_LOOP = re.compile(r"^\s*for\s+(\w+)\s+in\s+([^;]+);\s*do\b")


def guards(root: Path) -> list[str]:
    found: set[str] = set()
    for pattern in GUARD_GLOBS:
        found.update(str(p.relative_to(root)) for p in root.glob(pattern))
    return sorted(found)


def is_full_specs_run(rest: list[str]) -> bool:
    if rest[:1] != ["specs"]:
        return False
    if len(rest) == 2:
        return True
    return len(rest) == 4 and rest[2] == "--slice" and bool(SLICE_VALUE.match(rest[3]))


def runs(command: str) -> str:
    """The repository path a command line runs, or "" when it runs none."""
    m = EXECUTOR.match(command)
    if not m:
        return ""
    try:
        args = shlex.split(m.group("args").rstrip(")").strip())
    except ValueError:
        return ""
    if any(not_a_run(a) for a in args):
        return ""
    script = ""
    if m.group("prog") == "npx":
        if args[:2] == ["playwright", "test"] and "-c" in args[:-1]:
            script = args[args.index("-c") + 1]
    else:
        script = next((a for a in args if not a.startswith("-")), "")
        if script == LANE:
            rest = args[args.index(script) + 1:]
            if is_full_specs_run(rest):
                return rest[1]
            # A gate function (gate_pw_locked, gate_selftest_with_ledger) does
            # not exist inside the lane's container, so it never ran anything.
            if rest[:1] == ["run"] and len(rest) > 1 and not rest[1].startswith(GATE_FUNCTION):
                return runs(shlex.join(rest[1:]))
            return ""
    if not script:
        return ""
    if script.startswith("$") and "/scripts/" in script:
        script = script[script.index("/scripts/") + 1:]
    if m.group("dir"):
        script = os.path.normpath(os.path.join(m.group("dir"), script))
    return script


def manifest(root: Path) -> set[str]:
    text = (root / "scripts/release/gate-shards.txt").read_text()
    return {ln.strip() for ln in text.splitlines() if ln.strip() and not ln.lstrip().startswith("#")}


def wired(root: Path) -> dict[str, set[str]]:
    shards = manifest(root)
    lines = (root / "scripts/ci-local.sh").read_text().splitlines()
    by_function: dict[str, set[str]] = {}
    for line in lines:
        if m := RUN_SEGMENT.match(line):
            by_function.setdefault(m.group(2), set()).update(m.group(1).split())
        elif m := RUN_ONLY.match(line):
            by_function.setdefault(m.group(2), set()).add(m.group(1))

    commands: list[tuple[str, str]] = []  # (function, command line)
    function = ""
    loops: list[tuple[str, list[str]]] = []
    for raw in lines:
        if m := SEGMENT.match(raw):
            function = m.group(1)
            continue
        if raw.startswith("}"):
            function = ""
            continue
        line = raw.split(" #", 1)[0].strip() if not raw.lstrip().startswith("#") else ""
        if not line:
            continue
        if m := FOR_LOOP.match(line):
            loops.append((m.group(1), m.group(2).split()))
            continue
        if line == "done" and loops:
            loops.pop()
            continue
        variants = [line]
        for name, values in loops:
            plain = [val for val in values if "$" not in val]
            variants = [v.replace("${" + name + "}", val).replace("$" + name, val) for v in variants for val in plain]
        commands.extend((function, v) for v in variants)

    out: dict[str, set[str]] = {}
    release = root / ".github/workflows/release.yml"
    if release.is_file():
        # The release job runs its closing checks itself; the gate covers them
        # through the tests that drive them against planted repositories.
        for line in release.read_text().splitlines():
            if m := RELEASE_RUN.match(line):
                out.setdefault(m.group(2), set()).add("release.yml")
    for guard in guards(root):
        for fn, command in commands:
            if fn and runs(command) == guard:
                hit = by_function.get(fn, set()) & shards
                if hit:
                    out.setdefault(guard, set()).update(hit)
    return out


def main(argv: list[str]) -> int:
    root = Path(argv[1])
    if "--guards" in argv[2:]:
        print("\n".join(guards(root)))
        return 0
    for guard, in_shards in sorted(wired(root).items()):
        print(f"{guard}\t{' '.join(sorted(in_shards))}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
