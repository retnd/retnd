<p align="center">
  <img src="docs/site/assets/logo.svg" alt="retnd mark: a broken ring standing for a transfer cycle in progress, next to the retnd wordmark" width="175">
</p>

<p align="center">
  <a href="https://github.com/retnd/retnd/actions/workflows/release.yml"><img src="https://github.com/retnd/retnd/actions/workflows/release.yml/badge.svg" alt="Release workflow status"></a>
  <a href="https://github.com/retnd/retnd/actions/workflows/nightly-e2e.yml"><img src="https://github.com/retnd/retnd/actions/workflows/nightly-e2e.yml/badge.svg" alt="Nightly end-to-end status"></a>
  <a href="https://github.com/retnd/retnd-org/actions/workflows/site.yml"><img src="https://github.com/retnd/retnd-org/actions/workflows/site.yml/badge.svg" alt="Site deployment status"></a>
  <a href="https://github.com/retnd/retnd/blob/main/LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT license"></a>
  <a href="https://github.com/retnd/retnd/releases/latest"><img src="https://img.shields.io/github/v/release/retnd/retnd?display_name=tag" alt="Latest GitHub release"></a>
  <a href="https://go.dev/"><img src="https://img.shields.io/github/go-mod/go-version/retnd/retnd?filename=core/go.mod" alt="Go version"></a>
</p>

<p align="center">
  <img src="docs/assets/readme-tour.gif" alt="A 30 second tour of the retnd web UI: the dashboard with its docked terminal, backup sets, one set's detail, retained backups and a single backup's lifecycle, the activity timeline, quarantine, catalog recovery and settings, then the dashboard and a set again in the dark theme" width="800">
</p>

A backup producer somewhere writes a dump, an archive or a snapshot to disk. That machine
has finite space, so something has to move the artifact off it and something has to delete
the original. retnd is the half of that job that runs on the NAS: it discovers
finished artifacts on the remote server over SFTP, pulls them, verifies them, commits them
durably, records that it did, and only then removes the remote copy.

It is a standalone Go binary that **embeds pinned rclone Go packages**. It does not fork
rclone, and it does not shell out to the `rclone` CLI for normal data movement. There are
two surfaces over the same engine: `retnd` at a terminal, and a web UI on the LAN. Everything
an operator can DO in the browser has an equivalent command, and that is a gate rather than
an intention: a route with neither a command behind it nor a written reason there is none
fails the build.

