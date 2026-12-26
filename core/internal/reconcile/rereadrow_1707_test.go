package reconcile

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/state"
)

func TestReconcileReadsTheRowAgainBeforeMarkingACopyLost_1707(t *testing.T) {
	ctx := context.Background()
	j := openTestJournal(t)
	artifact := testArtifact(t, "pruned.dump")
	size := int64(32)
	localPath := filepath.Join(t.TempDir(), "pruned.final")
	driveTo(t, j, driveParams{
		artifact: artifact, remote: state.RemoteIdentity{Size: &size}, localPath: localPath,
		transfer: &state.TransferResult{BytesTransferred: size}, stopAt: lifecycle.Complete,
	})
	if _, err := j.RecordTransition(ctx, state.Transition{
		Artifact: artifact, Key: artifact.String() + ":placed", From: "COMPLETE", To: "COMPLETE", OccurredAt: time.Now().UTC().Add(-2 * time.Hour),
		Placement: &state.PlacementUpdate{Medium: state.MediumLocal, Location: localPath, Size: &size, Status: state.PlacementActive},
	}); err != nil {
		t.Fatal(err)
	}
	stale, err := j.Get(ctx, artifact)
	if err != nil {
		t.Fatal(err)
	}
	id, err := j.RecordRetentionIntent(ctx, artifact, state.MediumLocal, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := j.ConfirmRetentionDeletion(ctx, id, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	f, err := reconcileComplete(ctx, Deps{Journal: j, Transport: &fakeTransport{}}, stale)
	if err != nil {
		t.Fatal(err)
	}
	if f.Changed() {
		t.Fatalf("a delete that landed between the read and the verdict was marked %s (%s), want nothing changed", f.To, f.Reason)
	}
	assertJournalState(t, j, artifact, lifecycle.Complete)
}
