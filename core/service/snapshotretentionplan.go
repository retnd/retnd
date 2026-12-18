package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/obs"
	"github.com/retnd/retnd/core/internal/retention"
	"github.com/retnd/retnd/core/internal/snapshotretention"
	"github.com/retnd/retnd/core/internal/state"
)

const ActionSnapshotRetentionApply = "snapshot_retention_apply"

func toSnapshotRetentionPreview(id string, at time.Time, preview app.SnapshotRetentionPreview) SnapshotRetentionPreview {
	out := SnapshotRetentionPreview{GeneratedAt: at, Selection: resolvedSelection(preview.Selection)}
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
	b.evictRetentionPlansLocked(created)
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
}

func (b *BackupService) ApplySnapshotRetentionPlan(ctx context.Context, req ApplyRetentionRequest) (SnapshotRetentionPreview, error) {
	if req.PlanID == "" {
		return SnapshotRetentionPreview{}, fmt.Errorf("%w: snapshot retention apply requires a plan_id", ErrInvalidRequest)
	}
	want, err := model.NewBackupSetID(req.Source, req.Set)
	if err != nil {
		return SnapshotRetentionPreview{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}

	if !b.runOnce.TryLock() {
		return SnapshotRetentionPreview{}, fmt.Errorf("%w: backup set %s", ErrRetentionApplyBusy, want)
	}
	defer b.runOnce.Unlock()

	stored, err := b.claimRetentionPlan(req.PlanID, want, true)
	if err != nil {
		return SnapshotRetentionPreview{}, err
	}

	nowT := now()
	if nowT.After(stored.expiresAt) {
		return SnapshotRetentionPreview{}, fmt.Errorf("%w: plan %s expired at %s", ErrRetentionPlanStale, req.PlanID, stored.expiresAt.Format(time.RFC3339))
	}

	st := b.state.Load()
	if st.revision != stored.configRevision {
		return SnapshotRetentionPreview{}, fmt.Errorf("%w: backup set %s changed since plan %s was previewed", ErrRetentionPlanStale, stored.set, req.PlanID)
	}

	current, err := st.inner.SnapshotRetentionPreview(ctx, req.Source, req.Set, nowT)
	if err != nil {
		return SnapshotRetentionPreview{}, snapshotSurfaceError(want.String(), err)
	}
	inventory, reviewed := snapshotPlanRevisions(current)
	if inventory != stored.inventoryRevision || reviewed != stored.reviewedRevision {
		return SnapshotRetentionPreview{}, fmt.Errorf("%w: backup set %s changed since plan %s was previewed", ErrRetentionPlanStale, stored.set, req.PlanID)
	}

	opID := "op_" + uuid.New().String()
	outcome, err := b.journal.CreateOperation(ctx, state.OperationRequest{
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
		return SnapshotRetentionPreview{}, fmt.Errorf("service: apply snapshot retention: an internal error occurred")
	}
	if !outcome.Created {
		return SnapshotRetentionPreview{}, fmt.Errorf("%w: plan %s was already applied", ErrRetentionPlanNotFound, req.PlanID)
	}
	if err := b.journal.MarkOperationRunning(context.Background(), opID, now()); err != nil {
		b.logger.Error(context.Background(), "mark-snapshot-retention-apply-running", err)
	}

	applied, err := st.inner.SnapshotRetentionApply(ctx, req.Source, req.Set, nowT, stored.verdicts)
	if err != nil {
		detail := "an internal error occurred while applying snapshot retention"
		if errors.Is(err, snapshotretention.ErrPlanChanged) {
			detail = "the plan no longer matched the backup set, so nothing was deleted"
		}
		if failErr := b.journal.FailOperation(context.Background(), opID, now(), detail); failErr != nil {
			b.logger.Error(context.Background(), "fail-snapshot-retention-apply", failErr)
		}
		if errors.Is(err, snapshotretention.ErrPlanChanged) {
			return SnapshotRetentionPreview{}, fmt.Errorf("%w: backup set %s changed since plan %s was previewed", ErrRetentionPlanStale, stored.set, req.PlanID)
		}
		return SnapshotRetentionPreview{}, snapshotSurfaceError(want.String(), err)
	}

	b.invalidateRetentionPlansFor(stored.set)

	result := toSnapshotRetentionPreview(want.String(), nowT, app.SnapshotRetentionPreview{Verdicts: applied, Slots: current.Slots, Selection: current.Selection})
	result.PlanID = req.PlanID
	result.ExpiresAt = stored.expiresAt
	result.ConfigRevision = stored.configRevision
	result.InventoryRevision = stored.inventoryRevision
	result.OperationID = opID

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
		attrs := []slog.Attr{
			slog.String("backup_set", want.String()),
			slog.String("plan_id", req.PlanID),
			slog.String("operation_id", opID),
			slog.String("actor", req.Actor),
			slog.String("run_id", v.Run),
			slog.String("snapshot_id", string(v.Snapshot)),
			slog.String("displaced_by", v.DisplacedBy),
		}
		if v.Action == snapshotretention.Delete {
			summary.DeletedRuns = append(summary.DeletedRuns, v.Run)
			b.logger.Event(ctx, obs.LevelInfo, "snapshot_retention_deleted", "a snapshot was deleted by a confirmed retention plan", append(attrs, slog.String("reason", v.Reason))...)
			continue
		}
		summary.RefusedRuns = append(summary.RefusedRuns, v.Run)
		b.logger.Event(ctx, obs.LevelWarn, "snapshot_retention_delete_refused", "a delete the confirmed plan named was refused at apply time", append(attrs, slog.String("reason", v.Reason))...)
	}

	encoded, err := json.Marshal(summary)
	if err != nil {
		encoded = []byte("{}")
	}
	if err := b.journal.CompleteOperation(context.Background(), opID, now(), string(encoded)); err != nil {
		b.logger.Error(context.Background(), "complete-snapshot-retention-apply", err)
	}

	return result, nil
}
