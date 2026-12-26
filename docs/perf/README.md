# Phase 6 performance baselines and the regression gate

EPIC B (#81) says the Phase 6 refactor is expected to be performance-neutral,
and that reproducible baselines have to be captured *before* structural
refactoring begins, because once code starts moving the pre-refactor number is
gone for good. Issue #165 owns capturing them. This is where they live, what
they mean, and exactly what a later Phase 6 change has to beat.

## The one-line answer

On host `darwin-arm64-mac17-2` under workload `phase6-baseline-v1`, a later
Phase 6 change fails the performance gate if the median of five captures shows
**`GET /api/v1/backup-sets` p95 above 0.218 ms**, or **transfer throughput below
448.1 MB/s**. Both of those are much wider than the 10% ratio they look like, and
for the same underlying reason in each case: the threshold is sized from measured
movement rather than chosen, and neither metric can resolve 10% on this host. That
p95 number carries two conditions and both have to hold, so
the 0.05 ms absolute floor is what binds rather than the 10% ratio; the section
below works the arithmetic through. Three more metrics are gated alongside them,
two are recorded but not gated, and every number below is derived from
measurement rather than chosen.

Six of the seven comparisons are manual. `--compare` is a step somebody takes
deliberately on the benchmark host, and what CI enforces for those six is that a
complete baseline exists and that the gate can still fail.

**`image_size_bytes` is the exception, and is enforced on every full local gate
run** (#635). It is not a timing measurement: two builds of one commit produce
byte-identical sizes, so nothing about a loaded machine can move it, and
`apps/generic/tests/dockercli` already builds `container/Dockerfile` for its
licence and CLI proofs. `TestTheBuiltImageIsInsideTheRecordedSizeBudget` reads
the size off that image and applies this file's own ratio to the record below,
which costs one `docker image inspect`. See "Running it" at the bottom.

## What is here

| file | what it is |
|---|---|
| `gate.json` | machine-readable: the designated host, the workload, which metrics must be recorded, and each gated metric's threshold |
| `baselines/<host-id>.json` | one captured record per benchmark host |
| `../../scripts/bdtools/perf/capture_baseline.py` | the capture driver (`python3 scripts/bdtools/perf/capture_baseline.py`) |
| `../../scripts/perf/check-baseline.sh` | the gate, in presence mode and compare mode |
| `../../scripts/perf/selftest.sh` | the gate's own positive controls |

## The benchmark host

```
host_id  darwin-arm64-mac17-2
model    Mac17,2 (Apple M5, 10 cores, 32 GB)
os       Darwin 26.6.2, arm64
```

This is the machine the work was done on, and naming it honestly matters more
than naming an aspirational one. `check-baseline.sh` refuses to compare a
capture taken anywhere else, so a run on a different machine reports "wrong
host" rather than a regression that is really a different computer. When Phase 6
gets a dedicated benchmark environment, capture a record there, add it under
`baselines/`, and point `gate.json`'s `benchmark_host_id` at it: nothing else
has to change.

## The workload

`phase6-baseline-v1`, defined by the harness constants rather than by prose, so
it cannot drift from what actually ran (see
`apps/generic/tests/perfbaseline/runtime_test.go`):

- the real `retnd-web serve` binary, built from `apps/generic` with
  `GOWORK=off`, driven over real HTTP on loopback with one keep-alive
  connection, never an in-process `httptest` handler;
- a configuration of **15 backup sets across 3 sources**, local remotes, with
  real empty directories behind each one;
- **startup to healthy** measured from `exec` to the first 2xx on
  `/health/ready`, polled every 2 ms;
- **idle RSS and idle CPU** sampled after a 20 s settle, before any API load,
  with CPU averaged over a further 30 s window;
- **`GET /api/v1/backup-sets`**: 40 discarded warmups, then 400 timed requests.
  The response is 6,318 bytes, so this is a real serialisation of all fifteen
  sets and not an empty-list round trip. Percentiles are nearest-rank, so every
  reported figure is a latency that actually happened;
- **`PATCH /api/v1/settings`**: 40 warmups, then 60 timed requests, each of
  which really rewrites the YAML config and moves the config revision;
- **transfer throughput**: a 256 MiB incompressible artifact copied five times
  through `core/internal/transport/rclone`'s `CopyToLocal`, local backend, disk
  to disk, warm page cache (see `core/tests/perfbaseline/transfer_test.go`).
  Median of the five;
- **image size**: `docker build --platform linux/arm64 -f container/Dockerfile`,
  then the image's own reported size.

Each metric's recorded value is the **median of five whole captures**, and the
observed spread is recorded next to it. One capture is not separable from
machine noise; see the next section for how much that matters.

## Why the recorded numbers are medians of five, and why some metrics are not gated

Two independent five-capture baselines were taken back to back on an otherwise
quiet machine, at the same commit, with no code change between them. Comparing
their medians is what the gate's tolerances are built on, because it is the
run-to-run movement of the *gated statistic* that a threshold has to clear, not
the spread of individual samples:

| metric | baseline A | baseline B | movement |
|---|---|---|---|
| `api_read_p95_ms` | 0.130 | 0.149 | **+14.6%** |
| `api_read_p50_ms` | 0.085 | 0.097 | +14.1% |
| `startup_to_healthy_ms` | 19.652 | 22.012 | **+12.0%** |
| `idle_cpu_seconds_total` | 0.12 | 0.14 | +16.7% |
| `config_write_p95_ms` | 11.357 | 11.901 | +4.8% |
| `config_write_p50_ms` | 9.754 | 10.433 | +7.0% |
| `transfer_mb_per_second` | 537.702 | 542.702 | **+0.93%** |
| `idle_rss_bytes` | 98,861,056 | 99,074,048 | **+0.22%** |
| `image_size_bytes` | 43,008,762 | 43,008,762 | **0%** |

That table is the whole argument. A naive "within 10% of the recorded number"
rule applied to `api_read_p95_ms` would have failed against an unchanged tree,
and a gate that goes red on an unchanged tree teaches everyone to ignore it.
So:

- **`idle_rss_bytes` and `image_size_bytes`** are gated on a ratio alone. Their
  noise is 45x and infinitely below the budget respectively, so the ratio is a
  real gate. Nothing #635 measured touches either: idle RSS is a process property
  and an image size is a function of the tree and the target architecture.
- **`transfer_mb_per_second`** was in that list on the strength of the 0.93%
  above, and #635 established that the 0.93% measures the wrong quantity. Both of
  those baselines were taken back to back on a quiet machine, so what they
  measured is repeatability under ONE condition, not sensitivity to condition,
  and a 256 MiB disk-to-disk copy is the metric here most exposed to the
  difference. Six runs of an unchanged tree on a loaded machine span **1.398x**,
  which is fourteen times a 10% budget rather than a ninth of it.

  So its ratio is now **0.60**, sized from those six runs, and what that really
  says is that this metric can only carry a gate against large regressions. See
  "What moved" below for the measurements, the arithmetic and what to do when it
  fails.
- **`api_read_p95_ms`** is gated on a ratio **and** a measured absolute floor
  of 0.05 ms, and **both** must be exceeded before it fails. Two conditions that
  must both hold means the wider one is what is enforced: against the 0.168 ms
  baseline the ratio allows 0.185 ms and the floor allows 0.218 ms, so the floor
  always binds and the budget this metric really carries is **+29.8%**, not
  +10%. (Those two numbers were 0.143 ms and 0.180 ms, for +38.5%, against the
  0.130 ms baseline this record replaced in #635. The floor is absolute, so a
  larger baseline narrows the effective budget rather than widening it, and
  `scripts/perf/selftest.sh` refuses the whole run if the floor ever stops
  binding first.) The floor is there because 0.05 ms is 2.6x the observed 0.019 ms
  movement, and sub-millisecond latencies do not support a percentage-only gate;
  a gate that goes red on an unchanged tree teaches everyone to ignore it.

  The thing that floor was sized against was the cheapest structural regression
  this gate exists to catch, an added loopback hop in the data path. That hop
  was **later measured at 0.047 ms** at p95 on this same host, which is just
  under the floor. So the honest statement is that **this gate would not catch
  that hop**, and the earlier claim that the floor sat below its cost is wrong.
  Closing the gap means lowering the floor, which means reducing measurement
  noise first (more timed samples per capture, or more captures per baseline)
  until the median's own movement is below the new floor. Writing a smaller
  number over the same noise would only produce a gate that fails against an
  unchanged tree. `scripts/perf/selftest.sh` pins which condition binds, with
  one control just under the floor that must pass and one just over it that
  must fail, so the band between 0.185 ms and 0.218 ms is exercised rather than
  assumed. Those two controls are derived from the record rather than written
  down, so they follow a re-capture on their own.
- **`config_write_p95_ms`** is gated on a ratio, with about two times headroom
  over its noise. It is the tightest of the gated metrics and the one most
  likely to need re-measurement rather than a fix if it trips.
- **`startup_to_healthy_ms`, `idle_cpu_percent`, `idle_cpu_seconds_total`** and
  the two p50s are **recorded but not gated**. Startup moves 12% on its own,
  and the process consumes less CPU at idle than `ps` can resolve
  (`idle_cpu_floor_percent` in the record says what the floor is). They are
  review signals: a Phase 6 issue that moves one of them materially has to say
  so and explain it, which is what #81 asks for on idle memory too.

All seven metrics EPIC B #81's contract names are still **required to be
present**. `check-baseline.sh` refuses a record that is missing any of them, so
a `--skip-image` capture can never be mistaken for a real baseline.

## The gate, concretely

Derived from `gate.json` and `baselines/darwin-arm64-mac17-2.json`:

| metric | baseline | fails when | effective threshold |
|---|---|---|---|
| `api_read_p95_ms` | 0.168 ms | above 0.185 ms **and** more than 0.05 ms above baseline | **0.218 ms (+29.8%)** |
| `transfer_mb_per_second` | 746.867 MB/s | below 448.120 MB/s | **448.120 MB/s (-40%)** |
| `idle_rss_bytes` | 106,725,376 | above 117,397,913.6 | 117,397,913.6 (+10%) |
| `config_write_p95_ms` | 11.586 ms | above 12.745 ms | 12.745 ms (+10%) |
| `image_size_bytes` | 114,150,977 | above 119,858,525.85 | 119,858,525.85 (+5%) |

`api_read_p95_ms` is the only row with two conditions, and because both have to
hold, the wider of the two is what is enforced. Here that is the floor, so read
the last column rather than the ratio: 0.218 ms, not 0.185 ms. Every other row
has a single condition and the two columns agree.

## What moved between `57107cd8` and `0e2a1374`: the image only

`TestTheBuiltImageIsInsideTheRecordedSizeBudget` went red on main `0e2a1374` at
114,150,977 bytes, 1.0610x the 107,583,421 record, against a ceiling of 1.05x
(#1707). It showed up while I was getting the dockercli package through the
commit hook on this Mac, which had been red on it for a while without a commit
to the package to say so. Same routine as the last two times: account first,
re-cut second, image only.

The control first. I built `git archive` of three commits with
`docker build --platform linux/arm64 -f container/Dockerfile` on this Mac
(`Mac17,2`, the designated host, Docker Desktop on overlay2, so `.Size` is the
uncompressed figure the record uses), then copied the components out with
`docker create` plus `docker cp` and sized them with `stat`. `57107cd8` comes
back at 107,583,421, the record to the byte, and its components match the table
in the section below. The `.Size` is deterministic: the three builds were made
while the machine's load was anywhere between 5 and 26, which cannot move it.

| component | `57107cd8` | `v0.8.1` | `0e2a1374` | delta |
|---|---|---|---|---|
| `retnd` | 48,169,120 | 49,217,696 | 50,790,560 | +2,621,440 |
| `retnd-web` | 49,610,912 | 50,790,560 | 52,428,960 | +2,818,048 |
| `/ui/bundles`, five adapter bundles | 7,627,576 | 7,930,326 | 8,755,536 | +1,127,960 |
| `/licenses` | 61,835 | 61,570 | 61,943 | +108 |
| distroless base layers | 2,113,978 | 2,113,978 | 2,113,978 | 0 |
| **image** | **107,583,421** | **110,114,130** | **114,150,977** | **+6,567,556** |

All three columns sum to their image exactly. 2,530,709 of the move had already
happened by v0.8.1 (1.0235x, inside the budget), and 4,036,847 landed after it.

**Nothing in it is dead weight.** I looked for what has no business in the
image and found none. Both binaries are still `-s -w -trimpath`, so there is no
symbol table, DWARF or build path in them. The runtime layers are the two
binaries, the bundles, the licences and the distroless base, the same set as
before. The 85 bundle files are the same 85 files at both ends: no source maps,
no test data, no second copy of a binary. The five bundles carry five
near-identical 1.5 MB main chunks, but that is the adapter design and it was
already true at `57107cd8`.

**Where the bytes in each binary went**, from section sizes of the shipped
binaries and from `go tool nm -size` on an unstripped `retnd` built from the
same two trees (bss left out, because it takes no room in the file):

- `.gopclntab` grows 1,006,735 in `retnd` and 990,326 in `retnd-web`. That is the
  function and line tables, and they grow with the amount of code, so most of
  what follows shows up here again.
- `.data` grows about 452,000 in each, and 329,611 of that is two embedded
  catalogues: `core/internal/drives/ratings.json` (174,591) and
  `core/internal/storagecost/prices.json` (155,020), from the drive life and
  storage cost work. Minifying both would save about 58,000 a binary, under 2%
  of the move, so I left reviewed data files as they are.
- Product Go under `core/` is +1,117,819 of symbol bytes in `retnd`. The biggest
  movers are `core/internal/drives` (+232,535, new), `core/service` (+190,328),
  `core/internal/storagecost` (+181,684, new), `core/internal/app` (+104,400),
  `main` (+73,112), `core/internal/state` (+57,680) and
  `core/internal/snapshotretention` (+32,720).
- Dependencies are a net wash in symbols: the AWS SDK v2 bump from v1.47.4 to
  v1.51.1 is -482,769 (the s3 service package shrank by 1,077,880 while its
  generated `types` and `schemas` packages grew by about 510,000), and
  the rest (zstd, minio, rclone, msgp, `mvdan.cc/sh`, `x/text/cases`, the MCP
  SDK, sqlite) come to +215,845. The module set is the same bar three: `go-http-auth`
  is gone, `azblob`'s `storage/internal` and `otel/log` are new.
- `go-runewidth` went from v0.0.24 to v0.0.31 and now carries a 2.2 MB
  `strictWidthLUT`. It is bss, so it costs no image bytes, but it is worth a
  look when someone next reads idle RSS.
- `retnd-web` also grows 403,584 in `.rodata` against 210,208 in `retnd`: the
  embedded UI is bigger by the same screens the bundles are.

**The bundles grew 1,127,960 because the UI did.** Each main JS chunk went from
about 1,310,000 bytes at `57107cd8` to about 1,526,400, and the CSS from 41,837 to
51,062, which is the UI that landed in those 1,700 commits.

**amd64.** The size test skips on any amd64 daemon, because the record is
arm64, so nobody had looked at that number. I built `0e2a1374` for
`linux/amd64` on MARS inside a throw-away `docker:29.10.1-dind` with the
containerd snapshotter off, which gives the same uncompressed `.Size`
definition: **125,451,841 bytes**. The two binaries are about 56.5 MB and 58 MB
there, the bundles 8.76 MB. There is no amd64 record to hold that against, and
closing that needs the designated amd64 host the section below talks about, so
I only wrote the figure down. On MARS's own daemon (containerd store) `.Size` is
the compressed size and would be a different number again.

**What I re-cut.** `image_size_bytes` only, at the measured 114,150,977, with
its own `commit`, `captured_at` and `reason` in the record. The ratio stays at
1.05, so the new ceiling is 119,858,525.85. The timing medians still describe
`186ba0c7`.

## What moved between `7ea6287d` and `57107cd8`: the image only

`TestTheBuiltImageIsInsideTheRecordedSizeBudget` went red in the full gate on a
branch off main `57107cd8` at 107,583,421 bytes, 1.0807x the 99,545,943 record
(#1444). It had been over for a while without anyone seeing it, because the
full gate kept stopping at `apps/common golangci-lint` (#1442), which runs
before apps/generic. So I did the same thing as last time: account first, re-cut
second, image only.

The control first. I built a clean `git archive` of each end with
`docker build --platform linux/arm64 -f container/Dockerfile`, copied the
components out with `docker create` plus `docker cp` and sized them with `stat`.
`7ea6287d`'s components match the record's table below to the byte, and with
the unchanged base they add up to 99,545,943. `57107cd8`'s add up to
107,583,421, the figure the gate measured. The Go builder and distroless
runtime digests are the same at both ends, so none of this is toolchain drift.

| component | `7ea6287d` | `57107cd8` | delta |
|---|---|---|---|
| `retnd` | 44,695,712 | 48,169,120 | +3,473,408 |
| `retnd-web` | 46,006,432 | 49,610,912 | +3,604,480 |
| `/ui/bundles`, five adapter bundles | 6,671,311 | 7,627,576 | +956,265 |
| `/licenses` | 58,510 | 61,835 | +3,325 |
| distroless base layers | 2,113,978 | 2,113,978 | 0 |
| **image** | **99,545,943** | **107,583,421** | **+8,037,478** |

One trap for whoever does this next... I built these on a Docker that uses the
containerd image store (colima), and there `docker image inspect`'s `.Size` is
the *compressed* size: 36,449,123 and 39,146,245 for the same two images. The
record is the uncompressed `overlay2` figure that Docker Desktop on this host
reports, so I compared components, not `.Size`, across the two daemons.

**3,276,800 bytes, 40.8% of the move, is the MCP agent server** (EPIC #1352: the
`/api/v1/agent/mcp` endpoint and `retnd agent serve`). I measured it by building
both commands at `57107cd8` with those two entry points
(`core/cmd/retnd/agentserve.go`, `apps/common/webhost/agentmcp.go`) swapped for
stubs, so nothing reachable imports `core/agentmcp` any more. `go version -m`
then lists none of `modelcontextprotocol/go-sdk`, `google/jsonschema-go` or
`segmentio/*`. `retnd` goes 48,169,120 -> 46,596,256 (1,572,864) and `retnd-web`
goes 49,610,912 -> 47,906,976 (1,703,936). The SDK, its JSON schema and
encoding dependencies, `core/agentmcp` and the tool table are all of it.

**393,216 bytes is dependency bumps**, 196,608 per binary: `7ea6287d`'s own code
built against `57107cd8`'s three `go.mod` files comes back at 44,892,320 and
46,203,040. That's the AWS SDK v2 and smithy, gRPC, x/net, x/crypto,
klauspost/compress, modernc's libc and sqlite, and rclone 1.75.1 -> 1.75.2,
none of them new modules.

**`/licenses` grew 3,325** because NOTICE and `third-party-licenses.json` gained
entries for the modules that arrived: `filippo.io/age`, the MCP SDK,
`jsonschema-go`, `segmentio`, `uritemplate` and `x/oauth2`.

**The bundles grew 956,265 because the UI did.** Each bundle went from about
1,334,213 to 1,525,466 bytes, and nearly all of it is the main JS chunk
(1,147,732 -> 1,323,582): the agents card (#1351), the encryption and key
custody screens (#1282 onwards), and the progress stages (#1298). The woff2
duplication recorded below is unchanged.

That leaves 1,703,936 in each binary as product Go code, and `retnd-web`'s share
includes its embedded copy of the UI growing. The two leftovers match because
both binaries are padded to 64 KiB on linux/arm64 and link the same core
packages, so their growth rounds to the same 26 pages. 35,094 lines of non-test Go landed
under `core/`, `apps/common/` and `apps/generic/` (1,743 deleted) over 106
first-parent commits. By symbol size from unstripped builds of both ends, the
largest movers are `core/service`, `core/internal/state`, `core/internal/placement`
and `core/cliecho`. Copy encryption is the one new module family in there:
`filippo.io/age` and `filippo.io/hpke` behind `core/internal/copycrypt` and
`core/internal/keycustody` (#1279, #1293, #1302, #1323, #1326). Those come to
about 6.5% of the symbol growth, so roughly 0.2 MB a binary. The agent tokens,
access, audit and confirmation routes are product code in this bucket too, and
the MCP stub left them in place.

Nothing here looks like dead weight. The new modules are all reachable from a
shipped 0.8.0 feature, and the bumps are routine ones.

**What I re-cut.** `image_size_bytes` only, with its own `commit`, `captured_at`
and `reason` in the record. The ratio stays at 1.05, so the new ceiling is
112,962,592.05. The timing medians still describe `186ba0c7`, for the same
reason the section below gives.

## What moved between `186ba0c7` and `7ea6287d`: the image only

`TestTheBuiltImageIsInsideTheRecordedSizeBudget` went red on main at 99.2 MB
against the 69,704,266 record, and nothing else in the gate said so. I accounted
for the move before touching the record, the same way #635 did, and this is that
account. Every figure here comes from this host (`darwin-arm64-mac17-2`) on
2026-10-15, with the same Go builder and distroless runtime digests at both ends,
so none of it is toolchain drift.

First the control. I built `186ba0c7` again from a clean `git archive` and it came
back at **69,704,266**, to the byte. So the old record still describes its tree,
and the measurement itself has not changed under it (same `overlay2` storage, same
`docker image inspect` size). `7ea6287d`, the main this was found on, came back at
**99,545,943** (1.428x). The components, copied out with `docker create` plus
`docker cp` and sized with `stat`:

| component | `186ba0c7` | `7ea6287d` | delta |
|---|---|---|---|
| `retnd` | 31,391,904 | 44,695,712 | +13,303,808 |
| `retnd-web` | 32,637,088 | 46,006,432 | +13,369,344 |
| `/ui/bundles`, five adapter bundles | 3,503,996 | 6,671,311 | +3,167,315 |
| `/licenses` | 57,300 | 58,510 | +1,210 |
| distroless base layers | 2,113,978 | 2,113,978 | 0 |
| **image** | **69,704,266** | **99,545,943** | **+29,841,677** |

Both columns sum to their image exactly.

**17,301,504 bytes, 58.0% of the move, is the embedded Kopia engine** (EPIC K's
incremental engine). I found where by building the CLI with the Dockerfile's own
flags at first-parent commits along main: it sat at 31,654,048 right up to K3,
then jumped to 40,960,160 across the one merge of K4 (#783, #831), which is where
`core/internal/app` started calling `kopia.New()`. Kopia itself was already in
`core/go.mod` from #823, but nothing reachable from a binary imported it until
then. To get the figure on today's tree rather than on K4's, I built both commands
at `7ea6287d` again with that one call (and its import) taken out: `retnd` goes
44,695,712 -> 35,913,888 and `retnd-web` goes 44,630,176 -> 36,110,496 (the web
binary built against the checked-in UI placeholder, so the embedded bundle stays
out of it). That is 8,781,824 and 8,519,680. The first version of this account
gave the web binary's "before" as 44,695,712, the CLI's figure to the byte, and
a review rightly doubted two different binaries could match like that. I built
it again from a clean `git archive` of `7ea6287d` in the pinned Go builder and it
is 44,630,176, one 64 KiB page smaller: I had copied the CLI's number into the
web binary's cell. Both binaries are padded to 64 KiB on linux/arm64, which is
why a slip like that still looked plausible. The two "without Kopia" figures came
back the same as before, to the byte. The dependency tree that arrives with
`github.com/kopia/kopia/repo` is all of it: minio-go for the native S3 storage,
klauspost's compress and reedsolomon, and also gRPC and OpenTelemetry, which
come from Kopia's repository-server client rather than from anything retnd calls.
`go mod why -m google.golang.org/grpc` says exactly that: `core/internal/backupengine/kopia`
-> `github.com/kopia/kopia/repo` -> `google.golang.org/grpc`, and nothing else.
Kopia's own module pulled it in at the untagged pseudo-version
`v1.84.0-dev.0.20260723093437-b6eac429d7b6`, so a build depended on a commit on
gRPC's development branch rather than a release. `v1.84.0` has since been tagged,
and #1193 pins it in `core`, `apps/common` and `apps/generic`; `go mod why`
gives the same chain afterwards, and the image-size check passes with it.
I'm recording those last two as the one part of this that looks like weight
nobody uses, rather than blessing it... trimming it means a Kopia build tag or a
fork, which is a design question for EPIC K and not something to slip in here.

**327,680 bytes of `retnd` is the shell parser** (`mvdan.cc/sh/v3`) that L7.5
(#906, #910) added to verify hook scripts before a workflow is saved, measured
across that one merge.

**655,360 bytes of `retnd-web` is the embedded UI growing.** The web binary
built against the placeholder `dist/` versus the same binary in the image was
720,896 apart at `186ba0c7` (31,916,192 against 32,637,088) and 1,376,256 apart
at `7ea6287d` (44,630,176 against 46,006,432), both re-measured for #1193 after
the copy slip above; each gap had been given one 64 KiB page short, so the
difference between them, the growth, did not change.

**The bundles grew 3,167,315 because the UI did.** Each bundle's main JS chunk
went from 526,005 to 1,134,195 bytes. I checked it is still minified, that
`ui/shared/package.json` gained no runtime dependency over the range, and that no
test or mock code (the `SCENARIOS` table, the recorded feeds, vitest) reached the
production chunk. It is EPIC K, L and the assurance and recovery screens. The
woff2 duplication the section below records is unchanged at 139,744 bytes a copy.

That leaves 4,194,304 of `retnd` and the rest of `retnd-web` as product Go code:
the workflow runner (EPIC L), the assurance and recovery work, and the API and CLI
surfaces around them, landed over 244 first-parent commits.

**When it went over.** The 5% ceiling of the old record is 73,189,479.3, and K4
alone put each binary 9.3 MB past its old size, so the image has been over budget
since 2026-09-12. Nothing caught it for a month because the only place this test
fires is a full local gate on this host.

**What I re-cut and what I left alone.** I changed `image_size_bytes` and nothing
else, and the record says so: that metric carries its own `commit`, `captured_at`
and `reason`, measured from a clean `git archive` of `7ea6287d` with the same
`docker build --platform linux/arm64` the capture driver runs. The six timing
medians still describe `186ba0c7`. Kopia and the workflow runner will have moved
`idle_rss_bytes` and startup too, and I haven't measured those, so re-capturing
them alongside would have been exactly the unaccounted re-cut the section below
warns about. They want their own account, on a quiet machine, before anybody
replaces them.

## What moved between `8ad3100` and `186ba0c7`, and why each of it moved

The record here was captured at `8ad3100` on 2026-08-31 and replaced at
`186ba0c7` on 2026-09-08, 834 commits later. Three of the seven metrics moved
enough to need an account, and `image_size_bytes` moved to 1.62x of a metric
gated at 1.05x. A baseline is not allowed to absorb a number like that on the
grounds that it is the current number, so this is the accounting that was done
before it was re-captured (#635). Every figure below was produced on this host
on 2026-09-08.

### `image_size_bytes`, 43,008,762 -> 69,704,266 (1.621x)

Two builds, one at each commit, with the flags the capture driver uses:

```sh
docker build --platform linux/arm64 -f container/Dockerfile -t <tag> .
docker image inspect <tag> --format '{{.Size}}'
```

`8ad3100` came back at **43,008,762**: the recorded value, to the byte, eight
days and 834 commits later, on a host under a load average of 4.76. That is
worth stating on its own, because it is the premise of everything else here.
`gate.json` says this metric has no noise to allow for, and this is what that
claim looks like when it is re-tested rather than quoted.

The components, copied back out of both images with `docker create` plus
`docker cp` and sized with `stat`:

| component | `8ad3100` | `186ba0c7` | delta |
|---|---|---|---|
| `retnd` | 19,792,032 | 31,391,904 | +11,599,872 |
| `retnd-web` | 21,102,752 | 32,637,088 | +11,534,336 |
| `/ui/bundles`, five adapter bundles | not carried | 3,503,996 | +3,503,996 |
| `/licenses` | not carried | 57,300 | +57,300 |
| distroless base layers | 2,113,978 | 2,113,978 | 0 |
| **image** | **43,008,762** | **69,704,266** | **+26,695,504** |

Both columns sum to their image exactly, so nothing is unattributed. Both
commits predate every rename this project has had, so the rows above are
labelled with the two binaries' current names, `retnd` and `retnd-web`, rather
than with the names the measured images actually carried.

**9,502,720 bytes of each binary is rclone's S3 backend**, which #369 imported
for EPIC E's MediumStore. Measured by building each command for `linux/arm64`
with the Dockerfile's own flags and then again with that one blank import
commented out: `retnd` goes 31,391,904 -> 21,889,184 and
`retnd-web` goes 31,981,728 -> 22,479,008. Identical deltas, because it
is the same dependency tree in both: the AWS SDK v2, the IBM COS SDK, Swift,
go-openapi and the rest of what arrived in `core/go.mod` alongside it. So
19,005,440 bytes, **71.2% of the whole move, is one shipped feature**.

The remaining 4,128,768 across the two binaries is product code. 77,422 net
lines of non-test Go landed under `core/`, `apps/common/` and `apps/generic/`
between the two commits, which is about 56 bytes of image per line: an
unremarkable ratio, and the same order in both binaries.

`/ui/bundles` is #180's five adapter bundles and `/licenses` is #407's licence
material. Neither existed to be measured when the old record was taken.

Ruled out, so that "expected" means something: the Go builder and the distroless
runtime are pinned by **identical digest** at both commits, so no part of this is
toolchain drift. Both build stages carry `-ldflags "-s -w"`, so there are no
debug symbols in either binary. There is no vendor tree. `rclone` stayed at
v1.75.0. Each bundle's JS chunk is distinct (its own provider bridge), so there
is no duplicate to remove there.

One real duplication, recorded rather than blessed: the seven IBM Plex woff2
faces #632 added are byte-identical in all five bundles and embedded a sixth
time in `retnd-web`. That is 139,744 bytes per copy and **558,976 bytes
of pure redundancy** in `/ui/bundles`. It follows from a bundle being a
self-contained document root, which is what `serve-ui --ui-root <root>/<profile>`
resolves, so removing it needs a shared asset route and a change to every
bundle's CSS. That is a design change, not a fix, and it is on #635 rather than
quietly absorbed here.

### `idle_rss_bytes`, 98,861,056 -> 106,725,376 (1.08x, inside its 1.10 gate)

**6,144,000 of the 7,864,320 is the same S3 backend.** Three runtime captures
with the blank import and three without, everything else identical: the median
idle RSS is 106,774,528 with it and 100,630,528 without. That is 78% of the
growth, and it is the cost of a backend registering itself and its dependency
tree at init.

### `startup_to_healthy_ms`, 19.652 -> 41.061 (2.09x, not gated)

This one is not what it looks like, and the workload definition is why.

The harness gives every capture a fresh temporary directory, so **every capture
measures a first boot**: `state.db` is created and every migration is applied
inside the window being timed. Four consecutive starts of each engine against
one state directory, so run 1 pays for the migrations and runs 2 to 4 do not:

| | `8ad3100` (3 migrations) | `186ba0c7` (8 migrations) |
|---|---|---|
| run 1, cold | 22.421 ms | 45.817 ms |
| runs 2-4, warm | 14.631 / 14.447 / 14.402 ms | 19.533 / 17.126 / 17.059 ms |
| first-boot migration cost | 7.974 ms | 28.691 ms |

So of the 21.4 ms the recorded metric moved, about **20.7 ms is first-boot
schema migration** (`core/migrations/` went from three files to eight over this
range, at roughly 3 ms each) and about 2.7 ms is the engine itself starting
slower. It is not the S3 backend: the differential above puts that at 0.3 ms of
startup, which is inside this metric's own run-to-run movement.

That is worth reading twice, because it says something about the metric rather
than about the tree. As defined by this workload, `startup_to_healthy_ms` is a
**first-boot** number, and it will keep climbing every time a migration is added,
for as long as the workload gives each capture an empty database. An operator
restarting a container that already has its schema pays the warm number, which
moved 14.4 ms -> 17.1 ms. Anyone reading this metric as "how long the engine
takes to come up" is reading the wrong thing, and #635 carries the note.

### `transfer_mb_per_second`, 537.702 -> 746.867 (1.39x), and its ratio 0.90 -> 0.60

Two things happened here. The recorded value moved and could not be attributed,
and measuring why turned up something worse: at the ratio it had, this metric
failed on a tree where nothing changed.

**The value is recorded without an attribution, and that is a statement about the
metric.** Read it as "what a quiet machine produced on 2026-09-08", not as "what
this tree does". The account that was available for the image is not available
here: the transfer harness did not exist at `8ad3100` (`core/tests/perfbaseline`
is one of the uncommitted files that made that record `working_tree_dirty`), so
there is no old-code side to run and no way to separate a code improvement from a
faster machine.

**What can be measured is how much of the number is the machine, and the answer
is most of it.** Six runs of the SAME unchanged tree later the same day, while a
full gate was running and the load average sat between 11.3 and 12.6:

```
479.584  492.995  619.020  624.583  651.716  670.434   MB/s
```

A **1.398x spread with nothing changed**, against a 0.90 ratio that allows 1.11x.
The recorded 746.867 was taken at 88.33% idle on a load average of 2.84, and is
1.114x the best of the six.

**So the 0.90 ratio was unpassable.** All six of those runs are below the 672.180
floor it sets. That is this directory's own failure mode pointed at the future
instead of the past: a baseline that goes red on an unchanged tree teaches
everyone to ignore it just as surely as one nobody runs, and the next person to
use `--compare` would have spent a day on a regression that was a busy afternoon.

It is not a defect of this capture, either, which is worth knowing before anyone
proposes reverting the value. **One of those six is also below the 483.932 floor
the PREVIOUS baseline set.** The old number had the same property at a lower rate
and nobody had measured it.

**The threshold is therefore sized from the measurement, which is what every
other number in `gate.json` claims to be.** 0.60 puts the floor at 448.120 MB/s,
7.0% below the worst of the six. Not 0.64, which would clear the worst observed
by 0.3%: six samples at one load level do not locate the tail, and fitting a
threshold to the worst sample in hand is the same error that produced the 0.93%
figure in the first place.

Read what that buys honestly. **It is a gate against the structural regression
class and not a marginal one.** It still refuses a halving, which is the mutation
`scripts/perf/selftest.sh` applies, so an extra copy in the data path or a lost
fast path still goes red. It will not notice a 20% loss. That is the real
capability of this metric on this host, and saying so is better than implying 10%
and enforcing something nobody has checked.

**Why this is the same rule as `image_size_bytes` and not an exception to it.**
That metric keeps a tight 1.05 precisely because it is deterministic: two builds
of one commit are byte-identical, so measurement precision is the only thing
setting its threshold, and widening it would forgive growth nobody explained.
This one is not deterministic and now has a number for how far from it: 1.398x.
One rule, applied to both, is that a threshold comes from measured movement. It
gives a tight ratio there and a wide one here because the two metrics really are
that different.

**No `noise_floor_abs`, unlike `api_read_p95_ms`.** That floor exists because a
sub-millisecond number sits near its own measurement resolution. This quantity is
large and varies multiplicatively, so a ratio is the right instrument, and the
0.60 ratio already allows a 298.7 MB/s drop; a second condition on top would only
widen a rule that is already wide, and two conditions nobody can reason about are
worse than one they can.

**Still capture this metric on a quiet machine.** The wider ratio makes a loaded
run pass rather than making the number meaningful. If it does go red and nothing
touched the transport, re-capture on a quiet host before looking for a regression.

### The other two

`config_write_p95_ms` moved 1.02x. `api_read_p95_ms` moved 1.292x in ratio terms
and passed on its absolute floor, delta 0.038 ms against a floor of 0.05 ms,
which is the gate working the way the section above describes rather than being
lenient: that metric's own spread within this capture was 64% of its median.

## About `working_tree_dirty: true` in the checked-in record

The record names commit `186ba0c7` with `working_tree_dirty: true`, and that is
accurate rather than sloppy. What was uncommitted at capture time is #635's own
change: two `_test.go` files in `apps/generic/tests/dockercli`, and comment-only
edits to `container/Dockerfile`, `ui/shared/scripts/build-bundles.mjs`,
`distribution/packaging` and two documents. None of it is compiled into the
engine binary the runtime harness measures, and none of it changes a byte of the
image.

That last part is measured rather than argued. `186ba0c7` was built clean, before
any of those edits existed, and came to 69,704,266 bytes; the dirty tree's build
during the capture came to 69,704,266 bytes. So the artifact measured is
byte-for-byte what `186ba0c7` produces.

The record this replaced named `8ad3100`, also dirty, for the same reason one
step earlier: the capture harness itself was the only uncommitted thing in that
tree, and there was no earlier commit that already contained it to capture from.

## Running it

```sh
# Capture (about six minutes; needs Docker for the image metric)
python3 scripts/bdtools/perf/capture_baseline.py --repeat 5

# Presence: is there a complete, checked-in baseline for the designated host?
scripts/perf/check-baseline.sh

# Regression: does a fresh capture beat the checked-in one?
python3 scripts/bdtools/perf/capture_baseline.py --repeat 5 --out /tmp/candidate.json
scripts/perf/check-baseline.sh --compare /tmp/candidate.json

# Positive controls for the gate itself
scripts/perf/selftest.sh
```

Presence mode and the self-test take no measurements and run in seconds, so
they are safe in ordinary CI. Compare mode is not wired into ordinary CI on
purpose: #81 allows the measurements to run on a dedicated stable benchmark
environment rather than blocking ordinary CI on noisy numbers, and a shared
runner is not that environment.

Plainly, so nobody reads "gated" as "enforced on every change": **no gate
anywhere runs `--compare`,** and for six of the seven metrics that is still the
whole story. `scripts/ci-local.sh` (the only gate since #1260) wires presence
mode and the mutation self-test. Every timing number in a Phase 6 pull request
is therefore an author self-report taken by hand on the host named above, and a
reviewer who wants to reproduce one has to capture on that host.

**`image_size_bytes` is the exception** (#635). It is not a timing measurement,
so none of the reasoning above applies to it: two builds of one commit produce
byte-identical sizes, load cannot move it, and nothing about a shared runner
makes it noisy. What made it awkward to gate was cost, not noise, and that turned
out to be a false constraint: `apps/generic/tests/dockercli` already builds
`container/Dockerfile` once per test process for the licence and CLI proofs, so
`TestTheBuiltImageIsInsideTheRecordedSizeBudget` reads the size off an image that
exists and applies this file's ratio to the record. One `docker image inspect`,
no second build, and it runs on every full `scripts/ci-local.sh`.

It compares only when the built image's architecture matches the one the record
names, and skips with that reason otherwise, because an image size is a property
of the tree AND the target architecture.

That one condition is the whole limit on this arm, and it is worth stating
precisely rather than as "it only runs locally". GitHub CI **does** run this
package: `scripts/ci-local.sh`'s `apps/generic go build, vet, test -race` step runs
`go test -race ./...` in `apps/generic` on `ubuntu-latest`, `tests/dockercli` is
in that package list, there are no build tags or env guards on it, and Docker is
present on the runner. So CI builds the image and then takes the skip, because
`runtime.GOARCH` there is amd64 and the only checked-in record is arm64. CI pays
for the container build and asserts nothing about its size.

Closing that means an amd64 record, which means a designated amd64 benchmark
host, because `benchmark_host_id` pins one machine and therefore one
architecture. Until there is one, every automated statement about this metric
comes from a run on `darwin-arm64-mac17-2`, and what CI enforces is presence plus
the self-test.

The reason it exists at all is that this metric drifted to 1.62x with nothing
going red for eight days and 834 commits, which is what a gate nobody runs looks
like from the inside.

## Nothing here writes a credential to disk

The engine prints a single-use enrollment bootstrap token on its own stdout.
The harness reads it from a pipe and keeps it in memory, and the password it
enrolls with is generated per run and never leaves memory either. No harness
output carries anything but measurements, which is why the records are safe to
commit.

Enrollment needs a working mail path since #830 — the engine sends a confirmation
message to the account's recovery address before it writes the record, and refuses
the enrollment if that send fails — so the harness starts an in-process SMTP sink
(`apps/common/email/emailtest`) on `127.0.0.1`, enrolls with a recovery address at
that sink, and lets it capture the message. It is a listener in the test process,
not a service and not a container: nothing is installed, no port is published, no
mail leaves the machine, and a run needs no credential of any kind for it. That
matters here for the same reason the rest of this section does, and for one more:
a benchmark that depended on a mail service would be measuring that service's
latency inside its own numbers.

## If a number moves

Moving files should not move any of these numbers. If one does, that is a
finding to explain, not a baseline to re-cut. Re-capturing the baseline to make
a red gate green is how the contract stops meaning anything; the record carries
`commit`, `captured_at` and `working_tree_dirty` so a re-cut is visible in
review.

Shipping features does move them, and the record has been re-cut three times: in
full at `186ba0c7` (#635), and for the image alone at `7ea6287d` (#1193) and at
`57107cd8` (#1444). The order that made that legitimate is the part to copy:
**account for it first, capture second.** "What moved between `8ad3100` and
`186ba0c7`" above is what a re-cut has to look like. Every component of the
26,695,504-byte image move is attributed to a named change by a measurement
somebody can repeat, the parts that are NOT explained by the obvious candidate
are called out as such, and the one piece of real waste it turned up is written
down rather than folded into the new number. A re-capture with none of that
behind it records a regression as the new normal, which is the one use this
directory must never be put to.

There is a second way to put it to that use, and #635 nearly did. A threshold
that a normal run cannot meet fails on trees nobody regressed, and a gate that
always fails gets ignored exactly as fast as a gate nobody runs: the same ending
by a different road. So the rule has a second half. **A threshold is sized from
that metric's own measured movement, and a re-cut that leaves one unpassable is
not finished.** `transfer_mb_per_second` above is the worked example, and the
check is cheap: run the capture twice under conditions that differ, and see
whether an unchanged tree clears its own floor both times.
