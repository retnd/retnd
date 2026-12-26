package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/obs"
	"github.com/retnd/retnd/core/internal/retention"
	"github.com/retnd/retnd/core/internal/snapshotretention"
	"github.com/retnd/retnd/core/internal/state"
)

// This file is the envelope around the one routine in this product that
// deletes an operator's backups: preview what retention would do, show
// it, and delete only after somebody has confirmed that exact thing.
//
// The word doing the work there is "exact". An apply does not replay the
// verdicts the preview computed, and that is not an optimisation, it is
// the safety property. Replaying a cached decision would delete files
// chosen against a picture of the world that has since moved on, which is
// precisely what happens while a confirmation dialog sits open. So apply
// re-derives the plan from scratch and refuses unless what it derives
// still fingerprints identically to what was shown. The guarantee is then
// asserted against the plan itself rather than argued from the handful of
// inputs somebody remembered to compare.
//
// A plan therefore stops being applyable in three different ways, and
// they get three sentinels because they are three different instructions
// to the person holding the mouse: the world moved, so look again; the
// plan is spent or expired, so start over; a cycle is running, so wait a
// moment and send the same plan id again. Reporting the third as
// staleness would send an operator round a preview loop they never needed
// to run.
//
// Plans live in memory, are single-use, and are capped. There is no
// durability requirement to meet: a plan lost to a restart is a plan
// nobody applied, which is the outcome a lost plan should have. The cap
// is there because previewing is a plain read the UI issues on every
// dialog open, while only an apply ever consumes one, so without a
// ceiling the ordinary case (previews nobody applies) grows without bound
// inside the process that is also running the backups.
//
// Applying is serialised against a running cycle through the same
// single-flight lock cycles take. Both move the very journal rows a
// plan's staleness is computed over, and an apply that ran alongside one
// would be deciding against a snapshot that is being rewritten underneath
// it.

// ActionRetentionApply names the durable operation row a confirmed
// retention apply (ApplyRetentionPlan) is recorded under, mirroring
// ActionRunCycle above. Unlike run_cycle, applying a retention plan
// finishes synchronously within the same call (see ApplyRetentionPlan's
// own doc for why), but it is still recorded through the identical
// internal/state.Journal operations table a client can already poll
// GET /api/v1/operations/{id} against, for the same durability and
// auditability reasons run_cycle is (docs/EPIC-B-multi-nas.md §71 WP 3.1's
// own "durable retention operation" bullet).
const ActionRetentionApply = "retention_apply"

// retentionPlanTTL bounds how long a previewed retention plan
// (RetentionPlan) stays applyable, independent of whether its inventory or
// configuration precondition ever actually changes. docs/EPIC-B-multi-nas.md
// §15.6 requires a preview response to carry expires_at, and §29.3 (the UI
// wizard) requires the UI to present it before the administrator confirms;
// this is what keeps a plan that has simply sat open in a confirmation
// dialog for a long time from staying applyable forever. It is a var, not
// a const, so a test can shrink it instead of waiting out the real value
// (mirrors closeDrainTimeout in service.go).
var retentionPlanTTL = 10 * time.Minute

// ErrRetentionPlanStale is returned by ApplyRetentionPlan when the plan
// named by ApplyRetentionRequest.PlanID has expired, or when the backup
// set's inventory or this BackupService's own configuration has changed
// since that plan was computed — docs/EPIC-B-multi-nas.md §15.6's own
// RETENTION_PLAN_STALE contract, and this issue's own required Given/When/
// Then example ("inventory changes before apply ... THEN zero files are
// deleted AND RETENTION_PLAN_STALE is returned"). internal/retention.
// PruneApply is never called on this path: see ApplyRetentionPlan's own
// doc for exactly where this check happens relative to the one call that
// could actually delete anything.
var ErrRetentionPlanStale = errors.New("service: retention plan is stale")

// ErrRetentionPlanNotFound is returned by ApplyRetentionPlan when PlanID
// names no plan this BackupService currently holds: it was never issued by
// PreviewRetention, or it already resolved (applied, found stale, or
// expired) on an earlier ApplyRetentionPlan call. Plans are single-use —
// see ApplyRetentionPlan's own doc.
var ErrRetentionPlanNotFound = errors.New("service: retention plan not found")

// ErrRetentionApplyBusy is returned by ApplyRetentionPlan when a backup
// cycle (RunCycle, scheduled or submitted) is executing on this
// BackupService right now. Applying a plan and running a cycle both move
// the very journal rows the plan's own staleness check is computed over,
// so the two are serialised against each other through the same runOnce
// mutex SubmitRunCycle already uses (see BackupService.runOnce's own doc):
// an apply that arrives mid-cycle is refused outright rather than deciding
// against a snapshot the cycle is in the middle of changing.
//
// Deliberately its OWN sentinel rather than ErrRetentionPlanStale: nothing
// about the plan is wrong, the server is simply busy, the plan_id is NOT
// consumed, and a client can retry the same plan_id in a moment. Reporting
// it as staleness would tell an operator to re-preview when they do not
// need to (this issue's own review, mandatory finding M1).
var ErrRetentionApplyBusy = errors.New("service: a backup cycle is running; retention apply refused")

// maxRetentionPlans caps how many previewed-but-unresolved plans this
// BackupService holds at once. PreviewRetention is a plain authenticated
// GET and the UI issues one on every dialog open, every dependency change
// and every "Review new plan", while a plan is only ever removed by an
// apply that names it — so without a ceiling, previews that are never
// applied (the normal case) accumulate for the life of the process, in the
// daemon that is also running the backups (this issue's own review,
// mandatory finding M8).
//
// Eviction is oldest-first and can in principle evict a plan an operator
// is still reading; that surfaces as ErrRetentionPlanNotFound on apply,
// which is the safe direction (re-preview and re-confirm), and the cap is
// far above any plausible number of confirmation dialogs open at once.
const maxRetentionPlans = 64

