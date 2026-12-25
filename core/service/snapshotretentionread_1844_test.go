package service

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

type heldRead1844 struct {
	started chan struct{}
	release chan struct{}
}

func holdTheRead1844(engine *snapshotApplyEngine) *heldRead1844 {
	h := &heldRead1844{started: make(chan struct{}, 4), release: make(chan struct{})}
	engine.verifyHook = func(ctx context.Context, _ backupengine.SnapshotID) (backupengine.VerifyReport, error) {
		h.started <- struct{}{}
		select {
		case <-h.release:
		case <-ctx.Done():
			return backupengine.VerifyReport{}, ctx.Err()
		}
		return backupengine.VerifyReport{Level: model.LevelContentFull, FilesVerified: 3, BytesVerified: 3 << 20}, nil
	}
	return h
}

func (h *heldRead1844) waitForTheRead(t *testing.T) {
	t.Helper()
	select {
	case <-h.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the restore point was never read")
	}
}

func waitForOperation1844(t *testing.T, svc *BackupService, id, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		op, err := svc.GetOperation(context.Background(), id)
		if err == nil && op.Status == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("operation %s is %q (%v), want %q", id, op.Status, err, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSnapshotRetention_ThePreviewSaysWhichRestorePointIsReadBeforeTheFirstDelete_1844(t *testing.T) {
	svc, _ := openSnapshotApplyService(t)

	plan, err := svc.SnapshotRetention(context.Background(), snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}
	for _, want := range []string{"m-d0", "read in full", "before the first delete"} {
		if !strings.Contains(plan.RestorePointRead, want) {
			t.Errorf("the preview says %q about the restore point, want it to say %q", plan.RestorePointRead, want)
		}
	}
}

func TestSnapshotRetention_AnApplyThatIsReadingDetachesAndDoesNotHoldTheCycleLock_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	read := holdTheRead1844(engine)
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}
	req := snapshotApplyRequest(plan)
	req.Detach = true
	returned := make(chan SnapshotRetentionPreview, 1)
	go func() {
		applied, _ := svc.ApplySnapshotRetentionPlan(ctx, req)
		returned <- applied
	}()

	var applied SnapshotRetentionPreview
	select {
	case applied = <-returned:
	case <-time.After(4 * time.Second):
		t.Fatal("a detached apply waited for the read")
	}
	if !applied.Running || applied.OperationID == "" {
		t.Fatalf("a detached apply that is still reading returned %+v, want Running and an operation to follow", applied)
	}
	read.waitForTheRead(t)
	if !svc.runOnce.TryLock() {
		t.Error("a cycle cannot start while the restore point is being read")
	} else {
		svc.runOnce.Unlock()
	}
	if got := engine.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted %v before the read finished", got)
	}

	close(read.release)
	waitForOperation1844(t, svc, applied.OperationID, "completed")
	if got := engine.deletedIDs(); !reflect.DeepEqual(got, wantDeleted("d2", "d3", "d4")) {
		t.Errorf("deleted %v after the read, want d2, d3 and d4", got)
	}
}

func TestSnapshotRetention_ARetryOfAnApplyThatIsReadingJoinsTheOneInFlight_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	read := holdTheRead1844(engine)
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}
	req := snapshotApplyRequest(plan)
	req.Detach = true

	first, err := svc.ApplySnapshotRetentionPlan(ctx, req)
	if err != nil {
		t.Fatalf("first apply: %v", err)
	}
	read.waitForTheRead(t)
	second, err := svc.ApplySnapshotRetentionPlan(ctx, req)
	if err != nil {
		t.Fatalf("second apply: %v", err)
	}
	if !second.Running || second.OperationID != first.OperationID {
		t.Errorf("the retry returned %+v, want the operation %s that is already running", second, first.OperationID)
	}
	close(read.release)
	waitForOperation1844(t, svc, first.OperationID, "completed")
	if got := engine.verifiedIDs(); !reflect.DeepEqual(got, []string{"m-d0"}) {
		t.Errorf("verified %v, want the restore point read once", got)
	}
}

func TestSnapshotRetention_ADamagedRestorePointDeletesNothingAndTheResultSaysWhy_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	engine.verifyHook = func(context.Context, backupengine.SnapshotID) (backupengine.VerifyReport, error) {
		return backupengine.VerifyReport{Errors: []string{"file a.bin could not be read back: pack p1 is missing"}}, errors.New("1 finding")
	}
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}

	applied, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan))
	if err != nil {
		t.Fatalf("ApplySnapshotRetentionPlan: %v", err)
	}

	if got := engine.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted %v, want nothing", got)
	}
	if applied.DeleteCount != 0 {
		t.Errorf("the result reports %d deletes, want 0", applied.DeleteCount)
	}
	refused := 0
	for _, v := range applied.Verdicts {
		if v.Action == "REFUSE" && strings.Contains(v.HoldReason, "pack p1 is missing") {
			refused++
		}
	}
	if refused != 3 {
		t.Errorf("%d verdicts carry the damage as their hold reason, want the 3 deletes: %+v", refused, applied.Verdicts)
	}
	if !strings.Contains(applied.RestorePointRead, "found damage") {
		t.Errorf("the result says %q about the restore point, want it to say the read found damage", applied.RestorePointRead)
	}

	next, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention after: %v", err)
	}
	if !strings.Contains(next.RestorePointRead, "found damage") {
		t.Errorf("the next preview says %q, want it to remember the damage", next.RestorePointRead)
	}
}

func TestSnapshotRetention_AGoodReadIsNotRepeatedByTheNextApply_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}
	if _, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan)); err != nil {
		t.Fatalf("ApplySnapshotRetentionPlan: %v", err)
	}

	next, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}
	if next.DeleteCount != 0 || next.RestorePointRead != "" {
		t.Errorf("the next preview deletes %d and says %q, want nothing to delete and nothing to read", next.DeleteCount, next.RestorePointRead)
	}
	if got := engine.verifiedIDs(); !reflect.DeepEqual(got, []string{"m-d0"}) {
		t.Errorf("verified %v, want the restore point read once for the whole cadence", got)
	}
}

func TestSnapshotRetention_ASetThatChangesWhileTheRestorePointIsReadIsStaleAndNothingIsDeleted_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	read := holdTheRead1844(engine)
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatalf("SnapshotRetention: %v", err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan))
		result <- err
	}()
	read.waitForTheRead(t)
	if _, err := svc.journal.PlaceSnapshotHold(ctx, state.SnapshotHoldRequest{HoldID: "hold-1844-late", RunID: "run-d3", Reason: "incident", PlacedBy: "ops", At: snapshotApplyNow}); err != nil {
		t.Fatalf("PlaceSnapshotHold: %v", err)
	}
	close(read.release)

	select {
	case err := <-result:
		if !errors.Is(err, ErrRetentionPlanStale) {
			t.Errorf("ApplySnapshotRetentionPlan = %v, want ErrRetentionPlanStale", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the apply never returned")
	}
	if got := engine.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted %v, want nothing", got)
	}
}
