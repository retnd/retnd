package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/obs"
	"github.com/retnd/retnd/core/internal/placement"
	"github.com/retnd/retnd/core/internal/reconcile"
	"github.com/retnd/retnd/core/internal/retention"
	"github.com/retnd/retnd/core/internal/state"
)

// FR-20: the file where this package actually deletes a backup.
//
// retention.go computes classification and touches nothing. This is the
// other side of that split, and everything unusual about the shapes here
// comes from one requirement: an administrator confirms a plan on a screen,
// and some seconds or minutes later something applies it. What must not
// happen in between is the applied plan quietly becoming a different plan.
//
// That is why the instant and the record snapshot are parameters rather than
// things this code reads for itself. GFS tiers are anchored on a civil date,
// so the same journal and the same configuration produce a different and
// entirely correct verdict set either side of a day boundary, and two
// derivations that each read their own clock cannot be compared at all.
// core/service pins one instant and one snapshot and passes both to the
// preview and to the apply, which is what makes "is this still the plan you
// confirmed" a question with an answer. PrunePlan.Records is carried for the
// same reason and only for that caller.
//
// Pinning the decision does not pin the safety check. internal/retention's
// PruneApply re-runs containment, symlink and last-known-good checks against
// the real disk immediately before every delete, so the reviewed thing is the
// decision and the fresh thing is the evidence.
//
// The plan_id, the TTL and the staleness comparison all live in core/service
// and are deliberately invisible here, the same way RunCycle knows nothing
// about an Idempotency-Key header.

// PrunePlan is one backup set's current FR-20 KEEP/DELETE/REFUSE verdict
// set (internal/retention.PruneDecide's/PruneApply's own output), plus the
// exact journal snapshot (Records) that verdict set was computed against.
//
// Records exists for one reason: issue #96 (B3.1)'s preview/apply envelope,
// built on top of this package in core/service, needs to fingerprint
// "which journal rows was this plan computed from" so a later apply call
// can detect the inventory changing out from under a previously-issued
// plan_id before ever calling PruneApply again (see core/service's
// retention.go). This package has no such envelope concept itself, and
// nothing in this package's own callers (cmd/retnd's `retention`
// command) needs Records at all — it is carried here purely so
// core/service does not have to re-query the journal a second time, with
// its own small risk of observing a different snapshot than the one the
// verdicts actually reflect, just to compute that fingerprint.
type PrunePlan struct {
	Set      model.BackupSetID
	Verdicts []retention.PruneVerdict
	Records  []state.Record

	// RetentionIsOverride reports whether this plan was computed under the
	// set's own retention policy rather than the deployment's (issue
	// #333), for the same reason RetentionSetReport carries it: the
	// verdicts alone cannot distinguish an override from a global policy
	// that agrees with it, and the answer changes what an operator should
	// go and edit.
	RetentionIsOverride bool

	// Retention is the resolved policy these verdicts were decided under,
	// whichever of the two it came from. RetentionIsOverride says WHERE
	// it came from; this says WHAT it says, and a preview surface needs
	// both to answer "why is this artifact being deleted": the source
	// tells an operator where to go and edit, the chain tells them what
	// they will find when they get there.
	//
	// It is carried on the plan rather than left to the caller to look up
	// from the config, for the same reason Records is: a second lookup is
	// a second observation, and this one would be a second observation of
	// a configuration that a hot reload can replace between the two.
	Retention config.Retention

	// HomePlan is where these artifacts BELONG, as opposed to whether they
	// are kept (EPIC E FR-27, issue #239). It is the same plan
	// RetentionSetReport carries, on the plan the preview/apply envelope
	// is built over, because a preview has to show every MOVE as well as
	// every deletion before anything runs, and core/service's staleness
	// fingerprint has to cover the moves section or a plan whose moves
	// changed would stay applyable against reasoning nobody reviewed.
	//
	// It is derived from the same verdicts and the same records the
	// verdicts were decided from, in one pass, for the reason
	// RetentionSetReport gives: a second pass would decide against a chain
	// a hot reload could have replaced in between.
	HomePlan retention.HomePlan

	// Slots is each tier's slots under selection: additional
	// (retention.GFSSlots), nil under the overlapping union. Reported, not
	// decided from: the verdicts already carry every keep and every
	// DisplacedBy, so the staleness fingerprint needs nothing from here.
	Slots []retention.GFSTierSlots

	RestorePointRead string

	SetAside []model.ArtifactID
}