// RetentionArtifactVerdict is one managed artifact's FR-18/FR-19/FR-20
// classification within a RetentionPlan: internal/retention.PruneVerdict,
// translated into the plain, provider-agnostic shape this package's own
// contract requires past this boundary (see service.go's package doc —
// nothing from internal/retention's own vocabulary, PruneAction included,
// is exposed directly).
type RetentionArtifactVerdict struct {
	Artifact string

	// Action is "KEEP", "DELETE" or "REFUSE" — internal/retention.
	// PruneAction's own three values, as plain strings.
	Action string

	// Medium is WHERE the copy this verdict is about lives (EPIC E
	// FR-30, issue #239): "local", or the id of a configured storage
	// medium. It is empty only when nothing could confirm the location,
	// which internal/retention always reports as a REFUSE.
	//
	// FR-30 asks the mandatory dry-run to explain per-artifact where a
	// deletion would happen, not only whether, and this is that answer
	// on the surface an operator confirms from. "Delete 40 artifacts"
	// means something very different when half of them are objects in a
	// bucket somebody else pays for.
	Medium string

	Reason string

	// Tiers lists which GFS tier(s) (and/or "LAST_KNOWN_GOOD") kept this
	// artifact, each paired with which of FR-18's two placements selected
	// it there; empty for a DELETE or REFUSE verdict.
	Tiers []RetentionTierSelection

	// DisplacedBy is set on a DELETE under selection: additional only: the
	// name of the backup that took this one's slot, which the apply checks
	// again immediately before deleting (#1699).
	DisplacedBy string
}

// RetentionTierSlots is one tier's slots under selection: additional
// (internal/retention.GFSTierSlots): Keep slots in all, the filled ones
// first, newest bucket first.
type RetentionTierSlots struct {
	Tier        string
	Granularity string
	Keep        int
	Slots       []RetentionSlot
}

// RetentionSlot is one slot. An empty slot carries only Slot.
type RetentionSlot struct {
	Slot int
	// Backup is the artifact name, or the snapshot id on the snapshot
	// preview, and RunID is that snapshot's run.
	Backup string
	RunID  string
	// Bucket is the bucket's first calendar day and Date the day the
	// backup was placed on, both YYYY-MM-DD in the policy's timezone.
	Bucket string
	Date   string
}

// toRetentionTierSlots projects the engine's slots. runOf names a slot
// holder's run on the snapshot preview, and is nil for artifacts.
func toRetentionTierSlots(in []retention.GFSTierSlots, runOf map[string]string) []RetentionTierSlots {
	if in == nil {
		return nil
	}
	out := make([]RetentionTierSlots, 0, len(in))
	for _, ts := range in {
		t := RetentionTierSlots{Tier: string(ts.Tier), Granularity: ts.Granularity, Keep: ts.Keep, Slots: make([]RetentionSlot, 0, len(ts.Slots))}
		for _, s := range ts.Slots {
			slot := RetentionSlot{Slot: s.Number, Bucket: s.Bucket, Date: s.Date}
			if s.Artifact != nil {
				slot.Backup = s.Artifact.Name
				slot.RunID = runOf[s.Artifact.Name]
			}
			t.Slots = append(t.Slots, slot)
		}
		out = append(out, t)
	}
	return out
}

// RetentionTierSelection is one tier's claim on an artifact within a
// RetentionArtifactVerdict: internal/retention.GFSTierSelection, as two
// plain strings (see service.go's package doc — nothing from that
// package's own vocabulary is exposed directly past this boundary).
//
// The pair travels together rather than as a tier list beside a placement
// list, and rather than as one placement per verdict, because one
// artifact can be selected by DAILY through one placement and by MONTHLY
// through the other (issue #218). A per-verdict attribution would be
// wrong in exactly that case, which is the case an operator is reading
// the preview to understand.
type RetentionTierSelection struct {
	// Tier is internal/retention.GFSTier's own value: a configured tier
	// name upper-cased, or the reserved "LAST_KNOWN_GOOD". The set is
	// open, because FR-18's chain is operator-defined.
	Tier string

	// SelectedBy is internal/retention.GFSSelectedBy's own value:
	// "DISCOVERY", "PRODUCER", "BOTH", or "PROTECTION" for FR-19's term,
	// which is not a placement at all.
	SelectedBy string
}

// RetentionMove is one artifact a retention pass worked out is not on
// the medium its chain says it belongs on: internal/retention.HomeMove,
// as three plain strings (see service.go's package doc — nothing from
// that package's own vocabulary crosses this boundary).
//
// FR-27's home rule is the whole content of it: the first tier in chain
// order that currently selects an artifact names its home. A move is a
// statement about placement and nothing else — planning one never adds an
// artifact to KEEP and never removes one — which is why it travels beside
// the verdicts rather than inside them.
type RetentionMove struct {
	Artifact string

	// FromMedium is where the artifact's one ACTIVE placement is today,
	// and ToMedium is the medium its home tier names. They are always
	// different: an artifact already at home is not a move.
	FromMedium string
	ToMedium   string
}

// OnStorageMedium reports whether the copy this verdict is about lives on
// a configured storage medium rather than on the implicit local one.
//
// It is asked here rather than by a caller comparing Medium against the
// literal "local", because that literal is a reserved id this package
// owns: a caller that spells it has quietly acquired a second copy of an
// identifier it was never told about, and one product has to decide what
// local means (the same reasoning Placement.MediumType's own doc gives,
// placements.go).
//
// It is false for the two REFUSE shapes that establish nothing at all, a
// location the journal records twice and an artifact whose local path
// could not be resolved, because neither of those is a copy on a medium
// either. See RetentionArtifactVerdict.Medium.
func (v RetentionArtifactVerdict) OnStorageMedium() bool {
	return v.Medium != "" && v.Medium != config.MediumLocal
}

