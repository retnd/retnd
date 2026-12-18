package snapshotretention_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/retention"
	"github.com/retnd/retnd/core/internal/snapshotretention"
	"github.com/retnd/retnd/core/internal/state"
)

// The snapshot half of selection: additional (#1699, D13 and FR-110 in
// docs/EPIC-W-incremental-by-default.md). Two rules are new here: only a run
// whose verification passed can hold a slot, and a delete is refused when the
// snapshot that took its slot is no longer good at the moment of the delete.
//
// The policy is YAML through config.ValidateRetention, like a real file,
// which also keeps this file compiling against a build without the key: that
// build decides with the overlapping union and these tests say what that gets
// wrong.

func additionalPolicy(t *testing.T, tiers string) config.Retention {
	t.Helper()
	src := "selection: additional\ntimezone: UTC\nweek_starts_on: monday\ntiers:" + tiers
	var r config.Retention
	if err := yaml.Unmarshal([]byte(src), &r); err != nil {
		t.Fatalf("decoding the retention block: %v", err)
	}
	if err := config.ValidateRetention(&r); err != nil {
		t.Fatalf("config.ValidateRetention: %v", err)
	}
	return r
}

func additionalDaily(keep int) string {
	return fmt.Sprintf("\n  - {name: daily, granularity: day, keep: %d}\n", keep)
}

// rewritingCatalog is the real journal with two of its reads bent, for the
// rows the journal itself will not write: a SUCCESS run whose verification is
// not "passed", and a run that turns bad between the plan and the delete.
type rewritingCatalog struct {
	*state.Journal
	list func(state.SnapshotRun) state.SnapshotRun
	get  func(state.SnapshotRun) state.SnapshotRun
}

func (c rewritingCatalog) ListSnapshotRuns(ctx context.Context, setUUID string, limit int) ([]state.SnapshotRun, error) {
	runs, err := c.Journal.ListSnapshotRuns(ctx, setUUID, limit)
	if err != nil || c.list == nil {
		return runs, err
	}
	for i := range runs {
		runs[i] = c.list(runs[i])
	}
	return runs, nil
}

func (c rewritingCatalog) GetSnapshotRun(ctx context.Context, runID string) (state.SnapshotRun, error) {
	run, err := c.Journal.GetSnapshotRun(ctx, runID)
	if err != nil || c.get == nil {
		return run, err
	}
	return c.get(run), nil
}

func TestSuccessRunWithPendingVerificationIsRefusedAndDisplacesNothing(t *testing.T) {
	ctx := context.Background()
	j := openCatalog(t)
	set := mustSet(t, "production", "postgres")
	bs := backupSet(t, set, "uuid-pending", additionalPolicy(t, additionalDaily(2)))

	record(t, j, set, bs.UUID, runSpec{runID: "run-a", snapshotID: "manifest-a", startedAt: pruneNow.AddDate(0, 0, -2)})
	record(t, j, set, bs.UUID, runSpec{runID: "run-b", snapshotID: "manifest-b", startedAt: pruneNow.AddDate(0, 0, -1)})
	record(t, j, set, bs.UUID, runSpec{runID: "run-c", snapshotID: "manifest-c", startedAt: pruneNow.Add(-3 * time.Hour)})

	pending := func(run state.SnapshotRun) state.SnapshotRun {
		if run.RunID == "run-c" {
			run.VerificationStatus = state.SnapshotVerificationPending
		}
		return run
	}
	repo := newFakeRepository()
	pruner := snapshotretention.Pruner{Catalog: rewritingCatalog{Journal: j, list: pending, get: pending}, Repository: repo}

	applied, err := applyPlanned(ctx, pruner, pruneNow, bs)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	c := verdictFor(t, applied, "manifest-c")
	if c.Action != snapshotretention.Refuse || !strings.Contains(c.Reason, "not a verified backup") {
		t.Errorf("the unverified run: %s (%s), want REFUSE as not a verified backup", c.Action, c.Reason)
	}
	for _, id := range []string{"manifest-a", "manifest-b"} {
		v := verdictFor(t, applied, id)
		if v.Action != snapshotretention.Keep || !tiersContain(v.Tiers, retention.GFSDaily) {
			t.Errorf("%s: %s %v (%s), want KEEP by DAILY: the unverified run takes no slot", id, v.Action, v.Tiers, v.Reason)
		}
	}
	if got := repo.deletedIDs(); len(got) != 0 {
		t.Errorf("the pass deleted %v, want nothing", got)
	}
}

func TestDeleteIsRefusedWhenTheBackupThatTookItsSlotIsNoLongerPassed(t *testing.T) {
	ctx := context.Background()
	j := openCatalog(t)
	set := mustSet(t, "production", "postgres")
	bs := backupSet(t, set, "uuid-successor", additionalPolicy(t, additionalDaily(1)))

	record(t, j, set, bs.UUID, runSpec{runID: "run-old", snapshotID: "manifest-old", startedAt: pruneNow.AddDate(0, 0, -1)})
	record(t, j, set, bs.UUID, runSpec{runID: "run-new", snapshotID: "manifest-new", startedAt: pruneNow.Add(-3 * time.Hour)})

	repo := newFakeRepository()
	plain := snapshotretention.Pruner{Catalog: j, Repository: repo}
	planned, err := plain.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got := deletes(planned); !reflect.DeepEqual(got, []string{"manifest-old"}) {
		t.Fatalf("the plan deletes %v, want manifest-old, whose slot went to manifest-new", got)
	}

	// Between the plan and the delete, the snapshot that took the slot is
	// found bad.
	bad := func(run state.SnapshotRun) state.SnapshotRun {
		if run.RunID == "run-new" {
			run.VerificationStatus = state.SnapshotVerificationFailed
		}
		return run
	}
	pruner := snapshotretention.Pruner{Catalog: rewritingCatalog{Journal: j, get: bad}, Repository: repo}
	applied, err := applyPlanned(ctx, pruner, pruneNow, bs)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	old := verdictFor(t, applied, "manifest-old")
	if old.Action != snapshotretention.Refuse {
		t.Errorf("manifest-old: %s (%s), want REFUSE: the snapshot that took its slot is no longer good", old.Action, old.Reason)
	}
	if !strings.Contains(old.Reason, "run-new") {
		t.Errorf("the refusal does not name the run that took the slot: %s", old.Reason)
	}
	if got := repo.deletedIDs(); len(got) != 0 {
		t.Errorf("the repository was asked to delete %v, want nothing", got)
	}
}