// PrunePreview computes set's current FR-20 KEEP/DELETE/REFUSE verdicts via
// internal/retention.PruneDecide, against a freshly-loaded snapshot of the
// journal. Like PruneDecide itself, this performs no mutation whatsoever.
//
// # A sibling to RetentionPreview, not a replacement for it
//
// RetentionPreview (retention.go) reports FR-18/FR-19 classification only
// (KEEP vs "not kept by GFS"); this method (and PruneApply below) is what
// actually wires this package to FR-20's positively-identified,
// symlink-and-traversal-safe local deletion, via internal/retention/
// prune.go's PruneDecide/PruneApply (issue #21). cmd/retnd's
// bare `retention` command still only calls RetentionPreviewAll, which is
// why a preview taken there and one taken through the API can disagree
// about a pruned artifact: this one stats the path and reports REFUSE,
// that one reads classification and goes on reporting DELETE. Its
// `retention apply` verb (issue #602) goes through core/service's
// envelope rather than through either of these methods directly, so the
// CLI-side gap #96/B3.1 left is closed without a second authorisation
// path being opened beside the plan_id one.
func (s *Service) PrunePreview(ctx context.Context, set model.BackupSetID) (PrunePlan, error) {
	return s.PrunePreviewAt(ctx, set, s.now())
}

func (s *Service) PrunePreviewAt(ctx context.Context, set model.BackupSetID, at time.Time) (PrunePlan, error) {
	records, bs, err := s.pruneInputsFor(ctx, set)
	if err != nil {
		return PrunePlan{}, err
	}
	verdicts, err := retention.PruneDecide(at, bs.Retention, bs, records, ActiveMediumFromRecords(records))
	if err != nil {
		return PrunePlan{}, fmt.Errorf("app: prune preview: %s: %w", set, err)
	}
	homePlan, err := s.homePlanFor(at, bs, records)
	if err != nil {
		return PrunePlan{}, fmt.Errorf("app: prune preview: %s: %w", set, err)
	}
	slots, err := retention.GFSSlots(at, bs.Retention, set, records)
	if err != nil {
		return PrunePlan{}, fmt.Errorf("app: prune preview: %s: %w", set, err)
	}
	plan := PrunePlan{Set: set, Verdicts: verdicts, Records: records, RetentionIsOverride: bs.RetentionIsOverride(), Retention: bs.Retention, HomePlan: homePlan, Slots: slots}
	check, ok, err := restorePointToCheck(at, bs, records, verdicts)
	if err != nil {
		return PrunePlan{}, fmt.Errorf("app: prune preview: %s: %w", set, err)
	}
	if ok {
		plan.RestorePointRead = check.sentence
	}
	return plan, nil
}

// PruneApply computes set's current FR-20 verdicts and deletes the local
// file behind every PruneDelete result, via internal/retention.PruneApply.
//
// This method has no plan_id, revision-comparison or staleness concept of
// its own, by design: PruneDecide/PruneApply are re-derived from whatever
// the journal says right now, on every single call, which is exactly what
// core/service's retention envelope (the actual owner of "is the plan a
// caller confirmed still the plan that would run") needs underneath it.
// See core/service/retention.go's own doc for where that comparison and
// the whole immutable-plan-id contract actually lives; this package
// deliberately stays as unaware of an HTTP-facing plan_id as
// SubmitRunCycle's own internal/app.Service.RunCycle call is of an
// Idempotency-Key header.
func (s *Service) PruneApply(ctx context.Context, set model.BackupSetID) (PrunePlan, error) {
	records, _, err := s.pruneInputsFor(ctx, set)
	if err != nil {
		return PrunePlan{}, err
	}
	return s.PruneApplySnapshot(ctx, set, s.now(), records)
}

type RestorePointReading = reconcile.Confirmation

func (s *Service) ReadRestorePoint(ctx context.Context, set model.BackupSetID, at time.Time, records []state.Record) (*RestorePointReading, error) {
	_, bs, ok := s.backupSetConfigFor(set)
	if !ok {
		return nil, &NotFoundError{Kind: "backup set", Name: set.String()}
	}
	verdicts, err := retention.PruneDecide(at, bs.Retention, bs, records, ActiveMediumFromRecords(records))
	if err != nil {
		return nil, fmt.Errorf("app: read restore point: %s: %w", set, err)
	}
	check, ok, err := restorePointToCheck(at, bs, records, verdicts)
	if err != nil || !ok || !check.read {
		return nil, err
	}
	reading, err := reconcile.ReadBeforeDelete(ctx, s.reconcileDeps(), check.rec)
	if err != nil {
		return nil, fmt.Errorf("app: read restore point: %s: %w", set, err)
	}
	return &reading, nil
}

var ErrReadFirst = errors.New("app: the next restore point has to be read before anything is deleted")

