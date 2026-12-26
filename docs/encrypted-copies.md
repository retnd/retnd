# Encrypted retained copies

This is the operations guide for retained-copy encryption (EPIC N, #967, and the encryption
suites of EPIC T, #1310): what it does to your bytes, what it leaves readable, who holds the
key, and what happens if you lose it. The decisions behind it are in
[ADR 0027](adr/0027-streaming-aead-format-and-the-upload-seam.md),
[ADR 0028](adr/0028-what-encrypted-copies-prove-and-what-they-leave-visible.md) and
[ADR 0033](adr/0033-encryption-suite-agility.md). The
byte-for-byte recovery steps for a machine with nothing on it are in
[recovery without a terminal](recovery-without-a-terminal.md#6-an-encrypted-copy-has-to-be-opened-on-a-machine-with-no-state).

I wrote this against what is in the code. Where the code does not do something yet, the
section says so instead of describing the plan.

## The short version

- It is off until you turn it on, and off is byte-for-byte what it was before.
- When a backup set requires it, the copy sent to a storage medium is written as an
  [age](https://c2sp.org/age) v1 file under an **encryption suite**: the suite of your active
  key unless you pin one, and `age-pq/v1` for a first key. Your local copy stays plaintext.
- The key is generated and kept by the product ("managed"), and you export a **recovery
  bundle** and keep it somewhere that is not this machine.
- **If you lose the key, you lose the encrypted copies.** There is no reset, no recovery
  and no support path that recreates it.
- Encryption hides what is inside an object. It does not hide the object's name, and it
  does not hide the name of the source or the backup set.

## What is encrypted, and what is not

| Thing | Encrypted? |
|---|---|
| A retained copy on a storage medium, for a set whose resolved policy is `required` | Yes. The object is an age v1 file, written under the suite the copy records ([below](#encryption-suites)). |
| The local copy under the set's `local_path` | No. Local copies are plaintext by design: the point is a readable local copy beside an unreadable off-site one. If a retention tier removes the local copy once the upload is verified (the storage-mediums disclosure), the encrypted copy is then the only one, and the key is all that stands between you and it. |
| The producer's artifact, at the source | Never touched. Encryption is a copy transform. Nothing rewrites, renames or re-encrypts what a producer wrote. |
| The object **name** on the medium | **No.** It stays `<prefix>/<source>/<backup set>/<artifact name>`. |
| The recovery sidecar beside the local copy (`<name>.manifest.json`) | **No.** It is plain JSON. It stays with the local copy, because the move engine writes no `.manifest/` object to the medium. For an encrypted copy it adds the suite id (`format_id`), the key id (never a key), the plaintext digest and size, the stored-bytes digest and size, and when the copy last decrypted to the artifact. |
| A copy that was already on a medium in plaintext before you turned this on | **Not until you ask.** Turning the policy on does not touch existing copies, and the retention cycle never does. `retnd encryption encrypt-existing` is the one thing that encrypts them ([below](#encrypting-copies-that-already-exist)). |
| An incremental (`kopia`) set | Not by this feature. Its repository is already encrypted by its own format under the repository passphrase, and `required` on it layers nothing on top (ADR 0028). The policy answers `satisfied_by: "repository"` for such a set (`GET /encryption/policy`, `retnd encryption policy`), and key-custody health and the metrics gauge do not count it. |

### A generated repository passphrase

An incremental set's repository domain can have its passphrase generated rather than
referenced: `retnd repository create <domain> --isolation shared|isolated --generate-passphrase`,
or `generate_passphrase: true` on `POST /repositories` (#1701). I draw 32 bytes from
`crypto/rand` and write them once, hex encoded, to `repository_passphrases/<domain>.passphrase`
beside `config.yaml`, a 0600 file in a 0700 directory, never under the backup root. The domain
declares that file as its `passphrase.file`. `key_encryption` is not used for it (ADR 0037 says
why), and the passphrase never shows up in a response, a log line, a metric, an event or an error.

A key that only lives on the machine it protects dies with that machine, so the domain reads
`DEGRADED` until you run `retnd repository passphrase export <domain> --to <file>` (or
`POST /repositories/{domain}/passphrase/export`, behind the same gate and password as a
recovery bundle export), keep that file somewhere else, and run
`retnd repository passphrase confirm-export <domain>`. The custody record sits beside the
passphrase as `<domain>.custody.json` and holds three timestamps and nothing else.

### Object names are visible, and that matters when you choose a destination

Whoever holds the bucket can list it. With encryption on they can read the source name,
the backup-set name, each file name, the size (the plaintext size plus the age header and
16 bytes per 64 KiB) and the timestamps. They cannot read what is in the file. The recovery
sidecar is plain JSON too, but it sits beside the local copy and is not uploaded to the
medium. If the names themselves are sensitive, put nothing sensitive in them, or pick a
destination you trust with them. The layout does not change for encrypted copies, because
changing it would orphan every plaintext object already in the bucket (ADR 0028).

The plaintext digest in the sidecar also lets anyone who can read that file and already has a
candidate file check whether it is the one you backed up. That is a property of keeping the digest where
a recovery with no database can find it.

## Two digests

An encrypted copy has two different digests, and the product keeps them in different
places so they cannot be mixed up:

| Digest | Column | What it hashes |
|---|---|---|
| plaintext | `artifacts.local_hash` (and `placements.hash` on every copy) | The artifact. What a restore has to reproduce. Never overwritten by an encryption step. |
| stored bytes | `placement_encryption.stored_hash`, with `stored_hash_alg` and `stored_size` | The bytes at the object key: the age header plus the ciphertext. Written only by the attempt that finished and committed the copy. |

The sizes follow the same split: `placements.size_bytes` is the plaintext size on every
copy, and `stored_size` is the size of the object at the key. Anything that checks an
encrypted copy's object against the journal (the existence check, the identity check before
an old copy is deleted after a move or a re-encryption) compares it with `stored_size`,
never with the plaintext size (ADR 0033, "The size of an encrypted copy").

Encryption is not deterministic, so two encryptions of one artifact never produce the same
stored bytes. A retry is a new encryption, never a resumed one, and nothing compares a
recorded stored-bytes digest to a freshly encrypted object.

**What "verified" means here.** `verification_class: content` on an encrypted copy means a
streaming decrypt whose plaintext digest equals `artifacts.local_hash`. "Encrypted" alone
says only that the object is ciphertext. If the key cannot be found, the check says it
could not run. It does not fall back to a weaker answer.

## Smart defaults, and the things you do not choose

The whole operator surface is a **mode**, a **key provider** and, deployment-wide only, a
**suite**.

```yaml
retained_copy_encryption:
  mode: required          # off (the default, and what you get if you write nothing) | required
  suite: default          # default (the active key's suite; age-pq/v1 for a first key) | age/v1 | age-pq/v1
  key_provider:
    managed: true         # or external: { file: ... } / { env: ... } / { command: [...] }

sources:
  - id: production
    backup_sets:
      - id: nightly
        retained_copy_encryption:
          mode: inherit   # inherit (default) | off | required; and a key_provider if you want one
```

The suite is the one cryptographic choice you get, and it is a choice between whole
constructions the build already ships, never a set of parameters. There is no cipher, nonce
length, chunk size or KDF cost setting at either level, and no per-set suite: a per-set suite
would mean a per-set key and a per-set bundle to keep, which is the burden this feature exists
to avoid. Writing nothing is the same as writing `suite: default`, which means "keep the suite of
the active key": an upgrade never changes the suite your copies are written under, and a
deployment with no key yet gets the build's default, `age-pq/v1`, when its first key is made. The config reader rejects
unknown fields, so a per-set rotation cadence, chunk size or suite is refused outright rather
than ignored.

`retnd encryption policy` shows what each set resolves to. Most of what follows is also a button in
the web UI (Settings, then "Retained-copy encryption", and a card under Retention on each
backup set's page). Some of it has no button: `encrypt-existing` and `reencrypt --from-local` are command and API
only, and `decrypt` and `key import` are terminal only. Keeping the reference a replaced key provider leaves behind is a box in the browser, on the
deployment's provider and on a set's own. Each copy shows as Plaintext, or Encrypted beside a second chip (Verified
recoverable, Not decrypt-verified, Key missing or Decrypt failed) on a backup's own page, where
the plaintext digest and each copy's stored-bytes digest are also listed under their own names.
The Backups list gets an Encryption column only when a copy on it is encrypted.

### A change you cannot take back by rolling back the version

A `config.yaml` that carries `retained_copy_encryption:` needs 0.8.0 or newer. 0.7.2 and every
earlier build cannot read it at all: the config reader refuses an unknown field. That is the
one-way door the [changelog](../CHANGELOG.md) names. Do not write the key until going back to
0.7.2 is off the table, and keep a copy of the previous `config.yaml` if you want a way out.

`suite:` is a second door of the same kind. A file that writes it cannot be read by a build
that predates suites (0.7.2 and older, and any development build of EPIC N alone). If
you never write the field you get the build's default and no door at all.

`previous_external_keys` is a third door, and only a deployment that uses `--keep-previous` ever
walks through it: a build from before it refuses a file that carries the key, and the way back is
deleting the key from `config.yaml` by hand, which also means those references no longer open the
old copies, so do it only once nothing records the keys they yielded.

## Encryption suites

A suite names a whole construction from an established library: the container, the kind of
key that opens it, and the payload cipher. Every encrypted copy records the suite it was
written under (its `format_id`, in the journal and in the sidecar beside the local copy), and that record
decides how the copy is opened, never the policy of the day. This build ships two, both from
`filippo.io/age`, both read by the stock `age` tool:

| Suite | Status | What the product says about it (its `Describe()` sentence, word for word) |
|---|---|---|
| `age-pq/v1` | supported, **the default for a first key** | "age v1 file, one ML-KEM-768 + X25519 hybrid recipient, ChaCha20-Poly1305 in 64 KiB authenticated chunks. 128-bit security level, post-quantum key establishment. Not AES, not FIPS-validated. Opens with `age -d -i key.txt` (age 1.3 or newer)." |
| `age/v1` | supported | "age v1 file, one X25519 recipient, ChaCha20-Poly1305 in 64 KiB authenticated chunks. 128-bit security level. Not post-quantum. Opens with `age -d -i key.txt`." |

That sentence is the only thing any surface says about a suite: `retnd encryption suites`,
`GET /api/v1/encryption/suites`, the Suite choice on the Settings card and this table print the
same words, and a test holds them to the code. I would rather print less than the code can
back.

**Why `age-pq/v1` is the default.** The threat an off-site copy actually faces over ten years is
whoever holds the bucket keeping the ciphertext and waiting. `age-pq/v1` wraps each copy's file
key under a hybrid of ML-KEM-768 and X25519, so recorded ciphertext stays closed even if one day
the curve falls to a quantum computer, as long as ML-KEM holds (and the other way round). It adds
no module to the build, and a clean machine still opens a copy with `age -d`. What it does and
does not meet, plainly:

| Property | `age-pq/v1` |
|---|---|
| Authenticated encryption per 64 KiB chunk, with position and the end of the file bound into every tag | meets it |
| Key establishment that survives a quantum adversary recording ciphertext today | meets it (hybrid ML-KEM-768 + X25519) |
| Security level | 128-bit, because age's file key is 16 bytes whatever the payload cipher |
| AES | does not use it (ChaCha20-Poly1305, which is also the faster choice on NAS processors without AES instructions) |
| A FIPS 140-3 validated module | does not meet it, and the product makes no FIPS claim for any suite |
| CNSA 2.0 parameters | does not meet them (they ask for ML-KEM-1024 and AES-256) |
| Opens on a clean machine with a stock tool | meets it, with `age` 1.3 or newer |

The product does not call any suite "military-grade" or "256-bit", on any surface, because no standard stands behind the first and no age suite can honestly claim the second; it prints the `Describe()` sentence above instead.

### Status: supported, deprecated, retired

A suite carries one of three statuses in the build's own table. None is ever removed while a
copy records it.

- **supported**: new copies may be written under it, and its copies read, verify and move
  as usual (`retnd recover` does not decrypt, see below).
- **deprecated**: still reads and still writes, and the health report reads degraded, in words
  like "12 active copies are under age/v1, a deprecated suite; retirement announced for version
  0.9.0" (or "... and the active key are ..." when your key is under it too), so you know to
  move off it. The Dashboard line carries a **Re-encrypt under current suite** button. A
  `suite:` pinned to it loads, and health says so.
- **retired**: reads only. Decrypt-verify, scrub, moving its ciphertext, and `retnd encryption
  decrypt` all keep working on its copies, but no new copy is written under it, a
  `suite:` pinned to it is refused at load, and health stays degraded while any active copy
  records it. A build that removes a suite is a major version, and only once no copy records it.

Both suites in this build are supported. The statuses are there so that the day one has to go,
nothing you already stored is orphaned.

### Changing the suite: choose, rotate, export, confirm

A key belongs to one suite, and there is still one active managed key at a time. New copies go
under the active key only when it belongs to **the policy's suite**, never under whatever key
happens to be active, and the product never mints a key behind your back. So a change of suite is four steps, and the Settings
card walks you through them in one "Change the suite" dialog, in this order:

1. **Choose.** `retnd encryption policy patch --suite age-pq/v1` (or pick it in the Suite choice
   on the card). When no active key belongs to that suite, the answer carries `rotation_needed`
   and the exact `retnd encryption key rotate --suite age-pq/v1` command, and the terminal says
   "no active key for suite age-pq/v1 yet, so copies are refused until you run" it. Nothing is
   written to the key store.
2. **Rotate.** `retnd encryption key rotate --suite age-pq/v1` mints the new suite's key and
   supersedes the old suite's active key in the same write, so there is still exactly one key new
   copies go under.
3. **Export.** `retnd encryption key export <new-key-id> --out <file>`, somewhere that is not
   this machine.
4. **Confirm.** `retnd encryption key confirm <new-key-id>`. Until you do, health carries the "no
   confirmed recovery bundle" state for the new key.

Between steps 1 and 2 a `required` set's new copies are **refused, not downgraded**: "no active
key for suite age-pq/v1; run `retnd encryption key rotate --suite age-pq/v1`". The refusal comes
before anything destructive, so the local copy stays and the source is not deleted. If you leave
the dialog half way, the card and the Dashboard keep saying what is still owed.

A new build that moves the default does **not** do this to you. With `suite: default` your copies
keep following the active key's suite; the first cycle under the new build says once, in an
`encryption_default_suite_changed` event naming both suites, that the default moved, and nothing
else happens until you choose to change.

Copies already written stay under the suite and key they record, and keep opening through them.
Moving them to the new suite is `reencrypt`, below, and is optional while their suite is
supported.

### Re-encrypting copies under the active suite

Over HTTP, `encrypt-existing` and `reencrypt` (the dry runs too) sit behind the same destructive gate as
retention apply: shut on a gateway profile until #92, open on a local-account profile. The terminal
verbs below have no gate.

`retnd encryption reencrypt` takes the encrypted copies you select, across every backup set (the ones it
will not move are named, not left out, see `--dry-run` below), and writes them again under the active suite and key. It is the same journaled move
`encrypt-existing` uses, with an encrypted source. You select by suite (`--suite ID`), by key
(`--key ID`) or everything under a deprecated or retired suite (`--deprecated`), and it takes no
other operand:

```
retnd encryption reencrypt --suite age/v1 --dry-run
retnd encryption reencrypt --suite age/v1 --to offsite
```

The same thing is `GET /api/v1/encryption/reencrypt` (the dry run) and `POST` (the run), and in the
browser the **Re-encrypt under current suite** button on a deprecated or retired suite's Dashboard
line, which shows the dry run before anything moves.

- The old copy is streamed off its medium through its own suite's reader straight into the new
  suite's writer. Plaintext is never written to local disk.
- The new copy is uploaded to **another medium** and decrypted back in full against the
  artifact's plaintext digest before it is recorded. Only then is the old copy marked for
  retirement and deleted. A crash at any point resumes from the journal.
- Same-medium rewrite is not offered, for the reason `encrypt-existing` gives: one copy per
  backup per medium, and an object key fixed by the backup.
- **Point the retention tier at the destination first.** A copy that a tier still selects on its
  medium is refused (`tier_still_selects`), by the dry run and the run alike, before anything is
  written: its old copy could never be retired, and the old key would stop counting a copy that
  tier still reads. The refusal names the tier. Move it with
  `retnd settings patch --tier-medium daily=offsite` (the first time a tier leaves the local drive
  it needs `--acknowledge-medium-disclosure`), or with `retnd backup-set retention` for a set
  with its own chain, and run the dry run again.
- `--dry-run` lists the selected copies grouped by suite and by key, each with the medium a run
  would use (`--to`, or when you leave it out the first configured medium other than the one the copy is on and the
  local drive; a medium that refuses it is skipped for the next) or the refusal and its reason. It plans, reads and writes nothing. A copy in a
  disabled set, in a set no longer in the configuration, or in a backup that is not COMPLETE, is
  never moved, and the dry run names it all the same, as refused with `set_disabled`,
  `set_not_configured` or `backup_not_complete` and the reason, so after a leaked key the list is
  the whole list. A run needs `--to`, so a medium is never
  chosen for you.
- Beside a serving engine the run is that engine's operation, and `retnd assurance cancel` and
  the browser's Cancel stop it alike.
- `--dry-run` also prints, per medium, the most a run would read and write (the new copy is an
  upper bound, with the decrypt-verify read-back counted; a resumed run reads it once more), and
  how many copies have no recorded size and so are not in the totals. Bytes read from the local
  copies are labelled as not egress.

### An artifact that still has a local copy: `--from-local`

An artifact with an ACTIVE local copy and an encrypted copy on a medium has two ACTIVE
placements, and the move engine will not choose which of them is disposable, so `reencrypt`
refuses it and the copy under the old key stays until the local copy expires. After a
key compromise that can be weeks. `--from-local` is for that case:

```
retnd encryption reencrypt --key kOLD --from-local --dry-run
retnd encryption reencrypt --key kOLD --from-local --to offsite
```

- The new copy is encrypted straight from the **local** copy, under the active suite and key,
  and uploaded to the `--to` medium. **Nothing is read from the old remote copy**, so there is
  no egress for it and the old key does not have to resolve (a key you have lost or withdrawn is
  no obstacle).
- It adds no new place plaintext lands. The local file is streamed through the encrypting pass
  and checked against the recorded digest as it goes; the only new file on disk is the
  ciphertext in the `.moves` staging directory, which is removed after the upload. A local copy
  that no longer matches its digest is never uploaded, and the run does not quietly fall back to
  reading the old copy: it changes nothing and says so.
- The new copy is decrypted back in full and verified before the copy under the old key is
  retired, through the same guard as every move. The local copy is read and never changed, and
  it expires on its own schedule.
- It is off unless you ask. Without `--from-local` the refusal is exactly as before. An artifact
  with no local copy takes the ordinary route even with the flag. `--dry-run` says per copy which
  path it takes (`path`: `move` or `upload_from_local`) and what each medium reads and writes
  (the local read is listed under `local`, and is not egress).
- One run at a time, started by you, never by a rotation or a schedule. Over HTTP it is
  `from_local` on the same two routes; it adds no route, and an agent cannot start it or plan it
  (both routes are named refusals in the agent catalogue).
- If a run is killed before it uploads anything and the local copy has expired before you re-run
  it, the re-run with `--from-local` abandons the interrupted move and says so (`local_copy_gone`)
  instead of quietly reading the old copy, so you are never billed for egress the dry run did not
  show. The old copy is untouched. Run the dry run again, which now lists that copy as a `move`
  with its bytes, and a run without `--from-local` reads it from the old copy (so does a re-run
  with a different selector, which resumes the interrupted move as an ordinary one). A run killed
  after the upload finishes without the old copy or the old key.
- A local copy whose placement is still ACTIVE but whose file is missing, or no longer matches the
  recorded digest, is treated the same way: the interrupted move is abandoned by name, the old copy
  stays ACTIVE and the destination and staging are discarded, whichever way you re-run. A file that
  cannot be read for another reason (permissions, an I/O error) is not known to be gone and is
  retried like any failed copy. While the local placement is still ACTIVE a plain run is refused
  (two ACTIVE copies), so restore the file and run with `--from-local` again, or wait for the local
  copy to expire and then run without it. The old copy stays until the new
  one verifies in every case.

## Managed keys and external keys

**Managed.** The product generates an identity of the key's suite from the system random
source (an age X25519 identity for `age/v1`, an age ML-KEM-768 + X25519 hybrid identity for
`age-pq/v1`) and
writes it as a `0600` file in a `0700` directory called `retained_copy_keys`, beside
`config.yaml`. It applies the same custody rule it applies to any secret file you point it at:
owner-only mode, no symlinked final component, no group- or world-writable ancestor. Every key
has an id, a created time, a retired time (when retired) and a status of `active`,
`superseded` or `retired`. Nothing returns an existing key to you: the one way key material
leaves is the recovery bundle below.

Be straight about what that file protects. Anyone who can read the retained_copy_keys folder beside config.yaml can read
the key, so a managed key does **not** protect your copies from whoever owns this machine. It
protects them from whoever owns the **bucket**. That is the whole claim.

**External.** You can declare a key as a reference in the same shape every other secret in the
config uses: exactly one of `file`, `env` or `command`. The reference is write-only: the API
and the CLI read it back as a description of its source (a path, a variable name, an
executable), never as something that could be pasted back in. An inline key in the config has no
field to land in and is refused at load. `retnd encryption provider test` tells you whether a
reference resolves right now, without printing what it resolved to.

A set that requires encryption under an external reference writes encrypted copies through it.
The first time the reference resolves, the product records the key as a registry row: its id
(derived from the key's public recipient, so the same key reached through another reference is
the same row), the recipient, a status and a created time. It never records the reference
itself or the key. The reference is resolved only while a copy is written or verified, and a
reference that does not resolve or is not an age identity is refused before anything is
encrypted or uploaded: no copy, no recorded class, nothing deleted.

An external key is yours to keep. It is not in the recovery bundle (a bundle is the one moment
a managed key leaves this machine, and an external key already lives somewhere you chose), so
`retnd encryption key export` refuses it, and it does not count towards the "no confirmed
bundle" state. Opening a copy elsewhere is the stock `age` tool and your own key.

The row records no reference, so the product cannot tell that a reference now yields a different
key. If you point a reference at another key, new copies register that key as a new row and are
written under it, and the copies already written stay recorded against the old row. They open
only while some declared reference (the global provider or a set's) still yields the old key, so
**keep the old reference declared**: `policy patch --external-file NEW --keep-previous` moves the replaced
one into `previous_external_keys` for you ([Retiring an external key](#retiring-an-external-key)), and
a reference you just delete is a key this deployment can no longer read. If you do drop one while ACTIVE copies still
record its key, the health section reads degraded and `ENCRYPTION_KEY_UNRESOLVABLE` is raised for each
affected set, naming the key and the copies (never the reference or the key), and retiring that key is
refused naming the copies. A verify of an old copy through a
reference that now yields another key is refused and says so. There is no KMS or Vault provider: an external `command` reaches either, and
[An external key from a secrets manager](#an-external-key-from-a-secrets-manager-worked-through) works one through.

## Retiring an external key

An external key stays `active` until you say otherwise, and nothing stops a reference from
yielding it again, so retiring one is a sequence of steps. Each is refused when it is done out of
order, the refusal says what stands in the way, nothing changes when it refuses, and each is safe
to run twice (step 5 names the reference, so a second run finds it already gone and changes
nothing, rather than forgetting the next one).

1. **Point the provider at the new key and keep the old reference for reading.**
   `retnd encryption policy patch --external-file /etc/retnd/keys/age-2027.txt --keep-previous`
   (or `--external-env`, `--external-command`; a set's own provider takes the same flag on
   `retnd encryption backup-set`). The replaced reference moves into
   `retained_copy_encryption.previous_external_keys` in the same configuration write. Nothing is
   ever written under a kept reference; it is only there so the old copies keep opening, and
   `retnd encryption policy` lists it with its index and the key it last yielded, asking the
   serving engine when one serves (run on its own, with no engine, it has resolved nothing and says
   "not resolved yet"). The patch resolves the reference it keeps in the same call, so its answer
   already names that key and the Settings card offers Supersede for it at once. If the old
   reference doesn't resolve, the save still goes through and the kept reference reads "not
   resolved yet" until a cycle, an alert pass or the next engine start resolves it. A backup made
   after this lands under the new key. If you skip this step, step 2 refuses with "a key provider
   still yields this key, so new copies would be written under it", names the provider, and tells
   you to point it at the new key first.
2. **Supersede the old key:** `retnd encryption key supersede <id>`. From then on nothing new is
   written under it: a set whose reference still yields it has its copies refused before anything
   is staged, and `ENCRYPTION_KEY_UNRESOLVABLE` names the set. Supersede is refused while the
   deployment's provider or any set's still yields the key, whatever the mode, and for a managed
   key, which `key rotate` supersedes. There is no un-supersede: a key you superseded by mistake
   stays superseded, and you point the reference at a new key instead. If you try to retire an
   active external key without superseding it, the refusal says "supersede it first".
3. **Move the old copies.** Re-encryption writes to another medium, so have one declared. Point
   the retention tier that selects the old copies at the medium you are moving them to first
   (`retnd settings patch --tier-medium daily=offsite_b`; the first time a tier leaves the local
   drive it needs `--acknowledge-medium-disclosure`). The order is enforced: while a tier still
   selects a copy on its medium, the dry run and the run both refuse it (`tier_still_selects`)
   before anything is written, and name the tier. Then
   `retnd encryption reencrypt --key <id> --dry-run` says per copy whether it can move and what
   it would read and write, and `retnd encryption reencrypt --key <id> --to offsite_b` does it.
   If a run is stopped (Ctrl-C, or the destination stops answering), a copy that was not yet
   verified is discarded, the copy it was made from is untouched, and the run says so; run it
   again to carry on.
4. **Retire the key:** `retnd encryption key retire <id>`, refused naming the copies, and ending
   with the dry run to start from, while any ACTIVE copy still records it.
5. **Forget the kept reference:** `retnd encryption policy patch --forget-previous 'file /etc/retnd/keys/age-2026.txt'`,
   refused (it names the key and the dry run) while the reference still opens ACTIVE copies.
   A reference that no longer resolves can't be counted, so it is refused too while ACTIVE copies
   record a key that no reference still yielding a key opens, superseded or not (supersede stops
   writing under a key, it does not make its copies readable without the reference), and the
   refusal names the keys and the copies. If those copies are lost for good, repeating with
   `--give-up-copies-of <key id>[,<key id>]` gives them up and lets the reference go; the Settings
   card asks for the same confirmation, naming the keys, in the Forget dialog. If the reference itself still resolves, the page can't confirm this; use the command in the message. The reference is
   named, not numbered, so a repeat finds it already gone and changes nothing; a number is
   accepted only when two kept references share a description. A forget is refused while a backup
   cycle is running, so a copy still being written under the reference is counted first, and it is
   refused too while a one-shot run (`retnd run`, `fetch`) in another process is writing copies,
   which they announce with a lock beside the journal (`<state database>.copies-lock`). That lock
   covers a one-shot verb and the engine; a long-lived process that read its configuration before
   the forget is not held by it. A run that cannot open that lock says so and goes on (a backup that
   does not start is worse), and a forget or reset that cannot take it is refused, always so on a
   platform without file locks. Through a running engine, a give-up is refused once if the key's file came back since the engine
   last checked it. Without an engine there is no such check: naming the key gives it up. A reference whose
   file now holds a different key is counted like one that does not resolve: the old key's copies are named and need the same confirmation. If the reference itself still resolves, the page can't confirm this; use the command in the message. A forget or
   reset run without an engine leaves an `api_action` line in the log, as one through the engine does.
   `retnd encryption policy reset` drops every kept reference and the current external provider
   at once, so it gets the same check, the same refusal and the same `--give-up-copies-of`.

`previous_external_keys` holds at most 16 entries, each exactly one source, and none may be a
reference a key provider already uses. It is deployment-wide on purpose: a reference kept for
reading belongs to a key, and any set's copy may be under any key.

## After a key is compromised

Assume anyone who holds the key and can reach a copy can read it. What I do, in this order:

1. **Stop writing under it.** For an external key, point the provider at a new key with
   `--keep-previous` and supersede the old one ([above](#retiring-an-external-key), steps 1 and
   2). For a managed key, `retnd encryption key rotate`, then export and confirm the new key's
   recovery bundle. Either way new backups are under the new key from here.
2. **Re-encrypt what is already out there.** `retnd encryption reencrypt --key <old id> --dry-run`
   first: it names every copy, with the ones it will not move and why (a disabled set, a backup
   that is not COMPLETE), and the bytes it would read and write per medium. An artifact that
   still has a local copy is refused unless the run says `--from-local`, which is what you want
   here, because it writes the new copy from the local file and reads nothing from the old remote
   copy, so the old key does not have to resolve and no egress is spent on it. Point the retention
   tier at the medium you are moving to first, as step 3 [above](#retiring-an-external-key) says:
   until you do, the dry run and the run both refuse those copies (`tier_still_selects`) before
   anything is written. Then run it with `--to`. One run moves at most `max_moves_per_cycle` backups
   (4 unless you set it), so after a leak expect to run it several times: it is done when
   `retnd encryption key list` shows no ACTIVE copy under the old key and the dry run lists nothing
   it would still move. Anything the dry run names as `set_disabled`, `set_not_configured` or `backup_not_complete`
   stays under the old key until you enable the set, put it back in the configuration or the
   backup completes, so deal with those before step 3.
3. **Retire the old key** once `key list` shows no ACTIVE copy under it, and forget its kept
   reference.
4. **Purge what the provider still holds.** Re-encryption does not recall anything: bucket
   versioning, provider-side backups and replicas keep the old ciphertext, and the compromised
   key still opens it. Delete those versions and backups at the provider, and keep the old key
   offline (not in the configuration) until they are gone.
5. **Check.** `retnd encryption verify <source/set/backup> --medium M --allow-egress` decrypt-verifies
   a copy under the new key.

If the old key is lost rather than exposed, copies under it cannot be opened by a re-encryption
that reads them, and they keep the key from being retired. `--from-local` is the one way past
that, for the backups that still have a local copy.

## What re-encryption does not do

Four things, said plainly:

- **It needs another medium.** The new copy is written to a medium other than the one the old copy
  is on, and a medium is never chosen for you (`--to`). There is no same-medium rewrite.
- **It reads about twice the data.** It reads the old copy off its medium, writes the new one, and
  reads the new one back to verify it; a resumed run reads the destination once more before the old
  copy is retired. The dry run prints the bound.
- **It cannot move an artifact that still has a local copy unless the run says `--from-local`**
  (#1545). With the flag the new copy is written from the local file instead.
- **It does not recall copies a provider retains.** Bucket versioning and provider backups keep the
  old ciphertext. Keep the old key offline until those are purged.

## An external key from a secrets manager, worked through

A `command` reference runs a program you name and reads the key from its stdout. That is how a
key held in Vault or wrapped by a cloud KMS reaches this product, and there is no other provider
to configure. Be clear about what was tested: I did not run the two scripts below against a real
Vault or KMS. The tests run a stub command shaped like them
(`core/internal/keycustody/testdata/resolver.sh`), which prints a fixture identity, or exits 1
with a line on stderr, or hangs, or succeeds once and fails after.

A resolver for Vault's KV store, at `/usr/local/libexec/retnd-age-key`, owned by root and mode
`0755`:

```sh
#!/bin/sh
set -eu
VAULT_ADDR=https://vault.example.internal:8200
VAULT_TOKEN=$(cat /etc/retnd/vault-token)
export VAULT_ADDR VAULT_TOKEN
exec /usr/local/bin/vault kv get -field=identity secret/retnd/age
```

And one for an identity encrypted under AWS KMS, with the ciphertext in a file beside it:

```sh
#!/bin/sh
set -eu
AWS_SHARED_CREDENTIALS_FILE=/etc/retnd/aws-credentials
export AWS_SHARED_CREDENTIALS_FILE
/usr/local/bin/aws kms decrypt --region eu-west-1 \
  --ciphertext-blob fileb:///etc/retnd/age-identity.kms \
  --query Plaintext --output text | base64 -d
```

Both use `set -eu` and never `set -x`, which would echo the key onto stderr. The command runs
with `PATH=/usr/local/bin:/usr/bin:/bin` and no other environment, so credentials come from files
the script reads, never from the daemon's environment. Stdout is the key and nothing else; stderr
is for diagnostics. Besides the cycles, the alert passes and the policy writes that need it, the
serving engine runs each declared command once when it starts, so the Settings card and
`retnd encryption policy` can name the key it yields after a restart. A resolver that waits on a
person times out there after 15 seconds, and nothing is recorded against its key.

The config that names it, for the whole deployment or one set:

```yaml
retained_copy_encryption:
  mode: required
  key_provider:
    external:
      command: ["/usr/local/libexec/retnd-age-key"]
```

Run `retnd encryption provider test` with the same reference before the first copy.

What happens when it fails:

- **It exits non-zero, prints nothing, or prints something that is not an identity of a
  registered suite.** The key does not resolve. The copy is refused before anything is staged or
  uploaded, nothing is deleted anywhere, and `ENCRYPTION_KEY_UNRESOLVABLE` names the set.
- **It runs past 15 seconds.** It is killed with everything it started, and that is the same
  "does not resolve", even if it printed a key before it hung.
- **How often it runs.** Once per reference per operation: a cycle, an `encrypt-existing` or
  `reencrypt` run, a dry run, a scrub or verify, an alert pass, a read of one backup's copies
  (`GET /encryption/copies`). A thousand-copy re-encryption runs
  it once, and a failure is not retried for the next copy in the same run. Listing the keys
  (`retnd encryption key list`, `GET /encryption/keys`) runs it never: an external key reads what
  the last operation that resolved it found, a backup cycle or an alert pass or any of the runs
  above, as `resolves` or `unreachable` with `checked_at`. Alerting is off by default, so on a
  deployment without it the first cycle that uses the key is what fills the answer. Until something
  has resolved the key it reads `not_checked` with the reason "not resolved yet: no backup cycle or
  alert pass has used this key", and the answer is empty again after a restart.
  `retnd encryption provider test` resolves a reference on the spot but does not fill it. A secret
  rotated in Vault in the middle of a run is picked up by the next run, not the current one.
- **Where its stderr goes.** Only to `retnd encryption provider test`. Alerts, health, the
  activity feed, logs and the key list say "its stderr is shown by retnd encryption provider test"
  instead. Even `provider test` withholds any word on stderr that is a key, so a resolver that
  echoes what it read prints `[a key was here and is withheld]` there. Stdout is never shown
  anywhere.

## The recovery bundle, and where it must not live

A managed key lives on the host. If the host is lost, so is the key, so the product has you
export a **recovery bundle** once and put it somewhere else.

```
retnd encryption key create
retnd encryption key export <key-id> --out /somewhere/not-the-backup-volume/bundle.json
retnd encryption key confirm <key-id>
```

(The web UI does the same under Settings, with a Download bundle button and then a confirmation.) The export file
holds the key, so it is created `0600` and never over a file that exists, and it is never
printed. The bundle is a small JSON file: a version, the key id, the suite (its `format`
field, which is the first thing to check on a clean machine), the public
recipient, the created and exported times, the key itself in a field called `material`, an
integrity digest, and plain instructions. What the command prints is a receipt, the key id,
the digest and the time, and no key.

**Confirming is a statement, not an upload.** `key confirm` records that you hold a bundle
with that digest. It cannot check that the bundle is somewhere safe. Until you confirm, the
health report carries a degraded "no confirmed recovery bundle" state for the key. It is
stored in the key registry, so it survives a restart, and it is a health state and not an
alert: only a person can clear it, so nothing pages anybody.

The Dashboard shows the same fact as a warning you cannot dismiss, "No confirmed recovery
bundle", with a link to the Settings card, until you confirm.

What the installer does with the key directory on an upgrade, a factory reset and an
uninstall is in [the install guide](install.md).

Where to put it:

- **Not on the volume the backup shares export.** The same mistake as the one
  [`ssh-setup.md`](ssh-setup.md#encrypting-the-key-store-at-rest-298) warns about for the
  key-encryption key: a key stored on a volume that is also reachable over a share, or that
  is the same disk the backups sit on, is not custody.
- **Not in the bucket the copies go to.** That puts the lock and the key in the same hands.
- Somewhere that survives this machine: a password manager's secure attachment, an offline
  drive in another room, a printed copy in a safe. Keep the digest from the receipt with it.

Export and confirm each key you rely on. After a rotation, the old key still guards every
copy written under it, and the health report lists it as unconfirmed until you confirm a bundle
for it too.

## Encrypting copies that already exist

If a set already had plaintext copies on a medium when you turned `required` on, those copies are
still plaintext, and the move engine refuses to hop one of them to another medium (the hop would
send it in the clear). `retnd encryption encrypt-existing <source/set> --to <medium>` is how I
deal with them, and nothing else does: not the policy change, not a retention cycle, not a
schedule.

```
retnd encryption encrypt-existing production/postgres --to offsite --dry-run
retnd encryption encrypt-existing production/postgres --to offsite
```

What it does, per backup that has an ACTIVE copy on a medium:

1. It streams the plaintext object off its medium straight into the encrypting pass, which
   checks it against the artifact's recorded plaintext digest as it goes. Plaintext is never
   written to local disk, and only the ciphertext sits in the `.moves` staging file.
2. It uploads the ciphertext to `--to` and decrypts it back, in full, against that recorded
   plaintext digest. Only then is the encrypted copy recorded, with its key id and stored-bytes
   digest, in one write.
3. Only after that does it mark the plaintext copy for retirement, and only then delete it. Until
   step 2 has passed, the plaintext object and its ACTIVE record are untouched, so the plaintext
   copy is the only good copy for exactly as long as it has to be.

Every step is a phase of the same journaled move the engine uses for any copy, so a crash at any
point resumes from the journal when you run the command again, and a half-written ciphertext is
discarded and rewritten, never trusted. A copy whose medium a retention tier still selects is
refused up front (`tier_still_selects`), by the dry run and the run alike, before anything is
written, because its plaintext could never be retired. The refusal names the tier: point it at
`--to` first (`retnd settings patch --tier-medium daily=offsite`, or `retnd backup-set retention`
for a set with its own chain), then run it again. If the retirement is still refused later (the
tier was moved back in the meantime, say), the encrypted copy is kept and the plaintext copy
stays, and the command says so.

Things worth knowing before you run it:

- **`--to` has to be another medium.** The journal holds one copy per backup per medium, and the
  object key on a medium is fixed by the backup, so an encrypted copy cannot sit beside its own
  plaintext source on the same medium. If you want the encrypted copy on the plaintext's medium,
  encrypt onto a second medium first and move it back: moving an encrypted copy is a re-home and
  needs no opt-in.
- **`--dry-run` lists every backup of the set that has a copy on a medium** and says, for each, whether
  a run would encrypt it or refuse, with a code and a reason: `not_required`, `already_encrypted`,
  `no_plaintext_copy`, `key_unavailable`, `destination_unverifiable` (the destination can only
  verify at a class weaker than a full decrypt), `no_room` (the staging disk cannot hold the
  ciphertext), `source_unreadable` (an archive class with no restore in effect),
  `tier_still_selects` (a retention tier still selects the plaintext copy's medium) or
  `not_eligible` (the move engine's own reasons). A refusal changes nothing.
- **It reads each plaintext copy once and each new copy twice** (the verify, and the re-read before
  the plaintext is deleted). If your medium bills for reads, that is the cost.
- **A run is bounded** by the deployment's `max_moves_per_cycle` and does one backup at a time.
  Run it again to carry on; refusals do not use up the bound.
- **Cancel.** Beside a serving engine the command starts an operation, and `retnd assurance
  cancel <operation-id>` and the browser's Cancel are the same call. Run in a terminal with nothing
  serving, Ctrl-C does the same. Before the new copy is verified, a cancel discards it and leaves
  the plaintext exactly as it was. After that point the encrypted copy is already a verified copy
  and is not thrown away: the next run (or the next ordinary cycle) finishes retiring the
  plaintext.
- **There is no button for it.** The encryption screens do not show one, so it is a command and a
  route (`POST` and `GET /api/v1/encryption/encrypt-existing`) and nothing else.

## Rotation affects new copies only

`retnd encryption key rotate` creates a new active key and marks the previous one
`superseded`. With `--suite` it rotates to another suite ([above](#changing-the-suite-choose-rotate-export-confirm)).

- New copies are written under the new key.
- Every copy already stored stays readable through the key id recorded against it.
- **Nothing is re-encrypted by a rotation.** Moving old copies under the new key is
  [`reencrypt`](#re-encrypting-copies-under-the-active-suite), and only when you run it.
- `key retire <id>` is refused for the active key and, naming the copies, while any active
  copy still records the key. The refusal ends with `retnd encryption reencrypt --key <id> --dry-run`,
  which says per copy whether it can move and what it would read and write. A key you retire is one
  you no longer need for any live copy.
- `key list` prints `N ACTIVE copies` for every key, zero included, and a footer naming that dry run
  when a key that is no longer written under still has copies. After a routine rotation that is
  normal: nothing re-encrypts on its own, so the count stays until you run `reencrypt`.

## If you lose the key

Stated plainly, because a softer sentence would be a lie:

**There is no reset, no recovery and no support path that recreates a lost key. If the host
and every copy of the bundle are gone, the encrypted copies are unreadable for good.** The
object is a standard age file, so nobody can read it without the key, and that includes the
people who wrote this product. The plaintext copies you still have, and the producer's own
artifacts, are not affected. Only the encrypted copies are.

Check you hold a bundle for every key that guards a copy, and use **Verify recoverable**
(below) from time to time to see that the copies still open with the keys you hold.

## Opening a copy

**With a working catalog.** `retnd encryption copies <source/set/backup>` lists which copies
of a backup are encrypted, under which key and suite, and whether that key resolves here.
`retnd encryption verify <source/set/backup>` decrypts a copy and compares the plaintext
digest to the recorded one; this is the check behind "Verified recoverable".

What this build does **not** do: `retnd recover`, `retnd fetch` and `retnd restore` do not
decrypt. `retnd recover` reads a medium copy and compares what it reads to the plaintext digest,
which a ciphertext object cannot match, so it refuses an encrypted copy up front with
`RECOVERY_COPY_ENCRYPTED` instead of reading it: the message names the key id and the object and
gives the `retnd encryption decrypt` command with the recorded digests filled in, nothing is read
or billed, and the copy is not marked damaged (a plaintext copy of the same backup is used as
before; when that plaintext copy is bad or missing, the error also names the encrypted one). Opening a copy to a file is its own verb, below.
The command it prints has `--bundle <bundle>` for a managed key and `--identity <identity-file>` for an
external key, which has no bundle. Recovering several backups exits 32 when some are only encrypted, and says
"encrypted, open by hand" for them. **After an upgrade:** a false "failed" that a recovery test of an older
version recorded for a backup whose only copy is encrypted keeps holding retention's deletes for it until
`retnd encryption verify <source/backup-set/backup> --allow-egress` has run.

**Without a catalog, or without a deployment at all.** `retnd encryption decrypt` opens one copy
into one file and reads no configuration and no state database, so the binary, the object, the
bundle and the artifact's recorded digest are enough. The digest is in the sidecar, which sits
beside the local copy on the machine that made the backup and is never uploaded with the object:

```
retnd encryption decrypt <object> --bundle bundle.json --sidecar <sidecar.json> --out <artifact-name>
```

It hashes the object and compares that with the stored-bytes digest in the sidecar before it
uses the key, decrypts, and creates the output only after every chunk authenticated and the
plaintext digest equals the recorded one. On any failure (wrong key, a cut-short or altered
copy, a digest that does not match) it exits 1 and leaves nothing in the destination, not
even a partial file. It refuses to replace an existing file, and it cannot write to standard
output. Instead of a bundle it takes `--identity FILE` (an age identity file), and instead of
a sidecar `--digest HEX` with an optional `--stored-digest HEX`.

**When the host is gone and so is the sidecar.** The bucket holds the object and nothing else of
retnd's. Give the artifact's SHA-256 from wherever you kept it (a checksum file the producer wrote,
an export of the catalog) in place of the sidecar:

```
retnd encryption decrypt <object> --bundle bundle.json --digest <64 hex digits> --out <artifact-name>
```

Each bundle names its own key id, and the sidecar would have said which one the copy needs, so
with several bundles try each one: "does not open this object" means the wrong key. With no recorded
digest anywhere the command refuses, because a copy that is not checked against a digest is not
recovered. Then use the independent route below, and check the result with whatever opens that
kind of file.

To make a deployment know a key it has lost (a rebuilt host, say) run
`retnd encryption key import --bundle bundle.json`. The key is registered as superseded, so it
opens old copies and new copies keep using the active key. Importing is safe to repeat, it
counts as confirming the bundle, and it never prints the key. It needs the deployment's own
journal, so it refuses while an engine serves that deployment. It takes a bundle and not a bare
identity, because an identity does not carry the key id the copies record.

Neither verb has an API route. Both take key material as input, and a request body is not a
place for it.

**The independent route.** The copy is an age file and the bundle holds an age identity, so the
stock `age` command line tool works on any machine, with no `retnd` at all. I kept it as the
fallback on purpose, so recovery does not depend on this binary alone. Both suites open with
the same command; an `age-pq/v1` copy needs **age 1.3 or newer** (older releases do not know its
recipient type and say they found no identity that matches), an `age/v1` copy opens with any
release:

1. Open the bundle JSON, check its `format` field (`age/v1` or `age-pq/v1`), and copy the value
   of its `material` field (one line starting `AGE-SECRET-KEY-1` for `age/v1`, or
   `AGE-SECRET-KEY-PQ-1` for `age-pq/v1`) into a new file `identity.txt` that only you can read.
2. `age -d -i identity.txt <object> > <artifact-name>.tmp`
3. Compare the file's digest with the `plaintext_digest` in the sidecar (the sidecar names the
   algorithm; it is beside the local copy, not in the bucket, so after a lost host use the
   artifact's SHA-256 from wherever you kept it). Rename the file only when they match. With no
   digest to compare, the result is unchecked: open it with whatever reads that kind of file
   before you trust it.

`age` checks neither digest and writes plaintext as it authenticates each chunk, which is the
reason for the `.tmp` name and the rename.

`retnd catalog rebuild` reads the sidecars and tells you, per encrypted copy, which key it needs
and whether this deployment knows that key. It never opens a key file and never runs an external
key command. See [recovery](recovery.md#when-the-catalog-is-gone-and-some-copies-are-encrypted).

## Archive storage and thaw

A decrypt-verify reads the whole object, so it is a `Content` check and **it costs egress**.
That is why an unattended scrub never does it: the scheduled scrub HEADs each object against its
recorded size and says no more. `retnd encryption verify` refuses to read a copy a medium would
bill for until you pass `--allow-egress`. If the copy sits in an archive storage class, the
content check is not attempted: it records that a restore is needed first and starts none.
Thaw the object yourself, then verify. Moving an encrypted copy from one medium to another
copies the ciphertext as it is and accepts the destination only after decrypting it with the
key it was written under, so a move also needs the key.

## What it costs

- **Space:** the age header, a 16-byte nonce and 16 bytes per 64 KiB (about 0.024 percent). The header is a
  couple of hundred bytes under `age/v1` and about 1.4 KB under `age-pq/v1`, whose recipient
  stanza carries an ML-KEM ciphertext. An `age-pq/v1` public recipient (`age1pq1...`) is about
  2000 characters long, against 62 for `age/v1`; the bundle and the key list carry it, and the
  screens shorten it.
- **Local free space:** the copy is encrypted into a staging file under the set's `local_path`
  (the `.moves` directory) and the staged file is what is uploaded, so you need room for a
  ciphertext-sized file there while a copy is in flight. The staging file is removed whether
  the upload worked or not.
- **Time:** one extra pass over the artifact on the way out.
- **Memory:** designed to stream, so it does not grow with the artifact. I have not measured
  throughput on any hardware, and the multi-gigabyte memory budget test has not been run by me.

## Progress while a copy is made

A copy under a `required` policy reports two stages with their own byte counters, in the
terminal, the activity strip and the operation panel, the same ones from the CLI and the browser:

- `encrypting`: bytes of the artifact read into the encrypting pass, out of the artifact's size.
- `decrypt-verifying`: bytes of the stored, encrypted object read back, out of its stored size
  (a little bigger than the artifact).

Each starts at a measured zero, never goes backward, never passes its total, and ends when the
stage ends, however it ended: a cancel or a failure clears the stage, so nothing keeps saying
"Encrypting" after the copy is over. There is no rate (nothing measures one), and no reading
ever carries a key or a key id. A plaintext copy never reports either stage.

## What this does not do yet

- No live stage for a standalone `retnd encryption verify`. It is a scrub operation, so it shows
  a live `bytes_read` count instead (`retnd assurance show` prints `bytes read: N`, and the Verify
  recoverable dialog draws the same figure), and the pass line's total once it ends. The
  Decrypt-verifying stage above is the check a copy goes through when it is made.
- No KMS or Vault provider. An external `command` reaches either, worked through in
  [An external key from a secrets manager](#an-external-key-from-a-secrets-manager-worked-through).
- No re-encryption onto the same medium. `reencrypt` and `encrypt-existing` both write the new
  copy to another medium, and only when you run them (`--from-local` too).
- No per-set suite, no `auto` suite and no automatic rotation when the default moves.
- No FIPS build mode, and no claim of FIPS validation for any suite.
- `retnd encryption decrypt` opens one copy at a time. There is no bulk "decrypt everything" verb,
  and no API route for it or for key import.
- `ENCRYPTION_KEY_UNRESOLVABLE` fires when a `required` set's copies are being refused for want
  of a key (a missing or unreadable managed key file, no active managed key, an active key that
  is not of the pinned suite, or an external reference that does not resolve or yields a key of
  another suite), and when ACTIVE copies record an external key that no declared reference
  yields any more. It fires once and clears when the key resolves again. It reaches the notifier
  only if alerts are enabled in `config.yaml`. The health report's key-custody section names
  those external keys and reads degraded; the Dashboard's "cannot be resolved" warning comes from
  the key list.

## Where encryption enters, and how to have it earlier

If your archives are sensitive enough that you care which disk ever holds them in the clear,
this is the part to read before you pick a setup.

**What happens to a new file today.** Each poll lists the remote directory. A file that is
complete is pulled whole, over SFTP, into a `.partial` file under the set's `local_path`. That
file is read back from disk and hashed, compared with the remote's own `sha256sum` when you
asked for that, and handed to your validator if you named one. Then it is committed as the
**local copy**, in plaintext. In the same cycle, once every set has had its pass, the move engine
encrypts the local copy under the policy's suite into the `.moves` staging file, uploads it,
decrypts it back to check it, and only then records the encrypted copy. So the first ciphertext
exists in the cycle the file arrived in, and only for a set whose copies go to a storage medium.

**Why the local copy is plaintext.** Because that is the product's promise: a readable local copy
beside an unreadable off-site one. Everything that checks the local copy (the read-back, your
validator, the scrub, the check before a source is deleted, recovery tests and downloads) reads
it as plaintext, and the source is deleted on the strength of that local copy alone, without
needing a key. Encrypting earlier in the same pass would save one read of the local disk and
change nothing about who can read it, so this build does not.

**If plaintext on this machine's disk is not acceptable,** there are two ways to have encryption
earlier, and only one exists today:

1. **Encrypt before retnd sees it (available now).** Have the producer encrypt its own output,
   with `age` or anything else, before it lands in the directory retnd watches. retnd stores the
   bytes it is given and never needs the key: the local copy, the off-site copies and every check
   are of ciphertext, and nothing on this machine can open them. This is the model
   [ADR 0003](adr/0003-pull-encrypted-runs-to-the-nas.md) started from. The cost is the
   producer's: its disk, its CPU, and the key custody, which is yours to arrange, because retnd
   has no key to export for you. Pick this when the archives are credentials or anything else
   whose plaintext must never sit on the backup host.
2. **A ciphertext-only local copy (not built, a possible later epic).** retnd would encrypt as it
   pulls and keep only ciphertext locally. It would protect against someone who reads the disk
   or the share, not against whoever owns the host (the key still lives there for the checks),
   and it would make the key necessary to delete a source, so losing the key would lose the only
   copy, not just the off-site one. It is a change to what the product promises, and it is not in
   this build.
