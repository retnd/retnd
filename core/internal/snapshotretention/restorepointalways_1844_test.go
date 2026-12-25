package snapshotretention_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func clean1844() backupengine.VerifyReport {
	return backupengine.VerifyReport{Level: model.LevelContentFull, FilesVerified: 3}
}

func TestAnApplyReadsTheRestorePointEvenWithAGoodReadOnRecord_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-always")
	recordRead1844(t, j, "run-d0", state.SnapshotReadGood, pruneNow.Add(-time.Hour), "")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if got := repo.verified(); !reflect.DeepEqual(got, []string{"m-d0"}) {
		t.Errorf("verified %v, want the restore point read in this apply whatever is on record", got)
	}
}

func TestAnApplyReadsTheRestorePointEvenWhenTheRunVerifiedItInFull_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-ownfull")
	record(t, j, bs.ID, bs.UUID, runSpec{runID: "run-full", snapshotID: "m-full", startedAt: pruneNow.Add(-time.Hour), achieved: "content_full"})
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if got := repo.verified(); !reflect.DeepEqual(got, []string{"m-full"}) {
		t.Errorf("verified %v, want the restore point read in this apply, not taken from the run's own verification", got)
	}
}

func TestBadNewsDuringAReadHoldsThatPassAndTheNextPassReadsAgain_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-forgotten")
	repo := newFakeRepository()
	p, clock := pruner1844(j, repo)
	repo.verify = func(context.Context, backupengine.SnapshotID, backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		recordRead1844(t, j, "run-d0", state.SnapshotReadBad, clock.now(), "operator verification found damage during the read")
		repo.verify = nil
		return clean1844(), nil
	}

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("pass 1: %v", err)
	}
	if got := repo.deletedIDs(); len(got) != 0 {
		t.Fatalf("pass 1 deleted %v, want nothing: damage was reported during its read", got)
	}
	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("pass 2: %v", err)
	}

	if got := repo.verified(); !reflect.DeepEqual(got, []string{"m-d0", "m-d0"}) {
		t.Errorf("verified %v, want a fresh read in pass 2", got)
	}
	if got := repo.deletedIDs(); !reflect.DeepEqual(got, manifests("d2", "d3", "d4")) {
		t.Errorf("deleted %v, want pass 2 to delete once its own read was clean", got)
	}
}

func TestAReadThatMakesNoProgressEndsAsIncomplete_1844(t *testing.T) {
	j, bs := fiveDaily(t, "uuid-1844-idle")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	p.IdleLimit = 100 * time.Millisecond
	repo.verify = func(ctx context.Context, _ backupengine.SnapshotID, _ backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		<-ctx.Done()
		return backupengine.VerifyReport{}, fmt.Errorf("verifying snapshot m-d0: %w", ctx.Err())
	}
	plan, err := p.Decide(context.Background(), pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}

	reading, err := p.ReadRestorePoint(context.Background(), pruneNow, bs, plan)

	if err != nil {
		t.Fatalf("ReadRestorePoint: %v", err)
	}
	if reading.Outcome != "incomplete" || !strings.Contains(reading.Why, "no bytes were read") {
		t.Errorf("reading %+v, want incomplete and a reason that says no bytes were read", reading)
	}
}

func TestAReadThatKeepsProgressingIsNotStoppedByTheIdleLimit_1844(t *testing.T) {
	j, bs := fiveDaily(t, "uuid-1844-slow")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	p.IdleLimit = 150 * time.Millisecond
	repo.verify = func(ctx context.Context, _ backupengine.SnapshotID, req backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		for range 8 {
			time.Sleep(60 * time.Millisecond)
			if err := req.Pace(ctx, 1024); err != nil {
				return backupengine.VerifyReport{}, err
			}
		}
		return clean1844(), nil
	}
	plan, err := p.Decide(context.Background(), pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}

	reading, err := p.ReadRestorePoint(context.Background(), pruneNow, bs, plan)

	if err != nil {
		t.Fatalf("ReadRestorePoint: %v", err)
	}
	if reading.Outcome != "good" {
		t.Errorf("reading %+v, want a good read: it never stood still for the idle limit, although it took longer than the limit in all", reading)
	}
}

