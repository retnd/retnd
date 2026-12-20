# ADR 0036: The encryption cut list, closed, and how an external key is resolved and retired

- Status: accepted. Dispositions 1 to 7, D1, D2 and D3 landed with V1.1 (#1513). D4 landed with
  V1.2 (#1514).
- Date: 2026-12-18
- Scope: EPIC V (#1512), FR-105 through FR-107, against `docs/EPIC-V-encryption-residue.md`
  sections 3 and 7 and `docs/design/EPIC-V-detailed-designs.md`.
- Number: the specification reserved `0036`. The gaps at `0024` to `0026`, `0031` and `0032`
  stay gaps.
- Builds on ADR 0027 (the format and the upload seam), ADR 0028 (what encrypted copies prove and
  what they leave visible), ADR 0030 (existence is not content) and ADR 0033 (suite agility).
  Supersedes nothing.

## Context

EPIC N shipped encrypted retained copies and left seven items on a cut list
(`docs/EPIC-N-encrypted-retained-copies.md` section 8). Since then EPIC T built re-encryption as
an explicit run and the suite registry, and the code grew a `command` key source that nobody had
measured. I read each item against the code. Five are rejected, one is rejected as a provider and
kept as a worked example of what already exists, and one is already built. Each rejection is held
by a test that goes red if the rejected thing comes back, so the decision is something a later
change has to argue with, not a sentence somebody forgets.

Re-proposing any rejected item needs a new epic that names an operator who is blocked without it.

## The seven dispositions

### 1. A KMS or Vault key provider: rejected as a provider

A provider interface is a second custody model. The `command` source already reaches a KMS or a
Vault, so what ships is a worked example of that source, run in a test against a stub command
shaped like a resolver (nobody here operates a real KMS or Vault), with its failure modes pinned.
`docs/encrypted-copies.md` has the page an operator copies.

Held by `TestRefFieldSetMatchesTheConfiguredOnes` (no fourth source on the reference), the state
vocabulary test in `core/internal/state/encryption_test.go` (two providers) and
`TestTheKeyProviderHasExactlyTwoKinds_1513` (no third kind on `config.RetainedCopyKeyProvider`).

### 2. Re-encryption on rotation: already built, explicit only

EPIC T built `retnd encryption reencrypt` with decrypt-verify before retire and its crash cells.
Re-encrypting automatically on rotation is rejected: it would be unattended egress for every copy
at once, with a bill nobody approved, and the order of a key-compromise response is a judgement a
timer cannot make. Held by `TestNothingStartsAReencryptionOnItsOwn_1515` (V1.3).

### 3. A second cipher for kopia repositories: rejected

Kopia already encrypts its repository under a passphrase, and a second layer protects against
nobody the first does not. `required` on such a set answers `satisfied_by: "repository"`. Held by
the 1296 tests in `core/service/encryption_1296_test.go` and
`TestReencryptByKeyLeavesARepositorySetsCopiesAlone_1513`, with the control
`V a kopia set reaches the re-encrypt selector`.

### 4. Object-name confidentiality: rejected

An opaque name breaks the derived `MediumKey` that convergence, restore and a clean-machine
`catalog rebuild` depend on, and sizes and timestamps would still identify an artifact. ADR 0028
already tells an operator names are readable. Held by the existing control
`the object key of a copy gains an encrypted suffix`.

### 5. Scheduled decrypt-verify: rejected

Unattended egress is not a default anybody asked for, and a sampled mode is the same bill with a
timer. The check exists, operator-initiated, as `retnd encryption verify --allow-egress`. Held by
the existing control `the automatic revalidation ceiling raised to content`.

### 6. A key-usage audit surface: rejected

Key create, rotate, export, confirm and retire are durable rows and feed events already. A second
ledger would be a reporting feature with its own store and retention, and nothing an operator is
stuck without. Nothing is built, so nothing can fail and there is no guard.

### 7. Compression beside encryption: rejected

Artifacts arrive compressed by their producers, ciphertext does not compress, and
compress-then-encrypt leaks through the output length. Held by
`TestStoredSizeIsPlaintextPlusTheSuiteOverhead_1513`: for every registered suite the stored size
is the header, the 16-byte nonce, the plaintext and one 16-byte tag per 64 KiB chunk, with the
control `V the copy path compresses`.

## D1: one custody model

Two provider kinds (managed, external), three reference sources (file, env, command), and no
provider interface. A KMS would have to arrive as a third kind, not a fourth source, and both
shapes are held by the tests above.

## D2: the resolution session

A `command` source used to run about ten times per re-encrypted copy, at least five per fresh
copy in a cycle, three per copy in a dry run, twice per required set on every alert tick and again
on every key list. For a resolver that takes a second or asks a person to touch a token, that is
the failure. So each operation resolves each distinct `command` reference once.

- `keycustody.WithResolutionSession(ctx)` returns a context carrying a fresh session and the
  function that ends it. The function that owns the operation opens it and defers the end:
  `placement.Engine.RunCycle`, `placement.Engine.EncryptExisting`, the dry runs
  (`app.Service.CheckEncryptExisting` and `service.BackupService.PlanReencrypt`), a scrub or a
  decrypt-verify (`app.Service.Scrub`), an alert pass (`app.Service.evaluateAlerts`, which the
  tick and the in-cycle pass both go through) and a read of one backup's copies
  (`service.BackupService.EncryptionCopies`, which probed the key once for the backup and again
  for each copy). V1.2 adds the supersede, and V2.1 (#1516) the policy patch and a set's PUT,
  which resolve the references they name or keep. A session opened inside
  one that is still open reuses it, so the outermost operation owns it.
- Entries are keyed by the hash of the whole reference (`refKey`), arguments included, so two
  references running one executable with different arguments are two entries and a reload that
  changes a reference is a new one.
- The first caller runs the command and concurrent callers wait for it. Success keeps a copy of the
  material, and every caller gets a fresh copy that is zeroed after its callback, so a callback
  that zeroes its own key never touches the cache. Failure keeps the brief error (D3), and later
  calls in the same run get it back with "(as resolved earlier in this run)": a resolver that timed
  out once is not run again for the next 999 copies.
- The end zeroes every cached copy and closes the session. A closed session falls through to
  uncached resolution, so a goroutine holding the context after the operation ended gets no stale
  material.
- File and env references are never cached. They are cheap and keep the property that material
  lives only inside the callback.
- Nothing is durable. There is no session on `Store` or in a package variable, and
  `TestNoResolutionSessionOutlivesItsOperation_1513` requires every call to be bound to local
  names and its end deferred in the same function.

A resolver whose output changes mid-run keeps the run on the key it started with. That is a
property: one run, one key.

The custody lens dissented: it would cache only "this reference yields recipient R" and accept two
runs per copy instead of one per run. The majority held that two runs per copy of a thousand-copy
pass is the failure the epic named, and that the material already sits in the same process for
every copy's decrypt. The dissent stands on the record.

### The key list stops resolving

`GET /encryption/keys` and `retnd encryption key list` read the last time the engine resolved an
external key and run nothing. The resolution every operation already makes inside its one session
(a cycle, a dry run, a scrub, the alert pass when alerting is on) is recorded against the key it
yielded: when, and whether it resolved, with the brief reason when it did not. The record is in
memory, so it is empty after a restart. A key nothing has resolved since reads
`resolvability: not_checked` with the fixed reason "not resolved yet: no backup cycle or alert pass
has used this key", never anything a resolver printed. A checked one reads `resolves` or
`unreachable` with `checked_at`. Managed keys are a local file read and are still checked on the
spot.

The first draft let only the alert pass fill the answer. Alerting is off by default and its pass
returns before it resolves anything, so on those deployments a working key read `not_checked` for
ever under a reason that promised a pass that never ran (found in review of #1719). Recording what
the cycle already resolves costs no extra command and keeps the list command-free. The alternative
of running the external-key probe on every tick even with alerting off was refused: it is a second
resolution per tick for a deployment that asked for none. `provider test` resolves a reference to
answer one question and does not fill the record, because it is not an operation on a key the
deployment holds.

V2.1 (#1516) adds one resolution per engine start, not per tick: the serving engine resolves each
distinct declared reference (the providers and the kept ones) once when it starts, keeps only the
brief error and logs nothing, so the policy can name the key each provider yields after a restart
on a deployment with alerting off. A read still runs nothing.

## D3: where a command's stderr may appear

Only on `retnd encryption provider test` (`POST /encryption/providers/test`), the explicit,
interactive place an operator asks.

- `secretref.CommandError` carries the executable, the cause and the bounded stderr. Its
  `Error()` is the text the source always printed, byte for byte, so the passphrase and medium
  credential paths read as they did.
- `secretref.Brief` returns the same chain with every command error's stderr replaced by
  "its stderr is shown by retnd encryption provider test". `errors.Is` and `errors.As` still see
  the chain.
- Every error leaving `keycustody.WithExternalKey` goes through `Brief`, so alerts, health
  reasons, feed rows, logs, the engine's refusal and the key list carry no stderr.
- `keycustody.DiagnoseExternal` keeps the full error for `provider test`, and even there any
  whitespace-delimited token that a registered suite accepts as a key is replaced by
  "[a key was here and is withheld]". That catches a resolver that echoes what it read, the
  likeliest real leak, without a prefix list to keep up to date.

Stdout never surfaces anywhere.

## D4: the external key lifecycle

An external key is `active`, `superseded` or `retired`. A reference kept only for reading
(`retained_copy_encryption.previous_external_keys`) keeps old copies opening after the provider
moves on, `supersede` takes a key out of `active`, nothing new is written under a non-active
external key, and retire works as it does for a managed key once no ACTIVE copy records it. V1.2
(#1514) builds it, and it is recorded here so the lifecycle and the dispositions are one decision a
reader finds in one place.
