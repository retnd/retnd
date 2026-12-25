package state

import (
	"testing"
	"time"
)

func TestIssue1831_TheTimeOfTheLatestBadNewsComesOnlyFromChecksThatWentBad(t *testing.T) {
	failed := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	tested := failed.Add(24 * time.Hour)
	nextDue := failed.Add(90 * 24 * time.Hour)
	right, wrong := true, false
	for _, c := range []struct {
		name     string
		recovery string
		scrub    *time.Time
		matched  *bool
		want     time.Time
		bad      bool
	}{
		{"an old scrub failure and a passing recovery test", RecoveryPassed, &failed, &right, failed, true},
		{"a failed recovery test counts from when it ran", RecoveryFailed, nil, nil, tested, true},
		{"a wrong digest outlives a later test refused for its cost", "refused_for_cost", nil, &wrong, tested, true},
		{"an unfinished recovery test says nothing about the bytes", RecoveryCouldNotComplete, nil, nil, time.Time{}, false},
		{"nothing bad", RecoveryPassed, nil, &right, time.Time{}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := Assurance{
				LastFailureAt:         c.scrub,
				RecoveryState:         c.recovery,
				RecoveryTestedAt:      &tested,
				RecoveryNextDueAt:     &nextDue,
				RecoveryDigestMatched: c.matched,
			}
			at, bad := a.BadNewsAt()
			if bad != c.bad || !at.Equal(c.want) {
				t.Fatalf("got %v %v, want %v %v", at, bad, c.want, c.bad)
			}
		})
	}
}
