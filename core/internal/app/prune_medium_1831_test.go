package app

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/retention"
	"github.com/retnd/retnd/core/internal/state"
)

func (r *pruneRig1831) addMediumCopyOfNewest(t *testing.T, bsIndex int, class string, verifiedAt *time.Time, dropLocal bool) {
	t.Helper()
	ctx := context.Background()
	bs := r.sets[bsIndex]
	rec, err := r.journal.Get(ctx, r.newest[bs.ID].Artifact)
	if err != nil {
		t.Fatal(err)
	}
	local, _ := rec.LocalPlacement()
	size := int64(11)
	updates := []state.PlacementUpdate{{
		Medium: "offsite", Location: "k/new.dump", Size: &size, Hash: rec.LocalHash, HashAlg: "sha256",
		VerificationClass: class, VerifiedAt: verifiedAt, Status: state.PlacementActive,
	}}
	if dropLocal {
		if err := os.Remove(local.Location); err != nil {
			t.Fatal(err)
		}
		updates = append(updates, state.PlacementUpdate{Medium: state.MediumLocal, Location: local.Location, Status: state.PlacementGone})
	}
	for _, u := range updates {
		u := u
		if _, err := r.journal.RecordTransition(ctx, state.Transition{
			Artifact: rec.Artifact, Key: "second-copy-" + u.Medium, From: rec.State, To: rec.State, OccurredAt: rec.UpdatedAt, Placement: &u,
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func oldVerdict1831(plan PrunePlan) (retention.PruneVerdict, bool) {
	for _, v := range plan.Verdicts {
		if v.Artifact.Name == "old.dump" {
			return v, true
		}
	}
	return retention.PruneVerdict{}, false
}

func TestIssue1831_PruneReadsTheLocalRestorePointThatAlsoHasACopyOnAMedium(t *testing.T) {
	rig := newPruneRig1831(t, "", "alpha")
	bs := rig.sets[0]
	rig.addMediumCopyOfNewest(t, 0, state.VerificationExistence, nil, false)
	rig.overwriteNewest(t, bs)

	if _, err := rig.svc.PruneApply(context.Background(), bs.ID); err != nil {
		t.Fatal(err)
	}
	requireFile1831(t, bs, "old.dump", true)
	if got := rig.svc.Reads.Totals()[localread.OpDeleteGate]; got != 11 {
		t.Errorf("the local restore point was read %d bytes before the delete, want 11", got)
	}
	if got := rig.stateOfNewest(t, bs); got != "QUARANTINED_LOST" {
		t.Errorf("the rotten local copy is %s, want QUARANTINED_LOST", got)
	}
}

func TestIssue1831_PruneDeletesAfterReadingTheLocalRestorePointThatAlsoHasACopyOnAMedium(t *testing.T) {
	rig := newPruneRig1831(t, "", "alpha")
	bs := rig.sets[0]
	rig.addMediumCopyOfNewest(t, 0, state.VerificationExistence, nil, false)

	if _, err := rig.svc.PruneApply(context.Background(), bs.ID); err != nil {
		t.Fatal(err)
	}
	requireFile1831(t, bs, "old.dump", false)
	if got := rig.svc.Reads.Totals()[localread.OpDeleteGate]; got != 11 {
		t.Errorf("the local restore point was read %d bytes, want 11", got)
	}
}

func TestIssue1831_PruneHoldsWhenTheRestorePointIsOnlyOnAMediumAndNoReadOfItIsOnRecord(t *testing.T) {
	rig := newPruneRig1831(t, "", "alpha")
	bs := rig.sets[0]
	rig.addMediumCopyOfNewest(t, 0, state.VerificationExistence, nil, true)

	plan, err := rig.svc.PruneApply(context.Background(), bs.ID)
	if err != nil {
		t.Fatal(err)
	}
	requireFile1831(t, bs, "old.dump", true)
	v, ok := oldVerdict1831(plan)
	if !ok || v.Action != retention.PruneRefuse || !strings.Contains(v.Reason, "new.dump") || !strings.Contains(v.Reason, "offsite") {
		t.Errorf("old.dump is not held with a reason naming the restore point and the medium: %+v", v)
	}
}

func TestIssue1831_PruneHoldsWhenTheOnlyFullReadOfTheMediumCopyIsOlderThanTheCadence(t *testing.T) {
	rig := newPruneRig1831(t, "", "alpha")
	bs := rig.sets[0]
	old := time.Date(2026, 8, 28, 12, 0, 0, 0, time.UTC).Add(-30 * 24 * time.Hour)
	rig.addMediumCopyOfNewest(t, 0, state.VerificationContent, &old, true)

	if _, err := rig.svc.PruneApply(context.Background(), bs.ID); err != nil {
		t.Fatal(err)
	}
	requireFile1831(t, bs, "old.dump", true)
}

func TestIssue1831_PruneDeletesWhenTheMediumCopyOfTheRestorePointWasReadInFullRecently(t *testing.T) {
	rig := newPruneRig1831(t, "", "alpha")
	bs := rig.sets[0]
	recent := time.Date(2026, 8, 28, 12, 0, 0, 0, time.UTC).Add(-24 * time.Hour)
	rig.addMediumCopyOfNewest(t, 0, state.VerificationContent, &recent, true)

	if _, err := rig.svc.PruneApply(context.Background(), bs.ID); err != nil {
		t.Fatal(err)
	}
	requireFile1831(t, bs, "old.dump", false)
}

func TestIssue1831_PrunePreviewSaysWhyAMediumOnlyRestorePointHoldsTheDelete(t *testing.T) {
	rig := newPruneRig1831(t, "", "alpha")
	bs := rig.sets[0]
	rig.addMediumCopyOfNewest(t, 0, state.VerificationExistence, nil, true)

	plan, err := rig.svc.PrunePreview(context.Background(), bs.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.RestorePointRead, "new.dump") || !strings.Contains(plan.RestorePointRead, "offsite") {
		t.Errorf("the preview does not say the medium copy has not been read: %q", plan.RestorePointRead)
	}
}

func TestIssue1831_PrunePreviewSentencesAreCompleteSentences(t *testing.T) {
	rig := newPruneRig1831(t, "", "alpha")
	plan, err := rig.svc.PrunePreview(context.Background(), rig.sets[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	want := "Before the first delete, new.dump is read in full and compared with the journal. If it no longer matches, it is quarantined and this plan is made again without it, and if it cannot be read, nothing in this backup set is deleted."
	if plan.RestorePointRead != want {
		t.Errorf("read sentence = %q, want %q", plan.RestorePointRead, want)
	}

	rig.addMediumCopyOfNewest(t, 0, state.VerificationExistence, nil, true)
	plan, err = rig.svc.PrunePreview(context.Background(), rig.sets[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	want = "Nothing in this backup set can be deleted yet: new.dump is only on storage medium offsite, and no full read of that copy is on record from the last 7 days. Read that copy in full first."
	if plan.RestorePointRead != want {
		t.Errorf("hold sentence = %q, want %q", plan.RestorePointRead, want)
	}
}
