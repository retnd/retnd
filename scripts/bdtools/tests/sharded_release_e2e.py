#!/usr/bin/env python3
# ruff: noqa: E501
from __future__ import annotations

import ast
import datetime
import importlib
import json
import os
import shutil
import subprocess
import sys
import tempfile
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
E2E_DRIVERS = SCRIPTS / "bdtools" / "e2e"
THREE_MACHINE = SCRIPTS / "e2e" / "three-machine-web-ui.sh"
SHARDS = [
    "rig-workflow", "rig-rest", "rig-fresh", "two-machine", "core-machines", "suite-a-full", "suite-c", "suite-w", "suite-d",
]
RIG_HOSTS = ["mars", "nas"]


def report(name: str, passed: int, failed: int = 0, skipped: int = 0) -> dict[str, Any]:
    return {
        "stats": {"expected": passed, "unexpected": failed, "skipped": skipped},
        "suites": [{"title": name, "file": name, "specs": []}],
    }


STUB_RUNNER = r"""#!/usr/bin/env bash
shard="$1"; shift
host=auto
[ "${1:-}" = "--host" ] && host="$2"
d="$STUB_DIR"
echo "$shard $host start" >>"$d/calls"
mode="$(cat "$d/mode-$shard" 2>/dev/null || echo ok)"
sleep "${STUB_SLEEP:-0}"
echo "==> toolchain: go go1.27.0 linux/amd64"
echo "$shard $host end" >>"$d/calls"
case "$mode" in
  ok) echo "==> ci-local: ok (shard $shard)"; exit 0 ;;
  fail) echo "==> ci-local: FAILED (shard $shard)"; exit 1 ;;
  down-once)
    if [ -e "$d/seen-$shard" ]; then echo "==> ci-local: ok (shard $shard)"; exit 0; fi
    : >"$d/seen-$shard"
    case "$host" in mars) target=devshell@192.168.0.100 ;; *) target=rom@192.168.0.10 ;; esac
    : >"$d/down-$target"
    echo "==> ci-local: INCOMPLETE (shard $shard). stand-in: the host went away"; exit 3 ;;
esac
exit 2
"""

STAND_INS = {
    "ssh": 't="${@: -2:1}"\n[ -e "$STUB_DIR/down-$t" ] && { echo "ssh: connect to host $t: No route to host" >&2; exit 255; }\nexec bash -c "${@: -1}"\n',
    "docker": 'echo "DOCKER_HOST=${DOCKER_HOST:-} docker $*" >>"$STUB_DIR/seq"\necho 29.0.0\n',
    "uptime": 'echo " 10:00:00 up 3 days,  2 users,  load average: 0.50, 1.00, 1.00"\n',
    "df": 'echo "Filesystem 1024-blocks Used Available Capacity Mounted on"\necho "/dev/x 999999999 1 99999999 1% $2"\n',
}

FAKE_DH = """#!/usr/bin/env bash
echo "$*" >>"$STUB_DIR/dh-calls"
case "$1 ${3:-} ${4:-}" in
  "d ps -aq") printf '%s\\n' ${STUB_LEFTOVERS:-}; exit 0 ;;
  "d network ls") printf '%s\\n' ${STUB_LEFTOVER_NETS:-}; exit 0 ;;
  "d rm -f"|"d network rm") exit 0 ;;
esac
case "$1" in d) echo "17179869184 8 true true true" ;; esac
"""

FAKE_CI_DOCKER = r"""#!/usr/bin/env bash
echo "args=$* mem=$CI_DOCKER_MEMORY cpus=$CI_DOCKER_CPUS run=${RETND_RUN_ID:-}" >>"$STUB_DIR/ci-calls"
echo "ci-docker $*" >>"$STUB_DIR/seq"
cmd="${@: -1}"
shard="${cmd##* }"
case "$cmd" in
  *"ci-local.sh --shard "*) shard="${cmd##*--shard }"; mode="${STUB_MODE:-$(cat "$STUB_DIR/mode-$shard" 2>/dev/null || echo ok)}" ;;
  *) mode="${STUB_MODE:-$(cat "$STUB_DIR/mode-$shard" 2>/dev/null || echo ok)}" ;;
esac
echo "==> toolchain: go go1.27.0 linux/amd64"
echo "stand-in container for $shard"
case "$mode" in
  silent) exec sleep 300 ;;
  ticking) while :; do echo tick; sleep 1; done ;;
  fail) exit 1 ;;
  incomplete) exit 3 ;;
  ci-docker-died) echo "ci-docker: could not read the docker socket's group from inside the toolchain image"; exit 2 ;;
  noblock) exit 0 ;;
esac
case "$shard" in
  rig-workflow|rig-rest)
    tree="$(bash scripts/release/gate-tree.sh "$(git write-tree)")"
    [ "$mode" != wrongtree ] || tree=ffffffffffffffffffffffffffffffffffffffff
    python3 - "$STUB_DIR/report-$shard.json" "$shard" "$tree" "$STUB_PIN" <<'PY'
import base64, gzip, json, sys
report = json.load(open(sys.argv[1]))
packed = base64.b64encode(gzip.compress(json.dumps({"shard": sys.argv[2], "tree": sys.argv[3], "pin": sys.argv[4], "report": report}).encode())).decode()
print("==> e2e-shard-report: begin", packed, "==> e2e-shard-report: end", sep="\n")
PY
    ;;
  two-machine|core-docker) echo "==> ci-local: ok (shard $shard)" ;;
  --suite-w|--suite-d) echo "stand-in lane for $shard" ;;
esac
exit 0
"""


def stand_in_bin(root: Path) -> Path:
    bin_dir = root / "bin"
    bin_dir.mkdir(parents=True, exist_ok=True)
    for name, body in STAND_INS.items():
        (bin_dir / name).write_text("#!/usr/bin/env bash\n" + body, encoding="utf-8")
        (bin_dir / name).chmod(0o755)
    return bin_dir


def executable(path: Path, text: str) -> Path:
    path.write_text(text, encoding="utf-8")
    path.chmod(0o755)
    return path


