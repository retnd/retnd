"""The Chromium lane for the shared UI's own browser specs (#1532, #1537).

Two things in this tree drive a real browser and, until this lane existed,
ran in no gate step: the Playwright spec files in `ui/shared/e2e/` (131 when the
lane landed), which are
the proof the Dashboard, Settings, Agents and suite UI work landed with, and
EPIC Q's browser-side mutation self-test (`scripts/assurance/ui-selftest.sh`).
Both need node, a linux install of `ui/shared`'s lockfile, `@playwright/test`
and a Chromium, and no build host has all four.

So the lane brings them along. It runs one container from the Playwright
image every other browser step already pins (the contrast check, the e2e
machines), with the tree mounted READ-ONLY at its own path, which is what
makes it work from inside `scripts/ci-docker.sh` on a remote daemon as well
as on a laptop: the daemon resolves the path on its own disk, where the
shipped tree is. Inside, `ui/` and `scripts/` are copied to the container's
own /tmp and everything else is linked, `npm ci` makes a linux install there
(never the host's node_modules, which on a Mac hold darwin binaries), and
the command runs. Nothing is written to the tree, and `--rm` takes the rest.

    ui_browser.py specs <playwright config> [playwright args...]
    ui_browser.py specs <playwright config> --slice <n>
    ui_browser.py run <command...>

`specs` runs `npx playwright test -c <config>` from the config's workspace
(the directory above the one it sits in) with a per-test timeout, a global
timeout, the list reporter, a JSON report and --forbid-only: a test.only left
in one spec would otherwise run that one test and pass for the whole suite, and
the report is read by ui_skips.py, which refuses any skip that is not an
E2E_VIDEO-gated recording (#1588). `run` runs any command from the copy's root;
the gate uses it for the assurance UI self-test. `--slice <n>` runs only
the spec files the manifest's slice n is assigned (ui_slices.py, #1672) and,
after a passing run, refuses the run unless the report's files are exactly
those.

Every run is bounded twice, because a browser that hangs is the failure the
lane is most likely to meet and the one that is least visible:

  * a hard cap (RETND_UI_BROWSER_TIMEOUT seconds), enforced inside the
    container and again around it, so a wedged daemon cannot hold the gate;
  * a stall check: when the run's output has not grown for
    RETND_UI_BROWSER_STALL seconds it is treated as stalled, the process
    table is printed, and the run is killed.

Either one is a FAILED run, never a skip: a spec that hangs is a red spec.
Output is what the stall check watches, so the container runs Python
unbuffered: the assurance UI self-test prints a line per control, and with
stdout on a pipe those lines sat in a buffer until a healthy run was killed
as stalled, six controls in.

Exit statuses, so the gate does not parse prose:
  0  the command passed
  1  it failed, hit the cap or stalled
  3  this machine could not run the lane at all (no daemon, the image could
     not be pulled, the container could not start, the install inside could
     not run). The gate ledgers it, so the run ends INCOMPLETE.

Knobs: RETND_UI_BROWSER_IMAGE (the pinned image), RETND_UI_BROWSER_CPUS (4),
RETND_UI_BROWSER_MEMORY (4g), RETND_UI_BROWSER_TIMEOUT (14400 for `specs`,
2700 for `run`), RETND_UI_BROWSER_STALL (600), RETND_UI_BROWSER_TEST_TIMEOUT
(60, seconds per test, `specs` only), RETND_UI_BROWSER_SOAK (1 makes a `specs` run print one
"soak-result" line per test from the report, for scripts/e2e/ui-soak.sh), RETND_UI_BROWSER_PLATFORM (the daemon's
own by default; it goes on the pull and the run).
"""

from __future__ import annotations

import os
import re
import secrets
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from bdtools import harness
from bdtools.e2e import ui_slices

PROGRAM = "ui browser lane"

