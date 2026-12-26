# Privacy policy

retnd, `com.iasbuilt.retnd`. This is the privacy disclosure
§73 Work Package 5.2 and §45.5 require, and it is the content the `privacy`
link in `distribution/packaging/compliance.json` resolves to.

Written as statements about what the shipped code does, so that each one can be
checked against the tree rather than taken on trust. Where a claim is checkable
by a test or a grep, the check is named.

## What it does to your source files

It deletes them. After a file has been backed up, verified and committed on the NAS, retnd
deletes that file from the source, an SFTP host or a local folder, once it has shown that the file
is still the one it copied. Over SFTP, where the host gives it no hash, it often refuses and leaves
the file alone; for a local folder the hash is always at hand, so expect the file to go. It does this
for every artifact set that is not `read_only` (the default engine; an incremental set, one that uses the incremental engine, never deletes from its source). A source can carry `read_only` as the default for its
sets, but a set's own `read_only` setting wins over it, so a set with `read_only: false` under a read-only
source is deleted from. A set that is `read_only` is never deleted from. The other writes to a source are a tiny probe file a write check creates and
removes, and the folder a recovery back to the source host adds, never over an existing file.

## What leaves the machine

Nothing that retnd itself originates, apart from the deletion above, which is a request to the
source host the operator named.

The app sends no telemetry, no analytics, no crash reports, no usage counters
and no licence or activation call. There is no cloud account, no vendor
back end and no phone-home on first run or on any run after it. §45.5 states
the rule; `no-mandatory-telemetry` in the cross-provider conformance matrix is
where it is enforced, and it is enforced for every provider column rather than
for one.

The shipped binaries construct several HTTP clients of their own, and only one of
them can leave the deployment toward a host the operator named for it. The container
health check (`apps/generic/cmd/retnd-web`) asks the local process whether it is
healthy over `127.0.0.1`, and never leaves the container. The web UI's reverse proxy
(`apps/common/webhost/serve/ui.go`) forwards browser requests to the engine it was
pointed at. The `retnd` command line's remote client (`core/cmd/retnd/remote.go`,
`core/internal/apiclient`) talks to the engine at `RETND_API_URL`, which is the
address the person running the command gave it. The alert webhook
(`core/internal/alert/httpsink.go`) is the one that can reach an outside host, and
it sends nothing unless the operator selected that channel and named its URL (see
"Alert delivery" below).

The app does open outbound network connections, and it opens exactly the ones
the operator configured. There are five kinds. SFTP sessions to the hosts named
in the operator's own backup sets, made by the pinned rclone packages compiled
into `/retnd` (they read from the source, delete from it after a verified backup in an artifact set that
is not `read_only`, and, when a recovery goes back to it or a write check runs, write to it); SSH sessions to the hosts the operator listed under
`workflows.exec_connections`, which need not be a backup source, where a workflow hook runs
and receives its script and its environment; connections to a storage destination (an S3 bucket, or any endpoint
speaking the S3 API) the operator configured to hold retained copies, which carry
the copies themselves (encrypted, if the operator turned that on, as described below) and, with each, one random identifier written as object metadata so the app can later tell the object is its own,
and the kopia blobs of a set that uses the incremental engine, which go to the bucket the
operator named for that repository;
and, if the operator configured account recovery,
SMTP submissions to the mail server they nominated, carrying account mail
— enrollment confirmation, a password-reset link, a test message — to the
recovery address they nominated; and, if the operator selected webhook alert
delivery, one HTTPS (or, when they allowed it, plain HTTP) request per alert to
the one URL they named. Those connections carry the operator's own data
to the operator's own destination, which for a storage destination may be a bucket the
operator does not run. The project is not in that path, and the app
adds no destination of its own: it has no mail relay, and it cannot send anything
anywhere until the operator supplies a server to send it through.

The list of every call site, what it sends and when is `docs/compliance/outbound-data.md`, and
`core/tests/privacygate` holds it for the Go and web sources of this repository: it fails when
a file starts to dial, run a program or import a library that can dial without a line there,
and when a dependency is added that the list does not classify. It does not look inside the
libraries it lists (rclone, the S3 and kopia code, the MCP library), what a program the operator
configures does, which address a file that is already listed connects to (a second address in it
is not seen), or which bytes go over a connection that is allowed.

### Recovered artifacts leave the deployment only to a person who asked