func TestThePlanSaysTheApplyReadsTheRestorePointInFullFirstWithSizeAndTime_1844(t *testing.T) {
	ctx := context.Background()
	j := openCatalog(t)
	bs := backupSet(t, mustSet(t, "production", "postgres"), "uuid-1844-size", additionalPolicy(t, additionalDaily(2)))
	for n := 4; n >= 0; n-- {
		spec := runSpec{runID: fmt.Sprintf("run-d%d", n), snapshotID: fmt.Sprintf("m-d%d", n), startedAt: pruneNow.AddDate(0, 0, -n).Add(-3 * time.Hour)}
		if n == 0 {
			spec.logicalBytes = 5 << 30
		}
		record(t, j, bs.ID, bs.UUID, spec)
	}
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	p.Rate = func() int64 { return 10 << 20 }
	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}

	sentence, err := p.RestorePointRead(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("RestorePointRead: %v", err)
	}

	for _, want := range []string{"m-d0", "this apply reads it in full first", "5.0 GiB", "10.0 MiB/s", "about 9 minutes", "nothing in this backup set is deleted"} {
		if !strings.Contains(sentence, want) {
			t.Errorf("the plan sentence %q does not say %q", sentence, want)
		}
	}
	if strings.Contains(sentence, "not read again") {
		t.Errorf("the plan sentence %q still talks about a read that is not repeated", sentence)
	}

	p.Rate = func() int64 { return 0 }
	sentence, err = p.RestorePointRead(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("RestorePointRead: %v", err)
	}
	if !strings.Contains(sentence, "5.0 GiB") || !strings.Contains(sentence, "not rate limited") {
		t.Errorf("without a rate limit the plan sentence is %q, want the size and that it is not rate limited", sentence)
	}
}

func TestADeleteIsHeldWhenTheReadSnapshotVanishesFromTheRepositoryDuringTheRead_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-vanish")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	repo.verify = func(context.Context, backupengine.SnapshotID, backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		addRun(t, j, bs, "new", pruneNow.Add(-time.Hour))
		repo.mu.Lock()
		repo.missing["m-d0"] = true
		repo.mu.Unlock()
		return clean1844(), nil
	}

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if got := repo.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted %v although the only snapshot that was read is no longer in the repository", got)
	}
}

func TestEveryDeleteChecksThatTheReadSnapshotIsStillThere_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-eachdelete")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	repo.onDelete = func(backupengine.SnapshotID) {
		repo.mu.Lock()
		repo.missing["m-d0"] = true
		repo.mu.Unlock()
	}

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if got := repo.deletedIDs(); len(got) != 1 {
		t.Errorf("deleted %v, want exactly the first: the read snapshot went away after it and the rest are held", got)
	}
}

func TestADayWithSeveralRunsStillPrunesWhenANewerOneArrives_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-severaladay")
	addRun(t, j, bs, "today2", pruneNow.Add(-150*time.Minute))
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	n := 0
	repo.verify = func(context.Context, backupengine.SnapshotID, backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		n++
		addRun(t, j, bs, fmt.Sprintf("n%d", n), pruneNow.Add(time.Duration(n*10-120)*time.Minute))
		return clean1844(), nil
	}

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("the first apply: %v, want the confirmed deletes to go on although a newer run took over the displacing slot", err)
	}

	if len(repo.deletedIDs()) == 0 {
		t.Error("the first apply deleted nothing")
	}
}

func TestAChainOfSameDayRunsAlwaysLeavesASnapshotThatWasRead_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-chain")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	read := map[string]bool{}
	n, pass := 0, 0
	repo.verify = func(_ context.Context, id backupengine.SnapshotID, _ backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		read[string(id)] = true
		if pass%2 == 0 {
			n++
			addRun(t, j, bs, fmt.Sprintf("n%d", n), pruneNow.Add(time.Duration(n*10-120)*time.Minute))
		}
		return clean1844(), nil
	}
	repo.onDelete = func(id backupengine.SnapshotID) {
		repo.mu.Lock()
		defer repo.mu.Unlock()
		for m := range read {
			if !repo.missing[backupengine.SnapshotID(m)] {
				return
			}
		}
		t.Errorf("after deleting %s no snapshot that was read is left", id)
	}
	for ; pass < 8; pass++ {
		if pass%2 == 1 {
			n++
			addRun(t, j, bs, fmt.Sprintf("n%d", n), pruneNow.Add(time.Duration(n*10-120)*time.Minute))
		}
		if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
			t.Logf("pass %d: %v", pass, err)
		}
	}
}