# The same digest scripts/contrast/run-browser-check.sh and
# scripts/e2e/client-machine.Dockerfile pin.
IMAGE = (
    "mcr.microsoft.com/playwright:v1.62.1-noble"
    "@sha256:dcc5531e97840b9b5e794f2814476b21571c5124a3fca2267d73041f56e7580e"
)

# `docker info`'s Architecture, as the platform the daemon runs natively.
NATIVE = {"x86_64": "linux/amd64", "amd64": "linux/amd64", "aarch64": "linux/arm64", "arm64": "linux/arm64"}

# Inside the container: 95 is "the command could not be run" (its 126 or
# 127), 96 is "the lane could not be prepared", 98 is "the run stalled", 124 is
# coreutils timeout's own "the cap was reached".
NOT_RUNNABLE = 95
PREP_FAILED = 96
STALLED = 98
CAPPED = 124

# The container's side of the lane. Positional: the tree, the mode, then the
# mode's arguments. Settings arrive as LANE_* variables.
INNER = r"""
set -u
src=$1 mode=$2
shift 2
w=/tmp/w
mkdir -p "$w/ui" "$w/scripts" /tmp/h
# ui/ and scripts/ are copied (the self-test resolves its root from its own
# file, and ui/shared needs a node_modules of its own); everything else is
# linked, read-only, at the same relative place.
tar -C "$src/ui" --exclude=node_modules --exclude=./shared/dist --exclude=./shared/test-results -cf - . \
  | tar -C "$w/ui" -xf - || exit 96
tar -C "$src/scripts" -cf - . | tar -C "$w/scripts" -xf - || exit 96
for entry in "$src"/* "$src"/.[!.]*; do
  [ -e "$entry" ] || continue
  name=${entry##*/}
  case $name in ui|scripts|.git|node_modules) continue ;; esac
  ln -s "$entry" "$w/$name"
done
cd "$w/ui/shared" || exit 96
echo "==> ui browser lane: npm ci in a copy of ui/shared (a linux install of its lockfile, inside the container)"
npm ci --no-audit --no-fund --loglevel=error || exit 96
npm i --no-save --no-audit --no-fund --loglevel=error "@playwright/test@$LANE_PW" || exit 96

case $mode in
  specs)
    cfg=$1
    shift
    export PLAYWRIGHT_JSON_OUTPUT_NAME=/tmp/pw-report.json
    ws=${cfg%/*/*}
    cd "$w/$ws" || exit 96
    slice_patterns=()
    if [ -n "${LANE_SLICE:-}" ]; then
      slicer="$w/scripts/bdtools/e2e/ui_slices.py"
      python3 "$slicer" patterns "$w/${cfg%/*}" "$LANE_SLICE" >/tmp/slice.patterns || exit 1
      mapfile -t slice_patterns </tmp/slice.patterns
      echo "==> ui browser lane: slice $LANE_SLICE, ${#slice_patterns[@]} spec files"
    fi
    set -- npx playwright test -c "${cfg#"$ws"/}" --output /tmp/pw-out --reporter=list,json --forbid-only \
      --timeout "$((LANE_TEST_TIMEOUT * 1000))" --global-timeout "$((LANE_CAP * 1000))" "$@" "${slice_patterns[@]}"
    ;;
  run)
    cd "$w" || exit 96
    ;;
esac

echo "==> ui browser lane: $* (cap ${LANE_CAP}s, stalled after ${LANE_STALL}s without output)"
log=/tmp/lane.log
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
    echo "==> ui browser lane: $verdict (${idle}s without output, $(( $(date +%s) - started ))s in). The process table:"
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
if [ "$mode" = specs ] && [ -n "${LANE_SOAK:-}" ] && [ -f /tmp/pw-report.json ]; then
  python3 "$w/scripts/bdtools/e2e/ui_soak.py" lines /tmp/pw-report.json || true
fi
if [ "$mode" = specs ] && [ "$status" = 0 ]; then
  python3 "$w/scripts/bdtools/e2e/ui_skips.py" /tmp/pw-report.json || exit 1
  if [ -n "${LANE_SLICE:-}" ]; then
    python3 "$slicer" check /tmp/pw-report.json "$w/${cfg%/*}" "$LANE_SLICE" || exit 1
  fi
fi
# 126 and 127 from the command are a defect in the tree (a renamed script, a
# missing tool), not docker failing to start the container, which owns them
# on the outside.
case $status in 126|127) exit 95 ;; esac
exit "$status"
"""


