package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

type SnapshotReadOutcome string

const (
	SnapshotReadGood       SnapshotReadOutcome = "good"
	SnapshotReadBad        SnapshotReadOutcome = "bad"
	SnapshotReadIncomplete SnapshotReadOutcome = "incomplete"
)

type SnapshotRead struct {
	RunID      string
	Outcome    SnapshotReadOutcome
	Level      string
	StartedAt  time.Time
	FinishedAt time.Time
	BytesRead  int64
	FilesRead  int64
	Reason     string
}

type SnapshotReadSummary struct {
	LastGoodAt          *time.Time
	LastGoodStartedAt   *time.Time
	LastBadAt           *time.Time
	LastBadReason       string
	LastIncompleteAt    *time.Time
	LastIncompleteWhy   string
	IncompleteSinceGood int
	LastGoodID          int64
	LastBadID           int64
	LastID              int64
}

func (j *Journal) RecordSnapshotRead(ctx context.Context, read SnapshotRead) error {
	switch read.Outcome {
	case SnapshotReadGood, SnapshotReadBad, SnapshotReadIncomplete:
	default:
		return fmt.Errorf("state: a snapshot read ends good, bad or incomplete, not %q", read.Outcome)
	}
	if read.FinishedAt.IsZero() || read.StartedAt.IsZero() {
		return errors.New("state: a snapshot read needs the time it started and the time it finished")
	}

	reason := read.Reason
	if redact := j.redact.Load(); redact != nil {
		reason = redact.Filter(reason)
	}

	if _, err := getSnapshotRunBy(ctx, j.db, "run_id = ?", read.RunID); err != nil {
		return err
	}
	if _, err := j.db.ExecContext(ctx, `
		INSERT INTO snapshot_reads (run_id, outcome, level, started_at_ns, finished_at_ns, bytes_read, files_read, reason)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		read.RunID, string(read.Outcome), read.Level, read.StartedAt.UnixNano(), read.FinishedAt.UnixNano(),
		max(read.BytesRead, 0), max(read.FilesRead, 0), reason); err != nil {
		return fmt.Errorf("state: recording a read of snapshot run %s: %w", read.RunID, err)
	}
	return nil
}

func (j *Journal) SnapshotReadSummary(ctx context.Context, runID string) (SnapshotReadSummary, error) {
	if _, err := getSnapshotRunBy(ctx, j.db, "run_id = ?", runID); err != nil {
		return SnapshotReadSummary{}, err
	}

	var out SnapshotReadSummary
	newest := func(outcome SnapshotReadOutcome) (id int64, started, finished *time.Time, reason string, err error) {
		var startNS, endNS int64
		err = j.db.QueryRowContext(ctx, `
			SELECT id, started_at_ns, finished_at_ns, reason FROM snapshot_reads
			WHERE run_id = ? AND outcome = ?
			ORDER BY id DESC LIMIT 1`, runID, string(outcome)).Scan(&id, &startNS, &endNS, &reason)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil, nil, "", nil
		}
		if err != nil {
			return 0, nil, nil, "", fmt.Errorf("state: reading the %s reads of snapshot run %s: %w", outcome, runID, err)
		}
		s, f := time.Unix(0, startNS).UTC(), time.Unix(0, endNS).UTC()
		return id, &s, &f, reason, nil
	}

	var err error
	if out.LastGoodID, out.LastGoodStartedAt, out.LastGoodAt, _, err = newest(SnapshotReadGood); err != nil {
		return SnapshotReadSummary{}, err
	}
	if out.LastBadID, _, out.LastBadAt, out.LastBadReason, err = newest(SnapshotReadBad); err != nil {
		return SnapshotReadSummary{}, err
	}
	if _, _, out.LastIncompleteAt, out.LastIncompleteWhy, err = newest(SnapshotReadIncomplete); err != nil {
		return SnapshotReadSummary{}, err
	}

	if err := j.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM snapshot_reads WHERE run_id = ?`, runID).Scan(&out.LastID); err != nil {
		return SnapshotReadSummary{}, fmt.Errorf("state: finding the newest read of snapshot run %s: %w", runID, err)
	}
	if err := j.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM snapshot_reads WHERE run_id = ? AND outcome = 'incomplete' AND id > ?`,
		runID, out.LastGoodID).Scan(&out.IncompleteSinceGood); err != nil {
		return SnapshotReadSummary{}, fmt.Errorf("state: counting the unfinished reads of snapshot run %s: %w", runID, err)
	}
	return out, nil
}
