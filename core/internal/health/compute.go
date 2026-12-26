package health

import (
	"fmt"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

// This file is where FR-24's verdict is actually reached, and its shape is
// a deliberate narrowing rather than a convenience.
//
// decideState takes one parameter, and that parameter is evidence: a struct
// with no field for process liveness, no field for free space, no field for
// a version string. Invariant 14 says process liveness is not evidence of
// backup freshness, and this is how that is held. Not by decideState
// choosing not to look at those facts, but by there being no argument
// through which one could arrive. An edit that wanted to consult uptime
// would have to widen the struct first, which is a line somebody has to
// read and agree to.
//
// Everything else here feeds that one function. buildAggregate is the only
// place records are walked, and it produces two separate things: the
// evidence decideState is handed, and the display fields it is not. Counts,
// timestamps and in-flight transfers are reported to an operator and never
// fed back into the state, so a change to what gets rendered cannot turn
// into a change of verdict.

// knownGood is FR-19's definition of a valid restore point: currently
// COMMITTED, REMOTE_DELETE_PENDING, COMPLETE or REMOTE_RETAINED. FAILED,
// QUARANTINED, QUARANTINED_LOST and every .partial (pre-COMMITTED) state
// are excluded, exactly as FR-19 requires. An artifact that was once COMPLETE and has
// since moved to QUARANTINED_LOST is excluded too, because this checks the
// artifact's *current* state, not its history: its one copy is gone, so it
// cannot be a restore point any more no matter what it used to be.
// RemoteRetained (issue #282) counts as known-good too: it is a durable
// local restore point exactly like Complete, just one whose remote copy
// this manager will never delete rather than one it already has. A
// read-only backup set that is working exactly as declared must not read
// as STALE simply because none of its artifacts will ever reach Complete.
var knownGood = map[lifecycle.State]bool{
	lifecycle.Committed:           true,
	lifecycle.RemoteDeletePending: true,
	lifecycle.Complete:            true,
	lifecycle.RemoteRetained:      true,
}

// evidence is the only input decideState accepts. It is deliberately
// narrow: every field here comes from journal rows and the set's
// stale_after threshold, and nothing here can hold a process-liveness fact,
// a free-space reading, or a version string. That is what makes the
// separation the package doc describes structural: decideState has no
// parameter through which such a fact could arrive, so it cannot influence
// State even by a future bug that forgets to keep them apart.
type evidence struct {
	now            time.Time
	staleThreshold time.Duration

	hasHistory       bool
	newestActivityAt time.Time // max UpdatedAt across every record, any state

	newestGoodAt *time.Time // max UpdatedAt among knownGood records, if any

	// newestArrivalState is the current state of the record with the
	// latest DiscoveredAt: the most recently noticed artifact, regardless
	// of what has happened to it since.
	newestArrivalState lifecycle.State

	hasQuarantinedLost bool // any artifact currently QUARANTINED_LOST
	hasStuckFailure    bool // any FAILED artifact with no retry scheduled
	hasRetryingFailure bool // any FAILED artifact with a retry still scheduled

	// placement is FR-24's medium half (issue #444), and it is here for
	// one reason: FailedMoves has to be able to change the verdict.
	//
	// It belongs in evidence rather than beside it because it is the same
	// kind of fact as everything else in this struct, a durable journal
	// read (placements and placement_moves, rather than artifacts), and
	// not the kind of fact BackupSetInputs holds. The other fields on
	// PlacementHealth are carried along for the reason a caller can read
	// on each of them; only FailedMoves is consulted below.
	placement PlacementHealth

	// scrubFailing is how many ACTIVE copies have failed their scheduled
	// check ScrubFailureThreshold times running. Like a failing move it can
	// only turn HEALTHY into DEGRADED.
	scrubFailing int

	// recoveryUnmet describes why a REQUIRED recovery test is not met, or is
	// empty when it is met or not required.
	recoveryUnmet string

	incremental     bool
	newestRunFailed bool
}

// decideState assigns one of the four FR-24 states from evidence alone.
// Checked in this order:
//
//  1. FAILING: an irrecoverable QUARANTINED_LOST artifact, or a FAILED
//     artifact with no retry scheduled. Checked first and unconditionally,
//     so neither can ever be masked by an otherwise-fresh backup and read
//     as merely DEGRADED.
//  2. If no known-good backup exists inside staleThreshold: DEGRADED when
//     there is no history yet, or when the newest activity of any kind is
//     still recent enough to look like a first backup in progress; STALE
//     otherwise, because the freshness guarantee has broken with nothing
//     to suggest it is about to recover on its own.
//  3. Otherwise a known-good backup exists inside the window: DEGRADED if
//     the newest arrival is quarantined, if a failure is still being
//     retried (something arrived, or something is wrong, even though an
//     older restore point is still fine), or if a relocation this
//     deployment's retention chain asked for has been tried and has not
//     worked (issue #444); HEALTHY otherwise.
//
// The placement check is last of the three deliberately, and it is inside
// step 3 rather than beside step 1 for the same reason. Where a backup is
// stored is a lesser problem than whether it exists and is trustworthy: a
// set holding a QUARANTINED_LOST artifact, or one whose freshness
// guarantee has broken, must not have its verdict softened or its
// explanation replaced because a copy is also in the wrong place. So a
// failing move can only ever turn HEALTHY into DEGRADED, never anything
// into anything else, and the counts themselves are reported on
// BackupSetHealth.Placement whatever the verdict turns out to be.
func decideState(e evidence) (State, string) {
	if e.incremental {
		return decideIncrementalState(e)
	}
	if e.hasQuarantinedLost {
		return Failing, "an irrecoverable QUARANTINED_LOST artifact exists in this backup set"
	}
	if e.hasStuckFailure {
		return Failing, "a FAILED artifact has no retry scheduled and needs intervention"
	}

	freshnessOK := e.newestGoodAt != nil && e.now.Sub(*e.newestGoodAt) <= e.staleThreshold

	if !freshnessOK {
		switch {
		case !e.hasHistory:
			return Degraded, "no artifact has ever been discovered for this backup set yet"
		case e.now.Sub(e.newestActivityAt) <= e.staleThreshold:
			return Degraded, "no known-good backup yet, but recent activity is still within the stale threshold"
		default:
			return Stale, "no known-good backup within the stale threshold, and no recent activity either"
		}
	}

	if e.newestArrivalState == lifecycle.Quarantined {
		return Degraded, "a known-good backup exists within the stale threshold, but the newest artifact is quarantined"
	}
	if e.hasRetryingFailure {
		return Degraded, "a known-good backup exists within the stale threshold, but a failed attempt is still being retried"
	}
	if e.placement.FailedMoves > 0 {
		return Degraded, placementReason(e.placement)
	}
	if e.placement.RefusedCopies > 0 {
		return Degraded, refusedReason(e.placement)
	}
	if e.recoveryUnmet != "" {
		return Degraded, "a known-good backup exists within the stale threshold, but a recovery test is required and " + e.recoveryUnmet
	}
	if e.scrubFailing > 0 {
		return Degraded, fmt.Sprintf("a known-good backup exists within the stale threshold, but %d cop%s failed %d scheduled checks in a row",
			e.scrubFailing, pluralY(e.scrubFailing), ScrubFailureThreshold)
	}
	return Healthy, "a known-good backup exists within the stale threshold and nothing needs attention"
}

func decideIncrementalState(e evidence) (State, string) {
	fresh := e.newestGoodAt != nil && e.now.Sub(*e.newestGoodAt) <= e.staleThreshold
	switch {
	case fresh && e.newestRunFailed:
		return Degraded, "a known-good restore point exists within the stale threshold, but the newest run failed and did not become a restore point"
	case fresh:
		return Healthy, "a known-good restore point exists within the stale threshold and nothing needs attention"
	case !e.hasHistory:
		return Degraded, "no restore point has been taken for this backup set yet"
	case e.now.Sub(e.newestActivityAt) <= e.staleThreshold:
		return Degraded, "no known-good restore point yet, but a recent run is still within the stale threshold"
	default:
		return Stale, "no known-good restore point within the stale threshold, and no recent run either"
	}
}

func incrementalEvidence(e evidence, snapshot *SnapshotHealth) evidence {
	e.incremental = true
	e.hasHistory = snapshot != nil
	e.newestGoodAt = nil
	e.newestActivityAt = time.Time{}
	if snapshot == nil {
		return e
	}
	e.newestGoodAt = snapshot.LastKnownGoodAt
	e.newestRunFailed = snapshot.Phase == string(state.PhaseFailed) || snapshot.VerificationFailed
	e.newestActivityAt = snapshot.StartedAt
	if snapshot.CompletedAt != nil && snapshot.CompletedAt.After(e.newestActivityAt) {
		e.newestActivityAt = *snapshot.CompletedAt
	}
	return e
}

// aggregate is everything ComputeBackupSetHealth derives from records
// alone: the evidence decideState needs, plus the display fields (counts,
// timestamps, in-progress transfers) that are shown but never fed back into
// the state decision.
type aggregate struct {
	evidence

	lastCompletedBackupAt *time.Time
	currentTransfers      []TransferInProgress
	pendingDeletes        int
	failures              int
	// stuckFailures is the display half of evidence.hasStuckFailure:
	// which artifacts, for a report an operator can act on (issue #662).
	// It sits here rather than on evidence for the reason every other
	// field here does: decideState must not be able to reach it.
	stuckFailures         []model.ArtifactID
	quarantinedCount      int
	quarantinedLostCount  int
	readOnlyRetainedCount int
	retainedCount         int
	retiredCount          int
}

// countReinstatedRemoteRetained is issue #227's join: of the artifacts the
// append-only transition log says were reinstated out of quarantine, how
// many still have a remote source this manager has undertaken never to
// delete.
//
// The two halves come from two different reads, and each is the only place
// its half of the answer lives. Whether an artifact was reinstated is a
// fact about its history, which only state_transitions holds (a re-trusted
// artifact and one that was never distrusted both simply read COMMITTED),
// and reinstated arrives here already answered by
// lifecycle.ReinstatedArtifacts. Whether this manager has released the
// remote source is a fact about the artifact's current row, which records
// remote_deleted_at at the moment the delete was confirmed.
//
// An id with no record in this set is skipped rather than counted. The two
// reads are separate queries against a live database, so a row can go
// between them (a catalog rebuild, a retention pass), and a count of
// something this pass cannot otherwise describe is worse than a count
// that is one lower.
func countReinstatedRemoteRetained(records []state.Record, reinstated []model.ArtifactID) int {
	if len(reinstated) == 0 {
		return 0
	}
	byID := make(map[model.ArtifactID]state.Record, len(records))
	for _, r := range records {
		byID[r.Artifact] = r
	}

	count := 0
	for _, id := range reinstated {
		r, ok := byID[id]
		if !ok {
			continue
		}
		// RemoteDeletedAt set means this manager confirmed the remote
		// object gone and wrote the moment down. There is no source left
		// for the forfeiture to preserve, so it is not being held.
		if r.RemoteDeletedAt != nil {
			continue
		}
		count++
	}
	return count
}

// parseRecordState converts a journal row's plain state string to a
// lifecycle.State, per state.Record's contract that lifecycle owns that
// vocabulary. A string the lifecycle package does not recognize (schema
// drift, a hand-edited row) is treated as unknown rather than crashing: it
// still counts toward hasHistory and newestActivityAt, but matches none of
// the specific-state checks below, so it can never be miscounted as
// known-good, quarantined or failed.
func parseRecordState(raw string) lifecycle.State {
	s := lifecycle.State(raw)
	if !s.Valid() {
		return ""
	}
	return s
}

func buildAggregate(records []state.Record, staleThreshold time.Duration, now time.Time) aggregate {
	agg := aggregate{evidence: evidence{now: now, staleThreshold: staleThreshold}}
	if len(records) == 0 {
		return agg
	}
	agg.hasHistory = true

	var newestArrival state.Record
	haveArrival := false

	for _, r := range records {
		// A retirement (issue #1528) is bookkeeping about a failure, not
		// activity on the source, so it never reads as a backup in progress.
		if r.UpdatedAt.After(agg.newestActivityAt) && r.State != string(lifecycle.Retired) {
			agg.newestActivityAt = r.UpdatedAt
		}
		if !haveArrival || r.DiscoveredAt.After(newestArrival.DiscoveredAt) {
			newestArrival = r
			haveArrival = true
		}

		for _, p := range r.Placements {
			if p.Status == state.PlacementActive && p.ConsecutiveFailures >= ScrubFailureThreshold {
				agg.scrubFailing++
			}
		}

		st := parseRecordState(r.State)
		if retained(st) {
			agg.retainedCount++
		}

		if knownGood[st] {
			updated := r.UpdatedAt
			if agg.newestGoodAt == nil || updated.After(*agg.newestGoodAt) {
				agg.newestGoodAt = &updated
			}
			if st == lifecycle.Complete {
				completed := r.UpdatedAt
				if agg.lastCompletedBackupAt == nil || completed.After(*agg.lastCompletedBackupAt) {
					agg.lastCompletedBackupAt = &completed
				}
			}
		}

		switch st {
		case lifecycle.RemoteDeletePending:
			agg.pendingDeletes++
		case lifecycle.Transferring:
			started := r.UpdatedAt
			agg.currentTransfers = append(agg.currentTransfers, TransferInProgress{
				Artifact:  r.Artifact,
				StartedAt: started,
			})
		case lifecycle.Failed:
			agg.failures++
			if r.NextRetryAt == nil {
				agg.hasStuckFailure = true
				agg.stuckFailures = append(agg.stuckFailures, r.Artifact)
			} else {
				agg.hasRetryingFailure = true
			}
		case lifecycle.Quarantined:
			agg.quarantinedCount++
		case lifecycle.QuarantinedLost:
			agg.quarantinedCount++
			agg.quarantinedLostCount++
			agg.hasQuarantinedLost = true
		case lifecycle.RemoteRetained:
			agg.readOnlyRetainedCount++
		case lifecycle.Retired:
			// Issue #1528: counted apart and nowhere else. A retired
			// failure is not a failure, not stuck and not retrying.
			agg.retiredCount++
		}
	}

	agg.newestArrivalState = parseRecordState(newestArrival.State)

	return agg
}

// retained is whether a backup in this state counts toward RetainedCount:
// every state but the two quarantine ones (issue #1186) and RETIRED (issue
// #1528), which has its own count and was never a backup this deployment
// holds.
func retained(st lifecycle.State) bool {
	return st != lifecycle.Quarantined && st != lifecycle.QuarantinedLost && st != lifecycle.Retired
}

// CountRetained is RetainedCount over any slice of journal rows. The report
// uses it for the backups of removed sets, which have no BackupSetHealth of
// their own, so both halves of the figure are counted by one rule.
func CountRetained(records []state.Record) int {
	n := 0
	for _, r := range records {
		if retained(parseRecordState(r.State)) {
			n++
		}
	}
	return n
}

func ageOf(at *time.Time, now time.Time) *time.Duration {
	if at == nil {
		return nil
	}
	d := now.Sub(*at)
	return &d
}

// ComputeBackupSetHealth computes the backup-freshness half of FR-24 for
// one backup set from its already-loaded journal rows (typically
// state.Journal.ListByBackupSet), the set's already-loaded reinstatement
// history, the set's configured stale_after threshold, and the injected
// facts this package cannot derive on its own (see BackupSetInputs). now
// is the caller's clock reading; pass the same clock the journal
// timestamps were written against.
//
// reinstated is every artifact in this set whose append-only transition
// log contains one of lifecycle.ReinstatementEdges(), which is what
// lifecycle.ReinstatedArtifacts returns and is the same population FR-15's
// delete gate refuses. It is a parameter rather than a field on
// BackupSetInputs on purpose: BackupSetInputs holds readings that can
// legitimately be unavailable, where nil means "unknown" and the report
// says so, but this one is a plain journal read the health pass already
// has the database open for. There is no honest "unknown" for it, so a
// caller that cannot make the read must fail its report rather than pass
// nil (see internal/app's BuildHealthReport, which propagates the error) —
// and making it a positional argument means a new call site has to say
// something about it rather than silently inheriting a zero.
func ComputeBackupSetHealth(set model.BackupSetID, records []state.Record, reinstated []model.ArtifactID, placements PlacementEvidence, staleThreshold time.Duration, in BackupSetInputs, now time.Time) BackupSetHealth {
	agg := buildAggregate(records, staleThreshold, now)
	agg.placement = buildPlacementHealth(placements, records, now)
	if in.Incremental {
		agg.evidence = incrementalEvidence(agg.evidence, in.Snapshot)
		agg.lastCompletedBackupAt = nil
		if in.Snapshot != nil {
			agg.lastCompletedBackupAt = in.Snapshot.CompletedAt
		}
	}
	recoveryKind := ""
	if in.RecoveryTestRequired {
		agg.recoveryUnmet, recoveryKind = recoveryUnmet(records, now)
	}
	st, reason := decideState(agg.evidence)
	unreadableAge, unreadablePath, unreadableWarning := oldestUnreadable(in.PendingUnreadable, staleThreshold, now)

	return BackupSetHealth{
		Set:    set,
		State:  st,
		Reason: reason,

		LastSuccessfulPollAt: in.LastSuccessfulPollAt,

		LastCompletedBackupAt: agg.lastCompletedBackupAt,
		NewestGoodBackupAt:    agg.newestGoodAt,
		NewestGoodBackupAge:   ageOf(agg.newestGoodAt, now),
		StaleThreshold:        staleThreshold,

		CurrentTransfers: agg.currentTransfers,
		PendingDeletes:   agg.pendingDeletes,
		Failures:         agg.failures,
		StuckFailures:    agg.stuckFailures,

		QuarantinedCount:     agg.quarantinedCount,
		QuarantinedLostCount: agg.quarantinedLostCount,
		RetainedCount:        agg.retainedCount,
		RetiredCount:         agg.retiredCount,
		ScrubFailingCopies:   agg.scrubFailing,
		ScrubOverdueCopies:   scrubOverdue(records, in.ScrubCadence, now),
		RecoveryTestFailed:   recoveryKind == recoveryFailed,
		RecoveryTestLapsed:   recoveryKind == recoveryLapsed,
		RecoveryTestUnmet:    agg.recoveryUnmet,

		ReinstatedRemoteRetainedCount: countReinstatedRemoteRetained(records, reinstated),
		ReadOnlyRetainedCount:         agg.readOnlyRetainedCount,

		Placement: agg.placement,

		LastRetentionRunAt: in.LastRetentionRunAt,
		FreeBytes:          in.FreeBytes,

		// Straight through from the inputs, deliberately: this is the
		// fourth injected display-only fact, and like the other three it
		// is never handed to decideState above.
		HaltReason:     in.HaltReason,
		HaltObservedAt: in.HaltObservedAt,

		// The fifth, and it reaches decideState no more than the other
		// four do: see BackupSetHealth.RetentionHoldReason for why a set
		// whose retention is held is not thereby a set whose backups are
		// degraded.
		RetentionHoldReason: in.RetentionHoldReason,

		Snapshot: in.Snapshot,

		// The seventh (issue #1541). A count and a warning beside the
		// verdict, never inside it: see BackupSetHealth.PendingUnreadable*.
		PendingUnreadableCount:      len(in.PendingUnreadable),
		PendingUnreadableOldestAge:  unreadableAge,
		PendingUnreadableOldestPath: unreadablePath,
		PendingUnreadableWarning:    unreadableWarning,
	}
}

// oldestUnreadable picks the longest-waiting of a set's complete but
// unreadable source files (issue #1541) and, once it has waited longer
// than the set's stale threshold, the warning that names it.
//
// The threshold is stale_after because it is the one number the operator
// already gave for "how long between backups before something is wrong".
// A producer that has not published a finished file within that window is
// exactly as overdue as one that produced nothing, and saying so earlier
// would warn on every run whose publish step takes a few minutes. Ties on
// first seen go to the lexically smaller path, so the named file does not
// flicker between two reports.
func oldestUnreadable(pending []PendingUnreadable, stale time.Duration, now time.Time) (*time.Duration, string, string) {
	if len(pending) == 0 {
		return nil, "", ""
	}
	oldest := pending[0]
	for _, p := range pending[1:] {
		if p.FirstSeen.Before(oldest.FirstSeen) || (p.FirstSeen.Equal(oldest.FirstSeen) && p.RemotePath < oldest.RemotePath) {
			oldest = p
		}
	}
	age := max(now.Sub(oldest.FirstSeen), 0)
	if stale <= 0 || age <= stale {
		return &age, oldest.RemotePath, ""
	}

	files, them := "files", "them"
	if len(pending) == 1 {
		files, them = "file", "it"
	}
	waited := fmt.Sprintf("%dh", int(age.Hours()))
	if age < time.Hour {
		waited = fmt.Sprintf("%dm", int(age.Minutes()))
	}
	return &age, oldest.RemotePath, fmt.Sprintf("%d source %s complete but unreadable for %s, oldest %s; the producer has not published %s",
		len(pending), files, waited, oldest.RemotePath, them)
}

func pluralY(n int) string {
	if n == 1 {
		return "y"
	}
	return "ies"
}

// The kinds a required recovery test can fail to be met in. Only the first
// two are worth telling an operator about: a copy nobody has tested yet is
// shown on the dashboard, and the first scheduled test is due within a poll
// interval.
const (
	recoveryFailed = "failed"
	recoveryLapsed = "lapsed"
	recoveryNever  = "never"
)

// recoveryUnmet reads the recovery-test claim of the newest known good copy
// and says why it is not a current pass, or returns "" when it is one. The
// claim is the stored state, except that a stored pass past its next-due
// time is overdue whether or not a sweep has marked it so: this must not
// depend on a timer having run.
func recoveryUnmet(records []state.Record, now time.Time) (reason, kind string) {
	var newest *state.Record
	for i := range records {
		r := &records[i]
		if !knownGood[parseRecordState(r.State)] {
			continue
		}
		if newest == nil || r.UpdatedAt.After(newest.UpdatedAt) {
			newest = r
		}
	}
	if newest == nil {
		return "", ""
	}
	// The copy a test would use: the local one when there is one.
	var copy_ *state.Placement
	for i := range newest.Placements {
		p := &newest.Placements[i]
		if p.Status != state.PlacementActive {
			continue
		}
		if copy_ == nil || (p.IsLocal() && !copy_.IsLocal()) {
			copy_ = p
		}
	}
	if copy_ == nil {
		return "", ""
	}
	switch copy_.RecoveryState {
	case state.RecoveryPassed:
		// A pass under the product's own identity is the built-in structure
		// check reading the file (#1111). It proves the file decodes, not that
		// the operator's validator accepted it, which is what "required"
		// means, so it never satisfies the requirement.
		if config.IsReservedValidatorID(copy_.RecoveryValidatorID) {
			return "the last pass was the built-in structure check, not a validator", recoveryNever
		}
		if copy_.RecoveryNextDueAt != nil && !copy_.RecoveryNextDueAt.After(now) {
			return "the last pass is overdue", recoveryLapsed
		}
		return "", ""
	case state.RecoveryFailed:
		return "the last one failed", recoveryFailed
	case state.RecoveryOverdue:
		return "the last pass is overdue", recoveryLapsed
	case state.RecoveryRefusedForCost:
		return "the last attempt was refused for cost", recoveryLapsed
	case state.RecoveryCouldNotComplete:
		return "the last attempt could not complete", recoveryLapsed
	case state.RecoveryNotConfigured:
		return "no validator is configured", recoveryNever
	default:
		return "none has run", recoveryNever
	}
}

// scrubOverdue counts the ACTIVE copies whose last scrub passed and whose next
// one is more than a whole cadence late. Zero cadence counts none.
func scrubOverdue(records []state.Record, cadence time.Duration, now time.Time) int {
	if cadence <= 0 {
		return 0
	}
	n := 0
	for _, r := range records {
		for _, p := range r.Placements {
			if p.Status == state.PlacementActive && p.AssuranceState == state.AssurancePassed &&
				p.NextDueAt != nil && !now.Before(p.NextDueAt.Add(cadence)) {
				n++
			}
		}
	}
	return n
}
