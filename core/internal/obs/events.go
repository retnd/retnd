package obs

import (
	"context"
	"github.com/retnd/retnd/core/cliecho"
	"log/slog"
	"sort"
	"strings"
	"time"
)

// This file is the FR-23 event catalog: one constant and one method per
// bullet FR-23 lists (docs/EPIC.md), plus a couple of split-outs where a
// single bullet names two distinct moments (cycle start and cycle end are
// one FR-23 line but two log lines).
//
// # Why every event has a named constant
//
// A log line is only structured if the thing reading it can rely on the
// event field's value staying put. If "lifecycle_transition" quietly became
// "lifecycle-transition" or "transition" in a later refactor because nobody
// thought of it as an API, every dashboard, alert rule and jq filter built
// against the old value breaks silently, with no compiler and no test to
// catch it. Declaring each one as an exported constant does two things: it
// gives grep a single definition site to point at, and it lets this
// package's own tests assert the literal string, so a rename shows up as a
// failing test instead of a quiet contract break for whoever is parsing
// these lines downstream. Treat these strings exactly as you would a
// database column name or a wire-protocol field: renaming one is a breaking
// change, not a cleanup.
//
// # Why a method per event instead of one generic call
//
// Event (logger.go) is the general fallback and would technically suffice
// for all of these. The methods below exist anyway because each FR-23 item
// has a specific, known shape (a lifecycle transition always has a from and
// a to, a retry always has an attempt count), and encoding that as a
// typed parameter list catches a caller passing the wrong thing at compile
// time, whereas Event's attrs ...slog.Attr would accept anything and typo
// its way into production silently. The methods are thin on purpose: each
// one is a couple of lines translating typed parameters into the
// corresponding attrs, so the actual logging behaviour (level selection,
// the event constant, nil-safety) still lives in exactly one place, emit.
//
// # Field naming
//
// Fields reuse the vocabulary internal/state and internal/model already
// settled on (artifact, backup_set, bytes_transferred, checksummed, ...)
// rather than inventing parallel names, so a reader who already knows this
// codebase's domain vocabulary does not have to learn a second one just for
// the logs.
//
// # Which of these state an outcome, and which do not
//
// Every event below that reports a COMPLETION states how it went, as an
// Result (action.go) rather than as something a client works out from
// the absence of an error field. That is most of this list: a cycle end,
// a discovery pass, a transfer, a validation, a commit, a remote delete,
// a reconciliation, a retention verdict, a retention hold, a retry, an
// alert delivered, and Error, which is the completion of whatever its op
// names.
//
// Four kinds state nothing, or state only half, and the absence is the
// point rather than an oversight.
//
// Startup and RcloneVersion are announcements. Nothing was attempted, so
// there is no way it went.
//
// Hash is a measurement. A digest is neither good nor bad news; what is
// done with it later is.
//
// StaleBackup and DiskPressure report a CONDITION rather than an
// operation. Nothing ran, so nothing went any way: a filesystem crossing
// a threshold is a fact about the world this process noticed, and calling
// that a warning outcome would stretch the field from "how the thing I
// did turned out" to "how I feel about what I saw", which is the second
// vocabulary this one exists to avoid needing. Both are already emitted
// at a level that says how much attention they want, and that half was
// never the problem.
//
// LifecycleTransition states HALF an outcome, and it is the one worth
// saying out loud, because it is the event a reader most expects to find
// a whole one on.
//
// It states the failure. An artifact that ended an attempt in one of the
// three states this machine calls exceptional produced no backup, which
// is the manager failing at the one thing it is for, and no screen has to
// be consulted to know it. Its caller passes that in as a bool (see the
// method), so this package still does not know a state name. Until issue
// #625 the line arrived at info, which meant `activity --follow
// --severity error` answered "did a backup fail" with silence while the
// browser painted the very same line red off a list of state names it was
// keeping itself.
//
// It states nothing about the rest. An artifact reaching VERIFIED is good
// news, but WHICH resting states in the FR-10 machine deserve to READ as
// good news is a decision about a screen: ActivityStrip's own
// SETTLED_STATES set says so at length, differs from
// internal/retention's managed-complete set at both ends, and is
// registered as differing from it in that package's
// managedcompleteprose_test.go. Deciding that here would move a display
// decision into the engine's vocabulary, which is the thing
// service/activity.go correctly refuses to do. The transition carries
// from and to, which is the fact; what a log makes of them is the
// client's.
const (
	// EventStartup marks the process starting: binary version, commit and
	// the Go toolchain it was built with.
	EventStartup = "startup"

	// EventRcloneVersion records the embedded rclone version the running
	// process was built against.
	EventRcloneVersion = "rclone_version"

	// EventCycleStart marks the beginning of one discovery-through-retention
	// processing cycle (docs/EPIC.md's "run" / "daemon" loop).
	EventCycleStart = "cycle_start"

	// EventCycleEnd marks that same cycle's end, however it ended.
	EventCycleEnd = "cycle_end"

	// EventCycleOverran records a scheduled cycle that ran longer than the
	// poll_interval of the shortest-interval backup set it visited (#1822).
	EventCycleOverran = "cycle_overran"

	// EventDiscovery summarizes one discovery pass over a backup set's
	// remote (FR-8): how many candidates landed in each of
	// discovery.Result's buckets.
	EventDiscovery = "discovery"

	// EventLifecycleTransition records one artifact moving from one FR-10
	// state to another.
	EventLifecycleTransition = "lifecycle_transition"

	// EventTransferStats records what a completed transfer step (FR-11)
	// actually moved.
	EventTransferStats = "transfer_stats"

	// EventHash records a computed or compared content hash (FR-13,
	// FR-16). A hash is a fingerprint meant for exactly this kind of audit
	// trail, not sensitive material, so unlike a key path it belongs in
	// the clear here.
	EventHash = "hash"

	// EventValidation records the outcome of FR-13's optional
	// application-level validator.
	EventValidation = "validation"

	// EventCommit records FR-14's durable local commit: the .partial file
	// fsynced, renamed to its final name, and that rename's directory
	// entry fsynced.
	EventCommit = "commit"

	// EventRemoteDelete records FR-15/FR-16's explicit, manager-controlled
	// deletion of the remote source artifact.
	EventRemoteDelete = "remote_delete"

	// EventReconciliation records one FR-17 reconciliation decision:
	// SQLite, local disk and remote state compared, and what the
	// reconciler did about a mismatch.
	EventReconciliation = "reconciliation"

	// EventArtifactRetired records a FAILED artifact moving to RETIRED
	// (issue #1528), with who or what retired it, what the source looked
	// like and which artifact supersedes it. An automatic retirement is a
	// warn line, so `activity --severity warn` finds every one the engine
	// made by itself; an operator's is info.
	EventArtifactRetired = "artifact_retired"

	// EventArtifactUnretired records a RETIRED artifact going back into the
	// pipeline because the object its retirement called gone was listed
	// again (issue #1528).
	EventArtifactUnretired = "artifact_unretired"

	EventOwnCopyMovedAside = "own_copy_moved_aside"

	// EventRetention records one FR-18/FR-19 GFS retention verdict for a
	// single artifact.
	EventRetention = "retention"

	// EventRetentionHold records a whole backup set's retention pass
	// refusing to delete anything, because the restore point FR-19
	// reports as protected has no confirmed readable copy (FR-30, issue
	// #602). It is a condition to be reconciled, not a verdict, which is
	// why it is not an EventRetention line with a different decision on
	// it.
	EventRetentionHold = "retention_hold"

	EventSnapshotRetentionApply = "snapshot_retention_apply"

	EventSnapshotRestorePointUnfinished = "snapshot_restore_point_unfinished"

	EventSnapshotMemoryWarning = "snapshot_memory_warning"

	EventRepositoryMaintenance = "repository_maintenance"

	// EventRetry records one FR-22 bounded-backoff retry attempt.
	EventRetry = "retry"

	// EventStaleBackup records a backup set whose newest known-good
	// restore point has exceeded its configured stale_after threshold
	// (FR-8's Completion, FR-24's STALE backup-health state).
	EventStaleBackup = "stale_backup"

	// EventDiskPressure records the destination filesystem's capacity
	// crossing a configured warning or critical threshold (FR-21).
	EventDiskPressure = "disk_pressure"

	// EventAlert records one proactive alert actually delivered to an
	// operator (docs/EPIC-B-multi-nas.md §71's Work Package 3.5): a
	// stale backup, repeated failure, changed SSH host key or critical
	// storage pressure that internal/alert observed for the first time
	// and pushed through the configured notification mechanism. It is
	// deliberately one line per DELIVERY, not one per evaluation pass,
	// so the log answers "who was told what, and when" rather than
	// re-stating a still-unresolved condition on every poll.
	EventAlert = "alert"

	// EventAlertDestination records the alert destination changing between
	// readable and not (EPIC O, #901): a webhook URL reference that stopped
	// reading, or read and is not an acceptable URL, and the moment it reads
	// again. One line per CHANGE, never one per pass, for EventAlert's
	// reason: the feed has to answer "since when has nobody been told
	// anything", and a line per poll buries that answer. It carries the
	// state and the reason, never the URL.
	EventAlertDestination = "alert_destination"

	// EventAPIAction records one action somebody took through the
	// /api/v1 surface: what was asked, by whom, what came back, and the
	// `retnd` command that would have done the same thing
	// (issue #599).
	//
	// It is the one event in this catalog that is not emitted by the
	// cycle, and that is the gap it closes. Every step a cycle takes has
	// been on this list since FR-23, and nothing the Web UI did emitted
	// anything at all: a connection test returned a sentence to one
	// caller and vanished, a settings patch left no trace, a refusal
	// reached a dialog that closed. So an operator watching a button do
	// nothing could not tell "it refused" from "it failed" from "it was
	// never wired up", and none of those three left a line anywhere.
	//
	// One line per action, refusals included, which is the half that
	// matters: a refusal is the case where an operator has nothing else
	// to go on.
	EventAPIAction = "api_action"

	// EventAgentAction records one thing an agent did or was refused, or one
	// confirmation of an agent's change changing state (EPIC U, #1348; FR-97).
	//
	// It is not EventAPIAction with a different actor. That event is what a
	// request through /api/v1 did and has the route's command beside it; this
	// one is about a token and a tool, and is the line an operator reads to
	// answer "what is the agent doing". It is emitted for every mutating call,
	// every refusal and every confirmation state change, always with a Result,
	// and never for a read: the feed is bounded to 50,000 rows, reads are the
	// bulk of an agent's traffic, and they have their own table
	// (agent_audit) that is paged instead of trimmed.
	//
	// Confirmation states ride it as the state field: pending, approved,
	// denied, expired. The line carries backup_set when the call concerns a
	// set, so it lands on that set's strip.
	EventAgentAction = "agent_action"

	// EventSnapshotPhase records one incremental (EPIC K) snapshot run
	// moving from one durable phase to another: the snapshot engine's
	// half of what EventLifecycleTransition says about an artifact.
	//
	// It is a second event rather than a reuse of that one because the
	// two name different things and a reader routing on either must not
	// have to guess which it got: a lifecycle transition is about one
	// FILE and carries an artifact id, and this is about one PASS over a
	// whole source tree and carries a backup set, a run id and a phase
	// vocabulary of its own (internal/state's SnapshotPhase).
	EventSnapshotPhase = "snapshot_phase"

	// EventSnapshotStats records what one finished snapshot run
	// measured, and exists to keep four numbers apart that a single
	// "bytes" field would collapse: entries SCANNED, bytes READ off the
	// source, bytes WRITTEN to the repository, and bytes the repository
	// did not have to store again.
	//
	// EPIC K names that collapse as the thing never to do -- reporting a
	// 100 GB tree as 100 GB uploaded -- and a log line with one byte
	// count is the easiest place in the product to do it by accident.
	EventSnapshotStats = "snapshot_stats"

	// EventScrubPass records one finished scrub pass (EPIC Q, #978): how
	// many copies it selected, checked, passed and failed, how many it
	// skipped and why. It is ONE line per pass whatever the pass covered,
	// because the durable feed is append-only and cursor-paged and a line per
	// copy over a thousand due copies would be a volume decision made by
	// accident. Per-copy progress is live-only.
	EventScrubPass = "scrub_pass"

	// EventScrubStart records the start of a scrub an operator asked for
	// (Scrub now), carrying the operation id that request was answered
	// with as op_id. A scheduled pass has no operation and writes none.
	// With it a run is on the durable record from its first moment, so
	// "what is that scrub doing" has an answer before the pass line, and
	// for a pass that selects nothing (#1200).
	EventScrubStart = "scrub_start"

	// EventScrubFailure records one copy a scrub found wrong, or could not
	// check. It is the only per-copy line a pass writes, and it exists for
	// the copies an operator has to do something about.
	EventScrubFailure = "scrub_failure"

	// EventRecoveryTest records one finished recovery test (EPIC Q, #980):
	// the newest known good copy of a backup set recovered to isolated
	// staging, its bytes matched against the artifact's recorded digest, and
	// the operator's validator run against them.
	//
	// It names the validator by the id the operator gave it, never by a
	// path, and carries the digest gate's outcome and how the validator's
	// process ended as fields of their own, because a pass and a validator
	// that exited 0 are not the same claim. The validator's output is not on
	// this line at all: it is untrusted terminal input, and the sanitised
	// records a result carries are for the surfaces that render them.
	EventRecoveryTest = "recovery_test"

	// EventScrubUnknownObject records one object a destination holds at a key
	// the journal has no placement for (QC-04). It is a finding, not a
	// failure: no copy is wrong, and the scrub never touches the object.
	EventScrubUnknownObject = "scrub_unknown_object"

	// EventScrubUnlisted records a destination a scrub pass could not
	// enumerate, so a quiet unknown-object count is never read as a clean one.
	EventScrubUnlisted = "scrub_unlisted"

	// EventScrubBudgetShort records that assurance.scrub.read_budget_per_day
	// is smaller than what the sets owe at their scrub cadence, so some copies
	// will be read less often than the cadence promises.
	EventScrubBudgetShort = "scrub_budget_short"

	// EventWorkflowRunStart and EventWorkflowRunEnd bracket one EPIC L
	// workflow run: the five-stage lifecycle internal/workflowrun drives
	// around a backup set's backup (#811), whether or not that set
	// actually has hook scripts to run.
	//
	// Two events and one action id, exactly as cycle_start and cycle_end
	// are, and for the reason action.go's own doc gives: a run that
	// announced itself and never reported an outcome is the state an
	// operator most needs named, and it is only detectable when the two
	// halves are tied by something other than the habit of spelling one
	// _start and the other _end.
	//
	// The completion carries the THREE statuses separately -- the
	// backup's, the cleanup's and the workflow's -- because #810 and
	// #811 make them three independent facts and a reader that collapsed
	// them would lose the two combinations that matter most: a backup
	// that succeeded behind a cleanup that did not, and a backup that
	// never ran because a "before" hook refused.
	EventWorkflowRunStart = "workflow_run_start"
	EventWorkflowRunEnd   = "workflow_run_end"

	// EventWorkflowStepStart and EventWorkflowStepEnd bracket one hook
	// script inside such a run.
	//
	// They exist so that a workflow that is RUNNING is visible, rather
	// than a run being a single pair of lines around a silence that can
	// last as long as the step timeout allows. That silence is the whole
	// operator complaint EPIC L's observability bullet is about: a
	// database quiesce hook holding a backup window open looks identical,
	// from every surface, to a daemon that has hung.
	//
	// What they carry is the step's IDENTITY and its shape -- run, set,
	// step id, script name, scope, phase, target -- and never its output.
	// A hook's stdout is a durable, redacted, bounded, per-step log
	// (internal/workflow.StepLog) with a stream and a truncation marker
	// of its own; copying arbitrary script output into the event stream
	// would put unbounded, unstructured bytes into every log collector
	// and live feed in the deployment, from the one place in this product
	// that runs code somebody else wrote.
	EventWorkflowStepStart = "workflow_step_start"
	EventWorkflowStepEnd   = "workflow_step_end"

	// EventWorkflowBypassed records that a run's hook scripts were
	// deliberately skipped: L6's --skip-workflow-scripts (#813).
	//
	// Its own event rather than a field on the run's pair, and emitted at
	// LevelWarn, because the requirement is that a bypass is HIGHLY
	// VISIBLE and the failure mode it guards against is silence: a
	// deployment where somebody put the flag in a cron line months ago,
	// where the hooks are still configured, and where everybody still
	// believes a database is being quiesced before the nightly dump. A
	// boolean on an info-level line is exactly as invisible as that.
	//
	// It names the actor, because a bypass is a decision a person made
	// and an audit's first question is who. It names no credential and
	// no script: what was skipped is every hook the plan declared, and
	// the run row records each of them.
	EventWorkflowBypassed = "workflow_bypassed"

	// EventError is the catch-all for an error that does not already have
	// a more specific event above attached to it (for example, a failure
	// reading config, or an unexpected panic recovered at the top of a
	// cycle). Prefer attaching an error to the specific event it belongs
	// to (RemoteDelete, Retry, CycleEnd, ...) when one applies; reach for
	// this only when none does.
	EventError = "error"

	// EventActivityPruneDeferred says the activity feed's prune lost the
	// journal's connection to somebody else and will be tried again
	// (#1247). It is a warning and not an error: nothing failed that a
	// retry will not fix, and an alert keyed on "error" must not count it.
	EventActivityPruneDeferred = "activity_prune_deferred"

	// EventJournalSlowHold names a statement, cursor or transaction that
	// kept the journal's one connection past state.SlowHoldThreshold, and
	// how many callers waited behind it (#1247). It is what lets the next
	// "context deadline exceeded" be traced to whatever held the journal.
	EventJournalSlowHold = "journal_slow_hold"

	// The four key-custody events are EPIC N's (#990), FR-23 catalog
	// additions for the moments a managed encryption key's life changes.
	// Each carries the key id and, for an export, the bundle digest; none
	// can carry material, because the typed methods below take ids and
	// digests and nothing else.

	// EventKeyCreated records the first managed key being minted.
	EventKeyCreated = "key_created"

	// EventKeyRotated records a new active key superseding the previous
	// one. Copies already written stay on the superseded key.
	EventKeyRotated = "key_rotated"

	// EventKeyBundleExported records a disaster-recovery bundle being
	// written, with the digest a person later types back to confirm it.
	EventKeyBundleExported = "key_bundle_exported"

	// EventKeyBundleConfirmed records a person confirming they hold the
	// bundle, which is what clears health.Report.KeyCustody's degraded
	// state.
	EventKeyBundleConfirmed = "key_bundle_confirmed"

	// EventKeyRetired records a managed key leaving service (#992). It is
	// only ever written after the journal has agreed that no ACTIVE copy
	// records the key; a refusal is logged with ResultError and the
	// refusal's own text goes to the caller.
	EventKeyRetired = "key_retired"

	EventKeySuperseded = "key_superseded"

	// EventEncryptionDefaultSuiteChanged records the first cycle under a
	// build whose default encryption suite differs from the one this
	// deployment last ran under (EPIC T, #1314). It names both suite ids,
	// once per change. It rotates nothing: a deployment with an active key
	// keeps that key's suite (ADR 0033 D4).
	EventEncryptionDefaultSuiteChanged = "encryption_default_suite_changed"

	// The four stage events are EPIC N's (#992, FR-23 catalog additions) for
	// the moments an encrypted copy passes a stage. They are emitted ONCE per
	// copy per stage, on completion, with a Result, and never per chunk: the
	// activity feed is append-only and cursor-paged, so a row per 64 KiB
	// chunk of a multi-terabyte artifact would bury every other row in it.
	// Each names the copy by artifact and medium and nothing else about the
	// bytes; only the decrypt-verify also names the key id.

	// EventCopyEncrypting is the encrypting pass into staging finishing.
	EventCopyEncrypting = "copy_encrypting"

	// EventCopyUploadingEncrypted is the upload of the staged ciphertext
	// finishing.
	EventCopyUploadingEncrypted = "copy_uploading_encrypted"

	// EventCopyVerifyingStored is the stored bytes at the key having been
	// read back and measured (the stored-bytes digest and size).
	EventCopyVerifyingStored = "copy_verifying_stored"

	// EventCopyDecryptVerifying is the decrypt-verify of the plaintext
	// against the artifact's digest finishing.
	EventCopyDecryptVerifying = "copy_decrypt_verifying"
)

