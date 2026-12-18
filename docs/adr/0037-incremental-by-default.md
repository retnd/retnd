# ADR 0037: Incremental backups by default

- Status: accepted
- Date: 2026-12-18
- Scope: EPIC W (#1697), FR-108 through FR-115. Recorded under W1.1 (#1698) against
  `docs/EPIC-W-incremental-by-default.md`, whose section 4 holds the same decisions with the full
  argument.
- Supersedes: ADR 0018's decision 1 where it says the default is off, and the consequence that says
  the engine is not the product's default and that no date is proposed for it to become one.
  Nothing else in ADR 0018 moves. It also overtakes that ADR's first consequence ("acquires no new
  behaviour until it writes two lines"), because that was a consequence of the default, and the upgrade
  contract below replaces it.
- Builds on: ADR 0010 (a repository domain states its isolation), ADR 0015 (one retention engine),
  ADR 0017 (one maintenance owner per domain), ADR 0027 and 0028 (a secret is a reference, never
  inline).
- Number: `docs/adr/` ended at `0035` and `0036` is EPIC V's. This is `0037`.

## Context

ADR 0018 shipped the incremental engine behind a gate that defaults to off, and said so plainly: the
engine was not the product's default and I proposed no date for that to change. This epic changes
that answer, so the first thing it owes is the record of why.

I read `main` to see what somebody would get if the default moved tomorrow. They would get an
engine whose history can never be trimmed and whose storage never comes back: `Pruner.Apply` and the
repository maintenance runner were written and tested and nothing called either (W1.2 and W1.3 are
the work that fixes that, and W1.2 has merged). A first run could not choose the engine for somebody
who has not prepared a secret by hand, and an incremental set has no off-site copy. So the default
moves last in phase 1, after the lifecycle is finished, and this ADR is what the rest of the epic is
judged against.

"By default" can be read three ways and two of them would hurt somebody, so this ADR fixes the
reading: the gate resolves on when the configuration says nothing, a new set gets the engine its
source can use, and nothing that already exists changes.

## What stays from ADR 0018

One flag (`incremental_engine.enabled`), resolved in one place by `config.IncrementalEngineEnabled()`.
`RETND_INCREMENTAL_ENGINE` overrides the file in both directions, and an unparseable value is refused
at validation. What is gated is the engine's own paths and nothing else. One refusal sentence, from one
place, surfacing as 409 `INCREMENTAL_ENGINE_DISABLED` and exit 1. A gated restore refuses and never
succeeds having written nothing. The artifact pipeline does not consult the incremental engine's
configuration, gate, repositories or catalog. The gate does not shorten the other acceptance criteria.
There is still no per-set gate.

## Decisions

Each decision is the recommendation I took, then the two alternatives I did not.

**D1. The gate.** An absent `incremental_engine` block resolves to enabled. `enabled: false` and
`RETND_INCREMENTAL_ENGINE=0` still disable it. Not taken: on for new installs only, with the first run
writing `enabled: true` (then nothing is a default, it is a line an installer writes, and two
deployments on one version behave differently for a reason nobody can see); and leaving the gate off
while only the create surfaces change (a wizard would propose an engine the deployment refuses).

**D2. An absent `engine:` key.** It means `artifact`, permanently, and the create surfaces always write
the key. Not taken: absent meaning incremental from a new schema version (one mistake in version
detection runs every old set through the wrong pipeline), and making the key required (every existing
file stops loading).

**D3. The engine of a new set.** Chosen from the source's capability, in the engine, served by one
route: a bounded-listing source gets incremental and SFTP gets `artifact`. Not taken: always
incremental and refusing SFTP at create (pulling finished files off a remote machine is half of what
this product is for), and keeping `artifact` with a recommendation banner (that is today).

**D4. Existing artifact sets.** Never converted. W2.2 plans and creates a twin beside the old set. Not
taken: converting in place with the artifacts read-only (runbook 1 gives three reasons, each enough
alone), and leaving it to the runbook (seven manual steps is how a default stays unused).

**D5. Chains, synthetic fulls and consolidation.** None. A snapshot is a complete manifest over
content-addressed blobs, so no restore depends on an earlier snapshot and there is nothing to
consolidate. Not taken: a forced full re-store on a cadence (it spends the storage the engine exists to
save), and a separate repository-wide content check (`verification_full_every` already reads
everything a set references).

**D6. Verification defaults for a new set.** What the wizard already proposes, moved into the engine
and written explicitly on create: `content_sample` at 5 percent, a full read every 7 days, a restore
drill every 30. A key left out of a hand-written file keeps `structural` and never. Not taken:
`structural` and never everywhere (a restore point nothing ever read back), and the sample without
cadences (it changes what every wizard-created set already gets, for no evidence).

**D7. Applying snapshot retention.** A confirmed plan with an id, refused when its inputs moved, on the
CLI, the API and the screen, in the shape of `retnd retention apply`. Merged as #1711. Not taken:
applying automatically after each verified run, and applying on a schedule after a waiting period
(artifacts are not deleted unattended and snapshots should not be the exception).

**D8. Running maintenance.** The instance that owns a domain runs it from the daemon by default, quick
hourly and full daily, with a verb to run it now and a setting to turn it off. Not taken:
operator-initiated only (a repository nobody remembers to maintain grows until the disk is full, which
is today), and one weekly window the operator must configure (a required setting is not a default).

**D9. The repository domain on a fresh install.** Nothing is created silently. The create offers a
generated passphrase, still demands the isolation answer, and holds the domain at `DEGRADED` until the
export is confirmed. Not taken: creating a shared `default` domain automatically (it defaults the
boundary ADR 0010 says must be stated), and keeping it manual (then the wizard cannot offer the
default engine). The storage form of the generated passphrase is the next section.

**D10. Off-site.** A domain may name a declared S3 medium as its one location (W2.3). Not taken:
replicating the local repository to a medium after maintenance (a second copy is a consistency problem
of its own, and it is in the spec's section 9), and telling people to put the backup root somewhere
off-site (advice, not support).

**D11. Reading the source.** All of it, every run. Content is reused, files are not, and the cost is
measured and stated. Not taken: opt-in metadata trust with a forced full re-read (it needs ADR 0009
reopened), and a change journal or file watcher (no bundled backend can promise one).

**D12. Benchmarks.** Owner-gated, on MERCURY only, through the queue, one at a time. The gate consumes
the recorded baseline and times nothing. Not taken: timing inside the gate (a timing taken beside other
load is not a number), and no baseline (the default would be unpriced).

**D13. What "7 daily, 5 weekly, 12 monthly" counts.** Distinct fallbacks, one tier each, as an optional
`retention.selection: additional`. Tiers run fine to coarse, each keeps the newest verified backup of
each calendar bucket, a bucket already held by a finer tier or with no valid backup uses no slot, and
only a backup whose verification `passed` holds a slot, so 7/5/12 holds up to 24 restore points.
Nothing is deleted because time passed. An absent `selection` means `overlapping`, today's union of
look-back windows byte for byte. Merged as #1709, #1710 and #1712. Not taken: the same tiers counted
in calendar windows (retention thins out exactly when backups stop arriving), and keeping the
overlapping union written as day 7, week 5, month 12 (one bad recent backup can be the daily, the
weekly and the monthly at once).

## The custody of a generated repository passphrase

D9 leaves one question open that W1.4 (#1701) builds on: when retnd generates a repository passphrase,
is it a plain owner-only file, or is it wrapped under `key_encryption` when the deployment has one? I
read `core/internal/keycustody`, `core/internal/secretref` and the one place `key_encryption` is
read, and the answer is the plain file.

What the code does today:

- `secretref.Resolve` reads a `file` reference raw. The file has to be a regular file (no symlink, no
  pipe), with no group or other permission bits (`mode & 0o077 == 0`, so 0600 and 0400 both pass), in a
  directory chain with no group- or world-writable ancestor (a sticky directory excepted). It trims
  trailing whitespace, refuses an empty result, caps the size at 64 KiB, and hands back an
  `obs.Secret`. There is no decryption step anywhere in it.
- `keycustody.Store` keeps a managed copy-encryption key as a mode-0600 `.key` file, drawn from
  `crypto/rand`, written once, in a 0700 `retained_copy_keys/` directory beside `config.yaml` (not
  under the backup root, which a NAS exports over SMB), and reads it back through `secretref` so the
  custody rule is the same code. It is not wrapped under `key_encryption`, and the package says why:
  a key this process can use is a key anybody who can read a 0600 file in the state directory can use,
  so what the file protects against is whoever owns the bucket, not whoever owns the host.
- `config.KeyEncryption` (#298) is read only by `core/internal/transport/rclone/keyencryption.go`, for the
  imported SSH keys the manager writes. `docs/ssh-setup.md` and runbook 1 both already say it protects
  secret material the manager writes and not a passphrase file somebody placed.

So the decision: **a generated passphrase is a plain owner-only file, and `key_encryption` is not
consulted for it, even when the deployment sets one.**

- It lives at `repository_passphrases/<domain>.passphrase`, a 0700 directory beside `config.yaml`,
  never under the backup root and never beside the repository it unlocks. It is generated from
  `crypto/rand`, written once without overwriting (exclusive create, a `.partial` renamed into
  place, synced), the way `keycustody` mints a key, and a leftover `.partial` is removed on open.
- The domain declares it as `passphrase: { file: <absolute path> }`, which is the existing
  `secretref.Ref` shape. No fourth source, no new config key, and `TestRefFieldSetMatchesTheConfiguredOnes`
  keeps holding. The repository plane reads it with the one resolver it already has.
- Wrapping it under `key_encryption` was the alternative, and I did not take it. The resolver reads
  files raw, so a wrapped file would be read as if the ciphertext were the passphrase (a repository
  that opens nothing, reported as "incorrect passphrase" far from the cause), and the fix is a second
  read path in the repository plane, which `secretref`'s own documentation refuses ("one custody
  model"). It would also add a dependency: a `key_encryption` source that stops resolving would make
  every repository in the deployment unopenable for a reason that has nothing to do with the repository.
  And it would defend nothing new, because the wrapping key sits on the same host.
- What does change the threat model is the export, which moves the passphrase off the machine. That is
  why the domain is `DEGRADED` until the operator confirms one, and why W1.4's export is the control
  and the file mode is not.
- A deleted or unreadable file is an unreachable source, named by path, and the run fails as invalid
  credentials. It never opens an empty repository and never generates a replacement. W1.4 pins that.
- The export confirmation needs a durable record, and it is not a row. `recovery_bundle_exports` and
  `recovery_bundle_confirmations` (migration 0015) reference `encryption_keys(id)`, a copy key, so
  they cannot hold a domain, and a new table would be migration `0024`, which an older build refuses
  to open (`state.ErrUnknownSchemaVersion`). So W1.4 keeps the record as `<domain>.custody.json`
  beside the passphrase in the same 0700 directory: the generated, exported and confirmed times and
  nothing else, written atomically. It lives and dies with the key it describes, a record that is
  missing reads as `generated` (and so `DEGRADED`), which is the safe side, and no migration is
  taken: `core/migrations/` still ends at `0023`.
- The passphrase is on no surface: not a response, a log, a metric, an event, an error or a screenshot.
  W1.4's canary row in the credential-absence corpus has to turn red when one redaction is removed.

## The upgrade contract

What a deployment sees on the first start of the build that carries this change, in each of four states.
The contract holds one line above all the rows: `enabled: false` and `RETND_INCREMENTAL_ENGINE=0` keep
today's behaviour, and the repository format does not move, so the previous release still opens what
this one wrote.

| State of the deployment | What it sees on first start | Way back |
|---|---|---|
| No `incremental_engine` block and no `kopia` set | The gate resolves on and nothing runs: every engine path is reached through a set or a domain, so no repository is opened, no probe runs and no state is written. The startup line states the resolution. The first set a person creates on a source the engine can walk is incremental. | Not needed. `enabled: false` stops new sets proposing it |
| No block, and `kopia` sets already declared | Those sets start running. Until now each cycle reported `INCREMENTAL_ENGINE_DISABLED` for them. They take a first full read, a repository is realized in each declared domain, and the maintenance window starts for domains this instance owns. This is the one row that needs care, and the CHANGELOG, the startup line and the upgrade note say so. | One line: `incremental_engine: { enabled: false }`, or `RETND_INCREMENTAL_ENGINE=0` |
| `enabled: false` written down | Exactly what it has today. The sets refuse with the one sentence, the artifact sets beside them run, and the file loads. | Already there |
| `RETND_INCREMENTAL_ENGINE` set, either way | The variable wins over the file in both directions, as ADR 0018 decided. On compose it now reaches the long-running processes, because the list of variables `container/compose.yaml` passes through by name gains it (the one declared change to the canonical deployment). | Unset it |

Existing artifact sets keep their engine, their artifacts and their journal rows, and an absent
`engine:` key keeps meaning `artifact`. The new `repository_maintenance` and `medium` keys are one-way
doors for a file that uses them (an older build refuses an unknown key under `KnownFields(true)`), and
each gets its CHANGELOG sentence. Rolling the binary back to 0.8.1 leaves artifact sets running and
incremental sets refusing with the gate sentence unless the file enables them.

## Consequences

- A deployment that declared incremental sets and never enabled the gate sees them start on upgrade.
  That is a deliberate behaviour change, it is reversible with one line, and it is named in the
  upgrade contract above, the startup line and the CHANGELOG.
- ADR 0018 stays accepted and carries a pointer to this one. Every document that says the engine is off
  by default is wrong from the release that flips it, and W2.5 owns the sweep, which leaves ADR 0018 as
  the only place that says so.
- The matrix, `docs/conformance/epic-w-matrix.md`, holds a row per exit-gate line and per planted
  violation, with the FR-110 rows already `PASS` on the merged W1.2 tests and every other row
  `BLOCKED` on the sub-issue that unblocks it.
- The flip is the last thing in phase 1 on purpose. I do not turn the engine on by default while its
  storage can only grow or while a fresh install cannot get a domain.
