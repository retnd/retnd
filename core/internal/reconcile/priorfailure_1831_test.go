package reconcile

import (
	"context"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/state"
)

func TestIssue1831_AnEarlierReadIsNotReusedOnceAScrubRecordedAFailureSinceItStarted(t *testing.T) {
	rig := newMetadataRig(t, lifecycle.Complete, "a.dump")
	ctx := context.Background()
	artifact := rig.order[0]
	rec, err := rig.journal.Get(ctx, artifact)
	if err != nil {
		t.Fatal(err)
	}
	size64 := int64(64 << 10)
	if _, err := rig.journal.RecordTransition(ctx, state.Transition{Artifact: artifact, Key: "placed-a", From: rec.State, To: rec.State, OccurredAt: rec.UpdatedAt,
		Placement: &state.PlacementUpdate{Medium: state.MediumLocal, Location: rig.paths[artifact], Size: &size64, Hash: rec.LocalHash, HashAlg: "sha256", Status: state.PlacementActive}}); err != nil {
		t.Fatal(err)
	}
	if rec, err = rig.journal.Get(ctx, artifact); err != nil {
		t.Fatal(err)
	}
	reading, err := ReadBeforeDelete(ctx, rig.deps, rec)
	if err != nil {
		t.Fatal(err)
	}
	size := rig.fs.total()

	failure := state.CopyScrub{Artifact: artifact, Medium: state.MediumLocal, Verdict: state.ScrubCouldNotComplete, Reason: "input/output error", At: rig.deps.Now().Add(time.Minute), NextDue: rig.deps.Now().Add(time.Hour), Duration: time.Second}
	if err := rig.journal.RecordCopyScrub(ctx, failure); err != nil {
		t.Fatal(err)
	}
	rec, err = rig.journal.Get(ctx, artifact)
	if err != nil {
		t.Fatal(err)
	}
	deps := rig.deps
	deps.Prior = &reading
	if _, _, err := ConfirmBeforeDelete(ctx, deps, testSource, rec); err != nil {
		t.Fatal(err)
	}
	if got := rig.fs.total(); got <= size {
		t.Errorf("the earlier read was reused after a failure was recorded since it started: %d bytes read in total, %d after the first read", got, size)
	}
}
