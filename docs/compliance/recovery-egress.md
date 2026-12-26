# Recovery: retained backup data leaving through a new door

Until EPIC Q, no route in this product returned a retained backup's bytes. A
backup went in over SFTP, was verified, was kept, and came back out only by an
operator reaching the storage underneath it by hand. `retnd recover` and the
recovery routes are the first way the product itself hands that data back, so
this is a statement of what the new door lets through and what it does about
it. It is written as claims about the shipped code, each with the check that
holds it.

## What leaves

The bytes of one artifact, to exactly one of four places the requester named
when the grant was minted:

- the HTTP client that redeems the grant (`download`),
- a new file under the configured recovery staging root (`staging`),
- another storage destination the operator has already configured (`storage`),
- the source host the backup came from, over SFTP, into a new folder under the source's
  path (`source`, the default of `retnd recover`).

Nothing else. A recovery returns no credential, no key, no source host and no
path from outside the staging root: its responses carry the artifact id, the
copy's medium id, a size, a SHA-256 and, for a staging target, the path under
the staging root that the requester themselves chose. A failure carries a
sentence this product wrote, and the underlying cause goes to the engine log
only, never to a response, the `--json` output or the activity feed
(`TestAnUnexpectedErrorIsNeverEchoedToTheClient`).

## Who may ask

Every authenticated caller, for every artifact. There is no role on
`capabilities.AuthContext` and this change does not invent one. It is the same
position `PUT .../edit-hold` already documents for itself, and it is paid for
with audit rather than authority:

- a grant is bound to the session that minted it (the actor and the instant that
  authentication lapses), is single-use, lives minutes, and is revoked when the
  session ends. The local sign-in reports that instant, and a logout, a password
  rotation or a reset tells the recovery engine, which revokes the session's
  grants and removes what they staged. A trusted-gateway deployment has no
  session of its own: the gateway reports no lapse, so there the binding is the
  actor for as long as the gateway vouches for them, a sign-out at the gateway
  never reaches this process, and the grant's own short lifetime is the bound;
- every mint, every served byte range and every refusal writes one row to the
  action log naming the actor, the artifact, the copy, the target and the
  outcome (`TestEveryMintAndEveryServedRangeWritesOneRow...`);
- an authenticated user can therefore not recover something without leaving a
  record, but nothing stops them recovering it. If what you need to defend against includes
  second half, this is not the control for it, and a role system is a separate
  decision.

## How it is bounded

- **It deletes and overwrites nothing; to the source host it only adds.** The route pair is registered without
  the destructive gate on purpose, because a recovery deletes and overwrites
  nothing. With target kind `source` it writes a new folder (and, for several backups, a manifest)
  under the source's path over SFTP and never over an existing file. The recovery path has no call to delete an object or to list a
  destination, and the destination double used in the tests returns an error
  from both, so a recovery that reached for either would fail its own test. A
  staging output gets a unique name and so never replaces a file. An upload
  target checks that its key is free immediately before it writes, but the
  storage API offers no atomic create-if-absent, so a second writer racing that
  one object key could still win. I am saying that rather than claiming the
  upload can never overwrite.
- **It runs no program.** The recovery packages import no `os/exec` and a test
  holds them to it (a check of imports and of a few call names, which is weaker
  than watching a process seam, and I have not built one). (A storage medium whose credentials are fetched by a
  configured command is the transport's existing behaviour and is not new here.)
- **It cannot be tricked into sending bad bytes as good.** All of the copy is
  read and compared with the size and SHA-256 recorded at ingestion before any
  byte is delivered. A copy with the right size and flipped bytes fails with
  its own code, and a local and a remote failure read differently in the log.
- **It spends only when told to.** A retrieval that bills egress, or needs a
  provider restore first, is refused naming the cost unless the request carries
  an explicit acknowledgement, and the refusal starts no provider job.
- **It leaves nothing behind.** In-flight files have exclusive unique names, are
  removed on every failure and on cancellation, are swept after a TTL, and are
  reconciled at engine start. A removal that fails is reported separately from
  a recovery that failed, because one means no bytes and the other means a
  filling disk.

## Where a copy rests while it is being recovered

In a private file under the recovery staging root, which is
`assurance.staging_root` and sits beside the state directory unless the
operator says otherwise (`<state dir>/recovery-staging`), created with mode 0600
inside a directory of mode 0700. A recovery test stages in the same directory.
It is as sensitive as the artifact itself: it is the artifact. It exists
from the start of a recovery to its end (a `storage` target) or until the operator
collects it (a `staging` target, kept for `assurance.staging_ttl`, a day unless
changed, and then swept). A download rests nowhere: it is streamed from the
retained copy, and the only thing kept beside the state directory is a small
chunk-digest file per artifact (`<state dir>/recovery-index`, 32 bytes per 4 MiB,
no content). If the
backup is encrypted at rest by the operator's own tooling, the staged copy is
whatever that tooling produced. A recovery does not decrypt anything. That includes a copy
this product encrypted itself (retained-copy encryption): a recovery reads the stored
object and compares it with the artifact's plaintext digest, and an encrypted
copy is opened with `retnd encryption decrypt` (or the key and the stock `age` tool) instead, as
[encrypted copies](../encrypted-copies.md) describes.

## What this does not claim

- It does not claim end-to-end confidentiality in transit. The download is as
  private as the connection in front of the engine, which the operator runs.
- It does not claim a staged file is erased from the disk rather than unlinked.
- It does not claim the log holds nothing sensitive: it holds artifact ids and
  medium ids, which an operator already sees.
