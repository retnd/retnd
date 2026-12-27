# Installing retnd on a Docker host

Issue #262. `scripts/install/install_docker_host.py` brings the engine and the Web UI
up on a machine you have SSH on, or refuses and tells you exactly which prerequisite
stopped it.

```
python3 scripts/install/install_docker_host.py install
```

That is the whole command on a bare host (issue #347). It installs under
`~/retnd`, generates an SSH keypair and an empty `known_hosts` under
`<prefix>/secrets` if they are not there, and prints the public half with a note that
it belongs in the `authorized_keys` of whichever host you are backing up.

Every flag is still there when you want it, and naming one changes only that one:

```
python3 scripts/install/install_docker_host.py install \
    --prefix /volume1/retnd \
    --ssh-key /volume1/retnd/secrets/id_ed25519 \
    --known-hosts /volume1/retnd/secrets/known_hosts \
    --image ghcr.io/retnd/retnd:0.8.1
```

**One file, and no checkout.** Copy
`scripts/install/install_docker_host.py` to the machine on its own and run it: it needs
no repository beside it, nothing else from this project on disk, and nothing outside the
Python standard library. It used to refuse with exit 19 here, because it copied
`container/compose.yaml` and that file only exists inside a git checkout, which is the
one thing an operator installing onto a NAS does not have. It now carries that
definition itself (see [It derives from the canonical
definition](#it-derives-from-the-canonical-definition-it-does-not-restate-it) below for
what keeps the copy honest).

### `enroll-link`: a fresh enrollment link when the old one lapsed

```
python3 scripts/install/install_docker_host.py enroll-link
```

The link an install prints lasts 30 minutes and works once. Nothing reissues it
while the engine keeps running, so the way back from a lapsed one is to restart
the engine: it issues a token during startup whenever no administrator exists
yet. This does that and prints the notice it produced.

It reads back the **last** notice in the log rather than the first, and that is
the reason this exists as a command instead of as two lines of documentation. A
container keeps its log across a restart, so afterwards there are two notices in
it and the dead one comes first. Telling an operator to eyeball that is how
somebody pastes an invalidated link into a browser and reads a refusal that does
not explain itself.

Three refusals, each with its own exit code, because they call for different
reactions:

- Nothing installed at `--prefix` (19). There is no engine to restart.
- No engine container (30). Bring the deployment up first; the refusal prints the
  command.
- **An administrator already exists (53).** Enrollment is a one-time door and it
  closed when that account was created. Sign in instead. If the password is lost,
  use **Forgot password** on the sign-in page: it mails a single-use reset link,
  valid 30 minutes, to the recovery address that account was enrolled with, and
  completing the reset signs every existing session out. `install --mode
  factory-reset` is the answer only when that route is gone too — no recovery
  address was ever confirmed, or the mail server it was configured against no
  longer accepts the message — and it is destructive: it archives the
  administrator record, the catalog and the configuration and reopens enrollment,
  leaving the retained backups on disk.
  Its own exit code because retrying will never change the answer, where retrying
  a 30 is reasonable.

### Finishing the first run from a terminal

A fresh install normally writes its own default `config.yaml` on first start, so it's a
configured engine from its first second and `retnd backup-set create` beside it is an
ordinary routed create. When it can't (the configuration directory isn't writable yet, or
the state it found is ambiguous enough that it won't decide on its own), the engine serves
the first-run setup flow instead and waits for its first configuration.

On a headless install nobody is looking at that wizard, and stopping the engine to let the
command line write `config.yaml` stops the container you typed it in. So `backup-set
create` hands the first configuration to the engine instead, as `POST
/api/v1/system/first-run`, which is the same request the wizard sends (#1254). It needs a
route to the engine, the same three variables every routed write uses:

```
export RETND_API_URL=http://127.0.0.1:8080
export RETND_API_USERNAME=admin
read -rs RETND_API_PASSWORD && export RETND_API_PASSWORD
retnd backup-set create api/postgres --host ... --ssh-key-file ... --known-hosts-line ...
```

`http://127.0.0.1:8080` is the engine's own listener from inside its container; from the
host it's the published Web UI port. `retnd ssh-key import`, `list` and `discover` and `retnd
ssh host-key-probe` go to the same engine with the same variables, so the key step works the
same way (they find the engine through `$STATE_DATABASE` or the packaged journal path, since
they take no `--state-database` of their own). The administrator has to exist first, so enroll it
before you run this: with the link the install printed (or `enroll-link` above) in a browser,
or from the same terminal with `retnd auth enroll --username admin --token-stdin
--password-stdin`, piping the link (or its token) and then the password in as two lines. That
one needs only `RETND_API_URL`, since there is no account to sign in as yet, and it is the way
in when nobody can open the link, because `retnd-web auth create-admin` refuses while the
serving container holds the store. Without the variables the command refuses with exit 3 and
says how to give it a route, and nothing is written. The engine writes the configuration and starts serving it in place, and the
command prints the set exactly as the engine wrote it. If the engine couldn't start serving
it in place, the command says so and still exits 0, because the configuration is written:
restart the engine and it picks it up. The engine can take a few minutes over this on a slow
NAS (it proves the connection and opens its journal), so the command waits up to twelve
minutes for the reply; if the reply still doesn't come, it asks the engine whether it's
configured now and tells you which it is. If the wizard or another terminal finished first,
it says nothing of yours was written, and `retnd sources` shows what the engine has.

Beside an engine that's already configured, a create aimed at a path with no `config.yaml`
(a mistyped `--config`, say) is still refused with exit 3 and nothing sent. That engine
won't take a first configuration, so the fix is pointing `--config` at the right file.

### `--cli-only`: the command line, and no web host at all

```
python3 scripts/install/install_docker_host.py install --cli-only
```

Everything above still happens (the directories, the keypair, the pinned image, every
refusal), and then the deployment comes up a different shape. The engine container runs
`/retnd daemon` instead of `/retnd-web serve`, the `web-ui` container is never started, and
nothing publishes a port on the host, so no process in the deployment serves HTTP and
the `retnd-web` binary is not executed anywhere. The installer writes a wrapper to
`<prefix>/bin/retnd` and that is the interface:

```
~/retnd/bin/retnd status
~/retnd/bin/retnd sources
```

It is `docker compose run --rm --no-deps --entrypoint /retnd retnd`, not
`exec`, deliberately. `exec` needs a running container, and the first command anybody
needs on a fresh CLI-only host runs before anything has been started. A one-off
container gets the same image, mounts, uid and network as the engine, so a command that
has to reach a serving engine still reaches it, and `--no-deps` keeps a read from
starting the engine as a side effect of being run.

**A fresh `--cli-only` install starts nothing, and that is the design.** A full install
has a first-run wizard, so it can come up with no configuration at all and hand you a
link. `retnd daemon` has no such thing: it is refused rather than started when there is no
`config.yaml`, so starting it on a fresh host would produce a container that exits, gets
restarted, exits again, and an installer that either claims success over a crash loop or
waits out its timeout for a state that can never arrive. So it stages everything, starts
nothing, exits 0, and prints the command that writes the first configuration. Creating
the first backup set writes the first `config.yaml` along with it (issue #176), so
there is no file to hand-author first.

Since there is nothing serving, there is no health endpoint to ask either. What the
installer checks instead is that the container stays running for a settle window rather
than for one sample: `retnd daemon` is running for part of every restart cycle, so a
single `docker compose ps` would report a crash loop as an install about half the time.

The shape is recorded as `CLI_ONLY` in the staged `.env` and adopted on a later run the
same way the credential paths are (see [The credentials in that same
`.env`](#the-credentials-in-that-same-env-are-kept-not-re-guessed) below). A bare re-run
of a CLI-only deployment stays CLI-only, because an upgrade is not the place to start
publishing a Web UI on the LAN of a host somebody deliberately installed without one.
`--no-cli-only` converts it back, and says so.

### Compatibility: `--prefix` no longer defaults to `/volume1/retnd`

It defaults to `~/retnd`. If you have a script that relied on the old default
being applied for you, pass `--prefix /volume1/retnd` explicitly. The old
default was a guess at one NAS vendor's share layout that was wrong by a directory name
on the actual UGREEN this was proven on, and wrong entirely on anything not
Synology-shaped, so it never once saved anybody a flag.

### What is generated, and what is still a refusal

A **defaulted** credential path that does not exist is created. An **explicitly named**
one that does not exist is still a refusal, and deliberately: generating a different key
under a path you typed would hand you one the far host has never seen, while reporting
success. An existing key is never regenerated over, whatever its age, because replacing
one silently breaks every source already trusting it.

The private half is still never read and never printed. Only the public half is.

Directories the installer creates are born `0700`. Directories that already exist only
lose group and world **write**, so read bits you set on purpose survive. That is not
cosmetic: the engine refuses to use an SSH key if any directory in its whole ancestry is
group- or world-writable, since anyone holding that bit can replace the key whatever the
key file's own mode says. Ancestors *above* `--prefix` belong to whoever set the machine
up, so those are named in a warning with the exact `chmod go-w` rather than changed.

Seven subcommands: `preflight` checks and creates nothing, `install` checks then
installs, `status` reports, `enroll-link` mints a fresh enrollment link,
`uninstall` removes what the installer made, `network-doctor` diagnoses (and,
asked to, repairs) Docker bridge networking, and `network-undo` removes exactly
what a repair added. See [Known-good, and known-bad](#known-good-and-known-bad) below for what the
two network commands are for.

Flags are scoped to the subcommand that reads them, so `<subcommand> --help` lists only
what that subcommand actually uses. A flag valid on one is not necessarily valid on
another: `--ssh-key`, `--image` and the rest of the install prerequisites exist on
`preflight` and `install` alone, since nothing else ever reads a credential path or an
image reference. If you have a script from before this scoping, the one rename to know
about is on `status`, which used to take `--fix-network` to decide whether to run its
read-only bridge check and now takes its own `--check-network` instead. Anything else
that moved fails loudly at parse time with "unrecognized arguments" rather than being
quietly ignored.

## What it assumes about the machine, and what it does not

It assumes Python 3.8 or newer, Docker, Compose v2 or newer, and an account that can
reach the Docker socket. It assumes nothing else. In particular it does **not** assume
root, and it does not assume `sudo` works: the machine it was proven on is a UGREEN NAS
whose SSH account is uid 1001, has no passwordless sudo, and is in the `docker` group
and nothing more.

That single fact decides most of the design. The installer cannot `chown`, cannot
install a package and cannot bind a privileged port, so a directory owned by somebody
else is a refusal rather than a repair, and it says so in as many words rather than
calling `sudo` and hoping.

Standard library only, deliberately. A NAS appliance may not let you install anything,
and an installer with its own dependencies is an installer that cannot run on the
machines that need it most.

## What it refuses, and what each refusal means

Every one has its own exit code, so a wrapper can branch on the reason instead of
parsing prose.

| exit | refusal |
|---|---|
| 10 | Python is older than 3.8 |
| 11 | this architecture has no released image |
| 12 | Docker is absent, or the daemon is not reachable by this account |
| 13 | `docker compose` is absent, or is v1 |
| 14 | a host directory is missing, is not a directory, or is owned by another uid |
| 15 | the listen port is held by something that is not this project |
| 16 | too little free space on the backup volume |
| 17 | an explicitly named SSH key or `known_hosts` is missing, or the installed `.env` names one that is no longer there, either is not a regular file, or the key is readable beyond its owner |
| 18 | the image is neither present, nor loadable from an archive, nor pullable |
| 19 | `--compose-file` names a path that is not there, or this installer's own embedded runtime definition does not match the digest recorded beside it |
| 20 | an install is already here and the mode did not settle what to do about it, a factory reset was not confirmed, or this run's directories are not the installed ones |
| 21 | the install here is newer than the version this installer carries |
| 30 | a Docker command failed |
| 31 | the stack started but did not reach the state that counts as installed |
| 40 | sudo has no terminal to prompt on |
| 41 | the sudo password was not accepted |
| 42 | this account may not run that as root |
| 43 | bridge networking is broken and was not repaired (`--fix-network=never`, or `diagnose`) |
| 44 | the correction was applied and a bridged container still cannot originate traffic |
| 45 | bridge networking is broken and the responsible rule could not be identified |
| 50 | `--release` and `--image` name different versions, or `--image` already pins a digest |
| 51 | `--release` was given together with `--no-pull` or `--image-archive` |
| 52 | the tag being installed no longer points at the digest this release recorded |

Compose v1 is refused rather than tolerated because the deployment gates the Web UI on
`depends_on: condition: service_healthy`, and v1 ignores that. It would appear to work
and would start the UI before the engine was listening.

## Naming a previous release, and proving the one it carries

`--release X.Y.Z` installs a published release other than the one this installer
carries:

```
python3 install_docker_host.py install --release 0.3.3
```

It fills the tag in `--image` and nothing else. It is not `--version`: that name
belongs to "print your own version", and this program's identity is the release
it carries.

When `--image` already names a version, the two have to agree. If they do not,
this refuses with exit 50 rather than pick a winner, because installing a version
other than the one you typed, quietly, is the failure the flag exists to prevent.
An `--image` that already pins an `@sha256:` digest is refused the same way: a
digest names exactly one image and is the stronger claim of the two, so `--release`
will not weaken it and will not decorate it with a tag that may describe something
else. An `--image` with no tag at all is the one case it fills in.

`--no-pull` and `--image-archive` are the offline paths and resolve nothing against
a registry, so `--release` alongside either of them is exit 51. Pick the release on
a machine that can reach the registry, `docker save` it, and bring the tarball over.

`latest` is refused, and so is anything else that is not an orderable version.
A host installed from a moving tag records `VERSION=latest` in its `.env`, which
orders against nothing, so no later installer can tell whether it is moving that
host forwards or backwards. The registry does carry a `latest` tag (see below), but it
is for people pulling by hand, not something to install a host from.

### What `ghcr.io/retnd/retnd:latest` is, and is not

Every release moves `latest` to the new version's index digest, so
`docker pull ghcr.io/retnd/retnd:latest` gives you the newest release. It is the same
digest as the version tag, which means the cosign signature and the SBOM attestation
verify for `latest` exactly as they do for `0.8.1`. It only moves forward: a backport
(a 0.5.x fix cut after 0.6.x) and a prerelease never take it, the same rule that decides
which release GitHub marks "Latest".

It is a moving name, so it is the wrong thing to put in a compose file, a script or a
host's `.env`. Those keep pinning the version's digest (`image@sha256:...`), which is
what the installer does by default and what `--release` resolves for you. `latest` is
for humans and quick pulls.

### The digest, and why the default does not float

Preflight prints the reference it is about to install before anything is created,
and then proves it:

```
  ok   installing ghcr.io/retnd/retnd:0.8.1
  ok   ghcr.io/retnd/retnd:0.8.1 is sha256:..., the identity the release
       manifest records for 0.8.1
```

A registry tag is a mutable pointer, which `scripts/release/publish-image.sh` says
in its own words, so "install this version" is a claim about a name until something
compares the name to a recorded identity. `container/release-manifest.json` records
that identity at push time, the installer carries a copy of it, and one anonymous
HEAD against the registry settles it. If the tag has moved, this refuses with exit
52 and tells you how to install the recorded digest by identity instead. No cosign,
no dependency: the installer is standard library only because a NAS may not let you
install anything.

**Read the manifest state before you expect that line.** A release is cut before
it is pushed. During that window the manifest records `index_digest: null`, the
installer carries no digest, and preflight prints this instead:

```
  ok   installing ghcr.io/retnd/retnd:0.8.1
  !!   0.8.1 is cut and not pushed, so container/release-manifest.json records no
       identity for it and there is nothing here to hold
       ghcr.io/retnd/retnd:0.8.1 to.
```

That warning is never a refusal. Copying 0.8.0's digest forward would compare a
correct 0.8.1 image against the previous release's identity and reject it. After
the release workflow pushes 0.8.1, its `merge-back-to-main` job reads the index
digest from GHCR, updates the manifest and this installer together, regenerates
provenance and runs the consistency suites before pushing the record to `main`.
Until that automated commit lands, `--release 0.8.0` installs the last release
this candidate installer can prove, or `--image-archive` installs a build you
made yourself.

That proof only covers the release the installer carries, and a release cut after
this installer was written can never have a digest in it. That is why the `--image`
default is pinned rather than floating onto whatever is newest: a floating default
would install on the registry's word alone, which is the posture the digest exists
to replace.

What the installer does instead is tell you. Preflight lists the published releases,
ordered by version rather than by push order and with prereleases excluded, and says
so when a newer one exists and where to get its installer. That check is read-only,
it never changes what is installed, and if it cannot reach the registry the only
consequence is a missing line.

### Taking a release candidate onto a host

A candidate is not on the registry, so it goes in through the offline path, the same
way a release goes onto any host. Build the image, save it on the machine that built
it, bring the tarball over and upgrade with it:

```bash
docker save retnd:0.8.2-rc.2 -o retnd-0.8.2-rc.2.tar
python3 install_docker_host.py install --mode upgrade \
  --image retnd:0.8.2-rc.2 --image-archive retnd-0.8.2-rc.2.tar
```

That gets the installer's own safeguards, which a hand-written `compose.image.yaml`
does not: the engine's configuration and state database are archived before anything
is touched, and the downgrade guard orders `0.8.2-rc.10` after `0.8.2-rc.2` and both
before `0.8.2`, so moving a host from a release back onto its candidate is refused.

Three things are different from installing a release, and none of them is a failure:

- Preflight prints a `!!` line saying the candidate has no recorded digest. That is
  true: only the release this installer carries has one, so nothing here can hold the
  archive to an identity. After the load the installer prints the image id, and that
  id is what you compare with the one on the machine that built it.
- An archive that holds a different tag than `--image` names is refused with exit 18
  before the stack is stopped, naming both tags.
- `--release` cannot be combined with `--image-archive` (exit 51): name the candidate
  with `--image`.

## Install modes, and what each one keeps

`install` has three modes, chosen with one flag rather than three, because two knobs
for one decision is how they end up disagreeing.

| `--mode` | keeps | destroys | archives first |
|---|---|---|---|
| `fresh` | nothing to keep | nothing | nothing |
| `upgrade` | users, backup sets, catalog, retained backups | nothing | state, users, config, imported keys, pinned host keys |
| `factory-reset` | retained backups | administrator record, catalog, configuration | the same set, moved rather than copied |

`fresh` is the default when nothing is installed, and it refuses when something is:
fresh means the host is empty, so meeting an install contradicts the instruction.

`upgrade` copies the state aside before touching anything and reports where. It does
not copy the retained backups: they are the point of the product, they can be
enormous, and an upgrade does not modify them, so duplicating them would double the
disk usage and protect against nothing. Upgrading onto the version already installed
converges and says so, rather than claiming a version moved. Upgrading onto an
**older** version is refused, because a catalog written by a newer build is not
something this can promise to read back.

`factory-reset` prints what it will destroy, by name and count, **before** it asks, and
it has to be confirmed in as many words: the literal word `factory-reset` typed at the
prompt on a terminal, or `--confirm-factory-reset` where there is no terminal to type
on. `y` is what a finger presses to get past a prompt; the word is what somebody types
having read the list above it. It moves that state into a timestamped archive rather
than deleting it, so the decision stays recoverable. It leaves the retained backups on
disk (it drops the catalog that describes them, not the files), and it leaves
`<prefix>/secrets` alone, so `--ssh-key` and `--known-hosts` survive a reset. The
preview names all three.

Both modes **stop the stack first**, and this is not housekeeping. The engine opens the
state database with `journal_mode=WAL`, so copying it while the engine is running
produces a torn snapshot whose newest committed transactions are in a `-wal` beside it,
and moving it out from under an open file descriptor does not stop the engine writing
to it. A factory reset uses `down` rather than `stop` for a third reason: `docker
compose up -d` against a stack whose configuration has not changed is a no-op, so a
reset back onto the same version with an unchanged `.env` left the old engine serving
the old catalog while the installer printed success.

The archive captures `state.db`, `state.db-wal` and `state.db-shm` together, because
the first without the other two is a database missing its most recent commits. It puts
`state/local-auth.json` **first**, because the plan is executed in order and a failure
part way through a move otherwise leaves the catalog gone and the administrator record
present, which is an engine that reports an administrator already exists, issues no
enrollment link, and locks everyone out. That is the exact failure the archive exists
to prevent.

Archives are not pruned, and they are not unlimited either. Each one holds a copy of
`config/ssh_keys`, which is where the engine keeps the keys imported through the Web UI,
and of `config/retained_copy_keys`, where it keeps the managed encryption keys, so an
unbounded pile is an installer that multiplies private key material every time it
runs. Once there are five, `install` refuses and names them: deleting one for you would take
back the recoverability that moving rather than deleting is there to provide. `preflight` and
`install` both check that before anything is stopped, so the deployment keeps running while you
make room. If the archive itself fails after the stop (a full disk, say, or a folder that
appeared in between), an upgrade starts the services that were running again before it exits,
because it has only copied by then. A factory reset doesn't, because it may have moved part of
the state already.

If you turned on retained-copy encryption with a managed key, that key is a file under
`config/retained_copy_keys`, beside `config.yaml`. The installer treats it like `ssh_keys`:

- `upgrade` copies it into the archive and leaves the live directory alone, so the running
  install keeps its key.
- `factory-reset` moves it into the archive together with `state.db`, which holds the key
  registry. The archive stays self-consistent (the journal and the keys its encrypted copies
  name), and the clean install starts with no key files nobody knows about. The preview
  counts the key files and says that copies encrypted under them are unreadable without the
  key or its recovery bundle.
- `uninstall` removes nothing under the host directories, and says the managed keys are among
  what it leaves in place.
- On Synology the package scripts (`preupgrade`, `postupgrade`, `preuninst`, `postuninst`)
  delete nothing and DSM keeps `etc/`, so the key directory survives upgrade and uninstall.

An archive that holds key material is the same trade as the one that already holds
`ssh_keys`: same host, same disk, created `0700`, and the managed key never protected
against whoever owns the machine (it protects against whoever owns the bucket). The
recovery bundle you exported is still the copy of the key that matters, so before any
upgrade or reset on a deployment that encrypts, check that you can put your hand on it. See
[encrypted copies](encrypted-copies.md).

## Rolling back a release that carried a migration

You can back most releases out by pinning the previous image. Not one that carries a schema
migration, and 0.8.1 is one of those (migration 0023, #1528). Every migration the
engine applies is recorded in `schema_migrations` inside `state.db`, and a build that finds a
version there it doesn't carry refuses to open the journal. So once 0.8.1 has started, 0.8.0
stops at startup with:

```
service: open state: state: database schema is newer than this binary's migrations: version 23 is recorded in the database but not compiled into this binary
```

Builds from 0.8.1 on print the same line with the time the newer build applied that version
in it, for example `version 23 (applied 2026-11-21T04:10:00Z) is recorded in the database but
not compiled into this binary`. It's always UTC, so you can match it against the timestamp of
the archive you took before upgrading. 0.8.0 shipped before that, so it prints the line
above as is.

The process exits with status 1, and under compose (`restart: unless-stopped`) that's an
engine container restarting and printing the same line over and over. `web-ui` waits for a
healthy engine, so what you notice first is usually the Web UI not answering. The refusal is
harmless every time: it's decided before anything is written, and the engine leaves every
file in the state directory exactly as the newer build left it. It's also all 0.8.0 will tell
you: it shipped before 0023 existed, so it can't say what to do next. This section does.

There's no downgrade command, on purpose: it would be the one program that edits
`schema_migrations`, which the migration runner never does. The engine's in-memory copy
exists only to undo a migration that failed. After one that succeeded, it keeps a copy of the
journal on disk for you ([below](#when-nobody-took-an-archive-the-engines-own-copy)), but
that covers the journal only. The full way back is a copy of the state and config directories
taken **with the stack stopped, before the newer build first started**:

- **`install --mode upgrade` takes it for you.** It's the `archive-<timestamp>` directory under
  `--prefix` that the upgrade named (`==> Archived N item(s) to ...`). Inside, each directory
  is a folder named after the last part of its path: `state/` and `config/` with the default
  layout, and `db/` for a `--state-dir /volume1/docker/retnd/db`. The blocks below work that
  out from `.env`, so they don't care which.
- **A deployment upgraded by hand** (editing the `image:` lines in `compose.image.yaml`, or
  `docker compose pull`) has no archive unless you took one. Take it as below, between `stop`
  and the first `up` on the new image.

`install --release <older> --mode upgrade` is not a way back. The installer refuses an older
version (see above), and it couldn't undo a migration anyway. Everything here assumes the
layout the installer gives you (a prefix with `.env`, `compose.yaml` and
`compose.image.yaml`). A NAS package that upgrades itself (a Synology `.spk`, say) takes no
archive and has its own layout, so the blocks below don't apply to it as written.

Each block below runs from `--prefix` (`~/retnd` unless you chose another) and is a
`sh -eu` script, so it stops at the first thing that goes wrong instead of carrying on. If
`PUID` in `.env` isn't your own account, put `sudo` in front of each `sh`, and use the same
account for all three: the files are the engine's, so reading them into the archive, moving
them aside and handing them back to `PUID` all need that account or root.

### Taking the archive by hand

It copies exactly the installer's list (`archive_plan` in `install_docker_host.py`), in its
order, into folders named the way the installer names them:

```
cd ~/retnd
sh -eu <<'EOF'
STATE_DIR=$(sed -n 's/^STATE_DIR=//p' .env)
CONFIG_DIR=$(sed -n 's/^CONFIG_DIR=//p' .env)
docker compose -p retnd --env-file .env -f compose.yaml -f compose.image.yaml stop

ARCHIVE=$PWD/archive-$(date +%Y%m%d-%H%M%S)
ARC_STATE=$ARCHIVE/$(basename "$STATE_DIR")
ARC_CONFIG=$ARCHIVE/$(basename "$CONFIG_DIR")
mkdir -m 700 "$ARCHIVE"
mkdir -p -m 700 "$ARC_STATE" "$ARC_CONFIG"
for f in local-auth.json state.db state.db-wal state.db-shm; do
  if [ -e "$STATE_DIR/$f" ]; then cp -a "$STATE_DIR/$f" "$ARC_STATE/"; fi
done
for f in config.yaml ssh_keys known_hosts.d retained_copy_keys; do
  if [ -e "$CONFIG_DIR/$f" ]; then cp -a "$CONFIG_DIR/$f" "$ARC_CONFIG/"; fi
done
cp -a .env compose.image.yaml "$ARCHIVE/"
echo "archived; to check it, export ARCHIVE='$ARCHIVE'"
EOF
```

The `archive-` name is deliberate: `install` counts it toward its limit of five, which is
right, because it holds the same private keys an installer archive does. The last copy isn't
on the installer's list. `.env` and `compose.image.yaml` name the image you're leaving, which
is the one thing going back needs and an installer archive doesn't keep.

The block stops the stack before it copies anything. If it fails partway (a full disk, say),
the stack stays stopped and the half-made archive is no good: start the stack again with
`up -d`, remove that `archive-*` directory, fix the cause and take it again.

### When nobody took an archive: the engine's own copy

A start that applies a migration to a journal that already existed keeps what that journal
looked like just before the migration runs. It's a directory next to
`state.db`, named for when it was taken and the schema it holds:

    state/pre-migration-20261121T041000Z-schema22/
        MANIFEST        what it is, when, and the schema it holds
        state.db        the journal as it was
        state.db-wal    only if there was one

The engine logs where it went (`kept a copy of the journal as it was before the migration`).
It never reads the directory back: it's for you, and it's what's left when you upgraded by
`docker compose pull` or by editing `compose.image.yaml` and nobody took an archive. Things
worth knowing:

- It's private: the directory is `0700` and the files `0600`.
- It's the journal only. It has no `config.yaml`, keys or `local-auth.json`, so it's a way back
  for the schema and not a full archive. An archive you took yourself is still better.
  It holds no key material and no password (those live in `config/` and `local-auth.json`), and
  agent tokens appear only as SHA-256 digests, but it is a complete record of what the deployment
  backs up and from where, so treat it as you treat `state.db`.
- It's a condition of migrating. The copy is written before the migration, by every start that
  migrates an existing journal (the daemon and every command alike; `retnd check` leaves a journal that
  needs a migration alone and says so). If the state directory's filesystem hasn't got room for it
  (room for the copy twice over, and at least 1 MiB) or the write fails, the engine logs a warning and
  refuses to migrate, and the journal stays as it was. `retnd status` shows `kept at <path>` for the last
  start's copy, and `GET /api/v1/system/health` carries it as `pre_migration_copy_path`. It's the running engine's own record of its last
  start, so it's gone after a restart that migrates nothing; the log line `pre-migration copy of the
  journal` stays.
- It is opened and integrity-checked before the migration runs, and a copy that doesn't open stops
  the migration. Making it needs about the journal's size plus 100 MiB of memory, and free disk of
  twice the journal's size (the check reads the copy through hard links, so it adds none). On a
  955 MiB journal I measured 1.25 GiB of memory, 1.9 GiB on disk at the peak and 2.2 seconds on MARS
  (amd64). With too little free disk the start refuses to migrate and says so. With too little memory
  (a container limited below the journal's size plus 100 MiB) the kernel kills the process without
  a message from retnd. The journal is untouched either way and the next start with enough room
  migrates it.
- It keeps the five newest, and the newest copy of each schema is never one of the ones removed, so
  a start that dies over and over can't push out the way back from an older build. The cap is applied
  before the migration runs. Past it, the oldest go first, by the time in the name, and each removal is logged. It never removes the copy it just made, a directory without a `MANIFEST`,
  one it didn't name, or one for a schema newer than this build knows (a newer build made it).
  Move a copy you want to keep out of the state directory.
- A start that migrates nothing, a first-ever start, and a refused start keep nothing.
- A start killed while writing a copy can leave a `.pre-migration-<digits>` directory. The next
  start that migrates removes it and logs the path; until then it's safe to delete by hand.

To go back from it, build an archive-shaped directory out of it and use the steps below with
`ARCHIVE` pointing there. `local-auth.json` comes from the live state directory, since the
going-back block moves it aside and puts back whatever the archive holds:

```
cd ~/retnd
sh -eu <<'EOF2'
STATE_DIR=$(sed -n 's/^STATE_DIR=//p' .env)
COPY=$STATE_DIR/pre-migration-20261121T041000Z-schema22   # the one the log named
ARCHIVE=$PWD/rollback-from-copy-$(date +%Y%m%d-%H%M%S)
mkdir -m 700 "$ARCHIVE" "$ARCHIVE/$(basename "$STATE_DIR")"
for f in state.db state.db-wal; do
  if [ -e "$COPY/$f" ]; then cp -p "$COPY/$f" "$ARCHIVE/$(basename "$STATE_DIR")/"; fi
done
cp -p "$STATE_DIR/local-auth.json" "$ARCHIVE/$(basename "$STATE_DIR")/"
echo "built; export ARCHIVE='$ARCHIVE' and set WANT to the schema in the copy's name"
EOF2
```

Then run "Checking the archive" and "Going back" as written, changing `WANT=22` in each to the
number after `schema` in the name. Stop the stack before you build it, so `local-auth.json` isn't read
mid-write.

### Checking the archive before you go on

Don't start the new image until the archive checks out. Name the archive first, by the path
the take block or the installer printed (`ls -d ~/retnd/archive-*` lists them all):

    export ARCHIVE=~/retnd/archive-20261121-041000

Nothing below guesses it, because any archive at the right migration would pass the check,
and restoring an older one than you meant quietly throws away everything in between. The
check reads a copy, because opening a WAL journal writes its `-shm` and the archive should
stay exactly as taken. It uses the `python3` the installer already needs, so it wants no
network and no extra image (on a host without one, run the same thing in any container that
has `python3`, with the prefix mounted read-only). Set `WANT` to the newest migration of the
release you'd go back to, `22` for 0.8.0:

```
cd ~/retnd
sh -eu -s "${ARCHIVE:?export ARCHIVE=<the archive directory> first}" <<'EOF'
ARCHIVE=$(cd "$1" && pwd)
WANT=22
ARC_STATE=$ARCHIVE/$(basename "$(sed -n 's/^STATE_DIR=//p' .env)")
python3 - "$ARC_STATE" "$WANT" <<'PY'
import datetime, os, shutil, sqlite3, sys, tempfile
src, want = sys.argv[1], sys.argv[2]
if not os.path.isfile(os.path.join(src, "state.db")):
    sys.exit(f"no state.db in {src}: this archive is not a way back")
taken = datetime.datetime.fromtimestamp(os.path.getmtime(os.path.join(src, "state.db")), datetime.timezone.utc)
with tempfile.TemporaryDirectory() as tmp:
    for f in ("state.db", "state.db-wal"):
        if os.path.exists(os.path.join(src, f)):
            shutil.copy2(os.path.join(src, f), tmp)
    db = sqlite3.connect(os.path.join(tmp, "state.db"))
    integrity = db.execute("PRAGMA integrity_check").fetchone()[0]
    version = db.execute("SELECT max(version) FROM schema_migrations").fetchone()[0]
    artifacts = db.execute("SELECT count(*) FROM artifacts").fetchone()[0]
    db.close()
print(f"archive:         {src}\njournal from:    {taken:%Y-%m-%d %H:%M:%S} UTC")
print(f"integrity_check: {integrity}\nmax(version):    {version}\nartifacts:       {artifacts}")
if integrity != "ok" or str(version) != want:
    sys.exit(f"this archive is not a way back to a release at migration {want}")
print("the archive checks out")
PY
EOF
```

It ends `the archive checks out`, or it exits non-zero and says why. Anything but the first
means this is not a way back: stop and find out why before upgrading. Look at the time and the
artifact count too; they're how you tell this archive from another one at the same migration.

### Going back

Steps 1 to 4 are one block, and it goes back to the archive in `ARCHIVE`, the same variable
as above. Before it stops anything it checks that archive again and prints what it found,
checks `PUID` and `PGID`, and checks that nothing it's about to rename would overwrite an
earlier `.superseded` file. If any of that fails, it exits with the stack still running:

```
cd ~/retnd
sh -eu -s "${ARCHIVE:?export ARCHIVE=<the archive directory> first}" <<'EOF'
ARCHIVE=$(cd "$1" && pwd)
WANT=22
STATE_DIR=$(sed -n 's/^STATE_DIR=//p' .env)
CONFIG_DIR=$(sed -n 's/^CONFIG_DIR=//p' .env)
ARC_STATE=$ARCHIVE/$(basename "$STATE_DIR")
ARC_CONFIG=$ARCHIVE/$(basename "$CONFIG_DIR")
PUID=$(sed -n 's/^PUID=//p' .env); PUID=${PUID:-1000}
PGID=$(sed -n 's/^PGID=//p' .env); PGID=${PGID:-1000}

python3 - "$ARC_STATE" "$WANT" <<'PY'
import datetime, os, shutil, sqlite3, sys, tempfile
src, want = sys.argv[1], sys.argv[2]
if not os.path.isfile(os.path.join(src, "state.db")):
    sys.exit(f"no state.db in {src}: this archive is not a way back")
taken = datetime.datetime.fromtimestamp(os.path.getmtime(os.path.join(src, "state.db")), datetime.timezone.utc)
with tempfile.TemporaryDirectory() as tmp:
    for f in ("state.db", "state.db-wal"):
        if os.path.exists(os.path.join(src, f)):
            shutil.copy2(os.path.join(src, f), tmp)
    db = sqlite3.connect(os.path.join(tmp, "state.db"))
    integrity = db.execute("PRAGMA integrity_check").fetchone()[0]
    version = db.execute("SELECT max(version) FROM schema_migrations").fetchone()[0]
    artifacts = db.execute("SELECT count(*) FROM artifacts").fetchone()[0]
    db.close()
print(f"going back to {src}: journal from {taken:%Y-%m-%d %H:%M:%S} UTC, "
      f"integrity {integrity}, migration {version}, {artifacts} artifacts")
if integrity != "ok" or str(version) != want:
    sys.exit(f"not a way back to migration {want}; nothing was stopped or moved")
PY

case "$PUID:$PGID" in
  *[!0-9:]*|:*|*:) echo "PUID=$PUID PGID=$PGID in .env are not numeric ids; nothing was stopped or moved" >&2; exit 1 ;;
esac
CONFIG_BACK=no
if [ -e "$ARC_CONFIG/config.yaml" ] && ! cmp -s "$ARC_CONFIG/config.yaml" "$CONFIG_DIR/config.yaml"; then
  CONFIG_BACK=yes
fi
taken() {
  echo "$1.superseded is already there from an earlier attempt; rename it first. Nothing was stopped or moved" >&2
  exit 1
}
for f in state.db state.db-wal state.db-shm local-auth.json; do
  if [ -e "$STATE_DIR/$f" ] && [ -e "$STATE_DIR/$f.superseded" ]; then taken "$STATE_DIR/$f"; fi
done
if [ "$CONFIG_BACK" = yes ] && [ -e "$CONFIG_DIR/config.yaml.superseded" ]; then taken "$CONFIG_DIR/config.yaml"; fi
if [ -e "$ARCHIVE/compose.image.yaml" ]; then
  for f in .env compose.image.yaml; do
    if [ -e "$f.superseded" ]; then taken "$PWD/$f"; fi
  done
fi

# 1. stop
docker compose -p retnd --env-file .env -f compose.yaml -f compose.image.yaml stop

# 2. move the newer journal aside
for f in state.db state.db-wal state.db-shm local-auth.json; do
  if [ -e "$STATE_DIR/$f" ]; then mv "$STATE_DIR/$f" "$STATE_DIR/$f.superseded"; fi
done

# 3. copy the archive's files back one by one, owned by the engine's account
for f in local-auth.json state.db state.db-wal state.db-shm; do
  if [ -e "$ARC_STATE/$f" ]; then
    cp -p "$ARC_STATE/$f" "$STATE_DIR/"
    chown "$PUID:$PGID" "$STATE_DIR/$f"
  fi
done
if [ "$CONFIG_BACK" = yes ]; then
  mv "$CONFIG_DIR/config.yaml" "$CONFIG_DIR/config.yaml.superseded"
  cp -p "$ARC_CONFIG/config.yaml" "$CONFIG_DIR/"
  chown "$PUID:$PGID" "$CONFIG_DIR/config.yaml"
  echo "config.yaml had changed since the archive, so the archived one is back"
fi

# 4. the previous image, when the archive kept it
if [ -e "$ARCHIVE/compose.image.yaml" ]; then
  for f in .env compose.image.yaml; do
    mv "$f" "$f.superseded"
    cp -a "$ARCHIVE/$f" .
  done
  echo "compose.image.yaml and .env are back as they were when you took the archive"
else
  echo "now point both image: lines in compose.image.yaml, and VERSION= in .env, at the previous release"
fi
EOF
```

What it does, and why:

1. **Stops the stack**, so nothing holds the journal open. Everything before this line only
   reads, so a refusal up there leaves you exactly where you were, still running.
2. **Moves the newer journal aside**: `state.db`, `-wal`, `-shm` and `local-auth.json`, renamed
   with `.superseded`, never deleted. The `-wal` and `-shm` matter most. SQLite replays a
   `-wal` it finds beside a database, and a newer build's WAL replayed onto the older journal
   is a corrupt journal. It leaves the other files beside them alone: `state.db.deployment-id`
   is this deployment's identity and stays the same across the rollback, and the `*-lock`
   files are empty lock files the engine reuses.
3. **Copies the archive's files back** one at a time, never the folder, so the state directory
   keeps its own owner and mode and the engine (running as `PUID`) can still get into it. Each
   file keeps its archived mode and is handed to `PUID:PGID` from `.env` (compose's own
   default, `1000:1000`, when they're not set), because the installer's archive copies don't
   keep the owner: one taken under `sudo` holds root-owned `0600` files the engine couldn't
   read.
   `config.yaml` goes back only if it changed after the upgrade, because a key the older
   release doesn't know makes it refuse the whole file. `ssh_keys`, `known_hosts.d` and
   `retained_copy_keys` stay as they are: anything in them since the upgrade is extra, and the
   older release reads them fine.
4. **Pins the previous image.** A hand-taken archive kept `.env` and `compose.image.yaml`, so
   the block puts them back. An installer archive didn't, so edit both `image:` lines in
   `compose.image.yaml` to the old reference (`ghcr.io/retnd/retnd:0.8.0` for a host the 0.8.0
   installer set up; nothing removes the old image, so `docker image ls ghcr.io/retnd/retnd`
   still shows it) and set `VERSION=` in `.env` to match, so the next installer run sees the
   version that's actually running.

**If it stops partway through 2 to 4** (a full disk, a `chown` that fails), the stack is
stopped and running the block again refuses on the `.superseded` files it already made. The
way out is to undo it and start over: in the state directory, rename each `X.superseded` it
made back to `X` (the same for `config.yaml`, `.env` and `compose.image.yaml` if it got that
far). That puts the newer release's files back exactly as they were, over any half-finished
copy from the archive. A file the block copied from the archive that has no `.superseded`
twin has to go as well (it's a copy, the archive still has it): a `state.db-wal` or
`state.db-shm`, or SQLite replays it onto the newer journal, and a `local-auth.json` when
the newer release had none, or you're back on the newer release with an administrator record
it didn't have. Then either fix the cause and run the block again, or
`up -d` to carry on with the newer release while you think.

Before you start it, run the catalog rebuild (see "Backups that completed after the upgrade"
below, and runbook 6 step 4): the first cycle of the older build is what makes the files it
doesn't know FAILED. Then start it and look:

```
cd ~/retnd
docker compose -p retnd --env-file .env -f compose.yaml -f compose.image.yaml up -d
```

```
cd ~/retnd
docker compose -p retnd --env-file .env -f compose.yaml -f compose.image.yaml logs retnd
docker compose -p retnd --env-file .env -f compose.yaml -f compose.image.yaml exec retnd /retnd status
```

5. **The log** shows the engine starting with no `schema is newer` line.
6. **`retnd status`** answers with a `process: retnd 0.8.0 ...` line for the release you went
   back to. It exits 1 while any set reads FAILING, and after rolling back 0.8.1 one will (the
   backups it retired are FAILED again, see below), so that exit is expected.

**Going forward again after this block** is runbook 6's "Going forward again" in
[incremental-runbooks.md](incremental-runbooks.md). Its forward block takes the journal this block
moved aside, `state.db.superseded`, and puts it back. Run the catalog rebuild with the newer build
before it starts, as that section says: a name the older build took itself is unknown to the newer
journal, and a build without a row for it uploads over the copy on a medium when the source writes
the name again.

### What a rollback costs, and how long you have

The journal goes back to the moment you took the archive, so everything the newer build
journaled after that is gone from it:

- **Whatever the new release did on purpose.** For 0.8.1, that's retirements: every backup it
  retired is FAILED again, which is how it read before 0.8.1, so a set like the one in #1528
  reads FAILING again.
- **Backups that completed after the upgrade.** Their files stay on disk under the backup
  directory, but the restored journal doesn't know them, and the older build refuses to overwrite
  a file it has no row for, so each one reads FAILED after its first cycle. Run
  `retnd catalog rebuild` with the older build **before `up -d`** (runbook 6, step 4, in
  [incremental-runbooks.md](incremental-runbooks.md)): it gives those files their rows back, and
  that includes the ones whose source the set removed. Run it for every set, the ones that send
  copies to a medium too: skipping it for them loses data, because 0.8.1 would upload over the only copy when a
  source writes the same name again. Under 0.8.1 those sets' files read QUARANTINED_LOST, which is only a label, and the
  runbook's forward block clears it.
- **What retention pruned after the upgrade.** It's still listed in the restored catalog, and
  the file behind it is gone.
- **Changes made through the UI or the CLI after the upgrade**: a password changed (that's
  `local-auth.json`), and anything in `config.yaml` if step 3 had to put the old one back.

Until the engine's first backup cycle after the upgrade, a rollback costs you next to nothing
beyond the migration itself. Every cycle after that adds to the list, so make the call
within hours, not days. Once you're settled on the new release, the archive is just insurance; keep it until the
next upgrade has its own, then clear it out (it holds private keys, and `install` stops at
five).

## A refused copy after an upgrade

A refusal after the upgrade needs one careful step. A move that 0.8.1 had started, and that this build then refused ("the destination key is taken by an object this journal has no record of"), may be standing over the unfinished copy of that very move, or over another installation's only copy of an older backup. For a move 0.8.1 planned I can't tell which, so don't delete the object on the strength of a guess. Copy it somewhere else (another key, bucket or folder) and check your copy, then delete the original. Then let the next cycle after the six hours upload it (`retnd run` does not shorten the wait, and `retnd retry` only takes a failed artifact). The upload is verified when `retnd artifacts <id>` shows an ACTIVE copy on that medium. Keep your copy: the new upload is this artifact, not that older backup. Delete it only when you know you don't need it. An encrypted copy whose answer was lost at a provider that drops object metadata is refused the same way every six hours until somebody does this.

## It will not adopt a layout you did not ask for

Every directory the installer archives, destroys or rewrites used to come from the
current run's flags, and it wrote `<prefix>/.env` without ever reading it back. So an
operator who first installed with `--state-dir /mnt/fast/state` and re-ran without
repeating it got "Archived 0 item(s)", a rewritten `.env`, and a stack pointed at an
empty state directory, while the real catalog sat at the old path with nothing pointing
at it. Every signal was green.

`install` now reads the installed `.env` and refuses (exit 20) when `STATE_DIR`,
`BACKUP_DIR` or `CONFIG_DIR` disagree with this run, naming both sides. It refuses
rather than adopting either: taking the installed paths would ignore flags you typed,
and taking yours would quietly abandon the data.

**With an install already here and no `--mode` given**, the installer asks on a
terminal and refuses without one. It will not guess, because one of the two answers
destroys data and the other does not, and a prompt that blocks a cron job forever is
worse than a refusal that names the flag.

### The credentials in that same `.env` are kept, not re-guessed

`SSH_KEY_FILE` and `KNOWN_HOSTS_FILE` are in the same file and were not held to
anything, and giving `--ssh-key` and `--known-hosts` defaults is what made that bite. A
host first installed with those flags pointing at, say, `~/.ssh/backup_ed25519` and
then re-run bare took the defaults instead, generated a fresh keypair under
`<prefix>/secrets`, rewrote the `.env` to name it, and brought the stack back up
holding a key no source has ever authorised, with the pinned host keys replaced by an
empty file. Nothing refused, the engine came up healthy, and every backup after it
failed to authenticate.

So `preflight` and `install` now read those two keys back and keep them. The asymmetry
with the three directories above is deliberate. There you typed a flag and the two
answers disagree, so naming the disagreement is the only honest move. Here you typed
nothing: one side is a value computed from `--prefix` and the other is what the
deployment actually runs on, and preferring the evidence over the guess ignores nobody.
Each adoption is printed.

A flag you do type still wins, and the line it prints names the path being left behind,
because rotating a key is a real operation and doing it without saying so is not.

The one case that is never filled in is an `.env` naming a path with no file at it:
that refuses (exit 17) and names both the path and the `.env` it came from. Generating
a replacement there is the same silent wrong key by another route, and
`container/compose.yaml` mounts both with `:?` so the stack could not start anyway.

## Compatibility: `--if-installed` is gone

`--if-installed {converge,refuse}` was removed and reconciled into `--mode`:

- `--if-installed converge` is now `--mode upgrade`. Converging is the no-op end of
  upgrading, which is why upgrading onto the same version still runs that path.
- `--if-installed refuse` is now `--mode fresh`.

**This is a breaking change for scripted re-runs.** The old default converged
silently; the new behaviour refuses rather than guess. A script or cron job that
re-runs the installer over an existing deployment must now pass `--mode upgrade`
explicitly.

The flag itself is still registered, hidden from `--help`, for the sole purpose of
saying so. Deleting it outright meant a scripted `--if-installed converge` died at
argparse's own exit 2 with "unrecognized arguments: --if-installed converge", which
names neither `--mode` nor the mapping, so whoever hit it in a cron job had to come and
read the source. It still exits 2, and now it says which flag replaced theirs. A re-run
with no mode flag at all is the other case, and that one exits 20 and names `--mode`.

## Upgrading a deployment installed before the rename

EPIC R (#885) renamed the product to `retnd`. The image entrypoints, the compose
service, the container-internal paths and the systemd units moved with it (#890). The
compatibility window for all of that is closed, so there is no installer command that
moves an old deployment and no adoption of old paths: an install made before the rename
upgrades by getting its compose file and its mounts onto the current names.

**If your volumes still land on the pre-rename paths**, `retnd daemon` and
`retnd-web serve` refuse to start rather than come up empty (#1546). The refusal names
the old path, the new one and the fix: mount the old directory at the new container
path, or point `--config` at the old one. If both paths hold a configuration (or a
state database) it says so and won't pick one, so move the one you don't want aside and
start again.

## It derives from the canonical definition, it does not restate it

`container/compose.yaml` is the canonical runtime contract (issue #167), and
`distribution/compose` fails the build when a derived artifact stops matching it. The
installer stages that file byte for byte and lays one override beside it carrying two
keys per service: `image`, and `pull_policy: never`.

Byte for byte, from one of two places, and never a template. Templating a compose file
here would create a second definition of the runtime that no gate compares to the first,
and the two would drift the moment either changed.

| `--compose-file` | what gets staged |
|---|---|
| not given | the copy embedded in the installer, generated from `container/compose.yaml` |
| a real file | that file, copied verbatim |
| a path with no file there | nothing: exit 19 |

The embedded copy is generated, not written. `scripts/install/embed_compose.py` is the
only supported way to move it, the block it writes carries a `DO NOT EDIT BY HAND`
banner naming that command, and two tests hold it to the canonical file: one compares
the two as **bytes** (not as decoded text, which would normalise line endings and cannot
even be read in a non-UTF-8 locale, since the file has a section sign and em dashes in
it), and one compares the recorded `EMBEDDED_COMPOSE_SHA256` against the same file.

Those tests only exist inside a checkout, and the point of embedding is that the
installer travels without one, so the shipped artifact also checks itself: `preflight`
and `install` verify the embedded definition against that digest before anything is
staged, and refuse with exit 19 if the script has been edited since it was generated.
Truncation would be loud anyway, because Python stops parsing. A changed mount, network
or healthcheck would not be, and that is the one the digest catches.

`<prefix>/compose.yaml` is restaged on every run, which is how a runtime-contract
change reaches an installed host. When the file being replaced is not the one going in,
the installer says so and points at the `.env` beside it, because that is where
anything varying per host belongs. It is a notice and not a refusal: refusing would
block every upgrade carrying a legitimate runtime change, which is most of them.

Running the installer **from inside a checkout does not install that checkout's**
`container/compose.yaml`. It installs the embedded copy, like everywhere else, because
"whichever directory the script happens to sit in" is exactly the location-dependent
behaviour embedding removed. Preflight says so when the two differ, and names the flag:
pass `--compose-file container/compose.yaml` to install an uncommitted runtime change.

`pull_policy` is there because the canonical file has a `build:` block, which is right
for a file written to be built from a checkout and wrong for a host that has no
checkout. `docker compose up` is also run with `--no-build`. Both were needed: with only
the policy, the first real install still tried to build and failed on a context
directory that was not there, with the image already loaded and sitting on the host.

Everything else that varies per host is in the `.env`, which is what
`container/.env.example` documents it for.

### What the install exposes, and what it does not

The one published port is the Web UI's (`LISTEN_PORT`, 8080 by default), and it forwards
`/health/*` and `/api/v1/*` to the engine and nothing else. The Prometheus endpoint
(`/metrics`, off until you turn it on with `retnd settings observability patch
--metrics-enabled`) is served by the engine on its own listener, which is on the
deployment's internal compose network and is never published, so `curl
http://<nas>:8080/metrics` gets a `404` from the Web UI, which answers that one path
itself rather than serving its single-page app for it, not the exposition. That is by design. A Prometheus reaches it by
joining that network (`retnd_internal`) or through a reverse proxy you run. The installer
adds no port for it and writes nothing for it: `container/observability/` holds an example
Prometheus, Grafana, Loki and Alertmanager bundle that does the joining, and it is an
example, not something this installer deploys.

## What "installed" means

Not "the container started". Three conditions, and the third exists because a real
install taught me it was a separate claim:

1. Docker reports the engine healthy **by its own liveness probe**. Not
   `retnd status`, which is a backup freshness verdict a fresh install
   legitimately fails; gating on that means the Web UI never starts, which is issue
   #206.
2. The Web UI serves its bundle. A fresh install with no config serves a first-run
   setup flow rather than refusing to start, which is issue #176.
3. A request through the Web UI reaches the engine. `/health/ready` answering 503
   `not_ready` is a **pass**: that is the correct answer for an unconfigured instance.
   A request that never completes is not.

## Credentials

The SSH private key is never read, never copied, never generated and never printed.
Only its host-side path reaches the `.env`, which is the convention
`container/.env.example` states in its own first paragraph and the rule
`scripts/deploy/deploy_generic.py` already holds itself to. The installer validates the
key by its filesystem entry alone, so its contents are never in this process's memory
to leak.

A key readable beyond its owner is refused, the same way OpenSSH's own client refuses
one, rather than letting it surface later as an opaque authentication failure inside a
container.

## Pointing it at a real SFTP source

Everything about a source is configuration. Host, port, user, remote path and the key
are inputs; none of them is compiled in and none of them belongs in this repository.

A source on a non-default SSH port is the case worth spelling out, because it is
common and because the port is often deliberately unpublished. Treat it exactly like
the key: supply it, do not commit it. The Ansible configuration that manages the hosts
this product was built for already does this, reading the port from an `SSH_PORT`
environment variable with a default of 22 so the real value never enters the
repository, and this project follows the same convention rather than inventing another.

Two things a non-default port changes:

- The `known_hosts` entry is keyed `[host]:port`, not `host`. An entry pinned without
  the port will not match.
- `POST /api/v1/ssh/host-key-probe` takes the port and opens a real connection, so it
  is the honest way to get the pinned line rather than typing one.

The installer takes it as `--source-port`, or as `RETND_SOURCE_PORT` in the
environment, which is the one to prefer: a port on the command line is in shell history
and in this host's process listing for as long as the install runs, and one in the
environment is not. There is no default and nothing infers one. Supply it and preflight
checks that the pinned `known_hosts` actually carries an entry keyed to that port,
which is the check that turns the field failure below into a refusal at the door.
Supply it as an empty string, which is what `--source-port "$SSH_PORT"` does when
`SSH_PORT` is not exported, and it refuses rather than read that as silence. The value
is never printed, never written into `.env`, and never written into this repository.

`RETND_SOURCE_PORT` is the name from EPIC R onward. A host whose configuration
management still exports the pre-rename `RCLONE_MANAGER_SOURCE_PORT` keeps working for
one release: the installer reads it, prefers `RETND_SOURCE_PORT` when both are set, and
prints one line naming the replacement. It is removed in the release after the one that
ships EPIC R (#895), so move the variable at your convenience and before then.

That preflight check exists because of a real failure. Pin a host key for a source on a
non-default port using the line `ssh` showed you, without the port, and rclone reports
`knownhosts: key mismatch`, which is the one SSH error nobody should wave through. It is
not a man in the middle, it is an entry keyed wrong, and it arrives after the stack is
up and the first backup has run.

## Local workflow hooks, and the Docker prerequisite

A workflow step whose target is `local` does not run in the engine container, and since
issue #865 it does not run on a host shell either: it runs in an **ephemeral Docker
container** launched by the **Host Workflow Runner**, a small version-pinned process
systemd supervises as `retnd-workflow-runner.service`
(`docs/adr/0020-host-workflow-runner.md`, `docs/runtime-contract.md`).

A generic Docker host is this runner's own target, so local hooks are **available**
here: `install` provisions the unit, the credential and the workflows directory beside
the stack, stages the unit file for `systemctl enable --now`, and encodes the daemon
this install actually used into the unit (`DOCKER_HOST`/`DOCKER_CONTEXT` as
`Environment=` lines and `--docker <absolute path>` on `ExecStart`), because systemd
inherits none of the installer's environment.

Three prerequisites, all three re-proved by the runner's own startup probe, and any one
of them missing is a refusal rather than a hook that quietly does not run:

- **a daemon the runner's account can reach.** That is one supplementary group:
  `sudo usermod -aG docker <the runner's account>`, or whatever group owns the socket
  here — the installer reads the group off the socket rather than assuming `docker`. The
  unit gets `SupplementaryGroups=` and that socket in `ReadWritePaths`; nothing else
  does. The membership is root-equivalent on this host, which is exactly why it belongs
  to the runner and to nothing else: **the engine container gains nothing** — no socket,
  no `group_add`, no `DOCKER_HOST`, and `distribution/packaging`'s preflight fails the
  build if any shipped package asks for one;
- **the hook image, already on the host.** `--hook-image` defaults to the pinned
  `bash:5.2.37-alpine3.21`, `install` fetches it, and `WORKFLOW_RUNNER_HOOK_IMAGE` in the
  deployment's `.env` names a different one. The runner never pulls: an image that is not
  there is a refusal, not a download;
- **a non-root account.** The runner refuses to run as root, so a root deployment gets no
  runner and is told so.

`python3 scripts/install/install_docker_host.py preflight` refuses with exit 12, and the
refusal carries the `usermod -aG` line, when this deployment has hook scripts and the
runner's account cannot reach the daemon. A deployment with an empty workflows
directory is held to none of it, and `WORKFLOW_RUNNER=off` in the `.env` says so
explicitly.

- [ ] `systemctl is-active retnd-workflow-runner.service` reports `active`
- [ ] The `--puid` account is in the Docker socket's group, and the engine container is
      not: it mounts no socket and declares no `group_add`
- [ ] The hook image named in the unit and in the `.env` is present on the host


## Known-good, and known-bad

**Proven on**: UGREEN NAS, `x86_64`, `Linux 6.12.30+`, Docker 29.4.3, Compose v5.1.3,
Python 3.11.2, SSH account uid 1001 in the `docker` group with no passwordless sudo.
Install, engine liveness, Web UI, restart survival, converge-on-rerun and uninstall all
behave as documented there.

**A host prerequisite the installer now repairs.** That same NAS could not pass
container-originated TCP. Containers received connections from the host perfectly and
could not open one to a peer on their own bridge, to their own bridge gateway, or to
the internet; a container in the host network namespace had full connectivity, and so
did the host.

It matters twice over. The Web UI reaches the engine over exactly that hop, so the page
loaded and every API call hung. And the engine reaches an SFTP source over the same hop,
so no backup could run at all. So the installer diagnoses it and fixes it (issue #271).

### How it decides what is wrong

By measurement, never by reading the ruleset and reasoning about it. Two earlier
attempts to diagnose this same host by inference got it wrong in two different
directions: one concluded `iptables` and `nft` were missing when they were at `/sbin`
and the probe's PATH was not, and one blamed forwarding and NAT when half the fault was
in `INPUT`. So:

1. Ask what a bridged container can actually do. No root needed, so an operator who
   declines the escalation still gets an answer. Two separate questions, because they
   traverse different chains: reaching the bridge gateway is `INPUT` (delivered locally
   on the bridge, never forwarded, never NAT'd) and reaching an external endpoint is
   `FORWARD` plus NAT.
2. If either fails, read every DROP rule's counter, generate exactly that traffic, and
   read them again. **The rule whose counter moved by the number of packets sent is the
   rule doing it**, and that is what gets reported. A remediation that cannot name the
   rule it corrects is a guess.

Every privileged tool is invoked by absolute path off an explicit privileged PATH.
Nothing concludes "absent" from a bare name lookup.

### What it does about it

Least invasive first, and the measurement chooses. If Docker's own chains are **missing**,
the host firewall probably started after `dockerd` and flushed them, and `systemctl
restart docker` makes Docker reinstall them. That is one reversible command, and a
positive result says this is a boot-ordering problem rather than a rule problem. When
the chains are all present, a restart reinstalls what is already there, so it is skipped
rather than tried out of ritual.

Otherwise, two scoped rules per bridge. With the default bridge and one network that's:

```
iptables -I DOCKER-USER 1 -i docker0         -m comment --comment retnd-bridge -j RETURN
iptables -I DOCKER-USER 1 -i br-<12 hex>     -m comment --comment retnd-bridge -j RETURN
iptables -I INPUT       1 -i docker0         -m comment --comment retnd-bridge -j ACCEPT
iptables -I INPUT       1 -i br-<12 hex>     -m comment --comment retnd-bridge -j ACCEPT
```

`RETURN` in `DOCKER-USER`, not `ACCEPT`, and the difference matters. An `ACCEPT` there
ends the `FORWARD` traversal and takes Docker's inter-network isolation with it, which
is the exact property this deployment rests on: the engine is reachable only from the
Web UI because they share a network nothing else joins. `RETURN` skips whatever the host
firewall jumped to from inside `DOCKER-USER` and hands the decision back to Docker's own
chains, isolation included.

There's one pair per bridge, and I ask Docker for the exact interface names. The `br-+`
wildcard an earlier version used would also match a bridge you made yourself, like `br-lan`.

Where a rule stands matters as much as whether it's there. A host firewall that puts its own
jump above ours, and ends that chain in a DROP, keeps ours from ever being reached. So a rule
of ours counts as in place only when there's exactly one copy of it and nothing but rules with
our tag above it. Otherwise I take out the copies of that one rule and put it back above the
first rule that isn't ours, one rule at a time, so the others stay in force meanwhile.

### The safety rules it holds itself to

This edits a firewall on a machine reachable only over SSH.

- Inserts, and deletes of our own tagged rules. No `-F`, no `-P`, no `iptables-restore`, no `-X`, no `-Z`. There is a
  test asserting each of those strings is absent from every generated script.
- Every rule is scoped to a Docker bridge interface. Never a blanket ACCEPT.
- Idempotent: each line reads its chain first (`iptables -S`), and when our rule is already in
  place it writes nothing and says nothing.
- Reversible: every rule carries the `retnd-bridge` comment, and
  `network-undo` removes exactly those and nothing else. It also deletes rules
  carrying the previous `retnd-bridge` comment, because a host repaired before
  the rename (issue #890) is still carrying those and nothing else will ever look
  for them again; new rules only ever get the current comment.
- The host's own rules are never touched, replaced or reordered.
- A healthy host is a no-op and is never asked for a password, except to refresh a unit that
  [an earlier `persist` installed](#what-is-installed-instead).

### Sudo

One escalation, announced before it happens, with the exact commands printed first. The
password is read by `sudo` from the terminal; this installer never sees it, never stores
it, never puts it in an environment variable, never passes it on a command line and
never writes it anywhere. Three distinct failures with three exit codes: no terminal
(40), wrong password (41), not permitted (42).

Worth stating plainly: on a host where this account is in the `docker` group, it can
already obtain root by running a privileged container, so the password is not what
stands between this installer and the firewall. What it buys is that the escalation is
explicit, announced and auditable rather than arriving quietly through the container
runtime.

### Persistence

`--fix-network=auto`, which is `install`'s own default, inserts runtime rules and they
are **lost on reboot**, and lost again whenever the host firewall rewrites its own set.
The containers come back either way, so the deployment stops working silently and
nothing re-runs the installer.

`--fix-network=persist` fixes that. It does everything `auto` does and additionally
installs a systemd unit and timer that re-assert the same rules and their place at the top.

`auto` is `install`'s default and `persist` has to be asked for, because installing a
systemd unit is a larger commitment than inserting a runtime rule and an operator should
get to choose. There is deliberately no second flag: persistence is a value of
`--fix-network`, not a knob that can disagree with it.

Run stand-alone, `network-doctor` defaults to `--fix-network=diagnose` instead, because
a command named "doctor" should report rather than escalate to root and rewrite a
firewall on its own. Ask for `--fix-network=auto` or `persist` explicitly when you want
it to repair. `install`'s default is unchanged: a healthy host is a no-op there either
way, and `persist` is the value that needs asking for.

#### Why not `netfilter-persistent save`

The mechanism is right there. On the target host `netfilter-persistent.service` is
installed, enabled and active, and `/etc/iptables/rules.v4` exists.

It is also zero bytes, and that is the whole argument in one fact. `netfilter-persistent
save` snapshots the **entire live ruleset**, so the first save takes `UG_INPUT`,
`UG_FORWARD`, `UG_SSH_INPUT` and everything else UGOS owns and writes them into a file
this project would then restore at every boot. That is taking ownership of a copy of
somebody else's firewall. It fights the Control Panel the moment anything is changed
there, it silently restores stale UGOS rules after a UGOS update, and it breaks the one
property the rules above are careful to keep: never own, reorder or replace a ruleset
this installer did not create.

A test asserts no generated script ever invokes it, or `iptables-save`.

#### What is installed instead

```
/etc/systemd/system/retnd-bridge.service
/etc/systemd/system/retnd-bridge.timer
```

The service owns exactly the tagged rules above and nothing else. Each is one `ExecStart`
running the same command the interactive path uses, so it checks the position too, and one
line per rule so systemd names the one that failed. `systemctl cat` shows every command that
will ever run.

A drop-in of your own in `retnd-bridge.service.d/` stays where it is. If it keeps rules with
the `retnd-bridge` comment at the top as well, the two don't fight: the unit leaves every
tagged rule it finds up there alone, whatever the order, and puts its own below them.

**An upgrade refreshes it.** When `install` finds the service on the host and its text (or the
timer's) isn't what this version would write, it rewrites both files and reloads systemd. It
does that with `--fix-network=never` too, because you asked for the unit when you installed
it. That's the last step, after the new version has passed its checks. It needs `sudo`, starts
and enables nothing, and leaves the rules to the timer's next fire. The unit names every Docker
bridge on the host, so an upgrade after you added or removed a network asks for `sudo` again.
When `sudo` says no, or you press Ctrl-C there, the upgrade stays finished and prints the
command that does it later, and the next upgrade tries again, also when only the reload failed.
From inside a container the installer can't see the host's systemd, so an upgrade run that way
says it didn't check the unit and names the command to run on the host.

`uninstall` leaves the unit on the host, so a fresh `install` after it refreshes it the same way.
If the Web UI can't reach the engine, `install` stops before the refresh and names
`network-doctor --fix-network=persist`, which repairs the rules and rewrites the unit.

It is ordered `After=net_serv.service netfilter-persistent.service nftables.service
docker.service`, so it runs on top of whatever those build rather than underneath it.
`After=` only, never `Requires=`: a host without one of them should still get its rules
rather than a failed unit.

**oneshot plus timer**, and the alternatives were weighed rather than skipped:

- `Restart=` needs a process to restart, and there is nothing here that stays alive: the
  work is a few checks that take milliseconds. A `Type=oneshot` unit with `Restart=always`
  and a `RestartSec` is a timer built out of the wrong primitive, and it reports as
  perpetually activating rather than as a scheduled job anyone can read.
- A `.path` unit watches the filesystem, and netfilter rules are not a file. There is no
  path whose modification corresponds to the host rewriting the live ruleset, and
  `/etc/iptables/rules.v4` is zero bytes and never written here, so watching it would
  watch nothing happen.
- oneshot plus timer is legible afterwards: `systemctl cat` for what runs,
  `systemctl list-timers` for when it last did and next will. For something that edits a
  firewall unattended, that matters more than being clever.

**The interval is two minutes**, chosen rather than inherited. The work is one
read per rule, a few milliseconds each, so cost is not what sets it. The failure
mode is: the host rewriting its ruleset is human-triggered, plausibly whenever the
Control Panel is touched, so the question is how long someone may be left with a
deployment that has quietly stopped working. Two minutes is well inside the time it takes
anyone to notice, and a small fraction of the engine's own default one-hour poll interval,
so a gap cannot swallow a backup cycle.

The service is also enabled in its own right, so at boot the rules are in place as part
of the boot sequence rather than up to a timer interval later; the timer's `OnBootSec` is
the safety net for a host where that ordering turns out not to be enough.

#### Quiet when there is nothing to do

A fire that finds every rule in place writes nothing and prints nothing, and
`LogLevelMax=warning` keeps systemd's own start and finish lines out of the journal too. When
it had to put a rule back it leaves one warning per rule, so the journal says how often the
host pushes them down. Measured on the target host, with the version that only checked whether
the rules existed: `journalctl -u retnd-bridge.service --since -12min` is empty across
several fires.

#### What it still does not guarantee

The host can rewrite its ruleset between fires, and the hop is down until the next one.
Two minutes is a bound, not a promise. The durable fix is in the host firewall's own
configuration, which is the administrator's to make: this installer does not write into
it, because an application installer editing a NAS appliance's firewall config behind its
owner's back is a worse failure than the one it is fixing.

**A lead worth following.** `netevent.service`, described as "ugos netlink_route event
listener", is in `failed` state on this host. That is UGOS's own network-event watcher,
and a plausible reason its firewall never reacted to `docker0` appearing in the first
place. Nothing here touches it, and anyone chasing the root cause of this whole class of
problem should start there.

#### Removing it

```
python3 install_docker_host.py network-undo
```

Stops and disables the timer and the service, deletes both unit files, reloads systemd,
and deletes the tagged rules, in that order. Units first, because the other order
leaves a window in which the timer fires and puts back rules that were just deleted.
Every step tolerates the thing already being gone, so undo works on a half-installed
machine too.

`status` reports whether persistence is in place, unprivileged:

```
bridge networking: ok (gateway yes, egress yes)
  persistence: retnd-bridge.timer enabled, next fire Mon 2026-08-31 22:26:26
```

When the network is broken it also says whether our rules are there but below somebody else's.
Reading the order takes root, so `status` does that only where `sudo` needs no password, and
otherwise points at `network-doctor`, which asks and reports the same thing.

### Verified, not assumed

After remediating, the installer re-runs the same probes and refuses with exit 44 if
they still fail. This is the same discipline that turned "the Web UI answered 200" into
"the Web UI reached the engine".
