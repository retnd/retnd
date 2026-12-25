package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func damagedRead1844(context.Context, backupengine.SnapshotID) (backupengine.VerifyReport, error) {
	return backupengine.VerifyReport{Errors: []string{"pack p1 is missing"}}, errors.New("1 finding")
}

func verifyOnDemandAlways1844(t *testing.T, svc *BackupService) {
	t.Helper()
	res, err := svc.state.Load().inner.VerifySnapshot(context.Background(), app.VerifySnapshotRequest{SourceName: "production", SetName: "uploads-tree", Level: model.LevelContentFull})
	if err != nil {
		t.Fatalf("VerifySnapshot: %v", err)
	}
	t.Logf("on-demand verification of %s passed=%v err=%s", res.SnapshotID, res.Passed, res.Err)
}

func recordGoodReadAlways1844(t *testing.T, svc *BackupService, at time.Time) {
	t.Helper()
	err := svc.journal.RecordSnapshotRead(context.Background(), state.SnapshotRead{RunID: "run-d0", Outcome: state.SnapshotReadGood, Level: "content_full", StartedAt: at.Add(-time.Minute), FinishedAt: at, FilesRead: 1})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotRetention_AnApplyAlwaysReadsTheRestorePointInItsOwnOperation_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	recordGoodReadAlways1844(t, svc, time.Now().Add(-time.Hour))
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.RestorePointRead, "this apply reads it in full first") {
		t.Errorf("the plan says %q, want it to say the apply reads the restore point first", plan.RestorePointRead)
	}

	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan)); err != nil {
		t.Fatalf("apply: %v", err)
	}

	if got := engine.verifiedIDs(); len(got) != 1 || got[0] != "m-d0" {
		t.Errorf("read %v, want the restore point read once in this apply whatever was on record", got)
	}
}

func TestSnapshotRetention_AnOnDemandVerificationThatFoundDamageHoldsTheApply_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	recordGoodReadAlways1844(t, svc, time.Now().Add(-2*time.Hour))
	engine.verifyHook = damagedRead1844
	verifyOnDemandAlways1844(t, svc)
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan)); err != nil {
		t.Fatalf("apply: %v", err)
	}

	if got := engine.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted %v although the restore point is damaged", got)
	}
}

func TestSnapshotRetention_DamageFoundByAVerificationDuringTheReadHoldsTheApply_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	first := true
	engine.verifyHook = func(c context.Context, id backupengine.SnapshotID) (backupengine.VerifyReport, error) {
		if first {
			first = false
			engine.verifyHook = damagedRead1844
			verifyOnDemandAlways1844(t, svc)
			return backupengine.VerifyReport{Level: model.LevelContentFull, FilesVerified: 3}, nil
		}
		return damagedRead1844(c, id)
	}
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan)); err != nil {
		t.Fatalf("apply: %v", err)
	}

	if got := engine.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted %v although a verification found damage during the read", got)
	}
}

func TestSnapshotRetention_AFailedVerificationThatEndsIncompleteStillRecordsItsFindings_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	engine.verifyHook = func(context.Context, backupengine.SnapshotID) (backupengine.VerifyReport, error) {
		return backupengine.VerifyReport{Errors: []string{"checksum mismatch in p1", "pack p2 could not be checked"}}, backupengine.ErrReadStopped
	}

	verifyOnDemandAlways1844(t, svc)

	summary, err := svc.journal.SnapshotReadSummary(ctx, "run-d0")
	if err != nil {
		t.Fatal(err)
	}
	if summary.LastBadID == 0 || !strings.Contains(summary.LastBadReason, "checksum mismatch in p1") {
		t.Errorf("summary %+v, want the findings recorded as bad news although the verification stopped", summary)
	}
}

