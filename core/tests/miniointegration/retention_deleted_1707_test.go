package miniointegration_test

import (
	"context"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/revalidate"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
	"github.com/retnd/retnd/core/internal/transport/rclone"
	"github.com/retnd/retnd/core/service"
)

func scrubSet1707(t *testing.T, journal *state.Journal, medium transport.Medium, set model.BackupSetID) {
	t.Helper()
	medium.ID = integrationMediumID
	if _, err := revalidate.Run(context.Background(), revalidate.Deps{
		Journal: journal,
		Store:   rclone.New(),
		Mediums: oneMedium{medium: medium},
	}, set, config.Revalidation{Interval: config.Duration(24 * time.Hour), MaxPerCycle: 10, Hash: true}); err != nil {
		t.Fatalf("revalidate.Run: %v", err)
	}
}

func stateAndPlacement1707(t *testing.T, journal *state.Journal, artifact model.ArtifactID) (string, string) {
	t.Helper()
	rec, err := journal.Get(context.Background(), artifact)
	if err != nil {
		t.Fatal(err)
	}
	return rec.State, rec.Placements[len(rec.Placements)-1].Status
}

func TestAnObjectRetentionDeletedFromTheBucketIsNotALossOverMinIO_1707(t *testing.T) {
	ctx := context.Background()
	svc, _, bs, journal, medium, key := integrationFixture(t)
	plan, err := svc.PreviewRetention(ctx, bs.ID.Source, bs.ID.Set)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ApplyRetentionPlan(ctx, service.ApplyRetentionRequest{
		PlanID: plan.PlanID, Source: bs.ID.Source, Set: bs.ID.Set, Actor: "alice",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rclone.New().StatObject(ctx, medium, key); err == nil {
		t.Fatal("the object is still on the bucket after the apply")
	}
	ancient := model.ArtifactID{Set: bs.ID, Name: "ancient.dump"}

	scrubSet1707(t, journal, medium, bs.ID)

	got, placement := stateAndPlacement1707(t, journal, ancient)
	if got != "COMPLETE" || placement != state.PlacementGone {
		t.Fatalf("after a delete retention made and a scrub: state %s, placement %s, want COMPLETE and GONE", got, placement)
	}
	rows, _ := journal.RetentionDeletionsOf(ctx, ancient)
	if len(rows) != 1 || !rows[0].Confirmed() || rows[0].Medium != integrationMediumID {
		t.Fatalf("the delete is not on record: %+v", rows)
	}
}

func TestAnApplyThatDiedAfterTheObjectWentIsExplainedOverMinIO_1707(t *testing.T) {
	ctx := context.Background()
	_, _, bs, journal, medium, key := integrationFixture(t)
	ancient := model.ArtifactID{Set: bs.ID, Name: "ancient.dump"}
	if _, err := journal.RecordRetentionIntent(ctx, ancient, integrationMediumID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := rclone.New().DeleteObject(ctx, medium, key); err != nil {
		t.Fatal(err)
	}

	scrubSet1707(t, journal, medium, bs.ID)

	got, placement := stateAndPlacement1707(t, journal, ancient)
	if got != "COMPLETE" || placement != state.PlacementGone {
		t.Fatalf("state %s, placement %s, want COMPLETE and GONE", got, placement)
	}
}

func TestAnObjectThatVanishedFromTheBucketWithNoRowIsStillALossOverMinIO_1707(t *testing.T) {
	ctx := context.Background()
	_, _, bs, journal, medium, key := integrationFixture(t)
	if err := rclone.New().DeleteObject(ctx, medium, key); err != nil {
		t.Fatal(err)
	}

	scrubSet1707(t, journal, medium, bs.ID)

	if got, _ := stateAndPlacement1707(t, journal, model.ArtifactID{Set: bs.ID, Name: "ancient.dump"}); got != "QUARANTINED_LOST" {
		t.Fatalf("state %s, want QUARANTINED_LOST", got)
	}
}
