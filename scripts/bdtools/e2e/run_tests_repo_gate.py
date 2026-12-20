#!/usr/bin/env python3
"""The replacement e2e signal (issues #158 and #197).

Until this existed, the browser suite had no automated execution at all:
nightly-e2e.yml's schedule was commented out, no workflow here triggered
on anything, and scripts/ci-local.sh never invoked Playwright. So the
suite ran when somebody remembered to run it, which is how a
deterministically red spec sat on main through four merges and got
dismissed twice as an ordering flake (#172, then #197).

This script is what ci-local.sh calls instead, on every non-FAST run, and
since ci-local.sh runs under `set -e` from .husky/pre-commit, a red suite
refuses the commit. It does two things:

  1. the CLI smoke slice (55 of Suite A's 60 cases) against a
     retnd built from THIS working tree;
  2. the browser suite against a real deployment built from THIS
     working tree, over the wire, through
     scripts/e2e/three-machine-web-ui.sh (#687: this used to start
     ui/shared's own Vite dev server over createMockApi and drive it
     through RETND_UI_DIR, until the tests repository dropped RETND_UI_DIR
     and moved Suite B onto RETND_BASE_URL against a real deployment).

Both come from retnd/retnd-tests at the sha in tests-repo.pin,
so the tests are versioned independently of the product and a new test
cannot break in-flight work here until the pin is bumped. What is under
test is never the pin's own idea of a build: it is the tree being
committed. Those are different things and the run says which is which.

Costs, measured on this machine: about 11 seconds for the smoke slice and
about 22 for the browser suite, against a gate that already runs
Docker-backed crash matrices for minutes. The first run at a new pin also
clones the tests repository and installs its Playwright, which is a minute
or two, once per pin.

Capability refusals follow gate_require_docker's shape rather than
inventing a new one: a missing capability the rig itself discovers (most
often Docker) is a hard failure that names it, by way of
three-machine-web-ui.sh's own output, and CI_LOCAL_SKIP_E2E=1 is the
out-loud opt-out that ledgers the skip in ci-local.sh so the run ends
INCOMPLETE and cannot be merge evidence. That answers #197's first open
question with this repository's own precedent: Docker is the
higher-consequence capability and it is refuse-by-default with a
ledgered opt-out, so a browser gets the same shape and not a weaker one.

# The port (#672, EPIC I / #662)

Was scripts/e2e/run-tests-repo-gate.sh, 204 lines of bash. That path
still exists and still runs this: it is a four-line exec shim, and it is a
FILE rather than a symlink because scripts/tests/ci-local-gate.test.sh
fabricates a stand-in at that literal path inside a sandbox tree and
writes `exit 3` into it. scripts/ci-local.sh therefore still invokes the
shim rather than this file directly -- calling Python from the gate would
leave that fabricated stub unexecuted and turn six of Group G's
assertions green against a step they no longer reach.

Every refusal below says what it said in bash. The two differences an
operator can see are named where they happen: steps print through
harness.step, which puts a blank line above each one, and a refusal's
"choose the skip out loud" coda follows the details without a blank line
between.
"""

from __future__ import annotations

import base64
import datetime
import gzip
import hashlib
import json
import os
import secrets
import shutil
import signal
import subprocess
import sys
import time
from dataclasses import dataclass
from pathlib import Path
from typing import Any, NoReturn

# scripts/, so `bdtools` is importable from a run started anywhere. The
# entry-point shape harness.py documents; parents[2] of
# scripts/bdtools/e2e/x.py is scripts/.
sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from bdtools import harness
from bdtools.e2e import merge_reports, tests_pin, ui_browser, web_ui_ratchet

PROGRAM = "e2e gate"

# Appended to every refusal this script makes, which is why it is here
# rather than repeated at eleven call sites. `refuse()` below is a wrapper
# around harness.die and deliberately not a second `die`: the taxonomy,
# the prefix and the exit status stay the harness's.
SKIP_CODA = (
    "Fix it, or choose the skip out loud with CI_LOCAL_SKIP_E2E=1. A run that",
    "skips it ends INCOMPLETE and is not merge evidence.",
)


def refuse(message: str, *details: str) -> NoReturn:
    """harness.die, plus the two lines every refusal here ends with."""
    harness.die(message, *details, *SKIP_CODA)


def read_the_pin(root: Path) -> dict[str, str]:
    """The pinned tests repository, or a refusal naming what is wrong.

    The bash read this with `. "$pin_file"`, so an environment variable of
    the same name was visible to `${TESTS_REPO_SHA:-}` underneath it. That
    is gone on purpose and it is the one deliberate narrowing in this
    file: an exported TESTS_REPO_SHA could decide which tests a commit was
    gated against without the pin changing, which is the whole thing the
    pin exists to stop. The pin file is now the only source.
    """
    pin_file = root / tests_pin.PIN_RELATIVE
    if not pin_file.is_file():
        refuse(f"there is no {tests_pin.PIN_RELATIVE}, so this gate does not know which tests to run.")

    values = tests_pin.read_pin(pin_file)
    url = values.get("TESTS_REPO_URL", "")
    sha = values.get("TESTS_REPO_SHA", "")

    if not tests_pin.SHA.match(sha):
        refuse(
            f"{tests_pin.PIN_RELATIVE} does not carry a full 40-character commit sha "
            f"(TESTS_REPO_SHA={sha or 'unset'}).",
            "A short sha or a branch name would let the tests under this gate change without the pin changing,",
            "which is the whole thing the pin exists to stop.",
        )
    if not url:
        refuse(f"{tests_pin.PIN_RELATIVE} does not carry TESTS_REPO_URL.")
    return {"url": url, "sha": sha}



def require_on_main(pin: dict[str, str]) -> None:
    """Refuse a pinned sha that is not on the tests repository's main (#1074).

    This is what catches a hand edit of the pin file that skipped
    bump_tests_pin.py. A branch head runs perfectly well, which is the
    problem: nothing downstream can tell it was never merged.

    A passing check is remembered per sha in a marker next to the checkout
    cache, so the commit hook does not go to the network on every commit
    once a pin has been shown to be on main. A sha on main stays on main,
    so the marker never goes stale. The check is also done BEFORE the tools
    check and the clone, so a bad pin is refused in the first second.
    """
    cache_home = os.environ.get("XDG_CACHE_HOME") or str(Path.home() / ".cache")
    marker = Path(cache_home) / "retnd-tests-gate" / f"{pin['sha']}.on-main"
    if marker.is_file():
        return
    harness.step(f"checking that the pinned tests commit {pin['sha'][:12]} is on main")
    try:
        tests_pin.require_on_main(pin["url"], pin["sha"])
    except harness.Failure as failure:
        refuse(failure.message, *failure.details)
    marker.parent.mkdir(parents=True, exist_ok=True)
    marker.write_text(pin["url"] + "\n", encoding="utf-8")


def require_the_tools() -> None:
    """git, go, node and npm, refused as a FAILURE rather than as a verdict.

    Deliberately not harness.require_tools, which refuses with
    `cannot_run`: that would turn a machine with no Go toolchain into an
    INCOMPLETE the gate ledgers as a skip, and the bash this replaces
    called `die`. A toolchain is not an optional capability here, it is
    the thing every commit needs, and #197's answer was that only the
    browser gets the ledgered opt-out.
    """
    for tool in ("git", "go", "node", "npm"):
        if not harness.have_tool(tool):
            refuse(f"{tool} is not on PATH, and this gate needs it.")