func (s *Service) PruneApplySnapshot(ctx context.Context, set model.BackupSetID, at time.Time, records []state.Record) (PrunePlan, error) {
	return s.pruneApply(ctx, set, at, records, nil, false)
}

func (s *Service) PruneApplyAfterRead(ctx context.Context, set model.BackupSetID, at time.Time, records []state.Record, prior *RestorePointReading) (PrunePlan, error) {
	return s.pruneApply(ctx, set, at, records, prior, true)
}

func (s *Service) pruneApply(ctx context.Context, set model.BackupSetID, at time.Time, records []state.Record, prior *RestorePointReading, readOnlyWhatWasRead bool) (PrunePlan, error) {
	src, bs, ok := s.backupSetConfigFor(set)
	if !ok {
		return PrunePlan{}, &NotFoundError{Kind: "backup set", Name: set.String()}
	}
	var verdicts []retention.PruneVerdict
	var setAside []model.ArtifactID
	for {
		hold, quarantined, err := s.confirmRestorePoint(ctx, at, src, bs, records, prior, readOnlyWhatWasRead)
		if errors.Is(err, ErrReadFirst) {
			return PrunePlan{Set: set, Records: records}, ErrReadFirst
		}
		if err != nil {
			return PrunePlan{}, fmt.Errorf("app: prune apply: %s: %w", set, err)
		}
		if quarantined != nil {
			setAside = append(setAside, *quarantined)
			if records, err = s.recordsForRetention(ctx, set); err != nil {
				return PrunePlan{}, fmt.Errorf("app: prune apply: listing %s: %w", set, err)
			}
			if readOnlyWhatWasRead {
				return PrunePlan{Set: set, Records: records, SetAside: setAside}, ErrReadFirst
			}
			continue
		}
		if hold != "" {
			verdicts, err = retention.PruneDecide(at, bs.Retention, bs, records, ActiveMediumFromRecords(records))
			retention.HoldEveryDelete(verdicts, hold)
		} else {
			verdicts, err = retention.PruneApplyRecorded(ctx, at, bs.Retention, bs, records, ActiveMediumFromRecords(records), s.mediumPruner(), s.currentRecord, s.deletionLedger())
		}
		if err != nil {
			return PrunePlan{}, fmt.Errorf("app: prune apply: %s: %w", set, err)
		}
		break
	}
	homePlan, err := s.homePlanFor(at, bs, records)
	if err != nil {
		return PrunePlan{}, fmt.Errorf("app: prune apply: %s: %w", set, err)
	}
	slots, err := retention.GFSSlots(at, bs.Retention, set, records)
	if err != nil {
		return PrunePlan{}, fmt.Errorf("app: prune apply: %s: %w", set, err)
	}
	s.reportRetentionHold(ctx, set, verdicts)
	s.recordRetentionRun(set)
	return PrunePlan{Set: set, Verdicts: verdicts, Records: records, RetentionIsOverride: bs.RetentionIsOverride(), Retention: bs.Retention, HomePlan: homePlan, Slots: slots, SetAside: setAside}, nil
}

func (s *Service) recordsForRetention(ctx context.Context, set model.BackupSetID) ([]state.Record, error) {
	records, err := s.Journal.ListByBackupSet(ctx, set)
	if err != nil {
		return nil, err
	}
	deletions, ok := s.Journal.(interface {
		RetentionDeletedArtifacts(ctx context.Context, set model.BackupSetID) (map[model.ArtifactID]bool, error)
	})
	if !ok {
		return records, nil
	}
	deleted, err := deletions.RetentionDeletedArtifacts(ctx, set)
	if err != nil {
		return nil, err
	}
	kept := records[:0:0]
	for _, rec := range records {
		if deleted[rec.Artifact] && !hasActiveCopy(rec) {
			continue
		}
		kept = append(kept, rec)
	}
	return kept, nil
}

func hasActiveCopy(rec state.Record) bool {
	for _, p := range rec.Placements {
		if p.Status == state.PlacementActive {
			return true
		}
	}
	return false
}

type loggedDeletions struct {
	retention.DeletionLedger
	logger func() *obs.Logger
}

func (l loggedDeletions) ConfirmRetentionDeletion(ctx context.Context, id int64, at time.Time) error {
	err := l.DeletionLedger.ConfirmRetentionDeletion(ctx, id, at)
	if err != nil {
		l.logger().Error(ctx, "confirm-retention-deletion", err)
	}
	return err
}

