package revalidate

import (
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/model"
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
	_, starved := StarvedCopy(records, cfg, now)
	return starved
}

func StarvedCopy(records []state.Record, cfg config.Revalidation, now time.Time) (model.ArtifactID, bool) {
	interval := cfg.Interval.Duration()
	if interval <= 0 || cfg.MaxPerCycle <= 0 {
		return model.ArtifactID{}, false
	}
	since := now.Add(-interval)
	var (
		oldestWait time.Time
		oldest     model.ArtifactID
		waited     bool
	)
	for _, rec := range records {
		if !eligibleStates[lifecycle.State(rec.State)] {
			continue
		}
		for _, p := range ScrubTargets(rec) {
			if (p.ContentVerifiedAt != nil && p.ContentVerifiedAt.After(since)) || (p.VerifiedAt != nil && p.VerifiedAt.After(since)) {
				continue
			}
			at, due := p.DueUnder(interval, now)
			if !due {
				continue
			}
			if at.IsZero() {
				at = p.CreatedAt
			}
			if at.After(since) || (waited && !at.Before(oldestWait)) {
				continue
			}
			oldestWait, oldest, waited = at, rec.Artifact, true
		}
	}
	return oldest, waited
}
