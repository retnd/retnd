package state

import (
	"context"
	"testing"
	"time"
)

const refusalText = "the destination key is taken: "

func abandonWith(t *testing.T, j *Journal, id int64, why string, at time.Time) {
	t.Helper()
	if _, err := j.AdvanceMove(context.Background(), MoveAdvance{MoveID: id, From: MovePlanned, To: MoveAbandoned, OccurredAt: at, Error: why}); err != nil {
		t.Fatalf("abandoning move %d: %v", id, err)
	}
}

func TestOnlyTheLatestRefusalPerArtifactAndMediumIsListedAndItsAgeRunsFromTheFirst_1707(t *testing.T) {
	ctx := context.Background()
	j, artifact := moveJournal(t)
	first := moveNow
	for i := 0; i < 3; i++ {
		at := first.Add(time.Duration(i) * 6 * time.Hour)
		mv, err := j.PlanMove(ctx, MovePlan{Artifact: artifact, SourceMedium: MediumLocal, DestinationMedium: "offsite", DestinationKey: "p/production/pg/a.dump", OccurredAt: at})
		if err != nil {
			t.Fatalf("PlanMove #%d: %v", i, err)
		}
		abandonWith(t, j, mv.ID, refusalText+"round", at)
	}

	got, err := j.RefusedDestinations(ctx, refusalText)
	if err != nil {
		t.Fatalf("RefusedDestinations: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("three refusals of one artifact on one medium listed as %d entries, want 1", len(got))
	}
	if !got[0].CreatedAt.Equal(first) {
		t.Errorf("the refusal's age starts at %s, want the first refusal's %s", got[0].CreatedAt, first)
	}
}

func TestARefusalIsNotListedOnceAnythingNewerHappenedOrACopyIsThere_1707(t *testing.T) {
	ctx := context.Background()
	j, artifact := moveJournal(t)
	mv := planOne(t, j, artifact)
	abandonWith(t, j, mv.ID, refusalText+"round", moveNow)
	if got, _ := j.RefusedDestinations(ctx, refusalText); len(got) != 1 {
		t.Fatalf("control: the refusal is not listed (%d entries)", len(got))
	}

	if _, err := j.PlanMove(ctx, MovePlan{Artifact: artifact, SourceMedium: MediumLocal, DestinationMedium: "offsite", DestinationKey: "p/production/pg/a.dump", OccurredAt: moveNow.Add(time.Hour)}); err != nil {
		t.Fatalf("PlanMove: %v", err)
	}
	if got, _ := j.RefusedDestinations(ctx, refusalText); len(got) != 0 {
		t.Errorf("a newer move is under way and the old refusal is still listed (%d entries)", len(got))
	}
}

func TestAnAbandonedMoveForAnotherReasonIsNotARefusal_1707(t *testing.T) {
	ctx := context.Background()
	j, artifact := moveJournal(t)
	mv := planOne(t, j, artifact)
	abandonWith(t, j, mv.ID, "the destination could not be verified", moveNow)
	if got, _ := j.RefusedDestinations(ctx, refusalText); len(got) != 0 {
		t.Errorf("an abandoned move for another reason was listed as a refusal (%d entries)", len(got))
	}
}