// Startup logs EventStartup: binaryVersion and commit are normally the
// values cmd/retnd's main.go already sets via -ldflags (default
// "dev" / "none" in a non-release build), and goVersion is typically
// runtime.Version(). None of these are secret; they exist to make "which
// build is this" answerable from a log line alone, without shelling into
// the host to run `retnd version`.
//
// log_schema is the version of the log line's field schema (FR-100,
// LogSchemaVersion). It lives here and in the shipped pipelines' schema
// stream label, and is deliberately not a field of every line. So the line
// is written whatever the floor is: at warn or error it would otherwise be
// the one line a deployment never sees, and with it the schema version.
func (l *Logger) Startup(ctx context.Context, binaryVersion, commit, goVersion string) {
	l.emitMarked(ctx, LevelInfo, mark{pastFloor: true}, EventStartup, cliecho.Binary+" starting",
		slog.String("version", binaryVersion),
		slog.String("commit", commit),
		slog.String("go_version", goVersion),
		slog.String("log_schema", LogSchemaVersion),
	)
}

// RcloneVersion logs EventRcloneVersion for the embedded rclone build the
// running process is using.
func (l *Logger) RcloneVersion(ctx context.Context, version string) {
	l.emit(ctx, LevelInfo, EventRcloneVersion, "embedded rclone version",
		slog.String("rclone_version", version),
	)
}

