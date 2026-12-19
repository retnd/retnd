#!/usr/bin/env python3
# ruff: noqa: E501
from __future__ import annotations

import datetime as dt
import json
import subprocess
import sys
import tempfile
from contextlib import ExitStack
from pathlib import Path
from typing import Any
from unittest import mock

SCRIPTS = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(SCRIPTS))

from bdtools import harness  # noqa: E402
from bdtools.e2e import bump_tests_pin, web_ui_ratchet  # noqa: E402
from bdtools.e2e import run_tests_repo_gate as gate  # noqa: E402
from bdtools.tests import testkit  # noqa: E402

PIN = "9699ec5118a0d7748e988346192be37c7bbb5ec7"
TODAY = dt.date(2026, 12, 18)
LIST_C = "scripts/e2e/known-red-suite-c.txt"


def report(cases: list[tuple[str, str, str]]) -> dict[str, Any]:
    files: dict[str, list[dict[str, Any]]] = {}
    for file, title, status in cases:
        files.setdefault(file, []).append({"title": title, "file": file, "tests": [{"projectName": "", "status": status}]})
    return {"stats": {}, "suites": [{"title": f, "file": f, "specs": specs} for f, specs in files.items()]}


def listing(entries: list[str], cap: int = 5) -> str:
    lines = [f"pin={PIN}", f"cap={cap}", "skips=0", "floor=0"]
    lines += [f"{e} | https://github.com/retnd/retnd-tests/issues/43 | spdrman | 2027-01-30 | flaky" for e in entries]
    return "\n".join(lines) + "\n"


def tree(listed: str) -> tuple[Path, Path]:
    root = Path(tempfile.mkdtemp(prefix="full-suites."))
    checkout = Path(tempfile.mkdtemp(prefix="full-suites-checkout."))
    (root / "scripts" / "e2e").mkdir(parents=True)
    (root / LIST_C).write_text(listed, encoding="utf-8")
    (root / "ui" / "shared" / "node_modules").mkdir(parents=True)
    (root / "apps" / "generic").mkdir(parents=True)
    (checkout / "suites" / "equivalence" / "node_modules").mkdir(parents=True)
    return root, checkout


def run_order(full: bool) -> list[str]:
    order: list[str] = []
    build = {"binary": "/x/retnd", "commit": "c0ffee"}

    def step(name: str, value: Any = None) -> Any:
        order.append(name)
        return value

    with ExitStack() as patches:
        patches.enter_context(mock.patch.dict("os.environ", {"RETND_E2E_RIGS": "serial"}))
        for name in ("require_on_main", "require_the_tools", "pinned_checkout"):
            patches.enter_context(mock.patch.object(gate, name, return_value=None))
        patches.enter_context(mock.patch.object(gate, "read_the_pin", return_value={"sha": PIN, "url": "u"}))
        patches.enter_context(mock.patch.object(gate, "build_under_test", lambda *_a: step("build", build)))
        patches.enter_context(mock.patch.object(gate, "smoke_slice", lambda *_a: step("smoke")))
        patches.enter_context(mock.patch.object(gate, "suite_a_full", lambda *_a: step("suite-a-full"), create=True))
        patches.enter_context(mock.patch.object(gate, "browser_half", lambda *_a: step("browser")))
        patches.enter_context(mock.patch.object(gate, "fresh_first_run_half", lambda *_a: step("fresh")))
        patches.enter_context(mock.patch.object(gate, "suite_c", lambda *_a: step("suite-c"), create=True))
        try:
            gate.body(Path("."), full=full)
        except TypeError as refused_arg:
            order.append(str(refused_arg))
    return order