**If you just want to run it:** [Installing it](#installing-it) is two commands on any
machine with Docker.

**If you're here because a backup didn't arrive and it's 3am:** go straight to
[`docs/recovery.md`](docs/recovery.md) — or, for a backup set on the
incremental engine, [`docs/incremental-runbooks.md`](docs/incremental-runbooks.md).

**If you need a backup out, not just to know it is there:** this product recovers and
exports the retained artifact; restoring it into an application remains the operator's
responsibility. `retnd recover` hands you one retained copy, checked against the digest
recorded when it was committed. It is not `retnd restore` (which asks a storage provider to
thaw an archived object) and not `retnd snapshot restore` (which extracts a snapshot on the
incremental engine), and [`docs/recovery.md`](docs/recovery.md) puts the three side by side
so you can pick the right one at 3am.

**The same material as pages, with pictures**, is the published site: [the first-run
tutorial](https://retnd.github.io/retnd/first-run.html), [the web interface in
motion](https://retnd.github.io/retnd/web-ui.html), [SSH and
connections](https://retnd.github.io/retnd/ssh.html), and [the
reference](https://retnd.github.io/retnd/reference.html), which carries every
screen of the browser interface and every `retnd` command with its flags. It is generated
from [`docs/site/`](docs/site/) in this repository. The site is the source of truth for how
to install the product and how to drive it; this document is the engineering account behind
it, and where the two ever disagree about install or operator surfaces, the site is right.

## Installing it

Two commands, no arguments, on any machine with Docker:

```bash
curl -fsSLO https://raw.githubusercontent.com/retnd/retnd/main/scripts/install/install_docker_host.py
python3 install_docker_host.py install
```

[`scripts/install/install_docker_host.py`](scripts/install/install_docker_host.py)
is one file, and that is the point: it needs no checkout beside it, nothing else from this
project on disk, and nothing outside the Python standard library, because an operator
installing onto a NAS does not have a git clone there. The canonical Compose runtime is
embedded in it, generated from [`container/compose.yaml`](container/compose.yaml) and held
to that file byte for byte by a test.

```text
==> Installed.
    Web UI:  http://10.0.0.10:8080
    Compose: docker compose -p retnd --env-file /home/you/retnd/.env -f /home/you/retnd/compose.yaml -f /home/you/retnd/compose.image.yaml

    No config.yaml was written, on purpose. Issue #176 shipped a first-run setup flow
    precisely so that a fresh install does not need one hand-written before it starts.
    Open the Web UI and follow it. The enrollment link is in the engine's log:
      docker compose -p retnd --env-file /home/you/retnd/.env -f /home/you/retnd/compose.yaml -f /home/you/retnd/compose.image.yaml logs retnd | grep enroll
```

It picks every path for you — `~/retnd`, with `backups`, `state`, `config` and
`secrets` under it — generates the SSH keypair the engine will use, pins the exact image it
was built against, and refuses before it changes anything if the machine cannot run it.
Nothing needs deciding up front, and everything it chose can be changed afterwards. A
**defaulted** credential path that does not exist is created; an **explicitly named** one
that does not exist is still a refusal, because generating a different key under a path you
typed would hand you one the far host has never seen while reporting success, and an
existing key is never regenerated whatever its age. Directories it creates are born `0700`,
and ones that already exist only lose group and world write, because the engine refuses an
SSH key whose whole ancestry is not tight, not just the key file.

`python3 install_docker_host.py preflight` runs every one of those checks and installs
nothing.

### The enrolment link is minted by the engine, not by the installer

The last line of that epilog is a command rather than a result, and it is the one that
matters. The engine mints the enrolment token during startup and writes the notice to its
own log, so the installer prints the line that reads it back out:

```text
retnd-web: no administrator account exists yet. Open
http://10.0.0.10:8080/enroll?token=4zj7VCpcYLIeVNN1oZJZPaCErYXOc6s6
to create one (valid 30 minutes, single use).
```

That link claims the administrator account, and it is the only thing that can: reaching the
port is deliberately not enough. The token proves you can read the container's own log,
which is what somebody else on the network cannot do. It is single use, it expires in
thirty minutes, and the address in it is this machine's own rather than `localhost`,
because the link is opened from whichever computer you are sitting at — printing
`localhost` was the bug, and over SSH on a laptop `localhost` is the laptop.

Nothing reissues that link while the engine keeps running, so a lapsed one has its own
command:

```bash
python3 install_docker_host.py enroll-link
```

It restarts the engine, which is what mints a token, waits for the notice, and prints the
**newest** one rather than the first: the container keeps its log across the restart, and
the earlier link is the one that restart just killed. Every link printed before it is now
dead, including any still in your scrollback. On a deployment that already has an
administrator it refuses with its own exit code instead, because enrolment is a one-time
door and it closed when that account was created.

[The first-run tutorial](https://retnd.github.io/retnd/first-run.html) picks up
at that screen and walks every step of the wizard, with an example for every field.

### Command line only, no web interface

Same two commands, one flag on the second one:

```bash
python3 install_docker_host.py install --cli-only
```

The engine container runs `retnd daemon` instead of `retnd-web serve`, the `web-ui` container is
never started, and no port is published on this host at all, so nothing in the deployment
serves HTTP and the `retnd-web` binary is never executed. What drives it is the `retnd` wrapper
the installer writes to `<prefix>/bin/retnd`, which takes every command in
[the reference page's command table](https://retnd.github.io/retnd/reference.html#cli-commands)
— this document stopped carrying a generated copy of it, because the site is where
the operator surface is documented.

There is no enrolment link on such a host and nothing to enrol into, and there is no
first-run wizard either, which is why a fresh CLI-only install stages everything, starts
nothing, and prints the one command that writes the first configuration: creating the first
backup set writes the first `config.yaml` along with it. Re-running the installer later with
no flags keeps the deployment this shape; `--no-cli-only` converts it to the full stack.

### The eight subcommands

`preflight` checks and creates nothing. `install` checks and then installs. `status` reports
what is here and whether bridge networking still works, and only ever reads. `enroll-link`
mints a fresh enrolment link. `uninstall` takes the stack down and removes `compose.yaml`,
`compose.image.yaml` and `.env` — never the backups, never the state, never the
configuration, and never the firewall rules a repair added. `network-doctor` diagnoses
Docker bridge networking and repairs it when `--fix-network` says to, and `network-undo`
removes exactly what a repair added and nothing else. A deployment still mounted at
the pre-rename paths is refused at startup, and
[`docs/install.md`](docs/install.md#upgrading-a-deployment-installed-before-the-rename)
says how to move it.

Installing over an install that is already there is a decision rather than a default.
`--mode upgrade` keeps every user, backup set and catalogued artifact, archiving them first,
and converges when the version already matches. `--mode factory-reset`, which needs
`--confirm-factory-reset` off a terminal, discards the administrator record, the catalog and
the configuration, archiving them first, and leaves the retained backups on disk. Left unset
with an install already here, it asks on a terminal and refuses without one, because
guessing between keeping the data and wiping it is not an installer's decision. The default,
`fresh`, refuses to run over an existing install at all.

Every flag with its default, and every exit code, is on [the reference
page](https://retnd.github.io/retnd/reference.html#installer) and in
[`docs/install.md`](docs/install.md). This is the path used on the UGREEN NAS.

### What the browser looks like while it works

Three clips from [the web interface in
motion](https://retnd.github.io/retnd/web-ui.html), which has seven more.
**Every picture this project publishes is recorded against the development server's
in-memory fixture API rather than against a running engine**: the layout, the copy, the flow
and the interaction are the real ones, and the data is not.

**The terminal is docked to the window, not to the end of the page**. One backup
set's page scrolled from the top to the bottom and back, with the panel staying put and the
content column reserving room under itself so the last row of a long table can still be
scrolled clear of it.

![The backup set page scrolling from top to bottom while the terminal stays fixed to the bottom of the window](docs/site/screens/ui-terminal-pinned.gif)

**A run reports an outcome, and the command it was equivalent to**. The press,
the notice, the same line arriving in the docked terminal, the *This browser* chip isolating
it, and the close control that a banner you have read needs.

![Pressing Run this backup set, the notice appearing with the equivalent command, the same line arriving in the docked terminal, the This browser filter isolating it, then closing the notice](docs/site/screens/ui-run-controls.gif)

**Dark mode, including the native controls**. The settings page is the worst case and
so it is the one in shot: it is mostly native `select`s and number inputs, which is exactly
what the application used to leave at the browser's default and paint black on black.

![The settings page switching to dark mode, scrolling through a form of native selects and number inputs, then switching back](docs/site/screens/ui-dark-mode.gif)

None of these clips shows recovery, the three assurance claims (Stored, Content
verified, Recovery tested) or the encryption cards (Settings, a set's page, a backup's
copies), because those screens were not recorded when the clips were. The pages describe them
in words, and they will get clips of their own...


## Encrypting the copies you send away

A backup set can **require encryption** of the retained copies it writes to a storage
destination. It is off until you turn it on, and off is byte-for-byte what it was before. Turned
on, the copy at the destination is an [age](https://c2sp.org/age) v1 file; your local copy and the
producer's artifact are untouched. You choose a mode (`off`, or `required` with an `inherit`
default per set) and who holds the key (the product's managed key, or a `file`, `env` or
`command` reference you declare). There is no cipher, chunk size or algorithm setting.

```
retnd encryption key create
retnd encryption key export <key-id> --out /not/the/backup/volume/bundle.json
retnd encryption key confirm <key-id>
retnd encryption policy patch --mode required --managed
```

Three things to know before you do:

- **It hides contents, not names.** The source, the backup set, the file name, the size and the
  time stay readable to whoever holds the bucket.
- **Losing the key loses the encrypted copies.** There is no reset and no support path that
  recreates a key. You export a recovery bundle and keep it somewhere that is neither the backup
  volume nor the bucket, and the health report says so until you confirm you did.
- **It is a one-way door.** A `config.yaml` that carries `retained_copy_encryption:` needs 0.8.0 or
  newer; 0.7.2 and older refuse it. See the [changelog](CHANGELOG.md).

The web interface shows each copy as Plaintext, or Encrypted beside a second chip that says
whether it has been proved to open, and the Backups list gains an Encryption column only when a
copy on it is encrypted. Copies already stored in plaintext are encrypted only when you run
`retnd encryption encrypt-existing`, and older copies move to a new suite only when you run
`retnd encryption reencrypt`. An external key provider writes copies, but its key is not in the bundle; moving to a new external key, retiring the old one and what to do after a compromise are
`retnd encryption policy patch --keep-previous`, `key supersede`, `reencrypt --key`, `key retire` and `--forget-previous`, in the order
[`docs/encrypted-copies.md`](docs/encrypted-copies.md#retiring-an-external-key) gives. `retnd encryption decrypt` opens a copy into a file from the bundle and
the sidecar or the artifact's SHA-256 (with only the bundle, the stock `age` tool is the route, with no digest check), and
`retnd encryption key import` registers a key from a bundle on a rebuilt host. The whole picture is in
[`docs/encrypted-copies.md`](docs/encrypted-copies.md), the recovery steps are in
[`docs/recovery-without-a-terminal.md`](docs/recovery-without-a-terminal.md#6-an-encrypted-copy-has-to-be-opened-on-a-machine-with-no-state),
and [the site](https://retnd.github.io/retnd/index.html#encrypted-copies) has the short version.

## Letting an agent look

retnd can be an MCP server, so a client that speaks the Model Context Protocol can read what the
deployment knows. It has no access until you mint it a token, and a token is `read` unless you say
otherwise. `read` starts nothing and changes nothing. A token with `operate` or `configure` can only
ask: the request becomes a pending confirmation with the exact command on it, and nothing runs until
you approve it with your password.

```
retnd agent token create triage --expires-in 30d     # shown once, then only a hash is kept
retnd agent serve --stdio --token-file ~/.config/retnd/triage.token
retnd agent tools                                    # every tool, its scope, and what is refused
retnd agent confirmations list|show|approve|deny
retnd agent audit --since 24h                        # every call, reads included
```

The verbs are `agent token create|list|revoke`, `agent serve`, `agent tools`, `agent audit` and
`agent confirmations list|show|approve|deny`; `serve` needs `RETND_API_URL` like the other verbs that sit
beside a serving engine. No flag takes a token, the HTTP transport is off until
`agents.http_transport: on`, and no scope reaches key material, credentials, authentication or token
minting. What this does not prove: a model can still be persuaded by what it reads (it cannot act on
that without you reading the command), the HTTP transport is not confidential on plain HTTP, and the
equivalence between surfaces was checked against the clients the test suite drives, not every MCP
client. A `config.yaml` that carries `agents:` is refused by any build that predates it. The
connection steps, the scopes in plain words and the threat model are in
[`docs/agents.md`](docs/agents.md).


## Prometheus, Loki and alert webhooks

The scrape endpoint and the webhook are off until you turn them on, and the log stream is the one
the engine always wrote. The engine can serve its health and workflow metrics on `GET /metrics`
behind a token of its own, its log stream is newline-delimited JSON with a pinned schema that
Promtail or Alloy can ship with four labels, and alerts can go to a webhook (a plain JSON post, or
Alertmanager's format with the refresh it needs so a standing alert does not expire).

```
retnd settings observability                                # what is on, and where the log level came from
retnd settings observability patch --metrics-enabled --logs-level warn
retnd settings observability rotate-scrape-token > token    # shown once; only a digest is kept
```

The verbs are `settings observability`, `settings observability patch` and
`settings observability rotate-scrape-token`, and the Observability card in Settings does the same,
minting included. The webhook's URL is a secret kept by reference in `config.yaml`, and nothing
shows it. `/metrics` is reachable on the compose network, not on the published port.
`container/observability/` is an example Prometheus, Loki and Grafana bundle with two dashboards,
and it is an example rather than something supported. A `config.yaml` that carries `observability:`
is refused by any build that predates it. [`docs/observability.md`](docs/observability.md) is the
page to read.


## Two engines: artifacts, and incremental snapshots

Everything above describes the `artifact` engine: a producer writes a finished
file, this manager pulls the whole thing, verifies it, commits it durably,
records that it did, and only then removes the remote copy. That is still what
a backup set does when its `engine:` key is absent, and it is still the answer
for a source reached over SSH.

A backup set can instead run the **incremental engine** (`engine: kopia`),
which snapshots a source *tree* into an encrypted, content-addressed
repository and stores only content that repository does not already hold. It
is **on by default** (#1702): a `config.yaml` with no `incremental_engine`
block runs it, a new set on a source this deployment can walk starts on it, and
one line turns it off:

```yaml
incremental_engine:
  enabled: false
```

`RETND_INCREMENTAL_ENGINE=0` does the same from the environment and overrides
the file in both directions. With the engine turned off, a configuration that
declares incremental sets still loads and still backs up every artifact set on
schedule; the incremental ones refuse with one sentence naming both ways to
turn it back on. An absent `engine:` key in a file still means `artifact`. **Nothing ever converts an `artifact` set into a `kopia` one**:
not on upgrade, not on reload, not as a convenience. Moving a source onto
the incremental engine is a new backup set you create beside the old one.

### Scanning is not incremental storage

This is the sentence that stops a report being misread. **Every run walks the
whole source tree, and reads all of it.** There is no incremental scan, no
change journal and no watcher: a run enumerates every entry under the source
root, streams every file's content through, and stores only content the
repository does not already hold. What is incremental is **the storage**, and
in this build that is the only thing that is — content is reused, files are
not, because skipping a file's bytes because its size and mtime look familiar
is how a rewritten file silently keeps its old content in every snapshot from
then on. So this engine buys storage, not source I/O.

Three costs, scaling with three different things:

| Cost | Scales with | Every run? |
| --- | --- | --- |
| **Scan** — enumerate, stat every entry | the number of entries | yes, all of them |
| **Read** — pull bytes off the source | the size of the tree | yes, all of it |
| **Store** — write into the repository | content the repository does not already hold | rarely, often almost nothing |

The walk on its own is bounded in memory: a
million entries in one flat directory cost 4.2 MiB of peak heap streaming,
against 493.4 MiB for the slice-shaped listing this product used to build, and
the first entry arrives in 12 ms rather than after 102 seconds. Ten times the
entries is roughly 1.2× the memory for the walk. The whole backup process is not
flat: it needs about 250 MiB plus 0.7 KiB for every file and directory, measured as
298 MiB at 99,991 entries and 827 MiB at 999,901 on the benchmark host, and the compose
file recommends 1Gi for the engine, which covers about 500,000 (a million wants
2 GiB; those figures are for 4 CPUs, and a host with many more needs up to 24 MiB more for
each one; a container at its limit is killed without a line from retnd)
([the measured costs](docs/incremental-engine.md#what-the-default-costs-measured) and
[memory for a whole run](docs/incremental-engine.md#memory-for-a-whole-run)).

So a run reports **five separate measurements and deliberately no total** —
entries scanned, logical size, read from source, written to repository,
reused — because only the fourth is storage growth, and a single "bytes backed
up" figure would report a 100 GB tree deduplicated down to 200 MB of new
content as a 100 GB upload every night. Every one of those counters is
nullable, and null prints `not measured` rather than `0`: "reused 0 bytes"
sends somebody hunting a fault in a backup that is working.

### What the run is allowed to claim

An incremental run reads a tree over a period while something else may be
writing to it, and this product cannot detect what the operator arranged. So
it is declared per set, and recorded on every run rather than only in the
configuration:

| `source_consistency` | What it means | A point in time? |
| --- | --- | --- |
| `live_best_effort` | read while whatever writes to the source keeps writing | **no** — the default, and the weakest claim |
| `externally_quiesced` | the writers were stopped, flushed or locked for the run | no; a mutation during the run is a **contract violation** |
| `external_snapshot` | the run reads a frozen image (LVM, ZFS, VSS, a read-only clone) | **yes**; a mutation during the run is a **contract violation** |

Only `external_snapshot` is ever rendered as "consistent". Under the other two
a run whose every file was captured coherently is *complete*, which is a
different sentence, and both appear in a run report. Declaring the stronger
arrangements buys the thing that is otherwise silent: a mutation observed
during the run is reported **against the claim**, which is how a quiesce hook
that stopped the wrong container gets found.

Underneath, no policy ever buys "trust the metadata forever". Content reuse
rests on a metadata comparison, a modification time is settable, and so every
path in every source is re-read on a bounded cadence whose interval the policy
names.

### Where to read the rest

- [`docs/incremental-engine.md`](docs/incremental-engine.md) — the whole
  engine: repository domains, verification levels, retention and holds,
  maintenance, the configuration reference, and what this build does not do.
- [`docs/incremental-runbooks.md`](docs/incremental-runbooks.md) — putting a
  source on it, a repository that will not open, credential recovery, and the
  gate refusing.
- [the reference page](https://retnd.github.io/retnd/reference.html#cli-commands)
  — `retnd snapshot` and `retnd repository`, and the screens behind them.
- [ADR 0018](docs/adr/0018-shipping-the-incremental-engine-behind-a-gate.md) —
  why it ships behind a gate, and what the twelve decisions before it settled.

One limit belongs up here rather than in a footnote: an incremental set's
source must be a backend whose directory listing this process can bound —
`local_volume` or `s3`. **`sftp` is not one**, and a `kopia` set pointed at an
SFTP source is refused at run time rather than walked. Pulling a producer's
finished files off a remote machine over SSH is the `artifact` engine's job,
and it stays the right answer for it.


## When it will not work and the log says nothing

Diagnostics are opt-in, and all three switches are in one place:
[**Turning on diagnostics**](docs/deployment.md#turning-on-diagnostics). The short
version is `LOG_LEVEL=debug` in `container/.env` — which both containers read, and
both have to have, because one request's story is written half in each — and
`?debug=1` on the page itself for the half only the browser can see. `?debug=0`
turns that one back off. Every response carries an `X-Correlation-Id` and every
request carries the browser's own attempt id, so a console screenshot and a
container log can be matched up even when the browser never got a response at all.


## When a failed backup can never be fetched again

A backup that failed stays FAILED, and its set reads FAILING, because somebody has to decide what
happens next. `retnd retry <source/set/artifact>` sends it back through the pipeline. When the host
has deleted the source object since, a retry can only fail again, so retire it instead:

```
retnd retire cicd-pipeline/forge/gitea-dump-20261029T034245Z.tar.gz --dry-run   # what it would do
retnd retire cicd-pipeline/forge/gitea-dump-20261029T034245Z.tar.gz
```

It asks the source first and refuses while the object is still there, or when no newer good
backup replaces it, unless you acknowledge either (`--accept-source-present`, `--no-successor`).
The record stays, marked RETIRED, and the health report counts it apart rather than as a failure.
A cycle retires the plain case on its own (object gone, newer good backup present) and puts it back
in the pipeline if the object ever comes back.

A failed backup whose own copy is already at its final name is retry's job, even once the source is
gone: retry keeps that copy if it still matches the checksum recorded when it was verified. If it
doesn't, retry says so, and `retnd retire --accept-unverified-copy` retires it and leaves the file
where it is.

With the source still there and a copy that doesn't match it, retry refuses and names the way out:
move the file aside and retry. `retnd retry --move-copy-aside` does that for you, moving the copy and
its sidecar into `.aside/` in the set's own directory before the retry. Nothing tracks or removes
those files; `retnd backups aside list` shows them and `retnd backups aside remove <source/set/name>
--acknowledge` deletes one.

## Licence

MIT License. The full text is in [`LICENSE`](LICENSE).

Every third-party component that reaches a shipped artifact is permissive
(MIT, BSD-2-Clause, BSD-3-Clause, Apache-2.0, CC0-1.0) except two:
`go-cleanhttp` and `go-retryablehttp` are MPL-2.0 and arrive under
rclone's `s3` backend, which cannot be registered without them. MPL-2.0 is
file-level weak copyleft and §3.3 permits this Larger Work to ship under
MIT, so the choice stands, and the §3.2 obligation it carries is
recorded in `compliance.json` and discharged in `NOTICE` and
[`docs/compliance/source-offer.md`](docs/compliance/source-offer.md), which
name both modules at their exact versions and give the immutable address their
source is served from.
