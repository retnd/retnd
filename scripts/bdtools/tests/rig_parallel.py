#!/usr/bin/env python3
# ruff: noqa: E501
from __future__ import annotations

import io
import subprocess
import sys
import tempfile
from contextlib import ExitStack, redirect_stdout
from pathlib import Path
from typing import Any, cast
from unittest import mock

SCRIPTS = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(SCRIPTS))

from bdtools import harness  # noqa: E402
from bdtools.e2e import run_tests_repo_gate as gate  # noqa: E402
from bdtools.tests import testkit  # noqa: E402

GIB = 1024 * 1024


def meminfo(available_gib: float) -> str:
    return f"MemTotal:       {int(64 * GIB)} kB\nMemAvailable:   {int(available_gib * GIB)} kB\n"


class Child:
    def __init__(self, status: int) -> None:
        self.status = status
        self.terminated = False

    def wait(self, timeout: float | None = None) -> int:
        return self.status

    def poll(self) -> int | None:
        return self.status

    def terminate(self) -> None:
        self.terminated = True


def run_body(mode: str, room: bool, browser_raises: bool = False, child_status: int = 0) -> tuple[list[str], list[Child], Exception | None]:
    order: list[str] = []
    children: list[Child] = []
    root = Path(tempfile.mkdtemp(prefix="rig-parallel."))

    def start(_root: Path) -> tuple[Child, Path]:
        child = Child(child_status)
        children.append(child)
        order.append("start-fresh")
        return child, root / "fresh.log"

    def finish(child: Child, log: Path) -> None:
        order.append("finish-fresh")
        if child.status != 0:
            raise harness.Failure("the fresh rig failed")

    def browser(*_args: Any) -> None:
        order.append("browser")
        if browser_raises:
            raise harness.Failure("the browser half failed")

    error: Exception | None = None
    with ExitStack() as patches:
        patches.enter_context(mock.patch.dict("os.environ", {"RETND_E2E_RIGS": mode}))
        for name in ("read_the_pin", "require_on_main", "require_the_tools", "pinned_checkout", "build_under_test", "smoke_slice"):
            patches.enter_context(mock.patch.object(gate, name, create=True, return_value={"sha": "x", "url": "y"} if name == "read_the_pin" else None))
        patches.enter_context(mock.patch.object(gate, "browser_half", browser))
        patches.enter_context(mock.patch.object(gate, "fresh_first_run_half", lambda *_a: order.append("fresh-in-line")))
        patches.enter_context(mock.patch.object(gate, "room_for_two_rigs", create=True, return_value=room))
        patches.enter_context(mock.patch.object(gate, "start_fresh_rig", start, create=True))
        patches.enter_context(mock.patch.object(gate, "finish_fresh_rig", finish, create=True))
        try:
            gate.body(root)
        except harness.Failure as failure:
            error = failure
    return order, children, error