Recovering an artifact is the one feature that moves retained backup data out of the
deployment, so it is stated here rather than left to be inferred. A recovery delivers one
retained copy to exactly one target the signed-in operator named: a download in their own
browser, a path under the host's recovery staging root, another storage destination they
configured, or the source host the backup came from, over SFTP (the default of `retnd recover`,
into a new folder under the source's path). When several backups are recovered to a storage destination or to the source host at once, a
manifest is written there beside the recovered files (`recovery-manifest.json` in a storage
destination, `manifest-<operation id>.json` on the source host). It lists the operation id and
time, the set, the outcome and the target, and for each file its backup id, name, status, which
copy was used, size, SHA-256 and, for one that failed, the code and message. It sends nothing to us, to a vendor or to any destination nobody configured.
The grant that authorises a download is short-lived, single-use and tied to the session
that asked for it, and every grant and every range served writes an action-log row naming
who asked, which artifact, which copy, where it went and how it ended. This product has one
tier of signed-in identity and no roles, so any signed-in operator can recover any retained
artifact; the audit trail is what stands in for a boundary that does not exist. No
credential, key or recovery secret is written to that log, to a notification or to the
terminal view.

## What the app stores, and where

Everything stays on the machine the app runs on, under paths the operator
chooses at install time. `distribution/packaging/canonical.json` declares them
per platform, and every acceptance procedure in `docs/acceptance/` walks
through creating them.

- **Backup set configuration**: source paths, destination hosts and paths,
  schedules and retention policy. Stored in the config file
  (`/etc/retnd/config.yaml` inside the container).
- **SSH private key and known-hosts file**: the credential material for the
  SFTP destinations. Mounted read-only, never copied elsewhere by the app, and
  never written to a log. The host-key policy is strict: an unknown or changed
  host key stops the transfer rather than accepting it.
- **Run state and history**: the state database records what ran, when, what it
  transferred and what it retained, so the app can answer "is this backup
  healthy" without re-reading the destination.
- **One local account**: a username and a password hash for the web UI, and
  session material for a signed-in browser. The password is stored hashed, not
  recoverable, and the hash never leaves the machine.
- **The account's recovery details**: the email address the operator nominated
  for password recovery, stored as given because a recovery address has to be
  usable rather than merely checkable, and the SMTP settings used to reach it
  — server, port, transport security, sender address and, if the server wants
  one, an account name. The SMTP **password** is not among them: the account
  record holds a reference to it in the same form the app uses for every other
  secret, so the value is resolved when a message is sent and is never written
  into the record, returned by the API or printed in a log. Both live beside the
  account in the state directory, and both are editable in Settings.
- **Encrypted retained copies, only if the operator turns them on**: what is stored
  changes shape for a backup set that requires it. The copy sent to a storage destination
  is an `age` file instead of the artifact's own bytes, with a plain JSON sidecar beside the local copy (not uploaded)
  that names the key (by id, never the key), the encryption suite, and the plaintext and stored
  digests and sizes. Choosing a suite changes which age recipient the key is, and
  nothing else here: no new data is collected, stored elsewhere or sent anywhere, and the
  suite id is the only new value in the database, a metric label or the activity feed. The local copy is not encrypted, and object names on the destination are not
  hidden. If the managed key is used, it is an owner-only file in a `retained_copy_keys`
  directory beside the configuration, and the state database holds the key's id, public
  recipient, status and times, and which recovery bundles were exported and confirmed. The
  key itself is never in the database, a log, an API response, a metric or the activity
  feed. The **recovery bundle** is the one deliberate moment the key leaves the machine:
  the operator exports it to a file they choose and keeps it themselves. Nothing is sent to
  us or to anyone else, and there is no copy of the key anywhere the operator did not put
  it, which is also why a lost key cannot be recovered by anybody. Superseding, keeping,
  re-encrypting under and retiring an external key changes what is stored in no way beyond
  what is already said here: the one thing that is new on disk is the list of references an
  operator chose to keep for reading, `retained_copy_encryption.previous_external_keys` in
  `config.yaml`, which are descriptions of where a key is (a path, a variable name, an
  executable), the same kind of reference the configuration already holds, and never a key.

## Personal data

retnd collects no personal data about the person using it. It has no user
profile, no identifier that follows anyone between installations, and no
analytics identity. It has exactly one contact field, added in #830: the
recovery email address the operator types into the enrollment form for their own
benefit. It exists to deliver a password-reset link to the person who installed
the app, it is used for nothing else, and it is sent nowhere except to the mail
server that same operator nominated.

Personal data can nonetheless pass through the app, because the operator may
choose to back up files that contain some. In that case the app is a transport
and a scheduler, not a processor with its own purpose: it copies bytes from a
source the operator named to a destination the operator named, and it retains
what the operator's retention policy says to retain. Deciding what data is in
scope, and for how long, stays with the operator.

The two categories of data the app itself creates about a person are the local
account described above — including the recovery address and SMTP settings the
operator supplied with it — and the operator-visible run history, and both live
only in the paths listed above.

## Logs

Logs record what the app did: which set ran, how many files moved, what
succeeded and what failed. Secrets are redacted rather than written; that
redaction has its own regression suite, because "we do not log secrets" is a
claim that decays silently.

## Alert delivery

Alerting is off unless the operator turns it on. With the webhook channel selected
(`observability.alerts.delivery: webhook`), each alert is sent to the one URL the
operator named, and nowhere else. An alert carries a condition kind, the backup set or
repository domain it is about, a title, a short message and a time, and never a
credential or file contents. The URL is held as a secret and is not written to a log,
an error or a settings response. Redirects are never followed, so an alert cannot be
bounced to an address the operator did not name. The scrape endpoint (`/metrics`) and
the log stream are not egress: a scraper the operator runs pulls the first, and the
second goes wherever the operator points a shipper.

## Deleting everything

Removing the app and deleting the state, config and secrets directories the
platform's acceptance procedure created removes everything retnd
stored (a managed encryption key included, which is under the config directory;
a recovery bundle the operator exported is theirs and is somewhere they chose). The exceptions are a retained copy the operator configured to go to a storage destination and the blobs of an incremental repository kept in a bucket: they stay
there until the operator or the retention policy deletes them. A move to a storage tier deletes the copy on this machine once the copy on the tier is verified, without asking again. There is nothing held anywhere else, so there is no deletion request to
make of anybody and nobody to make it to.

## Changes

This file is versioned with the source and travels in the release provenance
bundle (`provenance/release-provenance.json`), so the wording a given
release shipped is recoverable by checking out that release's commit.
