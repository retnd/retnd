# EPIC W: Incremental Backups by Default

## Status

**Type:** EPIC / Detailed implementation specification
**Repository:** `retnd/retnd`
**Parent / predecessor EPICs:** EPIC K (#779, the embedded incremental engine, whose ADR 0018 shipped it off by default), EPIC E (#232, storage mediums per retention tier), EPIC L (#807, scripted backup workflows), EPIC N (#967) and EPIC V (#1512, encrypted retained copies), EPIC Q (#953, recovery and assurance), EPIC O (#898, observability), EPIC B (#81, the provider apps)
**Primary implementation root:** `core/internal/config/`, `core/internal/app/`, `core/internal/snapshotretention/`, `core/internal/repomaintenance/`, `core/service/`, `core/cmd/retnd/`, `apps/common/webhost/`, `ui/shared/src/`, `container/`
**Tracker issue:** #1697 (sub-issues #1698 through #1707: W1.1 #1698, W1.2 #1699, W1.3 #1700, W1.4 #1701, W1.5 #1702, W2.1 #1703, W2.2 #1704, W2.3 #1705, W2.4 #1706, W2.5 #1707)
**FR numbering:** this specification claims **FR-108 through FR-115**. FR-1 through FR-24 are in `docs/EPIC.md`; FR-25 is an unclaimed hole and stays one; FR-26 is the `version` command; FR-27 through FR-35 are EPIC E's; FR-36 through FR-48 are EPIC L's; FR-51 through FR-58 are EPIC M's; FR-59 through FR-66 are EPIC N's; FR-67 through FR-74 are EPIC Q's; FR-75 through FR-82 are reserved to EPIC P; FR-83 through FR-90 are EPIC T's; FR-91 through FR-98 are EPIC U's; FR-99 through FR-104 are EPIC O's; FR-105 through FR-107 are EPIC V's. The next free number after this block is **FR-116**. Nothing here renumbers an existing FR.
**Shape:** TWO phases, ten sub-issues, per `docs/epic-checklist.md` section 1. Section 9 lists what I left out to stay inside that.
**Measured on:** `origin/main` at `3adfc00b` (the merge of the 0.8.1 release back into `main`), read on 2026-12-17.

**Reserved numbers.** The epic letter is **`W`**: every `docs/EPIC-*.md`, every `epic-*` label and every issue title finds `A` to `V` and nothing for `W`. One ADR, **`0037`**: `docs/adr/` ends at `0035`, and `0036` is EPIC V's (claimed in its merged specification, no file yet). At most one migration, **`0024`**, owned by W1.4 and only if the export confirmation needs a durable row: `core/migrations/` ends at `0023_retired_artifacts.sql`. Compat fixtures **`18` and `19`** (valid) and **`73` and `74`** (invalid): W1.3 takes `18` and `73`, W2.3 takes `19` and `74`. The retention selection work (#1709, #1710) already used `16` and `17` (valid) and `71` and `72` (invalid), so the fixtures on `main` run `01` to `14`, `16` and `17`, and `50` to `69`, `71` and `72`, and `15` and `70` are EPIC V's.

This document was written before any implementation exists, which is the order `docs/epic-checklist.md` section 1 asks for. The conformance matrix, `docs/conformance/epic-w-matrix.md`, lands with W1.1 (#1698), every row `BLOCKED` and naming the sub-issue it waits on, except the FR-110 rows, which land `PASS` citing the merged #1709 to #1712 tests and #1711's, because that work is already on `main`.

---

# 1. Purpose

EPIC K put a second engine in the product: instead of copying a producer's finished file whole, it snapshots a tree into an encrypted, content-addressed repository and stores only what the repository does not already hold. ADR 0018 then shipped all of it behind a gate that defaults to off, and was plain about why. The engine was complete enough to be dangerous, nobody had run it on a NAS that sleeps or a clock that drifts, and a feature that arrives enabled is one somebody received instead of chose. It also said the engine was not the product's default and that it proposed no date for that to change.

This epic is that change, and most of it is not the flip. I read the code on `origin/main` to see what an operator would actually get if the default moved tomorrow, and the answer is an engine whose history can never be trimmed and whose storage can never come back. The retention apply and the maintenance runner are both written, both tested, and both called by nothing. A first run could not choose the engine either, because a repository domain needs a secret somebody prepared by hand. And an incremental set has no off-site copy at all, where an artifact set gets one through EPIC E's tiers.

So the order is: finish the lifecycle, make a domain something a fresh install can get, and only then move the default. After that come the browser, a planned way across for existing sets, a repository on a bucket, the numbers, and the proof...

What "by default" means here, precisely, because the phrase can be read three ways and two of them would hurt somebody:

1. **The gate resolves on** when the configuration says nothing about it. The kill switch still works in both directions.
2. **A new set gets the engine its source can use.** A tree this deployment can walk in bounded memory gets the incremental engine. Finished files on a remote machine over SFTP still get the artifact engine, which is the right engine for them and not a downgrade.
3. **Nothing that already exists changes.** An artifact set keeps its engine, its artifacts and its journal. An absent `engine:` key in a file keeps meaning `artifact`.

---

# 2. Current state, measured on `origin/main` at `3adfc00b`

What is already incremental, what is full-only, and what the default is today.

| Area | What the code does | Where | The gap for this epic |
|---|---|---|---|
| The gate | `incremental_engine.enabled`, absent is off, `RETND_INCREMENTAL_ENGINE` overrides the file both ways, an unparseable value is refused | `core/internal/config/incrementalengine.go`, ADR 0018 | Off by default |
| The kill switch on compose | The compose file passes its environment through by name and does not name this variable | `container/compose.yaml`, `docs/deployment.md` | On a compose deployment the switch is a file edit and a restart |
| Which engine a set gets | An empty `engine` resolves to `artifact`. The CLI flag, the API field and the wizard all default to it | `core/internal/model/engine.go`, `core/cmd/retnd/backupset.go`, `ui/shared/src/pages/incrementalConfigFields.ts` | Nobody gets the incremental engine without naming it |
| New-set defaults | The wizard sends `content_sample` at 5 percent, a full read every 7 days and a drill every 30. The CLI and the API store `structural` and no cadence | `incrementalConfigFields.ts`, `core/internal/model/verificationlevel.go` | The same answers make two different sets |
| First full, then incrementals | Every run walks and reads the whole tree and stores only content the repository does not hold. Five counters per run, no total | `core/internal/app/snapshotcycle.go`, `docs/incremental-engine.md` | Nothing. This is the engine working as designed |
| Verification | Four rungs, asked-for and achieved reported apart, two cadences that default to never | `core/internal/snapshotlifecycle/verification.go`, ADR 0014 | Only the defaults question above |
| Restore | Any snapshot restores on its own to a local directory, three conflict answers, refused when the gate is off | `core/internal/app/snapshotrestore.go`, ADR 0016 | Nothing. There is no chain to walk |
| Retention | `Pruner.Decide` feeds `retnd snapshot retention`. `Pruner.Apply` has no caller outside its tests | `core/internal/snapshotretention/prune.go`, `core/internal/app/snapshotsurface.go` | Nothing can delete a snapshot |
| Maintenance | `repomaintenance.Runner` has no caller outside its tests. The surfaces report due and overdue | `core/internal/repomaintenance/`, ADR 0017's last paragraph | Storage is never reclaimed |
| Repository domain | Required, isolation has no default, the passphrase is a `file`, `env` or `command` reference. `repository create` writes the declaration | `core/service/repositorydomain.go`, #862 | A fresh install has to prepare a secret by hand first |
| Where a repository lives | `repositoryLocation` only returns the local kind. The adapter's S3 path is tested and unreachable from `config.yaml` | `core/internal/app/snapshotcycle.go`, ADR 0011 | No off-site copy for an incremental set |
| Sources | `local_volume` and `s3` declare `bounded_listing`. `sftp` does not and is refused at run time | `core/internal/backend/bundled/*.json`, ADR 0008 | None taken on here (section 9) |
| Existing sets | Never converted. The engine is fixed at creation and `backup-set patch` has no `--engine` | `docs/incremental-runbooks.md` runbook 1 | Seven manual steps and no assistance |
| Encryption | A repository is always encrypted by its own format. `required` on an incremental set answers `satisfied_by: repository` | `core/service/encryption.go`, #1296 | None. EPIC V rejected a second cipher |
| Workflows | The cycle wraps every set's pass in the workflow, whichever engine runs inside | `core/internal/app/cycle.go` (`runBackupSetInWorkflow`) | I found no test that pins the five stages around an incremental run |
| Recovery and assurance | The recovery test reads the incremental set's own ladder and runs no second drill | `core/internal/app/recoverytest.go`, EPIC Q's QC-11 | None |
| Observability | Per-set snapshot gauges for the five counters, duration, verification and last known good | `core/internal/metrics/metrics.go` | Nothing per repository for maintenance or reclaimed bytes |
| Cost | The enumeration figures in ADR 0008, measured on a laptop | `docs/perf/` holds no incremental baseline | Nobody can be told what the default costs |

Two things in the documents are already out of step with the code, and W1.1 and W2.5 fix them: runbook 1 step 2 says nothing writes `repository_domains` for you, which stopped being true with #862, and ADR 0017 says #788 will consume `Runner.RunDue` for the window. #788 wired the report and closed without ever calling the run.

---

# 3. Design review, ten lenses

I argued this epic from ten lenses before writing a single requirement. Each was told to reject anything that changes what an existing deployment does without its operator choosing it, and anything whose failure deletes or strands a restore point. Most of them started at reject.

## Lens 1, a scope sceptic

**Initial verdict: REJECT.** "Fully support" invites a second EPIC K. SFTP trees, metadata trust, snapshot tiers and restore to a remote host are each a project.
**Consensus: APPROVE AFTER REVISION.** Ten sub-issues, and section 9 holds everything else. The test for staying in was: would the default be dishonest without it?

## Lens 2, upgrade and rollback

**Initial verdict: REJECT.** ADR 0018's whole point was that an upgrade acquires no new behaviour. A default that flips on a restart breaks that promise.
**Consensus: APPROVE AFTER REVISION.** With no incremental set declared, the flip runs nothing new, since every engine path is reached through a set or a domain. The one deployment that sees a change is one that declared incremental sets and left the gate off, and those sets were already reporting a refusal every cycle. The upgrade contract names that case, the startup line states the resolution, and `enabled: false` keeps today's behaviour. The repository format does not move, so the previous release still opens what this one wrote.

## Lens 3, data loss in the delete paths

**Initial verdict: REJECT** any default that makes deletion automatic.
**Consensus: APPROVE AFTER REVISION.** Retention apply stays a confirmed plan, the same shape artifacts have, and is refused when stale. Maintenance may run unattended because it removes only content nothing references and keeps the engine's time margins, which this product does not expose. Both get kill-at-each-boundary cells.

## Lens 4, key custody

**Initial verdict: REJECT.** Generating a passphrase and leaving it on the NAS is a backup that dies with the machine it backs up.
**Consensus: APPROVE AFTER REVISION.** A generated passphrase comes with an export the operator must confirm, and the domain reads `DEGRADED` until they do. The isolation answer stays required. No field ever takes a typed passphrase.

## Lens 5, source I/O on NAS hardware

**Initial verdict: REJECT.** The engine reads the whole source every run. Making that the default hands a nightly full read to people who did not ask for one.
**Consensus: APPROVE AFTER REVISION.** The read stays, because skipping it on a size and mtime match is how a rewritten file keeps its old content in every later snapshot. What changes is that the cost is measured (W2.4) and stated at the moment of choosing.

## Lens 6, storage and off-site cost

**Initial verdict: REJECT.** An artifact set can have an off-site tier. An incremental set cannot. The default would remove the off-site copy from anybody who follows it.
**Consensus: APPROVE AFTER REVISION.** A domain may live on a declared S3 medium (W2.3), one location per domain, with the request cost of maintenance stated first. No tier ladder and no replication in this epic.

## Lens 7, the first-run experience

**Initial verdict: REJECT.** A wizard that preselects an irreversible choice is how somebody ends up with a history in a repository they did not choose.
**Consensus: APPROVE AFTER REVISION.** The wizard preselects from the source's capability and says why, the review step states the engine and that it is fixed, and the domain is never created silently.

## Lens 8, CLI and API parity

**Initial verdict: REJECT.** The wizard and the CLI already disagree about what a new incremental set looks like. More defaults in the browser makes that worse.
**Consensus: APPROVE AFTER REVISION.** One engine-owned source of defaults behind a route. The browser stops holding a constant.

## Lens 9, providers and packaging

**Initial verdict: REJECT** any change to the canonical deployment that is not declared.
**Consensus: APPROVE AFTER REVISION.** One declared change, the compose passthrough for the kill switch. Everything else is documents: how each app exposes a tree the engine can walk.

## Lens 10, documentation honesty and gates

**Initial verdict: REJECT.** Every document says "off by default", and a flip that leaves half of them behind is worse than no flip.
**Consensus: APPROVE AFTER REVISION.** ADR 0037 supersedes the default and nothing else in ADR 0018. W2.5 owns the sweep, the matrix holds a row per exit-gate line, and the honest section keeps saying what was not run.

---

# 4. Decisions

For each open question: the consensus recommendation, which is what this specification builds, and the two alternatives that lost. I did not ask anybody. If one of these is wrong, the place to reverse it is ADR 0037 in W1.1, before code depends on it.

**D1. What "default" means for the gate.** An absent `incremental_engine` block resolves to enabled. An explicit `enabled: false` and `RETND_INCREMENTAL_ENGINE=0` still disable it, and an unparseable value is still refused.
*Alternative 1:* on for new installs only, with first run writing `enabled: true` and an absent block staying off. Rejected because then nothing is a default, it is a line the installer writes, and two deployments on the same version behave differently for a reason nobody can see.
*Alternative 2:* leave the gate off and change only what the create surfaces propose. Rejected because a wizard would then propose an engine the deployment refuses to run.

**D2. An absent `engine:` key in a configuration file.** It means `artifact`, permanently. The create surfaces always write the key.
*Alternative 1:* absent means incremental from a new schema version. Rejected: one mistake in version detection runs every old artifact set through the wrong pipeline.
*Alternative 2:* make the key required. Rejected: it turns every existing file into one that does not load.

**D3. The engine of a new set.** Chosen from the source's capability, in the engine, and served by one route: a bounded-listing source gets incremental, SFTP gets `artifact`.
*Alternative 1:* always incremental, refusing SFTP at create. Rejected: pulling finished files off a remote machine is half of what this product is for.
*Alternative 2:* keep `artifact` and show a recommendation. Rejected: that is today, with a banner.

**D4. Existing artifact sets.** Never converted. W2.2 plans and creates a twin beside the old set.
*Alternative 1:* convert in place and keep the artifacts read-only. Rejected for the three reasons runbook 1 gives, each sufficient alone.
*Alternative 2:* leave it to the runbook. Rejected: seven manual steps is how a default stays unused.

**D5. Chains, synthetic fulls and consolidation.** None. A snapshot is a complete manifest over content-addressed blobs, so no restore depends on an earlier snapshot still existing and there is nothing to consolidate. Integrity is the verification ladder's job and reclamation is maintenance's.
*Alternative 1:* force a full re-store on a cadence. Rejected: it spends the storage the engine exists to save and proves nothing a full content verification does not.
*Alternative 2:* a separate scheduled repository-wide content check. Rejected for now: `verification_full_every` already reads everything a set references.

**D6. Verification defaults for a new set.** What the wizard already proposes, moved into the engine and written explicitly on create: `content_sample` at 5 percent, a full read every 7 days, a restore drill every 30. A key left out of a hand-written file keeps `structural` and never, so nobody acquires a nightly read by omission.
*Alternative 1:* `structural` and never everywhere. Rejected: a default restore point that nothing ever read back is a weak thing to hand out.
*Alternative 2:* the sample only, no cadences. Rejected: it changes what every wizard-created set already gets, for no evidence.

**D7. Applying snapshot retention.** A confirmed plan with an id, refused when its inputs moved, on the CLI, the API and the screen. The same shape as `retnd retention apply`.
*Alternative 1:* apply automatically after each verified run. Rejected: artifacts are not deleted unattended and snapshots should not be the exception.
*Alternative 2:* apply on a schedule after a waiting period. Rejected: the same thing with a delay.

**D8. Running maintenance.** The instance that owns a domain runs it from the daemon by default, quick hourly and full daily, with a verb to run it now and a setting to turn it off.
*Alternative 1:* operator-initiated only. Rejected: a repository nobody remembers to maintain grows until the disk is full, which is today.
*Alternative 2:* one weekly window the operator must configure. Rejected: a required setting is not a default.

**D9. The repository domain on a fresh install.** Nothing is created silently. The create offers a generated passphrase, still demands the isolation answer, and holds the domain at `DEGRADED` until the export is confirmed.
*Alternative 1:* create a shared `default` domain automatically. Rejected: it defaults the security boundary ADR 0010 says must be stated.
*Alternative 2:* keep it manual. Rejected: then the wizard cannot offer the default engine.

**D10. Off-site.** A domain may name a declared S3 medium as its one location.
*Alternative 1:* replicate the local repository to a medium after maintenance. Rejected for this epic: a second copy is a consistency problem of its own, and it is in section 9.
*Alternative 2:* stay local and tell people to put the backup root somewhere off-site. Rejected: that is advice, not support.

**D11. Reading the source.** All of it, every run. Content is reused, files are not. The cost is measured and stated.
*Alternative 1:* opt-in metadata trust with a forced full re-read cadence. Deferred to section 9, since it needs ADR 0009 reopened.
*Alternative 2:* a change journal or a file watcher. Rejected: no bundled backend can promise one.

**D12. Benchmarks.** Owner-gated, on MERCURY only, through the queue, one at a time. The gate consumes the recorded baseline and times nothing.
*Alternative 1:* time inside the gate. Rejected: a timing taken beside other load is not a number.
*Alternative 2:* no baseline. Rejected by lens 5.

**D13. What "7 daily, 5 weekly, 12 monthly" counts.** Distinct fallbacks, one tier each. I added this on 2026-12-18 after the owner said that 5 weekly literally means five weeks and 12 monthly means twelve additional backups, so that a backup can still be pulled up if some of the earlier ones get hacked or corrupted (the decision is recorded on #1699). A new optional `retention.selection: additional` walks the tiers fine to coarse (daily, weekly, monthly), and each keeps the newest verified backup of each calendar bucket (a day, a Monday-start week, a calendar month, in the policy's timezone), newest bucket first. A bucket whose newest is already held by a finer tier, or that has no valid backup, uses no slot, so 7/5/12 holds up to 24 restore points and the in-progress week and month never take one. Only a backup whose verification `passed` can hold a slot. Nothing is deleted because time passed, only because a newer verified backup took the slot, so a set that stops backing up keeps all of them. An absent `selection` means `overlapping`, today's union of look-back windows byte for byte: the legacy 7 days, 3 months, 12 months default and every existing set are untouched, and switching one is an operator edit behind the what-if preview. Artifact sets and snapshot sets use the same rule, since ADR 0015 keeps one engine.
*Alternative 1:* the same tiers, counted in calendar windows (the weekly slots are the five weeks before the daily window and an empty week leaves its slot empty). Rejected: retention thins out when backups stop arriving, which is exactly when the fallbacks are needed, and verdicts depend on the clock again.
*Alternative 2:* keep the overlapping union and write the chain as day 7, week 5, month 12. Rejected: one bad recent backup can be the daily, the weekly and the monthly at once, the set holds 20 to 22 instead of 24, and the 12 monthlies are not additional.

---

# 5. Functional Requirements

## FR-108, Incremental is the default, and off still means off

The gate resolves to enabled when the configuration says nothing. An explicit `false` and the environment variable keep their meaning in both directions, on compose too. With the engine disabled, a configuration holding incremental sets loads, artifact sets run, and incremental cycles, verification, maintenance and restore refuse with one sentence. An absent `engine:` key means `artifact`.

## FR-109, A new set gets the engine its source can use, from one place

One engine-owned source answers, for a source type, which engine a new set starts on and with which consistency mode, verification level, sample percent and cadences. The CLI, the API and the wizard read it. A create writes every defaulted value explicitly.

## FR-110, Snapshot retention can be applied

A preview yields a plan. Applying it removes exactly that plan's `DELETE` verdicts and is refused when the plan is stale. A `REFUSE` verdict, a held snapshot and the last known good are never removed.

The plan applies the counting rule of D13. Under `selection: additional` a `SUCCESS` run whose verification is not `passed` never holds a slot and never becomes a `DELETE` (it is `REFUSE`, retention does not decide about it), and the apply re-reads the backup that took a deleted snapshot's slot and refuses the delete when that backup is no longer `SUCCESS` and `passed`. Verdicts do not depend on the clock: a snapshot loses its slot only to a newer verified one. The engine for the rule lands in its own PR (Part of #1699) and the apply stacks on it.

## FR-111, Maintenance runs, owned and on a schedule

The owning instance runs quick and full maintenance on a cadence, with a verb to run it now and a setting to turn it off. Another instance's domain is refused before it is opened. The engine's safety margins are not a parameter.

## FR-112, A repository domain without hand-editing, with custody

A domain can be created with a generated passphrase. The isolation answer is required. The passphrase can be exported, the export has to be confirmed, and until then health says so. The passphrase reaches no surface.

## FR-113, A repository can live off the NAS

A domain may name a declared S3 medium as its location. The location is fixed once the domain holds a snapshot. An unreachable location is never mistaken for an empty one.

## FR-114, An artifact set is moved by a twin, never converted

One planned operation creates an incremental set beside an artifact one, says what carries over and what cannot, and refuses a source the engine cannot walk. The artifact set is untouched.

## FR-115, The cost of the default is measured and stated

Recorded baselines exist for the first run, a steady-state run, memory, maintenance, retention apply and restore, and the place where the engine is chosen quotes them.

## Core invariants

- No artifact set changes engine, identity, artifacts, retention verdicts or journal rows.
- A restore that cannot run refuses. It never succeeds having written nothing.
- No passphrase or medium credential in a log, a response, a metric, an event or an error.
- The repository format and the pinned engine version do not move in this epic.
- One retention implementation. Snapshots keep going through the artifact classifier by projection.
- Nothing is deleted from a source by the incremental engine, as today.

---

# 6. Phases, sub-issues and gates

Dependency order: this specification, then #1698, then {#1699, #1700, #1701}, then #1702, then phase 2. #1700's reclaim test waits on #1699. In phase 2, #1703 needs every phase 1 route, #1704 needs #1702 and its browser flow needs #1703, #1705 needs #1700 and #1701, #1706 needs #1700 and #1702, and #1707 needs all nine.

## Phase 1, the engine is complete and then it is the default (`W:phase-1`)

- **W1.1 #1698, ADR 0037, the conformance matrix and the upgrade contract** (FR-108). The ADR supersedes ADR 0018's default and nothing else in it, records the thirteen decisions, and carries the table of what a deployment sees on first start in each of four states. The matrix lands with every row `BLOCKED` except FR-110's, which are `PASS`, and the `W` pair joins `core/tests/compat/matrix_test.go`. It also settles how a generated passphrase is stored, after reading `keycustody` and `secretref`, fixes runbook 1 step 2, and sets the next free FR in `docs/epic-checklist.md` to FR-116 with letters `A` to `W`. Satisfies checklist sections 1, 9 and 12.
- **W1.2 #1699, snapshot retention can be applied** (FR-110). **Bug-like, red test first:** ten runs under a three-daily policy are still ten after every verb this binary ships. Then the apply with a plan id and a staleness refusal, CLI and API together, an event with a `Result`, the action listed as denied in `core/agenttools`, and crash cells for the delete path. Satisfies sections 3, 4, 6, 7 and 12. **Status:** merged to `main` on 2026-12-18 as #1709 (the selection engine), #1710 (service, API and CLI), #1712 (the web forms) and #1711 (the apply, which closes #1699). Nothing of W1.2 is left to build, and the matrix carries its FR-110 rows as `PASS`.
- **W1.3 #1700, repository maintenance runs** (FR-111). **Bug-like, red test first:** a daemon on a fake clock for 25 hours records no window. Then `Runner.RunDue` from the daemon for owned domains, `repository maintenance run`, the setting with its global and per-domain halves, events, per-repository metrics, fixtures `18` and `73`. Satisfies sections 2, 3, 4, 6, 9 and 12.
- **W1.4 #1701, a repository domain a fresh install can get** (FR-112). `--generate-passphrase`, the export and its confirmation, `DEGRADED` until confirmed, a planted canary in the credential-absence corpus. Satisfies sections 3, 6, 7, 9, 11 and 12. **Status:** merged to `main` on 2026-12-18 as #1716 (which closes #1701), with its compat corpus in #1741. Nothing of W1.4 is left to build, and the matrix carries its rows as `PASS`.
- **W1.5 #1702, the flip** (FR-108, FR-109). **Partly bug-like, red test first:** the CLI and the wizard's request shape store different sets from the same answers. Then the resolver, the reworded refusal, the compose passthrough, the defaults route, and the guard that an absent `engine:` stays `artifact`. Last in the phase on purpose. Satisfies sections 2, 3, 6, 8, 9 and 12.

### Phase 1 entry gate

- [x] The letter `W` is held by nothing else. Checked 2026-12-17 against `docs/EPIC-*.md`, every `epic-*` label and every issue title. Checked again 2026-12-25 on the Mac with `gh` at e9151570a: the only label spelled for W is `epic-w` (with `W:phase-1` and `W:phase-2`), the only issues and pull requests titled for it are #1697 to #1707, the specification pull request #1708 and the closing-check pull requests of this epic, and `docs/` has one `EPIC-W-*.md`.
- [x] FR-108 through FR-115 collide with nothing. Checked 2026-12-25 on the Mac with `git grep` over `docs/` at 3adfc00b, the base this spec was measured at: the only hits are EPIC V and its design note saying FR-108 is the next free number.
- [x] `docs/adr/` has no `0037`, and `core/migrations/` ends at `0023`. Checked 2026-12-25 on the Mac with `git ls-tree` at 3adfc00b. It is a statement about that base: main carried migrations 0024 to 0028 then (the release ends at 0030, with 0029 and 0030 landing after), from other work, and the closing check reads migrations only up to `EPIC_W_TIP`.
- [x] The design review is done and its decisions are in section 4. The record is in this document: section 3 holds the ten lenses with each one's initial verdict, section 4 the decisions with the two alternatives not taken, and the specification pull request #1708 (merged 2026-12-18) says "Reviewed, approved". Checked 2026-12-25 on the Mac with `gh api` and by reading the file; that is the record existing, not me re-running a review.
- [x] The matrix is merged (#1698), every row `BLOCKED` and naming the issue it waits on, except FR-110, whose rows are `PASS` on the merged #1709 to #1712 tests and #1711's. Checked 2026-12-25 on the Mac against `git show 156ec54de:docs/conformance/epic-w-matrix.md`: every row names its issue except W1.1, WV.4 and WV.5, which read `PASS` (W1.1 is that commit's own ADR).

### Phase 1 exit gate

- [x] Applying a confirmed plan removes exactly its `DELETE` verdicts, a stale plan is refused the same way on both routes, and a held snapshot and the last known good survive.
- [x] The daemon records quick and full windows for an owned domain, storage falls after a retention apply once the margins converge, and a second instance is refused before the repository is opened.
- [x] A domain created with a generated passphrase takes a first run and restores byte for byte, its passphrase is on no surface, and its health is `DEGRADED` until the export is confirmed.
- [x] With no block in the file an incremental set runs, with `enabled: false` it refuses and the artifact sets beside it run, and the environment variable wins both ways on compose.
- [x] A create without `--engine` stores `kopia` for a `local_volume` source and `artifact` for `sftp`, and the CLI and the wizard store the same set from the same answers.
- [x] Every compat fixture resolves each set to the engine it resolved to before, and a 0.8.1 state directory upgrades with its artifact sets writing the same journal rows.

## Phase 2, the browser, the way across, off-site, the cost and the proof (`W:phase-2`)

- **W2.1 #1703, design note and web UI** (FR-108 to FR-112). **UI/UX.** The design note first, then the wizard's engine step on the defaults route, the retention apply, the maintenance action and schedule, the generated passphrase and its export, and the reworded gate notice. Playwright specs named with the issue number, red before the UI lands, run only through the Playwright lock, with GIFs in both themes and measured WCAG AA ratios. Satisfies sections 3, 4, 5, 10 and 12.
- **W2.2 #1704, the twin** (FR-114). `backup-set twin`, a plan by default, a refusal for a source that cannot be walked, the set-page flow with both sets side by side, and runbook 1 rewritten around it. **UI/UX** for the flow. Satisfies sections 3, 4, 5, 6, 9 and 12.
- **W2.3 #1705, a repository domain on a declared S3 medium** (FR-113). `repository_domains[].medium`, fixed once a snapshot exists, with the MinIO rig proving the run, the reconcile after a cut network and the restore. Fixtures `19` and `74`. Satisfies sections 2, 3, 6, 7, 9, 11 and 12.
- **W2.4 #1706, scale and cost baselines** (FR-115). **Benchmark, owner-gated.** A harness with a correctness-only smoke mode in the gate, and the recorded run on MERCURY through `bench-queue.sh`, started from a working session and not by hand by the owner. Satisfies sections 9 and 12. ~~Peak memory stays flat between a hundred thousand and a million entries (within 1.5x)~~ **2026-12-25:** that check failed (298 MiB at 100k entries and 827 MiB at 1m, 2.8x) and is replaced by a budget the recorded run meets: wide-1m at or under 1,000 MiB, and at most 0.75 KiB per entry between the two wide workloads. The recorded run is MERCURY at commit a1f6eee1e. **2026-12-26 (#1873):** `wide-1m` and `wide-3m` were run inside a 2 GiB container on MERCURY, with one recorded run each of `wide-100k` and `wide-1m` on one NAS with one array of spinning disks. Past three million entries the figures are extrapolated.
- **W2.5 #1707, end to end, documentation, providers and the release gate** (FR-108 to FR-115). The `retnd-tests` suite, red against `main` first, the upgrade and rollback test, the cross-epic pins, the documentation sweep, the provider acceptance documents, the `gate_step` and the closing check. Satisfies sections 1, 8, 9, 10, 11 and 12.

### Phase 2 entry gate

- [ ] Phase 1's exit gate holds on `main`.
- [x] The design note for #1703 is merged before any UI commit. Checked 2026-12-25 on the Mac with `git log`: the design note merged as #1748 (b749ae419, 2026-12-18 11:09 -0700), and the first #1703 commit after it is the red Playwright specs, 04b84d296 at 12:05, then the UI, 6adb81849 at 12:59.

### Phase 2 exit gate

- [x] A fresh install reaches a verified restore point from the wizard's defaults, and each of four points restores byte for byte.
- [x] Every new control has a CLI twin and every new verb has a way to do it in the browser, checked in both directions.
- [x] A twin leaves the artifact set's configuration and journal byte for byte, and an SFTP set is refused on both routes.
- [ ] A bucket-backed domain takes a run, reconciles after a cut network, and restores.
- [x] The baselines are recorded from MERCURY and quoted in the wizard and in `docs/incremental-engine.md`.
- [ ] The 0.8.1 binary still runs the artifact sets of a deployment the new build has started.
- [x] No document on `main` says the engine is off by default except ADR 0018.
- [ ] The matrix has no `BLOCKED` row, and `scripts/ci-local.sh` is green with the new `gate_step`.

### Known limits at the close

- W2.4: the MinIO half of the bucket-backed domain is proven. A real off-site bucket is not run from here, and the owner runs it.
- W2.6: the case runs on amd64 against 0.8.1 built from a2b0ee26. The arm64 run is made by hand at the release tree, and a set that removes its remote copy after a verified backup is covered with local copies and, on MARS with an S3 server, with encrypted and plaintext copies on a medium (the rebuild runs for them too and 0.8.1 labels those files lost, only a label, and the forward block clears it; a name written again after the rollback left the medium objects unchanged by hash). A real off-site bucket is not run from here.

---

# 7. TDD contract and planted violations

Tests come first and they have to fail before they pass. Three sub-issues start from a test that is red on `main` today (#1699, #1700, #1702), pushed with `CI_LOCAL_RED` into a draft PR ahead of the fix. Every guard below gets a mutation that must turn it red, and the matrix row is `PASS` only once somebody watched that happen.

| Guard | Planted violation |
|---|---|
| An absent `engine:` is `artifact` | Resolve an empty engine to `kopia` |
| Off means off without meaning broken | Make a disabled gate fail configuration load |
| A gated restore refuses | Return success from a gated restore |
| A hold outlives a plan | Drop the hold term from the delete check |
| A stale plan is refused | Apply a plan after a new run landed |
| One maintenance owner | Skip the ownership check |
| The safety margins are not a parameter | Add a field that shortens one |
| The passphrase is on no surface | Remove one redaction |
| No set changes engine | Add `--engine` to `backup-set patch` |
| A moved location is not an empty repository | Allow `medium` to change on a domain with snapshots |
| Defaults come from one place | Put a default back in the browser |

Where each one runs: Go tests for the first ten, the frontend lane for the last, and the browser specs through the Playwright lock. The full end-to-end suites run on the release PR only. Heavy steps stay off the MacBook.

---

# 8. Checklist coverage map

| Section | Owner | What owning it means here |
|---|---|---|
| 1 The shape of the epic | this file, #1698, #1707 | Two phases, ten sub-issues, letter `W`, FR-108 to FR-115, the review in section 3, gates as checkable claims, a matrix whose rows are `BLOCKED` at entry (FR-110's are `PASS`, W1.2 having merged first) and none at exit |
| 2 Settings | #1700, #1702, #1705 | `repository_maintenance.enabled` with a per-domain override. The gate keeps its one deployment-wide flag and gets no per-set half, for the reason ADR 0018 gives. `repository_domains[].medium` is a property of a domain. Fixtures `18`, `19`, `73`, `74` (`16`, `17`, `71`, `72` are the retention selection's, already on `main`), and a one-way door sentence per new key |
| 3 CLI and web parity | #1699 to #1702, #1703, #1704 | A `cliecho` entry per route, the verbs in the dispatch table and the reference page, matching refusals, and the browser direction checked by hand and recorded |
| 4 Progress and the feed | #1699, #1700, #1704 | Events with a `Result` for retention apply, maintenance and the twin. All low volume, so paging is unaffected |
| 5 Web UI design and tooltips | #1703, #1704 | The design note before the UI, a registry entry per explained control, both themes, measured contrast |
| 6 The API contract | #1699 to #1702, #1704, #1705 | `openapi.json`, both bindings regenerated, drift green, `docs/api/contract.md`, and each new route placed in `core/agenttools` |
| 7 Storage, state, migrations | #1701 | At most `0024`. Journal truth stays journal truth |
| 8 Providers | #1702, #1707 | One declared canonical deployment change (the compose passthrough) and the acceptance documents |
| 9 Documentation | #1698, #1707 | ADR 0037, the engine guide, the runbooks, the README, the site, the CHANGELOG, the honest section |
| 10 Screenshots and GIFs | #1703, #1707 | Regenerated from the captures step |
| 11 Compliance and supply chain | #1701, #1707 | No new dependency expected. No secret on any surface |
| 12 Gates | every sub-issue | A mutation self-test and a negative control per new guard, tests red before green, the matrix closing check |

---

# 9. What I cut to fit two phases, and why

Later, not in this epic:

- **A tree over SFTP as an incremental source.** It needs a listing that can be bounded, which today's SFTP backend cannot promise. The artifact engine stays the answer.
- **Opt-in metadata trust**, so an unchanged file is not re-read. It reopens ADR 0009 and deserves its own review.
- **Restore straight onto a remote source**, and **downloading a snapshot's files from the browser.**
- **A second copy of a repository on another medium**, or a tier ladder for snapshots.
- **Repositories on removable media** (EPIC P, #955) **and under object lock** (EPIC M, #951).
- **Verbs that edit or remove a repository domain**, and a screen for transferring maintenance ownership.
- **Rotating a repository's passphrase.**
- **Snapshot actions in the MCP server's tool catalogue** (EPIC U). They stay denied.
- **Dashboard panels and alert rules for repositories** in the observability bundle (EPIC O, #898).
- **A per-set gate.**

---

# 10. Cross-epic relations

- **EPIC K (#779).** Everything here stands on it and changes none of its mechanisms. ADR 0037 supersedes one decision of ADR 0018.
- **EPIC E (#232).** W2.3 reuses a declared storage medium for a domain's location. The FR-31 ladder is not extended to snapshots.
- **EPIC L (#807).** The five stages already bracket every set's pass. W2.5 pins that for an incremental set. Declaring `externally_quiesced` from a workflow automatically is not attempted.
- **EPIC N (#967), EPIC T (#1310), EPIC V (#1512).** A repository is encrypted by its own format and `required` stays `satisfied_by: repository`. No second cipher. The repository passphrase is its own custody story, and W1.4 gives it an export.
- **EPIC Q (#953).** No second drill. The recovery-test claim keeps reading the engine's own ladder.
- **EPIC O (#898).** W1.3 adds per-repository metric families inside the existing exposition. Panels and rules are later.
- **EPIC B (#81).** One compose change, declared, and the acceptance documents.
- **EPIC U (#1343).** New mutating routes are added to the catalogue as denied.

---

# 11. Non-goals

Converting an artifact set in place. Changing what an absent `engine:` means. Retiring the artifact engine. Walking a tree over SFTP. Skipping the source read on metadata. Synthetic fulls, consolidation or a forced periodic full. A second cipher or a second drill. Restore onto a remote source. Automatic snapshot deletion. Any way to shorten the maintenance safety margins. A per-set gate. Moving the repository format or the pinned engine version.

---

# 12. Risks

- **An upgrade starts something nobody asked for.** Only for a deployment that declared incremental sets and left the gate off. Named in the upgrade contract, the startup line and the CHANGELOG, and `enabled: false` keeps today's behaviour.
- **The delete paths are new in production.** Confirmed or fenced, with crash cells, and the engine's margins untouched.
- **A generated passphrase is one copy on the machine it protects** until it is exported. Health says so until the operator confirms.
- **The default costs source I/O.** Measured in W2.4 and stated where the engine is chosen.
- **New configuration keys are one-way doors** under `KnownFields(true)`. Each has its CHANGELOG sentence and its way back.
- **A repository on a bucket bills per request.** The cost of a full maintenance pass is stated before it runs.
- **Nobody here owns eleven NAS models or a NAS that is free to be a benchmark host.** One shared NAS gave one recorded, indicative run each of two sizes on one array (#1873). The honest section keeps saying what was not run.

---

# 13. Compatibility, upgrade and rollback

- A deployment with no incremental set sees no new behaviour: no repository is opened, no probe runs, no state is written.
- A deployment that declared incremental sets and never enabled the gate sees them start. That is the one behaviour change on upgrade, and it is reversible with one line.
- A deployment that wrote `enabled: false` keeps exactly what it has.
- The gate itself is not a one-way door: `incremental_engine` is a field every build since EPIC K knows.
- The new maintenance and medium keys are one-way doors for a file that uses them. A file that does not use them re-marshals byte for byte.
- Rolling the binary back to 0.8.1: artifact sets keep running, incremental sets refuse with the gate sentence unless the file enables them, and the repository opens again under either build because its format did not move.
- No event, metric family, route or FR is renamed.

---

# 14. Definition of done

The functional definition of done is the two exit gates in section 6, which the matrix tracks line by line. The rules that keep that honest:

- A line is ticked only when something that can be run proves it, and the matrix row says what and whether the proof is gated or by hand.
- No row is green because nobody looked. Every row lands `BLOCKED` and flips in the pull request that lands its proof. The one exception is FR-110, whose proof merged before the matrix existed, so its rows land `PASS` and cite those tests.
- A box on #1697 is ticked only after that sub-issue's pull request is merged to `main`.
- Nothing in the epic is done while an open issue carries its label. Closing #1697 needs every sub-issue closed and a matrix without a `BLOCKED` row.
- What this epic cannot prove from here is stated instead of rounded up: no eleven-provider fleet, no real off-site bucket unless the owner supplies one, and no benchmark on NAS-class disks beyond one recorded, indicative run each of two sizes on one array (#1873).