def scheduler_run(root: Path, name: str, extra: list[str], stub: Path, out: Path, runner: Path, env: dict[str, str]) -> tuple[str, int]:
    worktree = root / name / "wt"
    worktree.mkdir(parents=True, exist_ok=True)
    argv = [sys.executable, str(GATE_SHARDS), "run", "--unsigned", "--manifest", str(MANIFEST), "--manifest-sha", "m1",
            "--dir", str(out), "--gate-tree", "tree1", "--head", "h1", "--worktree", str(worktree), "--runner", str(runner), *extra]
    full = dict(os.environ, STUB_DIR=str(stub), **env)
    full["PATH"] = f"{stand_in_bin(root)}:{full.get('PATH', '')}"
    return testkit.run(argv, env=full, timeout=300)


def records(out: Path) -> list[Path]:
    return [p for p in out.glob("*.json") if not p.name.endswith((".attempts.json", ".shard.json"))]


def overlap(calls: list[str], shards: set[str] | None = None) -> int:
    now = most = 0
    for call in calls:
        shard, _host, what = call.split()
        if shards is not None and shard not in shards:
            continue
        now += 1 if what == "start" else -1
        most = max(most, now)
    return most


def scheduler_cases(suite: testkit.Suite, root: Path) -> None:
    exclusive = {"rig-workflow", "rig-rest", "rig-fresh", "two-machine", "core-machines"}

    def fresh(name: str) -> tuple[Path, Path, Path]:
        stub, out = root / name / "stub", root / name / "out"
        stub.mkdir(parents=True)
        out.mkdir(parents=True)
        return stub, out, executable(root / name / "runner.sh", STUB_RUNNER)

    stub, out, runner = fresh("drained")
    text, status = scheduler_run(root, "drained", ["--drain", "nas", "--jobs", "4"], stub, out, runner, {"STUB_SLEEP": "0.3"})
    calls = (stub / "calls").read_text().splitlines()
    hosts = {c.split()[1] for c in calls}
    suite.check(status == 0 and hosts == {"mars"} and len(records(out)) == 9,
                "H with the NAS drained the scheduler runs all nine shards on mars and records each unsigned",
                "H a drained NAS run did not put all nine shards on mars", text)
    suite.check(overlap(calls, exclusive) == 1 and overlap(calls) >= 2,
                "H on one host at most one exclusive shard runs at a time, and a light shard runs beside it",
                "H exclusive shards overlapped on one host, or nothing ran beside them", str(calls))
    record = json.loads((out / "rig-rest.json").read_text())
    suite.check(record["schema"] == "retnd.release-e2e.shard/1" and record["result"] == "ok" and record["host"] == "mars"
                and "signature" not in record,
                "H a shard's record names its schema, tree, host and result, and carries no signature",
                "H a shard's record is not the unsigned release e2e record", str(record))

    stub, out, runner = fresh("spread")
    text, status = scheduler_run(root, "spread", ["--jobs", "4"], stub, out, runner, {"STUB_SLEEP": "0.3"})
    spread = {c.split()[1] for c in (stub / "calls").read_text().splitlines()}
    suite.check(status == 0 and spread == {"mars", "nas"},
                "H with both hosts the exclusive shards spread over mars and the NAS",
                "H the shards did not use both hosts", text)

    stub, out, runner = fresh("failover")
    (stub / "mode-rig-rest").write_text("down-once\n")
    text, status = scheduler_run(root, "failover", ["--only", "rig-rest", "--place", "rig-rest=mars,nas"], stub, out, runner, {})
    rest = [c for c in (stub / "calls").read_text().splitlines() if c.startswith("rig-rest ") and c.endswith(" start")]
    record = json.loads((out / "rig-rest.json").read_text()) if (out / "rig-rest.json").is_file() else {}
    suite.check(status == 4 and [c.split()[1] for c in rest] == ["mars", "nas"] and record.get("host") == "nas"
                and "host mars drained" in text,
                "I a shard INCOMPLETE on a host that then fails its probe moves to the NAS, and its attempt on mars stays in the record",
                "I the shard did not move off the host that went away", text)

    stub, out, runner = fresh("rerun")
    (stub / "mode-suite-c").write_text("fail\n")
    text, status = scheduler_run(root, "rerun", ["--drain", "nas"], stub, out, runner, {})
    suite.check(status == 1 and "NOT RECORDED" in text and not (out / "suite-c.json").is_file() and len(records(out)) == 8,
                "J a failed shard fails the run and the eight others stay recorded",
                "J a failed shard did not leave the others recorded", text)
    (stub / "mode-suite-c").write_text("ok\n")
    (stub / "calls").unlink()
    text, status = scheduler_run(root, "rerun", ["--drain", "nas"], stub, out, runner, {})
    again = {c.split()[0] for c in (stub / "calls").read_text().splitlines()}
    suite.check(status == 0 and again == {"suite-c"},
                "J rerunning the same command runs the failed shard alone and reuses the eight recorded ones",
                "J the rerun did not reuse the recorded shards", text + str(again))
    log = out / "rig-rest.log"
    log.write_text(log.read_text() + "edited\n")
    (stub / "calls").unlink()
    text, status = scheduler_run(root, "rerun", ["--drain", "nas"], stub, out, runner, {})
    again = {c.split()[0] for c in (stub / "calls").read_text().splitlines()}
    suite.check(status == 0 and again == {"rig-rest"},
                "J a shard whose log was edited after it was recorded runs again",
                "J an edited log was reused", text + str(again))
    (stub / "calls").unlink()
    text, status = scheduler_run(root, "rerun", ["--drain", "nas", "--gate-tree", "tree2"], stub, out, runner, {})
    again = {c.split()[0] for c in (stub / "calls").read_text().splitlines()} if (stub / "calls").is_file() else set()
    suite.check(status == 0 and again == set(SHARDS),
                "J a record made for another tree is never reused: every shard runs again for the new one",
                "J a shard recorded for one tree was reused for another", text + str(again))


