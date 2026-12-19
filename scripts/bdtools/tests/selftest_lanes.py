#!/usr/bin/env python3
"""What a self-test control needs from its host (#1530, #1531, the #1538 review).

The agents and encryption mutation self-tests have controls that drive a
browser through the Playwright lock, start docker, run node, or run a case from
the retnd-tests checkout. A gate host may have none of that. bdtools/selftest_lanes.py
decides which controls a host can run, and these cases hold it:

  A  what a command visibly needs: the Playwright lock, docker, node (a vitest
     or tsc run that falls back from docker to npx), the retnd-tests checkout,
     and nothing for a Go test whose package path happens to say docker.
  B  the pinned files (scripts/bdtools/<x>/lanes.txt) name exactly the controls
     that need a lane, with the lanes each needs, in both self-tests: a control
     that starts needing one, or stops, is a reviewed change to that file.
  C  the plan: a host with every lane runs everything; a host without one
     skips exactly the controls that need it and names what is missing; a
     --check-anchors run and a --record run skip nothing.
  D  the skip ledger: a skipped control is one line in the file the gate
     reads into its skip ledger, so the shard ends INCOMPLETE, not ok.
  F  the node controls (vitest, tsc) never download and never dangle: `npm exec
     --no`, never a bare npx; the docker branch mounts the node_modules link's
     target and not a fixed machine path; and the node lane needs node_modules.
  E  the controls: pin_problems reports a control added to and dropped from the
     pinned set, so B is able to fail.
  J  the compat and conformance self-tests need no gh and no network (#1672): their
     go test runs find a gh stub first on PATH that answers from a table, whether
     or not the host has a real one, and a call it was not written for fails loudly.
  K  the CLOSE control for the site reference's encryption row plants a violation
     that really leaves the row without the reencrypt verb (#1672): a plant the
     verb check survives is a control that proves nothing.
  H  the verdict of a run by hand (#1571): with no ledger, a self-test that
     skipped a control exits 3, INCOMPLETE, and not 1 (harness.finish() reports
     a bare 3 out of a body as a failure). Both self-tests are run for real with
     one control picked that the host is made to lack a lane for, so it is
     skipped and nothing else runs.
"""

from __future__ import annotations

import os
import re
import shutil
import subprocess
import sys
import tempfile
from dataclasses import dataclass
from pathlib import Path

HERE = Path(__file__).resolve()
SCRIPTS = HERE.parents[2]
sys.path.insert(0, str(SCRIPTS))

from bdtools import harness  # noqa: E402
from bdtools import selftest_lanes as lanes  # noqa: E402
from bdtools.tests import testkit  # noqa: E402

LOCK = "/Users/rom/workspace/xdg-pw-lock.sh"
NODE_FALLBACK = (
    "if command -v node && [ -d node_modules ]; then env CI=1 npm exec --no -- vitest run a; else docker run img x; fi"
)


@dataclass
class Fake:
    label: str
    cmd: list[str]


