package e2eproduction_test

import (
	"time"

	"github.com/retnd/retnd/core/internal/snapshotlifecycle"
)

func epicWExpectedRetention(first, second snapshotlifecycle.RunResult) (deleted, kept int, certain bool) {
	day := func(t time.Time) string { return t.UTC().Format(time.DateOnly) }

	if day(first.StartedAt) != day(first.CompletedAt) || day(second.StartedAt) != day(second.CompletedAt) {
		return 0, 0, false
	}

	if day(first.CompletedAt) == day(second.StartedAt) {
		return 1, 1, true
	}

	return 0, 2, true
}

func epicWLandedOn(res epicWResult) string {
	return res.firstRun.StartedAt.UTC().Format(time.DateOnly) + " and " + res.secondRun.StartedAt.UTC().Format(time.DateOnly) + " (UTC)"
}