def merge_cases(suite: testkit.Suite, root: Path) -> None:
    merge_cli = SCRIPTS / "bdtools" / "e2e" / "merge_reports.py"
    work = root / "merge"
    work.mkdir()
    web_ui = importlib.import_module("bdtools.e2e.web_ui_ratchet")

    def result(name: str, tree: str, pin: str, files: list[str]) -> str:
        path = work / f"{name}.json"
        suites = [{"title": f, "file": f, "specs": [{"title": "a", "file": f, "tests": [
            {"projectName": "", "status": "expected", "results": [{"attachments": ["x" * 1000]}]}]}]} for f in files]
        path.write_text(json.dumps({"shard": name, "tree": tree, "pin": pin,
                                    "report": {"stats": {"expected": len(files), "unexpected": 0, "skipped": 0}, "suites": suites}}))
        return f"{name}={path}"

    def merge_run(*shards: str) -> tuple[str, int]:
        return testkit.run([sys.executable, str(merge_cli), "--out", str(work / "merged.json"), *shards], timeout=60)

    text, status = merge_run(result("a", "t", "p", ["x.spec.ts"]), result("b", "t", "p", ["y.spec.ts"]))
    merged = json.loads((work / "merged.json").read_text()) if (work / "merged.json").is_file() else {}
    cases = web_ui.cases(merged) or []
    suite.check(status == 0 and merged.get("stats", {}).get("expected") == 2 and len(cases) == 2,
                "F the merge command writes one report the ratchet's own reader reads, with every case in it",
                "F the merge command did not write a readable merged report", text)
    (work / "merged.json").unlink()
    text, status = merge_run(result("a", "t", "p", ["x.spec.ts"]), f"b={work / 'no-such.json'}")
    suite.check(status == 3 and not (work / "merged.json").exists() and "INCOMPLETE" in text,
                "F a shard whose result is missing makes the merge exit 3 and writes no report",
                "F a missing shard result did not end the merge INCOMPLETE", text)
    text, status = merge_run(result("a", "t1", "p", ["x.spec.ts"]), result("b", "t2", "p", ["y.spec.ts"]))
    suite.check(status == 2 and "different trees" in text, "F shards from different trees exit 2", "F different trees were merged", text)
    text, status = merge_run(result("a", "t", "p1", ["x.spec.ts"]), result("b", "t", "p2", ["y.spec.ts"]))
    suite.check(status == 2 and "pins" in text, "F shards at different pins exit 2", "F different pins were merged", text)
    text, status = merge_run(result("a", "t", "p", ["x.spec.ts"]), result("b", "t", "p", ["x.spec.ts"]))
    suite.check(status == 2 and "twice" in text, "F a file that two shards both ran is refused, so no case counts twice", "F a file counted twice", text)
    text, status = testkit.run([sys.executable, str(merge_cli), "--out", str(work / "merged.json"), "--tree", "other",
                                result("a", "t", "p", ["x.spec.ts"])], timeout=60)
    suite.check(status == 2, "F a merge asked for one tree refuses a shard that ran another", "F a merge ignored the tree it was asked for", text)


