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
from bdtools.e2e import bump_tests_pin, ui_browser, web_ui_ratchet  # noqa: E402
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
    dockerfile = SCRIPTS / "e2e" / "suite-c.Dockerfile"
    (root / "scripts" / "e2e" / "suite-c.Dockerfile").write_text(dockerfile.read_text(encoding="utf-8") if dockerfile.is_file() else "FROM scratch\n", encoding="utf-8")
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

    def recorder(written: dict[str, Any] | None, status: int = 0, run_status: int | None = None) -> Any:
        def sh(argv: Any, **kwargs: Any) -> subprocess.CompletedProcess[str]:
            argv = list(argv)
            calls.append((argv, kwargs))
            if argv[:2] == ["docker", "run"]:
                out = next((v.rsplit(":", 1)[0] for v in argv if v.endswith(":/out")), "")
                if out and written is not None:
                    Path(out, "playwright-report.json").write_text(json.dumps(written), encoding="utf-8")
                code = run_status if run_status is not None else status
                return subprocess.CompletedProcess(argv, code, "", "")
            return subprocess.CompletedProcess(argv, 0, "abc1234\n", "")
        return sh

    def run_suite_c(root: Path, checkout: Path, sh: Any) -> Exception | None:
        with ExitStack() as patches:
            patches.enter_context(mock.patch.dict("os.environ", {"RETND_SUITE_C_PLATFORM": "linux/amd64"}))
            patches.enter_context(mock.patch.object(harness, "sh", sh))
            try:
                gate.suite_c(root, checkout, build, pin)
            except (harness.Failure, harness.CannotRun) as stopped:
                return stopped
        return None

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

    dockerfile = SCRIPTS / "e2e" / "suite-c.Dockerfile"
    pinned = dockerfile.read_text(encoding="utf-8") if dockerfile.is_file() else ""
    suite.check(ui_browser.IMAGE in pinned and "/usr/local/go" in pinned,
                "C scripts/e2e/suite-c.Dockerfile is the pinned Playwright image the ui-browser lane uses, with Go added for the suite's tools",
                "C there is no suite-c.Dockerfile on the ui-browser lane's pinned Playwright image")
    inner = getattr(gate, "SUITE_C_INNER", "")
    suite.check("LANE_STALL" in inner and "LANE_CAP" in inner and "exit 98" in inner and "exit 124" in inner and "kill -TERM" in inner,
                "C inside the container Suite C runs under a stall check and a hard cap that kill it",
                "C the Suite C container has no stall check or no cap")

    if hasattr(gate, "suite_c"):
        root, checkout = tree(listing(["a.spec.ts :: t"]))
        calls.clear()
        ok = report([("a.spec.ts", "t", "unexpected"), ("b.spec.ts", "t", "expected")])
        stopped = run_suite_c(root, checkout, recorder(ok, status=1))
        built = [c for c in calls if c[0][:2] == ["go", "build"]]
        suite.check(stopped is None and sorted(Path(c[1]["cwd"]).name for c in built) == ["core", "generic"]
                    and all("-X main.commit=c0ffee" in " ".join(c[0]) and c[1]["env"].get("GOOS") == "linux"
                            and c[1]["env"].get("GOARCH") == "amd64" and c[1]["env"].get("CGO_ENABLED") == "0" for c in built),
                    "C Suite C builds retnd and retnd-web for linux on the daemon's architecture, CGO off, with the tree's commit",
                    "C Suite C does not build both binaries for the container", str((stopped, built)))
        runs = [c[0] for c in calls if c[0][:2] == ["docker", "run"]]
        argv = runs[0] if runs else []
        flags = " ".join(argv)
        artifacts = root / ".e2e-gate" / "suite-c-artifacts"
        bin_dir = root / ".e2e-gate" / "suite-c" / "bin"
        suite.check(len(runs) == 1 and "--platform linux/amd64" in flags and f"{root}:{root}:ro" in argv and f"{artifacts}:/out" in argv
                    and "--user" in argv and argv[argv.index("--memory") + 1] == argv[argv.index("--memory-swap") + 1]
                    and any(a.startswith("retnd-suite-c:") for a in argv)
                    and f"RETND_BINARY={bin_dir / 'retnd'}" in argv and f"RETND_WEB_BINARY={bin_dir / 'retnd-web'}" in argv
                    and "RETND_COMMIT=c0ffee" in argv and f"RETND_SOURCE_DIR={root}" in argv
                    and "LANE_CAP=2700" in argv and "LANE_STALL=600" in argv,
                    "C Suite C's Chromium runs in a fenced sibling container from that image, the tree read-only, the report out through /out, capped at 2700s and stalled after 600s",
                    "C Suite C does not run in the fenced suite-c container", flags)
        suite.check(not any(c[0][:1] == ["npx"] for c in calls),
                    "C nothing runs Playwright or npx on the gate's own host",
                    "C Suite C still runs npx on the gate's own host", str([c[0] for c in calls if c[0][:1] == ["npx"]]))
        name = argv[argv.index("--name") + 1] if "--name" in argv else "?"
        suite.check(["docker", "rm", "-f", name] in [c[0] for c in calls],
                    "C the Suite C container is removed by name on the way out", "C the Suite C container is not removed by name")
        lane = root / ".e2e-gate" / "suite-c-lane.json"
        suite.check(lane.is_file() and json.loads(lane.read_text(encoding="utf-8"))["listed_failures"] == 1,
                    "C a listed failure is accepted and counted in .e2e-gate/suite-c-lane.json",
                    "C the Suite C lane result is not written, or does not count a listed failure")

        for code, word, what in ((98, "STALLED", "a stalled run"), (124, "cap", "a run past its cap")):
            root, checkout = tree(listing([]))
            stopped = run_suite_c(root, checkout, recorder(ok, run_status=code))
            suite.check(isinstance(stopped, harness.Failure) and not isinstance(stopped, harness.CannotRun) and word in str(stopped.message),
                        f"C {what} fails the gate and says so ({word})", f"C {what} was not a named failure", repr(stopped))
        root, checkout = tree(listing([]))
        stopped = run_suite_c(root, checkout, recorder(None, run_status=96))
        suite.check(isinstance(stopped, harness.CannotRun),
                    "C a container that could not be prepared is a run that could not happen (INCOMPLETE)",
                    "C a container that could not be prepared was read as something else", repr(stopped))

        root, checkout = tree(listing([]))
        calls.clear()
        timed_out = recorder(ok)

        def hangs(argv: Any, **kwargs: Any) -> subprocess.CompletedProcess[str]:
            if list(argv[:2]) == ["docker", "run"]:
                calls.append((list(argv), kwargs))
                raise harness.Failure("docker run did not finish within 3600s.")
            result: subprocess.CompletedProcess[str] = timed_out(argv, **kwargs)
            return result

        stopped = run_suite_c(root, checkout, hangs)
        hung = [c for c in calls if c[0][:2] == ["docker", "run"]]
        hung_name = hung[0][0][hung[0][0].index("--name") + 1] if hung else "?"
        suite.check(isinstance(stopped, harness.Failure) and bool(hung) and hung[0][1].get("timeout") == 2700 + 900
                    and ["docker", "rm", "-f", hung_name] in [c[0] for c in calls],
                    "C the container is also bounded from outside (cap plus 900s), and removed when that bound is hit",
                    "C nothing bounds the container from outside, or it is left behind", repr((stopped, hung[:1])))

        root, checkout = tree(listing(["a.spec.ts :: t"]))
        main_copy = listing([], cap=0)
        listed_run = recorder(ok, status=1)

        def with_main_copy(argv: Any, **kwargs: Any) -> subprocess.CompletedProcess[str]:
            if list(argv[:2]) == ["git", "show"] and str(argv[2]).endswith(LIST_C):
                return subprocess.CompletedProcess(argv, 0, main_copy, "")
            result: subprocess.CompletedProcess[str] = listed_run(argv, **kwargs)
            return result

        stopped = run_suite_c(root, checkout, with_main_copy)
        grown = [stopped.message, *stopped.details] if isinstance(stopped, harness.Failure) else []
        suite.check(any("entry added since main" in line for line in grown) and any("cap grew" in line for line in grown),
                    "C Suite C's list is ratcheted against main's copy, so an entry or a cap cannot be added without the gate refusing it",
                    "C Suite C's list can grow past main's copy and the gate accepts it", str(grown))

        root, checkout = tree(listing([]))
        stopped = run_suite_c(root, checkout, recorder(ok, status=1))
        suite.check(isinstance(stopped, harness.Failure), "C a Suite C failure that is not on the list refuses the gate", "C an unlisted Suite C failure was accepted")

        root, checkout = tree(listing([]))
        stopped = run_suite_c(root, checkout, recorder(None, status=1))
        suite.check(stopped is not None, "C a Suite C run that leaves no report is not a pass", "C a Suite C run with no report passed")

        root, checkout = tree(listing([]))
        (root / "ui" / "shared" / "node_modules").rmdir()
        stopped = run_suite_c(root, checkout, recorder(clean))
        suite.check(stopped is None, "C Suite C needs no node_modules on the gate's host, the container installs its own",
                    "C Suite C still wants ui/shared installed on the gate's host", repr(stopped))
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
