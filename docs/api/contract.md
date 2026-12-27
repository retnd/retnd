# The `/api/v1` contract

`api/v1/openapi.json` is the definition of `/api/v1`. Not the Go handlers, not
the TypeScript client: the document. Both sides are generated from it, and both
are held to it by checks that fail CI rather than by review.

Issue #166 (B6.2) is where this came from. Before it, the boundary existed but
nothing described it: the Go handlers were the only statement of the request and
response shapes, `ui/shared/src/api/contracts.ts` held a hand-transcribed copy of
the error-code list, and `ui/shared/src/api/client.ts` held a second
hand-transcribed copy of every wire shape. Three copies of one thing, each free
to drift, and one of them already had.

## The format, and why it is not something else

**OpenAPI 3.1, encoded as JSON.**

The issue asked for OpenAPI 3.1 "unless this repository already standardizes an
equivalent format", so I looked first. It does not. There is no protobuf, no
JSON Schema, no IDL of any kind, and no generated client anywhere in the tree.
The nearest thing to a machine-readable contract is
`distribution/canonical.json`, which pins packaging metadata rather than an API,
and `docs/conformance/phase-4-matrix.md`, which is a generated-and-diffed
document rather than a schema. So there was no incumbent standard to preserve,
and OpenAPI 3.1 it is.

JSON rather than YAML for one reason that matters here: the generator and the
drift check read the contract with Go's `encoding/json` and Python's `json`,
both of which are already available everywhere this repository builds. A YAML
contract would put a parser dependency in front of the one gate that has to be
reproducible byte for byte on a fresh clone. OpenAPI 3.1 documents are valid in
either encoding, so nothing is given up.

## The direction, and why it is not the other one

**Spec-first. The contract is written by hand; both bindings are generated.**

The alternative was Go-first: reflect over the handler structs, emit an OpenAPI
document, generate TypeScript from that. It is tempting, because the Go structs
already exist and the TypeScript is what has actually drifted. I did not take
it, for a reason specific to what this issue is for.

