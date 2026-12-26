# Storage mediums: configuring them, and what they cost you

An artifact's durable copy has always lived in exactly one place, the backup
set's `local_path` on the NAS. A **storage medium** is a named destination it can
live on instead, chosen per retention tier: daily on local disk so a recent
restore is a filesystem read, monthly on S3, annual on a colder S3 class.

`docs/EPIC-E-alternative-storage.md` is the specification. This is the operator's
half of it: what goes in the config file, what the manager will do with it, what
each verification class actually proves, and what an archive class means for the
day you need the file back.

## Read this first: what works today

The EPIC landed in two phases, and both are in this build. This section is the
honest state of it, and it is here at the top rather than in a footnote because
a configuration reference for behavior that does not exist yet is worse than no
reference at all. It is worth keeping for the one row that is still qualified:
an archive class is not a place a tier can deliver to.

| What | State |
| --- | --- |
| `storage_mediums` and a tier's `medium` key are accepted, validated and round-tripped by a settings save | Landed |
| Credentials are resolved from a file, an environment variable or a command | Landed (#235) |
| Artifacts are recorded as living somewhere, and the recovery manifest says where | Landed (#236): migration 0007 and the manifest's `placements` |
| Verification classes, and revalidation that knows about mediums | Landed (#237) |
| Artifacts actually MOVE between mediums when a tier says so | Landed, including a chain with two medium tiers |
| Retention plans, previews and prune understand mediums | Landed, including across the HTTP boundary: the preview carries every move with both mediums, and every deletion with the medium it happens on (#430) |
| The API and the UI show placements, access states and the disclosure | Landed |
| A tier's destination is reachable from `retnd`, not only the browser | Landed (#595): `retention --tier-medium NAME=MEDIUM_ID` previews a supplied chain against the destinations it names, `settings patch --policy-file` replaces the deployment's whole chain, and `backup-set retention --policy-file` already did one set's |
| A medium can be proved to work before a cycle carries a real backup to it | Landed (#443): `retnd medium test-connection` (`preflight` still works, see below), and a button on the settings form |
| A medium can be DECLARED without hand-editing config.yaml, and proved before it is | Landed (#594): a wizard on the settings page, and `retnd medium list/show/import-credentials/add/edit/remove` |
| The drive backups already land on is a destination like any other, a tier picks one without leaving the tier, and one destination is the default | Landed (#622): a picker under every tier in both editors, a `local` entry in the destinations list, `retnd medium default` and `settings patch --tier-medium` |
| Archive storage classes and the explicit restore operation | Landed as far as the vocabulary and the operation go; a tier ON an archive class is refused when the config loads, see below |
| Backends are declared by a bundled manifest the engine loads at startup, refusing a malformed one loudly | Landed (#665), nothing reads it yet |

One limit is worth knowing before you write a chain, and it is the manager
refusing to do something rather than doing it badly:

- **A tier whose medium names `GLACIER` or `DEEP_ARCHIVE` cannot take
  delivery of an artifact, and the config will not load** (#428, #442). The
  manager will not delete a copy against a destination it could not read
  back, an archived object cannot be read back, and there is no
  `upload_verification` mode that says "existence is enough". So the pairing
  is refused where you write it, with a message naming the tier, the medium,
  the class and what to write instead, rather than accepted at load and
  refused silently once per cycle for ever.

  The refusal is about the PAIRING, not about the medium. Declaring an
  archive-class medium that no tier delivers to is legal and is what you
  want if you already have objects on `DEEP_ARCHIVE`: the manager can see
  them and restore them, and nothing is going to be written there.

A chain with two medium tiers, which is the shape this document opens with
(daily local, monthly `s3`, annual on a colder readable class), works end to
end (#429). The second hop is a move from one medium to another, and the
manager does it by reading the artifact down to a `.moves` directory under
the backup set's own `local_path`, checking that what arrived hashes to what
it recorded at ingestion, uploading that, and removing it. So a chain like
this needs room on the NAS for the largest artifact that will ever hop
between two mediums, transiently, even though nothing is stored there
permanently. A hop that will not fit is refused before anything is
downloaded, and the copy it would have moved stays exactly where it is.

Every reason a move does not happen is visible without reading logs. A cycle in which artifacts were due to move and none
arrived says so on the `Last run cycle` panel, in the operation record the
activity feed reads, in the FR-23 event stream under `op=move`, and in
`retnd run`'s exit status, which becomes 1 with the engine's own reason
on stderr. A deployment that declares no storage medium attempts no moves, so
none of that can fire for it.

## Storage mediums and repository domains are different things

EPIC K added a second named destination-shaped noun to `config.yaml`, and
the two are not interchangeable. Getting them confused sends somebody
looking for their snapshots in a bucket list.

| | `storage_mediums` | `repository_domains` |
| --- | --- | --- |
| What it holds | **artifacts**: whole files, one per backup, as files | **snapshots**: manifests over encrypted, content-addressed blobs |
| Which engine uses it | `artifact` | `kopia` (see [`docs/incremental-engine.md`](incremental-engine.md)) |
| Chosen by | a retention **tier**, per tier | a backup **set**, once, at creation |
| Names where the bytes are | yes: bucket, endpoint, prefix, region, storage class | **no.** A domain names a boundary, a passphrase and a sharing rule; its storage is local, under the backup root |
| Encrypted by this product | no, unless a set requires it ([`retained_copy_encryption`](encrypted-copies.md)); otherwise the medium's own at-rest encryption applies | always, with the domain's declared passphrase |
| Credential | `--credentials-id/-file/-env/-command`, per medium | a `passphrase` block naming `file`, `env` or `command`, per domain |
| Declarable from the CLI or API | yes: `retnd medium add/edit/remove`, `retnd medium configure` for a backend's own field ids (the only way to declare a `local_volume` from a terminal, with `retnd medium backends` listing them), and a wizard | yes, declaring only: `retnd repository create`, `POST /repositories`, and the Define a repository domain screen. The declaration is written; the store is realized by the first backup run into the domain. There is no edit or remove verb |
| Verified by | `retnd medium test-connection` | `retnd repository health` |

A deployment can run both, and they do not interact: an artifact set's
monthly tier can live in `offsite_s3` while an incremental set's snapshots
live in the `production` repository domain, and neither knows the other
exists. The one place they meet is the disk: a local repository's bytes sit
under `<backup_root>/.retnd/repositories/<domain>/`, inside the reserved
namespace that artifact discovery, retention and prune are all forbidden to
enter. If you exclude one path from a share or a scanner, exclude
`.retnd`.

Repository storage is not a storage medium and cannot be pointed at one.
The repository adapter does speak S3 natively, and that path is exercised
against a real object store in its own integration tests, but
`repository_domains` has no location field in this build: every domain
resolves to a local repository under the backup root. A deployment that
wants its snapshots off-site today puts the backup root on storage that is
itself off-site.


## The configuration

Mediums are declared once at the top level, and referenced by name from the
retention chain.

```yaml
storage_mediums:
  - id: offsite_s3
    type: s3
    region: us-east-1
    endpoint: ""                  # empty means the AWS endpoint for the region
    bucket: nas-backups
    prefix: retnd        # key namespace inside the bucket
    storage_class: STANDARD
    upload_verification: readback # readback (default) or attested; see below
    credentials:
      file: /var/lib/retnd/s3/offsite_s3.creds

retention:
  timezone: UTC
  week_starts_on: monday
  tiers:
    - name: daily
      granularity: day
      keep: 7                    # no medium key: local disk, exactly as today
    - name: monthly
      granularity: month
      keep: 12
      medium: offsite_s3
```

### The fields

| Field | Rule |
| --- | --- |
| `id` | lower_snake_case, unique, and never `local`. `local` is the implicit medium every deployment already has, which is the backup set's own `local_path`. |
| `type` | `s3` is the only value. Any endpoint speaking the S3 API works, MinIO and Wasabi included, because it is the same rclone backend. |
| `region` / `endpoint` | An empty `endpoint` means the AWS endpoint for `region`. A non-AWS endpoint goes in `endpoint`. |
| `bucket` | Required. A medium with no bucket names no destination. |
| `prefix` | The key namespace inside the bucket. Keys are `<prefix>/<source>/<set>/<artifact-name>`, deterministic and with no timestamp or random part, so re-running an interrupted upload targets the same key. |
| `storage_class` | One of `STANDARD`, `STANDARD_IA`, `ONEZONE_IA`, `INTELLIGENT_TIERING`, `GLACIER_IR`, `GLACIER`, `DEEP_ARCHIVE`. |
| `upload_verification` | `readback` (the default) or `attested`. Read the verification ladder below before changing it. |
| `credentials` | Exactly one of `file`, `env` or `command`. There is no field for a literal key. |

### `default_storage_medium`, and what "default" governs

A top-level key, and it decides one thing: **the destination a newly created
retention tier starts on**.

```yaml
default_storage_medium: offsite_s3
```

It never moves a backup. A tier that already names a destination goes on naming
it when this changes, and a tier that names none goes on meaning the drive on
this machine. Moving it is a decision about the NEXT tier somebody adds, which
is why it is one click in the browser, one command on the terminal, and carries
no disclosure of its own: the disclosure stands in front of the save that
actually sends a tier's backups off this machine, and a second acknowledgment in
front of a write with no consequence would train an operator to click through
the one that matters.

Local is spelled by leaving the key out, exactly as it is on a tier, so a
deployment that has never chosen a destination has no such key and a settings
save will not inject one. `default_storage_medium: local` is refused in so many
words: two spellings of one fact is how a read and a write end up disagreeing.

Three rules hold the list of destinations together, and all three are enforced
by the engine rather than only by the form:

- the destination marked default cannot be removed. Move the mark first.
- there is never zero destinations. The drive backups land on is always one of
  them, and it cannot be un-declared because it was never declared.
- a removal that leaves exactly one destination leaves that one as the default.

`MEDIUM_IS_DEFAULT` is the API refusal for the first, and it is a different code
from `MEDIUM_IN_USE` on purpose: in-use means copies are there and the next step
is to look at them, default means nothing is necessarily there and the next step
is to move one setting.

### Which medium an artifact lives on

The **first tier in chain order that currently selects the artifact** names its
home. That gives chain order a second meaning it did not have before: order still
never changes WHICH artifacts are kept, because KEEP is the union of every tier's
selections, but it now decides WHERE a multiply-selected artifact lives.

Write chains fine to coarse, daily then weekly then monthly then annual, and the
first selecting tier is the warmest one, which is the behavior the
daily-local-monthly-offsite story wants.

When no tier selects an artifact at all, it stays where it is. An artifact kept
only by last-known-good protection, or one waiting to be deleted, is never moved
by the absence of a selecting tier.

### Credentials

Credentials follow the same custody model as SSH keys, and for the same reason:
the config file is read by people, copied into support tickets, and rewritten by
the settings API.

- `credentials.file` is preferred. It is an AWS shared-credentials format file
  that rclone reads itself, so the secret never enters the manager's memory.
- `credentials.env` names an environment variable.
- `credentials.command` is an argv array, never a shell string, run with a
  bounded timeout and a minimal environment.

Exactly one of the three per medium. There is **no schema field for a literal
key**: writing `access_key_id:` or `secret_access_key:` in the config is an
unknown field, and the config loader refuses the whole file before validation
even runs. That refusal is deliberate and is not going to be softened.

There is a fourth way to arrive at one of the three, for an operator who has
just been handed an access key by their provider and has none of them yet
(#594). It does not add a schema field and does not soften the refusal above:

```
retnd medium import-credentials --stdin
```

reads AWS shared-credentials text from standard input, writes it to a 0600 file
in an `s3_credentials` directory beside `config.yaml`, and prints an opaque id.
`medium add --credentials-id ID` then resolves that id, server-side, back to the
file's path, and what lands in the configuration is an ordinary
`credentials.file`. `POST /api/v1/storage-credentials` is the same door for the
wizard.

Two things about that command are deliberate and worth knowing. It takes the
material on **stdin** and there is no `--access-key-id` or `--secret-access-key`
flag anywhere on this surface, because a secret on a command line is in `ps`
output for every user on the box and in shell history. And it prints the id and
the fact that a file was written, and never the material: there is no read side
for it at all, so the only way to get a stored credential back is to be root on
the host, which is what the file's 0600 already assumes.

Credential files belong under private state (`/var/lib/retnd`), never
under the backup root. Nothing that leaves this process carries key material:
not a log line at any level, not an error message, not an API response, not the
redacted config export, not a recovery manifest, and not object metadata in your
bucket.

### Checking a medium before anything depends on it

Nothing in this product touched a bucket until a cycle carrying a real backup
did, which meant the first thing to discover a wrong region, a bucket that is
not there, a credentials file the daemon cannot read, or a policy that denies
`PutObject` was a move, in the middle of a cycle, after an artifact had already
been chosen to leave local disk. There is a test now:

```
retnd medium test-connection offsite_s3
```

and the same check sits behind a button on the settings form and under every
retention tier's destination picker, offered at the moment you point a tier at a
destination and before the save that starts sending backups there. It exits
non-zero when any check fails, so it composes into a deployment script.

The verb used to be `preflight` and still is: the same entry in the same
dispatch table, kept as an alias so anything scripted against it goes on
working. What changed in #622 is which name the product says first. The same
idea was called "Verify" in the browser, `preflight` on the command line and
"Test connection" on the source side of this same product, and one operator
learning three words for one button is two words too many.

It answers for the drive on this machine too, which used to have nothing to
test on the reasoning that no network was involved:

```
retnd medium test-connection local
```

A local destination fails in the shapes a remote one does, minus the credential,
and the report tells the three apart because they have three different fixes.
The path can be gone, which on a NAS is almost always a volume that did not
mount and looks like a working deployment right up to the first write: that
fails the `reach` step, classified `not_found`. It can be there and unwritable
by the user this service runs as, which in a container is usually the
bind-mount's owner: that fails `write`, classified `permission_denied`, and it
is a real probe write rather than a comparison of file modes, because ACLs,
group membership, read-only mounts and user namespaces all make a mode
comparison a guess. And the filesystem can be full, which is the one failure
that arrives while everything is configured perfectly: that fails a `space`
step, weighed against your own `capacity.safety_margin_bytes` and
`capacity.critical_free_bytes` rather than against a figure this product
invented, because a transfer already refuses to start into less than the margin.

Since #594 the same eight checks also run against a destination that is **not
declared yet**, which is what lets a destination be proved before it is written
down rather than after:

```
retnd medium test-connection --candidate offsite_s3 --bucket nas-backups \
        --region us-east-1 --prefix monthly --credentials-id 9b41c7e2
```

It writes no configuration whatever the report says. `medium add` runs exactly
this check before it writes and refuses to write when it fails, which is the
non-interactive equivalent of the wizard's Save button staying disabled;
`--no-verify` skips it and says in its own output that nothing was proven.

### A destination nobody ever proved says so, until somebody proves it

Until #636 that paragraph described only the first-party clients. The check
lived in `medium add` and in the wizard, so `POST /storage-mediums` accepted a
destination nobody had verified and answered 201, and there was no mark either:
a destination written unproven and one checked against a real bucket were the
same destination in every list, on every screen and in every command's output,
forever. That is the state #624 calls a hole rather than an escape hatch, on the
source side of the same product, and #628 had already closed it there.

So the check is the engine's now. `CreateStorageMedium` and
`UpdateStorageMedium` run the eight steps themselves and refuse with
`MEDIUM_CONNECTION_NOT_PROVEN`, whoever the caller is, and an edit is checked
when it changes anything about the destination: the endpoint, the region, the
bucket, the prefix, the credential reference, the storage class or the
verification class. Re-saving a destination unchanged runs no check, so an edit
form can press Save on a destination that is currently unreachable.

`--no-verify` is still there and still means what it meant, plus one thing:

```
connection_unverified: true
```

goes into that destination's entry in `config.yaml`, and stays there until a
test connection PASSES against it. `medium show` prints a `connection: not
verified` line for it, the destinations card draws a `never proven` badge and a
sentence under the row, and `GET /storage-mediums` carries
`connection_unverified`. A check that FAILS leaves the mark exactly where it
was, because "somebody pressed the button" is not the same claim as "this
bucket works".

Absence is not "unverified". Every configuration written before this field
existed says nothing, so a build that read silence as a mark would declare every
destination on every deployment unproven at the first upgrade, which is a
warning nobody can act on and therefore one everybody learns to ignore.

One consequence is worth knowing before you meet it. Clearing the mark is a
configuration write, so `medium test-connection <id>` now goes through the door
the other configuration writes go through: beside an engine serving this
deployment it is carried out there, and it is refused when nothing has said how
to reach that engine (`RETND_API_URL`). It used to answer from this
host's own file. `medium list` and `medium show` are unchanged and still read
locally, so looking at your own destinations works on a stock install.

The drive on this machine is out of it entirely. It is not declared, it cannot
be created, and there is no bucket behind it to prove, so it never carries the
mark.

### When a check fails on a medium your backups are already on

A preflight that fails on a medium nothing references yet costs you the next
move that would have used it, and nothing else. A preflight that fails on one
your backups are already on is a different situation, and this product treats it
as a REPORT and never as a state change (FR-30).

Nothing is deleted and nothing is marked lost. The copies on that medium read as
**unreachable**, which means this deployment currently has no way to ask about
them, and is a different sentence from "the copy is gone". No prune runs against
them, and no source copy anywhere is reclaimed on the strength of a placement
that could not be confirmed. `retnd medium show <id>` lists what is
there, per backup set, with a count of how many of those are the only confirmed
copy of their backup anywhere.

Editing the medium is allowed while it is failing, deliberately: a credential
that expired is exactly the thing you need to be able to fix. Removing it is
refused while any copy names it, and the refusal names the backup sets. Removing
the declaration would not delete those copies; it would leave this deployment
with no bucket, no endpoint and no credential to reach them with.

It writes. That is the point, and it is worth knowing before you run it against
production: a reachability ping is answered perfectly well by a wrong region, by
a policy that denies writes, and by an endpoint that accepts `storage_class` and
silently ignores it. So the preflight writes a small probe object with the
medium's own storage class, reads it back byte for byte, checks the class the
object actually landed in against the class the configuration claims, asks the
endpoint whether the medium's declared `upload_verification` can actually be
achieved there, and deletes the probe. The probe lives at a randomly named key
under a reserved `.retnd-preflight/` segment inside the medium's own
prefix, which no configured artifact can produce.

Eight checks, and each one names which of them failed and whose problem it is.
The two worth calling out:

- **`credentials` and `reach` are separate answers.** A credential this manager
  could not obtain is a question for this host: a file it cannot read, a variable
  that is not set, a command that did not run. A credential the endpoint rejected
  is a question for your provider. They used to be indistinguishable.
- **`verification` asks the endpoint rather than a table.** A medium declared
  `upload_verification: attested` cannot be served by any s3 endpoint this build
  talks to (see the section on that below), so the preflight reports the refusal
  and tells you to declare `readback`. A preflight that reported attested green
  would be lying about the one thing it exists to establish.

A medium on an archive storage class is refused at the `deliverable` check and
nothing is written at all, because a probe object on `DEEP_ARCHIVE` is billed for
a 180-day minimum for an answer this product already holds. That refusal is about
DELIVERY: declaring an archive-class medium to restore objects that are already
there stays legal.

Nothing in the report ever carries a credential, a path on this host, or the name
of an environment variable. The classified cause goes to the manager's log, where
your diagnostics already are.

Two things it does not prove, which are worth knowing before you read a green
result as a guarantee. The probe lives at its own key under the medium's prefix,
so a bucket policy scoped to the whole prefix is covered and one scoped per
backup set is not. And a bucket **lifecycle rule** can transition objects to an
archive class days after they are written, whichever class you declared and
whichever class the endpoint reported at the moment of the write; nothing
observable at write time tells those buckets apart, so a medium that passes here
can still end up holding objects that need a restore. The manager catches that
when a read is attempted rather than assuming it away.

### An upload never replaces an object I have no record of

Before this, an upload to a medium wrote over whatever was at the key. The key is
the same every time for one artifact (`<prefix>/<source>/<set>/<name>`), so that
was fine while the only thing that could be there was an earlier try of the same
move. It stopped being fine when a journal could be lost, rolled back to an older
backup, or shared: an installation that has no row for an object that is already
at its key would upload over it, and the set read complete. That includes the
route back to 0.8.1 in the incremental runbooks (a name the source writes again
after the way back is a new artifact to the journal), and a second installation
pointed at the same bucket and prefix.

Now every write to a medium goes through one check, for plaintext and encrypted
copies alike, for a copy from local disk, from another medium (the home moves,
tier moves, re-encryption and encrypting an existing copy are all this move), and
for the recovery target (which already refused an occupied key, and still does).

| What is at the key | What I do |
| --- | --- |
| Nothing | Write a random claim id into the journal (it is not secret and says nothing about you or the data), then write the object with that id as object metadata (`x-amz-meta-retnd-claim`). On S3 the write is conditional (`If-None-Match: *`), so the check and the write are one step: if somebody else's object lands in between, the endpoint refuses and nothing is replaced. |
| An object carrying this move's claim id (my own unfinished earlier attempt: a crash, or an answer that got lost) | Mine, so I write again. The new ciphertext of an encrypted copy differs from the old one, which is fine because it is verified by decrypting. If the answer to the very first conditional write was lost and the retry meets its own object, I read the id back and treat it as done instead of as a stranger. |
| An object the journal has a placement row for, on that medium at that key | Write again, as before. |
| An object with no claim id of mine, plaintext, of the artifact's size, whose bytes hash to the digest recorded for the artifact | The same copy. I write it again as before. Finding out costs one read of the object. |
| Anything else (other bytes, another size, a claim id that is not this move's, or an encrypted set, where I cannot tell by reading) | **Refused.** Nothing is written and nothing is deleted. |

A claim in the journal proves nothing by itself, because a stranger's object can
land after a failed upload: only the id on the object does. That is why a move
planned by 0.8.1 and still at its copy step when you upgrade has a claim with no
id. For such a move I cannot prove an object at the key is mine, so a plaintext
object with the artifact's own bytes goes on and anything else is refused, which
includes an encrypted copy that 0.8.1 had already started to write. If that
happens to you, the object may be the unfinished copy of this very move, or it may be
another installation's only copy of an older backup, and I can't tell which. Copy it
somewhere else (another key, bucket or folder) and check your copy, then delete the original so the next cycle
after the six hours writes the copy again. Keep your copy: the new upload is this artifact, not that older backup. Delete it only when you know you don't need it.
An encrypted copy whose answer was lost at a provider that drops object metadata ends
the same way, and is refused every six hours until somebody does this.

A refusal ends the move as ABANDONED with the reason on the row ("the destination
key is taken by an object this journal has no record of ..."). The local copy
stays and stays ACTIVE, the source of a medium to medium move is not touched and
is not downloaded (the check comes before any staging), no placement is written,
and the object on the medium is never marked damaged, because nothing says it is.
The cycle report counts it as refused and the move line in the event log says
why. I do not ask again for six hours (the journal remembers, so a restart does
not reset it), so a refused artifact costs one request and one journal row per
six hours, with no upload and no egress. The one exception is the read-back for
plaintext, which only happens when the object has the artifact's size, and only
once for an object that does not change (I remember its last-written time).

I chose a refusal over storing the copy under another free key. A second key per
artifact is a second naming scheme that recovery, scrub and anything that reads
the bucket without me would have to know about, and it hides the real question:
somebody else's object is sitting where this artifact belongs.

What to do with a refusal:

- The object is an older backup you want to keep: that object may be the only copy
  of an older backup. Copy it somewhere else (another key, bucket or folder) and check your copy, then delete the original. Keep your copy: the new upload is this artifact, not that older backup. Delete it only when you know you don't need it. The next cycle after the six hours uploads the artifact.
- The object is not needed: delete it, with the same wait.
- You want to leave it: do nothing. The artifact stays on local disk only, and
  the move line keeps saying so.
- `retnd catalog rebuild` brings back the artifact rows and the local copies. It
  reports copies on mediums and does not adopt them (a sidecar is a proposal), so
  it does not clear a refusal by itself. A plaintext copy that is the very same
  bytes is recognised by the read-back above, with no operator step.

**It does not stay hidden.** A refused copy leaves the local copy as the only one,
so the set reads DEGRADED (one state for as long as the refusal stands, not one per
retry; the age counts from the first refusal), `retnd status` names it,
`retnd artifacts <id>` prints `offsite_copy: REFUSED on <medium>` with the reason
and the next step, the artifact page shows the same card, `retnd run` prints a line
naming each such file (the exit code follows the rule for any file that did not get
its offsite copy), and the alert for the set fires once and resolves when the
refusal clears.

**What this does not close.** The condition is the endpoint's, and what is known
about it comes from each provider's own documentation, not from running against
them. Only MinIO has been run here.

| Provider | `If-None-Match: *` on a write | Object metadata | Status |
| --- | --- | --- | --- |
| MinIO | honoured, tested here | kept, tested here | tried |
| AWS S3 | honoured (documented) | kept | not tried |
| Cloudflare R2 | honoured (documented) | kept | not tried |
| Wasabi | seems to be honoured | kept | not tried, not documented clearly |
| Backblaze B2 (S3 API) | answers 501 | kept | not tried |
| Google Cloud Storage (S3 interoperability) | reportedly ignored without an error | uses its own header prefix, so the claim id may not come back | not tried |

Multipart uploads (objects of 200 MiB and more, rclone's default) are conditional too: the header
applies when the upload is completed, and MinIO answers a completion over a taken key with the same
412, so I report a conflict and nothing is replaced. A completion whose answer was lost is treated
like any other lost answer: the next try finds the claim id on the finished object and carries on, with one
object and the right hash (both tried against MinIO). Whether AWS, R2, Wasabi, B2 or GCS enforce
`If-None-Match` on completing a multipart upload is not tried and is not assumed: for them the
check just before the upload is all a large object has.

An endpoint that answers 501 makes me send the object once more without the header,
and then remember that for the medium for as long as the process lives, so only the
first upload per process goes out twice. An endpoint that ignores the header
silently gets the write unconditionally, and then only the check just before holds:
a writer that lands between my one request and my upload can be replaced. Where the
claim id does not come back (GCS, perhaps), my own earlier attempt looks like a
stranger and is refused, with the advice above. A local-directory medium has no
metadata: I write the object under a temporary name and link it into place, which
fails if the key is taken, so check and write are one step there too. The claim id
goes into a small side file next to the object (`<key>.retnd-claim.<12 hex>`, named after the start of the id so two installations never share one, holding the id with the
object's size and modification time), written after I know the key is free and before the link, so a crash right
after it still leaves proof that the object is mine. A listing does not show the
side file and deleting the object through me removes it. If somebody replaces the
object by hand, the size or time stops matching and it reads as a stranger's.

A folder on a filesystem without hard links (exFAT, FAT, some SMB shares) refuses the link.
When the link is refused for any reason other than "that name exists", I reserve the name
with an exclusive create (an empty file under the final name, so a stranger still can't
slip in), then rename the finished temporary file over it. A crash between the two leaves
an empty file under the final name and the side file next to it: I read that as my own
reservation (size 0 plus my claim id), never as a good copy and never as a stranger's, and
the next try renames over it. An empty file under the name with my side file next to it reads as mine (there are no bytes to lose); without my side file it is a stranger's. The side file keeps the previous line while a re-upload runs, so
an encrypted copy killed between the side file and the rename is still recognised as mine and
resumed. The temporary file carries the first twelve characters of the claim id in its name
(`.retnd-<claim>-<random>.partial`), so a `.partial` as big as the backup that a crash
left behind can be told from anything else: the next upload of that move removes it, and so does
the daemon's scheduled scrub once no move holds that claim. Only a crash's leftovers older than a day go: the sweep skips any file whose change time (ctime) is younger than 24 hours, so another installation's upload in progress in a shared folder is never touched. Where the platform has no usable change time nothing is deleted and the file is listed. exFAT keeps no change time, so after a remount a leftover can go before it is a day old (no upload survives a remount, so nothing is at risk). A `.partial` that is not named like that is not mine, is
not removed and is listed as an unknown object. Names of 101 bytes and more get a shorter
side-file and temporary name (a hash of the object's name), so a 255 byte file name still works.
I ran this on a real vfat and a real exFAT loop mount (see the pull request for the result).

If you look at a local-directory backup folder you will see these `<key>.retnd-claim.<12 hex>` files
next to the objects, and short-lived `<key>.retnd-<hex>.partial` files while an upload runs.
They are mine, they hold no backup data (the claim file is one line of text), and nothing
reads them once a move is done. Deleting a claim file is safe: the only effect is on a copy
whose upload was interrupted and has not been verified yet, which I can then no longer prove is
mine, so the next try refuses it with the advice above instead of resuming it. A `.partial`
file left by a crash is safe to delete too. Going back to 0.8.1 leaves them alone: I read its
listing code (`internal/revalidate/listing.go`), which is used only by scrub. It lists every key
under the set's namespace that no placement names, so these files show up as
`scrub_unknown_object` lines and entries in the scrub report, like any stray file. 0.8.1
never uploads them, deletes them or counts them as copies, and a catalog rebuild does not
read the listing. I did not run the 0.8.1 binary for this.
The daemon's scheduled scrub already lists objects no placement names (`scrub_unknown_object`), so
a stranger on the medium is visible without waiting for a move to trip over it (the `retnd scrub`
command does not reach a medium).

**Versioned buckets and object lock.** The check looks at the current version of
the key. A current object (locked or not) is refused, and every version stays as
it was. If the current version is a delete marker the key reads as free: I write a
new version on top and the older ones stay, noncurrent but readable by version id
(MinIO, tested; I have not run this against AWS itself). A locked object stays
locked: I only delete a key whose object carries this move's own claim id, and a
refused move sends no delete at all. A copy I did write into a bucket with a default retention
is locked by that retention like any object, so discarding a failed copy there can
only add a delete marker.

**What it costs.** One HEAD per upload, for the first try of a move. A resumed
move already holds its claim and asks nothing, a refused artifact costs one HEAD
per six hours. On S3 the HEAD is billed like a GET (the storage cost comparison
takes your own count of operations, so nothing in it changes, and no figure on a
medium or a restore is a price). The request is made by the same transport that
makes the others; no new host, no new data leaves this machine.

## The disclosure, and what you are agreeing to

Mapping a tier of a backup-affecting chain to a non-local medium is a
configuration change that the UI and the CLI put in front of you once, before the
first save that does it. What it says is the thing worth understanding:

> Artifacts selected only by that tier will live only on that medium, and the NAS
> copy will be deleted after the upload has been verified.

That is the whole point of the feature and it is also the part that can lose you
data if the medium is not what you think it is. After you acknowledge it, moves
run automatically as declared policy. There is no per-move confirmation, in the
same way there is no per-delete confirmation for the remote-source deletion you
already consented to.

Remapping a tier back to `local` is legal and plans moves in the other direction.
The move engine does not care which way it is going. Your provider will charge
you egress for coming home, and the disclosure says so.

## The verification ladder, and what each rung costs

"Verified" stops being one thing the moment the bytes are not on a disk you can
re-read for free.

| Class | What it proves | What it costs |
| --- | --- | --- |
| `content` (read-back) | The bytes on the medium hash to the SHA-256 the journal recorded | One full download per move: time, plus egress, plus two metadata calls. See below. A move a restart picks up pays for a second download. On an archive class, a restore first. |
| `attested` | The provider's stored full-object checksum equals the recorded SHA-256 | One metadata call, no egress. Trusts the endpoint to implement S3 checksum semantics honestly. |
| `existence` | The object exists with the recorded size | One HEAD request |

The rules that matter:

- A move reaches VERIFIED at `content` class by default. The copy that was just
  uploaded is downloaded back and re-hashed against the SHA-256 recorded when
  the artifact was ingested, while the source copy is still there, and the
  source is deleted only after that verdict is durably recorded.
- **A move at `content` class downloads the object once, and a move a restart
  picks up downloads it again.** The manager will not delete your source copy
  without a content-class verdict about the destination that is valid at that
  instant, and it asks for one unconditionally, immediately before the delete.
  Where that verdict comes from is the whole of the cost:

  - On a move that runs start to finish in one pass, it is the read that reached
    VERIFIED moments earlier, plus two HEAD requests: one taken immediately
    before that read, and one immediately before the delete (a third HEAD,
    before the upload, says the key is free; see "An upload never replaces an
    object I have no record of"). If the object's
    size, last-modified time or storage class has moved between the two, or the
    endpoint reports no last-modified time at all, or more than two minutes have
    passed, the manager downloads the object again rather than act on the older
    reading. **One artifact's worth of egress per move** is the number to budget.
  - On a move interrupted by a crash and picked up later, there is no such
    reading to stand on, and there deliberately cannot be one: `VERIFIED` may
    have been written weeks ago, and a bucket lifecycle rule, an expired restore
    window or an overwrite in the meantime is exactly what the check is for. That
    move downloads the object in full, every cycle, until it can finish. **Budget
    a second artifact's worth of egress for any move you see resume.**

  `attested` would avoid the download entirely and does not work on `s3` in this
  build; see below.
- `existence` is never sufficient to delete a source. Not ever, not with any
  setting.
- Periodic revalidation checks medium placements at `existence` class only.
  Stronger re-verification of a medium placement is something you ask for,
  because anything that costs egress must never happen silently. A revalidation
  pass that could only reach `existence` is reported as `existence`, and never as
  the artifact having been "revalidated" in the sense a local artifact is.
- An artifact on `GLACIER` or `DEEP_ARCHIVE` is `existence`-checkable only, until
  an explicit restore makes anything stronger possible.
- **The scheduled scrub runs this, and `retnd scrub` runs it by hand.** The
  daemon (and the web host) check each copy on its own schedule, which lives on
  the copy: `next_due_at` in the journal, not the artifact row's clock, so a
  reconciliation or a catalog rebuild cannot make a copy nobody re-read look
  fresh. A rebuilt catalog reads `unknown` and every copy in it is due. The
  result is recorded on the copy with the class that ran, and `Content verified`
  only ever moves when the bytes were read. A copy in an archive class is
  recorded as `requires_restore`: I never read it and never start a restore.
  `retnd scrub --content --allow-egress` reads a copy on a medium in full, and
  without both flags the read is refused.
  The schedule is the `assurance:` policy: `assurance.scrub.cadence` (weekly
  unless you say otherwise) is how often a copy is owed a look, and
  `assurance.scrub.strategy` says what the look is (`auto` and `content` re-hash
  a local copy, `existence` does not). A default install scrubs with no other
  configuration. A set's older `revalidation:` block still works, and when it
  turns hashing or a restore hook on it wins over the policy for that set.
  Changing the cadence changes what is due on the next tick, and `/assurance/due`
  reads the same per-copy schedule the scrub keeps.
  Pacing is bounded: two full reads at once overall and one per destination by
  default (`assurance.max_concurrent_full_reads` and `max_per_destination`,
  read when the serving process starts), jitter on every due time, and a
  capped backoff for a copy that fails or cannot be reached. A copy that fails
  three scheduled checks in a row degrades its set's health, and the next
  passing check clears that. You hear about it through the alerts you already
  have (`SCRUB_FAILING`, once when the episode opens and a clear when it ends,
  with `SCRUB_OVERDUE` for a copy nobody is getting to) and, if you want more,
  through a script of your own: put `NAME.local.sh` scripts in
  `assurance-after/sets/<source>/<set>` or `assurance-after/global` under the
  workflow root and they run once when the episode opens (`ASSURANCE_EVENT` is
  `scrub_failing`) and once when it closes (`scrub_recovered`), with the same
  custody, shell verification and runner container as any other hook. That
  directory is not the set's `after_dir`, whose scripts undo what a `before`
  hook did to the source machine and have no business running because a scrub
  failed. A set held for editing is skipped, and the skip is reported.
- **A recovery test proves a copy is usable, and the validator is your script.**
  Put one `NAME.local.sh` in `recovery-test/<source>/<set>` under the workflow
  root. The engine recovers the newest known good copy to a private staging
  directory, reads it back and checks its digest against the one recorded for
  the artifact, and only then runs your script with `RECOVERY_TEST_FILE` (the
  path), `RECOVERY_TEST_ARTIFACT`, `RECOVERY_TEST_DIGEST` and
  `RECOVERY_TEST_SIZE` set. It records the result together with the name and
  the hash of the script that ran. Your script never writes the claim: a script
  that exits 0 without opening the file still cannot make a pass out of bytes
  that did not match. The script starts with a small environment (those
  variables, the product's `RETND_*` facts and a baseline `PATH`); the set's
  workflow variables and secrets reach it only under `validator_env: workflow` (or a custom validator's own `env: workflow`)
  (see the recovery guide). The runner's container cannot see the staging directory
  unless you declare it with `--hook-mount`, and a script that cannot see the
  file fails rather than passing. A set with no such directory reads `not
  configured`, which is not a pass and not a failure. A failing test runs the
  same `assurance-after` scripts the scrub does, with `ASSURANCE_EVENT` set to
  `recovery_test_failed` and, when it passes again, `recovery_test_recovered`.


- **The daemon's scheduled scrub also asks each medium what it holds, and tells you about anything
  the journal does not know.** The journal is still the only thing that says
  what is a copy: the scrub checks the keys the journal records and nothing
  else, so an object sitting at some other key can never stand in for a copy
  that has gone missing, and a copy that is missing is still a failed copy, counted
  once, with one `scrub_failure` line. What the listing adds is the other
  direction. For each medium that holds or held a copy for the set, the scrub
  lists the set's own namespace (`<prefix>/<source>/<set>/`) and reports every
  object whose key no placement names, as a `scrub_unknown_object` line, a count
  in the summary, and an `unknown_objects` entry in the scrub report. It
  only reports: it never reads or moves an object, and it deletes nothing apart from my own
  temporary files (see the local-directory notes above). It is not a failure of any copy. A medium I could not list (the store cannot, or the listing
  failed) is said so in `unlisted` and a `scrub_unlisted` line, so a quiet result
  is never mistaken for a clean one. A scheduled pass lists only when it checked
  something, and a forced pass always lists, because a listing is a billed
  request per medium. An upload that finished just before its placement was
  recorded can show up once and clear on the next pass.
- **A tier whose medium writes an archive class cannot take delivery of an
  artifact, and the move is refused before anything is uploaded.** Both settings
  `upload_verification` accepts need the object read back, a freshly written
  object on `GLACIER` or `DEEP_ARCHIVE` cannot be read until somebody asks for a
  restore, and nothing asks to restore an object that did not exist a second
  ago. So the answer is knowable from the configuration alone and the manager
  gives it for free, in the cycle report, every cycle, rather than uploading and
  discarding a copy to find out. That matters because `DEEP_ARCHIVE` has a
  180-day minimum billable duration: a copy deleted the second after it lands is
  still charged for six months. Issue #428 tracks what the eventual answer
  should be.

### `upload_verification: attested` and rclone's s3 backend

`attested` trades a download for trust in the endpoint. The trust is real and
worth saying plainly: an endpoint that lies about checksums can cause your local
copy to be deleted against a bad upload.

It also does not work on `s3` in this build, and **the config is now refused at
load rather than at the move**. rclone v1.75.0's s3 backend reports exactly one
hash capability, MD5 (`backend/s3.Fs.Hashes()` returns `hash.Set(hash.MD5)`), so
it cannot produce a full-object SHA-256 attestation at all. There is nothing an
s3 medium could ever do to satisfy the class.

Until recently `retnd check` accepted `upload_verification: attested`
and the refusal arrived from the move engine instead: after the upload, at the
verification step, on every cycle, forever, in a log line. `Validate` now names
the reason and names `readback` as the way out, and `check` fails. Nothing about
that is a fall back to `existence`, and nothing about it is a silent fall
forward to a download you did not budget for.

An ETag is not a checksum and is never compared to one here. Multipart uploads
and server-side encryption both make an ETag something other than the object's
MD5, so the product does not treat it as content in any code path.

## Archive classes and restore time

`GLACIER` and `DEEP_ARCHIVE` are cheap because reading them is slow and billed.
The manager tells you what it knows and refuses to invent the rest.

**Read #428 before configuring a tier on one of these.** The vocabulary below
is real and the restore operation is real, and they apply to a copy that is
already on an archive class. What does not work yet is getting a copy THERE
through a tier's `medium` key, because the move would have to delete a local
copy against a destination nothing can read back. The manager refuses that,
loudly, and leaves the artifact where it is.

Each placement carries an access state, and the vocabulary is closed:

| State | Means |
| --- | --- |
| `immediate` | Local disk, or a non-archive storage class. Read it now. |
| `requires_restore` | An archive class with no restore in progress. It is there, and you cannot read it until you ask for it back. |
| `restoring` | A restore has been initiated. S3 reports no percentage, so none is shown. |
| `unreachable` | The medium cannot currently be reached. This is not the same as the artifact being gone, and it is deliberately a different word. |

A restore is an explicit, durable operation. You name the artifact, the
placement, and how many days you want the restored copy to stay available. It is
recorded before anything happens and survives a restart like every other
operation. Reading an artifact never starts a restore as a side effect, so
nothing here can generate a retrieval bill you did not ask for.

When S3 reports the restore's expiry date, you see it. Until it does, the surface
says a restore is in progress and that the provider reports no progress, which is
the truth. No ETA is invented, because there is none to compute.

**No cost figures appear on a medium or a restore.** (The one place money is shown is the storage cost comparison, #1827: cited list prices and your own entries, see `docs/storage-costs.md`.) The manager has no price list and no
knowledge of your negotiated rates, so it serves what it holds: bytes, storage
class, and a plain statement that retrieval from this class is billed by your
provider. Multiplying a guess by a guess and printing it in an operator console
is how people make expensive decisions confidently, so this product does not do
it.

### What a scrub and a recovery do with an archive copy

A scheduled scrub never thaws, and never downloads. Against a storage medium the strongest
thing an unattended pass will do is an existence check, which asks the provider whether an
object of the right size is at that key and reads none of its bytes. That is why a copy
that has only ever been scrubbed reads **Existence checked**, and never **Content
verified**: nothing read it.

An archive-class copy is recorded as `requires_restore`, with no thaw started and no cost
incurred, and it never counts toward a satisfied assurance policy. Recovering it is a
decision a person makes: `retnd recover` refuses a chargeable or archived copy and names
what reading it takes, and only `--acknowledge-cost` (or the cost box in the browser)
starts exactly one provider request. When you would rather do the two steps yourself,
`retnd restore` first, wait for the provider, then `recover`; the order does not change and
neither step is done for you on a timer.

## Things the manager deliberately does not manage

- **Bucket lifecycle rules, object lock and versioning.** The manager is the only
  retention authority. Setting a lifecycle rule on a managed bucket forks
  retention truth into a system the manager cannot see, and it is unsupported
  interference rather than a feature.
- **Encryption through rclone's `crypt` backend.** It is registered and not wired up,
  because it derives its cipher from an rclone password rather than a key this product
  holds, so the product could not tell you which key a copy needs. Encryption of retained
  copies is a different feature (a backup set's `retained_copy_encryption`, EPIC N, written
  up in [encrypted copies](encrypted-copies.md)) and it has these properties on a medium:
  - **A tier that leaves the artifact only on a medium leaves only the encrypted copy.**
    The disclosure above says the NAS copy is deleted once the upload is verified. With
    encryption required, what remains is ciphertext, and opening it needs the key.
  - **It protects content, not names.** The object key is still
    `<prefix>/<source>/<set>/<artifact-name>`, so whoever holds the bucket can read the
    names, sizes and timestamps of your backups and cannot read what is in them.
  - **Deleting an encrypted copy needs no key.** Retention judges the object by its stored
    size and, where the endpoint can attest one, its stored checksum, never by reading it.
  - **An unattended scrub never decrypts.** It HEADs the object against its stored size.
    `retnd validate --content` decrypts, needs the key, and says "could not check" when it
    does not have it. It never falls back to a weaker answer.
  - **A rotation changes the key for new copies only.** Older copies keep opening through
    the key id recorded against them, and a key is retired only when no active copy still
    records it. The refusal names the copies.
  - **Moving an encrypted copy to another medium copies the same ciphertext** and accepts
    the destination only after decrypting it with the key it was written under. Moving one
    back to local disk is refused: a local copy is plaintext, so that is a restore.
- **Per-backup-set medium overrides.** Mediums bind to tiers, and tiers are
  global. A per-set override is the same larger change a per-set retention policy
  already deferred, and the two stay deferred together.

## Upgrading into this

A deployment whose config names no medium behaves exactly as it did before this
existed: the same validation outcomes, the same retention verdicts, the same API
responses apart from fields that are simply new, and the same CLI output. That is
not a hope, it is a gate: `core/tests/compat` captures all of those surfaces from
a medium-free deployment and compares them against a checked-in baseline on every
build, and `scripts/compat/selftest.sh` proves each of those comparisons can
actually fail.

The other side of it, a deployment that DOES name a medium, has a gate of its
own: `core/tests/conformance` runs the three-tier chain against a real S3
endpoint, watches the "at least one verified copy at every instant" rule at
every event that could break it, and `scripts/conformance/selftest.sh` proves
that watch can fire. `docs/conformance/epic-e-matrix.md` is the ledger of
which parts of the EPIC are checked that way today and which are not, and
the two limits at the top of this page are in it as rows that are
deliberately not green.

A settings save will not write a `storage_mediums:`, `medium:` or
`default_storage_medium:` key into a config that never had one. Downgrading to an older binary after the schema has
moved forward fails closed, exactly as it always has.
