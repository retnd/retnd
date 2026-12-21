# The release environment

`scripts/release-env/` is what I needed on top of the repository's own scripts to record the 0.8.1
release gate on a MacBook (Apple silicon) and to pick a host for the remote release e2e. It is the
part of a larger local project that was actually run during that cut. It is not wired into the gate:
nothing in `scripts/ci-local.sh`, the recorder or `release.sh` calls it. Like every tracked file,
a change to it moves the gate tree, so edit it outside a freeze.

## Quick start

```
bash scripts/release-env/bootstrap.sh check     # read-only: names every known trap that is set
bash scripts/release-env/bootstrap.sh all       # check, SFTP fixture (arm64 only), pinned linter, image pre-pull, check again
bash scripts/release-env/gate-env.sh bash scripts/release/record-local-gate.sh --preflight --shards
bash scripts/release-env/probe.sh mars nas      # before a remote run; twice, five minutes apart
```

The release key is the one thing none of this sets up or reads. The owner loads it at the keyboard
(`ssh-add -t 12h ~/.ssh/retnd-release-attest`) and the recorder's `--preflight` checks it.

| File | What it does |
|---|---|
| `bootstrap.sh` | `check` (read-only), `fixture`, `linter`, `prepull`, `all` |
| `gate-env.sh` | runs a command with the environment the gate needs: the pinned linter and Node first on PATH, `GOLANGCI_LINT_DIR` and `DOCKER_DEFAULT_PLATFORM` unset, `VITEST_MAX_WORKERS=3`, `RETND_UI_BROWSER_ALLOW_LOCAL=1` |
| `probe.sh` | measures a host: 50 fsync'd writes, a 64 MiB direct write and `/proc/pressure/io`, plus the NAS's pressure when the host is MARS |
| `docker-compose.yml` | profile `fixtures-arm64` builds the SFTP fixture, profile `prepull` lists the third-party images the gate pulls mid-step |
| `common.sh` | sourced by the two above: reads the pins and finds the linter |
| `.env.example` | the two knobs (fixture commit, linter directory); copy to `.env`, which git ignores |

## Where the pins come from

- The linter version (`GOLANGCI_LINT_VERSION`) and the Node major (`NODE_MAJOR`) are read from
  `scripts/ci/pins.env`, and the Go the linter is built with from `core/go.mod`'s `go` line, the
  same command `scripts/ci-local.sh` prints in its install hint. Nothing here repeats them.
- The linter goes to `<git common dir>/release-env/bin/<os>-<arch>/`, outside the tree, so it is
  shared by every worktree and never lands in a commit or a Docker build context.
- The SFTP fixture commit is pinned once, in `docker-compose.yml`. Nothing else in the tree has it.
- The prepull image names I could not read from one place: each is a constant in the source that
  uses it (the compose file names the file beside each one). `bootstrap.sh check` fails when one is no
  longer named anywhere in the tree, so a bump there shows up as drift here.

## The traps it handles

- **The SFTP fixture has no arm64 image.** `core/tests/machines/source.go` picks `atmoz/sftp:alpine`
  by that tag and upstream publishes it for amd64 only, so on the Mac all 52 SFTP tests in
  `core-docker` failed with "no matching manifest". `bootstrap.sh fixture` builds upstream's source
  at the pinned commit natively and tags it. Never `docker pull` that tag on arm64.
- **Docker Hub allows 100 anonymous pulls an hour per address.** The failed fixture pulls spent it and
  everything returned 429 for an hour. `prepull` reads the limit first (a HEAD request spends
  nothing), refuses under 50 and pulls one image at a time.
- **Never export `GOLANGCI_LINT_DIR`.** `ci-local.sh` prepends it to PATH and the self-tests plant a
  fake linter on PATH, so the exported variable makes the real linter win. `gate-env.sh` puts the
  pinned linter on PATH and unsets the variable.
- **A linter of another version** (2.16.0 from Homebrew) ends every shard INCOMPLETE.
- **`DOCKER_DEFAULT_PLATFORM`** must be unset; the preflight refuses it, and `probe.sh` unsets it
  because the client would ask an amd64 daemon for an arm64 image.
- **Node** must be the pinned major; `gate-env.sh` puts the newest nvm install of it first.
- **Browser shards on the Mac** go through the Playwright lock (`RETND_PW_LOCK`,
  `docs/reference/local-gate.md`). Don't wrap the whole recorder in it.
- **MARS and the NAS share disks.** MARS's Docker root and `/work` are an iSCSI LUN on the NAS's two
  spinning disks, so heavy work on either stalls both. `probe.sh` passes a host on 50 fsync'd writes
  under 15 s, a 64 MiB direct write under 5 s and "full avg60" under 15, and for MARS the NAS's
  "full avg60" under 60. The fsync writes alone can't see the LUN; the direct write and the NAS
  reading are there for that.
- **Start conditions on the Mac.** Five-minute load under 10, 60 GiB free, Docker answering. Don't
  restart Docker Desktop, `brew upgrade`, prune images or retag `atmoz/sftp:alpine` during a record.

## The failure register (0.8.1)

Every testing-infrastructure failure that cost a run on the way to 0.8.1. "Proven" means I saw the
lock work on the host that failed. "Read from code" means it is written from reading the scripts and
has not been exercised. Locks marked *local* live in the part of the project that is not in the repo
(see the end).

