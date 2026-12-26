package revalidate

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
)

func mediumScrub1707(t *testing.T, statErr error, size int64, withIntent bool) (string, state.Placement, []state.RetentionDeletion) {
	t.Helper()
	ctx := context.Background()
	j := openJournal(t)
	artifact := artifactNamed(t, "on-medium.dump")
	content := []byte("bytes in the bucket until retention took them")
	long := time.Now().UTC().Add(-90 * 24 * time.Hour)
	completeArtifact(t, j, artifact, content, long)
	moveToMedium(t, j, artifact, "offsite_s3", content, long)
	if withIntent {
		if _, err := j.RecordRetentionIntent(ctx, artifact, "offsite_s3", time.Now().UTC().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	store := &countingStore{statErr: statErr, size: size}
	deps := Deps{Journal: j, Store: store, Mediums: fixedMediums{id: "offsite_s3"}}
	cfg := config.Revalidation{Interval: config.Duration(24 * time.Hour), MaxPerCycle: 10, Hash: true}
	if _, err := Run(ctx, deps, artifact.Set, cfg); err != nil {
		t.Fatalf("Run: %v", err)
	}
	rec, err := j.Get(ctx, artifact)
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := j.RetentionDeletionsOf(ctx, artifact)
	return rec.State, rec.Placements[len(rec.Placements)-1], rows
}

func TestAMediumObjectRetentionDeletedIsNotALoss_1707(t *testing.T) {
	notFound := transport.NewError(transport.NotFound, "stat_object", errors.New("object not found"))
	got, placement, rows := mediumScrub1707(t, notFound, 0, true)
	if got != "COMPLETE" {
		t.Fatalf("state = %s, want COMPLETE: retention removed the object on purpose", got)
	}
	if placement.Status != state.PlacementGone {
		t.Errorf("placement = %s, want GONE", placement.Status)
	}
	if len(rows) != 1 || !rows[0].Confirmed() {
		t.Errorf("rows = %+v, want one confirmed", rows)
	}
}

func TestAMediumObjectThatVanishedWithNoRowIsStillALoss_1707(t *testing.T) {
	notFound := transport.NewError(transport.NotFound, "stat_object", errors.New("object not found"))
	if got, _, _ := mediumScrub1707(t, notFound, 0, false); got != "QUARANTINED_LOST" {
		t.Fatalf("state = %s, want QUARANTINED_LOST", got)
	}
}

func TestAMediumObjectOfTheWrongSizeIsALossEvenWithAnOpenIntent_1707(t *testing.T) {
	if got, _, _ := mediumScrub1707(t, nil, 3, true); got != "QUARANTINED_LOST" {
		t.Fatalf("state = %s, want QUARANTINED_LOST: an object that is there and wrong is never explained", got)
	}
}
