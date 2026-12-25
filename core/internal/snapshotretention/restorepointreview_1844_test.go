package snapshotretention_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/snapshotretention"
	"github.com/retnd/retnd/core/internal/state"
)

func TestAGoodReadDatedInTheFutureDoesNotCoverTheRestorePoint_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-future")
	recordRead1844(t, j, "run-d0", state.SnapshotReadGood, pruneNow.Add(60*24*time.Hour), "")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if got := repo.verified(); !reflect.DeepEqual(got, []string{"m-d0"}) {
		t.Errorf("verified %v, want the restore point read again because the good read on record is dated in the future", got)
	}
}

func TestBadNewsIsOrderedByTheJournalAndNotByTheClock_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-order")
	recordRead1844(t, j, "run-d0", state.SnapshotReadGood, pruneNow.Add(-time.Hour), "")
	recordRead1844(t, j, "run-d0", state.SnapshotReadBad, pruneNow.Add(-3*time.Hour), "found after the clock was put right")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if got := repo.verified(); !reflect.DeepEqual(got, []string{"m-d0"}) {
		t.Errorf("verified %v, want a read again: the bad record was written after the good one", got)
	}
}

func TestBadNewsWrittenDuringTheReadWithAnEarlierTimeStillStopsTheDeletes_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-earlier")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	repo.verify = func(context.Context, backupengine.SnapshotID, backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		recordRead1844(t, j, "run-d0", state.SnapshotReadBad, pruneNow.Add(-48*time.Hour), "written with a clock that was behind")
		return backupengine.VerifyReport{Level: model.LevelContentFull, FilesVerified: 3}, nil
	}

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	assertNothingTouched(t, j, "uuid-1844-earlier", repo)
}

func TestAReadEndedByACancelledContextIsIncompleteAndNotAnError_1844(t *testing.T) {
	j, bs := fiveDaily(t, "uuid-1844-dead")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	repo := newFakeRepository()
	repo.verify = func(c context.Context, _ backupengine.SnapshotID, _ backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		cancel()
		return backupengine.VerifyReport{}, fmt.Errorf("verifying snapshot m-d0: %w", c.Err())
	}
	p, _ := pruner1844(j, repo)
	plan, err := p.Decide(context.Background(), pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}

	reading, err := p.ReadRestorePoint(ctx, pruneNow, bs, plan)

	if err != nil {
		t.Fatalf("ReadRestorePoint: %v, want the read that could not finish reported as a reading and not as an error", err)
	}
	if reading.Outcome != snapshotretention.ReadIncomplete || reading.Attempts != 1 {
		t.Errorf("reading %+v, want incomplete on its first attempt", reading)
	}
}

func TestANewerRunArrivingDuringTheReadDoesNotStopTheConfirmedDeletes_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-newer")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	repo.verify = func(context.Context, backupengine.SnapshotID, backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		record(t, j, bs.ID, bs.UUID, runSpec{runID: "run-new", snapshotID: "m-new", startedAt: pruneNow.Add(-time.Hour)})
		return backupengine.VerifyReport{Level: model.LevelContentFull, FilesVerified: 3}, nil
	}

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("Apply: %v, want the confirmed deletes to go on: m-d0 was read, is still kept, and every delete is older than it", err)
	}

	if got := repo.deletedIDs(); !reflect.DeepEqual(got, manifests("d2", "d3", "d4")) {
		t.Errorf("deleted %v, want exactly the confirmed d2, d3 and d4", got)
	}
	if got := repo.verified(); !reflect.DeepEqual(got, []string{"m-d0"}) {
		t.Errorf("verified %v, want the one read of m-d0 and no read of the newer run", got)
	}
}

func TestANewerRunDoesNotHideAHoldPlacedDuringTheRead_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-newerhold")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	repo.verify = func(context.Context, backupengine.SnapshotID, backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		record(t, j, bs.ID, bs.UUID, runSpec{runID: "run-new", snapshotID: "m-new", startedAt: pruneNow.Add(-time.Hour)})
		if _, err := j.PlaceSnapshotHold(ctx, state.SnapshotHoldRequest{HoldID: "hold-1844b", RunID: "run-d3", Reason: "incident", PlacedBy: "ops", At: pruneNow}); err != nil {
			t.Errorf("PlaceSnapshotHold: %v", err)
		}
		return backupengine.VerifyReport{Level: model.LevelContentFull, FilesVerified: 3}, nil
	}

	_, err := applyPlanned(ctx, p, pruneNow, bs)

	if !errors.Is(err, snapshotretention.ErrPlanChanged) {
		t.Fatalf("Apply: %v, want ErrPlanChanged: a hold arrived as well", err)
	}
	if got := repo.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted %v, want nothing", got)
	}
}

func TestADeleteNewerThanTheReadSnapshotIsNeverAllowedByTheAnchor_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-anchor")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	reading, err := p.ReadRestorePoint(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("ReadRestorePoint: %v", err)
	}
	record(t, j, bs.ID, bs.UUID, runSpec{runID: "run-new", snapshotID: "m-new", startedAt: pruneNow.Add(-time.Hour)})
	forged := append([]snapshotretention.Verdict(nil), plan...)
	for i := range forged {
		if forged[i].Run == "run-d0" {
			forged[i].Action = snapshotretention.Delete
		}
	}

	_, err = p.ApplyAfterRead(ctx, pruneNow, bs, forged, reading)

	if !errors.Is(err, snapshotretention.ErrPlanChanged) {
		t.Errorf("ApplyAfterRead: %v, want ErrPlanChanged for a confirmed plan that deletes the snapshot that was read", err)
	}
	if got := repo.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted %v, want nothing", got)
	}
}