func (s *Service) deletionLedger() retention.DeletionLedger {
	ledger, ok := s.Journal.(retention.DeletionLedger)
	if !ok {
		return nil
	}
	return loggedDeletions{DeletionLedger: ledger, logger: s.logger}
}

// currentRecord is retention.CurrentRecord over this Service's journal:
// the row as it is now, and its location read from that row's own
// placements the way ActiveMediumFromRecords reads a whole snapshot, so
// the slot holder's state and its location come from one read.
func (s *Service) currentRecord(ctx context.Context, id model.ArtifactID) (state.Record, retention.Location, error) {
	rec, err := s.Journal.Get(ctx, id)
	if err != nil {
		return state.Record{}, retention.Location{}, err
	}
	return rec, ActiveMediumFromRecords([]state.Record{rec})(id), nil
}

// reportRetentionHold logs FR-30's hold once, at warn, when a pass this
// package just applied refused every deletion in a backup set because the
// restore point FR-19 protects has no confirmed readable copy (issue
// #602).
//
// It is the one refusal internal/retention produces that means
// "reconciliation is needed" rather than "retention decided not to delete
// this", and until this existed it reached nothing at all: no log line, no
// event, no alert, only a REFUSE inside a verdict list somebody had to ask
// for. A backup set can sit in it indefinitely, with local copies
// accumulating and every other reading looking normal, until FR-21's
// capacity refusal starts refusing transfers for a reason that names
// neither this set nor this cause.
//
// Once per pass, not once per verdict: the hold is a fact about the SET,
// and every held verdict carries the identical sentence. A pass over a
// thousand artifacts writing a thousand identical warnings is a pass
// nobody reads.
//
// From the apply and never from the preview (PrunePreviewAt deliberately
// does not call this), for the reason obs.Logger.RetentionHold's own doc
// gives: the condition lasts until somebody fixes it, so a preview surface
// that emitted it would write one per dashboard poll for as long as the
// set stayed broken.
func (s *Service) reportRetentionHold(ctx context.Context, set model.BackupSetID, verdicts []retention.PruneVerdict) {
	for _, v := range verdicts {
		if v.HoldReason == "" {
			continue
		}
		s.logger().RetentionHold(ctx, set.String(), v.HoldReason)
		return
	}
}

// homePlanFor is FR-27's home-medium pass over one backup set, computed
// from the same records and the same chain the verdicts beside it were,
// for the reason RetentionPreview states: a second pass could decide under
// a chain a hot reload replaced in between, and the moves would then
// describe a policy that did not produce the verdicts they travel with.
//
// The instant is passed rather than read, because a home is derived from a
// verdict and a verdict is anchored on a civil date: reading a second
// clock here could put an artifact on one side of a day boundary and its
// KEEP/DELETE decision on the other.
func (s *Service) homePlanFor(at time.Time, bs config.BackupSet, records []state.Record) (retention.HomePlan, error) {
	verdicts, _, err := retention.DecideKeep(at, bs.Retention, bs.ID, records)
	if err != nil {
		return retention.HomePlan{}, err
	}
	return retention.PlanHomeMoves(bs.Retention.EffectiveTiers(), verdicts, ActiveMediumFromRecords(records))
}

// mediumPruner is what FR-20's prune deletes an object through, or nil
// when this deployment has no medium to reach.
//
// Nil is the fail-safe: internal/retention turns a nil MediumPruner into a
// REFUSE rather than a pass, so a deployment with no medium store wired up
// cannot delete an object, and a medium-free deployment never reaches the
// branch at all.
func (s *Service) mediumPruner() retention.MediumPruner {
	if s.MediumStore == nil || len(s.Config.StorageMediums) == 0 {
		return nil
	}
	r := &placement.Reclaimer{
		Store:   s.MediumStore,
		Mediums: MediumResolver(s.Config.StorageMediums),
		Now:     s.now,
	}
	// The journal holds the per-copy encryption record. Deleting an
	// encrypted copy needs it (to judge the object by its stored bytes) and
	// needs no key, so it is wired here whether or not key custody is.
	if enc, ok := s.Journal.(interface {
		PlacementEncryption(ctx context.Context, artifact model.ArtifactID, medium string) (state.PlacementEncryption, bool, error)
	}); ok {
		r.Encryption = enc
	}
	return r
}

type restorePointCheck struct {
	rec      state.Record
	read     bool
	hold     string
	sentence string
}