// RetentionPlan is docs/EPIC-B-multi-nas.md §15.6's own preview/apply
// response shape. PreviewRetention returns one; so does ApplyRetentionPlan
// on success, re-expressing the exact plan that was just applied the same
// way a preview would have been, so a caller never has to reconcile two
// different response shapes for "what would happen" versus "what
// happened".
type RetentionPlan struct {
	PlanID            string
	BackupSetID       string
	InventoryRevision string
	ConfigRevision    string
	ExpiresAt         time.Time
	KeepCount         int
	DeleteCount       int
	ReclaimBytes      int64
	Verdicts          []RetentionArtifactVerdict

	// Moves is every artifact this plan would relocate, in verdict order
	// (EPIC E FR-27/FR-30, issue #239). It is empty for a deployment
	// that declares no storage medium, which is every deployment before
	// this EPIC, and that is asserted rather than argued from the chain:
	// see omitPlacementInAMediumFreeDeployment.
	//
	// It is on the plan rather than behind a second call for the same
	// reason Retention is: an apply is confirmed against a plan_id, and
	// what that plan_id commits to has to be the whole of what was
	// shown. A moves section fetched separately could be rendered beside
	// verdicts it does not belong to.
	Moves []RetentionMove

	// UnconfirmedPlacements names every artifact whose current location
	// could not be established, in verdict order. No move is planned for
	// one, and that is exactly why the list exists rather than the
	// artifact being quietly skipped: "I could not confirm where this
	// is" and "this is already where it belongs" produce the same
	// silence and are not the same claim.
	//
	// The two shapes that produce it are an artifact with no ACTIVE
	// placement at all and one with more than one, which is a move
	// already in flight.
	//
	// It is empty for a deployment that declares no storage medium, and
	// that emptiness is the load-bearing half rather than a side effect
	// of there being nothing to say: the first shape describes every
	// artifact ingested before FR-29's placement table existed. See
	// omitPlacementInAMediumFreeDeployment.
	UnconfirmedPlacements []string

	// OperationID names the durable operation row (ActionRetentionApply)
	// this apply was recorded under, pollable through the same
	// GetOperation/GET /api/v1/operations/{id} surface run_cycle already
	// is. Empty on a plan PreviewRetention returns: a preview creates no
	// operation, only an apply does.
	OperationID string

	// Retention is the policy these verdicts were decided under, and
	// RetentionIsOverride says whether that policy is this backup set's
	// own or the deployment's (issue #333).
	//
	// Both are on the plan rather than left to a second call because the
	// question a preview is being read to answer is "why is this artifact
	// about to be deleted", and that has a different answer, and a
	// different fix, depending on which policy was in force. A client
	// that fetched the attribution separately could render a chain beside
	// the wrong source: a plan is pinned to the configuration revision it
	// was computed against, and a second read is not.
	//
	// Retention is the RESOLVED policy (tiers expanded, calendar
	// inherited), which is the only form that can be shown beside a
	// verdict without the reader having to resolve it themselves.
	Retention           RetentionSettings
	RetentionIsOverride bool

	// Slots is each tier's slots under selection: additional, in chain
	// order, and nil under the overlapping union (#1699). It is on the plan
	// for Retention's reason: it describes the same decision, so it has to
	// come from the same pass.
	Slots []RetentionTierSlots

	RestorePointRead string

	SetAside []string

	Running bool
}

// ApplyRetentionRequest is what a caller submits to ApplyRetentionPlan.
type ApplyRetentionRequest struct {
	// PlanID must name a plan PreviewRetention previously issued that has
	// not yet been applied, found stale, or expired.
	PlanID string

	// Source and Set name the backup set the caller believes PlanID
	// belongs to — the {source}/{set} an HTTP caller was routed by
	// (apps/common/webhost/router.go), not a hint. ApplyRetentionPlan
	// refuses, and consumes nothing, when they disagree with the backup
	// set the plan was actually issued for. plan_id alone already makes
	// the acting backup set impossible to spoof by editing a URL, so this
	// is not the defence against an attacker; it is the cheap cross-check
	// against the far likelier case of a client bug or stale component
	// state submitting the right-looking plan id for the wrong set (this
	// issue's own review, mandatory findings M3/M5).
	Source string
	Set    string

	Actor string

	Detach bool
}

// retentionPlanRecord is one previewed plan's bookkeeping: enough to
// detect staleness (inventoryRevision, configRevision, expiresAt) and to
// know which backup set to re-run PruneApply against. It deliberately does
// NOT keep the previewed verdicts themselves: ApplyRetentionPlan re-derives
// them fresh from internal/retention.PruneApply once it has confirmed
// nothing this plan depended on has changed — see that method's own doc
// for why re-deriving, rather than replaying a cached verdict set, is
// still "applying the exact plan the administrator reviewed" and not a
// second, possibly-divergent decision.
type retentionPlanRecord struct {
	planID            string
	set               model.BackupSetID
	inventoryRevision string
	baseline          []state.Record
	configRevision    string

	// reviewedRevision fingerprints the whole plan PreviewRetention
	// actually showed the administrator: the verdicts and, since EPIC E
	// (#239), the moves section beside them (computeReviewedRevision).
	// This is the record's whole answer to "is what would run still what
	// was reviewed": ApplyRetentionPlan re-derives the plan at apply time
	// and refuses unless the fingerprint still matches, so the guarantee
	// is asserted rather than argued from the inputs it happens to have
	// fingerprinted (this issue's own review, mandatory finding M1).
	reviewedRevision string

	createdAt time.Time
	expiresAt time.Time

	snapshot bool
	verdicts []snapshotretention.Verdict
}

