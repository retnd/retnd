package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/obs"
	"github.com/retnd/retnd/core/internal/retention"
	"github.com/retnd/retnd/core/internal/snapshotretention"
	"github.com/retnd/retnd/core/internal/state"
)

const ActionSnapshotRetentionApply = "snapshot_retention_apply"

var ErrSnapshotReadStillRunning = snapshotretention.ErrReadStillRunning

func toSnapshotRetentionPreview(id string, at time.Time, preview app.SnapshotRetentionPreview) SnapshotRetentionPreview {
	out := SnapshotRetentionPreview{GeneratedAt: at, Selection: resolvedSelection(preview.Selection), RestorePointRead: preview.RestorePointRead}
	runOf := map[string]string{}
	for _, v := range preview.Verdicts {
		out.Verdicts = append(out.Verdicts, toRetentionVerdict(id, v))
		runOf[string(v.Snapshot)] = v.Run
		switch v.Action {
		case snapshotretention.Keep:
			out.KeepCount++
		case snapshotretention.Delete:
			out.DeleteCount++
		}
	}
	out.Slots = toRetentionTierSlots(preview.Slots, runOf)
	return out
}

func snapshotPlanRevisions(preview app.SnapshotRetentionPreview) (inventory, reviewed string) {
	verdicts := append([]snapshotretention.Verdict(nil), preview.Verdicts...)
	sort.Slice(verdicts, func(i, j int) bool { return verdicts[i].Run < verdicts[j].Run })

	type held struct {
		Run       string
		Snapshot  string
		StartedAt time.Time
		Holds     []state.SnapshotHold
	}
	rows := make([]held, len(verdicts))
	for i, v := range verdicts {
		rows[i] = held{Run: v.Run, Snapshot: string(v.Snapshot), StartedAt: v.StartedAt, Holds: v.Holds}
	}

	inv, err := json.Marshal(rows)
	if err != nil {
		panic(fmt.Sprintf("service: computing snapshot inventory revision: %v", err))
	}
	rev, err := json.Marshal(struct {
		Verdicts  []snapshotretention.Verdict
		Slots     []retention.GFSTierSlots
		Selection string
	}{verdicts, preview.Slots, preview.Selection})
	if err != nil {
		panic(fmt.Sprintf("service: computing snapshot reviewed revision: %v", err))
	}
	invSum, revSum := sha256.Sum256(inv), sha256.Sum256(rev)
	return "inv_" + hex.EncodeToString(invSum[:])[:16], "vdt_" + hex.EncodeToString(revSum[:])[:16]
}

func (b *BackupService) newSnapshotRetentionPlan(set model.BackupSetID, configRevision string, created time.Time, preview app.SnapshotRetentionPreview) SnapshotRetentionPreview {
	out := toSnapshotRetentionPreview(set.String(), created, preview)
	inventory, reviewed := snapshotPlanRevisions(preview)

	out.PlanID = "snapplan_" + uuid.New().String()
	out.ExpiresAt = created.Add(retentionPlanTTL)
	out.ConfigRevision = configRevision
	out.InventoryRevision = inventory

	b.retentionMu.Lock()
	b.evictRetentionPlansLocked(created, true)
	b.retentionPlans[out.PlanID] = retentionPlanRecord{
		planID:            out.PlanID,
		set:               set,
		inventoryRevision: inventory,
		configRevision:    configRevision,
		reviewedRevision:  reviewed,
		createdAt:         created,
		expiresAt:         out.ExpiresAt,
		snapshot:          true,
		verdicts:          append([]snapshotretention.Verdict(nil), preview.Verdicts...),
	}
	b.retentionMu.Unlock()

	return out
}

type snapshotRetentionApplySummary struct {
	KeepCount   int      `json:"keep_count"`
	DeleteCount int      `json:"delete_count"`
	DeletedRuns []string `json:"deleted_runs"`
	RefusedRuns []string `json:"refused_runs"`

	HeldCount        int    `json:"held_count"`
	HeldReason       string `json:"held_reason,omitempty"`
	RestorePointRead string `json:"restore_point_read,omitempty"`
}

type snapshotRetentionRun struct {
	set      model.BackupSetID
	started  chan struct{}
	done     chan struct{}
	startErr error
	initial  SnapshotRetentionPreview
	result   SnapshotRetentionPreview
	err      error

	opID         string
	deleted      int
	refused      int
	firstRefusal string
}

func (b *BackupService) ApplySnapshotRetentionPlan(ctx context.Context, req ApplyRetentionRequest) (SnapshotRetentionPreview, error) {
	run, err := b.startSnapshotRetentionApply(req)
	if err != nil {
		return SnapshotRetentionPreview{}, err
	}
	select {
	case <-run.started:
	case <-ctx.Done():
		return SnapshotRetentionPreview{}, ctx.Err()
	}
	if run.startErr != nil {
		return SnapshotRetentionPreview{}, run.startErr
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
		return SnapshotRetentionPreview{}, ctx.Err()
	}
}

