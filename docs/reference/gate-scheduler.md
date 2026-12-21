# The gate scheduler

`scripts/release/record-local-gate.sh --shards` hands the shards to
`scripts/bdtools/release/gate_shards.py run`, which decides where each shard
runs and calls `scripts/release/run-gate-shard.sh <shard> --host <host>` for
it. This page is about that placement (#1497, #1672 P1.3). How a shard is
signed and reused is in [local-gate.md](local-gate.md).

## The host table

`scripts/release/gate-hosts.txt` sits beside `gate-shards.txt` and is part of
the gate tree, so a change to it is a change to a gate file. Its header has the
format. In short:

```
host  mars devshell@192.168.0.100
shard core-rest   exclusive  mars,nas      est_min=18
shard ui-browser* light      mars          est_min=17
```

- A shard line lists the hosts the shard may run on, in the order it prefers
  them. A host left off the line is never used for that shard.
- `ui-browser*` is a prefix line: it covers the four spec slices
  (`ui-browser-1` to `ui-browser-4`) and `ui-browser-selftest`. An exact line wins over a prefix.
- `exclusive` marks the Docker-heavy shards (their suites publish containers on
  the daemon's loopback). `est_min` is the usual wall time from the recorded
  runs. Both are for the scheduler; neither changes what a record means.
- The parser refuses a line for a shard the manifest does not have, a manifest
  shard with no line, an undeclared host, a duplicate, an unknown class, a
  missing `est_min`, and mercury anywhere.

A tree without the table (older than #1497) runs as before: every shard on
`--host`, or wherever the runner sends it when there is none.

## Overrides

The command line wins over the table, so losing a host never needs a commit.
These are options of `gate_shards.py run` and `place`. The recorder does not
pass them through yet (it refuses an option it doesn't know, #1672); of them it
takes only `--host`.

| Option | Effect |
|---|---|
| `--host <h>` | every shard on `<h>` (what the recorder always did) |
| `--place <shard>=<h>[,<h>...]` | that shard's hosts, off its line if need be (repeatable) |
| `--hosts <h>[,<h>...]` | only these hosts for every shard that is not `--place`d |
| `--drain <h>` | never this host, `--place` included (repeatable) |

A shard left with no host is refused before anything runs (exit 2), naming the
shard and `--place`. To see the placement without running anything:

```
python3 scripts/bdtools/release/gate_shards.py place --manifest scripts/release/gate-shards.txt --drain mars
```

It prints `<shard> <class> <hosts in order> est_min=<n>` per shard.

## Slots, order and the wait

Each host line has `slots=<n>` (default 1): MARS 2, the NAS 1, the Mac 1.
`gate_shards.py run` starts the shards longest first (by `est_min`), each on
the first host of its line with a free slot, and never runs two `exclusive`
shards on one host at once. `--jobs N` caps the whole run on top of that; it
defaults to the sum of the slots (or 3 for a tree without the table).

Before a shard starts, a host with `max_load` or `min_free_gib` is probed
(ssh, `docker info`, `uptime`, `df -Pk` under `scratch`), and the shard
waits, looking every `poll_s` seconds, until the host is under both. Past
`wait_min` minutes the shard is INCOMPLETE with the reason, and that wait is
an attempt in its record. The runner is never called.

## The key

Before it starts a shard the scheduler signs a throwaway file in the namespace
`retnd-preflight` (worth nothing to a verifier), and starts nothing while that
fails. A shard that passes and then cannot be signed keeps its result: the
process that watched the run waits, prints "key not available, run ssh-add,
waiting" and retries every `RETND_GATE_KEY_POLL_S` seconds (15) for up to
`RETND_GATE_KEY_WAIT_MIN` minutes (30), then signs from the bytes it captured.
Nothing unsigned is ever picked up from disk by a later process. When the wait
runs out the shard is INCOMPLETE (exit 3), its log stays as
`<shard>.attempt-<n>.log`, nothing is reusable, and the next run runs it again.
A rehearsal has no key and never waits. Both signings run `ssh-keygen` with
no terminal, so a key file that needs its passphrase fails at once instead of
stopping the run at an `Enter passphrase` prompt.

## Failover

Only INCOMPLETE moves a shard. When one ends INCOMPLETE, its host is probed.
If the probe fails, the host is drained for the rest of the run (no shard
starts there again) and the shard goes back in the queue for the next host on
its line, at most twice. If the probe answers, the INCOMPLETE stands. A FAILED
shard never moves: a red test is the tree's, not the host's. Every attempt,
on every host, stays in the shard's signed record.

## Retry

With `--retry-once` a red shard runs once more when its log names what failed,
whatever kind of failure it was (#1672 P1.7). `failed_tests()` reads:

| Kind | Read from | Named as |
|---|---|---|
| Go test | `--- FAIL: <name>` | `<name>` |
| self-test control | `SELFTEST FAIL: <control>. ...` | `selftest: <control>` |
| Playwright spec | the list reporter's summary under `N failed` | `spec: <file:line:col>` |
| stalled step | the watchdog's `STALLED: <step>` line | `stalled: <step>` |

A mutation self-test prints the `--- FAIL:` lines of each mutant it caught
(after `->`), and quotes a mutant's Go output, indented, under a control that
failed; the watchdog quotes a step's last lines, indented, under its STALLED
line. None of those is a failing test of the tree, so none is named. A failure
with no name (a build, a lint, a guard) is not retried. A second red, the same
failure or another, is FAILED for good, and both attempts stay in the record.

## Rehearsal

`gate_shards.py run --rehearse` (the recorder does not pass it through yet) is the same
run with the same placement, scheduler and runner, without the key (#1672
P2.1). It runs every shard, signed ones included, and writes each shard's
result as schema `retnd.local-gate.rehearsal/1` (ok, failed, broken or
incomplete, with its attempts) under `<git dir>/local-gate/rehearsal/<tree>/`,
beside the shards dir and never in it. It signs nothing and its last line says
it is not a record. A rehearsal result is never reused as a shard record, even
copied into the shards dir and signed, and `aggregate` refuses one by name.
Exit status as for `run`: 0 all ok, 1 a shard failed, 3 one was INCOMPLETE.

## Probe

```
python3 scripts/bdtools/release/gate_shards.py probe --manifest scripts/release/gate-shards.txt
```

prints `<host> ok load=<x> free_gib=<n>` (with `(busy: ...)` when the load is
over `max_load`) or `<host> refuse <why>` for every host the placement uses,
and exits 1 when any host refuses (no ssh, no docker, less free space than
`min_free_gib`). The recorder's preflight calls it when it is there.

## Tests

`scripts/bdtools/tests/gate_shards_scheduler.py`, run by
`scripts/tests/run-gate-shard.test.sh` (a gate step). It drives
`gate_shards.py` through its command line with a stand-in runner that writes
down which shard it was asked to run on which host.
