package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

const snapshotRetentionAdditionalBlock = "retention:\n  selection: additional\n  timezone: UTC\n  week_starts_on: monday\n  tiers:\n    - {name: daily, granularity: day, keep: 2}\n"

var snapshotApplyNow = time.Date(2026, 9, 12, 12, 0, 0, 0, time.UTC)

type snapshotApplyEngine struct {
	backupengine.Engine
	mu      sync.Mutex
	missing map[backupengine.SnapshotID]bool
	deleted []backupengine.SnapshotID

	onDelete func()

	verifyHook func(ctx context.Context, id backupengine.SnapshotID) (backupengine.VerifyReport, error)
	verified   []backupengine.SnapshotID

	restoreErr error
}

func (r snapshotApplyRepository) Restore(context.Context, backupengine.SnapshotID, backupengine.RestoreRequest) (backupengine.RestoreReport, error) {
	return backupengine.RestoreReport{}, r.e.restoreErr
}

func (e *snapshotApplyEngine) verifiedIDs() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]string, 0, len(e.verified))
	for _, id := range e.verified {
		out = append(out, string(id))
	}
	return out
}

func (r snapshotApplyRepository) Verify(ctx context.Context, id backupengine.SnapshotID, _ backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
	r.e.mu.Lock()
	r.e.verified = append(r.e.verified, id)
	hook := r.e.verifyHook
	r.e.mu.Unlock()
	if hook != nil {
		return hook(ctx, id)
	}
	return backupengine.VerifyReport{Level: model.LevelContentFull, FilesVerified: 3, BytesVerified: 3 << 20}, nil
}

func (e *snapshotApplyEngine) OpenRepository(context.Context, backupengine.RepositoryLocation) (backupengine.Repository, error) {
	return snapshotApplyRepository{e: e}, nil
}

type snapshotApplyRepository struct {
	backupengine.Repository
	e *snapshotApplyEngine
}

func (r snapshotApplyRepository) LookupSnapshot(_ context.Context, id backupengine.SnapshotID) (backupengine.SnapshotInfo, error) {
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	if r.e.missing[id] {
		return backupengine.SnapshotInfo{}, backupengine.ErrSnapshotNotFound
	}
	return backupengine.SnapshotInfo{ID: id}, nil
}

func (r snapshotApplyRepository) DeleteSnapshot(_ context.Context, id backupengine.SnapshotID) error {
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	if r.e.missing[id] {
		return backupengine.ErrSnapshotNotFound
	}
	r.e.missing[id] = true
	r.e.deleted = append(r.e.deleted, id)
	if r.e.onDelete != nil {
		r.e.onDelete()
	}
	return nil
}

func (snapshotApplyRepository) Close(context.Context) error { return nil }

func (e *snapshotApplyEngine) deletedIDs() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]string, 0, len(e.deleted))
	for _, id := range e.deleted {
		out = append(out, string(id))
	}
	sort.Strings(out)
	return out
}

const snapshotApplyLineage = "6f1d2b7a-1c4e-4f8b-9a2d-3e5c7b9d1f00"

func recordApplyRun(t *testing.T, svc *BackupService, label string, startedAt time.Time) {
	t.Helper()
	ctx := context.Background()
	set, err := model.NewBackupSetID("production", "uploads-tree")
	if err != nil {
		t.Fatalf("NewBackupSetID: %v", err)
	}
	if _, err := svc.journal.BeginSnapshotRun(ctx, state.SnapshotRunRequest{
		RunID: "run-" + label, IdempotencyKey: "key-" + label, Set: set, SetUUID: snapshotApplyLineage, Engine: "kopia",
		Domain: "production", SourceIdentity: "sha256:" + snapshotApplyLineage, VerificationLevel: "structural", StartedAt: startedAt,
	}); err != nil {
		t.Fatalf("BeginSnapshotRun(%s): %v", label, err)
	}
	at := startedAt
	step := func(phase state.SnapshotPhase, upd state.SnapshotRunUpdate) {
		t.Helper()
		at = at.Add(time.Minute)
		upd.At = at
		if err := svc.journal.AdvanceSnapshotRun(ctx, "run-"+label, phase, upd); err != nil {
			t.Fatalf("AdvanceSnapshotRun(%s -> %s): %v", label, phase, err)
		}
	}
	manifest := "m-" + label
	complete := true
	passed := string(state.SnapshotVerificationPassed)
	level := "structural"
	step(state.PhaseSourceScan, state.SnapshotRunUpdate{})
	step(state.PhaseSnapshotWrite, state.SnapshotRunUpdate{})
	step(state.PhaseManifestCommitted, state.SnapshotRunUpdate{SnapshotID: &manifest, SourceComplete: &complete})
	step(state.PhaseVerification, state.SnapshotRunUpdate{})
	step(state.PhaseCatalogCommit, state.SnapshotRunUpdate{VerificationStatus: &passed, VerificationLevelAchieved: &level})
	step(state.PhaseSuccess, state.SnapshotRunUpdate{})
}