// CycleStart logs EventCycleStart. cycleID is the caller's own correlation
// id for this pass (for example a timestamp or a counter); this package
// does not mint one itself, since deciding what identifies a cycle is the
// caller's business, not this package's.
// The cycle id is also the ACTION id both lines carry, which is what
// pairs them by something other than the habit of spelling one event
// cycle_start and the other cycle_end (issue #625). Nothing else about
// either line changes, and no caller has to do anything: the two halves
// were already given the same cycle id, so the pairing was sitting there
// unused. What it buys is that a reader can now notice a cycle that
// announced itself and never reported an outcome, which is the state an
// operator most needs named and the one nothing could see.
func (l *Logger) CycleStart(ctx context.Context, cycleID string) {
	l.emitMarked(ctx, LevelInfo, mark{action: ActionCycle, actionID: cycleID}, EventCycleStart, "cycle starting",
		slog.String("cycle_id", cycleID),
	)
}

// CycleEnd logs EventCycleEnd for the cycle cycleID started. duration is
// the cycle's wall-clock length; err is the cycle's terminal error, if any
// (nil for a clean run). A non-nil err logs at LevelError rather than
// LevelInfo, since a cycle that ended in error is exactly the kind of line
// an operator's alerting should be able to key off of by level alone,
// without also having to know to check for an error field's presence.
func (l *Logger) CycleEnd(ctx context.Context, cycleID string, duration time.Duration, bytesRead map[string]int64, err error) {
	result := ResultSuccess
	msg := "cycle finished"
	attrs := []slog.Attr{
		slog.String("cycle_id", cycleID),
		slog.Duration("duration", duration),
	}
	if len(bytesRead) > 0 {
		ops := make([]string, 0, len(bytesRead))
		for op := range bytesRead {
			ops = append(ops, op)
		}
		sort.Strings(ops)
		perOp := make([]any, 0, len(ops))
		for _, op := range ops {
			perOp = append(perOp, slog.Int64(op, bytesRead[op]))
		}
		attrs = append(attrs, slog.Group("bytes_read", perOp...))
	}
	if err != nil {
		result = ResultError
		msg = "cycle finished with an error"
		attrs = append(attrs, slog.String("error", err.Error()))
	}
	l.emitMarked(ctx, result.Level(), mark{result: result, action: ActionCycle, actionID: cycleID}, EventCycleEnd, msg, attrs...)
}

// CycleOverran logs EventCycleOverran, once per cycle: duration is how long
// the cycle took and pollInterval is the shortest effective poll interval
// among the sets it visited.
func (l *Logger) CycleOverran(ctx context.Context, cycleID string, duration, pollInterval time.Duration) {
	l.emit(ctx, LevelWarn, EventCycleOverran, "cycle ran longer than its poll interval",
		slog.String("cycle_id", cycleID),
		slog.Duration("duration", duration),
		slog.Duration("poll_interval", pollInterval),
	)
}

// Discovery logs EventDiscovery: a summary of one discovery pass over
// backupSet, matching discovery.Result's own partition of what happened to
// each candidate the remote listing produced (discovered, alreadyKnown,
// pending, rejected, conflicts, errored are meant to be len() of that
// Result's Discovered, AlreadyKnown, Pending, Rejected, Conflicts and
// Errors fields respectively).
func (l *Logger) Discovery(ctx context.Context, backupSet string, discovered, alreadyKnown, pending, rejected, conflicts, errored int) {
	result := ResultInfo
	if errored > 0 {
		result = ResultWarn
	}
	l.emitMarked(ctx, result.Level(), mark{result: result}, EventDiscovery, "discovery pass complete",
		slog.String("backup_set", backupSet),
		slog.Int("discovered", discovered),
		slog.Int("already_known", alreadyKnown),
		slog.Int("pending", pending),
		slog.Int("rejected", rejected),
		slog.Int("conflicts", conflicts),
		slog.Int("errored", errored),
	)
}

