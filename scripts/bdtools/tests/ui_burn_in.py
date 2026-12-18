#!/usr/bin/env python3
from __future__ import annotations

import os
import subprocess
import sys
import tempfile
from pathlib import Path

SCRIPTS = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(SCRIPTS))

from bdtools.tests import testkit  # noqa: E402

TOOL = SCRIPTS / "bdtools" / "e2e" / "ui_burn_in.py"
WRAPPER = SCRIPTS / "e2e" / "ui-burn-in.sh"
CONFIG = "ui/shared/e2e/playwright.config.ts"

STAND_IN_LANE = r"""#!/usr/bin/env bash
set -u
dir=$BURN_STAND_IN
printf '%s|cpus=%s|soak=%s\n' "$*" "${RETND_UI_BROWSER_CPUS:-}" "${RETND_UI_BROWSER_SOAK:-}" >>"$dir/calls"
status=0
while IFS='|' read -r file title result; do
  printf 'soak-result {"file": "%s", "title": "%s", "status": "%s"}\n' "$file" "$title" "$result"
  case $result in unexpected|flaky) status=1 ;; esac
done <"$dir/plan"
if [ -f "$dir/exit" ]; then status=$(cat "$dir/exit"); fi
exit "$status"
"""

HELPER_IMPORT = 'import { open } from "./helpers";\n'
FAKE_MAC = (
    "import platform, runpy, sys; platform.system = lambda: 'Darwin'; "
    "sys.argv = sys.argv[1:]; runpy.run_path(sys.argv[0], run_name='__main__')"
)


def git(repo: Path, *args: str) -> None:
    subprocess.run(
        ["git", "-C", str(repo), "-c", "user.email=t@example.invalid", "-c", "user.name=t", *args],
        check=True,
        capture_output=True,
    )


def make_repo(root: Path) -> Path:
    repo = root / "repo"
    e2e = repo / "ui" / "shared" / "e2e"
    e2e.mkdir(parents=True)
    (e2e / "a.spec.ts").write_text(HELPER_IMPORT)
    (e2e / "b.spec.ts").write_text("// b\n")
    (e2e / "c.spec.ts").write_text("// c\n")
    (e2e / "helpers.ts").write_text("export const open = 1;\n")
    (e2e / "lonely.ts").write_text("export const x = 1;\n")
    (repo / "ui" / "shared" / "src").mkdir()
    (repo / "ui" / "shared" / "src" / "app.ts").write_text("export {};\n")
    git(repo, "init", "-q", "-b", "main")
    git(repo, "add", "-A")
    git(repo, "commit", "-qm", "base")
    git(repo, "update-ref", "refs/remotes/origin/main", "HEAD")
    git(repo, "checkout", "-qb", "change")
    (e2e / "b.spec.ts").write_text("// b changed\n")
    (e2e / "d.spec.ts").write_text("// d\n")
    (e2e / "c.spec.ts").unlink()
    (e2e / "helpers.ts").write_text("export const open = 2;\n")
    (e2e / "lonely.ts").write_text("export const x = 2;\n")
    (repo / "ui" / "shared" / "src" / "app.ts").write_text("export const y = 1;\n")
    git(repo, "add", "-A")
    git(repo, "commit", "-qm", "change")
    return repo


def burn(
    root: Path,
    repo: Path,
    plan: str,
    *args: str,
    env: dict[str, str] | None = None,
    code: int | None = None,
    mac: bool = False,
) -> tuple[str, int, list[str]]:
    stand = root / "stand-in"
    stand.mkdir(exist_ok=True)
    for old in stand.iterdir():
        old.unlink()
    (stand / "plan").write_text(plan)
    if code is not None:
        (stand / "exit").write_text(str(code))
    lane = root / "lane.sh"
    lane.write_text(STAND_IN_LANE)
    lane.chmod(0o755)
    merged = {k: v for k, v in os.environ.items() if not k.startswith("RETND_")}
    merged.update({"BURN_STAND_IN": str(stand), "RETND_GATE_HOST_OS": "Linux", **(env or {})})
    interpreter = [sys.executable, "-c", FAKE_MAC] if mac else [sys.executable]
    out, status = testkit.run(
        [*interpreter, str(TOOL), "--root", str(repo), "run", "--lane", str(lane), *args], env=merged, timeout=120
    )
    calls_file = stand / "calls"
    return out, status, calls_file.read_text().splitlines() if calls_file.exists() else []


def repeats(file: str, title: str, statuses: list[str]) -> str:
    return "".join(f"{file}|{title}|{status}\n" for status in statuses)