def pinned_checkout(pin: dict[str, str]) -> Path:
    """The pinned tests checkout, cloned once per pin.

    Keyed by sha, so a populated directory is immutable and two concurrent
    gate runs (this machine carries ~50 worktrees of this repository) never
    fight over one working tree. The clone and its npm install both happen in
    a scratch sibling that is renamed into place only once it is complete, so
    a half-finished or interrupted attempt can never be mistaken for a good
    checkout.

    A losing or failed scratch directory is left where it is rather than
    deleted. This path is outside any workspace directory, and leaking one
    directory under a cache is a far cheaper mistake than a recursive delete
    there.
    """
    cache_home = os.environ.get("XDG_CACHE_HOME") or str(Path.home() / ".cache")
    cache_root = Path(cache_home) / "retnd-tests-gate"
    checkout = cache_root / pin["sha"]

    if (checkout / ".complete").is_file():
        return checkout

    harness.step(f"fetching the tests repository at {pin['sha'][:12]}")
    cache_root.mkdir(parents=True, exist_ok=True)
    scratch = cache_root / f"scratch.{os.getpid()}.{int(time.time())}"
    scratch.mkdir(parents=True, exist_ok=True)

    # The bash ran these four in a subshell and guarded the whole subshell
    # with `|| die`. One try around the four is that same guard: any of
    # them failing is one refusal naming the scratch directory, and none
    # of them failing silently. capture=False for the same reason the bash
    # left git's stderr alone: the refusal below says what to do about a
    # failed fetch, and git says what went wrong, and both are needed.
    try:
        harness.sh(["git", "init", "-q", "."], capture=False, cwd=scratch)
        harness.sh(["git", "remote", "add", "origin", pin["url"]], capture=False, cwd=scratch)
        harness.sh(
            ["git", "fetch", "-q", "--depth", "1", "origin", pin["sha"]],
            capture=False,
            cwd=scratch,
        )
        harness.sh(["git", "checkout", "-q", "--detach", "FETCH_HEAD"], capture=False, cwd=scratch)
    except harness.CommandFailed:
        refuse(
            f"could not fetch {pin['sha']} from {pin['url']}.",
            f"Scratch directory left at {scratch} for inspection.",
            "If the sha is on an unpushed branch, push it before pinning it.",
        )

    harness.step("installing the browser suite's dependencies (once per pin)")
    # `npm ci --no-audit --no-fund >/dev/null` in the bash: stdout dropped,
    # stderr live. Captured instead of dropped, and quoted on failure --
    # the refusal used to name the directory and leave the operator to
    # rerun npm by hand to find out why.
    installed = harness.sh(
        ["npm", "ci", "--no-audit", "--no-fund"],
        check=False,
        cwd=scratch / "suites" / "web-ui",
    )
    if installed.returncode != 0:
        refuse(
            f"npm ci failed in the pinned tests checkout at {scratch}/suites/web-ui.",
            *(installed.stderr or "").strip().splitlines()[-10:],
        )

    (scratch / ".complete").write_text("", encoding="utf-8")
    # Losing this race is not an error: the winner published the same sha.
    try:
        os.rename(str(scratch), str(checkout))
    except OSError:
        pass
    if not (checkout / ".complete").is_file():
        refuse(
            f"could not publish the pinned tests checkout to {checkout}.",
            f"Scratch directory left at {scratch}.",
        )
    return checkout


def build_under_test(root: Path) -> dict[str, str]:
    """retnd, built from THIS working tree.

    The tests repository refuses to run against a build that will not say which
    commit it is, so the -ldflags here are load-bearing rather than cosmetic:
    without them the binary reports "commit none" and the identity handshake
    aborts the run. That is the handshake doing its job, not a problem to work
    around.

    Under a pre-commit hook HEAD is the parent commit and the tree carries the
    staged change, so the build genuinely is HEAD plus something. It says so
    with a -dirty suffix, which the handshake tolerates against a clean pin.
    """
    work = root / ".e2e-gate"
    work.mkdir(parents=True, exist_ok=True)
    head_sha = harness.sh_out(["git", "rev-parse", "HEAD"])
    build_commit = head_sha
    # Both `git diff` calls are guarded, as they were in bash, where a
    # bare `!` on them was the only thing keeping `set -e` from ending the
    # run on a tree that simply had changes in it.
    unstaged = harness.sh(["git", "diff", "--quiet", "HEAD"], check=False).returncode
    staged = harness.sh(["git", "diff", "--cached", "--quiet"], check=False).returncode
    if unstaged != 0 or staged != 0:
        build_commit = head_sha + "-dirty"

    harness.step("building retnd from this working tree")
    # The short sha comes out of its own checked call rather than out of a
    # command substitution inside the argument. In bash a failing `$(git
    # rev-parse --short HEAD)` there left the -ldflags with an empty
    # version and built anyway.
    short_sha = harness.sh_out(["git", "rev-parse", "--short", "HEAD"])
    harness.sh(
        [
            "go",
            "build",
            "-ldflags",
            f"-X main.version={short_sha} -X main.commit={build_commit}",
            "-o",
            str(work / "retnd"),
            "./cmd/retnd",
        ],
        capture=False,
        cwd=root / "core",
        env=dict(os.environ, GOWORK="off"),
    )
    return {"binary": str(work / "retnd"), "commit": head_sha}


def smoke_slice(root: Path, checkout: Path, build: dict[str, str]) -> None:
    harness.step("Suite A smoke slice, against that binary")
    harness.sh(
        ["make", "-C", str(checkout), "smoke"],
        capture=False,
        env=dict(
            os.environ,
            RETND_MODE="local",
            RETND_BINARY=build["binary"],
            RETND_COMMIT=build["commit"],
            RETND_SOURCE_DIR=str(root),
        ),
    )


def suite_a_full(root: Path, checkout: Path, build: dict[str, str]) -> None:
    harness.step("Suite A, all of it, against that binary")
    harness.sh(
        ["make", "-C", str(checkout), "suite-a"],
        capture=False,
        env=dict(
            os.environ,
            RETND_MODE="local",
            RETND_BINARY=build["binary"],
            RETND_COMMIT=build["commit"],
            RETND_SOURCE_DIR=str(root),
        ),
    )


SUITE_C_NOT_RUNNABLE = 95
SUITE_C_PREP_FAILED = 96
SUITE_C_STALLED = 98
SUITE_C_CAPPED = 124

SUITE_C_INNER = r"""
set -u
tree=$1 tests=$2
w=/tmp/w
mkdir -p "$w/product/ui" "$w/tests" /tmp/h
tar -C "$tree/ui" --exclude=node_modules --exclude=./shared/dist --exclude=./shared/test-results -cf - . \
  | tar -C "$w/product/ui" -xf - || exit 96
for entry in "$tree"/* "$tree"/.[!.]*; do
  [ -e "$entry" ] || continue
  name=${entry##*/}
  case $name in ui|.git|node_modules) continue ;; esac
  ln -s "$entry" "$w/product/$name"
done
tar -C "$tests" -cf - . | tar -C "$w/tests" -xf - || exit 96
echo "==> suite c: npm ci in a copy of ui/shared, inside the container"
(cd "$w/product/ui/shared" && npm ci --no-audit --no-fund --loglevel=error) || exit 96
echo "==> suite c: npm ci in a copy of suites/equivalence, with the image's @playwright/test"
cd "$w/tests/suites/equivalence" || exit 96
npm ci --no-audit --no-fund --loglevel=error || exit 96
npm i --no-save --no-audit --no-fund --loglevel=error "@playwright/test@$LANE_PW" || exit 96
export RETND_UI_DIR="$w/product/ui/shared" PLAYWRIGHT_JSON_OUTPUT_NAME=/out/playwright-report.json
set -- npx playwright test --reporter=list,json --output /tmp/pw-out
echo "==> suite c: $* (cap ${LANE_CAP}s, stalled after ${LANE_STALL}s without output)"
log=/tmp/suite-c.log
: >"$log"
setsid "$@" >"$log" 2>&1 &
pid=$!
tail -n +1 -F --pid="$pid" "$log" 2>/dev/null &
tailer=$!
started=$(date +%s)
last=-1
idle=0
verdict=""
while kill -0 "$pid" 2>/dev/null; do
  sleep 5
  size=$(stat -c %s "$log")
  if [ "$size" = "$last" ]; then idle=$((idle + 5)); else idle=0; last=$size; fi
  if [ "$idle" -ge "$LANE_STALL" ]; then verdict=stalled; fi
  if [ "$(( $(date +%s) - started ))" -ge "$LANE_CAP" ]; then verdict=capped; fi
  if [ -n "$verdict" ]; then
    sleep 1
    echo "==> suite c: $verdict (${idle}s without output, $(( $(date +%s) - started ))s in). The process table:"
    ps -eo pid,etimes,rss,args | cut -c1-200 | head -n 40
    kill -TERM -- "-$pid" 2>/dev/null
    sleep 10
    kill -KILL -- "-$pid" 2>/dev/null
    wait "$pid" 2>/dev/null
    kill "$tailer" 2>/dev/null
    [ "$verdict" = stalled ] && exit 98
    exit 124
  fi
done
wait "$pid"
status=$?
wait "$tailer" 2>/dev/null
case $status in 126|127) exit 95 ;; esac
exit "$status"
"""


