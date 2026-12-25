package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/retnd/retnd/core/internal/model"
)

var ErrLocalCheckSuperseded = errors.New("state: the local content check was changed by someone else while it ran")

type LocalContentCheck struct {
	Artifact          model.ArtifactID
	Path              string
	Identity          FileIdentity
	HashAlg, Hash     string
	ContentVerifiedAt time.Time
	Generation        int64
	ChangedAt         *time.Time
	CursorOffset      int64
	CursorState       []byte
	CursorIdentity    *FileIdentity
}

const activeLocalPath = `CASE WHEN EXISTS (SELECT 1 FROM placements lp WHERE lp.artifact_id = a.id AND lp.medium = 'local')
	THEN (SELECT lp.location FROM placements lp WHERE lp.artifact_id = a.id AND lp.medium = 'local' AND lp.status = 'ACTIVE' LIMIT 1)
	ELSE NULLIF(a.local_path, '') END`

const artifactIDByName = "(SELECT id FROM artifacts WHERE source = ? AND backup_set = ? AND artifact_name = ?)"

func asInt64(v uint64) int64 { return int64(v) }

func (j *Journal) LocalContentCheck(ctx context.Context, a model.ArtifactID, path string) (LocalContentCheck, bool, error) {
	out := LocalContentCheck{Artifact: a, Path: path}
	var (
		dev, inode                       int64
		verified, changed                sql.NullString
		cursorDev, cursorInode           sql.NullInt64
		cursorSize, cursorMtime, cursorC sql.NullInt64
	)
	err := j.db.QueryRowContext(ctx, `
		SELECT dev, inode, size_bytes, mtime_ns, ctime_ns, hash_alg, hash, content_verified_at, generation, changed_at,
		       cursor_offset, cursor_state, cursor_dev, cursor_inode, cursor_size_bytes, cursor_mtime_ns, cursor_ctime_ns
		  FROM local_content_checks
		 WHERE artifact_id = `+artifactIDByName+` AND path = ?`,
		a.Set.Source, a.Set.Set, a.Name, path,
	).Scan(&dev, &inode, &out.Identity.Size, &out.Identity.MtimeNS, &out.Identity.CtimeNS, &out.HashAlg, &out.Hash,
		&verified, &out.Generation, &changed, &out.CursorOffset, &out.CursorState,
		&cursorDev, &cursorInode, &cursorSize, &cursorMtime, &cursorC)
	if errors.Is(err, sql.ErrNoRows) {
		return LocalContentCheck{}, false, nil
	}
	if err != nil {
		return LocalContentCheck{}, false, fmt.Errorf("state: read local content check of %s: %w", a, err)
	}
	out.Identity.Dev, out.Identity.Inode = uint64(dev), uint64(inode)
	if t, err := scanOptionalTime(verified); err != nil {
		return LocalContentCheck{}, false, fmt.Errorf("state: stored content_verified_at is invalid: %w", err)
	} else if t != nil {
		out.ContentVerifiedAt = *t
	}
	if t, err := scanOptionalTime(changed); err != nil {
		return LocalContentCheck{}, false, fmt.Errorf("state: stored changed_at is invalid: %w", err)
	} else {
		out.ChangedAt = t
	}
	if cursorSize.Valid {
		out.CursorIdentity = &FileIdentity{
			Dev: uint64(cursorDev.Int64), Inode: uint64(cursorInode.Int64),
			Size: cursorSize.Int64, MtimeNS: cursorMtime.Int64, CtimeNS: cursorC.Int64,
		}
	}
	return out, true, nil
}

func (j *Journal) RecordLocalContentCheck(ctx context.Context, c LocalContentCheck) error {
	if c.Artifact.Set.IsZero() || c.Artifact.Name == "" || c.Path == "" {
		return errors.New("state: a local content check needs an artifact and a path")
	}
	var verified any
	if !c.ContentVerifiedAt.IsZero() {
		verified = formatTime(c.ContentVerifiedAt)
	}
	changedAt := formatTimePtr(c.ChangedAt)

	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("state: record local content check of %s: %w", c.Artifact, err)
	}
	defer tx.Rollback() //nolint:errcheck

	var current sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT generation FROM local_content_checks WHERE artifact_id = `+artifactIDByName+` AND path = ?`,
		c.Artifact.Set.Source, c.Artifact.Set.Set, c.Artifact.Name, c.Path).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("state: record local content check of %s: %w", c.Artifact, err)
	}
	if current.Int64 != c.Generation {
		return fmt.Errorf("%w: %s at %s", ErrLocalCheckSuperseded, c.Artifact, c.Path)
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO local_content_checks (artifact_id, path, dev, inode, size_bytes, mtime_ns, ctime_ns,
		                                  hash_alg, hash, content_verified_at, generation, changed_at)
		SELECT id, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ? FROM artifacts WHERE source = ? AND backup_set = ? AND artifact_name = ?
		ON CONFLICT (artifact_id, path) DO UPDATE SET
		    dev = excluded.dev, inode = excluded.inode, size_bytes = excluded.size_bytes,
		    mtime_ns = excluded.mtime_ns, ctime_ns = excluded.ctime_ns,
		    hash_alg = excluded.hash_alg, hash = excluded.hash,
		    content_verified_at = excluded.content_verified_at,
		    generation = excluded.generation, changed_at = excluded.changed_at,
		    cursor_offset = 0, cursor_state = NULL, cursor_dev = NULL, cursor_inode = NULL,
		    cursor_size_bytes = NULL, cursor_mtime_ns = NULL, cursor_ctime_ns = NULL`,
		c.Path, asInt64(c.Identity.Dev), asInt64(c.Identity.Inode), c.Identity.Size, c.Identity.MtimeNS, c.Identity.CtimeNS,
		c.HashAlg, c.Hash, verified, c.Generation+1, changedAt,
		c.Artifact.Set.Source, c.Artifact.Set.Set, c.Artifact.Name)
	if err != nil {
		return fmt.Errorf("state: record local content check of %s: %w", c.Artifact, err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("state: record local content check: %w: %s", ErrPlacementNotFound, c.Artifact)
	}
	return tx.Commit()
}