// LifecycleTransition logs EventLifecycleTransition: artifact identifies
// the artifact that moved (its String() form, e.g. "source/set/name"), and
// from/to are the FR-10 state names it moved between (a State's own
// String() form, e.g. "DISCOVERED"). detail carries an optional
// human-readable note (empty is fine); it is never the place to put an
// error's raw text if that text might embed a path (see Retry and
// RemoteDelete below for how those handle an error argument instead of a
// free-text detail).
// failed says the artifact landed in one of the states the machine calls
// exceptional, which is a backup that did not happen. It is a bool the
// CALLER computes rather than something this package works out from `to`,
// and that is the whole of the split the catalog note above describes:
// which state names mean a failed attempt is internal/lifecycle's to
// answer (IsExceptionalState), and this package declining to import a
// domain vocabulary is what keeps it the standalone sink it is. The shape
// is Validation's, one event over, for the same reason: the caller knows
// how it went and this decides what that costs in severity.
//
// A true logs at LevelError with an error outcome. That is a departure
// from the convention Alert and RetentionHold state, and a deliberate
// one: those two reserve LevelError for the manager failing at something
// rather than for correctly reporting a problem it found, and an artifact
// that ended its attempt in FAILED or QUARANTINED IS the manager failing
// at the one thing it exists to do. `activity --follow --severity error`
// is where an operator goes to ask whether a backup did not happen, and
// before issue #625 the answer was silence.
//
// A false is exactly what it always was, and that is the point. Which of
// the OTHER states read as good news is a decision about a screen (see
// the catalog note above), and stating a success here would take that
// decision away from every client at once.
func (l *Logger) LifecycleTransition(ctx context.Context, artifact, from, to, detail string, failed bool) {
	attrs := []slog.Attr{
		slog.String("artifact", artifact),
		slog.String("from", from),
		slog.String("to", to),
	}
	if detail != "" {
		attrs = append(attrs, slog.String("detail", detail))
	}
	if !failed {
		l.emit(ctx, LevelInfo, EventLifecycleTransition, "lifecycle transition", attrs...)
		return
	}
	l.emitMarked(ctx, ResultError.Level(), mark{result: ResultError}, EventLifecycleTransition, "lifecycle transition", attrs...)
}

// TransferStats logs EventTransferStats for one completed FR-11 transfer:
// bytesTransferred and duration describe what moved and how long it took,
// and checksummed carries state.TransferResult.Checksummed straight
// through.
//
// That field is a journal column nothing writes any more (#492 removed the
// transport-side claim it came from, and its doc says why), so this
// attribute is false on every real transfer. The key stays in the event
// because the shape of a log line is an operator-visible surface under
// FR-35, and it stays honest because false is exactly what "no copy-time
// checksum was recorded" should read as.
func (l *Logger) TransferStats(ctx context.Context, artifact string, bytesTransferred int64, duration time.Duration, checksummed bool) {
	l.emitMarked(ctx, LevelInfo, mark{result: ResultSuccess}, EventTransferStats, "transfer complete",
		slog.String("artifact", artifact),
		slog.Int64("bytes_transferred", bytesTransferred),
		slog.Duration("duration", duration),
		slog.Bool("checksummed", checksummed),
	)
}

// Hash logs EventHash: a content hash computed or compared for artifact.
// alg names the algorithm (e.g. "sha256"); hash is its hex digest. Neither
// value is treated as sensitive (see EventHash's doc above), so both are
// logged as plain strings rather than wrapped in Secret.
func (l *Logger) Hash(ctx context.Context, artifact, alg, hash string) {
	l.emit(ctx, LevelInfo, EventHash, "content hash",
		slog.String("artifact", artifact),
		slog.String("alg", alg),
		slog.String("hash", hash),
	)
}

// Validation logs EventValidation for FR-13's optional external validator
// outcome. A failed validation logs at LevelWarn, since it means an
// artifact is being routed to QUARANTINED or FAILED and is worth standing
// out from routine LevelInfo traffic without rising to LevelError (the
// validator did its job correctly; it found something wrong with the
// content, which is a successful check, not a system failure).
func (l *Logger) Validation(ctx context.Context, artifact string, passed bool, detail string) {
	result := ResultSuccess
	if !passed {
		result = ResultWarn
	}
	attrs := []slog.Attr{
		slog.String("artifact", artifact),
		slog.Bool("passed", passed),
	}
	if detail != "" {
		attrs = append(attrs, slog.String("detail", detail))
	}
	l.emitMarked(ctx, result.Level(), mark{result: result}, EventValidation, "validation result", attrs...)
}

// Commit logs EventCommit for FR-14's durable local commit: localPath is
// the artifact's final (non-.partial) local destination. This is an
// operational path under the backup set's configured local directory, not
// a credential, so it is logged in the clear; it is what durable commit
// actually IS, from an audit-trail standpoint.
func (l *Logger) Commit(ctx context.Context, artifact, localPath string) {
	l.emitMarked(ctx, LevelInfo, mark{result: ResultSuccess}, EventCommit, "durable commit complete",
		slog.String("artifact", artifact),
		slog.String("local_path", localPath),
	)
}

// RemoteDelete logs EventRemoteDelete for FR-15/FR-16's remote-source
// deletion. remotePath is the artifact's path on the remote (not a
// credential); err is the deletion attempt's outcome, nil for success. A
// non-nil err logs at LevelError.
func (l *Logger) RemoteDelete(ctx context.Context, artifact, remotePath string, err error) {
	result := ResultSuccess
	msg := "remote source deleted"
	attrs := []slog.Attr{
		slog.String("artifact", artifact),
		slog.String("remote_path", remotePath),
	}
	if err != nil {
		result = ResultError
		msg = "remote delete failed"
		attrs = append(attrs, slog.String("error", err.Error()))
	}
	l.emitMarked(ctx, result.Level(), mark{result: result}, EventRemoteDelete, msg, attrs...)
}

// Reconciliation logs EventReconciliation for one FR-17 reconciliation
// decision. scenario is a short, stable label for which row of FR-17's
// reconciliation table matched (for example "remote_absent_local_final",
// mirroring docs/EPIC.md's own table); action is what the reconciler did
// about it (for example "advance_to_complete", "quarantine_local",
// "resume_transfer").
func (l *Logger) Reconciliation(ctx context.Context, artifact, scenario, action string) {
	l.emitMarked(ctx, LevelInfo, mark{result: ResultInfo}, EventReconciliation, "reconciliation decision",
		slog.String("artifact", artifact),
		slog.String("scenario", scenario),
		slog.String("action", action),
	)
}

// ArtifactRetired logs EventArtifactRetired (issue #1528). automatic picks
// the level: warn for the engine's own retirement, info for a person's.
func (l *Logger) ArtifactRetired(ctx context.Context, artifact, actorKind, actor, sourceCheck, supersededBy string, automatic bool) {
	level, result := LevelInfo, ResultInfo
	if automatic {
		level, result = LevelWarn, ResultWarn
	}
	l.emitMarked(ctx, level, mark{result: result}, EventArtifactRetired, "failed backup retired",
		slog.String("artifact", artifact),
		slog.String("actor_kind", actorKind),
		slog.String("actor", actor),
		slog.String("source_check", sourceCheck),
		slog.String("superseded_by", supersededBy),
	)
}

// ArtifactUnretired logs EventArtifactUnretired (issue #1528).
func (l *Logger) ArtifactUnretired(ctx context.Context, artifact string) {
	l.emitMarked(ctx, LevelWarn, mark{result: ResultWarn}, EventArtifactUnretired, "retired backup's source object is back; re-entering the pipeline",
		slog.String("artifact", artifact),
	)
}

func (l *Logger) OwnCopyMovedAside(ctx context.Context, artifact, asidePath string, bytes int64, recordedHash, found, note string) {
	l.emitMarked(ctx, LevelWarn, mark{result: ResultWarn}, EventOwnCopyMovedAside, "own copy moved aside before a retry",
		slog.String("artifact", artifact),
		slog.String("aside_path", asidePath),
		slog.Int64("bytes", bytes),
		slog.String("recorded_hash", recordedHash),
		slog.String("found", found),
		slog.String("note", note),
	)
}

