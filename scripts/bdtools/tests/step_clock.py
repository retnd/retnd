#!/usr/bin/env python3
from __future__ import annotations

import io
import re
import subprocess
import sys
import time
from contextlib import redirect_stdout
from pathlib import Path

SCRIPTS = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(SCRIPTS))

from bdtools import harness  # noqa: E402
from bdtools.tests import testkit  # noqa: E402

RIG = SCRIPTS / "e2e" / "three-machine-web-ui.sh"
CLOCKED_DRIVERS = (
    "e2e/run_tests_repo_gate.py",
    "e2e/two_machine_backup.py",
    "e2e/two_machine_ci.py",
    "e2e/run_machine_tier.py",
    "e2e/ui_browser.py",
)
QUIET_PROGRAMS = (
    "compat/selftest.py",
    "architecture/selftest.py",
    "release/record_release_hashes.py",
)
START = 1797588000
UTC = r"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ"
STAMP = re.compile(
    rf"^==> (?P<program>[^:]+): (?P<text>.*?) \[(?P<utc>{UTC}), (?P<note>run start|previous step (?P<seconds>\d+)s)\]$"
)
RIG_FIRST = re.compile(rf"^==> three-machine: first \[{UTC}, run start\]$")
RIG_SECOND = re.compile(rf"^==> three-machine: second \[{UTC}, previous step (\d+)s\]$")


def print_steps(step_clock: bool, ticks: list[float]) -> list[str]:
    real_time = time.time
    remaining = iter(ticks)
    time.time = lambda: next(remaining)
    buffer = io.StringIO()
    try:
        harness.set_program("prog", step_clock=step_clock)
        with redirect_stdout(buffer):
            harness.step("first")
            harness.step("second")
    finally:
        time.time = real_time
        harness.set_program("bdtools")
    return buffer.getvalue().splitlines()


def rig_output_block() -> str:
    lines = RIG.read_text(encoding="utf-8").splitlines()
    start = next(i for i, line in enumerate(lines) if re.match(r"^# -+ output$", line))
    end = next(i for i, line in enumerate(lines) if i > start and line.startswith("die() {"))
    return "\n".join(lines[start:end])


def main() -> int:
    suite = testkit.Suite("step clock")

    try:
        clocked = print_steps(True, [START, START + 7])
    except TypeError as refused:
        clocked = []
        suite.bad("A harness.set_program takes step_clock=", str(refused))
    first = STAMP.match(clocked[1]) if len(clocked) > 1 else None
    second = STAMP.match(clocked[3]) if len(clocked) > 3 else None
    suite.check(first is not None and first["utc"] == "2026-12-18T10:00:00Z" and first["note"] == "run start",
                "A the first step carries the UTC clock and says the run started",
                "A the first step does not carry [UTC, run start]", "\n".join(clocked))
    suite.check(second is not None and second["utc"] == "2026-12-18T10:00:07Z" and second["seconds"] == "7",
                "A the next step says how long the step before it took",
                "A the next step does not carry [UTC, previous step 7s]", "\n".join(clocked))
    suite.check(len(clocked) == 4 and clocked[0] == "" and clocked[2] == "",
                "A the blank line above every step is kept",
                "A the blank line above every step is gone", "\n".join(clocked))

    try:
        quiet = print_steps(False, [START, START + 7])
    except TypeError as refused:
        quiet = []
        suite.bad("B harness.set_program takes step_clock=False", str(refused))
    suite.check(quiet == ["", "==> prog: first", "", "==> prog: second"],
                "B a program that did not ask for the clock prints the step line it always did",
                "B a program that did not ask for the clock prints a different step line", "\n".join(quiet))

    for driver in CLOCKED_DRIVERS:
        source = (SCRIPTS / "bdtools" / driver).read_text(encoding="utf-8")
        suite.check(re.search(r"harness\.set_program\([^)]*step_clock=True", source) is not None,
                    f"C {driver} asks for the step clock",
                    f"C {driver} does not ask for the step clock")
    for program in QUIET_PROGRAMS:
        source = (SCRIPTS / "bdtools" / program).read_text(encoding="utf-8")
        suite.check("step_clock" not in source,
                    f"C {program} stays quiet, its step lines are compared run to run",
                    f"C {program} asks for the step clock, which would make two runs differ")

    block = rig_output_block()
    script = f"set -euo pipefail\n{block}\nstep first\nsleep 2\nstep second\n"
    proc = subprocess.run(["bash", "-c", script], capture_output=True, text=True, check=False)
    lines = [line for line in proc.stdout.splitlines() if line]
    rig_first = RIG_FIRST.match(lines[0]) if lines else None
    rig_second = RIG_SECOND.match(lines[1]) if len(lines) > 1 else None
    suite.check(rig_first is not None,
                "D the rig's first phase carries the UTC clock and says the run started",
                "D the rig's first phase does not carry [UTC, run start]", proc.stdout + proc.stderr)
    suite.check(rig_second is not None and 1 <= int(rig_second.group(1)) <= 4,
                "D the rig's next phase says how long the phase before it took",
                "D the rig's next phase does not carry [UTC, previous step Ns], N near the 2s slept",
                proc.stdout + proc.stderr)
    suite.check(proc.returncode == 0,
                "D the rig's step function runs under set -euo pipefail",
                "D the rig's step function fails under set -euo pipefail", proc.stderr)
    return suite.finish()


if __name__ == "__main__":
    sys.exit(main())