| # | What we saw | Cause | Locked in | Proof |
|---|---|---|---|---|
| 1 | core-docker: 52 SFTP tests fail on the Mac, "no matching manifest" | upstream `atmoz/sftp:alpine` is amd64 only | `bootstrap.sh fixture`, `check` | proven: built from the pinned commit, the 52 tests green |
| 2 | every pull 429s for an hour | Docker Hub's 100 pulls an hour, spent by about 150 retries | `bootstrap.sh prepull`, `check` | partly: the limit probe and three pulls run by hand, the full list never pulled in one go |
| 3 | static, selftest-gate, selftest-encryption fail (about 70 checks) | exported `GOLANGCI_LINT_DIR` beats the planted fake | `gate-env.sh`, `bootstrap.sh check` | proven: reproduced, fixed, all 18 shards then signed |
| 4 | every shard INCOMPLETE | linter 2.16.0 on PATH, the pin is 2.15.0 | `bootstrap.sh linter` and `check` (version read from `pins.env`) | proven: built, used, the gate signed |
| 5 | preflight refuses, containers forced to one architecture | `DOCKER_DEFAULT_PLATFORM` exported | `gate-env.sh`, `probe.sh`, `bootstrap.sh check` | proven |
| 6 | JS steps behave differently | default Node 26, the pin is 22 | `gate-env.sh` | proven: the gate signed with it |
| 7 | Suite A smoke slice: "test timed out after 10m0s" on the NAS | the NAS disk saturated (io pressure above 40, a container start 140 to 210 s) | `probe.sh` | partly: the probes it is built from ran on MARS, the NAS and the Mac, and the slice then passed in 16 s on MARS. `probe.sh` itself has run only on the Mac |
| 8 | Suite B image build on MARS: "dial tcp [2600:...]:443: network is unreachable" | MARS has no IPv6 route to the Go proxy, as far as I can tell | IPv4 pins and a warmed module cache (*local*) | not proven: a relaunch got past it, the cause is unconfirmed |
| 9 | browser lane on MARS: 4 timeouts, three-machine client exited 1 | unconfirmed; MARS io pressure reached about 79 during the lane | `probe.sh` before the run; `ci-docker.sh --keep-on-failure` (#1674) keeps the traces of the next red run | not proven: no trace survived that run |
| 10 | the NAS has none of the e2e images, so an e2e there pulls about 9 mid-step | no prepull | a per-host prepull (*local*) | not run |
| 11 | the log-pipeline test fails inside a `ci-docker.sh` container in 1.5 s: "could not join ci-docker-192.168.0.100 to the network ... No such container" | `ReceiverURL` joined by `os.Hostname()`, and `ci-docker.sh` sets `--hostname ci-docker-<daemon host>`, which is neither a name nor an id; on a Linux daemon that container is also on the host's network, which cannot join another | `ci-docker.sh` names the gate container (locally too) and hands it to the tests as `RETND_CI_CONTAINER`, in `--exec`, the gate run and `--shell`; `ReceiverURL` joins that name, or takes the host gateway when the container is on the host network (`core/tests/machines` `_1615` cases, `ci-docker-remote.test.sh` R22) | proven for the log-pipeline step only: `scripts/observability/log-pipeline.sh -v` inside `ci-docker.sh` on MARS, 2026-12-19, at `f57c61584` on the #1739 branch, the Promtail and Alloy subtests ran and passed in 22 s, and main carries the same join through #1761. The rest of core-docker has not been run inside a gate container, so its placement in `scripts/release/gate-hosts.txt` is unchanged |
| 12 | three jobs at the default 12 g fence need 36 GB, MARS has 28 | defaults sized for one job | a two-job release runner (*local*) | read from code |
| 13 | about 31 Docker networks per daemon from the test runs | the default address pool | a network count in a doctor (*local*) | doctor run |
| 14 | MARS runs Docker as uid 1000, the NAS as 1001 | host differences | uid in image tags (*local*) | partly: MARS yes, the NAS no |
| 15 | a gate step silent for an hour looks like a stall | the recorder prints nothing while shards run | a log watchdog (*local*) | tested with fake commands only |
| 16 | "the log mentions OOM or a kill" after a red e2e | the hint matched "Antonboom" in a module download | fixed in `scripts/release-e2e.sh` (#1674) | fixed in the tree |

## What is not in the repo, and what is unverified

The rest of the project stays local, at `/Users/rom/workspace/retnd-release-env/` on the owner's
Mac, not in this repository: `infra/core`, `infra/e2e` and `infra/gate` (compose topologies for the
Go core tests, the e2e lanes and the gate, with doctors, up/down scripts, a watchdog, a release
runner and a gate-image build), the container build of the linter for Linux hosts
(`Dockerfile.golangci-lint`), and the built linter itself. Those compose files validate and the
doctors pass, but no lane or release was ever run through them, and the image builds repeat what
`scripts/ci-docker.sh` already builds from `scripts/ci/Dockerfile`. They come in only after a lane
has run through them.

Unverified in what is here:

- `bootstrap.sh all` end to end on a clean computer. Each subcommand ran on its own during the cut,
  from the project's earlier copy.
- `bootstrap.sh linter` and `prepull` from this copy. I ran `check` here, read-only.
- `probe.sh` against MARS and the NAS. It ran on the Mac; against MARS I only read the pressure,
  because it read "full avg60" 77 at the time and the probe would have added to it.
- An amd64 host as the gate host. There the fixture profile isn't needed (a plain pull works).
- The NAS, MERCURY and MARS host setups beyond the probe.