def suite_c_setting(name: str, default: str) -> str:
    raw = os.environ.get(name, "") or default
    if not raw.isdigit() or int(raw) <= 0:
        refuse(f"{name}={raw!r} is not a positive number of seconds.")
    return raw


def suite_c_platform(knob: str = "RETND_SUITE_C_PLATFORM", name: str = "Suite C") -> str:
    platform = os.environ.get(knob, "")
    if platform:
        return platform
    arch = harness.sh(["docker", "info", "--format", "{{.Architecture}}"], check=False).stdout.strip()
    platform = ui_browser.NATIVE.get(arch, "")
    if not platform:
        harness.cannot_run(
            f"cannot name a platform for a daemon that reports architecture {arch!r}.",
            f"Set {knob} (linux/amd64, linux/arm64) to run {name} here.",
        )
    return platform


def suite_c_image(root: Path, platform: str) -> str:
    dockerfile = root / "scripts" / "e2e" / "suite-c.Dockerfile"
    tag = "retnd-suite-c:" + hashlib.sha256(dockerfile.read_bytes()).hexdigest()[:12]
    if harness.sh_ok(["docker", "image", "inspect", tag]):
        return tag
    harness.step(f"building {tag}: the pinned Playwright image with Go, for Suite C")
    built = harness.sh(
        ["docker", "build", "--platform", platform, "-t", tag, "-f", str(dockerfile), str(dockerfile.parent)],
        check=False,
        capture=False,
    )
    if built.returncode != 0:
        harness.cannot_run(f"could not build {tag} from {dockerfile}, so this machine cannot run Suite C.")
    return tag


def suite_c_binaries(root: Path, build: dict[str, str], platform: str) -> Path:
    out = root / ".e2e-gate" / "suite-c" / "bin"
    out.mkdir(parents=True, exist_ok=True)
    short_sha = harness.sh_out(["git", "rev-parse", "--short", "HEAD"])
    for name, module in (("retnd", "core"), ("retnd-web", "apps/generic")):
        harness.sh(
            [
                "go",
                "build",
                "-ldflags",
                f"-X main.version={short_sha} -X main.commit={build['commit']}",
                "-o",
                str(out / name),
                f"./cmd/{name}",
            ],
            capture=False,
            cwd=root / module,
            env=dict(os.environ, GOWORK="off", GOOS="linux", GOARCH=platform.split("/")[-1], CGO_ENABLED="0"),
        )
    return out


def suite_c_tests(root: Path, checkout: Path, pin: dict[str, str]) -> Path:
    stage = root / ".e2e-gate" / "suite-c"
    tests = stage / f"tests-{pin['sha'][:12]}"
    if (tests / ".complete").is_file():
        return tests
    scratch = stage / f"tests-scratch.{os.getpid()}.{int(time.time())}"
    shutil.copytree(checkout, scratch, ignore=shutil.ignore_patterns("node_modules", ".git", ".work", ".complete"))
    (scratch / ".complete").write_text("", encoding="utf-8")
    try:
        os.rename(str(scratch), str(tests))
    except OSError:
        pass
    if not (tests / ".complete").is_file():
        refuse(f"could not publish the Suite C copy of the pinned tests to {tests}.", f"Scratch left at {scratch}.")
    return tests


def suite_c_run(
    root: Path, image: str, platform: str, binaries: Path, tests: Path, artifacts: Path, commit: str
) -> int:
    cap = int(suite_c_setting("RETND_SUITE_C_TIMEOUT", "2700"))
    stall = suite_c_setting("RETND_SUITE_C_STALL", "600")
    cpus = os.environ.get("RETND_SUITE_C_CPUS", "4")
    memory = os.environ.get("RETND_SUITE_C_MEMORY", "6g")
    name = f"retnd-suite-c-{os.getpid()}-{secrets.token_hex(3)}"
    cmd = [
        "docker", "run", "--rm", "--init", "--name", name, "--platform", platform, *harness.run_label(),
        "--user", f"{os.getuid()}:{os.getgid()}",
        "--cpus", cpus, "--memory", memory, "--memory-swap", memory, "--shm-size", "1g", "--pids-limit", "4096",
        "-e", "CI=1", "-e", "HOME=/tmp/h", "-e", "GOPATH=/tmp/go", "-e", "GOCACHE=/tmp/gocache",
        "-e", "GOTOOLCHAIN=local",
        "-e", f"LANE_PW={ui_browser.playwright_version(ui_browser.IMAGE)}",
        "-e", f"LANE_CAP={cap}", "-e", f"LANE_STALL={stall}",
        "-e", "RETND_MODE=local", "-e", f"RETND_BINARY={binaries / 'retnd'}",
        "-e", f"RETND_WEB_BINARY={binaries / 'retnd-web'}", "-e", f"RETND_COMMIT={commit}",
        "-e", f"RETND_SOURCE_DIR={root}",
        "-v", f"{root}:{root}:ro", "-v", f"{artifacts}:/out", "-w", "/tmp",
        image, "bash", "-c", SUITE_C_INNER, "suite-c", str(root), str(tests),
    ]  # fmt: skip
    harness.step(f"Suite C in {image} ({cpus} cpus, {memory}, cap {cap}s, stalled after {stall}s without output)")
    try:
        return harness.sh(cmd, check=False, capture=False, timeout=cap + 900).returncode
    finally:
        harness.sh_ok(["docker", "rm", "-f", name])


def against_main(
    verdict: web_ui_ratchet.Verdict, known: web_ui_ratchet.KnownRed, list_path: Path
) -> web_ui_ratchet.Verdict:
    base_text = harness.sh_out(["git", "show", f"origin/main:{list_path}"], check=False)
    baseline_problems: list[str] = []
    if base_text.strip():
        try:
            baseline_problems = web_ui_ratchet.against_baseline(known, web_ui_ratchet.parse_known_red(base_text))
        except ValueError as bad:
            harness.note(f"main's copy of {list_path} does not parse ({bad}); nothing to ratchet against")
    else:
        harness.note(f"no origin/main copy of {list_path} to ratchet against in this checkout")
    if not baseline_problems:
        return verdict
    return web_ui_ratchet.Verdict(
        (*verdict.problems, *baseline_problems),
        verdict.passed, verdict.failed, verdict.skipped, verdict.listed_failures,
    )


