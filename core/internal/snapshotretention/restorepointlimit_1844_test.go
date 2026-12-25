package snapshotretention_test

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/snapshotretention"
)

func TestAReadThatOurOwnPacerHoldsBackIsNotIdle_1844(t *testing.T) {
	j, bs := fiveDaily(t, "uuid-1844r3-pause")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	p.IdleLimit = 100 * time.Millisecond
	p.Pace = func(ctx context.Context, _ int) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(400 * time.Millisecond):
			return nil
		}
	}
	repo.verify = func(ctx context.Context, _ backupengine.SnapshotID, req backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		if err := req.Pace(ctx, 1024); err != nil {
			return backupengine.VerifyReport{}, err
		}
		return clean1844(), nil
	}
	plan, err := p.Decide(context.Background(), pruneNow, bs)
	if err != nil {
		t.Fatal(err)
	}
	reading, err := p.ReadRestorePoint(context.Background(), pruneNow, bs, plan)
	t.Logf("reading %+v err %v", reading, err)
	if reading.Outcome != "good" {
		t.Error("our own pacer made the read wait and the idle limit stopped it")
	}
}

func TestAStorageCallThatIgnoresItsContextDoesNotOutliveTheLimit_1844(t *testing.T) {
	j, bs := fiveDaily(t, "uuid-1844r3-stuck")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	p.IdleLimit = 50 * time.Millisecond
	release := make(chan struct{})
	repo.verify = func(ctx context.Context, _ backupengine.SnapshotID, _ backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		<-release
		return backupengine.VerifyReport{}, ctx.Err()
	}
	plan, err := p.Decide(context.Background(), pruneNow, bs)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = p.ReadRestorePoint(context.Background(), pruneNow, bs, plan)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Error("40 idle limits later the read has not come back")
	}
	close(release)
	<-done
}

func TestTheLimitIsReportedWhenItFiresEvenIfTheCallNeverReturns_1844(t *testing.T) {
	j, bs := fiveDaily(t, "uuid-1844r3-warn")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	p.IdleLimit = 50 * time.Millisecond
	fired := make(chan string, 1)
	p.OnLimit = func(snapshot backupengine.SnapshotID, why string) { fired <- string(snapshot) + ": " + why }
	release := make(chan struct{})
	repo.verify = func(ctx context.Context, _ backupengine.SnapshotID, _ backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		<-release
		return backupengine.VerifyReport{}, ctx.Err()
	}
	plan, err := p.Decide(context.Background(), pruneNow, bs)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = p.ReadRestorePoint(context.Background(), pruneNow, bs, plan) }()

	select {
	case got := <-fired:
		if !strings.Contains(got, "m-d0") || !strings.Contains(got, "no bytes were read") {
			t.Errorf("limit reported as %q, want the snapshot and the reason", got)
		}
	case <-time.After(2 * time.Second):
		t.Error("the limit fired and nothing was reported while the call was still stuck")
	}
	close(release)
}

func TestAStoppedReadWithFindingsIsIncompleteAndKeepsTheFindingsInTheReason_1844(t *testing.T) {
	report := backupengine.VerifyReport{Errors: []string{"a/b.bin could not be read back", "c/d.bin could not be read back"}}

	outcome, why := snapshotretention.ClassifyRead(report, fmt.Errorf("verifying: %w", backupengine.ErrReadStopped))

	if outcome != snapshotretention.ReadIncomplete {
		t.Errorf("outcome %s, want incomplete: a repository that is gone is never damage", outcome)
	}
	if !strings.Contains(why, "a/b.bin") {
		t.Errorf("reason %q, want the findings kept in it", why)
	}
}

func TestACancelledApplyDeletesNothingMore_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844r3-cancel")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	var cancelled atomic.Bool
	p.Cancelled = cancelled.Load
	repo.onDelete = func(backupengine.SnapshotID) { cancelled.Store(true) }

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if got := repo.deletedIDs(); len(got) != 1 {
		t.Errorf("deleted %v, want only the delete that was already under way when the cancel came", got)
	}
}
