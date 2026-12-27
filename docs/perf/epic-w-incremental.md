# EPIC W: what the incremental engine costs by default

Status: **recorded once, on MERCURY, at commit a1f6eee1e. The memory criterion failed,
a budget the recorded run does meet replaces it, and nothing is in the gate.** Peak
resident memory grows with the number of files: 298 MiB at 99,991 entries (files and
directories), 827 MiB at 999,901, which is 2.8 times where the first criterion allowed
1.5. The whole backup process holds memory per entry, inside the engine it embeds, so the
figures below are what the engine costs, and the budget under them is what this page holds
it to.

Two later sets of runs, from 2026-12-26, have sections of their own and change nothing
in the baseline: [inside a 2 GiB container](#inside-a-2-gib-container) on MERCURY, and
[on spinning disks](#on-spinning-disks) on one NAS.

This engine reads the whole source on every run and stores only what changed.
That trade is the right one, and it is also the thing most likely to surprise
somebody who got the engine by default: a nightly run over a large tree reads
that whole tree every night. `docs/perf/README.md` has no baseline for any of
it, and the only measured figures near it are ADR 0008's enumeration numbers,
taken on a laptop. This page is where the figures an operator needs at the
moment they choose will live, with the method that produced them.

## What is measured

Three fixed workloads, and a fourth (`wide-3m`) that I only run inside a memory limit, each one a real deployment: a `config.yaml` the product
loads and validates, the real source reading path, a real Kopia repository on
a local filesystem, the real snapshot driver, retention pruner and maintenance
runner. Content is incompressible and derived from the file index, so a
repository that compressed it away could not look like deduplication.

| workload | entries | shape | file size | change before the steady-state run |
|---|---|---|---|---|
| `wide-100k` | about 100,000 (99,000 files, 990 directories) | 100 files per directory | 4 KiB | every hundredth file rewritten (1%) |
| `wide-1m` | about 1,000,000 (990,000 files, 9,900 directories) | 100 files per directory | 4 KiB | every hundredth file rewritten (1%) |
| `mostly-directories-1m` | about 1,000,000 (100,000 files, 900,000 directories) | one file at the bottom of a chain of nine nested directories, so 90% of entries are directories | 4 KiB | every hundredth file rewritten (1%) |
| `wide-3m` | about 3,000,000 (2,970,200 files, 29,702 directories) | 100 files per directory, and the source is removed before the restore | 4 KiB | every hundredth file rewritten (1%) |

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
verify and in maintenance (which kept the decoded directories and a set of the contents in
use at that commit; since #1875 a verify lets go of a directory once it has read it, and
maintenance still keeps them), a fixed buffer pool (up to about 130 MiB plus 24 MiB per CPU) and the collector's
headroom, which is roughly half of the resident set at the default settings (the live Go
heap peaked at about 169 MB, 429 MB and 430 MB). The first three belong to the embedded
engine, and this repository does not change them.

**The budget that replaces it.** A line through the two wide points is a base of 240 MiB
plus 0.60 KiB per entry (0.68 KiB for `mostly-directories-1m`). The budget is
wide-1m at or under 1,000 MiB, and at most 0.75 KiB per entry between `wide-100k` and
`wide-1m`. The recorded medians are 827 MiB and 0.60 KiB per entry, so both hold with about 20 percent
room. `core/tests/e2eproduction` fails if the records in
`docs/perf/epic-w-incremental/` go over either number, or if a memory cell on this page
says anything they do not hold. Anything past a million entries is a straight line through
two points, so the operator docs quote 3, 5 and 10 million as extrapolated (three million has
since been run inside a limit, below), and the walk's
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
host. MERCURY's Docker data sits on that machine's external drive: colima's folder is a link to
it. The records and `docker info` don't show it.
Every record has `workloads_before_in_process` at 0, so each resident-memory figure is of
a process that ran one workload. The raw records are committed beside this page, as
`docs/perf/epic-w-incremental/records-<workload>.jsonl`, byte for byte as the run wrote
them. The container had no memory limit of its own below the host's, so the figures are what the process
holds, not what a capped container needs. No NAS-class disk is in the baseline. The only one measured
is the single array in [on spinning disks](#on-spinning-disks), and the operator-facing text that
quotes the baseline has to say that.

## Inside a 2 GiB container

`wide-1m` and `wide-3m` on MERCURY on 2026-12-26, each run in a container of its own with
`memory.max` at 2,147,483,648 bytes and `memory.swap.max` at 0, both read inside the
container and written into every record. The kernel killed one of the nine: the third
`wide-3m` run, in full maintenance.

| runs | recorded | finished | killed | peak resident memory, bytes | peak anonymous memory in the container, bytes | the container's own peak, bytes |
|---|---|---|---|---|---|---|
| `wide-1m` before #1875 | 3 | 3 | 0 | 830648320 (821538816 to 833851392) | 838979584 (824758272 to 839512064) | 2147495936 (2147495936 to 2147495936) |
| `wide-1m` with #1875 | 3 | 3 | 0 | 853008384 (818978816 to 896548864) | 854200320 (821919744 to 896434176) | 2147495936 (2147495936 to 2147495936) |
| `wide-3m` with #1875 | 3 | 2 | 1 | 2000302080 (1878544384 to 2094391296) | 2013057024 (1879240704 to 2108776448) | 2147500032 (2147495936 to 2147500032) |

Each figure is the median, with the lowest and highest in brackets, and the killed run counts
with what it held when it was stopped. The first three
`wide-1m` runs measured commit `7ee5bc682`, which doesn't have #1875 (a verify that lets go of
the directories it has read). It was merged while they ran, so the other 3 and
`wide-3m` measured `309b50ad7`, which has it. I kept the two apart instead of mixing them into one median.

Median seconds per phase, of the runs that finished it (for full maintenance and the restore of
`wide-3m` that is two runs, and I quote the higher):

| runs | first run | steady-state run | retention apply | full maintenance | restore |
|---|---|---|---|---|---|
| `wide-1m` before #1875 | 207 | 192 | 22 | 4 | 186 |
| `wide-1m` with #1875 | 215 | 191 | 23 | 6 | 186 |
| `wide-3m` with #1875 | 730 | 605 | 68 | 14 | 575 |

Median of the most anonymous memory seen in each phase, MiB, of the same runs (sampled five
times a second, so a short spike can be missed):

| runs | first run | steady-state run | retention apply | full maintenance | restore |
|---|---|---|---|---|---|
| `wide-1m` before #1875 | 762 | 690 | 736 | 787 | 621 |
| `wide-1m` with #1875 | 736 | 439 | 478 | 815 | 654 |
| `wide-3m` with #1875 | 1591 | 884 | 946 | 1920 | 1537 |

#1875 shows up in the steady-state run and the retention apply, which both read back what is
stored. It doesn't bring the whole workload's peak down, because full maintenance holds at
least as much and didn't change. From `wide-1m` to `wide-3m` the median peak grows by 0.56 KiB per entry, and three million
entries took a median of 1,908 MiB. That's less than the 2.3 GiB the operator formula gives, and still
too much for this container. The three runs peaked at 1,792, 1,920 and 2,011 MiB of anonymous memory, all in full
maintenance, and the last one was killed there. So 2 GiB isn't enough for three million
entries: a run can finish, and it can't be counted on. The two backups and the retention apply had
finished in all three. I didn't open the killed run's repository afterwards. The
harness runs one set in one process, and a daemon that serves the web UI and runs other sets
needs its own memory on top, which I haven't measured.

What the limit counts matters here. Writing the source tree, reading it and writing the
repository all go through the page cache, and the kernel charges that to the container, so
the container's own peak sits at the limit in every run and says nothing about what the engine needs.
The kernel gives those pages back when it has to. Anonymous memory is the part it can't
give back without swap, and that and the process's peak resident memory are the figures to
size by. A small process that starts the measured one and
writes the record shares the limit (at most 36 MiB resident), which is why a run that gets killed still leaves
a record with the phase it was in. The runs are also slower than the baseline's: the first
`wide-1m` run took a median of 207 seconds before #1875, against 117.6 without a
limit. At most 2 GiB of the 4 GB source can stay cached here, so each phase
reads from the disk again, and the records hold the bytes it read. The second `wide-3m` run read
138 GB in its first backup where the first one read 20 GB, and I don't know why.

`wide-3m` took about 25 GB of disk at once, not three times its 12 GB. MERCURY had about 38 GB and
3.6 million inodes free, and three copies of three million files fit in neither. So the harness removes the source after maintenance
and before the restore. The restore is still the whole tree, checked the same way, and it
passed in both runs that got to it.

The records are `capped-2gib-before-1875-wide-1m.jsonl`, `capped-2gib-wide-1m.jsonl` and
`capped-2gib-wide-3m.jsonl` beside the baseline's, every run that was started and in order.
Nothing here is gated.

## On spinning disks

One recorded run each of `wide-100k` and `wide-1m` on HIGARA on 2026-12-26: a UGREEN NAS (linux/amd64, Pentium
Gold 8505) with the work tree on md2, a RAID1 of two 2 TB spinning disks (WD20EARX and
WD20EFAX) under LVM and ext4. The container had 3 CPUs, 2 GiB and no swap. Both
finished.

| workload | first run, s | steady-state run, s | retention apply, s | full maintenance, s | restore, s | peak resident memory, bytes |
|---|---|---|---|---|---|---|
| `wide-100k` | 32 | 29 | 13 | 1 | 34 | 301174784 |
| `wide-1m` | 579 | 949 | 217 | 8 | 697 | 873615360 |

**Read these as indicative.** It's one NAS, one array and one recorded run per size, on a box that was
serving other containers at the time. They measured commit `7ee5bc682`, which doesn't have #1875. They
aren't a baseline, they aren't comparable with MERCURY's as a benchmark, and nothing is gated on them. The larger pair of
disks in the same box, other arrays and other NAS models weren't measured.

The page cache would have hidden the disk, and I can't drop a shared host's caches. So before each
timed phase the harness flushes the filesystem and asks the kernel to let go of every file
under the work tree. The records hold what stayed cached (at most 1.1 MB for `wide-100k`, 242 to
312 MB for `wide-1m`) and how many bytes each phase read from the disk, and both backup
runs of each read at least as many bytes as the source holds. The kernel's cache of directory entries and
inodes doesn't go away like that, so a run after a reboot could be slower still.

The records are `higara-2gib-wide-100k.jsonl` and `higara-2gib-wide-1m.jsonl`. I ran `wide-100k` twice and
left the first one out because its record named the wrong array. Its times were within five seconds of
these in every phase.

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
`epicw_measure_full_test.go`, `epicw_capped_full_test.go` (the memory limit) and
`epicw_evict_linux_test.go` (the page cache and the disk reads) in `core/tests/e2eproduction`, behind the
`kopiabench` build tag, so the ordinary `go test ./...` cannot reach it.

## Running it

The run at `a1f6eee1e` was started from a working session through the queue, not by hand by
the owner. MERCURY is reserved for benchmarks, so every command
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

### Inside a memory limit

The test binary is built first, outside the limit, so the compiler doesn't count. Each run
then takes its own turn, through the queue's depot mode, from a directory that holds only
that binary:

```sh
cd core && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -c -tags kopiabench -o /path/to/bin/w24.test ./tests/e2eproduction
cd /path/to/bin
W=wide-3m
I=1
BENCH_DEVQ_CPU=8 BENCH_DEVQ_MEMORY=2GiB /Users/rom/workspace/bench-queue.sh depot retnd-1860-$W-$I -- --image retnd-arm64 --platform arm64 --disk 28GiB --timeout 4h --parcel capped.jsonl --workspace "$PWD" -- sh -c 'mkdir -p tmp && RETND_W24_COMMIT=<sha> RETND_W24_HOST=MERCURY RETND_W24_DISK="<disk>" RETND_W24_RECORD=$PWD/capped.jsonl RETND_W24_ITERATION='$I' TMPDIR=$PWD/tmp ./w24.test -test.run "^TestEpicWInsideAMemoryLimit$/^'$W'$" -test.v -test.timeout 12h'
```

The spinning-disk runs are the same test built for amd64, with `RETND_W24_EVICT=1` for the
eviction, in a container started with `--memory 2g --memory-swap 2g --cpus 3` and a volume on the
array.

Every record of a run that finished carries `workloads_before_in_process` (inside `run` in the
records of this section), which has to be `0` for the resident-memory figure to mean anything. The killed
`wide-3m` run's record doesn't have it, because the process died before it wrote its counters. Each
run here starts a process of its own, so its peak is still that of one workload.
