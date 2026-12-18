#!/usr/bin/env python3
from __future__ import annotations

import json
import os
import sys
import tempfile
from pathlib import Path
from typing import Any

SCRIPTS = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(SCRIPTS))

from bdtools.tests import testkit  # noqa: E402

TOOL = SCRIPTS / "bdtools" / "e2e" / "ui_soak.py"
WRAPPER = SCRIPTS / "e2e" / "ui-soak.sh"
CONFIG = "ui/shared/e2e/playwright.config.ts"
ROW_MENU = "1202-backups-row-menu.spec.ts"
AUDIT_TABLE = "1525-audit-table-and-collapse.spec.ts"

STAND_IN_LANE = r"""#!/usr/bin/env bash
set -u
dir=$SOAK_STAND_IN
printf '%s|cpus=%s|soak=%s\n' "$*" "${RETND_UI_BROWSER_CPUS:-}" "${RETND_UI_BROWSER_SOAK:-}" >>"$dir/calls"
slice=$3
[ "$1" = specs ] && [ "$2" = ui/shared/e2e/playwright.config.ts ] && [ "$3" = --slice ] && slice=$4
n=$(( $(cat "$dir/count-$slice" 2>/dev/null || echo 0) + 1 ))
echo "$n" >"$dir/count-$slice"
echo "==> ui browser lane: stand-in slice $slice call $n"
status=0
base='{"file": "base-steady.spec.ts", "title": "holds", "status": "expected"}'
[ -f "$dir/exit-$slice-$n" ] || echo "soak-result $base"
while IFS='|' read -r s r file title result; do
  [ "$s" = "$slice" ] && [ "$r" = "$n" ] || continue
  printf 'soak-result {"file": "%s", "title": "%s", "status": "%s"}\n' "$file" "$title" "$result"
  case $result in unexpected|flaky) status=1 ;; esac
done <"$dir/plan"
if [ -f "$dir/exit-$slice-$n" ]; then status=$(cat "$dir/exit-$slice-$n"); fi
exit "$status"
"""


FAKE_MAC = (
    "import platform, runpy, sys; platform.system = lambda: 'Darwin'; "
    "sys.argv = sys.argv[1:]; runpy.run_path(sys.argv[0], run_name='__main__')"
)


def plan_line(slice_no: int, run: int, file: str, title: str, status: str) -> str:
    return f"{slice_no}|{run}|{file}|{title}|{status}\n"


def soak(
    root: Path,
    plan: str,
    *args: str,
    env: dict[str, str] | None = None,
    exits: dict[str, int] | None = None,
    mac: bool = False,
) -> tuple[str, int, list[str]]:
    stand = root / "stand-in"
    stand.mkdir(exist_ok=True)
    for old in stand.iterdir():
        old.unlink()
    (stand / "plan").write_text(plan)
    for name, code in (exits or {}).items():
        (stand / f"exit-{name}").write_text(str(code))
    lane = root / "lane.sh"
    lane.write_text(STAND_IN_LANE)
    lane.chmod(0o755)
    merged = {k: v for k, v in os.environ.items() if not k.startswith("RETND_")}
    merged.update({"SOAK_STAND_IN": str(stand), "RETND_GATE_HOST_OS": "Linux", **(env or {})})
    interpreter = [sys.executable, "-c", FAKE_MAC] if mac else [sys.executable]
    out, status = testkit.run([*interpreter, str(TOOL), "run", "--lane", str(lane), *args], env=merged, timeout=120)
    calls_file = stand / "calls"
    calls = calls_file.read_text().splitlines() if calls_file.exists() else []
    return out, status, calls


def report(files: dict[str, list[tuple[str, str]]], nested: bool = False) -> dict[str, Any]:
    suites = []
    for name, tests in files.items():
        specs = [{"title": title, "file": name, "tests": [{"status": status}]} for title, status in tests]
        if nested:
            suites.append({"title": name, "file": name, "specs": [], "suites": [{"title": "group", "specs": specs}]})
        else:
            suites.append({"title": name, "file": name, "specs": specs})
    return {"suites": suites}