func (b *BackupService) startSnapshotRetentionApply(req ApplyRetentionRequest) (*snapshotRetentionRun, error) {
	if req.PlanID == "" {
		return nil, fmt.Errorf("%w: snapshot retention apply requires a plan_id", ErrInvalidRequest)
	}
	want, err := model.NewBackupSetID(req.Source, req.Set)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}

	b.retentionMu.Lock()
	if run, ok := b.snapshotRetentionRuns[req.PlanID]; ok {
		b.retentionMu.Unlock()
		return joinSnapshotRetentionRun(run, req, want)
	}
	b.retentionMu.Unlock()

	b.ops.mu.Lock()
	reading := b.ops.running(opKindSnapshotRetention, want.String()) != nil
	b.ops.mu.Unlock()
	if reading {
		err := fmt.Errorf("%w: backup set %s is already reading its restore point for another apply", ErrRetentionApplyBusy, want)
		b.logSnapshotApply(req, want, "", 0, 0, err.Error(), err)
		return nil, err
	}

	if !b.runOnce.TryLock() {
		err := fmt.Errorf("%w: backup set %s", ErrRetentionApplyBusy, want)
		b.logSnapshotApply(req, want, "", 0, 0, err.Error(), err)
		return nil, err
	}
	b.runOnce.Unlock()

	b.retentionMu.Lock()
	if run, ok := b.snapshotRetentionRuns[req.PlanID]; ok {
		b.retentionMu.Unlock()
		return joinSnapshotRetentionRun(run, req, want)
	}
	stored, err := b.claimRetentionPlanLocked(req.PlanID, want, true)
	if err != nil {
		b.retentionMu.Unlock()
		return nil, err
	}
	run := &snapshotRetentionRun{set: stored.set, started: make(chan struct{}), done: make(chan struct{})}
	b.snapshotRetentionRuns[req.PlanID] = run
	b.retentionMu.Unlock()

	if err := b.beginSnapshotRetentionApply(req, stored, run); err != nil {
		run.startErr = err
		run.err = err
		b.finishSnapshotRetentionRun(req, run)
		close(run.started)
	}
	return run, nil
}

func joinSnapshotRetentionRun(run *snapshotRetentionRun, req ApplyRetentionRequest, want model.BackupSetID) (*snapshotRetentionRun, error) {
	if run.set != want {
		return nil, fmt.Errorf("%w: plan %s was not issued for backup set %s", ErrInvalidRequest, req.PlanID, want)
	}
	if !req.Detach {
		return nil, fmt.Errorf("%w: plan %s is already being applied", ErrRetentionPlanNotFound, req.PlanID)
	}
	return run, nil
}

func (b *BackupService) finishSnapshotRetentionRun(req ApplyRetentionRequest, run *snapshotRetentionRun) {
	b.retentionMu.Lock()
	delete(b.snapshotRetentionRuns, req.PlanID)
	b.retentionMu.Unlock()

	reason := run.firstRefusal
	if run.err != nil {
		reason = run.err.Error()
	}
	b.logSnapshotApply(req, run.set, run.opID, run.deleted, run.refused, reason, run.err)
	close(run.done)
}

func (b *BackupService) logSnapshotApply(req ApplyRetentionRequest, set model.BackupSetID, opID string, deleted, refused int, reason string, err error) {
	outcome := obs.SnapshotRetentionApplied
	switch {
	case err != nil:
		outcome = obs.SnapshotRetentionRefused
	case refused > 0 && deleted > 0:
		outcome = obs.SnapshotRetentionPartial
	case refused > 0:
		outcome = obs.SnapshotRetentionRefused
	default:
		reason = ""
	}
	b.logger.SnapshotRetentionApply(context.Background(), set.String(), req.PlanID, opID, req.Actor, outcome, deleted, refused, reason)
}