// PreviewRetention computes backup set source/set's current FR-18/FR-19/
// FR-20 retention plan via internal/app.Service.PrunePreview (itself a
// thin wrapper over internal/retention.PruneDecide — see that method's own
// doc), and issues it a fresh, immutable plan_id. It touches nothing:
// PruneDecide's own no-mutation contract holds all the way up to this
// boundary.
//
// The returned plan is also stored, keyed by its own PlanID, so a later
// ApplyRetentionPlan call naming that PlanID can compare its own freshly
// observed inventory/configuration against exactly what THIS call saw,
// rather than against whatever the caller might claim it saw.
func (b *BackupService) PreviewRetention(ctx context.Context, source, set string) (RetentionPlan, error) {
	id, err := model.NewBackupSetID(source, set)
	if err != nil {
		return RetentionPlan{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}

	// One atomic read of {inner, revision} up front, exactly as
	// SubmitRunCycle does (operations.go): the configuration revision this
	// plan records as its own must be the revision of the very
	// internal/app.Service that computed it, never one from a hot-reload
	// that landed in between (see BackupService.state's own doc). Reading
	// the two separately is precisely the mismatched pair configState
	// exists to make impossible, and here it would mean recording a
	// staleness baseline no observation ever actually saw.
	st := b.state.Load()

	// One instant, read once and passed down, for the same reason
	// {inner, revision} is read once: the civil date the GFS tier spans
	// are anchored on is as much an input to this plan as the journal and
	// the configuration are (internal/retention/gfs.go), so it is recorded
	// alongside them rather than left to whichever clock reading each
	// layer happens to take. See ApplyRetentionPlan's own doc.
	previewedAt := now()

	plan, err := st.inner.PrunePreviewAt(ctx, id, previewedAt)
	if err != nil {
		var nf *app.NotFoundError
		if errors.As(err, &nf) {
			return RetentionPlan{}, fmt.Errorf("%w: %s", ErrBackupSetNotFound, id)
		}
		// Deliberately not %w-wrapped with err: err may originate from the
		// state layer (a SQLite failure) and this method's contract is
		// that nothing from that layer's vocabulary crosses this boundary
		// — see SubmitRunCycle's identical reasoning in operations.go.
		return RetentionPlan{}, fmt.Errorf("service: preview retention: an internal error occurred")
	}

	return b.newRetentionPlan(id, st.revision, previewedAt, declaresAStorageMedium(st.inner.Config), plan), nil
}

// newRetentionPlan issues plan a fresh plan_id, records its bookkeeping
// for ApplyRetentionPlan's later staleness check, and returns the plain
// RetentionPlan shape this package hands to callers outside core/.
//
// configRevision is passed in rather than re-read from b.state here, so it
// is guaranteed to be the revision of the exact configState whose inner
// produced plan: see PreviewRetention's own doc for why re-reading would
// reopen the mismatched-pair window.
func (b *BackupService) newRetentionPlan(set model.BackupSetID, configRevision string, created time.Time, mediumsDeclared bool, plan app.PrunePlan) RetentionPlan {
	planID := "retplan_" + uuid.New().String()
	inventoryRevision := computeInventoryRevision(plan.Records)
	expiresAt := created.Add(retentionPlanTTL)

	b.retentionMu.Lock()
	b.evictRetentionPlansLocked(created, false)
	b.retentionPlans[planID] = retentionPlanRecord{
		planID:            planID,
		set:               set,
		inventoryRevision: inventoryRevision,
		baseline:          plan.Records,
		configRevision:    configRevision,
		reviewedRevision:  computeReviewedRevision(plan),
		createdAt:         created,
		expiresAt:         expiresAt,
	}
	b.retentionMu.Unlock()

	return summarizeRetentionPlan(set, planID, inventoryRevision, configRevision, expiresAt, "", mediumsDeclared, plan)
}

// evictRetentionPlansLocked makes room for one more plan: it drops every
// record that has already expired (an expired plan is unapplyable, so it
// is pure dead weight), and then, if the store is still at its ceiling,
// the oldest remaining records until it is not. Called with retentionMu
// held, from the one place a record is ever added — see maxRetentionPlans'
// own doc for why a sweeper hanging off the existing critical section is
// the whole fix rather than a background goroutine.
func (b *BackupService) evictRetentionPlansLocked(nowT time.Time, snapshot bool) {
	for id, rec := range b.retentionPlans {
		if nowT.After(rec.expiresAt) {
			delete(b.retentionPlans, id)
		}
	}

	sameKind := 0
	for _, rec := range b.retentionPlans {
		if rec.snapshot == snapshot {
			sameKind++
		}
	}
	for sameKind >= maxRetentionPlans {
		oldestID := ""
		var oldestAt time.Time
		for id, rec := range b.retentionPlans {
			if rec.snapshot != snapshot {
				continue
			}
			if oldestID == "" || rec.createdAt.Before(oldestAt) {
				oldestID, oldestAt = id, rec.createdAt
			}
		}
		if oldestID == "" {
			return
		}
		delete(b.retentionPlans, oldestID)
		sameKind--
	}
}

func (b *BackupService) ApplyRetentionPlan(ctx context.Context, req ApplyRetentionRequest) (RetentionPlan, error) {
	run, err := b.startRetentionApply(req)
	if err != nil {
		return RetentionPlan{}, err
	}
	select {
	case <-run.started:
	case <-ctx.Done():
		return RetentionPlan{}, ctx.Err()
	}
	if run.startErr != nil {
		return RetentionPlan{}, run.startErr
	}
	var grace <-chan time.Time
	if req.Detach {
		grace = time.After(detachGrace)
	}
	select {
	case <-run.done:
		return run.result, run.err
	case <-grace:
		running := run.initial
		running.Running = true
		return running, nil
	case <-ctx.Done():
		return RetentionPlan{}, ctx.Err()
	}
}

type retentionRun struct {
	set      model.BackupSetID
	started  chan struct{}
	done     chan struct{}
	startErr error
	initial  RetentionPlan
	result   RetentionPlan
	err      error
}

func (b *BackupService) startRetentionApply(req ApplyRetentionRequest) (*retentionRun, error) {
	if req.PlanID == "" {
		return nil, fmt.Errorf("%w: retention apply requires a plan_id", ErrInvalidRequest)
	}
	want, err := model.NewBackupSetID(req.Source, req.Set)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}

	b.retentionMu.Lock()
	if run, ok := b.retentionRuns[req.PlanID]; ok {
		b.retentionMu.Unlock()
		return joinRetentionRun(run, req, want)
	}
	b.retentionMu.Unlock()

	if !b.runOnce.TryLock() {
		return nil, fmt.Errorf("%w: backup set %s", ErrRetentionApplyBusy, want)
	}
	b.runOnce.Unlock()

	b.retentionMu.Lock()
	if run, ok := b.retentionRuns[req.PlanID]; ok {
		b.retentionMu.Unlock()
		return joinRetentionRun(run, req, want)
	}
	stored, err := b.claimRetentionPlanLocked(req.PlanID, want, false)
	if err != nil {
		b.retentionMu.Unlock()
		return nil, err
	}
	run := &retentionRun{set: stored.set, started: make(chan struct{}), done: make(chan struct{})}
	b.retentionRuns[req.PlanID] = run
	b.retentionMu.Unlock()

	if err := b.beginRetentionApply(req, stored, run); err != nil {
		run.startErr = err
		run.err = err
		b.finishRetentionRun(req.PlanID, run)
		close(run.started)
	}
	return run, nil
}

func joinRetentionRun(run *retentionRun, req ApplyRetentionRequest, want model.BackupSetID) (*retentionRun, error) {
	if run.set != want {
		return nil, fmt.Errorf("%w: plan %s was not issued for backup set %s", ErrInvalidRequest, req.PlanID, want)
	}
	if !req.Detach {
		return nil, fmt.Errorf("%w: plan %s is already being applied", ErrRetentionPlanNotFound, req.PlanID)
	}
	return run, nil
}