def suite_c(root: Path, checkout: Path, build: dict[str, str], pin: dict[str, str]) -> None:
    list_path = root / web_ui_ratchet.KNOWN_RED_SUITE_C
    if not list_path.is_file():
        refuse(f"{web_ui_ratchet.KNOWN_RED_SUITE_C} is missing, so Suite C has nothing to be judged against.")
    try:
        known = web_ui_ratchet.parse_known_red(list_path.read_text(encoding="utf-8"))
    except ValueError as bad:
        refuse(f"{web_ui_ratchet.KNOWN_RED_SUITE_C} does not parse: {bad}")
    harness.require_docker()
    platform = suite_c_platform()
    image = suite_c_image(root, platform)
    binaries = suite_c_binaries(root, build, platform)
    tests = suite_c_tests(root, checkout, pin)

    artifacts = root / ".e2e-gate" / "suite-c-artifacts"
    artifacts.mkdir(parents=True, exist_ok=True)
    report_path = artifacts / "playwright-report.json"
    report_path.unlink(missing_ok=True)
    lane_path = root / ".e2e-gate" / "suite-c-lane.json"
    lane_path.unlink(missing_ok=True)

    harness.step("Suite C, the UI to CLI equivalence suite, judged against its known-red list")
    status = suite_c_run(root, image, platform, binaries, tests, artifacts, build["commit"])
    if status == SUITE_C_STALLED:
        refuse("Suite C STALLED: no output for its stall window, so it was killed (the process table is above).")
    if status == SUITE_C_CAPPED:
        refuse("Suite C hit its cap and was killed (RETND_SUITE_C_TIMEOUT moves it).")
    if status in (SUITE_C_PREP_FAILED, 125, 126, 127):
        harness.cannot_run(f"the Suite C container could not be prepared or started (exit {status}, see above).")
    if status == SUITE_C_NOT_RUNNABLE:
        refuse("Suite C's Playwright could not be run in its container (exit 126 or 127, see above).")
    if not report_path.is_file():
        harness.cannot_run(f"Suite C left no Playwright report at {report_path}.")
    try:
        parsed = web_ui_ratchet.load_report(report_path)
    except ValueError as bad:
        parsed = None
        harness.note(f"the report at {report_path} is not JSON: {bad}")
    today = datetime.datetime.now(datetime.timezone.utc).date()
    verdict = web_ui_ratchet.judge(
        parsed, known, pin["sha"], today, blocking=(), list_path=web_ui_ratchet.KNOWN_RED_SUITE_C
    )
    verdict = against_main(verdict, known, web_ui_ratchet.KNOWN_RED_SUITE_C)
    lane_path.write_text(
        json.dumps(
            {
                "pin": pin["sha"],
                "passed": verdict.passed,
                "failed": verdict.failed,
                "skipped": verdict.skipped,
                "listed_failures": verdict.listed_failures,
                "known_red_entries": len(known.entries),
                "known_red_cap": known.cap,
                "judged": "ok" if verdict.ok else "refused",
                "problems": list(verdict.problems),
            },
            indent=2,
        )
        + "\n",
        encoding="utf-8",
    )
    harness.note(
        f"Suite C: {verdict.passed} passed, {verdict.failed} failed "
        f"({verdict.listed_failures} listed in {web_ui_ratchet.KNOWN_RED_SUITE_C}), {verdict.skipped} skipped, "
        f"at retnd-tests {pin['sha'][:12]}"
    )
    if not verdict.ok:
        refuse("Suite C does not hold against its known-red list.", *verdict.problems)


@dataclass(frozen=True)
class Lane:
    letter: str
    name: str
    target: str
    timeout: str
    cpus: str
    memory: str
    socket: bool

    @property
    def knob(self) -> str:
        return f"RETND_SUITE_{self.letter.upper()}"


SUITE_W = Lane("w", "Suite W", "suite-w", "1200", "4", "6g", socket=False)
SUITE_D = Lane("d", "Suite D", "suite-d", "1800", "2", "4g", socket=True)
LANES = {lane.letter: lane for lane in (SUITE_W, SUITE_D)}

SUITE_WD_INNER = r"""
set -u
tree=$1 tests=$2
w=/tmp/w
mkdir -p "$w/tests" /tmp/h /out
log=/tmp/lane.log
: >"$log"
leave() {
  cp "$log" "/out/$LANE_TARGET.log" 2>/dev/null
  chown -R "$HOST_UID:$HOST_GID" /out 2>/dev/null
  exit "$1"
}
tar -C "$tests" -cf - . | tar -C "$w/tests" -xf - || leave 96
cd "$w/tests" || leave 96
echo "==> $LANE_TARGET: make $LANE_TARGET (cap ${LANE_CAP}s, stalled after ${LANE_STALL}s without output)"
setsid make "$LANE_TARGET" >"$log" 2>&1 &
pid=$!
tail -n +1 -F --pid="$pid" "$log" 2>/dev/null &
tailer=$!
started=$(date +%s)
last=-1
idle=0
verdict=""
while kill -0 "$pid" 2>/dev/null; do
  sleep 5
  size=$(stat -c %s "$log")
  if [ "$size" = "$last" ]; then idle=$((idle + 5)); else idle=0; last=$size; fi
  if [ "$idle" -ge "$LANE_STALL" ]; then verdict=stalled; fi
  if [ "$(( $(date +%s) - started ))" -ge "$LANE_CAP" ]; then verdict=capped; fi
  if [ -n "$verdict" ]; then
    sleep 1
    echo "==> $LANE_TARGET: $verdict (${idle}s without output, $(( $(date +%s) - started ))s in). The process table:"
    ps -eo pid,etimes,rss,args | cut -c1-200 | head -n 40
    kill -TERM -- "-$pid" 2>/dev/null
    sleep 10
    kill -KILL -- "-$pid" 2>/dev/null
    wait "$pid" 2>/dev/null
    kill "$tailer" 2>/dev/null
    if [ -n "${LANE_SOCKET:-}" ]; then
      docker ps -aq --filter label=retnd-tests.suite=encryption --filter "since=$LANE_NAME" \
        | xargs -r docker rm -f >/dev/null 2>&1
    fi
    [ "$verdict" = stalled ] && leave 98
    leave 124
  fi
done
wait "$pid"
status=$?
wait "$tailer" 2>/dev/null
case $status in 126|127) leave 95 ;; esac
leave "$status"
"""


def suite_wd_image(root: Path, platform: str) -> str:
    dockerfile = root / "scripts" / "e2e" / "suite-wd.Dockerfile"
    tag = "retnd-suite-wd:" + hashlib.sha256(dockerfile.read_bytes()).hexdigest()[:12]
    if harness.sh_ok(["docker", "image", "inspect", tag]):
        return tag
    harness.step(f"building {tag}: Go with the docker client, for Suite W and Suite D")
    built = harness.sh(
        ["docker", "build", "--platform", platform, "-t", tag, "-f", str(dockerfile), str(dockerfile.parent)],
        check=False,
        capture=False,
    )
    if built.returncode != 0:
        harness.cannot_run(f"could not build {tag} from {dockerfile}, so this machine cannot run Suite W or Suite D.")
    return tag


def suite_wd_socket() -> str:
    host = os.environ.get("DOCKER_HOST", "")
    return host[len("unix://") :] if host.startswith("unix://") else "/var/run/docker.sock"


