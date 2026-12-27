# The incremental engine: snapshots, repositories, and what "incremental" does and does not mean

This is the operator account of EPIC K, the embedded incremental backup
engine (#780-#789), which has been on by default since EPIC W (#1697, ADR
0037). It is the document to read before relying on it, and the one to quote
when a report does not say what somebody expected it to say.

Two engines ship in one binary and a backup set names exactly one of
them:

- **`artifact`**, the engine this product started as. A producer writes a
  finished file — a dump, a tarball, an image — and this manager
  discovers it, pulls the whole thing, verifies it, commits it durably,
  records that it did, and only then removes the remote copy. One
  artifact in, one artifact out, byte for byte.
- **`kopia`**, the incremental engine. A source is a *tree* rather than a
  finished file, and each run stores a **snapshot** of that tree into an
  encrypted, content-addressed **repository**, storing only content the
  repository does not already hold.

Everything below is about the second one. Nothing below changes anything
about the first: an artifact backup set behaves exactly as it did before
EPIC K existed, and nothing in the artifact path consults the incremental
engine's configuration, its gate, or its repositories.

**Contents**

- [The production gate](#the-production-gate)
- [Artifact and incremental, side by side](#artifact-and-incremental-side-by-side)
- [Scanning is not incremental storage](#scanning-is-not-incremental-storage)
- [The five numbers a run reports](#the-five-numbers-a-run-reports)
- [Source-consistency modes](#source-consistency-modes)
- [The metadata-trust model](#the-metadata-trust-model-and-what-it-is-for-here)
- [Repository domains](#repository-domains)
- [Where a repository's bytes live](#where-a-repositorys-bytes-live)
- [Verification](#verification)
- [Snapshot retention, holds and the restore point](#snapshot-retention-holds-and-the-restore-point)
- [Maintenance](#maintenance)
- [Read-only sources and the two write probes](#read-only-sources-and-the-two-write-probes)
- [Configuration reference](#configuration-reference)
- [What this build does not do](#what-this-build-does-not-do)

Runbooks — creating an incremental set, repository corruption, credential
recovery — are in [`docs/incremental-runbooks.md`](incremental-runbooks.md).
The commands are on [the reference
page](https://retnd.github.io/retnd/reference.html#cli); the
wire contract is `api/v1/openapi.json` and
[`docs/api/contract.md`](api/contract.md).

## The production gate

The incremental engine is **on by default** (#1702, ADR 0037). A
`config.yaml` with no `incremental_engine` block runs it, and one line
turns it off:

```yaml
incremental_engine:
  enabled: false
```

One environment variable overrides the file, in **both** directions:
`RETND_INCREMENTAL_ENGINE=1|true|yes|on` enables it even where the file
turns it off, and `0|false|no|off` disables it even where the file says
nothing or enables it:

```bash
RETND_INCREMENTAL_ENGINE=0 retnd run
```

Unset or empty defers to the file. A value that is neither spelling is
**refused when the configuration is validated**, naming the variable and
the spellings it accepts, rather than being quietly read either way.

The daemon says once, on its `daemon_start` line, what the gate resolved
to (`incremental_engine_enabled`) and where from
(`incremental_engine_from`: `default`, `config_file` or `environment`).

One function resolves it, `config.Config.IncrementalEngineEnabled()`, and
nothing else re-derives it.

The variable is read by the **engine** process, the one that runs the
cycle, and not by the web host. `container/compose.yaml` passes it through
to the engine service by name, so on a compose deployment
`RETND_INCREMENTAL_ENGINE=0` in `container/.env` and a restart is the kill
switch, with no edit to `config.yaml`. See
[`docs/deployment.md`](deployment.md#the-incremental-engines-gate-and-where-to-set-it-in-a-container-deployment).

### What the gate stops, and what it deliberately does not

With the gate **off**:

| Refused | Unaffected |
| --- | --- |
| creating or updating a backup set with `engine: kopia` | every `artifact` backup set, entirely |
| an incremental set's snapshot cycle | loading and validating a configuration that already declares `kopia` sets |
| `snapshot verify` | `backup-set test-connection`, on either engine |
| `snapshot restore` | artifact discovery, transfer, retention and prune |
| repository maintenance | the journal, the API, the web interface |
| the repository probes and their alerts | |

The refusal names the one setting that turned the engine off
(`config.Config.IncrementalEngineRefusal()`), so it reads either

```text
the incremental (kopia) backup engine is turned off in this deployment by
incremental_engine.enabled: false in config.yaml: set
incremental_engine.enabled: true, or remove the line, to turn it back on;
existing artifact backup sets are unaffected
```

or, when the environment did it,

```text
the incremental (kopia) backup engine is turned off in this deployment by
RETND_INCREMENTAL_ENGINE=0 in the environment: unset RETND_INCREMENTAL_ENGINE,
or set it to 1, to turn it back on; existing artifact backup sets are
unaffected
```

It reaches a caller as `config.ErrIncrementalEngineDisabled`, an HTTP
**409** with error code `INCREMENTAL_ENGINE_DISABLED`, and an ordinary
CLI failure (exit `1`).

**Turning the gate off never bricks a daemon.** A configuration holding
incremental sets still loads, still validates, and still backs up every
artifact set on its schedule; the incremental sets report the refusal
above. That asymmetry is the whole design of the flag: a deployment that
has to disable the engine at 3am — because a repository is unreachable,
because a maintenance pass went wrong, because a release is being rolled
back — must not have to choose between the engine and the rest of its
backups.

A snapshot restore is **refused rather than silently skipped** when the
gate is off. A restore that reported success and wrote nothing is the one
failure mode a backup product may never have.

## Artifact and incremental, side by side

| | `artifact` | `kopia` |
| --- | --- | --- |
| What the source is | finished files a producer wrote | a directory tree |
| Which sources it reads | any bundled backend, **including `sftp`** | a backend whose listing can be bounded: `local_volume`, `s3`. **Not `sftp`** ([why](#what-this-build-does-not-do)) |
| What one run produces | one artifact, copied whole | one snapshot manifest |
| What is stored | the whole file, every time | only content the repository does not already hold |
| Identity | set plus remote basename (`model.ArtifactID`) | the set's `uuid` lineage plus a manifest id |
| Where it lands | the backup root, as files you can see | an encrypted repository under a reserved namespace |
| Restore | copy the artifact back yourself | `retnd snapshot restore` |
| Deletes the remote original | yes, after a verified backup, unless read-only | **no**, never |
| Retention | FR-18 GFS over artifacts | the same GFS chain, over snapshots |
| Deduplication across runs | none | the reason the engine exists |
| Config keys it reads | `local_path`, `include`, `completion`, `validation` | `repository_domain`, `source_consistency`, `verification_*` |

That first pair of rows is the engine/source split this product intends,
rather than an accident of what got implemented first. **The `artifact`
engine is how a remote machine's finished output is pulled off it** — it
is the SFTP half of this product, and it stays the answer for a producer
writing dumps onto a server somewhere. **The incremental engine snapshots
a source tree this deployment can walk in bounded memory**: a local
volume, a mounted export, an object-store prefix. A tree over SFTP is
refused at run time rather than walked, for the reason
[below](#what-this-build-does-not-do).

The engine is chosen once, at creation. A create that names `--engine` gets
it. One that does not gets the engine its source can use (#1702):
`kopia` for a directory this deployment can walk, `artifact` for a source
reached over SFTP, and `retnd backup-set create` prints which and why. A
set in a file that has no `engine:` key still means `artifact`, and always
will. The engine is **not** editable afterwards: `backup-set patch` has no `--engine` flag, and the
two engines identify what they store in incompatible ways, so a set that
changed engine in place would abandon everything it had already stored
under an identity nothing would look for again. Moving a source onto the
incremental engine is therefore a *new backup set*, and it is a
deliberate operator procedure — see [the migration
runbook](incremental-runbooks.md#runbook-1-moving-a-source-onto-the-incremental-engine).

**retnd never converts an `artifact` set into a `kopia` one.** Not on
upgrade, not on a configuration reload, not as a convenience. An existing
artifact backup set that was running before the incremental engine
existed keeps running exactly as it was, with the same artifacts, the
same retention verdicts and the same journal rows.

The keys are refused across the line rather than ignored. An incremental
create that passes `--local-path` or `--completion-strategy` is refused
by name:

```text
retnd: service: invalid request: invalid config (3 problems):
  - sources[0].backup_sets[1]: local_path is only read by the "artifact" engine, and this set runs the "kopia" engine; remove the key, or set engine: artifact
  - sources[0].backup_sets[1]: completion.strategy is only read by the "artifact" engine, and this set runs the "kopia" engine; remove the key, or set engine: artifact
  - sources[0].backup_sets[1]: repository_domain "nodomain" is not declared in repository_domains (declared: production)
```

A key that cannot ever be acted on is refused rather than ignored, and
`--repository-domain` has no default at all, because which security
boundary a source's history is kept in is exactly the decision that has
to be intentional.

## Scanning is not incremental storage

This is the section to read if you only read one.

**Every run walks the whole source tree, and reads all of it.** There is
no "incremental scan", no change journal, no watcher, and no inotify. A
run enumerates every entry under the source root, streams every file's
content through, and stores only the content the repository does not
already hold. What is incremental is **the storage**, and in this build
that is the only thing that is.

Three costs, and they scale with three different things:

| Cost | Scales with | Every run? |
| --- | --- | --- |
| **Scan** — enumerate the tree, stat every entry | the **number of entries** | yes, all of them |
| **Read** — pull bytes off the source | the **size of the tree** | yes, all of it |
| **Store** — write bytes into the repository | the content the repository does not already hold | rarely, and often almost nothing |

So a million-entry source with nothing changed in it is still a
million-entry walk and still a full read. What collapses is the third
row: almost nothing is written, because almost nothing is new.

### Why the read is not skipped, when the engine could skip it

The engine underneath can reuse a file's content from the previous
snapshot on a metadata comparison, and the tree path in this product
**deliberately does not let it**. The rule is one sentence:

> Content is reused, files are not.

Deduplication happens *below* the boundary, on content that has already
been read. The reason is what the metadata actually is: a size and a
modification time captured at scan time, from a live directory somebody
else is writing to. A modification time is settable — `rsync --times`,
`cp -p`, `tar -p`, an editor that preserves timestamps, restoring the
source itself from a backup — so skipping a file's content because its
size and mtime look familiar is how a rewritten file silently keeps its
old content in every snapshot from now on, discovered on the day somebody
restores it.

That is a real trade and it is worth being blunt about which way it went:
**this engine buys storage, not source I/O.** A nightly run over a 2 TB
tree reads 2 TB off the source every night. What it does not do is store
2 TB every night. If the bottleneck is the source's own disk or its
network link rather than the space the copies occupy, this engine does not
solve that problem, and the honest answer is a smaller source root, an
exclude list, or a longer interval.

### What the default costs, measured

These cells are copied from [`docs/perf/epic-w-incremental.md`](perf/epic-w-incremental.md),
which holds the method and the medians of five, with the lowest and highest in
brackets, recorded on MERCURY (an arm64 Mac, 8 CPUs, its Docker disk on an
external drive) at commit `a1f6eee1e` (#1706). A test fails if a cell here says
anything the baseline page does not. Nothing is gated.

| metric | `wide-100k` | `wide-1m` | `mostly-directories-1m` |
|---|---|---|---|
| first full run, seconds | 6.2 (5.4 to 6.8) | 117.6 (106.6 to 156.9) | 87.2 (66.3 to 164.7) |
| steady-state run, seconds | 3.4 (3.3 to 4.7) | 137.3 (112.8 to 146.7) | 51.9 (31.4 to 67.3) |
| source bytes read, steady-state run | 405504000 | 4055040000 | 409600000 |
| repository bytes written, steady-state run | 6417743 | 64165001 (64160904 to 64193685) | 9187493 (9187425 to 9191589) |
| peak resident memory, bytes | 312741888 (286490624 to 316784640) | 867348480 (849915904 to 892547072) | 942690304 (916393984 to 954798080) |
| full maintenance window, seconds | 0.26 (0.25 to 0.26) | 3.16 (3.08 to 3.18) | 7.71 (7.68 to 8.07) |
| retention apply, seconds | 0.54 (0.50 to 0.56) | 19.08 (17.20 to 21.45) | 7.11 (6.72 to 7.31) |
| restore throughput, MB/s | 96.5 (91.1 to 103.9) | 28.8 (25.0 to 33.1) | 3.5 (3.0 to 4.2) |

None of these figures come from a NAS. I have one recorded run each of two sizes on one NAS with
spinning disks (one RAID1 array of two 2 TB disks, a container with 3 CPUs and 2 GiB, a box doing other
work, so indicative): 990,000 files took about 579 seconds the first time and
about 949 on the next run, and 99,000 files took about 32 and 29
([the details](perf/epic-w-incremental.md#on-spinning-disks)).

The shape is what the table shows: the first run reads the whole tree and stores
all of it, and every later run reads the whole tree again and stores what
changed. The enumeration figures below were taken on a laptop.

`source_bytes_read` is therefore close to `logical_bytes` on every run,
and the gap that matters is between `source_bytes_read` and
`repository_bytes_written`. `content_reused_bytes` is that gap, stated
directly.

The walk itself is not avoided either, and a source large enough for the
enumeration alone to exceed the backup window is a source this design
does not rescue.

The walk on its own is bounded in memory. It streams entries and holds
resumable directory frames rather than a slice of everything or a stack of
pending paths, so the walk's peak memory does not grow with entry count. That is
the walk, measured alone: the whole backup process does grow, as the table above
shows. ADR 0008's measured figures for the walk, on an Apple M5 with APFS:

| entries in one flat directory | peak heap | time to first entry |
| --- | --- | --- |
| 100,000, unbounded `List` | 44.4 MiB | 320 ms |
| 100,000, bounded enumerator | 3.5 MiB | 1.97 ms |
| 1,000,000, unbounded `List` | 493.4 MiB | 102.45 s |
| 1,000,000, bounded enumerator | 4.2 MiB | 12.26 ms |

Ten times the entries, roughly 1.2x the memory. The same holds for a tree
that is mostly directories, which is the shape these deployments actually
have: 1,000,000 subdirectories cost 3.8 MiB with resumable frames against
63.1 MiB with a stack of pending paths.

**Incremental storage** is the other half. A snapshot is a manifest over
content-addressed blobs. Content the repository already holds — because
last night's run stored it, because another file in the same tree has the
same content, because a set sharing the domain stored it — is referenced,
not written again. A snapshot of a 100 GB tree that changed by 1% is not
a second 100 GB copy; it is a manifest plus roughly the changed content,
compressed.

Two consequences worth stating plainly, because both surprise people:

1. **A snapshot is not a file you can see.** There is no artifact on the
   backup root to copy. The bytes live inside the repository's own
   namespace, encrypted, and the only supported way to get data back out
   is `retnd snapshot restore` (or the Restore screen, which submits
   the same operation).
2. **Deleting a snapshot frees nothing on its own.** Retention removes a
   manifest. The content behind it stays in the repository's packs until
   [maintenance](#maintenance) decides nothing references it any more.

### Memory for a whole run

A whole run needs about 250 MiB plus 0.7 KiB for every file and directory in the tree.
That is the measured line (a base of 240 MiB plus 0.60 KiB per entry, and 0.68 KiB for a
tree that is mostly directories, rounded up), and the repository's tests hold the recorded
run to a budget of wide-1m at or under 1,000 MiB and at most 0.75 KiB per entry. The
walk's own memory is flat (ADR 0008's table above), and the whole run's is not.

| files and directories | memory the process wants | where it comes from |
|---|---|---|
| 100,000 | 298 MiB | measured |
| 1,000,000 | 827 MiB | measured |
| 3,000,000 | about 2.3 GiB | extrapolated |
| 5,000,000 | about 3.6 GiB | extrapolated |
| 10,000,000 | about 6.9 GiB | extrapolated |

The first two rows are the recorded medians on the host above. The other three come from
the rounded formula (250 MiB plus 0.7 KiB per entry), not from a run. Three million entries
have since been run inside a 2 GiB limit: they came in a little lower, and one run of three was
killed, see below. Past roughly 4 to 8
million the walk's sets spill into temporary files, which in a container are a tmpfs and so
memory again, so the real figure there could fall on either side of the line.

Where it goes: the pending index of an upload (kopia flushes it at the end of a run or
after ten minutes, whichever comes first), the tree walks in verify and in maintenance
(each keeps a set of the contents it has seen, and maintenance keeps decoded directories
too; a verify lets go of a directory once it has read it, since #1875), a buffer pool that is
fixed (up to about 130 MiB plus 24 MiB per CPU) and stays after the first run, and the
collector's headroom, which is about half of what the process holds at the default
settings. Apart from the directories a verify used to keep, the first three belong to the
embedded engine and this repository does not change them.

The formula is what the process holds, not what a container needs: a container also counts
the files the run writes and reads through the page cache and the temporary files, and a
container sitting at its limit has no room for a spike. So size it with headroom. On the
numbers above and the runs inside capped containers on 2026-12-26 (diagnosis runs with 4
CPUs and no swap, two or three of each, not a benchmark), 512 MiB covers about 200,000
files and directories (three runs, all finished, peaking at 313 to 356 MiB), 1 GiB about
500,000 (two runs of 500,000, both finished, peaking at about 505 and 471 MiB), and a tree
of a million wants 2 GiB (three runs, all finished, peaking at 767 to 821 MiB). A million
entries in 1.5 GiB was killed in one of two runs and in 1 GiB in one of two. A tree where
nearly every entry is a directory needs more room: at 200,000 entries in 512 MiB one of
three runs was killed during the restore, 100,000 in 512 MiB and 200,000 in 1 GiB finished
three times out of three, and so did a million in 2 GiB, peaking at 857, 918
and 956 MiB. (The 100,000 in 512 MiB also finished three times out of three in those runs,
and was killed in a later run on a 4 CPU cpuset, so see the end of the next paragraph.)

I also recorded runs inside a hard 2 GiB limit with no swap on the benchmark host (8 CPUs,
2026-12-26). At a million entries 3 of 3 runs finished, peaking at 783 to 795 MiB, before a verify let go of the
directories it had read (#1875), and with that change 3 of 3 runs finished, peaking at 781 to 855 MiB. The change
lowers what the later run holds but not the peak, which full maintenance sets. At three million entries, with the
change, 2 of 3 runs finished, peaking at 1792 to 1997 MiB, and the kernel killed the third in
full maintenance. So 2 GiB isn't enough for three million small files: a run can finish, and
it can't be counted on. Those are one set in a test process, and the whole daemon needs more. I'd
give a tree of that size 3 GiB, which I haven't run
([the runs](perf/epic-w-incremental.md#inside-a-2-gib-container)).

The diagnosis runs above saw 4 CPUs, and the number of CPUs matters. The embedded engine keeps up to 24
MiB of idle buffers for every CPU the process can see, and its own verify, restore and
maintenance workers follow that number too. retnd's code has no worker count that follows
the CPUs (uploads run one at a time), but it cannot bound the engine's. A CPU limit on a
container does not hide the host's CPUs, only a cpuset does. The same runs on a host that
showed the container 28 CPUs, with no CPU limit and no swap (diagnosis runs, 2026-12-26):
200,000 entries in 512 MiB finished three times out of three (peaking at 386, 404 and 419
MiB), 100,000 entries that are nearly all directories in 512 MiB were killed three times out
of three within 11 seconds, 500,000 in 1 GiB finished once in three (peaking at 537 MiB),
and a million in 2 GiB finished twice in two (peaking at 981 and 1021 MiB). So on a host
with many CPUs, add up to 24 MiB for every CPU above 4 to the container, or give it a
cpuset of 4 to 8 CPUs. The sizes from the diagnosis runs above (512 MiB, 1 GiB, 1.5 GiB and the first
three runs of a million in 2 GiB) are 4 CPU numbers, and the recorded runs in 2 GiB at one and three million are 8 CPU
numbers. I ran both pieces of
advice on that host the same day. With 28 CPUs visible and 24 MiB for each CPU above 4
added, 100,000 mostly-directory entries in 1088 MiB (512 plus 576) finished three times out
of three, peaking at 632, 596 and 599 MiB, and 500,000 in 1600 MiB (1 GiB plus 576)
finished three times out of three, peaking at 562, 650 and 667 MiB, so the rule is an upper
bound and not a tight one. With a cpuset of 4 and the plain sizes, 500,000 in 1 GiB finished
(peaking at 515 MiB), but 100,000 mostly-directory entries in 512 MiB was killed once, so
give that shape 1 GiB.

When a tree does not fit, the kernel kills the process, and retnd writes no line about the
kill, because the kernel gives it no chance to (it does warn before the run, see the next
section). Look for the exit status 137 or the
out-of-memory kill in the container's own log. Nothing already stored is lost: the source
is only read, the snapshot manifest is written last, the repository and the catalog are
left consistent by design, and the next start reconciles. But the run repeats and fails
the same way, and the daemon that died runs every other set too, so one set with a few
million entries stops the backups of all of them. A 2 GiB container with 3 million entries is
too small: one of three recorded runs was killed. The compose file
recommends 1Gi for the engine, which is the small default and not enough for a million
entries.

### The warning before a run that may not fit, and the entry ceiling

Before each incremental run I compare the formula above with the memory the process can have:
the smallest of the container's limit (cgroup v2 `memory.max` or v1
`memory.limit_in_bytes`, on the process's own group and the groups above it) and the host's
`MemTotal`. When the estimate is larger, retnd writes one `snapshot_memory_warning` event with
the entries, the estimate, the limit and the file the limit came from. You see it in the log,
on stderr when you use `retnd run`, and in the backup set's activity feed in the browser. The
run starts anyway. The warning uses the formula as it is, so it leaves out the headroom, the
page cache and the CPUs described above: no warning is not a promise that the run fits.

The number of entries comes from the set's newest run that stored a snapshot (its files plus its
directories, not `entries_scanned`, which leaves directories out). A set with no such run gets
its source listed once before the run, without reading any file, and the listing stops at the
first entry that does not fit, so the warning then says "at least". Every later run uses the
recorded number and lists nothing extra. If I can't read the memory or count the source
(macOS has neither file, for example), nothing is said.

If you would rather have a run stop than risk the process, set a ceiling:

```yaml
engine: kopia
max_entries: 500000
```

or `retnd backup-set patch <id> --max-entries 500000`, or "Most files and directories in one
run" on the backup set's page. The run counts what it finds, files and directories, and stops at
the first one over. It fails with `SNAPSHOT_ENTRY_CEILING_EXCEEDED` at the start of its error,
writes no manifest and leaves the earlier restore points as they are. Only that run's own count
refuses it: a set that was too large yesterday and is smaller today just runs. File content
stored before the stop stays in the repository unreferenced until maintenance removes it. No key
means no ceiling, and `--max-entries 0` takes one away.

The warning and the ceiling count the same thing: every regular file and every directory that has
at least one of those files somewhere below it, without the backup set's own top directory. A file
with three hard links in the tree counts three times, once for each name. Symlinks and special
files (sockets, devices, named pipes) are skipped, so they don't count, and neither does anything
under `exclude_paths` or an empty directory.

## The five numbers a run reports

A run reports five separate measurements and **deliberately no total**.
`retnd snapshot list`, `snapshot show`, the API's `Snapshot` model and
every screen show all five:

| Field | What it measures |
| --- | --- |
| `entries_scanned` | how many source entries the pass considered, of every kind, **including the ones it deliberately skipped**. Not files plus directories: that reconstruction leaves out everything the pass refused |
| `logical_bytes` | the size of the tree as the source described it. This is what was **scanned**, and never what was uploaded |
| `source_bytes_read` | bytes the pass actually pulled off the source. An incremental engine still reads the source; this is what that cost |
| `repository_bytes_written` | bytes that actually landed in the repository's storage, after deduplication and compression. **The only one of these numbers that is storage growth** |
| `content_reused_bytes` | bytes the pass did not have to store again. The gap between read and written |

A single "bytes backed up" figure would report a 100 GB tree
deduplicated down to 200 MB of new content as a 100 GB upload, every
night, forever. That is why there is no such field and no plan for one.

**Absent is not zero.** Every one of those counters is nullable on the
wire, along with `source_complete` and `duration_seconds`, and null means
*nobody measured this* — the honest state of a run that died before its
manifest was recorded, and of a snapshot adopted from the repository by
crash reconciliation. Every surface prints `not measured`, never `0`:

```text
entries scanned: not measured
files:           not measured
directories:     not measured
logical size:    not measured
written:         not measured
reused:          not measured
```

"reused: 0 bytes" would send an operator hunting a fault in a backup that
is working, and "files: 0" would report an empty source every time a scan
crashed.

A run also carries the phase it reached: `SOURCE_SCAN`,
`SNAPSHOT_WRITE`, `MANIFEST_COMMITTED`, `VERIFICATION`, `SUCCESS`,
`FAILED`, `QUARANTINED`, `LOST` or `DELETED`. **Only `SUCCESS` is a
restore point.** A run has a `run_id` from the moment the pass starts and
a `snapshot_id` — the engine's manifest id — only once a manifest has
been committed, so a failed run has the first and not the second.

## Source-consistency modes

An incremental run reads a tree over a period of time while something
else may be writing to it. What that run can honestly claim about the
result depends entirely on what the operator arranged, and **this product
cannot detect which of the three arrangements is in force**. So it is
declared, per set, with `source_consistency` (`--source-consistency`),
and recorded **on every run** rather than only in the configuration: a
claim about the moment the data was read is not a claim about the
configuration as it stands now.

| Mode | What it means | A point in time? | A mutation observed during the run is |
| --- | --- | --- | --- |
| `live_best_effort` | the source is read while whatever writes to it keeps writing | **no** | ordinary — the mode exists to accommodate it |
| `externally_quiesced` | the operator stopped, flushed or locked the writers for the run | no | a **contract violation**: the arrangement did not hold |
| `external_snapshot` | the run reads a frozen image — LVM, ZFS, VSS, a read-only clone | **yes** | a **contract violation**: the path was not the snapshot |

`live_best_effort` is the default, because it needs no cooperation and it
promises the least: each file is captured coherently **or reported**, and
the set of files is not a point in time. Two files in one
`live_best_effort` snapshot may be from either side of a change that
happened between them.

**Only `external_snapshot` is ever rendered as "consistent".** Under the
other two, a run whose every file was captured coherently is `complete`,
which is a different sentence from consistent, and both appear in a run
report.

Declaring a mode buys one thing that matters: a mutation observed during
the run can be reported **against the claim**. Both of the stronger
arrangements fail silently otherwise — a quiesce hook that stopped the
wrong container, a "snapshot path" that was actually the live mount — and
"this run was complete, and your belief about it is false" is exactly the
sentence an operator needs and never gets anywhere else.

Not every failure is evidence of a broken claim. Only `incomplete`,
`retried` and `vanished` captures are evidence the source moved; an
`EACCES` is not, and reporting a permission error as a broken quiesce
sends somebody to look at the wrong thing.

### Every capture has a proven window

The reader that captures one file bounds its own read window and ends in
exactly one of six outcomes. There is no "probably fine":

| Outcome | Verified? | Run incomplete? | Meaning |
| --- | --- | --- | --- |
| `stable` | yes | no | nothing moved; metadata identical before and after |
| `retried` | yes | no | something moved, and a later attempt within the bound saw a file that held still. The stored digest is the settled content, never the torn read |
| `incomplete` | **no** | yes | the source kept moving: not captured coherently within the retry bound |
| `unreadable` | **no** | yes | the source did not answer: an open, read or stat failed, or the run was cancelled |
| `vanished` | **no** | yes | the path no longer names anything |
| `not_a_file` | no | no | the path names a symlink, directory, socket or device |

The checks behind those verdicts are stat-before, **fstat on the open
descriptor** after (which answers about the object the bytes came from
even after the path was replaced), byte count against that fstat's size,
a stat of the *path* after the read (which catches a rename or a delete
that leaves the descriptor perfectly readable), a device+inode comparison
that tells "rewritten" apart from "a different file renamed onto this
path", and — the only check that sees a mutation whose metadata was
restored — a second full read with the digests compared.

The full argument, including why this is two axes and not one, is
[ADR 0009](adr/0009-source-consistency-and-metadata-trust-model.md).

## The metadata-trust model, and what it is for here

The section above says the tree path reads every byte. This section is
the model behind that decision, and it is worth reading because it is
what a run *reports* about its source even where it does not change what
the run reads.

The pinned engine (kopia v0.23.1) reuses a file's content from the
previous snapshot when the current directory entry and the stored one
agree on **name, mode, owner, modification time and size**. That is the
complete test, and it is the correct, standard heuristic for a snapshot
tool. It is also not proof of identity, and the resolutions available
here are coarse: SFTP carries mtime as whole seconds, and this engine's
transport keeps unix seconds on every path, so even a filesystem that
records nanoseconds contributes none of them.

So each backend is classified by what it can actually *prove*:

| Backend | mtime precision as kept here | backend hash without a read | generation id | trust class |
| --- | --- | --- | --- | --- |
| `local_volume` | 1s (the disk keeps 1ns; the transport keeps seconds) | none | no | **weak** |
| `s3` | 1ms | md5 (ETag, single-part objects only) | yes | **strong** |
| `sftp` | 1s | none | no | **weak** |

No timestamp resolution, however fine, reaches `strong`. A hash that
costs a full read of the file **is** the read, so it is not evidence that
lets a read be skipped and is not recorded as one. `unknown` — an
unclassified backend, or one whose sizes do not hold still — is treated
more harshly than `weak` on purpose: a weak signal can be sampled
around, an unestablished one cannot.

The class then feeds a verification policy, under one of two presets:

| Trust class | `trust_metadata` | `conservative` |
| --- | --- | --- |
| `strong` | compare the backend's hash or generation id every run; read anything it cannot answer for; full read floor **90 days** | the same, plus every path read in full **every 30 days** |
| `weak` | re-read **5% of paths** every run (a deterministic sample, hashed from the path), every path at least **weekly** | **read and hash every file every run** |
| `unknown` | read and hash every file every run | read and hash every file every run |

Two properties hold over every input, including classes and presets this
code does not recognise: **no policy ever permits skipping content
forever**, and any policy that may skip content names the interval after
which it stops. An unrecognised preset is treated as `conservative` and
an unrecognised class as `unknown` — a typo must never buy a weaker
policy than the one that was asked for. Sampling is a hash of the path
rather than a random draw, so a run's cost and a run's coverage are both
reproducible.

**In this build the preset is not a configuration key.** The tree
snapshot path is pinned to `conservative`, and not because it is the
safe-looking default: a tree run reads every byte the source offers
regardless, so `conservative` is the preset that *describes what actually
happens*. Recording `trust_metadata` on a run report would put a claim on
the record that the run did not act on. So there is no
`metadata-trust` key in `config.yaml` and no flag for it; the class and
the policy are reported on the run, and the read happens either way.

What the classification buys today is therefore honesty rather than
speed: a run says which backend it read, what that backend can prove, and
which policy would have applied. If a future change lets the tree path
skip content, this is the model it will have to satisfy first — and it
will still not be allowed to skip forever.

## Repository domains

A **repository domain** is a security boundary: one encrypted repository,
one passphrase, one deduplication span, one maintenance owner, one
corruption fate. A backup set *names* one, and that is required for an
incremental set and refused for an artifact one.

Two sets sharing a domain share all six of those things. That is the
point of sharing — deduplication across sets is where the storage saving
comes from — and it is also the reason the decision is never defaulted.

Domains are declared at the top level of `config.yaml`:

```yaml
repository_domains:
  - id: production
    description: Snapshots of the production tree
    isolation: shared
    passphrase:
      file: /etc/retnd/secrets/production.passphrase
```

| Field | Required | Notes |
| --- | --- | --- |
| `id` | yes | how a backup set names it, and the directory its bytes live in. No slashes, not `.` or `..`, no control characters |
| `description` | no | never interpreted. It exists because a list of five domain ids with no prose is a list nobody reviews, and reviewing it is how an isolation mistake gets caught before an audit does |
| `isolation` | **yes** | `shared` or `isolated`. There is no default in either direction: defaulting to shared would make an isolation boundary a belief, and defaulting to isolated would silently forgo the deduplication that is the reason to run the engine |
| `passphrase` | yes, for a domain a set references | `file`, `env` or `command`, a reference and never material. `--generate-passphrase` writes a `file` reference for you ([below](#a-domain-with-a-generated-passphrase)) |
| `medium` | no | a declared s3 storage medium to hold the repository instead of the backup root ([below](#a-domain-on-an-s3-medium)) |
| `maintenance.enabled` | no | `false` stops this deployment's daemon maintaining this domain ([Maintenance](#maintenance)) |

There is **no field to paste a passphrase into**, and there will not be.
The three sources are the same three this file already offers for the SSH
key and for `key_encryption`: `file` reads a path, `env` names an
environment variable, `command` is an argv array whose stdout is the
secret (invoked directly, never through a shell), which is the path a
secrets manager is adopted through without this project taking a
dependency on anybody's SDK.

A declared domain that no set references yet is legal and staged: that is
how an operator builds one up. The passphrase requirement is enforced
where the reference is.

**A domain can be declared without editing this file**, and only
declared. `retnd repository create <domain> --isolation shared|isolated
--passphrase-file F` (also `--passphrase-env`, and `--passphrase-command`
once per argv word), `POST /repositories`, and the *Define a repository
domain* screen all write the same `repository_domains:` entry atomically
and hot-reload the deployment, so the domain is nameable by a backup set
at once. A `backup-set create` that names a domain nothing declares yet
can declare it in the same write when it carries the domain's answers
(`--repository-isolation`, `--generate-repository-passphrase` or a
passphrase reference, `--repository-owner`, and `--repository-location`
while the deployment has no storage location yet), which is the only way a
deployment with no config.yaml can declare one. What they write is the DECLARATION: no store is created, no
storage is opened and no passphrase is resolved — the repository is
realized by the first backup run that stores a snapshot in the domain,
which is what already happened for a domain named on the add-backup-set
wizard's repository step. There is still no verb that EDITS or REMOVES a
domain: changing or retiring one is an edit to `config.yaml` — see [the
migration
runbook](incremental-runbooks.md#runbook-1-moving-a-source-onto-the-incremental-engine).

### A domain with a generated passphrase

A fresh install has no passphrase file to point at, so `repository create`
can make one: `retnd repository create <domain> --isolation shared|isolated
--generate-passphrase`, or `generate_passphrase: true` on `POST /repositories`
(#1701). The isolation answer is still required. I draw 32 bytes from
`crypto/rand` and write them once to
`repository_passphrases/<domain>.passphrase` beside `config.yaml`, a 0600 file
in a 0700 directory that is never under the backup root, and the domain
declares it as its `passphrase.file`. `key_encryption` is not used for it
(ADR 0037 gives the reason), and the passphrase is on no surface: not a
response, a log line, a metric, an event or an error.

A passphrase that only lives on the machine it protects dies with that
machine, so the domain reads `DEGRADED` until two things have happened.
`retnd repository passphrase export <domain> --to <file>` writes the
passphrase to a file you name (never over one that exists, never printed),
and after you have put that file somewhere that is not this machine,
`retnd repository passphrase confirm-export <domain>` says so. Both have a
route (`POST /repositories/{domain}/passphrase/export` and
`.../confirm-export`), and `repository health` and `GET /repositories` show
where it stands in `passphrase_custody`. A domain whose passphrase you
pointed at yourself reads `reference` there and is never held back for it.

If the file is deleted or unreadable, the domain reads as invalid
credentials and `FAILING`. No run creates a repository or a replacement
passphrase while it is missing, because an empty repository opened with a new
key would look like a healthy one. [Runbook
3](incremental-runbooks.md#the-repository-passphrase) has the way back.

## Where a repository's bytes live

In one of two places: a **local** repository under the backup root, in a
reserved namespace, or a bucket on a declared **s3** storage medium (#1705).
A domain that names no medium is local, which is every domain written before
this build.

```text
<backup_root>/.retnd/repositories/<domain>/    the repository's own blobs
<backup_root>/.retnd/state/                    connection config, index caches, maintenance ownership
```

The reservation is the mechanism, not the dot prefix. A backup root is a
populated, exported, walked directory: artifacts arrive in it, a catalog
records them, retention decides which stop being protected, and a prune
deletes those. A content-addressed repository dropped into that same
directory is a few thousand files with names like `p0a1b2c3` and no
sidecar manifest, and the most likely outcome is not an error — it is a
prune that removes pack files, and a repository that cannot restore
anything, discovered later. So one predicate decides it: everything under
`<backup_root>/.retnd` is repository internals, is never an artifact,
and artifact management may not enter it.

If you exclude one path from an SMB share, a virus scanner, or a backup
of the backup, exclude `.retnd`.

### A domain on an s3 medium

`repository_domains[].medium` names a storage medium EPIC E already
declares, and the domain's repository goes into that medium's bucket:

```yaml
storage_mediums:
  - id: offsite_s3
    type: s3
    region: eu-central-1
    bucket: nas-backups
    prefix: retnd
    credentials:
      file: /var/lib/retnd/secrets/offsite_s3.credentials

repository_domains:
  - id: offsite
    isolation: isolated
    medium: offsite_s3
    passphrase:
      file: /var/lib/retnd/secrets/offsite.passphrase
```

```text
<medium prefix>/.retnd/repositories/<domain>/   the repository's own blobs, in the medium's bucket
<backup_root>/.retnd/state/                     connection config, index caches, maintenance ownership, still local
```

The repository sits under `.retnd/repositories` inside the medium's prefix
for the same reason the local one does: the medium's artifact keys are
`<prefix>/<source>/<set>/<artifact>`, and pack blobs next to them would be
pack blobs something eventually lists as artifacts. The bucket is reached
with the medium's own credential reference, so nothing new holds a key, and
the adapter speaks S3 natively rather than through rclone.

`retnd repository create <domain> --isolation ... --medium offsite_s3` and
`medium` on `POST /repositories` write the same entry. The medium has to
be declared and has to be `s3`: a `local_volume` medium is refused, and
so is `medium: local`, because a domain under the backup root names no
medium at all.

**The location is fixed once the domain holds a snapshot.** A moved
location looks exactly like an empty repository, and the next run would
start a second history beside the first. So a configuration write that would move it
(`medium edit` changing the bucket, endpoint or prefix of the medium a
domain names, or any write that would persist a hand edit of `medium`) is
refused with the domain named, on the CLI and on the API. The guard anchors
on where this deployment last opened the repository, which is the
connection the engine keeps in `<backup_root>/.retnd/state/<domain>.config`
and only rewrites after a successful connect. So after a restart over a
hand edit that typed the wrong bucket, putting the bucket back is accepted,
and a move anywhere else is refused naming the bucket the repository was
last opened in. When there is no such record (nothing has opened the
repository on this machine, or the engine dropped the record after a
passphrase it could not open the repository with), the refusal names what
the running configuration says and the bucket the write asks for, and says
it can't tell which of the two holds the snapshots.
Removing a medium a domain names is refused too, snapshots or not. Before
the first snapshot a domain can still move, because there is nothing to
lose track of. If a hand edit reaches the daemon anyway, the run refuses to
create a repository over a history the journal remembers, which is the rule
that was already there.

A bucket that doesn't answer, or refuses the credential, is `FAILING` with
`reachable: false`. A bucket that answers 404, because the bucket doesn't
exist or the prefix holds nothing, is `FAILING` with `reachable: true` and
"the storage answered and holds no repository": the S3 client reports a
missing bucket and a missing object with the same 404, so the adapter can't
tell the two apart. Nothing is created in either case while the journal
remembers snapshots in the domain.

**A bucket bills per request.** A full maintenance pass lists every object
under the repository's prefix, and a quick one skips that listing (ADR
0017). `retnd repository maintenance <domain>` and `GET
/repositories/{domain}/maintenance` (`bucket_requests`) say so for a
bucket-backed domain, and `repository maintenance run` prints it before the
window starts.

What is proven here is a MinIO container
(`core/tests/miniointegration:TestABucketBackedRepositoryDomain_1705`): a
first run, a second run over a tree that changed by one percent writing
roughly that one percent, a run whose network is cut mid-upload ending
`FAILED`, the next run settling it, and a restore out of the bucket byte for
byte. No real provider's bucket has been run from here.

## Verification

A snapshot is not a restore point because a run said `SUCCESS`. It is one
because something read it back. Four rungs, configured per set with
`verification_level`, and a run must prove its configured level to become
a restore point:

| Level | What it proves | What it costs |
| --- | --- | --- |
| `structural` | the manifest and the directory structure resolve; every referenced object is addressable | the repository's own metadata; effectively nothing. What a key left out of a hand-written file means |
| `content_sample` | a percentage of the snapshot's **files** is read back and hashed | `verification_sample_percent` of the content |
| `content_full` | every file in the snapshot is read back | a full read of the snapshot |
| `restore_drill` | the snapshot is actually restored and compared | a full read plus a full write |

`verification_sample_percent` is a percentage of **files**, not of bytes,
because damage arrives per file and a byte-proportional sample spends its
whole budget inside the largest one. The sample is a fixed stride, so a
stated percentage is read every time rather than on average.

Two cadences raise what a run proves without raising the level:

- `verification_full_every` — how often a full content read happens
  regardless of the level;
- `verification_restore_drill_every` — how often a real restore is
  performed and compared.

Both mean **never** when a hand-written file leaves the key out, which is the
only safe reading: nobody should acquire a nightly full read of their entire
source, or a nightly restore of it, by leaving a key out. A set the CLI, the
API or the wizard creates is different, because every create writes the
answers it used into `config.yaml` (#1702): `content_sample` at 5 percent,
a full read every 7 days and a restore drill every 30, which
`GET /backup-sets/defaults` serves and a create can override, and `0` still
means never. A cadence only ever raises what a run
proves; it cannot lower the configured level. A restore drill writes a
whole restored tree, and it writes it inside the reserved namespace, for
the reason the namespace exists.

**Asked-for and achieved are two fields, never one.**
`verification_level` is what the set asked for;
`verification_level_achieved` is what a check actually proved, and it is
absent when nothing was proven. A run that asked for a full content
verification and managed only a structural one reads as exactly that.
`verification_status` is `pending`, `passed` or `failed`, and absent when
nothing has been attempted.

`retnd snapshot verify` proves it now, at a depth you state:

```bash
retnd snapshot verify production/uploads-tree --level content_sample --sample-percent 10
```

Without `--run` it verifies the set's last known good snapshot; without
`--level` it uses the level the set is configured for; it exits non-zero
when the verification finds damage. It records nothing onto the snapshot
row — what a *run* proved is what that run proved, and an on-demand check
months later is a different claim about a different moment, reported on
the operation that performed it.

## Snapshot retention, holds and the restore point

Snapshot retention is **the same GFS chain** the deployment already uses
for artifacts, not a second implementation. The snapshot catalog is
projected onto the shape `internal/retention` already classifies, and the
existing `DecideKeep` decides. A second GFS implementation would agree
with the first on the day its test was written and then diverge on a DST
edge or a tie-break.

Three narrowings come with the projection:

- only a run at `SUCCESS` carrying a manifest, with no failed
  verification, is in scope — the snapshot equivalent of "managed,
  completed backups";
- a snapshot is bucketed by its run's own start time, and there is no
  producer-claimed timestamp to admit: this manager took the snapshot,
  off its own clock;
- a manifest id this product cannot address is a **refusal**, not an
  omission. A plan that silently fails to mention a snapshot in the
  repository is a plan whose gaps are invisible to the operator
  confirming it.

A verdict is `KEEP`, `DELETE` or `REFUSE`, and never two of them.
`REFUSE` means the snapshot was a delete candidate and something stopped
it; folding it into `KEEP` would hide the only one of the three that
needs somebody to look at it. A `KEEP` names every tier that selected it;
a `REFUSE` names what refused.

```bash
retnd snapshot retention production/uploads-tree   # a preview; it deletes nothing
```

**Applying it (#1699).** Snapshot deletes are real, and they go through the same
steps as the artifact apply. The preview issues a `plan_id` (the API's
`snapshot-retention` read carries it, with its expiry and the two revisions it was computed
against), and
`POST /backup-sets/{source}/{set}/snapshot-retention/apply` or
`retnd snapshot retention apply <source/backup-set> --acknowledge` carries out that plan and
nothing else:

- The apply decides again and compares with what was confirmed, run by run (the snapshot, its
  action and the run that took its slot). A new run, a hold, a changed selection or
  configuration, a clock that crossed into another day, or a different slot holder refuses it
  with `RETENTION_PLAN_STALE` and nothing deleted. A plan is single use, expires after ten
  minutes, and is refused while a backup cycle is running.
- Immediately before each delete it reads the run's row again, the holds again, and the run
  that took the snapshot's slot, and asks the repository whether that slot holder's manifest is
  there. A slot holder that is no longer a verified run, or not provably in the repository,
  refuses the delete: the snapshot about to go may be the fallback that is left.
- The intent is written to the journal before the repository is asked, so a crash between the two
  leaves a run the next pass either deletes (a fresh plan still names it) or withdraws the intent
  from (it is kept now). A crash after the delete and before it is recorded reads as a delete
  that completed. Neither deletes anything a new plan does not name.
- Every delete is a `DELETED` transition in the run's log with its reason, and the operation's
  result lists the runs it deleted and the ones it refused. Every apply attempt writes one
  `snapshot_retention_apply` event naming the plan, the operation and the actor, with an
  `outcome` of `applied`, `partial` or `refused` and the counts: `applied` is info, `partial` and
  `refused` are warnings, and a plan refused as stale writes one too. A catalog that stops
  answering partway through a pass holds the deletes that are left and reports what was
  deleted, as `partial`. A planned snapshot whose manifest is already missing, with no recorded
  intent to delete it, is refused as a lost snapshot for reconciliation to settle, never booked
  as a delete retention made.
- Under `selection: additional` a delete with no snapshot that took its slot, and a snapshot
  dated after the apply's clock, are refused. Bearer tokens (agents) may read the preview and are
  refused on the apply whatever their scope.

**Counting the tiers: `selection: additional`.** By default a chain is a
union of look-back windows (`selection: overlapping`, which is also what
an absent key means). Every tier keeps the newest backup of each bucket
in its window, so one recent backup can be the daily, the weekly and the
monthly at once, and a set that stops backing up loses a fallback every
day as the windows move on.

`selection: additional` makes each tier keep its own backups, so the
tiers are independent fallbacks you can still restore from when some of
the earlier backups were hacked or corrupted (#1699):

```yaml
retention:
  selection: additional
  tiers:
    - {name: daily,   granularity: day,   keep: 7}
    - {name: weekly,  granularity: week,  keep: 5}
    - {name: monthly, granularity: month, keep: 12}
```

- The tiers run fine to coarse. In each tier a bucket (a day, a week
  starting on `week_starts_on`, a calendar month, in
  `retention.timezone`) is stood for by its newest valid backup, which
  is the last day's when that one is good.
- A bucket whose newest backup a finer tier already holds, or that has no
  valid backup at all, uses no slot. So the weekly tier starts past the
  weeks the daily tier covers, and an empty week or month is skipped
  rather than counted.
- 7/5/12 therefore holds **at most 24 distinct restore points**
  (7 + 5 + 12), each kept by exactly one tier, plus the last known good
  and anything held. A history shorter than that leaves slots empty.
- **Nothing is deleted because time passed.** A backup loses its slot
  only when a newer valid backup takes it, so a set whose source stops
  (broken or compromised) keeps every slot it had.
- Only a valid backup holds a slot. For snapshots that is a run at
  `SUCCESS` whose verification passed; a run that is not verified is
  refused, never deleted, and displaces nothing. Every delete names the
  backup that took its slot, and the pass checks that backup again right
  before the delete and refuses it if that backup went bad in between.
- Under `additional` a `tiers` list is required, and the legacy
  `daily_days`/`weekly_months`/`monthly_months` spelling and
  `window_unit` are refused: `weekly_months` is a window in months, not
  a number of weekly backups.

**Existing sets are unaffected.** An absent `selection` decides exactly
as before, an omitted retention block still means 7 days, 3 months and
12 months under the overlapping union, and nothing rewrites a stored
policy. A set's own retention block does not inherit the deployment's
selection either, because its keep numbers were written against the
meaning it had. Switching is an edit, and it is not monotone (it can
release backups the old policy kept and keep ones it released), so
preview it first. For an artifact set the preview is a what-if:

```bash
retnd retention production/postgres-primary --selection additional \
  --tier daily:day:7 --tier weekly:week:5 --tier monthly:month:12   # deletes nothing
retnd settings patch --selection additional                         # keeps the chain as it is
retnd backup-set retention production/uploads-tree --policy-file policy.yaml
```

The what-if only reaches sets that inherit the deployment's policy, because
the flags stand in for the deployment's retention block. A set with its own
block is still previewed under that block, and its what-if line says the
selection stays as it is. Snapshot sets have no what-if at all:
`retnd snapshot retention` takes no `--selection`. The web UI has no control for
`selection` yet, but saving a set's retention card or the retention
settings keeps whatever the policy already says.

Under `additional`, `retnd retention`, `retnd retention apply`,
`retnd snapshot retention` and `retnd snapshot retention apply` print each tier's slots before the verdicts
(the bucket, and the backup holding it or `(empty)`), and a released
backup's line says which backup displaced it. The API carries the same as
`slots` and `displaced_by` on both previews. A config that sets
`selection` is refused by 0.8.1 and older (unknown key), so remove the key
before rolling back.

**Last known good.** Exactly one snapshot per backup set may be offered
as a restore point, and it is the one every command that takes an
optional snapshot defaults to. Retention never deletes it.

**Holds.** A hold is a durable statement that one named snapshot must not
be deleted, whoever's retention policy says otherwise, until somebody
releases it:

```bash
retnd snapshot hold production/uploads-tree --reason "incident 4412, legal hold"
retnd snapshot holds production/uploads-tree
retnd snapshot unhold production/uploads-tree hold_01J...
```

`--reason` is **required**. A hold nobody explained is one nobody except
the person who placed it dares release, and they leave — which makes it
permanent by accident. A hold records who placed it and why, and
separately who released it and when; releasing is never a delete of the
row. Several holds may sit on one snapshot, because a legal hold and an
operator's "not until the migration is signed off" are two decisions with
two owners. Releasing a hold deletes nothing: it returns the snapshot to
whatever the retention policy already said about it.

## Maintenance

Retention deletes a manifest. **Maintenance is what reclaims the
storage**, by rewriting indexes and collecting content nothing references
any more. It is a repository-domain operation, never a backup-set one.

Two properties decide how it is treated:

1. **Two processes maintaining one repository concurrently is how a
   repository loses content it still references.** So exactly one
   instance owns maintenance for a domain: an unclaimed repository is
   claimed by the first instance that maintains it, and a repository
   claimed by another instance is refused *before the repository is
   touched at all*. A screen showing a domain somebody else owns disables
   its actions with the reason stated, because "press it and find out" is
   how two instances end up compacting one store.
2. **Its safety comes from time, not from locking.** The engine's full
   safety margins — content younger than 24 hours is not collected, two
   garbage collections four hours apart must agree before deleted
   contents leave the index, an unreferenced pack blob is left alone for
   a day — are what make maintenance safe beside a snapshot that is still
   being written. The engine offers a mode that removes all of them. This
   product does not use it and does not expose it.

`repository maintenance` reports who owns it, when quick and full last
ran, when the next run is eligible, and whether it is overdue. It opens
nothing, so it answers while the repository itself is unreachable:

```text
$ retnd repository maintenance production
production
  owner:         nobody has claimed maintenance for this repository
  schedule:      quick hourly and full daily, run by the daemon of the deployment that owns it
  last quick:    never
  last full:     never
  next eligible: never
  due:           yes, : no maintenance has ever been recorded for this repository
  overdue:       false
  runs:          0 (0 failed)
  reclaimed:     0 bytes
```

Quick and full are not interchangeable: **full maintenance is what
actually reclaims storage**, and a repository with recent quick runs and
no full run is growing.

The daemon runs it. Every five minutes it looks at each declared domain
this deployment owns (an unclaimed one is claimed by the first window),
and runs whatever is due: quick hourly, full daily, and 30 minutes after a
window that failed. A pass with nothing due opens no repository. A domain
another instance owns is refused before its repository is opened. Each
window writes a `repository_maintenance` event with its outcome (`ran`,
`failed` or `refused`), and for a full window the bytes it reclaimed. A
failed window raises the maintenance alert until a window succeeds.

To run one now:

```text
$ retnd repository maintenance run production --full
production: full maintenance finished in 1.4s (the engine did work: true)
  storage:       52428800 bytes before, 41943040 after, 10485760 reclaimed. ...
```

`POST /api/v1/repositories/{domain}/maintenance/run` with `{"full": true}` is
the same window. Without `--full` it's a quick one. It runs whether or not a
window is due, and it exits 1 when the window fails.

Reclaiming is slow on purpose. A snapshot that snapshot retention deleted
today frees its storage over several daily full windows (four, in the
fixture ADR 0017 measures), because that's how long the safety margins
take to agree that nothing references the content. A delete from a
retention apply and a full window on the same domain never overlap inside
one process: the apply's deletes take the shared side of the same fence
full maintenance holds exclusively.

To turn the schedule off:

```yaml
repository_maintenance:
  enabled: false        # the deployment default; absent means true

repository_domains:
  - id: offsite
    isolation: isolated
    maintenance:
      enabled: false    # one domain; this wins over the deployment's setting
```

Off means the daemon runs nothing for that domain and writes no claim. The
surfaces keep reporting due, the state reads overdue whenever a window is
due, and `repository health` says `DEGRADED` with a reason naming the
setting, because storage freed by deleted snapshots is never reclaimed. A
window run by hand still runs. `repository create --owner another-instance`
(and `maintenance_owner: another-instance` on the route) declares the domain
with its maintenance turned off, so this deployment never claims a store
somebody else looks after. On a fresh install with no config.yaml yet, the
first `backup-set create` takes the same answer as `--repository-owner
another-instance` beside the rest of the domain's declaration, which is how
a clean machine declares a repository whose record still names the machine
that died. While the record names that other instance, its
health follows the owner's progress instead, so the domain isn't overdue
unless the owner goes 14 days without a full window. There is no setting
for the cadence and none for the safety margins: an unknown key under
either block is refused when the file loads.

`repository health` is the other half, and it reports every probe
separately rather than reducing them to one boolean, because the remedies
are different: unreachable is a mount, unwritable is a permission,
invalid credentials is a passphrase, and overdue maintenance is a
schedule.

```text
$ retnd repository health
production  FAILING
  shared:          true
  reachable:       false
  readable:        false
  writable:        false
  credentials:     the declared passphrase did not open this repository
  clock:           nothing durable to compare against yet
  maintenance:     never run
  last snapshot:   none
  last verified:   none
  backup set:      production/uploads-tree
  this build cannot place this repository domain's storage, so nothing could be opened
```

`FAILING` is reserved for a repository that cannot take a backup at all —
unreachable, unreadable, unwritable, or wrong credentials. Everything
that still works and is worth attention — overdue maintenance, a drifted
clock, a verification that failed — is `DEGRADED`, the same line the
backup-set half of this model already draws. The verb exits non-zero when
any repository is `FAILING`.

`clock_skew_seconds` is **signed and nullable**, and the sign is the
message: negative means this machine is behind the newest durable
timestamp already on record, which is the direction that dates a new
snapshot before an older one and makes retention bucket them into the
wrong periods. Null means there is nothing durable to compare against
yet, which is what a brand-new deployment genuinely is.

A `reachable` and `readable` repository with `credentials_valid: false` is
the signature of a rotated or mis-referenced secret, and a `reachable`
location that is **not** readable is the shape an empty or wrong mount
presents — which is exactly the case that must never be mistaken for "no
repository yet".

## Read-only sources and the two write probes

There are two write probes in this product. They answer different
questions about different things, and confusing them sends people to the
wrong remedy.

**The source write probe (#852)** proves this deployment's own
credentials can write to the *source*. It is step seven of the connection
test: a uniquely named dotfile is created under the configured remote
path, removed, and confirmed gone. Both answers **pass** — a read-only
source is a posture, not a failure — so what the probe decides is
`writable`, not the verdict.

What that answer arms is deleting the remote original after a verified
backup. retnd may only do that when the source's own credentials can
actually write there, and until #852 the only proof was the first cycle
that tried: an account that can read every byte and unlink nothing — an
ordinary, frequently recommended posture — looked identical to one that
could do both.

- `writable: true` — *delete from source* may be enabled.
- `writable: false` — enabling it is **refused**, never coerced:
  `ErrSourceNotWritable`, HTTP **409**
  `BACKUP_SET_SOURCE_NOT_WRITABLE`. That refusal is applied from one
  place and covers create, first-run create, a connection-changing edit,
  and `backup-set read-only off`. A `200` for "back up and delete the
  originals" that quietly did not delete is the failure this exists to
  end.
- `writable` is a **required** field on the wire and never omitted:
  absent and false must not be the same thing to a client, and the
  control at the other end deletes somebody's files, so a missing answer
  is read as the refusing one.
- Nothing was proven means `false`. Nothing may enable a delete on an
  absence of evidence.

Turning read-only **on** is never gated — making a set safer does not
need the source's permission:

```bash
retnd backup-set read-only production/uploads-tree on    # never refused
retnd backup-set read-only production/uploads-tree off   # refused unless the probe proved writable
```

The probe's errors are classified and then **dropped for their own
text**, so no remote path, chroot home or probe filename can reach a log,
a feed or an API response. The one outcome that leaves litter — written
but not removed — is its own sentinel with its own sentence, naming the
prefix to look for.

This probe is **not** behind the incremental-engine gate. It runs on both
engines, because an artifact set's connection test has to prove
writability whether or not the incremental engine is enabled anywhere,
and a `kopia` set's connection test also still runs: it reads the source
and opens no repository.

**The repository write probe** is the `writable` field on repository
health. It proves this deployment can write to the *repository*, by
writing something in the reserved namespace and removing it again, never
by inferring writability from a successful read. It lives inside the
repository open/health path, so it only happens once the gate is open —
with the gate off nothing opens a repository, no repository probe runs,
and no probe-derived repository state is written.

An incremental set is never the mechanism that deletes a remote original
anyway: the incremental engine does not delete from the source at all.
The probe still runs for a `kopia` set, because the answer is a fact
about the source's credentials that belongs in the connection report.

## Configuration reference

Deployment level:

```yaml
incremental_engine:
  enabled: false                   # absent means true. RETND_INCREMENTAL_ENGINE overrides, both ways

repository_maintenance:
  enabled: false                   # absent means true: the daemon maintains the domains it owns

repository_domains:
  - id: production
    description: Snapshots of the production tree
    isolation: shared              # shared | isolated, required, no default
    passphrase:
      file: /etc/retnd/secrets/production.passphrase
    medium: offsite_s3             # optional: an s3 storage medium, fixed once a snapshot exists
    maintenance:
      enabled: false               # optional: this domain only, wins over the deployment's
```

Backup-set level:

| Key | CLI flag | Default | Read by |
| --- | --- | --- | --- |
| `engine` | `--engine` (create only) | an absent key means `artifact`; a create that names none gets the source's engine (`kopia` for a local directory, `artifact` for sftp) and writes it | both |
| `uuid` | — (minted on create) | minted | `kopia` only; refused for `artifact` |
| `repository_domain` | `--repository-domain` (create only) | **none; required** | `kopia` only; refused for `artifact` |
| `source_consistency` | `--source-consistency` | `live_best_effort` | `kopia` |
| `verification_level` | `--verification-level` | `structural` for a key left out of a file; a create writes `content_sample` | `kopia` |
| `max_entries` | `--max-entries` | no ceiling | `kopia` only; refused for `artifact` |
| `verification_sample_percent` | `--verification-sample-percent` | the engine's own default; a create writes 5 | `kopia` |
| `verification_full_every` | `--verification-full-every` | never for a key left out; a create writes 7 days | `kopia` |
| `verification_restore_drill_every` | `--verification-restore-drill-every` | never for a key left out; a create writes 30 days | `kopia` |
| `source_mount_prefix` | — | none | `kopia` |
| `local_path`, `include`, `completion`, `validation`, `revalidation` | the artifact flags | — | `artifact` only; **refused** for `kopia` |

`uuid` is the set's snapshot **lineage** key, and it is why a set can be
renamed. Names are editable; if the lineage hung off the name, renaming a
set would orphan every snapshot it had ever taken, and the next run would
find no predecessor, re-read the whole source and store a second full
copy. It is not derived from the name either, because deriving it would be
that same bug with extra steps.

`source_mount_prefix` is the leading part of `remote_path` that describes
how *this deployment* reaches the source — a container bind mount, an
install prefix, the temporary directory an external snapshot is mounted
under — rather than part of the source's own identity. It is stripped
before the path becomes part of what the snapshot records, so moving the
mount does not re-store the tree.

A configuration write goes where every configuration write in this
product goes: written here when nothing is serving the deployment, handed
to the serving process over its API when there is a route to it, and
refused when something is serving and there is no route. See [the
reference page](https://retnd.github.io/retnd/reference.html#cli-modes).

## What this build does not do

Stated as limitations rather than left to be discovered:

- **The source of an incremental set must be a backend whose directory
  listing can be bounded, which is the engine/source split rather than a
  temporary gap.** `local_volume` and `s3` declare
  `bounded_listing: true`; **`sftp` does not**. A `kopia` set pointed at
  an SFTP source passes configuration validation and is then refused at
  run time, before any tree is walked:

  ```text
  backend: this backend cannot list a directory in bounded memory: "sftp". Back this source up from an explicit path list instead
  ```

  That refusal is the capability matrix working as designed: silence is
  never a default, and a listing this process cannot bound is one it will
  not attempt on a NAS. **Remote-pull sources, SFTP included, are the
  `artifact` engine's job** — pulling a producer's finished files off
  another machine is what that engine is for, and it is not a downgrade
  to use it. The incremental engine is for a tree this deployment can
  walk: a local volume, a mounted export, an object-store prefix.
- **A repository lives in one place.** Under the backup root, or in one s3
  medium's bucket. There is no second copy, no tier ladder and no
  replication of a repository, and its location is fixed once it holds a
  snapshot.
- **A bucket-backed domain is proven against MinIO only.** No real
  provider's bucket has been run from here, so what one bills for a full
  maintenance pass, and how it behaves under a cut network, is what the
  provider documents rather than something this project has observed. The
  matrix row for it, W2.4, stays `PARTIAL` until the owner runs one.
- **No verb edits or removes a repository domain, and none moves a
  maintenance claim.** `repository create` and `POST /repositories` declare
  one, and changing or retiring it is an edit to `config.yaml`. A domain whose
  maintenance claim names a machine that is gone stays claimed by it, and
  declaring that domain on another machine needs `--owner another-instance`
  (`--repository-owner another-instance` on a first `backup-set create`)
  until a verb exists to hand the claim over.
- **The cost baseline is one run on one host.** FR-115 asks for the first run, a
  steady state run, memory, maintenance, retention apply and restore to be measured
  on a reference host and quoted where the engine is chosen. The run (#1706) was
  recorded once on MERCURY (arm64, 8 CPUs, its Docker disk on an external drive) and
  the numbers above are its medians. Beside it there are the runs inside a 2 GiB limit on the
  same host, up to three million entries, and one recorded run each of two sizes on one NAS with one array of spinning
  disks. No other NAS or array was measured, and memory past three million entries is
  extrapolated. The enumeration figures in ADR 0008 were taken on a laptop and are not a
  NAS-class answer.
- **Going back to 0.8.1 needs the journal copy.**
  0.8.1 refuses a `state.db` this build has migrated (migrations 0024 to
  0030). Every start that migrates an existing journal keeps a
  `pre-migration-<time>-schema23` copy of it beside it first, and refuses to
  migrate when it can't, so putting that copy back is the way back
  ([runbook 6](incremental-runbooks.md#runbook-6-upgrading-from-081-and-rolling-back)).
  `retnd check` leaves a journal that needs a migration alone. The copy does
  not list the snapshots taken since (0.8.1 restores them with `--snapshot
  <id>`). The proof is the EPIC W upgrade case on amd64 only, with a read-only
  artifact set, and it starts with a command and then the daemon.
- **No provider fleet.** Of the eleven apps, only the CasaOS, Portainer and
  ZimaOS stacks carry the one change EPIC W makes to the canonical deployment
  (the `RETND_INCREMENTAL_ENGINE` passthrough), Dockge and Generic Docker run
  the canonical stack itself, and on the others the `config.yaml` line is the
  switch ([`docs/deployment.md`](deployment.md)). Each acceptance procedure
  says how its app exposes a source tree to walk, but none of those procedures has been run on its platform's hardware, so
  every provider is still build-supported and uncertified for the incremental
  engine, as it is for everything else.
- **No engine change in place, and no automatic migration.** An
  `artifact` set is never converted, and a configuration write that would
  change the engine of a set that exists is refused. `retnd backup-set twin`
  plans and creates a new incremental set beside it, which is the way across.
  See [the migration
  runbook](incremental-runbooks.md#runbook-1-moving-a-source-onto-the-incremental-engine).
- **Restore is local.** `snapshot restore` writes onto a directory the
  deployment can reach. There is no direct restore back to a remote
  source, deliberately.
- **A rebuilt machine restores and backs up, but its repository isn't
  maintained until the claim moves.** Declaring the set on a clean machine,
  including the first create on one with no config.yaml yet, adopts and
  verifies the snapshots its repository holds for it, so
  `snapshot list` and `snapshot restore` work from the backup root and the
  exported passphrase alone. The maintenance claim still names the dead
  machine, and there's no verb in this release that moves it. Verification
  proves an adopted point intact, not complete, so adoption also reads the
  manifest's `retnd.source-complete` tag and only a point tagged `true`
  can become last known good. A point tagged `false`, or one written by
  0.8.1 with no tag at all, is listed and restorable with `--snapshot` but
  never picked for you. See
  [runbook 5](incremental-runbooks.md#runbook-5-a-rebuilt-machine-with-only-the-backup-root-and-the-passphrase).
- **The `retnd snapshot retention` preview opens the repository** before
  it decides anything, so against a domain whose repository has never
  been created it fails rather than reporting an empty plan. `repository
  health` names that condition precisely; use it first.

## The decisions behind all of this

| ADR | What it settles |
| --- | --- |
| [0006](adr/0006-embed-kopia-behind-backupengine-adapter.md) | embedding the engine behind an adapter rather than shelling out or forking |
| [0007](adr/0007-rclone-streaming-source-to-kopia.md) | how a source's bytes reach the engine |
| [0008](adr/0008-bounded-source-enumeration-and-capability-matrix.md) | bounded enumeration, and a capability matrix that refuses what it cannot bound |
| [0009](adr/0009-source-consistency-and-metadata-trust-model.md) | consistency modes, metadata trust, and the capture reader |
| [0010](adr/0010-backup-engine-and-repository-domain-models.md) | the engine and repository-domain domain models |
| [0011](adr/0011-kopia-repository-adapter.md) | the repository adapter |
| [0012](adr/0012-production-source-adapter.md) | the production source adapter |
| [0013](adr/0013-snapshot-lifecycle-catalog-reconciliation.md) | the snapshot lifecycle, catalog and crash reconciliation |
| [0014](adr/0014-verification-levels-and-adversarial-matrix.md) | the verification ladder |
| [0015](adr/0015-gfs-retention-holds-lkg-for-snapshots.md) | retention, holds and last-known-good for snapshots |
| [0016](adr/0016-local-snapshot-restore.md) | local snapshot restore |
| [0017](adr/0017-safe-repository-maintenance.md) | one maintenance owner per domain, and the margins left alone |
| [0018](adr/0018-shipping-the-incremental-engine-behind-a-gate.md) | shipping all of it behind a production gate |
