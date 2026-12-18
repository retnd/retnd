package snapshotretention_test

import (
	"context"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/snapshotretention"
	"github.com/retnd/retnd/core/internal/state"
)

// displaced_by is a note on a DELETE (the run whose snapshot took the
// slot, checked again right before the delete). A delete that became a
// REFUSE is not happening, so it must not carry the note: the CLI prints
// "checked again right before the delete" for it, and the API contract
// says DELETE only. These pin that for the set-wide refusal, in the plan
// and in Apply, and for a refusal Apply makes per delete (#1699 review).

func displacedFixture(t *testing.T, uuid string) (*state.Journal, config.BackupSet) {
	t.Helper()
	j := openCatalog(t)
	set := mustSet(t, "production", "postgres")
	bs := backupSet(t, set, uuid, additionalPolicy(t, additionalDaily(1)))
	record(t, j, set, bs.UUID, runSpec{runID: "run-old", snapshotID: "m-old", startedAt: pruneNow.AddDate(0, 0, -1)})
	record(t, j, set, bs.UUID, runSpec{runID: "run-new", snapshotID: "m-new", startedAt: pruneNow.Add(-3 * time.Hour)})
	return j, bs
}

func TestSetWideRefusalCarriesNoDisplacedBy_1699(t *testing.T) {
	ctx := context.Background()
	j, bs := displacedFixture(t, "uuid-displaced-plan")
	repo := newFakeRepository()
	// The restore point's manifest is missing, so every delete in the set
	// is held, the one whose slot went to run-new included.
	repo.missing[backupengine.SnapshotID("m-new")] = true
	p := snapshotretention.Pruner{Catalog: j, Repository: repo}

	decided, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	previewed, _, err := p.Preview(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	applied, err := applyPlanned(ctx, p, pruneNow, bs)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	for name, verdicts := range map[string][]snapshotretention.Verdict{"Decide": decided, "Preview": previewed, "Apply": applied} {
		old := verdictFor(t, verdicts, "m-old")
		if old.Action != snapshotretention.Refuse {
			t.Fatalf("%s: m-old is %s (%s), want REFUSE: the set's restore point is missing", name, old.Action, old.Reason)
		}
		if old.DisplacedBy != "" {
			t.Errorf("%s: m-old is a REFUSE carrying displaced_by %q, which is a DELETE's note only", name, old.DisplacedBy)
		}
	}
}

func TestApplyRefusalCarriesNoDisplacedBy_1699(t *testing.T) {
	ctx := context.Background()
	j, bs := displacedFixture(t, "uuid-displaced-apply")
	bad := func(run state.SnapshotRun) state.SnapshotRun {
		if run.RunID == "run-new" {
			run.VerificationStatus = state.SnapshotVerificationFailed
		}
		return run
	}
	p := snapshotretention.Pruner{Catalog: rewritingCatalog{Journal: j, get: bad}, Repository: newFakeRepository()}
	applied, err := applyPlanned(ctx, p, pruneNow, bs)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	old := verdictFor(t, applied, "m-old")
	if old.Action != snapshotretention.Refuse {
		t.Fatalf("m-old is %s (%s), want REFUSE: the run that took its slot is no longer good", old.Action, old.Reason)
	}
	if old.DisplacedBy != "" {
		t.Errorf("m-old is a REFUSE carrying displaced_by %q, which is a DELETE's note only", old.DisplacedBy)
	}
}
