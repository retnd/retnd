# Sharding the release e2e over mars and the NAS (#1446, Phase 3)

This started as the plan and is now the thing I built. `scripts/release-e2e.sh --sharded` runs the release e2e as nine shards through the gate's own scheduler, merges the Suite B reports into one, judges that once, and writes the same stamp as before. The numbers in the shard table are estimates from the logs in #1446 until a real run replaces them, and the last section says what has and hasn't been run.

## What I'm not building

A second coordinator. #1673 and #1676 already gave the gate a host table, a scheduler with slots, load waits, failover and a retry, and `scripts/bdtools/release/gate_shards.py` takes a manifest with `--manifest` and a host table with `--hosts-table`. The release e2e is another list of shards, so it gets its own manifest and its own table and runs through that scheduler. What `gate_shards.py` signs (the local gate record) stays the gate's business, and the release e2e keeps writing the stamp `release-e2e.sh` writes today: same eight keys, same `command=`, the host key now `mars`, `nas` or `mars+nas`.

The only change to `gate_shards.py` is for the second manifest. `run --unsigned` records a shard as `retnd.release-e2e.shard/1` with no key and no signature (the release e2e has nothing to sign), reuses a recorded shard only when its tree, manifest, runner, log and report still match, and needs no `--signers`. A manifest called `<x>-shards.txt` looks for `<x>-hosts.txt` beside it, so `e2e-shards.txt` finds `e2e-hosts.txt` and `gate-shards.txt` still finds `gate-hosts.txt`.

## The shards

`scripts/release/e2e-shards.txt`, in this order:

| Shard | Contents | Class | Hosts | est_min |
|---|---|---|---|---|
| rig-workflow | rig, the four workflow files of Suite B (run, recovery, terminal, config) | exclusive | mars,nas | 4 |
| rig-rest | a second rig, every other Suite B file, and the suite's own unit tests | exclusive | mars,nas | 5 |
| rig-fresh | the fresh rig: the `1049` specs, plus `engine-unreachable` if item 2 of #1446 is ever proven | exclusive | mars,nas | 2 |
| two-machine | the gate's own `two-machine` shard (`ci-local.sh --shard two-machine`), which is the two-machine proof | exclusive | mars,nas | 7 |
| core-machines | the gate's own `core-docker` shard, the Docker-backed suites of core | exclusive | mars,nas | 4 |
| suite-a-full | all 141 Suite A cases against a binary built from the tree | light | mars,nas | 1 |
| suite-c | Suite C, the UI to CLI equivalence suite, its Chromium in a sibling container from the pinned Playwright image | light | mars,nas | 13 |
| suite-w | Suite W, EPIC W's incremental story and the 0.8.1 upgrade and rollback, `run-tests-repo-gate.sh --suite-w` from #1793 | light | mars,nas | 4 |
| suite-d | Suite D, the encrypted-copy key lifecycle against two S3 servers, `--suite-d` from #1793 | light | mars,nas | 10 |

`scripts/release/e2e-hosts.txt` is the host table beside it: mars and the NAS with the slots and ceilings `gate-hosts.txt` gives them. The Mac isn't in it, so `--place <shard>=mac` is refused by the parser, and mercury stays refused for the gate's reason. Every shard stays off the Mac: the rig's product image is the amd64 one, the release stamp only accepts mars and the NAS (`RE_HOSTS_ALLOWED`), and the gate's own Playwright shard (`ui-browser*`) is off the Mac for the same reason. The estimates are the ones in #1446 after Phases 1 and 2, except Suite C's, which is the 13 minutes #1770 measured on the Mac, Suite W's, which is the 221 seconds #1793 measured on mars, and Suite D's, which nobody has measured yet (10 is a guess). Suite D opens containers on the host's daemon with `--network host` while the rig shards publish on its loopback, so I'd move it to exclusive the first time the two collide. They order the work (longest first), they never limit it.

The Suite B split is by file. The four workflow files are `workflow-run`, `workflow-recovery`, `workflow-terminal` and `workflow-config`, and `rig-rest` gets every other `*.spec.ts` in the pinned checkout, `1049` files included, so the skips on the seeded rig stay what they are today (`skips=95`). If one of the four goes missing from a pin the shard refuses and says which, so a rename can't move cases out of the run quietly.

## One runner, the contract the scheduler already has

