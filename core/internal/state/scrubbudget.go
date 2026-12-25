package state

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/retnd/retnd/core/internal/model"
)

const scrubBudgetBucket = time.Minute

func scrubBudgetBucketOf(t time.Time) int64 {
	return t.UTC().Unix() / int64(scrubBudgetBucket/time.Second)
}

func (j *Journal) ReserveScrubBudget(ctx context.Context, now time.Time, window time.Duration, limit, want int64) (int64, error) {
	return j.reserveScrubBudget(ctx, now, window, limit, 0, false, want)
}

func (j *Journal) ReserveChangedScrubBudget(ctx context.Context, now time.Time, window time.Duration, limit, changedLimit, want int64) (int64, error) {
	return j.reserveScrubBudget(ctx, now, window, limit, changedLimit, true, want)
}

func (j *Journal) reserveScrubBudget(ctx context.Context, now time.Time, window time.Duration, limit, changedLimit int64, changed bool, want int64) (int64, error) {
	if want < 0 || limit < 0 || changedLimit < 0 || window <= 0 {
		return 0, errors.New("state: a scrub budget reservation needs a non-negative want and limit and a positive window")
	}
	if limit == 0 || want == 0 {
		return want, nil
	}
	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("state: reserve scrub budget: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	current := scrubBudgetBucketOf(now)
	cutoff := scrubBudgetBucketOf(now.Add(-window))
	if _, err := tx.ExecContext(ctx, `DELETE FROM scrub_budget_ledger WHERE bucket <= ?`, cutoff); err != nil {
		return 0, fmt.Errorf("state: reserve scrub budget: %w", err)
	}
	var ahead, aheadChanged int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(bytes), 0), COALESCE(SUM(changed_bytes), 0) FROM scrub_budget_ledger WHERE bucket > ?`, current).Scan(&ahead, &aheadChanged); err != nil {
		return 0, fmt.Errorf("state: reserve scrub budget: %w", err)
	}
	if ahead > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM scrub_budget_ledger WHERE bucket > ?`, current); err != nil {
			return 0, fmt.Errorf("state: reserve scrub budget: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO scrub_budget_ledger (bucket, bytes, changed_bytes) VALUES (?, ?, ?)
			ON CONFLICT(bucket) DO UPDATE SET bytes = bytes + excluded.bytes, changed_bytes = changed_bytes + excluded.changed_bytes`, current, ahead, aheadChanged); err != nil {
			return 0, fmt.Errorf("state: reserve scrub budget: %w", err)
		}
	}
	var spent, spentChanged int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(bytes), 0), COALESCE(SUM(changed_bytes), 0) FROM scrub_budget_ledger`).Scan(&spent, &spentChanged); err != nil {
		return 0, fmt.Errorf("state: reserve scrub budget: %w", err)
	}
	granted := min(want, max(limit-spent, 0))
	var grantedChanged int64
	if changed {
		granted = min(granted, max(changedLimit-spentChanged, 0))
		grantedChanged = granted
	}
	if granted > 0 {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO scrub_budget_ledger (bucket, bytes, changed_bytes) VALUES (?, ?, ?)
			ON CONFLICT(bucket) DO UPDATE SET bytes = bytes + excluded.bytes, changed_bytes = changed_bytes + excluded.changed_bytes`, current, granted, grantedChanged); err != nil {
			return 0, fmt.Errorf("state: reserve scrub budget: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("state: reserve scrub budget: %w", err)
	}
	return granted, nil
}

func (j *Journal) ScrubBudgetSpent(ctx context.Context, now time.Time, window time.Duration) (int64, error) {
	if window <= 0 {
		return 0, errors.New("state: a scrub budget window must be positive")
	}
	var spent int64
	err := j.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(bytes), 0) FROM scrub_budget_ledger WHERE bucket > ?`,
		scrubBudgetBucketOf(now.Add(-window))).Scan(&spent)
	if err != nil {
		return 0, fmt.Errorf("state: scrub budget spent: %w", err)
	}
	return spent, nil
}

func (j *Journal) LocalCopyBytesBySet(ctx context.Context) (map[model.BackupSetID]int64, error) {
	rows, err := j.db.QueryContext(ctx, `
		SELECT a.source, a.backup_set, COALESCE(SUM(p.size_bytes), 0)
		  FROM placements p JOIN artifacts a ON a.id = p.artifact_id
		 WHERE p.medium = ? AND p.status = ?
		 GROUP BY a.source, a.backup_set`, MediumLocal, PlacementActive)
	if err != nil {
		return nil, fmt.Errorf("state: local copy bytes by set: %w", err)
	}
	defer rows.Close()
	out := map[model.BackupSetID]int64{}
	for rows.Next() {
		var source, set string
		var bytes int64
		if err := rows.Scan(&source, &set, &bytes); err != nil {
			return nil, fmt.Errorf("state: local copy bytes by set: %w", err)
		}
		id, err := model.NewBackupSetID(source, set)
		if err != nil {
			continue
		}
		out[id] = bytes
	}
	return out, rows.Err()
}