func (b *BackupService) beginSnapshotRetentionApply(req ApplyRetentionRequest, stored retentionPlanRecord, run *snapshotRetentionRun) error {
	nowT := now()
	if nowT.After(stored.expiresAt) {
		return fmt.Errorf("%w: plan %s expired at %s", ErrRetentionPlanStale, req.PlanID, stored.expiresAt.Format(time.RFC3339))
	}

	st := b.state.Load()
	if st.revision != stored.configRevision {
		return fmt.Errorf("%w: backup set %s changed since plan %s was previewed", ErrRetentionPlanStale, stored.set, req.PlanID)
	}

	current, err := st.inner.SnapshotRetentionPreview(b.ctx, req.Source, req.Set, nowT)
	if err != nil {
		return snapshotSurfaceError(stored.set.String(), err)
	}
	inventory, reviewed := snapshotPlanRevisions(current)
	if inventory != stored.inventoryRevision || reviewed != stored.reviewedRevision {
		return fmt.Errorf("%w: backup set %s changed since plan %s was previewed", ErrRetentionPlanStale, stored.set, req.PlanID)
	}

	opID := "op_" + uuid.New().String()
	opCtx, cancelOp := context.WithCancelCause(b.ctx)
	b.ops.mu.Lock()
	if b.ops.running(opKindSnapshotRetention, stored.set.String()) != nil {
		b.ops.mu.Unlock()
		cancelOp(nil)
		return fmt.Errorf("%w: backup set %s is already reading its restore point for another apply", ErrRetentionApplyBusy, stored.set)
	}
	b.ops.add(&assuranceOp{id: opID, kind: opKindSnapshotRetention, set: stored.set.String(), cancel: cancelOp})
	b.ops.mu.Unlock()
	outcome, err := b.journal.CreateOperation(b.ctx, state.OperationRequest{
		OperationID:    opID,
		IdempotencyKey: "snapshot_retention_apply_" + req.PlanID,
		Actor:          req.Actor,
		BackupSet:      stored.set.String(),
		ConfigRevision: st.revision,
		Action:         ActionSnapshotRetentionApply,
		Parameters:     fmt.Sprintf(`{"plan_id":%q}`, req.PlanID),
		CreatedAt:      nowT,
	})
	if err != nil {
		b.ops.finish(opID)
		return fmt.Errorf("service: apply snapshot retention: an internal error occurred")
	}
	if !outcome.Created {
		b.ops.finish(opID)
		return fmt.Errorf("%w: plan %s was already applied", ErrRetentionPlanNotFound, req.PlanID)
	}
	if err := b.journal.MarkOperationRunning(context.Background(), opID, now()); err != nil {
		b.logger.Error(context.Background(), "mark-snapshot-retention-apply-running", err)
	}

	run.opID = opID
	run.initial = toSnapshotRetentionPreview(stored.set.String(), nowT, current)
	run.initial.PlanID = req.PlanID
	run.initial.ExpiresAt = stored.expiresAt
	run.initial.ConfigRevision = stored.configRevision
	run.initial.InventoryRevision = stored.inventoryRevision
	run.initial.OperationID = opID
	run.initial.RestorePointRead = current.RestorePointRead
	close(run.started)
	b.wg.Add(1)
	go b.executeSnapshotRetentionApply(opCtx, req, run, st, stored, nowT, current)
	return nil
}

func (b *BackupService) failSnapshotRetentionApply(run *snapshotRetentionRun, err error, reason string) {
	run.err = err
	if failErr := b.journal.FailOperation(context.Background(), run.opID, now(), reason); failErr != nil {
		b.logger.Error(context.Background(), "fail-snapshot-retention-apply", failErr)
	}
}

func (b *BackupService) executeSnapshotRetentionApply(opCtx context.Context, req ApplyRetentionRequest, run *snapshotRetentionRun, st *configState, stored retentionPlanRecord, at time.Time, current app.SnapshotRetentionPreview) {
	defer b.wg.Done()
	defer b.ops.finish(run.opID)
	defer b.finishSnapshotRetentionRun(req, run)
	defer func() {
		if r := recover(); r != nil {
			b.logger.Error(context.Background(), "execute-snapshot-retention-apply-panic", fmt.Errorf("recovered panic: %v", r))
			b.failSnapshotRetentionApply(run, fmt.Errorf("service: apply snapshot retention: an internal error occurred"), "an internal error occurred while applying snapshot retention, some snapshots may already have been deleted")
		}
	}()

	reading, err := st.inner.SnapshotReadRestorePoint(opCtx, req.Source, req.Set, at, stored.verdicts, func(snapshot backupengine.SnapshotID, why string) {
		b.logger.SnapshotRestorePointUnfinished(context.Background(), stored.set.String(), string(snapshot), 0, why)
	})
	if errors.Is(err, snapshotretention.ErrReadStillRunning) {
		b.failSnapshotRetentionApply(run, fmt.Errorf("service: apply snapshot retention: %w", err), err.Error()+"; no snapshots were deleted")
		return
	}
	if err != nil {
		b.logger.Error(context.Background(), "read-snapshot-retention-restore-point", err)
		b.failSnapshotRetentionApply(run, fmt.Errorf("service: apply snapshot retention: an internal error occurred"), "an internal error occurred while reading the restore point, so no snapshots were deleted")
		return
	}
	if reading.Outcome == snapshotretention.ReadIncomplete && !reading.Limited {
		b.logger.SnapshotRestorePointUnfinished(context.Background(), stored.set.String(), string(reading.Snapshot), reading.Attempts, reading.Why)
	}
	b.applySnapshotAfterRead(opCtx, req, run, st, stored, at, current, reading)
}

