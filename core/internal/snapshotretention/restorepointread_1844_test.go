package snapshotretention_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/snapshotretention"
	"github.com/retnd/retnd/core/internal/state"
)

const scrubCadence1844 = 7 * 24 * time.Hour

type clock1844 struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock1844) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock1844) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

func pruner1844(j *state.Journal, repo *fakeRepository) (snapshotretention.Pruner, *clock1844) {
	clock := &clock1844{at: pruneNow}
	return snapshotretention.Pruner{Catalog: j, Repository: repo, Cadence: scrubCadence1844, Now: clock.now}, clock
}

func recordRead1844(t *testing.T, j *state.Journal, runID string, outcome state.SnapshotReadOutcome, at time.Time, why string) {
	t.Helper()
	err := j.RecordSnapshotRead(context.Background(), state.SnapshotRead{
		RunID: runID, Outcome: outcome, Level: string(model.LevelContentFull),
		StartedAt: at.Add(-time.Minute), FinishedAt: at, BytesRead: 1 << 20, FilesRead: 2, Reason: why,
	})
	if err != nil {
		t.Fatalf("RecordSnapshotRead(%s, %s): %v", runID, outcome, err)
	}
}

func summary1844(t *testing.T, j *state.Journal, runID string) state.SnapshotReadSummary {
	t.Helper()
	got, err := j.SnapshotReadSummary(context.Background(), runID)
	if err != nil {
		t.Fatalf("SnapshotReadSummary(%s): %v", runID, err)
	}
	return got
}

func heldWhy1844(t *testing.T, verdicts []snapshotretention.Verdict, planned []string) {
	t.Helper()
	for _, name := range planned {
		v := verdictFor(t, verdicts, name)
		if v.Action != snapshotretention.Refuse || v.HoldReason == "" || !strings.Contains(v.Reason, "m-d0") {
			t.Errorf("%s: action %s, hold reason %q, reason %q; want a refusal that names the restore point m-d0 and says why", name, v.Action, v.HoldReason, v.Reason)
		}
	}
}

func TestApplyReadsTheRestorePointInFullBeforeTheFirstDelete_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-read")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	p.Pace = func(context.Context, int) error { return nil }

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if got := repo.verified(); !reflect.DeepEqual(got, []string{"m-d0"}) {
		t.Fatalf("the repository was asked to verify %v, want exactly the restore point m-d0", got)
	}
	if got := repo.requests[0]; got.Level != model.LevelContentFull || got.Pace == nil {
		t.Errorf("the read asked for level %q with pace %v, want content_full through the shared pacer", got.Level, got.Pace != nil)
	}
	if got := repo.deletedIDs(); !reflect.DeepEqual(got, manifests("d2", "d3", "d4")) {
		t.Errorf("deleted %v, want d2, d3 and d4 once the restore point read clean", got)
	}
	if repo.events[0] != "verify m-d0" {
		t.Errorf("the first thing the repository was asked was %q, want the read to come before every delete (%v)", repo.events[0], repo.events)
	}
	if got := summary1844(t, j, "run-d0"); got.LastGoodAt == nil {
		t.Errorf("no good read is on record for the restore point after a clean read: %+v", got)
	}
}

func TestADamagedRestorePointDeletesNothingAndIsRecordedAsBadNews_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-damage")
	repo := newFakeRepository()
	repo.verify = func(context.Context, backupengine.SnapshotID, backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		return backupengine.VerifyReport{Errors: []string{"file a.bin could not be read back: blob p123 is missing"}}, errors.New("verifying snapshot m-d0 at level content_full: 1 finding")
	}
	p, _ := pruner1844(j, repo)

	applied, err := applyPlanned(ctx, p, pruneNow, bs)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}

	assertNothingTouched(t, j, "uuid-1844-damage", repo)
	heldWhy1844(t, applied, manifests("d2", "d3", "d4"))
	got := summary1844(t, j, "run-d0")
	if got.LastBadAt == nil || !strings.Contains(got.LastBadReason, "blob p123 is missing") {
		t.Errorf("bad news on record: %+v, want the damage and its finding", got)
	}
}