// Retention logs EventRetention for one FR-18/FR-19 GFS retention verdict.
// tier is the bucket the artifact was classified into ("daily", "weekly",
// "monthly", "protected", or "" for none); decision is the resulting policy
// action ("keep" or "delete").
func (l *Logger) Retention(ctx context.Context, artifact, backupSet, tier, decision string) {
	l.emitMarked(ctx, LevelInfo, mark{result: ResultInfo}, EventRetention, "retention decision",
		slog.String("artifact", artifact),
		slog.String("backup_set", backupSet),
		slog.String("tier", tier),
		slog.String("decision", decision),
	)
}

// SnapshotPhase logs EventSnapshotPhase for one incremental snapshot run
// changing phase.
//
// runID is this manager's own run identifier and snapshotID is the
// engine's opaque manifest id, empty until a manifest exists. Neither is
// a path and neither is a secret: a snapshot's identity in a repository
// is a digest, which is what makes this line safe to ship to a log
// collector for a deployment whose source paths are sensitive (#295).
//
// reason is the run's own sentence, and it is passed through the same
// redaction the rest of this logger applies rather than being trusted:
// it is assembled out of errors from the transport and the engine, by
// code that was not written to a redaction contract.
func (l *Logger) SnapshotPhase(ctx context.Context, backupSet, runID, snapshotID, from, to, reason string, failed bool) {
	result := ResultInfo
	msg := "snapshot run phase"

	if failed {
		result = ResultError
		msg = "snapshot run failed"
	}

	l.emitMarked(ctx, result.Level(), mark{result: result}, EventSnapshotPhase, msg,
		slog.String("backup_set", backupSet),
		slog.String("run", runID),
		slog.String("snapshot", snapshotID),
		slog.String("from", from),
		slog.String("to", to),
		slog.String("reason", reason),
	)
}

// SnapshotStats logs EventSnapshotStats: what one snapshot run measured,
// in the four numbers that must never be presented as one.
//
// entriesScanned and logicalBytes are what the source said it holds;
// sourceBytesRead is what this run actually pulled off it;
// repositoryBytesWritten is what actually landed in storage; and
// contentReusedBytes is the difference the deduplication did. A surface
// showing logicalBytes where a reader expects "uploaded" reports a
// deduplicated repository as growing by the whole source every night,
// which is the claim EPIC K forbids and the reason these are five
// separate fields on one line rather than a total.
func (l *Logger) SnapshotStats(
	ctx context.Context,
	backupSet, runID string,
	entriesScanned, logicalBytes, sourceBytesRead, repositoryBytesWritten, contentReusedBytes int64,
) {
	l.emitMarked(ctx, LevelInfo, mark{result: ResultInfo}, EventSnapshotStats, "snapshot run measurements",
		slog.String("backup_set", backupSet),
		slog.String("run", runID),
		slog.Int64("entries_scanned", entriesScanned),
		slog.Int64("logical_bytes", logicalBytes),
		slog.Int64("source_bytes_read", sourceBytesRead),
		slog.Int64("repository_bytes_written", repositoryBytesWritten),
		slog.Int64("content_reused_bytes", contentReusedBytes),
	)
}

// RetentionHold logs EventRetentionHold: a retention pass over backupSet
// refused every deletion in it, because the restore point FR-19 reports as
// protected has no confirmed readable copy (FR-30, issue #602). reason is
// internal/retention's own sentence, which names the last known good it
// could not confirm and what was wrong with it.
//
// The artifact is carried inside that sentence rather than as a field of
// its own, because this event is about a backup SET: the hold stops every
// deletion in it, an alert on it groups by backup_set, and a second
// artifact-shaped field on the verdicts that carry this reason would be a
// parallel copy of a fact the sentence already states.
//
// LevelWarn, and the level is the point of the event. Every other refusal
// in a retention plan is a routine outcome an operator reads in the plan;
// this one means retention for this backup set has stopped and will stay
// stopped until somebody reconciles its inventory (FR-17), while the only
// other symptom is local copies quietly accumulating until FR-21's
// capacity refusal starts refusing transfers for a reason that names
// neither this set nor this cause. It is deliberately not LevelError, for
// the reason Alert's own doc gives: this package reserves that for the
// manager failing at something, and refusing to delete a backup it cannot
// prove is safe to delete is the manager working exactly as designed.
//
// Emitted from an apply and never from a preview. The condition is
// permanent until it is fixed, so a preview surface that logged it would
// write one of these per dashboard poll for as long as the set stayed
// broken, which is how a real signal gets filtered out.
func (l *Logger) RetentionHold(ctx context.Context, backupSet, reason string) {
	l.emitMarked(ctx, LevelWarn, mark{result: ResultWarn}, EventRetentionHold, "retention held: no confirmed copy of this backup set's last known good",
		slog.String("backup_set", backupSet),
		slog.String("reason", reason),
	)
}

const (
	SnapshotRetentionApplied = "applied"
	SnapshotRetentionPartial = "partial"
	SnapshotRetentionRefused = "refused"
)

func (l *Logger) SnapshotRestorePointUnfinished(ctx context.Context, backupSet, snapshot string, attempts int, reason string) {
	l.emitMarked(ctx, LevelWarn, mark{result: ResultWarn}, EventSnapshotRestorePointUnfinished, "the restore point could not be read in full, so nothing in this backup set is deleted",
		slog.String("backup_set", backupSet),
		slog.String("snapshot", snapshot),
		slog.Int("attempts", attempts),
		slog.String("reason", reason),
	)
}

func (l *Logger) SnapshotMemoryWarning(ctx context.Context, backupSet, warning string, entries, estimatedBytes, limitBytes int64, limitSource string) {
	l.emitMarked(ctx, LevelWarn, mark{result: ResultWarn}, EventSnapshotMemoryWarning, warning,
		slog.String("backup_set", backupSet),
		slog.Int64("entries", entries),
		slog.Int64("estimated_bytes", estimatedBytes),
		slog.Int64("limit_bytes", limitBytes),
		slog.String("limit_source", limitSource),
	)
}

func (l *Logger) SnapshotRetentionApply(ctx context.Context, backupSet, planID, operationID, actor, outcome string, deleted, refused int, reason string) {
	level, result := LevelWarn, ResultWarn
	if outcome == SnapshotRetentionApplied {
		level, result = LevelInfo, ResultSuccess
	}
	l.emitMarked(ctx, level, mark{result: result}, EventSnapshotRetentionApply, "snapshot retention apply "+outcome,
		slog.String("backup_set", backupSet),
		slog.String("plan_id", planID),
		slog.String("operation_id", operationID),
		slog.String("actor", actor),
		slog.String("outcome", outcome),
		slog.Int("deleted", deleted),
		slog.Int("refused", refused),
		slog.String("reason", reason),
	)
}

const (
	RepositoryMaintenanceRan     = "ran"
	RepositoryMaintenanceFailed  = "failed"
	RepositoryMaintenanceRefused = "refused"
)

func (l *Logger) RepositoryMaintenance(ctx context.Context, domain, trigger, mode, outcome, reason string, reclaimed int64, duration time.Duration) {
	level, result := LevelWarn, ResultWarn
	switch outcome {
	case RepositoryMaintenanceRan:
		level, result = LevelInfo, ResultSuccess
	case RepositoryMaintenanceFailed:
		level, result = LevelError, ResultError
	}
	l.emitMarked(ctx, level, mark{result: result}, EventRepositoryMaintenance, "repository maintenance "+outcome,
		slog.String("repository_domain", domain),
		slog.String("trigger", trigger),
		slog.String("mode", mode),
		slog.String("outcome", outcome),
		slog.String("reason", reason),
		slog.Int64("reclaimed_bytes", reclaimed),
		slog.Int64("duration_ms", duration.Milliseconds()),
	)
}

// Retry logs EventRetry for one FR-22 bounded-backoff attempt. op names the
// operation being retried (for example "copy_to_local"); attempt is the
// 1-based attempt number that just failed; category is the
// transport.Category that classified the failure (its String() form, e.g.
// "transient"); err is that attempt's error. Retry always logs at
// LevelWarn: FR-22's whole premise is that a Transient failure is expected
// to happen sometimes and is not itself an incident, but it is still worth
// distinguishing from routine LevelInfo traffic, since a backup set retrying
// constantly is a real signal even before its retry budget is exhausted.
func (l *Logger) Retry(ctx context.Context, op string, attempt int, category string, err error) {
	attrs := []slog.Attr{
		slog.String("op", op),
		slog.Int("attempt", attempt),
		slog.String("category", category),
	}
	if err != nil {
		attrs = append(attrs, slog.String("error", err.Error()))
	}
	l.emitMarked(ctx, LevelWarn, mark{result: ResultWarn}, EventRetry, "retrying after a transient failure", attrs...)
}

