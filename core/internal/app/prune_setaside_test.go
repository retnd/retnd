package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/retention"
)

func TestIssue1831_PruneApplyNamesTheCopyItSetAside(t *testing.T) {
	rig := newPruneRig1831(t, "", "alpha")
	bs := rig.sets[0]
	rig.overwriteNewest(t, bs)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(bs.LocalPath, "new.dump"), later, later); err != nil {
		t.Fatal(err)
	}
	rig.svc.ReconcileAll(context.Background())

	plan, err := rig.svc.PruneApply(context.Background(), bs.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []model.ArtifactID{rig.newest[bs.ID].Artifact}
	if len(plan.SetAside) != 1 || plan.SetAside[0] != want[0] {
		t.Errorf("the result names %v as set aside, want %v", plan.SetAside, want)
	}
	requireFile1831(t, bs, "old.dump", true)
}

func TestIssue1831_PruneApplyNamesNothingWhenTheRestorePointIsGood(t *testing.T) {
	rig := newPruneRig1831(t, "", "alpha")
	bs := rig.sets[0]

	plan, err := rig.svc.PruneApply(context.Background(), bs.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.SetAside) != 0 {
		t.Errorf("the result names %v as set aside though every copy read clean", plan.SetAside)
	}
	requireFile1831(t, bs, "old.dump", false)
}

func TestIssue1831_PruneApplyAfterASetAsideDeletesNothingTheReviewedPlanDidNotDelete(t *testing.T) {
	rig := newPruneRig1831(t, "", "alpha")
	bs := rig.sets[0]
	reviewed, err := rig.svc.PrunePreview(context.Background(), bs.ID)
	if err != nil {
		t.Fatal(err)
	}
	rig.overwriteNewest(t, bs)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(bs.LocalPath, "new.dump"), later, later); err != nil {
		t.Fatal(err)
	}
	rig.svc.ReconcileAll(context.Background())

	applied, err := rig.svc.PruneApplySnapshot(context.Background(), bs.ID, time.Now(), reviewed.Records)
	if err != nil {
		t.Fatal(err)
	}
	reviewedDeletes := map[model.ArtifactID]bool{}
	for _, v := range reviewed.Verdicts {
		reviewedDeletes[v.Artifact] = v.Action == retention.PruneDelete
	}
	for _, v := range applied.Verdicts {
		if v.Action == retention.PruneDelete && !reviewedDeletes[v.Artifact] {
			t.Errorf("%s was deleted and the reviewed plan did not delete it", v.Artifact)
		}
	}
	requireFile1831(t, bs, "old.dump", true)
}
