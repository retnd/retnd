#!/usr/bin/env python3
from __future__ import annotations

import argparse
import datetime
import json
import subprocess
import sys
from typing import Any

RUN_KEY = "retnd.run"
OWNER_KEY = "retnd-test"
GATE_KEY = "retnd.ci-docker"
STOPPED = {"exited", "created", "dead"}


def docker(*args: str) -> str:
    done = subprocess.run(["docker", *args], capture_output=True, text=True, timeout=60, check=False)
    if done.returncode != 0:
        raise OSError(done.stderr.strip() or f"docker {args[0]} exited {done.returncode}")
    return done.stdout


def listed(kind: str, key: str) -> list[str]:
    out = docker("ps", "-aq", "--filter", f"label={key}") if kind == "container" else docker(
        "network", "ls", "-q", "--filter", f"label={key}")
    return [line.strip() for line in out.splitlines() if line.strip()]


def inspected(kind: str, ids: list[str]) -> list[dict[str, Any]]:
    if not ids:
        return []
    out = docker("inspect", *ids) if kind == "container" else docker("network", "inspect", *ids)
    data = json.loads(out)
    return [d for d in data if isinstance(d, dict)] if isinstance(data, list) else []


def age_hours(created: str, now: datetime.datetime) -> float | None:
    text = created.strip()
    if text.endswith("Z"):
        text = text[:-1] + "+00:00"
    head, dot, rest = text.partition(".")
    if dot:
        digits = "".join(c for c in rest if c.isdigit())
        zone = rest[len(digits):]
        text = f"{head}.{digits[:6]}{zone}"
    try:
        when = datetime.datetime.fromisoformat(text)
    except ValueError:
        return None
    if when.tzinfo is None:
        when = when.replace(tzinfo=datetime.timezone.utc)
    return (now - when).total_seconds() / 3600


def objects(kind: str) -> list[dict[str, Any]]:
    ids: list[str] = []
    for key in (RUN_KEY, OWNER_KEY):
        for found in listed(kind, key):
            if found not in ids:
                ids.append(found)
    return inspected(kind, ids)


def labels_of(obj: dict[str, Any], kind: str) -> dict[str, str]:
    raw = (obj.get("Config") or {}).get("Labels") if kind == "container" else obj.get("Labels")
    return {str(k): str(v) for k, v in (raw or {}).items()}


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(prog="sweep_leftovers.py", allow_abbrev=False)
    ap.add_argument("--older-than-hours", type=float, default=6.0)
    ap.add_argument("--max", type=int, default=100)
    ap.add_argument("--dry-run", action="store_true")
    args = ap.parse_args(argv)
    if args.older_than_hours < 1:
        print("sweep: --older-than-hours must be at least 1, so a run that just started is never reached",
              file=sys.stderr)
        return 2
    now = datetime.datetime.now(datetime.timezone.utc)
    try:
        containers = objects("container")
        networks = objects("network")
    except (OSError, ValueError, subprocess.TimeoutExpired) as why:
        print(f"sweep: could not list this host's labelled containers and networks, so nothing was removed: {why}")
        return 0
    live = {
        labels_of(c, "container").get(RUN_KEY, "")
        for c in containers
        if labels_of(c, "container").get(GATE_KEY) == "1" and (c.get("State") or {}).get("Status") not in STOPPED
    } - {""}
    plan: list[tuple[str, str, str]] = []
    unplaced = 0
    for c in containers:
        labels = labels_of(c, "container")
        if RUN_KEY not in labels and OWNER_KEY not in labels:
            continue
        hours = age_hours(str(c.get("Created", "")), now)
        if hours is None or hours < args.older_than_hours:
            continue
        state = str((c.get("State") or {}).get("Status", ""))
        run = labels.get(RUN_KEY, "")
        name = str(c.get("Name", c.get("Id", "?"))).lstrip("/")
        if state in STOPPED:
            reason = f"{state}, {hours:.1f}h old, run {run or '-'}"
        elif labels.get(GATE_KEY) == "1":
            continue
        elif not run:
            unplaced += 1
            continue
        elif run in live:
            continue
        else:
            reason = f"{state}, {hours:.1f}h old, run {run} has no live gate"
        plan.append(("container", str(c.get("Id", name)), f"{name} ({reason})"))
    for n in networks:
        labels = labels_of(n, "network")
        if RUN_KEY not in labels and OWNER_KEY not in labels:
            continue
        hours = age_hours(str(n.get("Created", "")), now)
        if hours is None or hours < args.older_than_hours or n.get("Containers"):
            continue
        run = labels.get(RUN_KEY, "")
        if run and run in live:
            continue
        name = str(n.get("Name", n.get("Id", "?")))
        plan.append(("network", str(n.get("Id", name)), f"{name} (empty, {hours:.1f}h old, run {run or '-'})"))
    removed = {"container": 0, "network": 0}
    for done, (kind, ident, what) in enumerate(plan):
        if done >= args.max:
            print(f"sweep: stopped at {args.max} removals, {len(plan) - done} more left for the next sweep")
            break
        if args.dry_run:
            print(f"sweep: would remove {kind} {what}")
            continue
        try:
            if kind == "container":
                docker("rm", "-f", ident)
            else:
                docker("network", "rm", ident)
        except (OSError, subprocess.TimeoutExpired) as failed:
            print(f"sweep: could not remove {kind} {what}: {failed}")
            continue
        removed[kind] += 1
        print(f"sweep: removed {kind} {what}")
    if unplaced:
        print(f"sweep: left {unplaced} running container(s) without a run label alone, "
              f"older than {args.older_than_hours:g}h")
    print(f"sweep: {removed['container']} container(s) and {removed['network']} network(s) removed, "
          f"labelled leftovers older than {args.older_than_hours:g}h")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