func TestHeldSnapshotUsesNoSlot(t *testing.T) {
	ctx := context.Background()
	j := openCatalog(t)
	set := mustSet(t, "production", "postgres")
	bs := backupSet(t, set, "uuid-held", additionalPolicy(t, additionalDaily(2)))

	// The source stopped a week ago, so a window anchored on today would
	// hold none of these; two daily slots hold the two newest.
	for _, age := range []int{10, 9, 8, 7} {
		id := fmt.Sprintf("%02d", age)
		record(t, j, set, bs.UUID, runSpec{runID: "run-" + id, snapshotID: "manifest-" + id, startedAt: pruneNow.AddDate(0, 0, -age)})
	}
	if _, err := j.PlaceSnapshotHold(ctx, state.SnapshotHoldRequest{
		HoldID: "hold-1", RunID: "run-10", Reason: "incident 8812", PlacedBy: "ops@example.com", At: pruneNow.Add(-time.Hour),
	}); err != nil {
		t.Fatalf("PlaceSnapshotHold: %v", err)
	}

	planned, err := snapshotretention.Pruner{Catalog: j, Repository: newFakeRepository()}.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	held := verdictFor(t, planned, "manifest-10")
	if held.Action != snapshotretention.Keep || !reflect.DeepEqual(held.Tiers, []retention.GFSTierSelection{{Tier: snapshotretention.TierHold, By: retention.GFSSelectedByProtection}}) {
		t.Errorf("the held snapshot: %s %v, want KEEP by HOLD alone", held.Action, held.Tiers)
	}
	for _, id := range []string{"manifest-07", "manifest-08"} {
		v := verdictFor(t, planned, id)
		if v.Action != snapshotretention.Keep || !tiersContain(v.Tiers, retention.GFSDaily) {
			t.Errorf("%s: %s %v, want KEEP by DAILY: the hold takes no slot", id, v.Action, v.Tiers)
		}
	}
	if got := deletes(planned); !reflect.DeepEqual(got, []string{"manifest-09"}) {
		t.Errorf("the plan deletes %v, want only manifest-09", got)
	}
}

func TestTheSnapshotTimelineClassifiesLikeTheArtifactTimelineUnderAdditional(t *testing.T) {
	set := mustSet(t, "production", "postgres")
	cfg := additionalPolicy(t, `
  - {name: daily, granularity: day, keep: 7}
  - {name: weekly, granularity: week, keep: 5}
  - {name: monthly, granularity: month, keep: 12}
`)

	var (
		runs     []state.SnapshotRun
		artifact []state.Record
	)
	for day := range 120 {
		at := pruneNow.AddDate(0, 0, -day).Add(-3 * time.Hour)
		name := fmt.Sprintf("manifest-%03d", day)
		runs = append(runs, state.SnapshotRun{
			RunID: "run-" + name, Set: set, SetUUID: "uuid-1", SnapshotID: name,
			Phase: state.PhaseSuccess, VerificationStatus: state.SnapshotVerificationPassed,
			StartedAt: at, UpdatedAt: at.Add(time.Minute),
		})
		id, err := model.NewArtifactID(set, name)
		if err != nil {
			t.Fatalf("NewArtifactID: %v", err)
		}
		artifact = append(artifact, state.Record{Artifact: id, State: string(lifecycle.Complete), DiscoveredAt: at, UpdatedAt: at.Add(time.Minute)})
	}

	projected, unclassifiable := snapshotretention.Timeline(set, runs)
	if len(unclassifiable) != 0 {
		t.Fatalf("Timeline could not classify %+v", unclassifiable)
	}
	fromSnapshots, _, err := retention.DecideKeep(pruneNow, cfg, set, projected)
	if err != nil {
		t.Fatalf("DecideKeep over the snapshots: %v", err)
	}
	fromArtifacts, _, err := retention.DecideKeep(pruneNow, cfg, set, artifact)
	if err != nil {
		t.Fatalf("DecideKeep over the artifacts: %v", err)
	}
	if !reflect.DeepEqual(fromSnapshots, fromArtifacts) {
		t.Errorf("the two timelines classify differently.\nsnapshots: %+v\nartifacts: %+v", fromSnapshots, fromArtifacts)
	}

	kept := 0
	for _, v := range fromSnapshots {
		if !v.Keep {
			continue
		}
		kept++
		var gfs []retention.GFSTier
		for _, s := range v.Tiers {
			if s.By != retention.GFSSelectedByProtection {
				gfs = append(gfs, s.Tier)
			}
		}
		if len(gfs) != 1 {
			t.Errorf("%s is kept by %v, want exactly one tier", v.Artifact.Name, v.Tiers)
		}
	}
	// 7 dailies, 5 Sundays and the month ends the weekly slots did not
	// reach in four months of history.
	if kept != 16 {
		t.Errorf("kept %d snapshots, want 16", kept)
	}
}
