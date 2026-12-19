# Sharding the release e2e over mars and the NAS (#1446, Phase 3)

This is the plan, written before any of it is built. Nothing here has been run on a host, and mars is off for now, so every number below is an estimate from the logs in #1446, not a measurement.

## What I'm not building

A second coordinator. #1673 and #1676 already gave the gate a host table, a scheduler with slots, load waits, failover and a retry, and `scripts/bdtools/release/gate_shards.py` takes a manifest with `--manifest` and a host table with `--hosts-table`. The release e2e is another list of shards, so it gets its own manifest and its own table and runs through that scheduler. What `gate_shards.py` signs (the local gate record) stays the gate's business, and the release e2e keeps writing the stamp `release-e2e.sh` writes today.

## The shards

`scripts/release/e2e-shards.txt`, in this order:

| Shard | Contents | Class | Hosts | est_min |
|---|---|---|---|---|
| rig-workflow | rig, the four workflow files of Suite B (run, recovery, terminal, config) | exclusive | mars,nas | 4 |
| rig-rest | a second rig, every other Suite B file | exclusive | mars,nas | 5 |
| rig-fresh | the fresh rig: the `1049` specs, plus `engine-unreachable` if item 2 of #1446 is ever proven | exclusive | mars,nas | 2 |
| two-machine | the two-machine proof, after the shared installs of Phase 2 | exclusive | mars,nas | 7 |
| core-machines | the core/tests Docker suites, once | exclusive | mars,nas | 4 |
| suite-a-full | all 141 Suite A cases against a binary built from the tree | light | mars,nas | 1 |
| suite-c | Suite C, the UI to CLI equivalence suite, its Chromium in a sibling container from the pinned Playwright image | light | mars,nas | 13 |

`scripts/release/e2e-hosts.txt` is the host table beside it, with the same three hosts and slots as `gate-hosts.txt`. mercury stays refused by the parser, and every shard stays off the Mac: the rig's product image is the amd64 one, the release stamp only accepts mars and the NAS (`RE_HOSTS_ALLOWED`), and the gate's own Playwright shard (`ui-browser*`) is off the Mac for the same reason. The estimates are the ones in #1446 after Phases 1 and 2, except Suite C's, which is the 13 minutes #1770 measured on the Mac. They order the work (longest first), they never limit it.

## One runner, the contract the scheduler already has

`scripts/release/run-e2e-shard.sh <shard> [--host <h>]` is what `gate_shards.py` calls (`RETND_GATE_SHARD_RUNNER`). It refuses a shard that isn't in the manifest with a usage line and exit 2, runs the shard's command through `ci-docker.sh --host` the way `release-e2e.sh` does today (same fence: 60 percent of the host's memory capped at 16g, no swap, two thirds of the CPUs, divided by the shards that host carries), and ends its log with `==> ci-local: ok (shard <name>)`, `FAILED` or `INCOMPLETE`, so the scheduler's verdict rules, failover and retry apply unchanged. Each shard runs under the gate's stall watchdog (`==> stall watchdog: STALLED: <step>`, the line `gate_shards.py` already reads) with a hard cap of twice its estimate, and Suite C keeps its own in-container stall check and cap from #1770. Every shard writes its tree id and the pin into its result.

## Getting the pin and the tree to each host

The coordinator side, which is `release-e2e.sh` on the Mac, clones retnd-tests at the pin once and runs `npm ci` once, then ships the checkout with the tree through `dh.sh push` into that shard's named volume, so every shard tests the same pin and the same tree. The rig images are built once on the first x86 host that needs them, saved, and loaded on the other with `docker save | docker load`, never rebuilt. Each rig shard checks free space under `/tmp` before it starts, because the 2026-11-14 run filled it, and a rig sibling container that is OOM killed is reported, never retried in a loop.

## One report, one verdict

The Suite B shards each write a Playwright JSON report. `scripts/bdtools/e2e/merge_reports.py` takes the shards' results (report, tree id, pin) and returns one report: counts added, every file suite kept. It refuses shards whose tree or pin differ, and a shard that produced no report makes the merge INCOMPLETE (exit 3), never a partial pass. `web_ui_ratchet.judge` then judges that one report, so `floor=`, `skips=`, `cap=`, the blocking files and the known-red list are judged once against the whole suite, as now. The fresh shard keeps its own `first_run_report.judge`. The stamp is written only when every shard and both judges are green, with `host=mars+nas` when both took part.

I'm using Playwright's JSON report and not the blob reporter's `merge-reports` for the judge, because the ratchet reads JSON and the lane already writes it. The blob reports that Phase 0 started writing stay as the evidence, and `merge-reports` can replace the merge later without touching the judge.

## A failed shard reruns alone

The scheduler keeps each shard's result and tree id. Rerunning `rig-rest` replaces its report and re-merges, and the ratchet judges the merged result again, so a rerun can't pass a case that never ran. A rerun is a decision with its reason in the log, and retries stay at zero in the suite's own config.

## Where this can go wrong

- Two rigs on one mars daemon share disk and `/tmp`. The free-space check has to run before each rig, not once.
- A shard that lands on the NAS finds a cold image cache. Phase 0's timestamps are what will tell me how many minutes that adds, and the plan above assumes the images are moved, not built twice.
- The stamp format changes from one host to `mars+nas`, which `re_stamp_valid` already accepts. `record-local-gate.sh` and `web-ui-lane.json` must read the merged report.
- mercury belongs to benchmarks and is refused by the host table's parser, so nothing in here can ever land there.

## The red test, and what comes after

`scripts/tests/sharded-release-e2e.test.sh` pins the plan: the manifest, the table, the placement with mars drained, the runner's refusal, the merge and the wiring in `release-e2e.sh`. It is red on purpose, unwired (an entry in `scripts/tests/testdata/unwired-guards.txt` says so), and joins the gate with the build. The build is its own piece of work and waits for a quiet mars. The first sharded run is the next release's e2e, which is also where #1446 closes.
