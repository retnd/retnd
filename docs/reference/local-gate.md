# The local gate, by knob

Since #1260 the pre-commit gate is the only gate: nothing on GitHub runs the
tests any more, and the release workflow publishes only what a run of this
gate has vouched for. This page is the one place that names every variable,
trailer, file and exit status that machinery reads, so a refusal can be
looked up rather than reverse-engineered from a script.

The sources are `scripts/ci-local.sh` (the steps), `scripts/lib/ci-local-gate.sh`
(the verdict, the lock and the Docker helpers), `scripts/release/record-local-gate.sh`
(writes the record a release needs) and `scripts/release/verify-local-gate.sh`
(what the release workflow runs against it). `scripts/tests/local-gate-reference.test.sh`
reads the variable names out of those sources and fails the gate when one is
missing from this page.

## Running it

```
scripts/ci-fast.sh                        # the fast tier on the staged paths, as pre-commit runs it
scripts/ci-local.sh                       # the full gate (CI_LOCAL_FULL=1 makes pre-commit run it too)
scripts/ci-docker.sh                      # the same gate inside scripts/ci/Dockerfile
scripts/ci-docker.sh --host ssh://user@host   # the same, on another machine's Docker daemon (below)
scripts/release/record-local-gate.sh      # a full run, then provenance/local-gate.json
scripts/release/record-local-gate.sh --preflight [--shards ...]   # only the checks a record run makes first
scripts/release/record-local-gate.sh --status                     # which shards are signed and reusable for HEAD
scripts/release/record-local-gate.sh --shards --open-pr [--issue N]   # and open the record PR (never merges it)
```

The gate takes a while (the recorder prints the wall time). Start it and go
and do something else.

A full `scripts/ci-local.sh` on a Mac ends INCOMPLETE unless it is asked to
run the Chromium lane there (`RETND_UI_BROWSER_ALLOW_LOCAL=1`, through the
Playwright lock): heavy steps stay off the Mac, so the `ui-browser-*` shards are
ledgered with the command that runs them on MARS
(`scripts/release/run-gate-shard.sh ui-browser-2 --host mars`, which is also
where the runner sends those shards when no host is given).

The browser specs in `ui/shared/e2e` are split into the shards `ui-browser-1`
to `ui-browser-4`, and the assurance UI self-test is the shard
`ui-browser-selftest`. The lane lists the spec files by name and gives each file, heaviest
first (ties by name), to the lightest slice so far, using each file's 2026-12-19 MARS seconds
(`MARS_SPEC_SECONDS_2026_12_19` in `scripts/bdtools/e2e/ui_slices.py`); a file that table does
not know costs the mean of the timed ones. `n` slices come from the number of
`ui-browser-<number>` lines in `scripts/release/gate-shards.txt`. After a
green slice the lane reads Playwright's report and fails the slice unless the
spec files that reported a test are exactly its assigned files, so a slice that
ran fewer files, or someone else's, is a FAILED shard. The verifier needs every
manifest shard signed for the tree, so the signed slices together are every
spec file. A serial run walks the slices in order.

## Verdicts and exit statuses

The last line of a run is one of three verdicts, and the exit status matches:

| verdict | exit | meaning |
| --- | --- | --- |
| `==> ci-local: ok` | 0 | every step ran and passed; the only verdict the recorder accepts and the only one a commit should carry |
| `==> ci-local: INCOMPLETE` | 3 | nothing failed, but something did not run: a skip variable was set, Docker was missing, a toolchain did not match its pin, a lane could not be judged. The ledger above the verdict lists what. Not merge evidence |
| `==> ci-local: FAILED` | 1 (or whatever the failing command returned) | a step failed |

`scripts/ci-local.sh --list-shards` prints the shard names and `--shard <name>` runs only that shard's steps (an empty or unknown name exits 2, and it does not combine with `CI_LOCAL_FAST=1`). A shard's verdict names it, as in `==> ci-local: ok (shard core-docker)`, so a shard log cannot pass for a full run. Every step heading carries a UTC clock, and a `==> step clock:` line comes just before the verdict. The e2e drivers (the three-machine rig, the e2e gate, the two-machine proof, the machine tier, the ui-browser lane) stamp their own phases the same way, `[UTC, previous step Ns]`. A browser lane run also leaves `.e2e-gate/web-ui-ids.txt` (one case id per line, from the suite's `--list`, project included) and a Playwright blob report in `.e2e-gate/web-ui-artifacts/blob-report/`, beside the JSON report it always wrote. The release e2e (`scripts/release-e2e.sh`) runs the same command with `--full`: all of Suite A in place of the smoke slice, and Suite C last, in a sibling container from `scripts/e2e/suite-c.Dockerfile` (the ui-browser lane's pinned Playwright image with Go added), with the tree mounted read-only and `retnd` and `retnd-web` built for that container. Inside it Suite C runs under a stall check and a hard cap (`RETND_SUITE_C_STALL`, 600 s without output, and `RETND_SUITE_C_TIMEOUT`, 2700 s, with the container also bounded at the cap plus 900 s from outside), fenced by `RETND_SUITE_C_CPUS` (4) and `RETND_SUITE_C_MEMORY` (6g, no swap), and `RETND_SUITE_C_PLATFORM` names the platform when the daemon's own is not wanted. A stall or the cap is a FAILED run, a container that cannot be prepared is INCOMPLETE. Its report is judged by the same ratchet against `scripts/e2e/known-red-suite-c.txt` (pinned to the same retnd-tests sha, entries `flaky` until an amd64 host has run it, with no blocking files). `.e2e-gate/suite-c-lane.json` is its result. Suite W and Suite D follow it, retnd-tests' `make suite-w` and `make suite-d`, each in its own sibling container from `scripts/e2e/suite-wd.Dockerfile` (Go with the docker client) and each with its own fence: `RETND_SUITE_W_STALL` and `RETND_SUITE_D_STALL` (600 s without output), `RETND_SUITE_W_TIMEOUT` (1200 s) and `RETND_SUITE_D_TIMEOUT` (1800 s), the container also bounded at the cap plus 900 s from outside, `RETND_SUITE_W_CPUS` (4) and `RETND_SUITE_D_CPUS` (2), `RETND_SUITE_W_MEMORY` (6g) and `RETND_SUITE_D_MEMORY` (4g, no swap), and `RETND_SUITE_W_PLATFORM` and `RETND_SUITE_D_PLATFORM` for a platform other than the daemon's. Suite D gets the host network and the docker socket for its two S3 servers and runs as root in its container. Those two servers are siblings on the same daemon, so its fence does not cover them, and a Suite D run that is killed (its stall, its cap, a signal or the outer bound) removes the ones it started, found by their label since its own container; a run that ends on its own leaves that to the suite, so a second Suite D on the same daemon keeps its servers. Suite W builds the 0.8.1 release from source inside its own, so it needs the network. No daemon is INCOMPLETE, a stall, the cap or a red case is FAILED, and there is no known-red list and no switch for either: a release run cannot turn them off and still be stamped. `scripts/e2e/run-tests-repo-gate.sh --suite-w` and `--suite-d` run just those steps, and `.e2e-gate/suite-w-lane.json` and `.e2e-gate/suite-d-lane.json` are their results. The arm64 half is one run of each by hand on the Mac at the release tree, with its log, both shas and the date in the release PR; the gate does not run it.

