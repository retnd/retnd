package state

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAMoveHasNoClaimUntilOneIsRecordedAndRecordingTwiceChangesNothing_1707(t *testing.T) {
	ctx := context.Background()
	j, artifact := moveJournal(t)
	mv := planOne(t, j, artifact)

	if claimed, err := j.DestinationClaimed(ctx, mv.ID); err != nil || claimed {
		t.Fatalf("a planned move reads as claimed=%v, err=%v", claimed, err)
	}
	for i := 0; i < 2; i++ {
		if err := j.ClaimDestination(ctx, mv.ID, "claim", time.Now()); err != nil {
			t.Fatalf("ClaimDestination #%d: %v", i+1, err)
		}
	}
	if claimed, err := j.DestinationClaimed(ctx, mv.ID); err != nil || !claimed {
		t.Fatalf("after a claim the move reads as claimed=%v, err=%v", claimed, err)
	}
	if err := j.ReleaseDestination(ctx, mv.ID); err != nil {
		t.Fatalf("ReleaseDestination: %v", err)
	}
	if claimed, _ := j.DestinationClaimed(ctx, mv.ID); claimed {
		t.Fatal("the claim survived its release")
	}
}

func TestAClaimIsRefusedForAMoveThatDoesNotExistOrHasFinished_1707(t *testing.T) {
	ctx := context.Background()
	j, artifact := moveJournal(t)
	if err := j.ClaimDestination(ctx, 4242, "claim", time.Now()); !errors.Is(err, ErrMoveNotFound) {
		t.Fatalf("a claim for a move that does not exist: %v, want ErrMoveNotFound", err)
	}
	mv := planOne(t, j, artifact)
	if _, err := j.AdvanceMove(ctx, MoveAdvance{MoveID: mv.ID, From: MovePlanned, To: MoveAbandoned, OccurredAt: time.Now(), Error: "stop"}); err != nil {
		t.Fatalf("abandoning: %v", err)
	}
	if err := j.ClaimDestination(ctx, mv.ID, "claim", time.Now()); err == nil {
		t.Fatal("a claim was recorded for a finished move")
	}
}

func TestMigration0029ClaimsTheKeyOfEveryMoveThatMayAlreadyHaveUploaded_1707(t *testing.T) {
	ctx := context.Background()
	db, _ := openLikeProduction(t)
	applyUpTo(t, ctx, db, 28)

	if _, err := db.ExecContext(ctx, `
		INSERT INTO artifacts (id, source, backup_set, artifact_name, remote_path, local_path, state, discovered_at, updated_at, last_error)
		VALUES (1, 'production', 'pg', 'a.dump', 'a.dump', '/local/a.dump', 'COMPLETE', '2026-11-19T03:30:12Z', '2026-11-19T03:35:00Z', '')`); err != nil {
		t.Fatalf("insert artifact: %v", err)
	}
	for id, phase := range map[int]string{1: "PLANNED", 2: "COPYING", 3: "COPIED", 4: "VERIFYING", 5: "VERIFIED", 6: "SOURCE_DELETE_PENDING", 7: "DONE", 8: "ABANDONED"} {
		if _, err := db.ExecContext(ctx, `
			INSERT INTO placement_moves (id, artifact_id, destination_medium, destination_key, phase, error, created_at, updated_at)
			VALUES (?, 1, 'offsite', 'p/production/pg/a.dump', ?, '', '2026-11-19T04:00:00Z', '2026-11-19T04:01:00Z')`, id, phase); err != nil {
			t.Fatalf("insert move %d: %v", id, err)
		}
	}

	restore, err := suspendForeignKeys(ctx, db)
	if err != nil {
		t.Fatalf("suspendForeignKeys: %v", err)
	}
	defer restore()
	known, err := loadMigrations()
	if err != nil {
		t.Fatalf("loadMigrations: %v", err)
	}
	for _, m := range known {
		if m.version == 29 {
			if err := applyMigration(ctx, db, m); err != nil {
				t.Fatalf("apply migration 29: %v", err)
			}
		}
	}

	rows, err := db.QueryContext(ctx, `SELECT move_id FROM move_destination_claims ORDER BY move_id`)
	if err != nil {
		t.Fatalf("reading the claims: %v", err)
	}
	defer rows.Close()
	var got []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		got = append(got, id)
	}
	want := []int{2, 3, 4, 5, 6}
	if len(got) != len(want) {
		t.Fatalf("claims for moves %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("claims for moves %v, want %v", got, want)
		}
	}
}
