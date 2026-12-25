package snapshotretention_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/snapshotretention"
)

func TestANewReadIsRefusedWhileAnAbandonedOneIsStillRunning_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-abandoned")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	p.IdleLimit = 30 * time.Millisecond
	var calls atomic.Int32
	release := make(chan struct{})
	repo.verify = func(c context.Context, _ backupengine.SnapshotID, _ backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		calls.Add(1)
		<-release
		return backupengine.VerifyReport{}, c.Err()
	}
	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	first, err := p.ReadRestorePoint(ctx, pruneNow, bs, plan)
	if err != nil || first.Outcome != snapshotretention.ReadIncomplete {
		t.Fatalf("first read: %+v, %v, want an incomplete read that was given up on", first, err)
	}

	_, err = p.ReadRestorePoint(ctx, pruneNow, bs, plan)

	if !errors.Is(err, snapshotretention.ErrReadStillRunning) {
		t.Errorf("second read error %v, want ErrReadStillRunning", err)
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("Verify was called %d times, want the one abandoned call only", got)
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		reading, err := p.ReadRestorePoint(ctx, pruneNow, bs, plan)
		if err == nil {
			if reading.Outcome == "" {
				t.Error("empty reading after the abandoned read ended")
			}
			return
		}
		if !errors.Is(err, snapshotretention.ErrReadStillRunning) || time.Now().After(deadline) {
			t.Fatalf("read after the abandoned one ended: %v, want it to run again", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAnAbandonedReadDoesNotBlockTheSameSetOnOtherStorage_1859(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1859-moved")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	p.IdleLimit = 30 * time.Millisecond
	release := make(chan struct{})
	defer close(release)
	repo.verify = func(c context.Context, _ backupengine.SnapshotID, _ backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		<-release
		return backupengine.VerifyReport{}, c.Err()
	}
	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if _, err := p.ReadRestorePoint(ctx, pruneNow, bs, plan); err != nil {
		t.Fatalf("first read: %v", err)
	}

	moved := bs
	moved.Repository.Domain = "healthy-storage"
	other, _ := pruner1844(j, newFakeRepository())
	_, err = other.ReadRestorePoint(ctx, pruneNow, moved, plan)

	if errors.Is(err, snapshotretention.ErrReadStillRunning) {
		t.Errorf("a set pointed at other storage is refused because of a read on the old one: %v", err)
	}
}

func TestThePlanSaysWhenAnAbandonedReadIsStillRunning_1859(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1859-plan")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	p.IdleLimit = 30 * time.Millisecond
	release := make(chan struct{})
	defer close(release)
	repo.verify = func(c context.Context, _ backupengine.SnapshotID, _ backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		<-release
		return backupengine.VerifyReport{}, c.Err()
	}
	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if _, err := p.ReadRestorePoint(ctx, pruneNow, bs, plan); err != nil {
		t.Fatalf("first read: %v", err)
	}

	sentence, err := p.RestorePointRead(ctx, pruneNow, bs, plan)

	if err != nil || !strings.Contains(sentence, "still running") {
		t.Errorf("plan sentence %q (%v), want it to say an earlier read is still running", sentence, err)
	}
}

func TestTheRefusalSentenceIsPlainProseEndingInAFullStop_1859(t *testing.T) {
	text := snapshotretention.ErrReadStillRunning.Error()
	if strings.Contains(text, ":") || !strings.HasSuffix(text, ".") || text[0] < 'A' || text[0] > 'Z' {
		t.Errorf("sentence %q, want a capitalised sentence with no package prefix and a full stop", text)
	}
}