Only a step that declares itself INCOMPLETE through the ledger may end a run
at 3. A stray exit 3 from a command the gate did not mark is read as FAILED.

A step the stall watchdog stopped ends the run `==> ci-local: FAILED (STALLED: <step>, <why>)`
with exit 1 (#1540). Every step is watched from the first one on: no output
for `RETND_GATE_STALL_MIN` minutes, or a run past the step's hard cap (1.5
times the longest of the last three durations this host recorded for it,
never less than `RETND_GATE_STEP_CAP_FLOOR_MIN` or two of the step's own stall
windows, or `RETND_GATE_STEP_CAP_MIN` when there is no record), and the watchdog prints the last 40 lines the step
printed, its processes and the containers labelled
`retnd-test=<this worktree's owner>`, stops the processes (TERM, then KILL
after `GATE_STALL_GRACE` seconds), removes those containers and ends the run.
Containers a step starts without that label (the e2e and two-machine rigs)
are left to that rig's own sweep on the next run.

A step's clocks start once it holds the gate lock, and the browser step's
start again once it holds the Playwright lock. The gate lock wait has its own
limit (`GATE_LOCK_TIMEOUT`); the Playwright lock waits on a live holder for
ever, so that wait is bounded by `RETND_GATE_STEP_CAP_MIN` and past it the
step ends STALLED. A step that ends having added to the skip ledger (the e2e lane
exiting 3, a self-test left out for memory) is not recorded, because it took
less time than the step does. Durations are recorded in
`<git common dir>/ci-local-step-durations.<host id>`, the host id being
`RETND_GATE_HOST_ID`, else the hostname. A hostname of twelve hex digits is a
container's own id and changes every run, so under it nothing is recorded;
`scripts/ci-docker.sh` names the gate container `ci-docker-<host>` and copies
a remote run's record back into this checkout's git dir. While the watchdog
runs, the gate's output goes through `tee` into the log it measures, so a
step sees a pipe rather than a terminal. A step can override its limits with
`gate_step "<heading>" --stall-min N --cap-min N`: the core `go test` steps
take `--stall-min 50`, because `go test` prints a package only when it ends,
and the browser step `--stall-min 30`, because its rig builds the Playwright
image with `docker build -q`.

## Variables the gate reads

