package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func TestARestartWithdrawsAnUnfinishedNoteAboutAMediumCopy_1707(t *testing.T) {
	ctx := state.WithOperation(context.Background(), "op-1707-medium")
	j, err := state.Open(ctx, filepath.Join(t.TempDir(), "journal.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.Close() })
	set, err := model.NewBackupSetID("production", "postgres-primary")
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := model.NewArtifactID(set, "old.dump")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-time.Hour)
	size := int64(4096)
	final := "/backups/old.dump"
	steps := []state.Transition{
		{Key: "d", From: "DISCOVERED", To: "TRANSFERRING", LocalPath: &final},
		{Key: "t", From: "TRANSFERRING", To: "TRANSFERRED", Transfer: &state.TransferResult{BytesTransferred: size}},
		{Key: "v1", From: "TRANSFERRED", To: "VERIFYING"},
		{Key: "v2", From: "VERIFYING", To: "VERIFIED", Hashes: &state.HashUpdate{Hash: "abc123", Alg: "sha256"}},
		{Key: "c1", From: "VERIFIED", To: "COMMITTING"},
		{Key: "c2", From: "COMMITTING", To: "COMMITTED", LocalPath: &final, Placement: &state.PlacementUpdate{
			Medium: state.MediumLocal, Location: final, Size: &size, Hash: "abc123", HashAlg: "sha256",
			VerificationClass: state.VerificationContent, Status: state.PlacementActive}},
		{Key: "p", From: "COMMITTED", To: "REMOTE_DELETE_PENDING"},
		{Key: "k", From: "REMOTE_DELETE_PENDING", To: "COMPLETE", Retention: &state.RetentionUpdate{Tier: "daily"}},
		{Key: "m", From: "COMPLETE", To: "COMPLETE", Placement: &state.PlacementUpdate{
			Medium: "offsite", Location: "bucket/old.dump", Size: &size, Hash: "abc123", HashAlg: "sha256",
			VerificationClass: state.VerificationContent, Status: state.PlacementActive}},
	}
	if _, err := j.Discover(ctx, artifact, "disc", "incoming/old.dump", state.RemoteIdentity{Size: &size}, at); err != nil {
		t.Fatal(err)
	}
	for _, s := range steps {
		s.Artifact, s.OccurredAt = artifact, at
		if _, err := j.RecordTransition(ctx, s); err != nil {
			t.Fatalf("-> %s: %v", s.To, err)
		}
	}
	if _, err := j.RecordRetentionIntent(ctx, artifact, "offsite", at); err != nil {
		t.Fatal(err)
	}

	settleInterruptedDeletes(j, nil, "op-1707-medium")

	open, err := j.OpenRetentionIntents(ctx, "op-1707-medium")
	if err != nil || len(open) != 0 {
		t.Fatalf("open intents after a restart = %v, %v, want none", open, err)
	}
	rec, _ := j.Get(ctx, artifact)
	if _, ok, _ := j.ExplainAbsence(ctx, rec, "offsite", "bucket/old.dump", time.Now()); ok {
		t.Fatal("an unfinished note from before a restart explained a later loss of the copy")
	}
}