func TestAReadThatCouldNotRunDeletesNothingAndIsNotRecordedAsDamage_1844(t *testing.T) {
	for name, failure := range map[string]error{
		"cancelled":          fmt.Errorf("verifying snapshot m-d0: %w", context.Canceled),
		"deadline":           fmt.Errorf("verifying snapshot m-d0: %w", context.DeadlineExceeded),
		"read stopped":       fmt.Errorf("%w: the read limit would outlast the deadline", backupengine.ErrReadStopped),
		"repository offline": errors.New("opening repository storage: connection refused"),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			j, bs := fiveDaily(t, "uuid-1844-norun")
			repo := newFakeRepository()
			repo.verify = func(context.Context, backupengine.SnapshotID, backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
				return backupengine.VerifyReport{}, failure
			}
			p, _ := pruner1844(j, repo)

			applied, err := applyPlanned(ctx, p, pruneNow, bs)
			if err != nil {
				t.Fatalf("Apply: %v", err)
			}

			assertNothingTouched(t, j, "uuid-1844-norun", repo)
			heldWhy1844(t, applied, manifests("d2", "d3", "d4"))
			got := summary1844(t, j, "run-d0")
			if got.LastBadAt != nil {
				t.Errorf("a read that could not run was recorded as damage: %+v", got)
			}
			if got.IncompleteSinceGood != 1 || got.LastIncompleteAt == nil {
				t.Errorf("a read that could not run is not on record as an unfinished attempt: %+v", got)
			}
		})
	}
}

func TestAFreshFullVerificationOnRecordIsNotReadAgain_1844(t *testing.T) {
	ctx := context.Background()
	j := openCatalog(t)
	bs := backupSet(t, mustSet(t, "production", "postgres"), "uuid-1844-fresh", additionalPolicy(t, additionalDaily(2)))
	for n := 4; n >= 0; n-- {
		level := "structural"
		if n == 0 {
			level = string(model.LevelContentFull)
		}
		record(t, j, bs.ID, bs.UUID, runSpec{runID: fmt.Sprintf("run-d%d", n), snapshotID: fmt.Sprintf("m-d%d", n), startedAt: pruneNow.AddDate(0, 0, -n).Add(-3 * time.Hour), achieved: level})
	}
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if got := repo.verified(); len(got) != 0 {
		t.Errorf("verified %v, want no read when a full verification newer than the cadence is on record", got)
	}
	if got := repo.deletedIDs(); !reflect.DeepEqual(got, manifests("d2", "d3", "d4")) {
		t.Errorf("deleted %v, want d2, d3 and d4", got)
	}
}

func TestOnlyAFullVerificationCoversTheRestorePoint_1844(t *testing.T) {
	for _, level := range []string{"structural", "content_sample"} {
		t.Run(level, func(t *testing.T) {
			ctx := context.Background()
			j := openCatalog(t)
			bs := backupSet(t, mustSet(t, "production", "postgres"), "uuid-1844-"+level, additionalPolicy(t, additionalDaily(2)))
			for n := 4; n >= 0; n-- {
				record(t, j, bs.ID, bs.UUID, runSpec{runID: fmt.Sprintf("run-d%d", n), snapshotID: fmt.Sprintf("m-d%d", n), startedAt: pruneNow.AddDate(0, 0, -n).Add(-3 * time.Hour), achieved: level})
			}
			repo := newFakeRepository()
			p, _ := pruner1844(j, repo)

			if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
				t.Fatalf("Apply: %v", err)
			}
			if got := repo.verified(); !reflect.DeepEqual(got, []string{"m-d0"}) {
				t.Errorf("a %s verification on record led to reads %v, want the restore point read in full", level, got)
			}
		})
	}
}

func TestAFullVerificationOlderThanTheCadenceIsReadAgain_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-stale")
	recordRead1844(t, j, "run-d0", state.SnapshotReadGood, pruneNow.Add(-scrubCadence1844-time.Hour), "")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := repo.verified(); !reflect.DeepEqual(got, []string{"m-d0"}) {
		t.Errorf("verified %v, want a read because the one on record is older than the cadence", got)
	}
}

func TestBadNewsAfterTheLastGoodReadMeansAReadAgain_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-since")
	recordRead1844(t, j, "run-d0", state.SnapshotReadGood, pruneNow.Add(-2*time.Hour), "")
	recordRead1844(t, j, "run-d0", state.SnapshotReadBad, pruneNow.Add(-time.Hour), "a blob went missing")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := repo.verified(); !reflect.DeepEqual(got, []string{"m-d0"}) {
		t.Errorf("verified %v, want a read because bad news came after the good one", got)
	}
}