func (b *BackupService) finishRetentionRun(planID string, run *retentionRun) {
	b.retentionMu.Lock()
	delete(b.retentionRuns, planID)
	b.retentionMu.Unlock()
	close(run.done)
}

func (b *BackupService) beginRetentionApply(req ApplyRetentionRequest, stored retentionPlanRecord, run *retentionRun) error {
	nowT := now()
	if nowT.After(stored.expiresAt) {
		return fmt.Errorf("%w: plan %s expired at %s", ErrRetentionPlanStale, req.PlanID, stored.expiresAt.Format(time.RFC3339))
	}

	st := b.state.Load()
	if st.revision != stored.configRevision {
		return fmt.Errorf("%w: backup set %s changed since plan %s was previewed", ErrRetentionPlanStale, stored.set, req.PlanID)
	}

	current, err := st.inner.PrunePreviewAt(b.ctx, stored.set, nowT)
	if err != nil {
		return fmt.Errorf("service: apply retention: an internal error occurred")
	}
	if decidingChanged(stored.baseline, current.Records) ||
		computeReviewedRevision(current) != stored.reviewedRevision {
		return fmt.Errorf("%w: backup set %s changed since plan %s was previewed", ErrRetentionPlanStale, stored.set, req.PlanID)
	}

	opID := "op_" + uuid.New().String()
	outcome, err := b.journal.CreateOperation(b.ctx, state.OperationRequest{
		OperationID:    opID,
		IdempotencyKey: "retention_apply_" + req.PlanID,
		Actor:          req.Actor,
		BackupSet:      stored.set.String(),
		ConfigRevision: st.revision,
		Action:         ActionRetentionApply,
		Parameters:     fmt.Sprintf(`{"plan_id":%q}`, req.PlanID),
		CreatedAt:      nowT,
	})
	if err != nil {
		return fmt.Errorf("service: apply retention: an internal error occurred")
	}
	if !outcome.Created {
		return fmt.Errorf("%w: plan %s was already applied", ErrRetentionPlanNotFound, req.PlanID)
	}
	if err := b.journal.MarkOperationRunning(context.Background(), opID, now()); err != nil {
		b.logger.Error(context.Background(), "mark-retention-apply-running", err)
	}

	run.initial = summarizeRetentionPlan(stored.set, req.PlanID, stored.inventoryRevision, stored.configRevision, stored.expiresAt, opID, declaresAStorageMedium(st.inner.Config), current)
	close(run.started)
	b.wg.Add(1)
	go b.executeRetentionApply(req, run, st, stored, nowT, current, opID)
	return nil
}

func (b *BackupService) executeRetentionApply(req ApplyRetentionRequest, run *retentionRun, st *configState, stored retentionPlanRecord, at time.Time, current app.PrunePlan, opID string) {
	defer b.wg.Done()
	defer b.finishRetentionRun(req.PlanID, run)
	defer func() {
		if r := recover(); r != nil {
			b.logger.Error(context.Background(), "execute-retention-apply-panic", fmt.Errorf("recovered panic: %v", r))
			b.failRetentionApply(run, opID, fmt.Errorf("service: apply retention: an internal error occurred"), "an internal error occurred while applying retention, "+b.whatWasDeleted(opID))
		}
	}()

	if err := b.noteRetentionDeletes(opID, nil); err != nil {
		b.logger.Error(context.Background(), "note-retention-deletes", err)
		b.failRetentionApply(run, opID, fmt.Errorf("service: apply retention: an internal error occurred"), "the progress of this apply could not be noted first, so no files were deleted")
		return
	}
	records := current.Records
	baseline := stored.baseline
	var setAside []model.ArtifactID
	for pass := 0; pass <= len(current.Records)+1; pass++ {
		reading, err := st.inner.ReadRestorePoint(b.ctx, stored.set, at, records)
		if err != nil {
			b.failRetentionApply(run, opID, fmt.Errorf("service: apply retention: an internal error occurred"), "an internal error occurred while reading the restore point, so no files were deleted")
			return
		}
		next, done := b.applyAfterRead(run, st, stored, at, opID, reading, baseline, pass == 0, &setAside)
		if done {
			return
		}
		records, baseline = next, next
	}
	b.failRetentionApply(run, opID, fmt.Errorf("service: apply retention: no restore point could be confirmed"), "no restore point could be confirmed, so no files were deleted")
}

func (b *BackupService) applyAfterRead(run *retentionRun, st *configState, stored retentionPlanRecord, at time.Time, opID string, reading *app.RestorePointReading, baseline []state.Record, first bool, setAside *[]model.ArtifactID) (next []state.Record, done bool) {
	for !b.runOnce.TryLock() {
		select {
		case <-b.ctx.Done():
			b.failRetentionApply(run, opID, fmt.Errorf("service: apply retention: the service is stopping"), "the service stopped before the delete, so no files were deleted")
			return nil, true
		case <-time.After(retentionLockPoll):
		}
	}
	defer b.runOnce.Unlock()

	stale := func() error {
		return fmt.Errorf("%w: backup set %s changed while its restore point was being read, so nothing was deleted", ErrRetentionPlanStale, stored.set)
	}
	if b.state.Load().revision != stored.configRevision {
		b.failRetentionApply(run, opID, stale(), "RETENTION_PLAN_STALE: the configuration changed while the restore point was being read, so nothing was deleted")
		return nil, true
	}
	again, err := st.inner.PrunePreviewAt(b.ctx, stored.set, at)
	if err != nil {
		b.failRetentionApply(run, opID, fmt.Errorf("service: apply retention: an internal error occurred"), "an internal error occurred while applying retention, so no files were deleted")
		return nil, true
	}
	if decidingChanged(baseline, again.Records) || (first && computeReviewedRevision(again) != stored.reviewedRevision) {
		b.failRetentionApply(run, opID, stale(), "RETENTION_PLAN_STALE: the backup set changed while the restore point was being read, so nothing was deleted")
		return nil, true
	}

	if err := b.noteRetentionDeletes(opID, plannedDeletes(again)); err != nil {
		b.logger.Error(context.Background(), "note-retention-deletes", err)
		b.failRetentionApply(run, opID, fmt.Errorf("service: apply retention: an internal error occurred"), "the files this apply would delete could not be noted first, so no files were deleted")
		return nil, true
	}
	applied, err := st.inner.PruneApplyAfterRead(state.WithOperation(b.ctx, opID), stored.set, at, again.Records, reading)
	if errors.Is(err, app.ErrReadFirst) {
		if err := b.noteRetentionDeletes(opID, nil); err != nil {
			b.logger.Error(context.Background(), "note-retention-deletes", err)
		}
		*setAside = append(*setAside, applied.SetAside...)
		return applied.Records, false
	}
	if err != nil {
		b.failRetentionApply(run, opID, fmt.Errorf("service: apply retention: an internal error occurred"), "an internal error occurred while applying retention, some files may already have been deleted: "+strings.Join(plannedDeletes(again), ", "))
		return nil, true
	}
	applied.SetAside = append(*setAside, applied.SetAside...)
	b.invalidateRetentionPlansFor(stored.set)
	run.result = summarizeRetentionPlan(stored.set, run.initial.PlanID, stored.inventoryRevision, stored.configRevision, stored.expiresAt, opID, declaresAStorageMedium(st.inner.Config), applied)
	if err := b.journal.CompleteOperation(context.Background(), opID, now(), summarizeRetentionApply(run.result)); err != nil {
		b.logger.Error(context.Background(), "complete-retention-apply", err)
	}
	return nil, true
}

