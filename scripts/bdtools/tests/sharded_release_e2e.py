#!/usr/bin/env python3
# ruff: noqa: E501
from __future__ import annotations

import importlib
import subprocess
import sys
from pathlib import Path
from typing import Any

SCRIPTS = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(SCRIPTS))

from bdtools.tests import testkit  # noqa: E402

REPO = SCRIPTS.parent
PLAN = REPO / "docs" / "design" / "1446-sharded-release-e2e.md"
MANIFEST = SCRIPTS / "release" / "e2e-shards.txt"
TABLE = SCRIPTS / "release" / "e2e-hosts.txt"
RUNNER = SCRIPTS / "release" / "run-e2e-shard.sh"
GATE_SHARDS = SCRIPTS / "bdtools" / "release" / "gate_shards.py"
SHARDS = ["rig-workflow", "rig-rest", "rig-fresh", "two-machine", "core-machines", "suite-a-full", "suite-c"]
RIG_HOSTS = ["mars", "nas"]


def report(name: str, passed: int, failed: int = 0, skipped: int = 0) -> dict[str, Any]:
    return {
        "stats": {"expected": passed, "unexpected": failed, "skipped": skipped},
        "suites": [{"title": name, "file": name, "specs": []}],
    }


def main() -> int:
    suite = testkit.Suite("sharded release e2e")

    plan = PLAN.read_text(encoding="utf-8") if PLAN.is_file() else ""
    suite.check(all(name in plan for name in SHARDS) and "gate_shards.py" in plan and "second coordinator" in plan,
                "A the plan names every shard and says it reuses gate_shards.py rather than a second coordinator",
                "A docs/design/1446-sharded-release-e2e.md is missing, or does not name the shards and the scheduler it reuses")

    names = MANIFEST.read_text(encoding="utf-8") if MANIFEST.is_file() else ""
    listed = [line.split()[0] for line in names.splitlines() if line.strip() and not line.lstrip().startswith("#")]
    suite.check(listed == SHARDS, "B scripts/release/e2e-shards.txt lists the seven release e2e shards, in order",
                "B scripts/release/e2e-shards.txt does not list the seven release e2e shards", str(listed))

    try:
        gate = importlib.import_module("bdtools.release.gate_shards")
        table = gate.parse_hosts(TABLE.read_text(encoding="utf-8"), SHARDS)
    except (ImportError, OSError, ValueError, Exception) as refused:  # noqa: BLE001
        table = None
        suite.bad("C scripts/release/e2e-hosts.txt parses against the shard names with the gate's own parser", str(refused))
    if table is not None:
        rows = {name: gate.row_for(table, name) for name in SHARDS}
        suite.check(all(rows[n].klass == "exclusive" and list(rows[n].hosts) == RIG_HOSTS for n in SHARDS[:5]),
                    "C the rig shards, the two-machine proof and the core machine suites are exclusive and only on mars and the NAS",
                    "C a heavy shard is not exclusive on mars,nas only", str({n: (rows[n].klass, rows[n].hosts) for n in SHARDS[:5]}))
        suite.check(all(rows[n].klass == "light" and "mac" in rows[n].hosts and "mars" in rows[n].hosts for n in SHARDS[5:]),
                    "C full Suite A and Suite C are light shards that can also run on the Mac",
                    "C Suite A or Suite C is not a light shard with mars and mac on its line")

    proc = subprocess.run(
        [sys.executable, str(GATE_SHARDS), "place", "--manifest", str(MANIFEST), "--hosts-table", str(TABLE), "--drain", "mars"],
        capture_output=True, text=True, check=False,
    )
    placed = {line.split()[0]: line.split()[2] for line in proc.stdout.splitlines() if line.strip()}
    suite.check(proc.returncode == 0 and sorted(placed) == sorted(SHARDS) and "mars" not in " ".join(placed.values()),
                "D with mars drained the same scheduler places every shard on the other hosts",
                "D gate_shards.py place does not place the release e2e shards with mars drained", proc.stdout + proc.stderr)

    refused = subprocess.run(["bash", str(RUNNER), "no-such-shard"], capture_output=True, text=True, check=False) if RUNNER.is_file() else None
    suite.check(refused is not None and refused.returncode == 2 and "usage" in (refused.stderr + refused.stdout).lower(),
                "E run-e2e-shard.sh refuses a shard that is not in the manifest, with a usage line and exit 2",
                "E scripts/release/run-e2e-shard.sh is missing or does not refuse an unknown shard")

    try:
        merge = importlib.import_module("bdtools.e2e.merge_reports")
        merged = merge.merge([
            {"report": report("a.spec.ts", 3, 1, 1), "tree": "t1", "pin": "p1"},
            {"report": report("b.spec.ts", 4), "tree": "t1", "pin": "p1"},
        ])
        suite.check(merged["stats"] == {"expected": 7, "unexpected": 1, "skipped": 1}
                    and [s["title"] for s in merged["suites"]] == ["a.spec.ts", "b.spec.ts"],
                    "F merging shard reports adds their counts and keeps every file suite, for one judge to read",
                    "F the merged report does not add counts and keep the suites", str(merged))
        for label, shards, expected in (
            ("a shard with no report is incomplete, never a partial pass", [{"report": report("a", 1), "tree": "t", "pin": "p"}, {"report": None, "tree": "t", "pin": "p"}], merge.Incomplete),
            ("a shard from another tree is refused", [{"report": report("a", 1), "tree": "t1", "pin": "p"}, {"report": report("b", 1), "tree": "t2", "pin": "p"}], merge.Refused),
            ("a shard at another pin is refused", [{"report": report("a", 1), "tree": "t", "pin": "p1"}, {"report": report("b", 1), "tree": "t", "pin": "p2"}], merge.Refused),
        ):
            try:
                merge.merge(shards)
            except expected:
                suite.ok(f"F {label}")
            else:
                suite.bad(f"F {label}")
    except ImportError as missing:
        suite.bad("F scripts/bdtools/e2e/merge_reports.py exists", str(missing))

    release = (SCRIPTS / "release-e2e.sh").read_text(encoding="utf-8")
    suite.check("e2e-shards.txt" in release and "gate_shards.py" in release,
                "G release-e2e.sh hands the shards to gate_shards.py when asked to shard",
                "G release-e2e.sh does not know the sharded release e2e")
    return suite.finish()


if __name__ == "__main__":
    sys.exit(main())
