# Incremental-engine runbooks

Six procedures for the incremental engine: putting a source on it,
recovering a repository that will not open or has lost content,
recovering a credential, dealing with the engine having been turned off on
purpose, bringing a rebuilt machine back onto a repository it didn't write,
and upgrading from 0.8.1 and rolling back again.

The engine itself — what it does, what it measures, what it promises — is
[`docs/incremental-engine.md`](incremental-engine.md). The artifact
pipeline's own 3am document, the one about a backup that did not arrive,
is [`docs/recovery.md`](recovery.md) and is unaffected by anything here.

- [Runbook 1: moving a source onto the incremental engine](#runbook-1-moving-a-source-onto-the-incremental-engine)
- [Runbook 2: a repository that will not open, or has lost content](#runbook-2-a-repository-that-will-not-open-or-has-lost-content)
- [Runbook 3: credential recovery](#runbook-3-credential-recovery)
- [Runbook 4: the engine was turned off on purpose, and something is refusing](#runbook-4-the-engine-was-turned-off-on-purpose-and-something-is-refusing)
- [Runbook 5: a rebuilt machine with only the backup root and the passphrase](#runbook-5-a-rebuilt-machine-with-only-the-backup-root-and-the-passphrase)
- [Runbook 6: upgrading from 0.8.1, and rolling back](#runbook-6-upgrading-from-081-and-rolling-back)

---

## Runbook 1: moving a source onto the incremental engine

### The one thing to read before anything else

**retnd never converts an `artifact` backup set into a `kopia` one.**
Not on upgrade, not on a configuration reload, not when the incremental
engine is enabled, not as a convenience, and there is no flag that asks
it to. An existing artifact set keeps its engine, its artifacts, its
retention verdicts and its journal rows forever.

There are three reasons, and each of them on its own is sufficient:

1. **The two engines identify what they store in incompatible ways.** An
   artifact is identified by backup set plus remote basename; a snapshot
   is identified by the set's `uuid` lineage plus an opaque manifest id.
   A set that changed engine in place would abandon everything it had
   already stored under an identity nothing would ever look for again.
2. **They read different sources.** The artifact engine discovers
   finished files a producer wrote. The incremental engine walks a tree.
   The same `remote_path` does not necessarily mean the same thing to
   both.
3. **A conversion would be a migration of somebody's only copy,
   performed by a process nobody was watching.** If it went wrong it
   would go wrong at the one moment nobody is looking: on a restart, on
   an upgrade, at 4am.

So moving a source onto the incremental engine is **a new backup set
that you create, running beside the old one until you are satisfied**.
`retnd backup-set twin` is that operation as one planned step: it
prints what the new set would carry over and what it cannot, and with
`--apply` it creates it. The artifact set's configuration and its
journal rows are not touched, and the same thing is on the set page in
the web interface. The procedure below is the whole of it, and every step
of it is reversible until the last one.

### Step 0: check the source can be snapshotted at all

An incremental set's source must be a backend whose directory listing
this process can bound: **`local_volume` or `s3`**. `sftp` cannot be, and
`retnd backup-set twin` refuses it, on the command line and on
`POST /api/v1/backup-sets/{source}/{set}/twin`, with the same sentence and
the same exit code (1), before anything is written:

```text
retnd: service: a twin needs a source the incremental engine can walk: backend: this backend cannot list a directory in bounded memory: "sftp". Back this source up from an explicit path list instead. Mount the tree on this machine (NFS, SMB or a bind mount into the container) and point a new set at the mount, or keep the artifact engine, which is the right engine for a source reached over SSH
```

If the source is a directory tree on another machine reached over SSH,
**stop here**: that is the artifact engine's job, and it is what the
existing set is already doing correctly. Mount the tree locally (NFS,
SMB, a bind mount into the container) if you want it snapshotted, and
create a new set on the mount with `backup-set create`, not a twin.

### Step 1: check the gate is not off

The incremental engine is on unless somebody turned it off, so there is
nothing to switch on here. What there is to do is make sure nothing in the
deployment has: an `incremental_engine: { enabled: false }` block in
`config.yaml`, or `RETND_INCREMENTAL_ENGINE=0` in the environment of the
engine's process. The variable overrides the file in both directions, so
`RETND_INCREMENTAL_ENGINE=1` turns it on whatever the file says. On the
standard container deployment `container/compose.yaml` passes it through to
the engine by name, so `container/.env` is a place to set it. See
[`docs/deployment.md`](deployment.md#the-incremental-engines-gate-and-where-to-set-it-in-a-container-deployment),
and [runbook 4](#runbook-4-the-engine-was-turned-off-on-purpose-and-something-is-refusing)
for telling which of the two did it and for turning it back on.

With the gate off, the twin in step 4 is refused with
`INCREMENTAL_ENGINE_DISABLED`, on the plan as well as on `--apply`.

### Step 2 — declare a repository domain, and back its passphrase up out of band

**`retnd repository create` declares the domain for you.** `POST /repositories`
and the web interface's *Define a repository domain* screen do the same:
each writes the `repository_domains:` entry below to `config.yaml`
atomically and reloads the deployment, and none of them creates a store
or resolves the passphrase, because the repository is realized by the
first run that stores a snapshot in it. Either let it generate the
passphrase (`--generate-passphrase` instead of `--passphrase-file`, which keeps a
0600 file beside `config.yaml` and holds the domain at `DEGRADED` until you have
exported it with `retnd repository passphrase export <domain> --to <file>`,
kept it off this machine and run `retnd repository passphrase confirm-export
<domain>`), or prepare the passphrase file described further down and then:

```bash
retnd repository create production --isolation shared \
  --passphrase-file /etc/retnd/secrets/production.passphrase
```

`--passphrase-env NAME` and `--passphrase-command` (once per word of the
command) take the other two sources. To keep the repository in an s3 bucket
instead of under the backup root, add `--medium <id>` for a declared s3
storage medium (the *Stored in* select on the same screen); that location
is fixed once the domain holds a snapshot. The entry it writes is the same one
you could type into `config.yaml` by hand:

```yaml
repository_domains:
  - id: production
    description: Snapshots of the production upload tree
    isolation: shared
    passphrase:
      file: /etc/retnd/secrets/production.passphrase
```

- `isolation` is required and has no default. `shared` means every set in
  this domain shares one encryption key, one credential, one
  deduplication span, one maintenance owner and one corruption fate —
  which is where the storage saving comes from. `isolated` means it does
  not share, and forgoes that saving.
- `passphrase` is a **reference**: `file`, `env` or `command`. There is
  no field to paste a passphrase into.

Then, before the first run:

> **Copy the passphrase somewhere that is not this machine and is not
> inside the repository it unlocks.** A repository this product creates is
> always encrypted, and the passphrase is the only thing that opens it.
> Lose it and every snapshot in that domain is unrecoverable ciphertext —
> there is no escrow, no recovery key, no vendor with a copy, and no
> support procedure that gets it back. A password manager entry, a sealed
> envelope, your organisation's secrets manager: anything, as long as it
> survives the loss of the NAS.

Generate one that is worth protecting:

```bash
umask 077
head -c 32 /dev/urandom | base64 > /etc/retnd/secrets/production.passphrase
chmod 600 /etc/retnd/secrets/production.passphrase
```

If this deployment sets `key_encryption`, note that it protects secret
material **this manager writes** (an imported SSH key), not a passphrase
file you placed yourself — that file's protection is its filesystem
permissions and where you put it.

### Step 3 — have the serving process read the new configuration

`retnd repository create` reloads the deployment it wrote to, so after it
you can go straight to the check below. There is no config watcher and no
SIGHUP reload in this build, though, so a change you make in
`config.yaml` by hand is read when a process **starts**. So
either make the edits while nothing is serving the deployment, or restart
the engine afterwards:

```bash
docker compose -p retnd ... restart retnd
```

Then confirm the domain is declared and see what the repository probe
says about it. A domain nothing has ever written to reports `FAILING`
with `reachable: false`, and that is the correct answer before the first
run: nothing has been created there, deliberately.

```bash
retnd repository health
```

### Step 4: plan the twin, then create it

A plan is the default and writes nothing. Name the set to twin and the
repository domain from step 2:

```bash
retnd backup-set twin production/uploads --repository-domain production
```

```text
twin plan for production/uploads: production/uploads-incremental in repository domain production
carries over:
  source: /srv/uploads on this machine, walked as a tree rather than watched for finished files
  schedule: every 6h0m0s, this set's own poll_interval
  retention: this set's own override, as written
cannot carry over:
  include: the patterns *.dump pick finished files by name, and the incremental engine reads the whole tree
  completion: the "rename" strategy recognises a finished file, and the incremental engine has no finished file to recognise
  validation: validation runs against a local copy of one file, and the incremental engine makes none; verification_level covers it
  local_path: /backups/uploads holds the artifact set's copies and stays with it
  overrides: an assurance or retained-copy encryption override on the old set is not copied; the twin starts on the deployment's policy, and backup-set assurance sets its own
  delete_from_source: production/uploads deletes each file it has copied from /srv/uploads, and the twin never deletes anything, so while both run the twin only snapshots what the old set has not removed yet. Turn the old set read-only first (backup-set read-only production/uploads on) if the twin should see every file; once the old set is retired, nothing removes them
first run: the first run reads all of /srv/uploads and stores a full copy of it in repository domain production, because a new lineage has nothing to reuse; every later run reads the whole tree again and stores only what changed, and it needs about 250 MiB of memory plus 0.7 KiB for every file and directory in the tree. The 41 artifacts the old set holds stay where they are, so storage holds both until you retire the old set
nothing was written; run again with --apply to create production/uploads-incremental
```

What carries over is the source, the schedule (the set's own
`poll_interval`, or the deployment's when it has none), a retention
override and the workflow hooks and environment. What cannot is
`include`, `completion` and `validation`, which the incremental engine
refuses, and `local_path`; one `overrides` line says that an assurance or
retained-copy encryption override on the old set is not copied, so the twin
starts on the deployment's policy and you set its own if you want one. `--name` picks the twin's name (the default is the old name
followed by `-incremental`). `--json` prints the API's `BackupSetTwin`
object.

Two things change while both sets run, and the plan says both. The
workflow hooks run around each set's own pass, so a hook that dumps a
database runs twice a cycle. And an artifact set that is not read-only
deletes each file it has copied from the source the twin reads, so the twin
only ever snapshots what the old set has not removed yet. The twin never
deletes anything itself. If it should see every file, turn the old set
read-only first:

```bash
retnd backup-set read-only production/uploads on
```

Once the old set is retired, nothing removes those files from the source
any more, so whatever writes them needs to clean up after itself or the
tree keeps growing.

When the plan reads right, run it again with `--apply`:

```bash
retnd backup-set twin production/uploads --repository-domain production --apply
```

That creates the new set, enabled, with a freshly minted `uuid` and the
verification defaults any new incremental set gets (`content_sample` at 5
percent, a full read every 7 days, a restore drill every 30), beside the old
one. The old set's configuration entry and its journal rows are exactly
what they were: the twin writes nothing to either, and a test hashes both
before and after. It is a new lineage, so history does not migrate, and
the first run stores a full copy.

#### The same in the web interface

An artifact set's page has a **Twin as incremental** button (an incremental
set does not, because it has nothing to twin). It opens a page that asks for
the repository domain, with no default and nothing preselected, and an optional
name, and shows the command that does the same from a terminal under the
fields. **Show plan** prints exactly what `retnd backup-set twin` prints, as
lists: what carries over, what cannot, the `delete_from_source` line in its own
warning box (it names `backup-set read-only <id> on`), the workflow line that
says the hooks run twice a cycle, and the first run's cost. It writes nothing,
and it says so. A source that cannot be walked (SFTP) is refused there with the
sentence from step 0, word for word, and the page offers no create.

**Create twin** asks for confirmation. When the old set is not read-only the
confirmation is drawn in the destructive style, repeats the warning, and stays
off until you tick that you understand the old set keeps deleting from its
source while both run; a read-only old set gets a plain confirmation. The
create sends `--apply`'s request and the page then shows the new set (a link,
its `uuid`), says the old set was not touched, and puts both sets' last runs
side by side (engine, state, last run, newest known good) with **Read both
again**, so "run both until you believe it" is something you can look at. Retiring
the old set is still step 7: the existing disable and remove on its own page.

Things that will refuse you, on purpose:

| Refusal | Why |
| --- | --- |
| a source reached over SSH | the engine cannot walk it in bounded memory (step 0) |
| no `--repository-domain`, or one nothing declares | where a set's snapshots live is a decision nobody can make for it, and it has no default |
| a set that is already incremental | a twin is how an artifact set gets one |
| a `--name` that is already a set | the twin is a new set |
| the gate off | `INCREMENTAL_ENGINE_DISABLED` (step 1) |
| `--engine` on `backup-set patch` | there is no such flag. The engine is chosen once, and a write that would change the engine of a set that exists is refused |

To set up a source the twin cannot read yet, or one with a different
shape (a mount of the tree an SFTP set pulls from, say), create the set
by hand instead:

```bash
retnd backup-set create production/uploads-tree \
  --engine kopia \
  --repository-domain production \
  --remote-type local --remote-path /mnt/uploads \
  --source-consistency externally_quiesced \
  --verification-level content_sample --verification-sample-percent 10 \
  --verification-full-every 720h
```

The create proves the source before it writes anything and is refused
when it cannot. Pick `--source-consistency` honestly. `live_best_effort`
is the default and the weakest claim; `externally_quiesced` says you stop
the writers for the run; `external_snapshot` says the path is a frozen
image. The stronger two are worth declaring precisely because a run that
observes the source moving then reports it **against** your claim, which
is how a quiesce hook that stopped the wrong container gets found.

### Step 5 — first run, and where the bytes go

```bash
retnd fetch --backup-set production/uploads-incremental
```

The first run that needs one **creates** the repository, at the location
derived from the declared domain, and only if the catalog holds no
snapshot this set ever committed. (Not "open failed with not-found, so
create one": an unmounted or sleeping share presents identically, and
creating a repository there would hand the set a fresh empty one on the
wrong filesystem, silently, until somebody needed a restore.)

It lands here:

```text
<backup_root>/.retnd/repositories/production/   the repository's blobs
<backup_root>/.retnd/state/                     connection config, caches, maintenance ownership
```

**Exclude `.retnd` from anything that walks the backup root** — an SMB
share, a virus scanner, a backup of the backup. Artifact management
already treats that path as reserved and will not enter it.

### Step 6 — prove it before you trust it

```bash
retnd snapshot list production/uploads-incremental
retnd snapshot show production/uploads-incremental <run-id>
retnd repository health
retnd snapshot verify production/uploads-incremental --level content_full
```

What to look at, and what a good answer looks like:

- the run's phase is `SUCCESS`. Nothing else is a restore point — a
  committed manifest is not success.
- `source_complete` is true. Null means nobody recorded a verdict, which
  is not the same claim as "the pass was incomplete", and neither is a
  restore point.
- the five numbers make sense: `logical_bytes` is the size of the tree,
  `repository_bytes_written` is what actually grew the store. On a
  **second** run over an unchanged tree, `entries_scanned` should be
  roughly what it was — every run walks the whole tree — while
  `repository_bytes_written` collapses and `content_reused_bytes` takes
  up the slack. That contrast is the proof that the engine is storing
  incrementally rather than copying the source again.
- `not measured` anywhere is a counter nobody took, never a zero.

Then do the thing that actually matters, from a directory you can throw
away:

```bash
retnd snapshot restore production/uploads-incremental --to /var/tmp/restore-drill
diff -r /var/tmp/restore-drill /srv/uploads | head
```

`--conflict` defaults to `refuse`, so the restore stops rather than
replacing anything already at the destination.

### Step 7 — run both sets until you believe it, then retire the old one

The twin page's side-by-side card (step 4, in the web interface) reads both
sets' last runs while you wait. Keep the artifact set running for at least one full retention window, so
there is a period where both mechanisms hold the same data. That holds
only if the old set is read-only (step 4): one that deletes from its source
takes each file away before the twin's pass sees it. When you are
satisfied:

```bash
retnd backup-set enabled production/uploads off     # stops the scheduler offering it; a pass inside it finishes
# ... leave it off for as long as you want the artifacts retained ...
retnd backup-set remove production/uploads          # configuration only
```

`remove` is configuration only. The artifacts it collected **stay on
storage and stay listed by `retnd artifacts`**, and creating the set
again with the same source and name takes them back. Until you prune
them, nothing has been given up.

### Rolling back

Before step 7, rollback is: `backup-set enabled <incremental-set> off`,
or turn the gate off entirely
(`RETND_INCREMENTAL_ENGINE=0`/`enabled: false`), which leaves the
artifact set backing up exactly as before. A configuration holding
incremental sets still loads with the gate off; only the incremental
sets report the refusal.

After step 7, rollback is re-creating the artifact set with the same
source and name, which takes its retained artifacts back.

---

## Runbook 2: a repository that will not open, or has lost content

### First: do not write to it, and do not reach for vendor tooling

Two instincts to resist.

**Do not run the vendor's CLI against the repository.** This product's
repository is a normal kopia repository, so somebody's own `kopia`
binary will happily open it — and a maintenance or `snapshot delete` run
from outside this deployment is a write nothing here fenced, against a
store this deployment's ownership record says it owns. That is how a
repository loses content it still references. An unknown snapshot
appearing in the repository is quarantined by this product, never
deleted, precisely because it cannot tell an operator's own vendor-tool
use from a co-tenant set from a crashed run.

**Do not "just let it re-create".** A repository is created only on a run
whose set has no committed snapshot in the catalog. If a mount is missing
and you delete the catalog to unstick it, you have converted a
recoverable mount problem into a fresh empty repository on the wrong
filesystem.

Take the pressure off first:

```bash
retnd backup-set enabled <source>/<set> off      # for every set in the affected domain
```

### Step 1 — get the precise condition, not "it's broken"

```bash
retnd repository health
```

Every probe is reported separately because the remedies are different.
Read the row, not the colour:

| What health says | What it means | What to do |
| --- | --- | --- |
| `reachable: false` | the storage could not be contacted at all | it is a mount, a path or a network. Nothing is wrong with the repository. Fix the mount and re-run health |
| `reachable: true`, `readable: false` | the storage answered and this deployment could not read the repository's own format metadata | **this is the shape an empty or wrongly-mounted location presents.** Check you are looking at the right filesystem before anything else. The report says so explicitly when it holds no repository: *the storage answered and holds no repository, which is what an empty or wrongly-mounted location looks like; nothing has been created here, deliberately* |
| `reachable: true`, `readable: true`, `credentials_valid: false` | the format blob was read and the key was refused | a rotated or mis-referenced secret. [Runbook 3](#runbook-3-credential-recovery) |
| `writable: false`, everything else true | this deployment cannot write there | a permission or a full filesystem. The probe writes in the reserved namespace and removes it again; it never infers writability from a read |
| `clock_sane: false`, negative `clock_skew_seconds` | this machine's clock is behind the newest timestamp already stored | **fix the clock before the next run.** New snapshots would be dated before older ones and retention would bucket them into the wrong periods |
| `DEGRADED` with `maintenance: overdue` | storage freed by deleted snapshots is still occupied | no restore point is affected. It is a schedule problem |
| `last verified` failed | at least one restore point could not be proven readable | continue below |

`FAILING` is reserved for a repository that cannot take a backup at all.
Overdue maintenance, a drifted clock and a failed verification are
`DEGRADED`: they need attention, not panic.

### Step 2 — find out what is actually damaged

```bash
retnd snapshot list <source>/<set>
```

Phases tell you where the damage is:

- **`LOST`** — the catalog names a manifest the repository does not have,
  on a run that had already reached `SUCCESS`. That is content gone, and
  it is the row to take seriously.
- **`FAILED` carrying a snapshot id** — a run whose source scan came back
  incomplete holds a well-formed manifest of a tree with a hole in it. It
  is kept, attributed and visible rather than deleted, because deleting
  it would destroy the only copy of what it does hold.
- **`QUARANTINED`** — a snapshot in the repository this deployment cannot
  attribute. Nothing deletes it.

One rule matters more than any row: **a pass that cannot read the
repository decides nothing.** An unreachable repository presents exactly
like one that has lost every snapshot in it, so this product refuses to
conclude anything from half the evidence. If every row went `LOST` at
once, suspect the mount, not the data.

Then prove what is left, deepest check first, on the snapshot you would
actually restore from:

```bash
retnd snapshot verify <source>/<set> --level content_full
```

It exits non-zero when it finds damage. A structural pass proves the
manifest and the structure resolve; only a content pass reads the bytes.

### Step 3 — protect what is still good, before anything else touches it

```bash
retnd snapshot hold <source>/<set> --reason "repository damage, incident <n>: do not let retention take this"
```

A hold stops retention deleting that snapshot whatever the tier chain
says, until somebody releases it. Place one on the newest snapshot that
verified, and on anything an investigation will want. `--reason` is
required and it is not bureaucracy: a hold nobody explained is one nobody
dares release, which makes it permanent by accident.

Check what is already held, and what retention currently thinks:

```bash
retnd snapshot holds <source>/<set>
retnd snapshot retention <source>/<set>      # a preview; it deletes nothing
```

A `REFUSE` verdict is the one to read: it means the snapshot was a delete
candidate and something stopped it, and it names what. Note that the
retention preview **opens the repository** before it decides anything, so
it fails outright against a repository that will not open — use
`repository health` for that condition, which names it precisely and
opens nothing.

### Step 4 — get the data out

This verb is for a backup set on the incremental engine only, and it is one of three
commands that sound alike. `retnd recover` reads a retained **artifact** (an artifact-engine
set), and `retnd restore` asks a provider to thaw an archived object. Pointing `recover`
at a `kopia` set refuses with a sentence naming this command, so you cannot get the wrong
one by accident... The three are side by side in [recovery.md](recovery.md#three-verbs-that-sound-alike-side-by-side).
This product recovers and exports the retained artifact; restoring it into an application
remains the operator's responsibility, and a restored tree is no different: it is files on a
disk, and putting them back where an application expects them is yours.

For the recovery-test claim, an incremental set does not get a second drill from the new
assurance machinery. Its existing achieved verification level, including the
`restore_drill` rung, is read as the claim, so there is one vocabulary and one producer
for the set.

```bash
retnd snapshot restore <source>/<set> --to /var/restore --conflict refuse
```

- Without `--snapshot` it restores the set's last known good snapshot,
  which is the only snapshot this product advertises as a restore point.
- `--snapshot` takes the **manifest** id, not a run id, on purpose: the
  repository decides whether the id names anything. That is what keeps a
  restore working when the journal has lost the row — which is exactly
  the situation somebody is restoring in.
- `--path` restores one path inside the snapshot.
- `--conflict refuse` (the default) stops rather than replacing anything.
  `skip` leaves what is there and restores the rest, which is what makes
  an interrupted restore resumable. `overwrite` replaces.

If the catalog itself is what you lost rather than the repository, the
snapshot rows are recovered by this product's own crash reconciliation
against the repository — a manifest the repository holds and the catalog
never recorded is **adopted onto the row and then verified**, never
deleted. `retnd catalog rebuild` is the artifact-side tool and
reconstructs artifact rows from sidecar recovery manifests; it is not how
snapshots come back.

### Step 5 — reclaim the storage, and only then re-enable

Retention deleting a manifest frees nothing on its own: the content
behind it stays in the packs until maintenance collects it. Check what
maintenance thinks, remembering that it opens nothing and so answers
while the repository is still unreachable:

```bash
retnd repository maintenance <domain>
```

`owner` is the load-bearing line. Exactly one instance may maintain a
domain: an unclaimed repository is claimed by the first instance that
maintains it, and one claimed by another instance is refused before the
repository is touched at all. If the owner is another instance, the
answer is that instance, not a flag.

The daemon of the instance that owns the domain maintains it on its own
(quick hourly, full daily), and `retnd repository maintenance run <domain>
[--full]` runs one window now. A window that was interrupted left unreferenced
blobs and nothing else (it never removes referenced content), so running it
again is safe, and a failed window raises the maintenance alert until one
succeeds. Its safety comes from time
rather than locking: content younger than 24 hours is not collected, two
garbage collections four hours apart must agree before deleted content
leaves the index, and an unreferenced pack blob is left alone for a day.
Those margins are not tunable from here and the vendor's mode that
removes them is not exposed.

When health is green and a `content_full` verification passes:

```bash
retnd backup-set enabled <source>/<set> on
```

### If the repository is genuinely unrecoverable

There is no repair tool, and this document will not invent one. The
honest sequence is:

1. Restore everything still restorable to somewhere else, snapshot by
   snapshot, holds placed first.
2. Leave the damaged repository in place, read-only, with its sets
   disabled. It costs storage and it is evidence.
3. Declare a **new** repository domain with a new id and a new
   passphrase, and create new backup sets pointing at it — the same
   procedure as [Runbook 1](#runbook-1-moving-a-source-onto-the-incremental-engine)
   from step 2. History does not migrate: the new domain starts empty,
   and the first run stores a full copy.
4. Keep the old domain until the new one has a retention window's worth
   of verified snapshots in it.

---

## Runbook 3: credential recovery

Four secrets can be in play. They fail differently and they recover
differently, so identify which one you have before doing anything.

| Symptom | Which secret |
| --- | --- |
| `repository health`: `reachable: true`, `readable: true`, `credentials_valid: false` | the **repository passphrase** |
| an imported SSH key cannot be decrypted on startup | the **`key_encryption`** key |
| `backup-set test-connection` fails at authentication | the source's **SSH key** |
| a storage medium's preflight fails to authenticate | an **S3 medium credential** |

### The repository passphrase

**If the passphrase is wrong but known, this is a configuration fix.**
The `passphrase` block is a reference, so correct the reference rather
than the secret: point `file` at the right path, fix the `env` variable
the process actually receives, or fix the `command` that prints it.
Restart the serving process (there is no reload), then:

```bash
retnd repository health
```

`credentials_valid: true` is the answer. Nothing needs rebuilding: the
repository was never damaged, it was never opened.

Common causes, in the order they actually happen: the file is outside
what the container mounts, so the process sees nothing; the file has a
trailing newline a generator added and the reference expects the byte-for-byte
content; the `command` form exits non-zero and its stdout is empty; the
secret was rotated in a secrets manager and the repository was created
with the old one.

**If retnd generated the passphrase** (`repository create --generate-passphrase`,
#1701), the reference points at `repository_passphrases/<domain>.passphrase`
beside `config.yaml`, a 0600 file in a 0700 directory. If that file is gone
or unreadable, `repository health` says the credentials are invalid and the
domain reads `FAILING`, and no run creates a repository or a new passphrase
while it's missing. Put back the copy you exported with
`retnd repository passphrase export`, mode 0600, at the same path, and
`repository health` goes back to `credentials_valid: true`. If you never
exported it, there is no copy anywhere else, which is why the domain read
`DEGRADED` until you confirmed one...

**If the passphrase is genuinely lost, the snapshots are lost.** This is
not a limitation to be worked around and there is no procedure below this
line that recovers them. A repository this product creates is always
encrypted; there is no escrow, no recovery key, no second key slot, and
nobody holding a copy. The only remaining work is:

1. Do not delete the repository yet — if the passphrase turns up in
   somebody's password manager next week, it still opens.
2. Declare a new domain with a new id and a new passphrase, back that one
   up out of band *first*, and create new sets against it
   ([Runbook 1](#runbook-1-moving-a-source-onto-the-incremental-engine),
   from step 2).
3. Treat the artifact copies, if the source also has an artifact set, as
   the history that survived.

**Rotating a passphrase** is not something this build does. There is no
verb that re-keys an existing repository, and editing the reference to
point at a different secret does not re-key anything — it simply stops
the repository opening. If a passphrase must be considered compromised,
the procedure is a new domain and new sets, as above.

### The `key_encryption` key

`key_encryption` protects secret material this manager itself writes to
disk — today, an imported SSH private key under the configuration's
`ssh_keys/` directory. It is optional, and a deployment that never opted
in stores that key as a permission-protected plaintext file.

If the encryption key is unavailable, imported SSH keys cannot be
decrypted. The recovery is to make the key available again (fix the
`file`/`env`/`command` reference, exactly as above). If it is lost, the
imported SSH keys are unrecoverable and the remedy is to **re-import**
them: `backup-set patch <set> --ssh-key-file <path>`, which is a key
rotation, for each affected set. The far host already knows the public
key, so this is a re-import rather than an enrolment — unless the
original private key is also gone, in which case generate a new keypair
and install the public half on the source.

One placement rule is worth repeating because getting it wrong makes the
whole feature worthless: the resolved key **must live outside whatever
directory tree an SMB or AFP share exports**. See
[`docs/ssh-setup.md`](ssh-setup.md).

### A source's SSH key

```bash
retnd backup-set test-connection <source>/<set>
```

Seven named steps — `credentials`, `resolve`, `connect`, `host_key`,
`authenticate`, `list`, `write_probe` — each reported `passed`, `failed`
or `skipped`, and a non-zero exit when one of the verdict-bearing ones
fails. `skipped` is a first-class outcome and never a quiet pass: a
credential is not offered to a server whose host key did not match.
Authentication failures are a key, a username, or an `authorized_keys`
entry on the far host.

Rotate:

```bash
retnd backup-set patch <source>/<set> --ssh-key-file /path/to/new/key
```

The key is read once, validated, and copied into this deployment's own
key store; the original is left alone. A connection-changing edit is
proven before it is written and refused when it cannot be
(`--no-verify` writes it anyway and marks the set unverified).

Two things to know while you are in there:

- The **seventh** step is the write probe: it creates a uniquely named
  dotfile under the remote path, removes it, and confirms it is gone.
  Both answers pass — a read-only source is a posture, not a failure.
- If the new credentials are read-only where the old ones could write,
  `read-only off` is **refused** (`BACKUP_SET_SOURCE_NOT_WRITABLE`, HTTP
  409) rather than accepted and quietly not honoured. Turning read-only
  **on** is never refused. An incremental set is unaffected either way:
  it never deletes from the source.
- The probe's errors are dropped for their own text, so no remote path or
  probe filename reaches a log or an API response. If the one outcome
  that leaves litter occurs — written but not removed — the message names
  the filename prefix to look for.

### An S3 storage-medium credential

Storage mediums are the artifact side's destinations and are a different
thing from repository domains; see
[`docs/storage-mediums.md`](storage-mediums.md#storage-mediums-and-repository-domains-are-different-things).

```bash
retnd medium import-credentials --stdin      # reads AWS shared-credentials text, writes it 0600, prints an id
retnd medium edit <medium-id> --credentials-id <new-id>
retnd medium test-connection <medium-id>
```

There is deliberately no `--access-key-id` and no `--secret-access-key`
flag anywhere on this surface: a secret on a command line is in `ps`
output for every user on the box and in shell history. Leaving the
credential flags off an edit keeps the credential already configured —
nothing here ever reports one back to be resubmitted.

---

## Runbook 4: the engine was turned off on purpose, and something is refusing

The incremental engine is on unless somebody turned it off (#1702), so this
runbook starts from a deployment where somebody did: a line in
`config.yaml`, or a variable in the environment of the engine's process. If
nobody did and you are seeing the refusal anyway, the first section is how to
find out what did.

### The symptom

Either of these two sentences, depending on what turned it off:

```text
the incremental (kopia) backup engine is turned off in this deployment by
incremental_engine.enabled: false in config.yaml: set
incremental_engine.enabled: true, or remove the line, to turn it back on;
existing artifact backup sets are unaffected
```

```text
the incremental (kopia) backup engine is turned off in this deployment by
RETND_INCREMENTAL_ENGINE=0 in the environment: unset RETND_INCREMENTAL_ENGINE,
or set it to 1, to turn it back on; existing artifact backup sets are
unaffected
```

It arrives as HTTP **409** with error code `INCREMENTAL_ENGINE_DISABLED`, or as
an ordinary CLI failure (exit `1`), and the web interface says the engine is
turned off in this deployment and shows the same sentence.

### What it means, and what it does not

It means somebody wrote `enabled: false` or set `RETND_INCREMENTAL_ENGINE=0`,
and the thing you asked for is one of the gated ones: creating or updating a
`kopia` set, running its snapshot cycle, verifying a snapshot, maintaining a
repository, or restoring from a snapshot. A restore is **refused rather than
silently skipped**, which is the correct behaviour and the reason you are
reading a refusal rather than an empty directory.

It does **not** mean anything is wrong with your data, your repository or
your artifact sets. A configuration holding `kopia` sets still loads and
validates with the engine off, and every artifact set goes on backing up on
its schedule. That is deliberate: turning the engine off must never be a
choice between the engine and the rest of the deployment's backups.

### Which one did it

The sentence already says. The first one names `config.yaml`, the second the
environment, and the daemon says the same once on its `daemon_start` line:
`incremental_engine_enabled` is what the gate resolved to and
`incremental_engine_from` is where from (`default`, `config_file` or
`environment`). `default` with `incremental_engine_enabled: false` cannot happen,
because the default is on.

The environment wins over the file, in both directions, so a file that says
`enabled: true` (or says nothing) is still switched off by a variable in
whatever launched the process: a systemd unit, `container/.env`, a wrapper
script, or the `-e` on the `docker compose exec` you are typing right now.
Ask the process rather than the deployment's files:

```bash
docker compose -p retnd ... exec retnd printenv RETND_INCREMENTAL_ENGINE
grep -n -A2 '^incremental_engine' /etc/retnd/config/config.yaml
```

- variable set to `0|false|no|off` → off, whatever the file says;
- variable set to `1|true|yes|on` → on, whatever the file says;
- variable unset or empty → the file decides, and an absent block means **on**.

A value that is neither spelling is refused when the configuration is
validated, naming the variable and the spellings it accepts: a typo in the
switch that decides whether backups happen must not resolve to "off".

### Turning it back on

Undo whichever one the sentence named. If it was the file, remove the
`incremental_engine` block or set `enabled: true`. If it was the environment,
unset the variable or set it to `1`: on the standard container deployment
that is `container/.env` (the stack passes the variable through to the
engine by name, and so do Dockge, which imports it, and the CasaOS, Portainer
and ZimaOS stacks; the other adapter stacks do not, and there the file is the
switch), followed by `docker compose up -d` so the engine
container is recreated with the new environment. There is no config watcher
and no SIGHUP reload, so a hand edit to `config.yaml` is read when a process
starts: restart the engine. If both were set, undo both, or the other one
keeps it off.

Turning it back on has the consequences the upgrade table in
[ADR 0037](adr/0037-incremental-by-default.md) describes for a deployment
that already declares `kopia` sets: they start running, take a first full
read, and maintenance starts for the domains this instance owns. Then confirm
against something that only works with the engine on:

```bash
retnd repository health
```

### Deliberately keeping it off

That is a supported posture and needs no further action. Leave the `kopia`
sets configured and disable them so the refusal stops appearing in the feed on
every cycle:

```bash
retnd backup-set enabled <source>/<set> off
```

---

## Runbook 5: a rebuilt machine with only the backup root and the passphrase

The machine that ran the deployment is gone. You have its backup root (a
copy, or the same disk mounted on new hardware) and the passphrase you
exported with `retnd repository passphrase export`. You don't need the old
state database, the old `config.yaml` or any snapshot id.

### Step 1: put the backup root where the new configuration expects it

Mount or copy it to the path the new deployment uses as its backup root.
Don't run anything against it with the vendor's own tooling first.

### Step 2: declare the domain, owned by somebody else

```bash
retnd repository create <domain> --isolation <isolated|shared> \
  --passphrase-file <exported passphrase> --owner another-instance
```

Use the same domain id and isolation the old machine used. The ownership
record lives under the backup root, so it came across with the dead
machine's name on it, and `--owner another-instance` is how this machine
declares the domain without claiming it.

### Step 3: declare the set, and let it find its own restore points

```bash
retnd backup-set create <source>/<set> --remote-type local --remote-path <path> \
  --repository-domain <domain>
```

On a machine with no `config.yaml` yet, steps 2 and 3 are one command,
because the first create declares the domain it names (the setup wizard's
form does the same):

```bash
retnd backup-set create <source>/<set> --remote-type local --remote-path <path> \
  --repository-domain <domain> --repository-isolation <isolated|shared> \
  --repository-passphrase-file <exported passphrase> \
  --repository-location <backup root> --repository-owner another-instance
```

It adopts right after it writes the first configuration, exactly as below.
If adoption can't finish then, the set is still created and the create says
`adoption pending, a run will do it`. The setup wizard gives adoption two
seconds before it answers, so on a big repository the first run adopts what
it didn't get to. A repository that doesn't exist yet has nothing to adopt, so
a create that declares a brand-new one says nothing about adoption.

Use the same `<source>/<set>` name as before. `--uuid` is optional: the
manifests carry the set's name and its domain as tags, not its uuid, so
that's what the create matches on. Every snapshot in the repository tagged
with this set and this domain is written into the new catalog under the
set you just declared, and then verified at the set's verification level.
A point is a restore point only once its own verification passes, and
until then it's never last known good and never part of a retention plan.
A snapshot tagged for this set but written for a different domain is
quarantined and named, not adopted. Nothing in the repository is written,
claimed, maintained or deleted by any of this. If the repository couldn't
be read at create time, the next cycle's reconciliation does the same
adoption, before that cycle's own backup.

Adoption stops once the set has run on this machine. A point tagged for
the set that turns up after that, which this catalog didn't write, is
somebody else's (another instance on the same domain, or the old machine
coming back), so it's quarantined and named rather than adopted.

Verification proves an adopted point is intact, not that the old
machine's pass read the whole source. That's what the manifest's
`retnd.source-complete` tag is for: every point this release writes says
`true` or `false`. A `true` point is adopted and verified as above. A
`false` one, a pass that hit files it couldn't read, is adopted and listed
with its reason, but it's never last known good and never part of a
retention plan. You can still restore it with `--snapshot`, and it may be
the only copy of what it does hold.

Points written by 0.8.1 carry no tag. They're adopted and verified, listed
as "completeness not on record", and never become last known good by
themselves. When they're all the set has, `snapshot restore` without
`--snapshot` refuses and names the newest ones. So if the old machine ran
0.8.1 and its last runs failed on source errors, pick the point you want
and name it with `--snapshot`...

### Step 4: check what came back, then restore

```bash
retnd snapshot list <source>/<set>
retnd snapshot restore <source>/<set> --to <empty directory>
```

`*` marks last known good, which is the newest point that verified and
says its pass was complete, and `snapshot restore` without `--snapshot`
reads it. From here the set backs
up as usual.

### What doesn't come back: maintenance

A rebuilt machine restores and backs up, but its repository isn't
maintained until the claim moves, and there's no verb in this release that
moves it. The record still names the dead machine, so storage freed by
deleted snapshots stays occupied, and `repository health` reads overdue once
that owner has gone 14 days without a full window. Restores and new
backups aren't affected by any of that...

---

## Runbook 6: upgrading from 0.8.1, and rolling back

The proof for everything below is the upgrade and rollback cases in the EPIC W suite
(retnd/retnd-tests#112, reworked in retnd/retnd-tests#117). They build 0.8.1 from source, write a
0.8.1 configuration by hand, run 0.8.1, start this build on the same state, check the configuration is
the file 0.8.1 wrote, and then run 0.8.1 again on what this build left. The rollback steps below are not
paraphrased in the tests: the suite reads the named code blocks (`runbook6-swap`, `runbook6-rebuild`,
`runbook6-perfile` and `runbook6-forward`) out of this file and runs them, so editing a block here changes what is
tested. The cases cover two sets that hold a file of the same name, sets that remove their source, a
read-only set and an incremental set, every step run twice, and a stop after each, and, against a real S3 server, encrypted sets and sets whose copies go to a medium in plaintext. A configuration key
0.8.1 can't read, an upgrade that keeps no journal copy, or a copy with an empty journal turns them red.

### What changes on the first start

The CHANGELOG's "Worth reading before you upgrade" list is the authority and
this is the part of it that needs a decision from you. What you see depends
on what your `config.yaml` says:

| Your deployment | What happens on the first start | Way back |
| --- | --- | --- |
| No `incremental_engine` block and no `kopia` set | The engine resolves on and nothing runs: no repository is opened, no probe runs, nothing new is written. The next set you create on a local source is incremental | `incremental_engine: { enabled: false }` stops new sets proposing it |
| No block, and `kopia` sets already declared | Those sets start running. Until now each cycle refused them. They take a first full read, a repository is created in each declared domain, and maintenance starts for domains this instance owns | `incremental_engine: { enabled: false }` or `RETND_INCREMENTAL_ENGINE=0` |
| `enabled: false` written down | Exactly what you have today | Already there |
| `RETND_INCREMENTAL_ENGINE` set | It still wins over the file both ways, and on compose it now reaches the engine | Unset it |

The shipped compose file sets no memory limit (the 1Gi in its resources block is advice), so the file itself kills nothing, but a limit you added or a host short of memory does, without a line from retnd: an incremental set of 200,000 to 500,000 files on a machine with 16 or more CPUs can need up to about 1 GiB (250 MiB plus 0.7 KiB per entry, plus up to 24 MiB for each CPU above 4), so allow at least 1.5 GiB before you upgrade. When the formula alone is over the limit, retnd warns before the run, and `max_entries` makes a run that is too large stop by itself ([how both work](incremental-engine.md#the-warning-before-a-run-that-may-not-fit-and-the-entry-ceiling)).

Two lines of the list are easy to miss. A settings save on 0.8.1 **drops
`enabled: false`** from the file, and a file that lost it reads as on, so
check the line is really still there before you upgrade. And a domain declared
with `repository create --owner another-instance` before this release has
nothing in `config.yaml` that says so: add `maintenance: { enabled: false }`
under that domain first, or this deployment's daemon can claim it before the
instance that really looks after it does.

An absent `engine:` key still means `artifact`, so no existing artifact set
changes engine, artifacts or journal rows. The repository format did not
move, so 0.8.1 opens what this build wrote.

### Rolling back to 0.8.1

0.8.1 reads every key it already knew and refuses the ones this build added,
as unknown keys, so **take them out before you start 0.8.1**. Each is only
there if something wrote it:

| Key | Written by | What to do |
| --- | --- | --- |
| `retained_copy_encryption.previous_external_keys` | `--keep-previous` | delete the key by hand |
| `repository_maintenance` | you, to turn the schedule off | delete the block |
| `maintenance` under a repository domain | you, or `repository create --owner another-instance` | delete it from the domain |
| `retention.selection` | `--selection additional` | delete the key |
| `medium` under a repository domain | `repository create --medium` | see below, taking the key out is not enough |
| `drives` | pressing Save on the Drives card in Settings | delete the block |
| `storage_costs` | pressing Save on the Storage prices card in Settings | delete the block |
| `assurance.priority`, globally or in a backup set's own `assurance` block | choosing `integrity`, or pinning `drive_life` on a set | delete the key |
| `assurance.scrub.read_budget_per_day` | you | delete the key |
| `assurance.scrub.max_read_rate` | you | delete the key; reads are paced at 40 MB/s by default on this build, and 0.8.1 reads unpaced |

A deployment that set none of them needs no edit. Check with `retnd check`
under 0.8.1: it names the first key it refuses (`field repository_maintenance
not found`). I ran 0.8.1's `check` on a config with each of `drives`,
`storage_costs`, `assurance.priority`, `assurance.scrub.read_budget_per_day`,
`assurance.scrub.max_read_rate` and `repository_maintenance` on 2026-12-25 (MARS,
amd64, 0.8.1 built from a2b0ee26): each one is refused as `field <name> not
found`.

**`medium` is different.** A domain on an s3 medium keeps its repository in the
bucket, and 0.8.1 looks for a repository under the backup root and finds
nothing. Taking the key out does not bring the repository back. Copy the
repository down from the bucket into
`<backup_root>/.retnd/repositories/<domain>/` first, then take the key out,
or leave a deployment whose domains name a medium on this build.

### What going back costs, before you decide

Going back works, and it is not free. Read this part before you stop anything:

- **The journal goes back to the day you upgraded.** Everything this build recorded
  since is kept in `state.db.after-upgrade`, and 0.8.1 does not see it.
- **The files an artifact set backed up since the upgrade are not in that journal.**
  0.8.1 finds them sitting under their final names and refuses to overwrite them
  ("refusing to overwrite an existing final-name file"), so each one is FAILED and the set
  reads FAILING. What prevents it is `retnd catalog rebuild` under 0.8.1 before its first
  cycle (step 4). Skip that, or let 0.8.1 run first, and each of those files needs the
  per-file step in "If 0.8.1 already ran a cycle before the rebuild". I can't change 0.8.1.
- **0.8.1's `snapshot list` shows no snapshots** for the sets this build took. They are in
  the repository and 0.8.1 restores any of them by id, so write the ids down first.
- **Sets that send copies to a medium** (a retention tier with `medium:`, encrypted or not, on a set
  that is not read-only) read QUARANTINED_LOST under 0.8.1 for the files backed up since the upgrade, and the set reads
  FAILING. That is only a label, and going forward clears it. Do not skip the rebuild for them: that loses data.
  "Sets that send copies to a medium, and going forward again" below says why.

### The journal is a one-way door too

Taking the keys out is not enough. This build carries migrations 0024 to 0030, and 0.8.1 refuses a `state.db` that has been
migrated past it:

    retnd: state: state: database schema is newer than this binary's migrations: version 24 ...

The way back is the copy of the journal this build keeps when it migrates one, a directory next to `state.db` called
`pre-migration-<UTC time>-schema23` (23 is what 0.8.1 holds). `docs/install.md` describes the copies. The only step below
that moves a backup file is the per-file step, and it moves it aside, never to a bin. I ran this text as written on 2026-12-26 on
MARS (amd64) against 0.8.1 built from a2b0ee26, and the compose commands with the real 0.8.1 image.

**Two things to know before you start.**

- **`retnd` below** has to be a command in the shell you paste the blocks into. Only a `--cli-only` install has one. Paste this
  first, in every new shell (it leaves a `retnd` that is already there alone). It runs the image that `compose.image.yaml` names:

```sh runbook6-command
mkdir -p ~/retnd/bin
[ -e ~/retnd/bin/retnd ] || cat > ~/retnd/bin/retnd <<'EOF'
#!/bin/sh
cd ~/retnd && exec docker compose -p retnd --env-file .env -f compose.yaml -f compose.image.yaml run --rm --no-deps --entrypoint /retnd retnd "$@"
EOF
chmod +x ~/retnd/bin/retnd
export PATH="$HOME/retnd/bin:$PATH"
```

- **The image.** Write down the tag you run now (`grep image: compose.image.yaml`). To go back, set both `image:` lines of
  `compose.image.yaml` to `ghcr.io/retnd/retnd:0.8.1` and `VERSION=0.8.1` in `.env`. To go forward, set them back to the tag you wrote down.
  The stack is stopped and started with `docker compose -p retnd --env-file .env -f compose.yaml -f compose.image.yaml stop` and `up -d`.
  On a `--cli-only` install there is one `image:` line, and the start is `up -d --no-build retnd` (a plain `up -d` starts nothing there).

#### Rolling back

1. **Stop the daemon first, then save the lists.** Stop the stack. Then, with this build's image, run
   `retnd artifacts --since <time>` (the time is in the copy's name: `pre-migration-20261225T210314Z-schema23` is
   `2026-12-25T21:03:14Z`) and `retnd snapshot list <source>/<set>` for each incremental set. They list every file backed up
   since the upgrade and the snapshot ids. Keep both outputs outside the state directory and outside every set. Running a
   command of this build also folds into `state.db` the log (`state.db-wal`) that a daemon killed by force leaves behind, and
   the swap needs that.
2. **Swap the journal.** It changes nothing and says why when it can't go on: when `state.db-wal` is still there (run step 1
   again), when a rollback was already started (`state.db.after-upgrade` and `state.db` both exist), or when a build was started
   halfway through the swap. Otherwise it copies the pre-upgrade journal in under a temporary name, keeps the migrated one as
   `state.db.after-upgrade` and puts the old one in its place, owned by `PUID:PGID` from `.env`. Run it as the account that owns the
   state directory, or as root:

```sh runbook6-swap
cd ~/retnd
sh -eu <<'EOF'
STATE_DIR=$(sed -n 's/^STATE_DIR=//p' .env)
PUID=$(sed -n 's/^PUID=//p' .env); PUID=${PUID:-1000}
PGID=$(sed -n 's/^PGID=//p' .env); PGID=${PGID:-1000}
cd "$STATE_DIR"
if [ -e state.db.rollback-new ] && [ -e state.db.after-upgrade ] && [ -e state.db ]; then
  echo "A build was started halfway through this swap and made its own, empty state.db. Move that state.db (and its state.db-wal and state.db-shm, if there are any) aside, run this block again, then run the rebuild. Nothing was changed." >&2
  exit 1
fi
if [ -e state.db.after-upgrade ] && [ -e state.db ]; then
  echo "state.db.after-upgrade already exists, so a rollback was already started here. Nothing was changed." >&2
  exit 1
fi
if [ ! -e state.db.after-upgrade ]; then
  if [ -e state.db-wal ]; then
    echo "state.db-wal is still here: the daemon was killed and its log holds backups that are not in state.db yet. Run one command of the build you are leaving, with the daemon stopped (step 1, retnd artifacts --since ...), and run this block again. Nothing was changed." >&2
    exit 1
  fi
  COPY=$(ls -d pre-migration-*-schema23 | sort | tail -1)
  grep -q 'schema_before:  23' "$COPY/MANIFEST" || { echo "$COPY does not hold schema 23. Nothing was changed." >&2; exit 1; }
  cp -p "$COPY/state.db" state.db.rollback-new
  if [ -e "$COPY/state.db-wal" ]; then cp -p "$COPY/state.db-wal" state.db.rollback-new-wal; fi
  chown "$PUID:$PGID" state.db.rollback-new*
  rm -f state.db-shm
  mv state.db state.db.after-upgrade
fi
mv state.db.rollback-new state.db
if [ -e state.db.rollback-new-wal ]; then mv state.db.rollback-new-wal state.db-wal; fi
echo "state.db is the journal from before the upgrade. The migrated one is state.db.after-upgrade."
EOF
```

3. **Put the 0.8.1 image back and take the keys out.** Set the image as above, take the keys from the table above out of
   `config.yaml`, and run `retnd check` (the block in step 4 does).
4. **Run the catalog rebuild with 0.8.1, before its first cycle, for every set.** **Do not skip it, for any set. Skipping it
   loses data**: see "Why the rebuild is not optional" below. Do not start the daemon and do not run `retnd run` first. The
   rebuild reads the `<name>.manifest.json` next to every file in each set and gives the files the old journal doesn't know a
   row again. It deletes nothing, it is safe to run twice, and it is for the whole deployment (one set can't be left out). Read the
   dry run before the real one. Each set should say "left untouched" or "would reconstruct", and a set that sends copies to a
   medium may also say it "reports and does not adopt" the copy there, which is expected.

```sh runbook6-rebuild
retnd check </dev/null
retnd catalog rebuild --dry-run </dev/null
retnd catalog rebuild </dev/null
```

   The output has to end with `catalog rebuild complete: ...` and exit 0. If that line isn't there, the rebuild did not run: run the
   block again. If it exits 1 and names a `.manifest.json` it can't read, that one file still has no row. When its copy is on a medium,
   copy the object to another name in the bucket before you start anything, or the source writing that name again replaces it.

5. **Start 0.8.1.** Artifact sets keep running and read HEALTHY. A file whose source this build already removed is back in
   the journal, so nothing is lost. A set that sends copies to a medium reads FAILING, and its files since the upgrade read
   QUARANTINED_LOST: that is only a label, and going forward clears it. Incremental sets refuse with 0.8.1's gate sentence,
   because 0.8.1 has the gate off unless the file enables them (`incremental_engine: { enabled: true }` under 0.8.1 lets them run
   there). `snapshot restore --snapshot <id>` restores any snapshot this build took, with the ids from step 1.

While you are on 0.8.1, do not run `retention apply` for a set that sends copies to a medium: 0.8.1 can delete the object of a
file it holds, and the migrated journal you go forward to will still list it COMPLETE. Do not run `quarantine retry` either (it
leaves the file DISCOVERED and refused every cycle until you go forward), and do not run the per-file step for a file whose
copy is on a medium (it moves the manifest away and then fails).

#### Going forward again

Use this when you change your mind, and also to leave a rollback that was made from the engine's own copy by the steps in
`docs/install.md` (its journal is `state.db.superseded`, and the block below takes that name too).

1. **Stop 0.8.1.** Put the new image tag back (see "Two things to know") and put **back the keys you took out in step 3**, above all
   `maintenance` under a repository domain and `repository_maintenance` if you had turned the schedule off: without them this build
   starts with its defaults and not with what you chose. Keep a copy of the config before you edit it.
2. **Put the migrated journal back.** Only after a rollback. If the state directory holds a `state.db.superseded` that this rollback
   did not make (`ls -l`), move it somewhere else first: the block would take it for the migrated journal. It keeps the 0.8.1 journal
   as `state.db.rolled-back`. It can be stopped at any line and run
   again, and it refuses, changing nothing, when a build was started halfway and made its own `state.db` or `state.db-wal`:

```sh runbook6-forward
cd ~/retnd
sh -eu <<'EOF'
STATE_DIR=$(sed -n 's/^STATE_DIR=//p' .env)
cd "$STATE_DIR"
if [ ! -e state.db.after-upgrade ] && [ -e state.db.superseded ]; then
  if [ -e state.db-wal.superseded ]; then mv state.db-wal.superseded state.db.after-upgrade-wal; fi
  mv state.db.superseded state.db.after-upgrade
fi
if [ -e state.db.after-upgrade ] && [ -e state.db.rolled-back ] && [ -e state.db ]; then
  echo "state.db.rolled-back and state.db both exist beside state.db.after-upgrade. Either an earlier forward left state.db.rolled-back (move it somewhere else), or a build was started halfway through this block and made its own state.db (move state.db, and a state.db-wal that is not state.db.after-upgrade's, aside). Nothing was changed." >&2
  exit 1
fi
if [ -e state.db-wal ] && [ -e state.db.rolled-back-wal ] && [ ! -e state.db.rolled-back ]; then
  echo "state.db-wal and state.db.rolled-back-wal both exist: a build was started halfway through this block. Move the newer state.db-wal aside and run this block again. Nothing was changed." >&2
  exit 1
fi
if [ ! -e state.db.after-upgrade ]; then
  if [ -e state.db.rolled-back ]; then
    if [ -e state.db.after-upgrade-wal ]; then
      if [ -e state.db-wal ] || [ state.db -nt state.db.after-upgrade-wal ]; then
        echo "state.db.after-upgrade-wal is still here and a build has used state.db without it since. Putting it back now would break state.db. Move state.db.after-upgrade-wal somewhere else and go on with step 3: the rebuild gives the files it held their rows back. Nothing was changed." >&2
        exit 1
      fi
      mv state.db.after-upgrade-wal state.db-wal
    fi
    echo "state.db is already the migrated journal, and the 0.8.1 one is state.db.rolled-back. Nothing was changed."
    exit 0
  fi
  echo "there is no state.db.after-upgrade here, so no rollback was made with the swap. Nothing was changed." >&2
  exit 1
fi
if [ ! -e state.db.rolled-back ]; then
  if [ -e state.db-wal ]; then mv state.db-wal state.db.rolled-back-wal; fi
  rm -f state.db-shm
  mv state.db state.db.rolled-back
fi
mv state.db.after-upgrade state.db
if [ -e state.db.after-upgrade-wal ]; then mv state.db.after-upgrade-wal state.db-wal; fi
echo "state.db is the migrated journal again. The 0.8.1 one is state.db.rolled-back."
EOF
```

3. **Run the catalog rebuild with this build now, before it ever starts. Do not skip it.** It is the same block as step 4
   above, run with this build's image (`retnd` as a command, the stack still stopped). The migrated journal does not know a
   file that 0.8.1 backed up meanwhile, and a build that starts without a row for a name uploads over the copy on the medium when
   the source writes that name again, encrypted or not. That copy can be the only one. With the rebuild the same reuse changes
   nothing on the medium.
4. **Start this build** (`up -d`) and look at `retnd status`.

Keep `state.db.rolled-back` until the new build has run a cycle and you have looked at it.

**What going forward loses.** Everything 0.8.1 recorded while it ran is not in the migrated journal, so each of these
needs a look:

- **A set that keeps its copies on disk.** The files 0.8.1 took are on disk, and the rebuild in step 3 gives them their rows back,
  a file whose source is gone included.
- **A set that sends copies to a medium.** After the rebuild the files 0.8.1 took meanwhile read QUARANTINED_LOST, and `retnd encryption verify` says
  it has no encrypted copy to check for them, because the journal holds no record of the object. Leave them. The object on the
  medium is the only copy, and writing the name again at the source leaves it alone (I checked by hash). It also means the new file
  isn't backed up, so give it another name. The set reads FAILING while such a file is in it. To open the copy, download the object
  (its key is `location` in `<name>.manifest.json` in the set's directory, and that manifest exists only there, so keep it). In a set
  without encryption the object is the file. In an encrypted set put it in the state directory as `object` and run
  `retnd encryption key export <key_id> --out /data/state/bundle.json` (`key_id` is in the manifest) and
  `retnd encryption decrypt /data/state/object --bundle /data/state/bundle.json --sidecar /data/backups/<set>/<name>.manifest.json --out /data/state/<name>`.
  Move the bundle off this machine afterwards. Files from before the
  rollback verify as before (`retnd encryption verify <id> --medium <id> --allow-egress`). If 0.8.1 pruned a file (`retention apply`), the
  new journal still lists it COMPLETE and the object is gone: `encryption verify` says "not found".
- **A read-only set.** The file 0.8.1 took reads REMOTE_RETAINED after the rebuild, or FAILED if it went FAILED under 0.8.1:
  then run the per-file step below for it while the source still exists.

Keep the rollback short, so little of this applies.

#### If you stop part way

Every step can be run again.

- **Inside step 2 of rolling back:** run the same block again. If it stopped after the migrated `state.db` was moved,
  `state.db` is missing for a moment and the block finishes the swap from `state.db.rollback-new`. If it refuses because
  `state.db.after-upgrade` and `state.db` both exist, a swap already finished: leave them. For a second rollback later, move
  `state.db.after-upgrade` somewhere first, and never over a file you want to keep.
- **After step 2, then this build started:** the new build found the files that have no row and failed them the way 0.8.1
  would. A second swap refuses and keeps the migrated journal. Run the per-file step below with this build's `retnd` for each FAILED
  file, and run `retnd catalog rebuild` with this build (dry run, then real) for the files that have no row at all. To start the
  rollback over, move `state.db.after-upgrade` somewhere first.
- **After the migrated `state.db` was moved aside, then a build started:** it made an empty `state.db`, and the swap refuses and says
  why while `state.db.rollback-new` is there. Move that `state.db` (and its `-wal` and `-shm`) aside, run the swap again, then the rebuild.
- **Inside or after step 4:** run the rebuild again. It only adds what is missing.
- **Inside going forward:** run the block again, then the rebuild. If you started this build without the rebuild, stop it and run the
  rebuild now: until the source writes one of those names again nothing is lost.

#### If 0.8.1 already ran a cycle before the rebuild

The rebuild still gives back a file whose source is gone, because the sidecar is all it needs. What it can't fix is a file that
already went FAILED, because 0.8.1 wrote a row for it. For each of those it exits 1 and prints "already has a journal row and the
sidecar ... disagrees with it; nothing was changed", and changes nothing about them. Those lines, or `retnd artifacts` showing FAILED,
are your list. For each one whose source still exists, run the per-file step. It moves the file and its manifest into a directory per
set, so two sets that hold the same name never share one, then asks 0.8.1 to fetch the file from the source again. `mv -n` never
overwrites, so running it twice is safe. Edit the first line for the file. It is for sets that keep their copies on disk or are
read-only, not for a file whose copy is on a medium.

```sh runbook6-perfile
cd ~/retnd
sh -eu <<'EOF'
STATE_DIR=$(sed -n 's/^STATE_DIR=//p' .env)
SOURCE=nas SET=docs NAME=report.txt SET_DIR=/srv/backups/docs
ASIDE="$STATE_DIR/rollback-aside/$SOURCE/$SET"
mkdir -p "$ASIDE"
for f in "$NAME" "$NAME.manifest.json"; do
  if [ -e "$SET_DIR/$f" ] && [ -e "$ASIDE/$f" ]; then
    echo "$ASIDE/$f is already there, so $SET_DIR/$f was not moved. Compare the two, move one away by hand, and run this again." >&2
    exit 1
  fi
  if [ -e "$SET_DIR/$f" ]; then mv -n "$SET_DIR/$f" "$ASIDE/$f"; fi
done
retnd retry "$SOURCE/$SET/$NAME" </dev/null
retnd run </dev/null
EOF
```

The moved copy stays in `rollback-aside` until you have compared it with the fetched one. A FAILED file whose source is gone can't be
fetched again. Leave it where it is and run the rebuild a second time: it gives back a row for any file that has none, and 0.8.1's
FAILED row for it stays until you remove it.

#### Why the rebuild is not optional

**A rebuild also brings back backups that `retnd retention apply` deleted on purpose.** Retention removes the file (or the object), the journal
keeps its row with that copy marked GONE, but it leaves the `<name>.manifest.json` beside the file, and the rebuild reads every sidecar it finds. After a
rebuild each such backup has a row again, for a copy that is not there, and the next scrub (or cycle) marks it QUARANTINED, which turns
the set FAILING. I reproduced this with a real binary: the rebuilt row came back as REMOTE_DELETE_PENDING and the scrub quarantined it.
The retention record that would explain the missing copy lives in the journal that was lost, so a rebuild cannot know. What I can offer:
before you run the rebuild, move aside the sidecars of the backups retention deleted (the `DELETE` lines of your `retnd retention apply`
output, or your cycle logs, name them), and run it after that. If the rebuild already ran, the rows stay: there is no command that removes
a backup row, and `quarantine reinstate` needs the file back. So the set stays FAILING for those names until a release adds a way to retire a
row. I would rather say that than hand you a step that does not exist.


For a set that sends copies to a medium (a retention tier with `medium:`, encrypted or not, on a set that is not read-only) the retention
move takes the file off the local disk, so the object on the medium is the only copy. 0.8.1 can't see it: it has no row for a file that
was backed up after the upgrade and moved afterwards. Without the rebuild, when the source writes that name again 0.8.1 takes it for a
new file and uploads it over the same key, and the first copy is gone for good. Going forward without the rebuild does the same with
a name 0.8.1 took itself, since the migrated journal doesn't know it. With the rebuild on both sides the journal has a row for every
name and nothing on the medium is touched.

I ran it with a real 0.8.1 and MinIO beside it on MARS (amd64), 2026-12-26, in one installation with an encrypted medium set, a
plaintext medium set, a local set that removes its source and a read-only set. I did the swap, the rebuild and cycles of 0.8.1, wrote the
same names again with other content, went forward, ran the rebuild with this build, and wrote the names again: the objects on the medium
were the same by hash after every step, and the encrypted ones verified. The same run without the rebuild overwrote them. I did not find
another way for 0.8.1 to overwrite a copy it doesn't know, apart from `retention apply` on a file it holds (above). Not run: a medium that is
not S3, archive storage, a real bucket, and a set rolled back after a key rotation.

#### A copy is refused after the upgrade

A refusal after the upgrade needs one careful step. A move that 0.8.1 had started, and that this build then refused ("the destination key is taken by an object this journal has no record of"), may be standing over the unfinished copy of that very move, or over another installation's only copy of an older backup. For a move 0.8.1 planned I can't tell which, so don't delete the object on the strength of a guess. Copy it somewhere else (another key, bucket or folder) and check your copy, then delete the original. Then let the next cycle after the six hours upload it (`retnd run` does not shorten the wait, and `retnd retry` only takes a failed artifact). The upload is verified when `retnd artifacts <id>` shows an ACTIVE copy on that medium. Keep your copy: the new upload is this artifact, not that older backup. Delete it only when you know you don't need it. An encrypted copy whose answer was lost at a provider that drops object metadata is refused the same way every six hours until somebody does this.
