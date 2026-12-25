package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
)

func TestSnapshotRetention_AnApplyWhileAnAbandonedReadIsStillRunningSaysSo_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	svc.state.Load().inner.SnapshotReadIdleLimit = 30 * time.Millisecond
	release := make(chan struct{})
	reads := 0
	engine.verifyHook = func(context.Context, backupengine.SnapshotID) (backupengine.VerifyReport, error) {
		reads++
		<-release
		return backupengine.VerifyReport{}, context.Canceled
	}
	apply := func() Operation {
		plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
		if err != nil {
			t.Fatal(err)
		}
		req := snapshotApplyRequest(plan)
		req.Detach = true
		running, err := svc.ApplySnapshotRetentionPlan(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		waitForOperation1844(t, svc, running.OperationID, "completed")
		op, _ := svc.GetOperation(ctx, running.OperationID)
		return op
	}
	apply()

	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}
	req := snapshotApplyRequest(plan)
	req.Detach = true
	second, err := svc.ApplySnapshotRetentionPlan(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	waitForOperation1844(t, svc, second.OperationID, "failed")
	op, _ := svc.GetOperation(ctx, second.OperationID)

	if !strings.Contains(op.Error, "still running") {
		t.Errorf("the second apply failed with %q, want it to say an earlier read is still running", op.Error)
	}
	if reads != 1 {
		t.Errorf("%d reads started, want one", reads)
	}
	close(release)
	time.Sleep(50 * time.Millisecond)
}