`scripts/release/run-e2e-shard.sh <shard> [--host <h>]` is what `gate_shards.py` calls. It refuses a shard that isn't in the manifest with a usage line and exit 2 (and `--host mac` or `--host mercury`, also exit 2), checks the tree is clean, reads the host's limits through `dh.sh`, and runs the shard's command through `ci-docker.sh --host ... --keep-on-failure .e2e-gate --deps`, the way `release-e2e.sh` does for the single host run. Its last line is `==> ci-local: ok (shard <name>)`, `FAILED` or `INCOMPLETE`, so the scheduler's verdict rules, failover and retry apply unchanged. Exit 0 is ok, 3 and anything killed is INCOMPLETE, any other exit under 128 is FAILED.

The fence has two sizes. An exclusive shard gets 40 percent of the host's memory capped at 16g and half its CPUs, a light one 4 to 6g and at least 2 CPUs (its container mostly waits on a sibling), both with no swap. That is the plan's "divided by the shards that host carries", made concrete: one exclusive shard and a couple of light ones fit one host.

Every shard runs under a stall watchdog. It stops the shard and prints `==> stall watchdog: STALLED: <shard> (no output for <n>s)` (the line `gate_shards.py` already reads) after 20 minutes without a line, and at a hard cap of twice the shard's estimate, never under 20 minutes (`(past <n>s)`). The three lanes that have their own cap inside (Suite C, W and D) get a floor above it, 60, 40 and 50 minutes, so the lane's own cleanup runs before the outer watchdog does. A stopped shard is INCOMPLETE and is not retried: the scheduler isn't asked for `--retry-once`, and it moves a shard to another host only when its host then fails the probe. `RETND_E2E_STALL_S`, `RETND_E2E_CAP_S`, `RETND_E2E_POLL_S` and `RETND_E2E_GRACE_S` move the numbers, which is how the stand-in cases run it in seconds. Suite C keeps its own in-container stall check and cap from #1770.

Every shard's command starts by printing the `==> toolchain: go` line the scheduler wants. The commands are `scripts/e2e/run-tests-repo-gate.sh --shard <name>` for the rigs, `suite-a-full`, `suite-c` and `rig-fresh`, `--suite-w` and `--suite-d` for the two lanes, which reuse the functions the full run already has (`browser_half` is now `run_rig` plus `judge_browser_report`, the same code in the same order), and `ci-local.sh --shard two-machine` and `--shard core-docker` for the other two. A shard that ends ok on the gate's verdict for the inner shard is ok; exit 0 without that verdict is INCOMPLETE.

## Warming the dependency volumes first

`ci-docker.sh --deps` installs the `ui/shared` dependencies into a volume that every run of the same user shares on a host, and it takes no lock. The first real run on mars (2026-12-19) started two shards at once on a volume another session had moved on, and both ran `npm ci` into it: suite-c ended `ENOTEMPTY` and suite-d `ENOENT`, which has nothing to do with either suite. So `release-e2e.sh --sharded` now runs `ci-docker.sh --host <h> --deps` once for each host the placement uses, before the scheduler starts anything, and the shards find the volume current. A host that is drained isn't touched. A session with another lockfile can still move the volume between that warm-up and a shard, which I can't prevent from here.

## One report, one verdict

A rig shard doesn't judge its own half. It runs its files, then prints the Playwright report, cut down to what the judge reads (counts, errors, file suites, specs, project and status), between two marker lines, gzipped and base64, together with its tree id and the pin. The runner takes that block out of the log (the scheduler never hashes it), checks the tree against the one `release-e2e.sh` asked for, and keeps it as `<shard>.shard.json` with the host.

`scripts/bdtools/e2e/merge_reports.py` takes those results and returns one report: counts added, every file suite kept. It refuses shards whose tree or pin differ (exit 2), refuses a file that two shards both ran, and a shard that produced no report makes the merge INCOMPLETE (exit 3), never a partial pass. `run_tests_repo_gate.py --judge-merged` then runs `web_ui_ratchet.judge` over that one report with the lists of the tree under test, so `floor=`, `skips=`, `cap=`, the blocking files and the known-red list are judged once against the whole suite, as now. The fresh shard and Suite C keep their own judges inside their shards. The stamp is written only when every shard and the merged judge are green, with `host=mars+nas` when both took part.

I'm using Playwright's JSON report and not the blob reporter's `merge-reports` for the judge, because the ratchet reads JSON and the lane already writes it. The blob reports stay as the evidence, and `merge-reports` can replace the merge later without touching the judge.

## A failed shard reruns alone

`scripts/release-e2e.sh --sharded` keeps each shard's record under `release-e2e/shards/<tree>/` in the git dir. Running the same command again reuses the recorded shards and runs only the failed or missing ones, then merges and judges again, so a rerun can't pass a case that never ran. A record is only reused when its log and its report are the bytes it was written with. Options after `--sharded` go to the scheduler: `--drain nas`, `--place <shard>=<host>`, `--hosts`, `--jobs`.

