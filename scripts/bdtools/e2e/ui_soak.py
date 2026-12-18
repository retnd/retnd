#!/usr/bin/env python3
from __future__ import annotations

import argparse
import json
import os
import platform
import subprocess
import sys
from collections.abc import Iterator
from pathlib import Path
from typing import Any

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from bdtools.e2e import ui_slices

ROOT = Path(__file__).resolve().parents[3]
CONFIG = "ui/shared/e2e/playwright.config.ts"
RESULT_PREFIX = "soak-result "
FAILED = ("unexpected", "flaky", "timedOut")
PROGRAM = "==> ui soak"
MARS_COMMAND = "bash scripts/ci-docker.sh --host devshell@192.168.0.100 --exec bash scripts/e2e/ui-soak.sh"


def report_results(node: dict[str, Any], inherited: str = "") -> Iterator[dict[str, str]]:
    here = node.get("file") or inherited
    for spec in node.get("specs") or []:
        for test in spec.get("tests") or []:
            yield {
                "file": str(spec.get("file") or here),
                "title": str(spec.get("title", "")),
                "status": str(test.get("status", "")),
            }
    for child in node.get("suites") or []:
        yield from report_results(child, here)


def parse_results(text: str) -> list[dict[str, str]]:
    found = []
    for line in text.splitlines():
        if not line.startswith(RESULT_PREFIX):
            continue
        try:
            found.append(json.loads(line[len(RESULT_PREFIX) :]))
        except ValueError:
            continue
    return found


def lines(report_path: Path) -> int:
    try:
        report = json.loads(report_path.read_text())
        results = [r for suite in report.get("suites") or [] for r in report_results(suite)]
    except (OSError, ValueError, AttributeError, TypeError) as err:
        print(f"{PROGRAM}: cannot read {report_path}: {err}", file=sys.stderr)
        return 1
    for result in results:
        print(RESULT_PREFIX + json.dumps(result))
    return 0


def positive(value: str, name: str) -> int:
    if not value.isdigit() or int(value) < 1:
        print(f"{PROGRAM}: {name} has to be a positive whole number, not {value!r}.", file=sys.stderr)
        sys.exit(2)
    return int(value)


def table(outcomes: dict[tuple[str, str], list[tuple[int, str]]], runs: int, unjudged: list[str]) -> tuple[str, int]:
    rows = []
    for (file, title), seen in outcomes.items():
        ran_in = {run for run, status in seen if status != "skipped"}
        failed = sorted({run for run, status in seen if status in FAILED})
        if failed:
            rows.append((len(failed), file, title, len(ran_in), failed))
    rows.sort(key=lambda row: (-row[0], row[1], row[2]))
    out = []
    for count, file, title, ran, failed in rows:
        which = ("run " if len(failed) == 1 else "runs ") + ", ".join(map(str, failed))
        out.append(f"{file}  {title}")
        out.append(f"    failed {count} of {ran} runs ({which})")
    out.extend(unjudged)
    noun = "test" if len(rows) == 1 else "tests"
    if rows:
        out.append(f"{PROGRAM}: {len(rows)} {noun} failed at least once in {runs} runs")
    elif not unjudged:
        out.append(f"{PROGRAM}: no test failed in {runs} runs")
    else:
        out.append(f"{PROGRAM}: no test failed in {runs} runs, but a slice run left no report or went red without one")
    return "\n".join(out) + "\n", len(rows)


def soak(args: argparse.Namespace) -> int:
    if "Darwin" in (os.environ.get("RETND_GATE_HOST_OS"), platform.system()):
        print(
            f"{PROGRAM}: the soak runs the whole browser suite several times, and heavy steps stay off the Mac.\n"
            f"Run it on MARS: {MARS_COMMAND}",
            file=sys.stderr,
        )
        return 2
    runs = positive(args.runs, "--runs")
    cpus = positive(args.cpus, "--cpus")
    try:
        numbers = ui_slices.slice_numbers((ROOT / "scripts" / "release" / "gate-shards.txt").read_text())
    except (OSError, ValueError) as err:
        print(f"{PROGRAM}: {err}", file=sys.stderr)
        return 2
    chosen = numbers
    if args.slices:
        chosen = [positive(part, "--slices") for part in args.slices.split(",")]
        unknown = [n for n in chosen if n not in numbers]
        if unknown:
            print(f"{PROGRAM}: --slices {unknown} are not slices of the manifest {numbers}.", file=sys.stderr)
            return 2
    lane = args.lane or str(ROOT / "scripts" / "e2e" / "ui-browser.sh")
    out_dir = Path(args.out) if args.out else None
    if out_dir:
        out_dir.mkdir(parents=True, exist_ok=True)
    env = {**os.environ, "RETND_UI_BROWSER_CPUS": str(cpus), "RETND_UI_BROWSER_SOAK": "1"}
    outcomes: dict[tuple[str, str], list[tuple[int, str]]] = {}
    unjudged: list[str] = []
    for run in range(1, runs + 1):
        for number in chosen:
            print(f"{PROGRAM}: run {run} of {runs}, slice {number} (lane at {cpus} cpus)", flush=True)
            captured = []
            with subprocess.Popen(
                ["bash", lane, "specs", CONFIG, "--slice", str(number)],
                cwd=ROOT,
                env=env,
                stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT,
                text=True,
            ) as lane_proc:
                assert lane_proc.stdout is not None
                for line in lane_proc.stdout:
                    captured.append(line)
                    if not line.startswith(RESULT_PREFIX):
                        print(line, end="", flush=True)
                status = lane_proc.wait()
            text = "".join(captured)
            if out_dir:
                (out_dir / f"run{run}-slice{number}.log").write_text(text)
            if status == 3:
                print(f"{PROGRAM}: slice {number}, run {run}: the lane could not run here, so the soak cannot judge.")
                return 3
            results = parse_results(text)
            if not results:
                unjudged.append(f"slice {number}, run {run}: no report (lane exit {status})")
            elif status != 0 and not any(result["status"] in FAILED for result in results):
                unjudged.append(f"slice {number}, run {run}: the lane exited {status}, no failed test in its report")
            for result in results:
                outcomes.setdefault((result["file"], result["title"]), []).append((run, result["status"]))
    text, failing = table(outcomes, runs, unjudged)
    print(text, end="")
    if out_dir:
        (out_dir / "table.txt").write_text(text)
    return 1 if failing or unjudged else 0


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(prog="ui_soak.py")
    sub = parser.add_subparsers(dest="command", required=True)
    one = sub.add_parser("lines")
    one.add_argument("report", type=Path)
    run = sub.add_parser("run")
    run.add_argument("--runs", default="3")
    run.add_argument("--cpus", default="2")
    run.add_argument("--slices", default="")
    run.add_argument("--lane", default="")
    run.add_argument("--out", default="")
    args = parser.parse_args(argv)
    if args.command == "lines":
        return lines(args.report)
    return soak(args)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
