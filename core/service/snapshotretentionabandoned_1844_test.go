package service

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
)

func TestSnapshotRetention_AnApplyWhileAnAbandonedReadIsStillRunningSaysSo_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	svc.state.Load().inner.SnapshotReadIdleLimit = 30 * time.Millisecond
	release := make(chan struct{})
	defer func() {
		close(release)
		time.Sleep(50 * time.Millisecond)
	}()
	var reads atomic.Int32
	engine.verifyHook = func(context.Context, backupengine.SnapshotID) (backupengine.VerifyReport, error) {
		reads.Add(1)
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
	_, err = svc.ApplySnapshotRetentionPlan(ctx, req)
	again, perr := svc.SnapshotRetention(ctx, snapshotSetID)
	if perr != nil || !strings.Contains(again.RestorePointRead, "still running") {
		t.Errorf("the plan says %q (%v), want it to say an earlier read is still running", again.RestorePointRead, perr)
	}

	if err == nil || err.Error() != ErrSnapshotReadStillRunning.Error() || !strings.HasSuffix(err.Error(), ".") || strings.Contains(err.Error(), ":") {
		t.Errorf("the second apply returned %q, want the bare sentence ending in a full stop", err)
	}
	if !errors.Is(err, ErrSnapshotReadStillRunning) || !strings.Contains(err.Error(), "still running") {
		t.Errorf("the second apply returned %v, want it to say an earlier read is still running", err)
	}
	if got := reads.Load(); got != 1 {
		t.Errorf("%d reads started, want one", got)
	}
}
