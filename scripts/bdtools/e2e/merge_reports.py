#!/usr/bin/env python3
"""One Playwright report out of the release e2e's Suite B shards (#1446 Phase 3).

    merge_reports.py --out merged.json [--tree T] [--pin P] <shard>=<result.json> ...

Each result is what scripts/release/run-e2e-shard.sh keeps for a report-bearing
shard: {"shard", "tree", "pin", "report"}. The merge adds the shards' counts and
keeps every file suite, so web_ui_ratchet.judge reads one report and judges the
floor, the skip budget, the cap, the blocking files and the known-red list once,
against the whole suite.

It refuses shards that ran another tree or another pin, and a file that two
shards both ran (its cases would count twice). A shard with no report, or no
result at all, makes the merge INCOMPLETE and never a partial pass.

    merge_reports.py unpack <block> <result.json> [--host H] [--tree T]

The unpack form is what run-e2e-shard.sh calls on the block a rig shard prints
between its two report markers (gzip, then base64).

Exit status: 0 merged, 2 refused, 3 incomplete.
"""

from __future__ import annotations

import argparse
import base64
import gzip
import json
import sys
from pathlib import Path
from typing import Any

EXIT_REFUSED = 2
EXIT_INCOMPLETE = 3


class Refused(Exception):
    pass


class Incomplete(Exception):
    pass


def condense(report: dict[str, Any]) -> dict[str, Any]:
    def suite(node: dict[str, Any]) -> dict[str, Any]:
        out: dict[str, Any] = {"title": node.get("title", ""), "specs": [], "suites": []}
        if "file" in node:
            out["file"] = node["file"]
        for spec in node.get("specs", []):
            out["specs"].append({
                "title": spec.get("title", ""),
                "file": spec.get("file", node.get("file", "")),
                "tests": [{"projectName": t.get("projectName", ""), "status": t.get("status", "?")}
                          for t in spec.get("tests", [])],
            })
        out["suites"] = [suite(child) for child in node.get("suites", []) if isinstance(child, dict)]
        return out

    errors = [
        {"message": str(e.get("message", e))[:400] if isinstance(e, dict) else str(e)[:400]}
        for e in report.get("errors", []) or []
    ]
    return {
        "stats": {
            k: v for k, v in (report.get("stats") or {}).items() if isinstance(v, int) and not isinstance(v, bool)
        },
        "errors": errors,
        "suites": [suite(s) for s in report.get("suites", []) if isinstance(s, dict)],
    }


def merge(shards: list[dict[str, Any]]) -> dict[str, Any]:
    if not shards:
        raise Incomplete("no shard reports to merge")
    for item in shards:
        report = item.get("report")
        if not isinstance(report, dict) or not isinstance(report.get("suites"), list):
            raise Incomplete(f"shard {item.get('shard', '?')} has no report, so there is nothing to merge it into")
    trees = {str(item.get("tree", "")) for item in shards}
    if len(trees) != 1 or "" in trees:
        raise Refused(
            "the shards ran different trees (" + ", ".join(sorted(trees)) + "), so their reports are not one run"
        )
    pins = {str(item.get("pin", "")) for item in shards}
    if len(pins) != 1 or "" in pins:
        raise Refused("the shards ran at different retnd-tests pins (" + ", ".join(sorted(pins)) + ")")
    stats: dict[str, int] = {}
    suites: list[dict[str, Any]] = []
    errors: list[Any] = []
    owner: dict[str, str] = {}
    for item in shards:
        report = item["report"]
        for key, value in (report.get("stats") or {}).items():
            if isinstance(value, int) and not isinstance(value, bool):
                stats[key] = stats.get(key, 0) + value
        for suite in report["suites"]:
            name = str(suite.get("file") or suite.get("title") or "?")
            if name in owner:
                raise Refused(
                    f"{name} is in the reports of {owner[name]} and {item.get('shard', '?')}, "
                    "so its cases would count twice"
                )
            owner[name] = str(item.get("shard", "?"))
            suites.append(suite)
        errors.extend(report.get("errors") or [])
    merged: dict[str, Any] = {"stats": stats, "suites": suites}
    if errors:
        merged["errors"] = errors
    return merged


def read_result(path: Path, shard: str) -> dict[str, Any]:
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return {"shard": shard, "report": None}
    if not isinstance(data, dict):
        return {"shard": shard, "report": None}
    data["shard"] = shard
    return data


def unpack(block: Path, out: Path, host: str, tree: str) -> int:
    try:
        packed = "".join(block.read_text(encoding="utf-8").split())
        result = json.loads(gzip.decompress(base64.b64decode(packed, validate=True)))
    except (OSError, ValueError, EOFError):
        print(f"merge_reports: INCOMPLETE. {block} holds no usable shard report", file=sys.stderr)
        return EXIT_INCOMPLETE
    if not isinstance(result, dict) or not isinstance(result.get("report"), dict):
        print(f"merge_reports: INCOMPLETE. {block} holds no Playwright report", file=sys.stderr)
        return EXIT_INCOMPLETE
    if tree and result.get("tree") != tree:
        print(f"merge_reports: REFUSED. the shard ran tree {result.get('tree')}, not {tree}", file=sys.stderr)
        return EXIT_REFUSED
    result["host"] = host
    out.write_text(json.dumps(result) + "\n", encoding="utf-8")
    return 0


def main(argv: list[str]) -> int:
    if argv[:1] == ["unpack"]:
        up = argparse.ArgumentParser(prog="merge_reports.py unpack")
        up.add_argument("block")
        up.add_argument("out")
        up.add_argument("--host", default="")
        up.add_argument("--tree", default="")
        opts = up.parse_args(argv[1:])
        return unpack(Path(opts.block), Path(opts.out), opts.host, opts.tree)
    ap = argparse.ArgumentParser(prog="merge_reports.py")
    ap.add_argument("--out", required=True)
    ap.add_argument("--tree", default="")
    ap.add_argument("--pin", default="")
    ap.add_argument("shards", nargs="+", metavar="SHARD=RESULT")
    args = ap.parse_args(argv)
    items = []
    for entry in args.shards:
        name, sep, path = entry.partition("=")
        if not sep or not name or not path:
            print(f"merge_reports: REFUSED. {entry} is not <shard>=<result.json>", file=sys.stderr)
            return EXIT_REFUSED
        items.append(read_result(Path(path), name))
    try:
        merged = merge(items)
        for what, want, key in (("tree", args.tree, "tree"), ("pin", args.pin, "pin")):
            if want and any(str(i.get(key, "")) != want for i in items):
                raise Refused(f"a shard's {what} is not the {what} this merge was asked for ({want})")
    except Refused as why:
        print(f"merge_reports: REFUSED. {why}", file=sys.stderr)
        return EXIT_REFUSED
    except Incomplete as why:
        print(f"merge_reports: INCOMPLETE. {why}", file=sys.stderr)
        return EXIT_INCOMPLETE
    Path(args.out).write_text(json.dumps(merged) + "\n", encoding="utf-8")
    total = merged["stats"]
    print(f"merge_reports: merged {len(items)} shards into {args.out}: "
          + ", ".join(f"{k}={v}" for k, v in sorted(total.items())))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
