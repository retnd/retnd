package app

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/retention"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
)

// TestPruneApplySnapshotRereadsTheSlotHolderUnderAdditional is #1699's
// apply-time check on the journal, end to end through a real journal.
//
// Under selection: additional the older backup goes because the newer one
// took its slot. The apply runs against the records snapshot the operator
// reviewed, so a check that reads the slot holder's state out of that
// same snapshot can never see it change: here the newer backup is found
// lost after the plan was drawn, and the older one, which is now the only
// fallback left, has to stay.
func TestPruneApplySnapshotRereadsTheSlotHolderUnderAdditional(t *testing.T) {
	localDir := t.TempDir()
	bs := testBackupSet(t, localDir)
	bs.RemotePath = ""
	source := transport.Source{ID: "prune-test"}

	tr := newFakeTransport()
	journal := openJournal(t)
	ctx := context.Background()

	oldDay := time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)
	newDay := time.Date(2026, 8, 28, 12, 0, 0, 0, time.UTC)

	tr.put("old.dump", "old payload", oldDay.Unix())
	oldRec := discoverAt(t, ctx, journal, tr, source, bs, oldDay)
	tr.put("new.dump", "new payload", newDay.Unix())
	newRec := discoverAt(t, ctx, journal, tr, source, bs, newDay)

	protect := true
	cfg := testConfig(t, testSource("production", bs))
	cfg.Retention = config.Retention{
		Timezone: "UTC", WeekStartsOn: "monday",
		Selection:            config.RetentionSelectionAdditional,
		Tiers:                []config.RetentionTier{{Name: "daily", Granularity: config.GranularityDay, Keep: 1}},
		ProtectLastKnownGood: &protect,
	}
	resolveTestRetention(cfg)
	svc := New(cfg, journal, tr, nil)

	svc.Now = fixedNow(oldDay)
	svc.processArtifact(ctx, source, bs, oldRec)
	svc.Now = fixedNow(newDay)
	svc.processArtifact(ctx, source, bs, newRec)

	oldFinal, err := journal.Get(ctx, oldRec.Artifact)
	if err != nil || oldFinal.State != string(lifecycle.Complete) {
		t.Fatalf("precondition failed: old artifact state = %q, err = %v, want %q", oldFinal.State, err, lifecycle.Complete)
	}
	newFinal, err := journal.Get(ctx, newRec.Artifact)
	if err != nil || newFinal.State != string(lifecycle.Complete) {
		t.Fatalf("precondition failed: new artifact state = %q, err = %v, want %q", newFinal.State, err, lifecycle.Complete)
	}

	plan, err := svc.PrunePreviewAt(ctx, bs.ID, newDay)
	if err != nil {
		t.Fatalf("PrunePreviewAt: %v", err)
	}
	var planned retention.PruneVerdict
	for _, v := range plan.Verdicts {
		if v.Artifact.Name == "old.dump" {
			planned = v
		}
	}
	if planned.Action != retention.PruneDelete || !strings.Contains(planned.Reason, "new.dump") {
		t.Fatalf("precondition failed: the plan has old.dump as %s (%s), want a DELETE whose slot went to new.dump", planned.Action, planned.Reason)
	}

	// Between the plan and the apply, the slot holder is found lost. Its
	// file is still on disk, so only its journal row says so.
	if _, err := journal.RecordTransition(ctx, state.Transition{
		Artifact:   newRec.Artifact,
		Key:        "1699-slot-holder-lost",
		From:       string(lifecycle.Complete),
		To:         string(lifecycle.QuarantinedLost),
		Detail:     "issue #1699 fixture: the slot holder went bad after the plan",
		OccurredAt: newDay.Add(time.Hour),
	}); err != nil {
		t.Fatalf("fixture: %s -> %s: %v", lifecycle.Complete, lifecycle.QuarantinedLost, err)
	}

	applied, err := svc.PruneApplySnapshot(ctx, bs.ID, newDay, plan.Records)
	if err != nil {
		t.Fatalf("PruneApplySnapshot: %v", err)
	}
	for _, v := range applied.Verdicts {
		if v.Artifact.Name != "old.dump" {
			continue
		}
		if v.Action != retention.PruneRefuse {
			t.Errorf("apply: old.dump %s (%s), want REFUSE: the backup that took its slot is %s now", v.Action, v.Reason, lifecycle.QuarantinedLost)
		}
		if !strings.Contains(v.Reason, "new.dump") {
			t.Errorf("apply: the refusal does not name the backup that took the slot: %s", v.Reason)
		}
	}
	if _, err := os.Lstat(oldFinal.LocalPath); err != nil {
		t.Errorf("the apply removed %s, the fallback left after its slot holder was lost: %v", oldFinal.LocalPath, err)
	}
}
