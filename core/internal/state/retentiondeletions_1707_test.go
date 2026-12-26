package state

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
)

func retentionFixture1707(t *testing.T) (*Journal, string, model.ArtifactID, string) {
	t.Helper()
	j, path := openJournal(t)
	set, err := model.NewBackupSetID("production", "postgres-primary")
	if err != nil {
		t.Fatal(err)
	}
	driveOneArtifact(t, j, set, "old.dump", time.Now().UTC().Add(-time.Hour))
	artifact, err := model.NewArtifactID(set, "old.dump")
	if err != nil {
		t.Fatal(err)
	}
	return j, path, artifact, "/backups/postgres-primary/old.dump"
}

func placementOf1707(t *testing.T, j *Journal, artifact model.ArtifactID) Placement {
	t.Helper()
	rec, err := j.Get(context.Background(), artifact)
	if err != nil {
		t.Fatal(err)
	}
	return rec.Placements[0]
}

func TestAnIntentIsRefusedUnlessTheCopyIsActive_1707(t *testing.T) {
	j, _, artifact, _ := retentionFixture1707(t)
	ctx := context.Background()
	if _, err := j.RecordRetentionIntent(ctx, artifact, "offsite", time.Now()); !errors.Is(err, ErrPlacementNotFound) {
		t.Fatalf("an intent on a medium the artifact has no copy on = %v, want ErrPlacementNotFound", err)
	}
	id, err := j.RecordRetentionIntent(ctx, artifact, MediumLocal, time.Now())
	if err != nil || id == 0 {
		t.Fatalf("a proper intent: %d, %v", id, err)
	}
	if err := j.ConfirmRetentionDeletion(ctx, id, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := j.RecordRetentionIntent(ctx, artifact, MediumLocal, time.Now()); !errors.Is(err, ErrPlacementRetired) {
		t.Fatalf("an intent on a copy that is already GONE = %v, want ErrPlacementRetired", err)
	}
}

func TestConfirmingMakesThePlacementGoneAndStampsTheRow_1707(t *testing.T) {
	j, _, artifact, _ := retentionFixture1707(t)
	ctx := context.Background()
	id, err := j.RecordRetentionIntent(ctx, artifact, MediumLocal, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got := placementOf1707(t, j, artifact).Status; got != PlacementActive {
		t.Fatalf("an intent alone moved the placement to %s", got)
	}
	at := time.Now().UTC().Truncate(time.Second)
	for i := 0; i < 2; i++ {
		if err := j.ConfirmRetentionDeletion(ctx, id, at); err != nil {
			t.Fatalf("confirm %d: %v", i, err)
		}
	}
	if got := placementOf1707(t, j, artifact).Status; got != PlacementGone {
		t.Fatalf("a confirmed delete left the placement %s", got)
	}
	rows, err := j.RetentionDeletionsOf(ctx, artifact)
	if err != nil || len(rows) != 1 || !rows[0].Confirmed() || !rows[0].RemovedAt.Equal(at) {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
}

func TestWithdrawingRemovesOnlyAnOpenIntent_1707(t *testing.T) {
	j, _, artifact, _ := retentionFixture1707(t)
	ctx := context.Background()
	id, _ := j.RecordRetentionIntent(ctx, artifact, MediumLocal, time.Now())
	if err := j.WithdrawRetentionIntent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if rows, _ := j.RetentionDeletionsOf(ctx, artifact); len(rows) != 0 {
		t.Fatalf("a withdrawn intent is still there: %+v", rows)
	}
	id, _ = j.RecordRetentionIntent(ctx, artifact, MediumLocal, time.Now())
	if err := j.ConfirmRetentionDeletion(ctx, id, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := j.WithdrawRetentionIntent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if rows, _ := j.RetentionDeletionsOf(ctx, artifact); len(rows) != 1 {
		t.Fatalf("withdrawing erased a confirmed delete: %+v", rows)
	}
}

func TestAnAbsentCopyIsExplainedOnlyByARowWrittenBeforeTheDelete_1707(t *testing.T) {
	j, _, artifact, _ := retentionFixture1707(t)
	ctx := context.Background()
	rec, _ := j.Get(ctx, artifact)

	if _, ok, err := j.ExplainAbsence(ctx, rec, MediumLocal, "", time.Now()); err != nil || ok {
		t.Fatalf("no row explained an absence: %v, %v", ok, err)
	}
	if _, ok, _ := j.ExplainAbsence(ctx, rec, "", "", time.Now()); ok {
		t.Fatal("no row explained the absence of every copy")
	}

	if _, err := j.RecordRetentionIntent(ctx, artifact, MediumLocal, time.Now()); err != nil {
		t.Fatal(err)
	}
	d, ok, err := j.ExplainAbsence(ctx, rec, MediumLocal, "", time.Now())
	if err != nil || !ok || !d.Confirmed() {
		t.Fatalf("an open intent with the copy absent: %+v, %v, %v", d, ok, err)
	}
	if got := placementOf1707(t, j, artifact).Status; got != PlacementGone {
		t.Fatalf("explaining an open intent left the placement %s", got)
	}
	rec, _ = j.Get(ctx, artifact)
	if _, ok, _ := j.ExplainAbsence(ctx, rec, "", "", time.Now()); !ok {
		t.Fatal("a confirmed delete did not explain every copy being gone")
	}
}

func TestAnOpenIntentIsStaleOnceACheckPassedAfterIt_1707(t *testing.T) {
	j, _, artifact, _ := retentionFixture1707(t)
	ctx := context.Background()
	if _, err := j.RecordRetentionIntent(ctx, artifact, MediumLocal, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	size := int64(4096)
	if err := j.RecordCopyScrub(ctx, CopyScrub{
		Artifact: artifact, Medium: MediumLocal, Verdict: ScrubPassed, Class: VerificationContent,
		At: time.Now().UTC(), NextDue: time.Now().Add(time.Hour), BytesRead: &size,
	}); err != nil {
		t.Fatal(err)
	}
	rec, _ := j.Get(ctx, artifact)
	if _, ok, err := j.ExplainAbsence(ctx, rec, MediumLocal, "", time.Now()); err != nil || ok {
		t.Fatalf("a stale intent explained a loss: %v, %v", ok, err)
	}
	if got := placementOf1707(t, j, artifact).Status; got != PlacementActive {
		t.Fatalf("a stale intent moved the placement to %s", got)
	}
}

func TestAConfirmedRowDoesNotExplainACopyThatCameBackAfterIt_1707(t *testing.T) {
	j, _, artifact, location := retentionFixture1707(t)
	ctx := context.Background()
	id, _ := j.RecordRetentionIntent(ctx, artifact, MediumLocal, time.Now().Add(-time.Hour))
	if err := j.ConfirmRetentionDeletion(ctx, id, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	size := int64(4096)
	if _, err := j.RecordTransition(ctx, Transition{
		Artifact: artifact, Key: "readopt", From: "COMPLETE", To: "COMPLETE", OccurredAt: time.Now().UTC(),
		Placement: &PlacementUpdate{Medium: MediumLocal, Location: location, Size: &size, Hash: "abc123", HashAlg: "sha256", Status: PlacementActive},
	}); err != nil {
		t.Fatal(err)
	}
	rec, _ := j.Get(ctx, artifact)
	if _, ok, _ := j.ExplainAbsence(ctx, rec, MediumLocal, "", time.Now()); ok {
		t.Fatal("a delete from before the copy was put back explained it vanishing again")
	}
}

func TestOnlyConfirmedDeletesHideAnArtifactFromRetention_1707(t *testing.T) {
	j, _, artifact, _ := retentionFixture1707(t)
	ctx := context.Background()
	id, _ := j.RecordRetentionIntent(ctx, artifact, MediumLocal, time.Now())
	if got, _ := j.RetentionDeletedArtifacts(ctx, artifact.Set); len(got) != 0 {
		t.Fatalf("an open intent counted as a delete: %v", got)
	}
	_ = j.ConfirmRetentionDeletion(ctx, id, time.Now())
	if got, _ := j.RetentionDeletedArtifacts(ctx, artifact.Set); !got[artifact] {
		t.Fatalf("a confirmed delete is missing: %v", got)
	}
}

func TestMigration0030LeavesEveryExistingRowAsItWas_1707(t *testing.T) {
	ctx := context.Background()
	j, path, artifact, _ := retentionFixture1707(t)
	if _, err := j.RecordTransition(ctx, Transition{
		Artifact: artifact, Key: "lost", From: "COMPLETE", To: "QUARANTINED_LOST", OccurredAt: time.Now().UTC(), Detail: "local final file is missing",
	}); err != nil {
		t.Fatal(err)
	}
	before, _ := j.Get(ctx, artifact)
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}

	raw, err := sql.Open(driverName, path)
	if err != nil {
		t.Skipf("no raw sqlite driver: %v", err)
	}
	if _, err := raw.Exec(`DROP TABLE retention_deletions`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DELETE FROM schema_migrations WHERE version = 30`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()

	again, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("reopening a journal without 0030: %v", err)
	}
	defer func() { _ = again.Close() }()
	after, err := again.Get(ctx, artifact)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != "QUARANTINED_LOST" || after.State != before.State || len(after.Placements) != len(before.Placements) ||
		after.Placements[0].Status != before.Placements[0].Status || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("0030 changed an existing row: %+v became %+v", before, after)
	}
	if rows, err := again.RetentionDeletionsOf(ctx, artifact); err != nil || len(rows) != 0 {
		t.Fatalf("0030 invented %d rows: %v", len(rows), err)
	}
}

func TestAConfirmedRowExplainsNothingOnceTheCopyIsActiveAgain_NoClockCompared_1707(t *testing.T) {
	j, _, artifact, location := retentionFixture1707(t)
	ctx := context.Background()
	id, _ := j.RecordRetentionIntent(ctx, artifact, MediumLocal, time.Now())
	if err := j.ConfirmRetentionDeletion(ctx, id, time.Now().Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	size := int64(4096)
	if _, err := j.RecordTransition(ctx, Transition{
		Artifact: artifact, Key: "readopt-future", From: "COMPLETE", To: "COMPLETE", OccurredAt: time.Now().UTC(),
		Placement: &PlacementUpdate{Medium: MediumLocal, Location: location, Size: &size, Hash: "abc123", HashAlg: "sha256", Status: PlacementActive},
	}); err != nil {
		t.Fatal(err)
	}
	rec, _ := j.Get(ctx, artifact)
	if rec.DeletedByRetention {
		t.Fatal("a copy that is ACTIVE again was still read as deleted by retention")
	}
	if _, ok, _ := j.ExplainAbsence(ctx, rec, MediumLocal, location, time.Now()); ok {
		t.Fatal("a confirmed delete with a removal time in the future explained a copy that came back and then vanished")
	}
}

func TestAnOpenIntentAtAnotherLocationExplainsNothing_1707(t *testing.T) {
	j, _, artifact, _ := retentionFixture1707(t)
	ctx := context.Background()
	if _, err := j.RecordRetentionIntent(ctx, artifact, MediumLocal, time.Now()); err != nil {
		t.Fatal(err)
	}
	rec, _ := j.Get(ctx, artifact)
	if _, ok, _ := j.ExplainAbsence(ctx, rec, MediumLocal, "/somewhere/else/old.dump", time.Now()); ok {
		t.Fatal("an intent for one path explained the absence of a copy at another")
	}
}

func TestARecordIsDeletedByRetentionOnlyWithAConfirmedRowAndNoActiveCopy_1707(t *testing.T) {
	j, _, artifact, _ := retentionFixture1707(t)
	ctx := context.Background()
	rec, _ := j.Get(ctx, artifact)
	if rec.DeletedByRetention {
		t.Fatal("a live backup was read as deleted by retention")
	}
	id, _ := j.RecordRetentionIntent(ctx, artifact, MediumLocal, time.Now())
	rec, _ = j.Get(ctx, artifact)
	if rec.DeletedByRetention {
		t.Fatal("an open intent was read as a deletion")
	}
	if err := j.ConfirmRetentionDeletion(ctx, id, time.Now()); err != nil {
		t.Fatal(err)
	}
	rec, _ = j.Get(ctx, artifact)
	listed, err := j.ListByBackupSet(ctx, artifact.Set)
	if err != nil || len(listed) != 1 {
		t.Fatalf("list: %v, %v", listed, err)
	}
	if !rec.DeletedByRetention || !listed[0].DeletedByRetention {
		t.Fatalf("a confirmed delete with no copy left: Get %v, List %v, want both true", rec.DeletedByRetention, listed[0].DeletedByRetention)
	}
	if got := ExistingBackups(listed); len(got) != 0 {
		t.Fatalf("ExistingBackups kept %d deleted backups", len(got))
	}
}
