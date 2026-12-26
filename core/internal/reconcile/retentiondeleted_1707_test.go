package reconcile

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/state"
)

func TestReconcile_Complete_EveryCopyGone_AfterARetentionDelete_IsNothingToCheck_1707(t *testing.T) {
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
	id, err := j.RecordRetentionIntent(ctx, artifact, state.MediumLocal, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("noting the delete: %v", err)
	}
	if err := j.ConfirmRetentionDeletion(ctx, id, time.Now().Add(-time.Hour)); err != nil {
		t.Fatalf("confirming the delete: %v", err)
	}

	report, err := Reconcile(ctx, Deps{Journal: j, Transport: &fakeTransport{}}, testSource, testSet(t))
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	requireNoErrors(t, report)
	f := requireOneFinding(t, report)
	if f.To != lifecycle.Complete || f.Changed() {
		t.Fatalf("To = %s (%s), want COMPLETE left alone", f.To, f.Reason)
	}
	assertJournalState(t, j, artifact, lifecycle.Complete)
}

func TestReconcile_Complete_EveryCopyGone_WithNoRow_IsStillALoss_1707(t *testing.T) {
	ctx := context.Background()
	j := openTestJournal(t)
	artifact := testArtifact(t, "vanished.dump")
	size := int64(32)
	localPath := filepath.Join(t.TempDir(), "vanished.final")
	driveTo(t, j, driveParams{
		artifact: artifact, remote: state.RemoteIdentity{Size: &size}, localPath: localPath,
		transfer: &state.TransferResult{BytesTransferred: size}, stopAt: lifecycle.Complete,
	})
	if _, err := j.RecordTransition(ctx, state.Transition{
		Artifact: artifact, Key: artifact.String() + ":gone", From: "COMPLETE", To: "COMPLETE", OccurredAt: time.Now().UTC(),
		Placement: &state.PlacementUpdate{Medium: state.MediumLocal, Location: localPath, Status: state.PlacementGone},
	}); err != nil {
		t.Fatal(err)
	}
	report, err := Reconcile(ctx, Deps{Journal: j, Transport: &fakeTransport{}}, testSource, testSet(t))
	if err != nil {
		t.Fatal(err)
	}
	if f := requireOneFinding(t, report); f.To != lifecycle.QuarantinedLost {
		t.Fatalf("To = %s, want QUARANTINED_LOST: no row, no explanation", f.To)
	}
}
