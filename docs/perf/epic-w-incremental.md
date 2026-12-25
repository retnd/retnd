# EPIC W: what the incremental engine costs by default

Status: **recorded once, on MERCURY, at commit a1f6eee1e. One criterion is not met, and
nothing is gated.** Peak resident memory grows with the number of files: 298 MiB at
99,000 files, 827 MiB at 990,000, which is 2.8 times where the criterion allowed 1.5. The
cause is being looked for, and the run may be repeated if the harness turns out to be at
fault, so these figures are what was measured and not yet what the engine costs.

This engine reads the whole source on every run and stores only what changed.
That trade is the right one, and it is also the thing most likely to surprise
somebody who got the engine by default: a nightly run over a large tree reads
that whole tree every night. `docs/perf/README.md` has no baseline for any of
it, and the only measured figures near it are ADR 0008's enumeration numbers,
taken on a laptop. This page is where the figures an operator needs at the
moment they choose will live, with the method that produced them.

## What is measured

Three fixed workloads, each one a real deployment: a `config.yaml` the product
loads and validates, the real source reading path, a real Kopia repository on
a local filesystem, the real snapshot driver, retention pruner and maintenance
runner. Content is incompressible and derived from the file index, so a
repository that compressed it away could not look like deduplication.

| workload | entries | shape | file size | change before the steady-state run |
|---|---|---|---|---|
| `wide-100k` | about 100,000 (99,000 files, 990 directories) | 100 files per directory | 4 KiB | every hundredth file rewritten (1%) |
| `wide-1m` | about 1,000,000 (990,000 files, 9,900 directories) | 100 files per directory | 4 KiB | every hundredth file rewritten (1%) |
| `mostly-directories-1m` | about 1,000,000 (100,000 files, 900,000 directories) | one file at the bottom of a chain of nine nested directories, so 90% of entries are directories | 4 KiB | every hundredth file rewritten (1%) |

`wide-100k` exists for one comparison: peak memory at a hundred thousand
entries against a million, which is the property ADR 0008 claims and this
re-measures on the benchmark host.

An entry here is anything on the filesystem, file or directory. The engine's own
`entries_scanned` counter counts files (and what it skipped), not directories,
so a workload's counter is its file count and the doc quotes both. Empty
directories are not in a snapshot at all, so none of these workloads has any.

Each workload runs these phases, in order, on one repository:

1. **First full run** into an empty repository.
2. **Steady-state run**: the one percent change, then a second run.
3. **Retention apply**: the real pruner decides about the two same-day runs and
   deletes the older one.
4. **Full maintenance window** through the real maintenance runner.
5. **Restore** of the steady-state snapshot to a local directory, then a
   content check of every ninety-seventh file and a count of every entry.

Per phase the harness records wall seconds and the peak live Go heap. Per
workload it records the five counters of each run (`entries_scanned`,
`logical_bytes`, `source_bytes_read`, `repository_bytes_written`,
`content_reused_bytes`), the repository's size on disk after each step, what
retention and maintenance did, and the process's peak resident set size.

## The numbers

Medians of five, as `docs/perf/README.md` already does, with the observed
spread next to each. Peak resident memory is a per-process high-water mark, so
each workload runs in a process of its own.

| metric | `wide-100k` | `wide-1m` | `mostly-directories-1m` | gated |
|---|---|---|---|---|
| first full run, seconds | 6.2 (5.4 to 6.8) | 117.6 (106.6 to 156.9) | 87.2 (66.3 to 164.7) | not gated |
| steady-state run, seconds | 3.4 (3.3 to 4.7) | 137.3 (112.8 to 146.7) | 51.9 (31.4 to 67.3) | not gated |
| source bytes read, steady-state run | 405504000 | 4055040000 | 409600000 | not gated |
| repository bytes written, steady-state run | 6417743 | 64165001 (64160904 to 64193685) | 9187493 (9187425 to 9191589) | not gated |
| peak resident memory, bytes | 312741888 (286490624 to 316784640) | 867348480 (849915904 to 892547072) | 942690304 (916393984 to 954798080) | not gated |
| full maintenance window, seconds | 0.26 (0.25 to 0.26) | 3.16 (3.08 to 3.18) | 7.71 (7.68 to 8.07) | not gated |
| retention apply, seconds | 0.54 (0.50 to 0.56) | 19.08 (17.20 to 21.45) | 7.11 (6.72 to 7.31) | not gated |
| restore throughput, MB/s | 96.5 (91.1 to 103.9) | 28.8 (25.0 to 33.1) | 3.5 (3.0 to 4.2) | not gated |

Each cell is the median of five, with the lowest and highest in brackets, and the
byte counters are exact. Restore throughput is the restored bytes over the restore
phase's wall seconds. `mostly-directories-1m` holds 100,000 files in 900,001
directories, so its source reads are about those of `wide-100k` and its entry count is a
million.