func (j *Journal) MarkLocalContentChanged(ctx context.Context, a model.ArtifactID, path string, id FileIdentity, at time.Time) error {
	res, err := j.db.ExecContext(ctx, `
		UPDATE local_content_checks
		   SET dev = ?, inode = ?, size_bytes = ?, mtime_ns = ?, ctime_ns = ?,
		       generation = generation + 1, changed_at = COALESCE(changed_at, ?)
		 WHERE artifact_id = `+artifactIDByName+` AND path = ?`,
		asInt64(id.Dev), asInt64(id.Inode), id.Size, id.MtimeNS, id.CtimeNS, formatTime(at),
		a.Set.Source, a.Set.Set, a.Name, path)
	if err != nil {
		return fmt.Errorf("state: mark local content changed for %s: %w", a, err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("state: mark local content changed: %w: %s at %s", ErrPlacementNotFound, a, path)
	}
	return nil
}

func (j *Journal) SaveScrubCursor(ctx context.Context, a model.ArtifactID, path string, offset int64, hashState []byte, id FileIdentity) error {
	if offset < 0 {
		return errors.New("state: a scrub cursor cannot sit before the start of the file")
	}
	res, err := j.db.ExecContext(ctx, `
		UPDATE local_content_checks
		   SET cursor_offset = ?, cursor_state = ?, cursor_dev = ?, cursor_inode = ?,
		       cursor_size_bytes = ?, cursor_mtime_ns = ?, cursor_ctime_ns = ?
		 WHERE artifact_id = `+artifactIDByName+` AND path = ?`,
		offset, hashState, asInt64(id.Dev), asInt64(id.Inode), id.Size, id.MtimeNS, id.CtimeNS,
		a.Set.Source, a.Set.Set, a.Name, path)
	if err != nil {
		return fmt.Errorf("state: save scrub cursor of %s: %w", a, err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("state: save scrub cursor: %w: %s at %s", ErrPlacementNotFound, a, path)
	}
	return nil
}

func (j *Journal) OldestContentVerifiedAt(ctx context.Context, set model.BackupSetID) (time.Time, bool, error) {
	rows, err := j.db.QueryContext(ctx, `
		SELECT CASE WHEN c.changed_at IS NOT NULL THEN NULL ELSE c.content_verified_at END
		  FROM artifacts a
		  LEFT JOIN local_content_checks c ON c.artifact_id = a.id AND c.path = (`+activeLocalPath+`)
		 WHERE a.source = ? AND a.backup_set = ?
		   AND a.state IN ('COMMITTED', 'REMOTE_DELETE_PENDING', 'REMOTE_RETAINED', 'COMPLETE')
		   AND (`+activeLocalPath+`) IS NOT NULL`,
		set.Source, set.Set)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("state: oldest content verification of %s: %w", set, err)
	}
	defer rows.Close()
	var (
		oldest time.Time
		any    bool
	)
	for rows.Next() {
		var v sql.NullString
		if err := rows.Scan(&v); err != nil {
			return time.Time{}, false, fmt.Errorf("state: oldest content verification of %s: %w", set, err)
		}
		t, err := scanOptionalTime(v)
		if err != nil {
			return time.Time{}, false, fmt.Errorf("state: stored content_verified_at is invalid: %w", err)
		}
		var at time.Time
		if t != nil {
			at = *t
		}
		if !any || at.Before(oldest) {
			oldest, any = at, true
		}
	}
	return oldest, any, rows.Err()
}

func (j *Journal) ChangedLocalCopies(ctx context.Context, set model.BackupSetID) (map[model.ArtifactID]time.Time, error) {
	rows, err := j.db.QueryContext(ctx, `
		SELECT a.artifact_name, c.changed_at
		  FROM artifacts a
		  JOIN local_content_checks c ON c.artifact_id = a.id AND c.path = (`+activeLocalPath+`)
		 WHERE a.source = ? AND a.backup_set = ? AND c.changed_at IS NOT NULL`,
		set.Source, set.Set)
	if err != nil {
		return nil, fmt.Errorf("state: changed local copies of %s: %w", set, err)
	}
	defer rows.Close()
	out := map[model.ArtifactID]time.Time{}
	for rows.Next() {
		var (
			name string
			at   string
		)
		if err := rows.Scan(&name, &at); err != nil {
			return nil, fmt.Errorf("state: changed local copies of %s: %w", set, err)
		}
		t, err := parseTime(at)
		if err != nil {
			return nil, fmt.Errorf("state: stored changed_at %q is invalid: %w", at, err)
		}
		out[model.ArtifactID{Set: set, Name: name}] = t
	}
	return out, rows.Err()
}
