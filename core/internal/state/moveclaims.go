package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

func (j *Journal) ClaimDestination(ctx context.Context, moveID int64, at time.Time) error {
	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("state: begin claim destination: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op once Commit has succeeded

	var phase string
	err = tx.QueryRowContext(ctx, `SELECT phase FROM placement_moves WHERE id = ?`, moveID).Scan(&phase)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %d", ErrMoveNotFound, moveID)
	}
	if err != nil {
		return fmt.Errorf("state: claim destination: %w", err)
	}
	if phase == MoveDone || phase == MoveAbandoned {
		return fmt.Errorf("state: move %d is %s, and a finished move has nothing left to write", moveID, phase)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO move_destination_claims (move_id, claimed_at) VALUES (?, ?)`,
		moveID, formatTime(at)); err != nil {
		return fmt.Errorf("state: claim destination of move %d: %w", moveID, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("state: commit claim destination of move %d: %w", moveID, err)
	}
	return nil
}

func (j *Journal) DestinationClaimed(ctx context.Context, moveID int64) (bool, error) {
	var one int
	err := j.db.QueryRowContext(ctx, `SELECT 1 FROM move_destination_claims WHERE move_id = ?`, moveID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("state: read destination claim of move %d: %w", moveID, err)
	}
	return true, nil
}

func (j *Journal) ReleaseDestination(ctx context.Context, moveID int64) error {
	if _, err := j.db.ExecContext(ctx, `DELETE FROM move_destination_claims WHERE move_id = ?`, moveID); err != nil {
		return fmt.Errorf("state: release destination claim of move %d: %w", moveID, err)
	}
	return nil
}