func restorePointToCheck(at time.Time, bs config.BackupSet, records []state.Record, verdicts []retention.PruneVerdict) (restorePointCheck, bool, error) {
	deleting := false
	for _, v := range verdicts {
		deleting = deleting || v.Action == retention.PruneDelete
	}
	if !deleting {
		return restorePointCheck{}, false, nil
	}
	_, lkg, err := retention.DecideKeep(at, bs.Retention, bs.ID, records)
	if err != nil || !lkg.Protected {
		return restorePointCheck{}, false, err
	}
	for _, rec := range records {
		if rec.Artifact != lkg.Artifact {
			continue
		}
		mediums := rec.ActiveMediumPlacements()
		if _, local := rec.ReadableLocalPath(); local || len(mediums) == 0 {
			return restorePointCheck{rec: rec, read: true, sentence: fmt.Sprintf(
				"Before the first delete, %s is read in full and compared with the journal. If it no longer matches, it is quarantined and this plan is made again without it, and if it cannot be read, nothing in this backup set is deleted.",
				rec.Artifact.Name)}, true, nil
		}
		window := bs.Assurance.Revalidation(bs.Revalidation).Interval.Duration()
		names := make([]string, 0, len(mediums))
		for _, p := range mediums {
			if readInFullSince(p, at.Add(-window)) {
				return restorePointCheck{}, false, nil
			}
			names = append(names, p.Medium)
		}
		why := fmt.Sprintf(
			"%s is only on storage medium %s, and no full read of that copy is on record from the last %s",
			rec.Artifact.Name, strings.Join(names, ", "), describeWindow(window))
		return restorePointCheck{rec: rec, hold: why, sentence: "Nothing in this backup set can be deleted yet: " + why + ". Read that copy in full first."}, true, nil
	}
	return restorePointCheck{}, false, nil
}

func readInFullSince(p state.Placement, since time.Time) bool {
	verified := p.ContentVerifiedAt
	if verified == nil && p.VerificationClass == state.VerificationContent {
		verified = p.VerifiedAt
	}
	if verified == nil || verified.Before(since) {
		return false
	}
	badAt, bad := p.BadNewsAt()
	return !bad || (!badAt.IsZero() && !badAt.After(*verified))
}

func describeWindow(d time.Duration) string {
	if days := int(d.Hours() / 24); days == 1 {
		return "day"
	} else if days > 1 {
		return fmt.Sprintf("%d days", days)
	}
	return fmt.Sprintf("%d hour(s)", int(d.Hours()))
}

func (s *Service) reconcileDeps() reconcile.Deps {
	return reconcile.Deps{Journal: s.Journal, Transport: s.Transport, Now: s.Now, Reads: s.Reads}
}

func (s *Service) confirmRestorePoint(ctx context.Context, at time.Time, src config.Source, bs config.BackupSet, records []state.Record, prior *RestorePointReading, readOnlyWhatWasRead bool) (hold string, setAside *model.ArtifactID, err error) {
	verdicts, err := retention.PruneDecide(at, bs.Retention, bs, records, ActiveMediumFromRecords(records))
	if err != nil {
		return "", nil, err
	}
	check, ok, err := restorePointToCheck(at, bs, records, verdicts)
	if err != nil || !ok {
		return "", nil, err
	}
	if !check.read {
		return check.hold, nil, nil
	}
	if readOnlyWhatWasRead && !prior.Covers(check.rec.Artifact) {
		return "", nil, ErrReadFirst
	}
	deps := s.reconcileDeps()
	deps.Prior = prior
	hold, quarantined, err := reconcile.ConfirmBeforeDelete(ctx, deps, sourceFor(s.Config, src, bs), check.rec)
	if hold != "" {
		hold = fmt.Sprintf("the restore point %s could not be read in full right before the delete (%s)", check.rec.Artifact.Name, hold)
	}
	if quarantined {
		setAside = &check.rec.Artifact
	}
	return hold, setAside, err
}

// pruneInputsFor loads the two things PruneDecide/PruneApply both need for
// set: a freshly-loaded snapshot of its journal rows, and its configured
// config.BackupSet (for FR-20's local-root containment check). Returns
// *NotFoundError if set names no backup set in this Service's own loaded
// configuration — the journal may still remember artifacts from a backup
// set an operator has since removed, but FR-20 has nothing to check
// containment against for one, so preview/apply refuse rather than guess.
func (s *Service) pruneInputsFor(ctx context.Context, set model.BackupSetID) ([]state.Record, config.BackupSet, error) {
	records, err := s.recordsForRetention(ctx, set)
	if err != nil {
		return nil, config.BackupSet{}, fmt.Errorf("app: prune: listing %s: %w", set, err)
	}
	_, bs, ok := s.backupSetConfigFor(set)
	if !ok {
		return nil, config.BackupSet{}, &NotFoundError{Kind: "backup set", Name: set.String()}
	}
	return records, bs, nil
}