A Go struct can express a field's name and type. It cannot express whether the
operation needs a session, whether it needs a CSRF token, whether it requires an
`Idempotency-Key`, which optimistic-concurrency token it reads, whether the
destructive gate stands in front of it, or which typed errors it can return.
Those are precisely the things #166 requires to become contract *data*
("authentication requirements become explicit contract data rather than handler
convention, which makes an unauthenticated destructive endpoint a contract
violation a test can catch"). Under Go-first they would have to live in
annotations beside the structs, which is a second hand-maintained format with
none of OpenAPI's tooling and all of its drift risk.

There is a second reason. #90's adapter conformance gate has to compare an
adapter's declared API compatibility against the canonical runtime's contract.
That comparison needs a document that exists independently of building Go. A
contract that is an output of `go build` is not that.

So: the document is the source, and it is written the way any other source is.
Two consequences follow, and both are deliberate.

- The handlers are **not** generated. They still declare their own structs, and
  a reflection test compares those structs to the generated ones field by field.
  Making the handlers use the generated types is a behaviour-preserving move
  worth doing, but #81 is explicit that behaviour is not rewritten in the same
  step that a boundary is introduced, so it is not done here.
- The generator is in this repository (`scripts/api/gen-bindings.go`), stdlib
  only, no module. Every other gate here is shaped the same way, and an
  off-the-shelf OpenAPI generator would add a network fetch and a second
  language runtime to the one job that has to produce identical bytes on every
  machine. It reads only the subset of OpenAPI this contract speaks and refuses
  anything else rather than emitting something plausible.

## Regenerating

```
scripts/api/generate.sh
```

Edit `api/v1/openapi.json`, run that, commit both generated files:

| generated file | consumed by |
|---|---|
| `core/apicontract/contract.gen.go` | the Go conformance tests, and `core/internal/apiclient`, the CLI's own client (issue #541) |
| `ui/shared/src/api/generated/contract.ts` | `ui/shared/src/api/contracts.ts` and `client.ts`, directly |

Both carry a `DO NOT EDIT` banner. Editing either one by hand fails CI.

## What a drift failure means

There are five gates, and each answers a different question. Which one failed
tells you what to fix.

### `scripts/api/check-contract-drift.sh` says the Go or TypeScript binding does not match

The checked-in generated file is not what the contract produces. Either someone
edited generated output by hand (fix the contract instead), or someone edited
the contract and did not regenerate (run `scripts/api/generate.sh`). The failure
prints the diff.

This is the gate that catches **TypeScript drift**, and it catches it in both
directions: a hand-edited `generated/contract.ts`, and a contract change nobody
regenerated. It needs no npm install at all, because the TypeScript binding is
produced by the same Go program as the Go one.

### `scripts/api/check-contract-drift.sh` says an implementation type reached the public schema

A schema name, property name, enum value, path or operation id in the contract
names rclone, SQLite, a filesystem path or a provider SDK. #81's standing
constraint forbids that on `/api/v1`, and the issue is explicit that if a public
shape leaks one, the contract is wrong, not the check. Rename the field to say
what it means rather than what implements it.

Descriptions are deliberately exempt: a schema is allowed to say "this is not an
rclone remote", and a check that could not tell a description from an identifier
would be watered down until it fired on nothing.

### `scripts/api/check-contract-drift.sh` says a security block disagrees with an extension

One operation declares whether it needs a session and the double-submit token in
two places, and the two say different things. `security` is the standard OpenAPI
block an external consumer or an off-the-shelf generator reads;
`x-authenticated` and `x-csrf-required` are the extensions `gen-bindings.go`
obeys, and they are the ones that reach `apicontract.Endpoint`. So the generated
bindings can be byte-for-byte correct while the published document tells an
outside reader something else entirely, which is what happened: fifteen of the
forty-six operations were mutating, sat behind `requireCSRF` at runtime, and
said nothing about CSRF in `security` (PR #546 review). The fix is the contract,
in whichever direction is true of the route, and then `scripts/api/generate.sh`.

A `security` block this rule cannot read is a failure too, never a skip. It
expects exactly one requirement set per operation, which is all this contract
has ever declared; a list of alternatives means the rule needs rewriting rather
than relaxing.

### `scripts/api/check-client-paths.sh` says a client path is not a declared operation

`ui/shared/src/api/client.ts` asks for a `(method, path)` that
`api/v1/openapi.json` does not declare. On a real backend that request is a 404
or a 405, and the shared UI turns either one into "The backup service returned
an unexpected response."

This gate exists because the two checks above only cover *generated* files, and
`client.ts` is not one. It is hand-written on top of the generated module and
imports nothing from it but types and the error-code registry, so every request
path it builds is a string literal that the binding comparison cannot see. Issue
#211 measured what that cost: fourteen such pairs, four of the six shipped pages
failing outright against a real engine, and every suite in the repository green,
because the browser tests run against `createMockApi`, which implements whatever
the client asks for.

The check is static. It reads `client.ts`, strips its comments (they quote paths,
and a gate a comment can satisfy is not a gate), and reduces each request
expression back to a pattern: an interpolated value becomes `{}`, so
`"/settings"` stays `/settings` and `retentionPath(source, set)` reduces to
`/backup-sets/{}/{}`, which is what the contract's
`/backup-sets/{source}/{set}/retention` normalises to. A conditional yields both
of its branches rather than one guess, which is how `listArtifacts`' optional
query string is checked as the two URLs it can really build. No npm install, no
bundler, no browser.

One consequence is worth knowing, because it is what made this gate catch a real
defect rather than only guard against one. A placeholder stands for exactly one
segment on both sides, so a client that pastes a composite id in whole
(`"/backups/" + id`) reduces to `/backups/{}` and cannot match a contract that
declares three parameters. That is not the gate being fussy: the id really is
three segments on the wire, and a client that treats it as one has no way to
escape it correctly. Both sides now spell the segments out.

Three properties are worth knowing before changing it:

- **It fails closed.** A path expression it cannot reduce is a failure, and every
  method on `httpApi` must produce at least one request. A silent skip here would
  be indistinguishable from a pass.
- **It refuses to pass vacuously.** A client with no calls, or a contract with no
  operations, is a failure rather than an empty comparison.
- **It has no allowlist, on purpose.** `contract.conformance.test.ts` already
  pinned these fourteen paths exactly, as recorded debt, and that pin is why the
  suite stayed green for as long as it did. An allowlist turns a gate into a
  ledger. Either the contract gains the operation (add it, run
  `scripts/api/generate.sh`, then implement it in
  `apps/common/webhost/router.go`), or the client stops calling it.

### `go test ./webhost/` says the contract hashes to something else

`api/v1/openapi.json` was edited and the bindings were not regenerated. This is
the same failure the drift script reports, caught in the ordinary test run so a
contributor is told about it without having to know the dedicated gate exists.
Run `scripts/api/generate.sh`.

It is a digest comparison rather than a byte-for-byte one, because a test cannot
regenerate without shelling out to the generator. The full comparison, and the
only thing that also catches a hand edit to the *body* of a generated file, is
the drift script.

### `go test ./webhost/` says a field is in the handler type but not in the contract

A handler's request or response shape moved and the contract did not. This is
the **Go drift** gate. Add the field to `api/v1/openapi.json`, regenerate, and
commit; or take it back out of the handler. The failure names the operation and
the field.

The neighbouring failures from the same file mean:

- *a route the contract does not declare*: a new endpoint exists that no client
  and no adapter conformance run can see. Declare it.
- *an error code the contract does not register as a wire code*: a handler
  emits a token the UI has never heard of, so it degrades to `unknown` and every
  comparison against it silently fails. Register it, with an `x-code-origins`
  entry.
- *the contract registers a wire code no handler emits*: the opposite, a
  registry entry teaching clients to handle a failure that cannot happen.
- *differs between the generic and ugos profiles*: a runtime profile changed
  what a backup endpoint means. That is the fork this whole phase exists to
  prevent. A profile may change the auth bridge, notifications, launch behaviour
  and capability reporting, and nothing else.

### `npm test` says the shared UI does not consume the generated module

`ui/shared/src/api/contract.conformance.test.ts` checks that `contracts.ts`
re-exports the generated error-code array *by identity*, that
`PlatformCapabilities` declares exactly the capabilities the contract reports,
that every request `httpApi` makes is an operation the contract declares, and
that no file in `ui/shared/src` branches on a platform NAME instead of on
capability data.

It also checks that the hand-written list of client calls in that file covers
`httpApi` itself. Without that, a method nobody remembered to add to the list
was invisible to the whole check: it could call any path it liked and no
assertion ever saw it. The Go half never had that hole, because it enumerates
the real chi route table rather than a list somebody maintains.

### `scripts/api/selftest.sh`

Thirty-three mutation controls, each planting one real violation in a copy of
the real tree and asserting the check fails **with the message that names the
planted reason**, plus two negative controls proving the static gates are clean
on the unmutated tree. A gate nobody has watched fail is a gate that might not
be able to.

Three of them plant the removal of a single line from `scripts/ci-local.sh`.
That script is what `.husky/pre-commit` runs, the only gate since #1260 (`.github/workflows/ci.yml`
runs only on a pull request into `release`, so a check wired only into that
file runs on nothing bound for `main` at all: `check-contract-drift.sh`
therefore also asserts that `ci-local.sh` invokes all three of itself,
`check-client-paths.sh` and this self-test. A check nothing invokes cannot be
told apart from a check that does not exist.

## Compatibility and deprecation rules for `/api/v1`

Adapters, packaged targets and the shared UI all depend on this boundary now, so
what may change under `v1` and what may not is a rule rather than a judgement
call.

**Additive under `v1`, no new version needed:**

- a new operation;
- a new **optional** request field (one the server treats as absent when
  omitted);
- a new response field (clients must ignore fields they do not know);
- a new error code, provided existing codes keep their meaning and their status;
- a new value in a capability set;
- a new value in a RESPONSE enum, provided the existing values keep their
  meaning. A response enum is what the server may say, not a closed set a
  client may assume: `BackendManifest.role` gained `remote_filesystem`
  under `v1` when #731 registered a backend that is a directory on
  another host, and it will gain another the next time a shape appears
  that none of the existing values honestly describes. A client MUST
  preserve a value it does not recognise and render it as itself; one
  that switches on the value needs a branch for the unknown case, and one
  that maps an unfamiliar value onto a familiar one reports a thing as
  something it is not. The schema still lists every value this build
  serves, because a list that named none would tell a client nothing;
  what is additive is adding to it.

  A REQUEST enum is the other direction and is not covered by this: a
  client sending a value the server does not know is refused, so a new
  accepted request value is additive and a new value a client is
  EXPECTED to send is not.

**Breaking, and therefore `/api/v2` rather than a change here:**

- removing or renaming an operation, a field, or an error code;
- narrowing a type, or making an optional request field required;
- changing which HTTP status an existing failure returns;
- changing what an existing error code means;
- changing an operation's authentication, CSRF, idempotency or
  optimistic-concurrency requirements in the direction of *more* being required.

Loosening a requirement (dropping a mandatory CSRF token, say) is not a
compatibility question at all. It is a security change, and it needs the review
that goes with one, regardless of what this section says about versions.

**Deprecating without breaking:** mark the operation or field
`"deprecated": true` in the contract, keep serving it, and say in its
description what replaces it. It comes out in `v2`, never before.

`api_version` on `GET /system/version` reports which version a running instance
serves, so a client and an adapter can both check rather than assume.

## Recorded decision: the shape of `submitOperation`'s 409 body

`POST /operations` refuses with three different codes at 409, and they do not
all carry the same body. `CONFIG_REVISION_STALE` carries the current revision
in a structured top-level `config_revision` field, so a client retries against
a value it can rely on instead of one parsed out of prose (#118 item 5);
`IDEMPOTENCY_KEY_CONFLICT` and `OPERATION_ALREADY_RUNNING` go through the
ordinary error envelope and have no such field.

The 409 body is therefore `oneOf(ConfigRevisionStaleResponse, ErrorResponse)`.
Two alternatives were available and both were rejected:

- **One schema with `config_revision` optional.** Simplest to generate, and it
  throws away the #118 item 5 guarantee at the type level: every client reading
  `.config_revision` after a `CONFIG_REVISION_STALE` would be reading an
  optional field, which is the thing that guarantee exists to prevent.
- **Giving the stale case its own status.** Cleanest typing, but changing which
  HTTP status an existing failure returns is a `v2` break by this document's own
  rules above, and it is only cheap right now because nothing has consumed `v1`
  yet. Not worth spending the exception on.

`oneOf` is accepted by `scripts/api/gen-bindings.go` on an error response body
and refused everywhere else, because that is the one position from which
neither binding generates a type: both represent an error response by its status
and `x-error-codes`. A named schema using `oneOf` would be dropped from both
bindings in silence, so the generator now fails on one rather than emitting it.

## Recorded decision: live progress is a nested object that disappears

Issue #221. `Operation` is a durable, crash-safe record: submitted, started,
finished, plus a result or an error. Live transfer progress is the opposite
kind of thing, and the contract keeps the two apart rather than growing the
record a set of counters.

**Where it lives.** `OperationProgress` is held in memory by the process
executing the cycle, keyed by operation id, and it is never written to the
operations table. Writing it there would put a tick-rate write path on the one
record whose durability guarantees exist so the few writes it does take can be
trusted, and it would leave the last reading on disk for the next process to
serve as live. FR-9 lists what the journal persists, and a transfer's
instantaneous byte count is not on it.

**How a client gets it.** As an optional `progress` object on the operation
representation `GET /operations/{id}` and `GET /operations` already serve.
EPIC-B §52 settles the transport ("V1 SHALL use authenticated polling against
durable operation state") and most of the field list, and the UI polls today, so
a separate endpoint would double a client's request count to assemble one row
and a stream would be a transport the shipped client cannot consume.

**What a finished or interrupted operation reports.** No `progress` key at all.
Not `null`, and above all not an object of zeroes: an absent key is the only
encoding a client can reliably tell apart from a measurement, and a zeroed one
renders as a transfer that exists and has stalled. That covers three cases at
once: an operation that has finished, one that is queued, and one that was
running when the process died (whose reading died with it, and whose row the
startup sweep moves to failed).

**Why there is no percentage of the operation.** A run cycle is a pass over
every enabled backup set, and the artifacts it will find are discovered set by
set as it goes, so no honest denominator for the whole exists at any moment
before the end. The byte counters describe the ONE artifact being copied, and
the counters beside them (`backup_sets_done` of `backup_sets_total`,
`artifacts_done`) say where in the cycle that artifact sits. `backup_sets_total`
is exact rather than estimated: it is a count of the enabled sets in the
configuration snapshot the cycle started with. Issue #211 removed nine fields
the UI displayed that nothing computed, and a cycle-level percentage would have
been the tenth.

**Why the byte fields are `x-go-pointer`.** Zero is a real reading. A copy that
has started and moved nothing is a measured zero; `omitempty` on a plain
`int64` would encode that identically to a field nobody measured.

## Recorded decision: a placement is a copy, and absence is not presence

Issue #240 (EPIC E, FR-34). An artifact's copies reach a client as
`Artifact.placements`, and the shape is built so three different facts stay
three different facts. They all read the same if a schema is careless, and the
one that gets rendered as a green tick is the one an operator acts on.

**A row means a DURABLE copy, so no row means no copy.** A placement exists
because the journal recorded a finished copy. An artifact still transferring has
none, and the `.partial` file `local_path` names is deliberately not one. The
array is REQUIRED for the same reason: an optional array has three readings (a
copy exists, no copy exists, the server did not say), and only two of them are
ever true, so a client is always handed `[]` rather than a missing key it has to
interpret.

**A copy the journal knows is gone is not served at all.** `status` admits
`ACTIVE` and `DELETE_PENDING` and nothing else. `DELETE_PENDING` is on the wire
because the bytes are probably still there and an operator is entitled to know a
copy is on its way out. A `GONE` row would read as a copy in every layout anyone
would write for a list of copies, so it never leaves the read model.

**`unreachable` is not "gone".** `access` says whether a copy can be READ right
now, from the closed set `immediate` / `requires_restore` / `restoring` /
`unreachable`, derived only from held facts. `unreachable` means this deployment
cannot currently get to the place the copy is in, which today means the running
configuration no longer declares that medium: no bucket, no endpoint, no
credential. The product can then neither confirm the copy nor deny it, and those
two call for opposite responses. Nothing here reaches the network to answer the
question: this is rendered on every artifact list, so a network-backed answer
would either be slow or be cached, and a cached answer about reachability is a
stale answer presented as a current one.

**An unverified copy has NO `verification_class`, rather than the weakest one.**
The field is absent when nothing has verified the copy. The ladder's weakest
rung, `existence`, is a claim that an object was seen at the recorded size, and
for a copy nobody has looked at that claim is false. The enum does not admit the
empty string either, so there is no way to spell a rung named nothing.
`verified_at` is absent exactly when the class is.

**`size_bytes` is `x-go-pointer`.** Same rule as `OperationProgress`'s byte
fields above: an artifact can genuinely be zero bytes, so a recorded zero must
not encode identically to a size nobody recorded.

**Nothing is a price and nothing is an estimate.** There is no cost field and no
restore ETA on any of these schemas, because outside the storage cost comparison (#1827, `GET /storage-costs`) the engine has no price list, does
not know what an operator negotiated, and gets no progress report from the
provider while a restore runs. What it serves instead is the bytes, the storage
class, whether reads require a restore, and the two disclosure sentences, in the
engine's own words. `apps/common/webhost/placements_contract_test.go` holds this
structurally: it walks everything reachable from `Artifact`,
`SettingsResponse`, `UpdateSettingsRequest`, `Operation` and `RetentionPlan`
and refuses a number named for money or metered bandwidth, a field shaped like
a prediction, and any property a credential could travel under. The same file pins the closed vocabularies to the engine's constants, so
the generated TypeScript unions cannot drift from the strings the journal
stores.

## Recorded decision: the retention preview says which backup an apply reads first

Issue #1831. `RetentionPlan.restore_point_read` is one sentence naming the backup that is read in full, and compared with the journal, before the first delete of an apply. A preview only says so and reads nothing. `RetentionPlan.set_aside` is on the apply result and names every backup that read turned up as unreadable or changed, which was quarantined before anything was deleted; the plan is then made again without it, so the apply can delete less than the preview showed and never more. Both are absent when there is nothing to say. The staleness check runs before the read and again after it, so an apply that sets a backup aside is not refused as stale, and one whose set changed during the read is. `POST .../retention/apply` answers `200` with the applied plan when it finishes within a second, and otherwise `202` with `running: true` and `operation_id`: the read goes on in the background and `GET /operations/{id}` says when it is `completed` or `failed`. A failed operation whose error starts with `RETENTION_PLAN_STALE:` found the set changed during the read and deleted nothing. Any other failure says whether files were deleted: "no files were deleted", or "some files may already have been deleted" with the names the plan was deleting, which is also what a restart in the middle of the deletes leaves. A second call with the same `plan_id` while it runs returns the same operation.

## Recorded decision: on a retention verdict, no medium means local

Issue #430 (EPIC E, FR-27 and FR-30). The retention preview carries three
placement facts: `RetentionPlan.moves`, `RetentionPlan.unconfirmed_placements`,
and `medium` on every verdict. Two of the three are spelled by absence, and I
want the reason on the record rather than inferred from a diff.

**A verdict on the implicit local medium carries no `medium` key.** The obvious
alternative was to serve `"medium": "local"` everywhere, the way
`Placement.medium` already does, and I did not take it. Every deployment
written before EPIC E holds every copy locally, so that spelling would have put
a new key on every verdict of every response those deployments serve, to say
the only thing that was ever true of them. Absence says the same thing and
leaves them byte for byte as they were. `retnd retention` made the
same call for the same reason (`mediumSuffix`), so the two operator surfaces
now read alike instead of each having its own convention.

A move is the other way round: `from_medium` and `to_medium` are both verbatim,
`"local"` included. A verdict answers "where would this happen", which has an
implicit default, and a move answers "from where to where", which has none.

**A deployment with no storage medium carries neither placement array.** This
one is not a wire decision at all, it is `core/service` declining to compute
them, and the boundary just carries the answer through with `omitempty`. A
placement row records a DURABLE copy, so nothing ingested before FR-29's table
existed has one, and the move planner reads a missing row as "I could not
confirm where this is" rather than as absence, which is the only reading that
cannot lose data. Serve that unfiltered and the first preview after an upgrade
greets an operator with every backup they already had, listed under a heading
that reads like a fault, in a deployment where there is nowhere else a copy
could possibly be.

**The moves array is inside the plan, not behind a second call.** An apply is
confirmed against a `plan_id`, and what that id commits to has to be the whole
of what was shown. A moves section fetched separately could be rendered beside
verdicts it does not belong to. All three facts are already inside the plan's
staleness fingerprint, so an apply naming a plan whose moves have changed since
the operator read them is refused like any other stale plan.

## Recorded decision: the settings write carries a consent, not a setting

Issue #240 (FR-27). `UpdateSettingsRequest.acknowledge_medium_disclosure` is the
only field on that request that asks for no change. It permits one.

A write that newly sends a retention tier's artifacts to a non-local medium is
refused with `MEDIUM_DISCLOSURE_REQUIRED` unless it carries the acknowledgment,
and the refusal message IS the disclosure text. A client that renders the
message has therefore shown the operator the right words by construction, rather
than by keeping its own copy of them, which is the arrangement that goes stale.
The same text is also served on `SettingsSchema.storage.medium_disclosure`, so a
form can show it before the operator presses anything.

The code is its own, not `INVALID_REQUEST`, because what a client does with the
two is opposite: one is a field to fix, the other is a paragraph to put in front
of a human. And the gate is server-side because what is being consented to is
the deletion of the copy on the operator's own machine: a form that hid its Save
button would be a gate one `curl` walks around.

`acknowledge_medium_disclosure` is not counted towards a request naming
something to change. A body carrying nothing but the tick still asks for
nothing, and honouring it would rewrite the operator's configuration file and
move `config_revision`, invalidating every outstanding retention preview, for a
request with no content in it.

**The same gate stands in front of a backup set's own chain.** `PUT
/backup-sets/{source}/{set}/retention` takes the same field on
`RetentionOverride` and refuses with the same code, because an override is a
whole chain and can name a medium per tier exactly as the deployment's policy
can (the config layer resolves per-set medium references for precisely this
reason). A gate on the settings write alone would be a gate one `PUT` walks
around. What counts as "first" there is decided against the chain currently
deciding for THAT set: a set inheriting a policy that already sends `monthly`
to a medium is not asked about `monthly` again, and a set whose override sends
`daily` somewhere new is. The field is request-only in practice: it is never
written to the file and never appears on the `override` half of a response,
so a client that round-trips what it was served cannot re-consent by accident.

## Recorded decision: the two shapes `POST /system/first-run` declares

Issue #176 adds the first-run setup pair, `GET` and `POST /system/first-run`.
Both shapes below were settled when they were declared rather than after,
because a shape in this document is fixed until `v2`, and the two questions
had answers that were not obvious.

**The response is an envelope, not a flattened set.** `CompleteFirstRunResponse`
carries `backup_set` nested, which is deliberately not what
`CreateBackupSetResponse` beside it does: that one flattens `BackupSet` and adds
`operation`/`run_error` on top. The two operations take the same body, so the
divergence needs a reason, and it is this. What a first run creates is a whole
CONFIGURATION; the backup set is its first member, and `restart_required` is a
fact about the instance rather than about the set. Keeping `backup_set` as
exactly a `BackupSet` means a later `v1` addition describing the configuration
lands beside it instead of arriving as something a reader cannot tell from a
backup-set field, and it can never collide with a field `BackupSet` itself
grows. Flattening was the alternative, and it buys one decoder shared with
`createBackupSet` at the cost of both of those.

**The request omits `run_immediately`, by carrying a different schema.** The
create request is now `allOf(BackupSetSpec, { run_immediately })`, and
`POST /system/first-run` declares `BackupSetSpec` alone. The field cannot be
honoured on a first run: there is no service to submit a run to until the
configuration this call writes has been opened, which happens after the write.
Two alternatives were rejected. Declaring the shared `CreateBackupSetRequest`
and ignoring the field is the worst of them, because a request field the
contract declares and the endpoint drops is invisible to the client that sent
it. Giving the operation a standalone copy of the fifteen other fields would
work and would go stale, since nothing would hold the two lists together. The
shared base holds them together by construction: a field added to a backup set
appears on both operations or on neither.

## Recorded decision: the shapes #830's account-recovery routes declare

#830 makes the local administrator account recoverable, which adds a field to
enrollment and four operations beside it: `POST /auth/forgot-password`,
`POST /auth/reset-password`, `GET`/`PATCH /auth/recovery` and
`POST /auth/recovery/test`. Four shape questions had answers worth recording.

**They are camelCase, like the rest of `/auth`.** `recoveryEmail`,
`newPassword`, `passwordSet`. The convention split between `/auth` and
everything else is recorded below as a defect to fix in its own issue, and the
way to keep it one defect rather than two is to not open a snake_case island
inside `/auth` while that issue is outstanding. The on-disk record is unaffected:
`local-auth.json` is snake_case already (`password_hash`, `created_at`) and gains
`recovery_email`, `recovery_email_confirmed_at` and an `smtp` object in the same
style. Wire and file are different documents and always were.

**The SMTP password is write-only, and absent rather than masked on read.**
`GET /auth/recovery` declares an `smtp` object with `host`, `port`, `security`,
`username`, `from` and a `passwordSet` boolean, and no password property at all.
`PATCH` takes the same block with every field optional, and an omitted
`smtp.password` keeps the stored one. Returning a masked string was the
alternative and it is a trap: a form that round-trips what it was served would
write the mask in as the new password, and the only way to stop it is for every
client to special-case a sentinel value. A field that does not exist cannot be
round-tripped by accident. `passwordSet` is there because a form still has to
distinguish "no credential configured" from "one is configured and you cannot
see it", and that is a fact about the deployment rather than a fragment of the
secret.

**`POST /auth/forgot-password` declares a `204` and no other success.** It takes
`{username}` and answers the same way whether that name is the administrator's,
is somebody's guess, or is empty of meaning entirely. A `404`, a different code
or a body saying "sent" would each answer an unauthenticated caller's real
question, which is what the account is called. The operator learns the outcome
from their mailbox, which is the one channel that already proves who they are.

**`GET /auth/session` keeps returning `{username}` alone.** The recovery address
is read through `GET /auth/recovery` instead. The session probe is the one auth
response a browser fetches before anything else is known to be authorised, and
widening it to carry an email address puts a piece of operator contact data in
the response that is hardest to reason about. Nothing renders it that cannot
make a second call.

`AuthErrorResponse` gains two codes rather than a shape: `INVALID_EMAIL` for an
address that is not one, and `SMTP_SEND_FAILED` for a confirmation, reset or test
message the configured server would not accept. The second one is why enrollment
can now fail after passing validation, and the contract says so on the operation
rather than leaving a client to discover a 502 it did not expect.

## Recorded decision: W1.5 adds one read and two create fields (#1702)

`GET /backup-sets/defaults` answers `NewBackupSetDefaultsResponse`: for each
source type a backup set can be created on (`local`, `sftp`), the engine a new
set gets, the one-sentence reason, and the verification budget an incremental
set is written with. The engine decides it, from the source's
`bounded_listing` capability and the deployment's gate, and `POST
/backup-sets` and `POST /system/first-run` apply the same answer to anything
a create leaves out and write it into `config.yaml` explicitly. A
hand-written file keeps its old meaning for a missing key (`artifact`,
`structural`, never).

`GET /backup-sets/defaults` is also answered before any configuration exists (#1707),
because the first-run wizard's Engine step asks it there. It sits in the same
authenticated group as the other first-run reads and is read-only. Its answer
comes from fixed inputs only, the deployment's incremental-engine gate and the
fixed profile of each source type, and the route takes no path, no query value
and no body, so an unauthenticated caller can reach nothing and a signed-in one
cannot use it to look at this machine. The operation no longer declares a 503
NOT_CONFIGURED, the same as `GET /validators`.

Two additions to `BackupSetSpec`, both backward compatible:

- `remote_type` (`sftp` or `local`, omitted means `sftp`). Before it every
  create wrote an sftp remote, so no surface could create a set on a local
  directory, which is the source the incremental engine can walk.
- `verification_sample_percent` and the two cadences are pointers now
  (`x-go-pointer`), so a create can tell "left out" (take the default) from
  `0` ("never"). On the wire nothing changes: the same integers, still
  optional.

Added in #1871, backward compatible: `max_entries` on `BackupSet`, `BackupSetSpec` and
`UpdateBackupSetRequest`, the most files and directories one incremental run may hold. Left out
means no ceiling, and `0` in an update takes one away. A run over it ends as a failed
operation whose error starts with `SNAPSHOT_ENTRY_CEILING_EXCEEDED`. That code is not an
`ErrorCode`: no request is refused with it.

## Recorded decision: EPIC K adds six reads and no mutating route

The incremental engine's operator surface (#788) grows six **read** routes:

| route | shape |
|---|---|
| `GET /backup-sets/{source}/{set}/snapshots` | `ListSnapshotsResponse` |
| `GET /backup-sets/{source}/{set}/snapshots/{run}` | `SnapshotResponse` |
| `GET /backup-sets/{source}/{set}/holds` | `ListSnapshotHoldsResponse` |
| `GET /backup-sets/{source}/{set}/snapshot-retention` | `SnapshotRetentionResponse` (with the `plan_id` the apply below names) |
| `GET /repositories` | `ListRepositoriesResponse` |
| `GET /repositories/{domain}/maintenance` | `RepositoryMaintenance` |

and **no new mutating route at all** for any act on a snapshot. (#862 later
added one route that writes CONFIGURATION, `POST /repositories`; see the
record below for why that is the same rule rather than an exception to it.)
Every mutating act is an `action` on `POST /operations`, with a single nested
parameter object:

| action | body field | schema | what it does |
|---|---|---|---|
| `restore_snapshot` | `snapshot_restore` | `SnapshotRestoreRequest` | read a restore point and write a tree onto a local disk |
| `verify_snapshot` | `snapshot_verify` | `SnapshotVerifyRequest` | prove now, at a stated depth, that a restore point is readable |
| `hold_snapshot` | `snapshot_hold` | `SnapshotHoldRequest` | stop retention deleting one snapshot |
| `release_snapshot_hold` | `snapshot_hold_release` | `SnapshotHoldReleaseRequest` | end one hold by its id |

A body naming another action's parameters is **refused rather than ignored**:
a server that ignores fields it did not expect teaches clients those fields
are optional, and the next reader of that client cannot tell which operation
was meant.

Three consequences, and each is the reason rather than a side effect.

**Everything mutating is already durable, idempotency-keyed and
revision-checked**, by the machinery `run_backup_set` and the retention apply
already go through, instead of by a second answer that would drift from it.
A hold is not long-running and is still an operation: what makes it one is
the retry, not the duration — a client that does not know whether its hold
landed must be able to ask the same question again with the same idempotency
key and get the same answer, and "place a hold twice" is otherwise two holds.

**CLI and Web parity becomes a property of the contract.** There is one
mutating surface, so `retnd snapshot restore` and the Restore screen submit
the same operation with the same parameters. A second route for the browser
is how two surfaces stop agreeing.

**No Kopia namespace and no raw passthrough.** There is no `/kopia` prefix,
no route that forwards a vendor command, and no vendor word in an operator
label. `engine: "kopia"` is the contract's spelling of a configured value and
appears only as such.

### `Snapshot` reports five measurements and refuses a total

`entries_scanned`, `logical_bytes`, `source_bytes_read`,
`repository_bytes_written` and `content_reused_bytes` are five fields
measuring five different things about one pass, and the contract will not grow
a sixth that adds them up: a "bytes backed up" figure reports a 100 GB tree
deduplicated down to 200 MB of new content as a 100 GB upload. See
[`docs/incremental-engine.md`](../incremental-engine.md#the-five-numbers-a-run-reports).

All five are **nullable**, along with `source_complete`, `files`,
`directories` and `duration_seconds`, and null means *nobody measured this* —
the honest state of a run that died before its manifest was recorded and of a
snapshot adopted by crash reconciliation. A client must render it as such and
never as `0`. `required` carries them anyway, because absent and null are not
the same fact: the field is always present and its value may be null.

Two more shapes are deliberately doubled rather than derived:
`verification_level` (asked for) beside `verification_level_achieved`
(proven, absent when nothing was), and `SnapshotHold.released_at` beside
`active` — a history renders the timestamp and a control renders the boolean.

### `TestConnectionResponse.writable` is required, never omitted

#852's answer is a **required** boolean. Absent and `false` must not be the
same thing to a client, and a client that reads a missing field as "probably
writable" would arm a control that deletes a producer's files. The refusing
value is the one a missing answer resolves to, so the field is mandatory and
the enforcement is structural.

Setting `read_only = false` against a source the probe proved non-writable is
**refused, never coerced**: `409` with `BACKUP_SET_SOURCE_NOT_WRITABLE`. The
incremental engine's own gate is a different refusal with a different code:
`409` `INCREMENTAL_ENGINE_DISABLED`, returned by every gated route when the
deployment has not enabled the engine.

### `snapshot-retention` is not `retention`

`GET /backup-sets/{source}/{set}/snapshot-retention` and
`GET /backup-sets/{source}/{set}/retention` are different resources and the
names are as close as they are because the concepts are: the second is FR-18's
artifact retention **policy** for the set, and the first is the incremental
pruner's per-snapshot **verdict**. Nothing is cached on either, and neither
deletes anything — as with the repository health read, a cached verdict keeps
reporting green after the storage under it has gone away.

`POST /backup-sets/{source}/{set}/snapshot-retention/apply` (#1699) is the one
route that deletes snapshots. It takes `{"plan_id": ...}` from the preview, answers
the same `SnapshotRetentionResponse` with the verdicts as applied and an
`operation_id`, and carries CSRF and the destructive gate like
`retention/apply`. It answers `409` `RETENTION_PLAN_STALE` with nothing deleted
when the snapshots, a hold, the selection, the configuration or the clock moved since the
preview, `409` `RETENTION_APPLY_BUSY` while a cycle runs, and `404`
`RETENTION_PLAN_NOT_FOUND` for a plan it does not hold. The new response fields
(`plan_id`, `expires_at`, `config_revision`, `inventory_revision`,
`keep_count`, `delete_count`, `operation_id`) are optional, so the change is additive. `keep_count`
and `delete_count` are always written, zero included.
Bearer tokens are refused on it whatever their scope.

## Recorded decision: #862 adds the one mutating repository route, and it declares only

The record above stands for every act on a snapshot; `POST /repositories` is
the exception it did not cover, and it is recorded here rather than by
amending it. EPIC K's six reads described a noun no surface could create: a
repository domain was declarable only by hand-editing `config.yaml`, so the
*Define a repository domain* screen existed to explain why it could not save.

| route | request | 201 |
|---|---|---|
| `POST /repositories` | `CreateRepositoryDomainRequest` | `RepositoryHealth` |

**It is not an `action` on `POST /operations`, and that is the same rule
rather than an exception to it.** The operations surface exists for acts on
DATA — long-running, idempotency-keyed, revision-checked, restartable. This
writes one `repository_domains:` entry into `config.yaml`, which is what
`POST /backup-sets` and `POST /storage-mediums` do, through the same
re-read-under-lock, validate, atomic-write, hot-reload door; routing a
configuration write through the durable-operation machinery would give the
product two doors onto one file.

**It declares, and nothing more.** No store is created: the repository is
realized by the first backup run that stores a snapshot in the domain, which
is the lifecycle a domain named on the add-backup-set wizard already had. So
the route opens no storage and resolves no passphrase reference — not even to
describe what it wrote — and its `RepositoryHealth` body is built from the
declaration: the id, the co-tenancy posture, `degraded`, and a detail saying
the store is not written yet. Every access boolean is `false` because nothing
was measured. `GET /repositories` probes from then on, where a domain nothing
has run into yet answers `reachable` true and `readable` false.

A probing read-back was the first shape of this and was removed in review:
opening the store would have made a CSRF-checked, destructive-gate-EXEMPT
route execute a caller-named `passphrase.command` and connect to storage at
declaration time, under the configuration lock.

**The passphrase is a reference in all three spellings and there is no field
for the material** — `file`, `env` or `command`, exactly as `config.yaml`,
the SSH key and `key_encryption` spell a secret. A body that could carry one
would put it in an access log.

**`maintenance_owner` gates the write, and ownership is persisted nowhere.**
ADR 0017 moves maintenance ownership by transfer only, so `this` is refused
with `REPOSITORY_DOMAIN_MAINTAINED_ELSEWHERE` when a record for that id
already names an owner, and `another-instance` declares the boundary without
claiming it. Since #1700 `another-instance` also writes the domain with
`maintenance.enabled: false`, so this deployment's daemon never claims a store
somebody else maintains. Two more 409s, both well-formed requests refused for
the state of the deployment: `REPOSITORY_DOMAIN_EXISTS` and
`INCREMENTAL_ENGINE_DISABLED`.

There is still no route that EDITS, REMOVES or TRANSFERS a domain.

`POST /repositories/{domain}/maintenance/run` (#1700) runs one maintenance
window now, quick or with `{"full": true}` full, and answers
`RepositoryMaintenanceRun`: what the window did, and the record as it stands
afterwards. A failed window is a 200 with `failed: true`, because it is a
recorded outcome and not a refused request. The refusals are
`REPOSITORY_DOMAIN_NOT_FOUND`, `REPOSITORY_DOMAIN_MAINTAINED_ELSEWHERE` (the
record names another deployment, and nothing was opened) and
`INCREMENTAL_ENGINE_DISABLED`. It sits outside the destructive gate: it
removes only content no snapshot references, behind the engine's own margins,
and the daemon runs the same window unattended every hour, so gating the
button and not the schedule would gate nothing. `RepositoryMaintenance` gains
`scheduled`, false when `repository_maintenance.enabled` turns the schedule
off.

`POST /backup-sets/{source}/{set}/twin` (#1704) is the one way an artifact set
gets an incremental one, and it never converts anything. The body names the
declared `repository_domain`, and optionally a `name` (the default is the old
name followed by `-incremental`) and `apply`. Without `apply` it answers a
`BackupSetTwin` plan and writes nothing: `carries` (the source, the schedule,
a retention override, the workflow hooks), `cannot_carry` (`include`,
`completion`, `validation` and `local_path`, which the incremental engine
refuses, and one `overrides` line saying an assurance or encryption override
is not copied, plus a `delete_from_source` line when the old set is not
read-only: it keeps deleting from the tree the twin reads, and the twin never
deletes),
`first_run` and `artifacts_staying`. With `apply: true` it creates the set,
enabled, and answers the same object with `applied: true` and the set in
`created`. The artifact set's configuration entry and its journal rows are not
touched. The refusals are `BACKUP_SET_NOT_FOUND`, `INVALID_REQUEST` (no domain,
an undeclared one, a name that is already a set, a set that is already
incremental), `INCREMENTAL_ENGINE_DISABLED` and
`BACKUP_SET_TWIN_SOURCE_NOT_WALKABLE`, a 409 whose message is the capability
sentence and the advice (mount the tree, or keep the artifact engine). It sits
outside the destructive gate because it adds a set and removes nothing.

## Recorded decision: recovery is a mint and a stream, and the stream is the first byte-range response in `/api/v1`

EPIC Q (#976) adds two routes, and the second one is different from every other route in this document: it does not answer JSON.

`POST /backups/{source}/{set}/{name}/recovery` mints a grant. `GET /recoveries/{grant}` redeems it. I did not make recovery a seventh `POST /operations` action because that route sits behind `requireDestructiveGate`, the only gate this repository ships never passes, and a recovery submitted there would be refused on every deployment it can build. A recovery reads. It deletes and overwrites nothing, so the mint carries `requireCSRF` and not the gate, which is the tier `retryFailedIngestion` already uses for an action with no effect on backup data.

There is no role on `AuthContext`, so every authenticated caller can recover every backup. I wrote that down instead of hiding it, and the answer is audit: the grant is bound to the session that minted it (actor plus the session's lapse), single-use, short-lived, and gone when that session ends. Every mint and every served range writes one row to the action log naming the actor, the backup, the copy, the target and how it went, and a refusal or a failed range writes a row saying so. The generic action recorder skips a request whose handler wrote its own row, so one mint is one row...

### What the stream promises

- **A download is streamed from the retained copy, never staged, and refused before its first byte when it cannot complete.** Redeeming re-plans from the journal, then runs a pre-flight: the copy exists and is a regular file or a stat-able object, its size is the recorded size, its medium is readable now (not archive-class and unrestored, and a destination's own checksum, where it can attest one, does not contradict ours), and a verifying read of the whole copy matched the recorded SHA-256 and left a digest for every 4 MiB chunk. A failure there is an error response with its own code (`RECOVERY_NOT_READABLE`, `RECOVERY_LOCAL_COPY_CORRUPT`, `RECOVERY_REMOTE_COPY_CORRUPT`, and the others below) and no `200`. The first chunk a request will send is verified before the status line as well. The verifying read is made once per artifact and kept (digests only, 32 bytes per chunk), so a second download or a resume does not repeat it; for a billed remote copy the first download therefore reads the copy twice, once to prepare and once to send.
- **What the pre-flight does not prove.** That the copy is still intact when the last chunk is read, that the client stays connected, or that a remote provider keeps answering. Every chunk is checked against its digest before any of it is sent, so bytes that rot after the preparation stop the stream at the first bad chunk: what already went out was good, and the bad chunk never does.
- **A truncated body is never a clean end.** `Content-Length` is always set. If the copy fails verification mid-stream the server aborts the connection (HTTP/1) or resets the stream (HTTP/2) short of that length, so a client sees an incomplete body. When a request reads the whole artifact in order the whole-content SHA-256 is also computed on the way and compared before the last chunk is released. The end of a download is recorded in the action log as `recovery verified`, with the digest it matched, only when the ranges served add up to the whole artifact.
- **Resume.** `ETag` is a strong validator derived from the artifact id and the recorded SHA-256, the same for every grant, copy and server process. `Range` with `If-Range: <ETag>` resumes a download, under the same grant or a new one after a crash or a sign-in, and returns the same bytes the first attempt would have. A stale `If-Range` gets the whole artifact. `Repr-Digest: sha-256=:<base64>:` carries the recorded digest of the whole artifact (also on a `206`), so a client can compare the digest of what it saved.
- **`200` or `206`, `application/octet-stream`, `Content-Disposition: attachment`, `X-Content-Type-Options: nosniff`, `Cache-Control: no-store`, `Accept-Ranges: bytes`.** The file name is the backup's own, escaped, and cannot add a header.
- **One range per request.** Several in one are `416`, because an audit row names a range and a multipart answer has none. A client that wants resumability asks for the next range with the same link while the grant is open.
- **The grant is spent** when every byte has been served (the ranges served so far, in any order and however they overlap, cover the whole copy; a tail range alone does not), when a request fails (a client that went away at 50% counts), when the client stops coming back inside the grant's lifetime (a timer in the serving process lets the download go, with no later request needed), or when the session ends (a logout, a password rotation or reset, or the session's own lapse). After that the same link is `410 RECOVERY_GRANT_USED`.
- **A staging or storage target answers `200` JSON** (`RecoveryResult`) on the first request and streams nothing.
- **The memory it needs is one chunk** (4 MiB), whatever the artifact's size, and a download uses no staging disk at all. (`RECOVERY_BELOW_RESERVE` and `RECOVERY_NO_SPACE` still apply to the staging and storage targets, which do stage.) `docs/perf/epic-q-recovery.md` has the measured peak resident set size for a 4 GiB artifact in both processes.

### Several backups, or a whole set, to one destination: `POST /recoveries` (#1106, #1107)

`POST /recoveries` recovers a list of backups (`artifacts`) or every restore point of a set (`set`, optionally `newest_only` or `since`) to one `staging` or `storage` target, as one operation. It is the same recovery as the mint and redeem above, done file by file by the same service code, so every refusal and budget above applies to each file. It carries `requireCSRF` and not the destructive gate, for the same reason the mint does, and it is not a `POST /operations` action.

- **`preflight: true` answers `200` JSON** with the plan: every row with its status (`ready`, `needs_thaw`, `quarantined`, `unrecoverable`, `skipped`), the totals, the cost (`chargeable_count`, `chargeable_bytes`), the staging disk's `free_bytes` and `reserve_bytes`. When the run itself would be refused (the cost is not acknowledged, the files do not fit) the plan carries a `refusal` with the code and the sentence, which has the numbers in it, so a page can draw both.
- **Without it, a refusal before the run is an ordinary error response** (`409 RECOVERY_COST_NOT_ACKNOWLEDGED`, `507 RECOVERY_NO_SPACE`, `400 RECOVERY_TARGET_INVALID`, `409 RECOVERY_USE_SNAPSHOT_RESTORE`) and nothing was read. A run answers `200 application/x-ndjson`: a `plan` line once the pre-flight passed, a `start` and an `item` line per file with `done_bytes` and `total_bytes`, and a `result` line last (`cancelled: true` when it was cancelled). Closing the connection cancels the run; the file being read is discarded and the manifest still records what was done.
- **`download` is not a target.** Many files do not fit one browser download without an archive the host would have to build and keep. The refusal says where a set can go.
- **The manifest** (`recovery-manifest.json`, beside the files, or at the key beside the objects) lists every row of the request with its status, size and SHA-256, and is built from the same rows as the `result` line.
- **The UI host proxies the exact path `/api/v1/recoveries` on the same rolling-deadline proxy as the grant prefix.** A subtree pattern alone would answer the POST with a redirect, which turns it into a GET.

### What it costs, and what refuses

Recovery runs inside written budgets (`core/internal/recovery/budget`, #983), and every one is a refusal at the moment of spend:

- **`409 RECOVERY_COPY_ENCRYPTED`** when the only copy that could be read is encrypted. Recovery does not decrypt: the message names the key, the object and the `retnd encryption decrypt` command, and nothing is read, billed or marked damaged. A plaintext copy of the backup is used instead when there is one.
- **`429` with `Retry-After`** when a budget is full. `RECOVERY_READS_BUSY` (this host already runs its ceiling of full reads of retained copies), `RECOVERY_DESTINATION_BUSY` (the same, against that one destination) and `RECOVERY_DOWNLOADS_BUSY` (the process already streams its ceiling of downloads). Nothing was read, nothing was billed, and the grant is not spent: ask again with the same link.
- **`507`** for `RECOVERY_BELOW_RESERVE`, when staging the copy would take the staging filesystem under its free-space reserve, and `RECOVERY_NO_SPACE` when it filled anyway.
- Two operators asking for the same copy at the same moment share one read: a staged recovery shares the staging read, and a download shares the preparation read that builds its chunk index. Each is handed their own file or stream and writes their own audit row. The preparation read takes a read slot for its duration; the streaming after it takes none, because it is paced by the client and can take hours. It is bounded by the download-stream ceiling instead, which the first request takes and the grant keeps until it is spent.
- The limits are properties of the host, not of a backup set. A platform adjusts them for every set at once through `capabilities.HostLimits`.

The UI host (`retnd-ui`) is the front door in the two-container topology, so a download goes through its reverse proxy. That proxy bounds the wait for the engine's first response byte at five seconds and its server bounds a whole response at thirty, both right for JSON and both fatal to a download whose first request has to make the preparation read of the whole copy before the first byte. `/api/v1/recoveries/` gets its own proxy with no header bound and a write deadline that rolls with the client accepting bytes. A different gateway in front of that one needs the same treatment: a read timeout longer than the time to read the copy, and no response buffering.

## Recorded decision: retiring a FAILED backup is a preview and an action, and the backups list always carries a cursor (#1528)

`GET /backups/{source}/{set}/{name}/retire` (`previewRetirement`) and `POST` on the same path
(`retireArtifact`) are the second way out of FAILED, for a backup whose source object is gone. I made
the preview a route of its own rather than a `dry_run` field on the action for two reasons: the retire
dialog has to show whether the source is still there and which backup would replace it before anybody
clicks, without computing either in the browser, and an agent should be able to read that at read
scope without a person being asked to confirm a question. Both answer with the same refusal codes
(`ARTIFACT_NOT_FAILED`, `RETIRE_OWN_COPY_AT_FINAL_NAME`, `RETIRE_SOURCE_PRESENT`,
`RETIRE_SOURCE_UNCONFIRMED`, `RETIRE_NO_SUCCESSOR`, `RETIRE_SUCCESSOR_INVALID`): the action as a 409, the
preview inside `refusal`, with the acknowledgement that overrides it (`accept_source_present`,
`no_successor`) or nothing. Every sentence in the preview is the engine's. An agent's approved request
carrying either acknowledgement is refused with `AGENT_RETIRE_ACK_REFUSED` (403), and the proposer
refuses it before a person is asked.

The action carries CSRF and no destructive gate. It deletes no backup copy and touches nothing on the
source; the one file it removes is the leftover `.partial` a failed transfer left.

#1594 added a third acknowledgement, `accept_unverified_copy`, for a FAILED backup whose own copy sits
at its final name once its source is confirmed gone: without it the preview and the action answer
`RETIRE_OWN_COPY_AT_FINAL_NAME` with `overridable_with: accept_unverified_copy`, and with it the copy is
checked, a copy that verifies is still refused (with nothing that overrides it, because retry keeps it)
and one that doesn't is retired with the file left in place. The preview without it never reads the
file. `POST /backups/{source}/{set}/{name}/retry` gained `RETRY_OWN_COPY_UNVERIFIED` (409) for the same
shape when the copy doesn't verify: there is nothing to fetch and nothing it may keep, so it refuses
rather than sending the row round a retry that can only fail. An agent may not send
`accept_unverified_copy` either.

`RETRY_OWN_COPY_MISMATCH` (409, issue #1611) joins it on the same route for the other half of that shape:
the own copy at its final name, the source still there, and the copy not matching it. Retry refuses and
writes nothing, because the ordinary retry it used to fall through to can only meet the collision guard
on the copy again. The message names the way out (move the file aside, it is kept, then retry).

Issue #1639 makes that move something the operator can ask the engine for. The retry body takes
`move_copy_aside`, and the `RETRY_OWN_COPY_MISMATCH` refusal now carries `error.overridable_with:
move_copy_aside`, the same shape the retirement preview's refusal uses. The retry route's 409 is `RetryRefusedResponse`
now, which is `ErrorResponse` with that one optional field; every other refusal leaves it out. With the acknowledgement, and only where the answer would
otherwise be `RETRY_OWN_COPY_MISMATCH`, the engine renames the copy and its sidecar into `.aside/`
inside the set's own local directory, with a UTC timestamp added to each name, writes an
`own_copy_moved_aside` warn event naming where it went, and takes the ordinary retry. A source that is
gone (`RETRY_OWN_COPY_UNVERIFIED`) and a retry that couldn't compare the copy with the source move
nothing, and a rename that fails puts back whatever it had moved and returns the error. An agent's
approved request carrying the acknowledgement is refused with `AGENT_RETIRE_ACK_REFUSED` (403), and the
proposer refuses it before a person is asked. `GET /backup-sets/{source}/{set}/aside` lists what is
aside (an agent may read it), and `DELETE /backup-sets/{source}/{set}/aside/{name}` removes one file
behind the destructive gate, with `ASIDE_FILE_NOT_FOUND` (404) for a name that isn't there. No agent tool
reaches the removal, and nothing sweeps the directory on its own.

`ListArtifactsResponse` gained `next_cursor`, required and nullable, and `GET /backups` gained `state`,
`limit` and `before` (`GET /quarantine` gained `setId`, `limit` and `before`). Without `limit` the answer
and its order are what they were, and `next_cursor` is null. I made it always present because the MCP
server pages an answer over its size cap only when the body carries the key, and a list that only
grew the key on a full page could never be asked for its first smaller page. A client that rejects
unknown fields sees one new field; nothing it already reads changed.

`BackupSetHealth.retired_count` is required: RETIRED never counts in `failures` and never forces
FAILING, and this count is what keeps it visible.

## Recorded decision: retained-copy encryption is fourteen operations, one write-only field and one route that returns key material (#993)

EPIC N adds the `encryption` surface, all of it additive: nothing existing
changes shape, and every new field on a request is optional.

| Operation | Route |
|---|---|
| `getEncryptionPolicy`, `patchEncryptionPolicy`, `resetEncryptionPolicy` | `GET`, `PATCH /encryption/policy`, `POST /encryption/policy/reset` |
| `setBackupSetEncryption`, `clearBackupSetEncryption` | `PUT`, `DELETE /backup-sets/{source}/{set}/encryption` |
| `listEncryptionKeys`, `createEncryptionKey`, `rotateEncryptionKey`, `retireEncryptionKey` | `GET`, `POST /encryption/keys`, `POST .../keys/rotate`, `POST .../keys/{id}/retire` |
| `exportRecoveryBundle`, `confirmRecoveryBundle` | `POST /encryption/keys/{id}/export`, `POST .../keys/{id}/confirm` |
| `testEncryptionProvider` | `POST /encryption/providers/test` |
| `listEncryptionCopies` | `GET /encryption/copies?artifact=` |
| `startDecryptVerify` | `POST /encryption/verify` (answers `ScrubStarted`; cancel is the existing `POST /assurance/operations/{op}/cancel`) |
| `planEncryptExisting`, `startEncryptExisting` | `GET`, `POST /encryption/encrypt-existing` (the dry run answers `EncryptExistingPlan`; the run answers `ScrubStarted` and is stopped by the same assurance cancel) |
| `planReencrypt`, `startReencrypt` | `GET`, `POST /encryption/reencrypt?suite=&key=&deprecated=&destination=&from_local=` (exactly one selector; `from_local` writes artifacts that still have a local copy from that copy; the dry run answers `ReencryptPlan` grouped by suite and key, with each candidate's `path` and the bytes per medium; the run answers `ScrubStarted` and is stopped by the same assurance cancel) |

Five error codes arrive with them: `ENCRYPTION_KEY_NOT_FOUND`,
`ENCRYPTION_KEY_IN_USE` (the message names the copies), `ENCRYPTION_KEY_STATE`,
`ENCRYPTION_KEY_UNRESOLVABLE` and `ENCRYPTION_UNAVAILABLE`.

### The external key lifecycle adds one route and a few fields (EPIC V, #1512)

All of it is additive. `POST /encryption/keys/{id}/supersede` (`supersedeEncryptionKey`) takes an
external key out of service: nothing new is written under it and its copies keep opening, and it is
refused while the deployment's or any set's key provider still yields the key and for a managed key.
`PATCH /encryption/policy` and `PUT /backup-sets/{source}/{set}/encryption` gain `keep_previous`, and the
policy patch gains `forget_previous {index, source}`, refused while the reference still opens ACTIVE
copies. The policy read lists `previous_external_keys` as descriptions of where a key is, never as a
reference that could be parsed back. `EncryptionKeyStatus` gains `provider`, `checked_at`, and the
`resolvability` value `not_checked`, which a key list answers for an external key that no operation has
resolved yet, because the list runs no command. The re-encryption dry run states the bytes per
medium and the copies with no recorded size.
`POST /encryption/policy/reset` (optional body `{give_up_keys}`) is refused with `ENCRYPTION_KEY_IN_USE`
in the same case for a kept reference or the current external provider, and a `forget_previous` that
names a reference which does not resolve is refused while ACTIVE copies record a key that no reference
still yielding a key opens, superseded or not. `give_up_keys`, on either, names the keys whose copies
the caller gives up for good; the refusal names them. Both are refused with `OPERATION_ALREADY_RUNNING` while a backup cycle holds the run lock, in this
process or in a one-shot run that holds the copies lock beside the journal. The dry run names a copy in a disabled set, in a set no longer in the
configuration, or in a backup that is not COMPLETE, as refused with `set_disabled`, `set_not_configured`
or `backup_not_complete` and the reason, and a run does not touch it.

### A kopia set says it is satisfied by the repository

`EncryptionSetPolicy.satisfied_by` is `"repository"` for a set on the `kopia` engine and absent
for every other set (an additive field). That set's repository is always encrypted by kopia under
the repository passphrase, so `required` on it layers nothing and no managed key is consulted
(ADR 0028 decision 4).

### The key-reference field is write-only

A request declares an external key as `{file | env | command}`
(`EncryptionKeyReference`). Nothing answers with that shape. A response says
`{kind, source}` (`EncryptionKeyProviderState`), where `source` is the
reference's own description: a path, a variable name, or an executable without
its arguments. The reference type has no `UnmarshalJSON`
(`core/internal/secretref`), so a description read back from a response cannot
re-declare a key. No key id appears in any metric label.

### The one route that returns key material, and the open question

`exportRecoveryBundle` answers with a `RecoveryBundle`, the single shape that
carries managed key material. It is the browser's "Download bundle" and the
terminal's `encryption key export --out FILE`. It is gated like a validator
upload (the destructive gate and, where the gate opens for local accounts, the
password), answers `Cache-Control: no-store` as an attachment, and is never
rendered.

**Open decision, not settled here:** whether the API should return the bundle at
all. The browser keeps the download for now. If the answer is no, the route is
removed, the browser's export becomes an instruction to run the echoed command,
and nothing else in this surface depends on it.

### Fields the Backups list and the key card read (additive)

`Placement` (so `GET /backups` and the artifact detail) gains `encrypted`,
`encryption_key_id` and `encryption_key_resolvable`, all absent for a plaintext
copy. `EncryptionCopy` gains `stored_digest` (the ciphertext bytes) and
`plaintext_digest` (`artifacts.local_hash`), two different values by
construction. `EncryptionKeyStatus` gains `copies_recording` (ACTIVE copies
that record the key) and `bundle_exported_at` (absent if never exported).

`Placement` also gains `encryption_suite` (#1318): the suite the copy's record
names, which is its format id read back, never the policy's current suite.
Absent for a plaintext copy and from an older server, so the Encrypted chip
draws no id rather than a guessed one.

### Progress stages for an encrypted copy

`OperationProgress.stage` and `LiveActivitySet.stage` gain `encrypting` and
`decrypt-verifying`, appended after the original five, so a client that handled the
five still handles them as before and treats the new two as it treats any stage it
does not draw. They carry the existing `bytes_transferred` and `bytes_total` (a
non-zero total only when it is known, `bytes_per_second` absent). A decrypt-verify
started with `POST /encryption/verify` still rides the scrub operation and reports
`bytes_read` in its result; its durable record names no stage.

### Not decided here

External key provider support goes beyond the `file | env | command` reference and
is not extended by this surface; it can be added later without breaking it.

## Recorded decision: agent routes, and the bearer rule (EPIC U, #1343)

EPIC U adds a first principal that is not a person, and with it the routes below and one rule about
who may present what. The decision record is [ADR 0034](../adr/0034-an-agent-is-a-scoped-client-of-the-api.md);
this section is what a client of `/api/v1` needs to know.

### The routes

| Route | Who may call it |
|---|---|
| `GET /agent/tokens`, `POST /agent/tokens`, `POST /agent/tokens/{id}/revoke` | a signed-in session only. `/agent/tokens` is on the deny list below, so no bearer token, of any scope, mints, lists or revokes a token |
| `GET /agent/tools` | the catalogue: every tool with its scope and its static description, and every refused route with its reason |
| `GET /agent/audit` | the audit, one row per call an agent made, paged by cursor |
| `GET /agent/confirmations`, `POST /agent/confirmations/{id}/approve`, `POST /agent/confirmations/{id}/deny` | the operator's side of a confirmation. Approve needs a step-up (the password again) and takes no request body of its own: a body supplied at approval is refused |
| `POST /agent/mcp`, `GET /agent/mcp`, `DELETE /agent/mcp` | the MCP endpoint, bearer only: a cookie session is refused. Answers `AGENT_HTTP_TRANSPORT_OFF` until `agents.http_transport: on` |

A token is returned once, by `POST /agent/tokens`, in a field that exists on that response and no
other. Every other route that mentions a token (the list, the revoke, the audit, the confirmations)
carries its id and its eight-character prefix and never the token or its hash.

### The bearer rule

- A bearer is an agent token only if it carries the `rat_` prefix. Any other `Authorization`
  header, `Bearer` or not, is not ours and is ignored, so a front proxy's own header is left alone.
- A deployment with no token store at all (the first-run router, a backend that keeps no journal)
  has nothing to check a `rat_` bearer against and ignores it, except on the denied routes below,
  which refuse it. A deployment with a store and no tokens refuses a `rat_` bearer
  `401 AGENT_TOKEN_INVALID`, the same as any unknown one.
- A valid agent token authenticates as the principal `agent:<name>`, which is what every `Actor`
  field records. An unknown, expired or revoked token is `401 AGENT_TOKEN_INVALID` before any
  handler runs, and the refusal is audited. A token is looked up on every request, so a revocation
  takes effect on the next one. A request that presents a bearer is never also given the benefit of
  a cookie.
- `requireCSRF` passes a bearer principal without cookies, and nobody else: CSRF defends a
  credential the browser sends by itself, and a header is not one. A cookie session keeps the pair.
- The denied routes refuse a bearer `403 AGENT_ROUTE_DENIED` whatever its scope, and the check
  comes before the token is looked up. The list is `core/agenttools/denied.go`, and `GET
  /agent/tools` returns every entry with its reason as a refusal row. By family: `/auth/*`,
  `/system/first-run/*`, `/recoveries/*` and `POST` of a backup's `/recovery`; the token, audit and
  confirmation routes (`/agent/tokens/*`, `/agent/audit/*`, `GET /agent/confirmations`, `POST
  /agent/confirmations/*`); key custody (`/encryption/keys/*`, `/encryption/providers/*`);
  storage credentials and SSH (`/storage-credentials/*`, `/storage-mediums/preflight`, a medium's
  `preflight` and `configuration/*`, `/ssh-keys/*`, `/ssh/*`); workflow secrets, step logs and
  validator scripts; and the changes nobody confirms their way into (create or delete a backup set
  or a medium, a catalog rebuild, a retention apply, a quarantine reinstate).
- Below that, a bearer reaches only what the catalogue offers, the floor. A safe request must hit
  the route a read tool sits on (matched on the router's own pattern, so a deeper route that shares
  a prefix is not offered), the state of a confirmation the token proposed, or the MCP endpoint;
  anything else is `403 AGENT_ROUTE_DENIED`, though it is only a read. A change is never made
  directly: a `read` token that tries is `403 AGENT_SCOPE_INSUFFICIENT`; an `operate` or
  `configure` token on a route and action the catalogue has a tool over is told a person has to
  confirm it (`409 AGENT_CONFIRMATION_REQUIRED`), and the change is a pending confirmation until
  one does; any other change is `403 AGENT_ROUTE_DENIED` and creates nothing.
- A token over `agents.rate_limit_per_minute` is refused `AGENT_RATE_LIMITED`, with the wait. The
  MCP frames that are not tool calls (initialize, tools/list, ping, notifications) count too.
- Every call a token makes is audited before it is dispatched. While the audit cannot be written
  (the writer stayed full for five seconds, or the journal is refusing writes) the call is refused
  `503 AGENT_AUDIT_UNAVAILABLE` and nothing runs, and that includes a raw bearer call that names no
  tool. The next write that lands clears it.

### The codes, which are compatibility surfaces

`AGENT_TOKEN_INVALID`, `AGENT_TOKEN_NOT_FOUND` (404, a revoke of an id that is not there),
`AGENT_SCOPE_INSUFFICIENT`, `AGENT_ROUTE_DENIED`, `AGENT_RATE_LIMITED`,
`AGENT_HTTP_TRANSPORT_OFF`, `AGENT_AUDIT_UNAVAILABLE` (503), `AGENT_CONFIRMATION_REQUIRED`,
`AGENT_CONFIRMATION_NOT_FOUND` (404), `AGENT_CONFIRMATION_EXPIRED` (409),
`AGENT_CONFIRMATION_DECIDED` (409, already approved or denied), `AGENT_CONFIRMATION_TOKEN_ENDED`
(409, the proposing token was revoked or expired before the decision),
`AGENT_CONFIRMATION_LIMIT` (429) and `AGENT_CONFIRMATION_BODY_SUBSTITUTED`. Like the scope words
(`read`, `operate`, `configure`), the tool names and the `agent_action` event, they are never
renamed and never removed while a token or an audit row records them. A tool result carries the
API's own `code`, `message` and correlation id, and an `exit_code` that equals what `retnd` exits
with for the same call. One code exists only in a tool result and never on the wire:
`AGENT_UNEXPECTED_ANSWER`, for a proposed change the engine answered as if it had run, which
nothing here asked a person to approve; the result says to treat it as not confirmed and to tell an
operator.

## Recorded decision: the observability block is three operations, and `/metrics` is outside the contract (EPIC O, #899)

`GET` and `PATCH /settings/observability` read and write the deployment-wide `observability:` block, resolved, and `POST /settings/observability/scrape-token` mints the Prometheus scrape credential. They sit under `/settings` for the reason `/settings/workflow` and `/settings/assurance` do. Every setting is global: none is a property of a backup set, so there is no per-set twin.

- **None of the three is an agent tool.** The two settings routes are named refusals in `core/agenttools`, and the mint is on the deny list, so a bearer token of any scope is refused `AGENT_ROUTE_DENIED` there.
- **The mint returns the credential once**, in `MintedScrapeToken.token`, with `Cache-Control: no-store`, and over plain HTTP from another machine it needs the same acknowledgement an agent-token mint does (`INSECURE_TRANSPORT_ACK_REQUIRED`). The deployment keeps a SHA-256 digest and an eight-character prefix in a file of its own, and `GET` reports only whether a credential exists, that prefix and when it was minted. Minting again replaces the credential at once.
- **The webhook URL is not in this contract at all**, in either direction, because a chat webhook URL is a credential. It is kept by reference (`observability.alerts.webhook.url_ref`: a file, an environment variable or a command) in `config.yaml`, which no route writes; a read carries only `url_set` and `url_status` (`unknown` until the first read, then `ok`, `unresolvable` or `invalid`), never the URL, its host or where it is kept. The `PATCH` sets the delivery, the format, `allow_insecure_http` and the two intervals.
- **A wrong method on `/metrics` after a good credential is `405`** with `Allow: GET`, and counted as `reason="method"`.
- **`GET /metrics` is not in this contract.** It is registered on the engine's root router beside `/health/live` and `/health/ready`, outside `/api/v1`, and answers in the exposition text format rather than JSON. Disabled it is `404`; enabled it needs `Authorization: Bearer <scrape token>` or HTTP basic with the token as the password (the username is ignored): no credential or a wrong one is `401` with an empty body, an address refused ten times in a minute is `429` with `Retry-After`, and every answer carries `Cache-Control: no-store`. An agent `rat_` token does not open it and the scrape token opens nothing under `/api/v1`. It is not forwarded through `web-ui`.

## Migration record: what was removed and what replaced it

| removed | replaced by |
|---|---|
| the literal `API_ERROR_CODES` array in `ui/shared/src/api/contracts.ts` | a re-export of the generated array, which the contract's `ApiErrorCode` enum defines |
| `ApiErrorCode` declared in `contracts.ts` | the generated type, re-exported from the same place so no import moved |
| `WireCreatedBackupSet`, `WireBackupSet`, `WireListBackupSetsResponse`, `WireRetentionVerdict`, `WireRetentionPlan`, `WireRetentionTier`, `WireSettings` in `client.ts` | the generated `Wire*` interfaces, imported from `generated/contract` |

Nothing else in `ui/shared` changed. The `wireX`/`fromWireX` translation
convention established in Phase 3 stays exactly as it was: the generated types
describe the wire, and those helpers still map the wire onto the camelCase
domain types the rest of the app speaks. What changed is only where the wire
half comes from.

`apps/common/webhost/handlers_system.go` gained one field,
`capabilities_response.platform`, because the capability shape #166 documents
reports which platform the capabilities belong to. It is additive, and it is
explicitly not something to branch on: the UI-side check above fails on a
platform-name conditional in `ui/shared`.

## Recorded, deliberately not fixed here

#166 says an endpoint whose shape is genuinely wrong gets recorded rather than
redesigned in this issue. Three things qualify.

1. **`httpApi` calls fourteen paths the runtime does not serve.** `getVersion()`
   requests `/api/v1/version` while the runtime serves `/api/v1/system/version`,
   so the shared UI's version banner cannot ever have worked against a real
   server; `getHealth`, `listOperations`, `listActivity`, `listQuarantine`,
   `listArtifacts`, `getArtifact`, `runSet`, `setEnabled`,
   `testConnection(id)`, `revalidate`, `retryIngestion`, `scanCatalog` and
   `rebuildCatalog` are the same story. Every one of them works today only
   against `mock.ts`. They are pinned exactly in
   `UNIMPLEMENTED_CLIENT_PATHS`, so the list can only shrink and a *new*
   unbacked path fails CI on the commit that adds it (which holds only
   because the same file now asserts its call list covers `httpApi`, see
   above).

2. **Two error envelopes.** `apps/common/webhost` returns
   `{"error":{"code","message"}}` with the correlation id in a header;
   `apps/common/auth/local` returns `{"code","message","correlationId"}` flat.
   The contract records both (`ErrorResponse` and `AuthErrorResponse`) rather
   than pretending there is one. Unifying them changes what every existing
   client parses, which is a breaking change and belongs in its own issue.

3. **Two JSON naming conventions.** The `/auth` schemas are camelCase
   (`currentPassword`); everything else is snake_case. Same reasoning: recorded
   in the contract as it is, not silently normalised.

The capability response is also flat (`platform` and the five booleans as
siblings) rather than nesting the booleans under a `capabilities` key the way
#166's illustrative JSON does. Nesting would break every existing reader for no
gain the contract needs, and #166 forbids reshaping endpoints beyond what the
contract requires.