// StaleBackup logs EventStaleBackup: backupSet's newest known-good restore
// point is age old against a configured threshold (config.BackupSet's
// stale_after). This always logs at LevelWarn, since by definition it only
// ever fires once age has already exceeded threshold.
func (l *Logger) StaleBackup(ctx context.Context, backupSet string, age, threshold time.Duration) {
	l.emit(ctx, LevelWarn, EventStaleBackup, "backup set is stale",
		slog.String("backup_set", backupSet),
		slog.Duration("age", age),
		slog.Duration("threshold", threshold),
	)
}

// Alert logs EventAlert: one proactive notification that internal/alert
// just delivered. kind is the alert's own typed kind (STALE_BACKUP,
// REPEATED_FAILURE, HOST_KEY_CHANGED, CRITICAL_STORAGE_PRESSURE,
// MAINTENANCE_FAILED), backupSet is what it was about -- a repository
// domain for the maintenance kind -- and detail is the operator-facing
// text that actually went out.
//
// This always logs at LevelWarn: every condition §71 alerts on is, by
// definition, something already wrong. It is deliberately not LevelError,
// which this package reserves for the manager itself failing at something
// (see Error and CycleEnd) rather than for correctly reporting a problem
// it detected. A delivery that FAILED is logged through Error instead, by
// internal/alert, since that one is the manager failing.
func (l *Logger) Alert(ctx context.Context, kind, backupSet, detail string) {
	l.emitMarked(ctx, LevelWarn, mark{result: ResultWarn}, EventAlert, "proactive alert delivered",
		slog.String("alert_kind", kind),
		slog.String("backup_set", backupSet),
		slog.String("detail", detail),
	)
}

// AlertDestination logs EventAlertDestination: the alert destination is now
// in status ("ok", "unresolvable" or "invalid"), and detail says why when it
// is not ok. A destination that cannot be read is the manager failing at the
// one thing alerting is for, so it is LevelError with ResultError, unlike
// Alert, which is the manager correctly reporting a problem it found. The
// heal is a success at info. detail must already be free of the URL; the
// sink's errors are built that way (internal/alert/httpsink.go).
func (l *Logger) AlertDestination(ctx context.Context, status, detail string) {
	if status == "ok" {
		l.emitMarked(ctx, LevelInfo, mark{result: ResultSuccess}, EventAlertDestination, "alert destination readable again",
			slog.String("status", status),
		)
		return
	}
	l.emitMarked(ctx, LevelError, mark{result: ResultError}, EventAlertDestination, "alert destination cannot be used, alerts are held and retried",
		slog.String("status", status),
		slog.String("detail", detail),
	)
}

// DiskPressure logs EventDiskPressure for FR-21's destination-capacity
// monitoring. path is the filesystem path checked; freeBytes/totalBytes
// describe its current capacity; threshold is the one crossed ("warning" or
// "critical"; any other value is logged as given, this package does not
// validate it). A "critical" threshold logs at LevelError, anything else at
// LevelWarn, since disk pressure by definition means at least a warning
// threshold has already been crossed.
//
// The field this carries is named threshold_level, not level: this
// package's JSON lines already have a top-level "level" key for the log
// record's own severity (INFO/WARN/ERROR), courtesy of slog. Reusing that
// name for the threshold would silently shadow it in the JSON object
// (encoding/json keeps the last of two duplicate keys, so the severity
// would vanish behind whichever of the two happened to be written second)
// rather than raise any error, which makes it exactly the kind of bug a
// test has to catch rather than a reviewer noticing by eye. See
// TestDiskPressureEventDoesNotShadowSeverityLevel.
func (l *Logger) DiskPressure(ctx context.Context, path string, freeBytes, totalBytes int64, threshold string) {
	sevLevel := LevelWarn
	if threshold == "critical" {
		sevLevel = LevelError
	}
	l.emit(ctx, sevLevel, EventDiskPressure, "disk pressure threshold crossed",
		slog.String("path", path),
		slog.Int64("free_bytes", freeBytes),
		slog.Int64("total_bytes", totalBytes),
		slog.String("threshold_level", threshold),
	)
}

// Error logs EventError: op names what was being attempted; err is what
// went wrong. Use this only when no more specific helper above already
// covers the failure (RemoteDelete, Retry and CycleEnd all accept their own
// error argument and should be preferred when they apply, so the same
// failure does not need two different event names depending on which
// helper happened to be reached for).
//
// Whatever produced err is responsible for not having built it out of a
// Secret's raw value in the first place; wrapping *after* the fact, here,
// is too late; a Secret must be wrapped where it is read (see secret.go),
// not where it is logged.
func (l *Logger) Error(ctx context.Context, op string, err error) {
	l.emitMarked(ctx, LevelError, mark{result: ResultError}, EventError, "error",
		slog.String("op", op),
		slog.String("error", err.Error()),
	)
}

// ActivityPruneDeferred logs EventActivityPruneDeferred at LevelWarn: the
// activity feed's prune missed its deadline with err and is tried again in
// retryIn.
func (l *Logger) ActivityPruneDeferred(ctx context.Context, err error, retryIn time.Duration) {
	l.emit(ctx, LevelWarn, EventActivityPruneDeferred, "activity events prune deferred",
		slog.String("op", "activity_events_prune"),
		slog.String("error", err.Error()),
		slog.Duration("retry_in", retryIn),
	)
}

// JournalSlowHold logs EventJournalSlowHold at LevelWarn: op kept the
// journal's connection for held while waiters callers queued behind it.
func (l *Logger) JournalSlowHold(ctx context.Context, op string, held time.Duration, waiters int64) {
	l.emit(ctx, LevelWarn, EventJournalSlowHold, "journal connection held",
		slog.String("op", op),
		slog.Int64("held_ms", held.Milliseconds()),
		slog.Int64("waiters", waiters),
	)
}

// WorkflowRunStart logs EventWorkflowRunStart: one workflow run
// beginning, over backupSet, with scripts hook scripts planned.
//
// runID is the ACTION id both halves carry, for CycleStart's reason: it
// is what lets a reader pair a run with its completion and notice one
// that announced itself and went quiet. bypassed says the run's hooks are
// deliberately being skipped (L6's --skip-workflow-scripts), and it is on
// the START line as well as the completion on purpose -- an operator
// watching a feed needs to see that a run is not going to run anybody's
// hooks at the moment it starts, not five minutes later.
func (l *Logger) WorkflowRunStart(ctx context.Context, runID, backupSet string, scripts int, bypassed bool) {
	l.emitMarked(ctx, LevelInfo, mark{action: ActionWorkflowRun, actionID: runID},
		EventWorkflowRunStart, "workflow run starting",
		slog.String("run_id", runID),
		slog.String("backup_set", backupSet),
		slog.Int("scripts", scripts),
		slog.Bool("bypassed", bypassed),
	)
}

// WorkflowRunEnd logs EventWorkflowRunEnd for the run runID started.
//
// The three statuses are separate fields and stay separate: they are
// internal/workflow's own vocabulary (StatusSuccess, StatusFailed,
// StatusSkipped, StatusRunning, StatusUnknown) passed through as strings,
// so this package keeps its standing property of importing no domain
// package to log about one.
//
// result is the CALLER's, exactly as LifecycleTransition's failed bool
// is, and for the identical reason: how a run's three statuses combine
// into one verdict is a product decision internal/workflowrun already
// makes once (a failed "after" hook fails the run even when the backup
// succeeded), and a second opinion here would be a second answer.
//
// failedStep is the first step that broke the run, or "". It is a step
// id and a script name is carried beside it -- neither is a path, and
// neither is a hook's output.
func (l *Logger) WorkflowRunEnd(
	ctx context.Context,
	runID, backupSet string,
	scripts int,
	duration time.Duration,
	backupStatus, cleanupStatus, workflowStatus, failedStep string,
	bypassed bool,
	result Result,
) {
	attrs := []slog.Attr{
		slog.String("run_id", runID),
		slog.String("backup_set", backupSet),
		slog.Int("scripts", scripts),
		slog.Duration("duration", duration),
		slog.String("backup_status", backupStatus),
		slog.String("cleanup_status", cleanupStatus),
		slog.String("workflow_status", workflowStatus),
		slog.Bool("bypassed", bypassed),
	}
	if failedStep != "" {
		attrs = append(attrs, slog.String("failed_step", failedStep))
	}
	l.emitMarked(ctx, result.Level(), mark{result: result, action: ActionWorkflowRun, actionID: runID},
		EventWorkflowRunEnd, "workflow run finished", attrs...)
}

