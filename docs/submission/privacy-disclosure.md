# Privacy disclosure

Written to be pasted into a store's own privacy field, and short because there is very
little to disclose.

## Does this application collect personal data?

No. retnd collects no personal data of any kind, from the administrator or from
anyone else. It has no account system of ours, no registration, no licence check and no
account linking.

The one contact detail it holds is one the administrator gives to themselves: a recovery
email address, typed into the setup form, used only to mail that administrator a
password-reset link for their own installation. It is stored on the NAS, it is sent only
to the mail server the administrator nominated, and nobody else ever receives it.

## Does it send telemetry?

No. There is no usage reporting, no analytics, no crash reporting and no version-check
call. There is no opt-out, because there is nothing switched on to opt out of, and there is
no opt-in either: this release ships no telemetry mechanism at all, which is what
§45.5 of the design requires and what the packaging preflight verifies against the shipped
artifact rather than against this sentence. A telemetry endpoint appearing in any packaged
file fails the build.

## What does it connect to?

Five classes of destination, and the administrator chooses every member of all five:
the SFTP sources configured as backup sources (read from, and written to when a recovery
goes back to the source or a write check runs); any storage destination they configured to
hold retained copies (an S3 bucket, or any endpoint that speaks the S3 API); the hosts they
list under `workflows.exec_connections`, which need not be a backup source, where a workflow
hook runs over SSH and receives its script and its environment; if they configured account
recovery, the SMTP server they nominated for the account's own mail; and, if they selected
webhook alert delivery, the one URL they named for alerts, which receives a condition kind,
what it is about (a backup set or a repository), a title, a short message and a time, and
never a credential. The application's own code makes no other outbound connection, and a
test (`core/tests/privacygate`) fails when a package starts connecting out without an entry
in `docs/compliance/outbound-data.md`, which lists every call site, what it sends and when.
Every host it will ever reach is visible in its own configuration.

The published URLs in this package's metadata point at the project's own source repository,
its issue tracker and its container registry. Those are for a human reading the listing;
the application itself never fetches them.

## What data does it store, and where?

On the NAS, in locations the administrator picks at install time:

- The catalog: a SQLite database recording each artifact's source, name, path, state,
  hashes and timestamps. It holds metadata about backup artifacts, not their contents.
- The retained artifacts themselves, in the backup root the administrator chose, which is
  kept a separate directory from the application's own state. If the administrator
  configured a storage destination for a retention tier, the copy for that tier is stored
  there.
- Authentication state: one local administrator record holding an Argon2id password hash.
  Never a plaintext password.
- The account's recovery details: the administrator's recovery email address, and the
  SMTP settings used to reach it. The SMTP password is held as a secret reference rather
  than a value, so the record itself never contains it and no log or API response carries
  it.
- If the administrator turns on retained-copy encryption, what is stored changes shape for
  a backup set that requires it. The copy on the storage destination is an `age` file
  instead of the artifact's own bytes, with a plain JSON sidecar beside the local copy, which is
  not uploaded and stays on the NAS, that names
  the key (by id, never the key), the encryption suite, and the plaintext and stored digests
  and sizes. The local copy stays plaintext, and object names on the destination are not
  hidden. A managed key is kept as an owner-only file beside the configuration, and in the
  catalog the key's id, public recipient, status and times. The key is never in the catalog, a log or an API response. The administrator
  exports a recovery bundle (the key, in a file they choose) and keeps it elsewhere; it is
  the only moment the key leaves the NAS and nothing sends it anywhere. The encryption
  suite changes which kind of age key that is and collects nothing new: the suite's id is
  recorded beside each key and copy, and nothing is sent anywhere. Retiring an external key
  stores nothing beyond that either, except the references the administrator chooses to keep
  for reading, which sit in the configuration beside the key reference they replaced and
  describe where a key is, never what it is.
- Credentials for the configured sources: an SSH private key and a pinned `known_hosts`
  file, both supplied by the administrator, both mounted read-only, and neither ever
  written into the package, the image or any log.

## Does any of it leave the NAS?

Six things, each only where the administrator asked for it.

- The account's own mail: an enrollment confirmation, a password-reset link, or a test
  message, sent to their own address through their own mail server.
- Retained copies, to a storage destination the administrator configured and chose, which
  may be a bucket they do not own or operate. With retained-copy encryption on, the copy
  sent there is the `age` file described above, with its object name in the
  clear. The sidecar is not sent. Nothing is sent to a destination nobody configured.
- Recovered files, to the one target the administrator names for that recovery: their
  own browser (a download the app serves), a staging folder on the NAS, a storage
  destination, or back to the source host over SFTP, which is the default of `retnd recover`
  (a new folder under the source's path). For a storage destination and for the source host,
  a recovery of several backups also writes a `recovery-manifest.json` beside the files that
  lists each file's name, size and SHA-256.
- Alerts, when webhook delivery is on: the kind, the backup set or repository it is about,
  a title, a short message and a time, to the one URL the administrator named.
- Workflow hooks, to a host the administrator listed under `workflows.exec_connections`:
  the hook's script and its environment (which includes any secret the administrator put
  in it) over an SSH session to that host.
- The recovery bundle, only as a file the administrator exports to a place they choose.
  Nothing sends it anywhere.

Nothing else leaves from the application's own code, which is what the test named above
holds. The catalog and the configuration are not uploaded, mirrored or synchronised
anywhere. Credentials go only where the administrator pointed them: a storage destination's
keys sign requests to that destination, an SSH key authenticates to its own host. Nothing
is reported to the project or to any third party.

## Data retention and deletion

Retained artifacts are deleted only by the retention policy the administrator configured,
and only after a plan they confirmed. Removing the application does not delete retained
artifacts: they live outside the application's own state on purpose, and the removal
procedure for every target states that explicitly.
