package snapshotlifecycle_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/snapshotlifecycle"
	"github.com/retnd/retnd/core/internal/snapshotretention"
	"github.com/retnd/retnd/core/internal/state"
)

func pointWithCompleteness(id string, set model.BackupSetID, start time.Time, tag string, tagged bool) backupengine.SnapshotInfo {
	info := repositoryPoint(id, set, testDomain, start)
	delete(info.Tags, backupengine.TagKeySourceComplete)

	if tagged {
		info.Tags[backupengine.TagKeySourceComplete] = tag
	}

	return info
}

func TestRun_TheManifestAndTheRowCarryOneVerdictOnTheSourcePass_1707(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		tree *fakeTree
		want bool
	}{
		{name: "a pass that covered the source", tree: &fakeTree{report: completeScan()}, want: true},
		{name: "a pass whose census left entries out", tree: &fakeTree{report: snapshotlifecycle.ScanReport{Entries: 4, Stored: 2, Reason: "two entries could not be read"}}, want: false},
		{name: "a pass that failed reading", tree: &fakeTree{report: completeScan(), err: errors.New("the listing was cut short")}, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			j := journal(t)
			set := setID(t, "postgres")
			repo := newFakeRepository()

			res, _ := runner(t, j).Run(context.Background(), request(set, repo, tc.tree))

			row, err := j.GetSnapshotRun(context.Background(), res.RunID)
			if err != nil {
				t.Fatalf("reading the run: %v", err)
			}

			if row.SourceComplete == nil || *row.SourceComplete != tc.want {
				t.Fatalf("the row records source complete %v, want %v", row.SourceComplete, tc.want)
			}

			manifest, ok := repo.snapshots[row.SnapshotID]
			if !ok {
				t.Fatalf("the run's manifest %q is not in the repository", row.SnapshotID)
			}

			if got := manifest.Tags[backupengine.TagKeySourceComplete]; got != strconv.FormatBool(tc.want) {
				t.Errorf("the manifest carries %s=%q, want %q, the same verdict the row records",
					backupengine.TagKeySourceComplete, got, strconv.FormatBool(tc.want))
			}
		})
	}
}

func TestReconcile_ANewestPointTaggedIncompleteLeavesLastKnownGoodOnTheOlderCompleteOne_1707(t *testing.T) {
	t.Parallel()

	j := journal(t)
	set := setID(t, "docs")

	fake := newFakeRepository()
	older := time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC)
	fake.snapshots["snap-complete"] = pointWithCompleteness("snap-complete", set, older, "true", true)
	fake.snapshots["snap-dying-disk"] = pointWithCompleteness("snap-dying-disk", set, older.Add(24*time.Hour), "false", true)

	rep, err := reconciler(t, j).Reconcile(context.Background(), adoptionRequest(set, wholeRepository{fake}))
	if err != nil {
		t.Fatalf("reconciling: %v", err)
	}

	complete, ok := rowFor(t, j, set, "snap-complete")
	if !ok || complete.Phase != state.PhaseSuccess {
		t.Fatalf("the older complete point is not a restore point: %+v", complete)
	}

	if rep.LastKnownGoodRunID != complete.RunID {
		t.Errorf("last known good is %q, want the older complete point %s", rep.LastKnownGoodRunID, complete.RunID)
	}

	incomplete, ok := rowFor(t, j, set, "snap-dying-disk")
	if !ok {
		t.Fatal("the point whose pass missed part of the source was not adopted, so snapshot list doesn't show it")
	}

	if incomplete.Phase == state.PhaseSuccess || incomplete.LastKnownGood {
		t.Errorf("the incomplete point is at %s with last known good %v, want it kept but never a restore point", incomplete.Phase, incomplete.LastKnownGood)
	}

	if snapshotretention.InScope(incomplete) {
		t.Error("the incomplete point is in scope for a retention plan")
	}

	if incomplete.SourceComplete == nil || *incomplete.SourceComplete {
		t.Errorf("the row records source complete %v, want the manifest's false", incomplete.SourceComplete)
	}

	if !strings.Contains(incomplete.Reason, "--snapshot") {
		t.Errorf("the reason doesn't say how to restore it anyway: %q", incomplete.Reason)
	}

	if _, ok := fake.snapshots["snap-dying-disk"]; !ok {
		t.Error("the incomplete manifest was deleted, and it may be the only copy of what it does hold")
	}
}

