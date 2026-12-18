#!/usr/bin/env python3
from __future__ import annotations

import argparse
import os
import platform
import re
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from bdtools.e2e import ui_slices, ui_soak

ROOT = Path(__file__).resolve().parents[3]
E2E = Path("ui/shared/e2e")
CONFIG = "ui/shared/e2e/playwright.config.ts"
PROGRAM = "==> ui burn-in"
FAILED = ("unexpected", "flaky", "timedOut")
MARS_COMMAND = (
    "bash scripts/ci-docker.sh --host devshell@192.168.0.100 --exec bash scripts/e2e/ui-burn-in.sh <changed specs>"
)


class Refusal(Exception):
    pass


def git_lines(root: Path, *args: str) -> list[str]:
    done = subprocess.run(["git", "-C", str(root), *args], capture_output=True, text=True, check=False)
    if done.returncode != 0:
        raise Refusal(f"git {' '.join(args)} failed: {done.stderr.strip()}")
    return done.stdout.splitlines()


def changed_specs(root: Path, base: str) -> list[str]:
    git_lines(root, "rev-parse", "--verify", "--quiet", f"{base}^{{commit}}")
    e2e_dir = root / E2E
    prefix = f"{E2E.as_posix()}/"
    specs: set[str] = set()
    helpers: list[str] = []
    for line in git_lines(root, "diff", "--name-status", "--no-renames", f"{base}...HEAD", "--", E2E.as_posix()):
        letter, _, path = line.partition("\t")
        if letter.startswith("D") or not path.startswith(prefix) or not path.endswith(".ts"):
            continue
        relative = path[len(prefix) :]
        if relative.endswith(".spec.ts"):
            specs.add(relative)
        else:
            helpers.append(relative[: -len(".ts")])
    for relative in ui_slices.spec_files(e2e_dir):
        text = (e2e_dir / relative).read_text()
        if any(re.search(rf"[\"']\./{re.escape(stem)}(\.ts)?[\"']", text) for stem in helpers):
            specs.add(relative)
    return sorted(specs)


def select(root: Path, base: str, named: list[str]) -> list[str]:
    if not named:
        return changed_specs(root, base)
    prefix = f"{E2E.as_posix()}/"
    chosen = sorted({name[len(prefix) :] if name.startswith(prefix) else name for name in named})
    for name in chosen:
        if not name.endswith(".spec.ts") or not (root / E2E / name).is_file():
            raise Refusal(f"{name} is not a spec file under {E2E.as_posix()}.")
    return chosen


def positive(value: str, name: str) -> int:
    if not value.isdigit() or int(value) < 1:
        raise Refusal(f"{name} has to be a positive whole number, not {value!r}.")
    return int(value)


def judge(results: list[dict[str, str]], selected: list[str], repeat: int, status: int) -> tuple[str, int]:
    by_test: dict[tuple[str, str], list[str]] = {}
    for result in results:
        by_test.setdefault((result["file"], result["title"]), []).append(result["status"])
    reported = {file for file, _ in by_test}
    out = []
    bad = 0
    for name in selected:
        if name not in reported:
            out.append(f"{name}: did not report, so it was not burned in")
            bad += 1
        elif all(s == "skipped" for (file, _), seen in by_test.items() if file == name for s in seen):
            out.append(f"{name}: skipped in every repeat (a recording), nothing to burn in")
    rows = []
    for (file, title), seen in by_test.items():
        failed = [n for n, s in enumerate(seen, 1) if s in FAILED]
        if failed:
            rows.append((len(failed), file, title, len([s for s in seen if s != "skipped"]), failed))
    rows.sort(key=lambda row: (-row[0], row[1], row[2]))
    for count, file, title, ran, failed in rows:
        which = ("repeat " if len(failed) == 1 else "repeats ") + ", ".join(map(str, failed))
        out.append(f"{file}  {title}")
        out.append(f"    failed {count} of {ran} repeats ({which})")
    files = f"{len(selected)} spec files"
    if rows:
        noun = "test" if len(rows) == 1 else "tests"
        out.append(f"{PROGRAM}: {len(rows)} {noun} failed in {repeat} repeats of {files}")
    elif bad:
        out.append(f"{PROGRAM}: {files}, but {bad} did not report")
    elif status != 0:
        out.append(f"{PROGRAM}: the lane exited {status} with no failed test in its report")
        bad += 1
    else:
        out.append(f"{PROGRAM}: {files}, every test passed {repeat} of {repeat} repeats")
    return "\n".join(out) + "\n", 1 if rows or bad else 0