def setting(name: str, default: int) -> int:
    raw = os.environ.get(name, "")
    if not raw:
        return default
    if not raw.isdigit() or int(raw) <= 0:
        harness.die(f"{name}={raw!r} is not a positive number of seconds.")
    return int(raw)


def playwright_version(image: str) -> str:
    m = re.search(r":v(\d+\.\d+\.\d+)-", image)
    if not m:
        harness.die(
            f"cannot read a Playwright version out of the image {image!r}.",
            "The lane installs the @playwright/test that matches the browsers in the image, so the tag has to say "
            "which (mcr.microsoft.com/playwright:vX.Y.Z-noble@sha256:...).",
        )
    return m.group(1)


def take_slice(root: Path, rest: list[str]) -> tuple[list[str], int | None]:
    if "--slice" not in rest[1:]:
        return rest, None
    if len(rest) != 3 or rest[1] != "--slice":
        harness.die(
            "--slice takes one slice number straight after the config and nothing else.",
            "A spec filter on top of a slice would make the files it ran impossible to check against the slice.",
        )
    try:
        numbers = ui_slices.slice_numbers((root / "scripts" / "release" / "gate-shards.txt").read_text())
    except (OSError, ValueError) as err:
        harness.die(f"cannot read the slices from scripts/release/gate-shards.txt: {err}")
    if not rest[2].isdigit() or int(rest[2]) not in numbers:
        harness.die(f"--slice {rest[2]!r} is not one of the manifest's slices ({', '.join(map(str, numbers))}).")
    return rest[:1], int(rest[2])