## What I did not build, so it is still an estimate

- The plan had the coordinator clone retnd-tests and run `npm ci` once and ship the checkout to every shard, and move the rig images with `docker save | docker load`. Not built: each shard fetches the pin itself through `pinned_checkout`, and the rig builds its images on the host it lands on, cached after the first time there. How many minutes that costs on a cold host is what the first real run measures.
- The free-space guard is `ci-docker.sh`'s refusal below 20 GiB and the host table's `min_free_gib` wait before a shard starts. There is no separate `/tmp` check before each rig.
- An OOM kill is not retried, but the shard runner doesn't grep for it either; `release-e2e.sh` still does on the single host path.

## What has been run

Everything in the scheduler, failover, merge, runner and stamp path runs in `scripts/tests/sharded-release-e2e.test.sh` with stand-in shards and stand-in hosts, which is now a step of the gate. A stand-in is not a rig, so it says nothing about timings, the cold cache or what two real rigs do to one daemon.

The first real run was on mars only (`--drain nas`, two slots, 2026-12-19, tree baded1038c, main's pin). Measured minutes, against the estimates above: rig-workflow 10.0 (4), rig-rest 6.3 (5), rig-fresh 1.5 (2), two-machine 11.5 (7), core-machines 8.8 (4, failed on four SFTP cases while mars sat at load 20 to 26), suite-a-full 2.0 (1, now 2), suite-w 5.5 (4, no target at main's pin), suite-c and suite-d stopped at once by the shared dependency volume described above. Merging the two rig reports and judging them gave 258 passed, 0 failed and 93 skipped, which the ratchet accepts. The estimates only order the work, so none of them is wrong in a way that matters, but two-machine and rig-workflow are the long poles.

The second real run, also mars only with the NAS drained, was on a throwaway tree with #1792's pin merged in (suite-w and suite-d have no target without it), after the dependency warm-up went in: rig-workflow 6.5, rig-rest 9.5, rig-fresh 1.3, two-machine 8.5, suite-w 4.0 and suite-d 3.0 minutes, all ok; core-machines failed again on the same four SFTP cases (DeleteRemote permission denied on `/upload/delete`), so that one isn't load; suite-c ran 16 minutes and the ratchet refused it (one case not on its known-red list at that pin); suite-a-full died at once because another session's cleanup took the toolchain image away mid-run, which the runner now reports as INCOMPLETE and not as a red shard. Because three shards were red, no stamp was written, and judging the two rig reports by hand at that pin also refused (a blocking safety-invariants case and two unlisted failures), so a green stamp needs the pin work and the core-machines SFTP failure sorted first. The stamp path, `host=mars` and `host=mars+nas` included, is proven only by the stand-in cases.

I found why core-machines failed the same four cases twice, and it wasn't load. The SFTP fixture's account was always uid 1001, the tests seed the upload directory as whoever runs them, and on mars that is uid 1000 inside the gate container, so a 0750 directory couldn't be read and a 0755 one couldn't be deleted from (the Mac's file share hides the difference). On a Linux host the account takes the test's own uid and gid now. With that in, the four cases pass on mars (amd64) in every later run, three runs and both the release e2e's core-machines and the gate's own core-docker shard, which run the same `ci-local.sh --shard core-docker`. The toolchain image going missing mid-run is handled in `ci-docker.sh`, which checks for it before every container and builds it again, and the suite-c failure was one Suite C case (the scrub cadence one in `assurance-recovery.986`) at the older c14654ff pin; it passed at d1ecf8bb and at 75ef0e42 on mars.

The shard is not green on mars yet, and what is left is not permissions. A cold race build needed a compile pass ahead of the gate step (it is in `run-e2e-shard.sh` now), the logpipeline step found its own container by hostname and then tried to join a host-network container to a network (both fixed, that step passes on mars), and then three things that depend on how busy the daemon is: all the Docker address pools were used up while other sessions' gates ran beside it, the crash matrix's mid-transfer kill sometimes misses its window, and gotestwatch's 45 second window stops a run when `TestLeavingThePortOutDoesNotFindTheSourceAnyway` and the bucket-backed domain case are both slow at once. Runs killed that way also leave their `retnd-gate-*` containers and `retnd-machines-*` networks behind, which is what ate the address pools in the first place, so I cleaned mine up by hand after each run.

The NAS half is unproven. Nothing in Phase 3 has run on the NAS: every real run so far had it drained, so its slot, its `min_free_gib` and `max_load` waits, its ssh target and a rig on a cold image cache are all untested, and so is a stamp that names both hosts (`host=mars+nas`), which only the stand-in cases have produced.