| variable | default | what it does |
| --- | --- | --- |
| `CI_LOCAL` | set to `1` by the gate | tells fixtures they run under the gate: a skip that would be tolerated on a developer's machine is a failure here. Load-bearing in `core/tests`; never rename it |
| `CI` | set to `1` by the gate | the conventional "non-interactive" flag. vitest picks its non-interactive reporter from it, Playwright stops retrying (and refuses a `.only` only where the config sets `forbidOnly` from it, as `ui/shared/e2e/playwright.config.ts` does; the Chromium lane also passes `--forbid-only`), and `core/tests/machines` keys a refusal on it |
| `CI_LOCAL_FAST` | `0` | `1` skips the Docker suites, the cross-compiles, the production builds, the browser suite, the Chromium lane and the gate's own self-test. Always INCOMPLETE; for an iteration loop, never for evidence |
| `CI_LOCAL_FULL` | `0` | `1` makes `.husky/pre-commit` run the full gate (`scripts/ci-local.sh`) instead of the fast tier. A green full run is the only thing that leaves a commit with no `Local-Gate` trailer |
| `CI_LOCAL_TIER` | `full` under `ci-local.sh`, `fast` under `ci-fast.sh`, unset by hand | which tier is running. `core/tests/compat` stands down its live GitHub check under `fast` (see Tiers). Do not set it yourself |
| `CI_LOCAL_FAST_JS_INSTALL` | `0` | `1` makes the fast tier install an uninstalled JS workspace that a changed path is in, instead of refusing. `scripts/merge-gate.sh` sets it, since its worktree is always fresh |
| `CI_FAST_LOCK` | `1` | `0` turns off the fast tier's queue, the lock and the load wait both (Tiers). It still runs at nice 10 with `GOMAXPROCS=4` and `go test -p 2`. `scripts/merge-gate.sh` sets it |
| `CI_FAST_LOCK_TIMEOUT` | `1800` | seconds a fast-tier run waits for `ci-fast.lock` before it goes ahead without the lock, out loud |
| `CI_FAST_LOAD_WAIT` | `600` | the most seconds a fast-tier run waits for the 1-minute load to come down to the core count before it goes ahead anyway. `0` skips the wait |
| `CI_FAST_LOAD_POLL` | `10` | seconds between the load wait's looks at the load |
| `CI_FAST_POLL` | `1` | seconds between attempts at `ci-fast.lock` while waiting for it |
| `CI_FAST_STALL_MIN` | `10` | alias of `RETND_GATE_STALL_MIN` for the fast tier, read for one more release. The `RETND_` name wins when both are set |
| `CI_FAST_CAP_MIN` | `30` | alias of `RETND_GATE_STEP_CAP_MIN` for the fast tier, read for one more release. The `RETND_` name wins when both are set |
| `CI_FAST_KILL_GRACE` | `10` | alias of `GATE_STALL_GRACE` for the fast tier, read for one more release. The `GATE_` name wins when both are set |
| `CI_LOCAL_SKIP_DOCKER` | `0` | `1` runs without a Docker daemon. The Docker-backed steps are ledgered and the run ends INCOMPLETE |
| `CI_LOCAL_SKIP_JS` | `0` | `1` skips the JS workspaces (lint, typecheck, unit tests, builds). INCOMPLETE |
| `CI_LOCAL_SKIP_E2E` | `0` | `1` skips the browser suite and the CLI smoke slice from retnd-tests. INCOMPLETE |
| `RETND_E2E_RIGS` | `auto` | `parallel` starts the fresh rig (the first-run specs) beside the browser half, `serial` runs it after as before, `auto` is `parallel` only on a Linux host with 12 GiB available and 8 cpus, so mars gets two rigs and the NAS one. The fresh rig is a child with its own `E2E_RUN_ID` and logs to `.e2e-gate/fresh-rig.log` |
| `CI_LOCAL_SKIP_TWO_MACHINE` | `0` | `1` skips the two-machine end-to-end backup proof (#356). INCOMPLETE |
| `CI_LOCAL_SKIP_UI_BROWSER` | `0` | `1` skips the Chromium lane: the browser spec slices in `ui/shared/e2e` and the assurance UI mutation self-test (#1532, #1537). INCOMPLETE |
| `RETND_UI_BROWSER_CPUS`, `RETND_UI_BROWSER_MEMORY` | `4`, `4g` | the Chromium lane's container fence (`scripts/e2e/ui-browser.sh`) |
| `RETND_UI_BROWSER_TIMEOUT`, `RETND_UI_BROWSER_STALL`, `RETND_UI_BROWSER_TEST_TIMEOUT` | `14400` for the specs and `2700` for the self-test, `600`, `60` | the lane's hard cap, the seconds without output after which a run counts as stalled and is killed, and the per-test timeout for the specs. Hitting any of them is a FAILED run. A green specs run also fails when it skipped anything but the `E2E_VIDEO` recordings (`scripts/bdtools/e2e/ui_skips.py`, #1588) |
| `RETND_UI_BROWSER_SOAK` | unset | `1` makes a `specs` run print one `soak-result` line per test from the Playwright report, which `scripts/e2e/ui-soak.sh` reads to build its table of tests that failed in any run (#1672). Nothing in the gate sets it |
| `RETND_UI_BROWSER_PLATFORM` | the daemon's own (`docker info` Architecture) | the platform named on the lane's pull and run, so a shared host's tag is never swapped for the other architecture |
| `RETND_UI_BROWSER_ALLOW_LOCAL` | `0` | `1` lets the Chromium lane run on a Mac, and then only through the Playwright lock. Unset, a Mac ledgers the step and names `run-gate-shard.sh <shard> --host mars` for the slice or self-test shard it was asked for, which is also where `run-gate-shard.sh` sends the `ui-browser-*` shards when no host is given |
| `RETND_UI_BROWSER_IMAGE` | the pinned `mcr.microsoft.com/playwright` digest | the image the lane runs in; its `vX.Y.Z` tag picks the `@playwright/test` it installs |
| `CI_LOCAL_SENTINEL` | `1` | `0` does not start the sentinel container the Docker steps use to prove the daemon is really serving |
| `CI_LOCAL_SENTINEL_IMAGE` | `alpine:3.20` | the image the sentinel runs |
| `CI_LOCAL_SELFTEST` | unset | set to `1` by the gate when it runs its own self-test, so a nested gate does not recurse into another self-test |
| `CI_LOCAL_RED` | unset | a reason of at least 12 characters. Lets `.husky/pre-commit` commit red tests without running the gate, provided every staged path is a test path and the branch is neither `main` nor `release`. The commit is stamped `Local-Gate: red <reason>` |
| `CI_LOCAL_GITHUB_LEDGER` | set by the gate | a file the gate creates when `gh` is missing or not logged in (`gh auth status` fails), as it is in the pinned container image. `core/tests/compat`'s BLOCKED-row citation check writes each row it could not ask GitHub about there and skips; the gate ledgers every line, so the run ends INCOMPLETE naming the rows. With no BLOCKED row nothing is written and nothing is ledgered. Outside the gate it is unset and a missing `gh` still fails that check |
| `CI_LOCAL_MEMORY_LIMIT_BYTES` | unset (measured) | stands in for the memory this run may use. The gate reads the cgroup limit, else the machine's memory, and refuses the encryption self-test in less than 9 GiB (its two copycrypt controls allocate several GiB), ledgering it so the shard ends INCOMPLETE. The gate's own self-test sets it; nobody else should |
| `RETND_SELFTEST_SKIP_LEDGER` | set by the gate | a file the gate hands the agents and encryption self-tests. A control the host has no lane for (the Playwright lock, docker, node with `ui/shared`'s dependencies, the retnd-tests checkout; which controls need which is pinned in `scripts/bdtools/<x>/lanes.txt`) is not run and written there, and the gate ledgers every line, so the shard ends INCOMPLETE naming it. Run by hand without it, a self-test that skipped anything exits 3. `--check-anchors` and `--record` runs skip nothing |
| `CI_LOCAL_LOCK` | `1` | `0` runs the Docker-backed steps without the gate lock (below) |
| `CI_LOCAL_LOCK_DIR` | `<git common dir>/ci-local.lock` | where the lock lives. Shared by every worktree of a checkout, which is the point |
| `GATE_LOCK_POLL` | `5` | seconds between attempts while waiting for the lock |
| `GATE_LOCK_TIMEOUT` | `7200` | seconds a run waits for the lock before refusing (FAILED, with the holder's pid, host and worktree and the `rm -r` that breaks it) |
| `GATE_LOCK_STALE_AFTER` | `600` | a lock whose holder cannot be judged (another host's pid, a lock from before a reboot, no pid file) is reclaimed once it is this old. A lock whose holder is a dead pid on this host and boot is reclaimed at once |
| `RETND_GATE_STALL_MIN` | `10` | minutes a step may print nothing before the stall watchdog stops it and the run ends `FAILED (STALLED: ...)`. Fractions are fine; `0` turns the no-progress check off |
| `RETND_GATE_STEP_CAP_MIN` | `180` (`30` in the fast tier) | the hard cap, in minutes, of a step this host has no recorded duration for (every step, in the fast tier). `0` turns the hard cap off; both at `0` turn the watchdog off |
| `RETND_GATE_STEP_CAP_FLOOR_MIN` | `20` | the least hard cap a recorded step gets, in minutes: its cap is 1.5 times the longest of its last three records, or this, or two of the step's own stall windows, whichever is most. Turning the stall check off (`RETND_GATE_STALL_MIN=0`) does not lower it below this |
| `RETND_GATE_HOST_ID` | the hostname | the name step durations are recorded under (`ci-local-step-durations.<id>` in the git common dir). Set it where the hostname changes from run to run; a hostname of twelve hex digits (a container's id) records nothing without it |
| `RETND_GATE_HOST_OS` | `uname -s` | the OS the run started on. `scripts/ci-docker.sh` sets it (a local run says this machine's OS, a `--host` run says `Linux`) because `uname -s` inside its container is always `Linux`; the Mac rule for the Chromium lane keys on it, so a by-hand `ci-docker.sh` run on a Mac ledgers the lane like a native one. Either `uname -s` or this saying `Darwin` makes the run a Mac |
| `GATE_DOCKER_INFO_TIMEOUT` | `120` | seconds the daemon probe (`docker info`) may take before the daemon counts as not reachable, so a wedged daemon cannot hang a step that holds the gate lock |
| `GATE_STALL_POLL` | `15` | seconds between the stall watchdog's looks at the log |
| `GATE_STALL_GRACE` | `10` | seconds between the TERM and the KILL the watchdog sends a stalled step's processes |
| `GOLANGCI_LINT_DIR` | unset | a directory to put ahead of `PATH` so a specific golangci-lint wins over Homebrew's |
| `GOLANGCI_LINT_VERSION` | from `scripts/ci/pins.env` | the linter the gate is pinned to. A run with another version is ledgered INCOMPLETE and the release check refuses its record. `scripts/ci-docker.sh` builds the image with it |
| `NODE_MAJOR` | from `scripts/ci/pins.env` (22) | the Node major the recorder's preflight wants first on `PATH` when anything runs on the Mac. A Node of another major is refused before the run starts (#1672) |
| `RUFF_VERSION`, `MYPY_VERSION` | from `scripts/ci/pins.env` | the ruff and mypy `scripts/ci-docker.sh` builds into the gate image (with `python3-yaml`), so the Python lint step runs there instead of being ledgered. The gate itself uses whichever ruff and mypy are on `PATH` |
| `CI_DOCKER_HOST` | unset | `user@host` or `ssh://user@host[:port]`: run `scripts/ci-docker.sh` on that machine's Docker daemon. `--host` on the command line wins. A remote `DOCKER_HOST` without it is refused, because the gate's bind mounts would be empty on the other machine |
| `CI_DOCKER_REMOTE_DIR` | `/work/nas-work` for `devshell@` hosts, else `$HOME/workspace/nas-work` there | the parent of the one scratch directory a remote run uses |
| `CI_DOCKER_MIN_FREE_MB` | `20480` | a remote run refuses, before sending anything, when the scratch parent has less free space than this |
| `CI_DOCKER_KEEP_CACHE` | `0` | `1` keeps the toolchain image and the cache volumes on the remote after the run, for a faster next one. By default a remote run removes what it created |
| `CI_DOCKER_CACHE_SCOPE` | unset | a run's own name for the image and cache volumes: `retnd-ci:<dockerfile>-u<uid>-<scope>` and `rcm-ci-u<uid>-<scope>-*` instead of the names every session on the host shares. Lowercase letters, digits and dashes. `--cache-snapshot` and `--cache-remove-new` need one and only look at that scope's names. `record-local-gate.sh --shards` sets `rec-<UTC time>-<pid>` |
| `CI_DOCKER_SYNC` | `rsync` | `tar` copies the tree with tar over ssh, for a host that has no rsync. The default tries rsync first and falls back to tar, with a message, when the receiver refuses it (the UGREEN NAS answers `cannot stat destination ... (in home)`: its receiver reads `/home/rom/...` as a path under the home module, where `/home/rom/rom` is a file) |
| `CI_DOCKER_MEMORY` | `12g` | memory limit of the gate container; memory-swap is set to the same value, so it gets no swap. Clamped to the daemon's total memory (#1373). `run-gate-shard.sh` asks for `3g` and 2 cpus for each `ui-browser-*` shard (#1588, #1672) unless you name a fence |
| `CI_DOCKER_CPUS` | `6` | CPU quota of the gate container. Clamped to the daemon's CPU count, because Docker refuses more (#1373). The container also gets `--pids-limit 4096`. A daemon that cannot limit swap gets one `ci-docker: WARNING` line and the run carries on |
| `RETND_PW_LOCK` | `/Users/rom/workspace/xdg-pw-lock.sh` | the Playwright lock the browser gate runs through on a Mac. When nothing executable is there the gate runs without it and prints `browser gate running without the Playwright lock` |
| `RETND_GATE_KEY` | `~/.ssh/retnd-release-attest` | the private key the recorder signs the record with |
| `RETND_GATE_KEY_WAIT_MIN` | `30` | minutes `record-local-gate.sh --shards` waits for the signing key (a passed shard that cannot be signed, or a shard about to start with the key gone) before the shard ends INCOMPLETE. It prints "key not available, run ssh-add, waiting" and retries every `RETND_GATE_KEY_POLL_S` seconds (`15`). Fractions are fine |
| `RETND_GATE_SHARD_RUNNER` | `scripts/release/run-gate-shard.sh` of the recorded tree | the script `record-local-gate.sh --shards` runs once per shard: `<runner> <shard> [--host H]`, its output is the shard's log, its last verdict must be `==> ci-local: ok (shard <name>)`. Shards come from `scripts/release/gate-shards.txt`; each passing one is signed on the Mac and the aggregate is schema `retnd.local-gate/2` (#1455) |
| `RETND_TRUST_REF` | `origin/main` | the reference whose `provenance/allowed_signers` the verifier compares the commit's copy with. The recorder's preflight reads the release key from the same place |
| `CI_DOCKER_SHARE_HOST` | `auto` | `1` runs the `scripts/ci-docker.sh` container with `--network host` and the daemon host's `/tmp` mounted at `/tmp`; `0` runs it on the default bridge with a private `/tmp`. `auto` picks `0` when `docker info` says Docker Desktop and `1` for any other daemon (below) |
| `RETND_RUN_ID` | the gate container's name | The run id `scripts/ci-docker.sh` labels its containers with (`retnd.run=<id>`) and hands the tests, which label theirs the same way; on every exit, TERM included, it removes whatever still carries it. The release e2e shard runner sets one per shard and removes by it too, after a watchdog kill as well. Letters, digits, dot, dash and underscore only |
| `CI_DOCKER_STOP_GRACE` | `10` | Seconds a TERM'd run gives the gate container to stop on its own before it is removed |
| `GOTOOLCHAIN` | derived | the gate exports the Go its golangci-lint was built with, so the linter can read the export data. Set it yourself only to run the whole gate on one toolchain |
| `GOFLAGS` | unset | the recorder refuses a value that narrows tests (`-run`, `-skip`, `-short`, `-count=0`, `-failfast`, `-bench`, `-fuzz`); the gate itself does not read it |
| `RETND_TEST_OWNER` | the worktree's path | the owner stamped on every test container and network (`retnd-test=<hash>`). `dockerlease` sweeps only this owner's leftovers, so one lane never removes another's fixture. Set it to drive two owners from one worktree |
| `PUBLISH` | `false` in the release workflow | `true` makes `verify-local-gate.sh` refuse (exit 1) rather than report. `false` prints a dry run: what would have passed or been refused |

The recorder refuses to start with any `CI_LOCAL_*` set, because every one of
them weakens the run it is about to vouch for.

## Running the gate on another machine

`scripts/ci-docker.sh --host ssh://user@host` (or `CI_DOCKER_HOST`) sends the
gate to another machine's Docker daemon, so several gates do not all load one
laptop. Pointing `DOCKER_HOST` there by hand does not work: the gate bind
mounts paths under the repo, the daemon reads them from its own disk, and
docker turns a missing path into an empty directory rather than an error. So
the script copies first. It checks the free space, copies the files git knows
about (tracked, plus untracked that are not ignored, minus `.env*`, `.npmrc`,
`.netrc` and `.git-credentials`) and the git dir (without its config and
hooks) into one scratch directory, runs the unchanged gate there as the remote
user, streams the output and returns the gate's exit status. Afterwards it
removes the scratch directory, the toolchain image if the run built it, and
the cache volumes it created (`CI_DOCKER_KEEP_CACHE=1` keeps them). With
`--keep-on-failure` (`--keep-on-failure <path>`, right after `--host`), a run that exits non-zero
first copies what it left under `<path>` in the scratch copy back into
`<git common dir>/ci-docker-kept/<scratch name>/`: the `*.json` reports two
levels down, the rig's `validate-*.txt` and every `test-results` directory
holding a failure (`trace.zip`, `test-failed-*.png`, `error-context.md`).
`--keep-max-mb` caps it (1024 by default) and names what it leaves out, a
failed copy is a warning, and the exit status stays the command's. A green
run keeps nothing. `scripts/release-e2e.sh` passes `--keep-on-failure
.e2e-gate` and prints the kept directory on a red run (#1451). A record run keeps
the image and caches for its own length instead (#1672 P1.8): `record-local-gate.sh --shards`
names the run with a `CI_DOCKER_CACHE_SCOPE` of its own, asks each remote host what it has
under that scope with `ci-docker.sh --host <target>` and its `--cache-snapshot` mode (it writes
the scope's image and cache volumes that exist to a file, ships and runs nothing), sets
`CI_DOCKER_KEEP_CACHE=1` and the scope for the shards, so the image is built and the npm trees are
installed once per host, and when the shards are done, and on every exit path (a failed shard, INT,
TERM), runs its `--cache-remove-new` mode once per host, which removes only what carries the
scope and the snapshot did not have. The scope is what keeps it off everything else: the e2e run
beside the record, or any other session, uses the shared names, and the cleanup never looks at
those. A cleanup that fails prints `CLEANUP FAILED on <host>` with the command to run by hand.
A host that cannot be read keeps nothing, and a tree with no `gate-hosts.txt` keeps nothing.
The Go build and module caches are content-addressed and the image comes from the same pins, so I
see no way for the shared cache to change a verdict, but it is shared state between the shards of
one tree. When the
remote's non-interactive `PATH` has no `docker` but `/usr/local/bin`,
`/opt/homebrew/bin`, `/usr/bin` or `/snap/bin` does (MERCURY: Homebrew and
colima), a stand-in `ssh` on this machine's `PATH` calls it by that path for
the run; nothing changes on the remote. Before anything runs, locally or
remotely, the script checks from inside a container that the repository mount
is not empty and refuses with a named error if it is (colima's dockerd can
resolve the Mac's home on its own disk and mount an empty directory instead). No
environment variable is passed to the container and no token is written on the
remote. Only `ssh`, `docker` and writes into the scratch directory happen on
the host. The remote platform defaults to `linux/amd64` (`RCM_CI_PLATFORM`
overrides). The gate lock is per copy, so two remote runs on one host are not
serialized against each other; pick different hosts, or run them one after the
other. `scripts/tests/ci-docker-remote.test.sh` drives all of this with
stand-ins for docker, rsync, tar and ssh.

### Linux daemons

A few things differ between Docker Desktop and a Linux host such as MARS or
the NAS (#1331). `scripts/ci-docker.sh` handles the first four itself, locally
or remotely, and the fixtures handle the last:

- **The socket's group.** Docker Desktop hands the socket into a container
  as `root:root 0660`; a Linux host has it as `root:docker`, with whatever
  gid that machine gave the docker group. The script reads the gid from
  inside a container (`stat -c %g /var/run/docker.sock`) and adds it with
  `--group-add`, so the gate runs as the host user and can still reach the
  daemon. On Docker Desktop that is still group 0.
- **Ports on the host's loopback.** `core/tests/machines` and the SFTP
  fixtures publish ports on the daemon host's `127.0.0.1` and dial them
  there, which a container on the default bridge cannot reach. On a daemon
  that is not Docker Desktop the container gets `--network host`.
- **`/tmp`.** `core/tests/containerhooks` builds its runner layout under a
  short `/tmp` root and bind-mounts it into each hook container, so the
  daemon has to find the same path on its own disk. On a daemon that is not
  Docker Desktop the host's `/tmp` is mounted at `/tmp`. In remote mode,
  when that host's `/tmp` is tmpfs (MARS's is), `TMPDIR` points somewhere
  else: a `tmp/` directory in the shipped scratch copy, on disk and mounted at
  the same path inside and out, so temporary directories land there and go
  when the scratch copy does (#1580). Everything written to a tmpfs `/tmp`
  was memory charged to the gate container's fence that could not be swapped
  out, and the architecture self-test's tree copies got SIGKILLed that way.
  Tests that need the short root ask for `/tmp` by name and still get the
  host's. A host whose `/tmp` is on disk keeps `TMPDIR` as it was: on
  colima (MERCURY) the scratch copy reaches the VM through the Mac's file
  share, where a test that makes a named pipe would skip.

- **The scratch copy's modes.** A Linux account's umask is often 002, which
  left the remote scratch directories group-writable, and the SSH key checks
  refuse a key under any group-writable directory. Remote mode makes them
  under umask 022 and runs `chmod go-w` on them after the copy.
- **The open-file limit.** Debian's `docker.io` hands containers
  `LimitNOFILE=infinity` (1073741816 descriptors). The SFTP fixture's sshd
  closes every descriptor up to that limit before it starts the sftp
  subsystem, so each connection authenticated and then sat for minutes, and
  the SFTP suites looked hung in rclone's connection setup. The fixtures in
  `core/tests/machines` now start their sshd with `--ulimit
  nofile=1024:524288`, the default Docker Desktop and current Docker Engine
  already use.

One difference nothing here can paper over: the UGREEN NAS's home volume
creates every new file as 0777 whatever the umask or the mode asked for (a
later `chmod` does stick). `ssh-keygen` never chmods what it wrote, so the
SFTP fixtures' client keys come out 0777 and the key checks refuse them.
From a scratch copy under `~/workspace/nas-work` the SFTP suites cannot be
judged on the NAS; run them on MARS or MERCURY.

Docker Desktop keeps the bridge and its private `/tmp`: there `--network
host` is the VM's loopback rather than the one ports are published on, and a
`/tmp` mount would cross the file-sharing layer, where unix sockets cannot be
made. `CI_DOCKER_SHARE_HOST` overrides the choice.

The pinned image carries no `gh` and no credential, on purpose, so the check
that asks GitHub whether every BLOCKED conformance row still cites an open
issue cannot run in it. The gate ledgers those rows (`CI_LOCAL_GITHUB_LEDGER`
above) and the run ends INCOMPLETE, never ok, while any row is BLOCKED. Run
that check where `gh` is logged in: `cd core && go test ./tests/compat -run
TestEveryBlockedRowCitesAnIssueThatIsStillOpen`.

## The gate lock

The Docker-backed steps of every lane in a checkout run one at a time, under
a lock at `CI_LOCAL_LOCK_DIR` (default `ci-local.lock` in the shared git
dir). The lock is a symlink pointing at a directory beside it that belongs to
the holder alone, `ci-local.lock.<pid>.<checksum>`, holding `pid`, `host`,
`boot` and `where`, so a waiter can say who holds it and judge whether that
holder is still alive. The holder writes its directory first and makes the
symlink with `ln -s`, which is atomic and fails if anything is there, so the
lock is never visible without its holder's identity. Reclaiming a dead
holder means winning the rename of that holder's own directory, which exactly
one waiter can; only the winner removes the dead symlink. A plain directory
at the lock path is a lock an older gate left and is reclaimed by the same
rules. A run releases the lock on every exit path, including a signal.

The same code takes any named lock: `gate_lock_acquire NAME` links
`NAME.lock` in the shared git dir, with its own holder directory and its own
state, so the Docker lock a `gate_step` gives back and a lock the run holds
across steps do not touch each other. The fast tier's queue is
`gate_lock_acquire ci-fast`. A link whose holder directory is gone (a run
killed between its two renames) is reclaimed after a few polls, for every
name. The wait takes a timeout, a poll, a say-every and, for a queue that must
never block a commit for good, `--proceed-unlocked`, which goes ahead without
the lock at the timeout and says so.

## Tiers

There are two, since #1361. The full gate took the better part of an hour,
so on every commit it was bypassed: all 28 PRs of EPIC N and EPIC T merged
carrying `Local-Gate: unverified`, and `main` went red with nobody having
run anything. The split puts a check people keep switched on in front of
every commit, and the long one where it is merge evidence.

| | fast tier | full gate |
| --- | --- | --- |
| script | `scripts/ci-fast.sh` | `scripts/ci-local.sh` |
| runs | `.husky/pre-commit` (on the staged paths), `scripts/merge-gate.sh` (on a PR's changed paths) | `CI_LOCAL_FULL=1` in the hook, `scripts/ci-docker.sh`, `scripts/release/record-local-gate.sh` on the release PR |
| checks | the anchors check and the contract drift check; gofmt on the changed Go files; `go vet`, `golangci-lint` and `go test` on the packages those files are in; `core/tests/compat` when `docs/conformance/` or an EPIC spec changed; `core/tests/deploymentdiff` when a file it digests changed (the compose files, the Unraid templates, the TrueNAS catalog, the packaging manifests); `distribution/packaging` and `distribution/compose` when a distributed artifact they hash or read changed (those files, `container/`, `LICENSE`, `NOTICE`, the icons, `provenance/`'s checked-in record, the `ui/shared` lockfile); `bash -n` and shellcheck on changed shell, ruff on changed Python under `scripts/` and `mypy --strict` on the changed files of the typed subset (`scripts/bdtools`, `scripts/deploy`, `embed_compose.py`, #1647); typecheck, eslint (and the vitest suite for `ui/shared`) for a JS workspace a changed path is in | everything above for the whole tree, and the Docker suites, `-race`, the cross-compiles, the production builds, the browser and two-machine lanes, the structure proofs and the gate's own self-test |
| JS deps | only needed when a changed path is in that workspace, so a fresh worktree does not block a Go-only or docs-only commit | every workspace, or a refusal (#160) |
| trailer | `Local-Gate: fast` | none |
| merge evidence | no | yes, and the only kind a release accepts |

The fast tier ends in the same three verdicts as the full gate. It goes
INCOMPLETE (exit 3) when something that applied could not run: no
`golangci-lint`, a Docker-backed package with no daemon, a `go.mod` or
`go.sum` change (it vets the module and ledgers the rest), a JS workspace
skipped with `CI_LOCAL_SKIP_JS=1`. The hook commits on 3 and stamps
`Local-Gate: incomplete <what>`; `scripts/merge-gate.sh` does not.

The fast tier's heavy part queues (#1544). Every worktree of a clone runs
the hook, so the Go and JS sections first wait while the 1-minute load is
above the core count (`CI_FAST_LOAD_WAIT`, at most 600 seconds, then it goes
ahead), then take `ci-fast.lock` in the shared git dir and run at nice 10 with
`GOMAXPROCS=4` and `go test -p 2`. A second run says who it waits for;
`readlink "$(git rev-parse --git-common-dir)/ci-fast.lock"` names the holder
and the directory it points at holds the pid and the worktree. A wait past
`CI_FAST_LOCK_TIMEOUT` goes ahead without the lock, out loud, because a hook
that can wait forever is a hook people skip. A Docker-backed package gives the
fast lock back while it waits for the full gate's Docker lock and takes it
again afterwards. `CI_FAST_LOCK=0` turns off the lock and the load wait, and
`scripts/merge-gate.sh` sets it: it runs exactly one fast tier, so waiting
behind an hour of commits would only delay the merge status.

The fast tier has no lock or watchdog of its own. Its queue is the library's
named lock (`gate_lock_acquire ci-fast`, above) and every step runs under
the library's stall watchdog, so a stalled step ends the run
`==> ci-local: FAILED (STALLED: <step>, <why>)`, as in the full gate. The
knobs are `RETND_GATE_STALL_MIN` (10), `RETND_GATE_STEP_CAP_MIN` (30 in the
fast tier, 180 in the full gate) and `GATE_STALL_GRACE`. Go's `vet`,
`golangci-lint` and `test` print nothing until they finish, so their quiet
limit has a floor (20 minutes, 22 for `go test`, 47 for the Docker-backed
packages, whose cap is at least 50). `CI_FAST_STALL_MIN`, `CI_FAST_CAP_MIN` and
`CI_FAST_KILL_GRACE` still work as aliases of those three for one more release
and then go; when both names are set the `RETND_`/`GATE_` one wins.

`TestEveryBlockedRowCitesAnIssueThatIsStillOpen` (`core/tests/compat`) asks
GitHub for live issue state, which is nothing a commit changes. #1310 was
closed by hand a minute after the last EPIC T merge and turned `main` red
with no commit at all. It now runs in the full gate and not in the fast
tier, which exports `CI_LOCAL_TIER=fast` and gets an explicit skip. Run by
hand it still asks, and its offline half, `TestTheBlockedCitationGuardCanFail`,
runs in both tiers.

## The hooks path

`.husky/pre-commit` refuses to run when `core.hooksPath` is an absolute
path, resolves to another checkout's `.husky`, or when the hook being run is
not this checkout's own `.husky/pre-commit`. A stale checkout's hook once
ran in every worktree: no red-tests route, no stamping. The refusal names
the fix, `bash scripts/install-hooks.sh`, which sets the relative `.husky`.

## Pre-merge check

`scripts/merge-gate.sh <pr>` and `docs/reference/merge-gate.md`: the fast
tier run against a PR head and posted as the `retnd/local-gate` status, for
branch protection to require.

## Commit trailers

| trailer | written by | meaning |
| --- | --- | --- |
| `Local-Gate: unverified` | `.husky/prepare-commit-msg` | the gate never saw this tree: `--no-verify`, a missing hook, or a working tree that differed from the index when the hook ran |
| `Local-Gate: fast` | `.husky/prepare-commit-msg` | the fast tier passed on this tree; the full gate did not run |
| `Local-Gate: red <why>` | `.husky/prepare-commit-msg` | a `CI_LOCAL_RED` commit of test files only, with the reason given |
| `Local-Gate: incomplete <what>` | `.husky/prepare-commit-msg` | the gate ran and ended INCOMPLETE; `<what>` is the first ledger entry |
| (no trailer) | | the full gate ran on this exact tree and said ok |
| `Release-Gate-Override: <why>` | a person, on a release commit | lets `verify-local-gate.sh` pass a commit whose record does not. At least 12 characters; permanent, because `release` is append-only |

## The record

`scripts/release/record-local-gate.sh` runs the full gate in a clean worktree
of HEAD and, only on `==> ci-local: ok`, writes:

- `provenance/local-gate.json`, schema `retnd.local-gate/1`: `gate_tree` (the
  tree of the commit minus these three files, from `scripts/release/gate-tree.sh`),
  `head`, `result`, the ledger, `started_at`, `duration_s`, the `tools` the
  run printed (`go`, `node`, `golangci_lint`, `docker`), `log_sha256`,
  `web_ui_lane` and the run's `env`;
- `provenance/local-gate.log`, the gate's full output, with home directories
  scrubbed. The recorder refuses to write a log that carries a token;
- `provenance/local-gate.json.sig`, the ssh signature over the record
  (`ssh-keygen -Y sign -n retnd-local-gate`).

**The record run is native, and the container limit does not reach it.** The recorder runs
`scripts/ci-local.sh` on the Mac, by design, and macOS has no cgroups, so the memory, swap
and CPU limit of `scripts/ci-docker.sh` cannot apply to that run. The browser part goes
through the Playwright lock and Docker work is bounded by the Docker Desktop VM. This is a
documented limit, not something the recorder enforces.

`scripts/release/verify-local-gate.sh <commit>` is what `release.yml` runs:
the record's `gate_tree` must equal the commit's gate tree, `result` must be
`ok`, the log's hash must match, Go must agree with `core/go.mod` at
major.minor and golangci-lint with `scripts/ci/pins.env`. The schema id is
versioned so a future record shape can be refused by name rather than
misread.

## The recorder's front door

`record-local-gate.sh` checks everything a run needs before it makes a
worktree (#1672). Every record run does it first; `--preflight` does only
that and exits 0, or 2 with every refusal and its fix printed at once.
`--preflight --shards --host mars` checks for that placement.

`--shards` also takes the scheduler's placement options, unchanged and in the same words as
`gate_shards.py` has them (`docs/reference/gate-scheduler.md`): `--place <shard>=<h>[,<h>...]` and
`--drain <h>` (both repeatable), `--hosts <h>[,<h>...]` and `--hosts-table <file>`. The recorder
hands them to `gate_shards.py run` and to the `targets` call that picks the hosts whose toolchain
image and caches it snapshots, so a drained host is never snapshotted or cleaned. Without
`--shards`, and with `--status`, they are refused like `--only`. With any of them the preflight asks
`gate_shards.py place` (it makes no ssh) where every shard would run, refuses with its message when
it refuses (mercury, a host the table doesn't have, a shard left with no host), probes the remote
hosts it names, and asks for the local Docker, Node and `gh` only when it places a shard on the Mac. A relative `--hosts-table` is read from the top of the clone, where the
recorder runs, not from the directory you typed it in.

| check | when |
| --- | --- |
| the guards above: a clean tree, `core.hooksPath`, no `CI_LOCAL_*`, no narrowing `GOFLAGS`, no non-amd64 `DOCKER_DEFAULT_PLATFORM`, `python3`, `ssh-keygen`, the key file | always |
| `origin/release` and a `v*` tag are in the clone | always |
| `provenance/allowed_signers` at HEAD equals the `RETND_TRUST_REF` copy | always |
| `RETND_GATE_KEY` is the key that copy trusts, `ssh-add -L` holds it, and a test signature in namespace `retnd-preflight` verifies (that namespace is not in `allowed_signers`, so the signature is worth nothing to a verifier) | always |
| no other recorder holds the lock | always |
| Node is `NODE_MAJOR`, `gh auth status` passes, `docker info` answers within `GATE_DOCKER_INFO_TIMEOUT` and names its architecture, a one-file `docker build` works (the buildx "layer does not exist" fault shows here; the fix it prints is `docker buildx prune -f`) | `--serial`, or any shard on the Mac |
| `RETND_PW_LOCK` is executable | `RETND_UI_BROWSER_ALLOW_LOCAL=1` and the browser steps on the Mac |
| load and free memory | on the Mac, a note only |
| the remote hosts, through `gate_shards.py probe` | shards on mars or nas, once that command exists; until then a note says the runner checks the host when the shard starts |

**One recorder per clone.** A record run takes
`<git common dir>/local-gate/recorder.lock` (same shape as the gate lock: a
symlink to the holder's own directory with its pid, host, boot, checkout and
start time) before it touches `.local-gate-worktree`. A second recorder exits 2
naming the holder and leaves the first one's worktree alone. A holder that is
dead on this host and boot (a `kill -9`) is reclaimed; one that cannot be
judged is refused with the `rm -r` that breaks the lock. `--preflight` and
`--status` never take it.

**`--status`** prints HEAD, the gate tree, the manifest and runner hashes, and
one line per shard of `scripts/release/gate-shards.txt`: `signed, reusable`,
`stale: <reason>` (the same reason the recorder would rerun it for), `not
signed` or `not run`, with the host, attempts and time of what ran. It reads
everything from HEAD with `git show`, makes no worktree, takes no lock and
writes nothing. When nothing is signed for this tree and another tree has
signed shards, it names that tree's head and prints `git diff --stat` from
there, which is what moved the gate tree. This is the way to ask: `git
rev-parse HEAD^{tree}` is not the gate tree. A `--shards` run prints the same
table before it starts.

While a shard runs, its output lands in `<shards dir>/<shard>.running.log` as it
arrives (#1672 P0.7), and `--status` shows that shard as `running, last output
<n>s ago: <its last line>`. The file is the raw output, so it is readable by its
owner only, and `--status` scrubs the line it shows the way the log is scrubbed
and withholds one that looks like a secret. The file is removed when the shard
ends. One left by a recorder that was killed shows as `interrupted` instead of
`running`. The signed
`log_sha256` is still over the scrubbed bytes of the complete output, taken after
the runner exits, and a running log is never an input to a later run: a leftover
from a killed run is overwritten by the next attempt.

**The JS workspaces** (`ui/shared`, `apps/common/tests`,
`apps/ugos/frontend/upk-proof`) are installed with `npm ci` in the record's
worktree by the serial path, and by `--shards` when any shard runs on the Mac.
A shard on mars or nas gets its install from `scripts/ci-docker.sh --deps`.

## Installing the hook

`scripts/install-hooks.sh` sets `core.hooksPath=.husky` in the checkout's
shared config, so every worktree runs `.husky/pre-commit` and
`.husky/prepare-commit-msg`. The gate warns at the top of every run when
the hook is not installed, since a hook cannot report its own absence.