def main() -> int:
    suite = testkit.Suite("full suites")
    build = {"binary": "/x/retnd", "commit": "c0ffee"}
    pin = {"sha": PIN, "url": "u"}

    known = web_ui_ratchet.parse_known_red(listing(["a.spec.ts :: t"]))
    clean = report([("b.spec.ts", "t", "expected")])
    try:
        verdict = web_ui_ratchet.judge(clean, known, PIN, TODAY, blocking=(), list_path=Path(LIST_C))
        suite.check(not any("BLOCKING FILE MISSING" in p for p in verdict.problems),
                    "A the judge takes the blocking files as an argument, so Suite C has none to be missing",
                    "A the judge still demands Suite B's blocking files of Suite C", str(verdict.problems))
        suite.check(any(LIST_C in p for p in web_ui_ratchet.judge(report([("b.spec.ts", "t", "unexpected")]), known, PIN, TODAY, blocking=(), list_path=Path(LIST_C)).problems),
                    "A a refusal names the list it was judged against", "A a refusal names Suite B's list for Suite C")
    except TypeError as refused:
        suite.bad("A web_ui_ratchet.judge takes blocking= and list_path=", str(refused))
    suite.check(getattr(web_ui_ratchet, "KNOWN_RED_SUITE_C", None) == Path(LIST_C),
                "A the Suite C list lives at scripts/e2e/known-red-suite-c.txt", "A web_ui_ratchet.KNOWN_RED_SUITE_C is not that path")

    real = SCRIPTS.parent / LIST_C
    if real.is_file():
        parsed = web_ui_ratchet.parse_known_red(real.read_text(encoding="utf-8"))
        pinned = (SCRIPTS / "e2e" / "tests-repo.pin").read_text(encoding="utf-8")
        suite.check(f"TESTS_REPO_SHA={parsed.pin}" in pinned and len(parsed.entries) <= parsed.cap
                    and all(e.expiry < dt.date(2027, 1, 31) and e.flaky for e in parsed.entries),
                    "B the real Suite C list is at the real pin, within its cap, all entries flaky and expiring before 2027-01-31",
                    "B the real Suite C list is at another pin, over its cap, or has an entry that is not flaky or lives past 2027-01-30")
    else:
        suite.bad("B scripts/e2e/known-red-suite-c.txt exists")

    calls: list[tuple[list[str], dict[str, Any]]] = []

    def recorder(written: dict[str, Any] | None, status: int = 0) -> Any:
        def sh(argv: Any, **kwargs: Any) -> subprocess.CompletedProcess[str]:
            calls.append((list(argv), kwargs))
            target = (kwargs.get("env") or {}).get("PLAYWRIGHT_JSON_OUTPUT_NAME")
            if target and written is not None:
                Path(target).write_text(json.dumps(written), encoding="utf-8")
            if status and argv[:3] == ["npx", "playwright", "test"]:
                raise harness.CommandFailed(status, list(argv))
            return subprocess.CompletedProcess(argv, 0, "abc1234\n", "")
        return sh

    if hasattr(gate, "suite_a_full"):
        root, checkout = tree(listing([]))
        calls.clear()
        with mock.patch.object(harness, "sh", recorder(None)):
            gate.suite_a_full(root, checkout, build)
        argv, kwargs = calls[0]
        suite.check(argv == ["make", "-C", str(checkout), "suite-a"] and kwargs["env"]["RETND_MODE"] == "local"
                    and kwargs["env"]["RETND_BINARY"] == "/x/retnd" and kwargs["env"]["RETND_COMMIT"] == "c0ffee"
                    and "RETND_TAGS" not in kwargs["env"],
                    "C full Suite A is make suite-a against the tree's binary, with no smoke tag",
                    "C full Suite A is not make suite-a against the tree's binary without the smoke tag", str(calls))
    else:
        suite.bad("C run_tests_repo_gate has no suite_a_full")

    if hasattr(gate, "suite_c"):
        root, checkout = tree(listing(["a.spec.ts :: t"]))
        calls.clear()
        ok = report([("a.spec.ts", "t", "unexpected"), ("b.spec.ts", "t", "expected")])
        with mock.patch.object(harness, "sh", recorder(ok, status=1)):
            gate.suite_c(root, checkout, build, pin)
        built = [c for c in calls if "retnd-web" in " ".join(c[0]) and c[0][:2] == ["go", "build"]]
        run = [c for c in calls if c[0][:3] == ["npx", "playwright", "test"]]
        suite.check(len(built) == 1 and "-X main.commit=c0ffee" in " ".join(built[0][0]) and Path(built[0][1]["cwd"]) == root / "apps" / "generic",
                    "C Suite C builds retnd-web from apps/generic with the tree's commit in it",
                    "C Suite C does not build retnd-web with the commit", str(built))
        env = run[0][1]["env"] if run else {}
        suite.check(len(run) == 1 and Path(run[0][1]["cwd"]) == checkout / "suites" / "equivalence"
                    and env.get("RETND_UI_DIR") == str(root / "ui" / "shared") and env.get("RETND_WEB_BINARY", "").endswith("retnd-web")
                    and env.get("RETND_BINARY") == "/x/retnd" and "list,json" in " ".join(run[0][0]),
                    "C Suite C runs Playwright in suites/equivalence with the UI dir, both binaries and the JSON reporter",
                    "C Suite C is not run in suites/equivalence with its environment", str(run))
        lane = root / ".e2e-gate" / "suite-c-lane.json"
        suite.check(lane.is_file() and json.loads(lane.read_text(encoding="utf-8"))["listed_failures"] == 1,
                    "C a listed failure is accepted and counted in .e2e-gate/suite-c-lane.json",
                    "C the Suite C lane result is not written, or does not count a listed failure")

        root, checkout = tree(listing(["a.spec.ts :: t"]))
        main_copy = listing([], cap=0)
        listed_run = recorder(ok, status=1)

        def with_main_copy(argv: Any, **kwargs: Any) -> subprocess.CompletedProcess[str]:
            if list(argv[:2]) == ["git", "show"] and str(argv[2]).endswith(LIST_C):
                return subprocess.CompletedProcess(argv, 0, main_copy, "")
            result: subprocess.CompletedProcess[str] = listed_run(argv, **kwargs)
            return result

        grown: list[str] = []
        with mock.patch.object(harness, "sh", with_main_copy):
            try:
                gate.suite_c(root, checkout, build, pin)
            except harness.Failure as refused_growth:
                grown = [refused_growth.message, *refused_growth.details]
        suite.check(any("entry added since main" in line for line in grown) and any("cap grew" in line for line in grown),
                    "C Suite C's list is ratcheted against main's copy, so an entry or a cap cannot be added without the gate refusing it",
                    "C Suite C's list can grow past main's copy and the gate accepts it", str(grown))

        root, checkout = tree(listing([]))
        calls.clear()
        unlisted_refused = False
        with mock.patch.object(harness, "sh", recorder(ok, status=1)):
            try:
                gate.suite_c(root, checkout, build, pin)
            except harness.Failure:
                unlisted_refused = True
        suite.check(unlisted_refused, "C a Suite C failure that is not on the list refuses the gate", "C an unlisted Suite C failure was accepted")

        root, checkout = tree(listing([]))
        raised = None
        with mock.patch.object(harness, "sh", recorder(None, status=1)):
            try:
                gate.suite_c(root, checkout, build, pin)
            except Exception as error:
                raised = error
        suite.check(raised is not None and type(raised).__name__ in ("CannotRun", "Failure"),
                    "C a Suite C run that leaves no report is not a pass", "C a Suite C run with no report passed")

        root, checkout = tree(listing([]))
        (root / "ui" / "shared" / "node_modules").rmdir()
        try:
            with mock.patch.object(harness, "sh", recorder(clean)):
                gate.suite_c(root, checkout, build, pin)
        except harness.Failure:
            suite.ok("C Suite C refuses a tree whose ui/shared is not installed, naming npm ci")
        else:
            suite.bad("C Suite C ran without ui/shared dependencies")
    else:
        suite.bad("C run_tests_repo_gate has no suite_c")

    for full, want in ((True, ["build", "suite-a-full", "browser", "fresh", "suite-c"]), (False, ["build", "smoke", "browser", "fresh"])):
        order = run_order(full)
        suite.check(order == want, f"D body(full={full}) runs {want}", f"D body(full={full}) runs the wrong steps", str(order))

    lib = (SCRIPTS / "release-e2e" / "lib.sh").read_text(encoding="utf-8")
    suite.check("run-tests-repo-gate.sh --full'" in lib, "E the release e2e command is the gate with --full",
                "E the release e2e command does not carry --full")
    ci = (SCRIPTS / "ci-local.sh").read_text(encoding="utf-8")
    suite.check("run-tests-repo-gate.sh --full" not in ci, "E the ordinary gate does not run the full suites", "E ci-local.sh runs the full suites")

    suite.check(getattr(bump_tests_pin, "KNOWN_RED_RELATIVES", None) == ("scripts/e2e/known-red.txt", LIST_C),
                "F the pin bump moves both lists' pin= headers", "F bump_tests_pin moves only one list's pin= header")
    return suite.finish()


if __name__ == "__main__":
    sys.exit(main())