func (b *BackupService) applySnapshotAfterRead(opCtx context.Context, req ApplyRetentionRequest, run *snapshotRetentionRun, st *configState, stored retentionPlanRecord, at time.Time, current app.SnapshotRetentionPreview, reading snapshotretention.Reading) {
	cancelled := opCtx.Done()
	for !b.runOnce.TryLock() {
		select {
		case <-b.ctx.Done():
			b.failSnapshotRetentionApply(run, fmt.Errorf("service: apply snapshot retention: the service is stopping"), "the service stopped before the delete, so no snapshots were deleted")
			return
		case <-cancelled:
			cancelled = nil
		case <-time.After(retentionLockPoll):
		}
	}
	defer b.runOnce.Unlock()
	if opCtx.Err() != nil {
		reading.Outcome, reading.Why = snapshotretention.ReadIncomplete, "the apply was cancelled before the first delete"
	}

	stale := func(detail string) {
		b.failSnapshotRetentionApply(run,
			fmt.Errorf("%w: backup set %s changed while its restore point was being read, so nothing was deleted", ErrRetentionPlanStale, stored.set),
			"RETENTION_PLAN_STALE: "+detail)
	}
	if b.state.Load().revision != stored.configRevision {
		stale("the configuration changed while the restore point was being read, so nothing was deleted")
		return
	}
	again, err := st.inner.SnapshotRetentionPreview(b.ctx, req.Source, req.Set, at)
	if err != nil {
		b.failSnapshotRetentionApply(run, snapshotSurfaceError(stored.set.String(), err), "an internal error occurred while applying snapshot retention, so no snapshots were deleted")
		return
	}
	applied, err := st.inner.SnapshotRetentionApplyAfterRead(b.ctx, req.Source, req.Set, at, stored.verdicts, reading, opCtx)
	switch {
	case errors.Is(err, snapshotretention.ErrReadFirst):
		b.failSnapshotRetentionApply(run, fmt.Errorf("service: apply snapshot retention: no restore point could be confirmed"), "the restore point could not be confirmed, so no snapshots were deleted")
		return
	case errors.Is(err, snapshotretention.ErrPlanChanged):
		stale("the backup set changed while the restore point was being read, so nothing was deleted")
		return
	case err != nil:
		b.logger.Error(context.Background(), "apply-snapshot-retention", err)
		b.failSnapshotRetentionApply(run, snapshotSurfaceError(stored.set.String(), err), "an internal error occurred while applying snapshot retention, so no snapshots were deleted")
		return
	}

	b.invalidateRetentionPlansFor(stored.set)

	result := toSnapshotRetentionPreview(stored.set.String(), at, app.SnapshotRetentionPreview{Verdicts: applied, Slots: again.Slots, Selection: again.Selection})
	result.PlanID = req.PlanID
	result.ExpiresAt = stored.expiresAt
	result.ConfigRevision = stored.configRevision
	result.InventoryRevision = stored.inventoryRevision
	result.OperationID = run.opID
	result.RestorePointRead = reading.Sentence()

	summary := snapshotRetentionApplySummary{KeepCount: result.KeepCount, DeleteCount: result.DeleteCount, DeletedRuns: []string{}, RefusedRuns: []string{}}
	approved := map[string]bool{}
	for _, v := range stored.verdicts {
		if v.Action == snapshotretention.Delete {
			approved[v.Run] = true
		}
	}
	for _, v := range applied {
		if !approved[v.Run] {
			continue
		}
		if v.Action == snapshotretention.Delete {
			summary.DeletedRuns = append(summary.DeletedRuns, v.Run)
			run.deleted++
			continue
		}
		summary.RefusedRuns = append(summary.RefusedRuns, v.Run)
		if run.refused == 0 {
			run.firstRefusal = v.Reason
			summary.HeldReason = v.HoldReason
			if summary.HeldReason == "" {
				summary.HeldReason = v.Reason
			}
		}
		run.refused++
	}

	summary.HeldCount = len(summary.RefusedRuns)
	if summary.HeldReason != "" && reading.Outcome == snapshotretention.ReadGood {
		result.RestorePointRead += " The deletes were held for another reason: " + summary.HeldReason
	}
	summary.RestorePointRead = result.RestorePointRead

	encoded, err := json.Marshal(summary)
	if err != nil {
		encoded = []byte("{}")
	}
	if err := b.journal.CompleteOperation(context.Background(), run.opID, now(), string(encoded)); err != nil {
		b.logger.Error(context.Background(), "complete-snapshot-retention-apply", err)
	}

	run.result = result
}