func interruptedRetentionApplies(journal *state.Journal, logger *obs.Logger) {
	ops, err := journal.ListOperations(context.Background(), 500)
	if err != nil {
		logger.Error(context.Background(), "list-interrupted-retention-applies", err)
		return
	}
	for _, op := range ops {
		if (op.Action != ActionRetentionApply && op.Action != ActionSnapshotRetentionApply) || (op.Status != state.OperationQueued && op.Status != state.OperationRunning) {
			continue
		}
		reason := "interrupted by restart, " + deletedSentence(op.Result)
		if op.Action == ActionSnapshotRetentionApply {
			reason = "interrupted by restart, some snapshots may already have been deleted; open the retention plan again to see what is left"
		}
		if err := journal.FailOperation(context.Background(), op.OperationID, now(), reason); err != nil {
			logger.Error(context.Background(), "fail-interrupted-retention-apply", err)
		}
		settleInterruptedDeletes(journal, logger, op.OperationID)
	}
}

func settleInterruptedDeletes(journal *state.Journal, logger *obs.Logger, operationID string) {
	open, err := journal.OpenRetentionIntents(context.Background(), operationID)
	if err != nil {
		logger.Error(context.Background(), "list-interrupted-retention-deletes", err)
		return
	}
	for _, intent := range open {
		if intent.Medium != state.MediumLocal {
			if err := journal.WithdrawRetentionIntent(context.Background(), intent.ID); err != nil {
				logger.Error(context.Background(), "settle-interrupted-retention-delete", err)
			}
			continue
		}
		_, statErr := os.Stat(intent.Location)
		switch {
		case errors.Is(statErr, fs.ErrNotExist):
			err = journal.ConfirmRetentionDeletion(context.Background(), intent.ID, now())
		case statErr == nil:
			err = journal.WithdrawRetentionIntent(context.Background(), intent.ID)
		default:
			continue
		}
		if err != nil {
			logger.Error(context.Background(), "settle-interrupted-retention-delete", err)
		}
	}
}

func (b *BackupService) whatWasDeleted(opID string) string {
	op, err := b.journal.GetOperation(context.Background(), opID)
	if err != nil {
		return "some files may have been deleted"
	}
	return deletedSentence(op.Result)
}

func deletedSentence(progress string) string {
	var noted struct {
		Deleting []string `json:"deleting"`
	}
	if json.Unmarshal([]byte(progress), &noted) != nil || noted.Deleting == nil {
		return "some files may have been deleted"
	}
	if len(noted.Deleting) == 0 {
		return "so no files were deleted"
	}
	return "some files may already have been deleted: " + strings.Join(noted.Deleting, ", ")
}

func plannedDeletes(plan app.PrunePlan) []string {
	var names []string
	for _, v := range plan.Verdicts {
		if v.Action == retention.PruneDelete {
			names = append(names, v.Artifact.Name)
		}
	}
	sort.Strings(names)
	return names
}

func (b *BackupService) noteRetentionDeletes(opID string, names []string) error {
	if names == nil {
		names = []string{}
	}
	progress, err := json.Marshal(struct {
		Deleting []string `json:"deleting"`
	}{names})
	if err != nil {
		return err
	}
	return b.journal.RecordOperationProgress(context.Background(), opID, string(progress))
}

func (b *BackupService) failRetentionApply(run *retentionRun, opID string, err error, reason string) {
	run.err = err
	if failErr := b.journal.FailOperation(context.Background(), opID, now(), reason); failErr != nil {
		b.logger.Error(context.Background(), "fail-retention-apply", failErr)
	}
}

const (
	retentionLockPoll = 200 * time.Millisecond
	detachGrace       = time.Second
)

// claimRetentionPlan takes ownership of planID: it looks the record up and
// removes it in ONE critical section, so of two concurrent callers naming
// the same plan_id exactly one is handed the record and the other gets
// ErrRetentionPlanNotFound. Looking up and removing in two separate
// critical sections (with the destructive work in between) is the
// check-then-act shape that let both callers proceed.
//
// want is the backup set the caller says the plan belongs to: a mismatch
// refuses with ErrInvalidRequest and leaves the plan claimable, since the
// caller submitted the wrong plan for this backup set rather than a plan
// that is in any way wrong. See ApplyRetentionRequest.Source's own doc.
func (b *BackupService) claimRetentionPlan(planID string, want model.BackupSetID, snapshot bool) (retentionPlanRecord, error) {
	b.retentionMu.Lock()
	defer b.retentionMu.Unlock()
	return b.claimRetentionPlanLocked(planID, want, snapshot)
}

func (b *BackupService) claimRetentionPlanLocked(planID string, want model.BackupSetID, snapshot bool) (retentionPlanRecord, error) {
	stored, ok := b.retentionPlans[planID]
	if !ok || stored.snapshot != snapshot {
		return retentionPlanRecord{}, fmt.Errorf("%w: %s", ErrRetentionPlanNotFound, planID)
	}
	if stored.set != want {
		return retentionPlanRecord{}, fmt.Errorf("%w: plan %s was not issued for backup set %s", ErrInvalidRequest, planID, want)
	}
	delete(b.retentionPlans, planID)
	return stored, nil
}