func TestReconcile_AnUntaggedPointIsVerifiedButNeverLastKnownGoodByItself_1707(t *testing.T) {
	t.Parallel()

	j := journal(t)
	set := setID(t, "docs")

	fake := newFakeRepository()
	older := time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC)
	fake.snapshots["snap-081-older"] = pointWithCompleteness("snap-081-older", set, older, "", false)
	fake.snapshots["snap-081-newer"] = pointWithCompleteness("snap-081-newer", set, older.Add(24*time.Hour), "", false)

	rep, err := reconciler(t, j).Reconcile(context.Background(), adoptionRequest(set, wholeRepository{fake}))
	if err != nil {
		t.Fatalf("reconciling: %v", err)
	}

	for _, id := range []string{"snap-081-older", "snap-081-newer"} {
		row, ok := rowFor(t, j, set, id)
		if !ok {
			t.Fatalf("the untagged point %s was not adopted", id)
		}

		if row.VerificationStatus != state.SnapshotVerificationPassed {
			t.Errorf("%s has verification %q, want it verified", id, row.VerificationStatus)
		}

		if row.Phase == state.PhaseSuccess || row.LastKnownGood {
			t.Errorf("%s is at %s with last known good %v, want it never a restore point by itself", id, row.Phase, row.LastKnownGood)
		}

		if !strings.Contains(row.Reason, "completeness not on record") {
			t.Errorf("%s is listed with reason %q, want it to say completeness not on record", id, row.Reason)
		}
	}

	if rep.LastKnownGoodRunID != "" {
		t.Errorf("an untagged point became the restore point %s", rep.LastKnownGoodRunID)
	}

	if _, err := j.LastKnownGoodSnapshot(context.Background(), setUUID(set)); !errors.Is(err, state.ErrSnapshotRunNotFound) {
		t.Errorf("the set advertises a restore point when its only points are untagged: %v", err)
	}

	if fake.verifyCalls != 2 {
		t.Errorf("the pass verified %d times, want once per untagged point", fake.verifyCalls)
	}

	second, err := reconciler(t, j).Reconcile(context.Background(), adoptionRequest(set, wholeRepository{fake}))
	if err != nil {
		t.Fatalf("second pass: %v", err)
	}

	if changed := second.Changed(); len(changed) != 0 {
		t.Errorf("a second pass changed %d rows: %+v", len(changed), changed)
	}
}

func TestReconcile_AnUntaggedPointNewerThanACompleteOneLeavesLastKnownGoodOnTheCompleteOne_1707(t *testing.T) {
	t.Parallel()

	j := journal(t)
	set := setID(t, "docs")

	fake := newFakeRepository()
	older := time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC)
	fake.snapshots["snap-complete"] = pointWithCompleteness("snap-complete", set, older, "true", true)
	fake.snapshots["snap-081"] = pointWithCompleteness("snap-081", set, older.Add(24*time.Hour), "", false)

	rep, err := reconciler(t, j).Reconcile(context.Background(), adoptionRequest(set, wholeRepository{fake}))
	if err != nil {
		t.Fatalf("reconciling: %v", err)
	}

	complete, _ := rowFor(t, j, set, "snap-complete")
	if rep.LastKnownGoodRunID != complete.RunID || complete.RunID == "" {
		t.Errorf("last known good is %q, want the complete point %q", rep.LastKnownGoodRunID, complete.RunID)
	}

	untagged, _ := rowFor(t, j, set, "snap-081")
	if untagged.LastKnownGood || untagged.Phase == state.PhaseSuccess {
		t.Errorf("the newer untagged point is at %s with last known good %v", untagged.Phase, untagged.LastKnownGood)
	}
}

func TestReconcile_AnUntaggedAdoptionResumedAtTheCatalogCommitIsNotPromoted_1707(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	j := journal(t)
	set := setID(t, "docs")

	at := time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC)
	fake := newFakeRepository()
	fake.snapshots["snap-081"] = pointWithCompleteness("snap-081", set, at, "", false)

	crashed := "adopted:" + testDomain + ":snap-081"
	if _, err := j.BeginSnapshotRun(ctx, state.SnapshotRunRequest{
		RunID:             crashed,
		IdempotencyKey:    crashed,
		Set:               set,
		SetUUID:           setUUID(set),
		Engine:            model.EngineKopia.String(),
		Domain:            testDomain,
		SourceIdentity:    "ab12cd34",
		VerificationLevel: string(model.LevelStructural),
		StartedAt:         at,
	}); err != nil {
		t.Fatalf("seeding the crashed adoption: %v", err)
	}

	for i, phase := range []state.SnapshotPhase{
		state.PhaseSourceScan, state.PhaseSnapshotWrite, state.PhaseManifestCommitted, state.PhaseVerification, state.PhaseCatalogCommit,
	} {
		upd := state.SnapshotRunUpdate{At: at.Add(time.Duration(i+1) * time.Second), SnapshotID: new("snap-081")}
		if phase == state.PhaseCatalogCommit {
			upd.VerificationStatus = new(state.SnapshotVerificationPassed)
		}

		if err := j.AdvanceSnapshotRun(ctx, crashed, phase, upd); err != nil {
			t.Fatalf("seeding the crashed adoption at %s: %v", phase, err)
		}
	}

	if _, err := reconciler(t, j).Reconcile(ctx, adoptionRequest(set, wholeRepository{fake})); err != nil {
		t.Fatalf("the pass after the crash: %v", err)
	}

	row, err := j.GetSnapshotRun(ctx, crashed)
	if err != nil {
		t.Fatalf("reading the adopted row: %v", err)
	}

	if row.Phase == state.PhaseSuccess || row.LastKnownGood {
		t.Errorf("an untagged adoption resumed at the catalog commit is at %s with last known good %v", row.Phase, row.LastKnownGood)
	}

	if !strings.Contains(row.Reason, "completeness not on record") {
		t.Errorf("the resumed row's reason is %q, want it to say completeness not on record", row.Reason)
	}
}