def suite_wd_run(
    lane: Lane, root: Path, image: str, platform: str, binaries: Path, tests: Path, artifacts: Path, commit: str
) -> int:
    cap = int(suite_c_setting(f"{lane.knob}_TIMEOUT", lane.timeout))
    stall = suite_c_setting(f"{lane.knob}_STALL", "600")
    cpus = os.environ.get(f"{lane.knob}_CPUS", "") or lane.cpus
    memory = os.environ.get(f"{lane.knob}_MEMORY", "") or lane.memory
    name = f"retnd-{lane.target}-{os.getpid()}-{secrets.token_hex(3)}"
    user = ["--user", "0:0"] if lane.socket else ["--user", f"{os.getuid()}:{os.getgid()}"]
    socket_flags = (
        [
            "--network",
            "host",
            "-v",
            f"{suite_wd_socket()}:/var/run/docker.sock",
            "-e",
            "LANE_SOCKET=1",
            "-e",
            f"LANE_NAME={name}",
        ]
        if lane.socket
        else []
    )
    cmd = [
        "docker", "run", "--rm", "--init", "--name", name, "--platform", platform, *user, *harness.run_label(),
        "--cpus", cpus, "--memory", memory, "--memory-swap", memory, "--pids-limit", "4096",
        "-e", "CI=1", "-e", "HOME=/tmp/h", "-e", "GOPATH=/tmp/go", "-e", "GOCACHE=/tmp/gocache",
        "-e", "GOTOOLCHAIN=local", "-e", "GOFLAGS=-v", "-e", "XDG_CACHE_HOME=/tmp/h/.cache",
        "-e", f"HOST_UID={os.getuid()}", "-e", f"HOST_GID={os.getgid()}",
        "-e", f"LANE_TARGET={lane.target}", "-e", f"LANE_CAP={cap}", "-e", f"LANE_STALL={stall}",
        "-e", "RETND_MODE=local", "-e", f"RETND_BINARY={binaries / 'retnd'}",
        "-e", f"RETND_WEB_BINARY={binaries / 'retnd-web'}", "-e", f"RETND_COMMIT={commit}",
        "-e", f"RETND_SOURCE_DIR={root}",
        *socket_flags,
        "-v", f"{root}:{root}:ro", "-v", f"{artifacts}:/out", "-w", "/tmp",
        image, "bash", "-c", SUITE_WD_INNER, lane.target, str(root), str(tests),
    ]  # fmt: skip
    harness.step(f"{lane.name} in {image} ({cpus} cpus, {memory}, cap {cap}s, stalled after {stall}s without output)")
    ended = False
    try:
        status = harness.sh(cmd, check=False, capture=False, timeout=cap + 900).returncode
        ended = True
        return status
    finally:
        if lane.socket and not ended:
            left = harness.sh(
                ["docker", "ps", "-aq", "--filter", "label=retnd-tests.suite=encryption", "--filter", f"since={name}"],
                check=False,
            ).stdout.split()
            if left:
                harness.note(f"{lane.name} was stopped from outside, so I remove the {len(left)} S3 servers it left")
                harness.sh_ok(["docker", "rm", "-f", *left])
        harness.sh_ok(["docker", "rm", "-f", name])


def suite_lane(lane: Lane, root: Path, checkout: Path, build: dict[str, str], pin: dict[str, str]) -> None:
    harness.require_docker()
    platform = suite_c_platform(f"{lane.knob}_PLATFORM", lane.name)
    image = suite_wd_image(root, platform)
    binaries = suite_c_binaries(root, build, platform)
    tests = suite_c_tests(root, checkout, pin)

    artifacts = root / ".e2e-gate" / f"{lane.target}-artifacts"
    artifacts.mkdir(parents=True, exist_ok=True)
    lane_path = root / ".e2e-gate" / f"{lane.target}-lane.json"
    lane_path.unlink(missing_ok=True)

    harness.step(f"{lane.name}, retnd-tests' make {lane.target}, every case has to pass")
    status = suite_wd_run(lane, root, image, platform, binaries, tests, artifacts, build["commit"])
    if status == SUITE_C_STALLED:
        refuse(f"{lane.name} STALLED: no output for its stall window, so it was killed (the process table is above).")
    if status == SUITE_C_CAPPED:
        refuse(f"{lane.name} hit its cap and was killed ({lane.knob}_TIMEOUT moves it).")
    if status in (SUITE_C_PREP_FAILED, 125, 126, 127, SUITE_C_NOT_RUNNABLE):
        harness.cannot_run(f"the {lane.name} container could not be prepared or started (exit {status}, see above).")
    verdict = {"pin": pin["sha"], "suite": lane.target, "exit": status, "judged": "ok" if status == 0 else "refused"}
    lane_path.write_text(json.dumps(verdict, indent=2) + "\n", encoding="utf-8")
    if status != 0:
        refuse(f"{lane.name} is red: make {lane.target} exited {status} at retnd-tests {pin['sha'][:12]}.")
    harness.note(f"{lane.name}: green at retnd-tests {pin['sha'][:12]}")


def record_id_baseline(web_ui: Path, destination: Path) -> None:
    destination.parent.mkdir(parents=True, exist_ok=True)
    destination.unlink(missing_ok=True)
    listing = destination.parent / "web-ui-list.json"
    listing.unlink(missing_ok=True)
    listed = harness.sh(
        ["npm", "run", "--silent", "e2e:list", "--", "--reporter=json"],
        check=False,
        cwd=web_ui,
        env=dict(os.environ, PLAYWRIGHT_JSON_OUTPUT_NAME=str(listing)),
    )
    ids = None
    reason = f"the suite's e2e:list exited {listed.returncode}"
    if listed.returncode == 0:
        reason = "its list is not a Playwright report"
        try:
            ids = web_ui_ratchet.case_ids(json.loads(listing.read_text(encoding="utf-8")))
        except (OSError, ValueError) as unreadable:
            reason = f"its list was unreadable: {unreadable}"
    listing.unlink(missing_ok=True)
    if ids is None:
        harness.note(f"no case-id baseline this run: {reason}")
        return
    destination.write_text("".join(f"{case}\n" for case in ids), encoding="utf-8")
    harness.note(f"{len(ids)} case ids listed into {destination}")


def read_known_red(root: Path) -> web_ui_ratchet.KnownRed:
    list_path = root / web_ui_ratchet.KNOWN_RED
    if not list_path.is_file():
        refuse(f"{web_ui_ratchet.KNOWN_RED} is missing, so the browser lane has nothing to judge against.")
    try:
        return web_ui_ratchet.parse_known_red(list_path.read_text(encoding="utf-8"))
    except ValueError as bad:
        refuse(f"{web_ui_ratchet.KNOWN_RED} does not parse: {bad}")


def run_rig(root: Path, web_ui: Path, files: tuple[str, ...]) -> Path:
    artifacts = root / ".e2e-gate" / "web-ui-artifacts"
    artifacts.mkdir(parents=True, exist_ok=True)
    report_path = artifacts / "playwright-report.json"
    report_path.unlink(missing_ok=True)
    (root / ".e2e-gate" / "web-ui-lane.json").unlink(missing_ok=True)
    blob_path = artifacts / "blob-report"
    for stale in blob_path.glob("*.zip"):
        stale.unlink()

    harness.step(
        "Suite B browser suite, against a real deployment built from this working tree, over the wire"
        + (f", {len(files)} files" if files else "")
    )
    rig = root / "scripts" / "e2e" / "three-machine-web-ui.sh"
    rig_status = 0
    try:
        harness.sh(
            [
                "bash", str(rig), "--suite", str(web_ui), "--artifacts", str(artifacts), "--",
                "--reporter=list,json,blob", *files,
            ],
            capture=False,
        )
    except harness.CommandFailed as failed:
        rig_status = failed.status
        if failed.status == 3:
            harness.cannot_run(
                "three-machine-web-ui.sh could not perform the proof on this machine (exit 3).",
                "Its own output above names the missing capability, most likely Docker.",
            )
    if blob_path.is_dir():
        harness.note(f"playwright blob report: {blob_path}")
    else:
        harness.note(f"no playwright blob report at {blob_path}")
    if not report_path.is_file():
        harness.cannot_run(
            f"the browser lane left no Playwright report at {report_path} (the rig exited {rig_status}).",
            "A run with nothing to judge is a run that did not happen, so this gate ends INCOMPLETE "
            "rather than ok or failed.",
        )
    return report_path