// WorkflowStepStart logs EventWorkflowStepStart: one hook script about to
// be dispatched.
//
// It carries the run's id and the backup set so the line lands in that
// set's live feed beside the run that owns it (service/liveactivity.go
// buckets on backup_set), and the step's shape -- scope, phase, target --
// because "which of the four stages is this" is the first question an
// operator asks of a run that is taking too long.
//
// It states no result. A start has not gone any way yet, which is the
// distinction Result's own doc draws between an absent verdict and a
// neutral one.
func (l *Logger) WorkflowStepStart(ctx context.Context, runID, backupSet, stepID, scriptName, scope, phase, target string) {
	l.emitMarked(ctx, LevelInfo, mark{action: ActionWorkflowStep, actionID: stepID},
		EventWorkflowStepStart, "workflow step starting",
		slog.String("run_id", runID),
		slog.String("backup_set", backupSet),
		slog.String("step_id", stepID),
		slog.String("script", scriptName),
		slog.String("scope", scope),
		slog.String("phase", phase),
		slog.String("target", target),
	)
}

// WorkflowStepEnd logs EventWorkflowStepEnd for the step stepID started.
//
// state is internal/workflow's own terminal step state (success, failed,
// timed_out, canceled, skipped, interrupted) and disposition is what the
// executing adapter observed (exited, timed_out, canceled,
// transport_lost, not_attempted, signaled). Both, because they answer
// different questions and #810 forbids collapsing them: transport loss is
// never reported as a known exit code, so "this step failed" and "nobody
// saw how it ended" have to stay tellable apart.
//
// exitCode is nil unless a process really exited and this product
// observed the status, which is the same rule the journal enforces.
//
// Nothing here is a hook's output. See EventWorkflowStepEnd's own doc.
func (l *Logger) WorkflowStepEnd(
	ctx context.Context,
	runID, backupSet, stepID, scriptName, scope, phase, target, state, disposition string,
	exitCode *int,
	duration time.Duration,
	result Result,
) {
	attrs := []slog.Attr{
		slog.String("run_id", runID),
		slog.String("backup_set", backupSet),
		slog.String("step_id", stepID),
		slog.String("script", scriptName),
		slog.String("scope", scope),
		slog.String("phase", phase),
		slog.String("target", target),
		slog.String("state", state),
		slog.String("disposition", disposition),
		slog.Duration("duration", duration),
	}
	if exitCode != nil {
		attrs = append(attrs, slog.Int("exit_code", *exitCode))
	}
	l.emitMarked(ctx, result.Level(), mark{result: result, action: ActionWorkflowStep, actionID: stepID},
		EventWorkflowStepEnd, "workflow step finished", attrs...)
}

// WorkflowBypassed logs EventWorkflowBypassed: an operator's deliberate
// decision that this run will not execute the hook scripts its backup set
// configures.
//
// LevelWarn and ResultWarn, deliberately, and neither is an error. The
// bypass is a legitimate administrator action -- it exists so a backup
// can be taken when a hook is broken -- so calling it an error would put
// a false failure in front of somebody who did the right thing. What it
// is NOT is routine, and warn is the level that says so: it is the
// severity `activity --follow --severity warn` shows, which is where an
// operator looks to find out what is unusual about a deployment.
//
// scripts is how many hooks were skipped, because "the bypass had no
// effect, this set has no hooks" and "the bypass skipped six scripts" are
// very different lines to find in an audit.
func (l *Logger) WorkflowBypassed(ctx context.Context, runID, backupSet, actor string, scripts int) {
	l.emitMarked(ctx, LevelWarn, mark{result: ResultWarn, action: ActionWorkflowRun, actionID: runID},
		EventWorkflowBypassed, "workflow scripts were deliberately skipped for this run",
		slog.String("run_id", runID),
		slog.String("backup_set", backupSet),
		slog.String("actor", actor),
		slog.Int("scripts", scripts),
	)
}

// ScrubPassCounts is what one scrub pass did, as counts. It names no copy.
type ScrubPassCounts struct {
	// Trigger is "schedule" or "manual".
	Trigger string
	// Scope is what the pass was asked to cover, in words.
	Scope string
	// OpID is the operation id an operator's "scrub now" was answered with,
	// or empty for a scheduled pass. When set it rides on the line as op_id,
	// which is how the durable activity record finds the pass again by that
	// id once the live feed has dropped it (#1200).
	OpID string
	// Cancelled says the pass stopped because its operation was cancelled,
	// so the counts are of what ran before the stop.
	Cancelled bool

	Selected, Checked, Passed, Failed, CouldNotComplete, RequiresRestore int
	SkippedHeld, SkippedLeased                                           int
	BytesRead                                                            int64
}

// ScrubPass logs EventScrubPass. A pass that found a failure, could not
// complete a check, or skipped a copy it was due to scrub completed with
// something in it worth an operator's attention, so it is a warn: the scrub
// did its job, which is not an error, and a skip must never read as success.
func (l *Logger) ScrubPass(ctx context.Context, c ScrubPassCounts) {
	result := ResultSuccess
	if c.Failed > 0 || c.CouldNotComplete > 0 || c.SkippedHeld > 0 || c.SkippedLeased > 0 {
		result = ResultWarn
	}
	attrs := []slog.Attr{
		slog.String("trigger", c.Trigger),
		slog.String("scope", scrubText(c.Scope)),
	}
	if c.OpID != "" {
		attrs = append(attrs, slog.String("op_id", c.OpID))
	}
	attrs = append(attrs,
		slog.Int("selected", c.Selected),
		slog.Int("checked", c.Checked),
		slog.Int("passed", c.Passed),
		slog.Int("failed", c.Failed),
		slog.Int("could_not_complete", c.CouldNotComplete),
		slog.Int("requires_restore", c.RequiresRestore),
		slog.Int("skipped_held", c.SkippedHeld),
		slog.Int("skipped_leased", c.SkippedLeased),
		slog.Int64("bytes_read", c.BytesRead),
	)
	if c.Cancelled {
		attrs = append(attrs, slog.Bool("cancelled", true))
	}
	l.emitMarked(ctx, result.Level(), mark{result: result}, EventScrubPass, "scrub pass complete", attrs...)
}

// ScrubStartInfo says what a scrub an operator started is about to do.
type ScrubStartInfo struct {
	Trigger, Scope string
	// OpID is the operation id the request was answered with.
	OpID string
}

// ScrubStart logs EventScrubStart for a scrub now.
func (l *Logger) ScrubStart(ctx context.Context, i ScrubStartInfo) {
	l.emitMarked(ctx, LevelInfo, mark{}, EventScrubStart, "scrub starting",
		slog.String("trigger", i.Trigger),
		slog.String("scope", scrubText(i.Scope)),
		slog.String("op_id", i.OpID),
	)
}

// ScrubFailureInfo is one copy a scrub found wrong or could not check.
type ScrubFailureInfo struct {
	// OpID is the operation id of a pass an operator started, which rides
	// on the line as op_id (#1200). A scheduled pass has none and its line
	// carries none.
	OpID     string
	Artifact string
	Medium   string
	// Class is the class that ran, never the class asked for.
	Class  string
	Reason string
}

// ScrubFailure logs EventScrubFailure for one copy.
func (l *Logger) ScrubFailure(ctx context.Context, f ScrubFailureInfo) {
	attrs := []slog.Attr{
		slog.String("artifact", f.Artifact),
		slog.String("medium", f.Medium),
		slog.String("class", f.Class),
		slog.String("reason", scrubText(f.Reason)),
	}
	if f.OpID != "" {
		attrs = append(attrs, slog.String("op_id", f.OpID))
	}
	l.emitMarked(ctx, ResultWarn.Level(), mark{result: ResultWarn}, EventScrubFailure, "scrub found a copy wrong or could not check it", attrs...)
}

// ScrubUnknownObject logs EventScrubUnknownObject for one object.
func (l *Logger) ScrubUnknownObject(ctx context.Context, set, medium, key string, size int64) {
	l.emitMarked(ctx, ResultWarn.Level(), mark{result: ResultWarn}, EventScrubUnknownObject, "a destination holds an object the journal does not know",
		slog.String("set", set),
		slog.String("medium", medium),
		slog.String("key", scrubText(key)),
		slog.Int64("size", size),
	)
}

// ScrubUnlisted logs EventScrubUnlisted for one destination.
func (l *Logger) ScrubUnlisted(ctx context.Context, set, medium, reason string) {
	l.emitMarked(ctx, ResultWarn.Level(), mark{result: ResultWarn}, EventScrubUnlisted, "a scrub could not list a destination",
		slog.String("set", set),
		slog.String("medium", medium),
		slog.String("reason", scrubText(reason)),
	)
}

