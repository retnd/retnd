# EPIC W: what the incremental engine costs by default

Status: **recorded once, on MERCURY, at commit a1f6eee1e. The memory criterion failed,
a budget the recorded run does meet replaces it, and nothing is in the gate.** Peak
resident memory grows with the number of files: 298 MiB at 99,991 entries (files and
directories), 827 MiB at 999,901, which is 2.8 times where the first criterion allowed
1.5. The whole backup process holds memory per entry, inside the engine it embeds, so the
figures below are what the engine costs, and the budget under them is what this page holds
it to.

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
entries against a million, which gives the per-entry cost the memory budget is stated in.

An entry here is anything on the filesystem, file or directory. The engine's own
`entries_scanned` counter counts files (and what it skipped), not directories,
so a workload's counter is its file count and the doc quotes both. Empty
directories are not in a snapshot at all, so none of these workloads has any.

Each workload runs these phases, in order, on one repository:

1. **First full run** into an empty repository.
2. **Steady-state run**: the one percent change, then a second run.
3. **Retention apply**: the real pruner decides about the two runs. It deletes the
   older when both landed on one UTC day, which every recorded run did, and keeps
   both when midnight UTC fell between them.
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

**The memory criterion failed.** Peak resident memory was to stay flat between
`wide-100k` and `wide-1m`, within 1.5 times. It went from 312,741,888 bytes (298 MiB) to
867,348,480 bytes (827 MiB), 2.8 times, and the five runs of each do not overlap
(286 to 317 MB against 850 to 893 MB). I'm not calling that a pass. ADR 0008 measured
the walk's enumeration, which is flat, and never a whole run. Memory grows with the number
of files and directories together: `mostly-directories-1m` peaked at 942,690,304 bytes
(899 MiB) with a tenth of the files.

Where it goes: kopia's pending index during the upload (flushed by a ten minute timeout
or at the end of the run, so a fast host holds the whole first run), the tree walks in
verify and in maintenance (which keep the decoded directories and a set of the contents in
use), a fixed buffer pool (up to about 130 MiB plus 24 MiB per CPU) and the collector's
headroom, which is roughly half of the resident set at the default settings (the live Go
heap peaked at about 169 MB, 429 MB and 430 MB). The first three belong to the embedded
engine. The soft memory limit the process now sets at start cuts the fourth when memory is
short.

**The budget that replaces it.** A line through the two wide points is a base of 240 MiB
plus 0.60 KiB per entry (0.68 KiB for `mostly-directories-1m`). The budget is
wide-1m at or under 1,000 MiB, and at most 0.75 KiB per entry between `wide-100k` and
`wide-1m`. The recorded medians are 827 MiB and 0.60 KiB per entry, so both hold with about 20 percent
room. `core/tests/e2eproduction` fails if the records in
`docs/perf/epic-w-incremental/` go over either number, or if a memory cell on this page
says anything they do not hold. Anything past a million entries is a straight line through
two points, so the operator docs quote 3, 5 and 10 million as extrapolated, and the walk's
sets spill to disk somewhere past 4 to 8 million entries, where the slope is unknown in
both directions. The timings are not gated: the first run of `mostly-directories-1m` alone
ranged from 66 to 165 seconds.

## What is gated, and what is not

Nothing is in `docs/perf/gate.json`: it carries no `epic_w` entry, and a test fails if one
appears. The memory budget above is not in the gate either. It is an absolute budget
checked by a doc test over the committed records, where the gate compares a metric against
a baseline file. Wall seconds are recorded without a gate because the spread between runs
is wider than any threshold would allow. The rule for gating more is the one
`docs/perf/README.md` states: a metric is gated only if five-run medians taken back to back
on an unchanged tree move less than the threshold would allow. Byte counters
(`source_bytes_read`, `repository_bytes_written`) are expected to qualify, because they do
not depend on machine load, and a later change can add them after a repeat run.

## Where the numbers come from

They come from MERCURY (linux/arm64 in a colima VM; `docker info` reported 8 CPUs and
12,513,153,024 bytes of memory when I read it on 2026-12-25, and the records say go1.27.5),
at commit `a1f6eee1e`, in a container that `dh.sh run` fences to its default share of the
host, with the working directory on a Docker volume whose disk is an external drive.
Every record has `workloads_before_in_process` at 0, so each resident-memory figure is of
a process that ran one workload. The raw records are committed beside this page, as
`docs/perf/epic-w-incremental/records-<workload>.jsonl`, byte for byte as the run wrote
them. The soft memory limit the process now sets at start is half of the smaller of the
container's limit and the host's memory, here about 5.8 GiB against a largest resident set
of 899 MiB, so it does not bind on this host and the recorded figures stand without a
repeat. **No NAS-class disk has been measured**, and a NAS with spinning disks will read a
large tree more slowly than anything here. The operator-facing text that quotes these
numbers has to say so unless a NAS-class run is added.

## Correctness only: the smoke mode

`go test ./tests/e2eproduction` runs the same body at toy scale (a few hundred
entries) on every gate. It asserts, and times nothing:

- the five counters add up: files and directories (the source root included)
  match the workload, entries scanned equals the files stored when nothing is
  skipped, the logical size is the size on disk, and every run reads exactly
  that many bytes;
- the steady-state run reuses content: it reports reuse, wrote less than half
  of the first run, and the repository grew by less than half;
- retention deletes the older run and keeps the other when the two runs share a
  UTC day, and keeps both when midnight UTC fell between them (the assertion
  follows the day the runs landed on, so the gate does not fail around 00:00 UTC),
  a full maintenance window is attempted, and the restore holds every file with
  its content.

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