def list_cases(suite: testkit.Suite, root: Path, repo: Path) -> None:
    out, status = testkit.run([sys.executable, str(TOOL), "--root", str(repo), "list"])
    suite.assert_eq(
        "A1 the changed and added specs, and the spec that imports a changed helper",
        "a.spec.ts b.spec.ts d.spec.ts",
        " ".join(out.split()),
    )
    suite.assert_eq("A1 list exits 0", "0", str(status))
    suite.assert_not_contains("A2 a deleted spec is not listed", "c.spec.ts", out)
    suite.assert_not_contains("A2 a helper nothing imports is not a spec", "lonely", out)
    out, status = testkit.run([sys.executable, str(TOOL), "--root", str(repo), "--base", "HEAD", "list"])
    suite.check(
        status == 0 and not out.strip(),
        "A3 a branch with no change against its base lists nothing",
        "A3 an empty change listed specs",
        out,
    )
    out, status = testkit.run([sys.executable, str(TOOL), "--root", str(repo), "--base", "no-such-ref", "list"])
    suite.check(status == 2, "A4 a base that is not a ref is refused", "A4 an unknown base was accepted", out)
    out, status = testkit.run([sys.executable, str(TOOL), "--root", str(repo), "list", "b.spec.ts"])
    suite.assert_eq("A5 specs named on the command line are used as they are", "b.spec.ts", " ".join(out.split()))
    out, status = testkit.run([sys.executable, str(TOOL), "--root", str(repo), "run", "--list"])
    suite.assert_eq(
        "A7 run --list prints the same selection and runs nothing",
        "a.spec.ts b.spec.ts d.spec.ts",
        " ".join(out.split()),
    )
    out, status = testkit.run([sys.executable, str(TOOL), "--root", str(repo), "list", "nope.spec.ts"])
    suite.check(
        status == 2, "A6 a named spec that is not in the tree is refused", "A6 a missing spec was accepted", out
    )