def runner_cases(suite: testkit.Suite, root: Path) -> None:
    work = root / "runner"
    stub, out, tree = work / "stub", work / "out", work / "tree"
    for d in (stub, out, tree):
        d.mkdir(parents=True)
    dh = executable(work / "dh.sh", FAKE_DH)
    ci = executable(work / "ci-docker.sh", FAKE_CI_DOCKER)
    git = ["git", "-c", "user.name=t", "-c", "user.email=t@example.com"]
    subprocess.run([*git, "init", "-q", str(tree)], check=True)
    (tree / "file").write_text("x\n")
    (tree / "scripts" / "release").mkdir(parents=True)
    shutil.copy2(SCRIPTS / "release" / "gate-tree.sh", tree / "scripts" / "release" / "gate-tree.sh")
    subprocess.run([*git, "-C", str(tree), "add", "-A"], check=True)
    subprocess.run([*git, "-C", str(tree), "commit", "-q", "-m", "x"], check=True)
    block_report = {"stats": {"expected": 1, "unexpected": 0, "skipped": 0}, "suites": []}

    def shard(name: str, *extra: str, mode: str = "ok", env: dict[str, str] | None = None, cwd: Path = tree) -> tuple[str, int]:
        full = dict(os.environ, STUB_DIR=str(stub), STUB_MODE=mode, STUB_PIN="p", DH_SH=str(dh), CI_DOCKER_SH=str(ci), RETND_E2E_POLL_S="1",
                    RETND_E2E_GRACE_S="1", RETND_E2E_OUT=str(out), **(env or {}))
        full["PATH"] = f"{stand_in_bin(root)}:{full.get('PATH', '')}"
        return testkit.run(["bash", str(RUNNER), name, *extra], env=full, cwd=cwd, timeout=120)

    for name in ("rig-workflow", "rig-rest"):
        (stub / f"report-{name}.json").write_text(json.dumps(block_report))

    text, status = shard("rig-rest")
    kept = out / "rig-rest.shard.json"
    held: dict[str, Any] = json.loads(kept.read_text()) if kept.is_file() else {}
    suite.check(status == 0 and text.rstrip().endswith("==> ci-local: ok (shard rig-rest)") and held.get("host") == "mars"
                and held.get("shard") == "rig-rest" and bool(held.get("tree")) and held.get("pin") == "p",
                "E a rig shard's report block is taken out of its log into the shard result, with the host, the tree and the pin",
                "E the runner did not keep a rig shard's report", text)
    suite.check("e2e-shard-report" not in text and "H4sI" not in text,
                "E the report block never reaches the log the scheduler hashes",
                "E the report block leaked into the log", text[-400:])
    suite.check("memory 6553m, no swap, cpus 4" in text and "--host devshell@192.168.0.100 --keep-on-failure .e2e-gate --deps" in (stub / "ci-calls").read_text(),
                "E an exclusive shard gets 40 percent of the host's memory and half its CPUs, and goes through ci-docker.sh --host with --keep-on-failure",
                "E the fence or the ci-docker.sh call is not what the plan says", text)

    text, status = shard("suite-a-full")
    suite.check(status == 0 and "memory 4096m, no swap, cpus 2" in text,
                "E a light shard gets the small fence", "E the light fence is wrong", text)
    text, status = shard("rig-fresh", "--host", "nas")
    suite.check(status == 0 and "--host rom@192.168.0.10" in (stub / "ci-calls").read_text(),
                "E --host nas goes to the NAS's ssh target", "E --host nas did not reach the NAS", text)

    text, status = shard("rig-workflow", env={"RETND_E2E_TREE": "ffff"})
    suite.check(status == 3 and "INCOMPLETE (shard rig-workflow)" in text and not (out / "rig-workflow.shard.json").is_file(),
                "E a rig shard that ran another tree than the one asked for is INCOMPLETE and keeps no report",
                "E a shard from another tree was accepted", text)
    text, status = shard("rig-workflow", mode="noblock")
    suite.check(status == 3 and "INCOMPLETE" in text and not (out / "rig-workflow.shard.json").is_file(),
                "E a rig shard that exits 0 without a report is INCOMPLETE, never ok",
                "E a rig shard without a report counted as ok", text)
    text, status = shard("rig-workflow", mode="fail")
    suite.check(status == 1 and text.rstrip().endswith("==> ci-local: FAILED (shard rig-workflow)"),
                "E a shard that exits 1 ends FAILED with exit 1", "E a failing shard was not FAILED", text)
    text, status = shard("suite-a-full", mode="ci-docker-died")
    suite.check(status == 3 and "ci-docker.sh itself stopped before the shard could run" in text and "FAILED" not in text,
                "E ci-docker.sh dying on its own (the toolchain image gone mid-run) is INCOMPLETE, not a red shard",
                "E a ci-docker.sh failure was reported as a failed shard", text)
    text, status = shard("rig-fresh", mode="incomplete")
    suite.check(status == 3 and "INCOMPLETE (shard rig-fresh)" in text,
                "E a shard that exits 3 ends INCOMPLETE", "E exit 3 was not INCOMPLETE", text)
    text, status = shard("suite-w")
    suite.check(status == 0 and "--suite-w" in (stub / "ci-calls").read_text() and "memory 4096m" in text,
                "E suite-w and suite-d run the lane flags U3 added, as light shards",
                "E suite-w did not run through its lane flag", text)
    text, status = shard("suite-d", env={"RETND_E2E_STALL_S": "100"})
    suite.check(status == 0 and "cap 3000 s" in text,
                "E a lane shard's hard cap stays above the lane's own cap, so the lane's own cleanup runs first",
                "E the suite-d cap is under its own lane's cap", text)
    text, status = shard("two-machine")
    suite.check(status == 0 and text.rstrip().endswith("==> ci-local: ok (shard two-machine)"),
                "E two-machine runs the gate's own two-machine shard and ends ok on its verdict",
                "E the two-machine shard did not end ok", text)
    (stub / "ci-calls").write_text("")
    text, status = shard("core-machines")
    calls = (stub / "ci-calls").read_text()
    warm = "go test -race -count=1 -run '^$' ./tests/crashmatrix/... ./tests/sftpintegration/... ./tests/sshexecintegration/... ./tests/miniointegration/... ./tests/conformance/... ./tests/machinegate/... ./tests/containerhooks/... ./tests/logpipeline/..."
    suite.check(status == 0 and warm in calls and calls.index(warm) < calls.index("ci-local.sh --shard core-docker"),
                "E core-machines compiles its race test packages before the gate's own step, so a cold cache cannot spend the gate's 45 second first window",
                "E core-machines went straight to the gate step, so a cold cache stalls it", calls)
    text, status = shard("core-machines", mode="noblock")
    suite.check(status == 3 and "without ==> ci-local: ok (shard core-docker)" in text,
                "E core-machines needs the gate's core-docker verdict, and exit 0 without it is INCOMPLETE",
                "E core-machines passed without its verdict", text)

    text, status = shard("rig-fresh", mode="silent", env={"RETND_E2E_STALL_S": "2"})
    suite.check(status == 3 and "==> stall watchdog: STALLED: rig-fresh (no output for" in text,
                "E a shard that prints nothing for the stall window is stopped and named STALLED, INCOMPLETE, not retried",
                "E the stall watchdog did not stop a silent shard", text)
    text, status = shard("rig-fresh", mode="ticking", env={"RETND_E2E_CAP_S": "3", "RETND_E2E_STALL_S": "100"})
    suite.check(status == 3 and "==> stall watchdog: STALLED: rig-fresh (past 3s)" in text,
                "E a shard that keeps printing is still stopped at its hard cap",
                "E the hard cap did not stop a busy shard", text)

    for leftovers in ("dh-calls", "ci-calls"):
        (stub / leftovers).write_text("")
    text, status = shard("rig-rest")
    run_ids = [line.rsplit("run=", 1)[-1] for line in (stub / "ci-calls").read_text().splitlines() if "run=" in line]
    dh_calls = (stub / "dh-calls").read_text()
    suite.check(status == 0 and len(run_ids) == 1 and run_ids[0].startswith("e2e-rig-rest-")
                and f"d mars ps -aq --filter label=retnd.run={run_ids[0]}" in dh_calls
                and f"d mars network ls -q --filter label=retnd.run={run_ids[0]}" in dh_calls,
                "K a shard hands ci-docker.sh its own run id and, when it ends ok, asks the host for what still carries it",
                "K the runner gave no run id, or did not look for its leftovers on an ok exit", text + dh_calls + str(run_ids))
    for mode, env in (("silent", {"RETND_E2E_STALL_S": "2"}), ("fail", {})):
        (stub / "dh-calls").write_text("")
        text, status = shard("rig-fresh", mode=mode, env={"STUB_LEFTOVERS": "c1 c2", "STUB_LEFTOVER_NETS": "n1", **env})
        dh_calls = (stub / "dh-calls").read_text()
        suite.check(status in (1, 3) and "d mars rm -f c1 c2" in dh_calls and "d mars network rm n1" in dh_calls
                    and "removed 2 container(s) and 1 network(s)" in text,
                    f"K a shard that ends {mode} removes every container and network its run left on the host, by label",
                    f"K a {mode} shard left its run's containers or networks behind", text[-600:] + dh_calls)
    (stub / "dh-calls").write_text("")
    full = dict(os.environ, STUB_DIR=str(stub), STUB_MODE="ticking", STUB_PIN="p", DH_SH=str(dh), CI_DOCKER_SH=str(ci), RETND_E2E_POLL_S="1",
                RETND_E2E_GRACE_S="1", RETND_E2E_OUT=str(out), STUB_LEFTOVERS="c7", RETND_E2E_STALL_S="100")
    full["PATH"] = f"{stand_in_bin(root)}:{full.get('PATH', '')}"
    proc = subprocess.Popen(["bash", str(RUNNER), "rig-fresh"], env=full, cwd=tree, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    for _ in range(100):
        if "stand-in container" in (stub / "seq").read_text() if (stub / "seq").is_file() else False:
            break
        subprocess.run(["sleep", "0.1"], check=False)
    subprocess.run(["sleep", "1"], check=False)
    proc.terminate()
    try:
        term_text, _ = proc.communicate(timeout=60)
    except subprocess.TimeoutExpired:
        proc.kill()
        term_text, _ = proc.communicate()
    dh_calls = (stub / "dh-calls").read_text()
    suite.check(proc.returncode == 3 and "d mars rm -f c7" in dh_calls and "INCOMPLETE" in term_text,
                "K a shard stopped with TERM is INCOMPLETE and still removes what its run left on the host",
                "K a TERM left the run's containers behind", term_text[-600:] + dh_calls)

    text, status = shard("no-such-shard")
    suite.check(status == 2 and "usage" in text.lower(), "E an unknown shard is refused with a usage line", "E an unknown shard was not refused", text)
    for refused in ("mac", "mercury"):
        text, status = shard("rig-rest", "--host", refused)
        suite.check(status == 2, f"E --host {refused} is refused", f"E --host {refused} was accepted", text)
    (tree / "stray").write_text("x\n")
    text, status = shard("rig-rest")
    suite.check(status == 3 and "dirty" in text, "E a dirty tree is INCOMPLETE before anything ships", "E a dirty tree shipped", text)
    (tree / "stray").unlink()


def sandbox_cases(suite: testkit.Suite, root: Path) -> None:
    pin = "9699ec5118a0d7748e988346192be37c7bbb5ec7"
    stub = root / "sandbox-stub"
    stub.mkdir()
    work = root / "sandbox"
    shutil.copytree(SCRIPTS / "bdtools", work / "scripts" / "bdtools", ignore=shutil.ignore_patterns("__pycache__", "tests", "selftest"))
    for rel in ("release-e2e.sh", "release-e2e/lib.sh", "release/gate-tree.sh", "release/e2e-shards.txt", "release/e2e-hosts.txt",
                "release/run-e2e-shard.sh"):
        target = work / "scripts" / rel
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(SCRIPTS / rel, target)
    (work / "scripts" / "e2e").mkdir(parents=True, exist_ok=True)
    (work / "scripts" / "e2e" / "tests-repo.pin").write_text(f"TESTS_REPO_URL=https://example.com/t.git\nTESTS_REPO_SHA={pin}\n")
    (work / "scripts" / "e2e" / "known-red.txt").write_text(f"pin={pin}\ncap=0\nskips=95\nfloor=200\n")
    (work / ".gitignore").write_text(".e2e-gate/\n__pycache__/\n")
    git = ["git", "-c", "user.name=t", "-c", "user.email=t@example.com", "-C", str(work)]
    subprocess.run([*git, "init", "-q", "-b", "main"], check=True)
    subprocess.run([*git, "add", "-A"], check=True)
    subprocess.run([*git, "commit", "-q", "-m", "x"], check=True)
    dh = executable(root / "sandbox-dh.sh", FAKE_DH)
    ci = executable(root / "sandbox-ci-docker.sh", FAKE_CI_DOCKER)

    def report(files: dict[str, int], failing: str = "") -> dict[str, Any]:
        suites: list[dict[str, Any]] = []
        for name, count in files.items():
            tests = [{"projectName": "", "status": "expected"} for _ in range(count)]
            suites.append({"title": name, "file": name, "specs": [{"title": f"case {i}", "file": name, "tests": [t]} for i, t in enumerate(tests)]})
        if failing:
            suites[0]["specs"][0]["tests"][0]["status"] = "unexpected"
        total = sum(files.values())
        return {"stats": {"expected": total - (1 if failing else 0), "unexpected": 1 if failing else 0, "skipped": 0}, "suites": suites}

    def reports(failing: str = "") -> None:
        (stub / "report-rig-workflow.json").write_text(json.dumps(report({"workflow-recovery.spec.ts": 3, "workflow-run.spec.ts": 5}, failing)))
        (stub / "report-rig-rest.json").write_text(json.dumps(report({"safety-invariants.spec.ts": 4, "other.spec.ts": 200})))

    def run(*extra: str, modes: dict[str, str] | None = None) -> tuple[str, int]:
        for old in stub.glob("mode-*"):
            old.unlink()
        for name, mode in (modes or {}).items():
            (stub / f"mode-{name}").write_text(mode + "\n")
        full = dict(os.environ, STUB_DIR=str(stub), STUB_PIN=pin, DH_SH=str(dh), CI_DOCKER_SH=str(ci), RETND_E2E_POLL_S="1",
                    PYTHONDONTWRITEBYTECODE="1")
        full["PATH"] = f"{stand_in_bin(root)}:{full.get('PATH', '')}"
        return testkit.run(["bash", "scripts/release-e2e.sh", "--sharded", *extra], env=full, cwd=work, timeout=300)

    def stamps() -> list[Path]:
        return sorted((work / ".git" / "release-e2e").glob("*.stamp"))

    reports()
    text, status = run("--drain", "nas", "--jobs", "4")
    stamp = stamps()[0].read_text() if stamps() else ""
    warmed = (stub / "ci-calls").read_text().splitlines() if (stub / "ci-calls").is_file() else []
    suite.check(bool(warmed) and "--host devshell@192.168.0.100 --deps mem=" in warmed[0]
                and not any("rom@192.168.0.10" in call for call in warmed),
                "G the dependency volumes are warmed once on each host in use before the first shard starts, and not on a drained host",
                "G the sharded run did not warm the dependency volumes first", "\n".join(warmed[:3]))
    suite.check(status == 0 and "host=mars\n" in stamp and "status=green" in stamp and "command=bash scripts/e2e/run-tests-repo-gate.sh --full" in stamp,
                "G the sharded run merges the Suite B shards, judges them once, and writes the stamp the release already reads, host=mars",
                "G the sharded run did not stamp green on mars", text[-1500:])
    suite.check("browser lane: 212 passed, 0 failed" in text,
                "G the ratchet judged the one merged report: every case of both rig shards in one verdict",
                "G the ratchet did not judge the merged report", text[-1500:])
    seq = (stub / "seq").read_text().splitlines() if (stub / "seq").is_file() else []
    swept = [i for i, line in enumerate(seq) if line.startswith("DOCKER_HOST=ssh://devshell@192.168.0.100 docker ps -a")]
    warm_at = [i for i, line in enumerate(seq) if line.startswith("ci-docker --host devshell@192.168.0.100 --deps")]
    suite.check(bool(swept) and bool(warm_at) and swept[0] < warm_at[0] and not any("rom@192.168.0.10" in line for line in seq),
                "G a sharded run sweeps each host in use for labelled leftovers before it warms it, and leaves a drained host alone",
                "G the sharded run did not sweep the host first, or touched the drained NAS", "\n".join(seq[:8]))
    held = next((work / ".git" / "release-e2e" / "shards").glob("*/rig-rest.shard.json"), None)
    if held is not None:
        held.write_text(held.read_text() + " ")
    for stale in stamps():
        stale.unlink()
    (stub / "ci-calls").write_text("")
    text, status = run("--drain", "nas", "--jobs", "4")
    rerun = [line for line in (stub / "ci-calls").read_text().splitlines() if "--deps bash -c" in line]
    suite.check(held is not None and status == 0 and len(rerun) == 1 and "--shard rig-rest" in rerun[0],
                "G a rig shard whose kept report was edited after it was recorded runs again, and only that one",
                "G an edited rig report was reused for the merge", text[-600:] + "\n".join(rerun))
    for stale in stamps():
        stale.unlink()
    shutil.rmtree(work / ".git" / "release-e2e" / "shards")

    text, status = run("--jobs", "4")
    stamp = stamps()[0].read_text() if stamps() else ""
    suite.check(status == 0 and "host=mars+nas\n" in stamp
                and any("--host rom@192.168.0.10 --deps" in call for call in (stub / "ci-calls").read_text().splitlines()),
                "G with both hosts taking part the stamp says host=mars+nas",
                "G the stamp did not name both hosts", text[-1500:])
    for stale in stamps():
        stale.unlink()
    shutil.rmtree(work / ".git" / "release-e2e" / "shards")

    for label, modes, want in (
        ("a rig shard with no report", {"rig-rest": "noblock"}, 3),
        ("a rig shard from another tree", {"rig-rest": "wrongtree"}, 3),
        ("a red shard", {"suite-c": "fail"}, 1),
    ):
        text, status = run("--drain", "nas", "--jobs", "4", modes=modes)
        suite.check(status == want and not stamps(), f"G {label}: exit {want} and no stamp", f"G {label} still stamped or exited {status}", text[-1500:])
        shutil.rmtree(work / ".git" / "release-e2e" / "shards")

    for refused in (["--runner", "/bin/true"], ["--manifest", "scripts/release/e2e-shards.txt"], ["--dir", "/tmp/x"],
                    ["--gate-tree", "f" * 40], ["--hosts-table", "scripts/release/e2e-hosts.txt"], ["--head", "x"],
                    ["--worktree", "/tmp"], ["--manifest-sha", "x"], ["--key", "/tmp/k"], ["--signers", "/tmp/s"], ["--man", "x"],
                    ["--runner=/bin/true"]):
        if (stub / "ci-calls").is_file():
            (stub / "ci-calls").unlink()
        text, status = run("--drain", "nas", *refused)
        suite.check(status == 2 and not stamps() and not (stub / "ci-calls").is_file(),
                    f"G --sharded refuses {refused[0].split('=')[0]}, which would change what runs or what is recorded, before anything ships",
                    f"G --sharded let {refused[0]} through to the scheduler", text[-600:])
    if (stub / "seq").is_file():
        (stub / "seq").unlink()
    text, status = run("--drain=nas", "--jobs=4")
    seq_text = (stub / "seq").read_text() if (stub / "seq").is_file() else ""
    suite.check(status == 0 and bool(stamps()) and "rom@192.168.0.10" not in seq_text,
                "G --drain=nas in the one-word form drains the NAS for the sweep and the warm-up too",
                "G --drain=nas still swept or warmed the NAS", text[-600:] + seq_text[-600:])
    for stale in stamps():
        stale.unlink()
    shutil.rmtree(work / ".git" / "release-e2e" / "shards")

    reports(failing="workflow-recovery.spec.ts")
    text, status = run("--drain", "nas", "--jobs", "4")
    suite.check(status != 0 and not stamps() and "BLOCKING FAILURE" in text,
                "G a failing case in a blocking file of one shard refuses the merged run, and nothing is stamped",
                "G the ratchet did not hold on the merged report", text[-1500:])


SWEEP = SCRIPTS / "bdtools" / "release" / "sweep_leftovers.py"

FAKE_SWEEP_DOCKER = r"""#!/usr/bin/env python3
import json, os, sys
state = json.load(open(os.environ["SWEEP_STATE"]))
log = open(os.environ["SWEEP_LOG"], "a")
log.write(" ".join(sys.argv[1:]) + "\n")
args = sys.argv[1:]
if os.environ.get("SWEEP_DOWN"):
    sys.exit(1)
def labelled(objs, flt):
    key, _, value = flt.partition("=")
    return [o for o in objs if key in o["labels"] and (not value or o["labels"][key] == value)]
if args[:2] == ["ps", "-aq"]:
    print("\n".join(o["id"] for o in labelled(state["containers"], args[3][len("label="):])))
elif args[:1] == ["inspect"]:
    print(json.dumps([{"Id": o["id"], "Name": "/" + o["id"], "Created": o["created"], "State": {"Status": o["state"]},
                       "Config": {"Labels": o["labels"]}} for o in state["containers"] if o["id"] in args[1:]]))
elif args[:3] == ["network", "ls", "-q"]:
    print("\n".join(o["id"] for o in labelled(state["networks"], args[4][len("label="):])))
elif args[:2] == ["network", "inspect"]:
    print(json.dumps([{"Id": o["id"], "Name": o["id"], "Created": o["created"], "Labels": o["labels"],
                       "Containers": {c: {} for c in o.get("attached", [])}} for o in state["networks"] if o["id"] in args[2:]]))
"""


STAND_IN_DOCKER = r"""#!/usr/bin/env bash
echo "docker $*" >>"$STUB_DIR/docker-calls"
case "$*" in
  *"cat /keys/id_ed25519.pub"*) echo "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA retnd e2e" ;;
  version*) echo linux/amd64 ;;
esac
exit 0
"""


def creates_docker_object(node: ast.List) -> bool:
    words = [e.value if isinstance(e, ast.Constant) and isinstance(e.value, str) else None for e in node.elts[:3]]
    if len(words) < 2 or words[0] != "docker":
        return False
    return words[1] in ("run", "create") or (words[1] == "network" and len(words) > 2 and words[2] == "create")


def carries_run_label(node: ast.List) -> bool:
    for element in node.elts:
        if isinstance(element, ast.Starred) and isinstance(element.value, ast.Call):
            func = element.value.func
            if isinstance(func, ast.Attribute) and func.attr == "run_label":
                return True
    return False


def three_machine_calls(root: Path, name: str, env: dict[str, str]) -> tuple[list[str], str]:
    work = root / name
    stub = work / "stub"
    (work / "tmp").mkdir(parents=True)
    stub.mkdir()
    bin_dir = work / "bin"
    bin_dir.mkdir()
    executable(bin_dir / "docker", STAND_IN_DOCKER)
    full = {k: v for k, v in os.environ.items() if k != "RETND_RUN_ID"}
    full.update(STUB_DIR=str(stub), TMPDIR=str(work / "tmp"), PATH=f"{bin_dir}:{full.get('PATH', '')}", **env)
    text, _status = testkit.run(["bash", str(THREE_MACHINE), "--fresh"], env=full, timeout=120, cwd=REPO)
    calls = (stub / "docker-calls").read_text().splitlines() if (stub / "docker-calls").is_file() else []
    return [c for c in calls if c.startswith(("docker run ", "docker create ", "docker network create "))], text


def label_cases(suite: testkit.Suite, root: Path) -> None:
    from bdtools import harness

    run_label = getattr(harness, "run_label", None)
    previous = os.environ.pop("RETND_RUN_ID", None)
    try:
        bare = run_label() if run_label else None
        os.environ["RETND_RUN_ID"] = "e2e-rig-rest-77-1797700000"
        labelled = run_label() if run_label else None
    finally:
        os.environ.pop("RETND_RUN_ID", None)
        if previous is not None:
            os.environ["RETND_RUN_ID"] = previous
    suite.check(bare == [] and labelled == ["--label", "retnd.run=e2e-rig-rest-77-1797700000"],
                "L harness.run_label() is the run label argument when the gate handed down RETND_RUN_ID, and nothing when it did not",
                "L harness.run_label() does not give the run label for RETND_RUN_ID", f"{bare!r} {labelled!r}")

    unlabelled = []
    for path in sorted(E2E_DRIVERS.glob("*.py")):
        for node in ast.walk(ast.parse(path.read_text(encoding="utf-8"))):
            if isinstance(node, ast.List) and creates_docker_object(node) and not carries_run_label(node):
                unlabelled.append(f"{path.name}:{node.lineno}")
    suite.check(not unlabelled,
                "L every container and network a Python e2e driver creates carries the run label (rig, two-machine, Suites C/W/D, ui-browser, machine tier)",
                "L a Python e2e driver creates a container or network without the run label", ", ".join(unlabelled))

    calls, text = three_machine_calls(root, "label-on", {"RETND_RUN_ID": "e2e-stand-in-7"})
    missing = [c[:120] for c in calls if "--label retnd.run=e2e-stand-in-7" not in c]
    suite.check(len(calls) >= 8 and not missing,
                f"L the three-machine rig labels all {len(calls)} containers and networks it creates, up to where the stand-in docker stops it",
                "L the three-machine rig created a container or network without the run label", "\n".join(missing) or text[-500:])
    calls, text = three_machine_calls(root, "label-off", {})
    suite.check(len(calls) >= 8 and not any("retnd.run" in c for c in calls),
                "L with no RETND_RUN_ID the rig invents no run label",
                "L the rig labelled a run that has no id", "\n".join(c[:120] for c in calls if "retnd.run" in c) or text[-500:])


def sweep_cases(suite: testkit.Suite, root: Path) -> None:
    work = root / "sweep"
    (work / "bin").mkdir(parents=True)
    executable(work / "bin" / "docker", FAKE_SWEEP_DOCKER)
    now = datetime.datetime.now(datetime.timezone.utc)

    def ago(hours: float) -> str:
        return (now - datetime.timedelta(hours=hours)).isoformat().replace("+00:00", "Z")

    owner = {"retnd-test": "91dea7ba5777"}
    containers = [
        {"id": "gate-live", "state": "running", "created": ago(8), "labels": {"retnd.ci-docker": "1", "retnd.run": "R1"}},
        {"id": "child-of-live", "state": "running", "created": ago(8), "labels": {**owner, "retnd.run": "R1"}},
        {"id": "child-orphan", "state": "running", "created": ago(8), "labels": {**owner, "retnd.run": "R2"}},
        {"id": "orphan-young", "state": "running", "created": ago(1), "labels": {**owner, "retnd.run": "R3"}},
        {"id": "exited-old", "state": "exited", "created": ago(7), "labels": owner},
        {"id": "created-old", "state": "created", "created": ago(7), "labels": owner},
        {"id": "exited-young", "state": "exited", "created": ago(2), "labels": {"retnd.run": "R4"}},
        {"id": "legacy-running", "state": "running", "created": ago(20), "labels": owner},
        {"id": "gate-exited-old", "state": "exited", "created": ago(9), "labels": {"retnd.ci-docker": "1", "retnd.run": "R5"}},
        {"id": "somebody-else", "state": "exited", "created": ago(30), "labels": {"com.example": "1"}},
        {"id": "exited-run-old", "state": "exited", "created": ago(7), "labels": {"retnd.run": "R6"}},
        {"id": "created-run-old", "state": "created", "created": ago(7), "labels": {"retnd.run": "R7"}},
        {"id": "local-gate-running", "state": "running", "created": ago(9), "labels": {"retnd.run": "go-host-4242-1797700000"}},
    ]
    networks = [
        {"id": "net-empty-old", "created": ago(7), "labels": owner},
        {"id": "net-in-use", "created": ago(7), "labels": {"retnd.run": "R2"}, "attached": ["child-orphan"]},
        {"id": "net-young", "created": ago(1), "labels": owner},
        {"id": "net-live-run", "created": ago(7), "labels": {"retnd.run": "R1"}},
        {"id": "net-unlabelled", "created": ago(30), "labels": {}},
        {"id": "net-run-empty-old", "created": ago(7), "labels": {"retnd.run": "R8"}},
    ]

    def sweep(*extra: str, env: dict[str, str] | None = None) -> tuple[str, int, list[str]]:
        state, log = work / "state.json", work / "calls"
        state.write_text(json.dumps({"containers": containers, "networks": networks}))
        log.write_text("")
        full = dict(os.environ, SWEEP_STATE=str(state), SWEEP_LOG=str(log), **(env or {}))
        full["PATH"] = f"{work / 'bin'}:{full.get('PATH', '')}"
        text, status = testkit.run([sys.executable, str(SWEEP), *extra], env=full, timeout=60)
        removed = []
        for call in log.read_text().splitlines():
            parts = call.split()
            if parts[:2] == ["rm", "-f"]:
                removed += parts[2:]
            elif parts[:2] == ["network", "rm"]:
                removed += parts[2:]
        return text, status, removed

    text, status, removed = sweep("--older-than-hours", "6")
    suite.check(status == 0 and sorted(removed) == sorted(["exited-run-old", "created-run-old", "gate-exited-old", "net-run-empty-old"]),
                "L the sweep removes only what carries this tool's retnd.run label, is older than its cutoff and is exited or never started, and the empty networks that carry it",
                "L the sweep removed the wrong set", text + str(sorted(removed)))
    suite.check(not {"gate-live", "child-of-live", "child-orphan", "local-gate-running", "legacy-running", "orphan-young", "exited-young",
                     "somebody-else", "exited-old", "created-old", "net-empty-old", "net-in-use", "net-young", "net-live-run",
                     "net-unlabelled"} & set(removed),
                "L the sweep never touches a running container (a local-mode gate or a bare go test included), another owner's exited retnd-test object, anything young, unlabelled or in use",
                "L the sweep touched something it must leave alone", str(removed))
    suite.check("left 4 running container(s) alone" in text,
                "L the sweep says how many old running containers it left alone",
                "L the sweep was silent about the running leftovers it left", text)
    text, status, removed = sweep("--older-than-hours", "6", "--max", "2")
    suite.check(status == 0 and len(removed) == 2 and "stopped at 2" in text,
                "L the sweep is bounded: --max stops it after that many removals and says so",
                "L --max did not bound the sweep", text + str(removed))
    text, status, removed = sweep("--older-than-hours", "6", "--dry-run")
    suite.check(status == 0 and not removed and "would remove container exited-run-old" in text,
                "L --dry-run lists what it would remove and removes nothing",
                "L --dry-run removed something or listed nothing", text + str(removed))
    text, status, removed = sweep("--older-than-hours", "24")
    suite.check(status == 0 and removed == [],
                "L with a cutoff older than every leftover the sweep removes nothing",
                "L the sweep ignored its cutoff", text + str(removed))
    text, status, removed = sweep("--older-than-hours", "6", env={"SWEEP_DOWN": "1"})
    suite.check(status == 0 and not removed and "could not" in text,
                "L a host whose docker does not answer is reported and the sweep removes nothing, never failing the run",
                "L an unreachable docker failed the sweep or removed something", text)
    text, status, removed = sweep("--older-than-hours", "0")
    suite.check(status == 2, "L a cutoff of zero hours is refused, so a sweep can never reach a run that just started",
                "L a zero-hour cutoff was accepted", text)


def main() -> int:
    suite = testkit.Suite("sharded release e2e")

    plan = PLAN.read_text(encoding="utf-8") if PLAN.is_file() else ""
    suite.check(all(name in plan for name in SHARDS) and "gate_shards.py" in plan and "second coordinator" in plan,
                "A the plan names every shard and says it reuses gate_shards.py rather than a second coordinator",
                "A docs/design/1446-sharded-release-e2e.md is missing, or does not name the shards and the scheduler it reuses")

    names = MANIFEST.read_text(encoding="utf-8") if MANIFEST.is_file() else ""
    listed = [line.split()[0] for line in names.splitlines() if line.strip() and not line.lstrip().startswith("#")]
    suite.check(listed == SHARDS, "B scripts/release/e2e-shards.txt lists the nine release e2e shards, in order",
                "B scripts/release/e2e-shards.txt does not list the nine release e2e shards", str(listed))

    try:
        gate = importlib.import_module("bdtools.release.gate_shards")
        table = gate.parse_hosts(TABLE.read_text(encoding="utf-8"), SHARDS)
    except Exception as unparsed:
        table = None
        suite.bad("C scripts/release/e2e-hosts.txt parses against the shard names with the gate's own parser", str(unparsed))
    if table is not None:
        rows = {name: gate.row_for(table, name) for name in SHARDS}
        suite.check(all(rows[n].klass == "exclusive" and list(rows[n].hosts) == RIG_HOSTS for n in SHARDS[:5]),
                    "C the rig shards, the two-machine proof and the core machine suites are exclusive and only on mars and the NAS",
                    "C a heavy shard is not exclusive on mars,nas only", str({n: (rows[n].klass, rows[n].hosts) for n in SHARDS[:5]}))
        suite.check(all(rows[n].klass == "light" and list(rows[n].hosts) == RIG_HOSTS for n in SHARDS[5:]),
                    "C full Suite A, Suite C, Suite W and Suite D are light shards on mars and the NAS only, off the Mac like every release shard",
                    "C a Suite lane is not a light shard on mars,nas only")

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
    with tempfile.TemporaryDirectory(prefix="sharded-release-e2e.") as scratch:
        root = Path(scratch)
        scheduler_cases(suite, root)
        merge_cases(suite, root)
        runner_cases(suite, root)
        sandbox_cases(suite, root)
        sweep_cases(suite, root)
        label_cases(suite, root)
    return suite.finish()


if __name__ == "__main__":
    sys.exit(main())
