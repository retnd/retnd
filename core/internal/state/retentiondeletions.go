package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/retnd/retnd/core/internal/model"
)

type RetentionDeletion struct {
	ID          int64
	Artifact    model.ArtifactID
	Medium      string
	Location    string
	OperationID string
	DecidedAt   time.Time
	RemovedAt   *time.Time
}

func (d RetentionDeletion) Confirmed() bool { return d.RemovedAt != nil }

type operationKey struct{}

func WithOperation(ctx context.Context, operationID string) context.Context {
	return context.WithValue(ctx, operationKey{}, operationID)
}

func operationOf(ctx context.Context) string {
	id, _ := ctx.Value(operationKey{}).(string)
	return id
}

func (j *Journal) RecordRetentionIntent(ctx context.Context, artifact model.ArtifactID, medium string, at time.Time) (int64, error) {
	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("state: noting the retention delete of %s: %w", artifact, err)
	}
	defer tx.Rollback() //nolint:errcheck // rolled back unless committed

	var rowID int64
	var status, location string
	err = tx.QueryRowContext(ctx, `
		SELECT a.id, p.status, p.location
		  FROM artifacts a JOIN placements p ON p.artifact_id = a.id
		 WHERE a.source = ? AND a.backup_set = ? AND a.artifact_name = ? AND p.medium = ?`,
		artifact.Set.Source, artifact.Set.Set, artifact.Name, medium).Scan(&rowID, &status, &location)
	if errors.Is(err, sql.ErrNoRows) {
		var copies int
		lookup := tx.QueryRowContext(ctx, `
			SELECT a.id, (SELECT COUNT(*) FROM placements WHERE artifact_id = a.id)
			  FROM artifacts a
			 WHERE a.source = ? AND a.backup_set = ? AND a.artifact_name = ?`,
			artifact.Set.Source, artifact.Set.Set, artifact.Name)
		if lookupErr := lookup.Scan(&rowID, &copies); lookupErr != nil || copies != 0 || medium != MediumLocal {
			return 0, fmt.Errorf("%w: %s has no copy on %q to delete", ErrPlacementNotFound, artifact, medium)
		}
		status = PlacementActive
	} else if err != nil {
		return 0, fmt.Errorf("state: noting the retention delete of %s: %w", artifact, err)
	}
	if status != PlacementActive {
		return 0, fmt.Errorf("%w: the copy of %s on %q is %s, not ACTIVE", ErrPlacementRetired, artifact, medium, status)
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO retention_deletions (artifact_id, medium, location, operation_id, decided_at)
		VALUES (?, ?, ?, ?, ?)`, rowID, medium, location, operationOf(ctx), formatTime(at))
	if err != nil {
		return 0, fmt.Errorf("state: noting the retention delete of %s: %w", artifact, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("state: noting the retention delete of %s: %w", artifact, err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("state: noting the retention delete of %s: %w", artifact, err)
	}
	return id, nil
}

func (j *Journal) ConfirmRetentionDeletion(ctx context.Context, id int64, at time.Time) error {
	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("state: confirming retention delete %d: %w", id, err)
	}
	defer tx.Rollback() //nolint:errcheck // rolled back unless committed

	var artifactID int64
	var medium, location string
	var removed sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT artifact_id, medium, location, removed_at FROM retention_deletions WHERE id = ?`, id).
		Scan(&artifactID, &medium, &location, &removed)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("state: retention delete %d is not on record", id)
	}
	if err != nil {
		return fmt.Errorf("state: confirming retention delete %d: %w", id, err)
	}
	if removed.Valid {
		return nil
	}
	stamp := formatTime(at)
	if _, err := tx.ExecContext(ctx, `UPDATE retention_deletions SET removed_at = ? WHERE id = ?`, stamp, id); err != nil {
		return fmt.Errorf("state: confirming retention delete %d: %w", id, err)
	}
	var placementID int64
	err = tx.QueryRowContext(ctx,
		`SELECT id FROM placements WHERE artifact_id = ? AND medium = ? AND location = ? AND status = ?`,
		artifactID, medium, location, PlacementActive).Scan(&placementID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("state: confirming retention delete %d: %w", id, err)
	}
	if err == nil {
		if _, err := tx.ExecContext(ctx, `UPDATE placements SET status = ?, updated_at = ? WHERE id = ?`, PlacementGone, stamp, placementID); err != nil {
			return fmt.Errorf("state: confirming retention delete %d: %w", id, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM placement_assurance WHERE placement_id = ?`, placementID); err != nil {
			return fmt.Errorf("state: confirming retention delete %d: %w", id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("state: confirming retention delete %d: %w", id, err)
	}
	return nil
}

func (j *Journal) WithdrawRetentionIntent(ctx context.Context, id int64) error {
	if _, err := j.db.ExecContext(ctx, `DELETE FROM retention_deletions WHERE id = ? AND removed_at IS NULL`, id); err != nil {
		return fmt.Errorf("state: withdrawing retention delete %d: %w", id, err)
	}
	return nil
}

const retentionDeletionColumns = `d.id, a.source, a.backup_set, a.artifact_name, d.medium, d.location, d.operation_id, d.decided_at, d.removed_at`

func scanRetentionDeletions(rows *sql.Rows) ([]RetentionDeletion, error) {
	defer rows.Close()
	var out []RetentionDeletion
	for rows.Next() {
		var d RetentionDeletion
		var decided string
		var removed sql.NullString
		if err := rows.Scan(&d.ID, &d.Artifact.Set.Source, &d.Artifact.Set.Set, &d.Artifact.Name, &d.Medium, &d.Location, &d.OperationID, &decided, &removed); err != nil {
			return nil, err
		}
		var err error
		if d.DecidedAt, err = parseTime(decided); err != nil {
			return nil, err
		}
		if d.RemovedAt, err = parseTimePtr(removed); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (j *Journal) RetentionDeletionsOf(ctx context.Context, artifact model.ArtifactID) ([]RetentionDeletion, error) {
	rows, err := j.db.QueryContext(ctx, `
		SELECT `+retentionDeletionColumns+`
		  FROM retention_deletions d JOIN artifacts a ON a.id = d.artifact_id
		 WHERE a.source = ? AND a.backup_set = ? AND a.artifact_name = ?
		 ORDER BY d.id DESC`, artifact.Set.Source, artifact.Set.Set, artifact.Name)
	if err != nil {
		return nil, fmt.Errorf("state: reading the retention deletes of %s: %w", artifact, err)
	}
	out, err := scanRetentionDeletions(rows)
	if err != nil {
		return nil, fmt.Errorf("state: reading the retention deletes of %s: %w", artifact, err)
	}
	return out, nil
}

func (j *Journal) OpenRetentionIntents(ctx context.Context, operationID string) ([]RetentionDeletion, error) {
	rows, err := j.db.QueryContext(ctx, `
		SELECT `+retentionDeletionColumns+`
		  FROM retention_deletions d JOIN artifacts a ON a.id = d.artifact_id
		 WHERE d.operation_id = ? AND d.removed_at IS NULL
		 ORDER BY d.id`, operationID)
	if err != nil {
		return nil, fmt.Errorf("state: reading the open retention deletes of %s: %w", operationID, err)
	}
	out, err := scanRetentionDeletions(rows)
	if err != nil {
		return nil, fmt.Errorf("state: reading the open retention deletes of %s: %w", operationID, err)
	}
	return out, nil
}

func (j *Journal) RetentionDeletedArtifacts(ctx context.Context, set model.BackupSetID) (map[model.ArtifactID]bool, error) {
	rows, err := j.db.QueryContext(ctx, `
		SELECT DISTINCT a.artifact_name
		  FROM retention_deletions d JOIN artifacts a ON a.id = d.artifact_id
		 WHERE a.source = ? AND a.backup_set = ? AND d.removed_at IS NOT NULL`, set.Source, set.Set)
	if err != nil {
		return nil, fmt.Errorf("state: reading the retention deletes of %s: %w", set, err)
	}
	defer rows.Close()
	out := map[model.ArtifactID]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("state: reading the retention deletes of %s: %w", set, err)
		}
		out[model.ArtifactID{Set: set, Name: name}] = true
	}
	return out, rows.Err()
}

func confirmedDeletionsFor(ctx context.Context, q querier, artifactWhere string, args ...any) (map[int64]bool, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT DISTINCT d.artifact_id FROM retention_deletions d
		  WHERE d.removed_at IS NOT NULL
		    AND d.artifact_id IN (SELECT a.id FROM artifacts a WHERE `+artifactWhere+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("state: read retention deletes: %w", err)
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("state: scan retention delete: %w", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}

var durableStates = map[string]bool{
	"COMMITTED": true, "REMOTE_DELETE_PENDING": true, "REMOTE_RETAINED": true, "COMPLETE": true,
}

func deletedByRetention(rec Record, hasConfirmedRow bool) bool {
	if !hasConfirmedRow || !durableStates[rec.State] {
		return false
	}
	for _, p := range rec.Placements {
		if p.Status == PlacementActive {
			return false
		}
	}
	return true
}

func ExistingBackups(records []Record) []Record {
	out := make([]Record, 0, len(records))
	for _, rec := range records {
		if !rec.DeletedByRetention {
			out = append(out, rec)
		}
	}
	return out
}

func (d RetentionDeletion) Sentence() string {
	if d.RemovedAt == nil {
		return "retention was deleting the copy on " + d.Medium
	}
	return "deleted by retention: the copy on " + d.Medium + " was removed on purpose at " + d.RemovedAt.UTC().Format(time.RFC3339)
}

type AbsenceExplainer interface {
	ExplainAbsence(ctx context.Context, rec Record, medium, location string, at time.Time) (RetentionDeletion, bool, error)
}

func (j *Journal) ExplainAbsence(ctx context.Context, rec Record, medium, location string, at time.Time) (RetentionDeletion, bool, error) {
	all, err := j.RetentionDeletionsOf(ctx, rec.Artifact)
	if err != nil {
		return RetentionDeletion{}, false, err
	}
	if medium == "" {
		for _, d := range all {
			if d.Confirmed() {
				return d, true, nil
			}
		}
		return RetentionDeletion{}, false, nil
	}
	for _, d := range all {
		if d.Medium != medium || (location != "" && d.Location != location) {
			continue
		}
		if d.Confirmed() {
			for _, p := range rec.Placements {
				if p.Medium == medium && p.Status == PlacementActive {
					return RetentionDeletion{}, false, nil
				}
			}
			return d, true, nil
		}
		for _, p := range rec.Placements {
			if p.Medium != medium || p.Status != PlacementActive {
				continue
			}
			if p.Location != d.Location {
				return RetentionDeletion{}, false, nil
			}
			if p.AssuranceState == AssurancePassed && p.LastCheckedAt != nil && p.LastCheckedAt.After(d.DecidedAt) {
				return RetentionDeletion{}, false, nil
			}
		}
		if err := j.ConfirmRetentionDeletion(ctx, d.ID, at); err != nil {
			return RetentionDeletion{}, false, err
		}
		d.RemovedAt = &at
		return d, true, nil
	}
	return RetentionDeletion{}, false, nil
}