func TestOneGoodReadCountsForTheWholeCadence_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-once")
	repo := newFakeRepository()
	p, clock := pruner1844(j, repo)
	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}

	first, err := p.ReadRestorePoint(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("ReadRestorePoint: %v", err)
	}
	clock.advance(48 * time.Hour)
	second, err := p.ReadRestorePoint(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("ReadRestorePoint again: %v", err)
	}

	if first.Outcome != snapshotretention.ReadGood || first.Covered {
		t.Errorf("first reading %+v, want a fresh good read", first)
	}
	if !second.Covered || second.Outcome != snapshotretention.ReadGood {
		t.Errorf("second reading %+v, want it covered by the good read two days earlier", second)
	}
	if got := repo.verified(); len(got) != 1 {
		t.Errorf("verified %v, want one read for the whole cadence", got)
	}
}

func TestAPassWithNothingToDeleteReadsNothing_1844(t *testing.T) {
	ctx := context.Background()
	j := openCatalog(t)
	bs := backupSet(t, mustSet(t, "production", "postgres"), "uuid-1844-nothing", additionalPolicy(t, additionalDaily(7)))
	for n := 2; n >= 0; n-- {
		addRun(t, j, bs, fmt.Sprintf("d%d", n), pruneNow.AddDate(0, 0, -n).Add(-3*time.Hour))
	}
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got := deletes(plan); len(got) != 0 {
		t.Fatalf("the fixture plans deletes %v, want none", got)
	}

	sentence, err := p.RestorePointRead(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("RestorePointRead: %v", err)
	}
	reading, err := p.ReadRestorePoint(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("ReadRestorePoint: %v", err)
	}
	if _, err := p.Apply(ctx, pruneNow, bs, plan); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if sentence != "" || reading.Outcome != "" {
		t.Errorf("sentence %q and reading %+v, want neither when nothing is deleted", sentence, reading)
	}
	if got := repo.verified(); len(got) != 0 {
		t.Errorf("verified %v, want no read", got)
	}
}

func TestBadNewsArrivingDuringTheReadStopsTheDeletes_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-during")
	repo := newFakeRepository()
	p, clock := pruner1844(j, repo)
	repo.verify = func(context.Context, backupengine.SnapshotID, backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		clock.advance(time.Minute)
		recordRead1844(t, j, "run-d0", state.SnapshotReadBad, clock.now(), "a scheduled verification found damage")
		clock.advance(time.Minute)
		return backupengine.VerifyReport{Level: model.LevelContentFull, FilesVerified: 3}, nil
	}

	applied, err := applyPlanned(ctx, p, pruneNow, bs)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}

	assertNothingTouched(t, j, "uuid-1844-during", repo)
	heldWhy1844(t, applied, manifests("d2", "d3", "d4"))
}

func TestAHoldPlacedDuringTheReadStopsThatDelete_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-hold")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	repo.verify = func(context.Context, backupengine.SnapshotID, backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		_, err := j.PlaceSnapshotHold(ctx, state.SnapshotHoldRequest{HoldID: "hold-1844", RunID: "run-d3", Reason: "incident", PlacedBy: "ops", At: pruneNow})
		if err != nil {
			t.Errorf("PlaceSnapshotHold: %v", err)
		}
		return backupengine.VerifyReport{Level: model.LevelContentFull, FilesVerified: 3}, nil
	}

	applied, err := applyPlanned(ctx, p, pruneNow, bs)
	if err == nil {
		t.Fatalf("Apply: want the plan to be reported as changed because a hold arrived, got %+v", applied)
	}
	if !errors.Is(err, snapshotretention.ErrPlanChanged) {
		t.Fatalf("Apply: %v, want ErrPlanChanged", err)
	}
	if got := repo.deletedIDs(); len(got) != 0 {
		t.Errorf("deleted %v, want nothing after the plan changed during the read", got)
	}
}

func TestANewerRunThatTakesTheReadSnapshotsSlotNeverDeletesTheReadSnapshot_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-moved")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	repo.verify = func(context.Context, backupengine.SnapshotID, backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		record(t, j, bs.ID, bs.UUID, runSpec{runID: "run-new", snapshotID: "m-new", startedAt: pruneNow.Add(-time.Hour)})
		return backupengine.VerifyReport{Level: model.LevelContentFull, FilesVerified: 3}, nil
	}

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := repo.deletedIDs(); !reflect.DeepEqual(got, manifests("d2", "d3", "d4")) {
		t.Errorf("deleted %v, want only the confirmed d2, d3 and d4: m-d0 was read, and m-new taking its slot does not delete it", got)
	}
}

