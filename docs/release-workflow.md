# Release workflow

This is the maintainer runbook for cutting and publishing a retnd release. It
turns the policy in [`release-branch.md`](release-branch.md) and the supply-chain
design in
[`compliance/release-provenance.md`](compliance/release-provenance.md) into one
ordered procedure.

## Release model

A release crosses three states:

1. **Prepared on `main`.** The version, image references, binary hashes and
   compliance bundle describe a candidate, but no registry identity exists yet.
   `image.published` is `false`; every `registry_digest` and `index_digest` in
   `container/release-manifest.json` is `null`.
2. **Published from `release`.** A merge commit reaching `release` starts
   `.github/workflows/release.yml`. The workflow requires the local-gate
   record (`provenance/local-gate.json`, written by
   `scripts/release/record-local-gate.sh` during prep) to describe the tree it
   is publishing, rebuilds both architectures, checks manifest parity, pushes
   the image, and signs and attests each pushed package path with the
   workflow's keyless OIDC identity.
3. **Recorded on `main` automatically.** The same workflow reads registry
   digests back, commits them with `image.published: true`, copies the index
   digest into the installer pin, regenerates and verifies provenance, and
   merges the published release ancestry into `main`.

`main` is where work and release metadata are prepared. `release` is an
append-only publish destination: never branch from it, rebase it, force-push it
or put product changes directly on it. A semantic version already pushed to the
registry is immutable by policy. A correction gets a new version. A patch release
may carry a schema migration when the fix needs one, as long as its changelog entry
names that one-way door as the first item of its "before you upgrade" list and links
[Rolling back a release that carried a migration](install.md#rolling-back-a-release-that-carried-a-migration).

## Files that define a release

| File | Authority |
| --- | --- |
| `distribution/packaging/canonical.json` | Version, canonical image reference, architectures and published state |
| `container/release-manifest.json` | Source commit, binary hashes, per-architecture registry digests and index digest |
| `provenance/release-provenance.json` | Derived release, signing and compliance record |
| `provenance/sbom.spdx.json` | SPDX SBOM distributed with the release |
| `provenance/checksums.txt` | Digests of the distributed artifacts |
| `provenance/local-gate.json` | The full local gate run this tree passed: its gate tree, tool versions and log hash |
| `provenance/local-gate.log` | The output of that run, attached to the GitHub Release |
| `scripts/e2e/known-red.txt` | The browser specs allowed to fail at the pinned retnd-tests sha, with issue, owner and expiry; the record carries the lane's counts |
| `scripts/install/install_docker_host.py` | Installer-carried release version and immutable index digest |
| `CHANGELOG.md` | Operator-visible release notes and upgrade effects |

Do not edit generated provenance files independently. Generate them together
with `distribution/cmd/provenance`.

## The cut, start to finish (#1672)

This is the order a release is cut in from 0.8.2 on. Sections 1 to 5 below
describe each piece in depth; this is the sequence and the time each step is
allowed. The one rule behind all of it: **any tracked change other than
`provenance/local-gate.*` and `release-attest/e2e.json(.sig)` moves the gate tree**
(`scripts/release/gate-tree.sh`), and a moved tree voids every signed shard and
every e2e stamp. So nothing merges between the freeze and the release PR, and
`bash scripts/release/record-local-gate.sh --status` is how you see what is
still valid for `HEAD` (read-only, it changes nothing).

### The day before

1. Run `bash scripts/release/precut.sh` on `main`. It asks, in a few minutes,
   what the hosted run has refused on before (parity, compliance drift, the
   packaging suite, the EPIC closing checks, the manifest commit, the CHANGELOG
   section). Red means a fix on `main` today, not during the freeze. Its parity
   step builds the linux/amd64 image, so on the arm64 Mac part of that build runs
   emulated (see the traps at the end).
2. Probe the host the release e2e will use, twice, five minutes apart: 50
   fsync'd 4 KiB writes in a throw-away container under 15 s, and
   `/proc/pressure/io` "full avg60" under 15. `bash scripts/release-env/probe.sh
   mars nas` takes both readings' numbers (`docs/reference/release-env.md`).
   MARS and the NAS share the same disks, so a busy NAS makes MARS slow too and
   "pick the other host" is not a way out (see the traps at the end).
3. Soak the browser slices on MARS once the probe passes: `bash scripts/ci-docker.sh
   --host devshell@192.168.0.100 --exec bash scripts/e2e/ui-soak.sh`. It runs every
   `ui-browser-<n>` slice three times with the lane fenced to 2 cpus and prints
   each test that failed in any run, with how many runs and which. Anything in
   the table gets fixed on `main`, or an issue, before the freeze. `--runs`,
   `--cpus`, `--slices 1,3` and `--out <dir>` (one log per run and slice, and
   `table.txt`) narrow it. To soak the specs of another revision, check them out
   over `ui/shared` in a scratch worktree of `main`
   (`git checkout <rev> -- ui/shared`), because the soak runs the specs of the tree
   it lives in. It never runs on a Mac, and it is not part of any record.

Not built yet, so not in these steps: a rehearsal through the recorder
(`gate_shards.py run --rehearse` exists, but `record-local-gate.sh` refuses any
option it doesn't know, #1672 P2.1).

### Freeze to release PR

| Step | Command | Budget |
|---|---|---|
| Freeze | Announce it on the release issue. Nothing merges to `main` until the release PR is merged. Note `git rev-parse origin/main` and `bash scripts/release/gate-tree.sh origin/main` on the issue. | |
| precut | `bash scripts/release/precut.sh` | 10 min |
| preflight | `bash scripts/release/record-local-gate.sh --preflight` (key, docker, platform, Node, hosts, load, disk, gh, lock; each refusal prints its fix) | 5 min |
| Key, once | The owner, at the keyboard: `ssh-add -t 12h ~/.ssh/retnd-release-attest` | |
| Three at once | (a) `bash scripts/release/record-local-gate.sh --shards`, (b) `RELEASE_E2E_HOST=<mars or nas, whichever passed the probe> bash scripts/release-e2e.sh`, (c) `gh workflow run release.yml --ref main -f publish=false -f confirm=""` | record 60 min, e2e about 30 min, dry run under 30 min |
| Record PR | Add `--open-pr --issue <N>` to (a) and the recorder opens it for you (below). By hand: commit `provenance/local-gate.json`, `provenance/local-gate.log` and `provenance/local-gate.json.sig` on a branch and open a pull request into `main`. Review, then merge with a merge commit. | 15 min |
| release.sh | `bash scripts/release.sh <version> --issue <N> --dry-run`, then without `--dry-run`. It runs `precut.sh` and `PUBLISH=true verify-local-gate.sh` first, and reuses the green stamp from (b) instead of running the e2e again. | 10 min |

`--open-pr` (#1672 P2.4, with `--shards` only) runs after the aggregate is written, signed and
accepted by `verify-local-gate.sh --uncommitted`. It makes the branch `gate-record/<head12>` in a
separate worktree, so your checkout and the three files in its `provenance/` are not touched,
commits exactly those three files through the normal hook, pushes only that branch (never forced),
and runs one `gh pr create` into `main`. The body has the gate tree, the head, the shard table
(host, attempts, duration) and every retried test by name; `--issue N` adds `Closes #N`, and
without it the PR closes nothing. It never merges: the review of that PR is the second look at the
record. It is refused up front (exit 2) when the branch already exists here or on origin. The
load at the start of each shard is not in the signed record, so it is not in the body.

The record PR does not move the gate tree (its three files are left out of it),
so the stamp from (b) and the dry run from (c) both still describe the tree
`release.sh` cuts. A stamp older than 24 hours is not reused; `release.sh` then
runs the e2e itself.

### Release PR to published

1. Verify by hand against `origin/release-prep/v<version>`: `bash scripts/release-e2e/attest.sh verify --commit origin/release-prep/v<version> --expect-version <version>`, `PUBLISH=true bash scripts/release/verify-local-gate.sh origin/release-prep/v<version>`, and `git ls-remote --tags origin v<version>` is empty.
2. The owner merges the release PR into `release` with a merge commit. That is the point of no return.
3. Watch `release.yml` to `github-release` (section 4). Budget 45 minutes, most of it the macOS runner queue.
4. Verify the public release (section 5), then close the release issue with the run URL.

Go to published fits in two hours (#1451) once precut was green the day before: 10
minutes of precut and preflight, 60 for the record with the e2e and the dry run
beside it, 25 for the record PR and `release.sh`, 45 for the publish run. Write
the measured time of each step on the release issue, so the next cut is checked
against these numbers.

### When something goes red

| What happened | What it means | The one command that resumes |
|---|---|---|
| `precut.sh` is red | the hosted run would refuse this tree | fix on `main` through a PR (red test first), then `bash scripts/release/precut.sh` again |
| `--preflight` refuses | setup, not the product | do what the refusal prints, then `bash scripts/release/record-local-gate.sh --preflight` |
| The key dropped mid-run | a passed shard waits for it, up to `RETND_GATE_KEY_WAIT_MIN` (30) minutes, and nothing new starts; the aggregate asks for the passphrase at the terminal instead | `ssh-add -t 12h ~/.ssh/retnd-release-attest`; a waiting shard signs in the same process. At the aggregate's passphrase prompt type the passphrase, or stop and rerun: the signed shards are reused |
| A shard ends INCOMPLETE because a host went away | nothing about the tree | `bash scripts/release/record-local-gate.sh --shards` again: signed shards are reused, and a host that fails its probe is drained for the rest of that run. `--host <h>` sends every shard still to run to one host |
| A test fails once, then passes on the `--retry-once` retry | a flake, visible in `attempts.json` | nothing; name it in the record PR and fix it on `main` after the release |
| The same test fails twice, or a guard, lint or golden is red | a real failure | no retry loop: reproduce it alone, red test, fix on `main`, then re-record everything (`--status` shows every shard stale) |
| Something merged during the freeze | the gate tree moved | `bash scripts/release/record-local-gate.sh --status` names the new tree; re-record, and run `scripts/release-e2e.sh` again (stamps are per tree) |
| `scripts/release-e2e.sh` is red | a real e2e failure | no rerun loop: read the kept reports and traces first (the RED line names the directory under `<git common dir>/ci-docker-kept/`), reproduce, fix on `main`, which moves the tree |
| The hosted dry run is red | the same as a precut red, found later | fix on `main`, which moves the tree; add the case to `precut.sh` if it did not catch it |
| `release.sh` says the local gate record does not cover the tree | something landed after the record | `--status`, then re-record on the new tip |
| Publish pushed but signing failed | an incident | stop; never rebuild the same tag (section 4) |

## 1. Prepare the candidate on `main`

Start from a full, clean checkout. The hash recorder and parity checks need
complete history and Docker Buildx.

```bash
git fetch origin main release
git switch main
git pull --ff-only origin main
git status --short
export VERSION=x.y.z
```

`git status --short` must be empty. Use the version without a leading `v`.
Create or identify the release issue before opening either release-related pull
request; every pull request body uses `Closes #N`.

The pre-commit hook has to be installed in this clone, because it is the only
gate there is and the recorder below refuses a clone without it:

```bash
bash scripts/install-hooks.sh   # once per clone; covers every worktree
```

Review `CHANGELOG.md`, then update the image block in
`distribution/packaging/canonical.json`:

- `image.tag` is `$VERSION`;
- `image.reference` ends in `:$VERSION`;
- `image.published` is `false`;

Do not copy registry digests from the preceding release. A candidate has no
registry identity until this candidate is pushed.

Record the binaries built from the selected `main` commit. For 0.8.0 the hashes
are recorded on the maintainer's Mac (Docker Desktop: arm64 native, amd64
emulated), not on Mercury, which is reserved for benchmarks. That only gives the
same bytes because the Dockerfile cross-compiles from `$BUILDPLATFORM` with
digest-pinned bases, so the Go stages run natively and emit the amd64 binaries.
Keep it that way: a base that isn't pinned by digest, or a stage that compiles
under emulation, makes the amd64 hash depend on the host. Docker Desktop also
needs the shell to leave the platform alone:

```bash
unset DOCKER_DEFAULT_PLATFORM   # a forced arm64 default breaks the amd64 images
VERSION="$VERSION" bash scripts/release/record-release-hashes.sh
```

The command builds `linux/amd64` (the only image architecture a release carries, #1452), extracts `/retnd` and
`/retnd-web`, and writes `container/release-manifest.json`. It refuses a commit
that is not reachable from `origin/main`, a dirty image input, missing history,
or a non-`HEAD` `COMMIT`. The generated registry and index digests remain
`null`.

Run the packaging suite. It names every adapter whose checked metadata still
disagrees with `canonical.json`; update those adapter files rather than weakening
the derivation check.

```bash
(
  cd distribution
  go test ./packaging -count=1
  go run ./cmd/provenance -write
  go run ./cmd/provenance
)
bash scripts/release/check-published-provenance.sh
sha256sum -c provenance/checksums.txt
```

Commit this preparation on a branch and open a pull request into `main`. The
pre-commit hook runs the full gate on that commit. The manifest may pin the
`main` commit immediately before the metadata commit: that is the reviewed
source tree whose binaries it records. After the preparation pull request
merges, work from the resulting `main` tip.

Last, on that `main` tip, record the gate run the release will be checked
against. The sharded route in "The cut, start to finish" above is the one to use
(`--preflight`, then `--shards`, then the record PR by hand); the serial run below
still works and records the same thing, only slower:

```bash
git switch main
git pull --ff-only origin main
git status --short            # must be empty
unset CI_LOCAL_FAST CI_LOCAL_SKIP_JS CI_LOCAL_SKIP_DOCKER CI_LOCAL_SKIP_E2E CI_LOCAL_SKIP_TWO_MACHINE
unset DOCKER_DEFAULT_PLATFORM      # the recorder refuses a forced non-amd64 platform
export VITEST_MAX_WORKERS=3        # the full gate on one machine, with the Playwright lock
ssh-add ~/.ssh/retnd-release-attest   # the owner types the passphrase at the keyboard
bash scripts/release/record-local-gate.sh
```

The recorder signs the record (`ssh-keygen -Y sign`, namespace `retnd-local-gate`),
so the key has to be unlocked in ssh-agent before it starts. The owner does that
at the keyboard; no unattended run can sign, and a run that reaches the signing
step with a locked key stops for a passphrase it cannot get. The same goes for
`release.sh` (the e2e attestation) later.

It runs `scripts/ci-local.sh` in a fresh detached worktree at `HEAD` with
`CI=1`, and writes `provenance/local-gate.json` and `provenance/local-gate.log`
only when that run exits 0 with an empty skip ledger. It refuses a dirty tree,
any `CI_LOCAL_FAST` or `CI_LOCAL_SKIP_*` variable in the environment, and a
clone without the hook installed, and it writes nothing for an INCOMPLETE or
FAILED run. It runs last on purpose: everything the hashes and the provenance
bundle wrote is inside the tree it records, and only the two files it writes are
left out of that hash (`scripts/release/gate-tree.sh` is the one definition of
it, used by the recorder and by the release workflow).

Commit both files on a branch, open a pull request into `main`, and merge it.
The record is self-asserted, so this pull request is where a reviewer sees it.
If anything else lands on `main` after this merge, the record no longer
describes the tip and the release is refused; re-run the recorder on the new
tip rather than override.

## 2. Run the hosted dry run

Start it at the freeze, beside the recorder and the release e2e, not after them:
it checks the same tree, and the record PR does not move that tree. Dispatch the
Release workflow against `main` without publishing:

```bash
gh workflow run release.yml --ref main \
  -f publish=false \
  -f confirm=""
```

Watch the run in GitHub Actions or with `gh run watch <run-id> --exit-status`.
The dry run:

- regenerates and compares the compliance bundle;
- verifies `provenance/checksums.txt`;
- runs the distribution supply-chain tests;
- rebuilds both architectures and verifies binary parity with the manifest;
- executes every publish guard with `DRY_RUN=1`.

It does **not** log in to GHCR, install Cosign, push, sign, or merge anything
back to `main`. A dry-run failure is still private: fix it on `main`, merge that
fix, and dispatch a new dry run.

## 3. Open and merge the release pull request

Open a pull request whose head is `main` and whose base is `release`:

```bash
gh pr create --base release --head main \
  --title "Release ${VERSION}" \
  --body "Closes #N"
```

The diff must be a release cut already reviewed on `main`. Do not add product,
adapter or UI changes directly to this pull request.

There is no GitHub check to wait for. Merge with a real merge commit. Squash and
rebase merges violate the append-only ancestry contract and are blocked by the
release-branch ruleset.

Merging is the publish action. The push to `release` starts the Release workflow;
do not follow it with a `workflow_dispatch` publish of the same version.

## 4. Observe the publishing run

The jobs run in this order:

1. `decide` sets `publish=true` for the push to `release`.
2. `require-release-gate` reads `provenance/local-gate.json` off the published
   commit, recomputes its gate tree with `scripts/release/gate-tree.sh`, and
   refuses unless the record matches this tree, has an empty ledger, carries
   the schema it reads, hashes the committed log, and was made with the Go
   `release.yml` builds with.
3. `compliance-artifacts` regenerates the compliance bundle, refuses drift and
   uploads the bundle as a workflow artifact.
4. `publish` verifies manifest parity, runs the publish guards, performs one
   multi-platform Buildx push for every declared package path, reads the index
   digest back, signs each path with Cosign and attaches the SPDX SBOM as an
   attestation.
5. `merge-back-to-main` merges the published commit with `--no-commit`, reads
   the index and platform digests back from GHCR, updates the release manifest,
   canonical published state and installer pin, regenerates provenance, runs
   the focused consistency suites, creates one merge commit and pushes it to
   `main`.
6. `cli-binaries` runs after `publish` and builds the `retnd` command line for
   linux/amd64 and darwin/arm64 (static, `CGO_ENABLED=0`,
   stamped with the tag and the commit), packs each as `retnd_<tag>_<os>_<arch>.tar.gz`
   and writes one `SHA256SUMS` over the two. It holds `contents: read` and nothing
   else.
7. `cli-darwin-smoke` runs the arm64 tarball on a `macos-latest` runner: it
   checks the sum, unpacks it and runs `retnd version`.
8. `github-release` (`contents: write`, the only job that gets it besides
   `merge-back-to-main`) creates the `v<tag>` release on the published commit and
   uploads the two tarballs, `SHA256SUMS` and the local-gate log as
   `local-gate.log`.

The three CLI jobs only run when this run publishes, and none of them holds
`id-token`. They are downstream of `publish` on purpose: a release that failed to
push the image never gets a GitHub Release. The tarballs are checksummed and not
signed (see `docs/compliance/release-provenance.md`).

Merging the reviewed pull request into `release` is the only publication
action. Do not edit registry digests, run a second publish dispatch or open a
post-publish metadata pull request. If any automated step fails, preserve the
failed run and repair the workflow on `main`; never move an existing release
tag or overwrite a published semantic version.

Save the run URL on the release issue. The run is complete only when
`merge-back-to-main` is green and `main` contains the automated merge commit.
That commit is the durable registry record; publisher stdout is diagnostic
output, not release metadata.

The post-publish job enforces the transition as one unit:

- `container/release-manifest.json` receives the registry's index digest and
  each declared architecture's manifest digest;
- `distribution/packaging/canonical.json` moves to `image.published: true`;
- `scripts/install/install_docker_host.py` receives the same immutable index
  digest;
- `distribution/cmd/provenance` regenerates the compliance bundle;
- packaging, installer, published-provenance and checksum checks must all pass
  before anything is pushed to `main`.

`scripts/release/record-published-release.py` performs the deterministic file
update. It refuses malformed digests, version disagreement, missing
architectures, duplicate platform entries and any architecture not declared by
the candidate manifest.

## 5. Verify the public release

Verify by immutable digest, not only by the mutable tag. The published commit's own `container/release-manifest.json` has
`index_digest: null`: the digest only exists once the push is done. The
`merge-back-to-main` job reads it back from GHCR ("Record what GHCR holds", also
printed as "Published registry identity" in that job's summary) and commits it
to `main`. So take it from `main` after that job is green, or from the registry:

```bash
git fetch origin main
DIGEST="$(git show origin/main:container/release-manifest.json | python3 -c 'import json,sys; print(json.load(sys.stdin)["index_digest"])')"
# or: docker buildx imagetools inspect ghcr.io/retnd/retnd:<version> --format '{{.Manifest.Digest}}'
cosign verify \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity \
  'https://github.com/retnd/retnd/.github/workflows/release.yml@refs/heads/release' \
  "ghcr.io/retnd/retnd@${DIGEST}"
```

Also confirm:

- every declared architecture appears in `imagetools inspect`;
- the compliance bundle workflow artifact contains `LICENSE`, `NOTICE`,
  `provenance/` and `container/release-manifest.json`;
- the installer accepts the canonical tag and pins it to the recorded index
  digest;
- `merge-back-to-main` is green and its automated merge commit is on `main`.

Download a tarball from the `v<tag>` GitHub Release and check it against
`SHA256SUMS` (`sha256sum -c --ignore-missing SHA256SUMS`, or `shasum -a 256 -c` on
macOS). The tarballs are not signed, so the checksum file proves the download is
intact and nothing more; the image signature above is what proves provenance.
`local-gate.log` on the same page is the gate run the release was checked
against; its SHA-256 is `log_sha256` in the published commit's
`provenance/local-gate.json`.
`github-release` creates the Git tag `v<tag>` on the first publish of a version and
refreshes that release (tarballs and notes) on any later publish of the same version,
so every publish of the package has a versioned release. Its notes link the package
page, https://github.com/retnd/retnd/pkgs/container/retnd. Confirm the release page
lists the two tarballs (linux/amd64 and darwin/arm64), `SHA256SUMS` and
`local-gate.log` before reporting it as published.

## Failure and recovery

| Failure | Action |
| --- | --- |
| Dry run fails | Fix `main`; rerun the dry run. Nothing public changed. |
| `require-release-gate` refuses: the local-gate record is missing, INCOMPLETE, for a different tree, the wrong Go, or an unknown schema | Do not publish. Re-run `bash scripts/release/record-local-gate.sh` on the current `main` tip, merge the record, and cut again. A refusal after `main` moved is the check working. |
| `merge-back-to-main` conflicts | Merge the published `release` commit into `main` manually with `--no-ff`; do not rewrite `release`. |
| Push succeeds but signing fails | Preserve the run and registry digest, stop, and treat recovery as a release incident. Do not rebuild or move the same semantic tag casually: a second Buildx run may produce a different OCI digest. |
| Public image is defective | Keep the published evidence immutable and cut a new patch version. Never delete or force-push `release` to hide it. |
| Emergency gate override is unavoidable | Put `Release-Gate-Override: <reason>` with at least twelve characters in the release commit before it lands. The override is audited in append-only history; it is not a post-failure button. |

A manual dispatch with `publish=true` is an exceptional recovery mechanism. It
publishes only from `refs/heads/release` and requires `confirm` to equal the tag
in `canonical.json`. Because it can rebuild an already-pushed tag, do not use it
as the normal release path or as an automatic retry.

## The traps this runbook has already met (#1410, #1672)

- **Prepared on `main` is the only path for 0.8.0.** `release.sh`'s bump path moves
  `canonical.json` on `release-prep/v<version>`, so that tree has no recorded
  manifest hashes (the recorder refuses commits that aren't on `origin/main`) and
  no matching local-gate record, and the release it produced could not publish.
  Do sections 1 and 2 on `main` first, then run `release.sh`.
- **Freeze `main`** from the gate record until the release PR merges. `release.sh`
  refuses unless `HEAD` is `origin/main`'s tip, and any merge, Dependabot
  included, invalidates the record.
- **Both signatures need the key unlocked.** `ssh-add ~/.ssh/retnd-release-attest`
  before `record-local-gate.sh` and again before `release.sh` if the agent was
  restarted. The owner does it at the keyboard.
- **Environment for the record.** `unset DOCKER_DEFAULT_PLATFORM` (the recorder
  refuses it when it names anything but amd64) and `VITEST_MAX_WORKERS=3`.
- **Verify by hand before merging the release PR.** This is a step, not a
  courtesy: the hooks do not cover every kind of merge. Run both verifies shown at
  the end of the `release.sh` section against `origin/release-prep/v<version>` and
  merge only when both pass.
- **A pull request into `release` closes no issues.** GitHub closes issues only
  from a merge into the default branch, which is `main`. The `Closes #<issue>` in
  the release PR is still there as the record, but close the release issue by hand
  once the publish run and `cosign verify` are green, and keep a closing keyword
  out of the PR that merges the cut into `main`, or the release issue closes
  before anything is published.
- **Known-red expiry.** `scripts/e2e/known-red.txt` is empty and its `cap=` is 0
  since 2026-12-19, when its last two flaky entries came off after 20 of 20 runs
  on the Mac and 18 of 18 on MARS. A line added later is good through its own
  expiry and the ratchet fails the gate the day after. If a release slips past
  an expiry, re-judge the spec first: re-run it at the pin, and if it passes,
  remove the line (and lower `cap=`). If it still fails, the fix is a spec change
  in retnd-tests and a pin bump here. 2027-01-30 is the latest date the
  ratchet's own test allows (`scripts/bdtools/tests/web_ui_ratchet.py`), and the
  baseline check refuses an expiry that moves later than `main`'s copy, so a
  renewal past it is a change to the gate and the owner's call, not a date edit.
- **Never export `GOLANGCI_LINT_DIR` for a record.** `scripts/ci-local.sh`
  prepends it to PATH itself, and the gate's self-tests plant a fake
  golangci-lint on PATH to prove the gate notices. With the variable exported the
  real linter wins and about 70 self-test checks fail (0.8.1 lost `static`,
  `selftest-gate` and `selftest-encryption` to it). Put the pinned linter
  (`GOLANGCI_LINT_VERSION` in `scripts/ci/pins.env`) first on PATH instead, which
  is what `scripts/release-env/gate-env.sh` does. A linter of another version on
  PATH ends every shard INCOMPLETE.
- **The SFTP fixture on an arm64 host.** The tests pick `atmoz/sftp:alpine` by
  that tag and upstream publishes it for amd64 only, so on the Mac every SFTP test
  in `core-docker` fails with "no matching manifest" for arm64. Build
  upstream's own source at a pinned commit natively and tag it
  `atmoz/sftp:alpine` (`bash scripts/release-env/bootstrap.sh fixture`); never
  `docker pull` it on arm64. An amd64 host pulls it
  as usual.
- **Docker Hub allows 100 anonymous pulls an hour per address.** The failed
  fixture pulls (52 tests, three attempts each) spent it in three minutes, and
  everything then failed with a 429 for about an hour. Pull the third-party images
  before the gate, one at a time, after reading the limit (a HEAD request spends
  nothing): `bash scripts/release-env/bootstrap.sh prepull`.
- **Probe before every remote run.** MARS's Docker root and `/work` are an iSCSI
  LUN on the NAS's two spinning disks, so heavy work on one stalls the other. The
  0.8.1 smoke slice hit the 10 minute `go test` timeout on a saturated NAS, and a
  browser lane timed out while MARS read about 79. Start a remote e2e only when 50
  fsync'd writes take under 15 s and `/proc/pressure/io` "full avg60" is under
  15, two readings five minutes apart, and read the NAS's pressure too when the
  host is MARS: the fsync probe alone can't see the LUN.
- **A red remote e2e keeps its artifacts.** `scripts/release-e2e.sh` runs
  `ci-docker.sh --keep-on-failure .e2e-gate` (#1674), so on a red run the
  Playwright reports, traces and screenshots come back into
  `<git common dir>/ci-docker-kept/<scratch name>/` before the scratch directory
  goes. Before that two red 0.8.1 attempts left nothing to read.
- **precut's parity build on the Mac.** `verify-manifest-parity.sh` builds every
  architecture the manifest records (today linux/amd64). The Go stages
  cross-compile natively, but the frontend stage of `container/Dockerfile` runs
  as the target platform, so on the arm64 Mac it runs emulated. Whether parity
  should run against an amd64 daemon instead (`DOCKER_HOST=ssh://<mars>` in front
  of `precut.sh`, not tried yet) or stay emulated on the Mac is the owner's
  decision. `release.sh` runs `precut.sh` with parity on, so the same applies
  there.

## Cutting the release PR with `scripts/release.sh` (#1375)

`scripts/release.sh <version> --issue <N>` automates the step between "main is
ready" and "a reviewed pull request into `release`". It never tags, publishes or
merges: the tag `v<version>` is created by the publish flow described above, and the
script prints that name so you can check it. That flow is `release.yml`, and it only
runs while Actions is enabled. **With Actions off, merging the release pull request
publishes nothing and nothing verifies either signature at merge time.** Turning Actions
on for the one publish run is the owner's decision and is not part of this script. If you
do not want to use the script, sections 1 to 3 above still work exactly as written.

```bash
git switch main && git pull --ff-only origin main
bash scripts/release.sh 0.8.0 --issue 1331 --dry-run   # read-only checks, prints the plan (0.8.0 is prepared on main, so no bump commit)
bash scripts/release.sh 0.8.0 --issue 1331              # asks once before the push; --yes skips that
```

Order, stopping at the first failure:

1. Preconditions: `<version>` is `X.Y.Z` or `X.Y.Z-prerelease`; no tag `v<version>`
   locally or on origin; the version is greater than `image.tag` in
   `distribution/packaging/canonical.json` (`--allow-downgrade` overrides); clean tree; on
   `main` containing origin's tip (run `git fetch` first; the script does not
   fetch); `## [<version>]` exists in `CHANGELOG.md`; the signing key
   `~/.ssh/retnd-release-attest` exists (only the path is checked, the key is never
   read or printed) and `provenance/allowed_signers` has the key line for principal
   `retnd-release` and namespace `retnd-e2e-attest`. Then, still before anything is
   written, two fail-fast checks (#1672): `scripts/release/precut.sh --version <version>`
   (what the hosted run has refused on before: parity, compliance drift, the packaging
   suite, the EPIC closing checks, the manifest commit and the CHANGELOG section) and
   `PUBLISH=true scripts/release/verify-local-gate.sh HEAD` (the signed gate record
   covers the tree being released). With a bump commit that tree only exists after
   step 2, so there the record is checked right after the bump, still before the e2e.
   `--dry-run` runs both, so it takes a few minutes (precut's parity build).
2. Branch `release-prep/v<version>` and one commit `Release v<version>` from
   `scripts/release/bump-version.sh`, before the e2e. **Prepared on main:** when
   `canonical.json` already says `<version>` (unpublished) and `CHANGELOG.md` has its
   section, which is the state 0.8.0 is in once its cut is on `main`, there is nothing
   to bump. The branch is created at `main`'s tip with no bump commit and only
   `release-attest/` is committed on it, so the release PR's gate tree is `main`'s tree
   and the `record-local-gate.sh` record made on `main`'s tip stays valid. A published
   version, or an older one, is still refused. The bump moves `image.tag`,
   `image.reference` and `image.published=false` in `canonical.json`, and the old
   version on every line (whole version tokens only) of the files the previous
   `Prepare <old>` commit touched, then runs `go run ./cmd/provenance -write`. It
   prints the lines still naming the old version. It leaves `CHANGELOG.md`,
   `container/release-manifest.json`, `digests.txt`, `provenance/*` and lockfiles
   alone on purpose.
3. The full e2e (`scripts/release-e2e.sh`, see `release-branch.md`), writing the stamp.
   It is skipped, and the stamp reused, when a green stamp already exists for exactly
   the release tree: the default command, a real host, the current gate files, the
   real stamp directory (never `release-e2e-TEST-ONLY/`), and under 24 hours old
   (`STAMP_MAX_AGE_H` in `scripts/release.sh`). The script says which it did and,
   when it runs the e2e, why no stamp was reusable. That is what lets the e2e run at
   the freeze, beside the gate, instead of after it. retnd-tests is a public repository, so the e2e clones it with no token; do not export or
   configure one for it.
4. `scripts/release-e2e/attest.sh sign` and then `verify --expect-version`. The
   attestation (`release-attest/e2e.json` and `.sig`, an `ssh-keygen -Y` signature in the
   `retnd-e2e-attest` namespace) records the tree, version, command, host and time.
   Verify fails on a bad signature, a tree that is not the commit's tree (minus
   `release-attest/e2e.json(.sig)` and `provenance/local-gate.*`), a version that differs
   from the expected one or from `image.tag`, a `provenance/allowed_signers` with no key
   for the `retnd-e2e-attest` namespace, and an `allowed_signers` that differs from
   `origin/main`'s copy (`RETND_TRUST_REF` names another reference) unless the commit
   carries a `Release-Gate-Override` trailer.
5. Commit `release-attest/`, ask, push `release-prep/v<version>`, `gh pr create --base release
   --title "Release v<version>"`, body naming the tag, the attestation and the stamp
   (tree, host, time) and ending with `Closes #<issue>`. Rerunning after a red e2e on
   the same branch resumes after the bump commit. Both commits go through the pre-commit
   hook plainly.

**How this differs from the process above.** The existing process prepares on
`main` through a prep pull request (version shift, `record-release-hashes.sh` on the Mac,
provenance, `record-local-gate.sh`) and then opens `main` into `release`. The script is
the cut and attest layer for a `release-prep/v<version>` branch. It does not run
`record-release-hashes.sh` (two architectures, needs a commit reachable from
`origin/main`) or `record-local-gate.sh`: when `container/release-manifest.json`
hashes are not yet recorded for the new version, do that prep first, or run those two
after and note that `provenance/local-gate.*` and `release-attest/` are the only things
allowed to change the tree afterwards. The `Release-Gate-Override` trailer is
unchanged and is honoured by the local hooks as well as by `release.yml`.

**The key.** There is no setup step: the owner's release key is already the one line in
`provenance/allowed_signers` (principal `retnd-release`, namespaces `retnd-local-gate` and
`retnd-e2e-attest`, fingerprint `SHA256:AwK0ZMvRajd0N2eQ4nGgPUa++/k4q4Rh3kNXi7Rkusw`),
which `release-branch.md` explains. Signing uses `~/.ssh/retnd-release-attest`
(`RELEASE_ATTEST_KEY` points elsewhere). If the key has a passphrase, have ssh-agent hold it.

**What to review in the PR.** The bump commit's diff (every version location), the
attestation (tree, version, host, time) matching the stamp line in the PR body,
and that the last commit touches only `release-attest/`. Before you click merge, run both
verifies by hand (the hooks do not cover every kind of merge, see `release-branch.md`):

```bash
git fetch origin && bash scripts/release-e2e/attest.sh verify --commit origin/release-prep/v$V --expect-version $V && PUBLISH=true bash scripts/release/verify-local-gate.sh origin/release-prep/v$V
```

Then merge by the usual rules. The publish flow takes it from there only if Actions is on.
