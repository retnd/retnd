package revalidate

import (
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/state"
)

func OldestDue(records []state.Record, cfg config.Revalidation, now time.Time) (time.Time, bool) {
	var (
		oldest time.Time
		found  bool
	)
	for _, rec := range records {
		if !eligibleStates[lifecycle.State(rec.State)] {
			continue
		}
		if key, due := dueKey(rec, cfg.Interval.Duration(), now); due && (!found || key.Before(oldest)) {
			oldest, found = key, true
		}
	}
	return oldest, found
}

func Starved(records []state.Record, cfg config.Revalidation, now time.Time) bool {
	interval := cfg.Interval.Duration()
	if interval <= 0 || cfg.MaxPerCycle <= 0 {
		return false
	}
	since := now.Add(-interval)
	waited := false
	for _, rec := range records {
		if !eligibleStates[lifecycle.State(rec.State)] {
			continue
		}
		for _, p := range ScrubTargets(rec) {
			if (p.ContentVerifiedAt != nil && p.ContentVerifiedAt.After(since)) || (p.VerifiedAt != nil && p.VerifiedAt.After(since)) {
				return false
			}
			at, due := p.DueUnder(interval, now)
			if !due {
				continue
			}
			if at.IsZero() {
				at = p.CreatedAt
			}
			waited = waited || !at.After(since)
		}
	}
	return waited
}