def run_cases(suite: testkit.Suite, root: Path, repo: Path) -> None:
    plan = (
        repeats("a.spec.ts", "opens", ["expected"] * 10)
        + repeats("b.spec.ts", "fixed", ["expected"] * 10)
        + repeats("d.spec.ts", "new", ["expected"] * 10)
    )
    out, status, calls = burn(root, repo, plan)
    want = f"specs {CONFIG} /a\\.spec\\.ts$ /b\\.spec\\.ts$ /d\\.spec\\.ts$ --repeat-each 10|cpus=2|soak=1"
    suite.assert_eq(
        "B1 one lane run with the three specs, ten repeats, 2 cpus and the soak report on", want, "\n".join(calls)
    )
    suite.check(
        status == 0 and "3 spec files, every test passed 10 of 10 repeats" in out,
        "B2 a fixed spec that passes ten of ten is green",
        "B2 a clean burn-in is not clean",
        out,
    )

    racy = (
        repeats("a.spec.ts", "opens", ["expected"] * 10)
        + repeats(
            "b.spec.ts", "waits for the menu", ["expected"] * 3 + ["unexpected"] + ["expected"] * 5 + ["unexpected"]
        )
        + repeats("d.spec.ts", "new", ["expected"] * 10)
    )
    out, status, _ = burn(root, repo, racy)
    suite.assert_eq("C1 a planted timing-dependent spec goes red", "1", str(status))
    suite.assert_contains("C1 it names the spec and the test", "b.spec.ts  waits for the menu", out)
    suite.assert_contains("C1 with how often and in which repeats", "failed 2 of 10 repeats (repeats 4, 10)", out)
    suite.assert_contains("C1 and ends with the verdict", "1 test failed in 10 repeats of 3 spec files", out)
    suite.assert_not_contains("C1 a spec that held is not in the table", "opens", out)

    out, status, _ = burn(
        root,
        repo,
        repeats("b.spec.ts", "t", ["flaky"] + ["expected"] * 9)
        + repeats("a.spec.ts", "t", ["expected"])
        + repeats("d.spec.ts", "t", ["expected"]),
    )
    suite.check(status == 1, "C2 a repeat Playwright calls flaky counts as a failure", "C2 flaky was not counted", out)

    out, status, _ = burn(
        root, repo, repeats("b.spec.ts", "t", ["expected"] * 10) + repeats("a.spec.ts", "t", ["expected"] * 10)
    )
    suite.check(
        status == 1 and "d.spec.ts" in out and "did not report" in out,
        "C3 a selected spec missing from the report is a failure, not a pass",
        "C3 a missing spec passed",
        out,
    )

    recording = (
        repeats("a.spec.ts", "t", ["expected"] * 10)
        + repeats("b.spec.ts", "t", ["expected"] * 10)
        + repeats("d.spec.ts", "recording", ["skipped"] * 10)
    )
    out, status, _ = burn(root, repo, recording)
    suite.check(
        status == 0 and "d.spec.ts: skipped in every repeat" in out,
        "C4 a spec that only skips (a recording) is noted, not failed",
        "C4 a skip-only spec was judged",
        out,
    )

    out, status, calls = burn(root, repo, "", code=3)
    suite.check(
        status == 3 and "cannot judge" in out,
        "D1 a lane that could not run is exit 3, not a verdict",
        "D1 exit 3 was swallowed",
        out,
    )
    out, status, calls = burn(root, repo, "", code=1)
    suite.check(
        status == 1 and "no report" in out,
        "D2 a lane that died with no report is a failure",
        "D2 a dead lane passed",
        out,
    )

    clean = repeats("a.spec.ts", "t", ["expected"] * 10) + repeats("b.spec.ts", "t", ["expected"] * 10)
    out, status, calls = burn(root, repo, clean + repeats("d.spec.ts", "t", ["expected"] * 10), code=1)
    suite.check(
        status == 1 and "the lane exited 1 with no failed test" in out,
        "D4 a lane that went red with a clean report is a failure, not a pass",
        "D4 a red lane with a clean report passed",
        out,
    )

    out, status, calls = burn(root, repo, "", "--repeat", "5", "--cpus", "3", "--max-specs", "5", "b.spec.ts")
    suite.check(
        len(calls) == 1 and calls[0] == f"specs {CONFIG} /b\\.spec\\.ts$ --repeat-each 5|cpus=3|soak=1",
        "D3 --repeat, --cpus and named specs reach the lane",
        "D3 the options did not reach the lane",
        "\n".join(calls),
    )

    for bad in (("--repeat", "0"), ("--repeat", "x"), ("--cpus", "0"), ("--max-specs", "2")):
        out, status, calls = burn(root, repo, "", *bad)
        suite.check(
            status == 2 and not calls,
            f"E1 {' '.join(bad)} is refused before the lane starts",
            f"E1 {' '.join(bad)} was not refused",
            out,
        )

    out, status, calls = burn(root, repo, "", "--out", str(root / "kept"))
    suite.check(
        (root / "kept" / "burn-in.log").exists() and (root / "kept" / "table.txt").exists(),
        "F1 --out keeps the lane log and the table",
        "F1 --out kept nothing",
        out,
    )

    out, status, calls = burn(root, repo, "", env={"RETND_GATE_HOST_OS": "Darwin"})
    suite.check(
        status == 2 and not calls and "MARS" in out,
        "G1 a Mac is refused, naming MARS, and nothing runs",
        "G1 the burn-in ran on a Mac",
        out,
    )
    out, status, calls = burn(root, repo, "", env={"RETND_GATE_HOST_OS": "Linux"}, mac=True)
    suite.check(
        status == 2 and not calls,
        "G2 a native Mac with a stale RETND_GATE_HOST_OS=Linux is still refused, nothing runs",
        "G2 a stale RETND_GATE_HOST_OS=Linux let the burn-in run on a Mac",
        out,
    )

    (repo / "ui" / "shared" / "e2e" / "d.spec.ts").unlink()
    git(repo, "checkout", "-q", "main")
    out, status, calls = burn(root, repo, "")
    suite.check(
        status == 0 and not calls and "nothing to burn in" in out,
        "H1 no changed spec means no lane run and exit 0",
        "H1 an empty change ran the lane",
        out,
    )


def wrapper_cases(suite: testkit.Suite) -> None:
    suite.check(
        WRAPPER.is_file() and os.access(WRAPPER, os.X_OK),
        "W1 scripts/e2e/ui-burn-in.sh exists and is executable",
        "W1 scripts/e2e/ui-burn-in.sh is missing",
    )
    if WRAPPER.is_file():
        text = WRAPPER.read_text()
        suite.check(
            "exec python3" in text and "ui_burn_in.py" in text,
            "W2 and execs the burn-in tool",
            "W2 the wrapper does not exec ui_burn_in.py",
        )


def main() -> int:
    suite = testkit.Suite("ui-burn-in")
    with tempfile.TemporaryDirectory(prefix="ui-burn-in.") as raw:
        root = Path(raw)
        repo = make_repo(root)
        list_cases(suite, root, repo)
        run_cases(suite, root, repo)
    wrapper_cases(suite)
    return suite.finish()


if __name__ == "__main__":
    sys.exit(main())
