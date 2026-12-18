#!/usr/bin/env python3
from __future__ import annotations

import argparse
import json
import re
import sys
from collections.abc import Iterator, Sequence
from pathlib import Path
from typing import Any

MANIFEST = Path(__file__).resolve().parents[2] / "release" / "gate-shards.txt"
SLICE_SHARD = re.compile(r"ui-browser-(0|[1-9][0-9]*)")
REGEX_SPECIAL = re.compile(r"[.^$*+?()\[\]{}|\\]")
PROGRAM = "==> ui browser lane"


def slice_numbers(manifest_text: str) -> list[int]:
    numbers = []
    for line in manifest_text.splitlines():
        m = SLICE_SHARD.fullmatch(line.strip())
        if m:
            numbers.append(int(m.group(1)))
    if not numbers:
        raise ValueError("the manifest has no ui-browser-<number> shard")
    if sorted(numbers) != list(range(1, len(numbers) + 1)):
        raise ValueError(
            f"the ui-browser slices are {sorted(numbers)}, and they have to be 1 to n with no gap or repeat"
        )
    return sorted(numbers)


def partition(files: Sequence[str], index: int, count: int) -> list[str]:
    if count < 1 or not 1 <= index <= count:
        raise ValueError(f"slice {index} of {count} does not exist")
    return sorted(files)[index - 1 :: count]


def spec_files(e2e_dir: Path) -> list[str]:
    return sorted(
        p.relative_to(e2e_dir).as_posix() for p in e2e_dir.rglob("*.spec.ts") if "node_modules" not in p.parts
    )


def assigned(e2e_dir: Path, index: int, manifest: Path) -> tuple[list[str], int]:
    count = len(slice_numbers(manifest.read_text()))
    return partition(spec_files(e2e_dir), index, count), count


def pattern(relative: str) -> str:
    return "/" + REGEX_SPECIAL.sub(lambda m: "\\" + m.group(0), relative) + "$"


def ran_files(node: dict[str, Any], inherited: str = "") -> Iterator[str]:
    here = node.get("file") or inherited
    for spec in node.get("specs") or []:
        if spec.get("tests"):
            yield str(spec.get("file") or here)
    for child in node.get("suites") or []:
        yield from ran_files(child, here)


def check(report_path: Path, e2e_dir: Path, index: int, manifest: Path) -> int:
    try:
        report = json.loads(report_path.read_text())
        ran = {Path(name).as_posix() for suite in report.get("suites") or [] for name in ran_files(suite)}
    except (OSError, ValueError, AttributeError, TypeError) as err:
        print(f"{PROGRAM}: the slice check cannot read {report_path}: {err}", file=sys.stderr)
        return 1
    want, count = assigned(e2e_dir, index, manifest)
    missing = sorted(set(want) - ran)
    extra = sorted(ran - set(want))
    for name in missing:
        print(f"{PROGRAM}: slice {index} of {count} did not run {name}, which it was assigned", file=sys.stderr)
    for name in extra:
        print(f"{PROGRAM}: slice {index} of {count} ran {name}, which is not in its assignment", file=sys.stderr)
    if missing or extra or not want:
        return 1
    print(f"{PROGRAM}: slice {index} of {count} ran exactly its {len(want)} assigned files")
    return 0


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(prog="ui_slices.py")
    parser.add_argument("--manifest", type=Path, default=MANIFEST)
    sub = parser.add_subparsers(dest="command", required=True)
    sub.add_parser("numbers")
    for name in ("files", "patterns"):
        p = sub.add_parser(name)
        p.add_argument("e2e_dir", type=Path)
        p.add_argument("index", type=int)
    c = sub.add_parser("check")
    c.add_argument("report", type=Path)
    c.add_argument("e2e_dir", type=Path)
    c.add_argument("index", type=int)
    args = parser.parse_args(argv)
    try:
        if args.command == "numbers":
            print("\n".join(map(str, slice_numbers(args.manifest.read_text()))))
            return 0
        if args.command == "check":
            return check(args.report, args.e2e_dir, args.index, args.manifest)
        files, count = assigned(args.e2e_dir, args.index, args.manifest)
    except (OSError, ValueError) as err:
        print(f"{PROGRAM}: {err}", file=sys.stderr)
        return 2
    if not files:
        print(f"{PROGRAM}: slice {args.index} of {count} has no spec files under {args.e2e_dir}", file=sys.stderr)
        return 1
    print("\n".join(files if args.command == "files" else map(pattern, files)))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