def judge_browser_report(
    root: Path, report_path: Path, known: web_ui_ratchet.KnownRed, pin: dict[str, str]
) -> None:
    lane_path = root / ".e2e-gate" / "web-ui-lane.json"
    try:
        parsed = web_ui_ratchet.load_report(report_path)
    except ValueError as bad:
        parsed = None
        harness.note(f"the report at {report_path} is not JSON: {bad}")
    today = datetime.datetime.now(datetime.timezone.utc).date()
    verdict = web_ui_ratchet.judge(parsed, known, pin["sha"], today)
    verdict = against_main(verdict, known, web_ui_ratchet.KNOWN_RED)
    lane_path.parent.mkdir(parents=True, exist_ok=True)
    lane_path.write_text(
        json.dumps(
            {
                "pin": pin["sha"],
                "passed": verdict.passed,
                "failed": verdict.failed,
                "skipped": verdict.skipped,
                "listed_failures": verdict.listed_failures,
                "known_red_entries": len(known.entries),
                "known_red_cap": known.cap,
                "judged": "ok" if verdict.ok else "refused",
                "problems": list(verdict.problems),
            },
            indent=2,
        )
        + "\n",
        encoding="utf-8",
    )
    harness.note(
        f"browser lane: {verdict.passed} passed, {verdict.failed} failed "
        f"({verdict.listed_failures} listed in {web_ui_ratchet.KNOWN_RED}), "
        f"{verdict.skipped} skipped, at retnd-tests {pin['sha'][:12]}"
    )
    if not verdict.ok:
        refuse("the browser lane does not hold against the known-red ratchet.", *verdict.problems)


def browser_half(root: Path, checkout: Path, pin: dict[str, str]) -> None:
    web_ui = checkout / "suites" / "web-ui"
    harness.step("the browser suite's own unit tests")
    harness.sh(["npm", "run", "--silent", "unit"], capture=False, cwd=web_ui)
    known = read_known_red(root)
    record_id_baseline(web_ui, root / ".e2e-gate" / "web-ui-ids.txt")
    report_path = run_rig(root, web_ui, ())
    judge_browser_report(root, report_path, known, pin)


def fresh_first_run_half(root: Path, checkout: Path) -> None:
    """The first-run specs (*.1049.spec.ts), against a rig nobody configured.

    They guard themselves with `needs(isFresh(...))`, so on the seeded rig
    above they skip, and a skip looks like a pass (retnd#1049). This runs
    them where they can run, through three-machine-web-ui.sh --fresh, and
    fails on the report rather than the exit status: any skipped case, no
    case at all, or no report is a failure.
    """
    from bdtools.e2e import first_run_report  # local, so the import block stays untouched

    web_ui = checkout / "suites" / "web-ui"
    if not any((web_ui / "e2e").glob("*" + first_run_report.SPEC_SUFFIX)):
        refuse(
            f"the pinned tests checkout has no *{first_run_report.SPEC_SUFFIX} specs.",
            "The first-run cases are what this step runs, so a pin that predates them gates nothing.",
            "Move the pin to a retnd-tests commit that carries them.",
        )
    artifacts = root / ".e2e-gate" / "fresh-artifacts"
    artifacts.mkdir(parents=True, exist_ok=True)
    report_path = artifacts / "playwright-report.json"
    report_path.unlink(missing_ok=True)

    harness.step("first-run specs, against a fresh rig (no backup set): none may skip")
    rig = root / "scripts" / "e2e" / "three-machine-web-ui.sh"
    try:
        harness.sh(
            [
                "bash", str(rig), "--fresh", "--break-engine", "--suite", str(web_ui),
                "--artifacts", str(artifacts), "--",
                first_run_report.SPEC_FILTER, "--reporter=list,json",
            ],
            capture=False,
        )
    except harness.CommandFailed as failed:
        if failed.status == 3:
            refuse("three-machine-web-ui.sh --fresh could not perform the proof on this machine (exit 3).")
        raise
    if not report_path.is_file():
        refuse(f"the fresh rig run left no Playwright report at {report_path}.")
    problems = first_run_report.judge(first_run_report.load(report_path))
    if problems:
        refuse("the first-run specs did not all run and pass against the fresh rig.", *problems)


ROOMY_AVAILABLE_KB = 12 * 1024 * 1024
ROOMY_CPUS = 8


def room_for_two_rigs(meminfo: str, cpus: int) -> bool:
    for line in meminfo.splitlines():
        if line.startswith("MemAvailable:"):
            try:
                return int(line.split()[1]) >= ROOMY_AVAILABLE_KB and cpus >= ROOMY_CPUS
            except (IndexError, ValueError):
                return False
    return False


def rigs_in_parallel() -> bool:
    mode = os.environ.get("RETND_E2E_RIGS", "auto")
    if mode not in ("auto", "serial", "parallel"):
        refuse(f"RETND_E2E_RIGS={mode} is not one of auto, serial or parallel.")
    if mode != "auto":
        return mode == "parallel"
    try:
        meminfo = Path("/proc/meminfo").read_text(encoding="utf-8")
    except OSError:
        meminfo = ""
    return room_for_two_rigs(meminfo, os.cpu_count() or 1)


def start_fresh_rig(root: Path) -> tuple[subprocess.Popen[bytes], Path]:
    work = root / ".e2e-gate"
    work.mkdir(parents=True, exist_ok=True)
    log = work / "fresh-rig.log"
    run_id = f"fresh-{os.getpid()}-{secrets.token_hex(3)}"
    harness.note(f"the fresh rig starts now as {run_id}, beside the browser half, and logs to {log}")
    with log.open("wb") as sink:
        child = subprocess.Popen(
            [sys.executable, str(Path(__file__).resolve()), "--fresh-only"],
            cwd=root,
            env={**os.environ, "E2E_RUN_ID": run_id},
            stdout=sink,
            stderr=subprocess.STDOUT,
            start_new_session=True,
        )
    return child, log


def finish_fresh_rig(child: subprocess.Popen[bytes], log: Path) -> None:
    harness.step("the fresh rig, started beside the browser half, said:")
    status = child.wait()
    print(log.read_text(encoding="utf-8", errors="replace"), flush=True)
    if status != 0:
        refuse(f"the fresh rig run exited {status}; its whole log is above.")


def stop_fresh_rig(child: subprocess.Popen[bytes]) -> None:
    try:
        os.killpg(child.pid, signal.SIGTERM)
    except ProcessLookupError:
        return
    try:
        child.wait(timeout=120)
    except subprocess.TimeoutExpired:
        pass
    deadline = time.monotonic() + 120
    while time.monotonic() < deadline:
        try:
            os.killpg(child.pid, 0)
        except ProcessLookupError:
            return
        time.sleep(1)
    harness.note(f"the fresh rig (process group {child.pid}) did not stop within two minutes of being asked to")


WORKFLOW_FILES = (
    "workflow-run.spec.ts",
    "workflow-recovery.spec.ts",
    "workflow-terminal.spec.ts",
    "workflow-config.spec.ts",
)
SHARDS = ("rig-workflow", "rig-rest", "rig-fresh", "suite-a-full", "suite-c")
SHARD_REPORT_BEGIN = "==> e2e-shard-report: begin"
SHARD_REPORT_END = "==> e2e-shard-report: end"