def body(root: Path, argv: list[str], name: str) -> int:
    mode, rest = argv[0], argv[1:]
    slice_number: int | None = None
    soak = os.environ.get("RETND_UI_BROWSER_SOAK", "")
    if soak not in ("", "1"):
        harness.die(f"RETND_UI_BROWSER_SOAK={soak!r} is not 1.")
    if mode == "specs":
        rest, slice_number = take_slice(root, rest)
    image = os.environ.get("RETND_UI_BROWSER_IMAGE", IMAGE)
    cap = setting("RETND_UI_BROWSER_TIMEOUT", 14400 if mode == "specs" else 2700)
    stall = setting("RETND_UI_BROWSER_STALL", 600)
    test_timeout = setting("RETND_UI_BROWSER_TEST_TIMEOUT", 60)
    # 4 and 4g: the whole run of the specs took 56 minutes on MARS at 3.5
    # cpus (#1537), so the fence is not where to save. The 14400s cap is for
    # a busy MARS, where the specs have since taken 11505s (#1672); the 600s
    # stall check is what catches a hang, not the cap.
    cpus = os.environ.get("RETND_UI_BROWSER_CPUS", "4")
    memory = os.environ.get("RETND_UI_BROWSER_MEMORY", "4g")
    version = playwright_version(image)

    if mode == "specs" and not (root / rest[0]).is_file():
        harness.die(f"{rest[0]} is not a file in this tree.")

    harness.require_docker()
    # Always a named platform on the pull and the run: the daemon's own, unless
    # RETND_UI_BROWSER_PLATFORM says otherwise. A shared host (MARS) asks every
    # pull and run to name one, so the lane can never swap a shared tag for the
    # other architecture; a daemon it cannot name is refused, not guessed at.
    platform = os.environ.get("RETND_UI_BROWSER_PLATFORM", "")
    if not platform:
        arch = harness.sh(["docker", "info", "--format", "{{.Architecture}}"], check=False).stdout.strip()
        platform = NATIVE.get(arch, "")
        if not platform:
            harness.cannot_run(
                f"cannot name a platform for a daemon that reports architecture {arch!r}.",
                "Set RETND_UI_BROWSER_PLATFORM (linux/amd64, linux/arm64) to run the lane here.",
            )
    plat = ["--platform", platform]
    if not harness.sh_ok(["docker", "image", "inspect", image]):
        harness.step(f"pulling {image}")
        if harness.sh(["docker", "pull", *plat, image], check=False, capture=False).returncode != 0:
            harness.cannot_run(f"could not pull {image}, so this machine cannot run the lane.")

    tree = str(root)
    cmd = [
        "docker", "run", "--rm", "--init", "--name", name, *plat, *harness.run_label(),
        "--cpus", cpus, "--memory", memory, "--memory-swap", memory, "--shm-size", "1g", "--pids-limit", "4096",
        "-e", "CI=1", "-e", "HOME=/tmp/h", "-e", "PYTHONUNBUFFERED=1",
        "-e", f"LANE_PW={version}", "-e", f"LANE_CAP={cap}", "-e", f"LANE_STALL={stall}",
        "-e", f"LANE_TEST_TIMEOUT={test_timeout}",
        *(["-e", f"LANE_SLICE={slice_number}"] if slice_number is not None else []),
        *(["-e", "LANE_SOAK=1"] if soak == "1" and mode == "specs" else []),
        "-v", f"{tree}:{tree}:ro", "-w", "/tmp",
        image, "bash", "-c", INNER, "ui-browser-lane", tree, mode, *rest,
    ]  # fmt: skip
    harness.step(f"{mode} {' '.join(rest)} in {image.split('@', 1)[0]} ({cpus} cpus, {memory}, cap {cap}s)")
    try:
        # The outer bound covers the image start and the install as well as
        # the run the inner cap measures.
        status = subprocess.run(cmd, check=False, timeout=cap + 900).returncode
    except subprocess.TimeoutExpired:
        harness.die(f"the lane did not come back within {cap + 900}s, past its {cap}s cap; its container is removed.")

    if status == 0:
        return harness.EXIT_OK
    if status == PREP_FAILED:
        harness.cannot_run("the container could not be prepared (the copy or the npm install in it failed, see above).")
    if status in (125, 126, 127):
        harness.cannot_run(f"docker could not start the lane's container (exit {status}, see above).")
    if status == NOT_RUNNABLE:
        harness.die(f"{' '.join(rest)} could not be run in the lane (exit 126 or 127, see above).")
    if status == STALLED:
        harness.die(f"the run STALLED: no output for {stall}s, so it was killed (the process table is above).")
    if status == CAPPED:
        harness.die(f"the run hit its {cap}s cap and was killed (RETND_UI_BROWSER_TIMEOUT moves it).")
    harness.die(f"{' '.join(rest)} failed in the lane (exit {status}, see above).")


def main(argv: list[str]) -> int:
    harness.set_program(PROGRAM, step_clock=True)
    usage = "usage: ui-browser.sh specs <playwright config> [--slice <n> | playwright args...] | run <command...>"
    if len(argv) < 2 or argv[0] not in ("specs", "run"):
        print(usage, file=sys.stderr)
        return harness.EXIT_USAGE
    harness.install_signal_handlers()
    root = harness.repo_root(Path(__file__))
    # Named, so it can be removed on every way out: a docker client killed by
    # the outer bound or a signal leaves its container running otherwise.
    name = f"retnd-ui-browser-{os.getpid()}-{secrets.token_hex(3)}"

    def remove_container(_status: int) -> None:
        harness.sh_ok(["docker", "rm", "-f", name])

    return harness.finish(lambda: body(root, argv, name), teardown=remove_container)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
