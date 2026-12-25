package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func damaged1844(context.Context, backupengine.SnapshotID) (backupengine.VerifyReport, error) {
	return backupengine.VerifyReport{Errors: []string{"pack p1 is missing"}}, errors.New("1 finding")
}

func verifyOnDemand1844(t *testing.T, svc *BackupService, level model.VerificationLevel) {
	t.Helper()
	if _, err := svc.state.Load().inner.VerifySnapshot(context.Background(), app.VerifySnapshotRequest{SourceName: "production", SetName: "uploads-tree", Level: level}); err != nil {
		t.Fatalf("VerifySnapshot: %v", err)
	}
}

func TestSnapshotRetention_AnOnDemandVerificationThatFoundDamageStopsTheDeletes_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	at := time.Now().Add(-2 * time.Hour)
	if err := svc.journal.RecordSnapshotRead(ctx, state.SnapshotRead{RunID: "run-d0", Outcome: state.SnapshotReadGood, Level: "content_full", StartedAt: at.Add(-time.Minute), FinishedAt: at, FilesRead: 1}); err != nil {
		t.Fatal(err)
	}
	engine.verifyHook = damaged1844
	verifyOnDemand1844(t, svc, model.LevelContentFull)
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan)); err != nil {
		t.Fatalf("apply: %v", err)
	}

	if got := engine.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted %v although the newest full verification found the restore point damaged", got)
	}
}

func TestSnapshotRetention_AStructuralVerificationThatFoundDamageStopsTheDeletes_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	at := time.Now().Add(-2 * time.Hour)
	if err := svc.journal.RecordSnapshotRead(ctx, state.SnapshotRead{RunID: "run-d0", Outcome: state.SnapshotReadGood, Level: "content_full", StartedAt: at.Add(-time.Minute), FinishedAt: at, FilesRead: 1}); err != nil {
		t.Fatal(err)
	}
	engine.verifyHook = damaged1844
	verifyOnDemand1844(t, svc, model.LevelStructural)
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan)); err != nil {
		t.Fatalf("apply: %v", err)
	}

	if got := engine.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted %v although a verification at any level found the restore point damaged", got)
	}
}

func TestSnapshotRetention_ASampledVerificationThatPassesIsNotAFullRead_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	engine.verifyHook = func(context.Context, backupengine.SnapshotID) (backupengine.VerifyReport, error) {
		return backupengine.VerifyReport{Level: model.LevelContentSample, FilesVerified: 1}, nil
	}
	verifyOnDemand1844(t, svc, model.LevelContentSample)
	before := len(engine.verifiedIDs())
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.RestorePointRead, "read in full before the first delete") {
		t.Errorf("the plan says %q after a sampled verification, want it to still say the restore point is read in full", plan.RestorePointRead)
	}
	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan)); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(engine.verifiedIDs())-before != 1 {
		t.Errorf("the apply read the restore point %d times, want once", len(engine.verifiedIDs())-before)
	}
}

func TestSnapshotRetention_AGoodFullOnDemandVerificationCoversTheRestorePoint_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	engine.verifyHook = func(context.Context, backupengine.SnapshotID) (backupengine.VerifyReport, error) {
		return backupengine.VerifyReport{Level: model.LevelContentFull, FilesVerified: 3}, nil
	}
	verifyOnDemand1844(t, svc, model.LevelContentFull)
	before := len(engine.verifiedIDs())
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan)); err != nil {
		t.Fatalf("apply: %v", err)
	}

	if got := len(engine.verifiedIDs()) - before; got != 0 {
		t.Errorf("the apply read the restore point %d times, want none: a full verification just passed", got)
	}
	if got := engine.deletedIDs(); len(got) != 3 {
		t.Errorf("deleted %v, want the three planned deletes", got)
	}
}

func TestSnapshotRetention_AnOnDemandVerificationThatFindsDamageDuringTheReadStopsTheDeletesAndSaysWhy_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	first := true
	engine.verifyHook = func(c context.Context, id backupengine.SnapshotID) (backupengine.VerifyReport, error) {
		if first {
			first = false
			engine.verifyHook = damaged1844
			verifyOnDemand1844(t, svc, model.LevelContentFull)
			return backupengine.VerifyReport{Level: model.LevelContentFull, FilesVerified: 3}, nil
		}
		return damaged1844(c, id)
	}
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}

	applied, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}

	if got := engine.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted %v although a verification found damage during the read", got)
	}
	op, err := svc.GetOperation(ctx, applied.OperationID)
	if err != nil {
		t.Fatalf("GetOperation: %v", err)
	}
	var result struct {
		HeldReason string `json:"held_reason"`
	}
	if err := json.Unmarshal([]byte(op.Result), &result); err != nil {
		t.Fatalf("the operation result %q is not JSON: %v", op.Result, err)
	}
	if !strings.Contains(result.HeldReason, "bad news") {
		t.Errorf("the operation result gives %q as the reason the deletes were held, want the bad news that arrived after the clean read", result.HeldReason)
	}
}

func TestSnapshotRetention_ASetThatBacksUpFasterThanTheReadStillPrunes_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	n := 0
	engine.verifyHook = func(context.Context, backupengine.SnapshotID) (backupengine.VerifyReport, error) {
		n++
		recordApplyRun(t, svc, "late"+string(rune('a'+n)), snapshotApplyNow.Add(time.Duration(n-60)*time.Minute))
		return backupengine.VerifyReport{Level: model.LevelContentFull, FilesVerified: 3}, nil
	}
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan)); err != nil {
		t.Fatalf("apply: %v, want the confirmed deletes to go on although a newer run arrived during the read", err)
	}

	if got := engine.deletedIDs(); len(got) != 3 {
		t.Errorf("deleted %v, want the three confirmed deletes", got)
	}
	if got := engine.verifiedIDs(); len(got) != 1 {
		t.Errorf("read %v, want one full read of the restore point", got)
	}
}