def main() -> int:
    suite = testkit.Suite("rig parallel")

    have = hasattr(gate, "room_for_two_rigs")
    suite.check(have, "A the gate can say whether the host has room for two rigs", "A run_tests_repo_gate has no room_for_two_rigs")
    if have:
        suite.check(gate.room_for_two_rigs(meminfo(20), 8), "A 20 GiB available and 8 cpus have room", "A a roomy host is refused")
        suite.check(not gate.room_for_two_rigs(meminfo(6), 8), "A 6 GiB available has no room", "A a host short of memory has room")
        suite.check(not gate.room_for_two_rigs(meminfo(20), 4), "A 4 cpus have no room", "A a host short of cpus has room")
        suite.check(not gate.room_for_two_rigs("", 16) and not gate.room_for_two_rigs("MemTotal: nonsense\n", 16),
                    "A a host that cannot say (no /proc/meminfo) has no room, so it stays serial",
                    "A a host that cannot say how much memory it has was given room")

    order, children, error = run_body("auto", True)
    suite.check(order == ["start-fresh", "browser", "finish-fresh"] and error is None,
                "B with room, the fresh rig starts before the browser half runs and is waited for after it",
                "B with room the two rigs do not overlap as start, browser, finish", str(order))

    order, _, error = run_body("auto", False)
    suite.check(order == ["browser", "fresh-in-line"] and error is None,
                "B without room the fresh rig runs after the browser half, as before",
                "B without room the order changed", str(order))

    order, _, _ = run_body("serial", True)
    suite.check(order == ["browser", "fresh-in-line"], "B RETND_E2E_RIGS=serial keeps them in line even with room",
                "B RETND_E2E_RIGS=serial does not keep them in line", str(order))
    order, _, _ = run_body("parallel", False)
    suite.check(order == ["start-fresh", "browser", "finish-fresh"], "B RETND_E2E_RIGS=parallel overlaps them even without room",
                "B RETND_E2E_RIGS=parallel does not overlap them", str(order))

    order, children, error = run_body("auto", True, browser_raises=True)
    suite.check(error is not None and bool(children) and children[0].terminated and "finish-fresh" not in order,
                "B a browser half that fails stops the fresh rig rather than leaving it running, and the failure is the one reported",
                "B a failing browser half leaves the fresh rig running, or hides the failure", str((order, error)))

    order, _, error = run_body("auto", True, child_status=1)
    suite.check(order == ["start-fresh", "browser", "finish-fresh"] and error is not None,
                "B a failing fresh rig fails the gate after the browser half has run",
                "B a failing fresh rig does not fail the gate", str((order, error)))

    launched: dict[str, Any] = {}

    def popen(argv: Any, **kwargs: Any) -> Child:
        launched.setdefault("calls", []).append((list(argv), kwargs))
        return Child(0)

    root = Path(tempfile.mkdtemp(prefix="rig-parallel-start."))
    ids = []
    if hasattr(gate, "start_fresh_rig"):
        with mock.patch.object(subprocess, "Popen", popen):
            for _ in range(2):
                gate.start_fresh_rig(root)
        for _argv, kwargs in launched.get("calls", []):
            ids.append(kwargs.get("env", {}).get("E2E_RUN_ID", ""))
        argv0 = launched["calls"][0][0] if launched.get("calls") else []
        suite.check(len(ids) == 2 and all(i.startswith("fresh-") for i in ids) and ids[0] != ids[1] and "--fresh-only" in argv0,
                    "C the fresh rig runs as a child of this script with its own E2E_RUN_ID, different every time, so two rigs on one daemon do not collide",
                    "C the fresh rig child has no run id of its own, or the same one twice", str(launched))
        suite.check(launched["calls"][0][1].get("stdout") is not None and (root / ".e2e-gate").is_dir(),
                    "C its output goes to a log under .e2e-gate, printed when it is waited for, not interleaved with the browser half",
                    "C the fresh rig child writes into the browser half's output")
    else:
        suite.bad("C run_tests_repo_gate has no start_fresh_rig")

    if hasattr(gate, "finish_fresh_rig"):
        log = root / "fresh.log"
        log.write_text("==> fresh rig said this\n", encoding="utf-8")
        printed = io.StringIO()
        with redirect_stdout(printed):
            gate.finish_fresh_rig(cast(Any, Child(0)), log)
        suite.check("fresh rig said this" in printed.getvalue(), "C waiting for the fresh rig prints what it said",
                    "C waiting for the fresh rig prints nothing of its log")
        try:
            gate.finish_fresh_rig(cast(Any, Child(3)), log)
        except harness.Failure:
            suite.ok("C a fresh rig that exits 3 (cannot run) is not read as a pass")
        else:
            suite.bad("C a fresh rig that exits 3 (cannot run) was read as a pass")
    else:
        suite.bad("C run_tests_repo_gate has no finish_fresh_rig")

    source = (SCRIPTS / "bdtools" / "e2e" / "run_tests_repo_gate.py").read_text(encoding="utf-8")
    suite.check('"--fresh-only"' in source, "D the script takes --fresh-only for the child", "D the script does not take --fresh-only")
    return suite.finish()


if __name__ == "__main__":
    sys.exit(main())