// invalidateRetentionPlansFor drops every plan this BackupService still
// holds for set — see ApplyRetentionPlan's own "A successful apply
// invalidates this backup set's other plans" doc.
func (b *BackupService) invalidateRetentionPlansFor(set model.BackupSetID) {
	b.retentionMu.Lock()
	defer b.retentionMu.Unlock()
	for id, rec := range b.retentionPlans {
		if rec.set == set {
			delete(b.retentionPlans, id)
		}
	}
}

// computeReviewedRevision fingerprints everything a retention plan showed,
// or would show: the answer to "is what would run still exactly what was
// reviewed", independent of which input moved to change it. Deliberately
// hashes every field of every verdict (the action, the path, the medium,
// the tiers that kept it and the human reason each one carries), not just
// the artifacts selected for deletion, for the same reason
// computeInventoryRevision hashes whole records: a plan going stale too
// often is the cheap failure, and a plan staying applyable while the
// operator's reviewed reasoning no longer holds is the expensive one.
//
// # Why the moves section is in here (EPIC E FR-27, issue #239)
//
// Since this EPIC a plan is not only a list of deletions. It also says
// which artifacts are not on the medium their chain says they belong on,
// and an operator confirming a plan_id is confirming that too. Every
// input the moves section is derived from is, today, also an input to one
// of the other two revisions, so a divergence would probably be caught
// transitively. "Probably, transitively" is exactly the argument this
// function's own mandatory finding M1 rejected for the verdicts: the
// guarantee is about the reviewed OUTPUT, so the reviewed output is what
// gets hashed, and it keeps holding when a later change adds an input
// nobody thought to fingerprint.
//
// Sorted by artifact id first, so this is a fingerprint of the verdict
// SET and not of whatever order internal/retention happened to emit it in.
// The moves keep the order they were planned in, which is verdict order,
// and is therefore already a function of the same sort.
func computeReviewedRevision(plan app.PrunePlan) string {
	sorted := append([]retention.PruneVerdict(nil), plan.Verdicts...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Artifact.String() < sorted[j].Artifact.String() })

	b, err := json.Marshal(struct {
		Verdicts []retention.PruneVerdict
		Home     retention.HomePlan
	}{sorted, plan.HomePlan})
	if err != nil {
		// See computeInventoryRevision's identical reasoning below:
		// PruneVerdict and HomePlan are plain data, and a Marshal failure
		// here is a programmer error to notice loudly rather than paper
		// over with a fallback revision that would silently never change.
		panic(fmt.Sprintf("service: computing reviewed revision: %v", err))
	}
	sum := sha256.Sum256(b)
	return "vdt_" + hex.EncodeToString(sum[:])[:16]
}

// summarizeRetentionPlan translates one internal/app.PrunePlan (and the
// plan_id/revision/expiry bookkeeping that goes with it, from whichever of
// PreviewRetention or ApplyRetentionPlan is calling) into the plain
// RetentionPlan shape this package hands to callers outside core/.
//
// ReclaimBytes sums Transfer.BytesTransferred (internal/state.Record) over
// every PruneDelete verdict: the number of bytes this backup set's own
// completed transfer step actually wrote for that artifact, which for a
// managed, completed local artifact (the only kind PruneDecide ever
// classifies at all — see that function's own doc) is the artifact's
// local file size at commit time. An artifact with no recorded Transfer
// result (defensive only: DecideKeep/PruneDecide never classify anything
// outside the managed-complete states, which by construction cannot exist
// without one) contributes zero rather than guessing.
//
// mediumsDeclared says whether this deployment declares any storage
// medium at all, and it decides whether the plan says anything about
// PLACEMENT (Moves and UnconfirmedPlacements). See
// omitPlacementInAMediumFreeDeployment for why a deployment with exactly
// one place to put anything has nothing to say about where things are.
func summarizeRetentionPlan(set model.BackupSetID, planID, inventoryRevision, configRevision string, expiresAt time.Time, operationID string, mediumsDeclared bool, plan app.PrunePlan) RetentionPlan {
	recByArtifact := make(map[model.ArtifactID]state.Record, len(plan.Records))
	for _, r := range plan.Records {
		recByArtifact[r.Artifact] = r
	}

	verdicts := make([]RetentionArtifactVerdict, len(plan.Verdicts))
	var keepCount, deleteCount int
	var reclaimBytes int64
	for i, v := range plan.Verdicts {
		switch v.Action {
		case retention.PruneKeep:
			keepCount++
		case retention.PruneDelete:
			deleteCount++
			if rec, ok := recByArtifact[v.Artifact]; ok && rec.Transfer != nil {
				reclaimBytes += rec.Transfer.BytesTransferred
			}
		}

		tiers := make([]RetentionTierSelection, len(v.Tiers))
		for j, t := range v.Tiers {
			tiers[j] = RetentionTierSelection{Tier: string(t.Tier), SelectedBy: string(t.By)}
		}
		verdicts[i] = RetentionArtifactVerdict{
			Artifact: v.Artifact.Name,
			Action:   string(v.Action),
			Medium:   v.Medium,
			Reason:   v.Reason,
			Tiers:    tiers,
		}
		if v.Action == retention.PruneDelete && v.DisplacedBy != nil {
			verdicts[i].DisplacedBy = v.DisplacedBy.Name
		}
	}

	// FR-27's moves, rendered the same way every other name on this
	// boundary is: the artifact's own name, not its fully-qualified id.
	// A plan is already scoped to one backup set (BackupSetID above), so
	// re-spelling the set on every row would be noise a client has to
	// strip to render a table.
	var moves []RetentionMove
	for _, m := range plan.HomePlan.Moves {
		moves = append(moves, RetentionMove{
			Artifact:   m.Artifact.Name,
			FromMedium: m.From,
			ToMedium:   m.To,
		})
	}
	var setAside []string
	for _, a := range plan.SetAside {
		setAside = append(setAside, a.Name)
	}
	var unconfirmed []string
	for _, a := range plan.HomePlan.Unconfirmed {
		unconfirmed = append(unconfirmed, a.Name)
	}
	if !mediumsDeclared {
		moves, unconfirmed = omitPlacementInAMediumFreeDeployment()
	}

	return RetentionPlan{
		PlanID:            planID,
		BackupSetID:       set.String(),
		InventoryRevision: inventoryRevision,
		ConfigRevision:    configRevision,
		ExpiresAt:         expiresAt,
		KeepCount:         keepCount,
		DeleteCount:       deleteCount,
		ReclaimBytes:      reclaimBytes,
		Verdicts:          verdicts,

		Moves:                 moves,
		UnconfirmedPlacements: unconfirmed,
		OperationID:           operationID,
		// Issue #333: taken from the plan the decision was actually made
		// on, not re-read from the running config here. A hot reload
		// between the two would attribute these verdicts to a policy that
		// did not decide them.
		Retention:           toRetentionSettings(plan.Retention),
		RetentionIsOverride: plan.RetentionIsOverride,
		Slots:               toRetentionTierSlots(plan.Slots, nil),

		RestorePointRead: plan.RestorePointRead,
		SetAside:         setAside,
	}
}