func openSnapshotApplyService(t *testing.T) (*BackupService, *snapshotApplyEngine) {
	t.Helper()
	svc := openRestoreTestServiceWithRetention(t, snapshotRetentionAdditionalBlock)

	original := now
	now = func() time.Time { return snapshotApplyNow }
	t.Cleanup(func() { now = original })

	engine := &snapshotApplyEngine{missing: map[backupengine.SnapshotID]bool{}}
	svc.state.Load().inner.Repositories = engine

	for n := 4; n >= 0; n-- {
		recordApplyRun(t, svc, fmt.Sprintf("d%d", n), snapshotApplyNow.AddDate(0, 0, -n).Add(-3*time.Hour))
	}
	return svc, engine
}

func snapshotApplyRequest(plan SnapshotRetentionPreview) ApplyRetentionRequest {
	return ApplyRetentionRequest{PlanID: plan.PlanID, Source: "production", Set: "uploads-tree", Actor: "alice"}
}

func wantDeleted(labels ...string) []string {
	out := make([]string, len(labels))
	for i, l := range labels {
		out[i] = "m-" + l
	}
	sort.Strings(out)
	return out
}

func TestSnapshotRetention_PreviewIssuesAPlanTheApplyCanNameAs1699(t *testing.T) {
	svc, _ := openSnapshotApplyService(t)
	ctx := context.Background()

	first, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}
	second, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}
	if !strings.HasPrefix(first.PlanID, "snapplan_") || first.PlanID == second.PlanID {
		t.Errorf("plan ids %q and %q, want two distinct snapplan_ ids", first.PlanID, second.PlanID)
	}
	if !first.ExpiresAt.After(snapshotApplyNow) || first.ConfigRevision != svc.ConfigRevision() {
		t.Errorf("expires %v, config revision %q, want a future expiry and the live revision %q", first.ExpiresAt, first.ConfigRevision, svc.ConfigRevision())
	}
	if first.KeepCount != 2 || first.DeleteCount != 3 || first.InventoryRevision == "" {
		t.Errorf("keep %d, delete %d, inventory %q, want 2, 3 and a fingerprint", first.KeepCount, first.DeleteCount, first.InventoryRevision)
	}
}

func TestSnapshotRetention_ApplyDeletesExactlyThePreviewedSetAndRecordsIt1699(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}

	applied, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan))
	if err != nil {
		t.Fatalf("ApplySnapshotRetentionPlan: %v", err)
	}
	if got := engine.deletedIDs(); !reflect.DeepEqual(got, wantDeleted("d2", "d3", "d4")) {
		t.Errorf("the repository removed %v, want d2, d3 and d4", got)
	}
	if applied.OperationID == "" || applied.PlanID != plan.PlanID {
		t.Fatalf("operation %q plan %q, want the durable operation and the plan that was applied", applied.OperationID, applied.PlanID)
	}
	op, err := svc.GetOperation(ctx, applied.OperationID)
	if err != nil {
		t.Fatalf("GetOperation: %v", err)
	}
	if op.Action != "snapshot_retention_apply" || op.Actor != "alice" || op.Status != "completed" || op.BackupSetID != snapshotSetID {
		t.Errorf("operation %+v, want a completed snapshot_retention_apply by alice on %s", op, snapshotSetID)
	}
	var summary struct {
		DeletedRuns []string `json:"deleted_runs"`
	}
	if err := json.Unmarshal([]byte(op.Result), &summary); err != nil {
		t.Fatalf("the operation result %q is not JSON: %v", op.Result, err)
	}
	sort.Strings(summary.DeletedRuns)
	if !reflect.DeepEqual(summary.DeletedRuns, []string{"run-d2", "run-d3", "run-d4"}) {
		t.Errorf("the operation records %v deleted, want run-d2, run-d3, run-d4", summary.DeletedRuns)
	}

	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan)); !errors.Is(err, ErrRetentionPlanNotFound) {
		t.Errorf("a second apply of the same plan = %v, want ErrRetentionPlanNotFound", err)
	}
}