**The memory criterion is not met.** Peak resident memory was to stay flat between
`wide-100k` and `wide-1m`, within 1.5 times. It went from 312,741,888 bytes (298 MiB) to
867,348,480 bytes (827 MiB), 2.8 times, and the five runs of each do not overlap
(286 to 317 MB against 850 to 893 MB). `mostly-directories-1m` peaked at
942,690,304 bytes (899 MiB) with a tenth of the files, so file count alone does not
explain it: the figures fit memory growing with the number of entries, files and
directories together, and that is all they say.
The live Go heap peaked lower (about 169 MB, 429 MB and 430 MB), and the process's
resident set is what an operator's container limit sees. Nothing here says why.
ADR 0008's claim that the walk's memory does not grow with entry count is about the
walk, and this run measures the whole process.

## What is gated, and what is not

Nothing. `docs/perf/gate.json` carries no `epic_w` entry, and a test fails if one
appears. A recorded run exists now, but the memory result is open and the run may
have to be repeated, so no metric is gated until it is settled. The rule when the numbers exist is the one `docs/perf/README.md`
states: a metric is gated only if five-run medians taken back to back on an
unchanged tree move less than the threshold would allow. Byte counters
(`source_bytes_read`, `repository_bytes_written`) are expected to qualify,
because they do not depend on machine load. Wall seconds are expected not to,
and will be recorded without a gate, with the reason written next to them.

## Where the numbers come from

They come from MERCURY (an arm64 Mac running colima, 8 CPUs as the records say), at
commit `a1f6eee1e`, in a container that `dh.sh run` fences to its default share of
the host, with the working directory on a Docker volume whose disk is an external
drive. Nothing else ran beside it, and every record has
`workloads_before_in_process` at 0, so each resident-memory figure is of a process
that ran one workload. The raw records are the `records-<workload>.jsonl` files of
that run. **No NAS-class disk has been
measured**, and a NAS with spinning disks will read a large tree more slowly
than anything here. The operator-facing text that quotes these numbers has to
say so unless a NAS-class run is added.

## Correctness only: the smoke mode

`go test ./tests/e2eproduction` runs the same body at toy scale (a few hundred
entries) on every gate. It asserts, and times nothing:

- the five counters add up: files and directories (the source root included)
  match the workload, entries scanned equals the files stored when nothing is
  skipped, the logical size is the size on disk, and every run reads exactly
  that many bytes;
- the steady-state run reuses content: it reports reuse, wrote less than half
  of the first run, and the repository grew by less than half;
- retention deletes the older run and keeps the other, a full maintenance
  window is attempted, and the restore holds every file with its content.

`TestTheEpicWSmokeModeTimesNothing` fails if the smoke files read a clock, a
heap sampler or the process's resident size. All measurement lives in
`core/tests/e2eproduction/epicw_measure_full_test.go`, behind the
`kopiabench` build tag, so the ordinary `go test ./...` cannot reach it.

## Running it (the owner starts this)

This ran once, and a repeat is the owner's to start. MERCURY is reserved for benchmarks, so every command
below that touches it is part of the queued turn and nothing runs there outside
the queue. The tree push and the volume cleanup take a short turn of their
own, so no docker command reaches MERCURY outside the queue. Disk
needed per workload is roughly three times the logical size plus directory
overhead, so about 15 GB for `wide-1m`, less for the others, and the build and
the seeding of a million files happen inside the turn before any phase is timed
(the harness times phases, never the build or the seed).

```sh
/Users/rom/workspace/bench-queue.sh status
```

Only go on when it shows no turn held. Then, once per workload (`wide-100k`,
`wide-1m`, `mostly-directories-1m`), from a checkout of the commit being
measured:

```sh
W=wide-1m
/Users/rom/workspace/bench-queue.sh run retnd-w24-$W-push -- /Users/rom/workspace/dh.sh push mercury retnd-w24-$W /path/to/retnd --exclude=.git --exclude=node_modules
/Users/rom/workspace/bench-queue.sh dh retnd-w24-$W golang:1.27-bookworm sh -c 'cd /work/core && go test -c -tags kopiabench -o /work/w24.test ./tests/e2eproduction && mkdir -p /work/tmp && cd /work/core/tests/e2eproduction && for i in 1 2 3 4 5; do TMPDIR=/work/tmp RETND_W24_RECORD=/work/records.jsonl RETND_W24_ITERATION=$i /work/w24.test -test.run "^TestEpicWBaseline$/^'$W'$" -test.v -test.timeout 12h || exit 1; done'
/Users/rom/workspace/bench-queue.sh dh retnd-w24-$W golang:1.27-bookworm sh -c 'cat /work/records.jsonl' > records-$W.jsonl
/Users/rom/workspace/bench-queue.sh run retnd-w24-$W-clean -- /Users/rom/workspace/dh.sh clean mercury retnd-w24-$W
```

The three jobs are `retnd-w24-wide-100k`, `retnd-w24-wide-1m` and
`retnd-w24-mostly-directories-1m`, and they take their turns one after the
other. The push and the cleanup each hold a short turn. The build and the five runs
share one turn, the command after it only reads the records back, and the
cleanup removes the volume the job made.

The medians and the memory comparison come out of those files:

```sh
jq -s 'map(.peak_rss_bytes) | sort | .[length/2|floor]' records-wide-100k.jsonl
jq -s 'map(.peak_rss_bytes) | sort | .[length/2|floor]' records-wide-1m.jsonl
```

Every record carries `workloads_before_in_process`, which has to be `0` for the
resident-memory figure to mean anything.