def main() -> int:
    s = testkit.Suite("selftest-lanes")

    # A
    vis = lanes.visible_needs
    s.assert_eq("A a Playwright spec needs the lock and docker", "docker,playwright-lock",
                ",".join(sorted(vis([LOCK, "sh", "-c", "w=$(pwd); docker run img npx playwright test x"]))))
    s.assert_eq("A a vitest run that prefers the local node needs node only", "node",
                ",".join(sorted(vis(["sh", "-c", NODE_FALLBACK]))))
    s.assert_eq("A a bare docker run needs docker", "docker",
                ",".join(sorted(vis(["sh", "-c", "w=$(pwd); docker run --rm img true"]))))
    s.assert_eq("A a retnd-tests case needs the checkout", "retnd-tests",
                ",".join(sorted(vis(["bash", "scripts/bdtools/encryption/retnd_tests_case.sh", "x"]))))
    s.assert_eq("A a Suite A case needs the checkout and nothing else (#1548)", "retnd-tests",
                ",".join(sorted(vis(["bash", "scripts/bdtools/encryption/retnd_tests_case.sh", "a", "x"]))))
    s.assert_eq("A a Suite C case also needs a browser next to the checkout (#1548)", "retnd-tests,retnd-tests-browser",
                ",".join(sorted(vis(["bash", "scripts/bdtools/encryption/retnd_tests_case.sh", "c", "x"]))))
    s.assert_eq("A a Go test under ./internal/docker needs nothing", "",
                ",".join(sorted(vis(["go", "test", "./internal/docker", "-run", "TestX"]))))
    s.assert_eq("A a Go control (no command) needs nothing", "", ",".join(sorted(vis([]))))

    # B
    for name in ("agents", "encryption"):
        mod = __import__(f"bdtools.{name}.selftest", fromlist=["CONTROLS", "LANES_FILE"])
        pinned = lanes.load_pinned(mod.LANES_FILE)
        problems = lanes.pin_problems({c.label: c.cmd for c in mod.CONTROLS}, pinned)
        s.check(not problems, f"B {name}: lanes.txt names exactly the controls that need a lane",
                f"B {name}: lanes.txt and the controls disagree", "\n".join(problems))
        s.check(len(pinned) > 0, f"B {name}: the pinned set is not empty ({len(pinned)})",
                f"B {name}: the pinned set is empty, so B proves nothing")

    # C
    pinned = {"browser one": frozenset({"playwright-lock", "docker"}), "node one": frozenset({"node"}),
              "tests one": frozenset({"retnd-tests"})}
    controls = [Fake("go one", []), Fake("browser one", [LOCK]), Fake("node one", ["sh"]), Fake("tests one", ["bash"])]
    every = {lane: True for lane in lanes.LANES}
    run, skipped = lanes.plan(controls, pinned, every, dry_run=False, recording=False)
    s.check(len(run) == 4 and not skipped, "C a host with every lane runs every control",
            "C a host with every lane skipped something", repr(skipped))
    bare = {lane: False for lane in lanes.LANES}
    bare["node"] = True
    run, skipped = lanes.plan(controls, pinned, bare, dry_run=False, recording=False)
    s.assert_eq("C a host with only node runs the Go and node controls", "go one,node one",
                ",".join(c.label for c in run))
    s.assert_eq("C and skips exactly the browser and retnd-tests ones, naming what is missing",
                "browser one: docker, playwright-lock|tests one: retnd-tests",
                "|".join(f"{c.label}: {', '.join(m)}" for c, m in skipped))
    modes = (
        ("--check-anchors", {"dry_run": True, "recording": False}),
        ("--record", {"dry_run": False, "recording": True}),
    )
    for mode, kw in modes:
        run, skipped = lanes.plan(controls, pinned, bare, **kw)
        s.check(len(run) == 4 and not skipped, f"C a {mode} run skips nothing",
                f"C a {mode} run skipped something", repr(skipped))

    # D
    with tempfile.TemporaryDirectory() as tmp:
        ledger = Path(tmp) / "skips"
        run, skipped = lanes.plan(controls, pinned, bare, dry_run=False, recording=False)
        code = lanes.report(skipped, "encryption", str(ledger))
        lines = ledger.read_text().splitlines() if ledger.exists() else []
        s.check(code == 0 and len(lines) == 2 and all("encryption self-test" in x for x in lines),
                "D two skipped controls are two lines in the gate's ledger file", "D the ledger file is wrong",
                f"code={code} lines={lines}")
        s.check(lanes.report(skipped, "encryption", "") == harness.EXIT_CANNOT_RUN,
                "D without a ledger file a run that skipped something is INCOMPLETE (3)",
                "D a run that skipped controls with nobody to tell exited as if whole")
        s.check(lanes.report([], "encryption", "") == 0, "D a run that skipped nothing is 0",
                "D an empty skip was not 0")

    # E
    probs = lanes.pin_problems({"a": [LOCK], "b": []}, {"b": frozenset({"docker"})})
    s.check(len(probs) == 2, "E an unpinned control that needs a lane, and a pinned one that needs none, are reported",
            "E pin_problems missed a disagreement", "\n".join(probs))
    # F
    import bdtools.encryption.selftest as enc
    node_cmds = [c for c in enc.CONTROLS if c.cmd and lanes.LANE_NODE in lanes.visible_needs(c.cmd)]
    s.check(len(node_cmds) >= 7, f"F the encryption self-test has its node controls ({len(node_cmds)})",
            "F no node control was found, so F proves nothing")
    for c in node_cmds:
        line = " ".join(c.cmd)
        problems = []
        if " npx " in line:
            problems.append("a bare npx can download vitest or tsc")
        if "npm exec --no" not in line:
            problems.append("no npm exec --no")
        if "readlink node_modules" not in line:
            problems.append("the docker branch does not resolve the node_modules link")
        if "/Users/" in line:
            problems.append("a fixed machine path is mounted")
        s.check(not problems, f"F {c.label}: offline and mounts what it links", f"F {c.label}: {'; '.join(problems)}")
    root = Path(tempfile.mkdtemp())
    s.check(not lanes.node_lane(root, has_node=True, has_docker=True),
            "G the node lane is missing when ui/shared/node_modules is, node and docker or not",
            "G the node lane was granted with no node_modules")
    (root / "ui/shared/node_modules").mkdir(parents=True)
    node_only = lanes.node_lane(root, has_node=True, has_docker=False)
    docker_only = lanes.node_lane(root, has_node=False, has_docker=True)
    s.check(node_only and docker_only,
            "G with node_modules, node alone or docker alone is enough",
            "G node_modules plus node or docker was refused")
    s.check(not lanes.node_lane(root, has_node=False, has_docker=False),
            "G with node_modules and neither node nor docker there is no node lane", "G a lane with no way to run it")
    # I (#1548): the checkout lane is the checkout plus the commit it is built as,
    # and the browser one needs Suite C's own install and a Chromium next to it.
    with tempfile.TemporaryDirectory() as tmp:
        tests = Path(tmp) / "tests"
        tests.mkdir()
        saved = {k: os.environ.get(k) for k in ("RETND_TESTS_DIR", "RETND_COMMIT", "PLAYWRIGHT_BROWSERS_PATH")}
        try:
            os.environ["PLAYWRIGHT_BROWSERS_PATH"] = str(Path(tmp) / "browsers")
            os.environ["RETND_TESTS_DIR"] = str(tests)
            os.environ.pop("RETND_COMMIT", None)
            have = lanes.host_lanes(Path(tmp))
            s.check(not have[lanes.LANE_TESTS],
                    "I a checkout with no RETND_COMMIT is no retnd-tests lane (the case script would refuse it)",
                    "I a checkout with no RETND_COMMIT was taken for the lane")
            os.environ["RETND_COMMIT"] = "a" * 40
            have = lanes.host_lanes(Path(tmp))
            s.check(have[lanes.LANE_TESTS], "I the checkout plus RETND_COMMIT is the retnd-tests lane",
                    "I the checkout plus RETND_COMMIT was not taken for the lane")
            s.check(not have[lanes.LANE_TESTS_BROWSER],
                    "I with no Suite C install and no Chromium there is no retnd-tests-browser lane",
                    "I a browser lane was granted with no install and no Chromium")
            (tests / "suites/equivalence/node_modules").mkdir(parents=True)
            (Path(tmp) / "browsers/chromium-1234").mkdir(parents=True)
            have = lanes.host_lanes(Path(tmp))
            s.check(have[lanes.LANE_TESTS_BROWSER],
                    "I Suite C's install plus a Chromium is the retnd-tests-browser lane",
                    "I Suite C's install plus a Chromium was refused")
        finally:
            for k, v in saved.items():
                if v is None:
                    os.environ.pop(k, None)
                else:
                    os.environ[k] = v

    # J
    stub_path = SCRIPTS / "bdtools" / "selftest_gh" / "gh"
    issue_view = ["issue", "view", "{n}", "--repo", "retnd/retnd", "--json", "state", "--jq", ".state"]

    def ask(env: dict[str, str], number: str, extra: dict[str, str]) -> str:
        proc = subprocess.run([str(stub_path), *[a.format(n=number) for a in issue_view]],
                              capture_output=True, text=True, env={**env, **extra}, check=False)
        return f"{proc.returncode}:{proc.stdout.strip()}"

    for name in ("compat", "conformance"):
        mod = __import__(f"bdtools.{name}.selftest", fromlist=["_env"])
        env = mod._env()
        found = shutil.which("gh", path=env["PATH"])
        resolved = Path(found).resolve() if found else None
        s.check(resolved == stub_path.resolve(), f"J {name}: gh on its go test PATH is the stub, real gh or none",
                f"J {name}: gh on its go test PATH is {found}, not {stub_path}")
        if resolved != stub_path.resolve():
            continue

        s.assert_eq(f"J {name}: a closed citation of the matrix guard's own plant reads CLOSED", "0:CLOSED",
                    ask(env, "235", {}))
        s.assert_eq(f"J {name}: an issue not in the closed table reads OPEN", "0:OPEN", ask(env, "1707", {}))
        s.assert_eq(f"J {name}: the closed table can be set from the environment", "0:CLOSED",
                    ask(env, "1707", {"RETND_SELFTEST_GH_CLOSED": "1707"}))
        other = subprocess.run([str(stub_path), "pr", "list"], capture_output=True, text=True, env=env, check=False)
        s.check(other.returncode == 2 and "pr list" in other.stderr,
                f"J {name}: a call the stub was not written for exits 2 and says which",
                f"J {name}: the stub answered an unsupported call with {other.returncode}", other.stderr)
    compat_selftest = __import__("bdtools.compat.selftest", fromlist=["compat_gate"])
    code, out = compat_selftest.compat_gate(SCRIPTS.parent)
    s.check(code == 0, "J the compat suite is clean on the real tree with the stub as its gh",
            "J the compat suite failed on the real tree with the stub as its gh", out[-3000:])

    # K
    close_label = "CLOSE reencrypt dropped from the site reference's encryption row"
    encryption_selftest = __import__("bdtools.encryption.selftest", fromlist=["CONTROLS"])
    close = [c for c in encryption_selftest.CONTROLS if c.label == close_label]
    s.assert_eq("K the control exists once", "1", str(len(close)))
    if close:
        reference = (SCRIPTS.parent / "docs" / "site" / "reference.html").read_text()
        region = reference.split("<!-- BEGIN CLI-COMMANDS -->", 1)[1].split("<!-- END CLI-COMMANDS -->", 1)[0]
        named = re.compile(r"<code>(retnd encryption )?reencrypt(&lt;| |</code>)")
        row_pattern = re.compile(r"(?s)<tr><td><code>encryption</code></td>(.*?)</tr>")

        def row_of(text: str) -> str:
            found_row = row_pattern.search(text)
            return found_row.group(1) if found_row else ""

        s.check(bool(named.search(row_of(region))), "K the unplanted row names the reencrypt verb",
                "K the unplanted row does not name reencrypt, so the control has nothing to remove")
        planted = region
        for path, old, new in close[0].plants:
            s.assert_eq(f"K the plant's anchor appears once in {path}", "1", str(planted.count(old)))
            planted = planted.replace(old, new)
        s.check(not named.search(row_of(planted)), "K the planted row no longer names the reencrypt verb anywhere",
                "K the planted row still names reencrypt in a span the verb check accepts, so the narrowed test "
                "passes against the planted violation")
    # H: both self-tests run by hand, no ledger. A docker that always fails is
    # first on PATH, so the docker and Playwright lanes are missing on any host
    # and the one control picked is skipped; RETND_TESTS_DIR is unset, so the RT
    # one is too. Nothing is built or started.
    with tempfile.TemporaryDirectory() as stub_dir:
        stub = Path(stub_dir) / "docker"
        stub.write_text("#!/bin/sh\nexit 1\n")
        stub.chmod(0o755)
        env = {k: v for k, v in os.environ.items() if k not in ("RETND_SELFTEST_SKIP_LEDGER", "RETND_TESTS_DIR")}
        env["PATH"] = f"{stub_dir}{os.pathsep}{env.get('PATH', '')}"
        picks = (
            ("agents", "AGENTS the token kept in the list row after the dialog closes"),
            ("encryption", "RT any suite id"),
        )
        for name, pick in picks:
            proc = subprocess.run(
                [sys.executable, str(SCRIPTS / "bdtools" / name / "selftest.py"), "--only", pick],
                capture_output=True, text=True, env=env, timeout=600, check=False,
            )
            s.check(proc.returncode == 3,
                    f"H {name}: a hand run with no ledger that skipped a control exits 3 (INCOMPLETE)",
                    f"H {name}: a hand run with no ledger that skipped a control exited "
                    f"{proc.returncode}, not 3 (#1571)",
                    (proc.stdout + proc.stderr)[-1500:])
    return s.finish()


if __name__ == "__main__":
    sys.exit(main())
