package state

import (
	"context"
	"testing"
	"time"
)

func TestOnlyTheClaimsOfMovesStillUnderWayAreLive_1707(t *testing.T) {
	ctx := context.Background()
	j, artifact := moveJournal(t)
	mv := planOne(t, j, artifact)
	if err := j.ClaimDestination(ctx, mv.ID, "live-claim", time.Now()); err != nil {
		t.Fatal(err)
	}
	ids, err := j.LiveClaimIDs(ctx)
	if err != nil || len(ids) != 1 || ids[0] != "live-claim" {
		t.Fatalf("live claims = %v, %v, want the one of the move under way", ids, err)
	}

	if _, err := j.AdvanceMove(ctx, MoveAdvance{MoveID: mv.ID, From: MovePlanned, To: MoveAbandoned, OccurredAt: time.Now(), Error: "stop"}); err != nil {
		t.Fatal(err)
	}
	if ids, _ := j.LiveClaimIDs(ctx); len(ids) != 0 {
		t.Fatalf("a finished move's claim is still live: %v", ids)
	}
}