def browser_files(web_ui: Path, shard: str) -> tuple[str, ...]:
    specs = sorted(path.name for path in (web_ui / "e2e").glob("*.spec.ts"))
    missing = [name for name in WORKFLOW_FILES if name not in specs]
    if missing:
        refuse(
            "the pinned tests checkout has no " + ", ".join(missing),
            "so the Suite B split has nothing to hold on to.",
        )
    if shard == "rig-workflow":
        return WORKFLOW_FILES
    return tuple(name for name in specs if name not in WORKFLOW_FILES)


def emit_shard_report(shard: str, root: Path, pin: dict[str, str], report_path: Path) -> None:
    written = harness.sh_out(["git", "write-tree"])
    tree = harness.sh_out(["bash", str(root / "scripts" / "release" / "gate-tree.sh"), written])
    try:
        report = web_ui_ratchet.load_report(report_path)
    except ValueError as bad:
        harness.cannot_run(f"the report at {report_path} is not JSON: {bad}")
    if not isinstance(report, dict):
        harness.cannot_run(f"the report at {report_path} is not a Playwright JSON report.")
    result = {"shard": shard, "tree": tree, "pin": pin["sha"], "report": merge_reports.condense(report)}
    packed = base64.b64encode(gzip.compress(json.dumps(result).encode("utf-8"))).decode("ascii")
    print(SHARD_REPORT_BEGIN, packed, SHARD_REPORT_END, sep="\n", flush=True)


def shard_body(root: Path, shard: str) -> int:
    pin = read_the_pin(root)
    require_on_main(pin)
    require_the_tools()
    checkout = pinned_checkout(pin)
    web_ui = checkout / "suites" / "web-ui"
    if shard == "rig-fresh":
        fresh_first_run_half(root, checkout)
    elif shard in ("rig-workflow", "rig-rest"):
        if shard == "rig-rest":
            harness.step("the browser suite's own unit tests")
            harness.sh(["npm", "run", "--silent", "unit"], capture=False, cwd=web_ui)
        report_path = run_rig(root, web_ui, browser_files(web_ui, shard))
        emit_shard_report(shard, root, pin, report_path)
    else:
        build = build_under_test(root)
        if shard == "suite-a-full":
            suite_a_full(root, checkout, build)
        else:
            suite_c(root, checkout, build, pin)
    return harness.EXIT_OK


def judge_merged(root: Path, report_path: Path) -> int:
    pin = read_the_pin(root)
    judge_browser_report(root, report_path, read_known_red(root), pin)
    return harness.EXIT_OK


def body(root: Path, fresh_only: bool = False, full: bool = False, suites: tuple[str, ...] = ()) -> int:
    pin = read_the_pin(root)
    require_on_main(pin)
    require_the_tools()
    checkout = pinned_checkout(pin)
    if fresh_only:
        fresh_first_run_half(root, checkout)
        return harness.EXIT_OK
    build = build_under_test(root)
    if suites:
        for letter in suites:
            suite_lane(LANES[letter], root, checkout, build, pin)
        return harness.EXIT_OK
    if full:
        suite_a_full(root, checkout, build)
    else:
        smoke_slice(root, checkout, build)
    if rigs_in_parallel():
        child, log = start_fresh_rig(root)
        try:
            browser_half(root, checkout, pin)
            finish_fresh_rig(child, log)
        except BaseException:
            stop_fresh_rig(child)
            raise
    else:
        browser_half(root, checkout, pin)
        fresh_first_run_half(root, checkout)
    if full:
        suite_c(root, checkout, build, pin)
        suite_lane(SUITE_W, root, checkout, build, pin)
        suite_lane(SUITE_D, root, checkout, build, pin)
    return harness.EXIT_OK


def parse_args(extra: list[str]) -> dict[str, Any] | None:
    if extra == []:
        return {}
    if extra == ["--fresh-only"]:
        return {"fresh_only": True}
    if extra == ["--full"]:
        return {"full": True}
    wanted = {"--suite-" + lane.letter: lane.letter for lane in LANES.values()}
    if extra and len(set(extra)) == len(extra) and all(arg in wanted for arg in extra):
        return {"suites": tuple(letter for letter in LANES if letter in {wanted[arg] for arg in extra})}
    return None


def main() -> int:
    harness.set_program(PROGRAM, step_clock=True)
    harness.install_signal_handlers()
    extra = sys.argv[1:]
    root = Path.cwd() if extra[:1] == ["--judge-merged"] else harness.repo_root(Path(__file__))
    os.chdir(root)
    if len(extra) == 2 and extra[0] == "--shard" and extra[1] in SHARDS:
        return harness.finish(lambda: shard_body(root, extra[1]))
    if len(extra) == 2 and extra[0] == "--judge-merged":
        return harness.finish(lambda: judge_merged(root, Path(extra[1])))
    options = parse_args(extra)
    if options is None:
        shards = "|".join(SHARDS)
        print(
            "usage: run-tests-repo-gate.sh [--fresh-only | --full | --suite-w | --suite-d | "
            f"--shard <{shards}> | --judge-merged <report.json>]",
            file=sys.stderr,
        )
        return harness.EXIT_USAGE
    if extra == ["--fresh-only"]:
        signal.signal(signal.SIGTERM, lambda _signum, _frame: None)
    return harness.finish(lambda: body(root, **options))


if __name__ == "__main__":
    sys.exit(main())