func TestApplyAfterReadNeverReadsAndAsksForTheReadFirst_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-after")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}

	_, err = p.ApplyAfterRead(ctx, pruneNow, bs, plan, snapshotretention.Reading{})
	if !errors.Is(err, snapshotretention.ErrReadFirst) {
		t.Fatalf("ApplyAfterRead with no read: %v, want ErrReadFirst", err)
	}
	if got := repo.verified(); len(got) != 0 {
		t.Errorf("verified %v, want ApplyAfterRead to never read", got)
	}

	reading, err := p.ReadRestorePoint(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("ReadRestorePoint: %v", err)
	}
	applied, err := p.ApplyAfterRead(ctx, pruneNow, bs, plan, reading)
	if err != nil {
		t.Fatalf("ApplyAfterRead: %v", err)
	}
	if got := deletes(applied); !reflect.DeepEqual(got, manifests("d2", "d3", "d4")) {
		t.Errorf("applied %v, want d2, d3 and d4", got)
	}
	if got := repo.verified(); len(got) != 1 {
		t.Errorf("verified %v, want the one read made outside the apply", got)
	}
}

func TestApplyAfterABadReadHoldsEveryDeleteWithItsReason_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-afterbad")
	repo := newFakeRepository()
	repo.verify = func(context.Context, backupengine.SnapshotID, backupengine.VerifyRequest) (backupengine.VerifyReport, error) {
		return backupengine.VerifyReport{Errors: []string{"pack p9 is missing"}}, errors.New("1 finding")
	}
	p, _ := pruner1844(j, repo)
	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	reading, err := p.ReadRestorePoint(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("ReadRestorePoint: %v", err)
	}
	if reading.Outcome != snapshotretention.ReadBad || !strings.Contains(reading.Why, "pack p9 is missing") {
		t.Fatalf("reading %+v, want a bad read that carries the finding", reading)
	}

	applied, err := p.ApplyAfterRead(ctx, pruneNow, bs, plan, reading)
	if err != nil {
		t.Fatalf("ApplyAfterRead: %v", err)
	}
	assertNothingTouched(t, j, "uuid-1844-afterbad", repo)
	heldWhy1844(t, applied, manifests("d2", "d3", "d4"))
}

func TestThePlanSaysWhatTheReadCoversAndWhatItCosts_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-sentence")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}

	sentence, err := p.RestorePointRead(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("RestorePointRead: %v", err)
	}
	for _, want := range []string{"m-d0", "read in full", "before the first delete", "nothing in this backup set is deleted"} {
		if !strings.Contains(sentence, want) {
			t.Errorf("the plan sentence %q does not say %q", sentence, want)
		}
	}

	if _, err := p.ReadRestorePoint(ctx, pruneNow, bs, plan); err != nil {
		t.Fatalf("ReadRestorePoint: %v", err)
	}
	covered, err := p.RestorePointRead(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("RestorePointRead after the read: %v", err)
	}
	if !strings.Contains(covered, "not read again") {
		t.Errorf("after a good read the plan sentence is %q, want it to say the restore point is not read again", covered)
	}
}

func TestAReadThatKeepsFailingToFinishIsVisibleInThePlan_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-never")
	repo := newFakeRepository()
	p, clock := pruner1844(j, repo)
	for range 3 {
		clock.advance(time.Hour)
		recordRead1844(t, j, "run-d0", state.SnapshotReadIncomplete, clock.now(), "the read was cut off by its deadline")
	}
	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}

	sentence, err := p.RestorePointRead(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("RestorePointRead: %v", err)
	}
	for _, want := range []string{"3", "did not finish", "cut off by its deadline"} {
		if !strings.Contains(sentence, want) {
			t.Errorf("the plan sentence %q does not say %q", sentence, want)
		}
	}
}

func TestADamagedRestorePointIsVisibleInThePlan_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-damagedplan")
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)
	recordRead1844(t, j, "run-d0", state.SnapshotReadBad, pruneNow.Add(-time.Hour), "blob p77 is missing")
	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}

	sentence, err := p.RestorePointRead(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("RestorePointRead: %v", err)
	}
	for _, want := range []string{"found damage", "blob p77 is missing"} {
		if !strings.Contains(sentence, want) {
			t.Errorf("the plan sentence %q does not say %q", sentence, want)
		}
	}
}

func TestWithoutLastKnownGoodProtectionTheNewestKeptSnapshotIsTheRestorePointThatIsRead_1844(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-1844-unprotected")
	off := false
	bs.Retention.ProtectLastKnownGood = &off
	repo := newFakeRepository()
	p, _ := pruner1844(j, repo)

	if _, err := applyPlanned(ctx, p, pruneNow, bs); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := repo.verified(); !reflect.DeepEqual(got, []string{"m-d0"}) {
		t.Errorf("verified %v, want the newest kept snapshot m-d0", got)
	}
}

var _ = config.BackupSet{}