// ScrubBudgetShort logs EventScrubBudgetShort with what the sets owe a day and
// what the budget allows.
func (l *Logger) ScrubBudgetShort(ctx context.Context, needBytesPerDay, budgetBytesPerDay int64, starvedCopy string) {
	attrs := []slog.Attr{
		slog.Int64("need_bytes_per_day", needBytesPerDay),
		slog.Int64("budget_bytes_per_day", budgetBytesPerDay),
	}
	if starvedCopy != "" {
		attrs = append(attrs, slog.String("starved_copy", scrubText(starvedCopy)))
	}
	l.emitMarked(ctx, ResultWarn.Level(), mark{result: ResultWarn}, EventScrubBudgetShort, "the scrub read budget cannot cover the sets within their cadence", attrs...)
}

// scrubText makes free text safe for a structured field: control bytes
// become spaces and the length is bounded. The reason comes from checks that
// wrap filesystem and storage errors, and a log line is read in terminals.
func scrubText(s string) string {
	const max = 512
	b := make([]rune, 0, len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			r = ' '
		}
		b = append(b, r)
		if len(b) >= max {
			break
		}
	}
	return string(b)
}

// RecoveryTestFacts is what a finished recovery test says about itself,
// restricted to values that are safe in a structured field.
type RecoveryTestFacts struct {
	Artifact string
	Medium   string
	// PlacementID is the copy's row id in the journal.
	PlacementID int64
	// State is one of internal/state's Recovery* values.
	State string
	// DigestMatched is "matched", "mismatched" or "not_compared".
	DigestMatched string
	// ValidatorID is the operator's name for the validator, never a path.
	ValidatorID string
	// Termination says how the validator's process ended.
	Termination string
	// Cleanup is "removed", "failed" or empty when nothing was staged.
	Cleanup         string
	OutputTruncated bool
	Reason          string
}

// recoveryTestMessage words the closing line by what happened, so a line
// that sits above state=not_configured never reads as a pass.
func recoveryTestMessage(st string) string {
	switch st {
	case "passed":
		return "recovery test passed"
	case "failed":
		return "recovery test failed"
	case "not_configured", "never_run":
		return "recovery test not run"
	}
	return "recovery test did not complete"
}

// RecoveryTest logs EventRecoveryTest. A pass is a success; a failure is a
// warn (the test did its job and found the copy unusable); a refusal or an
// attempt that could not complete is a warn too, because "nobody looked" must
// not read as nothing wrong. A cleanup failure upgrades the line to a warn
// even on a pass: the claim is fine and a disk is filling.
func (l *Logger) RecoveryTest(ctx context.Context, f RecoveryTestFacts) {
	result := ResultWarn
	if f.State == "passed" && f.Cleanup != "failed" {
		result = ResultSuccess
	}
	if f.State == "not_configured" || f.State == "never_run" {
		result = ResultInfo
	}
	msg := recoveryTestMessage(f.State)
	if f.State == "passed" && builtinID(f.ValidatorID) {
		// A pass under the product's own identity proves the file decodes, not
		// that the operator's validator accepted it (#1111). The state field
		// above still says passed.
		msg = "recovered and readable: " + scrubText(f.Artifact) + " (built-in check)"
	}
	l.emitMarked(ctx, result.Level(), mark{result: result}, EventRecoveryTest, msg,
		slog.String("artifact", f.Artifact),
		slog.String("medium", f.Medium),
		slog.Int64("placement_id", f.PlacementID),
		slog.String("state", f.State),
		slog.String("digest", f.DigestMatched),
		slog.String("validator", scrubText(f.ValidatorID)),
		slog.String("termination", f.Termination),
		slog.String("cleanup", f.Cleanup),
		slog.Bool("output_truncated", f.OutputTruncated),
		slog.String("reason", scrubText(f.Reason)),
	)
}

// builtinID says whether a validator id is the product's own built-in check
// (config's reserved retnd- prefix, which obs cannot import).
func builtinID(id string) bool { return strings.HasPrefix(id, "retnd-") }

// KeyCreated logs EventKeyCreated for the managed key keyID. The result
// says whether the mint completed; a refused mint (a key already active, a
// directory whose custody drifted) is ResultError with the refusal in the
// caller's own error path, never here.
func (l *Logger) KeyCreated(ctx context.Context, keyID string, result Result) {
	l.emitMarked(ctx, result.Level(), mark{result: result}, EventKeyCreated, "managed encryption key created",
		slog.String("key_id", keyID),
	)
}

// KeyRotated logs EventKeyRotated: keyID is now active and previousKeyID is
// superseded.
func (l *Logger) KeyRotated(ctx context.Context, previousKeyID, keyID string, result Result) {
	l.emitMarked(ctx, result.Level(), mark{result: result}, EventKeyRotated, "managed encryption key rotated",
		slog.String("previous_key_id", previousKeyID),
		slog.String("key_id", keyID),
	)
}

// KeyBundleExported logs EventKeyBundleExported for keyID with the bundle's
// integrity digest. The digest is not secret and belongs here: it is what
// lets an operator match the bundle in their hand to the export the log
// records.
func (l *Logger) KeyBundleExported(ctx context.Context, keyID, digest string, result Result) {
	l.emitMarked(ctx, result.Level(), mark{result: result}, EventKeyBundleExported, "encryption key recovery bundle exported",
		slog.String("key_id", keyID),
		slog.String("digest", digest),
	)
}

// KeyBundleConfirmed logs EventKeyBundleConfirmed for keyID.
func (l *Logger) KeyBundleConfirmed(ctx context.Context, keyID string, result Result) {
	l.emitMarked(ctx, result.Level(), mark{result: result}, EventKeyBundleConfirmed, "encryption key recovery bundle confirmed",
		slog.String("key_id", keyID),
	)
}

// EncryptionDefaultSuiteChanged logs EventEncryptionDefaultSuiteChanged:
// the build default moved from previous to current. Both are suite ids,
// never anything about a key.
func (l *Logger) EncryptionDefaultSuiteChanged(ctx context.Context, previous, current string, result Result) {
	l.emitMarked(ctx, result.Level(), mark{result: result}, EventEncryptionDefaultSuiteChanged, "the build's default encryption suite changed; no key was rotated",
		slog.String("previous_suite", previous),
		slog.String("suite", current),
	)
}

// KeyRetired logs EventKeyRetired for keyID.
func (l *Logger) KeyRetired(ctx context.Context, keyID string, result Result) {
	l.emitMarked(ctx, result.Level(), mark{result: result}, EventKeyRetired, "encryption key retired",
		slog.String("key_id", keyID),
	)
}

func (l *Logger) KeySuperseded(ctx context.Context, keyID string, result Result) {
	l.emitMarked(ctx, result.Level(), mark{result: result}, EventKeySuperseded, "external encryption key superseded",
		slog.String("key_id", keyID),
	)
}

// CopyEncrypting logs EventCopyEncrypting for the copy of artifact on medium.
func (l *Logger) CopyEncrypting(ctx context.Context, artifact, medium string, result Result) {
	l.emitMarked(ctx, result.Level(), mark{result: result}, EventCopyEncrypting, "encrypted copy: encrypting",
		slog.String("artifact", artifact), slog.String("medium", medium),
	)
}

// CopyUploadingEncrypted logs EventCopyUploadingEncrypted.
func (l *Logger) CopyUploadingEncrypted(ctx context.Context, artifact, medium string, result Result) {
	l.emitMarked(ctx, result.Level(), mark{result: result}, EventCopyUploadingEncrypted, "encrypted copy: uploading",
		slog.String("artifact", artifact), slog.String("medium", medium),
	)
}

// CopyVerifyingStored logs EventCopyVerifyingStored.
func (l *Logger) CopyVerifyingStored(ctx context.Context, artifact, medium string, result Result) {
	l.emitMarked(ctx, result.Level(), mark{result: result}, EventCopyVerifyingStored, "encrypted copy: verifying stored bytes",
		slog.String("artifact", artifact), slog.String("medium", medium),
	)
}

// CopyDecryptVerifying logs EventCopyDecryptVerifying. keyID is the id of the
// key the copy was opened with, an identifier and never material.
func (l *Logger) CopyDecryptVerifying(ctx context.Context, artifact, medium, keyID string, result Result) {
	l.emitMarked(ctx, result.Level(), mark{result: result}, EventCopyDecryptVerifying, "encrypted copy: decrypt-verifying",
		slog.String("artifact", artifact), slog.String("medium", medium), slog.String("key_id", keyID),
	)
}
