package service

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/obs"
)

func waitGood1844(t *testing.T, svc *BackupService) {
	t.Helper()
	for range 200 {
		s, err := svc.journal.SnapshotReadSummary(context.Background(), "run-d0")
		if err == nil && s.LastGoodID > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no good read was recorded")
}

func TestSnapshotRetention_ACancelAnsweredAfterTheReadDeletesNothing_1844(t *testing.T) {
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
		t.Fatal(err)
	}
	read.waitForTheRead(t)
	svc.runOnce.Lock()
	close(read.release)
	waitGood1844(t, svc)
	c, err := svc.CancelAssuranceOperation(ctx, running.OperationID)
	svc.runOnce.Unlock()
	t.Logf("cancel answered %+v err %v", c, err)
	waitForOperation1844(t, svc, running.OperationID, "completed")
	if got := engine.deletedIDs(); err == nil && len(got) > 0 {
		t.Errorf("the cancel was accepted before the first delete and %v were deleted", got)
	}
}

func TestSnapshotRetention_TheBusyMarkIsReleasedAfterAPanic_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	engine.verifyHook = func(context.Context, backupengine.SnapshotID) (backupengine.VerifyReport, error) { panic("boom") }
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan))
	t.Logf("after the panic: %v, deleted %v", err, engine.deletedIDs())
	engine.verifyHook = func(context.Context, backupengine.SnapshotID) (backupengine.VerifyReport, error) {
		return backupengine.VerifyReport{Level: model.LevelContentFull, FilesVerified: 1}, nil
	}
	plan, err = svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if _, err = svc.ApplySnapshotRetentionPlan(ctx, snapshotApplyRequest(plan)); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil || len(engine.deletedIDs()) != 3 {
		t.Errorf("the next apply: %v, deleted %v", err, engine.deletedIDs())
	}
}

func TestSnapshotRetention_ACloseDuringTheReadDeletesNothing_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	entered := make(chan struct{})
	engine.verifyHook = func(c context.Context, _ backupengine.SnapshotID) (backupengine.VerifyReport, error) {
		close(entered)
		<-c.Done()
		return backupengine.VerifyReport{}, c.Err()
	}
	plan, err := svc.SnapshotRetention(ctx, snapshotSetID)
	if err != nil {
		t.Fatal(err)
	}
	req := snapshotApplyRequest(plan)
	req.Detach = true
	if _, err := svc.ApplySnapshotRetentionPlan(ctx, req); err != nil {
		t.Fatal(err)
	}
	<-entered
	at := time.Now()
	err = svc.Close()
	t.Logf("closed in %s: %v", time.Since(at), err)
	if got := engine.deletedIDs(); len(got) > 0 {
		t.Errorf("deleted %v", got)
	}
}

func TestSnapshotRetention_TheLimitIsLoggedWhileTheStorageCallIsStillStuck_1844(t *testing.T) {
	svc, engine := openSnapshotApplyService(t)
	ctx := context.Background()
	var log lockedBuffer1844
	svc.logger = obs.New(&log, obs.LevelInfo)
	svc.state.Load().inner.SnapshotReadIdleLimit = 50 * time.Millisecond
	release := make(chan struct{})
	engine.verifyHook = func(context.Context, backupengine.SnapshotID) (backupengine.VerifyReport, error) {
		<-release
		return backupengine.VerifyReport{}, context.Canceled
	}
	defer close(release)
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

	if !strings.Contains(log.String(), "snapshot_restore_point_unfinished") {
		t.Errorf("no unfinished-read warning in:\n%s", log.String())
	}
	if got := engine.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted %v", got)
	}
}

type lockedBuffer1844 struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer1844) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer1844) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