func TestSnapshotRetention_ARestoreThatFailsReadingContentIsRecordedAsBadNews_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	engine.restoreErr = fmt.Errorf("%w: reading restored bytes out of the repository: checksum mismatch in p1", backupengine.ErrContentUnreadable)

	_, rerr := svc.state.Load().inner.RestoreSnapshot(ctx, app.SnapshotRestoreRequest{SourceName: "production", SetName: "uploads-tree", TargetPath: t.TempDir()})
	if rerr == nil {
		t.Fatal("the restore was meant to fail")
	}

	summary, err := svc.journal.SnapshotReadSummary(ctx, "run-d0")
	if err != nil {
		t.Fatal(err)
	}
	if summary.LastBadID == 0 || !strings.Contains(summary.LastBadReason, "checksum mismatch in p1") {
		t.Errorf("summary %+v, want the content failure of the restore on record", summary)
	}
}

func TestSnapshotRetention_ARestoreThatFailsForAnotherReasonRecordsNothing_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	engine.restoreErr = errors.New("writing \"a.bin\": no space left on device")

	if _, rerr := svc.state.Load().inner.RestoreSnapshot(ctx, app.SnapshotRestoreRequest{SourceName: "production", SetName: "uploads-tree", TargetPath: t.TempDir()}); rerr == nil {
		t.Fatal("the restore was meant to fail")
	}

	summary, err := svc.journal.SnapshotReadSummary(ctx, "run-d0")
	if err != nil {
		t.Fatal(err)
	}
	if summary.LastID != 0 {
		t.Errorf("summary %+v, want nothing recorded for a disk problem on the target", summary)
	}
}

func TestSnapshotRetention_BackupsThatArriveDuringEveryReadStillLetTheFirstApplyDelete_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	n := 0
	engine.verifyHook = func(context.Context, backupengine.SnapshotID) (backupengine.VerifyReport, error) {
		n++
		recordApplyRun(t, svc, fmt.Sprintf("late%d", n), snapshotApplyNow.Add(time.Duration(n-60)*time.Minute))
		return backupengine.VerifyReport{Level: model.LevelContentFull, FilesVerified: 3}, nil
	}
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan)); err != nil {
		t.Fatalf("the first apply: %v", err)
	}

	if len(engine.deletedIDs()) == 0 {
		t.Error("the first apply deleted nothing although only newer backups arrived while it read")
	}
}

func TestSnapshotRetention_TwoAppliesForTheSameSetNeverReadTwice_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	read := holdTheRead1844(engine)
	planA, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}
	planB, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}
	reqA, reqB := snapshotApplyRequest(planA), snapshotApplyRequest(planB)
	reqA.Detach, reqB.Detach = true, true

	if _, err := svc.ApplySnapshotRetentionPlan(ctx, reqA); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	read.waitForTheRead(t)
	_, err = svc.ApplySnapshotRetentionPlan(ctx, reqB)

	if !errors.Is(err, ErrRetentionApplyBusy) {
		t.Errorf("second apply error %v, want ErrRetentionApplyBusy", err)
	}
	if got := engine.verifiedIDs(); len(got) != 1 {
		t.Errorf("read %v, want exactly one read", got)
	}
	close(read.release)
}

func TestSnapshotRetention_AnOperatorCanCancelAnApplyThatIsReading_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	read := holdTheRead1844(engine)
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}
	req := snapshotApplyRequest(plan)
	req.Detach = true
	running, err := svc.ApplySnapshotRetentionPlan(ctx, req)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	read.waitForTheRead(t)

	cancelled, err := svc.CancelAssuranceOperation(ctx, running.OperationID)
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}

	if cancelled.OperationID != running.OperationID {
		t.Errorf("cancelled %+v, want the apply operation %s", cancelled, running.OperationID)
	}
	waitForOperation1844(t, svc, running.OperationID, "completed")
	if got := engine.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted %v after the read was cancelled", got)
	}
	summary, err := svc.journal.SnapshotReadSummary(ctx, "run-d0")
	if err != nil {
		t.Fatal(err)
	}
	if summary.LastBadID != 0 || summary.IncompleteSinceGood != 1 {
		t.Errorf("summary %+v, want one incomplete read and no damage", summary)
	}
}