def run(args: argparse.Namespace) -> int:
    if args.list:
        print("\n".join(select(args.root, args.run_base or args.base, args.specs)))
        return 0
    host_os = os.environ.get("RETND_GATE_HOST_OS") or platform.system()
    if host_os == "Darwin":
        print(
            f"{PROGRAM}: ten repeats of a browser spec is heavy, and heavy steps stay off the Mac.\n"
            f"Run it on MARS: {MARS_COMMAND}",
            file=sys.stderr,
        )
        return 2
    repeat = positive(args.repeat, "--repeat")
    cpus = positive(args.cpus, "--cpus")
    cap = positive(args.max_specs, "--max-specs")
    base = args.run_base or args.base
    selected = select(args.root, base, args.specs)
    if not selected:
        print(f"{PROGRAM}: nothing to burn in, no spec under {E2E.as_posix()} changed against {base}.")
        return 0
    if len(selected) > cap:
        raise Refusal(
            f"{len(selected)} spec files are affected, over --max-specs {cap}. "
            "Name the ones that matter on the command line, or run scripts/e2e/ui-soak.sh for the whole suite."
        )
    lane = args.lane or str(args.root / "scripts" / "e2e" / "ui-browser.sh")
    env = {**os.environ, "RETND_UI_BROWSER_CPUS": str(cpus), "RETND_UI_BROWSER_SOAK": "1"}
    patterns = [ui_slices.pattern(name) for name in selected]
    print(f"{PROGRAM}: {len(selected)} spec files, {repeat} repeats each, lane at {cpus} cpus", flush=True)
    captured = []
    with subprocess.Popen(
        ["bash", lane, "specs", CONFIG, *patterns, "--repeat-each", str(repeat)],
        cwd=args.root,
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
    ) as proc:
        assert proc.stdout is not None
        for line in proc.stdout:
            captured.append(line)
            if not line.startswith(ui_soak.RESULT_PREFIX):
                print(line, end="", flush=True)
        status = proc.wait()
    text = "".join(captured)
    if status == 3:
        print(f"{PROGRAM}: the lane could not run here, so the burn-in cannot judge.")
        return 3
    results = ui_soak.parse_results(text)
    if not results:
        verdict, code = f"{PROGRAM}: no report from the lane (exit {status}), so nothing was burned in\n", 1
    else:
        verdict, code = judge(results, selected, repeat, status)
    print(verdict, end="")
    if args.out:
        out_dir = Path(args.out)
        out_dir.mkdir(parents=True, exist_ok=True)
        (out_dir / "burn-in.log").write_text(text)
        (out_dir / "table.txt").write_text(verdict)
    return code


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(prog="ui_burn_in.py")
    parser.add_argument("--root", type=Path, default=ROOT)
    parser.add_argument("--base", default="origin/main")
    sub = parser.add_subparsers(dest="command", required=True)
    listing = sub.add_parser("list")
    listing.add_argument("specs", nargs="*")
    burn = sub.add_parser("run")
    burn.add_argument("--base", dest="run_base", default="")
    burn.add_argument("--list", action="store_true")
    burn.add_argument("--repeat", default="10")
    burn.add_argument("--cpus", default="2")
    burn.add_argument("--max-specs", default="20")
    burn.add_argument("--lane", default="")
    burn.add_argument("--out", default="")
    burn.add_argument("specs", nargs="*")
    args = parser.parse_args(argv)
    try:
        if args.command == "list":
            print("\n".join(select(args.root, args.base, args.specs)))
            return 0
        return run(args)
    except Refusal as err:
        print(f"{PROGRAM}: {err}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