# PORTED-CHECK HAZARD NOTE
#
# Every `set -e`, `pipefail`, `trap`, subshell status and `$(...)` in
# scripts/e2e/run-tests-repo-gate.sh, one row each. The rule is
# harness.py's: a port can silently convert a check into one that cannot
# fail, and a check that cannot fail is worse than a deleted one because
# nothing says it stopped watching.
#
# the pin file exists, carries a 40-character sha, and carries a URL
#   hazard in bash:   a missing, short or branch-named pin lets the tests
#                     under this gate change without the pin changing.
#   hazard in python: STILL EXISTS. Three separate refusals over data read
#                     from the file; nothing about the port makes the file
#                     correct.
#   held by:          read_the_pin's three `refuse` calls, and
#                     scripts/tests/ci-local-gate.test.sh G5/G6, which
#                     scan the real pin and a deliberately bad copy.
#
# the pin is read rather than executed
#   hazard in bash:   `. "$pin_file"` runs the pin as shell, and leaves an
#                     exported TESTS_REPO_SHA visible to the `${...:-}`
#                     defaults underneath it, so the environment could
#                     decide which tests a commit was gated against.
#   hazard in python: GONE, replaced by tests_pin.read_pin, which matches
#                     KEY=VALUE and ignores everything else. The narrowing
#                     is deliberate and is named in read_the_pin's
#                     docstring.
#   held by:          tests_pin.read_pin being the only reader; an
#                     environment variable now cannot reach the sha at
#                     all, so there is no path left to watch.
#
# the pinned sha is on the tests repository's main (#1074, new in the port)
#   hazard in bash:   ABSENT. The bash fetched whatever sha it was given, so
#                     a branch head such as c75e4dd ran green and landed.
#   hazard in python: STILL EXISTS: a require_on_main that returns without
#                     looking would leave the pin unguarded and every run green.
#   held by:          scripts/bdtools/tests/pin_on_main.py, which plants
#                     exactly that no-op and asserts the suite notices.
#
# git, go, node and npm are on PATH
#   hazard in bash:   a machine missing one of them fails somewhere deep
#                     instead of in the first second.
#   hazard in python: STILL EXISTS, and the VERDICT is the hazard here:
#                     harness.require_tools refuses with `cannot_run`,
#                     which ci-local.sh ledgers as INCOMPLETE. Using it
#                     would have turned a missing Go toolchain into a
#                     ledgered skip.
#   held by:          require_the_tools calling `refuse` (harness.die,
#                     exit 1) and saying in its docstring why the
#                     harness's own helper is the wrong one here.
#
# the pinned checkout is complete before it is used
#   hazard in bash:   an interrupted clone or npm install leaves a
#                     directory that looks like a checkout; the `.complete`
#                     marker plus publish-by-rename is what stops that.
#   hazard in python: STILL EXISTS. Same two-phase scheme, same marker.
#   held by:          pinned_checkout's `.complete` test on entry, the
#                     rename, and the refusal if `.complete` is absent
#                     after it.
#
# a failed clone refuses rather than continuing
#   hazard in bash:   `( cd ...; git init; git fetch; ... ) || die` -- the
#                     subshell's status is the last command's, so a failed
#                     `git init` would have been masked by a later
#                     success. It could not happen in that order, but the
#                     shape is the hazard.
#   hazard in python: STILL EXISTS as a raised CommandFailed on the FIRST
#                     failing call, which is stricter than the subshell
#                     was: no later success can mask an earlier failure.
#   held by:          the four `harness.sh(check=True)` calls inside one
#                     `try`, and `refuse` in the handler.
#
# npm ci's failure is not mistaken for success
#   hazard in bash:   `npm ci ... >/dev/null || die` dropped stdout and
#                     guarded the status.
#   hazard in python: STILL EXISTS: check=False and an explicit
#                     `.returncode` read, which is the explicit form of
#                     the same guard.
#   held by:          pinned_checkout's returncode branch, which now also
#                     quotes npm's last ten stderr lines.
#
# the publish race is tolerated, and only the race
#   hazard in bash:   `mv "$scratch" "$checkout" 2>/dev/null || true`
#                     swallows every failure, not just a lost race.
#   hazard in python: STILL EXISTS: `except OSError: pass` swallows the
#                     same set.
#   held by:          the `.complete` check immediately after it, which is
#                     what makes the swallow safe: a lost race leaves the
#                     winner's marker in place and anything else has no
#                     marker at all.
#
# the build under test is THIS working tree, stamped with its own commit
#   hazard in bash:   `$(git rev-parse --short HEAD)` sat inside the
#                     -ldflags argument, where `set -e` does not reach: a
#                     failing rev-parse left an EMPTY version and built
#                     anyway, and an empty version is exactly the "commit
#                     none" the tests repository's handshake aborts on --
#                     except that only main.commit is checked, so the
#                     empty one would have gone unnoticed.
#   hazard in python: GONE, replaced by a checked `harness.sh_out` on its
#                     own line: an unguarded failure raises CommandFailed
#                     and ends the run before `go build` is reached.
#   held by:          build_under_test's two sh_out calls (check defaults
#                     to True) and finish() translating CommandFailed.
#
# the -dirty suffix survives a tree with changes in it
#   hazard in bash:   `! git diff --quiet HEAD` -- an unguarded `git diff`
#                     under `set -e` would have ended the run on any dirty
#                     tree, which is every pre-commit run.
#   hazard in python: STILL EXISTS in the sense that matters: the two
#                     calls are check=False and their statuses are READ,
#                     so a tree with changes still produces `-dirty`
#                     rather than an exception.
#   held by:          build_under_test's two check=False calls and the
#                     `!= 0` branch; measured after the port by building
#                     in a dirty tree and reading `retnd version`.
#
# a red suite refuses the commit
#   hazard in bash:   `make -C ... smoke` and `npm run e2e` were
#                     unguarded, so `set -e` made their status the
#                     script's.
#   hazard in python: STILL EXISTS. harness.sh(check=True) raises
#                     CommandFailed and finish() returns the command's own
#                     status, which is the deliberate restoration of
#                     `set -e`. Proven red-able after the port with a
#                     stand-in `go` on PATH exiting 7: the gate exits 7.
#   held by:          finish()'s CommandFailed branch, and
#                     scripts/tests/ci-local-gate.test.sh G4, which
#                     replaces the shim with a failing one and requires
#                     'ci-local: FAILED (browser e2e + CLI smoke'.
#
# a subprocess's own exit 3 does not become the gate's INCOMPLETE
#   hazard in bash:   THE hazard in this file, and it was live. `make
#                     smoke`, `npm run e2e` or the CLI under them exiting
#                     3 (#551: another process is already serving this
#                     deployment) propagated through `set -e` as the
#                     script's status, and 3 is exactly what
#                     scripts/lib/ci-local-gate.sh means by INCOMPLETE.
#                     .husky/pre-commit tolerates an INCOMPLETE run out
#                     loud, so a red suite would have been allowed to
#                     commit as a run that could not look.
#   hazard in python: GONE, replaced by finish()'s translation: a 3
#                     arriving from a command becomes 1 under "A command
#                     exited 3", and only harness.cannot_run reaches 3.
#   held by:          harness.finish, and after the port a stand-in `go`
#                     exiting 3, which makes this gate exit 1.
#
# #687: the browser suite is a real deployment now, not this process's
# own Vite dev server, so the free-port probe, the RETND_UI_DIR node_modules
# preflight and the host-Chromium probe above them are gone rather than
# ported: nothing here binds a port, starts a dev server or launches a
# browser on THIS machine any more, so there was nothing left in any of
# the three to translate. What replaced them is one new hazard.
#
# three-machine-web-ui.sh's own exit 3 does not become this gate's
# INCOMPLETE
#   hazard in bash:   the rig's `finish()` translates its internal
#                     EXIT_CANNOT_RUN into exit 3, the same number
#                     scripts/lib/ci-local-gate.sh reads as INCOMPLETE,
#                     and the old bash gate ran it under `set -e`: an
#                     unguarded 3 would have propagated as this script's
#                     own status and been ledgered as a skip rather than
#                     reported as the failure a "cannot run" verdict
#                     borrowed from a subprocess actually is.
#   hazard in python: the same shape, one level up: harness.sh(check=True)
#                     raises CommandFailed on the rig's exit 3 exactly as
#                     it would on any other nonzero, and finish()'s own
#                     rule (see the row above) reports an untranslated 3
#                     as a generic "exited 3" failure -- true, but naming
#                     nothing an operator could fix.
#   held by:          browser_half's own try/except CommandFailed,
#                     which catches status == 3 before it reaches
#                     finish() and turns it into a named refusal quoting
#                     the rig's own output; proven by requiring
#                     `three-machine-web-ui.sh could not perform the
#                     proof` on this machine and a plain exit 1, not 3
#                     nor the generic message, and re-verified after this
#                     port by two full runs against real Docker on this
#                     machine, both `191 passed, 69 skipped, 8 expected
#                     failures, exit 0`.
#
# pipefail
#   hazard in bash:   `set -o pipefail` was on, so a pipeline's first
#                     stage could not be masked by its last.
#   hazard in python: not applicable: this script has no pipeline. Nothing
#                     was carried across because there was nothing to
#                     carry, and no call here builds one with shell=True.
#   held by:          harness.sh taking an argv list and never a shell
#                     string, so a pipeline cannot be introduced without
#                     writing one on purpose.
#
# trap
#   hazard in bash:   there was none. This script creates one thing that
#                     outlives it, .e2e-gate/, which is gitignored on
#                     purpose (see .gitignore) and reused rather than
#                     cleaned.
#   hazard in python: not applicable. finish() is called with no teardown,
#                     which is the same decision written down.
#   held by:          the .gitignore entry naming this script.
