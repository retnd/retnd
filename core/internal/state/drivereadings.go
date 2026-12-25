package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

type DriveReading struct {
	Device             string
	Serial             string
	Model              string
	Kind               string
	Source             string
	TakenAt            time.Time
	SizeBytes          *int64
	PowerOnHours       *int64
	TemperatureC       *int64
	HealthPassed       *bool
	WearUsedPercent    *float64
	ReadBytes          *int64
	WrittenBytes       *int64
	ReadOps            *int64
	WriteOps           *int64
	ReallocatedSectors *int64
	PendingSectors     *int64
	MediaErrors        *int64
}

const driveReadingColumns = `device, serial, model, kind, source, taken_at, size_bytes, power_on_hours,
	temperature_c, health_passed, wear_used_percent, read_bytes, written_bytes, read_ops, write_ops,
	reallocated_sectors, pending_sectors, media_errors`

func (j *Journal) RecordDriveReading(ctx context.Context, r DriveReading) error {
	if r.Device == "" || r.Kind == "" || r.Source == "" || r.TakenAt.IsZero() {
		return errors.New("state: a drive reading needs a device, a kind, a source and a time")
	}
	var health any
	if r.HealthPassed != nil {
		health = 0
		if *r.HealthPassed {
			health = 1
		}
	}
	_, err := j.db.ExecContext(ctx, `INSERT INTO drive_readings (`+driveReadingColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Device, r.Serial, r.Model, r.Kind, r.Source, formatTime(r.TakenAt), r.SizeBytes, r.PowerOnHours,
		r.TemperatureC, health, r.WearUsedPercent, r.ReadBytes, r.WrittenBytes, r.ReadOps, r.WriteOps,
		r.ReallocatedSectors, r.PendingSectors, r.MediaErrors)
	if err != nil {
		return fmt.Errorf("state: record drive reading: %w", err)
	}
	return nil
}

func (j *Journal) DriveReadings(ctx context.Context, device, serial string, since time.Time) ([]DriveReading, error) {
	rows, err := j.db.QueryContext(ctx, `SELECT `+driveReadingColumns+` FROM drive_readings
		WHERE device = ? AND serial = ? AND taken_at >= ? ORDER BY taken_at, id`, device, serial, formatTime(since))
	if err != nil {
		return nil, fmt.Errorf("state: drive readings: %w", err)
	}
	defer rows.Close()
	return scanDriveReadings(rows)
}

func (j *Journal) LatestDriveReadings(ctx context.Context) ([]DriveReading, error) {
	rows, err := j.db.QueryContext(ctx, `SELECT `+driveReadingColumns+` FROM drive_readings
		WHERE id IN (SELECT MAX(id) FROM drive_readings GROUP BY device) ORDER BY device`)
	if err != nil {
		return nil, fmt.Errorf("state: latest drive readings: %w", err)
	}
	defer rows.Close()
	return scanDriveReadings(rows)
}

func (j *Journal) PruneDriveReadings(ctx context.Context, before time.Time) (int64, error) {
	res, err := j.db.ExecContext(ctx, `DELETE FROM drive_readings WHERE taken_at < ?`, formatTime(before))
	if err != nil {
		return 0, fmt.Errorf("state: prune drive readings: %w", err)
	}
	return res.RowsAffected()
}

func scanDriveReadings(rows *sql.Rows) ([]DriveReading, error) {
	var out []DriveReading
	for rows.Next() {
		var (
			r                                                          DriveReading
			taken                                                      string
			health                                                     sql.NullInt64
			size, hours, temp, rb, wb, ro, wo, realloc, pending, media sql.NullInt64
			wear                                                       sql.NullFloat64
		)
		if err := rows.Scan(&r.Device, &r.Serial, &r.Model, &r.Kind, &r.Source, &taken, &size, &hours,
			&temp, &health, &wear, &rb, &wb, &ro, &wo, &realloc, &pending, &media); err != nil {
			return nil, fmt.Errorf("state: scan drive reading: %w", err)
		}
		t, err := parseTime(taken)
		if err != nil {
			return nil, fmt.Errorf("state: stored drive reading time %q is invalid: %w", taken, err)
		}
		r.TakenAt = t
		r.SizeBytes, r.PowerOnHours, r.TemperatureC = nullInt(size), nullInt(hours), nullInt(temp)
		r.ReadBytes, r.WrittenBytes, r.ReadOps, r.WriteOps = nullInt(rb), nullInt(wb), nullInt(ro), nullInt(wo)
		r.ReallocatedSectors, r.PendingSectors, r.MediaErrors = nullInt(realloc), nullInt(pending), nullInt(media)
		if health.Valid {
			v := health.Int64 == 1
			r.HealthPassed = &v
		}
		if wear.Valid {
			v := wear.Float64
			r.WearUsedPercent = &v
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func nullInt(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}