def lines_cases(suite: testkit.Suite, root: Path) -> None:
    path = root / "report.json"
    path.write_text(
        json.dumps(
            report({"a.spec.ts": [("one", "expected"), ("two", "unexpected")], "b.spec.ts": [("three", "skipped")]})
        )
    )
    out, status = testkit.run([sys.executable, str(TOOL), "lines", str(path)])
    got = [json.loads(line.split(" ", 1)[1]) for line in out.splitlines() if line.startswith("soak-result ")]
    want = [
        {"file": "a.spec.ts", "title": "one", "status": "expected"},
        {"file": "a.spec.ts", "title": "two", "status": "unexpected"},
        {"file": "b.spec.ts", "title": "three", "status": "skipped"},
    ]
    suite.check(
        status == 0 and got == want, "A1 the container side prints one result line per test", "A1 lines are wrong", out
    )
    path.write_text(json.dumps(report({"c.spec.ts": [("deep", "flaky")]}, nested=True)))
    out, status = testkit.run([sys.executable, str(TOOL), "lines", str(path)])
    suite.check(
        status == 0 and '"deep"' in out and '"flaky"' in out,
        "A2 tests inside a describe block are listed",
        "A2 nested tests are missing",
        out,
    )
    path.write_text("not json")
    out, status = testkit.run([sys.executable, str(TOOL), "lines", str(path)])
    suite.check(status == 1, "A3 a report that does not parse is refused", "A3 a broken report was accepted", out)
    out, status = testkit.run([sys.executable, str(TOOL), "lines", str(root / "missing.json")])
    suite.check(status == 1, "A4 a missing report is refused", "A4 a missing report was accepted", out)