// declaresAStorageMedium answers the one question
// omitPlacementInAMediumFreeDeployment turns on: does this deployment
// have anywhere other than local to put a backup at all.
//
// It reads the configuration rather than the plan's own chain, because
// the question is about the DEPLOYMENT and not about one backup set's
// policy. A set whose own chain is all-local can still hold artifacts on
// a medium an earlier chain sent there, and those really do have a
// placement worth reporting; a deployment that declares nothing cannot.
func declaresAStorageMedium(cfg *config.Config) bool {
	return cfg != nil && len(cfg.StorageMediums) > 0
}

// omitPlacementInAMediumFreeDeployment is what a plan says about PLACEMENT
// in a deployment that declares no storage medium: nothing.
//
// A deployment with exactly one place to put anything has nothing to say
// about where things are, and saying it anyway is actively misleading. A
// placement row records a DURABLE copy (internal/app.
// ActiveMediumFromRecords), so nothing ingested before FR-29's table
// existed has one, and every artifact an upgrade inherits reads as "I
// could not confirm where this is" while there is nowhere else it could
// possibly be. An operator opening the first preview after an upgrade
// would find every backup they already had listed under a heading that
// reads like a fault.
//
// `retnd retention` already refuses to print exactly this, for
// exactly this reason (printPlacementPlan, core/cmd/retnd/
// retention.go). This is the same rule on the second surface, so the two
// tell the same story about the same deployment rather than two.
//
// Moves is empty here anyway (config validation refuses a tier naming a
// medium the deployment does not declare, so every home a medium-free
// chain names is local), and it is cleared alongside Unconfirmed rather
// than left to that argument: the rule is "no medium, no placement
// section", and a reader should not have to re-derive half of it.
func omitPlacementInAMediumFreeDeployment() ([]RetentionMove, []string) {
	return nil, nil
}

// computeInventoryRevision fingerprints records: the exact journal
// snapshot a retention plan (either PreviewRetention's own PrunePreview
// call, or ApplyRetentionPlan's freshly re-read one) was computed against.
// Two calls over byte-for-byte identical records produce the same
// revision; any difference in the set (a new artifact discovered, a state
// transition, a changed path) changes it. Mirrors computeConfigRevision's
// own approach (service.go) — hash a canonical encoding — for the same
// reason: deterministic without this package needing to canonicalize
// anything itself beyond a stable sort order, since map iteration is not a
// concern here (records is already a plain slice) but the order records
// was fetched in should not matter to the fingerprint any more than
// GFSDecide's own output is allowed to depend on the order records was
// passed in (see that function's own doc).
//
// This intentionally hashes every field of every record for this backup
// set (via encoding/json, not just the handful PruneDecide's own decision
// actually reads): "inventory changed" is meant broadly here, favouring a
// plan going stale too often over a plan silently staying applyable
// against a backup set that changed in some way this function did not
// think to single out.
func decidingChanged(before, after []state.Record) bool {
	if computeDecidingRevision(before) != computeDecidingRevision(after) {
		return true
	}
	earlier := make(map[model.ArtifactID][]state.Placement, len(before))
	for _, rec := range before {
		earlier[rec.Artifact] = rec.Placements
	}
	for _, rec := range after {
		if state.BadNewsSince(earlier[rec.Artifact], rec.Placements) {
			return true
		}
	}
	return false
}

func computeDecidingRevision(records []state.Record) string {
	stripped := make([]state.Record, len(records))
	for i, rec := range records {
		rec.Placements = append([]state.Placement(nil), rec.Placements...)
		for j := range rec.Placements {
			rec.Placements[j].Assurance = state.Assurance{}
			rec.Placements[j].VerificationClass = ""
			rec.Placements[j].VerifiedAt = nil
			rec.Placements[j].UpdatedAt = time.Time{}
		}
		stripped[i] = rec
	}
	return computeInventoryRevision(stripped)
}

func computeInventoryRevision(records []state.Record) string {
	sorted := append([]state.Record(nil), records...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Artifact.Name < sorted[j].Artifact.Name })

	b, err := json.Marshal(sorted)
	if err != nil {
		// records is plain data (strings, ints, time.Time, a few pointer/
		// named-string fields) that already round-trips through SQLite via
		// internal/state's own scanRecord: Marshal failing here would mean
		// this package's assumption about that shape no longer holds,
		// which is a programmer error to notice loudly, not a runtime
		// condition to paper over with a fallback revision that would
		// silently never change. Mirrors computeConfigRevision's identical
		// reasoning.
		panic(fmt.Sprintf("service: computing inventory revision: %v", err))
	}
	sum := sha256.Sum256(b)
	return "inv_" + hex.EncodeToString(sum[:])[:16]
}

// retentionApplySummary is the opaque JSON blob stored in a completed
// retention_apply operation's Result (state.Journal.CompleteOperation),
// mirroring cycleSummary's own role for run_cycle (operations.go):
// deliberately narrow, nothing from internal/retention's own report types
// leaks into it.
type retentionApplySummary struct {
	KeepCount    int   `json:"keep_count"`
	DeleteCount  int   `json:"delete_count"`
	ReclaimBytes int64 `json:"reclaim_bytes"`
}

func summarizeRetentionApply(r RetentionPlan) string {
	b, err := json.Marshal(retentionApplySummary{
		KeepCount:    r.KeepCount,
		DeleteCount:  r.DeleteCount,
		ReclaimBytes: r.ReclaimBytes,
	})
	if err != nil {
		// retentionApplySummary is a plain struct of ints; Marshal cannot
		// actually fail against it (mirrors summarizeCycle's identical
		// fallback).
		return "{}"
	}
	return string(b)
}