func TestSnapshotRetention_ApplyRefusesAPlanThatMovedAndDeletesNothing1699(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name  string
		move  func(t *testing.T, svc *BackupService)
		stale error
	}{
		{"a newer run arrived", func(t *testing.T, svc *BackupService) {
			recordApplyRun(t, svc, "late", snapshotApplyNow.Add(-time.Hour))
		}, ErrRetentionPlanStale},
		{"a hold landed on a snapshot the plan keeps", func(t *testing.T, svc *BackupService) {
			if _, err := svc.journal.PlaceSnapshotHold(ctx, state.SnapshotHoldRequest{HoldID: "hold-1", RunID: "run-d1", Reason: "incident", PlacedBy: "ops", At: snapshotApplyNow}); err != nil {
				t.Fatalf("PlaceSnapshotHold: %v", err)
			}
		}, ErrRetentionPlanStale},
		{"a hold landed on a snapshot the plan deletes", func(t *testing.T, svc *BackupService) {
			if _, err := svc.journal.PlaceSnapshotHold(ctx, state.SnapshotHoldRequest{HoldID: "hold-1", RunID: "run-d3", Reason: "incident", PlacedBy: "ops", At: snapshotApplyNow}); err != nil {
				t.Fatalf("PlaceSnapshotHold: %v", err)
			}
		}, ErrRetentionPlanStale},
		{"the selection was changed", func(t *testing.T, svc *BackupService) {
			if _, err := svc.SetBackupSetRetention(ctx, snapshotSetID, RetentionOverride{
				Tiers: []RetentionTier{{Name: "daily", Granularity: "day", Keep: 2}},
			}); err != nil {
				t.Fatalf("SetBackupSetRetention: %v", err)
			}
		}, ErrRetentionPlanStale},
		{"the plan expired", func(t *testing.T, svc *BackupService) {
			now = func() time.Time { return snapshotApplyNow.Add(retentionPlanTTL + time.Minute) }
		}, ErrRetentionPlanStale},
		{"the clock crossed into the next day", func(t *testing.T, svc *BackupService) {
			now = func() time.Time { return snapshotApplyNow.Add(13 * time.Hour) }
		}, ErrRetentionPlanStale},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, engine := openSnapshotApplyService(t)
			plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
			if err != nil {
				t.Fatalf("SnapshotRetention: %v", err)
			}
			tc.move(t, svc)

			if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan)); !errors.Is(err, tc.stale) {
				t.Fatalf("ApplySnapshotRetentionPlan = %v, want %v", err, tc.stale)
			}
			if got := engine.deletedIDs(); len(got) != 0 {
				t.Errorf("the repository removed %v, want nothing", got)
			}
			runs, err := svc.journal.ListSnapshotRuns(ctx, snapshotApplyLineage, 100)
			if err != nil {
				t.Fatalf("ListSnapshotRuns: %v", err)
			}
			for _, run := range runs {
				if run.DeleteRequestedAt != nil || run.Phase == state.PhaseDeleted {
					t.Errorf("%s was touched: %s, intent %v", run.RunID, run.Phase, run.DeleteRequestedAt)
				}
			}
		})
	}
}

func TestSnapshotRetention_ApplyReadsTheSlotHolderAgainFromTheRepositoryAndRefuses1699(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}
	engine.missing[backupengine.SnapshotID("m-d1")] = true

	applied, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan))
	if err != nil && !errors.Is(err, ErrRetentionPlanStale) {
		t.Fatalf("ApplySnapshotRetentionPlan: %v", err)
	}
	if got := engine.deletedIDs(); len(got) != 0 {
		t.Errorf("the repository removed %v, want nothing: the snapshot that took their slots is not in it", got)
	}
	for _, v := range applied.Verdicts {
		if v.Action == "DELETE" {
			t.Errorf("%s is still a DELETE in the applied plan", v.SnapshotID)
		}
	}
}

func TestSnapshotRetention_ApplyChecksTheSetAndBusynessBeforeConsumingThePlan1699(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}

	wrong := snapshotApplyRequest(plan)
	wrong.Set = "postgres-primary"
	if _, err := svc.ApplySnapshotRetentionPlan(ctx, wrong); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("an apply naming another set = %v, want ErrInvalidRequest", err)
	}

	svc.runOnce.Lock()
	_, err = svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan))
	svc.runOnce.Unlock()
	if !errors.Is(err, ErrRetentionApplyBusy) {
		t.Errorf("an apply during a cycle = %v, want ErrRetentionApplyBusy", err)
	}

	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan)); err != nil {
		t.Fatalf("the plan was consumed by a refusal that should not have: %v", err)
	}
	if len(engine.deletedIDs()) != 3 {
		t.Errorf("the repository removed %v, want three", engine.deletedIDs())
	}
}

func TestSnapshotRetention_ArtifactAndSnapshotPlansAreNotInterchangeable1699(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	snapshotPlan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}
	artifactPlan, err := svc.PreviewRetention(ctx, "production", "postgres-primary")
	if err != nil {
		t.Fatalf("PreviewRetention: %v", err)
	}

	if _, err := svc.ApplyRetentionPlan(ctx, ApplyRetentionRequest{PlanID: snapshotPlan.PlanID, Source: "production", Set: "uploads-tree", Actor: "alice"}); err == nil {
		t.Error("the artifact apply accepted a snapshot plan id")
	}
	crossed := ApplyRetentionRequest{PlanID: artifactPlan.PlanID, Source: "production", Set: "postgres-primary", Actor: "alice"}
	if _, err := svc.ApplySnapshotRetentionPlan(ctx, crossed); err == nil {
		t.Error("the snapshot apply accepted an artifact plan id")
	}
	if got := engine.deletedIDs(); len(got) != 0 {
		t.Errorf("the repository removed %v, want nothing", got)
	}
	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(snapshotPlan)); err != nil {
		t.Errorf("the snapshot plan stopped being applyable after the crossed attempts: %v", err)
	}
}