def run_cases(suite: testkit.Suite, root: Path) -> None:
    out, status, calls = soak(root, "")
    want = [f"specs {CONFIG} --slice {n}|cpus=2|soak=1" for _ in range(3) for n in range(1, 5)]
    suite.assert_eq(
        "B1 three runs of the four slices, each at 2 cpus with the soak report switched on",
        "\n".join(want),
        "\n".join(calls),
    )
    suite.check(
        status == 0 and "no test failed in 3 runs" in out,
        "B2 a soak where nothing failed says so and exits 0",
        "B2 a clean soak is not clean",
        out,
    )

    out, status, calls = soak(root, "", "--runs", "2", "--cpus", "3", "--slices", "2,4")
    want = [f"specs {CONFIG} --slice {n}|cpus=3|soak=1" for _ in range(2) for n in (2, 4)]
    suite.assert_eq("B3 --runs, --cpus and --slices choose what runs", "\n".join(want), "\n".join(calls))

    plan = ""
    for n in range(1, 5):
        for r in range(1, 4):
            plan += plan_line(n, r, f"11{n}0-steady.spec.ts", "holds", "expected")
            plan += plan_line(n, r, f"11{n}0-walkthrough.spec.ts", "recording", "skipped")
    plan += plan_line(1, 2, ROW_MENU, "focus returns to Actions after Escape", "unexpected")
    plan += plan_line(1, 1, ROW_MENU, "focus returns to Actions after Escape", "expected")
    plan += plan_line(1, 3, ROW_MENU, "focus returns to Actions after Escape", "expected")
    plan += plan_line(3, 2, AUDIT_TABLE, "narrow width keeps the first row's cells apart", "expected")
    plan += plan_line(3, 1, AUDIT_TABLE, "narrow width keeps the first row's cells apart", "unexpected")
    plan += plan_line(3, 3, AUDIT_TABLE, "narrow width keeps the first row's cells apart", "unexpected")
    out, status, _ = soak(root, plan)
    suite.assert_eq("C1 a soak with failures exits 1", "1", str(status))
    suite.assert_contains("C1 it names the 1202 spec", ROW_MENU, out)
    suite.assert_contains("C1 and the test in it", "focus returns to Actions after Escape", out)
    suite.assert_contains("C1 with how often and in which run", "failed 1 of 3 runs (run 2)", out)
    suite.assert_contains("C1 it names the 1525 spec", AUDIT_TABLE, out)
    suite.assert_contains("C1 with how often and in which runs", "failed 2 of 3 runs (runs 1, 3)", out)
    suite.assert_contains("C1 and ends with the count", "2 tests failed at least once in 3 runs", out)
    suite.assert_not_contains("C1 a test that held every run is not in the table", "steady", out)
    suite.assert_not_contains("C1 and a recording that always skipped is not either", "recording", out)
    suite.check(
        out.index(AUDIT_TABLE) < out.index(ROW_MENU),
        "C2 the test that failed most is listed first",
        "C2 the table is not ordered by failures",
        out,
    )

    plan = plan_line(2, 2, "1300-x.spec.ts", "passes on retry", "flaky")
    out, status, _ = soak(root, plan)
    suite.check(
        status == 1 and "1300-x.spec.ts" in out,
        "C3 a test Playwright calls flaky counts as a failure",
        "C3 flaky was not counted",
        out,
    )

    out, status, calls = soak(root, "", exits={"2-1": 3})
    suite.assert_eq("D1 a lane that could not run makes the soak exit 3, not a verdict", "3", str(status))
    suite.assert_contains("D1 and says it cannot judge", "cannot judge", out)
    suite.assert_eq("D1 and stops there", "2", str(len(calls)))

    out, status, calls = soak(root, "", exits={"3-2": 1})
    suite.assert_eq("D2 a slice that died with no report is a failure", "1", str(status))
    suite.assert_contains("D2 it names the slice and the run", "slice 3, run 2: no report", out)
    suite.assert_eq("D2 and the soak goes on with the rest", "12", str(len(calls)))

    out, status, calls = soak(root, plan_line(3, 2, "1400-x.spec.ts", "holds", "expected"), exits={"3-2": 1})
    suite.assert_eq("D3 a slice that went red with a report but no failed test is a failure", "1", str(status))
    suite.assert_contains("D3 it names the slice, the run and the lane's exit", "slice 3, run 2: the lane exited 1", out)

    for bad in (("--runs", "0"), ("--runs", "x"), ("--slices", "9"), ("--slices", "x"), ("--cpus", "0"), ("--nope",)):
        out, status, calls = soak(root, "", *bad)
        suite.check(
            status == 2 and not calls,
            f"E1 {' '.join(bad)} is refused before any run",
            f"E1 {' '.join(bad)} was not refused",
            out,
        )

    out, status, calls = soak(root, "", env={"RETND_GATE_HOST_OS": "Darwin"})
    suite.check(status == 2 and not calls, "E2 a Mac is refused, nothing runs", "E2 the soak ran on a Mac", out)
    suite.assert_contains("E2 and the refusal names MARS", "MARS", out)

    out, status, calls = soak(root, "", env={"RETND_GATE_HOST_OS": "Linux"}, mac=True)
    suite.check(
        status == 2 and not calls,
        "E3 a native Mac with a stale RETND_GATE_HOST_OS=Linux is still refused, nothing runs",
        "E3 a stale RETND_GATE_HOST_OS=Linux let the soak run on a Mac",
        out,
    )

    saved = root / "saved"
    out, status, _ = soak(root, plan_line(2, 1, ROW_MENU, "t", "unexpected"), "--runs", "1", "--out", str(saved))
    logs = sorted(p.name for p in saved.glob("run*-slice*.log")) if saved.exists() else []
    suite.assert_eq(
        "F1 --out keeps one log per run and slice",
        "run1-slice1.log run1-slice2.log run1-slice3.log run1-slice4.log",
        " ".join(logs),
    )
    suite.check(
        (saved / "run1-slice2.log").exists() and "stand-in slice 2 call 1" in (saved / "run1-slice2.log").read_text(),
        "F1 each log holds the lane's own output",
        "F1 the lane output is not in the log",
    )
    suite.check(
        (saved / "table.txt").exists() and ROW_MENU in (saved / "table.txt").read_text(),
        "F2 and the table is saved beside them",
        "F2 no table.txt",
        out,
    )


def wrapper_cases(suite: testkit.Suite) -> None:
    suite.check(
        WRAPPER.is_file() and os.access(WRAPPER, os.X_OK),
        "G1 scripts/e2e/ui-soak.sh exists and is executable",
        "G1 scripts/e2e/ui-soak.sh is missing",
    )
    if WRAPPER.is_file():
        text = WRAPPER.read_text()
        suite.check(
            "exec python3" in text and "ui_soak.py" in text,
            "G2 and execs the soak tool",
            "G2 the wrapper does not exec ui_soak.py",
        )


def main() -> int:
    suite = testkit.Suite("ui-soak")
    with tempfile.TemporaryDirectory(prefix="ui-soak.") as raw:
        root = Path(raw)
        lines_cases(suite, root)
        run_cases(suite, root)
    wrapper_cases(suite)
    return suite.finish()


if __name__ == "__main__":
    sys.exit(main())
