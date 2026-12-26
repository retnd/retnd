package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

func (j *Journal) ClaimDestination(ctx context.Context, moveID int64, claimID string, at time.Time) error {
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
		`INSERT INTO move_destination_claims (move_id, claim_id, claimed_at) VALUES (?, ?, ?)
		 ON CONFLICT (move_id) DO UPDATE SET claim_id = excluded.claim_id WHERE move_destination_claims.claim_id = ''`,
		moveID, claimID, formatTime(at)); err != nil {
		return fmt.Errorf("state: claim destination of move %d: %w", moveID, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("state: commit claim destination of move %d: %w", moveID, err)
	}
	return nil
}

func (j *Journal) DestinationClaim(ctx context.Context, moveID int64) (claimID string, claimed bool, err error) {
	err = j.db.QueryRowContext(ctx, `SELECT claim_id FROM move_destination_claims WHERE move_id = ?`, moveID).Scan(&claimID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("state: read destination claim of move %d: %w", moveID, err)
	}
	return claimID, true, nil
}

func (j *Journal) DestinationClaimed(ctx context.Context, moveID int64) (bool, error) {
	_, claimed, err := j.DestinationClaim(ctx, moveID)
	return claimed, err
}

func (j *Journal) ReleaseDestination(ctx context.Context, moveID int64) error {
	if _, err := j.db.ExecContext(ctx, `DELETE FROM move_destination_claims WHERE move_id = ?`, moveID); err != nil {
		return fmt.Errorf("state: release destination claim of move %d: %w", moveID, err)
	}
	return nil
}

func (j *Journal) RefusedDestinations(ctx context.Context, reasonPrefix string) ([]Move, error) {
	rows, err := j.db.QueryContext(ctx, `SELECT `+moveColumns+`, (
			SELECT MIN(r.created_at) FROM placement_moves r
			WHERE r.artifact_id = m.artifact_id AND r.destination_medium = m.destination_medium
			  AND r.phase = 'ABANDONED' AND instr(r.error, ?) = 1
			  AND r.id > COALESCE((SELECT MAX(o.id) FROM placement_moves o
			                       WHERE o.artifact_id = m.artifact_id AND o.destination_medium = m.destination_medium
			                         AND NOT (o.phase = 'ABANDONED' AND instr(o.error, ?) = 1)), 0)
		)`+moveFrom+`
		WHERE m.phase = 'ABANDONED' AND instr(m.error, ?) = 1
		  AND NOT EXISTS (SELECT 1 FROM placement_moves n
		                  WHERE n.artifact_id = m.artifact_id AND n.destination_medium = m.destination_medium AND n.id > m.id)
		  AND NOT EXISTS (SELECT 1 FROM placements q
		                  WHERE q.artifact_id = m.artifact_id AND q.medium = m.destination_medium AND q.status = ?)
		ORDER BY m.id`, reasonPrefix, reasonPrefix, reasonPrefix, PlacementActive)
	if err != nil {
		return nil, fmt.Errorf("state: list refused destinations: %w", err)
	}
	defer rows.Close()

	var out []Move
	for rows.Next() {
		var since string
		mv, err := scanMove(extraScan{row: rows, extra: &since})
		if err != nil {
			return nil, err
		}
		first, err := parseTime(since)
		if err != nil {
			return nil, fmt.Errorf("state: stored move created_at %q is invalid: %w", since, err)
		}
		mv.CreatedAt = first
		out = append(out, mv)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: list refused destinations: %w", err)
	}
	return out, nil
}

type extraScan struct {
	row   scanRow
	extra any
}

func (e extraScan) Scan(dest ...any) error {
	return e.row.Scan(append(dest, e.extra)...)
}

func (j *Journal) LiveClaimIDs(ctx context.Context) ([]string, error) {
	rows, err := j.db.QueryContext(ctx,
		`SELECT c.claim_id FROM move_destination_claims c JOIN placement_moves m ON m.id = c.move_id
		 WHERE c.claim_id <> '' AND m.phase NOT IN (?, ?)`, MoveDone, MoveAbandoned)
	if err != nil {
		return nil, fmt.Errorf("state: list live destination claims: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("state: scan live destination claim: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
